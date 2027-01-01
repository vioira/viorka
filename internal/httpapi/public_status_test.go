package httpapi

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/inventory"
	"github.com/vioira/viorka/internal/monitoring"
	"github.com/vioira/viorka/internal/settings"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestStatusPublicationVisibility(t *testing.T) {
	f := setup(t, "admin")
	id, _ := f.enroll()
	other, _ := f.enroll()
	get := func(path string, code int) string {
		t.Helper()
		res := f.request("GET", path, nil, false)
		body := read(res)
		if res.StatusCode != code {
			t.Fatalf("%s: %d %s", path, res.StatusCode, body)
		}
		return body
	}
	get("/api/v1/status", 404)
	get("/api/v1/settings/status-page", 401)
	ctx := t.Context()
	sampleAt := time.Now().UTC().Add(-10 * time.Minute).Truncate(30 * time.Second)
	cpu := 42.25
	bucket := monitoring.NewBucket(id, sampleAt)
	if err := bucket.AddFast(&v1.TelemetryFast{SampledAt: sampleAt, CPUPercent: &cpu}); err != nil {
		t.Fatal(err)
	}
	if err := f.store.SaveTelemetryHistory(ctx, []monitoring.NodeHistory{{Node: id, Buckets: []monitoring.Bucket{bucket}}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	cat := inventory.CategoryCatalog{Revision: 1, Items: []inventory.NodeCategory{{ID: "private", Kind: "group", Name: "internal billing", Shared: false}, {ID: "public", Kind: "tag", Name: "Amsterdam", Shared: true}}}
	expectStatus(t, f.request("PUT", "/api/v1/node-categories", cat, true), 204)
	for i, action := range []string{"group", "add"} {
		input := inventory.CategoryAssignment{Revision: int64(i + 2), Nodes: []string{id}, Action: action, Category: cat.Items[i].ID}
		expectStatus(t, f.request("PATCH", "/api/v1/node-categories/members", input, true), 204)
	}
	p := inventory.StatusPublication{Revision: 1, Enabled: true, Nodes: []inventory.PublishedNode{{ID: id, Alias: "Public alias"}}}
	preview := decodeResponse[StatusPage](t, f.request("POST", "/api/v1/settings/status-page/preview", p, true), 200)
	if len(preview.Nodes) != 1 || preview.Nodes[0].Alias != "Public alias" {
		t.Fatal(preview)
	}
	get("/api/v1/status", 404)
	expectStatus(t, f.request("PUT", "/api/v1/settings/status-page", p, true), 204)
	body := get("/api/v1/status", 200)
	for _, secret := range []string{"internal billing", other, "NAT test", "public_ipv4", "interfaces", "agent_version", "tcp_probe_targets"} {
		if strings.Contains(body, secret) {
			t.Fatalf("private field %q was disclosed", secret)
		}
	}
	if !strings.Contains(body, "Amsterdam") {
		t.Fatal(body)
	}
	get("/api/v1/status/nodes/"+other+"/history", 404)
	historyPath := "/api/v1/status/nodes/" + id + "/history"
	checkExistingSample := func() {
		t.Helper()
		history := decodeResponse[StatusHistory](t, f.request("GET", historyPath, nil, false), 200)
		for _, chartKey := range []string{"cpu", "memory", "network", "connections", "load", "disk", "disk_io", "processes"} {
			if _, ok := history.Charts[chartKey]; !ok {
				t.Fatalf("missing public chart %q", chartKey)
			}
		}
		for _, point := range history.Charts["cpu"].Points {
			if value := point.Values["cpu"]; point.At.Equal(sampleAt) && value != nil && *value == cpu {
				return
			}
		}
		t.Fatal("missing CPU sample recorded before publication")
	}
	checkExistingSample()
	for _, r := range []string{"1h", "6h", "24h"} {
		get(historyPath+"?range="+r, 200)
	}
	get(historyPath+"?range=99d", 400)
	get(historyPath+"?range=24h&range=7d", 400)
	get("/api/v1/status/nodes/"+other+"/history?range=7d", 404)
	expectStatus(t, f.request("PUT", "/api/v1/settings/status-page", p, true), 409)
	// Changes to visibility bypass the shared metrics cache immediately.
	cat.Revision = 4
	cat.Items[1].Shared = false
	if err := f.store.SaveCategories(ctx, "user", cat); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(get("/api/v1/status", 200), "Amsterdam") {
		t.Fatal("withdrawn tag cached")
	}
	p.Revision = 2
	p.Enabled = false
	expectStatus(t, f.request("PUT", "/api/v1/settings/status-page", p, true), 204)
	get("/api/v1/status", 404)
	get("/api/v1/status/nodes/"+id+"/history", 404)
	p.Revision++
	p.Enabled = true
	expectStatus(t, f.request("PUT", "/api/v1/settings/status-page", p, true), 204)
	checkExistingSample()
}

func TestPublicStatusHistorySession(t *testing.T) {
	f := setup(t, "viewer")
	id, _ := f.enroll()
	p := inventory.StatusPublication{Revision: 1, Enabled: true, Nodes: []inventory.PublishedNode{{ID: id, Alias: "Edge"}}}
	if err := f.store.SaveStatusPublication(t.Context(), "user", p); err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/status/nodes/" + id + "/history?range="
	for _, r := range []string{"2d", "7d"} {
		expectStatus(t, f.request("GET", path+r, nil, true), 200)
		// The same range is now in the shared history cache.
		expectStatus(t, f.request("GET", path+r, nil, false), 401)
	}
	expectStatus(t, f.request("POST", "/api/v1/auth/logout", nil, true), 204)
	expectStatus(t, f.request("GET", path+"7d", nil, true), 401)
	history := decodeResponse[StatusHistory](t, f.request("GET", path+"24h", nil, true), 200)
	if history.End.Sub(history.Start) != 24*time.Hour || len(history.Charts["cpu"].Points) == 0 {
		t.Fatal("missing 24h history for a signed-out visitor")
	}
	for _, chart := range history.Charts {
		for _, point := range chart.Points {
			if point.At.Before(history.Start) {
				t.Fatalf("bucket %s precedes the public cutoff %s", point.At, history.Start)
			}
		}
	}
}

func TestStatusDetailHistoryAccessIsPerVisitor(t *testing.T) {
	f := setup(t, "admin")
	id, _ := f.enroll()
	p := inventory.StatusPublication{Revision: 1, Enabled: true, Nodes: []inventory.PublishedNode{{ID: id, Alias: "Edge"}}}
	expectStatus(t, f.request("PUT", "/api/v1/settings/status-page", p, true), 204)
	for _, signedIn := range []bool{true, false} {
		page := decodeResponse[StatusPage](t, f.request("GET", "/api/v1/status?node="+id, nil, signedIn), 200)
		if page.ExtendedHistory != signedIn {
			t.Fatalf("detail history access for signedIn=%t: %t", signedIn, page.ExtendedHistory)
		}
		res := f.request("GET", "/api/v1/status/events?node="+id+"&view=summary", nil, signedIn)
		defer res.Body.Close()
		event, data := nextSSE(t, bufio.NewReader(res.Body))
		var snapshot StatusPage
		if event != "snapshot" || json.Unmarshal([]byte(data), &snapshot) != nil || snapshot.ExtendedHistory != signedIn {
			t.Fatalf("stream history access mismatch for signedIn=%t", signedIn)
		}
	}
	overview := decodeResponse[StatusPage](t, f.request("GET", "/api/v1/status", nil, true), 200)
	if overview.ExtendedHistory {
		t.Fatal("shared overview included a detail permission")
	}
}

func TestPublicStatusTitleFollowsPanelName(t *testing.T) {
	f := setup(t, "admin")
	enableSettings(t, f)
	id, _ := f.enroll()
	p := inventory.StatusPublication{Revision: 1, Enabled: true, Nodes: []inventory.PublishedNode{{ID: id, Alias: "Edge"}}}
	preview := decodeResponse[StatusPage](t, f.request("POST", "/api/v1/settings/status-page/preview", p, true), 200)
	if preview.Title != "Viorka" {
		t.Fatalf("expected default preview title Viorka, got %q", preview.Title)
	}
	expectStatus(t, f.request("PUT", "/api/v1/settings/status-page", p, true), 204)
	initial := decodeResponse[StatusPage](t, f.request("GET", "/api/v1/status", nil, false), 200)
	if initial.Title != "Viorka" {
		t.Fatalf("expected default public title Viorka, got %q", initial.Title)
	}
	current := decodeResponse[SettingsResponse](t, f.request("GET", "/api/v1/settings", nil, true), 200)
	updated := current.Settings
	updated.PanelName = "Acme Edge"
	expectStatus(t, f.request("PUT", "/api/v1/settings", updated, true), 200)
	renamed := decodeResponse[StatusPage](t, f.request("GET", "/api/v1/status", nil, false), 200)
	if renamed.Title != "Acme Edge" {
		t.Fatalf("expected updated panel title immediately, got %q", renamed.Title)
	}
}
func TestStatusRoles(t *testing.T) {
	for _, role := range []string{"viewer", "operator"} {
		f := setup(t, role)
		expectStatus(t, f.request("GET", "/api/v1/node-categories", nil, true), 200)
		for _, route := range []struct{ method, path string }{{"GET", "/api/v1/settings/status-page"}, {"PUT", "/api/v1/settings/status-page"}, {"POST", "/api/v1/settings/status-page/preview"}, {"PATCH", "/api/v1/node-categories/members"}, {"PUT", "/api/v1/node-categories"}} {
			expectStatus(t, f.request(route.method, route.path, nil, true), 403)
		}
	}
}
func TestPublicStatusStreamWithdrawsOnClose(t *testing.T) {
	f := setup(t, "admin")
	enableSettings(t, f)
	id, _ := f.enroll()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	config := inventory.StatusPublication{Enabled: true, Revision: 1, Nodes: []inventory.PublishedNode{{ID: id, Alias: "Public alias"}}}
	if err := f.store.SaveStatusPublication(ctx, "user", config); err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, f.server.URL+"/api/v1/status/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := f.server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	scan := bufio.NewScanner(res.Body)
	if !scan.Scan() || scan.Text() != "event: snapshot" || !scan.Scan() || !strings.Contains(scan.Text(), "Public alias") || !scan.Scan() || scan.Text() != "" {
		t.Fatalf("unexpected initial snapshot, HTTP %d: %v", res.StatusCode, scan.Err())
	}
	config.Enabled, config.Revision = false, 2
	if err = f.store.SaveStatusPublication(ctx, "user", config); err != nil {
		t.Fatal(err)
	}
	if !scan.Scan() || scan.Text() != "event: withdrawn" {
		t.Fatalf("missing withdrawal event: %v", scan.Err())
	}
}
func TestPublicStatusSharesDailyTrafficReads(t *testing.T) {
	f := setup(t, "admin")
	ctx := t.Context()
	daily := &countedDailyReads{DailyTrafficRepository: f.store}
	ingress := monitoring.NewTelemetryIngress(nil)
	ingress.ConfigureDailyTraffic(daily)
	f.gate.ConfigureTelemetry(ingress)
	a := &api{Dependencies: Dependencies{Gateway: f.gate, History: f.store}}

	pub := inventory.StatusPublication{Enabled: true, Revision: 1}
	ids := make([]string, 3)
	now := time.Now().UTC().Truncate(time.Millisecond)
	day := now.Add(-time.Hour)
	for i := range ids {
		id, _ := f.enroll()
		ids[i] = id
		pub.Nodes = append(pub.Nodes, inventory.PublishedNode{ID: id, Alias: id})
		if _, err := f.store.SaveDailyTraffic(ctx, id, []*v1.TelemetryDailyTraffic{{
			DayStart: day, DayEnd: day.Add(24 * time.Hour), SampledAt: now,
			RXBytes: "123", TXBytes: "456", Revision: 1,
		}}); err != nil {
			t.Fatal(err)
		}
	}
	feed, err := a.buildStatusFeed(ctx, f.store, pub)
	if err != nil {
		t.Fatal(err)
	}
	if len(daily.reads) != 1 || !slices.Equal(daily.reads[0], slices.Sorted(slices.Values(ids))) {
		t.Fatalf("public baseline daily reads: %v", daily.reads)
	}
	if len(feed.page.Nodes) != len(ids) {
		t.Fatalf("public baseline nodes: %d", len(feed.page.Nodes))
	}
	for _, node := range feed.page.Nodes {
		if node.Daily == nil || node.Daily.RXBytes != "123" || node.Daily.TXBytes != "456" {
			t.Fatalf("public daily traffic missing for %s: %+v", node.ID, node.Daily)
		}
	}
	for range 3 {
		var trends statusTrendStream
		frame := statusFrame{event: "snapshot", value: StatusPage{Nodes: []StatusNode{feed.page.Nodes[0]}}}
		if err := trends.attach(ctx, a, ids[0], &frame); err != nil {
			t.Fatal(err)
		}
		node := frame.value.(StatusPage).Nodes[0]
		if len(node.MetricTrends) == 0 || node.Daily == nil || node.Daily.RXBytes != "123" {
			t.Fatalf("public detail snapshot lost data: %+v", node)
		}
	}
	if len(daily.reads) != 1 {
		t.Fatalf("detail viewers reread daily traffic: %v", daily.reads)
	}
}

func TestStatusLinesKeepAddressesPrivate(t *testing.T) {
	at := time.Now().Add(-time.Hour).UTC()
	batch := v1.TelemetryTCPProbeBatch{SampledAt: at, Targets: []*v1.TelemetryTCPProbe{{Target: "example.org:443", Ping: -1, Loss: 100}}}
	cfg := &v1.TelemetryTCPProbeSettings{Targets: []string{"example.org:443"}}
	lines := statusLines(cfg, monitoring.TCPHistory{Points: []monitoring.TCPHistoryPoint{{TelemetryTCPProbeBatch: batch}}}, nil)
	if len(lines) != 1 || lines[0].Name != "线路 1" || len(lines[0].History) != 1 || lines[0].Latest.Loss != 100 || lines[0].Latest.Ping != -1 || !lines[0].Latest.At.Equal(at) {
		t.Fatal(lines)
	}
}

func TestStatusNodeKeepsGroupReceiptTimesAndKnownCounters(t *testing.T) {
	now := time.Now().UTC()
	live := &monitoring.TelemetryLiveSnapshot{}
	live.MetricsReceivedAt = now
	live.FastReceivedAt = now.Add(-2 * time.Second)
	live.FullReceivedAt = now.Add(-37 * time.Second)
	live.Fast = &monitoring.TelemetryFastView{SampledAt: now.Add(-13 * time.Second)}
	live.Full = &monitoring.TelemetryFullView{SampledAt: now.Add(-48 * time.Second)}
	live.Fast.Traffic = &monitoring.TelemetryTrafficView{
		RXBytes: new("9007199254740993"), TXBytes: new("0"), Quality: []string{"identity_changed", "counter_reset"},
	}
	snapshot := monitoring.LiveSnapshot{Snapshot: monitoring.Snapshot{
		Telemetry: live, TelemetryControl: &monitoring.TelemetryControlStatus{ClockSkewSeconds: -10},
	}}
	project := func() StatusNode { return projectStatusNode(statusNodeSource{}, snapshot) }
	node := project()
	if node.Fast.ReceivedAt == nil || !node.Fast.ReceivedAt.Equal(live.FastReceivedAt) ||
		node.Full.ReceivedAt == nil || !node.Full.ReceivedAt.Equal(live.FullReceivedAt) ||
		!node.Fast.SampledAt.Equal(live.Fast.SampledAt) || !node.Full.SampledAt.Equal(live.Full.SampledAt) {
		t.Fatalf("incorrect group times: %+v, %+v", node.Fast, node.Full)
	}
	if node.Fast.PeriodRX == nil || *node.Fast.PeriodRX != "9007199254740993" ||
		node.Fast.PeriodTX == nil || *node.Fast.PeriodTX != "0" || !slices.Equal(node.Fast.TrafficQuality, live.Fast.Traffic.Quality) {
		t.Fatalf("missing flagged counters: %+v", node.Fast)
	}
	snapshot.TelemetryControl.ClockSkewSeconds = 0
	patch, err := statusNodePatch(node, project())
	if err != nil || len(patch) != 1 || string(patch["clock_skew_seconds"]) != "null" {
		t.Fatalf("clock correction should clear only the warning: %v, %v", patch, err)
	}
	live.Fast.Traffic = &monitoring.TelemetryTrafficView{Quality: []string{"unknown"}}
	live.FastReceivedAt, live.FullReceivedAt = time.Time{}, time.Time{}
	missing := project()
	if missing.Fast.PeriodRX != nil || missing.Fast.PeriodTX != nil || missing.Fast.ReceivedAt != nil || missing.Full.ReceivedAt != nil {
		t.Fatal("missing counters or receive times were invented")
	}
}

func TestStatusNodeIncludesPublicSpecsAndRedactsSecrets(t *testing.T) {
	f := setupConfigured(t, "admin", true)
	id, key := f.enroll()
	token := f.token(id, key)
	ws := f.socket(id, token, v1.TelemetryCapability, v1.TelemetryWebSocketCapability, v1.DailyTrafficCapability, "node.cpu_cores.v1")
	ready := receive(t, ws)
	var settings v1.TelemetryReady
	if ready.Type != "node.telemetry.ready" || v1.DecodeTelemetry(ready.Payload, &settings, false) != nil || settings.Settings == nil {
		t.Fatalf("unexpected telemetry ready frame: %+v", ready)
	}
	ctx := t.Context()
	raw, err := os.ReadFile("../../api/agent/v1/examples/node.metrics.v3.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Payload v1.TelemetryBatch `json:"payload"`
	}
	if err = json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	dayStart := now.Truncate(24 * time.Hour)
	batch := fixture.Payload
	batch.NodeID = id
	batch.Fast[0].SampledAt = now.Add(-13 * time.Second)
	swapTotal, swapUsed := uint64(2000), uint64(128)
	tcpInuse, udpInuse, procs := uint64(64), uint64(12), uint64(118)
	batch.Fast[0].SwapTotal = &swapTotal
	batch.Fast[0].SwapUsed = &swapUsed
	batch.Fast[0].TcpInuse = &tcpInuse
	batch.Fast[0].UdpInuse = &udpInuse
	batch.Fast[0].Errors = slices.DeleteFunc(batch.Fast[0].Errors, func(code string) bool { return code == "sockets_unavailable" || code == "traffic_unavailable" })
	batch.Fast[0].Traffic = &v1.TelemetryTraffic{
		MonthStart: now.Add(-24 * time.Hour), PeriodEnd: now.Add(24 * time.Hour), FilterRevision: batch.Fast[0].FilterRevision,
		RXBytes: new(uint64(9305371)), TXBytes: new(uint64(3939981)), Quality: []string{"identity_changed"},
	}
	batch.Fast[0].Interfaces[0].Name = "eth0-secret"
	rxRate := 1250.0
	batch.Fast[0].Interfaces[0].RXBytesPerSecond = &rxRate
	batch.Fast[0].Interfaces[0].Quality = []string{"partial"}
	batch.Full[0].SampledAt = now
	batch.Full[0].ElapsedSeconds = 60
	batch.Full[0].Processes = &procs
	batch.Full[0].Errors = slices.DeleteFunc(batch.Full[0].Errors, func(code string) bool { return code == "disk_io_unavailable" || code == "processes_unavailable" })
	diskRead, diskWrite, ops, util := 1024.0, 2048.0, 12.0, 18.5
	batch.Full[0].DiskIo = &v1.TelemetryDiskIO{
		ReadBytesPerSecond: &diskRead, WriteBytesPerSecond: &diskWrite,
		ReadIops: &ops, WriteIops: &ops, UtilPercent: &util, Quality: []string{},
	}
	batch.PublicIp = []*v1.TelemetryPublicIP{{Sequence: 1, SampledAt: now, Ipv4: "8.8.8.8", Errors: []string{"ipv6_unavailable"}}}
	batch.DailyTraffic = []*v1.TelemetryDailyTraffic{{
		DayStart: dayStart, DayEnd: dayStart.Add(24 * time.Hour),
		RXBytes: "12345", TXBytes: "67890", SampledAt: now, Revision: 1,
	}}
	applied := v1.Message("node.settings.v3_result", id, auth.Random(), v1.TelemetrySettingsResult{
		Revision: settings.Settings.Revision, AppliedRevision: settings.Settings.Revision, State: "applied",
	})
	applied.CorrelationID = ready.MessageID
	applied.SentAt = now.Add(-10 * time.Second)
	cores := uint64(4)
	send(tWriter{t, ws}, v1.Message("node.heartbeat", id, auth.Random(), v1.Heartbeat{CPUCores: &cores}))
	send(tWriter{t, ws}, applied)
	message := v1.Message("node.metrics.v3", id, batch.BatchID, batch)
	send(tWriter{t, ws}, message)
	resp := receive(t, ws)
	var receipt v1.TelemetryReceipt
	if resp.Type != "node.metrics.receipt" || resp.CorrelationID != message.MessageID || v1.DecodeTelemetry(resp.Payload, &receipt, false) != nil || receipt.AcceptedCount != 3 || len(receipt.DailyTrafficAcks) != 1 {
		t.Fatalf("invalid WSS receipt: %+v", receipt)
	}
	if err := f.store.SaveInventory(ctx, id, v1.NodeInventory{
		SampledAt: now, OSID: "debian", OSName: "Debian 12", OSVersion: "12",
		PublicIpv4: "8.8.8.8", Errors: []string{"public_ipv6_unavailable"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.store.SaveLocation(ctx, id, "8.8.8.8", inventory.Location{CountryCode: "JP", Subdivision: "Tokyo", City: "Chiyoda"}); err != nil {
		t.Fatal(err)
	}
	p := inventory.StatusPublication{Revision: 1, Enabled: true, Nodes: []inventory.PublishedNode{{ID: id, Alias: "Tokyo Node"}}}
	expectStatus(t, f.request("PUT", "/api/v1/settings/status-page", p, true), 204)

	res := f.request("GET", "/api/v1/status", nil, false)
	body := read(res)
	if res.StatusCode != 200 {
		t.Fatalf("status 200 expected, got %d: %s", res.StatusCode, body)
	}
	for _, secret := range []string{"8.8.8.8", "eth0-secret", "NAT test", "agent_version"} {
		if strings.Contains(body, secret) {
			t.Fatalf("secret %q leaked in public status: %s", secret, body)
		}
	}
	page := decodeResponse[StatusPage](t, f.request("GET", "/api/v1/status", nil, false), 200)
	if len(page.Nodes) != 1 {
		t.Fatalf("expected 1 node, got %d", len(page.Nodes))
	}
	node := page.Nodes[0]
	if node.CPUCores == nil || *node.CPUCores != 4 || node.Kind != "nat" || node.Arch != "amd64" || node.Subdivision != "Tokyo" || node.City != "Chiyoda" || !node.IPv4 {
		t.Fatalf("missing public node specs: %+v", node)
	}
	if node.Fast == nil || node.Fast.SwapUsed == nil || *node.Fast.SwapUsed != "128" || node.Fast.TCPInuse == nil || *node.Fast.TCPInuse != "64" {
		t.Fatalf("missing public fast fields: %+v", node.Fast)
	}
	if node.Full == nil || node.Full.Processes == nil || *node.Full.Processes != "118" || node.Full.DiskIO == nil || *node.Full.DiskIO.ReadBytesPerSecond != 1024 {
		t.Fatalf("missing public full fields: %+v", node.Full)
	}
	if node.Fast.RX == nil || *node.Fast.RX != rxRate || node.Fast.TX != nil {
		t.Fatalf("expected only RX bandwidth: %+v", node.Fast)
	}
	if node.Fast.PeriodRX == nil || *node.Fast.PeriodRX != "9305371" || node.Fast.PeriodTX == nil || *node.Fast.PeriodTX != "3939981" ||
		!slices.Equal(node.Fast.TrafficQuality, []string{"identity_changed"}) {
		t.Fatalf("flagged traffic was not published: %+v", node.Fast)
	}
	if node.Fast.ReceivedAt == nil || node.Fast.ReceivedAt.Before(now) || !node.Fast.SampledAt.Equal(batch.Fast[0].SampledAt) ||
		node.Full.ReceivedAt == nil || node.Full.ReceivedAt.Before(now) || node.ClockSkewSeconds > -9 || node.ClockSkewSeconds < -11 {
		t.Fatalf("public receipt times %v and %v, clock offset %ds", node.Fast.ReceivedAt, node.Full.ReceivedAt, node.ClockSkewSeconds)
	}
	wantExpiry := now.Add(time.Duration(max(uint64(90), 3*settings.Settings.HttpReportSeconds)) * time.Second)
	if !node.Full.ExpiresAt.Equal(wantExpiry) {
		t.Fatalf("full expiry = %s, want %s", node.Full.ExpiresAt, wantExpiry)
	}
	if node.Daily == nil || node.Daily.RXBytes != "12345" || node.Daily.TXBytes != "67890" {
		t.Fatalf("missing public daily traffic: %+v", node.Daily)
	}
}

func TestPublicVisitorsShareDemandAndReceiveWSSDelta(t *testing.T) {
	f := setupConfigured(t, "admin", true)
	enableSettings(t, f)
	id, key := f.enroll()
	private, _ := f.enroll()
	other, _ := f.enroll()
	conn := f.socket(id, f.token(id, key), v1.TelemetryCapability, v1.TelemetryWebSocketCapability)
	ready := receive(t, conn)
	var cfg v1.TelemetryReady
	if err := v1.DecodeTelemetry(ready.Payload, &cfg, false); err != nil || cfg.Settings == nil {
		t.Fatal("telemetry ready", err)
	}
	result := v1.Message("node.settings.v3_result", id, auth.Random(), v1.TelemetrySettingsResult{Revision: cfg.Settings.Revision, AppliedRevision: cfg.Settings.Revision, State: "applied"})
	result.CorrelationID = ready.MessageID
	send(tWriter{t, conn}, result)

	publication := inventory.StatusPublication{Revision: 1, Enabled: true, Nodes: []inventory.PublishedNode{{ID: id, Alias: "published"}, {ID: other, Alias: "other published node"}}}
	if err := f.store.SaveStatusPublication(t.Context(), "user", publication); err != nil {
		t.Fatal(err)
	}
	directory := decodeResponse[[]StatusDirectoryNode](t, f.request("GET", "/api/v1/status/nodes", nil, false), 200)
	if len(directory) != 2 || directory[0].ID != id || directory[1].ID != other {
		t.Fatal("directory", directory)
	}
	fallback := decodeResponse[StatusPage](t, f.request("GET", "/api/v1/status?node="+id, nil, false), 200)
	if len(fallback.Nodes) != 1 || fallback.Nodes[0].ID != id {
		t.Fatal("fallback", fallback.Nodes)
	}
	expectStatus(t, f.request("GET", "/api/v1/status?node="+private, nil, false), 404)
	sampleAt := time.Now().UTC().Add(-2 * time.Minute).Truncate(30 * time.Second)
	cpu := 37.5
	bucket := monitoring.NewBucket(id, sampleAt)
	if err := bucket.AddFast(&v1.TelemetryFast{SampledAt: sampleAt, CPUPercent: &cpu}); err != nil {
		t.Fatal(err)
	}
	if err := f.store.SaveTelemetryHistory(t.Context(), []monitoring.NodeHistory{{Node: id, Buckets: []monitoring.Bucket{bucket}}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	open := func(scope string) (*http.Response, *bufio.Reader) {
		t.Helper()
		res := f.request("GET", "/api/v1/status/events?node="+scope, nil, false)
		t.Cleanup(func() { res.Body.Close() })
		return res, bufio.NewReader(res.Body)
	}
	history, hr := open(other + "&view=summary")
	event, body := nextSSE(t, hr)
	var historyPage StatusPage
	if event != "snapshot" || json.Unmarshal([]byte(body), &historyPage) != nil || len(historyPage.Nodes) != 1 || historyPage.Nodes[0].ID != other || historyPage.Nodes[0].MetricTrends != nil {
		t.Fatalf("history view %s %s", event, body)
	}
	if f.gate.TelemetryDemand(id).References != 0 || f.gate.TelemetryDemand(other).References != 1 {
		t.Fatal("one detail viewer activated unrelated nodes")
	}
	one, privateReader := open(private)
	if event, data := nextSSE(t, privateReader); event != "withdrawn" || data != "{}" {
		t.Fatalf("private stream %s %s", event, data)
	}
	one.Body.Close()
	two, r := open(id)
	kind, data := nextSSE(t, r)
	var page StatusPage
	if kind != "snapshot" || json.Unmarshal([]byte(data), &page) != nil || len(page.Nodes) != 1 || page.Nodes[0].ID != id {
		t.Fatalf("unexpected seed %s %s", kind, data)
	}
	initial := page.Nodes[0].MetricTrends
	if len(initial) != 8 || !initial["cpu"].Reset {
		t.Fatal("missing chart baseline", initial)
	}
	if !slices.ContainsFunc(initial["cpu"].Points, func(p monitoring.MetricTrendPoint) bool {
		return p.Source == "history" && p.At.Equal(sampleAt) && p.Values["cpu"] != nil && *p.Values["cpu"] == cpu
	}) {
		t.Fatal("missing retained CPU bucket", initial["cpu"])
	}
	if f.gate.TelemetryDemand(id).References != 1 || f.gate.TelemetryDemand(private).References != 0 {
		t.Fatal("public scope must be shared and restricted to published nodes")
	}
	if err := ackTelemetryLoadDemand(t.Context(), conn, id, cfg.SessionGeneration, receive(t, conn)); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile("../../api/agent/v1/examples/node.metrics.v3.json")
	if err != nil {
		t.Fatal(err)
	}
	var sample struct{ Payload v1.TelemetryBatch }
	if err = json.Unmarshal(raw, &sample); err != nil {
		t.Fatal(err)
	}
	sample.Payload.NodeID = id
	sample.Payload.Fast[0].SampledAt = time.Now().UTC().Add(-time.Second)
	sample.Payload.Full = []*v1.TelemetryFull{}
	sample.Payload.Fast[0].Interfaces[0].Name = "private-interface"
	second := *sample.Payload.Fast[0]
	second.Sequence++
	second.SampledAt = second.SampledAt.Add(time.Second)
	sample.Payload.Fast = append(sample.Payload.Fast, &second)
	send(tWriter{t, conn}, v1.Message("node.metrics.v3", id, sample.Payload.BatchID, sample.Payload))
	reply := receive(t, conn)
	var receipt v1.TelemetryReceipt
	if reply.Type != "node.metrics.receipt" || json.Unmarshal(reply.Payload, &receipt) != nil || receipt.State == "rejected" {
		t.Fatalf("WSS receipt %+v", reply)
	}
	// The shared feed and the detail trend cursor can deliver separate patches.
	var gotFast bool
	var rawTimes []time.Time
	until := time.Now().Add(3 * statusWindowDuration)
	for (!gotFast || len(rawTimes) < 2) && time.Now().Before(until) {
		kind, data = nextSSE(t, r)
		var delta statusDelta
		if kind != "delta" || json.Unmarshal([]byte(data), &delta) != nil || len(delta.Nodes) != 1 || delta.Nodes[id] == nil || strings.Contains(data, "private-interface") || strings.Contains(data, private) {
			t.Fatalf("unexpected delta %s %s", kind, data)
		}
		patch := delta.Nodes[id]
		if fast, ok := patch["fast"]; ok {
			var value StatusFast
			if err := json.Unmarshal(fast, &value); err != nil || value.CPU == nil || *value.CPU != 12.5 || value.ReceivedAt == nil || value.ReceivedAt.Before(second.SampledAt) {
				t.Fatalf("unexpected fast metrics: %s", fast)
			}
			gotFast = true
		}
		if trends, ok := patch["metric_trends"]; ok {
			var live monitoring.MetricTrends
			if err := json.Unmarshal(trends, &live); err != nil {
				t.Fatal(err)
			}
			for _, p := range live["cpu"].Points {
				if p.Source == "live" && p.Values["cpu"] != nil {
					rawTimes = append(rawTimes, p.At)
				}
			}
		}
	}
	if !gotFast || len(rawTimes) != 2 || !rawTimes[0].Equal(sample.Payload.Fast[0].SampledAt) || !rawTimes[1].Equal(second.SampledAt) {
		t.Fatalf("incomplete telemetry updates: gotFast=%t live CPU times=%v", gotFast, rawTimes)
	}
	reconnected, rr := open(id)
	kind, data = nextSSE(t, rr)
	if kind != "snapshot" || json.Unmarshal([]byte(data), &page) != nil || len(page.Nodes) != 1 || !page.Nodes[0].MetricTrends["cpu"].Reset {
		t.Fatalf("reconnect %s %s", kind, data)
	}
	reconnected.Body.Close()
	two.Body.Close()
	waitDemand := func(node string, want int) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for f.gate.TelemetryDemand(node).References != want && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		if got := f.gate.TelemetryDemand(node).References; got != want {
			t.Fatalf("node %s has %d public references, want %d", node, got, want)
		}
	}
	waitDemand(id, 0)
	waitDemand(other, 1)
	overview := f.request("GET", "/api/v1/status/events", nil, false)
	t.Cleanup(func() { overview.Body.Close() })
	if event, _ := nextSSE(t, bufio.NewReader(overview.Body)); event != "snapshot" {
		t.Fatalf("overview seed %s", event)
	}
	waitDemand(id, 1)
	waitDemand(other, 1)
	waitDemand(private, 0)
	overview.Body.Close()
	waitDemand(id, 0)
	waitDemand(other, 1)
	history.Body.Close()
	waitDemand(other, 0)
	scope := f.gate.TelemetryDemand(other)
	if scope.References != 0 || !scope.GraceUntil.After(time.Now()) {
		t.Fatalf("public demand not released: %+v", scope)
	}
}

func TestPublicStatusFixedWindows(t *testing.T) {
	f := setup(t, "admin")
	enableSettings(t, f)
	aID, _ := f.enroll()
	bID, _ := f.enroll()
	cID, _ := f.enroll()
	pub := inventory.StatusPublication{Revision: 1, Enabled: true, Nodes: []inventory.PublishedNode{{ID: aID, Alias: "A"}, {ID: bID, Alias: "B"}, {ID: cID, Alias: "C"}}}
	if err := f.store.SaveStatusPublication(t.Context(), "user", pub); err != nil {
		t.Fatal(err)
	}

	synctest.Test(t, func(t *testing.T) {
		a := &api{Dependencies: Dependencies{Nodes: f.store, Settings: settings.New(f.store), Events: f.store.Events(), Shutdown: t.Context()}}
		ch, leave := a.joinStatus(f.store, statusScope{})
		defer leave()
		if frame := <-ch; frame.event != "snapshot" {
			t.Fatal("first frame", frame.event)
		}
		start := time.Now().Truncate(2 * time.Second)
		at := func(offset time.Duration) { time.Sleep(time.Until(start.Add(offset))) }
		update := func(id string, seconds float64) {
			t.Helper()
			changed, err := f.store.SaveNodeUptime(t.Context(), id, seconds, time.Now(), false)
			if !changed || err != nil {
				t.Fatal("uptime update", changed, err)
			}
			synctest.Wait()
		}
		quiet := func() {
			t.Helper()
			synctest.Wait()
			select {
			case frame := <-ch:
				t.Fatalf("unexpected %s at %v", frame.event, time.Now())
			default:
			}
		}
		check := func(offset time.Duration, want map[string]string) {
			t.Helper()
			synctest.Wait()
			select {
			case frame := <-ch:
				d, ok := frame.value.(statusDelta)
				if frame.event != "delta" || !ok || !d.At.Equal(start.Add(offset)) || len(d.Nodes) != len(want) {
					t.Fatalf("unexpected delta %+v", frame)
				}
				for id, seconds := range want {
					if string(d.Nodes[id]["uptime"]) != seconds {
						t.Fatalf("wrong update for %s: %s", id, d.Nodes[id]["uptime"])
					}
				}
			default:
				t.Fatal("no event at window close")
			}
		}
		at(200 * time.Millisecond)
		update(aID, 10)
		at(600 * time.Millisecond)
		update(bID, 20)
		at(1500 * time.Millisecond)
		update(aID, 11)
		at(1999 * time.Millisecond)
		quiet()
		at(2 * time.Second)
		check(2*time.Second, map[string]string{aID: "11", bID: "20"})
		// An update exactly on the edge belongs to the next window.
		update(cID, 30)
		quiet()
		at(4 * time.Second)
		check(4*time.Second, map[string]string{cID: "30"})
		at(6 * time.Second)
		quiet()
		at(6200 * time.Millisecond)
		update(aID, 12)
		pub.Revision++
		pub.Nodes = pub.Nodes[1:]
		if err := f.store.SaveStatusPublication(t.Context(), "user", pub); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		frame := <-ch
		page, ok := frame.value.(StatusPage)
		if frame.event != "snapshot" || !ok || len(page.Nodes) != 2 || page.Nodes[0].ID != bID || page.Nodes[1].ID != cID || time.Now().Sub(start) != 6200*time.Millisecond {
			t.Fatalf("withdrawal delayed or incorrect: %s", frame.event)
		}
		at(8 * time.Second)
		quiet()
	})
}

func TestPublicStatusSlowViewerResynchronizes(t *testing.T) {
	frames := make(chan statusFrame, 2)
	b := &statusBroadcast{viewers: map[chan statusFrame]statusScope{frames: {}}}
	a := &api{}
	for i := 1; i <= 3; i++ {
		a.publishStatus(b, statusFrame{event: "snapshot", value: StatusPage{}, revision: int64(i)}, statusFrame{event: "delta", value: i})
	}
	if got := <-frames; got.event != "snapshot" || got.revision != 3 || len(frames) != 0 {
		t.Fatal("missing replacement baseline", got)
	}
	a.publishStatus(b, statusFrame{event: "snapshot", value: StatusPage{}, revision: 4}, statusFrame{event: "delta", value: 4})
	if got := <-frames; got.event != "delta" || got.value != 4 {
		t.Fatal("delta after baseline", got)
	}
}

func TestStatusDetailSkipsOtherNodesBeforeEnqueue(t *testing.T) {
	ch := make(chan statusFrame, 1)
	b := &statusBroadcast{viewers: map[chan statusFrame]statusScope{ch: {node: "A", trends: true}}}
	a := new(api)
	snap := statusFrame{event: "snapshot", value: StatusPage{Nodes: []StatusNode{{PublishedNode: inventory.PublishedNode{ID: "B"}}, {PublishedNode: inventory.PublishedNode{ID: "A"}}}}}
	update := statusFrame{event: "delta", value: statusDelta{Nodes: map[string]map[string]json.RawMessage{"B": {"online": json.RawMessage("true")}}}, touched: map[string]bool{"B": true}}
	a.publishStatus(b, snap, update)
	select {
	case <-ch:
		t.Fatal("other node woke detail viewer")
	default:
	}
	update.value = statusDelta{}
	update.touched = map[string]bool{"A": true}
	a.publishStatus(b, snap, update)
	if len(ch) != 1 {
		t.Fatal("trend-only update skipped")
	}
	a.publishStatus(b, snap, update)
	baseline := <-ch
	page := baseline.value.(StatusPage)
	if baseline.event != "snapshot" || len(page.Nodes) != 1 || page.Nodes[0].ID != "A" {
		t.Fatal("overflow baseline", baseline)
	}
	frame, send := (statusScope{node: "C"}).project(snap)
	if !send || !frame.final || frame.event != "withdrawn" {
		t.Fatal("withdrawal", frame)
	}
}

func nextSSE(t *testing.T, r *bufio.Reader) (string, string) {
	t.Helper()
	type frame struct {
		kind, data string
		err        error
	}
	result := make(chan frame, 1)
	go func() {
		var f frame
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				f.err = err
				result <- f
				return
			}
			if line == "\n" {
				result <- f
				return
			}
			if strings.HasPrefix(line, "event: ") {
				f.kind = strings.TrimSpace(strings.TrimPrefix(line, "event: "))
			}
			if strings.HasPrefix(line, "data: ") {
				f.data = strings.TrimSpace(strings.TrimPrefix(line, "data: "))
			}
		}
	}()
	select {
	case f := <-result:
		if f.err != nil {
			t.Fatal(f.err)
		}
		return f.kind, f.data
	case <-time.After(3 * time.Second):
		t.Fatal("event did not arrive within 3 seconds")
		return "", ""
	}
}

func TestStatusBillingVisibilityAndHistoryCache(t *testing.T) {
	f := setup(t, "admin")
	id, _ := f.enroll()
	billing := inventory.BillingUpdate{ExpectedRevision: 1, Price: new("29.99"), Currency: "CNY", PeriodMonths: new(3), ExpiresOn: new("2027-03-31"), TimeZone: "UTC"}
	if _, err := f.store.SaveNodeBilling(t.Context(), "user", id, billing); err != nil {
		t.Fatal(err)
	}
	p := inventory.StatusPublication{Nodes: []inventory.PublishedNode{{ID: id, Alias: "test"}}, Revision: 1, Enabled: true}
	for _, show := range []bool{false, true, false} {
		p.ShowBilling = show
		expectStatus(t, f.request("PUT", "/api/v1/settings/status-page", p, true), 204)
		page := decodeResponse[StatusPage](t, f.request("GET", "/api/v1/status?node="+id, nil, false), 200)
		if len(page.Nodes) != 1 || page.ShowBilling != show {
			t.Fatalf("publication mismatch: %+v", page)
		}
		n := page.Nodes[0]
		if show && (n.Price == nil || *n.Price != "29.99" || n.Months == nil || *n.Months != 3 || n.Expires == nil || n.Currency != "CNY") {
			t.Fatal("published billing fields missing")
		}
		if !show && (n.Price != nil || n.Months != nil || n.Expires != nil || n.Currency != "") {
			t.Fatal("unpublished billing fields exposed")
		}
		p.Revision++
	}
	path := "/api/v1/status/nodes/" + id + "/history"
	first := decodeResponse[StatusHistory](t, f.request("GET", path, nil, false), 200)
	second := decodeResponse[StatusHistory](t, f.request("GET", path+"?range=1h", nil, false), 200)
	if !first.End.Equal(second.End) {
		t.Fatal("identical windows missed the history cache")
	}
	p.Enabled = false
	expectStatus(t, f.request("PUT", "/api/v1/settings/status-page", p, true), 204)
	expectStatus(t, f.request("GET", path, nil, false), 404)
}
