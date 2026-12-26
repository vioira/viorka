package storage

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/realtime"
	"github.com/vioira/viorka/internal/scheduler"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func guardSingboxEngineAction(ctx context.Context, tx *sql.Tx, e proxy.Engine, a EngineAction, profile string) error {
	wantsMetering := a.SingboxMetering != nil && *a.SingboxMetering
	offProfileStop := a.Operation == "engine.stop" && profile != "" && profile != e.Name
	if (e.SingboxMetering || wantsMetering) && !e.SingboxUsersCapable && !offProfileStop {
		return proxy.ErrSingboxUsersUnavailable
	}
	if !e.SingboxMetering || a.Operation == "engine.inspect" {
		return nil
	}
	// The engine revision cannot move before an ambiguous mutation has been
	// reconciled on the same base configuration.
	var pending bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM singbox_user_jobs WHERE engine_id=? AND action='sync' AND reconciled=0)`, e.ID).Scan(&pending); err != nil {
		return err
	}
	if pending {
		return proxy.ErrSingboxSyncPending
	}
	// Uninstall removes the managed meter on the Agent. Like switching it
	// off, it must wait for all credentials and final counters to drain.
	if a.Operation == "engine.uninstall" || a.SingboxMetering != nil && !wantsMetering {
		return guardSingboxGrantsDrained(ctx, tx, e.ID, "")
	}
	return nil
}

func guardSingboxGrantsDrained(ctx context.Context, tx *sql.Tx, engine, service string) error {
	pending, err := singboxGrantsPending(ctx, tx, engine, service)
	if err != nil {
		return err
	}
	if !pending {
		return nil
	}
	var assigned bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM shared_user_grants
		WHERE engine_id=? AND (?='' OR service_id=?) AND linked=1 AND desired_present=1)`, engine, service, service).Scan(&assigned); err != nil {
		return err
	}
	if assigned {
		return proxy.ErrSingboxServiceInUse
	}
	return proxy.ErrSingboxWithdrawalPending
}

