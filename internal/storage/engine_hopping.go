package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/vioira/viorka/internal/proxy"
	v1 "github.com/vioira/viorka/protocol/v1"
)

// NAT providers may translate the UDP port number. Each segment must map to
// a contiguous segment on the same private interface, without missing ports.
// The client receives the public ranges. Only node-local ports go to the Agent.
func localHoppingPorts(ctx context.Context, tx *sql.Tx, node string, svc proxy.Service) (string, error) {
	if svc.HoppingPorts == "" {
		return "", nil
	}
	spans, ok := v1.ParseHoppingPorts(svc.HoppingPorts)
	if !ok {
		return "", proxy.ErrHoppingInvalid
	}
	var nat bool
	if err := tx.QueryRowContext(ctx, "SELECT kind='nat' FROM nodes WHERE id=?", node).Scan(&nat); err != nil {
		return "", err
	}
	host := canonicalRelayHost(svc.PublicHost)
	var private string
	if nat {
		var main int
		err := tx.QueryRowContext(ctx, `SELECT private_host,private_port FROM port_allocations WHERE node_id=? AND lower(public_host)=? AND public_port=? AND transport='udp' AND state!='inactive'`, node, host, svc.PublicPort).Scan(&private, &main)
		if err == sql.ErrNoRows {
			return "", proxy.ErrHoppingMapping
		}
		if err != nil {
			return "", err
		}
		if !proxy.PortsConflict(private, main, svc.ListenHost, svc.ListenPort) {
			return "", proxy.ErrHoppingMapping
		}
	}
	for i, span := range spans {
		rows, err := tx.QueryContext(ctx, `SELECT node_id,public_port,private_host,private_port FROM port_allocations WHERE lower(public_host)=? AND transport='udp' AND state!='inactive' AND public_port BETWEEN ? AND ? ORDER BY public_port`, host, span.Start, span.End)
		if err != nil {
			return "", err
		}
		next, offset := span.Start, 0
		for rows.Next() {
			var owner, addr string
			var public, local int
			if err = rows.Scan(&owner, &public, &addr, &local); err != nil {
				break
			}
			if nat && public == span.Start {
				offset = local - public
			}
			if owner != node || !proxy.PortsConflict(addr, local, svc.ListenHost, public+offset) || nat && (addr != private || public != next) {
				err = proxy.ErrHoppingMapping
				break
			}
			next++
		}
		if err == nil {
			err = rows.Err()
		}
		rows.Close()
		if err != nil {
			return "", err
		}
		if nat && next != span.End+1 {
			return "", proxy.ErrHoppingMapping
		}
		local := v1.PortRange{Start: span.Start + offset, End: span.End + offset}
		if local.Contains(svc.ListenPort) && svc.ListenPort-offset != svc.PublicPort {
			return "", proxy.ErrHoppingMapping
		}
		for _, prev := range spans[:i] {
			if prev.Overlaps(local) {
				return "", proxy.ErrHoppingMapping
			}
		}
		// An alias in the port pool must not silently become a hopping port.
		var conflict bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM port_allocations WHERE node_id=? AND transport='udp' AND state!='inactive' AND private_port BETWEEN ? AND ?
  AND (private_host=? OR ?='::' OR (?='0.0.0.0' AND private_host NOT LIKE '%:%'))
  AND (lower(public_host)!=? OR private_port-public_port!=?))`, node, local.Start, local.End, svc.ListenHost, svc.ListenHost, svc.ListenHost, host, offset).Scan(&conflict); err != nil {
			return "", err
		}
		if conflict {
			return "", proxy.ErrHoppingMapping
		}
		spans[i] = local
	}
	return v1.FormatHoppingPorts(spans), nil
}

func reserveHopping(ctx context.Context, tx *sql.Tx, node, id string, services []proxy.Service) error {
	for _, svc := range services {
		if svc.HoppingPorts == "" {
			continue
		}
		ports, err := localHoppingPorts(ctx, tx, node, svc)
		if err != nil {
			return err
		}
		public, _ := v1.ParseHoppingPorts(svc.HoppingPorts)
		local, _ := v1.ParseHoppingPorts(ports)
		for i, r := range public {
			if _, err = tx.ExecContext(ctx, `INSERT INTO engine_hopping_reservations(engine_id,service_id,listen_host,listen_port,public_host,public_port,public_start,public_end,local_start,local_end) VALUES(?,?,?,?,?,?,?,?,?,?) ON CONFLICT DO NOTHING`, id, svc.ID, svc.ListenHost, svc.ListenPort, canonicalRelayHost(svc.PublicHost), svc.PublicPort, r.Start, r.End, local[i].Start, local[i].End); err != nil {
				return err
			}
		}
	}
	return nil
}

// A metadata-only publication supersedes the public ports in the last
// successful apply without rewriting that immutable operation. While a newer
// target is pending or failed, the applied ports must still be protected.
const confirmedPortSnapshot = `EXISTS(
 SELECT 1 FROM engine_targets ht JOIN engines he ON he.id=ht.engine_id
 WHERE ht.engine_id=o.engine_id AND ht.sync_error='' AND ht.revision<=he.observed_revision AND ht.revision>=o.revision)`

const supersededHoppingSnapshot = `(o.requires_hopping=1 AND o.active=0 AND ` + confirmedPortSnapshot + `)`

// Check both directions. A new single UDP port can conflict with an existing
// range, even for an unpublished, disabled or pending-delete service.
func checkHoppingPorts(ctx context.Context, tx *sql.Tx, node, id string, services []proxy.Service, cmd *v1.EngineCommand) error {
	locals := make([]string, len(services))
	for i, svc := range services {
		if v1.InboundNetwork(svc.Protocol) != "udp" {
			continue
		}
		ports, err := localHoppingPorts(ctx, tx, node, svc)
		if err != nil {
			return err
		}
		locals[i] = ports
		if cmd != nil {
			for _, wire := range cmd.Services {
				if wire.ID == svc.ID && wire.HoppingPorts != ports {
					return proxy.ErrHoppingMapping
				}
			}
		}
		for j, other := range services[:i] {
			if v1.InboundNetwork(other.Protocol) == "udp" && proxy.PortsConflict(svc.ListenHost, 1, other.ListenHost, 1) && v1.PortSetsOverlap(svc.ListenPort, ports, other.ListenPort, locals[j]) {
				return proxy.ErrConflict
			}
		}
		public, _ := v1.ParseHoppingPorts(svc.HoppingPorts)
		local, _ := v1.ParseHoppingPorts(ports)
		if len(public) > 0 {
			if err = checkHoppingBindings(ctx, tx, node, id, svc, local, public); err != nil {
				return err
			}
		}
		if err = checkReservedHopping(ctx, tx, node, id, svc, local, public); err != nil {
			return err
		}
	}
	return nil
}

// Scan the other bindings once per service, independent of the number and
// size of ranges. A blank address denotes a public port on the selected host.
func checkHoppingBindings(ctx context.Context, tx *sql.Tx, node, id string, svc proxy.Service, local, public []v1.PortRange) error {
	host := canonicalRelayHost(svc.PublicHost)
	rows, err := tx.QueryContext(ctx, `SELECT '',port FROM relay_public_bindings WHERE transport='udp' AND host=?
 UNION ALL SELECT '',CAST(json_extract(v.value,'$.public_port') AS INTEGER) FROM (
  SELECT engine_id,public_snapshot FROM engine_targets
  UNION ALL SELECT o.engine_id,o.public_snapshot FROM engine_operations o
   WHERE o.operation='engine.apply' AND (o.requires_hysteria2=1 OR o.requires_tuic=1 OR o.requires_realm_udp=1)
   AND `+currentInstallationOperation+`
   AND (o.active=1 OR (NOT `+confirmedPortSnapshot+` AND o.revision=(
    SELECT max(prior.revision) FROM engine_operations prior JOIN tasks pt ON pt.id=prior.task_id
    WHERE prior.engine_id=o.engine_id AND prior.operation='engine.apply' AND pt.state='succeeded')))
 ) t CROSS JOIN json_each(t.public_snapshot,'$.services') v
 WHERE (t.engine_id!=? OR json_extract(v.value,'$.id')!=?) AND json_extract(v.value,'$.protocol') IN ('hysteria2','tuic','udp')
 AND lower(json_extract(v.value,'$.public_host'))=?
 UNION ALL SELECT '',CAST(json_extract(v.value,'$.public_port') AS INTEGER) FROM engine_drafts d CROSS JOIN json_each(d.services_json) v
 WHERE d.engine_id!=? AND json_extract(v.value,'$.protocol') IN ('hysteria2','tuic','udp') AND lower(json_extract(v.value,'$.public_host'))=?
 UNION ALL SELECT listen_host,listen_port FROM engine_port_reservations
 WHERE node_id=? AND network='udp' AND (engine_id!=? OR service_id!=?)`,
		host, id, svc.ID, host, id, host, node, id, svc.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var addr string
		var port int
		if err = rows.Scan(&addr, &port); err != nil {
			return err
		}
		ranges := public
		if addr != "" {
			if !proxy.PortsConflict(addr, port, svc.ListenHost, port) {
				continue
			}
			ranges = local
		}
		for _, r := range ranges {
			if r.Contains(port) {
				return proxy.ErrConflict
			}
		}
	}
	return rows.Err()
}

func checkReservedHopping(ctx context.Context, tx *sql.Tx, node, id string, svc proxy.Service, locals, public []v1.PortRange) error {
	rows, err := tx.QueryContext(ctx, `SELECT e.node_id,r.listen_host,r.public_host,r.public_port,r.public_start,r.public_end,r.local_start,r.local_end FROM engine_hopping_reservations r JOIN engines e ON e.id=r.engine_id
 WHERE (e.node_id=? OR r.public_host=?) AND (r.engine_id!=? OR r.service_id!=?)`, node, canonicalRelayHost(svc.PublicHost), id, svc.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var owner, addr, host string
		var main int
		var p, l v1.PortRange
		if err = rows.Scan(&owner, &addr, &host, &main, &p.Start, &p.End, &l.Start, &l.End); err != nil {
			return err
		}
		sameNode := owner == node && proxy.PortsConflict(addr, 1, svc.ListenHost, 1)
		sameHost := strings.EqualFold(host, canonicalRelayHost(svc.PublicHost))
		if sameNode && l.Contains(svc.ListenPort) || sameHost && p.Contains(svc.PublicPort) {
			return proxy.ErrConflict
		}
		for j, r := range public {
			if sameNode && l.Overlaps(locals[j]) || sameHost && (p.Overlaps(r) || r.Contains(main)) {
				return proxy.ErrConflict
			}
		}
	}
	return rows.Err()
}

func protectHoppingAllocation(ctx context.Context, tx *sql.Tx, node string, m proxy.PortMapping, count int) error {
	if m.Transport != "udp" {
		return nil
	}
	var conflict bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM engine_hopping_reservations r JOIN engines e ON e.id=r.engine_id WHERE
 (public_host=? AND (public_port BETWEEN ? AND ? OR public_start<=? AND public_end>=?)) OR
 (e.node_id=? AND local_start<=? AND local_end>=? AND (listen_host=? OR listen_host='::' OR (listen_host='0.0.0.0' AND ? NOT LIKE '%:%'))))`,
		m.PublicHost, m.PublicPort, m.PublicPort+count-1, m.PublicPort+count-1, m.PublicPort, node, m.PrivatePort+count-1, m.PrivatePort, m.PrivateHost, m.PrivateHost).Scan(&conflict)
	if err != nil {
		return err
	}
	if conflict {
		return proxy.ErrHoppingMapping
	}
	return nil
}

