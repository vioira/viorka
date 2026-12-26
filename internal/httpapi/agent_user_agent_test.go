package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/settings"
	v1 "github.com/vioira/viorka/protocol/v1"
)

const uaSettingsPath = "/api/v1/settings/agent-user-agent"

func editAgentHeader(t *testing.T, f *fixture, revision int64, action, mode, value string) settings.AgentUserAgentConfig {
	t.Helper()
	edit := settings.AgentUserAgentEdit{Revision: revision, Action: action, Mode: mode, Value: value}
	res := f.request("PUT", uaSettingsPath, edit, true)
	body := read(res)
	var c settings.AgentUserAgentConfig
	if res.StatusCode != 200 || json.Unmarshal([]byte(body), &c) != nil || c.Revision != revision+1 || strings.Contains(body, "fixture-ua-") {
		t.Fatal("invalid or sensitive policy response", action, res.StatusCode)
	}
	return c
}

func TestAgentUserAgentAPI(t *testing.T) {
	for _, role := range []string{"viewer", "operator"} {
		f := setup(t, role)
		enableSettings(t, f)
		for _, endpoint := range []string{uaSettingsPath, uaSettingsPath + "/secret"} {
			expectStatus(t, f.request("GET", endpoint, nil, true), 403)
		}
		expectStatus(t, f.request("PUT", uaSettingsPath, map[string]any{}, true), 403)
	}
	f := setup(t, "admin")
	enableSettings(t, f)
	const a, b = "fixture-ua-alpha", "fixture-ua-beta"
	initial := decodeResponse[settings.AgentUserAgentConfig](t, f.request("GET", uaSettingsPath, nil, true), 200)
	if initial.Mode != "off" || initial.Configured || initial.Revision != 1 {
		t.Fatal("unexpected initial policy")
	}
	expectStatus(t, f.request("GET", uaSettingsPath+"/secret?query", nil, true), 400)
	expectStatus(t, f.request("PUT", uaSettingsPath, map[string]any{"action": "configure", "revision": 1, "value": "invalid\r\n", "other": false}, true), 400)
	config := editAgentHeader(t, f, 1, "configure", "", a)
	if config.Mode != "observe" {
		t.Fatal(config.Mode)
	}
	expectStatus(t, f.request("PUT", uaSettingsPath, settings.AgentUserAgentEdit{Action: "mode", Revision: 1, Mode: "enforce"}, true), 409)
	check := func(path, header string, blocked bool) {
		t.Helper()
		method := "POST"
		if path == "ws" {
			method = "GET"
		}
		req, err := http.NewRequestWithContext(t.Context(), method, f.server.URL+"/api/v1/agents/"+path, strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", header)
		res, err := f.server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body := read(res)
		if (res.StatusCode == 412) != blocked || res.StatusCode < 400 || strings.Contains(body, "fixture-ua-") || blocked && !strings.Contains(body, "user_agent_required") {
			t.Fatalf("%s unexpected status or sensitive response %d", path, res.StatusCode)
		}
	}
	requests := func() AgentUserAgentRequests {
		t.Helper()
		return decodeResponse[AgentUserAgentResponse](t, f.request("GET", uaSettingsPath, nil, true), 200).Requests
	}
	check("register", "", false)
	if q := requests(); q.HTTP != 1 || q.HTTPMismatch != 1 {
		t.Fatal("missing observation", q)
	}
	editAgentHeader(t, f, 2, "mode", "enforce", "")
	for _, path := range []string{"register", "enroll", "challenge", "session", "ws"} {
		check(path, "", true)
		check(path, "fixture-ua-wrong", true)
		check(path, a, false) // the UA alone cannot grant access
	}
	if q := requests(); q.HTTP != 12 || q.HTTPMismatch != 8 || q.WSS != 3 || q.WSSMismatch != 2 {
		t.Fatal("incorrect enforcement counters", q)
	}
	generic := f.request("GET", "/api/v1/settings", nil, true)
	if body := read(generic); strings.Contains(body, "fixture-ua-") || !strings.Contains(body, `"agent_user_agent_required":true`) {
		t.Fatal("incorrect enrollment indicator")
	}
	editAgentHeader(t, f, 3, "prepare", "", b)
	if q := requests(); q != (AgentUserAgentRequests{}) {
		t.Fatal("old requests attributed to a new policy", q)
	}
	readSecret := func() AgentUserAgentSecret {
		t.Helper()
		res := f.request("GET", uaSettingsPath+"/secret", nil, true)
		if res.Header.Get("Cache-Control") != "no-store" {
			t.Fatal("cacheable secret")
		}
		return decodeResponse[AgentUserAgentSecret](t, res, 200)
	}
	secret := readSecret()
	if secret.Current != a || secret.Secondary != b || secret.CloudflareRule != `(http.host eq "127.0.0.1" and starts_with(http.request.uri.path, "/api/v1/agents/") and not (http.user_agent eq "fixture-ua-alpha" or http.user_agent eq "fixture-ua-beta"))` {
		t.Fatal("wrong Cloudflare overlap expression")
	}
	check("ws", a, false)
	check("ws", b, false)
	editAgentHeader(t, f, 4, "activate", "", "")
	if readSecret().Current != b {
		t.Fatal("wrong active header")
	}
	check("ws", a, false)
	check("ws", b, false)
	editAgentHeader(t, f, 5, "retire", "", "")
	check("ws", a, true)
	check("ws", b, false)
	if strings.Contains(readSecret().CloudflareRule, a) {
		t.Fatal("stale rule")
	}
	editAgentHeader(t, f, 6, "mode", "off", "")
	check("ws", "", false)
}

func TestAgentUserAgentObservationAndLegacy(t *testing.T) {
	f := setup(t, "admin")
	enableSettings(t, f)
	id, key := f.enroll()
	legacyID, legacyKey := f.enroll()
	c := f.socket(id, f.token(id, key), v1.PanelUserAgentCapability)
	legacy := f.socket(legacyID, f.token(legacyID, legacyKey))
	editAgentHeader(t, f, 1, "configure", "", "fixture-ua-alpha")
	change := receive(t, c)
	var payload v1.PanelUserAgent
	if change.Type != v1.PanelUserAgentType || v1.Decode(change.Payload, &payload) != nil || payload.Value == nil || *payload.Value != "fixture-ua-alpha" || payload.Revision != 2 {
		t.Fatal("missing change")
	}
	reply := v1.Message(v1.PanelUserAgentResultType, id, auth.Random(), v1.PanelUserAgentResult{Revision: 2, State: "applied"})
	reply.CorrelationID = change.MessageID
	send(tWriter{t, c}, reply)
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		stats, err := settings.New(f.store).AgentUserAgentConfig(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if stats.Stats.Current != 0 {
			t.Fatal("receipt counted as handshake")
		}
		if stats.Stats.Mismatch == 2 && stats.Stats.Unsupported == 1 && len(stats.Stats.Attention) == 2 && (stats.Stats.Attention[0].Delivery == "applied" || stats.Stats.Attention[1].Delivery == "applied") {
			break
		}
		if time.Now().After(end) {
			t.Fatal("missing observations", stats.Stats)
		}
	}
	editAgentHeader(t, f, 2, "mode", "enforce", "")
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	if _, _, err := legacy.Read(ctx); err == nil || ctx.Err() != nil {
		t.Fatal("legacy peer received an unknown frame or remained connected")
	}
	if _, _, err := c.Read(ctx); err == nil || ctx.Err() != nil {
		t.Fatal("noncompliant WSS remained connected")
	}
}

func TestAgentUserAgentSupersededDelivery(t *testing.T) {
	f := setup(t, "admin")
	enableSettings(t, f)
	id, key := f.enroll()
	c := f.socket(id, f.token(id, key), v1.PanelUserAgentCapability)
	editAgentHeader(t, f, 1, "configure", "", "fixture-ua-alpha")
	first := receive(t, c)
	editAgentHeader(t, f, 2, "prepare", "", "fixture-ua-beta")
	editAgentHeader(t, f, 3, "activate", "", "")
	receipt := func(revision int64, correlation string) {
		t.Helper()
		reply := v1.Message(v1.PanelUserAgentResultType, id, auth.Random(), v1.PanelUserAgentResult{Revision: revision, State: "applied"})
		reply.CorrelationID = correlation
		send(tWriter{t, c}, reply)
	}
	receipt(2, first.MessageID)
	next := receive(t, c)
	var payload v1.PanelUserAgent
	if next.Type != v1.PanelUserAgentType || next.MessageID == first.MessageID ||
		v1.Decode(next.Payload, &payload) != nil || payload.Revision != 4 || payload.Value == nil || *payload.Value != "fixture-ua-beta" {
		t.Fatal("did not converge to the latest policy")
	}
	// A receipt naming the previous command cannot mark the latest one applied.
	receipt(4, first.MessageID)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	if _, _, err := c.Read(ctx); err == nil || ctx.Err() != nil {
		t.Fatal("invalid correlation accepted")
	}
	cfg, err := settings.New(f.store).AgentUserAgentConfig(t.Context())
	if err != nil || len(cfg.Stats.Attention) != 1 || cfg.Stats.Attention[0].Delivery != "pending" || cfg.Stats.Current != 0 {
		t.Fatal("untrusted receipt changed state", err)
	}
}
