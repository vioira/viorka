package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	v1 "github.com/vioira/viorka/protocol/v1"
)

type DailyTrafficResponse struct {
	Items    []*v1.TelemetryDailyTraffic `json:"items"`
	Calendar *TrafficCalendar            `json:"calendar,omitempty"`
}

type StatusDailyTrafficResponse struct {
	Items    []StatusDailyTraffic `json:"items"`
	Calendar TrafficCalendar      `json:"calendar"`
}

// All calendar dates are inclusive, in the node's current traffic timezone.
type TrafficCalendar struct {
	Start       string `json:"start" format:"date"`
	End         string `json:"end" format:"date"`
	Today       string `json:"today" format:"date"`
	Earliest    string `json:"earliest" format:"date"`
	Timezone    string `json:"timezone"`
	BillingMode string `json:"billing_mode" enum:"both,inbound,outbound"`
}

func (a *api) registerDailyTraffic(routes routeRegistry) {
	routes.handle("GET /api/v1/nodes/{id}/traffic/daily", "nodeDailyTraffic", "viewer", 200, nil, DailyTrafficResponse{}, a.user("viewer", func(w http.ResponseWriter, r *http.Request, _ auth.Session) {
		node := r.PathValue("id")
		if _, err := a.Nodes.Node(r.Context(), node); err != nil {
			problem(w, err)
			return
		}
		now := time.Now().UTC()
		start, end := now, now.Add(time.Millisecond)
		q, err := url.ParseQuery(r.URL.RawQuery)
		invalid := func() {
			fail(w, 400, "invalid_range", "请选择近 7 天、近 30 天或月份，或提供不超过 366 天的 start、end 时间范围")
		}
		if err != nil {
			invalid()
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		if q.Has("range") {
			repo, ok := a.telemetrySettingsStore(w)
			if !ok {
				return
			}
			settings, err := repo.NodeTelemetrySettings(ctx, node)
			if err != nil {
				problem(w, err)
				return
			}
			window, err := trafficWindowFor(q, settings.TrafficSettings(), now, 0)
			if err != nil {
				invalid()
				return
			}
			items, err := a.readTrafficWindow(ctx, node, window)
			if err != nil {
				problem(w, err)
				return
			}
			writeJSON(w, 200, DailyTrafficResponse{Items: items, Calendar: &window.calendar})
			return
		}
		for k, v := range q {
			if (k != "start" && k != "end") || len(v) != 1 {
				invalid()
				return
			}
		}
		if len(q) > 0 {
			var err error
			start, err = time.Parse(time.RFC3339Nano, q.Get("start"))
			if err != nil {
				invalid()
				return
			}
			end, err = time.Parse(time.RFC3339Nano, q.Get("end"))
			if err != nil || !end.After(start) || end.Sub(start) > 366*24*time.Hour {
				invalid()
				return
			}
		}
		if a.DailyTraffic == nil {
			fail(w, 503, "history_unavailable", "日流量存储不可用，请稍后重试")
			return
		}
		records, err := a.DailyTraffic.DailyTraffic(ctx, node, start, end)
		if err != nil {
			problem(w, err)
			return
		}
		writeJSON(w, 200, DailyTrafficResponse{Items: records})
	}))
}

type trafficWindow struct {
	calendar   TrafficCalendar
	location   *time.Location
	start, end time.Time
}

// Use civil date arithmetic even where the clock skips midnight. A non-zero
// limit restricts both rolling windows and the visible part of each month.
func trafficWindowFor(q url.Values, settings v1.TelemetryTrafficSettings, now time.Time, limit int) (trafficWindow, error) {
	var w trafficWindow
	for k, v := range q {
		if len(v) != 1 || v[0] == "" || (k != "range" && !(k == "month" && q.Get("range") == "month")) {
			return w, auth.ErrInvalid
		}
	}
	loc, err := time.LoadLocation(settings.Timezone)
	if err != nil {
		return w, err
	}
	local := now.In(loc)
	today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC)
	earliest := time.Unix(0, 0).UTC()
	if limit > 0 {
		earliest = today.AddDate(0, 0, 1-limit)
	}
	var start time.Time
	end := today
	switch q.Get("range") {
	case "7d", "30d":
		days := 7
		if q.Get("range") == "30d" {
			days = 30
		}
		start = today.AddDate(0, 0, 1-days)
		if start.Before(earliest) {
			return w, auth.ErrInvalid
		}
	case "month":
		start = today.AddDate(0, 0, 1-today.Day())
		if q.Has("month") {
			start, err = time.Parse("2006-01", q.Get("month"))
			if err != nil || start.After(today) {
				return w, auth.ErrInvalid
			}
		}
		if last := start.AddDate(0, 1, -1); last.Before(today) {
			end = last
		}
		if end.Before(earliest) {
			return w, auth.ErrInvalid
		}
		if start.Before(earliest) {
			start = earliest
		}
	default:
		return w, auth.ErrInvalid
	}
	w.calendar = TrafficCalendar{
		Start: start.Format(time.DateOnly), End: end.Format(time.DateOnly),
		Today: today.Format(time.DateOnly), Earliest: earliest.Format(time.DateOnly),
		Timezone: settings.Timezone, BillingMode: settings.BillingMode,
	}
	w.location, w.start, w.end = loc, start, end
	return w, nil
}

func (a *api) readTrafficWindow(ctx context.Context, node string, w trafficWindow) ([]*v1.TelemetryDailyTraffic, error) {
	if a.DailyTraffic == nil {
		return nil, proxy.ErrUnavailable
	}
	// Storage uses interval intersection. Read a UTC envelope covering all
	// offsets, then admit only whole records starting on a requested local date.
	rows, err := a.DailyTraffic.DailyTraffic(ctx, node, w.start.AddDate(0, 0, -1), w.end.AddDate(0, 0, 2))
	if err != nil {
		return nil, err
	}
	items := make([]*v1.TelemetryDailyTraffic, 0, len(rows))
	for _, row := range rows {
		date := row.DayStart.In(w.location).Format(time.DateOnly)
		if date >= w.calendar.Start && date <= w.calendar.End {
			items = append(items, row)
		}
	}
	return items, nil
}

func (a *api) statusDailyTraffic(r *http.Request, publication int64, settings v1.TelemetrySettings, days int) ([]byte, error) {
	if days <= 0 {
		return nil, auth.ErrNotFound
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return nil, auth.ErrInvalid
	}
	now := time.Now().UTC()
	window, err := trafficWindowFor(q, settings.TrafficSettings(), now, days)
	if err != nil {
		return nil, err
	}
	id := r.PathValue("id")
	variant, err := json.Marshal(window.calendar)
	if err != nil {
		return nil, err
	}
	key := historyCacheKey{node: id, publication: publication, variant: string(variant)}
	if body := a.status.history.get(key, now); body != nil {
		return body, nil
	}
	rows, err := a.readTrafficWindow(r.Context(), id, window)
	if err != nil {
		return nil, err
	}
	items := make([]StatusDailyTraffic, len(rows))
	for i, row := range rows {
		items[i] = statusDailyRecord(row)
	}
	body, err := json.Marshal(StatusDailyTrafficResponse{Items: items, Calendar: window.calendar})
	if err != nil {
		return nil, err
	}
	a.status.history.put(key, now, body)
	return body, nil
}
