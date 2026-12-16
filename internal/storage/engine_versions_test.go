package storage

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestEngineInstallLocksCatalogSelection(t *testing.T) {
	ctx := t.Context()
	s := engineFixture(t)
	latest := "1.16.0"
	digest := strings.Repeat("b", 64)
	s.SetEngineReleaseResolver(func(name, version string, platform v1.EnginePlatform) (v1.EngineRelease, bool) {
		if version == "" {
			version = latest
		}
		return v1.EngineRelease{Name: name, Version: version, Arch: platform.Arch, Musl: platform.UsesMuslAsset(name), SHA256: digest}, true
	})
	if _, _, err := s.EngineVersionNode(ctx, "viewer", "other"); !errors.Is(err, proxy.ErrForbidden) {
		t.Fatal(err)
	}
	a := proxy.Action{Operation: "engine.install", Confirm: true, IdempotencyKey: "latest"}
	task, err := s.InstallEngine(ctx, "admin", "other", "sing-box", a)
	if err != nil {
		t.Fatal(err)
	}
	latest = "1.16.1"
	firstDigest := digest
	digest = strings.Repeat("a", 64)
	retry, err := s.InstallEngine(ctx, "admin", "other", "sing-box", a)
	if err != nil || retry.ID != task.ID {
		t.Fatal(retry, err)
	}
	a.Version = latest
	if _, err := s.InstallEngine(ctx, "admin", "other", "sing-box", a); !errors.Is(err, proxy.ErrConflict) {
		t.Fatal(err)
	}
	if d, err := s.ClaimEngineCapabilities(ctx, "other", nil, false); err != nil || d != nil {
		t.Fatal(d, err)
	}
	d, err := s.ClaimEngineCapabilities(ctx, "other", []string{v1.EngineCapability}, false)
	if err != nil || d == nil || d.Engine.Version != "1.16.0" || d.Engine.ReleaseSHA256 != firstDigest {
		t.Fatal(d, err)
	}
}

func TestEngineInstallPinsMuslAsset(t *testing.T) {
	ctx := t.Context()
	s := engineFixture(t)
	caps := []string{v1.EngineCapability, v1.EngineMuslCapability}
	hello := v1.Hello{OS: "linux", Arch: "arm64", Capabilities: caps}
	if err := s.Online(ctx, "other", hello); err != nil {
		t.Fatal(err)
	}
	platform, _, err := s.EngineVersionNode(ctx, "admin", "other")
	if err != nil || platform != (v1.EnginePlatform{Arch: "arm64", Musl: true}) {
		t.Fatalf("unexpected node platform %+v, %v", platform, err)
	}
	version := v1.EngineMinimumVersion("sing-box")
	requested, ok := platform.ReleaseFor("sing-box", version)
	if !ok || !requested.Musl {
		t.Fatal("missing pinned musl build")
	}
	action := proxy.Action{Operation: "engine.install", Confirm: true, IdempotencyKey: "musl", Version: version}
	queued, err := s.InstallEngine(ctx, "admin", "other", "sing-box", action)
	if err != nil {
		t.Fatal(err)
	}
	hello.Capabilities = []string{v1.EngineCapability}
	if err := s.Online(ctx, "other", hello); err != nil {
		t.Fatal(err)
	}
	if platform, _, err := s.EngineVersionNode(ctx, "admin", "other"); err != nil || platform.Musl {
		t.Fatalf("stale musl capability after reconnect: %+v, %v", platform, err)
	}
	retry, err := s.InstallEngine(ctx, "admin", "other", "sing-box", action)
	if err != nil || retry.ID != queued.ID {
		t.Fatalf("re-resolved immutable task: %+v, %v", retry, err)
	}
	if d, err := s.ClaimEngineCapabilities(ctx, "other", caps, false); d != nil || err != nil {
		t.Fatalf("dispatched musl package after platform change: %+v, %v", d, err)
	}
	hello.Capabilities = caps
	if err := s.Online(ctx, "other", hello); err != nil {
		t.Fatal(err)
	}
	if d, err := s.ClaimEngineCapabilities(ctx, "other", []string{v1.EngineCapability}, false); d != nil || err != nil {
		t.Fatalf("dispatched musl package to legacy session: %+v, %v", d, err)
	}
	d, err := s.ClaimEngineCapabilities(ctx, "other", caps, false)
	if err != nil || d == nil || d.Engine.ReleaseSHA256 != requested.SHA256 || d.TaskID != queued.ID {
		t.Fatalf("unexpected musl release: %+v, %v", d, err)
	}
}

