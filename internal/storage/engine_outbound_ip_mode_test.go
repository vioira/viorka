package storage

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/realtime"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func connectOutboundMode(t *testing.T, s *Store, capable bool) {
	t.Helper()
	caps := []string{v1.EngineCapability}
	if capable {
		caps = append(caps, v1.EngineOutboundIPModeCapability)
	}
	if err := s.Online(t.Context(), "node", v1.Hello{OS: "linux", Arch: "amd64", Capabilities: caps}); err != nil {
		t.Fatal(err)
	}
}

func claimOutboundMode(t *testing.T, s *Store, want bool) *v1.TaskDispatch {
	t.Helper()
	dispatch, err := s.ClaimEngineCapabilities(t.Context(), "node", []string{v1.EngineCapability, v1.EngineOutboundIPModeCapability}, false)
	if err != nil || (dispatch != nil) != want {
		t.Fatalf("expected dispatch=%t: %v", want, err)
	}
	if want && dispatch.Engine.OutboundIpMode != v1.OutboundIPv4Only {
		t.Fatal("IPv4 restriction missing from command")
	}
	return dispatch
}

func TestEngineOutboundIPMode(t *testing.T) {
	for _, id := range []string{"sing", "xray"} {
		t.Run(id, func(t *testing.T) {
			ctx, s := t.Context(), engineFixture(t)
			svc := sampleService("service", 8443)
			svc.ListenHost = "::"
			draft := proxy.Draft{Services: []proxy.Service{svc}, OutboundIPMode: v1.OutboundIPv4Only}
			if _, err := s.SaveEngineDraft(ctx, "admin", id, draft); !errors.Is(err, proxy.ErrOutboundIPModeUnavailable) {
				t.Fatal("legacy Agent accepted IPv4-only draft", err)
			}
			connectOutboundMode(t, s, true)
			draft = saveEngine(t, s, id, draft)
			// A legacy editor may send only services when saving unrelated edits.
			draft = saveEngine(t, s, id, proxy.Draft{Version: draft.Version, Services: draft.Services})
			if draft.OutboundIPMode != v1.OutboundIPv4Only {
				t.Fatal("legacy save removed the restriction")
			}
			apply := proxy.Action{Operation: "engine.apply", DraftVersion: draft.Version, IdempotencyKey: "restrict", Confirm: true}
			connectOutboundMode(t, s, false)
			if _, err := s.reviewedAction(ctx, "admin", id, apply); !errors.Is(err, proxy.ErrOutboundIPModeUnavailable) {
				t.Fatal("legacy Agent accepted restricted publication", err)
			}
			connectOutboundMode(t, s, true)
			if _, err := s.reviewedAction(ctx, "admin", id, apply); err != nil {
				t.Fatal(err)
			}
			if d, err := s.ClaimEngineCapabilities(ctx, "node", []string{v1.EngineCapability}, false); err != nil || d != nil {
				t.Fatal("restricted command reached a legacy session", err)
			}
			connectOutboundMode(t, s, false)
			claimOutboundMode(t, s, false)
			connectOutboundMode(t, s, true)
			first := claimOutboundMode(t, s, true)
			if first.Engine.Services[0].ListenHost != "::" {
				t.Fatal("outbound setting changed the listener")
			}
			replyEngine(t, s, first, "running")
			e := engineAt(t, s, id)
			if !e.OutboundIPModeCapable || e.Draft.OutboundIPMode != v1.OutboundIPv4Only || e.PublishedDraft == nil || e.PublishedDraft.OutboundIPMode != v1.OutboundIPv4Only {
				t.Fatal("missing mode or capability after confirmation")
			}
			if summary, err := s.Overview(ctx, "admin"); err != nil || summary.Synced != 1 {
				t.Fatal("confirmed mode reported as pending", err)
			}
			draft.OutboundIPMode = v1.OutboundDualStack
			draft = saveEngine(t, s, id, draft)
			if summary, err := s.Overview(ctx, "admin"); err != nil || summary.PendingServices != 1 {
				t.Fatal("changed mode reported as synced", err)
			}
			next := actionEngine(t, s, id, "dual-stack", "engine.apply", draft.Version)
			if next.Engine.OutboundIpMode != "" || next.Engine.Services[0].Uuid != first.Engine.Services[0].Uuid {
				t.Fatal("dual-stack update changed credentials or sent an incompatible field")
			}
			replyEngine(t, s, next, "running")

			apply.DraftVersion, apply.IdempotencyKey, apply.RestorePrevious = draft.Version, "restore", true
			if _, err := s.reviewedAction(ctx, "admin", id, apply); err != nil {
				t.Fatal(err)
			}
			replyEngine(t, s, claimOutboundMode(t, s, true), "running")
			got := engineAt(t, s, id).Draft
			if got.Version != draft.Version+1 || got.OutboundIPMode != v1.OutboundIPv4Only {
				t.Fatal("restore failed to update the draft mode and version")
			}
			// A cancelled dual-stack target cannot weaken the last confirmed mode.
			got.OutboundIPMode = v1.OutboundDualStack
			got = saveEngine(t, s, id, got)
			apply.DraftVersion, apply.IdempotencyKey, apply.RestorePrevious = got.Version, "cancel", false
			task, err := s.reviewedAction(ctx, "admin", id, apply)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.CancelTask(ctx, "admin", task.ID, false); err != nil {
				t.Fatal(err)
			}
			connectOutboundMode(t, s, false)
			if _, err := s.EngineAction(ctx, "admin", id, proxy.Action{Operation: "engine.start", IdempotencyKey: "start", Confirm: true}); !errors.Is(err, proxy.ErrOutboundIPModeUnavailable) {
				t.Fatal("unconfirmed target replaced the applied restriction", err)
			}
		})
	}
}

