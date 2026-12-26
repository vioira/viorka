package storage

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/subscription"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func hoppingFixture(t *testing.T) (*Store, proxy.Service) {
	t.Helper()
	s := engineFixture(t)
	if _, err := s.db.Exec("UPDATE nodes SET hysteria2_capable=1,certificate_capable=1,hopping_capable=1 WHERE id='node'"); err != nil {
		t.Fatal(err)
	}
	cert := quicCertificate(t, s, "Original", []string{"node"}, "service.example")
	preset, err := s.CreateProtocolPreset(t.Context(), "admin", proxy.PresetConfig{Name: "HY2", Protocol: "hysteria2", Port: 443, Transport: "quic", Security: "tls", CertificateID: cert})
	if err != nil {
		t.Fatal(err)
	}
	return s, proxy.Service{ID: "hy", Name: "Hy2", Protocol: "hysteria2", PresetID: preset.ID, Enabled: true, ListenHost: "0.0.0.0", ListenPort: 443, ServerName: "service.example", CertificateID: cert, CertificateSource: "panel", PublicHost: "edge.example", PublicPort: 443, HoppingPorts: "20000-30000,40000", HopInterval: 30}
}

func TestHoppingPublishAndInterval(t *testing.T) {
	for _, engine := range []string{"sing", "xray"} {
		t.Run(engine, func(t *testing.T) {
			s, svc := hoppingFixture(t)
			ctx := t.Context()
			draft := proxy.Draft{Services: []proxy.Service{svc}}
			if _, err := s.db.Exec("UPDATE nodes SET hopping_capable=0"); err != nil {
				t.Fatal(err)
			}
			if _, err := s.SaveEngineDraft(ctx, "admin", engine, draft); !errors.Is(err, proxy.ErrHoppingUnavailable) {
				t.Fatal("missing capability", err)
			}
			if _, err := s.db.Exec("UPDATE nodes SET hopping_capable=1"); err != nil {
				t.Fatal(err)
			}
			draft = saveEngine(t, s, engine, draft)
			doApply := func(key string) string {
				t.Helper()
				task, err := s.reviewedAction(ctx, "admin", engine, proxy.Action{Operation: "engine.apply", Confirm: true, DraftVersion: draft.Version, IdempotencyKey: key})
				if err != nil {
					t.Fatal(err)
				}
				return task.ID
			}
			id := doApply("hop-first")
			stageQUICCertificate(t, s, svc.CertificateID)
			caps := []string{v1.EngineCapability, v1.Hysteria2Capability}
			if d, err := s.ClaimEngineCapabilities(ctx, "node", caps, true); err != nil || d != nil {
				t.Fatal("dispatched to incompatible session", err)
			}
			caps = append(caps, v1.Hysteria2HoppingCapability)
			claim := func(task string) *v1.TaskDispatch {
				t.Helper()
				d, err := s.ClaimEngineCapabilities(ctx, "node", caps, true)
				if err != nil || d == nil || d.TaskID != task || d.Engine.Validate("engine.apply") != nil {
					t.Fatal("missing typed dispatch", err)
				}
				return d
			}
			d := claim(id)
			if d.Engine.Services[0].HoppingPorts != svc.HoppingPorts {
				t.Fatal("missing ports")
			}
			if links, _ := s.EngineConnections(ctx, "admin", engine); len(links) != 0 {
				t.Fatal("exported before confirmation")
			}
			replyEngine(t, s, d, "running")
			inspectQUICCertificate(t, s, d, svc.ID)
			assertInterval := func(want int) {
				t.Helper()
				links, err := s.EngineConnections(ctx, "admin", engine)
				if err != nil || len(links) != 1 || !strings.Contains(links[0].URL, "edge.example:443?") || !strings.Contains(links[0].HoppingURL, "edge.example:20000-30000,40000?") {
					t.Fatal("invalid connection links", err)
				}
				_, n, err := subscriptionConnection(subscriptionEngine{ID: engine, NodeID: "node"}, links[0])
				if err != nil || n.HopInterval != want || n.HoppingPorts != svc.HoppingPorts || n.Port != 443 {
					t.Fatal("wrong subscription metadata", err)
				}
				if _, _, err = subscription.Render(subscription.SingBox, 7890, []subscription.ClientNode{n}); err != nil {
					t.Fatal(err)
				}
				backups, err := s.EngineEndpointBackups(ctx, "node")
				if err != nil || len(backups) != 1 || !backups[0].Matches(engine, *d.Engine) || backups[0].Endpoints[0].HopInterval != uint64(want) {
					t.Fatal("backup drift", err)
				}
			}
			assertInterval(30)
			draft = engineAt(t, s, engine).Draft
			draft.Services[0].HopInterval = 55
			draft = saveEngine(t, s, engine, draft)
			assertInterval(30)
			if doApply("hop-interval") != "" {
				t.Fatal("metadata-only change restarted engine")
			}
			assertInterval(55)
			tx, err := s.db.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			if err = s.archiveEngineMetadata(ctx, tx, "node"); err != nil {
				t.Fatal(err)
			}
			restored := proxy.Draft{Services: []proxy.Service{{ID: svc.ID}}}
			found, err := s.restoreEngineMetadata(ctx, tx, engine, *d.Engine, &restored)
			if err != nil || !found || restored.Services[0].HoppingPorts != svc.HoppingPorts || restored.Services[0].HopInterval != 55 {
				t.Fatal("lost metadata during recovery", found, err)
			}
			if err = tx.Rollback(); err != nil {
				t.Fatal(err)
			}
			draft.Services[0].PublicHost = "changed.example"
			draft = saveEngine(t, s, engine, draft)
			if doApply("hop-host") != "" {
				t.Fatal("host-only change dispatched an engine apply")
			}
			var oldRanges int
			if err = s.db.QueryRow("SELECT count(*) FROM engine_hopping_reservations WHERE public_host='edge.example'").Scan(&oldRanges); err != nil || oldRanges != 0 {
				t.Fatal("old public range leaked", oldRanges, err)
			}
			draft.Services[0].HoppingPorts = ""
			draft.Services[0].HopInterval = 0
			draft = saveEngine(t, s, engine, draft)
			if _, err := s.db.Exec("UPDATE nodes SET hopping_capable=0"); err != nil {
				t.Fatal(err)
			}
			if _, err := s.reviewedAction(ctx, "admin", engine, proxy.Action{Operation: "engine.apply", Confirm: true, DraftVersion: draft.Version, IdempotencyKey: "old-agent"}); !errors.Is(err, proxy.ErrHoppingUnavailable) {
				t.Fatal("incompatible removal accepted", err)
			}
			if _, err := s.db.Exec("UPDATE nodes SET hopping_capable=1"); err != nil {
				t.Fatal(err)
			}
			remove := doApply("hop-disable")
			if sent, err := s.ClaimEngineCapabilities(ctx, "node", caps[:2], true); err != nil || sent != nil {
				t.Fatal("removal sent to old Agent", err)
			}
			next := claim(remove)
			var count int
			reserved := func() int {
				t.Helper()
				if err := s.db.QueryRow("SELECT count(*) FROM engine_hopping_reservations WHERE engine_id=?", engine).Scan(&count); err != nil {
					t.Fatal(err)
				}
				return count
			}
			if reserved() != 2 || next.Engine.UsesHopping() {
				t.Fatal("old ranges not retained during removal")
			}
			replyEngine(t, s, next, "running")
			if reserved() != 0 {
				t.Fatal("range leak")
			}
			links, err := s.EngineConnections(ctx, "admin", engine)
			if err != nil || len(links) != 1 || links[0].HoppingURL != "" {
				t.Fatal("single port not restored", err)
			}
		})
	}
}