func TestEngineVersionBoundaries(t *testing.T) {
	ctx := t.Context()
	s := engineFixture(t)
	for _, invalid := range []string{"1.14.4", "2.0.0", "1.15.0-rc.1"} {
		a := proxy.Action{Operation: "engine.install", Confirm: true, IdempotencyKey: "invalid", Version: invalid}
		if _, err := s.InstallEngine(ctx, "admin", "other", "sing-box", a); !errors.Is(err, proxy.ErrInvalid) {
			t.Fatal(invalid, err)
		}
	}
}

func TestEngineInspectionAfterLostApplyKeepsConfigurationUnverified(t *testing.T) {
	ctx := t.Context()
	s := engineFixture(t)
	draft := saveEngine(t, s, "sing", proxy.Draft{Services: []proxy.Service{sampleService("running", 8111)}})
	apply := actionEngine(t, s, "sing", "publish", "engine.apply", draft.Version)
	if _, err := s.db.Exec(`UPDATE tasks SET deadline_at='2000' WHERE id=?`, apply.TaskID); err != nil {
		t.Fatal(err)
	}
	if err := s.Expire(ctx); err != nil {
		t.Fatal(err)
	}
	inspect := actionEngine(t, s, "sing", "check", "engine.inspect", draft.Version)
	result := v1.TaskReply{TaskID: inspect.TaskID, ResourceID: inspect.ResourceID, Attempt: *inspect.Attempt, State: "succeeded", Engine: &v1.EngineResult{
		Name: inspect.Engine.Name, Version: inspect.Engine.Version, Status: "running", Revision: inspect.Engine.Revision, InstalledRevision: &apply.Engine.Revision,
	}}
	if err := s.Reply(ctx, "node", "task.result", result); err != nil {
		t.Fatal(err)
	}
	e := engineAt(t, s, "sing")
	if e.Status != "running" || e.ObservedRevision != 0 {
		t.Fatalf("status %s, observed revision %d", e.Status, e.ObservedRevision)
	}
}

