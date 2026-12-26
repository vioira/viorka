package storage

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/subscription"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestHysteria2OptionsLifecycle(t *testing.T) {
	for _, test := range []struct {
		engine string
		shared bool
	}{{"sing", false}, {"xray", false}, {"sing", true}} {
		name := test.engine
		if test.shared {
			name += "-shared"
		}
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			s, svc := hoppingFixture(t)
			svc.Masquerade, svc.MasqueradeTitle, svc.MasqueradeBody, svc.Obfs = "static", "Example", "Public\npage", "salamander"
			draft := proxy.Draft{Services: []proxy.Service{svc}}
			if _, err := s.SaveEngineDraft(ctx, "admin", test.engine, draft); !errors.Is(err, proxy.ErrHysteria2OptionsUnavailable) {
				t.Fatal("old Agent accepted options", err)
			}
			if _, err := s.db.Exec("UPDATE nodes SET hysteria2_options_capable=1,singbox_users_capable=1 WHERE id='node'"); err != nil {
				t.Fatal(err)
			}
			caps := []string{v1.EngineCapability, v1.Hysteria2Capability, v1.Hysteria2HoppingCapability}
			if test.shared {
				if _, err := s.db.Exec("UPDATE engines SET singbox_metering=1 WHERE id='sing'"); err != nil {
					t.Fatal(err)
				}
				draft.Services[0].SharedUsers = true
				caps = append(caps, v1.EngineSingboxUserCapability)
			}
			apply := func(key string) *v1.EngineService {
				t.Helper()
				draft = saveEngine(t, s, test.engine, draft)
				task, err := s.reviewedAction(ctx, "admin", test.engine, proxy.Action{Operation: "engine.apply", Confirm: true, DraftVersion: draft.Version, IdempotencyKey: "hy-options-" + key})
				if err != nil || task.ID == "" {
					t.Fatal("apply", key, err)
				}
				if key == "first" {
					stageQUICCertificate(t, s, svc.CertificateID)
				}
				if draft.Services[0].Obfs != "" || draft.Services[0].Masquerade != "" {
					if d, err := s.ClaimEngineCapabilities(ctx, "node", caps, true); err != nil || d != nil {
						t.Fatal("dispatched to an incompatible session", err)
					}
				}
				d, err := s.ClaimEngineCapabilities(ctx, "node", append(caps, v1.Hysteria2OptionsCapability), true)
				if err != nil || d == nil || d.TaskID != task.ID || d.Engine.Validate("engine.apply") != nil {
					t.Fatal("missing typed dispatch", key, err)
				}
				wire := d.Engine.Services[0]
				if test.shared != (wire.Password == "") {
					t.Fatal("wrong credential mode")
				}
				if wire.Obfs != "" {
					if !v1.ValidHysteria2ObfsPassword(wire.ObfsPassword) || wire.ObfsPassword == wire.Password {
						t.Fatal("per-service secret missing")
					}
					raw, err := json.Marshal([]any{task, engineAt(t, s, test.engine), draft})
					if err != nil || strings.Contains(string(raw), wire.ObfsPassword) || strings.Contains(string(raw), "obfs_password") {
						t.Fatal("secret in ordinary response", err)
					}
					var snapshot, command, credentials string
					if err := s.db.QueryRow("SELECT public_snapshot,command_encrypted,credential_encrypted FROM engine_targets WHERE engine_id=?", test.engine).Scan(&snapshot, &command, &credentials); err != nil {
						t.Fatal(err)
					}
					if strings.Contains(snapshot+command+credentials, wire.ObfsPassword) || strings.Contains(snapshot, "obfs_password") {
						t.Fatal("secret outside encrypted target")
					}
				}
				replyEngine(t, s, d, "running")
				inspectQUICCertificate(t, s, d, svc.ID)
				draft = engineAt(t, s, test.engine).Draft
				got, cred := observedService(wire)
				if got.Masquerade != wire.Masquerade || got.MasqueradeURL != wire.MasqueradeUrl || got.MasqueradeBody != wire.MasqueradeBody || got.Obfs != wire.Obfs || cred.ObfsPassword != wire.ObfsPassword {
					t.Fatal("recovery lost options")
				}
				if test.shared {
					tx, err := s.db.BeginTx(ctx, nil)
					if err != nil {
						t.Fatal(err)
					}
					defer tx.Rollback()
					ep, err := s.sharedEndpointTx(ctx, tx, subscriptionEngine{ID: "sing", NodeID: "node", Name: "sing-box", Version: d.Engine.Version}, svc.ID)
					if err != nil || ep == nil || ep.view.Status != "available" || ep.node.Password != "" || ep.node.ObfsPassword != wire.ObfsPassword {
						t.Fatal("incorrect shared endpoint", err)
					}
				} else {
					links, err := s.EngineConnections(ctx, "admin", test.engine)
					if err != nil || len(links) != 1 {
						t.Fatal("unavailable links", err)
					}
					for _, link := range []string{links[0].URL, links[0].HoppingURL} {
						n, err := subscription.ParseClientLink(link)
						if err != nil || n.ObfsPassword != wire.ObfsPassword || n.Password != wire.Password || strings.Contains(link, "masquerade") {
							t.Fatal("incorrect connection details", err)
						}
					}
				}
				return wire
			}
			one := apply("first")
			if one.Masquerade != "static" || one.MasqueradeTitle != svc.MasqueradeTitle || one.MasqueradeBody != svc.MasqueradeBody || one.Obfs != "salamander" {
				t.Fatal("missing static settings")
			}
			v := &draft.Services[0]
			v.Masquerade, v.MasqueradeURL, v.MasqueradeTitle, v.MasqueradeBody = "proxy", "https://www.example.com", "", ""
			two := apply("edit")
			if two.Masquerade != "proxy" || two.MasqueradeUrl != "https://www.example.com" || two.ObfsPassword != one.ObfsPassword || two.Password != one.Password {
				t.Fatal("edit changed credentials or lost proxy")
			}
			v = &draft.Services[0]
			v.Obfs, v.Masquerade, v.MasqueradeURL = "", "", ""
			off := apply("off")
			if off.Obfs != "" || off.ObfsPassword != "" || off.Masquerade != "" || off.MasqueradeUrl != "" || off.Password != one.Password {
				t.Fatal("stale options after disable")
			}
			draft.Services[0].Obfs = "salamander"
			on := apply("again")
			if on.Obfs == "" || on.ObfsPassword == one.ObfsPassword || on.Password != one.Password {
				t.Fatal("re-enabled obfuscation reused retired credentials")
			}
		})
	}
}

