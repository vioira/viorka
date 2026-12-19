package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"sync"
	"time"

	"github.com/vioira/viorka/internal/monitoring"
	"github.com/vioira/viorka/internal/realtime"
	"github.com/vioira/viorka/internal/subscription"
	v1 "github.com/vioira/viorka/protocol/v1"
)

// ConfigureServiceMeters is set once at startup. Without a reader, existing
// quotas still apply and a new finite assignment cannot be committed.
func (s *Store) ConfigureServiceMeters(reader monitoring.ServiceMeterReader) {
	s.serviceMeters = reader
}

type meterBinding struct {
	assigned        string
	revision        uint64
	day             int
	finite, applied bool
}

func memberMeterBindings(ctx context.Context, tx *sql.Tx, member string) (map[subscription.ServiceRef]meterBinding, error) {
	rows, err := tx.QueryContext(ctx, `SELECT e.node_id,b.engine_id,b.service_id,b.assigned_at,e.observed_revision,q.reset_day,q.limit_bytes>0,
        e.ownership='managed' AND e.status IN ('running','stopped') AND e.observed_revision>0
        AND EXISTS (SELECT 1 FROM engine_targets t JOIN json_each(t.public_snapshot,'$.services') j ON json_extract(j.value,'$.id')=b.service_id
        WHERE t.engine_id=e.id AND t.revision<=e.observed_revision AND t.sync_error='')
        AND NOT EXISTS (SELECT 1 FROM engine_operations o WHERE o.engine_id=e.id AND o.active=1)
        AND NOT EXISTS (SELECT 1 FROM subscription_restore_engines z WHERE z.engine_id=e.id AND z.state!='matched')
        FROM quota_subscription_services b JOIN user_quotas q ON q.user_id=b.user_id AND q.kind='subscription'
        JOIN engines e ON e.id=b.engine_id WHERE b.user_id=?`, member)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	bindings := make(map[subscription.ServiceRef]meterBinding)
	for rows.Next() {
		var ref subscription.ServiceRef
		var b meterBinding
		if err := rows.Scan(&ref.NodeID, &ref.EngineID, &ref.ServiceID, &b.assigned, &b.revision, &b.day, &b.finite, &b.applied); err != nil {
			return nil, err
		}
		bindings[ref] = b
	}
	return bindings, rows.Err()
}

// The previous assignment is a fence when an unlimited service becomes
// metered. New links receive a fresh assigned_at on the final transaction.
type meterTarget struct {
	subscription.ServiceRef
	revision uint64
	previous string
	day      int
}

type memberBaseline struct {
	sample     *v1.TelemetryServiceMeterSample
	at         time.Time
	done       <-chan struct{}
	generation uint64
}

func (s *Store) checkMeterSessions(ctx context.Context, readings map[meterTarget]memberBaseline) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	now := time.Now()
	for t, r := range readings {
		select {
		case <-r.done:
			return monitoring.MeterOffline
		default:
		}
		if r.done == nil || r.generation != s.AgentSessionGeneration(t.NodeID) {
			return monitoring.MeterOffline
		}
		if r.at.Before(now.Add(-8*time.Second)) || r.at.Before(quotaPeriodBoundary(now, t.day)) {
			return monitoring.MeterTimeout
		}
	}
	return nil
}

