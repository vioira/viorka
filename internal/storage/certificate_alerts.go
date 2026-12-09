package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/vioira/viorka/internal/alerts"
	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/realtime"
)

// A condition transition and its channel deliveries commit together. Keep the
// incident even when no channel is configured so it remains visible in the UI.
func recordCertificateAlert(ctx context.Context, tx *sql.Tx, kind, subject, node, title, message string, active bool) (bool, error) {
	state := "recovery"
	if active {
		state = "trigger"
	}
	var previous string
	err := tx.QueryRowContext(ctx, "SELECT state FROM certificate_alerts WHERE kind=? AND subject=?", kind, subject).Scan(&previous)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if previous == state || previous == "" && !active {
		return false, nil
	}
	when := time.Now()
	_, err = tx.ExecContext(ctx, `INSERT INTO certificate_alerts(id,kind,subject,node_id,state,title,message,updated_at)
 VALUES(?,?,?,NULLIF(?,''),?,?,?,?) ON CONFLICT(kind,subject) DO UPDATE SET
 state=excluded.state,title=excluded.title,message=excluded.message,updated_at=excluded.updated_at`,
		auth.Random(), kind, subject, node, state, title, message, at(when))
	if err != nil {
		return false, err
	}
	cfg, err := readAlertConfig(ctx, tx)
	if err != nil {
		return false, err
	}
	if !cfg.Silenced("", when) {
		for _, ch := range cfg.Channels {
			if err := enqueueAlert(ctx, tx, ch.ID, alerts.Message{Title: title, Body: message}, when); err != nil {
				return false, err
			}
		}
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM certificate_alerts WHERE state='recovery' AND id NOT IN
 (SELECT id FROM certificate_alerts WHERE state='recovery' ORDER BY updated_at DESC,id LIMIT 100)`)
	return true, err
}

func recordCertificateDeploymentAlert(ctx context.Context, tx *sql.Tx, id, node string) error {
	var state, code, certName, nodeName string
	var target int64
	err := tx.QueryRowContext(ctx, `SELECT p.state,p.last_error_code,c.name,n.name,p.desired_version
 FROM certificate_deployments p JOIN nodes n ON n.id=p.node_id JOIN certificates c ON c.id=p.certificate_id
 WHERE p.certificate_id=? AND p.node_id=?`, id, node).Scan(&state, &code, &certName, &nodeName, &target)
	if err != nil {
		return err
	}
	failed := state == "failed"
	if !failed && state != "active" && state != "stopped_ready" {
		return nil
	}
	title := "证书部署已恢复"
	msg := fmt.Sprintf("%s / %s，目标版本 v%d", nodeName, certName, target)
	if failed {
		title = "节点证书部署失败"
		msg += "，错误码 " + code
	}
	_, err = recordCertificateAlert(ctx, tx, "certificate_deploy_failed", id+"/"+node, node, title, msg, failed)
	return err
}

func certificateAlerts(ctx context.Context, tx *sql.Tx, actor string, admin bool) ([]proxy.CertificateAlert, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id,kind,state,title,message,updated_at FROM certificate_alerts a
 WHERE node_id IS NULL OR ?=1 OR EXISTS (SELECT 1 FROM engine_node_grants g WHERE g.node_id=a.node_id AND g.user_id=?)
 ORDER BY updated_at DESC,id LIMIT 30`, admin, actor)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []proxy.CertificateAlert{}
	for rows.Next() {
		var a proxy.CertificateAlert
		if err := rows.Scan(&a.ID, &a.Kind, &a.State, &a.Title, &a.Message, &a.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// Only published bindings generate expiry alerts. A later renewal or removal
// of the last binding closes the incident. Limit work per database transaction.
func (s *Store) evaluateCertificateExpiry(ctx context.Context, current time.Time) error {
	after := ""
	for {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		next, changed, err := evaluateCertificateExpiryPage(ctx, tx, current, after)
		if err != nil {
			tx.Rollback()
			return err
		}
		if changed {
			err = s.commitChanges(tx, realtime.Change{Kind: "certificate.alerts.updated"})
		} else {
			err = tx.Commit()
		}
		if err != nil || next == "" {
			return err
		}
		after = next
	}
}
func evaluateCertificateExpiryPage(ctx context.Context, tx *sql.Tx, current time.Time, after string) (string, bool, error) {
	rows, err := tx.QueryContext(ctx, `WITH page AS (
 SELECT id,name,target_version FROM certificates WHERE id>? ORDER BY id LIMIT 64
), expiries AS (
 SELECT c.id,min(v.not_after) AS expiry FROM page c
 JOIN engine_targets t ON t.requires_certificate=1 JOIN engines e ON e.id=t.engine_id
 CROSS JOIN json_each(t.public_snapshot,'$.services') j
 LEFT JOIN certificate_deployments d ON d.certificate_id=c.id AND d.node_id=e.node_id
 JOIN certificate_versions v ON v.certificate_id=c.id AND
 (v.version=coalesce(d.desired_version,c.target_version) OR v.version=d.observed_version)
 WHERE json_extract(j.value,'$.certificate_source')='panel' AND json_extract(j.value,'$.certificate_id')=c.id GROUP BY c.id
)
 SELECT c.id,c.name,coalesce(e.expiry,''),coalesce(a.state,'') FROM page c
 LEFT JOIN expiries e ON e.id=c.id LEFT JOIN certificate_alerts a ON a.subject=c.id AND a.kind='certificate_expiring'
 ORDER BY c.id`, after)
	if err != nil {
		return "", false, err
	}
	type candidate struct {
		id, name, expiry, previous string
	}
	var page []candidate
	for rows.Next() {
		var c candidate
		if err := rows.Scan(&c.id, &c.name, &c.expiry, &c.previous); err != nil {
			rows.Close()
			return "", false, err
		}
		page = append(page, c)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return "", false, err
	}
	changed := false
	for _, c := range page {
		var exp time.Time
		var err error
		if c.expiry != "" {
			exp, err = time.Parse(time.RFC3339Nano, c.expiry)
			if err != nil {
				return "", false, err
			}
		}
		active := !exp.IsZero() && !exp.After(current.Add(14*24*time.Hour))
		if active == (c.previous == "trigger") {
			continue
		}
		title, message := "证书到期告警已解除", c.name+" 当前没有已发布服务引用。"
		if !exp.IsZero() {
			message = fmt.Sprintf("%s，已发布服务使用或等待部署的证书最早于 %s 到期。", c.name, c.expiry)
		}
		if active {
			title = "证书临近到期"
			if !exp.After(current) {
				title = "证书已过期"
			}
		}
		sent, err := recordCertificateAlert(ctx, tx, "certificate_expiring", c.id, "", title, message, active)
		if err != nil {
			return "", false, err
		}
		changed = changed || sent
	}
	if len(page) == 64 {
		return page[len(page)-1].id, changed, nil
	}
	return "", changed, nil
}