func TestHysteria2OptionsSnapshotAndDowngrade(t *testing.T) {
	ctx := t.Context()
	s, svc := hoppingFixture(t)
	svc.HoppingPorts, svc.HopInterval = "", 0
	svc.Masquerade, svc.MasqueradeURL = "proxy", "https://www.example.com"
	caps := []string{v1.EngineCapability, v1.Hysteria2Capability, v1.CertificateCapability}
	connect := func(options bool) {
		t.Helper()
		hello := v1.Hello{OS: "linux", Arch: "amd64", Capabilities: caps}
		if options {
			hello.Capabilities = append(caps, v1.Hysteria2OptionsCapability)
		}
		if err := s.Online(ctx, "node", hello); err != nil {
			t.Fatal(err)
		}
		if engineAt(t, s, "sing").Hysteria2OptionsCapable != options {
			t.Fatal("stale capability")
		}
	}
	for _, missing := range []string{v1.CertificateCapability, v1.Hysteria2Capability} {
		hello := v1.Hello{OS: "linux", Arch: "amd64", Capabilities: []string{v1.Hysteria2OptionsCapability}}
		for _, cap := range caps {
			if cap != missing {
				hello.Capabilities = append(hello.Capabilities, cap)
			}
		}
		if err := s.Online(ctx, "node", hello); err != nil || engineAt(t, s, "sing").Hysteria2OptionsCapable {
			t.Fatal("incomplete supporting capabilities", missing, err)
		}
	}
	connect(true)
	d := saveEngine(t, s, "sing", proxy.Draft{Services: []proxy.Service{svc}})
	if _, err := s.reviewedAction(ctx, "admin", "sing", proxy.Action{Operation: "engine.apply", DraftVersion: d.Version, IdempotencyKey: "publish-page", Confirm: true}); err != nil {
		t.Fatal(err)
	}
	stageQUICCertificate(t, s, svc.CertificateID)
	dispatch, err := s.ClaimEngineCapabilities(ctx, "node", append(caps, v1.Hysteria2OptionsCapability), true)
	if err != nil || dispatch == nil || dispatch.Engine.Services[0].ObfsPassword != "" {
		t.Fatal("missing proxy-only command", err)
	}
	replyEngine(t, s, dispatch, "running")
	inspectQUICCertificate(t, s, dispatch, svc.ID)
	path := filepath.Join(t.TempDir(), "options.db")
	if err = s.Backup(ctx, path); err != nil {
		t.Fatal(err)
	}
	if err = ValidateSnapshot(ctx, path); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, mutation string
	}{
		{"missing_flag", `UPDATE engine_targets SET requires_hysteria2_options=0 WHERE engine_id='sing'`},
		{"draft_secret", `UPDATE engine_drafts SET services_json=json_set(services_json,'$[0].obfs_password','unexpected') WHERE engine_id='sing'`},
		{"target_secret", `UPDATE engine_targets SET public_snapshot=json_set(public_snapshot,'$.services[0].obfs_password','unexpected') WHERE engine_id='sing'`},
		{"operation_secret", `UPDATE engine_operations SET public_snapshot=json_set(public_snapshot,'$.services[0].obfs_password','unexpected') WHERE engine_id='sing' AND operation='engine.apply'`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			copyPath := filepath.Join(t.TempDir(), "tampered.db")
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(copyPath, data, 0600); err != nil {
				t.Fatal(err)
			}
			db, err := snapshotDB(copyPath, false)
			if err != nil {
				t.Fatal(err)
			}
			_, err = db.ExecContext(ctx, tc.mutation)
			if closeErr := db.Close(); err != nil || closeErr != nil {
				t.Fatal(err, closeErr)
			}
			if err = ValidateSnapshot(ctx, copyPath); !errors.Is(err, proxy.ErrHysteria2OptionsInvalid) {
				t.Fatal("invalid snapshot accepted", err)
			}
		})
	}
	connect(false)
	if _, err = s.EngineAction(ctx, "admin", "sing", proxy.Action{Operation: "engine.start", IdempotencyKey: "old-start", Confirm: true}); !errors.Is(err, proxy.ErrHysteria2OptionsUnavailable) {
		t.Fatal("old agent start", err)
	}
	connect(true)
	if _, err = s.EngineAction(ctx, "admin", "sing", proxy.Action{Operation: "engine.start", IdempotencyKey: "new-start", Confirm: true}); err != nil {
		t.Fatal(err)
	}
	if d, err := s.ClaimEngineCapabilities(ctx, "node", caps, true); err != nil || d != nil {
		t.Fatal("start dispatched to incompatible session", err)
	}
	if d, err := s.ClaimEngineCapabilities(ctx, "node", append(caps, v1.Hysteria2OptionsCapability), false); err != nil || d != nil {
		t.Fatal("start dispatched without certificate support", err)
	}
	if d, err := s.ClaimEngineCapabilities(ctx, "node", append(caps, v1.Hysteria2OptionsCapability), true); err != nil || d == nil || d.Operation != "engine.start" {
		t.Fatal("start blocked", err)
	}
}