func (s *Store) readMemberBaselines(ctx context.Context, targets map[meterTarget]string) (map[meterTarget]memberBaseline, error) {
	if s.serviceMeters == nil {
		return nil, monitoring.MeterOffline
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	type batch struct {
		node       string
		generation uint64
		request    v1.TelemetryServiceMeterRequest
		targets    []meterTarget
		reading    monitoring.ServiceMeterReading
		err        error
	}
	batches := make(map[string]*batch)
	for t := range targets {
		b := batches[t.NodeID]
		if b == nil {
			b = &batch{node: t.NodeID, generation: s.AgentSessionGeneration(t.NodeID)}
			batches[t.NodeID] = b
		}
		b.targets = append(b.targets, t)
		b.request.Targets = append(b.request.Targets, &v1.TelemetryServiceMeterTarget{EngineID: t.EngineID, ServiceID: t.ServiceID, Revision: t.revision})
	}
	work := make(chan *batch, len(batches))
	for _, b := range batches {
		work <- b
	}
	close(work)
	var wg sync.WaitGroup
	for range min(4, len(batches)) {
		wg.Go(func() {
			for b := range work {
				if ctx.Err() != nil {
					return
				}
				start := time.Now()
				b.reading, b.err = s.serviceMeters.ReadServiceMeters(ctx, b.node, b.request)
				if b.err != nil {
					continue
				}
				r := b.reading.Result
				raw, err := json.Marshal(r)
				if err != nil || !b.request.Valid() || v1.ValidateTelemetryJSON(raw, "TelemetryServiceMeterResult", false) != nil || !r.Matches(b.request) {
					b.err = monitoring.MeterChanged
				} else if r.Status != v1.ServiceMeterReady {
					b.err = monitoring.ServiceMeterError(r.Status)
				} else if r.SampledAt.Before(start.Add(-2*time.Second)) || r.SampledAt.After(time.Now().Add(2*time.Second)) {
					b.err = monitoring.MeterTimeout
				}
			}
		})
	}
	wg.Wait()
	if ctx.Err() != nil {
		return nil, monitoring.MeterTimeout
	}
	readings := make(map[meterTarget]memberBaseline, len(targets))
	for _, b := range batches {
		if b.err != nil {
			return nil, b.err
		}
		for i, t := range b.targets {
			readings[t] = memberBaseline{b.reading.Result.Samples[i], b.reading.Result.SampledAt, b.reading.Done, b.generation}
		}
	}
	return readings, s.checkMeterSessions(ctx, readings)
}

func saveMemberBaseline(ctx context.Context, tx *sql.Tx, member string, t meterTarget, assigned string, r memberBaseline) error {
	item := r.sample
	if t.previous == "" {
		// The counter may already include another member's usage. Retain the
		// measured value as an offset and never charge it to this assignment.
		var superseded bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM service_quota_cursors
			WHERE engine_id=? AND service_id=? AND sampled_at>=?)`, t.EngineID, t.ServiceID, at(r.at)).Scan(&superseded); err != nil {
			return err
		}
		if superseded {
			return monitoring.MeterChanged
		}
		return saveQuotaCursor(ctx, tx, t.EngineID, t.ServiceID, member, "subscription", item.CounterEpoch, int64(item.Bytes), at(r.at), assigned)
	}
	// Enabling a cap on a live assignment must also account for the final
	// interval since its previous sample, with the usual epoch/period rules.
	activity := &v1.TelemetryEngineServiceActivity{EngineID: t.EngineID, ServiceID: t.ServiceID, Revision: t.revision, Bytes: &item.Bytes, CounterEpoch: item.CounterEpoch}
	if _, err := recordQuotaCounter(ctx, tx, t.NodeID, activity, r.at, time.Now()); err != nil {
		return err
	}
	var ok bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM service_quota_cursors WHERE engine_id=? AND service_id=? AND user_id=?
        AND kind='subscription' AND assigned_at=? AND sampled_at=? AND counter_epoch=? AND total_bytes=?)`,
		t.EngineID, t.ServiceID, member, assigned, at(r.at), item.CounterEpoch, item.Bytes).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return monitoring.MeterChanged
	}
	return nil
}

// edit must perform only transactional work. Run the normal authorization and
// ownership checks first, then roll back before any WSS I/O. Only a change
// requiring new meters is replayed. No token, audit or task escapes the preview.
func (s *Store) editMeteredMember(ctx context.Context, actor, member string, edit, finish func(*sql.Tx) error, changes ...realtime.Change) error {
	var readings map[meterTarget]memberBaseline
	for {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if _, err = subscriptionActor(ctx, tx, actor, true); err != nil {
			return err
		}
		before, err := memberMeterBindings(ctx, tx, member)
		if err != nil {
			return err
		}
		if err = edit(tx); err != nil {
			return err
		}
		after, err := memberMeterBindings(ctx, tx, member)
		if err != nil {
			return err
		}
		targets := make(map[meterTarget]string)
		for ref, b := range after {
			prev := before[ref]
			if !b.finite || prev.finite && prev.assigned == b.assigned {
				continue
			}
			if !b.applied {
				return monitoring.MeterChanged
			}
			t := meterTarget{ServiceRef: ref, revision: b.revision, day: b.day}
			if prev.assigned == b.assigned {
				t.previous = prev.assigned
			}
			targets[t] = b.assigned
		}
		if readings == nil && len(targets) > 0 {
			if err = tx.Rollback(); err != nil {
				return err
			}
			readings, err = s.readMemberBaselines(ctx, targets)
			if err != nil {
				return err
			}
			continue
		}
		if len(readings) != len(targets) {
			return monitoring.MeterChanged
		}
		for target, assigned := range targets {
			r, ok := readings[target]
			if !ok {
				return monitoring.MeterChanged
			}
			if err = saveMemberBaseline(ctx, tx, member, target, assigned, r); err != nil {
				return err
			}
		}
		if err = finish(tx); err != nil {
			return err
		}
		if err = s.checkMeterSessions(ctx, readings); err != nil {
			return err
		}
		return s.commitChanges(tx, changes...)
	}
}
