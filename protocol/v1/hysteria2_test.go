package v1

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestHysteria2Options(t *testing.T) {
	version := uint64(1)
	s := EngineService{ID: "svc", Name: "svc", Protocol: "hysteria2", ListenHost: "::", ListenPort: 443, ServerName: "edge.example", Password: "login", CertificateID: "cert_edge", CertificateSource: "panel", CertificateVersion: &version, CertificateSHA256: strings.Repeat("a", 64), ShortIds: []string{}}
	c := EngineCommand{Name: "sing-box", Revision: 1, RunIntent: "running", Version: EngineMinimumVersion("sing-box"), Services: []*EngineService{&s}}
	b, err := json.Marshal(c)
	if err != nil || c.Validate("engine.apply") != nil || c.UsesHysteria2Options() || strings.Contains(string(b), "masquerade") || strings.Contains(string(b), "obfs") {
		t.Fatal("legacy command changed")
	}
	s.Masquerade, s.MasqueradeTitle, s.MasqueradeBody = "static", strings.Repeat("中", 80), "welcome\n<hello>"
	if err := c.Validate("engine.apply"); err != nil || !c.UsesHysteria2Options() {
		t.Fatal("static", err)
	}
	s.Obfs, s.ObfsPassword = "salamander", strings.Repeat("b", 64)
	if err := c.Validate("engine.apply"); err != nil {
		t.Fatal("combined", err)
	}
	for _, change := range []func(*EngineService){
		func(s *EngineService) { s.Masquerade = "" },
		func(s *EngineService) { s.Masquerade = "file" },
		func(s *EngineService) { s.MasqueradeUrl = "https://www.example.com" },
		func(s *EngineService) { s.MasqueradeTitle += "!" },
		func(s *EngineService) { s.MasqueradeBody = strings.Repeat("a", 401) },
		func(s *EngineService) { s.MasqueradeTitle = "bad\nheader" },
		func(s *EngineService) { s.MasqueradeBody = "body\x00" },
		func(s *EngineService) { s.Protocol = "tuic"; s.Uuid = "12345678-1234-4234-8234-123456789012" },
		func(s *EngineService) { s.Obfs = "none" },
		func(s *EngineService) { s.Obfs = "" },
		func(s *EngineService) { s.ObfsPassword = "" },
		func(s *EngineService) { s.Password = s.ObfsPassword },
		func(s *EngineService) { s.ObfsPassword = strings.Repeat("Z", 64) },
	} {
		bad := s
		change(&bad)
		c.Services[0] = &bad
		if c.Validate("engine.apply") == nil {
			t.Fatal("inconsistent options accepted")
		}
	}
	c.Services[0] = &s
	s.Masquerade, s.MasqueradeBody, s.MasqueradeTitle = "proxy", "", ""
	for _, origin := range []string{"https://www.example.com", "https://www.example.com:443/"} {
		s.MasqueradeUrl = origin
		if err := c.Validate("engine.apply"); err != nil || MasqueradeHost(origin) != "www.example.com" {
			t.Fatal("valid proxy rejected", err)
		}
	}
	for _, raw := range []string{"", "http://www.example.com", "https://example.com:8443", "https://example.com/path", "https://example.com/%2F", "https://example.com?q=1", "https://example.com#x", "https://user:secret@example.com", "https://127.0.0.1", "https://[::1]", "https://0x7f.0x1", "https://localhost", "https://service.internal", "https://metadata.google.internal", "https://a.local", "https://example.com:", "https://example.com\\@host.org"} {
		s.MasqueradeUrl = raw
		if c.Validate("engine.apply") == nil || MasqueradeHost(raw) != "" {
			t.Fatalf("unsafe origin accepted: %q", raw)
		}
	}
}
