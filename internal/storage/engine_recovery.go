package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/netip"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	v1 "github.com/vioira/viorka/protocol/v1"
)

// recoverEngines runs inside enrollment's transaction. Existing ownership is
// never transferred, and retries cannot overwrite drafts or effective secrets.
func (s *Store) recoverEngines(ctx context.Context, tx *sql.Tx, node string, items []*v1.EngineRecovery) error {
	var actor string
	if len(items) == 0 {
		return nil
	}
	if err := tx.QueryRowContext(ctx, `SELECT created_by FROM nodes WHERE id=?`, node).Scan(&actor); err != nil {
		return err
	}
	return s.restoreManagedEngines(ctx, tx, node, actor, items)
}

func (s *Store) restoreManagedEngines(ctx context.Context, tx *sql.Tx, node, actor string, items []*v1.EngineRecovery) error {
	if err := v1.ValidateEngineRecovery(items); err != nil {
		return auth.ErrInvalid
	}
	type recoveredDraft struct {
		engineID          string
		draft             proxy.Draft
		adjustPublicPorts bool
	}
	drafts := make([]recoveredDraft, 0, len(items))
	for _, item := range items {
		c := *item.Command
		c.OutboundIpMode = canonicalOutboundIPMode(c.OutboundIpMode)
		var owner, name string
		err := tx.QueryRowContext(ctx, `SELECT node_id,name FROM engines WHERE id=?`, item.EngineID).Scan(&owner, &name)
		if err == nil {
			if owner != node || name != c.Name {
				return proxy.ErrConflict
			}
			continue
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		var occupied bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM engines WHERE node_id=? AND name=?)`, node, c.Name).Scan(&occupied); err != nil {
			return err
		}
		if occupied {
			return proxy.ErrConflict
		}
		d := proxy.Draft{Version: 1, OutboundIPMode: c.OutboundIpMode, Services: []proxy.Service{}, UpdatedBy: actor, UpdatedAt: now()}
		credentials := map[string]engineCredential{}
		for _, service := range c.Services {
			d.Services = append(d.Services, proxy.Service{SharedUsers: service.SharedUsers, CertificateSource: service.CertificateSource, CertificateID: service.CertificateID, Protocol: service.Protocol, Method: service.Method, ID: service.ID, Name: service.Name, Enabled: service.Enabled, ListenHost: service.ListenHost, ListenPort: int(service.ListenPort), TargetHost: service.TargetHost, TargetPort: int(service.TargetPort), ServerName: service.ServerName})
			if c.Name != "realm" {
				credentials[service.ID] = engineCredential{Protocol: service.Protocol, Username: service.Username, Password: service.Password, UUID: service.Uuid, PrivateKey: service.PrivateKey, ShortIDs: service.ShortIds}
			}
		}
		if c.Routing != nil {
			raw, err := json.Marshal(c.Routing)
			if err != nil {
				return err
			}
			if err = json.Unmarshal(raw, &d.Routing); err != nil {
				return err
			}
			// Recovery creates independent outbound records: it must not overwrite
			// shared credentials or implicitly grant access to another node's exits.
			mapping := map[string]string{}
			for _, outbound := range c.Outbounds {
				raw, err = json.Marshal(outbound)
				if err != nil {
					return err
				}
				var config proxy.OutboundConfig
				if err = json.Unmarshal(raw, &config); err != nil {
					return err
				}
				old := config.ID
				config.ID = auth.Random()
				mapping[old] = config.ID
				var nameTaken bool
				if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM outbound_configs WHERE name=?)`, config.Name).Scan(&nameTaken); err != nil {
					return err
				}
				if nameTaken {
					suffix := "-" + config.ID[:12]
					for len(config.Name)+len(suffix) > 128 {
						_, width := utf8.DecodeLastRuneInString(config.Name)
						config.Name = config.Name[:len(config.Name)-width]
					}
					config.Name += suffix
				}
				if err = config.Validate(); err != nil {
					return proxy.ErrInvalid
				}
				raw, err = json.Marshal(config)
				if err != nil {
					return err
				}
				encrypted, err := s.sealEngine("outbound:"+config.ID, raw)
				if err != nil {
					return err
				}
				if _, err = tx.ExecContext(ctx, `INSERT INTO outbound_configs(id,name,version,config_encrypted,created_at) VALUES(?,?,1,?,?)`, config.ID, config.Name, encrypted, now()); err != nil {
					return err
				}
			}
			for i, id := range d.Routing.OutboundIds {
				d.Routing.OutboundIds[i] = mapping[id]
			}
			if id, ok := mapping[d.Routing.Final]; ok {
				d.Routing.Final = id
			}
			for _, rule := range d.Routing.Rules {
				if id, ok := mapping[rule.Outbound]; ok {
					rule.Outbound = id
				}
			}
		}
		if item.EndpointBackup != nil {
			// A matched Agent backup is a complete snapshot. A missing entry
			// means that the published endpoint was explicitly cleared.
			for i := range d.Services {
				service := &d.Services[i]
				for _, ep := range item.EndpointBackup.Endpoints {
					if ep.ServiceID == service.ID {
						service.PublicHost, service.PublicPort = ep.Host, int(ep.Port)
						service.HoppingPorts, service.HopInterval = ep.HoppingPorts, int(ep.HopInterval)
						break
					}
				}
			}
		}
		archived, err := s.restoreEngineMetadata(ctx, tx, item.EngineID, c, &d)
		if err != nil {
			return err
		}
		target := engineTarget{recovered: true, ID: item.EngineID, Node: node, Actor: actor, Revision: int64(c.Revision), Command: c, Draft: d, Credentials: credentials}
		if err = checkTargetPorts(ctx, tx, target); err != nil {
			return err
		}
		status := item.Status
		if item.Unconfigured {
			status = "installed"
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO engines(id,node_id,name,version,ownership,status,run_intent,desired_revision,observed_revision,observed_at,singbox_metering,outbound_ip_mode) VALUES(?,?,?,?,'managed',?,?,?,?,?,?,?)`, item.EngineID, node, c.Name, c.Version, status, c.RunIntent, c.Revision, c.Revision, now(), c.SingboxMetering, c.OutboundIpMode); err != nil {
			return err
		}
		drafts = append(drafts, recoveredDraft{engineID: item.EngineID, draft: d, adjustPublicPorts: item.EndpointBackup != nil && !archived && len(d.Services) > 1})
		raw, err := json.Marshal(credentials)
		if err != nil {
			return err
		}
		encrypted, err := s.sealEngine(item.EngineID, raw)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO engine_credentials(engine_id,encrypted) VALUES(?,?)`, item.EngineID, encrypted); err != nil {
			return err
		}
		if !item.Unconfigured {
			if err = s.writeTarget(ctx, tx, target, true); err != nil {
				return err
			}
			if err = reserveTarget(ctx, tx, target); err != nil {
				return err
			}
			// A recovered installation can have customers created after the
			// backup, even when the engine itself is missing from the Panel.
			if c.Name == "sing-box" && c.UsesSharedUsers() {
				if _, err = tx.ExecContext(ctx, `INSERT INTO subscription_restore_engines(engine_id,restored_at,state,observed_revision,requested_by) VALUES(?,?,'mismatch',?,?)`, item.EngineID, now(), c.Revision, actor); err != nil {
					return err
				}
			}
			if c.Name == "xray" && c.UsesSharedUsers() {
				if _, err = tx.ExecContext(ctx, `INSERT INTO subscription_restore_engines(engine_id,restored_at,state,observed_revision,requested_by) VALUES(?,?,'matched',?,?)`, item.EngineID, now(), c.Revision, actor); err != nil {
					return err
				}
				if err = restartSharedRecoveryScan(ctx, tx, item.EngineID, time.Time{}); err != nil {
					return err
				}
			}
		}
		if err = audit(ctx, tx, actor, "engine.recover", "engine", item.EngineID); err != nil {
			return err
		}
	}
	// Every recovered target is recorded before checking draft suggestions, so
	// enrollment order cannot hide an explicit endpoint in another snapshot.
	for _, record := range drafts {
		d := record.draft
		if record.adjustPublicPorts {
			services, err := recoverDraftPublicPorts(ctx, tx, node, record.engineID, d.Services)
			if err != nil {
				return err
			}
			d.Services = services
		}
		services, err := json.Marshal(d.Services)
		if err != nil {
			return err
		}
		routing, err := json.Marshal(d.Routing)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO engine_drafts(engine_id,version,services_json,routing_json,outbound_ip_mode,updated_by,updated_at) VALUES(?,1,?,?,?,?,?)`, record.engineID, string(services), string(routing), d.OutboundIPMode, actor, d.UpdatedAt); err != nil {
			return err
		}
	}
	return nil
}

// Suggest the listener port for a duplicated direct TCP endpoint. Keep the
// backed-up published endpoint until the operator reviews the recovered draft.
func recoverDraftPublicPorts(ctx context.Context, tx *sql.Tx, node, engine string, published []proxy.Service) ([]proxy.Service, error) {
	endpoints := make(map[netip.AddrPort][]int)
	for i, service := range published {
		addr, err := netip.ParseAddr(service.PublicHost)
		if err == nil && service.PublicPort != 0 && v1.InboundNetwork(service.Protocol) == "tcp" {
			key := netip.AddrPortFrom(addr.Unmap(), uint16(service.PublicPort))
			endpoints[key] = append(endpoints[key], i)
		}
	}
	draft := slices.Clone(published)
	for endpoint, services := range endpoints {
		addr, original := endpoint.Addr(), int(endpoint.Port())
		if len(services) != 2 || !v1.PublicAddress(addr.String(), addr.Is4()) {
			continue
		}
		anchor, other := published[services[0]], published[services[1]]
		otherIndex := services[1]
		if other.ListenPort == original {
			anchor, other, otherIndex = other, anchor, services[0]
		}
		if anchor.ListenPort != original || other.ListenPort == original || !anchor.Enabled || !other.Enabled ||
			!proxy.PortsConflict(anchor.ListenHost, original, addr.String(), original) ||
			!proxy.PortsConflict(other.ListenHost, other.ListenPort, addr.String(), other.ListenPort) {
			continue
		}
		if _, occupied := endpoints[netip.AddrPortFrom(addr, uint16(other.ListenPort))]; occupied {
			continue
		}
		var kind, known string
		family := 6
		if addr.Is4() {
			family = 4
		}
		if err := tx.QueryRowContext(ctx, `SELECT n.kind,coalesce((SELECT address FROM node_public_addresses WHERE node_id=n.id AND family=? AND unavailable=0),'') FROM nodes n WHERE n.id=?`, family, node).Scan(&kind, &known); err != nil {
			return nil, err
		}
		if kind != "vps" || known != "" && canonicalRelayHost(known) != addr.String() {
			continue
		}
		var reserved bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(
 SELECT 1 FROM port_allocations WHERE transport='tcp' AND state!='inactive' AND lower(public_host)=? AND public_port IN (?,?)
 UNION ALL SELECT 1 FROM relay_public_bindings WHERE transport='tcp' AND host=? AND port IN (?,?)
 UNION ALL SELECT 1 FROM engines e JOIN engine_targets t ON t.engine_id=e.id CROSS JOIN json_each(t.public_snapshot,'$.services') v
 WHERE e.node_id=? AND e.id!=? AND coalesce(json_extract(v.value,'$.protocol'),'') NOT IN ('hysteria2','tuic','udp') AND lower(json_extract(v.value,'$.public_host'))=? AND CAST(json_extract(v.value,'$.public_port') AS INTEGER) IN (?,?))`,
			addr.String(), original, other.ListenPort, addr.String(), original, other.ListenPort, node, engine, addr.String(), original, other.ListenPort).Scan(&reserved); err != nil {
			return nil, err
		}
		if !reserved {
			draft[otherIndex].PublicPort = other.ListenPort
		}
	}
	return draft, nil
}
