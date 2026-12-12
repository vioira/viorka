package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strings"
	"testing"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/subscription"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestSubscriptionHTTPDownloadAndRevocation(t *testing.T) {
	f := setup(t, "admin")
	ctx := context.Background()
	node, _ := f.enroll()
	if err := f.store.Online(ctx, node, v1.Hello{OS: "linux", Arch: "amd64", Capabilities: []string{v1.EngineCapability}}); err != nil {
		t.Fatal(err)
	}
	expectStatus(t, f.request("POST", "/api/v1/nodes/"+node+"/engines", InstallEngineRequest{Name: "sing-box", IdempotencyKey: "subscription-install", Confirm: true}, true), 202)
	install, err := f.store.ClaimEngineCapabilities(ctx, node, []string{v1.EngineCapability}, false)
	if err != nil || install == nil {
		t.Fatal("claim install", err)
	}
	reply := func(dispatch *v1.TaskDispatch, status string) {
		t.Helper()
		err := f.store.Reply(ctx, node, "task.result", v1.TaskReply{TaskID: dispatch.TaskID, ResourceID: dispatch.ResourceID, Attempt: *dispatch.Attempt, State: "succeeded", Engine: &v1.EngineResult{Name: dispatch.Engine.Name, Version: dispatch.Engine.Version, Revision: dispatch.Engine.Revision, Status: status}})
		if err != nil {
			t.Fatal(err)
		}
	}
	reply(install, "installed")
	draft, err := f.store.SaveEngineDraft(ctx, "user", install.ResourceID, proxy.Draft{Services: []proxy.Service{{ID: "selected", Name: "测试服务", Enabled: true, ListenHost: "0.0.0.0", ListenPort: 8443, TargetHost: "example.com", TargetPort: 443, ServerName: "example.com", PublicHost: "example.net", PublicPort: 443}}})
	if err != nil {
		t.Fatal(err)
	}
	review, err := f.store.RelayImpacts(ctx, "user", install.ResourceID, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.store.EngineAction(ctx, "user", install.ResourceID, proxy.Action{Operation: "engine.apply", ImpactSnapshot: review.Snapshot, DraftVersion: draft.Version, IdempotencyKey: "subscription-apply", Confirm: true}); err != nil {
		t.Fatal(err)
	}
	apply, err := f.store.ClaimEngineCapabilities(ctx, node, []string{v1.EngineCapability}, false)
	if err != nil || apply == nil {
		t.Fatal("claim apply", err)
	}
	reply(apply, "running")
	onboard := subscription.MemberOnboardRequest{
		Username:          "subuser",
		RelayQuota:        auth.QuotaConfig{ResetDay: 1},
		SubscriptionQuota: auth.QuotaConfig{ResetDay: 1},
		Subscription: &subscription.MemberOnboardSubscription{
			Activate: true,
			Name:     "客户端",
			Port:     7890,
			RuleIDs:  []string{"mihomo", "sing-box", "loon", "shadowrocket", "quantumult-x", "surge", "stash"},
			Services: []subscription.ServiceRef{{NodeID: node, EngineID: install.ResourceID, ServiceID: "selected"}},
		},
	}
	expectStatus(t, f.request("POST", "/api/v1/members", onboard, false), 401)
	res := f.request("POST", "/api/v1/members", onboard, true)
	if res.StatusCode != 201 || res.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("create %d: %s", res.StatusCode, read(res))
	}
	var onboarded subscription.MemberOnboardResponse
	if err := json.NewDecoder(res.Body).Decode(&onboarded); err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	t.Run("dedicated service assignment conflict", func(t *testing.T) {
		second := onboard
		second.Username = "second-member"
		checkConflict := func() {
			t.Helper()
			problem := decodeResponse[ErrorResponse](t, f.request("POST", "/api/v1/members", second, true), 409)
			if problem.Code != "member_conflict" || !strings.Contains(problem.Message, "使用个人凭据共享入口") {
				t.Fatalf("expected actionable proxy service ownership conflict: %+v", problem)
			}
		}
		checkConflict()
		for _, op := range []struct{ name, status string }{{"engine.stop", "stopped"}, {"engine.start", "running"}} {
			task, err := f.store.EngineAction(ctx, "user", install.ResourceID, proxy.Action{Operation: op.name, IdempotencyKey: op.name, Confirm: true})
			if err != nil {
				t.Fatal(err)
			}
			d, err := f.store.ClaimEngineCapabilities(ctx, node, []string{v1.EngineCapability}, false)
			if err != nil || d == nil || d.TaskID != task.ID {
				t.Fatalf("claim %s: %v", op.name, err)
			}
			reply(d, op.status)
			if op.status == "stopped" {
				checkConflict()
			}
		}
	})
	issued := onboarded
	manage := "/api/v1/members/" + issued.Member.ID + "/subscription"
	manageLink := manage + "/link"
	expectStatus(t, f.request("GET", manageLink, nil, false), 401)
	readLink := func(want subscription.MemberOnboardResponse) {
		t.Helper()
		res := f.request("GET", manageLink, nil, true)
		if res.Header.Get("Cache-Control") != "no-store" {
			t.Fatal("link response allows caching")
		}
		got := decodeResponse[subscription.MemberOnboardResponse](t, res, 200)
		if got.URL != want.URL || got.FormatURLs["sing-box"] != want.FormatURLs["sing-box"] || got.Member.Subscription.Version != want.Member.Subscription.Version {
			t.Fatal("reading changed the issued link or revision")
		}
	}
	readLink(issued)
	link, err := url.Parse(issued.URL)
	if err != nil || link.RawQuery != "" || !strings.HasPrefix(link.Path, "/api/v1/subscription-links/") || issued.FormatURLs["sing-box"] == "" {
		t.Fatalf("issued links: %+v %v", issued, err)
	}
	grantSuffix := "/grants/" + install.ResourceID + "/selected/connection"
	adminGrantPath := "/api/v1/members/" + issued.Member.ID + grantSuffix
	expectStatus(t, f.request("POST", adminGrantPath, nil, false), 401)
	exported := f.request("POST", adminGrantPath, nil, true)
	if exported.Header.Get("Cache-Control") != "private, no-store" {
		t.Fatal("admin service link allows caching")
	}
	adminLink := decodeResponse[GrantLinkResponse](t, exported, 200)
	req, err := http.NewRequestWithContext(ctx, "GET", f.server.URL+link.Path+grantSuffix, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("User-Agent", "portal/1.0 "+issued.URL)
	self, err := f.server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if self.Header.Get("Cache-Control") != "private, no-store" {
		t.Fatal("portal service link allows caching")
	}
	portalLink := decodeResponse[GrantLinkResponse](t, self, 200)
	nodeLink, err := subscription.ParseClientLink(portalLink.URL)
	if err != nil || portalLink != adminLink || nodeLink.Protocol != "vless" || nodeLink.Host != "example.net" || nodeLink.Port != 443 {
		t.Fatal("wrong dedicated connection returned", err)
	}
	expectStatus(t, f.request("GET", link.Path+"/grants/"+install.ResourceID+"/unassigned/connection", nil, true), 404)
	expectStatus(t, f.request("GET", link.Path+grantSuffix+"?member_id=other", nil, true), 400)
	recent := decodeResponse[SubscriptionAccessResponse](t, f.request("GET", manage+"/access", nil, true), 200)
	if len(recent.Items) < 2 || recent.Items[1].Format != "link" || recent.Items[1].Result != "ok" || recent.Items[1].UserAgent != "portal/1.0 [url]" || recent.Items[0].Result != "no_services" {
		t.Fatal("portal link access metadata missing or unredacted")
	}
	client := *f.server.Client()
	client.CheckRedirect = func(r *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }
	for _, tc := range []struct {
		name, query, accept, mode, dest string
		want                            int
	}{
		{name: "browser", accept: "text/html,application/xhtml+xml,*/*;q=0.8", mode: "navigate", dest: "document", want: 302},
		{name: "legacy browser", accept: "text/html", want: 302},
		{name: "browser background fetch", accept: "text/html", mode: "cors", dest: "empty", want: 200},
		{name: "browser explicit format", query: "?format=sing-box", accept: "text/html", mode: "navigate", dest: "document", want: 200},
		{name: "client rejects html", accept: "text/html;q=0,application/yaml", want: 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodGet, f.server.URL+link.Path+tc.query, nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("User-Agent", "Clash-Verge/2")
			req.Header.Set("Accept", tc.accept)
			if tc.mode != "" {
				req.Header.Set("Sec-Fetch-Mode", tc.mode)
				req.Header.Set("Sec-Fetch-Dest", tc.dest)
			}
			res, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			expectStatus(t, res, tc.want)
			if tc.want == 302 && (res.Header.Get("Location") != "/member#token="+path.Base(link.Path) ||
				res.Header.Get("Cache-Control") != "private, no-store" || res.Header.Get("Referrer-Policy") != "no-referrer" || len(res.Cookies()) != 0) {
				t.Fatal("browser navigation did not receive a private, sessionless portal redirect")
			}
		})
	}
	portalResponse := f.request("GET", link.Path+"/portal", nil, false)
	if portalResponse.Header.Get("Cache-Control") != "private, no-store" ||
		portalResponse.Header.Get("Referrer-Policy") != "no-referrer" || len(portalResponse.Cookies()) != 0 {
		t.Fatal("portal response must be private and sessionless")
	}
	portal := decodeResponse[auth.MemberPortal](t, portalResponse, 200)
	if portal.Username != onboard.Username || portal.Subscription == nil || portal.Subscription.URL != issued.URL ||
		len(portal.Subscription.Services) != 1 || portal.Subscription.Services[0].Name != "测试服务" {
		t.Fatal("portal must display the issued member's subscription and service")
	}
	get := func(path, ua string, validator ...string) *http.Response {
		t.Helper()
		r, err := http.NewRequest("GET", f.server.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("User-Agent", ua)
		if len(validator) > 0 {
			r.Header.Set("If-None-Match", validator[0])
		}
		res, err := f.server.Client().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	res = get(link.Path, "Clash-Verge/2")
	if res.StatusCode != 200 || !strings.HasPrefix(res.Header.Get("Content-Type"), "application/yaml") || res.Header.Get("Cache-Control") != "private, no-store" || res.Header.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(read(res), "测试服务") {
		t.Fatal("Mihomo download did not return selected service with protected headers")
	}
	etag := res.Header.Get("ETag")
	if etag == "" {
		t.Fatal("missing download validator")
	}
	conditional := get(link.Path, "Clash-Verge/2", `"other", W/`+etag)
	if conditional.StatusCode != http.StatusNotModified || read(conditional) != "" || conditional.Header.Get("ETag") != etag || conditional.Header.Get("Subscription-Userinfo") == "" {
		t.Fatal("unchanged authorized download did not return 304 and profile metadata")
	}
	kind, disp, err := mime.ParseMediaType(res.Header.Get("Content-Disposition"))
	if err != nil || kind != "attachment" || disp["filename"] != "客户端.yaml" ||
		res.Header.Get("Profile-Title") != "base64:"+base64.StdEncoding.EncodeToString([]byte("客户端")) ||
		res.Header.Get("Subscription-Userinfo") != "upload=0; download=0; total=0" || res.Header.Get("Profile-Update-Interval") != "24" || res.Header.Get("Profile-Web-Page-Url") != "" {
		t.Fatal("download metadata did not match subscription")
	}
	if err := f.store.InitSettings(ctx, f.server.URL); err != nil {
		t.Fatal(err)
	}
	settings, err := f.store.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	settings.SubscriptionPortalHeader = true
	if err = f.store.SaveSettings(ctx, "user", settings); err != nil {
		t.Fatal(err)
	}
	res = get(link.Path+"?format=sing-box", "unknown")
	if res.StatusCode != 200 || !strings.HasPrefix(res.Header.Get("Content-Type"), "application/json") {
		t.Fatalf("explicit format: %d %s", res.StatusCode, read(res))
	}
	if res.Header.Get("Profile-Web-Page-Url") != settings.PublicOrigin+"/member#token="+path.Base(link.Path) {
		t.Fatal("opt-in portal metadata missing")
	}
	res.Body.Close()
	profile := get(link.Path+"?format=surge&viorka-profile=1", "Surge")
	if body := read(profile); profile.StatusCode != 200 || !strings.Contains(body, "[Proxy]") || !strings.Contains(body, "FINAL,Viorka") {
		t.Fatal("invalid Surge installable profile")
	}
	for _, client := range []struct{ format, ua, mime, marker string }{
		{"loon", "Loon/3.3.1 (iOS)", "text/plain", " = VLESS,example.net,443,"},
		{"shadowrocket", "Shadowrocket/2", "text/plain", "vless://"},
		{"quantumult-x", "Quantumult%20X/1", "text/plain", "vless="},
		{"surge", "Surge iOS/6", "text/plain", "vless"},
		{"stash", "Stash/3", "application/yaml", "reality-opts"},
	} {
		t.Run(client.format, func(t *testing.T) {
			explicit, err := url.Parse(issued.FormatURLs[client.format])
			if err != nil || explicit.Path != link.Path || explicit.Query().Get("format") != client.format {
				t.Fatal("missing format-specific subscription URL")
			}
			for _, request := range []struct{ path, ua string }{{explicit.RequestURI(), "unknown"}, {link.Path, client.ua}} {
				res := get(request.path, request.ua)
				body := read(res)
				if res.StatusCode != http.StatusOK || !strings.HasPrefix(res.Header.Get("Content-Type"), client.mime) {
					t.Fatalf("download returned %d, content type %q", res.StatusCode, res.Header.Get("Content-Type"))
				}
				if client.format == "shadowrocket" {
					decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(body))
					if err != nil {
						t.Fatal("invalid Base64 subscription")
					}
					body = string(decoded)
				}
				if !strings.Contains(body, client.marker) {
					t.Fatal("missing proxy entry")
				}
			}
		})
	}
	expectStatus(t, get(link.Path+"?format=generic", "Shadowrocket"), 406)
	expectStatus(t, get(link.Path, "unknown"), 406)
	expectStatus(t, get(link.Path+"?format=mihomo&format=sing-box", "unknown"), 400)
	expectStatus(t, f.request("POST", manage+"/rotate", SubscriptionVersionRequest{Version: issued.Member.Subscription.Version + 1}, true), 409)
	rotated := decodeResponse[subscription.MemberOnboardResponse](t, f.request("POST", manage+"/rotate", SubscriptionVersionRequest{Version: issued.Member.Subscription.Version}, true), 200)
	expectStatus(t, get(link.Path, "Clash-Verge/2", etag), 404)
	expectStatus(t, get(link.Path+grantSuffix, "browser"), 404)
	readLink(rotated)
	newLink, err := url.Parse(rotated.URL)
	if err != nil {
		t.Fatal(err)
	}
	expectStatus(t, get(newLink.Path, "Clash-Verge/2"), 200)
	expectStatus(t, f.request("POST", manage+"/revoke", SubscriptionVersionRequest{Version: rotated.Member.Subscription.Version}, true), 200)
	expectStatus(t, get(newLink.Path, "Clash-Verge/2", "*"), 404)
	expectStatus(t, f.request("GET", newLink.Path+grantSuffix, nil, false), 404)
	expectStatus(t, f.request("POST", adminGrantPath, nil, true), 404)
	expectStatus(t, f.request("GET", newLink.Path+"/portal", nil, false), 404)
	expectStatus(t, f.request("GET", manageLink, nil, true), 404)
	access := decodeResponse[SubscriptionAccessResponse](t, f.request("GET", manage+"/access", nil, true), 200)
	if len(access.Items) == 0 {
		t.Fatal("expected subscription access records")
	}
	expectStatus(t, f.request("DELETE", manage+"/access", nil, true), 204)
	access = decodeResponse[SubscriptionAccessResponse](t, f.request("GET", manage+"/access", nil, true), 200)
	if len(access.Items) != 0 {
		t.Fatalf("access records not cleared: %+v", access.Items)
	}
	expectStatus(t, f.request("GET", "/api/v1/subscriptions/"+issued.Member.Subscription.ID+"/link", nil, true), 404)
	expectStatus(t, f.request("GET", "/api/v1/members?status=unknown", nil, true), 400)
	expectStatus(t, f.request("GET", "/api/v1/members?status=all&status=inactive", nil, true), 400)
	expectStatus(t, f.request("GET", "/api/v1/members/service-candidates?after=not-valid", nil, true), 400)
}