func TestHoppingReservationConflicts(t *testing.T) {
	ctx := t.Context()
	s, svc := hoppingFixture(t)
	svc.Enabled = false
	saveEngine(t, s, "sing", proxy.Draft{Services: []proxy.Service{svc}})
	for _, tc := range []struct {
		host           string
		listen, public int
		ports          string
	}{
		{"other.example", 20000, 8443, ""},
		{"EDGE.example", 8443, 30000, ""},
		{"other.example", 8443, 8443, "19999-20001"},
		{"edge.example", 8443, 9443, "40000-40500"},
	} {
		other := svc
		other.ID, other.PublicHost, other.ListenPort, other.PublicPort = "other", tc.host, tc.listen, tc.public
		other.PortOverride = &tc.listen
		other.HoppingPorts = tc.ports
		if tc.ports == "" {
			other.HopInterval = 0
		}
		if _, err := s.SaveEngineDraft(ctx, "admin", "xray", proxy.Draft{Services: []proxy.Service{other}}); !errors.Is(err, proxy.ErrConflict) {
			t.Fatalf("conflict accepted %+v: %v", tc, err)
		}
	}
	saveEngine(t, s, "xray", proxy.Draft{Services: []proxy.Service{sampleService("tcp", 20000)}})
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	path := relayPath{RelayPath: proxy.RelayPath{LandingProtocol: "hysteria2", RelayEdit: proxy.RelayEdit{Public: proxy.Endpoint{Host: svc.PublicHost, Port: 40000}, Listen: proxy.Endpoint{Host: "10.0.0.2", Port: 8443}}}}
	if err = relayMapping(ctx, tx, "route", "node", path); !errors.Is(err, proxy.ErrConflict) {
		t.Fatal("relay claimed jumping port", err)
	}
	path.Public.Port = 8443
	path.Listen.Port = 30000
	if err = relayMapping(ctx, tx, "route", "node", path); !errors.Is(err, proxy.ErrConflict) {
		t.Fatal("relay bound jumping port", err)
	}
}

