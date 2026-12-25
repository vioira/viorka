package storage

import (
	"context"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/subscription"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestProtocolPresetPersistenceAndReference(t *testing.T) {
	s := engineFixture(t)
	ctx := context.Background()
	c := proxy.PresetConfig{Name: "VLESS", Protocol: "vless", Port: 443, Transport: "tcp", Security: "reality", Site: "external", Target: "example.com:443", ServerName: "example.com", Fingerprint: "chrome"}
	if _, err := s.CreateProtocolPreset(ctx, "viewer", c); !errors.Is(err, proxy.ErrForbidden) {
		t.Fatal(err)
	}
	p, err := s.CreateProtocolPreset(ctx, "operator", c)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Config.ShortIDs) != 2 || p.Config.ShortIDs[0] == p.Config.ShortIDs[1] {
		t.Fatalf("expected two distinct saved short IDs: %+v", p.Config.ShortIDs)
	}
	for _, id := range p.Config.ShortIDs {
		b, err := hex.DecodeString(id)
		if err != nil || len(b) != 8 {
			t.Fatalf("invalid generated short ID: %q", id)
		}
	}
	if _, err = s.CreateProtocolPreset(ctx, "admin", c); !errors.Is(err, proxy.ErrConflict) {
		t.Fatal(err)
	}
	items, _, err := s.ProtocolPresets(ctx, "viewer", proxy.PresetListQuery{Offset: 0, Limit: 1})
	if err != nil || len(items) != 1 || items[0].ID != p.ID || !items[0].Referenceable || items[0].Config.Target != c.Target {
		t.Fatalf("%+v %v", items, err)
	}
	if !reflect.DeepEqual(items[0].Config.ShortIDs, p.Config.ShortIDs) {
		t.Fatal("saved short IDs changed on read")
	}
	items, _, err = s.ProtocolPresets(ctx, "viewer", proxy.PresetListQuery{Offset: 1, Limit: 1})
	if err != nil || len(items) != 0 {
		t.Fatal(items, err)
	}
	var count int
	if err = s.db.QueryRow(`SELECT count(*) FROM audit_logs WHERE action='protocol_preset.create'`).Scan(&count); err != nil || count != 1 {
		t.Fatal(count, err)
	}
	service := sampleService("preset-service", 443)
	service.PresetID = p.ID
	d, err := s.SaveEngineDraft(ctx, "admin", "sing", proxy.Draft{Services: []proxy.Service{service}})
	if err != nil || d.Services[0].PresetID != p.ID {
		t.Fatal(d, err)
	}
	if _, err = s.SaveEngineDraft(ctx, "operator", "xray", proxy.Draft{Services: []proxy.Service{service}}); !errors.Is(err, proxy.ErrForbidden) {
		t.Fatal(err)
	}
	c.Name = "XHTTP"
	c.Transport = "xhttp"
	c.Path = "/"
	unsupported, err := s.CreateProtocolPreset(ctx, "admin", c)
	if err != nil {
		t.Fatal(err)
	}
	service.PresetID = unsupported.ID
	if _, err = s.SaveEngineDraft(ctx, "admin", "xray", proxy.Draft{Services: []proxy.Service{service}}); !errors.Is(err, proxy.ErrPresetUnsupported) {
		t.Fatal(err)
	}
	if err = s.DeleteProtocolPreset(ctx, "admin", p.ID); !errors.Is(err, proxy.ErrPresetInUse) {
		t.Fatal("deleted referenced preset", err)
	}
	copy, err := s.CopyProtocolPreset(ctx, "operator", unsupported.ID, "another")
	if err != nil || copy.Config.Transport != unsupported.Config.Transport || copy.ID == unsupported.ID {
		t.Fatal(copy, err)
	}
	if err = s.DeleteProtocolPreset(ctx, "operator", copy.ID); err != nil {
		t.Fatal(err)
	}
	service.PresetID = "missing"
	if _, err = s.SaveEngineDraft(ctx, "admin", "xray", proxy.Draft{Services: []proxy.Service{service}}); err == nil {
		t.Fatal("missing preset accepted")
	}
}

func TestPresetShortIDsReachAllServicesAndSurviveRotation(t *testing.T) {
	for _, ids := range [][]string{nil, {"ab12", "0123456789abcdef"}} {
		s := engineFixture(t)
		ctx := context.Background()
		p, err := s.CreateProtocolPreset(ctx, "admin", proxy.PresetConfig{Name: "Shared", Protocol: "vless", Port: 443, Transport: "tcp", Security: "reality", Site: "external", Target: "example.com:443", ServerName: "example.com", Fingerprint: "chrome", ShortIDs: ids})
		if err != nil {
			t.Fatal(err)
		}
		services := []proxy.Service{sampleService("first", 8443), sampleService("second", 9443)}
		for i := range services {
			services[i].PresetID = p.ID
			port := services[i].ListenPort
			services[i].PortOverride = &port
		}
		d := saveEngine(t, s, "sing", proxy.Draft{Services: services})
		first := actionEngine(t, s, "sing", "initial", "engine.apply", d.Version)
		for _, service := range first.Engine.Services {
			if !reflect.DeepEqual(service.ShortIds, p.Config.ShortIDs) {
				t.Fatalf("task lost preset short IDs: %+v", service.ShortIds)
			}
		}
		if first.Engine.Services[0].PrivateKey == first.Engine.Services[1].PrivateKey || first.Engine.Services[0].Uuid == first.Engine.Services[1].Uuid {
			t.Fatal("service credentials must remain independent")
		}
		replyEngine(t, s, first, "running")
		links, err := s.EngineConnections(ctx, "admin", "sing")
		if err != nil || len(links) != 2 {
			t.Fatalf("connections: %+v %v", links, err)
		}
		for _, link := range links {
			u, err := url.Parse(link.URL)
			if err != nil || u.Query().Get("sid") != p.Config.ShortIDs[0] {
				t.Fatal("connection must select a configured short ID")
			}
		}
		e, err := s.Engine(ctx, "admin", "sing")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.reviewedAction(ctx, "admin", "sing", proxy.Action{Operation: "engine.apply", DraftVersion: e.Draft.Version, IdempotencyKey: "rotate", RotateServiceID: "first", Confirm: true}); err != nil {
			t.Fatal(err)
		}
		rotated, err := s.ClaimEngineCapabilities(ctx, "node", []string{v1.EngineCapability}, false)
		if err != nil || rotated == nil {
			t.Fatal("rotation dispatch missing", err)
		}
		for _, service := range rotated.Engine.Services {
			if !reflect.DeepEqual(service.ShortIds, p.Config.ShortIDs) {
				t.Fatal("rotation changed shared preset short IDs")
			}
		}
		if rotated.Engine.Services[0].PrivateKey == first.Engine.Services[0].PrivateKey {
			t.Fatal("rotation did not replace private key")
		}
	}
}

