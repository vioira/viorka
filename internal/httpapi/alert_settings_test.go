package httpapi

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/vioira/viorka/internal/alerts"
)

func TestAlertSettingsAdminAndValidation(t *testing.T) {
	const path = "/api/v1/settings/notifications"
	f := setup(t, "admin")
	enableSettings(t, f)
	expectStatus(t, f.request("GET", path, nil, false), 401)
	v := decodeResponse[alerts.View](t, f.request("GET", path, nil, true), 200)
	edit := alerts.Edit{Config: v.Config}
	edit.Config.Rules[0].ExcludeNodes = []string{"unknown"}
	expectStatus(t, f.request("PUT", path, edit, true), 400)
	id, _ := f.enroll()
	edit.Config.Rules[0].ExcludeNodes = []string{id}
	edit.Config.Rules[0].ExcludeCategories = []string{"unknown"}
	expectStatus(t, f.request("PUT", path, edit, true), 400)
	edit.Config.Rules[0].ExcludeCategories = nil
	edit.Config.Timezone = "invalid/zone"
	expectStatus(t, f.request("PUT", path, edit, true), 400)
	edit.Config.Timezone = "Asia/Shanghai"
	saved := decodeResponse[alerts.View](t, f.request("PUT", path, edit, true), 200)
	if saved.Config.Revision != 2 || !slices.Equal(saved.Config.Rules[0].ExcludeNodes, []string{id}) {
		t.Fatal(saved)
	}
	status := decodeResponse[alerts.StatusPage](t, f.request("GET", path+"/rules/node-offline/status", nil, true), 200)
	if status.Total != 0 || len(status.Items) != 0 {
		t.Fatal(status)
	}
	expectStatus(t, f.request("PUT", path, edit, true), 409)
	expectStatus(t, f.request("POST", path+"/channels/missing/test", nil, true), 404)
	for _, role := range []string{"viewer", "operator"} {
		g := setup(t, role)
		enableSettings(t, g)
		expectStatus(t, g.request("GET", path, nil, true), 403)
		expectStatus(t, g.request("PUT", path, edit, true), 403)
		expectStatus(t, g.request("POST", path+"/channels/x/test", nil, true), 403)
	}
}