func TestSingboxMeteringDisableCanBeRetriedAtNewRevision(t *testing.T) {
	for _, test := range []struct {
		name, code, status string
		inspect            bool
	}{
		{name: "remaining kernel counters", code: "engine_meter_counters_remaining", status: "running"},
		{name: "unknown result after the revision was applied", code: "engine_result_unknown", status: "unknown", inspect: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := t.Context()
			s := engineFixture(t)
			caps := []string{v1.EngineCapability, v1.EngineSingboxUserCapability}
			if err := s.Online(ctx, "node", v1.Hello{OS: "linux", Arch: "amd64", Capabilities: caps}); err != nil {
				t.Fatal(err)
			}
			const nextVersion = "1.16.0"
			s.SetEngineReleaseResolver(func(name, version string, platform v1.EnginePlatform) (v1.EngineRelease, bool) {
				return v1.EngineRelease{Name: name, Version: nextVersion, Arch: platform.Arch, Musl: platform.UsesMuslAsset(name), SHA256: strings.Repeat("d", 64)}, true
			})
			claim := func() *v1.TaskDispatch {
				t.Helper()
				d, err := s.ClaimEngineCapabilities(ctx, "node", caps, false)
				if err != nil || d == nil || d.Engine == nil {
					t.Fatalf("claim engine task: %+v %v", d, err)
				}
				return d
			}
			queue := func(a proxy.Action) *v1.TaskDispatch {
				t.Helper()
				a.Confirm = true
				task, err := s.reviewedAction(ctx, "admin", "sing", a)
				if err != nil {
					t.Fatal(err)
				}
				d := claim()
				if d.TaskID != task.ID {
					t.Fatalf("claimed %q, want %q", d.TaskID, task.ID)
				}
				return d
			}

			on, off := true, false
			enabled := queue(proxy.Action{Operation: "engine.apply", IdempotencyKey: "enable-metering", SingboxMetering: &on})
			replyEngine(t, s, enabled, "running")
			disabled := queue(proxy.Action{Operation: "engine.apply", IdempotencyKey: "disable-metering", SingboxMetering: &off})
			if disabled.Engine.SingboxMetering || disabled.Engine.Revision <= enabled.Engine.Revision {
				t.Fatalf("unexpected disable command: %+v", disabled.Engine)
			}
			result := v1.TaskReply{TaskID: disabled.TaskID, ResourceID: disabled.ResourceID, Attempt: *disabled.Attempt, State: "failed", ErrorCode: test.code,
				Engine: &v1.EngineResult{Name: "sing-box", Version: disabled.Engine.Version, Revision: disabled.Engine.Revision, Status: test.status, ErrorCode: test.code},
			}
			if err := s.Reply(ctx, "node", "task.result", result); err != nil {
				t.Fatal(err)
			}
			checkPending := func(status string) {
				t.Helper()
				e := engineAt(t, s, "sing")
				if !e.SingboxMetering || e.Status != status || e.SyncState != "failed" || e.SyncError != test.code ||
					e.ObservedRevision != int64(enabled.Engine.Revision) || e.PublishedRevision != int64(disabled.Engine.Revision) {
					t.Fatalf("disable failure lost confirmed or retryable state: %+v", e)
				}
			}
			checkPending(test.status)
			if test.inspect {
				if err := s.RetryEngineSync(ctx, "admin", "sing"); !errors.Is(err, proxy.ErrConflict) {
					t.Fatalf("retry should require inspecting the unknown runtime: %v", err)
				}
				inspection := queue(proxy.Action{Operation: "engine.inspect", IdempotencyKey: "inspect-metering"})
				result := v1.TaskReply{TaskID: inspection.TaskID, ResourceID: inspection.ResourceID, Attempt: *inspection.Attempt, State: "succeeded",
					Engine: &v1.EngineResult{Name: "sing-box", Version: inspection.Engine.Version, Revision: inspection.Engine.Revision, Status: "running", InstalledRevision: &disabled.Engine.Revision},
				}
				if err := s.Reply(ctx, "node", "task.result", result); err != nil {
					t.Fatal(err)
				}
				checkPending("running")
			}
			upgrade := proxy.Action{Operation: "engine.upgrade", Version: nextVersion, IdempotencyKey: "upgrade", Confirm: true}
			if _, err := s.EngineAction(ctx, "admin", "sing", upgrade); !errors.Is(err, proxy.ErrConflict) {
				t.Fatalf("upgrade should wait for the pending configuration: %v", err)
			}
			if err := s.RetryEngineSync(ctx, "admin", "sing"); err != nil {
				t.Fatal(err)
			}
			retry := claim()
			if retry.Operation != "engine.apply" || retry.TaskID == disabled.TaskID || retry.Engine.Revision <= disabled.Engine.Revision || retry.Engine.SingboxMetering {
				t.Fatalf("retry did not publish a new revision of the disabled target: %+v", retry)
			}
			replyEngine(t, s, retry, "running")
			e := engineAt(t, s, "sing")
			if e.SingboxMetering || e.Status != "running" || e.SyncState != "synced" || e.SyncError != "" ||
				e.ObservedRevision != int64(retry.Engine.Revision) || e.PublishedRevision != e.ObservedRevision {
				t.Fatalf("successful retry did not confirm the disable: %+v", e)
			}
			if d := queue(upgrade); d.Operation != "engine.upgrade" || d.Engine.Version != nextVersion {
				t.Fatalf("upgrade after recovering the configuration: %+v", d)
			}
		})
	}
}

