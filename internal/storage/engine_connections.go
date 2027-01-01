package storage

import (
	"context"
	"crypto/ecdh"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"strconv"

	"github.com/vioira/viorka/internal/proxy"
	v1 "github.com/vioira/viorka/protocol/v1"
)

type EngineConnection = proxy.Connection

// Queries using this predicate alias engine_operations as o. Confirmed
// uninstall tasks also fence publications for databases that did not record
// the uninstall revision on the engine.
const currentInstallationOperation = `o.revision>(SELECT last_absent_revision FROM engines WHERE id=o.engine_id)
 AND NOT EXISTS(SELECT 1 FROM engine_operations u JOIN tasks ut ON ut.id=u.task_id
 WHERE u.engine_id=o.engine_id AND u.operation='engine.uninstall' AND u.revision>=o.revision AND ut.state='succeeded')`

func sameAppliedServices(a, b v1.EngineCommand) bool {
	// Run intent and the installed version can change without changing the
	// published service credentials or Panel-only endpoint metadata.
	a.Version, b.Version = "", ""
	a.RunIntent, b.RunIntent = "", ""
	a.AllowUnreachable, b.AllowUnreachable = false, false
	return canonicalCommand(a) == canonicalCommand(b)
}

func (s *Store) EngineConnections(ctx context.Context, actor, id string) ([]EngineConnection, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	connections, err := s.engineConnectionsTx(ctx, tx, actor, id, false)
	if err != nil {
		return nil, err
	}
	if err = audit(ctx, tx, actor, "engine.credentials.export", "engine", id); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return connections, nil
}

// engineConnectionsTx reads only the last confirmed applied snapshot while
// using the caller's transaction. This keeps multi-engine subscriptions
// consistent and avoids opening a nested transaction on the single SQLite
// connection. Its return value contains client credentials and is never a DTO.
func (s *Store) engineConnectionsTx(ctx context.Context, tx *sql.Tx, actor, id string, requirePublishedEndpoint bool) ([]EngineConnection, error) {
	set, err := s.engineConnectionSetTx(ctx, tx, actor, id, requirePublishedEndpoint)
	if err != nil {
		return nil, err
	}
	return set.connections, set.blocked
}

// Keep diagnostics beside the exact snapshot that produced the connections.
// Only connections contain credentials. A blocked service must never be
// reconstructed from the editable draft, or used to generate a client link.
type engineConnectionSet struct {
	connections   []EngineConnection
	omitted       map[string]omittedService
	runtimeStatus string
	reason        string
	blocked       error // Original error for callers that require an exportable engine.
}

type omittedService struct {
	service proxy.Service
	reason  string
}

