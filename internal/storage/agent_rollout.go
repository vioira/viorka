package storage

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/vioira/viorka/internal/agentupdate"
	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/realtime"
	v1 "github.com/vioira/viorka/protocol/v1"
)

const rolloutChange = "agent.rollout"

// Keep the task linked to the immutable plan even if a node re-registers or
// the release catalog changes between enqueue and the first dispatch.
const rolloutTaskMatch = `t.node_id=m.node_id AND t.task_type='agent.update' AND t.idempotency_key=('rollout-' || t.id)
 AND json_extract(t.payload_json,'$.source')='rollout'
 AND json_extract(t.payload_json,'$.target.version')=m.version AND json_extract(t.payload_json,'$.target.sha256')=m.sha256`

const rolloutQueuedMatch = `n.os='linux' AND n.agent_update_capable=1
 AND n.agent_version=json_extract(t.payload_json,'$.from')
 AND (n.agent_update_delivery=1 OR json_extract(t.payload_json,'$.delivery.proxy') IS NULL)
 AND a.version=m.version AND a.sha256=m.sha256 AND a.checked_at>?`

type rolloutNode struct {
	agentupdate.RolloutMember
	deadline, current                     string
	completedAt                           time.Time
	connected, identityMatch, queuedMatch bool
}

type rolloutPlan struct {
	agentupdate.Rollout
	actor            string
	nodes            []rolloutNode
	heartbeatTimeout time.Duration
}

// ConfigureRolloutObserver installs the in-memory health lookup before serving
// requests. Resume and first dispatch also need it between scheduler ticks.
// It must never perform network or database I/O inside a transaction.
func (s *Store) ConfigureRolloutObserver(observe agentupdate.Observe) {
	s.rolloutObserver = observe
}

func (m rolloutNode) signals(observe agentupdate.Observe, clock time.Time, timeout time.Duration) (time.Time, time.Time) {
	if observe == nil {
		return time.Time{}, time.Time{}
	}
	hb, sample := observe(m.NodeID, clock)
	checked := time.Now()
	if !m.connected || !hb.After(m.completedAt) || hb.After(checked) || checked.Sub(hb) > timeout {
		hb = time.Time{}
	}
	if !sample.After(m.completedAt) || sample.After(checked) {
		sample = time.Time{}
	}
	return hb, sample
}

func (m rolloutNode) recoveryProblem(observe agentupdate.Observe, clock time.Time, timeout time.Duration) string {
	if !m.identityMatch || !m.connected || strings.TrimPrefix(m.current, "v") != strings.TrimPrefix(m.Target.Version, "v") {
		return "node_changed"
	}
	if m.Canary || m.State == "observing" {
		if hb, sample := m.signals(observe, clock, timeout); hb.IsZero() || sample.IsZero() {
			return "health_lost"
		}
	}
	return ""
}

