package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/realtime"
)

func portAccess(ctx context.Context, tx *sql.Tx, actor, node string, available bool) error {
	if available {
		if err := engineAccess(ctx, tx, actor, node, true); err != nil {
			return err
		}
	} else {
		var admin bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id=? AND role='admin' AND disabled=0)`, actor).Scan(&admin); err != nil {
			return err
		}
		if !admin {
			return proxy.ErrForbidden
		}
	}
	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM nodes WHERE id=?)`, node).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return auth.ErrNotFound
	}
	return nil
}

const portColumns = "id,public_host,public_port,private_host,private_port,transport,owner,state,coalesce(provider_name,''),coalesce(note,'')"

func scanAllocation(row interface{ Scan(...any) error }) (proxy.PortAllocation, error) {
	var m proxy.PortAllocation
	err := row.Scan(&m.ID, &m.PublicHost, &m.PublicPort, &m.PrivateHost, &m.PrivatePort, &m.Transport, &m.Owner, &m.State, &m.ProviderName, &m.Note)
	if errors.Is(err, sql.ErrNoRows) {
		return m, auth.ErrNotFound
	}
	return m, err
}

func (s *Store) PortAllocations(ctx context.Context, actor, node string, offset, limit int, available bool) (proxy.PortAllocationPage, error) {
	page := proxy.PortAllocationPage{Items: []proxy.PortAllocation{}}
	if offset < 0 || limit < 1 || limit > 100 {
		return page, proxy.ErrInvalid
	}
	tx, err := s.reader().BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	if err = portAccess(ctx, tx, actor, node, available); err != nil {
		return page, err
	}
	query := ` FROM port_allocations a WHERE node_id=?`
	if available {
		query += ` AND state!='inactive' AND NOT EXISTS(SELECT 1 FROM port_allocations other WHERE other.node_id!=a.node_id AND other.state!='inactive' AND other.transport=a.transport AND lower(other.public_host)=lower(a.public_host) AND other.public_port=a.public_port)
       AND NOT EXISTS(SELECT 1 FROM engine_port_reservations r WHERE r.node_id=a.node_id AND r.network=a.transport AND r.listen_port=a.private_port
       AND (r.listen_host=a.private_host OR r.listen_host='::' OR (r.listen_host='0.0.0.0' AND a.private_host NOT LIKE '%:%')))
       AND NOT EXISTS(SELECT 1 FROM engine_hopping_reservations h JOIN engines e ON e.id=h.engine_id WHERE a.transport='udp' AND
       ((e.node_id=a.node_id AND a.private_port BETWEEN h.local_start AND h.local_end AND (h.listen_host=a.private_host OR h.listen_host='::' OR (h.listen_host='0.0.0.0' AND a.private_host NOT LIKE '%:%')))
       OR (h.public_host=lower(a.public_host) AND a.public_port BETWEEN h.public_start AND h.public_end)))
       AND NOT EXISTS(SELECT 1 FROM relay_public_bindings b WHERE b.host=lower(a.public_host) AND b.port=a.public_port AND b.transport=a.transport)`
	}
	if err := tx.QueryRowContext(ctx, "SELECT count(*)"+query, node).Scan(&page.Total); err != nil {
		return page, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+portColumns+query+" ORDER BY id LIMIT ? OFFSET ?", node, limit, offset)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		m, err := scanAllocation(rows)
		if err != nil {
			return page, err
		}
		if available {
			m.Note, m.ProviderName = "", ""
		}
		page.Items = append(page.Items, m)
	}
	return page, rows.Err()
}

// A recorded mapping can authorize a previously published NAT relay. Match
// the immutable publication for its current revision before granting access.
func checkAllocationBindings(ctx context.Context, tx *sql.Tx, node string, m proxy.PortMapping, count int) error {
	rows, err := tx.QueryContext(ctx, `SELECT b.port,e.node_id,coalesce(p.path_json,''),coalesce(p.operation,'')
        FROM relay_public_bindings b JOIN relay_routes r ON r.id=b.route_id JOIN engines e ON e.id=r.engine_id
        LEFT JOIN relay_publications p ON p.route_id=r.id AND p.revision=r.target_revision
        WHERE b.host=? AND b.transport=? AND b.port BETWEEN ? AND ?`, m.PublicHost, m.Transport, m.PublicPort, m.PublicPort+count-1)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var port int
		var owner, raw, operation string
		if err = rows.Scan(&port, &owner, &raw, &operation); err != nil {
			return err
		}
		if node != owner || operation != "publish" {
			return proxy.ErrRelayMapping
		}
		var path proxy.RelayPath
		if err = json.Unmarshal([]byte(raw), &path); err != nil {
			return err
		}
		if path.Transport() != m.Transport || path.Public.Port != port || canonicalRelayHost(path.Public.Host) != m.PublicHost || !proxy.PortsConflict(path.Listen.Host, path.Listen.Port, m.PrivateHost, m.PrivatePort+(port-m.PublicPort)) {
			return proxy.ErrRelayMapping
		}
	}
	return rows.Err()
}

