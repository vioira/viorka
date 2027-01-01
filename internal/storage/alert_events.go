package storage

import (
	"context"
	"database/sql"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/vioira/viorka/internal/alerts"
	"github.com/vioira/viorka/internal/realtime"
	v1 "github.com/vioira/viorka/protocol/v1"
)

// Windows belong to the admitted telemetry run. Commit the incident, inbox
// entry and all channel jobs together before advancing admission watermarks.
func (s *Store) EvaluateAlerts(ctx context.Context, b v1.TelemetryBatch, c v1.TelemetrySettings, http bool, floor [3]uint64, now time.Time, w *alerts.Windows) error {
	if cfg := s.monitoringCache.alerts.Load(); cfg != nil && !cfg.metricRules {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cfg, node, err := s.metricAlertInputs(ctx, b.NodeID)
	if err != nil || node == nil {
		return err
	}
	evaluate := func() (alerts.Windows, []alerts.Decision) {
		next := w.Candidate()
		decisions := next.Evaluate(cfg.Rules, b, c, http, floor, now, node.categories...)
		return next, decisions
	}
	next, decisions := evaluate()
	publish := func() {
		*w = next
		s.recordAlertReadings(b.NodeID, next.Readings(), now)
	}
	if !slices.ContainsFunc(decisions, func(d alerts.Decision) bool {
		_, _, update := node.states[d.Rule.ID].transition(cfg.Config, d, now)
		return update
	}) {
		publish()
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	previous := node
	// Configuration, membership or a persisted incident may have changed as
	// this frame was being evaluated. Re-evaluate against the writer's snapshot.
	cfg, node, err = s.loadMetricAlertNode(ctx, tx, b.NodeID)
	if err != nil || node == nil {
		return err
	}
	if previous != node {
		next, decisions = evaluate()
	}
	var name string
	if err = tx.QueryRowContext(ctx, "SELECT name FROM nodes WHERE id=?", b.NodeID).Scan(&name); err != nil {
		return err
	}
	changed := false
	states := maps.Clone(node.states)
	for _, d := range decisions {
		state := states[d.Rule.ID]
		sent, err := state.apply(ctx, tx, cfg.Config, b.NodeID, name, d, now)
		if err != nil {
			return err
		}
		states[d.Rule.ID] = state
		changed = changed || sent
	}
	cfg.forgetMetricNode(b.NodeID)
	if err = s.commitAlertEvents(tx, changed); err == nil {
		publish()
	}
	return err
}
func (s *Store) commitAlertEvents(tx *sql.Tx, changed bool, changes ...realtime.Change) error {
	if changed {
		changes = append(changes, realtime.Change{Kind: "notifications"}, realtime.Change{Kind: "alert.delivery"})
	}
	return s.commitChanges(tx, changes...)
}
func applyAlert(ctx context.Context, tx *sql.Tx, c alerts.Config, node, name string, d alerts.Decision, now time.Time) (bool, error) {
	st, e := readAlertState(ctx, tx, d.Rule.ID, node)
	if e != nil {
		return false, e
	}
	return st.apply(ctx, tx, c, node, name, d, now)
}

type alertState struct{ start, sent, last, period int64 }

func readAlertState(ctx context.Context, tx *sql.Tx, id, node string) (*alertState, error) {
	var st alertState
	e := tx.QueryRowContext(ctx, "SELECT started_ms,last_sent_ms,evaluated_ms,period_ms FROM alert_states WHERE rule_id=? AND node_id=?", id, node).Scan(&st.start, &st.sent, &st.last, &st.period)
	if errors.Is(e, sql.ErrNoRows) {
		e = nil
	}
	return &st, e
}
func (st alertState) transition(c alerts.Config, d alerts.Decision, now time.Time) (alertState, string, bool) {
	start, sent, last, period := st.start, st.sent, st.last, st.period
	ms := d.At.UnixMilli()
	if c.Silenced(d.Rule.ID, now) && d.High {
		return st, "", false
	}
	if ms <= last {
		return st, "", false
	}
	oldStart := start
	newPeriod := period != 0 && d.Period != period
	// A new cycle can end the previous incident even if the first sample
	// straddled the reset. Moving a configured start back is not a reset.
	reset := newPeriod && d.Rule.Metric == "monthly" && d.Period > last && d.Period <= ms
	if newPeriod {
		start = 0
	}
	state := ""
	switch {
	case d.High && start == 0:
		start = ms
		if d.Rule.Metric == "offline" {
			start -= int64(d.Value * 60000)
		}
		state = "trigger"
	case d.High && d.Rule.RepeatMinutes > 0 && now.UnixMilli()-sent >= int64(d.Rule.RepeatMinutes)*60000:
		state = "repeat"
	case d.Normal && (start != 0 || newPeriod) || reset:
		start = 0
		if oldStart > 0 && d.Rule.Recovery {
			state = "recovery"
		}
	default:
		return st, "", false
	}
	if state != "" {
		sent = now.UnixMilli()
	}
	return alertState{start, sent, ms, d.Period}, state, true
}

func (st *alertState) apply(ctx context.Context, tx *sql.Tx, c alerts.Config, node, name string, d alerts.Decision, now time.Time) (bool, error) {
	next, state, update := st.transition(c, d, now)
	if !update {
		return false, nil
	}
	oldStart := st.start
	if _, e := tx.ExecContext(ctx, `INSERT INTO alert_states(rule_id,node_id,started_ms,last_sent_ms,evaluated_ms,period_ms) VALUES(?,?,?,?,?,?) ON CONFLICT(rule_id,node_id) DO UPDATE SET started_ms=excluded.started_ms,last_sent_ms=excluded.last_sent_ms,evaluated_ms=excluded.evaluated_ms,period_ms=excluded.period_ms`, d.Rule.ID, node, next.start, next.sent, next.last, next.period); e != nil {
		return false, e
	}
	*st = next
	if state == "" || c.Silenced(d.Rule.ID, now) {
		return false, nil
	}
	started := next.start
	if state == "recovery" {
		started = oldStart
	}
	if d.Rule.Metric == "offline" && state != "recovery" {
		started = next.last - int64(d.Value*60000)
	}
	zone, e := time.LoadLocation(c.Timezone)
	if e != nil {
		return false, e
	}
	var msg alerts.Message
	for _, t := range c.Templates {
		if t.ID == d.Rule.Template {
			msg = t.Render(state, name, d.Rule, d.Value, d.At, time.UnixMilli(started), zone)
			break
		}
	}
	if e = insertNotice(ctx, tx, node, "viewer", "", state, msg, d.At); e != nil {
		return false, e
	}
	for _, id := range d.Rule.Channels {
		if e = enqueueAlert(ctx, tx, id, msg, now); e != nil {
			return false, e
		}
	}
	return true, nil
}