func TestHoppingNATMapping(t *testing.T) {
	ctx := t.Context()
	s, svc := hoppingFixture(t)
	if _, err := s.db.Exec("UPDATE nodes SET kind='nat' WHERE id='node'"); err != nil {
		t.Fatal(err)
	}
	svc.PublicPort, svc.HoppingPorts = 10443, "20000-20003"
	draft := proxy.Draft{Services: []proxy.Service{svc}}
	alloc := proxy.PortMappingRange{PortMapping: proxy.PortMapping{PublicHost: svc.PublicHost, PrivateHost: "10.0.0.2", PrivatePort: 443, PublicPort: 10443, State: "assigned", Owner: "provider", Transport: "udp"}, Count: 1}
	if _, err := s.SavePortAllocations(ctx, "admin", "node", "", alloc); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveEngineDraft(ctx, "admin", "sing", draft); !errors.Is(err, proxy.ErrHoppingMapping) {
		t.Fatal("unassigned public ports accepted", err)
	}
	alloc.PublicPort, alloc.PrivatePort, alloc.Count = 20000, 30000, 4
	items, err := s.SavePortAllocations(ctx, "admin", "node", "", alloc)
	if err != nil {
		t.Fatal(err)
	}
	draft = saveEngine(t, s, "sing", draft)
	if err = s.DeletePortAllocation(ctx, "admin", "node", items[2].ID); !errors.Is(err, proxy.ErrHoppingMapping) {
		t.Fatal("removed occupied mapping", err)
	}
	page, err := s.PortAllocations(ctx, "admin", "node", 0, 50, true)
	if err != nil || page.Total != 0 {
		t.Fatal("reserved ports still available", err)
	}
	if _, err = s.reviewedAction(ctx, "admin", "sing", proxy.Action{Operation: "engine.apply", Confirm: true, DraftVersion: draft.Version, IdempotencyKey: "nat-hop"}); err != nil {
		t.Fatal(err)
	}
	stageQUICCertificate(t, s, svc.CertificateID)
	d, err := s.ClaimEngineCapabilities(ctx, "node", []string{v1.EngineCapability, v1.Hysteria2Capability, v1.Hysteria2HoppingCapability}, true)
	if err != nil || d == nil || d.Engine.Services[0].HoppingPorts != "30000-30003" {
		t.Fatal("wrong NAT translation", err)
	}
	replyEngine(t, s, d, "running")
	links, err := s.EngineConnections(ctx, "admin", "sing")
	if err != nil || len(links) != 1 || !strings.Contains(links[0].HoppingURL, ":20000-20003?") {
		t.Fatal("private ports leaked or unavailable", err)
	}
}

