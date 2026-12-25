package proxy

import "testing"

func TestPresetCombinations(t *testing.T) {
	base := PresetConfig{Name: "VLESS 443", Protocol: "vless", Port: 443, Transport: "tcp", Security: "reality", Site: "external", Target: "example.com:443", ServerName: "example.com", Fingerprint: "chrome", ShortIDs: []string{"0123456789abcdef", "fedcba9876543210"}}
	if ValidatePreset(base) != nil || !PresetReferenceable(base) {
		t.Fatal("supported preset rejected")
	}
	for _, tc := range []struct {
		name                 string
		change               func(*PresetConfig)
		valid, referenceable bool
	}{
		{"xhttp", func(p *PresetConfig) { p.Transport = "xhttp"; p.Path = "/proxy" }, true, false},
		{"websocket reality", func(p *PresetConfig) { p.Transport = "ws"; p.Path = "/" }, false, false},
		{"local", func(p *PresetConfig) { p.Site = "local"; p.Target = "" }, true, false},
		{"ipv6 target", func(p *PresetConfig) { p.Target = "[2001:db8::1]:443" }, true, true},
		{"port", func(p *PresetConfig) { p.Port = 65536 }, false, false},
		{"target port", func(p *PresetConfig) { p.Target = "example.com:0" }, false, false},
		{"short IPv4 target", func(p *PresetConfig) { p.Target = "188.239.1:443" }, false, false},
		{"out of range IPv4 target", func(p *PresetConfig) { p.Target = "192.0.2.256:443" }, false, false},
		{"legacy IPv4 SNI", func(p *PresetConfig) { p.ServerName = "0x7f.1" }, false, false},
		{"signed target port", func(p *PresetConfig) { p.Target = "example.org:+443" }, false, false},
		{"bracketed DNS target", func(p *PresetConfig) { p.Target = "[example.org]:443" }, false, false},
		{"IPv4 with explicit SNI", func(p *PresetConfig) { p.Target = "192.0.2.1:443" }, true, true},
		{"numeric CDN hostname", func(p *PresetConfig) {
			p.Security, p.Transport, p.Path, p.Certificate = "tls", "ws", "/ws", "self_signed"
			p.Site, p.Target, p.ShortIDs, p.CDNHost = "", "", nil, "188.239.1"
		}, false, false},
		{"missing sni", func(p *PresetConfig) { p.ServerName = "" }, false, false},
		{"short id", func(p *PresetConfig) { p.ShortIDs = []string{"aabb"} }, true, true},
		{"no saved short ids", func(p *PresetConfig) { p.ShortIDs = nil }, true, false},
		{"one short id", func(p *PresetConfig) { p.ShortIDs = []string{"0123456789abcdef"} }, true, true},
		{"odd short id", func(p *PresetConfig) { p.ShortIDs = []string{"abc"} }, false, false},
		{"duplicate short id", func(p *PresetConfig) { p.ShortIDs = []string{"aa", "AA"} }, false, false},
		{"fingerprint", func(p *PresetConfig) { p.Fingerprint = "unknown" }, false, false},
		{"tls ws", func(p *PresetConfig) {
			p.Transport = "ws"
			p.Path = "/ws"
			p.Security = "tls"
			p.Site = ""
			p.Target = ""
			p.Certificate = "letsencrypt"
			p.ShortIDs = nil
		}, true, false},
		{"self signed without cdn", func(p *PresetConfig) {
			p.Transport = "ws"
			p.Path = "/ws"
			p.Security = "tls"
			p.Site = ""
			p.Target = ""
			p.Certificate = "self_signed"
		}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := base
			tc.change(&p)
			if (ValidatePreset(p) == nil) != tc.valid || PresetReferenceable(p) != tc.referenceable {
				t.Fatalf("unexpected validation for %+v", p)
			}
		})
	}
}

