package storage

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	auditlog "github.com/vioira/viorka/internal/audit"
	"github.com/vioira/viorka/internal/auth"
)

func (s *Store) AuditLogs(ctx context.Context, limit int, after, kind string) ([]auditlog.Record, error) {
	return s.AuditLogsFiltered(ctx, limit, after, kind, auditlog.Filter{})
}

func (s *Store) AuditLogsFiltered(ctx context.Context, limit int, after, kind string, f auditlog.Filter) ([]auditlog.Record, error) {
	if limit < 1 || limit > 101 || (kind != "all" && kind != "user" && kind != "system") {
		return nil, auth.ErrInvalid
	}
	clean, err := auditlog.ValidateFilter(f)
	if err != nil {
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
	if clean.Actor != "" {
		query += " AND (lower(u.username) LIKE ? ESCAPE '!' OR lower(a.actor_id) LIKE ? ESCAPE '!')"
		pattern := escapeLikeTerm(clean.Actor)
		args = append(args, pattern, pattern)
	}
	if clean.Action != "" {
		if strings.HasSuffix(clean.Action, ".") {
			escaped := strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(strings.ToLower(clean.Action)) + "%"
			query += " AND lower(a.action) LIKE ? ESCAPE '!'"
			args = append(args, escaped)
		} else {
			query += " AND a.action=?"
			args = append(args, clean.Action)
		}
	}
	if clean.ResourceType != "" {
		query += " AND a.resource_type=?"
		args = append(args, clean.ResourceType)
	}
	if clean.Query != "" {
		query += " AND lower(a.id||' '||COALESCE(u.username,'')||' '||COALESCE(a.actor_id,'')||' '||a.action||' '||a.resource_type||' '||COALESCE(a.resource_id,'')||' '||COALESCE(a.source_ip,'')) LIKE ? ESCAPE '!'"
		args = append(args, escapeLikeTerm(clean.Query))
	}
	if clean.Since != "" {
		query += " AND a.created_at>=?"
		args = append(args, clean.Since)
	}
	if clean.Until != "" {
		query += " AND a.created_at<=?"
		args = append(args, clean.Until)
	}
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
