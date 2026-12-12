package storage

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/subscription"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func restoredSubscriptionFixture(t *testing.T) (*Store, subscription.Subscription, string, v1.EngineCommand) {
	t.Helper()
	ctx := context.Background()
	s, edit := publishedSubscriptionFixture(t)
	item, _, err := createTestSub(ctx, s, "admin", edit)
	if err != nil {
		t.Fatal(err)
	}
	var encrypted string
	if err = s.db.QueryRow(`SELECT command_encrypted FROM engine_operations WHERE engine_id='sing' AND operation='engine.apply' ORDER BY revision DESC LIMIT 1`).Scan(&encrypted); err != nil {
		t.Fatal(err)
	}
	raw, err := s.openEngine("sing", encrypted)
	if err != nil {
		t.Fatal(err)
	}
	var current v1.EngineCommand
	if err = json.Unmarshal(raw, &current); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "restored.db")
	if err = s.Backup(ctx, path); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path+".engine-key", s.engineKey, 0600); err != nil {
		t.Fatal(err)
	}
	if err = PrepareRestoredSnapshot(ctx, path); err != nil {
		t.Fatal(err)
	}
	restored, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { restored.Close() })
	if err = restored.Online(ctx, "node", v1.Hello{OS: "linux", Arch: "amd64", Capabilities: []string{v1.EngineCapability}}); err != nil {
		t.Fatal(err)
	}
	item, err = restored.Subscription(ctx, "admin", item.ID)
	if err != nil {
		t.Fatal(err)
	}
	token, err := restored.RotateSubscription(ctx, "admin", item.ID, item.Version, false)
	if err != nil {
		t.Fatal(err)
	}
	return restored, item, token, current
}

