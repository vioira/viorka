package storage

import (
	"errors"
	"strings"
	"testing"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestEngineInstallLocksCatalogSelection(t *testing.T) {
	ctx := t.Context()
	s := engineFixture(t)
	latest := "1.16.0"
	digest := strings.Repeat("b", 64)
	s.SetEngineReleaseResolver(func(name, version, arch string) (v1.EngineRelease, bool) {
		if version == "" {
			version = latest
		}
		return v1.EngineRelease{Name: name, Version: version, Arch: arch, SHA256: digest}, true
	})
	if _, err := s.EngineVersionNode(ctx, "viewer", "other"); !errors.Is(err, proxy.ErrForbidden) {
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

func TestEngineUpgradeInspectionReconcilesLostResult(t *testing.T) {
	ctx := t.Context()
	f := publishedSharedDispatch(t)
	s, draft := f.store, f.draft
	caps := []string{v1.EngineCapability, v1.EngineUserCapability}
	if err := s.Online(ctx, "node", v1.Hello{OS: "linux", Arch: "amd64", Capabilities: caps}); err != nil {
		t.Fatal(err)
	}
	s.SetEngineReleaseResolver(func(name, version, arch string) (v1.EngineRelease, bool) {
		return v1.EngineRelease{Name: name, Version: "26.11.1", Arch: arch, SHA256: strings.Repeat("d", 64)}, true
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