func TestEngineManagementRequiresCurrentCapability(t *testing.T) {
	s := engineFixture(t)
	ctx := t.Context()
	if err := s.Online(ctx, "node", v1.Hello{OS: "linux", Arch: "amd64", Capabilities: []string{"engine.manage.v8"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.EngineAction(ctx, "admin", "sing", proxy.Action{Operation: "engine.start", IdempotencyKey: "unsupported", Confirm: true}); !errors.Is(err, proxy.ErrUnavailable) {
		t.Fatalf("start without current engine capability: %v", err)
	}
}

func TestProtocolPresetExplicitShortIDsAndTLS(t *testing.T) {
	s := engineFixture(t)
	ctx := context.Background()
	c := proxy.PresetConfig{Name: "Explicit", Protocol: "vless", Port: 443, Transport: "tcp", Security: "reality", Site: "external", Target: "example.com:443", ServerName: "example.com", Fingerprint: "chrome", ShortIDs: []string{"aabb", "1234567890abcdef"}}
	p, err := s.CreateProtocolPreset(ctx, "admin", c)
	if err != nil || !reflect.DeepEqual(p.Config.ShortIDs, c.ShortIDs) {
		t.Fatalf("explicit short IDs were not preserved: %+v %v", p, err)
	}
	c.Name = "TLS"
	c.Transport, c.Security, c.Certificate, c.Path = "ws", "tls", "letsencrypt", "/"
	c.Site, c.Target, c.ShortIDs = "", "", nil
	p, err = s.CreateProtocolPreset(ctx, "admin", c)
	if err != nil || p.Config.ShortIDs == nil || len(p.Config.ShortIDs) != 0 {
		t.Fatalf("TLS must retain an empty short ID list: %+v %v", p, err)
	}
}

func TestShadowsocksPresetLifecycle(t *testing.T) {
	s := engineFixture(t)
	ctx := context.Background()
	c := proxy.PresetConfig{Name: "SS", Protocol: "shadowsocks", Port: 8388, Transport: "tcp", Method: "aes-256-gcm"}
	p, err := s.CreateProtocolPreset(ctx, "operator", c)
	if err != nil || !p.Referenceable || len(p.Config.ShortIDs) != 0 {
		t.Fatal(p, err)
	}
	list, _, err := s.ProtocolPresets(ctx, "viewer", proxy.PresetListQuery{Offset: 0, Limit: 10})
	if err != nil || len(list) != 1 || list[0].Config.Method != c.Method {
		t.Fatal(list, err)
	}
	detail, err := s.ProtocolPreset(ctx, "operator", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	edit := proxy.PresetEdit{Config: detail.Config, BaseDigest: detail.Digest}
	edit.Config.Method = "2022-blake3-aes-128-gcm"
	preview, err := s.PreviewProtocolPreset(ctx, "operator", p.ID, edit)
	if err != nil || len(preview.Impacts) != 0 {
		t.Fatal(preview, err)
	}
	edit.Confirmation = preview.Confirmation
	updated, err := s.UpdateProtocolPreset(ctx, "operator", p.ID, edit)
	if err != nil || updated.Config.Method != edit.Config.Method || !updated.Referenceable {
		t.Fatal(updated, err)
	}
	service := sampleService("ss", 8388)
	service.PresetID = p.ID
	if _, err = s.SaveEngineDraft(ctx, "admin", "sing", proxy.Draft{Services: []proxy.Service{service}}); err != nil {
		t.Fatal("SS inbound reference:", err)
	}
	edit = proxy.PresetEdit{Config: proxy.PresetConfig{Name: "VLESS", Protocol: "vless", Port: 443, Transport: "tcp", Security: "reality", Site: "external", Target: "example.com:443", ServerName: "example.com", Fingerprint: "chrome"}, BaseDigest: updated.Digest}
	if _, err = s.PreviewProtocolPreset(ctx, "operator", p.ID, edit); !errors.Is(err, proxy.ErrInvalid) {
		t.Fatalf("changing protocol: %v", err)
	}
	backup := filepath.Join(t.TempDir(), "ss.db")
	if err = s.Backup(ctx, backup); err != nil {
		t.Fatal(err)
	}
	if err = ValidateSnapshot(ctx, backup); err != nil {
		t.Fatal(err)
	}
	if err = PrepareRestoredSnapshot(ctx, backup); err != nil {
		t.Fatal(err)
	}
	restored, err := Open(ctx, backup)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	detail, err = restored.ProtocolPreset(ctx, "admin", p.ID)
	if err != nil || detail.Config.Method != updated.Config.Method {
		t.Fatal(detail, err)
	}
}

func TestShadowsocksPresetDeployment(t *testing.T) {
	for _, engineID := range []string{"sing", "xray"} {
		t.Run(engineID, func(t *testing.T) {
			ctx := context.Background()
			s := engineFixture(t)
			p, err := s.CreateProtocolPreset(ctx, "admin", proxy.PresetConfig{Name: "ss", Protocol: "shadowsocks", Port: 8388, Transport: "tcp", Method: "aes-256-gcm"})
			if err != nil {
				t.Fatal(err)
			}
			svc := sampleService("ss", 8388)
			svc.PresetID = p.ID
			draft := saveEngine(t, s, engineID, proxy.Draft{Services: []proxy.Service{svc}})
			action := proxy.Action{Operation: "engine.apply", Confirm: true, DraftVersion: draft.Version, IdempotencyKey: "ss-deploy"}
			if _, err = s.reviewedAction(ctx, "admin", engineID, action); !errors.Is(err, proxy.ErrShadowsocksInboundUnavailable) {
				t.Fatal("old Agent accepted", err)
			}
			if _, err = s.db.Exec("UPDATE nodes SET ss_inbound_capable=1 WHERE id='node'"); err != nil {
				t.Fatal(err)
			}
			task, err := s.reviewedAction(ctx, "admin", engineID, action)
			if err != nil {
				t.Fatal(err)
			}
			if d, err := s.ClaimEngineCapabilities(ctx, "node", []string{v1.EngineCapability, v1.ShadowsocksOutboundCapability, v1.RelayProbeCapability}, false); d != nil || err != nil {
				t.Fatal("outbound capability allowed inbound", err)
			}
			dispatch, err := s.ClaimEngineCapabilities(ctx, "node", []string{v1.EngineCapability, v1.ShadowsocksInboundCapability}, false)
			if err != nil || dispatch == nil || dispatch.TaskID != task.ID || dispatch.Engine.Validate("engine.apply") != nil {
				t.Fatal("invalid SS dispatch", err)
			}
			wire := dispatch.Engine.Services[0]
			if wire.Protocol != "shadowsocks" || wire.Method != p.Config.Method || wire.Password == "" || wire.Uuid != "" {
				t.Fatal("invalid wire service")
			}
			if _, err = s.EngineConnections(ctx, "admin", engineID); !errors.Is(err, proxy.ErrConflict) {
				t.Fatal("unconfirmed export", err)
			}
			replyEngine(t, s, dispatch, "running")
			views, _, err := s.SubscriptionCandidates(ctx, "admin", 0, 20, "shadowsocks")
			if err != nil || len(views) != 1 || views[0].ServiceID != svc.ID {
				t.Fatal("missing published SS candidate", err)
			}
			public, err := json.Marshal(views)
			if err != nil || strings.Contains(string(public), wire.Password) || strings.Contains(string(public), "ss://") {
				t.Fatal("candidate contains a credential")
			}
			_, token, err := createTestSub(ctx, s, "admin", subscription.Edit{Name: "SS", Port: 7890, RuleIDs: []string{"generic"}, Services: []subscription.ServiceRef{views[0].ServiceRef}})
			if err != nil {
				t.Fatal(err)
			}
			checkExport := func(want *v1.EngineService) {
				conns, err := s.EngineConnections(ctx, "admin", engineID)
				if err != nil || len(conns) != 1 {
					t.Fatal("missing SS connection", err)
				}
				out, err := proxy.ParseOutboundLink(conns[0].URL)
				if err != nil || out.Method != want.Method || out.Password != want.Password || out.Server != svc.PublicHost {
					t.Fatal("invalid exported SS link", err)
				}
				result, err := s.FetchSubscription(ctx, token, "", subscription.Generic)
				if err != nil {
					t.Fatal(err)
				}
				body, err := base64.StdEncoding.DecodeString(string(result.Body))
				if err != nil {
					t.Fatal("invalid subscription encoding")
				}
				exported, err := proxy.ParseOutboundLink(string(body))
				if err != nil || exported.Method != want.Method || exported.Password != want.Password || exported.Server != svc.PublicHost {
					t.Fatal("subscription did not export the confirmed SS credential")
				}
			}
			checkExport(wire)
			detail, err := s.ProtocolPreset(ctx, "admin", p.ID)
			if err != nil {
				t.Fatal(err)
			}
			edit := proxy.PresetEdit{Config: detail.Config, BaseDigest: detail.Digest}
			edit.Config.Method = "2022-blake3-aes-128-gcm"
			preview, err := s.PreviewProtocolPreset(ctx, "admin", p.ID, edit)
			if err != nil || len(preview.Impacts) != 1 || !preview.Impacts[0].Changed {
				t.Fatal("missing SS method impact", err)
			}
			edit.Confirmation = preview.Confirmation
			if _, err = s.UpdateProtocolPreset(ctx, "admin", p.ID, edit); err != nil {
				t.Fatal(err)
			}
			checkExport(wire)
			d, err := s.ClaimEngineCapabilities(ctx, "node", []string{v1.EngineCapability, v1.ShadowsocksInboundCapability}, false)
			if err != nil || d == nil || d.Engine.Validate("engine.apply") != nil || !v1.ValidShadowsocksPassword(edit.Config.Method, d.Engine.Services[0].Password) {
				t.Fatal("invalid reconfiguration", err)
			}
			replyEngine(t, s, d, "running")
			checkExport(d.Engine.Services[0])
		})
	}
}

func quicMaterial(domains ...string) proxy.CertificateMaterial {
	return proxy.CertificateMaterial{
		Meta: proxy.CertificateVersionMeta{
			LeafSHA256: strings.Repeat("a", 64), Domains: domains,
			NotBefore: at(time.Now().Add(-time.Hour)), NotAfter: at(time.Now().Add(time.Hour)),
		},
		Leaf: &x509.Certificate{DNSNames: domains}, Chain: []byte("test-chain"),
		Key: []byte("test-key"), ContentSHA256: strings.Repeat("b", 64),
	}
}

func quicCertificate(t *testing.T, s *Store, name string, nodes []string, domains ...string) string {
	t.Helper()
	c, err := s.CreateCertificate(t.Context(), "admin", name, nodes, quicMaterial(domains...))
	if err != nil {
		t.Fatal(err)
	}
	return c.Certificate.ID
}

func stageQUICCertificate(t *testing.T, s *Store, id string) {
	t.Helper()
	ctx := t.Context()
	stage, err := s.ClaimCertificate(ctx, "node")
	if err != nil || stage == nil || stage.CertificateSync == nil || stage.CertificateSync.CertificateID != id {
		t.Fatal("missing panel certificate stage", err)
	}
	reply := v1.TaskReply{TaskID: stage.TaskID, ResourceID: id, Attempt: *stage.Attempt, State: "succeeded", CertificateSyncResult: &v1.CertificateSyncResult{CertificateID: id, StagedVersion: stage.CertificateSync.Version, Engines: []*v1.CertificateSyncEngineResult{}}}
	if err = s.Reply(ctx, "node", "task.result", reply); err != nil {
		t.Fatal(err)
	}
}

func inspectQUICCertificate(t *testing.T, s *Store, dispatch *v1.TaskDispatch, serviceID string) {
	t.Helper()
	ctx := t.Context()
	for _, svc := range dispatch.Engine.Services {
		if svc.ID != serviceID {
			continue
		}
		check, err := s.ClaimCertificate(ctx, "node")
		if err != nil || check == nil || check.CertificateInspect == nil {
			t.Fatal("missing inspection after publish", err)
		}
		id, version, fp := svc.CertificateID, *svc.CertificateVersion, svc.CertificateSHA256
		service := &v1.CertificateInspectService{ConfiguredLeafSHA256: fp, ServiceID: svc.ID, ConfiguredVersion: version, Sni: svc.ServerName, ObservedLeafSHA256: fp, HandshakeVerified: true}
		evidence := &v1.CertificateInspection{CertificateID: id, StagedVersions: []uint64{version}, StagedMaterials: []*v1.CertificateStagedMaterial{{Version: version, LeafSHA256: fp}}, Engines: []*v1.CertificateInspectEngine{{EngineID: dispatch.ResourceID, Name: dispatch.Engine.Name, Revision: dispatch.Engine.Revision, Status: "running", Services: []*v1.CertificateInspectService{service}}}}
		reply := v1.TaskReply{TaskID: check.TaskID, ResourceID: id, Attempt: *check.Attempt, State: "succeeded", CertificateInspectResult: &v1.CertificateInspectResult{Certificates: []*v1.CertificateInspection{evidence}}}
		if err = s.Reply(ctx, "node", "task.result", reply); err != nil {
			t.Fatal(err)
		}
		return
	}
	t.Fatalf("missing service %s", serviceID)
}

func TestQUICServiceSNI(t *testing.T) {
	for _, protocol := range []string{"hysteria2", "tuic"} {
		t.Run(protocol, func(t *testing.T) {
			ctx := t.Context()
			s := engineFixture(t)
			if _, err := s.db.Exec(`UPDATE nodes SET hysteria2_capable=1,tuic_capable=1,certificate_capable=1;
				INSERT INTO engines(id,node_id,name,version,ownership,status) VALUES('remote','other','sing-box','1.14.5','managed','installed')`); err != nil {
				t.Fatal(err)
			}
			p, err := s.CreateProtocolPreset(ctx, "admin", proxy.PresetConfig{
				Name: "Shared", Protocol: protocol, Transport: "quic", Security: "tls", Port: 36443,
			})
			if err != nil || !p.Referenceable {
				t.Fatal("cannot create reusable preset", err)
			}
			osaka, tokyo := "osaka.jp.example", "tokyo.jp.example"
			osakaID := quicCertificate(t, s, "Osaka", []string{"node"}, "*.jp.example", "jp.example")
			tokyoID := quicCertificate(t, s, "Tokyo", []string{"other"}, tokyo)
			svc := proxy.Service{
				ID: "udp", Name: "Japan", Protocol: protocol, Enabled: true, PresetID: p.ID,
				ListenHost: "::", ListenPort: p.Config.Port, PublicHost: "203.0.113.10", PublicPort: 41234,
				CertificateSource: "panel", CertificateID: osakaID,
			}
			save := func(engine string, service proxy.Service) (proxy.Draft, error) {
				return proxy.New(s).SaveDraft(ctx, "admin", engine, proxy.Draft{Services: []proxy.Service{service}})
			}
			if _, err = save("sing", svc); !errors.Is(err, proxy.ErrInvalid) {
				t.Fatal("accepted missing service SNI", err)
			}
			svc.ServerName = "a.b.jp.example"
			if _, err = save("sing", svc); !errors.Is(err, proxy.CertSNIMismatch) {
				t.Fatal("accepted nested prefix", err)
			}
			svc.ServerName = osaka
			d, err := save("sing", svc)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.reviewedAction(ctx, "admin", "sing", proxy.Action{
				Operation: "engine.apply", DraftVersion: d.Version, Confirm: true, IdempotencyKey: "publish",
			}); err != nil {
				t.Fatal(err)
			}
			stageQUICCertificate(t, s, osakaID)
			task, err := s.ClaimEngineCapabilities(ctx, "node", []string{v1.EngineCapability, v1.Hysteria2Capability, v1.TUICCapability}, true)
			if err != nil || task == nil || len(task.Engine.Services) != 1 || task.Engine.Services[0].ServerName != osaka {
				t.Fatal("missing service SNI on the wire", err)
			}
			replyEngine(t, s, task, "running")
			inspectQUICCertificate(t, s, task, svc.ID)
			links, err := s.EngineConnections(ctx, "admin", "sing")
			if err != nil || len(links) != 1 || !strings.Contains(links[0].URL, "203.0.113.10:41234") || !strings.Contains(links[0].URL, "sni="+osaka) {
				t.Fatal("public endpoint or SNI lost in export", err)
			}
			_, token, err := createTestSub(ctx, s, "admin", subscription.Edit{
				Name: "Japan", Port: 7890, RuleIDs: []string{"mihomo", "sing-box"},
				Services: []subscription.ServiceRef{{NodeID: "node", EngineID: "sing", ServiceID: svc.ID}},
			})
			if err != nil {
				t.Fatal(err)
			}
			for _, format := range []string{subscription.Mihomo, subscription.SingBox} {
				download, err := s.FetchSubscription(ctx, token, "", format)
				if err != nil || !strings.Contains(string(download.Body), osaka) {
					t.Fatalf("%s subscription missing service SNI: %v", format, err)
				}
			}

			svc.CertificateID, svc.PublicHost = tokyoID, "198.51.100.20"
			if _, err := save("remote", svc); !errors.Is(err, proxy.CertSNIMismatch) {
				t.Fatal("accepted mismatched service SNI", err)
			}
			svc.ServerName = tokyo
			if _, err := save("remote", svc); err != nil {
				t.Fatal(err)
			}
			preview := editPreset(t, s, p.ID, func(c *proxy.PresetConfig) { c.Name = "Shared QUIC" })
			if len(preview.Impacts) != 2 {
				t.Fatal("missing node in preview")
			}
			for _, impact := range preview.Impacts {
				if impact.Changed || impact.BlocksSave || len(impact.Services) != 1 || impact.Services[0].BeforeSNI != impact.Services[0].AfterSNI {
					t.Fatal("preset replaced service SNI", impact)
				}
			}
			if e := engineAt(t, s, "sing"); e.DesiredRevision != 1 || e.Draft.Services[0].ServerName != osaka {
				t.Fatal("preset rename redeployed the service")
			}
			if e := engineAt(t, s, "remote"); e.Draft.Services[0].ServerName != tokyo {
				t.Fatal("lost service SNI")
			}
			detail, err := s.ProtocolPreset(ctx, "admin", p.ID)
			if err != nil {
				t.Fatal(err)
			}
			edit := proxy.PresetEdit{Config: detail.Config, BaseDigest: detail.Digest}
			edit.Config.CertificateID = osakaID
			preview, err = s.PreviewProtocolPreset(ctx, "admin", p.ID, edit)
			if err != nil || len(preview.Impacts) != 2 {
				t.Fatal(preview, err)
			}
			for _, impact := range preview.Impacts {
				if impact.BlocksSave != (impact.EngineID == "remote") || impact.BlocksSave && impact.Issue != proxy.CertNotGranted.Message() {
					t.Fatal("missing authorization check", impact)
				}
			}
			edit.Confirmation = preview.Confirmation
			if _, err = s.UpdateProtocolPreset(ctx, "admin", p.ID, edit); !errors.Is(err, proxy.ErrPresetBlocked) {
				t.Fatal("bound unauthorized certificate", err)
			}
			if _, err = s.SetCertificateGrants(ctx, "admin", osakaID, []string{"node", "other"}); err != nil {
				t.Fatal(err)
			}
			editPreset(t, s, p.ID, func(c *proxy.PresetConfig) { c.CertificateID = osakaID })
			if e := engineAt(t, s, "remote"); e.Draft.Services[0].CertificateID != osakaID || e.Draft.Services[0].ServerName != tokyo {
				t.Fatal("draft did not inherit certificate or lost SNI")
			}
			if err = s.DeleteCertificate(ctx, "admin", tokyoID); err != nil {
				t.Fatal("obsolete draft binding prevented deletion", err)
			}
		})
	}
}

func TestQUICPresetMixedEngineDeployment(t *testing.T) {
	for _, tc := range []struct{ engine, protocol string }{{"sing", "tuic"}, {"sing", "hysteria2"}, {"xray", "hysteria2"}} {
		t.Run(tc.engine+"-"+tc.protocol, func(t *testing.T) {
			s := engineFixture(t)
			ctx := context.Background()
			if _, err := s.db.Exec("UPDATE nodes SET certificate_capable=1 WHERE id='node'"); err != nil {
				t.Fatal(err)
			}
			original := quicCertificate(t, s, "Original", []string{"node"}, "service.example")
			p, err := s.CreateProtocolPreset(ctx, "admin", proxy.PresetConfig{Protocol: tc.protocol, Name: "QUIC", Transport: "quic", Security: "tls", Port: 443, CertificateID: original})
			if err != nil || !p.Referenceable || p.ReferenceIssues["realm"] == "" || (p.ReferenceIssues["xray"] == "") != (tc.protocol == "hysteria2") {
				t.Fatal("invalid preset compatibility", err)
			}
			svc := sampleService("quic", 443)
			svc.PresetID = p.ID
			svc.CertificateSource, svc.CertificateID, svc.ServerName = "panel", original, "service.example"
			mixed := proxy.Draft{Services: []proxy.Service{sampleService("tcp", 443), svc}}
			if _, err = s.SaveEngineDraft(ctx, "admin", tc.engine, mixed); !errors.Is(err, proxy.ErrQUICUnavailable) {
				t.Fatal("missing capability", err)
			}
			if _, err = s.db.Exec("UPDATE nodes SET hysteria2_capable=1,tuic_capable=1 WHERE id='node'"); err != nil {
				t.Fatal(err)
			}
			draft := saveEngine(t, s, tc.engine, mixed)
			if _, err = s.db.Exec(`INSERT INTO port_allocations(id,node_id,public_host,public_port,private_host,private_port,transport,owner,created_at) VALUES('udp','node','example.net',443,'127.0.0.1',8443,'udp','provider','now')`); err != nil {
				t.Fatal(err)
			}
			if _, err = s.SaveEngineDraft(ctx, "admin", tc.engine, draft); !errors.Is(err, proxy.ErrConflict) {
				t.Fatal("misdirected UDP mapping accepted by draft", err)
			}
			if _, err = s.reviewedAction(ctx, "admin", tc.engine, proxy.Action{Operation: "engine.apply", Confirm: true, DraftVersion: draft.Version, IdempotencyKey: "misdirected"}); !errors.Is(err, proxy.ErrConflict) {
				t.Fatal("conflicting UDP mapping accepted", err)
			}
			if _, err = s.db.Exec(`UPDATE port_allocations SET private_port=443 WHERE id='udp'`); err != nil {
				t.Fatal(err)
			}
			task, err := s.reviewedAction(ctx, "admin", tc.engine, proxy.Action{Operation: "engine.apply", Confirm: true, DraftVersion: draft.Version, IdempotencyKey: "apply-quic"})
			if err != nil {
				t.Fatal(err)
			}
			stageQUICCertificate(t, s, original)
			wrong := v1.TUICCapability
			if tc.protocol == "tuic" {
				wrong = v1.Hysteria2Capability
			}
			if d, err := s.ClaimEngineCapabilities(ctx, "node", []string{v1.EngineCapability, wrong}, true); err != nil || d != nil {
				t.Fatal("dispatched to incompatible session", err)
			}
			d, err := s.ClaimEngineCapabilities(ctx, "node", []string{v1.EngineCapability, v1.Hysteria2Capability, v1.TUICCapability}, true)
			if err != nil || d == nil || d.TaskID != task.ID || d.Engine.Validate("engine.apply") != nil {
				t.Fatal("missing QUIC dispatch", err)
			}
			wire := d.Engine.Services[1]
			if wire.Protocol != tc.protocol || wire.CertificateID != original || wire.CertificateVersion == nil || *wire.CertificateVersion != 1 || wire.CertificateSource != "panel" || wire.Password == "" {
				t.Fatal("invalid typed command")
			}
			replyEngine(t, s, d, "running")
			inspectQUICCertificate(t, s, d, svc.ID)
			connections, err := s.EngineConnections(ctx, "admin", tc.engine)
			if err != nil || len(connections) != 2 {
				t.Fatal("missing mixed exports", err)
			}
			u, err := url.Parse(connections[1].URL)
			if err != nil || u.Scheme != tc.protocol || u.Query().Get("sni") != wire.ServerName {
				t.Fatal("bad export")
			}
			if tc.protocol == "tuic" {
				pass, _ := u.User.Password()
				if pass != wire.Password || u.User.Username() != wire.Uuid {
					t.Fatal("wrong TUIC credentials")
				}
			} else if u.User.Username() != wire.Password {
				t.Fatal("wrong Hysteria2 credentials")
			}
			views, _, err := s.SubscriptionCandidates(ctx, "admin", 0, 20, "")
			if err != nil || len(views) != 2 || views[0].ServiceID != "quic" || views[0].Protocol != tc.protocol || views[1].ServiceID != "tcp" {
				t.Fatal("mixed subscription candidates", err)
			}
			landings, _, err := s.RelayLandings(ctx, "admin", 0, 20, "")
			if err != nil || len(landings) != 2 || landings[0].Protocol != tc.protocol || landings[1].ServiceID != "tcp" {
				t.Fatal("invalid relay landing", err)
			}
			// A replacement must be staged before applying, with the same concrete SNI and credentials.
			detail, err := s.ProtocolPreset(ctx, "admin", p.ID)
			if err != nil {
				t.Fatal(err)
			}
			edit := proxy.PresetEdit{Config: detail.Config, BaseDigest: detail.Digest}
			edit.Config.CertificateID = quicCertificate(t, s, "Renewed", []string{"node"}, "service.example")
			preview, err := s.PreviewProtocolPreset(ctx, "admin", p.ID, edit)
			if err != nil {
				t.Fatal(err)
			}
			edit.Confirmation = preview.Confirmation
			if _, err = s.UpdateProtocolPreset(ctx, "admin", p.ID, edit); err != nil {
				t.Fatal(err)
			}
			if d, err := s.ClaimEngineCapabilities(ctx, "node", []string{v1.EngineCapability, v1.Hysteria2Capability, v1.TUICCapability}, true); err != nil || d != nil {
				t.Fatal("sent before staging", err)
			}
			stageQUICCertificate(t, s, edit.Config.CertificateID)
			next, err := s.ClaimEngineCapabilities(ctx, "node", []string{v1.EngineCapability, v1.Hysteria2Capability, v1.TUICCapability}, true)
			if err != nil || next == nil {
				t.Fatal("missing updated target", err)
			}
			after := next.Engine.Services[1]
			if after.ServerName != wire.ServerName || after.Password != wire.Password || after.Uuid != wire.Uuid || after.CertificateID != edit.Config.CertificateID || after.CertificateSource != "panel" || after.CertificateVersion == nil || next.Engine.Validate("engine.apply") != nil {
				t.Fatal("update lost QUIC service identity")
			}
			replyEngine(t, s, next, "running")
			inspectQUICCertificate(t, s, next, svc.ID)
		})
	}
}

func TestPlainProxyPresetDeployment(t *testing.T) {
	for _, engine := range []string{"sing", "xray"} {
		t.Run(engine, func(t *testing.T) {
			ctx := context.Background()
			s := engineFixture(t)
			draft := proxy.Draft{}
			for index, protocol := range []string{"socks5", "http"} {
				port := 1080 + index
				p, err := s.CreateProtocolPreset(ctx, "operator", proxy.PresetConfig{Name: protocol, Protocol: protocol, Transport: "tcp", Port: port})
				if err != nil {
					t.Fatal(err)
				}
				svc := proxy.Service{ID: protocol, Name: protocol, PresetID: p.ID, Enabled: true, ListenHost: "127.0.0.1"}
				if protocol == "http" {
					svc.PublicHost, svc.PublicPort = "lan.test", 3128
				}
				draft.Services = append(draft.Services, svc)
			}
			caps := []string{v1.EngineCapability, v1.SOCKS5InboundCapability, v1.HTTPInboundCapability}
			connect := func(capabilities []string) {
				t.Helper()
				if err := s.Online(ctx, "node", v1.Hello{OS: "linux", Arch: "amd64", Capabilities: capabilities}); err != nil {
					t.Fatal(err)
				}
			}
			connect(caps[:2])
			if _, err := s.SaveEngineDraft(ctx, "admin", engine, draft); !errors.Is(err, proxy.ErrPlainProxyInboundUnavailable) {
				t.Fatalf("SOCKS5 capability alone must not enable HTTP: %v", err)
			}
			connect(caps)
			draft = saveEngine(t, s, engine, draft)
			apply := proxy.Action{Operation: "engine.apply", Confirm: true, DraftVersion: draft.Version, IdempotencyKey: "first"}
			connect(caps[:2])
			if _, err := s.reviewedAction(ctx, "admin", engine, apply); !errors.Is(err, proxy.ErrPlainProxyInboundUnavailable) {
				t.Fatalf("deploy accepted after agent downgrade: %v", err)
			}
			connect(caps)
			if _, err := s.reviewedAction(ctx, "admin", engine, apply); err != nil {
				t.Fatal(err)
			}
			if d, err := s.ClaimEngineCapabilities(ctx, "node", caps[:2], false); err != nil || d != nil {
				t.Fatal("dispatched to incompatible session", err)
			}
			claim := func() *v1.TaskDispatch {
				t.Helper()
				d, err := s.ClaimEngineCapabilities(ctx, "node", caps, false)
				if err != nil || d == nil || d.Engine.Validate("engine.apply") != nil || len(d.Engine.Services) != 2 {
					t.Fatal("missing valid mixed command", err)
				}
				return d
			}
			dispatch := claim()
			socks, http := dispatch.Engine.Services[0], dispatch.Engine.Services[1]
			if socks.Protocol != "socks5" || http.Protocol != "http" || socks.Password == http.Password || socks.Username == http.Username {
				t.Fatal("mixed protocols must have independent credentials")
			}
			replyEngine(t, s, dispatch, "running")
			views, _, err := s.SubscriptionCandidates(ctx, "admin", 0, 20, "")
			if err != nil || len(views) != 1 || views[0].Protocol != "http" || views[0].PublicHost != "lan.test" {
				t.Fatal("expected only the explicitly published HTTP endpoint", err)
			}
			if _, err := s.RelayLanding(ctx, "admin", engine, "socks5"); !errors.Is(err, proxy.ErrRelayLanding) {
				t.Fatal("local-only SOCKS5 listener was offered as a published landing", err)
			}
			checkExport := func(expected []*v1.EngineService) {
				t.Helper()
				links, err := s.EngineConnections(ctx, "admin", engine)
				if err != nil || len(links) != len(expected) {
					t.Fatal("missing confirmed proxy links", err)
				}
				for i, link := range links {
					u, err := url.Parse(link.URL)
					wantHost := "127.0.0.1:1080"
					if expected[i].Protocol == "http" {
						wantHost = "lan.test:3128"
					}
					if err != nil || u.Scheme != expected[i].Protocol || u.Host != wantHost || u.User.Username() != expected[i].Username {
						t.Fatal("wrong confirmed proxy link")
					}
					if password, ok := u.User.Password(); !ok || password != expected[i].Password {
						t.Fatal("wrong confirmed proxy password")
					}
				}
			}
			checkExport(dispatch.Engine.Services)
			e, err := s.Engine(ctx, "admin", engine)
			if err != nil {
				t.Fatal(err)
			}
			apply.DraftVersion, apply.IdempotencyKey, apply.RotateServiceID = e.Draft.Version, "rotate", socks.ID
			if _, err := s.reviewedAction(ctx, "admin", engine, apply); err != nil {
				t.Fatal(err)
			}
			checkExport(dispatch.Engine.Services)
			rotated := claim()
			if rotated.Engine.Services[0].Password == socks.Password || rotated.Engine.Services[1].Password != http.Password || rotated.Engine.Services[1].Username != http.Username {
				t.Fatal("rotation must update only selected service credentials")
			}
			replyEngine(t, s, rotated, "running")
			checkExport(rotated.Engine.Services)
		})
	}
}

func TestPresetUpdateSharedShadowsocks(t *testing.T) {
	s := engineFixture(t)
	ctx := t.Context()
	caps := []string{v1.EngineCapability, v1.EngineSingboxUserCapability, v1.ShadowsocksInboundCapability}
	if err := s.Online(ctx, "node", v1.Hello{OS: "linux", Arch: "amd64", Capabilities: caps}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE engines SET singbox_metering=1 WHERE id='sing'"); err != nil {
		t.Fatal(err)
	}
	p, err := s.CreateProtocolPreset(ctx, "admin", proxy.PresetConfig{Name: "Shared SS", Protocol: "shadowsocks", Method: "aes-128-gcm", Port: 8443, Transport: "tcp"})
	if err != nil {
		t.Fatal(err)
	}
	draft := saveEngine(t, s, "sing", proxy.Draft{Services: []proxy.Service{{ID: "ss", Name: "ss", PresetID: p.ID, SharedUsers: true, ListenHost: "127.0.0.1", Enabled: true}}})
	if _, err = s.reviewedAction(ctx, "admin", "sing", proxy.Action{Operation: "engine.apply", Confirm: true, DraftVersion: draft.Version, IdempotencyKey: "apply-shared-preset"}); err != nil {
		t.Fatal(err)
	}
	d, err := s.ClaimEngineCapabilities(ctx, "node", caps, false)
	if err != nil || d == nil {
		t.Fatal(err)
	}
	replyEngine(t, s, d, "running")
	detail, err := s.ProtocolPreset(ctx, "admin", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	edit := proxy.PresetEdit{Config: detail.Config, BaseDigest: detail.Digest}
	edit.Config.Method = "aes-256-gcm"
	preview, err := s.PreviewProtocolPreset(ctx, "admin", p.ID, edit)
	if err != nil || len(preview.Impacts) != 1 || !preview.Impacts[0].BlocksSave || preview.Impacts[0].Issue == "" {
		t.Fatal("missing immutable shared method issue", preview, err)
	}
	edit.Confirmation = preview.Confirmation
	if _, err = s.UpdateProtocolPreset(ctx, "admin", p.ID, edit); !errors.Is(err, proxy.ErrPresetBlocked) {
		t.Fatal(err)
	}
	edit.Config = detail.Config
	edit.Config.Port++
	preview, err = s.PreviewProtocolPreset(ctx, "admin", p.ID, edit)
	if err != nil || len(preview.Impacts) != 1 || preview.Impacts[0].Issue != "" {
		t.Fatal(preview, err)
	}
	edit.Confirmation = preview.Confirmation
	if _, err = s.UpdateProtocolPreset(ctx, "admin", p.ID, edit); err != nil {
		t.Fatal(err)
	}
	d, err = s.ClaimEngineCapabilities(ctx, "node", caps, false)
	if err != nil || d == nil || d.Engine.Validate("engine.apply") != nil || d.Engine.Services[0].Password != "" {
		t.Fatal("invalid shared SS command", err)
	}
}

func TestPresetUpdatePinnedCertificateSAN(t *testing.T) {
	s := engineFixture(t)
	ctx := t.Context()
	if _, err := s.db.Exec("UPDATE nodes SET hysteria2_capable=1,certificate_capable=1 WHERE id='node'"); err != nil {
		t.Fatal(err)
	}
	create := func(name string, domains ...string) string {
		return quicCertificate(t, s, name, []string{"node"}, domains...)
	}
	original := create("Original", "*.jp.example", "jp.example")
	preset, err := s.CreateProtocolPreset(ctx, "admin", proxy.PresetConfig{Name: "QUIC", Protocol: "hysteria2", Transport: "quic", Security: "tls", Port: 4242, CertificateID: original, CertificateDomains: []string{"fake.example"}})
	if err != nil || strings.Join(preset.Config.CertificateDomains, ",") != "*.jp.example,jp.example" {
		t.Fatal("scope must come from certificate", preset, err)
	}
	if err = s.DeleteCertificate(ctx, "admin", original); !errors.Is(err, proxy.CertInUse) {
		t.Fatal("deleted bound certificate", err)
	}
	unused, err := s.ListCertificates(ctx, "admin", proxy.ListCertificatesParams{Status: "unreferenced"})
	if err != nil || unused.Total != 0 {
		t.Fatal("listed a bound certificate as unused", err)
	}
	if _, err = s.PreviewCertificateVersion(ctx, "admin", original, 1, quicMaterial("*.jp.example", "another.example")); !errors.Is(err, proxy.CertPresetDomains) {
		t.Fatal("renewal bypassed domain scope", err)
	}
	detail, err := s.ProtocolPreset(ctx, "admin", preset.ID)
	if err != nil {
		t.Fatal(err)
	}
	edit := proxy.PresetEdit{Config: detail.Config, BaseDigest: detail.Digest}
	for _, id := range []string{"", create("Unrelated", "elsewhere.example"), create("Broader", "jp.example", "*.jp.example", "*.other.example"), create("Deep", "*.edge.jp.example")} {
		edit.Config.CertificateID = id
		edit.Config.CertificateDomains = []string{"*.example", "*.other.example"}
		if _, err = s.PreviewProtocolPreset(ctx, "admin", preset.ID, edit); !errors.Is(err, proxy.CertPresetDomains) {
			t.Fatal("allowed unrelated or cleared default certificate", id, err)
		}
	}
	onlyEdge := create("Edge", "edge.jp.example")
	onlyRoot := create("Root", "jp.example")
	svc := proxy.Service{ID: "quic", Name: "edge", Enabled: true, ListenHost: "::", PresetID: preset.ID, Protocol: "hysteria2", ListenPort: 4242, CertificateSource: "panel", CertificateID: onlyEdge, ServerName: "edge.jp.example"}
	if _, err = proxy.New(s).SaveDraft(ctx, "admin", "sing", proxy.Draft{Services: []proxy.Service{svc}}); !errors.Is(err, proxy.CertPresetBinding) {
		t.Fatal("bypassed bound certificate", err)
	}
	svc.CertificateID = original
	draft := saveEngine(t, s, "sing", proxy.Draft{Services: []proxy.Service{svc}})
	if _, err = s.reviewedAction(ctx, "admin", "sing", proxy.Action{Operation: "engine.apply", DraftVersion: draft.Version, Confirm: true, IdempotencyKey: "quic-apply"}); err != nil {
		t.Fatal(err)
	}
	draft.Services[0].ServerName = "jp.example"
	draft = saveEngine(t, s, "sing", draft)
	// A single-name replacement must cover both the draft and published service.
	for _, id := range []string{onlyRoot, onlyEdge} {
		edit.Config.CertificateID = id
		preview, err := s.PreviewProtocolPreset(ctx, "admin", preset.ID, edit)
		if err != nil || len(preview.Impacts) != 1 || preview.Impacts[0].Issue != proxy.CertSNIMismatch.Message() || !preview.Impacts[0].BlocksSave {
			t.Fatal(preview, err)
		}
		edit.Confirmation = preview.Confirmation
		if _, err = s.UpdateProtocolPreset(ctx, "admin", preset.ID, edit); !errors.Is(err, proxy.ErrPresetBlocked) {
			t.Fatal("saved replacement missing service domain", err)
		}
	}
	draft.Services[0].ServerName = "edge.jp.example"
	saveEngine(t, s, "sing", draft)
	preview := editPreset(t, s, preset.ID, func(c *proxy.PresetConfig) { c.CertificateID = onlyEdge })
	if len(preview.Config.CertificateDomains) != 1 || preview.Config.CertificateDomains[0] != "edge.jp.example" {
		t.Fatal("scope was not narrowed", preview.Config)
	}
	detail, err = s.ProtocolPreset(ctx, "admin", preset.ID)
	if err != nil {
		t.Fatal(err)
	}
	edit = proxy.PresetEdit{Config: detail.Config, BaseDigest: detail.Digest}
	edit.Config.CertificateID = original
	if _, err = s.PreviewProtocolPreset(ctx, "admin", preset.ID, edit); !errors.Is(err, proxy.CertPresetDomains) {
		t.Fatal("single name widened to wildcard", err)
	}
}