func TestQUICPresetOptionalCertificate(t *testing.T) {
	for _, protocol := range []string{"hysteria2", "tuic"} {
		t.Run(protocol, func(t *testing.T) {
			p := PresetConfig{Name: protocol, Protocol: protocol, Port: 443, Transport: "quic", Security: "tls"}
			if !PresetReferenceable(p) || PresetReferenceIssue("sing-box", p) != "" ||
				(PresetReferenceIssue("xray", p) == "") != (protocol == "hysteria2") {
				t.Fatal("wrong compatibility without a default certificate")
			}
			s := Service{ID: "quic", Name: "QUIC", PresetID: "p", ListenHost: "::", CertificateSource: "panel", CertificateID: "cert_edge", ServerName: "node.example"}
			valid := func(s Service) bool {
				return ValidateDraft("sing-box", Draft{Services: []Service{ResolvePreset(s, p)}}) == nil
			}
			if !valid(s) {
				t.Fatal("valid service certificate rejected")
			}
			for _, invalid := range []string{"", "*.example", "123.1", "127.0.0.1", "::1", "node.example:443", "https://example.com", " "} {
				bad := s
				bad.ServerName = invalid
				if valid(bad) {
					t.Fatalf("accepted SNI %q", invalid)
				}
			}
			for _, change := range []func(*Service){
				func(s *Service) { s.CertificateSource = "local" },
				func(s *Service) { s.CertificateSource = "" },
				func(s *Service) { s.CertificateID = "edge" },
				func(s *Service) { s.SNIOverride = &s.ServerName },
			} {
				bad := s
				change(&bad)
				if valid(bad) {
					t.Fatalf("invalid service accepted: %+v", bad)
				}
			}
			for _, change := range []func(*PresetConfig){
				func(p *PresetConfig) { p.ServerName = s.ServerName },
				func(p *PresetConfig) { p.CertificateID = "edge" },
			} {
				bad := p
				change(&bad)
				if ValidatePreset(bad) == nil {
					t.Fatal("invalid template accepted", bad)
				}
			}
			p.CertificateID = "cert_bound"
			p.CertificateDomains = []string{"*.example"}
			if !PresetReferenceable(p) || ValidatePresetCertificate(p, s) != CertPresetBinding {
				t.Fatal("certificate binding not enforced")
			}
			resolved := ResolvePreset(s, p)
			if resolved.ServerName != s.ServerName || resolved.CertificateID != p.CertificateID || ValidatePresetCertificate(p, resolved) != nil {
				t.Fatal("lost concrete SNI or binding")
			}
			resolved.ServerName = "deep.node.example"
			if ValidatePresetCertificate(p, resolved) != CertSNIMismatch {
				t.Fatal("accepted a multi-level prefix")
			}
		})
	}
}

func TestQUICCertificateDomains(t *testing.T) {
	allowed := CertificateDNSNames([]string{"EXAMPLE.COM", "*.Example.com", "example.com", "10.0.0.1", "*.*.example.com", "bad_.example.com", "::1", "127.0.1"})
	if len(allowed) != 2 || allowed[0] != "*.example.com" || allowed[1] != "example.com" {
		t.Fatal(allowed)
	}
	for _, tc := range []struct {
		names, scope []string
		ok           bool
	}{
		{allowed, allowed, true},
		{[]string{"edge.example.com", "example.com"}, allowed, true},
		{[]string{"*.example.com"}, allowed[1:], false},
		{[]string{"example.com"}, allowed[:1], false},
		{[]string{"edge.example.com", "elsewhere.org"}, allowed, false},
		{[]string{"a.b.example.com"}, allowed, false},
		{[]string{"*.a.example.com"}, allowed, false},
		{nil, allowed, false},
	} {
		if CertificateDomainsWithin(tc.names, tc.scope) != tc.ok {
			t.Fatalf("wrong containment for %+v", tc)
		}
	}
}

func TestPlainProxyPresetsAndDrafts(t *testing.T) {
	for _, protocol := range []string{"socks5", "http"} {
		t.Run(protocol, func(t *testing.T) {
			preset := PresetConfig{Name: protocol, Protocol: protocol, Port: 1080, Transport: "tcp"}
			if ValidatePreset(preset) != nil || PresetReferenceIssue("xray", preset) != "" || PresetReferenceIssue("sing-box", preset) != "" || PresetReferenceIssue("realm", preset) == "" {
				t.Fatal("unexpected engine compatibility")
			}
			for _, change := range []func(*PresetConfig){
				func(p *PresetConfig) { p.Security = "tls" },
				func(p *PresetConfig) { p.Transport = "quic" },
				func(p *PresetConfig) { p.Method = "aes-256-gcm" },
				func(p *PresetConfig) { p.Target = "server.test:443" },
			} {
				p := preset
				change(&p)
				if ValidatePreset(p) == nil {
					t.Fatalf("accepted incompatible fields in %+v", p)
				}
			}
			s := ResolvePreset(Service{ID: "lan", Name: "LAN", PresetID: "p", ListenHost: "127.0.0.1"}, preset)
			d := Draft{Services: []Service{s}}
			if ValidateDraft("sing-box", d) != nil || ValidateDraft("xray", d) != nil || ValidateDraft("realm", d) == nil {
				t.Fatal("unexpected draft validation")
			}
			sni := "server.test"
			d.Services[0].SNIOverride = &sni
			if ValidateDraft("sing-box", d) == nil {
				t.Fatal("accepted SNI override for unencrypted listener")
			}
		})
	}
}
