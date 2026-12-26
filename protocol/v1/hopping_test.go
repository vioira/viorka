package v1

import (
	"strings"
	"testing"
)

func TestHoppingPortSets(t *testing.T) {
	for _, raw := range []string{"", "443", "443-443", "0,1", "-1,2", "1-65536", "3-1", "12,12", "1-20,20-30", "2,1-3", "01,02", " 1,2", "1,2\n", "1,2;3", strings.Repeat("1,", 16) + "2"} {
		if _, ok := ParseHoppingPorts(raw); ok {
			t.Errorf("accepted %q", raw)
		}
	}
	spans, ok := ParseHoppingPorts("65535,1-100,443")
	if !ok || FormatHoppingPorts(spans) != "65535,1-100,443" {
		t.Fatal(spans)
	}
	if !PortSetsOverlap(443, "1-10", 8000, "10-12") || !PortSetsOverlap(1, "", 2, "1,3") || PortSetsOverlap(80, "200-300", 81, "301-400") {
		t.Fatal("range overlap")
	}
}

func TestHoppingWire(t *testing.T) {
	version := uint64(1)
	s := EngineService{ID: "svc", Name: "svc", Protocol: "hysteria2", ListenHost: "::", ListenPort: 443, ServerName: "edge.example", Password: "test", CertificateID: "cert_edge", CertificateSource: "panel", CertificateVersion: &version, CertificateSHA256: strings.Repeat("a", 64), ShortIds: []string{}, HoppingPorts: "20000-30000,40000"}
	c := EngineCommand{Name: "sing-box", Revision: 1, RunIntent: "running", Version: EngineMinimumVersion("sing-box"), Services: []*EngineService{&s}}
	if err := c.Validate("engine.apply"); err != nil || !c.UsesHopping() {
		t.Fatal(err)
	}
	other := s
	other.ID, other.ListenPort, other.ListenHost, other.HoppingPorts = "disabled", 25000, "192.0.2.1", ""
	c.Services = append(c.Services, &other)
	if c.Validate("engine.apply") == nil {
		t.Fatal("covered listener accepted")
	}
	other.ListenPort, other.HoppingPorts = 51000, "30000,51001"
	if c.Validate("engine.apply") == nil {
		t.Fatal("overlapping ranges accepted")
	}
	other.HoppingPorts = "30001-30005"
	if err := c.Validate("engine.apply"); err != nil {
		t.Fatal(err)
	}
	other.Protocol, other.Uuid = "tuic", "12345678-1234-4234-8234-123456789012"
	if c.Validate("engine.apply") == nil {
		t.Fatal("TUIC hopping accepted")
	}
}

func TestHoppingBackupKeepsMappingShape(t *testing.T) {
	c := EngineCommand{Name: "sing-box", Services: []*EngineService{{Protocol: "hysteria2", ID: "a", HoppingPorts: "30000-30002,40000"}}}
	ep := &EnginePublicEndpoint{ServiceID: "a", Host: "edge.example", Port: 443, HoppingPorts: "20000-20002,50000", HopInterval: 30}
	b := EngineEndpointBackup{Name: c.Name, EngineID: "test", CommandSHA256: EndpointCommandDigest(c), Endpoints: []*EnginePublicEndpoint{ep}}
	if !b.Matches("test", c) {
		t.Fatal("NAT offset rejected")
	}
	for _, p := range []string{"20000,20001-20003", "1-5", "1,1", ""} {
		ep.HoppingPorts = p
		if b.Matches("test", c) {
			t.Fatalf("invalid backup accepted: %q", p)
		}
	}
	ep.HoppingPorts = "20000-20002,50000"
	ep.HopInterval = 0
	if b.Matches("test", c) {
		t.Fatal("missing hop interval accepted")
	}
}
