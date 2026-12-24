package storage

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"time"

	"github.com/vioira/viorka/internal/auth"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func singboxGrantMeterSample(ctx context.Context, tx *sql.Tx, grant string, credential, version, revision uint64) (string, error) {
	var sampled string
	err := tx.QueryRowContext(ctx, `SELECT coalesce(max(sampled_at),'') FROM singbox_grant_meters
 WHERE grant_id=? AND credential_version=? AND intent_version=? AND base_revision=? AND active=1`, grant, credential, version, revision).Scan(&sampled)
	return sampled, err
}

type singboxMeterPosition struct {
	user, generation, sampledAt string
	up, down, accounted         int64
	intent, credential, base    uint64
	final, missing, held        bool
}

func observeSingboxGrant(ctx context.Context, tx *sql.Tx, engine string, revision uint64, state *v1.EngineSingboxGrantState, clock time.Time) error {
	var user string
	var current uint64
	var isolated bool
	err := tx.QueryRowContext(ctx, `SELECT user_id,version,restore_pending FROM shared_user_grants WHERE engine_id=? AND service_id=? AND id=?`,
		engine, state.ServiceID, state.GrantID).Scan(&user, &current, &isolated)
	if errors.Is(err, sql.ErrNoRows) || isolated {
		return auth.ErrConflict
	}
	if err != nil {
		return err
	}
	if current < state.Version {
		return auth.ErrConflict
	}
	var currentMeter singboxMeterPosition
	err = tx.QueryRowContext(ctx, `SELECT generation,intent_version,credential_version,sampled_at FROM singbox_grant_meters
 WHERE engine_id=? AND grant_id=? AND service_id=? AND active=1`, engine, state.GrantID, state.ServiceID).Scan(&currentMeter.generation, &currentMeter.intent, &currentMeter.credential, &currentMeter.sampledAt)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if currentMeter.intent > state.Version {
		return auth.ErrConflict
	}
	if currentMeter.generation != "" {
		retired := !state.Present || currentMeter.credential != state.CredentialVersion
		sameCounter := state.Meter != nil && currentMeter.generation == state.Meter.Generation && !retired
		if sameCounter {
			// The Agent may replay the initial baseline after ordinary sampling
			// advanced it. Re-bind the intent/revision without changing totals.
			if _, err := tx.ExecContext(ctx, `UPDATE singbox_grant_meters SET intent_version=?,base_revision=? WHERE engine_id=? AND grant_id=? AND active=1`, state.Version, revision, engine, state.GrantID); err != nil {
				return err
			}
		} else if _, err := tx.ExecContext(ctx, `UPDATE singbox_grant_meters SET active=0,retired=?,gap=CASE WHEN ?=1 THEN gap ELSE 1 END,
 held_at_retirement=CASE WHEN EXISTS(SELECT 1 FROM singbox_admission_blocks b WHERE b.grant_id=singbox_grant_meters.grant_id
 AND b.credential_version=singbox_grant_meters.credential_version AND b.confirmed=1) THEN 1 ELSE 0 END
 WHERE engine_id=? AND grant_id=? AND active=1`,
			retired, retired, engine, state.GrantID); err != nil {
			return err
		} else if !retired {
			if err := markSingboxTrafficGap(ctx, tx, user, currentMeter.sampledAt, clock); err != nil {
				return err
			}
		}
	}
	if m := state.Meter; m != nil && (currentMeter.generation != m.Generation || currentMeter.credential != state.CredentialVersion) {
		// Every present reply includes the actual kernel baseline. An old
		// result may still seed accounting for a real, briefly applied grant.
		// The grant's subscriber observation below remains version-fenced.
		if _, err := tx.ExecContext(ctx, `INSERT INTO singbox_grant_meters(engine_id,service_id,grant_id,user_id,credential_version,intent_version,base_revision,generation,uplink,downlink,sampled_at,gap)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, engine, state.ServiceID, state.GrantID, user, state.CredentialVersion, state.Version, revision, m.Generation, m.Uplink, m.Downlink, at(clock),
			currentMeter.generation != "" && currentMeter.credential == state.CredentialVersion); err != nil {
			return constraint(err)
		}
	}
	if current == state.Version {
		_, err = tx.ExecContext(ctx, `UPDATE shared_user_grants SET observed_version=?,observed_revision=?,observed_present=?,last_error='',next_check='' WHERE engine_id=? AND id=? AND version=?`,
			state.Version, revision, state.Present, engine, state.GrantID, state.Version)
		return err
	}
	return nil
}

// Record a running sample only against a confirmed local enrollment. An
// epoch change establishes a new baseline and marks the lost interval unknown.
func recordSingboxGrantUsage(ctx context.Context, tx *sql.Tx, node string, item *v1.TelemetryEngineUserTraffic, sampled, clock time.Time, changed *bool) error {
	if item.CredentialVersion == nil || item.EngineRevision == nil || *item.CredentialVersion > item.Version || sampled.After(clock.Add(time.Minute)) {
		return nil
	}
	sample := &v1.EngineSingboxCounter{ServiceID: item.ServiceID, GrantID: item.GrantID, CredentialVersion: *item.CredentialVersion, Generation: item.Generation, Uplink: item.Uplink, Downlink: item.Downlink}
	if !v1.ValidSingboxCounter(sample) {
		return nil
	}
	var engineVersion string
	var p singboxMeterPosition
	err := tx.QueryRowContext(ctx, `SELECT m.user_id,m.generation,m.uplink,m.downlink,m.accounted,m.sampled_at,e.version,
 EXISTS(SELECT 1 FROM singbox_admission_blocks b WHERE b.grant_id=m.grant_id AND b.credential_version=m.credential_version AND b.confirmed=1)
 FROM singbox_grant_meters m JOIN engines e ON e.id=m.engine_id JOIN shared_user_grants g ON g.id=m.grant_id
 WHERE e.node_id=? AND e.name='sing-box' AND e.version IS NOT NULL AND e.ownership='managed' AND e.singbox_metering=1
 AND e.observed_revision=m.base_revision AND e.status='running' AND e.run_intent='running' AND g.restore_pending=0
 AND NOT EXISTS(SELECT 1 FROM singbox_admission_blocks x JOIN singbox_admission a ON a.engine_id=x.engine_id
      WHERE x.engine_id=m.engine_id AND x.grant_id=m.grant_id AND x.requested!=x.confirmed
      AND a.phase IN ('apply','inspect') AND a.sequence!=a.confirmed_sequence)
 AND NOT EXISTS(SELECT 1 FROM subscription_restore_engines z WHERE z.engine_id=e.id AND z.state!='matched')
 AND m.engine_id=? AND m.service_id=? AND m.grant_id=? AND m.intent_version=? AND m.credential_version=? AND m.base_revision=? AND m.active=1`,
		node, item.EngineID, item.ServiceID, item.GrantID, item.Version, sample.CredentialVersion, *item.EngineRevision).Scan(&p.user, &p.generation, &p.up, &p.down, &p.accounted, &p.sampledAt, &engineVersion, &p.held)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !v1.EngineVersionSupported("sing-box", engineVersion) {
		return nil
	}
	if err != nil {
		return err
	}
	when := at(sampled)
	if when <= p.sampledAt {
		return nil
	}
	if p.generation != sample.Generation {
		var previous bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM singbox_grant_meters WHERE grant_id=? AND credential_version=? AND generation=?)`,
			item.GrantID, sample.CredentialVersion, sample.Generation).Scan(&previous); err != nil || previous {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE singbox_grant_meters SET active=0,gap=1 WHERE grant_id=? AND active=1`, item.GrantID); err != nil {
			return err
		}
		if err := markSingboxTrafficGap(ctx, tx, p.user, p.sampledAt, sampled); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO singbox_grant_meters(engine_id,service_id,grant_id,user_id,credential_version,intent_version,base_revision,generation,uplink,downlink,sampled_at,gap)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,1)`, item.EngineID, item.ServiceID, item.GrantID, p.user, sample.CredentialVersion, item.Version, *item.EngineRevision, sample.Generation, sample.Uplink, sample.Downlink, when)
		return err
	}
	if sample.Uplink < uint64(p.up) || sample.Downlink < uint64(p.down) {
		if err := markSingboxTrafficGap(ctx, tx, p.user, p.sampledAt, sampled); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE singbox_grant_meters SET gap=1 WHERE grant_id=? AND active=1`, item.GrantID)
		return err
	}
	accounted, err := chargeSingboxDelta(ctx, tx, p, sample, sampled, clock, continuousCounter, changed)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE singbox_grant_meters SET uplink=?,downlink=?,accounted=?,sampled_at=? WHERE grant_id=? AND active=1`, sample.Uplink, sample.Downlink, accounted, when, item.GrantID)
	return err
}