func TestSingboxUpgradeWithConfirmedGrantsAndMeters(t *testing.T) {
	ctx := t.Context()
	s := singboxDispatchFixture(t)
	initial := claimSingboxFixture(t, s, "sync")
	states := singboxFixtureStates(initial.Engine.SingboxUsers.Changes)
	for _, state := range states {
		state.Meter.Uplink = 123
	}
	if err := s.Reply(ctx, "node", "task.result", singboxFixtureReply(initial, &v1.EngineSingboxBatchResult{State: "applied", Grants: states})); err != nil {
		t.Fatal(err)
	}
	var traffic []*v1.TelemetryEngineUserTraffic
	for _, state := range states {
		traffic = append(traffic, &v1.TelemetryEngineUserTraffic{EngineID: "sing", ServiceID: state.ServiceID, GrantID: state.GrantID,
			Version: state.Version, EngineRevision: &initial.Engine.Revision, CredentialVersion: &state.CredentialVersion, Generation: state.Meter.Generation, Uplink: 150})
	}
	if err := s.RecordServiceUsage(ctx, "node", []*v1.TelemetryFull{{Sequence: 1, SampledAt: time.Now().Add(time.Second), UserTraffic: traffic}}, 0); err != nil {
		t.Fatal(err)
	}
	const nextVersion = "1.16.0"
	s.SetEngineReleaseResolver(func(name, version string, platform v1.EnginePlatform) (v1.EngineRelease, bool) {
		return v1.EngineRelease{Name: name, Version: nextVersion, Arch: platform.Arch, Musl: platform.UsesMuslAsset(name), SHA256: strings.Repeat("d", 64)}, true
	})
	caps := []string{v1.EngineCapability, v1.EngineSingboxUserCapability}
	upgrade := func(key string) *v1.TaskDispatch {
		t.Helper()
		task, err := s.EngineAction(ctx, "admin", "sing", proxy.Action{Operation: "engine.upgrade", Version: nextVersion, Confirm: true, IdempotencyKey: key})
		if err != nil {
			t.Fatal(err)
		}
		if d, err := s.ClaimEngineCapabilities(ctx, "node", []string{v1.EngineCapability}, false); err != nil || d != nil {
			t.Fatalf("metered upgrade escaped the capability guard: %+v %v", d, err)
		}
		d, err := s.ClaimEngineCapabilities(ctx, "node", caps, false)
		if err != nil || d == nil || d.TaskID != task.ID || d.Operation != "engine.upgrade" || d.Engine.Version != nextVersion {
			t.Fatalf("metered upgrade did not dispatch: %+v %v", d, err)
		}
		return d
	}
	checkGrantsAndMeters := func(revision uint64) {
		t.Helper()
		var grants, meters int
		err := s.db.QueryRowContext(ctx, `SELECT
			(SELECT count(*) FROM shared_user_grants WHERE engine_id='sing' AND observed_present=1 AND observed_revision=?),
			(SELECT count(*) FROM singbox_grant_meters WHERE engine_id='sing' AND active=1 AND base_revision=? AND generation=? AND uplink=150 AND accounted=27 AND gap=0)`,
			revision, revision, singboxTestEpoch).Scan(&grants, &meters)
		if err != nil || grants != len(states) || meters != len(states) {
			t.Fatalf("for revision %d, preserved %d grants and %d meter baselines: %v", revision, grants, meters, err)
		}
	}

	failed := upgrade("failed-upgrade")
	const code = "engine_start_failed"
	result := v1.TaskReply{TaskID: failed.TaskID, ResourceID: failed.ResourceID, Attempt: *failed.Attempt, State: "failed", ErrorCode: code,
		Engine: &v1.EngineResult{Name: "sing-box", Version: failed.Engine.Version, Revision: failed.Engine.Revision, Status: "running", ErrorCode: code},
	}
	if err := s.Reply(ctx, "node", "task.result", result); err != nil {
		t.Fatal(err)
	}
	e := engineAt(t, s, "sing")
	if !e.SingboxMetering || e.Version != initial.Engine.Version || e.Status != "running" || e.ObservedRevision != int64(initial.Engine.Revision) || e.PublishedRevision != e.ObservedRevision {
		t.Fatalf("upgrade rollback changed the confirmed base: %+v", e)
	}
	checkGrantsAndMeters(initial.Engine.Revision)

	succeeded := upgrade("successful-upgrade")
	replyEngine(t, s, succeeded, "running")
	e = engineAt(t, s, "sing")
	if !e.SingboxMetering || e.Version != nextVersion || e.ObservedRevision != int64(succeeded.Engine.Revision) || e.PublishedRevision != e.ObservedRevision {
		t.Fatalf("upgrade lost the confirmed metering configuration: %+v", e)
	}
	rebind := claimSingboxFixture(t, s, "sync")
	if rebind.Engine.Revision != succeeded.Engine.Revision || rebind.Engine.Version != nextVersion {
		t.Fatalf("grant reconfirmation used the wrong engine base: %+v", rebind.Engine)
	}
	ack := singboxFixtureReply(rebind, &v1.EngineSingboxBatchResult{State: "applied", Grants: singboxFixtureStates(rebind.Engine.SingboxUsers.Changes)})
	ack.Engine.Version = nextVersion
	if err := s.Reply(ctx, "node", "task.result", ack); err != nil {
		t.Fatal(err)
	}
	checkGrantsAndMeters(succeeded.Engine.Revision)
}

