package httpapi

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/inventory"
	"github.com/vioira/viorka/internal/monitoring"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestDailyTrafficCalendar(t *testing.T) {
	settings := v1.DefaultTrafficSettings()
	settings.Timezone = "America/New_York"
	settings.BillingMode = "outbound"
	// Still March 1 locally, including the leap day in the previous month.
	now := time.Date(2024, 3, 2, 3, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		query      string
		limit      int
		start, end string
	}{
		{"range=month&month=2024-02", 7, "2024-02-24", "2024-02-29"},
		{"range=month&month=2024-02", 0, "2024-02-01", "2024-02-29"},
		{"range=month", 7, "2024-03-01", "2024-03-01"},
		{"range=7d", 7, "2024-02-24", "2024-03-01"},
		{"range=30d", 30, "2024-02-01", "2024-03-01"},
		{"range=month&month=2024-01", 7, "", ""},
		{"range=month&month=2024-04", 0, "", ""},
		{"range=month&month=1969-12", 0, "", ""},
		{"range=30d", 7, "", ""},
	} {
		q, err := url.ParseQuery(tc.query)
		if err != nil {
			t.Fatal(err)
		}
		w, err := trafficWindowFor(q, settings, now, tc.limit)
		if (err != nil) != (tc.start == "") || w.calendar.Start != tc.start || w.calendar.End != tc.end {
			t.Errorf("%s (%d days): %+v, %v", tc.query, tc.limit, w.calendar, err)
		}
	}

	f := setup(t, "admin")
	id, _ := f.enroll()
	cfg := v1.DefaultTelemetrySettings()
	cfg.Traffic = &settings
	if _, err := f.store.SaveTelemetrySettings(t.Context(), "user", id, cfg); err != nil {
		t.Fatal(err)
	}
	zone, err := time.LoadLocation(settings.Timezone)
	if err != nil {
		t.Fatal(err)
	}
	spring := time.Date(2024, 3, 10, 0, 0, 0, 0, zone)
	last := time.Date(2024, 3, 31, 0, 0, 0, 0, zone)
	records := []*v1.TelemetryDailyTraffic{}
	for _, start := range []time.Time{spring, last, last.AddDate(0, 0, 1)} {
		end := start.AddDate(0, 0, 1)
		records = append(records, &v1.TelemetryDailyTraffic{DayStart: start, DayEnd: end, SampledAt: end, RXBytes: "0", TXBytes: "9007199254740993", Revision: 1})
	}
	if _, err := f.store.SaveDailyTraffic(t.Context(), id, records); err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/nodes/" + id + "/traffic/daily"
	result := decodeResponse[DailyTrafficResponse](t, f.request("GET", path+"?range=month&month=2024-03", nil, true), 200)
	if result.Calendar == nil || result.Calendar.Timezone != settings.Timezone || result.Calendar.BillingMode != "outbound" || len(result.Items) != 2 ||
		result.Items[0].DayEnd.Sub(result.Items[0].DayStart) != 23*time.Hour || !result.Items[1].DayStart.Equal(last) || result.Items[1].TXBytes != "9007199254740993" {
		t.Fatalf("unexpected calendar or records: %+v %+v", result.Calendar, result.Items)
	}
	for _, bad := range []string{"range=7d&start=2024-03-01", "month=2024-03", "range=month&month=2024-2", "range=7d&range=30d", "range=7d&extra=%FF", "range=7d&bad=%xy"} {
		expectStatus(t, f.request("GET", path+"?"+bad, nil, true), 400)
	}
	expectStatus(t, f.request("GET", path+"?range=7d", nil, false), 401)
}

func TestPublicDailyTrafficScope(t *testing.T) {
	f := setup(t, "admin")
	id, _ := f.enroll()
	other, _ := f.enroll()
	today := time.Now().UTC().Truncate(24 * time.Hour)
	for _, delta := range []int{-7, -6, -1} {
		start := today.AddDate(0, 0, delta)
		end := start.AddDate(0, 0, 1)
		record := &v1.TelemetryDailyTraffic{DayStart: start, DayEnd: end, SampledAt: end, RXBytes: "9007199254740993", TXBytes: "0", Revision: 2, Quality: 4}
		if _, err := f.store.SaveDailyTraffic(t.Context(), id, []*v1.TelemetryDailyTraffic{record}); err != nil {
			t.Fatal(err)
		}
	}
	path := "/api/v1/status/nodes/" + id + "/traffic/daily"
	get := func(query string, code int) {
		t.Helper()
		expectStatus(t, f.request("GET", path+query, nil, false), code)
	}
	p := inventory.StatusPublication{Revision: 1, Enabled: true, Nodes: []inventory.PublishedNode{{ID: id, Alias: "Public"}}}
	publish := func(days int) {
		t.Helper()
		p.DailyTrafficDays = days
		expectStatus(t, f.request("PUT", "/api/v1/settings/status-page", p, true), 204)
		p.Revision++
	}
	get("?range=7d", 404)
	publish(0)
	get("?range=7d", 404)
	p.DailyTrafficDays = 8
	expectStatus(t, f.request("PUT", "/api/v1/settings/status-page", p, true), 400)
	publish(30)
	get("?range=30d", 200)
	publish(7)
	page := decodeResponse[StatusPage](t, f.request("GET", "/api/v1/status", nil, false), 200)
	if page.DailyTrafficDays != 7 {
		t.Fatal(page.DailyTrafficDays)
	}
	expectStatus(t, f.request("GET", "/api/v1/status/nodes/"+other+"/traffic/daily?range=7d", nil, false), 404)
	for _, query := range []string{"", "?range=30d", "?range=7d&month=2020-01", "?range=month&month=2001-01", "?range=month&month=", "?range=7d&range=7d", "?range=7d&end=2000-01-02", "?start=2024-03-01T00:00:00Z&end=2024-03-02T00:00:00Z"} {
		get(query, 400)
	}
	body := decodeResponse[json.RawMessage](t, f.request("GET", path+"?range=7d", nil, false), 200)
	var result StatusDailyTrafficResponse
	if json.Unmarshal(body, &result) != nil || len(result.Items) != 2 || !result.Items[0].DayStart.Equal(today.AddDate(0, 0, -6)) ||
		result.Items[0].Quality != 4 || result.Items[1].RXBytes != "9007199254740993" || result.Items[1].TXBytes != "0" ||
		strings.Contains(string(body), "revision") || strings.Contains(string(body), "interfaces") || strings.Contains(string(body), id) {
		t.Fatal(string(body))
	}
	publish(0)
	get("?range=7d", 404)
	publish(7)
	get("?range=7d", 200)
	p.Enabled = false
	publish(7)
	get("?range=7d", 404)
}

