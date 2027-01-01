package storage

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/subscription"
	v1 "github.com/vioira/viorka/protocol/v1"
)

// The endpoint contains public transport parameters. A shared landing has no
// service-wide login, including when Realm uses it to verify the serving path.
type sharedEndpoint struct {
	view      subscription.ServiceView
	node      subscription.ClientNode
	listen    proxy.Endpoint
	revision  int64
	serverKey string
}

func selectableSubscriptionService(v subscription.ServiceView) bool {
	if v.Engine == "sing-box" && v.SharedUsers && (v.Reason == "shared_users_unsupported" || v.Reason == "service_disabled" || v.Reason == "restore_verification_required") {
		return false
	}
	return v.Status == "available" || v.SharedUsers && v.EntryType == "direct" && v.Status == "pending"
}

// Callers must check the subscription manager's node export permission first.
func (s *Store) sharedEndpointTx(ctx context.Context, tx *sql.Tx, e subscriptionEngine, serviceID string) (*sharedEndpoint, error) {
	var online, uninstalling bool
	var recovery string
	var review bool
	var engine proxy.Engine
	var err error
	if cache := cachedExportReads(ctx, tx); cache != nil && cache.candidates[e.ID] != nil {
		c := cache.candidates[e.ID]
		if c.engine.NodeID != e.NodeID || !slices.Contains(c.sharedIDs, serviceID) {
			return nil, nil
		}
		engine, online, uninstalling, review, recovery = c.engine, c.online, c.uninstalling, c.review, cache.recovery[e.ID].String
	} else {
		err = tx.QueryRowContext(ctx, `SELECT n.state='online',coalesce(r.state,''),coalesce(r.draft_needs_review,0),
		EXISTS(SELECT 1 FROM engine_operations o WHERE o.engine_id=e.id AND o.operation='engine.uninstall' AND o.active=1)
		FROM shared_user_services k JOIN engines e ON e.id=k.engine_id JOIN nodes n ON n.id=e.node_id
		LEFT JOIN subscription_restore_engines r ON r.engine_id=e.id WHERE k.engine_id=? AND k.service_id=? AND e.node_id=?`, e.ID, serviceID, e.NodeID).Scan(&online, &recovery, &review, &uninstalling)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		engine, err = scanEngine(tx.QueryRowContext(ctx, `SELECT `+engineColumns+` FROM engines e LEFT JOIN engine_drafts d ON d.engine_id=e.id WHERE e.id=?`, e.ID))
		if err != nil {
			return nil, err
		}
	}
	ep := &sharedEndpoint{}
	v := &ep.view
	v.ServiceRef = subscription.ServiceRef{NodeID: e.NodeID, EngineID: e.ID, ServiceID: serviceID}
	v.SharedUsers, v.EntryType, v.NodeName, v.Engine, v.Protocol = true, "direct", e.NodeName, e.Name, "vless"
	v.ExternalConnectivity, v.RuntimeStatus, v.NodeOffline = "unverified", engine.Status, !online
	ep.node = subscription.ClientNode{SharedUsers: true, ServiceRef: v.ServiceRef, Protocol: v.Protocol, Engine: e.Name, EngineVersion: e.Version}
	v.Status, v.Reason = "pending", "service_unpublished"
	match := func(svc proxy.Service) bool { return svc.ID == serviceID && svc.SharedUsers }
	var selected *proxy.Service
	if d := engine.PublishedDraft; d != nil {
		if i := slices.IndexFunc(d.Services, match); i >= 0 {
			selected = &d.Services[i]
		}
	}
	published := selected != nil
	if selected == nil {
		if i := slices.IndexFunc(engine.Draft.Services, match); i >= 0 {
			selected = &engine.Draft.Services[i]
		}
	}
	if selected == nil {
		v.Status, v.Reason = "invalid", "service_removed"
		return ep, nil
	}
	v.ServiceName = selected.Name
	if selected.Protocol != "" {
		v.Protocol, ep.node.Protocol = selected.Protocol, selected.Protocol
	}
	ep.node.Method = selected.Method
	describeSubscriptionFormats(v, ep.node)
	if published {
		v.PublicHost, v.PublicPort = selected.PublicHost, selected.PublicPort
	}
	if selected.PendingDelete {
		v.Status, v.Reason = "invalid", "service_pending_delete"
		return ep, nil
	}
	supported := e.Name == "xray" && v1.EngineVersionSupported("xray", e.Version) && engine.SharedUsersCapable ||
		e.Name == "sing-box" && v1.EngineVersionSupported("sing-box", e.Version) && engine.SingboxUsersCapable && engine.SingboxMetering &&
			v1.SingboxSharedServiceSupported(selected.Protocol, selected.Method)
	switch {
	case uninstalling:
		// Ordinary pending shared endpoints are selectable, even when stopped.
		// Do not enroll new users after the uninstall checked its preconditions.
		v.Status, v.Reason = "unavailable", "engine_uninstalling"
	case recovery != "" && (recovery != "matched" || review):
		v.Reason = "restore_verification_required"
	case e.Name == "sing-box" && !supported:
		v.Reason = "shared_users_unsupported"
	case e.Name == "sing-box" && !selected.Enabled:
		v.Reason = "service_disabled"
	case !online:
		v.Reason = "node_offline"
	case !supported:
		v.Reason = "shared_users_unsupported"
	case !published:
		v.Reason = "service_unpublished"
	case !selected.Enabled:
		v.Reason = "service_disabled"
	case engine.RunIntent != "running":
		v.Reason = "engine_stopped"
	case engine.SyncState == "failed":
		v.Reason = "engine_sync_failed"
	case engine.SyncState != "synced":
		v.Reason = "engine_sync_pending"
	case engine.ObservedRevision != engine.PublishedRevision:
		v.Reason = "engine_revision_mismatch"
	case engine.Status != "running":
		v.Reason = "engine_not_running"
	case v.PublicHost == "" || v.PublicPort == 0:
		v.Reason = "public_endpoint_required"
	case !proxy.ValidHost(v.PublicHost) || v.PublicPort < 1 || v.PublicPort > 65535:
		v.Reason = "public_endpoint_invalid"
	default:
		if recovery != "" {
			endpoint, err := confirmedExportEndpoint(ctx, tx, e.ID, serviceID)
			if err != nil {
				return nil, err
			}
			if endpoint.Host != v.PublicHost || endpoint.Port != v.PublicPort {
				v.Reason = "restore_endpoint_confirmation_required"
				return ep, nil
			}
		}
		t, err := s.readTarget(ctx, tx, e.ID)
		if err != nil {
			return nil, err
		}
		for _, wire := range t.Command.Services {
			if wire.ID != serviceID || !wire.SharedUsers || wire.Protocol != selected.Protocol {
				continue
			}
			if !wire.Enabled {
				v.Reason = "listener_disabled"
				return ep, nil
			}
			switch wire.Protocol {
			case "":
				if len(wire.ShortIds) == 0 || wire.ShortIds[0] == "" || wire.PrivateKey == "" {
					v.Reason = "service_credentials_incomplete"
					return ep, nil
				}
				key, err := realityPublicKey(wire.PrivateKey)
				if err != nil {
					v.Reason = "service_credentials_incomplete"
					return ep, nil
				}
				ep.node.PublicKey, ep.node.ShortID = key, wire.ShortIds[0]
			case "hysteria2":
				if wire.Obfs != selected.Obfs || wire.Obfs != "" && !v1.ValidHysteria2ObfsPassword(wire.ObfsPassword) {
					v.Reason = "service_config_mismatch"
					return ep, nil
				}
				ep.node.ObfsPassword = wire.ObfsPassword
			case "shadowsocks":
				if v1.ShadowsocksKeySize(wire.Method) > 0 {
					ep.serverKey = wire.Password
				}
			}
			ep.node.Name = selected.Name
			if selected.HoppingPorts != "" {
				ports, err := localHoppingPorts(ctx, tx, e.NodeID, *selected)
				if err != nil && !errors.Is(err, proxy.ErrHoppingMapping) {
					return nil, err
				}
				if err != nil || ports != wire.HoppingPorts {
					v.Reason = "service_config_mismatch"
					return ep, nil
				}
				ep.node.HoppingPorts, ep.node.HopInterval = selected.HoppingPorts, selected.HopInterval
			}
			ep.node.Host, ep.node.Port, ep.node.ServerName = v.PublicHost, v.PublicPort, wire.ServerName
			ep.listen = proxy.Endpoint{Host: wire.ListenHost, Port: int(wire.ListenPort)}
			ep.revision = engine.ObservedRevision
			v.Status, v.Reason = "available", ""
			return ep, nil
		}
		v.Reason = "service_config_mismatch"
	}
	return ep, nil
}

