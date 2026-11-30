package storage

import "context"

func (s *Store) AuthorizeRealityProbe(ctx context.Context, actor, node string) error {
	return engineAccess(ctx, s.db, actor, node, true)
}

func (s *Store) RealityProbeNodes(ctx context.Context, actor string) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT n.id,n.name FROM nodes n JOIN users u ON u.id=?
 WHERE u.disabled=0 AND n.state='online' AND (u.role='admin' OR (u.role='operator' AND EXISTS(
 SELECT 1 FROM engine_node_grants g WHERE g.node_id=n.id AND g.user_id=u.id AND g.can_manage=1)))`, actor)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string]string{}
	for rows.Next() {
		var id, name string
		if err = rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		result[id] = name
	}
	return result, rows.Err()
}
