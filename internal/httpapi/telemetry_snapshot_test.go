package httpapi

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/danielgtaylor/huma/v2"
	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/inventory"
	"github.com/vioira/viorka/internal/monitoring"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestTelemetryCachedWSSFeedsRESTAndBrowserSocket(t *testing.T) {
	f := setup(t, "admin")
	node, key := f.enroll()
	token := f.token(node, key)
	now := time.Now().UTC()
	ctx := context.Background()
	recorder, err := monitoring.NewTelemetryRecorder(ctx, f.store, now)
	if err != nil {
		t.Fatal(err)
	}
	ingress := monitoring.NewTelemetryIngress(recorder)
	f.gate.ConfigureTelemetry(ingress)
	settings := v1.DefaultTelemetrySettings()
	if err = ingress.Activate(node, auth.Hash(token), "generation", now.Add(15*time.Minute), settings, now); err != nil {
		t.Fatal(err)
	}
	stream := browserTestSocket(t, f)
	browserSend(t, stream, browserMessage{Type: "subscribe", Enabled: true, Scope: "node=" + node + "&view=live", Generation: 1})
	readBrowserMetrics(t, stream)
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
	batch := fixture.Payload
	batch.NodeID = node
	batch.Fast[0].SampledAt = now
	batch.Full[0].SampledAt = now
	batch.Full[0].ElapsedSeconds = 60
	batch.Full[0].Errors = slices.DeleteFunc(batch.Full[0].Errors, func(code string) bool { return code == "disk_io_unavailable" })
	read, write, ops, util := 1024.0, 0.0, 2.0, 25.0
	batch.Full[0].DiskIo = &v1.TelemetryDiskIO{ReadBytesPerSecond: &read, WriteBytesPerSecond: &write, ReadIops: &ops, WriteIops: &write, UtilPercent: &util, Quality: []string{"partial"}}

	admit := func() v1.TelemetryReceipt {
		t.Helper()
		raw, err := json.Marshal(batch)
		if err != nil {
			t.Fatal(err)
		}
		receipt, err := ingress.ReceiveWebSocket(ctx, node, auth.Hash(token), "generation", batch.BatchID, raw, false, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return receipt
	}
	if receipt := admit(); receipt.AcceptedCount != 2 {
		t.Fatal(receipt)
	}
	frame := readBrowserMetrics(t, stream)
	live := frame.Items[node]
	if live.Telemetry == nil || live.ManagementOnline || live.Stale || live.Telemetry.FastStale || len(live.Telemetry.Points) != 0 {
		t.Fatalf("fresh cached WSS sample not exposed independently: %+v", live)
	}
	if live.Telemetry.Fast.Interfaces[0].RXBytes != "9007199254740993" || live.TelemetryControl == nil || live.TelemetryControl.Mode != "http" || live.TelemetryControl.References != 1 {
		t.Fatal("exact counters/control status missing")
	}

	if live.Telemetry.Full.DiskIo == nil || *live.Telemetry.Full.DiskIo.ReadBytesPerSecond != 1024 || !hasLiveDiskPoint(live.MetricTrends["disk_io"]) {
		t.Fatal("disk summary missing from WebSocket", live.Telemetry)
	}
	detail := decodeResponse[inventory.Node](t, f.request("GET", "/api/v1/nodes/"+node, nil, true), 200)
	if detail.Monitoring.Telemetry == nil || len(detail.Monitoring.Telemetry.Points) != 0 {
		t.Fatal("node REST repeated live curve")
	}
	// The same enrolled node and sample used to be serialized with its monitoring snapshot.
	listPath := "/api/v1/nodes?pageSize=50&pageIndex=1"
	list := decodeResponse[struct{ Items []map[string]json.RawMessage }](t, f.request("GET", listPath, nil, true), 200)
	if len(list.Items) != 1 {
		t.Fatal("missing node in inventory")
	}
	row := list.Items[0]
	var compact monitoring.MetricSummary
	if err := json.Unmarshal(row["metrics"], &compact); err != nil {
		t.Fatal(err)
	}
	if _, ok := row["monitoring"]; ok || compact.CPU == nil || *compact.CPU != 12.5 || compact.Memory == nil || *compact.Memory != 50 {
		t.Fatal("unexpected list projection", compact)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(row["metrics"], &fields); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"telemetry", "settings", "telemetry_control", "history", "fast", "full", "points"} {
		if _, ok := fields[key]; ok {
			t.Fatalf("unexpected detail field %q", key)
		}
	}
	compactJSON, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	var item any
	if err := json.Unmarshal(compactJSON, &item); err != nil {
		t.Fatal(err)
	}
	doc := OpenAPIDocument()
	result := &huma.ValidateResult{}
	huma.Validate(doc.Components.Schemas, doc.Components.Schemas.Map()["NodeListItem"], &huma.PathBuffer{}, huma.ModeReadFromServer, item, result)
	if len(result.Errors) > 0 {
		t.Fatalf("node with metrics violates OpenAPI: %v", result.Errors)
	}
	delete(row, "metrics")
	row["monitoring"], err = json.Marshal(detail.Monitoring)
	if err != nil {
		t.Fatal(err)
	}
	previousJSON, err := json.Marshal(row)
	if err != nil || len(compactJSON) >= len(previousJSON) {
		t.Fatal("list projection did not reduce the row", err)
	}
	t.Logf("node JSON before %d bytes, after %d bytes", len(previousJSON), len(compactJSON))
	metadata := decodeResponse[NodesResponse](t, f.request("GET", listPath+"&metrics=false", nil, true), 200)
	if len(metadata.Items) != 1 || metadata.Items[0].ID != node || metadata.Items[0].Metrics != nil {
		t.Fatal("inventory-only node list", metadata)
	}
	expectStatus(t, f.request("GET", listPath+"&metrics=invalid", nil, true), 400)
	originalGroupReceived := live.Telemetry.FastReceivedAt
	snapshot := decodeResponse[monitoring.Snapshot](t, f.request("GET", "/api/v1/nodes/"+node+"/metrics", nil, true), 200)
	if snapshot.ManagementOnline || snapshot.Stale || snapshot.Telemetry == nil {
		t.Fatal("REST conflates management and freshness")
	}

	if snapshot.Telemetry.Full.DiskIo == nil || *snapshot.Telemetry.Full.DiskIo.ReadIops != 2 {
		t.Fatal("disk summary missing from REST")
	}
	if receipt := admit(); receipt.DuplicateCount != 2 {
		t.Fatal("WSS replay dedup", receipt)
	}
	delta := readBrowserMetrics(t, stream).Items[node]
	if delta.Telemetry.Fast != nil || delta.Telemetry.Full != nil || delta.Telemetry.Settings != nil {
		t.Fatal("unchanged groups repeated")
	}
	if delta.Reset || len(delta.Telemetry.Points) != 0 || !delta.Telemetry.FastReceivedAt.Equal(originalGroupReceived) {
		t.Fatal("duplicate created points or refreshed group time")
	}
	next := settings
	next.Revision++
	next.CollectionSeconds = 60
	next.HttpReportSeconds = 30
	if err = ingress.Activate(node, auth.Hash(token), "generation", now.Add(15*time.Minute), next, time.Now()); err != nil {
		t.Fatal(err)
	}
	updated := readBrowserMetrics(t, stream).Items[node]
	if updated.Telemetry.Settings == nil || *updated.Telemetry.Settings != next || len(updated.Telemetry.Points) != 0 {
		t.Fatal("applied settings did not update WebSocket without fabricating points")
	}
	summaryStream := browserTestSocket(t, f)
	browserSend(t, summaryStream, browserMessage{Type: "subscribe", Enabled: true, Scope: "id=" + node, Generation: 1})
	summaryFrame := browserReceive(t, summaryStream, "metrics", "")
	var frameSummary MetricSummaryFrame
	decodeBrowserData(t, summaryFrame, &frameSummary)
	summary := frameSummary.Items[node]
	if !frameSummary.Reset || summary.CPU == nil || summary.Memory == nil || summary.ExpiresAt.IsZero() {
		t.Fatal("missing list summary", frameSummary)
	}
	var rawFrame struct {
		Items map[string]map[string]any `json:"items"`
	}
	decodeBrowserData(t, summaryFrame, &rawFrame)
	if rawFrame.Items[node]["telemetry"] != nil || summary.RAMTotal == nil || summary.RAMUsed == nil || summary.TCPProbes != nil || summary.DailyTraffic != nil || summary.TrafficBillingMode != "both" || summary.TrafficExpiresAt != nil {
		t.Fatal("list summary leaked fields", rawFrame)
	}

	current, err := f.store.Node(ctx, node)
	if err != nil || current.State == "online" {
		t.Fatal("POST fabricated management presence", err)
	}
}

func TestNodeListTCPProbesAcrossAgentRestart(t *testing.T) {
	f := setupConfigured(t, "admin", true)
	node, _ := f.enroll()
	ctx := context.Background()
	firstAt := time.Now().UTC()
	settings := v1.DefaultTelemetrySettings()
	settings.TcpProbe = &v1.TelemetryTCPProbeSettings{Targets: []string{"example.com:443"}, Names: []string{"线路 A"}}
	settings, err := f.store.SaveTelemetrySettings(ctx, f.session.User.ID, node, settings)
	if err != nil {
		t.Fatal(err)
	}
	ingress := monitoring.NewTelemetryIngress(f.recorder)
	f.gate.ConfigureTelemetry(ingress)
	activate := func(session string, at time.Time) {
		t.Helper()
		if err := ingress.Activate(node, session, session, at.Add(time.Hour), settings, at, monitoring.TelemetryCapabilities{TCPProbe: true}); err != nil {
			t.Fatal(err)
		}
	}
	firstRun, secondRun := "11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222"
	firstSession, secondSession := strings.Repeat("a", 64), strings.Repeat("b", 64)
	send := func(run, session string, sequence uint64, at time.Time, probes *v1.TelemetryTCPProbeBatch) {
		t.Helper()
		full := &v1.TelemetryFull{
			Sequence: sequence, SampledAt: at, TcpProbes: probes,
			Errors: []string{"disk_unavailable", "disk_io_unavailable", "load_unavailable", "processes_unavailable", "os_unavailable"},
		}
		batch := v1.TelemetryBatch{NodeID: node, RunID: run, BatchID: "batch", Fast: []*v1.TelemetryFast{}, Full: []*v1.TelemetryFull{full}, PublicIp: []*v1.TelemetryPublicIP{}}
		raw, err := json.Marshal(batch)
		if err != nil {
			t.Fatal(err)
		}
		if receipt, err := ingress.ReceiveWebSocket(ctx, node, session, session, batch.BatchID, raw, true, at); err != nil || receipt.AcceptedCount != 1 {
			t.Fatal(receipt, err)
		}
	}
	probes := func(at time.Time, ping float64) *v1.TelemetryTCPProbeBatch {
		return &v1.TelemetryTCPProbeBatch{SampledAt: at, Targets: []*v1.TelemetryTCPProbe{{Target: "example.com:443", Ping: ping}}}
	}
	activate(firstSession, firstAt)
	send(firstRun, firstSession, 1, firstAt, probes(firstAt, 42))
	restartedAt := firstAt.Add(time.Second)
	activate(secondSession, restartedAt)
	send(secondRun, secondSession, 1, restartedAt, nil)
	assertProbe := func(summary *monitoring.TCPProbeSummary, ping float64, sampledAt time.Time) {
		t.Helper()
		if summary == nil || !summary.SampledAt.Equal(sampledAt) || len(summary.Targets) != 1 || summary.Targets[0].Ping != ping || summary.Targets[0].Name != "线路 A" {
			t.Fatalf("unexpected probe summary: %+v", summary)
		}
	}
	list := decodeResponse[NodesResponse](t, f.request("GET", "/api/v1/nodes", nil, true), 200)
	detail := decodeResponse[inventory.Node](t, f.request("GET", "/api/v1/nodes/"+node, nil, true), 200)
	live := detail.Monitoring.Telemetry
	if live.RunID != secondRun || live.Full == nil || live.Full.TcpProbes != nil {
		t.Fatal("test did not reach the first full sample after restart", live)
	}
	assertProbe(list.Items[0].Metrics.TCPProbes, 42, firstAt)
	c := browserTestSocket(t, f)
	browserSend(t, c, browserMessage{Type: "subscribe", Enabled: true, Scope: "id=" + node, Generation: 1})
	initial := browserReceive(t, c, "metrics", "")
	decodeFrame := func(data any) MetricSummaryFrame {
		t.Helper()
		raw, err := json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
		var f MetricSummaryFrame
		if err := json.Unmarshal(raw, &f); err != nil {
			t.Fatal(err)
		}
		return f
	}
	assertProbe(decodeFrame(initial.Data).Items[node].TCPProbes, 42, firstAt)
	updatedAt := restartedAt.Add(time.Second)
	send(secondRun, secondSession, 2, updatedAt, probes(updatedAt, 64))
	readCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	for {
		kind, raw, err := c.Read(readCtx)
		if err != nil || kind != websocket.MessageText {
			t.Fatalf("waiting for live probe update: %v", err)
		}
		var frame browserFrame
		if err := json.Unmarshal(raw, &frame); err != nil {
			t.Fatal(err)
		}
		if frame.Event == "metrics" {
			updated := decodeFrame(frame.Data)
			if updated.Reset {
				t.Fatal("probe update unexpectedly reset the subscription")
			}
			assertProbe(updated.Items[node].TCPProbes, 64, updatedAt)
			break
		}
	}
	// Clearing a name takes effect before the Agent acknowledges the edit,
	// including for a retained observation that still names the old line.
	setTCPHistoryTargets(t, f, node, "example.com:443")
	list = decodeResponse[NodesResponse](t, f.request("GET", "/api/v1/nodes", nil, true), 200)
	current := list.Items[0].Metrics.TCPProbes
	if current == nil || len(current.Targets) != 1 || current.Targets[0].Name != "example.com:443" || current.Targets[0].Ping != 64 {
		t.Fatal("cleared name still displayed", current)
	}
}

func hasLiveDiskPoint(trend monitoring.MetricTrendDelta) bool {
	for _, p := range trend.Points {
		if p.Source == "live" && p.Values["disk_write"] != nil && *p.Values["disk_write"] == 0 && p.Partial {
			return true
		}
	}
	return false
}

func TestListAndPublicProbeSelectionFollowNodeOrder(t *testing.T) {
	targets := []string{"a.test:80", "b.test:80", "c.test:80", "d.test:80"}
	cfg := v1.DefaultTelemetrySettings()
	cfg.TcpProbe = &v1.TelemetryTCPProbeSettings{Targets: targets}
	for _, tc := range []struct {
		selection []string
		want      []string
	}{{nil, targets[:3]}, {[]string{targets[3], targets[1]}, []string{targets[1], targets[3]}}, {[]string{}, nil}, {[]string{"other.test:80"}, nil}} {
		probes := &monitoring.TCPProbeSummary{}
		for i := len(targets) - 1; i >= 0; i-- {
			probes.Targets = append(probes.Targets, monitoring.TCPProbeTargetView{TelemetryTCPProbe: v1.TelemetryTCPProbe{Target: targets[i]}})
		}
		live := monitoring.TelemetryLiveSnapshot{TCPProbes: probes, Settings: &cfg}
		metrics := listMetricSummary(monitoring.Snapshot{Telemetry: &live}, cfg.TcpProbe, tc.selection)
		var got []string
		if metrics.TCPProbes != nil {
			for _, p := range metrics.TCPProbes.Targets {
				got = append(got, p.Target)
			}
		}
		if !slices.Equal(got, tc.want) {
			t.Fatalf("node list: %v, want %v", got, tc.want)
		}
		n := projectStatusNode(statusNodeSource{probes: cfg.TcpProbe, displayTargets: tc.selection}, monitoring.LiveSnapshot{})
		if len(n.Lines) != len(targets) {
			t.Fatal(n)
		}
		page := StatusPage{Nodes: []StatusNode{n}}
		got = nil
		for _, line := range page.overview().Nodes[0].Lines {
			got = append(got, targets[line.Slot-1])
		}
		if !slices.Equal(got, tc.want) || len(page.Nodes[0].Lines) != len(targets) {
			t.Fatal("public overview/detail", got, page)
		}
	}
}
