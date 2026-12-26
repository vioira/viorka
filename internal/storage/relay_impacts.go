package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	"github.com/vioira/viorka/internal/proxy"
)

// Compare effective service values. Names, routing rules and audit metadata
// are never connection identities.
func landingChanges(before, after proxy.Service, rotate bool) []string {
	if after.ID == "" || after.PendingDelete {
		return []string{"deleted"}
	}
	reasons := []string{}
	if before.Enabled != after.Enabled {
		if after.Enabled {
			reasons = append(reasons, "enabled")
		} else {
			reasons = append(reasons, "disabled")
		}
	}
	if before.ListenHost != after.ListenHost || before.ListenPort != after.ListenPort {
		reasons = append(reasons, "listen")
	}
	if before.PublicHost != after.PublicHost || before.PublicPort != after.PublicPort {
		reasons = append(reasons, "dial")
	}
	if before.Protocol != after.Protocol || before.PresetID != after.PresetID {
		reasons = append(reasons, "protocol")
	}
	switch after.Protocol {
	case "socks5", "http", "shadowsocks":
	case "tuic", "hysteria2":
		if before.CertificateSource != after.CertificateSource || before.CertificateID != after.CertificateID || before.ServerName != after.ServerName {
			reasons = append(reasons, "handshake")
		}
	default:
		if before.TargetHost != after.TargetHost || before.TargetPort != after.TargetPort || before.ServerName != after.ServerName {
			reasons = append(reasons, "handshake")
		}
	}
	if rotate || before.Obfs != after.Obfs || before.SharedUsers != after.SharedUsers || before.Method != after.Method {
		reasons = append(reasons, "credentials")
	}
	return reasons
}

func (s *Store) RelayImpacts(ctx context.Context, actor, id, rotate string, restore bool) (proxy.RelayImpactReview, error) {
	var empty proxy.RelayImpactReview
	tx, err := s.reader().BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return empty, err
	}
	defer tx.Rollback()
	e, err := scanEngine(tx.QueryRowContext(ctx, `SELECT `+engineColumns+` FROM engines e LEFT JOIN engine_drafts d ON d.engine_id=e.id WHERE e.id=?`, id))
	if err != nil {
		return empty, err
	}
	if err = engineAccess(ctx, tx, actor, e.NodeID, true); err != nil {
		return empty, err
	}
	review, err := s.relayImpactsTx(ctx, tx, actor, e, rotate, restore)
	if err != nil {
		return empty, err
	}
	return review, tx.Commit()
}

func previousEngineDraft(ctx context.Context, tx *sql.Tx, id string) (proxy.Draft, error) {
	var d proxy.Draft
	var history string
	err := tx.QueryRowContext(ctx, `SELECT o.public_snapshot FROM engine_operations o JOIN tasks t ON t.id=o.task_id WHERE o.engine_id=? AND o.operation='engine.apply' AND `+currentInstallationOperation+` AND t.state='succeeded' ORDER BY o.revision DESC LIMIT 1 OFFSET 1`, id).Scan(&history)
	if errors.Is(err, sql.ErrNoRows) {
		return d, proxy.ErrConflict
	}
	if err != nil {
		return d, err
	}
	err = json.Unmarshal([]byte(history), &d)
	return d, err
}

// Also called under the engine action's writer lock. The HMAC binds the actor,
// saved draft, publication and every visible affected revision, never secrets
// or client-supplied route lists.
func (s *Store) relayImpactsTx(ctx context.Context, tx *sql.Tx, actor string, e proxy.Engine, rotate string, restore bool) (proxy.RelayImpactReview, error) {
	result := proxy.RelayImpactReview{EngineID: e.ID, DraftVersion: e.Draft.Version, PublishedRevision: e.PublishedRevision, Items: []proxy.RelayImpact{}}
	draft := e.Draft
	if restore {
		previous, err := previousEngineDraft(ctx, tx, e.ID)
		if err != nil {
			return result, err
		}
		draft = previous
	}
	draft.Services = slices.Clone(draft.Services)
	if err := resolveDraftReferences(ctx, tx, &draft); err != nil {
		return result, err
	}
	after := map[string]proxy.Service{}
	for _, v := range draft.Services {
		after[v.ID] = v
	}
	changed := map[string][]string{}
	if e.PublishedDraft != nil && e.Name != "realm" {
		for _, before := range e.PublishedDraft.Services {
			if reasons := landingChanges(before, after[before.ID], before.ID == rotate); len(reasons) > 0 {
				changed[before.ID] = reasons
			}
		}
	}
	var bindings [][]proxy.RelayLandingRelation
	if len(changed) > 0 {
		routes, err := s.relayIndex(ctx, tx, actor, "")
		if err != nil {
			return result, err
		}
		for _, ref := range routes {
			if !ref.matches(e.ID, "") {
				continue
			}
			r, _, err := s.relayDetailTx(ctx, tx, actor, ref.id, false)
			if err != nil {
				return result, err
			}
			if r.CleanupOnly || r.RemovedAt != "" {
				continue
			}
			item := proxy.RelayImpact{ID: r.ID, Name: r.Draft.Name, DraftVersion: r.Draft.Version, TargetRevision: r.TargetRevision, ServingRevision: r.ServingRevision}
			for _, landing := range r.Landings {
				reasons := changed[landing.ServiceID]
				if landing.EngineID != e.ID || len(reasons) == 0 {
					continue
				}
				item.Roles = append(item.Roles, landing.Roles...)
				for _, reason := range reasons {
					if !slices.Contains(item.Reasons, reason) {
						item.Reasons = append(item.Reasons, reason)
					}
				}
			}
			if len(item.Roles) > 0 {
				result.Items = append(result.Items, item)
				bindings = append(bindings, r.Landings)
			}
		}
	}
	result.Snapshot = s.relayDigest([]any{"engine-relay-impacts", actor, rotate, restore, draft, e.PublishedDraft, result, bindings})
	return result, nil
}