func recoveryDispatch(t *testing.T, s *Store) *v1.TaskDispatch {
	t.Helper()
	ctx := context.Background()
	task, err := s.EngineAction(ctx, "admin", "sing", proxy.Action{Operation: "engine.inspect", RecoveryCheck: true, IdempotencyKey: "recovery-check", Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	dispatch, err := s.ClaimEngineCapabilities(ctx, "node", []string{v1.EngineCapability}, false)
	if err != nil || dispatch == nil || dispatch.TaskID != task.ID || !dispatch.Engine.RecoveryCheck {
		t.Fatalf("recovery dispatch: %+v %v", dispatch, err)
	}
	return dispatch
}

func recoveryReply(d *v1.TaskDispatch, actual *v1.EngineCommand) v1.TaskReply {
	revision := actual.Revision
	return v1.TaskReply{TaskID: d.TaskID, ResourceID: d.ResourceID, Attempt: *d.Attempt, State: "succeeded", Engine: &v1.EngineResult{Name: d.Engine.Name, Version: d.Engine.Version, Revision: d.Engine.Revision, Status: "running", Recovery: &v1.EngineRecovery{EngineID: d.ResourceID, Command: actual, Status: "running"}, RecoveryRevision: &revision}}
}

func TestSubscriptionRecoveryPageLookahead(t *testing.T) {
	parallelSQLiteFixture(t)
	s := engineFixture(t)
	ctx := context.Background()
	if _, err := s.db.ExecContext(ctx, `INSERT INTO subscription_restore_engines(engine_id, restored_at, state) VALUES ('sing', ?, 'pending'), ('xray', ?, 'pending')`, now(), now()); err != nil {
		t.Fatal(err)
	}
	full, next, err := s.SubscriptionRecoveries(ctx, "admin", 0, 2)
	if err != nil || len(full) != 2 || full[0].EngineID != "sing" || full[1].EngineID != "xray" || next != 2 {
		t.Fatalf("exactly full page: %v, total %d, error %v", full, next, err)
	}
	first, next, err := s.SubscriptionRecoveries(ctx, "admin", 0, 1)
	if err != nil || len(first) != 1 || first[0].EngineID != "sing" || next != 2 {
		t.Fatalf("page with lookahead: %v, total %d, error %v", first, next, err)
	}
	last, next, err := s.SubscriptionRecoveries(ctx, "admin", 1, 1)
	if err != nil || len(last) != 1 || last[0].EngineID != "xray" || next != 2 {
		t.Fatalf("final page: %v, total %d, error %v", last, next, err)
	}
}

func TestSubscriptionRecoveryMatchAndEndpointConfirmation(t *testing.T) {
	parallelSQLiteFixture(t)
	ctx := context.Background()
	s, _, token, actual := restoredSubscriptionFixture(t)
	d := recoveryDispatch(t, s)
	actual.Revision = d.Engine.Revision + 40 // The Agent is ahead of the restored Panel.
	r := recoveryReply(d, &actual)
	if err := s.Reply(ctx, "other", "task.result", r); !errors.Is(err, auth.ErrNotFound) {
		t.Fatalf("cross-node recovery result accepted: %v", err)
	}
	if err := s.Reply(ctx, "node", "task.result", r); err != nil {
		t.Fatal(err)
	}
	status, err := s.SubscriptionRecovery(ctx, "admin", "sing")
	if err != nil || status.State != "matched" || status.ObservedRevision != int64(actual.Revision) || status.DraftNeedsReview || len(status.Services) != 2 {
		t.Fatalf("recovery status: %+v %v", status, err)
	}
	if service := status.Services[0]; service.ListenPort != 8443 || service.PublicHost != "example.net" || service.PublicPort != 443 {
		t.Fatalf("wrong listener or stored endpoint: %+v", service)
	}
	for _, tc := range []struct {
		name, domain, inventory, want string
	}{
		{"domain", "node.example.net", `{"public_ipv4":"198.51.100.10","public_ipv6":"2001:db8::10"}`, "node.example.net"},
		{"IPv4", "", `{"public_ipv4":"198.51.100.10","public_ipv6":"2001:db8::10"}`, "198.51.100.10"},
		{"IPv6", "", `{"public_ipv4":"","public_ipv6":"2001:db8::10"}`, "2001:db8::10"},
		{"missing address", "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := s.db.Exec(`UPDATE nodes SET domain=?,inventory_json=nullif(?,'') WHERE id='node'`, tc.domain, tc.inventory); err != nil {
				t.Fatal(err)
			}
			items, _, err := s.SubscriptionRecoveries(ctx, "admin", 0, 20)
			if err != nil || len(items) == 0 {
				t.Fatalf("list recovery items: %+v %v", items, err)
			}
			for _, item := range items {
				if item.NodePublicHost != tc.want {
					t.Fatalf("node address suggestion: got %q, want %q", item.NodePublicHost, tc.want)
				}
			}
		})
	}
	if _, err = s.FetchSubscription(ctx, token, "clash-verge", ""); !errors.Is(err, subscription.ErrNoServices) {
		t.Fatalf("unconfirmed endpoint exported: %v", err)
	}
	if err = s.ConfirmSubscriptionEndpoint(ctx, "admin", "sing", "one", "example.net", 443, "example.net", 443, true); err != nil {
		t.Fatal(err)
	}
	result, err := s.FetchSubscription(ctx, token, "clash-verge", "")
	if err != nil || !strings.Contains(string(result.Body), actual.Services[0].Uuid) || strings.Contains(string(result.Body), actual.Services[1].Uuid) {
		t.Fatalf("wrong credential scope: %s %v", result.Body, err)
	}
	var taskResult, sealed string
	if err = s.db.QueryRow(`SELECT result_json FROM tasks WHERE id=?`, d.TaskID).Scan(&taskResult); err != nil {
		t.Fatal(err)
	}
	if err = s.db.QueryRow(`SELECT observed_encrypted FROM subscription_restore_engines WHERE engine_id='sing'`).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(taskResult, actual.Services[0].Uuid) || strings.Contains(taskResult, actual.Services[0].PrivateKey) || strings.Contains(sealed, actual.Services[0].PrivateKey) {
		t.Fatal("recovery secret escaped encrypted storage")
	}
}

