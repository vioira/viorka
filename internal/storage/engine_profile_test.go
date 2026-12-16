package storage

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestEngineProfileSession(t *testing.T) {
	ctx := t.Context()
	s := engineFixture(t)
	hello := v1.Hello{OS: "linux", Arch: "arm64"}
	connect := func(caps ...string) {
		t.Helper()
		hello.Capabilities = caps
		if err := s.Online(ctx, "other", hello); err != nil {
			t.Fatal(err)
		}
	}
	check := func(profile string, capable *bool) {
		t.Helper()
		n, err := s.Node(ctx, "other")
		if err != nil || n.EngineProfile != profile || (n.EngineCapable == nil) != (capable == nil) || capable != nil && *capable != *n.EngineCapable {
			t.Fatalf("scope %+v, %v", n, err)
		}
	}
	full, unsupported := true, false
	connect(v1.EngineCapability)
	check("", &full)
	a := proxy.Action{Operation: "engine.install", Confirm: true, IdempotencyKey: "intent"}
	task, err := s.InstallEngine(ctx, "admin", "other", "xray", a)
	if err != nil {
		t.Fatal(err)
	}
	connect(v1.EngineCapability, "engine.profile.realm.v1")
	check("realm", &full)
	retry, err := s.InstallEngine(ctx, "admin", "other", "xray", a)
	if err != nil || retry.ID != task.ID || retry.State != "queued" || retry.BlockedReason != "engine_profile_mismatch" || retry.Attempt != 0 {
		t.Fatal(retry, err)
	}
	for _, caps := range [][]string{hello.Capabilities, {v1.EngineCapability}} {
		if d, err := s.ClaimEngineCapabilities(ctx, "other", caps, false); d != nil || err != nil {
			t.Fatal(d, err)
		}
	}
	a.IdempotencyKey = "new-intent"
	if _, err := s.InstallEngine(ctx, "admin", "other", "sing-box", a); !errors.Is(err, proxy.EngineProfileMismatch("realm")) {
		t.Fatal(err)
	}
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM engines WHERE node_id='other'").Scan(&count); err != nil || count != 1 {
		t.Fatal("incompatible request left engine metadata", count, err)
	}
	if err := s.ManagementDisconnected(ctx, "other"); err != nil {
		t.Fatal(err)
	}
	check("", nil)
	if queued, err := s.Task(ctx, task.ID); err != nil || queued.BlockedReason != "" || queued.Attempt != 0 {
		t.Fatal("stale session restriction", queued, err)
	}
	if _, err := s.InstallEngine(ctx, "admin", "other", "realm", a); !errors.Is(err, proxy.ErrUnavailable) {
		t.Fatal(err)
	}
	for _, cap := range []string{v1.TelemetryCapability, "engine.manage.v8"} {
		connect(cap)
		check("", &unsupported)
		queued, err := s.Task(ctx, task.ID)
		if err != nil || queued.BlockedReason != "engine_unavailable" {
			t.Fatal(queued, err)
		}
	}
	connect(v1.EngineCapability, "engine.profile.xray.v1")
	check("xray", &full)
	d, err := s.ClaimEngineCapabilities(ctx, "other", hello.Capabilities, false)
	if err != nil || d == nil || d.TaskID != task.ID || *d.Attempt != 1 {
		t.Fatal(d, err)
	}
	connect(v1.EngineCapability, "engine.profile.sing-box.v1")
	check("sing-box", &full)
	err = s.Online(ctx, "other", v1.Hello{OS: "linux", Arch: "arm64", Capabilities: []string{v1.EngineCapability, "engine.profile.realm.v1", "engine.profile.xray.v1"}})
	if !errors.Is(err, auth.ErrInvalid) {
		t.Fatal(err)
	}
	check("sing-box", &full)
	connect(v1.EngineCapability)
	check("", &full)
}

func TestEngineProfileRestore(t *testing.T) {
	ctx, s := t.Context(), testStore(t)
	if err := s.InitSettings(ctx, "https://panel.test"); err != nil {
		t.Fatal(err)
	}
	metricNode(t, s, "node")
	hello := v1.Hello{OS: "linux", Arch: "amd64", Capabilities: []string{v1.EngineCapability, "engine.profile.realm.v1"}}
	if err := s.Online(ctx, "node", hello); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, "UPDATE nodes SET engine_profile='unsupported' WHERE id='node'"); err == nil {
		t.Fatal("database accepted an invalid engine profile")
	}
	path := filepath.Join(t.TempDir(), "snapshot")
	if err := s.Backup(ctx, path); err != nil {
		t.Fatal(err)
	}
	if err := ValidateBackupSnapshot(ctx, path); err != nil {
		t.Fatal(err)
	}
	if err := PrepareRestoredSnapshot(ctx, path); err != nil {
		t.Fatal(err)
	}
	db, err := snapshotDB(path, true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := s.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	for _, database := range []*sql.DB{s.db, db} {
		var profile string
		var connected bool
		err := database.QueryRowContext(ctx, "SELECT engine_profile,agent_management_connected FROM nodes WHERE id='node'").Scan(&profile, &connected)
		if err != nil || profile != "" || connected {
			t.Fatal("management session survived recovery", profile, connected, err)
		}
	}
}