// Resolve the recipient using the subscription identity already authenticated
// by the bearer or management route. The caller cannot name another member.
func (s *Store) personalSharedNode(ctx context.Context, tx *sql.Tx, subID string, ep *sharedEndpoint) (subscription.ServiceView, *subscription.ClientNode, error) {
	v := ep.view
	var grantID, member, sealed, lastError string
	var version, credentialVersion, observed, revision int64
	var disabled, desired, present, restore bool
	err := tx.QueryRowContext(ctx, `SELECT s.user_id,coalesce(u.disabled,0),coalesce(g.id,''),coalesce(g.version,0),coalesce(g.credential_version,0),coalesce(g.observed_version,0),coalesce(g.observed_revision,0),
		coalesce(g.desired_present,0),coalesce(g.observed_present,0),coalesce(g.restore_pending,0),coalesce(g.credential_encrypted,''),coalesce(g.last_error,''),
		coalesce((SELECT max(c.sampled_at) FROM shared_grant_quota_cursors c WHERE c.grant_id=g.id AND c.version=g.version AND c.user_id=s.user_id AND g.restore_pending=0),'')
	FROM subscriptions s LEFT JOIN users u ON u.id=s.user_id
	LEFT JOIN shared_user_grants g ON g.user_id=s.user_id AND g.engine_id=? AND g.service_id=? AND g.linked=1
	WHERE s.id=?`, v.EngineID, v.ServiceID, subID).Scan(&member, &disabled, &grantID, &version, &credentialVersion, &observed, &revision, &desired, &present, &restore, &sealed, &lastError, &v.MeterSampledAt)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return v, nil, err
	}
	v.GrantVersion = version
	if disabled && v.Status != "invalid" {
		v.Status, v.Reason = "unavailable", grantSuspended
		return v, nil, nil
	}
	if v.Status != "available" {
		return v, nil, nil
	}
	v.Status = "pending"
	switch {
	case member == "" || grantID == "":
		v.Reason = "grant_pending"
		return v, nil, nil
	case restore:
		v.Reason = "restore_verification_required"
		return v, nil, nil
	}

	clock := time.Now().UTC()
	if v.Engine == "sing-box" {
		if v.MeterSampledAt, err = singboxGrantMeterSample(ctx, tx, grantID, uint64(credentialVersion), uint64(version), uint64(ep.revision)); err != nil {
			return v, nil, err
		}
	}
	quotaReason, err := grantQuotaReason(ctx, tx, grantID, member, clock, true)
	if err != nil {
		return v, nil, err
	}
	switch {
	case quotaReason == grantSuspended:
		v.Status, v.Reason = "unavailable", grantSuspended
	case lastError != "" && lastError != "grant_pending":
		v.Reason = "grant_failed"
	case !desired && quotaReason == grantMeterStale:
		v.Reason = grantMeterStale
	case !desired || lastError == "grant_pending" || version != observed || !present || revision != ep.revision:
		v.Reason = "grant_pending"
	case quotaReason != "":
		v.Reason = quotaReason
	case v.Engine == "sing-box" && v.MeterSampledAt < at(clock.Add(-quotaMeterMaxAge)):
		v.Reason = grantMeterStale
	default:
		node := ep.node
		if v.Engine == "sing-box" {
			credential, err := s.openSingboxGrantCredential(grantID, sealed)
			if err != nil {
				return v, nil, err
			}
			node.UUID, node.Username, node.Password = credential.UUID, credential.Username, credential.Password
			if ep.serverKey != "" {
				node.Password = ep.serverKey + ":" + credential.Password
			}
		} else {
			key, err := s.openEngine("shared-grant:"+grantID, sealed)
			if err != nil {
				return v, nil, err
			}
			node.UUID = string(key)
		}
		if !node.ValidConnection() {
			v.Status, v.Reason = "unavailable", "grant_credentials_incomplete"
			return v, nil, nil
		}
		v.Status, v.Reason = "available", ""
		return v, &node, nil
	}
	return v, nil, nil
}
