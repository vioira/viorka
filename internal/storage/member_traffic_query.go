package storage

import (
	"context"
	"database/sql"
	"errors"
	"math/big"
	"time"

	"github.com/vioira/viorka/internal/subscription"
)

func (s *Store) MemberTraffic(ctx context.Context, actor, user string, q subscription.MemberTrafficQuery) (subscription.MemberTraffic, error) {
	tx, err := s.reader().BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return subscription.MemberTraffic{}, err
	}
	defer tx.Rollback()
	if _, err = subscriptionActor(ctx, tx, actor, true); err != nil {
		return subscription.MemberTraffic{}, err
	}
	out, err := memberTrafficTx(ctx, tx, user, q, time.Now())
	if err != nil {
		return subscription.MemberTraffic{}, err
	}
	return out, tx.Commit()
}

func (s *Store) PortalTraffic(ctx context.Context, token string, q subscription.MemberTrafficQuery) (subscription.MemberTraffic, error) {
	if !subscription.ValidToken(token) {
		return subscription.MemberTraffic{}, subscription.ErrNotFound
	}
	tx, err := s.reader().BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return subscription.MemberTraffic{}, err
	}
	defer tx.Rollback()
	user, _, err := portalMemberTx(ctx, tx, token)
	if err != nil {
		return subscription.MemberTraffic{}, err
	}
	out, err := memberTrafficTx(ctx, tx, user, q, time.Now())
	if err != nil {
		return subscription.MemberTraffic{}, err
	}
	return out, tx.Commit()
}

// Only fixed, whole-hour offsets are allowed. They change calendar boundaries
// but never the retained UTC hours, usage counters, or billing period.
func memberTrafficWindow(q subscription.MemberTrafficQuery, clock, available time.Time) (subscription.MemberTraffic, error) {
	var out subscription.MemberTraffic
	switch q.Kind {
	case "":
		q.Kind = "subscription"
	case "subscription", "relay":
	default:
		return out, subscription.ErrInvalid
	}
	loc := time.UTC
	switch q.TZ {
	case "", "UTC":
		q.TZ = "UTC"
	case "Asia/Shanghai":
		loc = time.FixedZone(q.TZ, 8*3600)
	default:
		return out, subscription.ErrInvalid
	}
	clock, available = clock.In(loc), available.In(loc)
	day := func(t time.Time) time.Time { return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc) }
	today, earliest := day(clock), day(available)
	var start, end time.Time
	switch q.Granularity {
	case "", "day":
		q.Granularity = "day"
		if q.Date != "" {
			return out, subscription.ErrInvalid
		}
		end = today.AddDate(0, 0, 1)
		switch q.Range {
		case "", "7d", "30d":
			if q.Month != "" {
				return out, subscription.ErrInvalid
			}
			days := 7
			if q.Range == "30d" {
				days = 30
			}
			start = end.AddDate(0, 0, -days)
		case "month":
			if q.Month == "" {
				q.Month = today.Format("2006-01")
			}
			var err error
			start, err = time.ParseInLocation("2006-01", q.Month, loc)
			if err != nil {
				return out, subscription.ErrInvalid
			}
			end = start.AddDate(0, 1, 0)
		default:
			return out, subscription.ErrInvalid
		}
	case "hour":
		if q.Range != "" || q.Month != "" {
			return out, subscription.ErrInvalid
		}
		var err error
		start, err = time.ParseInLocation(time.DateOnly, q.Date, loc)
		if err != nil {
			return out, subscription.ErrInvalid
		}
		end = start.AddDate(0, 0, 1)
	default:
		return out, subscription.ErrInvalid
	}
	if start.After(today) || !end.After(earliest) {
		return out, subscription.ErrInvalid
	}
	if start.Before(earliest) {
		start = earliest
	}
	if q.Granularity == "hour" && start.Before(available) {
		start = available.Truncate(time.Hour)
	}
	// End is exclusive. Include the in-progress hour but no future hours.
	if end.After(clock) {
		end = clock.Truncate(time.Hour).Add(time.Hour)
	}
	return subscription.MemberTraffic{
		Kind: q.Kind, Granularity: q.Granularity, TZ: q.TZ, Start: start, End: end,
		ServerTime: clock, AvailableFrom: available, AvailableKinds: []string{"subscription"},
	}, nil
}

type trafficHour struct {
	trafficBytes
	estimated, delayed      int64
	observed, estimate, gap bool
}

type trafficSum struct {
	up, down, undirected, estimated, delayed big.Int
	observed                                 int
}