// Reject mappings that point an existing published service at a different
// node or listener. Permit recording a provider mapping for that exact service.
func checkAllocationTarget(ctx context.Context, tx *sql.Tx, node string, m proxy.PortMapping, count int) error {
	rows, err := tx.QueryContext(ctx, `SELECT e.node_id,CAST(json_extract(v.value,'$.public_port') AS INTEGER),json_extract(v.value,'$.listen_host'),CAST(json_extract(v.value,'$.listen_port') AS INTEGER)
 FROM engine_targets t JOIN engines e ON e.id=t.engine_id CROSS JOIN json_each(t.public_snapshot,'$.services') v
 WHERE lower(json_extract(v.value,'$.public_host'))=? AND CAST(json_extract(v.value,'$.public_port') AS INTEGER) BETWEEN ? AND ?
 AND CASE WHEN json_extract(v.value,'$.protocol') IN ('hysteria2','tuic','udp') THEN 'udp' ELSE 'tcp' END=?`, m.PublicHost, m.PublicPort, m.PublicPort+count-1, m.Transport)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var owner, host string
		var port, publicPort int
		if err = rows.Scan(&owner, &publicPort, &host, &port); err != nil {
			return err
		}
		if node != owner || !proxy.PortsConflict(host, port, m.PrivateHost, m.PrivatePort+(publicPort-m.PublicPort)) {
			return proxy.ErrRelayMapping
		}
	}
	return rows.Err()
}

func (s *Store) SavePortAllocations(ctx context.Context, actor, node, id string, input proxy.PortMappingRange) ([]proxy.PortAllocation, error) {
	m := input.PortMapping
	if err := m.Normalize(input.Count); err != nil {
		return nil, err
	}
	if id != "" && input.Count != 1 {
		return nil, proxy.ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = portAccess(ctx, tx, actor, node, false); err != nil {
		return nil, err
	}
	var old proxy.PortAllocation
	if id != "" {
		old, err = scanAllocation(tx.QueryRowContext(ctx, "SELECT "+portColumns+" FROM port_allocations WHERE node_id=? AND id=?", node, id))
		if err != nil {
			return nil, err
		}
	}
	endpoints := make([]proxy.Service, 0, input.Count+1)
	if id != "" {
		endpoints = append(endpoints, proxy.Service{PublicHost: old.PublicHost, PublicPort: old.PublicPort})
	}
	for i := 0; i < input.Count; i++ {
		endpoints = append(endpoints, proxy.Service{PublicHost: m.PublicHost, PublicPort: m.PublicPort + i})
	}
	if err = s.lockPublicEndpoints(ctx, tx, endpoints); err != nil {
		return nil, err
	}
	changeBinding := id == "" || m.PublicHost != old.PublicHost || m.PublicPort != old.PublicPort || m.PrivateHost != old.PrivateHost || m.PrivatePort != old.PrivatePort || m.Transport != old.Transport || (m.State == "inactive") != (old.State == "inactive")
	var duplicate bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM port_allocations WHERE id!=? AND lower(public_host)=? AND public_port BETWEEN ? AND ? AND transport=? AND (node_id=? OR (state!='inactive' AND ?!='inactive')))`, id, m.PublicHost, m.PublicPort, m.PublicPort+input.Count-1, m.Transport, node, m.State).Scan(&duplicate); err != nil {
		return nil, err
	}
	if duplicate {
		return nil, proxy.ErrRelayMapping
	}
	if changeBinding && id != "" && old.State != "inactive" {
		if err = protectHoppingAllocation(ctx, tx, node, old.PortMapping, 1); err != nil {
			return nil, err
		}
	}
	if changeBinding && m.State != "inactive" {
		if err = protectHoppingAllocation(ctx, tx, node, m, input.Count); err != nil {
			return nil, err
		}
		if err = checkAllocationBindings(ctx, tx, node, m, input.Count); err != nil {
			return nil, err
		}
		if err = checkAllocationTarget(ctx, tx, node, m, input.Count); err != nil {
			return nil, err
		}
	}
	result := make([]proxy.PortAllocation, 0, input.Count)
	for i := 0; i < input.Count; i++ {
		key := id
		if key == "" {
			key = auth.Random()
			_, err = tx.ExecContext(ctx, `INSERT INTO port_allocations(id,node_id,public_host,public_port,private_host,private_port,transport,owner,state,provider_name,note,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, key, node, m.PublicHost, m.PublicPort, m.PrivateHost, m.PrivatePort, m.Transport, m.Owner, m.State, m.ProviderName, m.Note, now())
		} else {
			_, err = tx.ExecContext(ctx, `UPDATE port_allocations SET public_host=?,public_port=?,private_host=?,private_port=?,transport=?,owner=?,state=?,provider_name=?,note=? WHERE id=? AND node_id=?`, m.PublicHost, m.PublicPort, m.PrivateHost, m.PrivatePort, m.Transport, m.Owner, m.State, m.ProviderName, m.Note, key, node)
		}
		if err != nil {
			return nil, err
		}
		if err = audit(ctx, tx, actor, "port_allocation.save", "port_allocation", key); err != nil {
			return nil, err
		}
		result = append(result, proxy.PortAllocation{ID: key, PortMapping: m})
		m.PublicPort++
		m.PrivatePort++
	}
	return result, s.commitChanges(tx, realtime.Change{Kind: "node", NodeID: node})
}

func (s *Store) DeletePortAllocation(ctx context.Context, actor, node, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = portAccess(ctx, tx, actor, node, false); err != nil {
		return err
	}
	old, err := scanAllocation(tx.QueryRowContext(ctx, "SELECT "+portColumns+" FROM port_allocations WHERE node_id=? AND id=?", node, id))
	if err != nil {
		return err
	}
	if err = s.lockPublicEndpoints(ctx, tx, []proxy.Service{{PublicHost: old.PublicHost, PublicPort: old.PublicPort}}); err != nil {
		return err
	}
	if old.State != "inactive" {
		if err = protectHoppingAllocation(ctx, tx, node, old.PortMapping, 1); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM port_allocations WHERE node_id=? AND id=?`, node, id); err != nil {
		return err
	}
	if err = audit(ctx, tx, actor, "port_allocation.delete", "port_allocation", id); err != nil {
		return err
	}
	return s.commitChanges(tx, realtime.Change{Kind: "node", NodeID: node})
}
