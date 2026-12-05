package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/monitoring"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestAgentMetricsTLSAdmission(t *testing.T) {
	f := setup(t, "admin")
	node, key := f.enroll()
	token := f.token(node, key)
	ctx := context.Background()
	now := time.Now().UTC()
	recorder, err := monitoring.NewTelemetryRecorder(ctx, f.store, now)
	if err != nil {
		t.Fatal(err)
	}
	ingress := monitoring.NewTelemetryIngress(recorder)
	server := httptest.NewTLSServer(NewRouter(Dependencies{Agents: f.agents, Telemetry: ingress}))
	defer server.Close()
	raw, err := os.ReadFile("../../api/agent/v1/examples/node.metrics.v3.json")
	if err != nil {
		t.Fatal(err)
	}
	var e struct {
		Payload v1.TelemetryBatch `json:"payload"`
	}
	if err = json.Unmarshal(raw, &e); err != nil {
		t.Fatal(err)
	}
	b := e.Payload
	b.NodeID = node
	b.Fast[0].SampledAt = now
	b.Full[0].SampledAt = now
	raw, err = json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	request := func(body, query string, headers http.Header) (int, http.Header, string) {
		t.Helper()
		req, err := http.NewRequest("POST", server.URL+"/api/v1/agents/metrics"+query, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header = headers
		res, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, res.Header, string(data)
	}
	headers := http.Header{"Authorization": []string{"Bearer " + token}, "Content-Type": []string{"application/json"}}
	status, _, data := request(string(raw), "", headers)
	if status != 409 || !strings.Contains(data, "stale_session") {
		t.Fatal(status, data)
	}
	if err = ingress.Activate(node, auth.Hash(token), "generation", now.Add(time.Hour), v1.DefaultTelemetrySettings(), now); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		status, _, data = request(string(raw), "", headers)
		var receipt v1.TelemetryReceipt
		if status != 200 || json.Unmarshal([]byte(data), &receipt) != nil || receipt.Validate(2) != nil || receipt.AcceptedCount != uint64(2-2*i) {
			t.Fatal(status, data)
		}
	}
	// No management connection was established. Upload does not mark the node online.
	if err = recorder.Flush(ctx, now, true); err != nil {
		t.Fatal(err)
	}
	history, err := f.store.MetricHistory(ctx, node, now.Add(-time.Minute), now.Add(time.Minute), 30)
	if err != nil || len(history.Points) != 1 || history.Points[0].CPU.Count != 1 {
		t.Fatal("duplicate persisted", history, err)
	}
	observed, err := f.store.Node(ctx, node)
	if err != nil || observed.State == "online" {
		t.Fatal("POST changed management state", observed.State, err)
	}
	for _, tc := range []struct {
		name, body, query string
		headers           http.Header
		status            int
	}{
		{"cookie identity", string(raw), "", http.Header{"Cookie": []string{"viorka_session=example"}}, 403},
		{"missing auth", string(raw), "", http.Header{}, 401},
		{"URL credentials", string(raw), "?token=hidden", headers, 403},
		{"origin", string(raw), "", http.Header{"Authorization": headers["Authorization"], "Origin": []string{"https://browser.test"}}, 403},
		{"wrong media", string(raw), "", http.Header{"Authorization": headers["Authorization"], "Content-Type": []string{"text/plain"}}, 415},
		{"oversized", strings.Repeat(" ", v1.TelemetryMaxBodyBytes+1), "", headers, 413},
		{"unknown fields", `{"extra":true}`, "", headers, 400},
		{"cross node", strings.Replace(string(raw), node, "other-node", 1), "", headers, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, _, data := request(tc.body, tc.query, tc.headers)
			if status != tc.status {
				t.Fatal(status, data)
			}
		})
	}
	// Drain the bucket with one fixed admission time so slow TLS requests under
	// the race detector cannot replenish it during this HTTP response check.
	budgetTime := time.Now().Add(5 * time.Minute)
	session := auth.Hash(token)
	for i := 0; i < 32; i++ {
		_, err := ingress.Receive(ctx, node, session, "", []byte("{}"), true, budgetTime)
		var invalid *v1.TelemetryValidationError
		if !errors.As(err, &invalid) {
			t.Fatalf("draining telemetry budget at request %d: %v", i, err)
		}
	}
	status, h, data := request("{}", "", headers)
	if status != 429 || h.Get("Retry-After") != "1" || !strings.Contains(data, "rate_limited") {
		t.Fatalf("rate-limited response: status=%d headers=%v body=%s", status, h, data)
	}
	// A known expired session returns refreshable classification even when no
	// capability binding exists for that replacement token.
	challenge, err := f.agents.Challenge(ctx, node, f.server.URL)
	if err != nil {
		t.Fatal(err)
	}
	expiredToken := auth.Random()
	if _, err = f.store.ConsumeChallenge(ctx, challenge.ID, func(string, string) bool { return true }, auth.Hash(expiredToken), now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	expiredHeaders := headers.Clone()
	expiredHeaders.Set("Authorization", "Bearer "+expiredToken)
	status, _, data = request(string(raw), "", expiredHeaders)
	if status != 401 || !strings.Contains(data, "session_expired") {
		t.Fatal(status, data)
	}
	// Refresh uses the existing signed challenge helper, never the telemetry POST.
	token = f.token(node, key)
	headers.Set("Authorization", "Bearer "+token)
	if err = f.agents.Revoke(ctx, f.session.User.ID, node); err != nil {
		t.Fatal(err)
	}
	status, _, data = request(string(raw), "", headers)
	if status != 401 || !strings.Contains(data, "session_invalid") {
		t.Fatal("revoked token", status, data)
	}
}

