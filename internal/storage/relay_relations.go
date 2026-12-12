package storage

import (
	"context"
	"database/sql"
	"slices"
	"strings"

	"github.com/vioira/viorka/internal/proxy"
)

// The same relay may point at three different landings. Only a resolved,
// verified path is serving. Neither target nor draft implies availability.
func relayLandings(r proxy.RelayRoute) []proxy.RelayLandingRelation {
	out := []proxy.RelayLandingRelation{}
	if r.CleanupOnly {
		return out
	}
	add := func(p *proxy.RelayPath, role string) {
		if p == nil {
			return
		}
		for i, v := range out {
			if v.EngineID == p.LandingEngineID && v.ServiceID == p.LandingServiceID {
				out[i].Roles = append(v.Roles, role)
				return
			}
		}
		out = append(out, proxy.RelayLandingRelation{EngineID: p.LandingEngineID, ServiceID: p.LandingServiceID, Roles: []string{role}})
	}
	add(r.ServingPath, "serving")
	add(r.Published, "target")
	add(&r.Draft, "draft")
	return out
}

type relayIndexRow struct {
	id, engine, node, name string
	landings               []string
}

func (r relayIndexRow) matches(engine, service string) bool {
	for _, key := range r.landings {
		e, s, _ := strings.Cut(key, "/")
		if (engine == "" || e == engine) && (service == "" || s == service) {
			return true
		}
	}
	return false
}

// Project keys before counting/paging. In the ordinary case serving can
// only be a subset of target. Resolve possible rollbacks before indexing them.
func (s *Store) relayIndex(ctx context.Context, tx *sql.Tx, actor, entry string) ([]relayIndexRow, error) {
	rows, err := tx.QueryContext(ctx, `SELECT r.id,r.engine_id,e.node_id,json_extract(r.draft_json,'$.name'),
 r.landing_engine_id||'/'||r.landing_service_id,
 coalesce(json_extract(p.path_json,'$.landing_engine_id')||'/'||json_extract(p.path_json,'$.landing_service_id'),''),
 prior_path.route_id IS NOT NULL,`+relayReadLanding+relayReadFrom+`
 WHERE r.deleted=0 AND (?='' OR r.engine_id=?) AND `+relayReadAccess+` ORDER BY r.id`, actor, entry, entry)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []relayIndexRow
	var rollback []string
	positions := map[string]int{}
	for rows.Next() {
		var r relayIndexRow
		var draft, target string
		var previous, visible bool
		if err = rows.Scan(&r.id, &r.engine, &r.node, &r.name, &draft, &target, &previous, &visible); err != nil {
			return nil, err
		}
		if visible {
			r.landings = []string{draft}
			if target != "" && target != draft {
				r.landings = append(r.landings, target)
			}
			if previous {
				positions[r.id] = len(out)
				rollback = append(rollback, r.id)
			}
		}
		out = append(out, r)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	err = s.visitRelayIDs(ctx, tx, actor, rollback, func(detail proxy.RelaySummary) {
		r := &out[positions[detail.ID]]
		if v := detail.ServingPath; v != nil {
			key := v.LandingEngineID + "/" + v.LandingServiceID
			if !slices.Contains(r.landings, key) {
				r.landings = append(r.landings, key)
			}
		}
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