func (s *trafficSum) add(h trafficHour) {
	if !h.observed {
		return
	}
	s.observed++
	s.up.Add(&s.up, big.NewInt(h.upload))
	s.down.Add(&s.down, big.NewInt(h.download))
	s.undirected.Add(&s.undirected, big.NewInt(h.undirected))
	s.estimated.Add(&s.estimated, big.NewInt(h.estimated))
	s.delayed.Add(&s.delayed, big.NewInt(h.delayed))
}

func (s *trafficSum) amounts() subscription.MemberTrafficAmounts {
	if s.observed == 0 {
		return subscription.MemberTrafficAmounts{}
	}
	total := new(big.Int).Add(&s.up, &s.down)
	total.Add(total, &s.undirected)
	return subscription.MemberTrafficAmounts{
		TotalBytes: new(total.String()), UploadBytes: new(s.up.String()), DownloadBytes: new(s.down.String()),
		UndirectedBytes: new(s.undirected.String()), EstimatedBytes: new(s.estimated.String()), DelayedBytes: new(s.delayed.String()),
	}
}

func memberTrafficTx(ctx context.Context, tx *sql.Tx, user string, q subscription.MemberTrafficQuery, clock time.Time) (subscription.MemberTraffic, error) {
	var enabled int64
	err := tx.QueryRowContext(ctx, `SELECT (SELECT enabled_at_ms FROM member_traffic_coverage WHERE id=1)
        FROM users WHERE id=? AND role='member' AND deleted_at=''`, user).Scan(&enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return subscription.MemberTraffic{}, subscription.ErrNotFound
	}
	if err != nil {
		return subscription.MemberTraffic{}, err
	}
	available := time.UnixMilli(max(enabled, memberTrafficCutoff(clock)*1000))
	out, err := memberTrafficWindow(q, clock, available)
	if err != nil {
		return out, err
	}
	var relay bool
	firstHour := available.Truncate(time.Hour).Unix()
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM relay_routes WHERE quota_user_id=? AND deleted=0)
        OR EXISTS(SELECT 1 FROM member_traffic_hourly WHERE user_id=? AND kind='relay' AND hour_start>=? AND hour_start<=?)`,
		user, user, firstHour, clock.Unix()).Scan(&relay)
	if err != nil {
		return out, err
	}
	if relay {
		out.AvailableKinds = append(out.AvailableKinds, "relay")
	}
	rows, err := tx.QueryContext(ctx, `SELECT hour_start,upload_bytes,download_bytes,undirected_bytes,estimated_bytes,delayed_bytes,
        has_observation,has_estimate,has_gap FROM member_traffic_hourly WHERE user_id=? AND kind=? AND hour_start>=? AND hour_start<?`,
		user, out.Kind, max(firstHour, out.Start.Unix()), out.End.Unix())
	if err != nil {
		return out, err
	}
	defer rows.Close()
	// At most 31 * 24 rows. Missing keys remain unknown, even if some
	// other hour has a valid zero or a delayed settlement.
	hours := make(map[int64]trafficHour)
	for rows.Next() {
		var h trafficHour
		var hour int64
		if err := rows.Scan(&hour, &h.upload, &h.download, &h.undirected, &h.estimated, &h.delayed, &h.observed, &h.estimate, &h.gap); err != nil {
			return out, err
		}
		hours[hour] = h
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	populateMemberTraffic(&out, hours)
	return out, nil
}

func populateMemberTraffic(out *subscription.MemberTraffic, hours map[int64]trafficHour) {
	step := time.Hour
	if out.Granularity == "day" {
		step = 24 * time.Hour
	}
	var total trafficSum
	for start := out.Start; start.Before(out.End); start = start.Add(step) {
		end := start.Add(step)
		if end.After(out.End) {
			end = out.End
		}
		item := subscription.MemberTrafficItem{Start: start, End: end, Current: out.ServerTime.Before(end), HasGap: start.Before(out.AvailableFrom)}
		var sum trafficSum
		for hour := start; hour.Before(end); hour = hour.Add(time.Hour) {
			h := hours[hour.Unix()]
			elapsed := !hour.Add(time.Hour).After(out.ServerTime)
			if elapsed {
				item.ElapsedHours++
			}
			item.HasEstimate = item.HasEstimate || h.estimate
			item.HasGap = item.HasGap || h.gap || elapsed && !h.observed
			sum.add(h)
			total.add(h)
		}
		item.ObservedHours = sum.observed
		item.MemberTrafficAmounts = sum.amounts()
		out.Items = append(out.Items, item)
	}
	out.MemberTrafficAmounts = total.amounts()
}