func readRollout(ctx context.Context, tx *sql.Tx) (*rolloutPlan, error) {
	var p rolloutPlan
	var timeout int
	err := tx.QueryRowContext(ctx, `SELECT id,actor,starts_at,ends_at,concurrency,state,reason,
		coalesce((SELECT heartbeat_timeout_seconds FROM system_settings WHERE id=1),60)
		FROM agent_rollout WHERE slot=1`).Scan(&p.ID, &p.actor, &p.StartsAt, &p.EndsAt, &p.Concurrency, &p.State, &p.Reason, &timeout)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	p.heartbeatTimeout = time.Duration(timeout) * time.Second
	rows, err := tx.QueryContext(ctx, `SELECT m.node_id,m.arch,m.version,m.sha256,m.canary,coalesce(m.task_id,''),m.heartbeat_at,m.telemetry_at,
        CASE WHEN m.task_id IS NULL THEN 'pending' WHEN t.id IS NULL THEN 'missing'
        WHEN m.recovered=1 AND t.state='succeeded' THEN 'recovered' WHEN t.state='succeeded' THEN 'observing' ELSE t.state END,
        coalesce(t.deadline_at,''),coalesce(t.updated_at,''),coalesce(json_extract(t.result_json,'$.error_code'),t.last_error,''),
        coalesce(n.agent_version,''),coalesce(n.state='online' AND n.agent_management_connected=1,false),
        n.id IS NOT NULL AND coalesce(n.os,'')='linux' AND m.enrolled_at=coalesce(n.enrollment_used_at,'') AND m.arch=coalesce(n.arch,''),
        coalesce((`+rolloutQueuedMatch+`),false)
        FROM agent_rollout_members m LEFT JOIN nodes n ON n.id=m.node_id
        LEFT JOIN tasks t ON t.id=m.task_id AND `+rolloutTaskMatch+`
        LEFT JOIN agent_release_assets a ON a.arch=m.arch
        WHERE m.plan_id=? ORDER BY m.canary DESC,m.node_id`, at(time.Now().Add(-agentReleaseMaxAge)), p.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var m rolloutNode
		var code, updatedAt string
		if err = rows.Scan(&m.NodeID, &m.Arch, &m.Target.Version, &m.Target.SHA256, &m.Canary, &m.TaskID, &m.HeartbeatAt, &m.TelemetryAt, &m.State, &m.deadline, &updatedAt, &code, &m.current, &m.connected, &m.identityMatch, &m.queuedMatch); err != nil {
			return nil, err
		}
		if m.State == "observing" || m.State == "recovered" {
			m.completedAt, err = time.Parse(time.RFC3339Nano, updatedAt)
			if err != nil {
				return nil, err
			}
		}
		switch code {
		case "update_rolled_back", "update_rollback_failed", "update_result_unknown", "update_failed", "deadline_exceeded":
			m.ErrorCode = code
		}
		if m.State == "observing" && p.State == "stopped" {
			m.State = "succeeded"
		}
		p.nodes = append(p.nodes, m)
		p.Nodes = append(p.Nodes, m.RolloutMember)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if len(p.nodes) == 0 {
		return nil, errors.New("Agent rollout has no members")
	}
	return &p, nil
}

func (s *Store) AgentRollout(ctx context.Context) (agentupdate.RolloutStatus, error) {
	out := agentupdate.RolloutStatus{Candidates: []agentupdate.RolloutTarget{}}
	tx, err := s.reader().BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	p, err := readRollout(ctx, tx)
	if err != nil {
		return out, err
	}
	if p != nil {
		out.Plan = &p.Rollout
		if p.State == "running" || p.State == "paused" {
			return out, tx.Commit()
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT n.id,n.arch,a.version,a.sha256,coalesce(n.agent_version,'') FROM nodes n JOIN agent_release_assets a ON `+agentReleaseMatch+`
    WHERE n.agent_update_capable=1 AND n.agent_management_connected=1 AND n.state='online' AND (n.agent_update_proxy='' OR n.agent_update_delivery=1) AND a.checked_at>?
    AND NOT EXISTS (SELECT 1 FROM tasks t WHERE t.node_id=n.id AND t.task_type='agent.update' AND (t.state IN ('queued','dispatched','accepted','running') OR (t.last_error='update_result_unknown' AND t.created_at>=coalesce(n.enrollment_used_at,''))))
    ORDER BY n.id`, at(time.Now().Add(-agentReleaseMaxAge)))
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var c agentupdate.RolloutTarget
		var current string
		if err = rows.Scan(&c.NodeID, &c.Arch, &c.Target.Version, &c.Target.SHA256, &current); err != nil {
			return out, err
		}
		if c.Target.Valid() && c.Target.NewerThan(current) {
			out.Candidates = append(out.Candidates, c)
		}
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	return out, tx.Commit()
}

func validRollout(req agentupdate.RolloutRequest, clock time.Time) bool {
	if len(req.Nodes) < 1 || len(req.Nodes) > 100 || req.Concurrency < 1 || req.Concurrency > 10 || req.StartsAt.IsZero() || !req.EndsAt.After(req.StartsAt) || !req.EndsAt.After(clock) || req.EndsAt.Sub(req.StartsAt) > 7*24*time.Hour || req.EndsAt.After(clock.Add(90*24*time.Hour)) {
		return false
	}
	ids := map[string]bool{}
	canaries := 0
	for _, n := range req.Nodes {
		if n.NodeID == "" || len(n.NodeID) > 128 || ids[n.NodeID] || !n.Target.Valid() || n.Target.Version != req.Nodes[0].Target.Version || (n.Arch != "arm64" && n.Arch != "amd64") {
			return false
		}
		ids[n.NodeID] = true
		if n.Canary {
			canaries++
		}
	}
	return canaries > 0
}

func rolloutAdmin(ctx context.Context, tx *sql.Tx, actor string) (bool, error) {
	var ok bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id=? AND role='admin' AND disabled=0)`, actor).Scan(&ok)
	return ok, err
}

func (s *Store) StartAgentRollout(ctx context.Context, actor string, req agentupdate.RolloutRequest) error {
	if !validRollout(req, time.Now()) {
		return auth.ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if ok, err := rolloutAdmin(ctx, tx, actor); err != nil {
		return err
	} else if !ok {
		return auth.ErrUnauthorized
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM agent_rollout WHERE state IN ('completed','stopped')`); err != nil {
		return err
	}
	id := auth.Random()
	result, err := tx.ExecContext(ctx, `INSERT INTO agent_rollout(slot,id,actor,starts_at,ends_at,concurrency,state) VALUES(1,?,?,?,?,?,'running') ON CONFLICT(slot) DO NOTHING`, id, actor, at(req.StartsAt), at(req.EndsAt), req.Concurrency)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return auth.ErrConflict
	}
	for _, n := range req.Nodes {
		status, err := agentStatus(ctx, tx, n.NodeID)
		if err != nil {
			return err
		}
		if !rolloutReady(status, n.Target) {
			return auth.ErrConflict
		}
		var enrolled string
		// Reserve the target for auto-update even if the operator later stops the plan.
		err = tx.QueryRowContext(ctx, `UPDATE nodes SET agent_update_last_target=? WHERE id=? AND state='online' AND arch=?
            AND NOT EXISTS(SELECT 1 FROM tasks WHERE node_id=nodes.id AND task_type='agent.update' AND last_error='update_result_unknown' AND created_at>=coalesce(nodes.enrollment_used_at,''))
            RETURNING coalesce(enrollment_used_at,'')`, n.Target.Version, n.NodeID, n.Arch).Scan(&enrolled)
		if errors.Is(err, sql.ErrNoRows) {
			return auth.ErrConflict
		}
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO agent_rollout_members(plan_id,node_id,enrolled_at,arch,version,sha256,canary) VALUES(?,?,?,?,?,?,?)`, id, n.NodeID, enrolled, n.Arch, n.Target.Version, n.Target.SHA256, n.Canary); err != nil {
			return err
		}
	}
	if err = audit(ctx, tx, actor, "agent.rollout.start", "agent_rollout", id, map[string]any{"version": req.Nodes[0].Target.Version, "count": len(req.Nodes), "concurrency": req.Concurrency, "starts_at": at(req.StartsAt), "ends_at": at(req.EndsAt)}); err != nil {
		return err
	}
	return s.commitChanges(tx, realtime.Change{Kind: rolloutChange})
}

func rolloutReady(status agentupdate.AgentUpdateStatus, target v1.AgentUpdate) bool {
	return status.Available && status.Online && status.ActiveTask == "" && status.Target != nil && *status.Target == target && (status.Proxy == "" || status.DeliveryCapable)
}

func (s *Store) ControlAgentRollout(ctx context.Context, actor string, c agentupdate.RolloutControl) error {
	if c.ID == "" || len(c.ID) > 128 || (c.Action != "stop" && c.Action != "resume") {
		return auth.ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if ok, err := rolloutAdmin(ctx, tx, actor); err != nil {
		return err
	} else if !ok {
		return auth.ErrUnauthorized
	}
	p, err := readRollout(ctx, tx)
	if err != nil {
		return err
	}
	if p == nil || p.ID != c.ID || (p.State != "running" && p.State != "paused") {
		return auth.ErrConflict
	}
	if c.Action == "resume" {
		if p.State != "paused" || p.EndsAt <= now() {
			return auth.ErrConflict
		}
		for _, n := range p.nodes {
			if n.State == "queued" && (!n.queuedMatch || !n.connected || n.deadline <= now() || n.deadline > p.EndsAt) {
				return auth.ErrConflict
			}
			needsHealth := n.State == "recovered" || n.State == "observing" && time.Since(n.completedAt) >= 10*time.Minute
			if needsHealth && n.recoveryProblem(s.rolloutObserver, time.Now(), p.heartbeatTimeout) != "" {
				return auth.ErrConflict
			}
			if (n.State == "dispatched" || n.State == "accepted" || n.State == "running") && n.deadline <= now() {
				return auth.ErrConflict
			}
			if n.State == "failed" || n.State == "rolled_back" || n.State == "missing" || n.State == "cancelled" || !n.identityMatch {
				return auth.ErrConflict
			}
		}
		if _, err = tx.ExecContext(ctx, `UPDATE agent_rollout SET actor=?,state='running',reason='' WHERE id=?`, actor, p.ID); err != nil {
			return err
		}
		if err = audit(ctx, tx, actor, "agent.rollout.resume", "agent_rollout", p.ID); err != nil {
			return err
		}
	} else {
		if _, err = tx.ExecContext(ctx, `UPDATE agent_rollout SET state='stopped',reason='' WHERE id=?`, p.ID); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE tasks SET state='cancelled',updated_at=? WHERE task_type='agent.update' AND state='queued' AND attempt=0 AND id IN (SELECT task_id FROM agent_rollout_members WHERE plan_id=?)`, now(), p.ID); err != nil {
			return err
		}
		if err = audit(ctx, tx, actor, "agent.rollout.stop", "agent_rollout", p.ID); err != nil {
			return err
		}
	}
	return s.commitChanges(tx, realtime.Change{Kind: rolloutChange}, realtime.Change{Kind: "tasks"})
}

func pauseRollout(ctx context.Context, tx *sql.Tx, id, reason string) error {
	if _, err := tx.ExecContext(ctx, `UPDATE agent_rollout SET state='paused',reason=? WHERE id=?`, reason, id); err != nil {
		return err
	}
	return audit(ctx, tx, "", "agent.rollout.pause", "agent_rollout", id, map[string]any{"reason": reason})
}

// Pause in the same transaction as a failure, force finish or cancellation.
// Another node must not claim a queued sibling during the scheduler interval.
func pauseFailedRollout(ctx context.Context, tx *sql.Tx, changes []realtime.Change) ([]realtime.Change, error) {
	var id, reason string
	err := tx.QueryRowContext(ctx, `SELECT r.id,coalesce(json_extract(t.result_json,'$.error_code'),t.last_error,'')
		FROM agent_rollout r JOIN agent_rollout_members m ON m.plan_id=r.id JOIN tasks t ON t.id=m.task_id
		WHERE r.state='running' AND t.task_type='agent.update' AND t.state IN ('failed','cancelled','rolled_back')
		ORDER BY t.updated_at,t.id LIMIT 1`).Scan(&id, &reason)
	if errors.Is(err, sql.ErrNoRows) {
		return changes, nil
	}
	if err != nil {
		return nil, err
	}
	switch reason {
	case "update_rolled_back", "update_rollback_failed", "update_result_unknown", "update_failed", "deadline_exceeded":
	default:
		reason = "task_failed"
	}
	if err := pauseRollout(ctx, tx, id, reason); err != nil {
		return nil, err
	}
	return append(changes, realtime.Change{Kind: rolloutChange}), nil
}

// AdvanceAgentRollout queues one complete wave only after all prior waves are
// healthy. Task, membership, pinned target, and audit share the same transaction.
func (s *Store) AdvanceAgentRollout(ctx context.Context, observe agentupdate.Observe) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var due bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM agent_rollout WHERE state='running' AND starts_at<=?)`, now()).Scan(&due); err != nil || !due {
		return err
	}
	p, err := readRollout(ctx, tx)
	if err != nil || p == nil || p.State != "running" || p.StartsAt > now() {
		return err
	}
	clock := time.Now()
	pause := func(reason string) error {
		if err := pauseRollout(ctx, tx, p.ID, reason); err != nil {
			return err
		}
		return s.commitChanges(tx, realtime.Change{Kind: rolloutChange})
	}
	if ok, err := rolloutAdmin(ctx, tx, p.actor); err != nil {
		return err
	} else if !ok {
		return pause("admin_changed")
	}
	var pending []rolloutNode
	waiting, changed := false, false
	for _, m := range p.nodes {
		if !m.identityMatch {
			return pause("node_changed")
		}
		switch m.State {
		case "pending":
			if len(pending) < p.Concurrency && (len(pending) == 0 || pending[0].Canary == m.Canary) {
				pending = append(pending, m)
			}
		case "queued", "accepted", "dispatched", "running":
			if m.State == "queued" && (!m.queuedMatch || m.deadline > p.EndsAt) {
				return pause("target_unavailable")
			}
			if m.deadline <= at(clock) {
				return pause("receipt_timeout")
			}
			waiting = true
		case "recovered":
			if reason := m.recoveryProblem(observe, clock, p.heartbeatTimeout); reason != "" {
				return pause(reason)
			}
		case "observing":
			heartbeat, sample := m.signals(observe, clock, p.heartbeatTimeout)
			recovered := !heartbeat.IsZero() && !sample.IsZero() && clock.Sub(m.completedAt) >= time.Minute && strings.TrimPrefix(m.current, "v") == strings.TrimPrefix(m.Target.Version, "v")
			firstHeartbeat := !heartbeat.IsZero() && m.HeartbeatAt == ""
			firstSample := !sample.IsZero() && m.TelemetryAt == ""
			if firstHeartbeat {
				m.HeartbeatAt = at(heartbeat)
			}
			if firstSample {
				m.TelemetryAt = at(sample)
			}
			if recovered || firstHeartbeat || firstSample {
				if _, err = tx.ExecContext(ctx, `UPDATE agent_rollout_members SET heartbeat_at=?,telemetry_at=?,recovered=? WHERE node_id=?`, m.HeartbeatAt, m.TelemetryAt, recovered, m.NodeID); err != nil {
					return err
				}
				changed = true
			}
			if !recovered {
				if clock.Sub(m.completedAt) >= 10*time.Minute {
					return pause("health_timeout")
				}
				waiting = true
			}
		default:
			if m.ErrorCode != "" {
				return pause(m.ErrorCode)
			}
			return pause("task_failed")
		}
	}
	if len(pending) > 0 && p.EndsAt <= at(clock) {
		return pause("window_closed")
	}
	if waiting {
		if !changed {
			return nil
		}
		return s.commitChanges(tx, realtime.Change{Kind: rolloutChange})
	}
	if len(pending) == 0 {
		if _, err = tx.ExecContext(ctx, `UPDATE agent_rollout SET state='completed' WHERE id=?`, p.ID); err != nil {
			return err
		}
		if err = audit(ctx, tx, "", "agent.rollout.complete", "agent_rollout", p.ID); err != nil {
			return err
		}
		return s.commitChanges(tx, realtime.Change{Kind: rolloutChange})
	}
	var statuses []agentupdate.AgentUpdateStatus
	for _, m := range pending {
		status, err := agentStatus(ctx, tx, m.NodeID)
		if err != nil {
			return err
		}
		if !m.connected || !rolloutReady(status, m.Target) {
			return pause("target_unavailable")
		}
		statuses = append(statuses, status)
	}
	changes := []realtime.Change{{Kind: rolloutChange}}
	deadline := min(p.EndsAt, at(clock.Add(10*time.Minute)))
	for i, m := range pending {
		id, err := insertAgentUpdate(ctx, tx, m.NodeID, statuses[i], "rollout", deadline)
		if errors.Is(err, auth.ErrConflict) {
			// Busy node. Roll the whole wave back and reconsider it on the next tick.
			return nil
		}
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE agent_rollout_members SET task_id=? WHERE node_id=?`, id, m.NodeID); err != nil {
			return err
		}
		if err = audit(ctx, tx, p.actor, "agent.update.rollout", "task", id, map[string]any{"plan_id": p.ID, "canary": m.Canary}); err != nil {
			return err
		}
		changes = append(changes, realtime.Change{Kind: "tasks", NodeID: m.NodeID, TaskID: id})
	}
	return s.commitChanges(tx, changes...)
}

func validateRolloutSnapshot(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	p, err := readRollout(ctx, tx)
	if err != nil || p == nil {
		return err
	}
	start, err := time.Parse(time.RFC3339Nano, p.StartsAt)
	if err != nil {
		return err
	}
	end, err := time.Parse(time.RFC3339Nano, p.EndsAt)
	if err != nil {
		return err
	}
	req := agentupdate.RolloutRequest{StartsAt: start, EndsAt: end, Concurrency: p.Concurrency}
	for _, m := range p.nodes {
		req.Nodes = append(req.Nodes, m.RolloutTarget)
	}
	if !validRollout(req, start) {
		return errors.New("invalid Agent rollout in snapshot")
	}
	return tx.Commit()
}

// SuspendUnobservableRollout runs before accepting connections when the Panel
// has disabled telemetry. No pending wave may start without a recovery signal.
func (s *Store) SuspendUnobservableRollout(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id string
	err = tx.QueryRowContext(ctx, `UPDATE agent_rollout SET state='paused',reason='telemetry_disabled' WHERE state='running' RETURNING id`).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if err = audit(ctx, tx, "", "agent.rollout.pause", "agent_rollout", id, map[string]any{"reason": "telemetry_disabled"}); err != nil {
		return err
	}
	return s.commitChanges(tx, realtime.Change{Kind: rolloutChange})
}