func TestSubscriptionHTTPViewerPermissions(t *testing.T) {
	f := setup(t, "viewer")
	expectStatus(t, f.request("GET", "/api/v1/members/sample/subscription/link", nil, true), 403)
	expectStatus(t, f.request("GET", "/api/v1/subscription-rules", nil, true), 200)
	expectStatus(t, f.request("GET", "/api/v1/members", nil, true), 403)
	expectStatus(t, f.request("POST", "/api/v1/members", subscription.MemberOnboardRequest{}, true), 403)
	expectStatus(t, f.request("POST", "/api/v1/subscription-rules", subscription.RuleEdit{}, true), 403)
	expectStatus(t, f.request("GET", "/api/v1/subscription-recovery", nil, true), 403)
}

func TestSubscriptionTemplateHTTP(t *testing.T) {
	f := setup(t, "admin")
	expectStatus(t, f.request("GET", "/api/v1/subscription-templates", nil, false), 401)
	templates := decodeResponse[SubscriptionTemplatesResponse](t, f.request("GET", "/api/v1/subscription-templates", nil, true), 200)
	if len(templates.Items) != len(subscription.Formats())+3 {
		t.Fatal("missing default templates")
	}
	var loon subscription.Template
	for _, v := range templates.Items {
		if v.Format == subscription.Loon {
			loon = v
		}
	}
	edit := subscription.TemplateEdit{Name: "Loon custom", Format: loon.Format, Body: loon.Body, Replacements: loon.Replacements}
	created := decodeResponse[subscription.Template](t, f.request("POST", "/api/v1/subscription-templates", edit, true), 201)
	preview := decodeResponse[SubscriptionTemplatePreviewResponse](t, f.request("POST", "/api/v1/subscription-templates/preview", SubscriptionTemplatePreviewRequest{Template: edit, Request: subscription.TemplateRequest{Params: map[string]string{"support-x25519mlkem768": "true"}}}, true), 200)
	if !strings.Contains(preview.Body, "chrome147") {
		t.Fatal("conditional replacement not applied")
	}
	edit.Script = "return 123;"
	expectStatus(t, f.request("POST", "/api/v1/subscription-templates/preview", SubscriptionTemplatePreviewRequest{Template: edit}, true), 400)
	expectStatus(t, f.request("DELETE", "/api/v1/subscription-templates/"+created.ID, SubscriptionVersionRequest{Version: created.Version}, true), 204)
	operator := setup(t, "operator")
	expectStatus(t, operator.request("POST", "/api/v1/subscription-templates", edit, true), 403)
	expectStatus(t, operator.request("POST", "/api/v1/subscription-templates/preview", SubscriptionTemplatePreviewRequest{Template: edit}, true), 403)
}