func TestEngineOutboundIPModeSync(t *testing.T) {
	ctx, s := t.Context(), engineFixture(t)
	connectOutboundMode(t, s, true)
	shared := editTestOutbound(t, s, createTestOutbound(t, s), "2001:db8::1")
	draft := outboundDraft(shared)
	draft.OutboundIPMode = v1.OutboundIPv4Only
	if _, err := s.SaveEngineDraft(ctx, "admin", "sing", draft); !errors.Is(err, proxy.ErrOutboundIPv6Server) {
		t.Fatal("draft accepted IPv6 upstream", err)
	}
	shared = editTestOutbound(t, s, shared, "proxy.example.org")
	draft = saveEngine(t, s, "sing", draft)
	edit := proxy.OutboundEdit{Config: shared.Config, Version: shared.Version}
	edit.Config.Server = "2001:db8::2"
	if _, err := s.PreviewOutbound(ctx, "admin", shared.ID, edit); !errors.Is(err, proxy.ErrOutboundIPv6Server) {
		t.Fatal("draft-only reference allowed an IPv6 upstream", err)
	}
	if _, err := s.reviewedAction(ctx, "admin", "sing", proxy.Action{Operation: "engine.apply", DraftVersion: draft.Version, IdempotencyKey: "publish", Confirm: true}); err != nil {
		t.Fatal(err)
	}
	replyEngine(t, s, claimOutboundMode(t, s, true), "running")
	draft.OutboundIPMode = v1.OutboundDualStack
	saveEngine(t, s, "sing", draft)
	if _, err := s.PreviewOutbound(ctx, "admin", shared.ID, edit); !errors.Is(err, proxy.ErrOutboundIPv6Server) {
		t.Fatal("published reference allowed an IPv6 upstream", err)
	}
	connectOutboundMode(t, s, false)
	before := countTasks(t, s)
	edit.Config.Server = "new.example.org"
	preview, err := s.PreviewOutbound(ctx, "admin", shared.ID, edit)
	if err != nil || len(preview.Impacts) != 1 || !preview.Impacts[0].RequiresAgentUpgrade {
		t.Fatal("preview missed required Agent upgrade", err)
	}
	editTestOutbound(t, s, shared, edit.Config.Server)
	claimOutboundMode(t, s, false)
	if countTasks(t, s) != before {
		t.Fatal("incompatible shared update queued on legacy Agent")
	}
	if err := s.RetryEngineSync(ctx, "admin", "sing"); !errors.Is(err, proxy.ErrOutboundIPModeUnavailable) {
		t.Fatal("retry accepted incompatible Agent", err)
	}
	connectOutboundMode(t, s, true)
	if d, err := s.ClaimEngineCapabilities(ctx, "node", []string{v1.EngineCapability}, false); err != nil || d != nil {
		t.Fatal("automatic sync reached legacy session", err)
	}
	update := claimOutboundMode(t, s, true)
	if update.Engine.Outbounds[0].Server != edit.Config.Server {
		t.Fatal("automatic sync used an obsolete upstream")
	}
	replyEngine(t, s, update, "running")
	if engineAt(t, s, "sing").Draft.OutboundIPMode != "" {
		t.Fatal("automatic sync overwrote unpublished dual-stack draft")
	}
	path := filepath.Join(t.TempDir(), "snapshot")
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
	defer db.Close()
	if _, err = db.ExecContext(ctx, "UPDATE engine_targets SET requires_outbound_ip_mode=0 WHERE engine_id='sing'"); err != nil {
		t.Fatal(err)
	}
	if err := ValidateSnapshot(ctx, path); err == nil {
		t.Fatal("snapshot lost required capability")
	}
}