func TestAlertQueueRedactionAndConfirmation(t *testing.T) {
	const path = "/api/v1/settings/notifications"
	f := setup(t, "admin")
	enableSettings(t, f)
	v := decodeResponse[alerts.View](t, f.request("GET", path, nil, true), 200)
	v.Config.Channels = []alerts.Channel{{ID: "phone", Kind: "bark", Target: "https://bark.test", Name: "手机"}}
	edit := alerts.Edit{Config: v.Config, Secrets: map[string]string{"phone": "secret-device-A"}}
	v = decodeResponse[alerts.View](t, f.request("PUT", path, edit, true), 200)
	expectStatus(t, f.request("POST", path+"/channels/phone/test", nil, true), 202)
	raw := decodeResponse[json.RawMessage](t, f.request("GET", path, nil, true), 200)
	if strings.Contains(string(raw), "secret-device") || strings.Contains(string(raw), "Viorka 测试通知") || strings.Contains(string(raw), "此消息用于验证") {
		t.Fatal("channel view exposed a credential or queued message")
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	if queue := v.Queues["phone"]; queue.Pending != 1 || queue.OldestAt == "" || queue.NextRetryAt != "" {
		t.Fatalf("queue = %+v", queue)
	}
	edit.Config = v.Config
	edit.Secrets["phone"] = "secret-device-B"
	edit.ExpectedCancellations = map[string]int{"phone": 0}
	raw = decodeResponse[json.RawMessage](t, f.request("PUT", path, edit, true), 409)
	if !strings.Contains(string(raw), "alert_queue_changed") || strings.Contains(string(raw), "secret-device") {
		t.Fatal("confirmation code missing or credential exposed")
	}
	edit.ExpectedCancellations["phone"] = 1
	saved := decodeResponse[alerts.View](t, f.request("PUT", path, edit, true), 200)
	if saved.Queues["phone"] != (alerts.DeliveryQueue{}) {
		t.Fatal("expected an empty queue after confirmation")
	}
}

func TestOfflineTemplatePreview(t *testing.T) {
	f := setup(t, "admin")
	enableSettings(t, f)
	const path = "/api/v1/settings/notifications"
	view := decodeResponse[alerts.View](t, f.request("GET", path, nil, true), 200)
	for _, template := range view.Config.Templates {
		if template.ID != view.Config.Rules[0].Template {
			continue
		}
		p := AlertPreviewRequest{Template: template, Timezone: "Asia/Shanghai"}
		got := decodeResponse[AlertPreview](t, f.request("POST", path+"/preview", p, true), 200)
		if got.Trigger.Title != "⚠️ 示例节点 已离线" || !strings.HasPrefix(got.Trigger.Body, "离线已达 5 分钟。\n触发时间　") ||
			got.Repeat.Title != "⏳ 示例节点 仍处于离线状态" || !strings.HasPrefix(got.Repeat.Body, "已离线 15 分钟。\n提醒时间　") ||
			got.Recovery.Title != "✅ 示例节点 已重新上线" || !strings.HasPrefix(got.Recovery.Body, "本次离线持续 18 分钟。\n恢复时间　") || !strings.Contains(got.Recovery.Body, "+08:00") {
			t.Fatal(got)
		}
		return
	}
	t.Fatal("missing built-in offline template")
}

func TestAlertSamplingPermissionsAndTransport(t *testing.T) {
	const path = "/api/v1/settings/notifications/sampling"
	f := setup(t, "admin")
	enableSettings(t, f)
	id, _ := f.enroll()
	draft := alerts.SamplingCheck{Rule: &alerts.SamplingRule{Metric: "disk", WindowMinutes: 1}}
	expectStatus(t, f.request("POST", path, draft, false), 401)
	want := decodeResponse[alerts.SamplingPage](t, f.request("POST", path, draft, true), 200)
	if want.Total != 1 || len(want.Items) != 1 || want.Items[0].NodeID != id || want.Items[0].IntervalSeconds != 60 {
		t.Fatal(want)
	}
	body, err := json.Marshal(draft)
	if err != nil {
		t.Fatal(err)
	}
	c := browserTestSocket(t, f)
	msg := browserMessage{ID: "check", Type: "request", Method: "checkAlertSampling", Params: browserParams{Body: body}}
	browserSend(t, c, msg)
	frame := browserReceive(t, c, "", "check")
	var got alerts.SamplingPage
	decodeBrowserData(t, frame, &got)
	if frame.Status != 200 || got.Total != 1 || !slices.Equal(got.Items, want.Items) {
		t.Fatal(frame)
	}
	draft.Rule.ExcludeNodes = []string{id}
	msg.ID = "excluded"
	msg.Params.Body, err = json.Marshal(draft)
	if err != nil {
		t.Fatal(err)
	}
	browserSend(t, c, msg)
	frame = browserReceive(t, c, "", msg.ID)
	decodeBrowserData(t, frame, &got)
	if frame.Status != 200 || got.Total != 0 || len(got.Items) != 0 {
		t.Fatal(frame)
	}
	for _, invalid := range []any{
		map[string]any{}, map[string]any{"rule": draft.Rule, "node": map[string]any{}},
		map[string]any{"node": map[string]any{"id": id, "collection_seconds": 61, "http_report_seconds": 30, "wss_report_seconds": 1}},
		map[string]any{"rule": map[string]any{"metric": "disk", "window_minutes": 1, "unexpected": 1}},
		alerts.SamplingCheck{Rule: &alerts.SamplingRule{Metric: "disk", WindowMinutes: 61}},
		alerts.SamplingCheck{Rule: &alerts.SamplingRule{Metric: "monthly", WindowMinutes: 1}},
		alerts.SamplingCheck{Rule: &alerts.SamplingRule{Metric: "cpu", WindowMinutes: 1, Nodes: []string{id}, Categories: []string{"group"}}},
	} {
		expectStatus(t, f.request("POST", path, invalid, true), 400)
	}
	expectStatus(t, f.request("POST", path+"?pageSize=51", draft, true), 400)
	for _, role := range []string{"viewer", "operator"} {
		g := setup(t, role)
		enableSettings(t, g)
		expectStatus(t, g.request("POST", path, draft, true), 403)
		conn := browserTestSocket(t, g)
		browserSend(t, conn, msg)
		if res := browserReceive(t, conn, "", msg.ID); res.Status != 403 {
			t.Fatal(res)
		}
	}
}
