package httpapi

import (
	"encoding/json"
	"testing"

	"github.com/vioira/viorka/internal/settings"
)

func TestHistoryCleanupAPI(t *testing.T) {
	f := setup(t, "admin")
	const path = "/api/v1/settings/cleanup/"
	tasks := decodeResponse[settings.CleanupStatus](t, f.request("GET", path+"tasks", nil, true), 200)
	audit := decodeResponse[settings.CleanupStatus](t, f.request("GET", path+"audit-logs", nil, true), 200)
	expectStatus(t, f.request("GET", path+"tasks", nil, false), 401)
	expectStatus(t, f.request("GET", path+"unknown", nil, true), 404)
	p := tasks.Policy
	p.KeepCount = 512
	p.RetentionDays = 30
	p.Kinds = []string{"node.inspect"}
	p.States = []string{"succeeded"}
	preview := decodeResponse[settings.CleanupPreview](t, f.request("POST", path+"tasks/preview", p, true), 200)
	if preview.Expired != 0 || preview.Eligible != 0 || preview.Cutoff.IsZero() {
		t.Fatal(preview)
	}
	if got := decodeResponse[settings.CleanupStatus](t, f.request("GET", path+"tasks", nil, true), 200); got.Policy.RetentionDays != 90 || got.Policy.KeepCount != 0 {
		t.Fatal("preview saved draft", got)
	}
	saved := decodeResponse[settings.CleanupStatus](t, f.request("PUT", path+"tasks", p, true), 200)
	if saved.Policy.Revision != p.Revision+1 || saved.Policy.KeepCount != 512 || saved.LastRun != nil {
		t.Fatal(saved)
	}
	expectStatus(t, f.request("PUT", path+"tasks", p, true), 409)
	other := decodeResponse[settings.CleanupStatus](t, f.request("GET", path+"audit-logs", nil, true), 200)
	if other.Policy.Revision != audit.Policy.Revision || !other.Policy.Enabled || other.Policy.KeepCount != 0 {
		t.Fatal(other)
	}
	for _, mutate := range []func(*settings.CleanupPolicy){
		func(p *settings.CleanupPolicy) { p.Kinds = []string{"engine.apply"} },
		func(p *settings.CleanupPolicy) { p.States = []string{"running"} },
		func(p *settings.CleanupPolicy) { p.Kinds = nil },
		func(p *settings.CleanupPolicy) { p.Kinds = []string{"agent.update", "agent.update"} },
		func(p *settings.CleanupPolicy) { p.KeepCount = -1 },
		func(p *settings.CleanupPolicy) { p.RetentionDays = 0 },
		func(p *settings.CleanupPolicy) { p.HourUTC = 24 },
		func(p *settings.CleanupPolicy) { p.Frequency = "now" },
	} {
		bad := saved.Policy
		mutate(&bad)
		expectStatus(t, f.request("PUT", path+"tasks", bad, true), 400)
		expectStatus(t, f.request("POST", path+"tasks/preview", bad, true), 400)
	}
	expectStatus(t, f.request("POST", path+"audit-logs/preview", p, true), 400)
	expectStatus(t, f.request("PUT", path+"tasks", map[string]any{"force": true}, true), 400)
	conn := browserTestSocket(t, f)
	raw, err := json.Marshal(audit.Policy)
	if err != nil {
		t.Fatal(err)
	}
	browserSend(t, conn, browserMessage{Type: "request", ID: "preview", Method: "previewCleanupPolicy", Params: browserParams{ID: "audit-logs", Body: raw}})
	frame := browserReceive(t, conn, "", "preview")
	if frame.Status != 200 {
		t.Fatal(frame)
	}
	for _, role := range []string{"operator", "viewer"} {
		f := setup(t, role)
		for _, scope := range []string{"tasks", "audit-logs"} {
			expectStatus(t, f.request("GET", path+scope, nil, true), 403)
			expectStatus(t, f.request("PUT", path+scope, p, true), 403)
			expectStatus(t, f.request("POST", path+scope+"/preview", p, true), 403)
		}
	}
}
