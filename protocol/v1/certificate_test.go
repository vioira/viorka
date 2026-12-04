package v1

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestCertificateReferenceCompatibility(t *testing.T) {
	service := EngineService{ID: "quic", Name: "quic", Protocol: "hysteria2", ListenHost: "127.0.0.1", ListenPort: 443, ServerName: "edge.example", Password: "test", CertificateID: "local", ShortIds: []string{}}
	cmd := EngineCommand{Name: "sing-box", Revision: 1, RunIntent: "running", Version: EngineMinimumVersion("sing-box"), Services: []*EngineService{&service}}
	raw, err := json.Marshal(service)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"certificate_source", "certificate_version", "certificate_sha256"} {
		if bytes.Contains(raw, []byte(field)) {
			t.Fatal("local service emitted", field)
		}
	}
	if err := cmd.Validate("engine.apply"); err != nil || cmd.UsesPanelCertificate() {
		t.Fatal("legacy service", err)
	}
	version := uint64(7)
	service.CertificateID, service.CertificateSource, service.CertificateVersion, service.CertificateSHA256 = "cert_edge", "panel", &version, strings.Repeat("a", 64)
	if err := cmd.Validate("engine.apply"); err != nil || !cmd.UsesPanelCertificate() {
		t.Fatal("panel service", err)
	}
	for name, change := range map[string]func(*EngineService){
		"missing version":   func(s *EngineService) { s.CertificateVersion = nil },
		"zero version":      func(s *EngineService) { var zero uint64; s.CertificateVersion = &zero },
		"invalid digest":    func(s *EngineService) { s.CertificateSHA256 = strings.Repeat("G", 64) },
		"local with digest": func(s *EngineService) { s.CertificateSource = "local" },
		"missing source":    func(s *EngineService) { s.CertificateSource = "" },
		"invalid ID":        func(s *EngineService) { s.CertificateID = "cert_../edge" },
		"non-QUIC":          func(s *EngineService) { s.Protocol = "shadowsocks" },
	} {
		t.Run(name, func(t *testing.T) {
			s := service
			change(&s)
			cmd.Services = []*EngineService{&s}
			if cmd.Validate("engine.apply") == nil {
				t.Fatal("invalid reference accepted")
			}
		})
	}
}

func TestCertificateDispatchBindsTaskResourceAndFrameLimit(t *testing.T) {
	now := time.Now()
	attempt := uint64(1)
	target := &CertificateEngineTarget{Name: "xray", EngineID: "engine", ExpectedRevision: 2, RunIntent: "stopped", ServiceIds: []string{"one"}}
	sync := &CertificateSyncCommand{CertificateID: "cert_one", Version: 1, LeafSHA256: strings.Repeat("f", 64), FullchainPem: strings.Repeat("c", 64<<10), PrivkeyPem: "k", Engines: []*CertificateEngineTarget{target}}
	task := TaskDispatch{TaskID: "task", Attempt: &attempt, ResourceKind: "certificate", ResourceID: "cert_one", Operation: CertificateSyncOperation, DeadlineAt: now.Add(time.Minute), IdempotencyKey: "id", CertificateSync: sync}
	msg := Message("task.dispatch", "node", "msg", task)
	msg.CorrelationID = task.TaskID
	raw, err := json.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ParsePanelMessage(raw, "node", true); err != nil {
		t.Fatal(err)
	}
	if _, err = ParsePanelMessage(raw, "node", false); err == nil {
		t.Fatal("large frame accepted before capability negotiation")
	}
	if _, err = ParsePanelMessage(raw, "other", true); err == nil {
		t.Fatal("cross-node frame accepted")
	}
	msg.CorrelationID = "other"
	raw, _ = json.Marshal(msg)
	if _, err = ParsePanelMessage(raw, "node", true); err == nil {
		t.Fatal("uncorrelated frame accepted")
	}
	for name, mutate := range map[string]func(){
		"wrong kind":        func() { task.ResourceKind = "node" },
		"other certificate": func() { task.ResourceID = "cert_two" },
		"mixed payload":     func() { task.Engine = &EngineCommand{} },
		"duplicate engine":  func() { sync.Engines = append(sync.Engines, target) },
		"revoked":           func() { sync.RevokedVersions = []uint64{sync.Version} },
		"path":              func() { target.EngineID = "../engine" },
	} {
		t.Run(name, func(t *testing.T) {
			prevTask, prevSync, prevTarget := task, *sync, *target
			defer func() { task, *sync, *target = prevTask, prevSync, prevTarget }()
			mutate()
			if task.ValidateCertificateDispatch(now) == nil {
				t.Fatal("invalid task accepted")
			}
		})
	}
}