func markSingboxTrafficGap(ctx context.Context, tx *sql.Tx, user, previous string, sampled time.Time) error {
	return recordMemberTrafficTx(ctx, tx, user, "subscription", previous, sampled, sampled, missingCounter, trafficBytes{})
}

func chargeSingboxDelta(ctx context.Context, tx *sql.Tx, p singboxMeterPosition, sample *v1.EngineSingboxCounter, sampled, clock time.Time, source trafficSource, changed *bool) (int64, error) {
	var used, limit int64
	var period string
	var day int
	err := tx.QueryRowContext(ctx, `SELECT used_bytes,period_start,reset_day,limit_bytes FROM user_quotas WHERE user_id=? AND kind='subscription'`, p.user).Scan(&used, &period, &day, &limit)
	if err != nil {
		return 0, err
	}
	start := quotaPeriodStart(clock, day)
	when := at(sampled)
	var delta, up int64
	billable := !p.held && when >= start && p.sampledAt >= start
	if billable {
		up = int64(sample.Uplink) - p.up
		down := int64(sample.Downlink) - p.down
		delta = up + min(down, math.MaxInt64-up)
	}
	if changed != nil && limit > 0 {
		cutoff := max(start, at(clock.Add(-quotaMeterMaxAge)))
		*changed = p.sampledAt < cutoff && when >= cutoff || used < limit && delta >= limit-used || period < start
	}
	if period < start {
		used = 0
	}
	charged, upload := min(delta, math.MaxInt64-used), min(up, math.MaxInt64-used)
	if period < start || delta > 0 {
		if _, err = tx.ExecContext(ctx, `UPDATE user_quotas SET upload_bytes=(CASE WHEN period_start<? THEN 0 ELSE upload_bytes END)+?,used_bytes=?,period_start=? WHERE user_id=? AND kind='subscription'`, start, upload, used+charged, start, p.user); err != nil {
			return 0, err
		}
	}
	if billable && (delta == 0 || charged > 0) {
		charge := trafficBytes{upload: upload, download: charged - upload}
		if err := recordMemberTrafficTx(ctx, tx, p.user, "subscription", p.sampledAt, sampled, clock, source, charge); err != nil {
			return 0, err
		}
	}
	return p.accounted + min(delta, math.MaxInt64-p.accounted), nil
}

