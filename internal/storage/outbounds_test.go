package storage

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/vioira/viorka/internal/proxy"
	v1 "github.com/vioira/viorka/protocol/v1"
	"reflect"
	"slices"

	"strings"
	"testing"
)

func createTestOutbound(t *testing.T, s *Store) proxy.Outbound {
	t.Helper()
	o, err := s.SaveOutbound(context.Background(), "admin", "", proxy.OutboundEdit{Config: proxy.OutboundConfig{Name: "Exit", Type: "socks", Server: "proxy.example.com", ServerPort: 1080, Username: "user", Password: "outbound-secret"}})
	if err != nil {
		t.Fatal(err)
	}
	return o
}
func outboundDraft(o proxy.Outbound) proxy.Draft {
	return proxy.Draft{Services: []proxy.Service{sampleService("service", 8443)}, Routing: &proxy.Routing{OutboundIds: []string{o.ID}, Final: o.ID, Sniff: true, Rules: []*proxy.RouteRule{}}}
}
func editTestOutbound(t *testing.T, s *Store, o proxy.Outbound, server string) proxy.Outbound {
	t.Helper()
	edit := proxy.OutboundEdit{Config: o.Config, Version: o.Version}
	edit.Config.Server = server
	p, err := s.PreviewOutbound(context.Background(), "admin", o.ID, edit)
	if err != nil {
		t.Fatal(err)
	}
	edit.Confirmation = p.Confirmation
	next, err := s.SaveOutbound(context.Background(), "admin", o.ID, edit)
	if err != nil {
		t.Fatal(err)
	}
	return next
}
func TestOutboundEncryptionAndReferenceValidation(t *testing.T) {
	s := engineFixture(t)
	ctx := context.Background()
	o := createTestOutbound(t, s)
	if o.Config.Password != "" || !o.HasPassword {
		t.Fatal("secret exposed")
	}
	var raw string
	if err := s.db.QueryRow(`SELECT config_encrypted FROM outbound_configs WHERE id=?`, o.ID).Scan(&raw); err != nil || strings.Contains(raw, "outbound-secret") {
		t.Fatal("plaintext storage", err)
	}
	d := saveEngine(t, s, "sing", outboundDraft(o))
	read := engineAt(t, s, "sing")
	if read.Draft.Routing.Final != o.ID {
		t.Fatal("routing not persisted")
	}
	items, _, err := s.Outbounds(ctx, "admin", proxy.OutboundListQuery{Offset: 0, Limit: 10})
	if err != nil || len(items) != 1 || items[0].References != 1 || items[0].Config.Password != "" {
		t.Fatal(items, err)
	}
	if err = s.DeleteOutbound(ctx, "admin", o.ID, o.Version); !errors.Is(err, proxy.ErrConflict) {
		t.Fatal("deleted referenced outbound", err)
	}
	d.Routing.OutboundIds = []string{"missing"}
	d.Routing.Final = "missing"
	if _, err = s.SaveEngineDraft(ctx, "admin", "sing", d); err == nil {
		t.Fatal("missing reference accepted")
	}
	d = outboundDraft(o)
	if _, err = s.SaveEngineDraft(ctx, "admin", "xray", d); !errors.Is(err, proxy.ErrInvalid) {
		t.Fatal("xray accepted routing", err)
	}
	if _, err = s.SaveOutbound(ctx, "viewer", "", proxy.OutboundEdit{Config: o.Config}); !errors.Is(err, proxy.ErrForbidden) {
		t.Fatal("viewer write", err)
	}
}
func TestOutboundSyncPreservesUnpublishedDraftAndCredentials(t *testing.T) {
	s := engineFixture(t)
	ctx := context.Background()
	o := createTestOutbound(t, s)
	d := saveEngine(t, s, "sing", outboundDraft(o))
	first := actionEngine(t, s, "sing", "publish-egress", "engine.apply", d.Version)
	if first.Engine.Routing.Final != o.ID || first.Engine.Outbounds[0].Password != "outbound-secret" {
		t.Fatal("resolved command missing outbound")
	}
	replyEngine(t, s, first, "running")
	d = engineAt(t, s, "sing").Draft
	d.Services[0].Name = "Unpublished"
	d.Routing.Final = "reject"
	d = saveEngine(t, s, "sing", d)
	if err := s.Offline(ctx, "node"); err != nil {
		t.Fatal(err)
	}
	tasks := countTasks(t, s)
	o = editTestOutbound(t, s, o, "new.example.com")
	o = editTestOutbound(t, s, o, "latest.example.com")
	if countTasks(t, s) != tasks {
		t.Fatal("offline update dispatched")
	}
	target, err := s.readTarget(ctx, s.db, "sing")
	if err != nil {
		t.Fatal(err)
	}
	if target.Draft.Routing.Final != o.ID || target.Draft.Services[0].Name == "Unpublished" || target.Command.Outbounds[0].Server != "latest.example.com" || target.Command.Outbounds[0].Password != "outbound-secret" {
		t.Fatal("snapshot or secret not preserved")
	}
	current := engineAt(t, s, "sing")
	if current.Draft.Routing.Final != "reject" || current.Draft.Version != d.Version {
		t.Fatal("draft overwritten")
	}
	if _, err = s.db.Exec(`UPDATE nodes SET state='online' WHERE id='node'`); err != nil {
		t.Fatal(err)
	}
	dispatch := claimSync(t, s)
	if dispatch.Engine.Routing.Final != o.ID {
		t.Fatal("unpublished routing deployed")
	}
	replyEngine(t, s, dispatch, "running")
	current = engineAt(t, s, "sing")
	if current.ObservedRevision != int64(dispatch.Engine.Revision) {
		t.Fatal("observed not confirmed")
	}
}
func TestOutboundPreviewStalePermissionAndAtomicFailure(t *testing.T) {
	s := engineFixture(t)
	ctx := context.Background()
	o := createTestOutbound(t, s)
	d := saveEngine(t, s, "sing", outboundDraft(o))
	replyEngine(t, s, actionEngine(t, s, "sing", "outbound-initial", "engine.apply", d.Version), "running")
	edit := proxy.OutboundEdit{Config: o.Config, Version: o.Version}
	edit.Config.Server = "changed.example.com"
	p, err := s.PreviewOutbound(ctx, "admin", o.ID, edit)
	if err != nil {
		t.Fatal(err)
	}
	edit.Confirmation = p.Confirmation
	d = engineAt(t, s, "sing").Draft
	d.Routing.Sniff = false
	saveEngine(t, s, "sing", d)
	if _, err = s.SaveOutbound(ctx, "admin", o.ID, edit); !errors.Is(err, proxy.ErrPresetStale) {
		t.Fatal("stale scope accepted", err)
	}
	if _, err = s.PreviewOutbound(ctx, "operator", o.ID, edit); !errors.Is(err, proxy.ErrForbidden) {
		t.Fatal("cross node accepted", err)
	}
	p, err = s.PreviewOutbound(ctx, "admin", o.ID, edit)
	if err != nil {
		t.Fatal(err)
	}
	edit.Confirmation = p.Confirmation
	if _, err = s.db.Exec(`CREATE TRIGGER fail_outbound_target BEFORE UPDATE ON engine_targets BEGIN SELECT RAISE(ABORT,'injected'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err = s.SaveOutbound(ctx, "admin", o.ID, edit); err == nil {
		t.Fatal("injected failure succeeded")
	}
	read, err := s.readOutbound(ctx, s.db, o.ID)
	if err != nil || read.Version != o.Version || read.Config.Server != o.Config.Server {
		t.Fatal("partial save", err)
	}
}
func TestOutboundRoutingSurvivesPresetUpdate(t *testing.T) {
	s := engineFixture(t)
	ctx := context.Background()
	p := syncPreset(t, s)
	o := createTestOutbound(t, s)
	d := outboundDraft(o)
	d.Services[0].PresetID = p.ID
	d = saveEngine(t, s, "sing", d)
	replyEngine(t, s, actionEngine(t, s, "sing", "both", "engine.apply", d.Version), "running")
	editPreset(t, s, p.ID, func(c *proxy.PresetConfig) { c.ShortIDs = []string{"ccdd"} })
	target, err := s.readTarget(ctx, s.db, "sing")
	if err != nil || target.Command.Outbounds[0].ID != o.ID || target.Draft.Routing.Final != o.ID {
		t.Fatal("preset update lost routing", err)
	}
	b, _ := json.Marshal(target.Draft)
	if strings.Contains(string(b), "outbound-secret") {
		t.Fatal("snapshot leaks credential")
	}
}

func TestOutboundUpdateKeepsCompletedStop(t *testing.T) {
	s := engineFixture(t)
	o := createTestOutbound(t, s)
	d := saveEngine(t, s, "sing", outboundDraft(o))
	replyEngine(t, s, actionEngine(t, s, "sing", "start-config", "engine.apply", d.Version), "running")
	stopped := actionEngine(t, s, "sing", "stop-egress", "engine.stop", engineAt(t, s, "sing").Draft.Version)
	replyEngine(t, s, stopped, "stopped")
	editTestOutbound(t, s, o, "new.example.com")
	target, err := s.readTarget(context.Background(), s.db, "sing")
	if err != nil || target.Command.RunIntent != "stopped" {
		t.Fatal("outbound edit restarted stopped engine", err)
	}
}

func TestOutboundRestoreResolvesCurrentSharedConfig(t *testing.T) {
	s := engineFixture(t)
	ctx := context.Background()
	o := createTestOutbound(t, s)
	d := saveEngine(t, s, "sing", outboundDraft(o))
	replyEngine(t, s, actionEngine(t, s, "sing", "first-config", "engine.apply", d.Version), "running")
	d = engineAt(t, s, "sing").Draft
	d.Routing.Final = "direct"
	d = saveEngine(t, s, "sing", d)
	replyEngine(t, s, actionEngine(t, s, "sing", "second-config", "engine.apply", d.Version), "running")
	o = editTestOutbound(t, s, o, "new.example.com")
	replyEngine(t, s, claimSync(t, s), "running")
	// The previous success was the same direct routing, but used older shared data.
	current := engineAt(t, s, "sing")
	_, err := s.reviewedAction(ctx, "admin", "sing", proxy.Action{Operation: "engine.apply", DraftVersion: current.Draft.Version, IdempotencyKey: "restore-egress", Confirm: true, RestorePrevious: true})
	if err != nil {
		t.Fatal(err)
	}
	restored := claimSync(t, s)
	if restored.Engine.Outbounds[0].Server != "new.example.com" || restored.Engine.Outbounds[0].Password != "outbound-secret" {
		t.Fatal("restore resurrected old shared config")
	}
}

func TestOutboundDeletionWaitsForAppliedRemoval(t *testing.T) {
	s := engineFixture(t)
	ctx := context.Background()
	o := createTestOutbound(t, s)
	d := saveEngine(t, s, "sing", outboundDraft(o))
	replyEngine(t, s, actionEngine(t, s, "sing", "initial-exit", "engine.apply", d.Version), "running")
	d = engineAt(t, s, "sing").Draft
	d.Routing.OutboundIds = []string{}
	d.Routing.Final = "direct"
	d = saveEngine(t, s, "sing", d)
	removal := actionEngine(t, s, "sing", "remove-exit", "engine.apply", d.Version)
	if err := s.DeleteOutbound(ctx, "admin", o.ID, o.Version); !errors.Is(err, proxy.ErrConflict) {
		t.Fatal("deleted while previous configuration still active", err)
	}
	replyEngine(t, s, removal, "running")
	if err := s.DeleteOutbound(ctx, "admin", o.ID, o.Version); err != nil {
		t.Fatal(err)
	}
}

func TestOutboundConcurrentUpdateSingleWinner(t *testing.T) {
	s := engineFixture(t)
	ctx := context.Background()
	o := createTestOutbound(t, s)
	edit := proxy.OutboundEdit{Config: o.Config, Version: o.Version}
	edit.Config.Server = "next.example.com"
	preview, err := s.PreviewOutbound(ctx, "admin", o.ID, edit)
	if err != nil {
		t.Fatal(err)
	}
	edit.Confirmation = preview.Confirmation
	done := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() { _, err := s.SaveOutbound(ctx, "admin", o.ID, edit); done <- err }()
	}
	success, stale := 0, 0
	for i := 0; i < 2; i++ {
		err := <-done
		if err == nil {
			success++
		} else if errors.Is(err, proxy.ErrPresetStale) {
			stale++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || stale != 1 {
		t.Fatal(success, stale)
	}
}

func TestGeoRoutingDraftAndDispatch(t *testing.T) {
	s := engineFixture(t)
	ctx := context.Background()
	d := outboundDraft(createTestOutbound(t, s))
	d.Routing.Rules = []*proxy.RouteRule{
		{ID: "geo", Name: "Geo 分流", Enabled: true, Geoip: []string{"cn", "private"}, Geosite: []string{"apple@cn"}, Outbound: "direct"},
	}
	saved := saveEngine(t, s, "sing", d)
	read := engineAt(t, s, "sing").Draft
	if !reflect.DeepEqual(read.Routing.Rules, d.Routing.Rules) {
		t.Fatalf("draft lost Geo conditions: %+v", read.Routing.Rules[0])
	}
	for _, field := range []*[]string{&read.Routing.Rules[0].Geoip, &read.Routing.Rules[0].Geosite} {
		original := *field
		*field = []string{"missing-valid-code"}
		if _, err := s.SaveEngineDraft(ctx, "admin", "sing", read); !errors.Is(err, proxy.ErrUnknownGeoCode) {
			t.Fatalf("unknown Geo code: %v", err)
		}
		*field = original
	}
	read.Routing.Rules[0].MatchAll = true
	if _, err := s.SaveEngineDraft(ctx, "admin", "sing", read); !errors.Is(err, proxy.ErrInvalid) {
		t.Fatalf("accepted MatchAll with Geo conditions: %v", err)
	}
	publish := actionEngine(t, s, "sing", "publish-geo", "engine.apply", saved.Version)
	rule := publish.Engine.Routing.Rules[0]
	if !slices.Equal(rule.Geoip, []string{"cn", "private"}) || !slices.Equal(rule.Geosite, []string{"apple@cn"}) {
		t.Fatalf("dispatch lost Geo conditions: %+v", rule)
	}
	published := engineAt(t, s, "sing").PublishedDraft
	if published == nil || !reflect.DeepEqual(published.Routing.Rules, d.Routing.Rules) {
		t.Fatal("published snapshot lost Geo conditions")
	}
}

func TestOutboundRejectsIncompleteIPv4BeforePreviewAndSave(t *testing.T) {
	s := engineFixture(t)
	ctx := context.Background()
	o := createTestOutbound(t, s)
	edit := proxy.OutboundEdit{Config: o.Config, Version: o.Version}
	preview, err := s.PreviewOutbound(ctx, "admin", o.ID, edit)
	if err != nil {
		t.Fatal(err)
	}
	edit.Confirmation = preview.Confirmation
	edit.Config.Server = "188.239.1"
	if _, err := s.PreviewOutbound(ctx, "admin", o.ID, edit); !errors.Is(err, proxy.ErrInvalid) {
		t.Fatalf("preview returned %v", err)
	}
	if _, err := s.SaveOutbound(ctx, "admin", o.ID, edit); !errors.Is(err, proxy.ErrInvalid) {
		t.Fatalf("update returned %v", err)
	}
	edit.Config.Name = "New exit"
	edit.Config.Password = "test-password"
	if _, err := s.SaveOutbound(ctx, "admin", "", edit); !errors.Is(err, proxy.ErrInvalid) {
		t.Fatalf("create returned %v", err)
	}
	items, _, err := s.Outbounds(ctx, "admin", proxy.OutboundListQuery{Offset: 0, Limit: 10})
	if err != nil || len(items) != 1 || items[0].Version != o.Version || items[0].Config.Server != o.Config.Server {
		t.Fatal("rejected writes changed stored configuration", err)
	}
}

func TestShadowsocksCapabilityAndSecretLifecycle(t *testing.T) {
	s := engineFixture(t)
	ctx := context.Background()
	o, err := s.SaveOutbound(ctx, "admin", "", proxy.OutboundEdit{Config: proxy.OutboundConfig{Name: "SS", Type: "shadowsocks", Server: "localhost", ServerPort: 8388, Method: "aes-128-gcm", Password: "test-secret"}})
	if err != nil || !o.HasPassword || o.Config.Password != "" {
		t.Fatal("create or redact", err)
	}
	edit := proxy.OutboundEdit{Version: o.Version, Config: o.Config}
	edit.Config.Method = "aes-256-gcm"
	if _, err = s.PreviewOutbound(ctx, "admin", o.ID, edit); !errors.Is(err, proxy.ErrInvalid) {
		t.Fatal("cross-method reuse", err)
	}
	o = editTestOutbound(t, s, o, "proxy.example.org")
	d := saveEngine(t, s, "sing", outboundDraft(o))
	action := proxy.Action{Operation: "engine.apply", DraftVersion: d.Version, IdempotencyKey: "ss-apply", Confirm: true}
	if _, err = s.reviewedAction(ctx, "admin", "sing", action); !errors.Is(err, proxy.ErrShadowsocksUnavailable) {
		t.Fatal("legacy publish", err)
	}
	connect := func(ss bool) {
		t.Helper()
		caps := []string{v1.EngineCapability}
		if ss {
			caps = append(caps, v1.ShadowsocksOutboundCapability)
		}
		if err := s.Online(ctx, "node", v1.Hello{OS: "linux", Arch: "amd64", Capabilities: caps}); err != nil {
			t.Fatal(err)
		}
	}
	connect(true)
	if _, err = s.reviewedAction(ctx, "admin", "sing", action); err != nil {
		t.Fatal(err)
	}
	claim := func(session, want bool) *v1.TaskDispatch {
		t.Helper()
		caps := []string{v1.EngineCapability}
		if session {
			caps = append(caps, v1.ShadowsocksOutboundCapability)
		}
		dispatch, err := s.ClaimEngineCapabilities(ctx, "node", caps, false)
		if err != nil || (dispatch != nil) != want {
			t.Fatal("claim", session, want, err)
		}
		return dispatch
	}
	claim(false, false)
	connect(false)
	claim(true, false)
	connect(true)
	first := claim(true, true)
	if first.Engine.Outbounds[0].Password != "test-secret" || first.Engine.Routing.Final != o.ID {
		t.Fatal("stored password or default route lost")
	}
	replyEngine(t, s, first, "running")
	connect(false)
	before := countTasks(t, s)
	edit = proxy.OutboundEdit{Version: o.Version, Config: o.Config}
	edit.Config.Server = "new.example.org"
	preview, err := s.PreviewOutbound(ctx, "admin", o.ID, edit)
	if err != nil || len(preview.Impacts) != 1 || !preview.Impacts[0].RequiresAgentUpgrade {
		t.Fatal("missing upgrade requirement", err)
	}
	editTestOutbound(t, s, o, "new.example.org")
	claim(false, false)
	if countTasks(t, s) != before {
		t.Fatal("legacy reconnect queued incompatible update")
	}
	connect(true)
	next := claim(true, true)
	if next.Engine.Outbounds[0].Server != "new.example.org" {
		t.Fatal("newest target not resumed")
	}
}