func TestEngineProfileExpiredQueue(t *testing.T) {
	ctx := t.Context()
	s := engineFixture(t)
	queued, err := s.InstallEngine(ctx, "admin", "other", "xray", proxy.Action{Operation: "engine.install", Confirm: true, IdempotencyKey: "initial"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Online(ctx, "other", v1.Hello{OS: "linux", Arch: "arm64", Capabilities: []string{v1.EngineCapability, "engine.profile.realm.v1"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, "UPDATE tasks SET deadline_at=created_at WHERE id=?", queued.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Expire(ctx); err != nil {
		t.Fatal(err)
	}
	task, err := s.Task(ctx, queued.ID)
	if err != nil || task.State != "failed" || task.Attempt != 0 || task.ErrorCode != "engine_profile_mismatch" {
		t.Fatal(task, err)
	}
}

func TestEngineProfileRelay(t *testing.T) {
	ctx := t.Context()
	s, route, _ := relayFixture(t)
	action := reviewRelay(route, "publish")
	published, err := s.PublishRelay(ctx, "admin", route.ID, action)
	if err != nil {
		t.Fatal(err)
	}
	replyRelay(t, s, published.ID, 1, "running")
	hello := v1.Hello{OS: "linux", Arch: "amd64", Capabilities: []string{v1.EngineCapability, "engine.profile.xray.v1", v1.RelayProbeCapability}}
	if err := s.Online(ctx, "other", hello); err != nil {
		t.Fatal(err)
	}
	if same, err := s.PublishRelay(ctx, "admin", route.ID, action); err != nil || same.ID != published.ID {
		t.Fatal("lost idempotent relay response", same, err)
	}
	other := proxy.EngineProfileMismatch("xray")
	if _, err := s.ProbeRelay(ctx, "admin", route.ID, proxy.RelayAction{Version: 1, RequestKey: "probe"}); !errors.Is(err, other) {
		t.Fatal(err)
	}
	if _, err := s.WithdrawRelay(ctx, "admin", route.ID, proxy.RelayAction{Version: 1, RequestKey: "withdraw"}); !errors.Is(err, other) {
		t.Fatal(err)
	}
	if err := s.RetryEngineSync(ctx, "admin", "realm"); !errors.Is(err, other) {
		t.Fatal(err)
	}
}

func TestEngineProfileMaintenance(t *testing.T) {
	for _, op := range []string{"engine.stop", "engine.uninstall", v1.EngineRecoverOperation, "engine.start", "engine.apply", "engine.inspect", "engine.upgrade"} {
		t.Run(op, func(t *testing.T) {
			s := engineFixture(t)
			ctx := t.Context()
			node := "node"
			if op == v1.EngineRecoverOperation {
				node = "other"
			}
			caps := []string{v1.EngineCapability, v1.EngineRecoveryCapability, "engine.profile.realm.v1"}
			if err := s.Online(ctx, node, v1.Hello{OS: "linux", Arch: "amd64", Capabilities: caps}); err != nil {
				t.Fatal(err)
			}
			if op == v1.EngineRecoverOperation {
				task, err := s.StartManagedRecovery(ctx, "admin", node, "sing-box", "recover")
				if err != nil {
					t.Fatal(err)
				}
				if err := s.ManagementDisconnected(ctx, node); err != nil {
					t.Fatal(err)
				}
				replay, err := s.StartManagedRecovery(ctx, "admin", node, "sing-box", "recover")
				if err != nil || replay.ID != task.ID {
					t.Fatal(replay, err)
				}
				if _, err := s.StartManagedRecovery(ctx, "admin", node, "sing-box", "new"); !errors.Is(err, proxy.ErrRecoveryDisconnected) {
					t.Fatal(err)
				}
				if err := s.Online(ctx, node, v1.Hello{OS: "linux", Arch: "amd64", Capabilities: caps}); err != nil {
					t.Fatal(err)
				}
				d, err := s.Claim(ctx, node)
				if err != nil || d == nil || d.TaskID != task.ID || d.Operation != op {
					t.Fatal(d, err)
				}
				return
			}
			task, err := s.EngineAction(ctx, "admin", "sing", proxy.Action{Operation: op, Confirm: true, IdempotencyKey: "op"})
			if op != "engine.stop" && op != "engine.uninstall" {
				if !errors.Is(err, proxy.EngineProfileMismatch("realm")) {
					t.Fatal(err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			d, err := s.ClaimEngineCapabilities(ctx, node, caps, false)
			if err != nil || d == nil || d.TaskID != task.ID || d.Operation != op {
				t.Fatal(d, err)
			}
		})
	}
}
