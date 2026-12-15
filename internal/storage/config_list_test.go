package storage

import (
	"testing"

	"github.com/vioira/viorka/internal/proxy"
)

func TestConfigListFilters(t *testing.T) {
	s := engineFixture(t)
	ctx := t.Context()
	for _, config := range []proxy.PresetConfig{
		{Name: "Edge A", Protocol: "socks5", Port: 1080, Transport: "tcp"},
		{Name: "Edge B", Protocol: "shadowsocks", Method: "aes-128-gcm", Port: 8388, Transport: "tcp"},
		{Name: "Edge C", Protocol: "vless", Port: 443, Transport: "ws", Security: "tls", Certificate: "letsencrypt", Fingerprint: "chrome", Path: "/hidden"},
		{Name: "Other", Protocol: "vless", Port: 443, Transport: "tcp", Security: "reality", Site: "external", Target: "gateway.example.com:8443", ServerName: "gateway.example.com", Fingerprint: "chrome"},
	} {
		if _, err := s.CreateProtocolPreset(ctx, "admin", config); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		search, compat string
		offset, total  int
	}{
		{" edge ", "referenceable", 0, 2}, {"EDGE", "referenceable", 1, 2}, {"edge", "referenceable", 2, 2},
		{"edge", "archived", 0, 1}, {"websocket", "archived", 0, 1}, {"websocket", "referenceable", 0, 0},
		{"加密方式 AES-128-GCM", "", 0, 1}, {"SOCKS5 1080 明文代理", "", 0, 1},
		{"握手目标 GATEWAY.EXAMPLE.COM:8443", "", 0, 1}, {"vision) Reality Chrome", "", 0, 1},
		{"hidden", "", 0, 0}, {"%", "", 0, 0},
	} {
		items, total, err := s.ProtocolPresets(ctx, "viewer", proxy.PresetListQuery{
			Search: tc.search, Compat: tc.compat, Limit: 1, Offset: tc.offset,
		})
		if err != nil || total != tc.total || len(items) != min(1, tc.total-tc.offset) {
			t.Fatalf("presets %+v: got %d items, total %d, err %v", tc, len(items), total, err)
		}
	}
	o := createTestOutbound(t, s)
	saveEngine(t, s, "sing", outboundDraft(o))
	for _, config := range []proxy.OutboundConfig{
		{Name: "Other", Type: "socks", Server: "second.example.com", ServerPort: 1080},
		{Name: "Exit TLS", Type: "http", Server: "third.example.com", ServerPort: 443, Tls: true},
	} {
		if _, err := s.SaveOutbound(ctx, "admin", "", proxy.OutboundEdit{Config: config}); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		search, protocol string
		offset, total    int
	}{
		{"example.com", "socks", 0, 2}, {"example.com", "socks", 1, 2}, {"example.com", "socks", 2, 2},
		{" proxy.example.COM:1080 SOCKS5 ", "", 0, 1}, {"ExIt", "http", 0, 1},
		{"CONNECT (tls)", "", 0, 1}, {"1080", "http", 0, 0},
		{"outbound-secret", "", 0, 0}, {"user", "", 0, 0}, {"_", "", 0, 0},
	} {
		items, total, err := s.Outbounds(ctx, "viewer", proxy.OutboundListQuery{
			Search: tc.search, Protocol: tc.protocol, Limit: 1, Offset: tc.offset,
		})
		if err != nil || total != tc.total || len(items) != min(1, tc.total-tc.offset) {
			t.Fatalf("outbounds %+v: got %d items, total %d, err %v", tc, len(items), total, err)
		}
		for _, item := range items {
			if item.Config.Password != "" || (item.References == 1) != (item.ID == o.ID) {
				t.Fatalf("outbounds %+v: password leaked or incorrect references", tc)
			}
		}
	}
}
