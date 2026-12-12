package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/monitoring"
	v1 "github.com/vioira/viorka/protocol/v1"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestDailyTrafficIngressAndAPI(t *testing.T) {
	f := setup(t, "admin")
	node, key := f.enroll()
	token := f.token(node, key)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Millisecond)
	recorder, err := monitoring.NewTelemetryRecorder(ctx, f.store, now)
	if err != nil {
		t.Fatal(err)
	}
	ingress := monitoring.NewTelemetryIngress(recorder)
	ingress.ConfigureDailyTraffic(f.store)
	raw, err := os.ReadFile("../../api/agent/v1/examples/node.metrics.v3.json")
	if err != nil {
		t.Fatal(err)
	}
	var envelope struct {
		Payload v1.TelemetryBatch `json:"payload"`
	}
	if err = json.Unmarshal(raw, &envelope); err != nil {
		t.Fatal(err)
	}
	b := envelope.Payload
	b.NodeID = node
	b.Fast[0].SampledAt = now
	b.Full[0].SampledAt = now
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	b.DailyTraffic = []*v1.TelemetryDailyTraffic{{DayStart: start, DayEnd: start.AddDate(0, 0, 1), RXBytes: "1234", TXBytes: "5678", SampledAt: now, Revision: 1}}
	raw, _ = json.Marshal(b)
	activate := func(enabled bool) {
		t.Helper()
		if err := ingress.Activate(node, auth.Hash(token), "generation", now.Add(time.Hour), v1.DefaultTelemetrySettings(), now, monitoring.TelemetryCapabilities{DailyTraffic: enabled}); err != nil {
			t.Fatal(err)
		}
	}
	activate(false)
	if _, err = ingress.ReceiveWebSocket(ctx, node, auth.Hash(token), "generation", b.BatchID, raw, false, now); err == nil {
		t.Fatal("unnegotiated extension accepted")
	}
	activate(true)
	for _, http := range []bool{true, false} {
		receipt, err := ingress.ReceiveWebSocket(ctx, node, auth.Hash(token), "generation", b.BatchID, raw, http, now)
		if err != nil || len(receipt.DailyTrafficAcks) != 1 || receipt.DailyTrafficAcks[0].Revision != 1 {
			t.Fatal(receipt, err)
		}
	}
	// Durable records remain available even through a new ingress with an empty live cache.
	restarted := monitoring.NewTelemetryIngress(recorder)
	restarted.ConfigureDailyTraffic(f.store)
	live, err := restarted.Live(node, now, monitoring.Cursor{}, false, true)
	if err != nil || live.DailyTraffic == nil || live.DailyTraffic.RXBytes != "1234" {
		t.Fatal(live, err)
	}
	handler := NewRouter(Dependencies{Auth: f.users, Nodes: f.store, DailyTraffic: f.store})
	path := "/api/v1/nodes/" + node + "/traffic/daily"
	for _, tc := range []struct {
		suffix        string
		authenticated bool
		status        int
	}{{"", true, 200}, {"", false, 401}, {"?start=bad", true, 400}, {"?extra=1", true, 400}, {"?start=2026-01-01T00:00:00Z&end=2028-01-01T00:00:00Z", true, 400}} {
		req := httptest.NewRequest("GET", path+tc.suffix, nil)
		if tc.authenticated {
			req.AddCookie(f.cookie)
		}
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != tc.status {
			t.Fatal(res.Code, res.Body.String())
		}
		if tc.status == 200 {
			var body DailyTrafficResponse
			if json.Unmarshal(res.Body.Bytes(), &body) != nil || len(body.Items) != 1 || body.Items[0].TXBytes != "5678" {
				t.Fatal(res.Body.String())
			}
		}
	}
	// A conflicting snapshot cannot obtain a durable acknowledgement or change the row.
	b.DailyTraffic[0].RXBytes = "9999"
	raw, _ = json.Marshal(b)
	receipt, err := ingress.ReceiveWebSocket(ctx, node, auth.Hash(token), "generation", b.BatchID, raw, false, now)
	if err == nil || len(receipt.DailyTrafficAcks) > 0 {
		t.Fatal("conflict acknowledged", receipt, err)
	}

	// One regressed day and one fresh day travel alongside a new fast sample.
	if err = ingress.Activate(node, auth.Hash(token), "generation", now.Add(time.Hour), v1.DefaultTelemetrySettings(), now, monitoring.TelemetryCapabilities{DailyTraffic: true, DailyTrafficReconcile: true}); err != nil {
		t.Fatal(err)
	}
	yesterday := *b.DailyTraffic[0]
	yesterday.DayStart, yesterday.DayEnd, yesterday.SampledAt = start.AddDate(0, 0, -1), start, start
	yesterday.RXBytes, yesterday.TXBytes = "49097001", "1578006"
	if _, err = f.store.SaveDailyTraffic(ctx, node, []*v1.TelemetryDailyTraffic{&yesterday}); err != nil {
		t.Fatal(err)
	}
	yesterday.Revision++
	yesterday.RXBytes, yesterday.TXBytes = "49095749", "1575914"
	b.DailyTraffic[0].Revision++
	b.DailyTraffic = append([]*v1.TelemetryDailyTraffic{&yesterday}, b.DailyTraffic...)
	b.Fast[0].Sequence++
	b.Fast[0].SampledAt = now.Add(time.Second)
	raw, err = json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	receipt, err = ingress.ReceiveWebSocket(ctx, node, auth.Hash(token), "generation", b.BatchID, raw, false, now.Add(time.Second))
	if err != nil || receipt.State != "accepted" || receipt.AcceptedCount != 1 || len(receipt.DailyTrafficAcks) != 2 {
		t.Fatal(receipt, err)
	}
	correction := receipt.DailyTrafficAcks[0].Correction
	if correction == nil || correction.RXBytes != "49097001" || correction.TXBytes != "1578006" || receipt.DailyTrafficAcks[1].Correction != nil {
		t.Fatal(receipt.DailyTrafficAcks)
	}
	live, err = ingress.Live(node, now.Add(time.Second), monitoring.Cursor{}, false, true)
	if err != nil || live.Fast == nil || live.Fast.Sequence != strconv.FormatUint(b.Fast[0].Sequence, 10) || live.DailyTraffic.RXBytes != "9999" {
		t.Fatal(live, err)
	}
	if err = recorder.Flush(ctx, now.Add(time.Second), true); err != nil {
		t.Fatal(err)
	}
	points, err := f.store.TelemetryHistory(ctx, node, now.Add(-2*time.Minute), now.Add(time.Minute), now.Add(time.Minute), 30)
	if err != nil || len(points) == 0 {
		t.Fatal(points, err)
	}
}

