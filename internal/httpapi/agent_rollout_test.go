package httpapi

import (
	"strings"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/agentupdate"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestAgentRolloutAdmin(t *testing.T) {
	const path = "/api/v1/agent-rollout"
	for _, role := range []string{"operator", "viewer"} {
		f := setup(t, role)
		for _, method := range []string{"GET", "POST", "PATCH"} {
			expectStatus(t, f.request(method, path, nil, true), 403)
		}
	}
	off := setup(t, "admin")
	expectStatus(t, off.request("GET", path, nil, true), 503)
	expectStatus(t, off.request("POST", path, map[string]any{}, true), 503)
	f := setupConfigured(t, "admin", true)
	node, _ := f.enroll()
	ctx := t.Context()
	release := v1.AgentUpdate{Version: "v2.0.0", SHA256: strings.Repeat("c", 64)}
	if err := f.store.SaveAgentReleases(ctx, map[string]v1.AgentUpdate{"amd64": release}); err != nil {
		t.Fatal(err)
	}
	if err := f.store.Online(ctx, node, v1.Hello{OS: "linux", Arch: "amd64", AgentVersion: "1.0.0", Capabilities: []string{v1.AgentUpdateCapability}}); err != nil {
		t.Fatal(err)
	}
	expectStatus(t, f.request("GET", path, nil, false), 401)
	expectStatus(t, f.request("GET", path+"?unsafe=1", nil, true), 400)
	expectStatus(t, f.request("POST", path, map[string]bool{"extra": true}, true), 400)
	choices := decodeResponse[agentupdate.RolloutStatus](t, f.request("GET", path, nil, true), 200)
	if len(choices.Candidates) != 1 {
		t.Fatal(choices)
	}
	req := agentupdate.RolloutRequest{StartsAt: time.Now(), EndsAt: time.Now().Add(time.Hour), Concurrency: 1, Nodes: choices.Candidates}
	expectStatus(t, f.request("POST", path, req, true), 400)
	req.Nodes[0].Canary = true
	got := decodeResponse[agentupdate.RolloutStatus](t, f.request("POST", path, req, true), 202)
	if got.Plan == nil || got.Plan.State != "running" || len(got.Candidates) != 0 || got.Plan.Nodes[0].State != "pending" {
		t.Fatal(got)
	}
	expectStatus(t, f.request("POST", path, req, true), 409)
	expectStatus(t, f.request("PATCH", path, agentupdate.RolloutControl{ID: "stale", Action: "stop"}, true), 409)
	got = decodeResponse[agentupdate.RolloutStatus](t, f.request("PATCH", path, agentupdate.RolloutControl{ID: got.Plan.ID, Action: "stop"}, true), 200)
	if got.Plan == nil || got.Plan.State != "stopped" {
		t.Fatal(got)
	}
}