func TestHysteria2OptionsRejectOversizedRecovery(t *testing.T) {
	ctx := t.Context()
	s, svc := hoppingFixture(t)
	if _, err := s.db.Exec("UPDATE nodes SET hysteria2_options_capable=1 WHERE id='node'"); err != nil {
		t.Fatal(err)
	}
	svc.HoppingPorts, svc.HopInterval = "", 0
	svc.Masquerade, svc.MasqueradeBody = "static", strings.Repeat("<", 400)
	d := proxy.Draft{}
	for i := 0; i < 20; i++ {
		svc.ListenPort, svc.PublicPort = 5000+i, 5000+i
		port := svc.ListenPort
		svc.PortOverride = &port
		svc.Name, svc.ID = "HY"+strconv.Itoa(i), "hy"+strconv.Itoa(i)
		d.Services = append(d.Services, svc)
	}
	d = saveEngine(t, s, "sing", d)
	if _, err := s.reviewedAction(ctx, "admin", "sing", proxy.Action{Operation: "engine.apply", DraftVersion: d.Version, IdempotencyKey: "large-pages", Confirm: true}); !errors.Is(err, proxy.ErrHysteria2OptionsTooLarge) {
		t.Fatal("oversized recovery accepted", err)
	}
}

func TestHysteria2RecoveryChanges(t *testing.T) {
	service := v1.EngineService{ID: "hy", Protocol: "hysteria2", Masquerade: "static", MasqueradeTitle: "Welcome", MasqueradeBody: "Hello", Obfs: "salamander", ObfsPassword: strings.Repeat("a", 64)}
	observed := service
	observed.ObfsPassword = strings.Repeat("b", 64)
	before := v1.EngineCommand{Services: []*v1.EngineService{&service}}
	after := v1.EngineCommand{Services: []*v1.EngineService{&observed}}
	changes := recoveryChanges(before, after)
	if len(changes) != 1 || changes[0].Field != "混淆密码" || changes[0].Before != "已隐藏" || changes[0].After != "已变化（值已隐藏）" {
		t.Fatal("credential change not redacted")
	}
	observed.Masquerade, observed.MasqueradeUrl, observed.MasqueradeTitle, observed.MasqueradeBody = "proxy", "https://www.example.com", "", ""
	observed.Obfs, observed.ObfsPassword = "", ""
	changes = recoveryChanges(before, after)
	raw, err := json.Marshal(changes)
	if err != nil || strings.Contains(string(raw), service.ObfsPassword) || !strings.Contains(string(raw), observed.MasqueradeUrl) || len(changes) != 6 {
		t.Fatal("incomplete or unsafe recovery preview", err)
	}
}