func TestTelemetryAgentProcessDailyReconciliation(t *testing.T) {
	testTelemetryAgentProcessFault(t, false, 0, processFault{dailyReconcile: true})
}

func seedDailyProcessLedger(t *testing.T, f *fixture, node, path string) time.Time {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Millisecond)
	today := now.Truncate(24 * time.Hour)
	old := v1.TelemetryDailyTraffic{DayStart: today.AddDate(0, 0, -1), DayEnd: today, SampledAt: today, Revision: 1, RXBytes: "49097001", TXBytes: "1578006"}
	if _, err := f.store.SaveDailyTraffic(t.Context(), node, []*v1.TelemetryDailyTraffic{&old}); err != nil {
		t.Fatal(err)
	}
	old.Revision++
	old.RXBytes, old.TXBytes = "49095749", "1575914"
	current := v1.TelemetryDailyTraffic{DayStart: today, DayEnd: today.AddDate(0, 0, 1), SampledAt: now, Revision: 3, RXBytes: "0", TXBytes: "0"}
	days, err := json.Marshal([]v1.TelemetryDailyTraffic{old, current})
	if err != nil {
		t.Fatal(err)
	}
	// Canonical bytes of a pre-reconciliation Agent checkpoint, including
	// its checksum and old field order. The Agent uses its real file reader.
	const snapshot = `{"daily":%s,"format_version":1,"panel_url":%q,"node_id":%q,"month_start":%q,"boot_id":"11111111-1111-4111-8111-111111111111","filter_revision":%q,"interfaces":[],"rx_bytes":0,"tx_bytes":0,"sampled_at":%q,"saved_at":%q,"quality":[]}`
	month := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	body := fmt.Sprintf(snapshot, days, f.server.URL, node, month.Format(time.RFC3339), strings.Repeat("a", 64), now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
	envelope := fmt.Sprintf(`{"snapshot":%s,"sha256":"%x"}`, body, sha256.Sum256([]byte(body)))
	if err := os.WriteFile(path, []byte(envelope), 0600); err != nil {
		t.Fatal(err)
	}
	return old.DayStart
}

func checkSettledProcessLedger(t *testing.T, path string, day time.Time) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var ledger struct {
		Snapshot struct {
			Settled []*v1.TelemetryDailyTraffic `json:"last_settled_daily"`
			Daily   []*v1.TelemetryDailyTraffic `json:"daily"`
		} `json:"snapshot"`
	}
	if err = json.Unmarshal(raw, &ledger); err != nil {
		t.Fatal(err)
	}
	settled := ledger.Snapshot.Settled
	if len(settled) != 1 || !settled[0].DayStart.Equal(day) || settled[0].RXBytes != "49097001" || settled[0].TXBytes != "1578006" {
		t.Fatal("missing durable settlement", settled)
	}
	for _, d := range ledger.Snapshot.Daily {
		if d.DayStart.Equal(day) {
			t.Fatal("closed day still pending", d)
		}
	}
}