func TestSubscriptionRecoveryMismatchRequiresExplicitAdoption(t *testing.T) {
	parallelSQLiteFixture(t)
	ctx := context.Background()
	s, _, token, actual := restoredSubscriptionFixture(t)
	d := recoveryDispatch(t, s)
	actual.Revision = d.Engine.Revision + 10
	actual.Services[0].Uuid = "bf000d23-0752-40b4-affe-68f7707a9661"
	actual.Services[0].ListenPort = 8843
	if err := s.Reply(ctx, "node", "task.result", recoveryReply(d, &actual)); err != nil {
		t.Fatal(err)
	}
	status, err := s.SubscriptionRecovery(ctx, "admin", "sing")
	if err != nil || status.State != "mismatch" || !status.Services[0].CredentialsChanged || status.Services[0].ListenPort != 8843 {
		t.Fatalf("mismatch not presented: %+v %v", status, err)
	}
	if _, err = s.FetchSubscription(ctx, token, "clash-verge", ""); !errors.Is(err, subscription.ErrNoServices) {
		t.Fatalf("mismatched credentials exported: %v", err)
	}
	if err = s.AdoptSubscriptionRecovery(ctx, "admin", "sing", d.TaskID, false); !errors.Is(err, subscription.ErrInvalid) {
		t.Fatalf("unconfirmed adoption accepted: %v", err)
	}
	if err = s.AdoptSubscriptionRecovery(ctx, "admin", "sing", "other-task", true); !errors.Is(err, subscription.ErrConflict) {
		t.Fatalf("wrong task adopted: %v", err)
	}
	if err = s.AdoptSubscriptionRecovery(ctx, "admin", "sing", d.TaskID, true); err != nil {
		t.Fatal(err)
	}
	status, err = s.SubscriptionRecovery(ctx, "admin", "sing")
	if err != nil || status.State != "matched" || !status.DraftNeedsReview || len(status.Services) == 0 || status.Services[0].ListenPort != 8843 {
		t.Fatalf("adoption did not preserve review requirement: %+v %v", status, err)
	}
	if _, err = s.reviewedAction(ctx, "admin", "sing", proxy.Action{Operation: "engine.apply", DraftVersion: 1, IdempotencyKey: "stale", Confirm: true}); !errors.Is(err, proxy.ErrConflict) {
		t.Fatalf("stale restored draft could be applied: %v", err)
	}
	checkSingleMemberAvailability(t, s, false)
	if err = s.ConfirmSubscriptionEndpoint(ctx, "admin", "sing", "one", "example.net", 443, "example.net", 443, true); err != nil {
		t.Fatal(err)
	}
	result, err := s.FetchSubscription(ctx, token, "clash-verge", "")
	if err != nil || !strings.Contains(string(result.Body), actual.Services[0].Uuid) {
		t.Fatalf("did not use current node credential: %s %v", result.Body, err)
	}
	// The observation still wins after a divergent target is staged. The list
	// must keep using the confirmed, adopted credential without decrypting it.
	if _, err = s.db.ExecContext(ctx, `UPDATE subscription_restore_endpoints SET export_metadata=NULL WHERE engine_id='sing'`); err != nil {
		t.Fatal(err)
	}
	if err = s.backfillExportMetadata(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.ExecContext(ctx, `UPDATE engine_targets SET revision=revision+1,public_snapshot='{"services":[]}',export_metadata='{"services":{}}' WHERE engine_id='sing'`); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.ExecContext(ctx, `UPDATE subscription_restore_engines SET observed_encrypted='no decryption allowed' WHERE engine_id='sing'`); err != nil {
		t.Fatal(err)
	}
	checkSingleMemberAvailability(t, s, true)
	if _, err = s.db.ExecContext(ctx, `DELETE FROM subscription_restore_endpoints WHERE engine_id='sing'`); err != nil {
		t.Fatal(err)
	}
	checkSingleMemberAvailability(t, s, false)

}

func TestSubscriptionRecoveryShowsServicesPublishedAfterRestore(t *testing.T) {
	parallelSQLiteFixture(t)
	ctx := context.Background()
	s, _, _, actual := restoredSubscriptionFixture(t)
	d := recoveryDispatch(t, s)
	if err := s.Reply(ctx, "node", "task.result", recoveryReply(d, &actual)); err != nil {
		t.Fatal(err)
	}
	engine, err := s.Engine(ctx, "admin", "sing")
	if err != nil {
		t.Fatal(err)
	}
	engine.Draft.Services = append(engine.Draft.Services, sampleService("three", 10443))
	draft := saveEngine(t, s, "sing", engine.Draft)
	apply := actionEngine(t, s, "sing", "post-restore-publish", "engine.apply", draft.Version)
	replyEngine(t, s, apply, "running")
	status, err := s.SubscriptionRecovery(ctx, "admin", "sing")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, service := range status.Services {
		if service.ID == "three" && service.Enabled && service.PublicHost == "example.net" && !service.Confirmed {
			found = true
		}
	}
	if !found {
		t.Fatalf("newly published endpoint cannot be confirmed: %+v", status.Services)
	}
	if err = s.ConfirmSubscriptionEndpoint(ctx, "admin", "sing", "three", "example.net", 443, "example.net", 443, true); err != nil {
		t.Fatal(err)
	}
	items, _, err := s.SubscriptionCandidates(ctx, "admin", 0, 20, "")
	if err != nil {
		t.Fatal(err)
	}
	found = false
	for _, item := range items {
		if item.ServiceID == "three" {
			if item.Protocol != "vless" {
				t.Fatalf("unexpected candidate protocol: %q", item.Protocol)
			}
			found = true
		}
	}
	if !found {
		t.Fatal("confirmed newly published service was not selectable")
	}
}

func TestSubscriptionRecoveryCanAdoptAnEmptyManagedEngine(t *testing.T) {
	parallelSQLiteFixture(t)
	ctx := context.Background()
	s, _, token, actual := restoredSubscriptionFixture(t)
	d := recoveryDispatch(t, s)
	actual.Services = []*v1.EngineService{}
	actual.RunIntent = "stopped"
	reply := recoveryReply(d, &actual)
	reply.Engine.Status = "stopped"
	reply.Engine.Recovery.Status = "stopped"
	if err := s.Reply(ctx, "node", "task.result", reply); err != nil {
		t.Fatal(err)
	}
	status, err := s.SubscriptionRecovery(ctx, "admin", "sing")
	if err != nil || status.State != "mismatch" {
		t.Fatalf("empty node state was not presented for review: %+v %v", status, err)
	}
	if err = s.AdoptSubscriptionRecovery(ctx, "admin", "sing", d.TaskID, true); err != nil {
		t.Fatal(err)
	}
	status, err = s.SubscriptionRecovery(ctx, "admin", "sing")
	if err != nil || status.State != "matched" || !status.DraftNeedsReview || len(status.Services) != 0 {
		t.Fatalf("empty state was not adopted: %+v %v", status, err)
	}
	if _, err = s.FetchSubscription(ctx, token, "clash-verge", ""); !errors.Is(err, subscription.ErrNoServices) {
		t.Fatalf("removed service remained exportable: %v", err)
	}
}

func TestSubscriptionRecoveryAbsentThenPublish(t *testing.T) {
	parallelSQLiteFixture(t)
	ctx := context.Background()
	s, item, token, actual := restoredSubscriptionFixture(t)
	d := recoveryDispatch(t, s)
	r := recoveryReply(d, &actual)
	r.Engine.Recovery = nil
	r.Engine.Status = "not_installed"
	if err := s.Reply(ctx, "node", "task.result", r); err != nil {
		t.Fatal(err)
	}
	install := actionEngine(t, s, "sing", "reinstall", "engine.install", 0)
	replyEngine(t, s, install, "installed")
	e, err := s.Engine(ctx, "admin", "sing")
	if err != nil {
		t.Fatal(err)
	}
	draft := saveEngine(t, s, "sing", e.Draft)
	apply := actionEngine(t, s, "sing", "republish", "engine.apply", draft.Version)
	replyEngine(t, s, apply, "stopped")
	status, err := s.SubscriptionRecovery(ctx, "admin", "sing")
	if err != nil {
		t.Fatal(err)
	}
	if len(status.Services) != 2 || status.Services[0].Confirmed {
		t.Fatal("newly published endpoints must be visible and unconfirmed")
	}
	if _, err = s.FetchSubscription(ctx, token, "clash-verge", ""); !errors.Is(err, subscription.ErrNoServices) {
		t.Fatalf("unconfirmed services exported: %v", err)
	}
	if err = s.ConfirmSubscriptionEndpoint(ctx, "admin", "sing", "one", "example.net", 443, "example.net", 443, true); err != nil {
		t.Fatal(err)
	}
	// Uninstall invalidates the old selection even after endpoint confirmation.
	if _, err = s.FetchSubscription(ctx, token, "clash-verge", ""); !errors.Is(err, subscription.ErrNoServices) {
		t.Fatalf("old selection revived: %v", err)
	}
	ref := subscription.ServiceRef{NodeID: "node", EngineID: "sing", ServiceID: "one"}
	_, _, err = s.SaveSubscription(ctx, "admin", item.ID, subscription.Edit{Name: item.Name, Port: item.Port, Version: item.Version + 1, RuleIDs: item.RuleIDs, Services: []subscription.ServiceRef{ref}, Reselect: []subscription.ServiceRef{ref}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.FetchSubscription(ctx, token, "clash-verge", ""); err != nil {
		t.Fatal(err)
	}
}

func TestSubscriptionRecoveryRoutingPreview(t *testing.T) {
	parallelSQLiteFixture(t)
	ctx := context.Background()
	s, _, _, actual := restoredSubscriptionFixture(t)
	actual.Outbounds = []*v1.EngineOutbound{{ID: "exit", Name: "出口", Type: "socks", Server: "proxy.example.net", ServerPort: 1080, Username: "private-user", Password: "private-password"}}
	actual.Routing = &v1.EngineRouting{OutboundIds: []string{"exit"}, Final: "exit", Rules: []*v1.EngineRouteRule{}}
	d := recoveryDispatch(t, s)
	if err := s.Reply(ctx, "node", "task.result", recoveryReply(d, &actual)); err != nil {
		t.Fatal(err)
	}
	status, err := s.SubscriptionRecovery(ctx, "admin", "sing")
	if err != nil {
		t.Fatal(err)
	}
	if status.State != "mismatch" || status.Services[0].Change != "unchanged" {
		t.Fatal("expected routing-only mismatch")
	}
	foundExit, foundFinal := false, false
	for _, change := range status.Changes {
		if change.Resource == "出口 / exit" && change.Field == "服务器" && change.After == "proxy.example.net" {
			foundExit = true
		}
		if change.Resource == "分流" && change.Field == "默认出口" && change.After == "exit" {
			foundFinal = true
		}
	}
	if !foundExit || !foundFinal {
		t.Fatal("routing-only change has no actionable preview")
	}
	raw, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"private-user", "private-password", actual.Services[0].Uuid, actual.Services[0].PrivateKey} {
		if strings.Contains(string(raw), secret) {
			t.Fatal("preview leaked a credential")
		}
	}
	if err = s.AdoptSubscriptionRecovery(ctx, "admin", "sing", d.TaskID, false); !errors.Is(err, subscription.ErrInvalid) {
		t.Fatal("adoption bypassed confirmation")
	}
}

func TestRecoveryChangesFieldsAndRedaction(t *testing.T) {
	before := v1.EngineCommand{Services: []*v1.EngineService{{ID: "one", ListenHost: "0.0.0.0", ListenPort: 443, TargetHost: "before.example", Uuid: "secret-before"}}, Routing: &v1.EngineRouting{Final: "direct", Rules: []*v1.EngineRouteRule{{ID: "a", Outbound: "direct"}, {ID: "b", Outbound: "reject"}}}}
	after := v1.EngineCommand{Services: []*v1.EngineService{{ID: "one", ListenHost: "::", ListenPort: 8443, TargetHost: "after.example", Uuid: "secret-after"}, {ID: "new", Name: "新增"}}, Routing: &v1.EngineRouting{Final: "reject", Rules: []*v1.EngineRouteRule{{ID: "b", Outbound: "reject"}, {ID: "a", Outbound: "reject", Geoip: []string{"cn"}, Geosite: []string{"google"}}}}}
	changes := recoveryChanges(before, after)
	want := map[string]bool{"监听地址": false, "监听端口": false, "目标地址": false, "凭证": false, "规则顺序": false, "出口": false, "GeoIP": false, "GeoSite": false}
	for _, c := range changes {
		if _, ok := want[c.Field]; ok {
			want[c.Field] = true
		}
	}
	for field, found := range want {
		if !found {
			t.Errorf("missing %s", field)
		}
	}
	raw, _ := json.Marshal(changes)
	if strings.Contains(string(raw), "secret-") {
		t.Fatal("raw credentials exposed")
	}
	if len(recoveryChanges(before, before)) != 0 {
		t.Fatal("identical configuration reported changes")
	}
	reverse := recoveryChanges(after, before)
	found := false
	for _, c := range reverse {
		if c.Resource == "服务 / new" && c.After == "不存在" {
			found = true
		}
	}
	if !found {
		t.Fatal("removed service not shown")
	}
}

func TestPlainProxyRecoveryMasksUsernameChange(t *testing.T) {
	service := v1.EngineService{ID: "office", Protocol: "socks5", Username: "original-user", Password: "same-secret"}
	observed := service
	observed.Username = "recovered-user"
	changes := recoveryChanges(
		v1.EngineCommand{Services: []*v1.EngineService{&service}},
		v1.EngineCommand{Services: []*v1.EngineService{&observed}},
	)
	if len(changes) != 1 || changes[0].Field != "凭证" || changes[0].Before != "已隐藏" || changes[0].After != "已变化（值已隐藏）" {
		t.Fatal("expected one masked credential change")
	}
}