func singboxGrantsPending(ctx context.Context, q engineQuery, engine, service string) (bool, error) {
	var pending bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM shared_user_grants WHERE engine_id=? AND (?='' OR service_id=?)
		AND (observed_present=1 OR desired_present=1 OR restore_pending=1 OR (linked=1 AND observed_version!=version)))
		OR EXISTS(SELECT 1 FROM singbox_grant_meters WHERE engine_id=? AND (?='' OR service_id=?)
		AND (active=1 OR (retired=1 AND settled=0)))
		OR EXISTS(SELECT 1 FROM singbox_user_jobs WHERE engine_id=? AND action='sync' AND reconciled=0)`, engine, service, service, engine, service, service, engine).Scan(&pending)
	return pending, err
}

func guardSingboxListenerChanges(ctx context.Context, tx *sql.Tx, engine string, previous, next []*v1.EngineService) error {
	byID := make(map[string]*v1.EngineService, len(next))
	for _, svc := range next {
		byID[svc.ID] = svc
	}
	for _, prior := range previous {
		if !prior.SharedUsers {
			continue
		}
		target := byID[prior.ID]
		if target != nil && (!target.SharedUsers || target.Protocol != prior.Protocol || target.Method != prior.Method) {
			return proxy.ErrConflict
		}
		if prior.Enabled && (target == nil || !target.Enabled) {
			if err := guardSingboxGrantsDrained(ctx, tx, engine, prior.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

type EngineAction = proxy.Action
type engineCredential struct {
	ObfsPassword string   `json:"obfs_password,omitempty"`
	Protocol     string   `json:"protocol,omitempty"`
	Username     string   `json:"username,omitempty"`
	Password     string   `json:"password,omitempty"`
	UUID         string   `json:"uuid"`
	PrivateKey   string   `json:"private_key"`
	ShortIDs     []string `json:"short_ids"`
}

func shadowsocksCredential(method string, current engineCredential) (engineCredential, error) {
	size := v1.ShadowsocksKeySize(method)
	if size < 0 {
		return engineCredential{}, proxy.ErrInvalid
	}
	if (current.Protocol == "" || current.Protocol == "shadowsocks") && current.UUID == "" && v1.ValidShadowsocksPassword(method, current.Password) {
		return current, nil
	}
	if size == 0 {
		size = 32
	}
	key := make([]byte, size)
	if _, err := rand.Read(key); err != nil {
		return engineCredential{}, err
	}
	return engineCredential{Password: base64.StdEncoding.EncodeToString(key)}, nil
}
func randomServiceUUID() (string, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	id[6] = id[6]&15 | 64
	id[8] = id[8]&63 | 128
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:]), nil
}

func quicCredential(protocol string, current engineCredential) (engineCredential, error) {
	if current.Protocol == protocol && current.Password != "" && (protocol != "tuic" || current.UUID != "") {
		return current, nil
	}
	cred := engineCredential{Protocol: protocol, Password: auth.Random()}
	if protocol == "tuic" {
		id, err := randomServiceUUID()
		if err != nil {
			return engineCredential{}, err
		}
		cred.UUID = id
	}
	return cred, nil
}

func newEngineCredential(shortIDs []string) (engineCredential, error) {
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return engineCredential{}, err
	}
	uuid, err := randomServiceUUID()
	if err != nil {
		return engineCredential{}, err
	}
	if len(shortIDs) == 0 {
		short := make([]byte, 8)
		if _, err = rand.Read(short); err != nil {
			return engineCredential{}, err
		}
		shortIDs = []string{hex.EncodeToString(short)}
	}
	return engineCredential{UUID: uuid, PrivateKey: base64.RawURLEncoding.EncodeToString(key.Bytes()), ShortIDs: shortIDs}, nil
}
func (s *Store) InstallEngine(ctx context.Context, actor, node, name string, a EngineAction) (scheduler.Task, error) {
	if !proxy.ValidEngine(name) || a.Operation != "engine.install" {
		return scheduler.Task{}, proxy.ErrInvalid
	}
	return s.engineAction(ctx, actor, node, name, "", a)
}
func (s *Store) EngineAction(ctx context.Context, actor, id string, a EngineAction) (scheduler.Task, error) {
	return s.engineAction(ctx, actor, "", "", id, a)
}
func (s *Store) engineAction(ctx context.Context, actor, node, name, id string, a EngineAction) (scheduler.Task, error) {
	if a.Operation == v1.EngineSingboxAdmissionOperation || a.Operation == v1.EngineUserOperation || a.Operation == v1.EngineSingboxUserOperation || a.Operation == v1.EngineRecoverOperation || (a.IncludeConfig || a.RecoveryCheck) && a.Operation != "engine.inspect" || a.IncludeConfig && a.RecoveryCheck || a.DeleteServices && a.Operation != "engine.uninstall" || !v1.EngineOperation(a.Operation) || len(a.IdempotencyKey) < 1 || len(a.IdempotencyKey) > 128 || !a.Confirm || a.DraftVersion < 0 {
		return scheduler.Task{}, proxy.ErrInvalid
	}
	// Verification evidence is not a new idempotency intent. A lost response
	// can be retried after the original commit has advanced the target.
	snapshot := a.ImpactSnapshot
	a.ImpactSnapshot = ""
	requestJSON, _ := json.Marshal(a)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return scheduler.Task{}, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `UPDATE nodes SET state=state WHERE id=? OR id=(SELECT node_id FROM engines WHERE id=?)`, node, id); err != nil {
		return scheduler.Task{}, err
	}
	var appliedMode string
	if id != "" {
		if err = tx.QueryRowContext(ctx, `SELECT node_id,name,outbound_ip_mode FROM engines WHERE id=?`, id).Scan(&node, &name, &appliedMode); errors.Is(err, sql.ErrNoRows) {
			return scheduler.Task{}, auth.ErrNotFound
		} else if err != nil {
			return scheduler.Task{}, err
		}
	}
	if err = engineAccess(ctx, tx, actor, node, true); err != nil {
		return scheduler.Task{}, err
	}
	if a.SingboxMetering != nil && (name != "sing-box" || a.Operation != "engine.install" && a.Operation != "engine.apply") {
		return scheduler.Task{}, proxy.ErrInvalid
	}
	if a.Operation == "engine.install" || a.Operation == "engine.upgrade" || a.Operation == "engine.uninstall" || a.SingboxMetering != nil {
		var role string
		if err = tx.QueryRowContext(ctx, `SELECT role FROM users WHERE id=?`, actor).Scan(&role); err != nil {
			return scheduler.Task{}, err
		}
		if role != "admin" {
			return scheduler.Task{}, proxy.ErrForbidden
		}
	}
	var state, osName, profile string
	var platform v1.EnginePlatform
	var capable, ssCapable, ssInbound, proxyCapable bool
	var downloadProxy string
	if err = tx.QueryRowContext(ctx, `SELECT state,coalesce(os,''),coalesce(arch,''),engine_musl,(engine_capable=1 AND agent_management_connected=1),engine_profile,ss_outbound_capable,ss_inbound_capable,agent_update_proxy,engine_download_proxy_capable FROM nodes WHERE id=?`, node).Scan(&state, &osName, &platform.Arch, &platform.Musl, &capable, &profile, &ssCapable, &ssInbound, &downloadProxy, &proxyCapable); errors.Is(err, sql.ErrNoRows) {
		return scheduler.Task{}, auth.ErrNotFound
	} else if err != nil {
		return scheduler.Task{}, err
	}
	if id == "" {
		id = auth.Random()
		_, err = tx.ExecContext(ctx, `INSERT INTO engines(id,node_id,name,ownership,status) VALUES(?,?,?,'managed','not_installed') ON CONFLICT(node_id,name) DO NOTHING`, id, node, name)
		if err != nil {
			return scheduler.Task{}, err
		}
		if err = tx.QueryRowContext(ctx, `SELECT id FROM engines WHERE node_id=? AND name=?`, node, name).Scan(&id); err != nil {
			return scheduler.Task{}, err
		}
	}
	// The same request key is only reusable for the exact same resource and intent.
	// request_json includes the submitted draft version. The separate draft_version
	// records the server's snapshot and can differ for a read-only inspection.
	var previous, previousEngine, previousRequest string
	var priorOperation string
	err = tx.QueryRowContext(ctx, `SELECT t.id,coalesce(o.operation,''),coalesce(o.engine_id,''),coalesce(o.request_json,'')
		FROM tasks t LEFT JOIN engine_operations o ON o.task_id=t.id WHERE t.node_id=? AND t.idempotency_key=?`, node, a.IdempotencyKey).Scan(&previous, &priorOperation, &previousEngine, &previousRequest)
	if err == nil {
		if previousEngine != id || previousRequest != string(requestJSON) || priorOperation != a.Operation {
			return scheduler.Task{}, proxy.ErrConflict
		}
		tx.Rollback()
		return s.Task(ctx, previous)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return scheduler.Task{}, err
	}
	e, err := scanEngine(tx.QueryRowContext(ctx, `SELECT `+engineColumns+` FROM engines e LEFT JOIN engine_drafts d ON d.engine_id=e.id WHERE e.id=?`, id))
	if err != nil {
		return scheduler.Task{}, err
	}
	if e.Ownership != "managed" {
		return scheduler.Task{}, proxy.ErrConflict
	}
	if state != "online" || !capable || osName != "linux" {
		return scheduler.Task{}, proxy.ErrUnavailable
	}
	if err = checkEngineProfile(profile, name, a.Operation); err != nil {
		return scheduler.Task{}, err
	}
	var restoreExists, restorePending, draftNeedsReview bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM subscription_restore_engines WHERE engine_id=?),EXISTS(SELECT 1 FROM subscription_restore_engines WHERE engine_id=? AND state!='matched'),EXISTS(SELECT 1 FROM subscription_restore_engines WHERE engine_id=? AND draft_needs_review=1)`, id, id, id).Scan(&restoreExists, &restorePending, &draftNeedsReview); err != nil {
		return scheduler.Task{}, err
	}
	if e.ReenrollmentCheck != "" && a.Operation == "engine.inspect" {
		if a.IncludeConfig {
			return scheduler.Task{}, proxy.ErrConflict
		}
		a.RecoveryCheck = true
	}
	if a.IncludeConfig && e.ObservedRevision > 0 {
		target, err := s.readTarget(ctx, tx, id)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return scheduler.Task{}, err
		}
		if err == nil && target.Revision == e.ObservedRevision && target.Command.UsesSharedUsers() {
			return scheduler.Task{}, proxy.ErrConfigSharedUsers
		}
	}
	if a.RecoveryCheck && !restoreExists {
		return scheduler.Task{}, proxy.ErrInvalid
	}
	if restorePending && a.Operation != "engine.inspect" {
		return scheduler.Task{}, proxy.ErrConflict
	}
	if draftNeedsReview && a.Operation == "engine.apply" {
		return scheduler.Task{}, proxy.ErrConflict
	}
	var active bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM engine_operations o JOIN tasks t ON t.id=o.task_id WHERE o.engine_id=? AND (o.active=1 OR t.state='queued'))`, id).Scan(&active); err != nil {
		return scheduler.Task{}, err
	}
	if active {
		return scheduler.Task{}, proxy.ErrEngineTaskActive
	}
	if a.Operation != "engine.install" && a.Operation != "engine.inspect" && (e.Status == "not_installed" || e.Status == "unknown" || e.Status == "degraded") {
		return scheduler.Task{}, proxy.ErrConflict
	}
	if a.Operation == "engine.install" && e.Status != "not_installed" {
		return scheduler.Task{}, proxy.ErrConflict
	}
	if a.Operation == "engine.uninstall" && a.DraftVersion != e.Draft.Version {
		return scheduler.Task{}, proxy.ErrEngineDraftChanged
	}
	if a.Operation != "engine.apply" && a.Operation != "engine.inspect" && a.Operation != "engine.start" && a.Operation != "engine.stop" {
		var pending bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM engine_targets WHERE engine_id=? AND revision>?)`, id, e.ObservedRevision).Scan(&pending); err != nil {
			return scheduler.Task{}, err
		}
		if pending {
			return scheduler.Task{}, proxy.ErrEngineTargetPending
		}
	}
	// start and upgrade persist the currently applied command, even when the
	// latest published target has not yet replaced it.
	if appliedMode != "" && !e.OutboundIPModeCapable && (a.Operation == "engine.start" || a.Operation == "engine.upgrade") {
		return scheduler.Task{}, proxy.ErrOutboundIPModeUnavailable
	}
	// Replacing or removing a published range still requires a runtime that
	// understands and can clean up its packet forwarding policy.
	if !e.HoppingCapable && (a.Operation == "engine.apply" || a.Operation == "engine.start" || a.Operation == "engine.upgrade" || a.Operation == "engine.uninstall") {
		var reserved bool
		if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM engine_hopping_reservations WHERE engine_id=?)", id).Scan(&reserved); err != nil {
			return scheduler.Task{}, err
		}
		if reserved {
			return scheduler.Task{}, proxy.ErrHoppingUnavailable
		}
	}
	version, digest, err := s.resolveEngineCommandVersion(e, a, platform)
	if err != nil {
		return scheduler.Task{}, err
	}
	cmd := v1.EngineCommand{IncludeConfig: a.IncludeConfig, RecoveryCheck: a.RecoveryCheck, Name: name, Version: version, ReleaseSHA256: digest, Revision: uint64(e.DesiredRevision + 1), RunIntent: e.RunIntent, AllowUnreachable: a.AllowUnreachable, Services: []*v1.EngineService{}}
	if digest != "" && downloadProxy != "" {
		if !proxyCapable || !v1.ValidUpdateProxy(downloadProxy) {
			return scheduler.Task{}, proxy.ErrUnavailable
		}
		cmd.ReleaseProxy = downloadProxy
	}
	if name == "sing-box" && a.Operation != "engine.stop" && a.Operation != "engine.inspect" {
		var settling bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM singbox_admission WHERE engine_id=? AND phase IN ('apply','inspect'))`, id).Scan(&settling); err != nil {
			return scheduler.Task{}, err
		}
		if settling {
			return scheduler.Task{}, proxy.ErrSingboxAdmissionPending
		}
	}
	if name == "sing-box" && (e.SingboxMetering || a.SingboxMetering != nil) {
		if err = guardSingboxEngineAction(ctx, tx, e, a, profile); err != nil {
			return scheduler.Task{}, err
		}
		if a.Operation == "engine.install" || a.Operation == "engine.apply" {
			cmd.SingboxMetering = e.SingboxMetering
			if a.SingboxMetering != nil {
				cmd.SingboxMetering = *a.SingboxMetering
			}
		}
	}
	if a.Operation == "engine.start" {
		if err = s.engineQuotaState(ctx, tx, &e); err != nil {
			return scheduler.Task{}, err
		}
		if e.QuotaPaused {
			return scheduler.Task{}, proxy.ErrQuotaPaused
		}
		cmd.RunIntent = "running"
	}
	if a.Operation == "engine.stop" {
		cmd.RunIntent = "stopped"
	}
	credentials := map[string]engineCredential{}
	var encrypted string
	if err = tx.QueryRowContext(ctx, `SELECT encrypted FROM engine_credentials WHERE engine_id=?`, id).Scan(&encrypted); err == nil {
		b, err := s.openEngine(id, encrypted)
		if err != nil {
			return scheduler.Task{}, err
		}
		if err = json.Unmarshal(b, &credentials); err != nil {
			return scheduler.Task{}, err
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return scheduler.Task{}, err
	}
	if a.Operation != "engine.apply" && (a.RestorePrevious || a.RotateServiceID != "") {
		return scheduler.Task{}, proxy.ErrInvalid
	}
	if a.Operation == "engine.apply" {
		if e.Draft.Version != a.DraftVersion {
			return scheduler.Task{}, proxy.ErrEngineDraftChanged
		}
		if len(snapshot) != 64 {
			return scheduler.Task{}, proxy.ErrConflict
		}
		review, err := s.relayImpactsTx(ctx, tx, actor, e, a.RotateServiceID, a.RestorePrevious)
		if err != nil {
			return scheduler.Task{}, err
		}
		if review.Snapshot != snapshot {
			return scheduler.Task{}, proxy.ErrConflict
		}
		if a.RestorePrevious {
			restored, err := previousEngineDraft(ctx, tx, id)
			if err != nil {
				return scheduler.Task{}, err
			}
			// Restore only services still present; deleted or credential-less identities cannot resurrect.
			present := map[string]bool{}
			for _, service := range e.Draft.Services {
				present[service.ID] = true
			}
			for _, service := range restored.Services {
				if !present[service.ID] {
					return scheduler.Task{}, proxy.ErrConflict
				}
			}
			e.Draft.Services = restored.Services
			e.Draft.Routing = restored.Routing
			e.Draft.OutboundIPMode = restored.OutboundIPMode
		}
		if e.Draft.OutboundIPMode == v1.OutboundIPv4Only && !e.OutboundIPModeCapable {
			return scheduler.Task{}, proxy.ErrOutboundIPModeUnavailable
		}
		if err = s.resolveOutbounds(ctx, tx, e.Draft, &cmd); err != nil {
			return scheduler.Task{}, err
		}
		if requiresShadowsocks(cmd) && !ssCapable {
			return scheduler.Task{}, proxy.ErrShadowsocksUnavailable
		}
		rotated := a.RotateServiceID == ""

		if err = proxy.ValidateDraft(name, e.Draft); err != nil {
			return scheduler.Task{}, err
		}
		for i, v := range e.Draft.Services {
			if v.PendingDelete {
				continue
			}
			if name == "sing-box" && v.SharedUsers && !cmd.SingboxMetering {
				if v.Enabled {
					return scheduler.Task{}, proxy.ErrConflict
				}
				// Keep the disabled shared slot in the Panel's port reservations.
				// It has no native listener or service-wide fallback credential.
				continue
			}
			cred := credentials[v.ID]
			var shortIDs []string
			if v.PresetID != "" {
				p, err := scanPreset(tx.QueryRowContext(ctx, `SELECT id,config_json,created_at FROM protocol_presets WHERE id=?`, v.PresetID))
				if err != nil {
					return scheduler.Task{}, err
				}
				if proxy.PresetReferenceIssue(name, p.Config) != "" {
					return scheduler.Task{}, proxy.ErrPresetUnsupported
				}
				shortIDs = p.Config.ShortIDs
				v = proxy.ResolvePreset(v, p.Config)
				if err = proxy.ValidatePresetCertificate(p.Config, v); err != nil {
					return scheduler.Task{}, err
				}
				e.Draft.Services[i] = v
			}
			if v.ID == a.RotateServiceID {
				if name == "realm" || v.SharedUsers {
					return scheduler.Task{}, proxy.ErrInvalid
				}
				cred = engineCredential{}
				rotated = true
			}
			if v.Protocol == "udp" && !e.RealmUDPCapable {
				return scheduler.Task{}, proxy.ErrRealmUDPUnavailable
			}
			if v1.IsQUICInbound(v.Protocol) {
				if v.Protocol == "tuic" && !e.TUICCapable || v.Protocol == "hysteria2" && !e.Hysteria2Capable {
					return scheduler.Task{}, proxy.ErrQUICUnavailable
				}
				if v.SharedUsers {
					// The listener keeps only the service-wide obfuscation
					// secret. Member logins are generated separately.
					if cred.Protocol != v.Protocol {
						cred = engineCredential{Protocol: v.Protocol}
					}
				} else {
					cred, err = quicCredential(v.Protocol, cred)
				}
			} else if v1.IsPlainProxyInbound(v.Protocol) {
				if !e.SupportsPlainProxyInbound(v.Protocol) {
					return scheduler.Task{}, proxy.ErrPlainProxyInboundUnavailable
				}
				if cred.Protocol != v.Protocol || cred.Username == "" || cred.Password == "" {
					cred = engineCredential{Protocol: v.Protocol, Username: v.ID, Password: auth.Random()}
				}
			} else if v.Protocol == "shadowsocks" {
				if !ssInbound {
					return scheduler.Task{}, proxy.ErrShadowsocksInboundUnavailable
				}
				cred, err = shadowsocksCredential(v.Method, cred)
			} else if name != "realm" && cred.PrivateKey == "" {
				cred, err = newEngineCredential(shortIDs)
			}
			if err != nil {
				return scheduler.Task{}, err
			}
			if len(shortIDs) > 0 {
				cred.ShortIDs = shortIDs
			}
			if v.SharedUsers {
				if name == "xray" && (!e.SharedUsersCapable || !v1.EngineVersionSupported("xray", e.Version)) ||
					name == "sing-box" && (!cmd.SingboxMetering || !e.SingboxUsersCapable || !v1.SingboxSharedServiceSupported(v.Protocol, v.Method)) {
					return scheduler.Task{}, proxy.ErrUnavailable
				}
				cred.UUID, cred.Username = "", ""
				if v.Protocol != "shadowsocks" || v1.ShadowsocksKeySize(v.Method) <= 0 {
					cred.Password = ""
				}
			}
			// The obfuscation secret belongs to the listener, including when
			// authentication is per user. Retain it across ordinary edits.
			if (v.Masquerade != "" || v.Obfs != "") && !e.Hysteria2OptionsCapable {
				return scheduler.Task{}, proxy.ErrHysteria2OptionsUnavailable
			}
			if v.Obfs == "" {
				cred.ObfsPassword = ""
			} else if cred.ObfsPassword == "" {
				cred.ObfsPassword = auth.Random()
			}
			credentials[v.ID] = cred
			service := &v1.EngineService{SharedUsers: v.SharedUsers, CertificateID: v.CertificateID, Protocol: v.Protocol, Method: v.Method, Username: cred.Username, Password: cred.Password, ID: v.ID, Name: v.Name, Enabled: v.Enabled, ListenHost: v.ListenHost, ListenPort: uint64(v.ListenPort), TargetHost: v.TargetHost, TargetPort: uint64(v.TargetPort), ServerName: v.ServerName, Uuid: cred.UUID, PrivateKey: cred.PrivateKey, ShortIds: append([]string{}, cred.ShortIDs...)}
			service.Masquerade, service.MasqueradeUrl = v.Masquerade, v.MasqueradeURL
			service.MasqueradeTitle, service.MasqueradeBody = v.MasqueradeTitle, v.MasqueradeBody
			service.Obfs, service.ObfsPassword = v.Obfs, cred.ObfsPassword
			if v.HoppingPorts != "" {
				if !e.HoppingCapable {
					return scheduler.Task{}, proxy.ErrHoppingUnavailable
				}
				service.HoppingPorts, err = localHoppingPorts(ctx, tx, node, v)
				if err != nil {
					return scheduler.Task{}, err
				}
			}
			if v.CertificateSource == "panel" {
				if err = bindPanelCertificate(ctx, tx, e, v, service); err != nil {
					return scheduler.Task{}, err
				}
			}
			cmd.Services = append(cmd.Services, service)
		}
		if err = proxy.ValidateDraft(name, e.Draft); err != nil {
			return scheduler.Task{}, err
		}
		if !rotated {
			return scheduler.Task{}, proxy.ErrInvalid
		}
	}
	if a.Operation == "engine.apply" {
		target := engineTarget{ID: id, Node: node, Actor: actor, Revision: int64(cmd.Revision), Command: cmd, Draft: e.Draft, Credentials: credentials}
		target.Draft.Services = []proxy.Service{}
		for _, v := range e.Draft.Services {
			if !v.PendingDelete {
				target.Draft.Services = append(target.Draft.Services, v)
			}
		}
		previous, readErr := s.readTarget(ctx, tx, id)
		if readErr != nil && !errors.Is(readErr, sql.ErrNoRows) {
			return scheduler.Task{}, readErr
		}
		if name == "realm" {
			if err = protectRelayRules(ctx, tx, id, target.Draft); err != nil {
				return scheduler.Task{}, err
			}
		}
		if err = s.lockPublicEndpoints(ctx, tx, target.Draft.Services); err != nil {
			return scheduler.Task{}, err
		}
		if err = protectRelayPublicEndpoints(ctx, tx, id, target.Draft); err != nil {
			return scheduler.Task{}, err
		}
		// Public endpoints are Panel metadata, absent from the wire command.
		// Only skip dispatch when the same target is already confirmed healthy.
		if !a.RestorePrevious && a.RotateServiceID == "" && readErr == nil && previous.Error == "" && previous.Revision <= e.ObservedRevision && canonicalCommand(previous.Command) == canonicalCommand(cmd) {
			if err = checkHoppingPorts(ctx, tx, node, id, target.Draft.Services, &cmd); err != nil {
				return scheduler.Task{}, err
			}
			if err = checkUDPPublicEndpoints(ctx, tx, id, target.Draft); err != nil {
				return scheduler.Task{}, err
			}
			previous.Draft = target.Draft
			if err = s.updatePublicSnapshot(ctx, tx, previous, actor); err != nil {
				return scheduler.Task{}, err
			}
			if err = audit(ctx, tx, actor, "engine.metadata.apply", "engine", id); err != nil {
				return scheduler.Task{}, err
			}
			return scheduler.Task{}, s.commitChanges(tx, realtime.Change{Kind: "node", NodeID: node}, realtime.Change{Kind: "engines", NodeID: node, EngineID: id}, certChanged(""))
		}
		if err = checkTargetPorts(ctx, tx, target); err != nil {
			return scheduler.Task{}, err
		}
		if err = reserveTarget(ctx, tx, target); err != nil {
			return scheduler.Task{}, err
		}
		if err = s.writeTarget(ctx, tx, target, false); err != nil {
			return scheduler.Task{}, err
		}
	}
	if a.Operation == "engine.start" || a.Operation == "engine.stop" {
		target, readErr := s.readTarget(ctx, tx, id)
		if readErr != nil && !errors.Is(readErr, sql.ErrNoRows) {
			return scheduler.Task{}, readErr
		}
		if readErr == nil && target.Revision > e.ObservedRevision {
			target.preserveCertificates = true
			target.Command.RunIntent = cmd.RunIntent
			target.Revision = int64(cmd.Revision) + 1
			target.Actor = actor
			if err = s.writeTarget(ctx, tx, target, true); err != nil {
				return scheduler.Task{}, err
			}
		}
	}
	taskID, err := s.queueEngineOperation(ctx, tx, actor, node, id, a, cmd, e.Draft, credentials, requestJSON, true)
	if err != nil {
		return scheduler.Task{}, err
	}
	if digest != "" && platform.UsesMuslAsset(name) {
		if _, err = tx.ExecContext(ctx, `UPDATE engine_operations SET requires_engine_musl=1 WHERE task_id=?`, taskID); err != nil {
			return scheduler.Task{}, err
		}
	}
	changes := []realtime.Change{{Kind: "tasks", NodeID: node, TaskID: taskID}, {Kind: "engines", NodeID: node, EngineID: id}}
	if a.Operation == "engine.apply" {
		changes = append(changes, certChanged(""))
	}
	if err = s.commitChanges(tx, changes...); err != nil {
		return scheduler.Task{}, err
	}
	return s.Task(ctx, taskID)
}

func (s *Store) queueEngineOperation(ctx context.Context, tx *sql.Tx, actor, node, id string, a EngineAction, cmd v1.EngineCommand, draft proxy.Draft, credentials map[string]engineCredential, requestJSON []byte, active bool) (string, error) {
	if err := cmd.Validate(a.Operation); err != nil {
		return "", proxy.ErrInvalid
	}
	needsOptions := cmd.UsesHysteria2Options()
	if a.Operation == "engine.start" || a.Operation == "engine.upgrade" {
		// Lifecycle commands contain no services but reuse the installed
		// listener. A pending replacement may differ from the last apply.
		var capable bool
		err := tx.QueryRowContext(ctx, `SELECT n.hysteria2_options_capable,
			EXISTS(SELECT 1 FROM engine_targets WHERE engine_id=? AND requires_hysteria2_options=1)
			OR coalesce((SELECT o.requires_hysteria2_options FROM engine_operations o JOIN tasks t ON t.id=o.task_id
				WHERE o.engine_id=? AND o.operation='engine.apply' AND `+currentInstallationOperation+` AND t.state='succeeded'
				ORDER BY o.revision DESC LIMIT 1),0)=1
			FROM nodes n WHERE n.id=?`, id, id, node).Scan(&capable, &needsOptions)
		if err != nil {
			return "", err
		}
		if needsOptions && !capable {
			return "", proxy.ErrHysteria2OptionsUnavailable
		}
	}
	requiresSingbox, err := requiresSingboxUserRuntime(ctx, tx, id, cmd)
	if err != nil {
		return "", err
	}
	payload, err := json.Marshal(cmd)
	if err != nil {
		return "", err
	}
	sealed, err := s.sealEngine(id, payload)
	if err != nil {
		return "", err
	}
	creds, err := json.Marshal(credentials)
	if err != nil {
		return "", err
	}
	sealedCreds, err := s.sealEngine(id, creds)
	if err != nil {
		return "", err
	}
	snapshot, err := json.Marshal(draft)
	if err != nil {
		return "", err
	}
	taskID := auth.Random()
	// Inspect commands carry a wire revision for the Agent, but only changing
	// operations reserve a configuration revision and advance the desired state.
	if a.Operation != "engine.inspect" {
		hash := sha256.Sum256(payload)
		if _, err = tx.ExecContext(ctx, `INSERT INTO config_revisions(id,node_id,resource_kind,resource_id,revision,sha256,desired_json,created_by,created_at) VALUES(?,?,'engine',?,?,?,?,?,?)`, auth.Random(), node, id, cmd.Revision, hex.EncodeToString(hash[:]), sealed, actor, now()); err != nil {
			return "", err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE engines SET desired_revision=max(desired_revision,?) WHERE id=?`, cmd.Revision, id); err != nil {
			return "", err
		}
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO tasks(id,node_id,task_type,idempotency_key,revision,state,payload_json,created_at,updated_at,deadline_at,max_attempts) VALUES(?,?,?,?,?,'queued','{}',?,?,?,10)`, taskID, node, a.Operation, a.IdempotencyKey, cmd.Revision, now(), now(), at(time.Now().Add(5*time.Minute))); err != nil {
		return "", err
	}
	exportMetadata := ""
	if a.Operation == "engine.apply" {
		exportMetadata, err = s.publicExportMetadata(engineTarget{ID: id, Node: node, Command: cmd, Draft: draft, Credentials: credentials})
		if err != nil {
			return "", err
		}
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO engine_operations(export_metadata,task_id,engine_id,draft_version,command_encrypted,public_snapshot,credential_encrypted,operation,revision,request_json,requires_outbound_ip_mode,requires_ss_outbound,requires_ss_inbound,requires_hysteria2,requires_hysteria2_options,requires_hopping,requires_tuic,requires_socks5,requires_http,requires_realm_udp,requires_certificate,requires_shared_users,requires_relay_admission,requires_singbox_users,active) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, exportMetadata, taskID, id, draft.Version, sealed, string(snapshot), sealedCreds, a.Operation, cmd.Revision, string(requestJSON), cmd.OutboundIpMode != "", requiresShadowsocks(cmd), requiresSSInbound(cmd), requiresInbound(cmd, "hysteria2"), needsOptions, cmd.UsesHopping(), requiresInbound(cmd, "tuic"), requiresInbound(cmd, "socks5"), requiresInbound(cmd, "http"), requiresInbound(cmd, "udp"), cmd.UsesPanelCertificate(), cmd.Name == "xray" && cmd.UsesSharedUsers(), requiresRelayAdmission(cmd), requiresSingbox, active); err != nil {
		return "", err
	}
	if a.RecoveryCheck {
		if _, err = tx.ExecContext(ctx, `UPDATE engines SET status='unknown',version=NULL,observed_at='',observed_revision=0 WHERE id=? AND EXISTS (SELECT 1 FROM subscription_restore_engines WHERE engine_id=? AND reason!='restore')`, id, id); err != nil {
			return "", err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE subscription_restore_engines SET state='pending',task_id=?,requested_by=?,observed_encrypted='',observed_revision=0 WHERE engine_id=?`, taskID, actor, id); err != nil {
			return "", err
		}
	}
	if err = audit(ctx, tx, actor, a.Operation, "engine", id); err != nil {
		return "", err
	}
	return taskID, nil
}