func (s *Store) engineConnectionSetTx(ctx context.Context, tx *sql.Tx, actor, id string, requirePublishedEndpoint bool) (*engineConnectionSet, error) {
	cache := cachedExportReads(ctx, tx)
	cacheable := cache != nil && actor == cache.owner && requirePublishedEndpoint
	if cacheable {
		if connections, ok := cache.connections[id]; ok {
			return connections, nil
		}
	}
	var candidate *candidateEngine
	if cacheable {
		candidate = cache.candidates[id]
	}
	var e proxy.Engine
	var err error
	if candidate != nil {
		// The candidate query already checked the actor and node grant
		// before reading the published data in this transaction.
		e = candidate.engine
	} else {
		e, err = scanEngine(tx.QueryRowContext(ctx, `SELECT `+engineColumns+` FROM engines e LEFT JOIN engine_drafts d ON d.engine_id=e.id WHERE e.id=?`, id))
		if err != nil {
			return nil, err
		}
		if err = engineAccess(ctx, tx, actor, e.NodeID, false); err != nil {
			return nil, err
		}
		var allowed bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id=? AND role='admin' AND disabled=0) OR EXISTS(SELECT 1 FROM engine_node_grants WHERE user_id=? AND node_id=? AND can_export=1)`, actor, actor, e.NodeID).Scan(&allowed); err != nil {
			return nil, err
		}
		if !allowed {
			return nil, proxy.ErrForbidden
		}
	}
	set := &engineConnectionSet{runtimeStatus: e.Status, omitted: make(map[string]omittedService)}
	// A known export restriction is a valid diagnostic result. Keep it
	// separate from failed reads, which cannot be cached or reported as a
	// service state.
	finish := func(reason string, blocked error) (*engineConnectionSet, error) {
		set.reason, set.blocked = reason, blocked
		if cacheable {
			cache.connections[id] = set
		}
		return set, nil
	}
	if e.Name == "realm" || e.Ownership != "managed" {
		return finish("engine_unmanaged", proxy.ErrInvalid)
	}
	remember := func(draft proxy.Draft) {
		for _, service := range draft.Services {
			set.omitted[service.ID] = omittedService{service, "service_unpublished"}
		}
	}
	if e.PublishedDraft != nil {
		remember(*e.PublishedDraft)
	}
	recovery, err := subscriptionRecoveryStateTx(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if recovery.Valid && recovery.String != "matched" {
		return finish("restore_verification_required", proxy.ErrConflict)
	}
	if e.Status == "not_installed" {
		return finish("engine_not_installed", proxy.ErrInvalid)
	}
	var observedSealed, reason string
	var observedRevision int64
	if recovery.Valid {
		if candidate != nil {
			observedSealed, observedRevision, reason = candidate.observedSealed, candidate.observedRevision, candidate.restoreReason
		} else if err = tx.QueryRowContext(ctx, `SELECT observed_encrypted,observed_revision,reason FROM subscription_restore_engines WHERE engine_id=?`, id).Scan(&observedSealed, &observedRevision, &reason); err != nil {
			return nil, err
		}
		if reason == "reenrollment" && observedSealed == "" {
			return finish("restore_verification_required", proxy.ErrConflict)
		}
	}
	// An uninstall deletes the target, but historical successful operations are
	// retained. Never export those historical credentials after an uninstall.
	target, targetErr := s.readTarget(ctx, tx, id)
	if errors.Is(targetErr, sql.ErrNoRows) {
		// A missing target still blocks export. Keep only public labels from
		// the current installation, never a pre-uninstall credential or draft.
		if requirePublishedEndpoint && candidate == nil {
			var raw string
			err = tx.QueryRowContext(ctx, `SELECT o.public_snapshot FROM engine_operations o JOIN tasks t ON t.id=o.task_id
				WHERE o.engine_id=? AND o.operation='engine.apply' AND `+currentInstallationOperation+` AND t.state='succeeded' ORDER BY o.revision DESC LIMIT 1`, id).Scan(&raw)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return nil, err
			}
			if raw != "" {
				var snapshot proxy.Draft
				if err = json.Unmarshal([]byte(raw), &snapshot); err != nil {
					return nil, err
				}
				remember(snapshot)
			}
		}
		return finish("engine_target_missing", proxy.ErrConflict)
	}
	if targetErr != nil {
		return nil, targetErr
	}
	var raw, sealed, commandSealed string
	var revision int64
	if candidate != nil {
		raw, sealed, commandSealed, revision = candidate.appliedRaw, candidate.appliedCredentials, candidate.appliedCommand, candidate.appliedRevision
		if revision == 0 {
			err = sql.ErrNoRows
		}
	} else {
		err = tx.QueryRowContext(ctx, `SELECT o.public_snapshot,o.credential_encrypted,o.command_encrypted,o.revision FROM engine_operations o JOIN tasks t ON t.id=o.task_id WHERE o.engine_id=? AND o.operation='engine.apply' AND `+currentInstallationOperation+` AND t.state='succeeded' ORDER BY o.revision DESC LIMIT 1`, id).Scan(&raw, &sealed, &commandSealed, &revision)
	}
	hasObservation := recovery.Valid && observedSealed != "" && observedRevision > 0
	if errors.Is(err, sql.ErrNoRows) && hasObservation {
		err = nil // The post-restore authenticated observation is the source.
	} else if errors.Is(err, sql.ErrNoRows) {
		// Enrollment recovery has a confirmed snapshot but no fabricated task.
		if candidate != nil {
			if target.Revision <= e.ObservedRevision {
				raw, sealed, commandSealed, revision = candidate.targetRaw, candidate.targetCredentials, candidate.targetCommand, target.Revision
				err = nil
			}
		} else {
			err = tx.QueryRowContext(ctx, `SELECT public_snapshot,credential_encrypted,command_encrypted,revision FROM engine_targets WHERE engine_id=? AND revision<=?`, id, e.ObservedRevision).Scan(&raw, &sealed, &commandSealed, &revision)
		}
		if errors.Is(err, sql.ErrNoRows) {
			if target.Error != "" {
				return finish("engine_sync_failed", proxy.ErrConflict)
			}
			return finish("apply_unconfirmed", proxy.ErrConflict)
		}
	}
	if err != nil {
		return nil, err
	}
	var draft proxy.Draft
	var credentials map[string]engineCredential
	var applied v1.EngineCommand
	if hasObservation && observedRevision >= revision {
		observedRaw, err := s.openEngine(id, observedSealed)
		if err != nil {
			return nil, err
		}
		var observed v1.EngineRecovery
		if err = json.Unmarshal(observedRaw, &observed); err != nil || v1.ValidateRecoveryObservation(id, &observed) != nil || int64(observed.Command.Revision) != observedRevision {
			return finish("restore_verification_required", proxy.ErrConflict)
		}
		applied = *observed.Command
		revision = observedRevision
		credentials = map[string]engineCredential{}
		for _, service := range observed.Command.Services {
			v, credential := observedService(service)
			endpoint, err := confirmedExportEndpoint(ctx, tx, id, service.ID)
			if err != nil {
				return nil, err
			}
			v.PublicHost, v.PublicPort = endpoint.Host, endpoint.Port
			draft.Services = append(draft.Services, v)
			credentials[service.ID] = credential
		}
	} else {
		plaintext, err := s.openEngine(id, sealed)
		if err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(raw), &draft); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(plaintext, &credentials); err != nil {
			return nil, err
		}
		commandRaw, err := s.openEngine(id, commandSealed)
		if err != nil {
			return nil, err
		}
		if err = json.Unmarshal(commandRaw, &applied); err != nil {
			return nil, err
		}
	}
	// Endpoint-only publication updates Panel metadata without changing the
	// applied command. Start/stop may independently advance the target revision.
	// Compare effective commands instead of requiring identical revision numbers.
	if target.Error == "" && target.Revision <= e.ObservedRevision && sameAppliedServices(target.Command, applied) {
		for i := range draft.Services {
			for _, service := range target.Draft.Services {
				if service.ID == draft.Services[i].ID {
					draft.Services[i].PublicHost = service.PublicHost
					draft.Services[i].PublicPort = service.PublicPort
					draft.Services[i].HoppingPorts, draft.Services[i].HopInterval = service.HoppingPorts, service.HopInterval
				}
			}
		}
	}
	appliedServices := map[string]*v1.EngineService{}
	for _, service := range applied.Services {
		appliedServices[service.ID] = service
	}
	connections := []EngineConnection{}
	for _, service := range draft.Services {
		wire := appliedServices[service.ID]
		omit := func(reason string) {
			set.omitted[service.ID] = omittedService{service, reason}
		}
		switch {
		case service.PendingDelete:
			omit("service_pending_delete")
			continue
		case wire == nil || wire.SharedUsers || service.SharedUsers || wire.Protocol != service.Protocol:
			omit("service_config_mismatch")
			continue
		case !service.Enabled:
			omit("service_disabled")
			continue
		case !wire.Enabled:
			omit("listener_disabled")
			continue
		}
		if service.PublicHost == "" || requirePublishedEndpoint && service.PublicPort == 0 {
			// A local proxy can be used directly at its confirmed listener.
			// Only separately published endpoint metadata needs reconfirmation.
			if requirePublishedEndpoint || !v1.IsPlainProxyInbound(wire.Protocol) || service.Protocol != wire.Protocol || !proxy.ValidHost(wire.ListenHost) {
				if recovery.Valid {
					omit("restore_endpoint_confirmation_required")
				} else {
					omit("public_endpoint_required")
				}
				continue
			}
			service.PublicHost, service.PublicPort = wire.ListenHost, int(wire.ListenPort)
		} else if recovery.Valid {
			endpoint, err := confirmedExportEndpoint(ctx, tx, id, service.ID)
			if err != nil {
				return nil, err
			}
			if endpoint.Host != service.PublicHost || endpoint.Port != service.PublicPort {
				omit("restore_endpoint_confirmation_required")
				continue
			}
		}
		if requirePublishedEndpoint && (!proxy.ValidHost(service.PublicHost) || service.PublicPort < 1 || service.PublicPort > 65535) {
			omit("public_endpoint_invalid")
			continue
		}
		if requirePublishedEndpoint && (service.Protocol == "" || v1.IsQUICInbound(service.Protocol)) && !proxy.ValidHost(service.ServerName) {
			omit("service_config_mismatch")
			continue
		}
		credential, ok := credentials[service.ID]
		if !ok {
			if requirePublishedEndpoint {
				omit("service_credentials_incomplete")
				continue
			}
			return nil, proxy.ErrConflict
		}
		if wire.Obfs != service.Obfs || wire.ObfsPassword != credential.ObfsPassword {
			omit("service_config_mismatch")
			continue
		}
		u, err := serviceConnectionURL(service, credential)
		if err != nil {
			// URI construction validates the credential fields only. Database
			// and decryption errors above must still fail the entire read.
			if requirePublishedEndpoint {
				omit("service_credentials_incomplete")
				continue
			}
			return nil, err
		}
		delete(set.omitted, service.ID)
		var hoppingURL string
		if service.HoppingPorts != "" {
			ports, err := localHoppingPorts(ctx, tx, e.NodeID, service)
			if err != nil && !errors.Is(err, proxy.ErrHoppingMapping) {
				return nil, err
			}
			if err != nil || ports != wire.HoppingPorts {
				omit("service_config_mismatch")
				continue
			}
			link := u
			link.Host = net.JoinHostPort(service.PublicHost, service.HoppingPorts)
			hoppingURL = link.String()
		}
		connections = append(connections, EngineConnection{HoppingURL: hoppingURL, HoppingPorts: service.HoppingPorts, HopInterval: service.HopInterval, Listen: proxy.Endpoint{Host: service.ListenHost, Port: service.ListenPort}, ServiceID: service.ID, Name: service.Name, URL: u.String(), Revision: revision, RuntimeStatus: e.Status, ExternalConnectivity: "unverified"})
	}
	set.connections = connections
	return finish("", nil)
}

func serviceConnectionURL(service proxy.Service, credential engineCredential) (url.URL, error) {
	if v1.IsPlainProxyInbound(service.Protocol) {
		if credential.Username == "" || credential.Password == "" {
			return url.URL{}, proxy.ErrConflict
		}
		return url.URL{
			Scheme: service.Protocol, User: url.UserPassword(credential.Username, credential.Password),
			Host: net.JoinHostPort(service.PublicHost, strconv.Itoa(service.PublicPort)),
		}, nil
	}
	if v1.IsQUICInbound(service.Protocol) {
		if credential.Password == "" || service.Protocol == "tuic" && credential.UUID == "" {
			return url.URL{}, proxy.ErrConflict
		}
		user := url.User(credential.Password)
		q := url.Values{"sni": {service.ServerName}}
		if service.Obfs != "" {
			if service.Protocol != "hysteria2" || service.Obfs != "salamander" || !v1.ValidHysteria2ObfsPassword(credential.ObfsPassword) {
				return url.URL{}, proxy.ErrConflict
			}
			q.Set("obfs", service.Obfs)
			q.Set("obfs-password", credential.ObfsPassword)
		}
		if service.Protocol == "tuic" {
			user = url.UserPassword(credential.UUID, credential.Password)
			q.Set("alpn", "h3")
		}
		return url.URL{Scheme: service.Protocol, User: user, Host: net.JoinHostPort(service.PublicHost, strconv.Itoa(service.PublicPort)), RawQuery: q.Encode(), Fragment: service.Name}, nil
	}
	if service.Protocol == "shadowsocks" {
		if !v1.ValidShadowsocksPassword(service.Method, credential.Password) {
			return url.URL{}, proxy.ErrConflict
		}
		user := proxy.ShadowsocksUserInfo(service.Method, credential.Password)
		return url.URL{Scheme: "ss", User: user, Host: net.JoinHostPort(service.PublicHost, strconv.Itoa(service.PublicPort)), Fragment: service.Name}, nil
	}
	if credential.UUID == "" || len(credential.ShortIDs) == 0 || credential.ShortIDs[0] == "" {
		return url.URL{}, proxy.ErrConflict
	}
	publicKey, err := realityPublicKey(credential.PrivateKey)
	if err != nil {
		return url.URL{}, err
	}
	query := url.Values{"encryption": {"none"}, "security": {"reality"}, "type": {"tcp"}, "flow": {"xtls-rprx-vision"}, "sni": {service.ServerName}, "fp": {"chrome"}, "pbk": {publicKey}, "sid": {credential.ShortIDs[0]}}
	return url.URL{Scheme: "vless", User: url.User(credential.UUID), Host: net.JoinHostPort(service.PublicHost, strconv.Itoa(service.PublicPort)), RawQuery: query.Encode(), Fragment: service.Name}, nil
}

func realityPublicKey(privateKey string) (string, error) {
	keyBytes, err := base64.RawURLEncoding.DecodeString(privateKey)
	if err != nil {
		return "", err
	}
	key, err := ecdh.X25519().NewPrivateKey(keyBytes)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes()), nil
}

func observedService(service *v1.EngineService) (proxy.Service, engineCredential) {
	observed := proxy.Service{
		SharedUsers: service.SharedUsers, CertificateSource: service.CertificateSource, CertificateID: service.CertificateID,
		Protocol: service.Protocol, Method: service.Method, ID: service.ID, Name: service.Name, Enabled: service.Enabled,
		ListenHost: service.ListenHost, ListenPort: int(service.ListenPort), ServerName: service.ServerName,
		TargetHost: service.TargetHost, TargetPort: int(service.TargetPort),
		Masquerade: service.Masquerade, MasqueradeURL: service.MasqueradeUrl,
		MasqueradeTitle: service.MasqueradeTitle, MasqueradeBody: service.MasqueradeBody, Obfs: service.Obfs,
	}
	credential := engineCredential{
		Protocol: service.Protocol, Username: service.Username, Password: service.Password, ObfsPassword: service.ObfsPassword,
		UUID: service.Uuid, PrivateKey: service.PrivateKey, ShortIDs: append([]string{}, service.ShortIds...),
	}
	return observed, credential
}