type withdrawingDailyStore struct {
	monitoring.DailyTrafficRepository
	withdraw func()
}

func (s withdrawingDailyStore) DailyTrafficByDate(ctx context.Context, id string, start, end time.Time, loc *time.Location) ([]*v1.TelemetryDailyTraffic, error) {
	items, err := s.DailyTrafficRepository.DailyTrafficByDate(ctx, id, start, end, loc)
	s.withdraw()
	return items, err
}

func TestPublicDailyTrafficWithdrawalDuringRead(t *testing.T) {
	f := setup(t, "admin")
	id, _ := f.enroll()
	p := inventory.StatusPublication{Revision: 1, Enabled: true, DailyTrafficDays: 30, Nodes: []inventory.PublishedNode{{ID: id, Alias: "Public"}}}
	if err := f.store.SaveStatusPublication(t.Context(), "user", p); err != nil {
		t.Fatal(err)
	}
	store := withdrawingDailyStore{f.store, func() {
		p.Revision++
		p.DailyTrafficDays = 7
		if err := f.store.SaveStatusPublication(t.Context(), "user", p); err != nil {
			t.Fatal(err)
		}
	}}
	handler := NewRouter(Dependencies{Auth: f.users, Nodes: f.store, DailyTraffic: store})
	req := httptest.NewRequest("GET", "/api/v1/status/nodes/"+id+"/traffic/daily?range=30d", nil)
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	if p.Revision != 2 || res.Code != 404 {
		t.Fatal(res.Code, res.Body.String())
	}
}

func TestDailyTrafficCalendarLimit(t *testing.T) {
	f := setup(t, "admin")
	id, _ := f.enroll()
	day := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -6)
	// The first row touches the requested interval but belongs to yesterday.
	// It must not consume a slot in either calendar response.
	add := func(from, to int) {
		t.Helper()
		var rows []*v1.TelemetryDailyTraffic
		for i := from; i < to; i++ {
			start := day.Add(time.Duration(i) * time.Minute)
			end := start.Add(time.Minute)
			rows = append(rows, &v1.TelemetryDailyTraffic{DayStart: start, DayEnd: end, SampledAt: end, RXBytes: "10", TXBytes: "0", Revision: 1})
			if len(rows) == 16 || i+1 == to {
				if _, err := f.store.SaveDailyTraffic(t.Context(), id, rows); err != nil {
					t.Fatal(err)
				}
				rows = nil
			}
		}
	}
	p := inventory.StatusPublication{Revision: 1, Enabled: true, DailyTrafficDays: 7, Nodes: []inventory.PublishedNode{{ID: id, Alias: "Public"}}}
	publish := func() {
		t.Helper()
		if err := f.store.SaveStatusPublication(t.Context(), "user", p); err != nil {
			t.Fatal(err)
		}
		p.Revision++
	}
	add(-1, 1024)
	publish()
	path := "/nodes/" + id + "/traffic/daily?range=7d"
	private := decodeResponse[DailyTrafficResponse](t, f.request("GET", "/api/v1"+path, nil, true), 200)
	public := decodeResponse[StatusDailyTrafficResponse](t, f.request("GET", "/api/v1/status"+path, nil, false), 200)
	if len(private.Items) != 1024 || len(public.Items) != 1024 || !private.Items[0].DayStart.Equal(day) || !public.Items[0].DayStart.Equal(day) {
		t.Fatalf("expected 1024 records from %s, got %d/%d", day, len(private.Items), len(public.Items))
	}
	add(1024, 1025)
	publish()
	for _, prefix := range []string{"/api/v1", "/api/v1/status"} {
		res := f.request("GET", prefix+path, nil, prefix == "/api/v1")
		body := decodeResponse[map[string]string](t, res, 400)
		if body["code"] != "daily_traffic_range_too_large" {
			t.Fatal(body)
		}
	}
}