func TestHoppingSnapshot(t *testing.T) {
	ctx := t.Context()
	s, svc := hoppingFixture(t)
	saveEngine(t, s, "sing", proxy.Draft{Services: []proxy.Service{svc}})
	path := filepath.Join(t.TempDir(), "snapshot.db")
	if err := s.Backup(ctx, path); err != nil {
		t.Fatal(err)
	}
	if err := ValidateSnapshot(ctx, path); err != nil {
		t.Fatal(err)
	}
	db, err := snapshotDB(path, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.ExecContext(ctx, "DELETE FROM engine_hopping_reservations WHERE public_start=40000"); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	if err = ValidateSnapshot(ctx, path); !errors.Is(err, proxy.ErrHoppingMapping) {
		t.Fatal("missing reservation accepted", err)
	}
}

func TestHoppingSharedEndpoint(t *testing.T) {
	ctx := t.Context()
	s, svc := hoppingFixture(t)
	if _, err := s.db.Exec("UPDATE nodes SET singbox_users_capable=1 WHERE id='node'"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE engines SET singbox_metering=1 WHERE id='sing'"); err != nil {
		t.Fatal(err)
	}
	svc.SharedUsers = true
	draft := saveEngine(t, s, "sing", proxy.Draft{Services: []proxy.Service{svc}})
	if _, err := s.reviewedAction(ctx, "admin", "sing", proxy.Action{Operation: "engine.apply", Confirm: true, DraftVersion: draft.Version, IdempotencyKey: "shared-hopping"}); err != nil {
		t.Fatal(err)
	}
	stageQUICCertificate(t, s, svc.CertificateID)
	caps := []string{v1.EngineCapability, v1.EngineSingboxUserCapability, v1.Hysteria2Capability, v1.Hysteria2HoppingCapability}
	d, err := s.ClaimEngineCapabilities(ctx, "node", caps, true)
	if err != nil || d == nil || !d.Engine.SingboxMetering || !d.Engine.Services[0].SharedUsers || d.Engine.Services[0].Password != "" {
		t.Fatal("incorrect shared base", err)
	}
	replyEngine(t, s, d, "running")
	inspectQUICCertificate(t, s, d, svc.ID)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	ep, err := s.sharedEndpointTx(ctx, tx, subscriptionEngine{ID: "sing", NodeID: "node", Name: "sing-box", Version: d.Engine.Version}, svc.ID)
	if err != nil || ep == nil {
		t.Fatal("missing shared endpoint", err)
	}
	if ep.view.Status != "available" || ep.node.HoppingPorts != svc.HoppingPorts || ep.node.HopInterval != svc.HopInterval || ep.node.Password != "" {
		t.Fatal("wrong shared export", ep.view.Reason)
	}
}

func TestHoppingRetainsAppliedPublicPort(t *testing.T) {
	ctx := t.Context()
	s, svc := hoppingFixture(t)
	fixed := svc
	fixed.HoppingPorts, fixed.HopInterval, fixed.PublicPort = "", 0, 20000
	draft := saveEngine(t, s, "sing", proxy.Draft{Services: []proxy.Service{fixed}})
	apply := func(key string) *v1.TaskDispatch {
		t.Helper()
		if _, err := s.reviewedAction(ctx, "admin", "sing", proxy.Action{Operation: "engine.apply", Confirm: true, DraftVersion: draft.Version, IdempotencyKey: key}); err != nil {
			t.Fatal(err)
		}
		if key == "fixed" {
			stageQUICCertificate(t, s, svc.CertificateID)
		}
		d, err := s.ClaimEngineCapabilities(ctx, "node", []string{v1.EngineCapability, v1.Hysteria2Capability, v1.Hysteria2HoppingCapability}, true)
		if err != nil || d == nil {
			t.Fatal(err)
		}
		return d
	}
	first := apply("fixed")
	replyEngine(t, s, first, "running")
	inspectQUICCertificate(t, s, first, fixed.ID)
	draft = engineAt(t, s, "sing").Draft
	nextPort := 8443
	draft.Services[0].PortOverride = &nextPort
	draft.Services[0].ListenPort = nextPort
	draft.Services[0].PublicPort = nextPort
	draft = saveEngine(t, s, "sing", draft)
	next := apply("move-fixed")
	svc.ID = "range"
	svc.PublicPort = 9443
	svc.ListenPort = 9443
	svc.PortOverride = &svc.ListenPort
	candidate := proxy.Draft{Services: []proxy.Service{svc}}
	if _, err := s.SaveEngineDraft(ctx, "admin", "xray", candidate); !errors.Is(err, proxy.ErrConflict) {
		t.Fatal("range covered still-applied fixed endpoint", err)
	}
	replyEngine(t, s, next, "running")
	saveEngine(t, s, "xray", candidate)
}