// Stopping an engine remains available after a downgrade. Reapplying the
// stopped configuration on upgrade restores the local Agent's durable mode.
func TestOutboundIPModeLegacyStop(t *testing.T) {
	ctx, s := t.Context(), engineFixture(t)
	connectOutboundMode(t, s, true)
	draft := saveEngine(t, s, "xray", proxy.Draft{Services: []proxy.Service{sampleService("svc", 8443)}, OutboundIPMode: v1.OutboundIPv4Only})
	if _, err := s.reviewedAction(ctx, "admin", "xray", proxy.Action{Operation: "engine.apply", DraftVersion: draft.Version, IdempotencyKey: "restrict", Confirm: true}); err != nil {
		t.Fatal(err)
	}
	replyEngine(t, s, claimOutboundMode(t, s, true), "running")
	draft.OutboundIPMode = v1.OutboundDualStack
	saveEngine(t, s, "xray", draft)
	connectOutboundMode(t, s, false)
	for _, op := range []string{"engine.start", "engine.upgrade"} {
		if _, err := s.EngineAction(ctx, "admin", "xray", proxy.Action{Operation: op, IdempotencyKey: op, Confirm: true}); !errors.Is(err, proxy.ErrOutboundIPModeUnavailable) {
			t.Fatal("incompatible lifecycle operation accepted", op, err)
		}
	}
	connectOutboundMode(t, s, true)
	if _, err := s.EngineAction(ctx, "admin", "xray", proxy.Action{Operation: "engine.stop", IdempotencyKey: "stop", Confirm: true}); err != nil {
		t.Fatal(err)
	}
	connectOutboundMode(t, s, false)
	stop := claimSync(t, s)
	if stop.Operation != "engine.stop" {
		t.Fatal("downgrade prevented stop")
	}
	replyEngine(t, s, stop, "stopped")
	claimOutboundMode(t, s, false)
	connectOutboundMode(t, s, true)
	restore := claimOutboundMode(t, s, true)
	if restore.Operation != "engine.apply" || restore.Engine.Revision <= stop.Engine.Revision || restore.Engine.RunIntent != "stopped" {
		t.Fatal("mode reconciliation lost stop intent")
	}
	replyEngine(t, s, restore, "stopped")
	if _, err := s.EngineAction(ctx, "admin", "xray", proxy.Action{Operation: "engine.start", IdempotencyKey: "start", Confirm: true}); err != nil {
		t.Fatal(err)
	}
	if d, err := s.ClaimEngineCapabilities(ctx, "node", []string{v1.EngineCapability}, false); err != nil || d != nil {
		t.Fatal("persisting the applied mode requires a compatible Agent", err)
	}
}

func TestOutboundIPModeSharedUsers(t *testing.T) {
	ctx := t.Context()
	f := publishedSharedDispatch(t)
	s := f.store
	caps := []string{v1.EngineCapability, v1.EngineUserCapability, v1.EngineOutboundIPModeCapability}
	if err := s.Online(ctx, "node", v1.Hello{OS: "linux", Arch: "amd64", Capabilities: caps}); err != nil {
		t.Fatal(err)
	}
	f.draft.OutboundIPMode = v1.OutboundIPv4Only
	draft := saveEngine(t, s, "xray", f.draft)
	if _, err := s.reviewedAction(ctx, "admin", "xray", proxy.Action{Operation: "engine.apply", DraftVersion: draft.Version, IdempotencyKey: "restrict", Confirm: true}); err != nil {
		t.Fatal(err)
	}
	first, err := s.ClaimEngineCapabilities(ctx, "node", caps, false)
	if err != nil || first == nil || first.Operation != "engine.apply" {
		t.Fatal("missing restricted publication", err)
	}
	replyEngine(t, s, first, "running")
	if _, err := f.enroll(ctx, "alice"); err != nil {
		t.Fatal(err)
	}
	f.claim(t, "")
	grant, err := s.ClaimEngineCapabilities(ctx, "node", caps, false)
	if err != nil || grant == nil || grant.Operation != v1.EngineUserOperation {
		t.Fatal("compatible agent could not receive grant", err)
	}
}

func TestOutboundIPModeHelloInvalidatesEngines(t *testing.T) {
	s := engineFixture(t)
	sub := s.Events().Subscribe(func(c realtime.Change) bool { return c.Kind == "engines" })
	defer sub.Close()
	for _, step := range []struct {
		capable bool
		want    int
	}{{false, 0}, {true, 1}, {true, 0}, {false, 1}} {
		connectOutboundMode(t, s, step.capable)
		changes, reset := sub.Drain()
		if reset || len(changes) != step.want || step.want > 0 && changes[0].NodeID != "node" {
			t.Fatalf("capable=%t changes=%v reset=%t", step.capable, changes, reset)
		}
	}
}