func TestEngineUpgradeInspectionReconcilesLostResult(t *testing.T) {
	ctx := t.Context()
	f := publishedSharedDispatch(t)
	s, draft := f.store, f.draft
	caps := []string{v1.EngineCapability, v1.EngineUserCapability}
	if err := s.Online(ctx, "node", v1.Hello{OS: "linux", Arch: "amd64", Capabilities: caps}); err != nil {
		t.Fatal(err)
	}
	s.SetEngineReleaseResolver(func(name, version string, platform v1.EnginePlatform) (v1.EngineRelease, bool) {
		return v1.EngineRelease{Name: name, Version: "26.11.1", Arch: platform.Arch, Musl: platform.UsesMuslAsset(name), SHA256: strings.Repeat("d", 64)}, true
	})
	d := actionEngine(t, s, "xray", "upgrade", "engine.upgrade", draft.Version)
	if _, err := s.db.Exec(`UPDATE tasks SET deadline_at='2000' WHERE id=?`, d.TaskID); err != nil {
		t.Fatal(err)
	}
	if err := s.Expire(ctx); err != nil {
		t.Fatal(err)
	}
	e := engineAt(t, s, "xray")
	if e.Version != "26.10.31" || e.Status != "unknown" {
		t.Fatal(e.Version, e.Status)
	}
	inspect := actionEngine(t, s, "xray", "inspect", "engine.inspect", draft.Version)
	success := v1.TaskReply{TaskID: inspect.TaskID, ResourceID: inspect.ResourceID, Attempt: *inspect.Attempt, State: "succeeded", Engine: &v1.EngineResult{Name: "xray", Status: "running", Version: "26.11.2", Revision: inspect.Engine.Revision, InstalledRevision: &d.Engine.Revision}}
	if err := s.Reply(ctx, "node", "task.result", success); !errors.Is(err, auth.ErrInvalid) {
		t.Fatal(err)
	}
	success.Engine.Version = d.Engine.Version
	if err := s.Reply(ctx, "node", "task.result", success); err != nil {
		t.Fatal(err)
	}
	e = engineAt(t, s, "xray")
	if e.Version != d.Engine.Version || e.ObservedRevision != int64(d.Engine.Revision) || e.PublishedRevision != e.ObservedRevision || e.Status != "running" {
		t.Fatal(e.Version, e.ObservedRevision, e.PublishedRevision, e.Status)
	}
	if _, err := s.EngineAction(ctx, "admin", "xray", proxy.Action{Operation: "engine.upgrade", Version: e.Version, Confirm: true, IdempotencyKey: "repeat"}); !errors.Is(err, proxy.ErrConflict) {
		t.Fatal(err)
	}
	s.SetEngineReleaseResolver(nil) // installed engines remain manageable after their release disappears
	if _, err := f.enroll(ctx, "alice"); err != nil {
		t.Fatal(err)
	}
	if task, err := s.ClaimEngineCapabilities(ctx, "node", []string{v1.EngineUserCapability}, false); err != nil || task != nil {
		t.Fatal("grant sent without engine management capability", task, err)
	}
	grant, err := s.ClaimEngineCapabilities(ctx, "node", caps, false)
	if err != nil || grant == nil || grant.Operation != v1.EngineUserOperation || grant.Engine.Version != e.Version || grant.Engine.Revision != d.Engine.Revision {
		t.Fatal(grant, err)
	}
	ack := sharedSuccess(grant)
	ack.Engine.Version = e.Version
	if err := s.Reply(ctx, "node", "task.result", ack); err != nil {
		t.Fatal(err)
	}
	f.checkObservation(t, grant.Engine.UserChange.GrantID, grant.Engine.UserChange.Version, d.Engine.Revision, true)
	stop := actionEngine(t, s, "xray", "stop", "engine.stop", draft.Version)
	if stop.Engine.Version != d.Engine.Version || stop.Engine.ReleaseSHA256 != "" {
		t.Fatal(stop.Engine)
	}
}

func TestEngineDownloadProxyRequiresNegotiationAndPinsPrefix(t *testing.T) {
	ctx := t.Context()
	s := engineFixture(t)
	prefix := "https://mirror.example.org/github"
	if err := s.SetAgentUpdatePolicy(ctx, "admin", "other", nil, &prefix); err != nil {
		t.Fatal(err)
	}
	action := proxy.Action{Operation: "engine.install", Confirm: true, IdempotencyKey: "install-proxy"}
	if _, err := s.InstallEngine(ctx, "admin", "other", "sing-box", action); !errors.Is(err, proxy.ErrUnavailable) {
		t.Fatal(err)
	}
	caps := []string{v1.EngineCapability, v1.EngineDownloadProxyCapability}
	hello := v1.Hello{OS: "linux", Arch: "arm64", Capabilities: caps}
	if err := s.Online(ctx, "other", hello); err != nil {
		t.Fatal(err)
	}
	task, err := s.InstallEngine(ctx, "admin", "other", "sing-box", action)
	if err != nil {
		t.Fatal(err)
	}
	direct := ""
	if err := s.SetAgentUpdatePolicy(ctx, "admin", "other", nil, &direct); err != nil {
		t.Fatal(err)
	}
	if d, err := s.ClaimEngineCapabilities(ctx, "other", caps[:1], false); err != nil || d != nil {
		t.Fatal(d, err)
	}
	d, err := s.ClaimEngineCapabilities(ctx, "other", caps, false)
	if err != nil || d == nil || d.TaskID != task.ID || d.Engine.ReleaseProxy != prefix || d.Engine.Validate(d.Operation) != nil {
		t.Fatal(d, err)
	}
}
