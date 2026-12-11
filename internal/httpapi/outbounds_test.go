package httpapi

import (
	"encoding/json"
	"github.com/vioira/viorka/internal/proxy"
	"slices"

	"testing"
)

func TestOutboundHTTP(t *testing.T) {
	f := setup(t, "operator")
	edit := proxy.OutboundEdit{Config: proxy.OutboundConfig{Name: "Exit", Type: "socks", Server: "example.com", ServerPort: 1080, Username: "user", Password: "secret"}}
	for _, tc := range []struct {
		method, path  string
		body          any
		authenticated bool
		status        int
	}{{"GET", "/api/v1/outbounds", nil, false, 401}, {"POST", "/api/v1/outbounds", edit, true, 201}, {"POST", "/api/v1/outbounds", edit, true, 409}, {"GET", "/api/v1/outbounds?pageSize=101", nil, true, 400}, {"GET", "/api/v1/outbounds?unknown=x", nil, true, 400}, {"POST", "/api/v1/outbounds/parse", OutboundLinkRequest{Link: "vless://invalid"}, true, 400}, {"POST", "/api/v1/outbounds", map[string]any{"config": edit.Config, "override": true}, true, 400}, {"PUT", "/api/v1/engines/missing/draft", map[string]any{"version": 0, "services": []any{}, "outbounds": []any{edit.Config}}, true, 400}} {
		r := f.request(tc.method, tc.path, tc.body, tc.authenticated)
		if r.StatusCode != tc.status {
			t.Errorf("%s: %d %s", tc.path, r.StatusCode, read(r))
		}
		r.Body.Close()
	}
	r := f.request("GET", "/api/v1/outbounds", nil, true)
	defer r.Body.Close()
	var page OutboundsResponse
	if err := json.NewDecoder(r.Body).Decode(&page); err != nil || len(page.Items) != 1 || page.Items[0].Config.Password != "" || !page.Items[0].HasPassword {
		t.Fatal("invalid redacted response", err)
	}
	o := page.Items[0]
	edit.Config = o.Config
	edit.Version = o.Version
	edit.Config.Server = "new.example.com"
	r = f.request("PUT", "/api/v1/outbounds/"+o.ID, edit, true)
	if r.StatusCode != 409 {
		t.Fatal("missing confirmation accepted", r.StatusCode)
	}
	r.Body.Close()
	r = f.request("POST", "/api/v1/outbounds/"+o.ID+"/preview", edit, true)
	var p proxy.OutboundPreview
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil || r.StatusCode != 200 {
		t.Fatal(err, r.StatusCode)
	}
	r.Body.Close()
	edit.Confirmation = p.Confirmation
	r = f.request("PUT", "/api/v1/outbounds/"+o.ID, edit, true)
	if r.StatusCode != 200 {
		t.Fatal(read(r))
	}
	r.Body.Close()
}
func TestOutboundViewerCannotWrite(t *testing.T) {
	f := setup(t, "viewer")
	for _, path := range []string{"/api/v1/outbounds", "/api/v1/outbounds/parse"} {
		r := f.request("POST", path, map[string]any{}, true)
		if r.StatusCode != 403 {
			t.Fatal(r.StatusCode)
		}
		r.Body.Close()
	}
}

func TestPlainVLESSOutboundHTTP(t *testing.T) {
	f := setup(t, "operator")
	r := f.request("POST", "/api/v1/outbounds/parse", OutboundLinkRequest{Link: "vless://12345678-1234-4234-8234-123456789012@example.com:443?security=none&type=tcp"}, true)
	var c proxy.OutboundConfig
	if err := json.NewDecoder(r.Body).Decode(&c); err != nil || r.StatusCode != 200 {
		t.Fatal(err, r.StatusCode)
	}
	r.Body.Close()
	r = f.request("POST", "/api/v1/outbounds", proxy.OutboundEdit{Config: c}, true)
	if r.StatusCode != 201 {
		t.Fatal(read(r))
	}
	r.Body.Close()
	r = f.request("GET", "/api/v1/outbounds", nil, true)
	defer r.Body.Close()
	var page OutboundsResponse
	if err := json.NewDecoder(r.Body).Decode(&page); err != nil || len(page.Items) != 1 {
		t.Fatal(err)
	}
	saved := page.Items[0]
	if saved.Config.Tls || saved.Config.Type != "vless" || !saved.HasUUID || saved.Config.Uuid != "" {
		t.Fatal("plain outbound not preserved or UUID leaked")
	}
	c.Name = "Invalid"
	c.Flow = "xtls-rprx-vision"
	r = f.request("POST", "/api/v1/outbounds", proxy.OutboundEdit{Config: c}, true)
	if r.StatusCode != 400 {
		t.Fatal("accepted invalid flow", r.StatusCode)
	}
	r.Body.Close()
}

func TestImport3XUIRealityOutboundHTTP(t *testing.T) {
	f := setup(t, "operator")
	const uuid = "12345678-1234-4234-8234-123456789012"
	const key = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	link := "vless://" + uuid + "@192.0.2.1:8443?encryption=none&flow=xtls-rprx-vision&fp=chrome&pbk=" + key + "&security=reality&sid=0123456789abcdef&sni=example.org&spx=%2Fdemo&support-x25519mlkem768=true&type=tcp#%E6%97%A5%E6%9C%AC%F0%9F%87%AF%F0%9F%87%B5"
	r := f.request("POST", "/api/v1/outbounds/parse", OutboundLinkRequest{Link: link}, true)
	got := decodeResponse[proxy.OutboundConfig](t, r, 200)
	want := proxy.OutboundConfig{Name: "日本🇯🇵", Type: "vless", Server: "192.0.2.1", ServerPort: 8443, Uuid: uuid, Tls: true, Flow: "xtls-rprx-vision", Fingerprint: "chrome", PublicKey: key, ShortID: "0123456789abcdef", ServerName: "example.org"}
	if got != want || r.Header.Get("Cache-Control") != "no-store" {
		t.Fatal("unexpected parsed REALITY configuration or cache policy")
	}
	saved := decodeResponse[proxy.Outbound](t, f.request("POST", "/api/v1/outbounds", proxy.OutboundEdit{Config: got}, true), 201)
	if !saved.HasUUID || saved.Config.Uuid != "" || saved.Config.ShortID != want.ShortID {
		t.Fatal("unexpected stored REALITY outbound")
	}
}

func TestRoutingGeoCatalog(t *testing.T) {
	f := setup(t, "viewer")
	const path = "/api/v1/routing/geo-catalog"
	r := f.request("GET", path, nil, false)
	defer r.Body.Close()
	if r.StatusCode != 401 {
		t.Fatalf("unauthenticated catalog request: %d", r.StatusCode)
	}
	got := decodeResponse[proxy.RoutingGeoCatalog](t, f.request("GET", path, nil, true), 200)
	if len(got.Geosite.Revision) != 40 || !slices.IsSorted(got.Geosite.Codes) || !slices.Contains(got.Geosite.Codes, "apple@cn") ||
		len(got.Geoip.Revision) != 40 || !slices.IsSorted(got.Geoip.Codes) || !slices.Contains(got.Geoip.Codes, "cn") || !slices.Equal(got.Geoip.BuiltIn, []string{"private"}) {
		t.Fatal("unexpected sing-box catalog")
	}
}
