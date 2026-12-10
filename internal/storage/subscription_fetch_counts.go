package storage

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/vioira/viorka/internal/inventory"
)

const subscriptionFetchWindow = 24 * time.Hour

func (s *Store) overviewSubscriptionFetches(ctx context.Context, now time.Time, out *inventory.Overview, summary *inventory.OverviewMemberSummary) error {
	since := now.Add(-subscriptionFetchWindow).Unix()
	rows, err := s.db.QueryContext(ctx, `SELECT w.complete_since,c.format,coalesce(c.fetches,0),coalesce(c.first_at,0)
		FROM subscription_fetch_coverage w LEFT JOIN (
			SELECT format,sum(successes) AS fetches,min(accessed_at) AS first_at
			FROM subscription_fetch_counts WHERE accessed_at>? AND accessed_at<=? GROUP BY format
		) c ON 1=1 WHERE w.id=1 ORDER BY c.fetches DESC,c.format ASC`, since, now.Unix())
	if err != nil {
		return err
	}
	defer rows.Close()
	found := false
	for rows.Next() {
		var format sql.NullString
		var completeSince, firstAt int64
		var count int
		if err = rows.Scan(&completeSince, &format, &count, &firstAt); err != nil {
			return err
		}
		if !found {
			summary.Fetches24hPartial = since < completeSince
			if summary.Fetches24hPartial {
				out.ScheduleChange(now, time.Unix(completeSince, 0).Add(subscriptionFetchWindow))
			}
			found = true
		}
		if format.Valid {
			summary.Fetches24h += count
			summary.Clients = append(summary.Clients, inventory.OverviewClientFormatCount{Format: format.String, Count: count})
			out.ScheduleChange(now, time.Unix(firstAt, 0).Add(subscriptionFetchWindow))
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("read subscription fetch coverage: %w", sql.ErrNoRows)
	}
	return nil
}