func TestTenMinuteMetricHistory(t *testing.T) {
	f := setup(t, "admin")
	node, _ := f.enroll()
	now := time.Now().UTC().Truncate(time.Minute)
	buckets := []monitoring.Bucket{}
	// Keep both in-window buckets in the same UTC minute, with room for the
	// rolling query window to advance after fixture setup.
	for i, age := range []time.Duration{11 * time.Minute, 7 * time.Minute, 6*time.Minute + 30*time.Second} {
		at := now.Add(-age)
		bucket := monitoring.NewBucket(node, at)
		cpu := float64(10 + i)
		if err := bucket.AddFast(&v1.TelemetryFast{Sequence: uint64(i + 1), SampledAt: at, CPUPercent: &cpu, FilterRevision: strings.Repeat("a", 64), Errors: []string{"network_unavailable"}}); err != nil {
			t.Fatal(err)
		}
		buckets = append(buckets, bucket)
	}
	if err := f.store.SaveTelemetryHistory(context.Background(), []monitoring.NodeHistory{{Node: node, Buckets: buckets}}, now); err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/nodes/" + node + "/metrics/history?range=10m"
	res := f.request("GET", path, nil, true)
	defer res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("history: %d %s", res.StatusCode, read(res))
	}
	var result struct {
		Period int `json:"period_seconds"`
		Points []struct {
			Start int64 `json:"bucket_start"`
			CPU   struct {
				Avg float64 `json:"avg"`
			} `json:"cpu"`
		} `json:"points"`
	}
	if err := json.NewDecoder(res.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if result.Period != 30 || len(result.Points) != 2 {
		t.Fatalf("unexpected history: %+v", result)
	}
	if result.Points[0].CPU.Avg != 11 || result.Points[1].CPU.Avg != 12 || result.Points[1].Start-result.Points[0].Start != 30 {
		t.Fatalf("lost server aggregation: %+v", result)
	}
	minute := f.request("GET", path+"&period_seconds=60", nil, true)
	defer minute.Body.Close()
	if minute.StatusCode != 200 {
		t.Fatalf("minute history: %d %s", minute.StatusCode, read(minute))
	}
	if err := json.NewDecoder(minute.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if result.Period != 60 || len(result.Points) != 1 || result.Points[0].CPU.Avg != 11.5 || result.Points[0].Start%60 != 0 {
		t.Fatalf("incorrect minute aggregation: %+v", result)
	}
	for _, query := range []string{"?range=10m&period_seconds=0", "?range=10m&period_seconds=bad", "?range=1h&period_seconds=60"} {
		invalid := f.request("GET", "/api/v1/nodes/"+node+"/metrics/history"+query, nil, true)
		invalid.Body.Close()
		if invalid.StatusCode != 400 {
			t.Fatalf("invalid period accepted: %s status=%d", query, invalid.StatusCode)
		}
	}
	unauth := f.request("GET", path, nil, false)
	defer unauth.Body.Close()
	if unauth.StatusCode != 401 {
		t.Fatalf("unauthenticated history: %d", unauth.StatusCode)
	}
}