// Final readings are committed alongside usage before any settlement task is
// eligible. The frozen receipt is retained after settlement to reject replays
// with different totals and to keep the per-grant usage history.
func finalizeSingboxTail(ctx context.Context, tx *sql.Tx, engine string, sample *v1.EngineSingboxCounter, clock time.Time) error {
	var p singboxMeterPosition
	err := tx.QueryRowContext(ctx, `SELECT user_id,uplink,downlink,accounted,sampled_at,final,missing,held_at_retirement FROM singbox_grant_meters
 WHERE engine_id=? AND service_id=? AND grant_id=? AND credential_version=? AND generation=? AND retired=1`,
		engine, sample.ServiceID, sample.GrantID, sample.CredentialVersion, sample.Generation).Scan(&p.user, &p.up, &p.down, &p.accounted, &p.sampledAt, &p.final, &p.missing, &p.held)
	if errors.Is(err, sql.ErrNoRows) {
		return finalizeUnobservedSingboxEpoch(ctx, tx, engine, sample, clock)
	}
	if err != nil {
		return err
	}
	if p.final {
		if p.missing != sample.Missing || (!sample.Missing && (uint64(p.up) != sample.Uplink || uint64(p.down) != sample.Downlink)) {
			return auth.ErrConflict
		}
		return nil
	}
	when := at(clock)
	if sample.Missing || sample.Uplink < uint64(p.up) || sample.Downlink < uint64(p.down) {
		if err := markSingboxTrafficGap(ctx, tx, p.user, p.sampledAt, clock); err != nil {
			return err
		}
	}
	if sample.Missing {
		_, err = tx.ExecContext(ctx, `UPDATE singbox_grant_meters SET final=1,missing=1,gap=1 WHERE grant_id=? AND credential_version=? AND generation=?`, sample.GrantID, sample.CredentialVersion, sample.Generation)
		return err
	}
	if sample.Uplink < uint64(p.up) || sample.Downlink < uint64(p.down) {
		// An in-place kernel reset can preserve the daemon's generation token.
		// Close with the exact returned final tuple and retain only prior charges.
		_, err = tx.ExecContext(ctx, `UPDATE singbox_grant_meters SET final=1,gap=1,uplink=?,downlink=?,sampled_at=? WHERE grant_id=? AND credential_version=? AND generation=?`,
			sample.Uplink, sample.Downlink, when, sample.GrantID, sample.CredentialVersion, sample.Generation)
		return err
	}
	accounted, err := chargeSingboxDelta(ctx, tx, p, sample, clock, clock, retiredCounter, nil)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE singbox_grant_meters SET final=1,uplink=?,downlink=?,accounted=?,sampled_at=? WHERE grant_id=? AND credential_version=? AND generation=?`,
		sample.Uplink, sample.Downlink, accounted, when, sample.GrantID, sample.CredentialVersion, sample.Generation)
	return err
}

// A cold restart can replace a counter before the first active telemetry from
// the new epoch reaches Panel. Only a known, unambiguous pending retirement
// may close with a new epoch. Record the gap without guessing a byte delta.
func finalizeUnobservedSingboxEpoch(ctx context.Context, tx *sql.Tx, engine string, sample *v1.EngineSingboxCounter, clock time.Time) error {
	var p singboxMeterPosition
	err := tx.QueryRowContext(ctx, `SELECT user_id,generation,intent_version,base_revision,sampled_at FROM singbox_grant_meters
 WHERE engine_id=? AND service_id=? AND grant_id=? AND credential_version=? AND retired=1 AND final=0
 AND (SELECT count(*) FROM singbox_grant_meters WHERE grant_id=? AND credential_version=? AND retired=1 AND final=0)=1`,
		engine, sample.ServiceID, sample.GrantID, sample.CredentialVersion, sample.GrantID, sample.CredentialVersion).Scan(&p.user, &p.generation, &p.intent, &p.base, &p.sampledAt)
	if errors.Is(err, sql.ErrNoRows) {
		return auth.ErrConflict
	}
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE singbox_grant_meters SET retired=0,gap=1 WHERE grant_id=? AND credential_version=? AND generation=?`, sample.GrantID, sample.CredentialVersion, p.generation); err != nil {
		return err
	}
	if err := markSingboxTrafficGap(ctx, tx, p.user, p.sampledAt, clock); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO singbox_grant_meters(engine_id,service_id,grant_id,user_id,credential_version,intent_version,base_revision,generation,uplink,downlink,sampled_at,active,retired,final,gap,missing)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,0,1,1,1,?)`, engine, sample.ServiceID, sample.GrantID, p.user, sample.CredentialVersion, p.intent, p.base, sample.Generation, sample.Uplink, sample.Downlink, at(clock), sample.Missing)
	if err != nil {
		return constraint(err)
	}
	return nil
}

func unsettledSingboxTails(ctx context.Context, tx *sql.Tx, engine string) ([]*v1.EngineSingboxCounter, error) {
	rows, err := tx.QueryContext(ctx, `SELECT service_id,grant_id,credential_version,generation,CASE WHEN missing=1 THEN 0 ELSE uplink END,CASE WHEN missing=1 THEN 0 ELSE downlink END,missing
 FROM singbox_grant_meters WHERE engine_id=? AND final=1 AND settled=0 ORDER BY grant_id,credential_version,generation LIMIT ?`, engine, v1.MaxSingboxUserChanges)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var samples []*v1.EngineSingboxCounter
	for rows.Next() {
		sample := new(v1.EngineSingboxCounter)
		if err := rows.Scan(&sample.ServiceID, &sample.GrantID, &sample.CredentialVersion, &sample.Generation, &sample.Uplink, &sample.Downlink, &sample.Missing); err != nil {
			return nil, err
		}
		samples = append(samples, sample)
	}
	return samples, rows.Err()
}

func confirmSingboxTail(ctx context.Context, tx *sql.Tx, engine string, sample *v1.EngineSingboxCounter) error {
	result, err := tx.ExecContext(ctx, `UPDATE singbox_grant_meters SET settled=1
 WHERE engine_id=? AND service_id=? AND grant_id=? AND credential_version=? AND generation=? AND final=1 AND missing=?
 AND (missing=1 OR (uplink=? AND downlink=?))`, engine, sample.ServiceID, sample.GrantID, sample.CredentialVersion, sample.Generation, sample.Missing, sample.Uplink, sample.Downlink)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return auth.ErrConflict
	}
	return nil
}
