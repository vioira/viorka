package storage

import (
	"context"
	"database/sql"
	"errors"
	auditlog "github.com/vioira/viorka/internal/audit"
	"github.com/vioira/viorka/internal/auth"
)

func (s *Store) AuditLogs(ctx context.Context, limit int, after, kind string) ([]auditlog.Record, error) {
	if limit < 1 || limit > 101 || (kind != "all" && kind != "user" && kind != "system") {
		return nil, auth.ErrInvalid
	}
	var timestamp string
	if after != "" {
		if err := s.reader().QueryRowContext(ctx, `SELECT created_at FROM audit_logs WHERE id=?`, after).Scan(&timestamp); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, auth.ErrInvalid
			}
			return nil, err
		}
	}
	query := `SELECT a.id, COALESCE(a.actor_id,''), COALESCE(u.username,a.actor_id,''), a.action, a.resource_type, COALESCE(a.resource_id,''), COALESCE(a.source_ip,''), a.created_at, coalesce(CASE WHEN a.action IN ('engine.access.grant','engine.access.revoke') THEN json_extract(a.summary_json,'$.user_id') WHEN a.action='subscription.transfer' THEN json_extract(a.summary_json,'$.recipient_id') END,'')
 FROM audit_logs a LEFT JOIN users u ON u.id=a.actor_id
 WHERE 1=1`
	switch kind {
	case "system":
		query += " AND a.actor_id IS NULL"
	case "user":
		query += " AND a.actor_id IS NOT NULL"
	}
	var args []any
	if after != "" {
		query += " AND (a.created_at,a.id)<(?,?)"
		args = append(args, timestamp, after)
	}
	rows, err := s.reader().QueryContext(ctx, query+" ORDER BY a.created_at DESC,a.id DESC LIMIT ?", append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]auditlog.Record, 0)
	for rows.Next() {
		var v auditlog.Record
		if err := rows.Scan(&v.ID, &v.ActorID, &v.Actor, &v.Action, &v.ResourceType, &v.ResourceID, &v.SourceIP, &v.CreatedAt, &v.TargetUserID); err != nil {
			return nil, err
		}
		items = append(items, v)
	}
	return items, rows.Err()
}
