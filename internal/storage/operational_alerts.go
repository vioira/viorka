package storage

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/vioira/viorka/internal/alerts"
	"github.com/vioira/viorka/internal/auth"
)

// Retain a separate window per audience. Administrative events cannot evict a
// viewer's inbox or change their unread count.
func insertNotice(ctx context.Context, tx *sql.Tx, node, role, user, kind string, msg alerts.Message, clock time.Time) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO notifications(id,node_id,created_at,title,event_kind,message,min_role,target_user_id)
 VALUES(?,NULLIF(?,''),?,?,?,?,?,NULLIF(?,''))`, auth.Random(), node, at(clock), msg.Title, kind, msg.Body, role, user)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM notifications WHERE min_role=? AND coalesce(target_user_id,'')=? AND id NOT IN
 (SELECT id FROM notifications WHERE min_role=? AND coalesce(target_user_id,'')=? ORDER BY created_at DESC,id DESC LIMIT 100)`, role, user, role, user)
	return err
}

func operationalNotice(ctx context.Context, tx *sql.Tx, c alerts.Config, node, role, user, kind string, msg alerts.Message, clock time.Time) error {
	if c.Silenced("", clock) {
		return nil
	}
	if err := insertNotice(ctx, tx, node, role, user, kind, msg, clock); err != nil {
		return err
	}
	for _, ch := range c.Channels {
		// Backup alerts already used all configured channels before system-event routing.
		if ch.SystemEvents || kind == "backup" {
			if err := enqueueAlert(ctx, tx, ch.ID, msg, clock); err != nil {
				return err
			}
		}
	}
	return nil
}

// Each condition has a stable resource and an incident key. A restored quota,
// a renewed lease or a healthy engine clears the previous incident.
const operationalConditions = `WITH conditions(kind,resource_id,condition_key,node,recipient,subject) AS (
 SELECT 'rental',n.id,n.rental_expires_at,n.id,'',n.name FROM nodes n
 WHERE n.kind='vps' AND n.state!='disabled' AND n.rental_expires_at IS NOT NULL AND n.rental_expires_at!='' AND n.rental_expires_at<=?
 UNION ALL
 SELECT 'engine',e.id,CASE WHEN coalesce(t.sync_error,'')!='' THEN 'sync' ELSE 'runtime' END,n.id,'',n.name||' / '||e.name
 FROM engines e JOIN nodes n ON n.id=e.node_id LEFT JOIN engine_targets t ON t.engine_id=e.id
 WHERE n.state='online' AND e.ownership='managed' AND (coalesce(t.sync_error,'')!='' OR e.status='degraded'
 OR (e.run_intent='running' AND e.status='stopped' AND e.observed_at IS NOT NULL AND e.observed_at!=''))
 AND NOT EXISTS(SELECT 1 FROM engine_operations o WHERE o.engine_id=e.id AND o.active=1)
 AND NOT EXISTS(SELECT 1 FROM subscription_restore_engines z WHERE z.engine_id=e.id AND z.state!='matched')
 UNION ALL
 SELECT q.kind,q.user_id,CASE WHEN q.expires_at!='' AND q.expires_at<? THEN 'expired:'||q.expires_at ELSE 'exhausted:'||q.period_start END,'',coalesce(s.owner_id,''),u.username
 FROM user_quotas q JOIN users u ON u.id=q.user_id LEFT JOIN subscriptions s ON s.user_id=q.user_id
 WHERE u.disabled=0 AND ((q.expires_at!='' AND q.expires_at<?) OR (q.limit_bytes>0 AND q.used_bytes>=q.limit_bytes))
 ) `

func (s *Store) EvaluateOperationalAlerts(ctx context.Context, clock time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	c, err := s.cachedAlertConfig(ctx, tx)
	if err != nil {
		return err
	}
	if err = rollQuotaPeriodsTx(ctx, tx, clock); err != nil {
		return err
	}
	today := clock.UTC().Format(time.DateOnly)
	args := []any{at(clock.AddDate(0, 0, 7)), today, today}
	if _, err = tx.ExecContext(ctx, operationalConditions+`DELETE FROM operational_alert_states WHERE NOT EXISTS
 (SELECT 1 FROM conditions c WHERE c.kind=operational_alert_states.kind AND c.resource_id=operational_alert_states.resource_id)`, args...); err != nil {
		return err
	}
	if c.Silenced("", clock) {
		return tx.Commit()
	}
	rows, err := tx.QueryContext(ctx, operationalConditions+`SELECT c.kind,c.resource_id,c.condition_key,c.node,c.recipient,c.subject FROM conditions c
 LEFT JOIN operational_alert_states a ON a.kind=c.kind AND a.resource_id=c.resource_id
 WHERE a.condition_key IS NULL OR a.condition_key!=c.condition_key ORDER BY c.kind,c.resource_id LIMIT 100`, args...)
	if err != nil {
		return err
	}
	type incident struct{ kind, id, key, node, recipient, subject string }
	var incidents []incident
	for rows.Next() {
		var i incident
		if err = rows.Scan(&i.kind, &i.id, &i.key, &i.node, &i.recipient, &i.subject); err != nil {
			rows.Close()
			return err
		}
		incidents = append(incidents, i)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, i := range incidents {
		role, kind := "admin", i.kind
		msg := alerts.Message{}
		switch i.kind {
		case "rental":
			msg.Title = "VPS 续费提醒"
			msg.Body = fmt.Sprintf("%s 的租期到期时间为 %s。", i.subject, i.key)
		case "engine":
			msg.Title = "托管引擎异常"
			msg.Body = i.subject + " 的运行或配置同步异常，请查看引擎详情。"
		default:
			kind = "quota"
			if i.recipient != "" {
				role = "operator"
			}
			quota := "订阅"
			if i.kind == "relay" {
				quota = "中转"
			}
			msg.Title = "成员" + quota + "额度耗尽"
			if strings.HasPrefix(i.key, "expired:") {
				msg.Title = "成员" + quota + "额度到期"
			}
			msg.Body = i.subject + " 的" + quota + "额度已暂停，请查看成员分配。"
		}
		if err = operationalNotice(ctx, tx, c.Config, i.node, role, i.recipient, kind, msg, clock); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO operational_alert_states(kind,resource_id,condition_key) VALUES(?,?,?)
 ON CONFLICT(kind,resource_id) DO UPDATE SET condition_key=excluded.condition_key`, i.kind, i.id, i.key); err != nil {
			return err
		}
	}
	return s.commitAlertEvents(tx, len(incidents) > 0)
}
