package storage

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/inventory"
)

// Project only navigation metadata. In particular, the search never opens an
// engine target, subscription link, member allocation or encrypted credential.
func (s *Store) SearchEntities(ctx context.Context, actor, query string) (inventory.SearchResult, error) {
	out := inventory.SearchResult{Items: []inventory.SearchItem{}}
	if !validSubscriptionSearch(query) || strings.TrimSpace(query) == "" {
		return out, auth.ErrInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	term := "%" + strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(strings.ToLower(strings.TrimSpace(query))) + "%"
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	admin, err := subscriptionViewer(ctx, tx, actor)
	if err != nil {
		return out, err
	}
	type search struct {
		kind, sql string
		args      []any
	}
	sources := []search{
		{"node", `SELECT id,name,kind AS detail,id||' '||name||' '||kind AS haystack FROM nodes`, nil},
		{"service", `SELECT e.id||'/'||json_extract(j.value,'$.id') AS id,json_extract(j.value,'$.name') AS name,n.name||' / '||e.name AS detail,
 e.id||'/'||json_extract(j.value,'$.id')||' '||json_extract(j.value,'$.name')||' '||n.name||' / '||e.name AS haystack
 FROM engines e JOIN engine_drafts d ON d.engine_id=e.id JOIN nodes n ON n.id=e.node_id CROSS JOIN json_each(d.services_json) j
 WHERE e.ownership='managed' AND (?=1 OR EXISTS(SELECT 1 FROM engine_node_grants g WHERE g.node_id=n.id AND g.user_id=?))
 AND NOT EXISTS(SELECT 1 FROM relay_routes r WHERE r.engine_id=e.id AND r.id=json_extract(j.value,'$.id') AND r.deleted=0)`, []any{admin, actor}},
		{"relay", `SELECT r.id,json_extract(r.draft_json,'$.name') AS name,n.name AS detail,
 r.id||' '||json_extract(r.draft_json,'$.name')||' '||n.name AS haystack` + relayReadFrom + ` JOIN nodes n ON n.id=e.node_id WHERE r.deleted=0 AND ` + relayReadAccess, []any{actor}},
		{"preset", `SELECT id,name,protocol AS detail,id||' '||name||' '||protocol AS haystack FROM protocol_presets`, nil},
		{"outbound", `SELECT id,name,'出口配置' AS detail,id||' '||name AS haystack FROM outbound_configs`, nil},
		{"certificate", `SELECT c.id,c.name,COALESCE(NULLIF(v.subject_cn,''),c.source) AS detail,
 c.id||' '||c.name||' '||COALESCE(v.subject_cn,'')||' '||COALESCE(v.san_json,'') AS haystack
 FROM certificates c LEFT JOIN certificate_versions v ON v.certificate_id=c.id AND v.version=c.latest_version AND v.revoked_at=''
 WHERE (?=1 OR EXISTS(SELECT 1 FROM certificate_node_grants g JOIN engine_node_grants a ON a.node_id=g.node_id WHERE g.certificate_id=c.id AND a.user_id=?))`, []any{admin, actor}},
		{"template", `SELECT id,name,format AS detail,id||' '||name||' '||format AS haystack FROM subscription_templates`, nil},
		{"rule", `SELECT r.id,r.name,COALESCE(t.format,'') AS detail,r.id||' '||r.name||' '||COALESCE(t.format,'')||' '||r.conditions_json AS haystack
 FROM subscription_rules r LEFT JOIN subscription_templates t ON t.id=r.template_id`, nil},
	}
	if admin {
		sources = append(sources, search{"member", `SELECT id,username AS name,coalesce(email,'') AS detail,id||' '||username||' '||coalesce(email,'') AS haystack FROM users WHERE role='member' AND deleted_at=''`, nil})
	}
	for _, source := range sources {
		rows, err := tx.QueryContext(ctx, `SELECT id,name,detail FROM (`+source.sql+`) matches WHERE lower(haystack) LIKE ? ESCAPE '!' ORDER BY lower(name),id LIMIT 8`, append(source.args, term)...)
		if err != nil {
			return out, err
		}
		for rows.Next() {
			v := inventory.SearchItem{Kind: source.kind}
			if err = rows.Scan(&v.ID, &v.Name, &v.Detail); err != nil {
				rows.Close()
				return out, err
			}
			out.Items = append(out.Items, v)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return out, err
		}
	}
	return out, tx.Commit()
}