// Both database backends restore from a SQLite snapshot. Validate the actual
// public-to-local translation, not just the shape of the range table. Old
// revisions can still reserve ports while a newer publication is in flight.
func validateSnapshotHopping(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT e.node_id,e.id,e.name,d.services_json,-1 FROM engine_drafts d JOIN engines e ON e.id=d.engine_id
 WHERE instr(d.services_json,'"hopping_ports"') OR instr(d.services_json,'"hop_interval"')
 UNION ALL SELECT e.node_id,e.id,e.name,coalesce(json_extract(t.public_snapshot,'$.services'),'[]'),t.requires_hopping
 FROM engine_targets t JOIN engines e ON e.id=t.engine_id
 WHERE t.requires_hopping=1 OR instr(t.public_snapshot,'"hopping_ports"') OR instr(t.public_snapshot,'"hop_interval"')`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var node, id, name, raw string
		var required int
		if err = rows.Scan(&node, &id, &name, &raw, &required); err != nil {
			return err
		}
		var d proxy.Draft
		if err = json.Unmarshal([]byte(raw), &d.Services); err != nil {
			return err
		}
		if err = proxy.ValidateDraft(name, d); err != nil {
			return err
		}
		uses := false
		for _, svc := range d.Services {
			if svc.HoppingPorts == "" || required >= 0 && svc.PendingDelete {
				continue
			}
			uses = true
			ports, err := localHoppingPorts(ctx, tx, node, svc)
			if err != nil {
				return err
			}
			public, _ := v1.ParseHoppingPorts(svc.HoppingPorts)
			local, _ := v1.ParseHoppingPorts(ports)
			for i, r := range public {
				var reserved bool
				err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM engine_hopping_reservations WHERE engine_id=? AND service_id=?
 AND listen_host=? AND listen_port=? AND public_host=? AND public_port=? AND public_start=? AND public_end=? AND local_start=? AND local_end=?)`,
					id, svc.ID, svc.ListenHost, svc.ListenPort, canonicalRelayHost(svc.PublicHost), svc.PublicPort, r.Start, r.End, local[i].Start, local[i].End).Scan(&reserved)
				if err != nil {
					return err
				}
				if !reserved {
					return proxy.ErrHoppingMapping
				}
			}
		}
		if required >= 0 && (required == 1) != uses {
			return proxy.ErrHoppingInvalid
		}
	}
	return rows.Err()
}
