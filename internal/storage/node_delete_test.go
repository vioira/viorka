package storage

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/inventory"
	"github.com/vioira/viorka/internal/monitoring"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/subscription"
)

func deletionStore(t *testing.T) *Store {
	t.Helper()
	s, err := openFixtureDB(t, context.Background(), filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	defer recordFixtureTime(t, "sqlite.seed", time.Now())
	if err = s.Bootstrap(context.Background(), auth.User{ID: "admin", Username: "admin", Role: "admin", PasswordHash: "unused"}); err != nil {
		t.Fatal(err)
	}
	metricNode(t, s, "target")
	metricNode(t, s, "other")
	return s
}

func TestDeleteNodeCascadesAndPreservesAudit(t *testing.T) {
	s := deletionStore(t)
	ctx := context.Background()
	for _, node := range []string{"target", "other"} {
		statements := []string{
			`INSERT INTO agent_credentials(id,node_id,public_key,status,created_at) VALUES(?,?,hex(randomblob(32)),'active','now')`,
			`INSERT INTO agent_sessions(token_hash,node_id,expires_at) VALUES(?,?,'future')`,
			`INSERT INTO agent_challenges(id,node_id,message,expires_at) VALUES(?,?,'message','future')`,
			`INSERT INTO port_allocations(id,node_id,public_host,public_port,private_host,private_port,transport,owner,created_at) VALUES(?,?,'example.test',443,'127.0.0.1',443,'tcp','manual','now')`,
			`INSERT INTO notifications(id,node_id,created_at,message) VALUES(?,?,'now','offline')`,
		}
		for _, statement := range statements {
			if _, err := s.db.Exec(statement, node, node); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := s.CreateTask(ctx, "admin", node, "inspect"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.Exec(`UPDATE tasks SET state='succeeded'`); err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Truncate(time.Minute)
	rows := []monitoring.NodeHistory{historyFixture("target", at, 1), historyFixture("other", at, 1)}
	if err := s.SaveTelemetryHistory(ctx, rows, at); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteNode(ctx, "admin", "target"); err != nil {
		t.Fatal(err)
	}
	// A recorder flush captured before deletion must neither recreate history
	// nor prevent another node's buckets from being saved.
	if err := s.SaveTelemetryHistory(ctx, rows, at); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"agent_credentials", "agent_sessions", "agent_challenges", "port_allocations", "notifications", "tasks", "metrics_history"} {
		var removed, retained int
		if err := s.db.QueryRow(`SELECT count(*) FROM ` + table + ` WHERE node_id='target'`).Scan(&removed); err != nil {
			t.Fatal(err)
		}
		if err := s.db.QueryRow(`SELECT count(*) FROM ` + table + ` WHERE node_id='other'`).Scan(&retained); err != nil || removed != 0 || retained != 1 {
			t.Fatalf("%s: removed=%d retained=%d err=%v", table, removed, retained, err)
		}
	}
	var count int
	if err := s.db.QueryRow(`SELECT count(*) FROM audit_logs WHERE resource_id='target' AND action IN ('task.create','node.delete')`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("audit lost: %d %v", count, err)
	}
	if _, err := s.Node(ctx, "target"); !errors.Is(err, auth.ErrNotFound) {
		t.Fatal("node still exists", err)
	}
	if err := s.DeleteNode(ctx, "admin", "target"); !errors.Is(err, auth.ErrNotFound) {
		t.Fatal("repeat delete", err)
	}
}

func TestDeleteNodeRejectsDependencies(t *testing.T) {
	for name, statement := range map[string]string{
		"engine":        `INSERT INTO engines(id,node_id,name) VALUES('e','target','xray')`,
		"relay entry":   `INSERT INTO relay_routes(id,engine_id,landing_engine_id,landing_service_id,draft_version,draft_json) VALUES('r','entry','other-engine','svc',1,'{}')`,
		"relay landing": `INSERT INTO relay_routes(id,engine_id,landing_engine_id,landing_service_id,draft_version,draft_json) VALUES('r','other-engine','entry','svc',1,'{}')`,
		"revision":      `INSERT INTO config_revisions(id,node_id,resource_kind,resource_id,revision,sha256,desired_json,created_at) VALUES('r','target','shared_user','grant',1,'hash','{}','now')`,
	} {
		t.Run(name, func(t *testing.T) {
			s := deletionStore(t)
			if name == "relay entry" || name == "relay landing" {
				if _, err := s.db.Exec(`INSERT INTO engines(id,node_id,name,ownership) VALUES('entry','target','realm','managed'),('other-engine','other','xray','managed')`); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := s.db.Exec(statement); err != nil {
				t.Fatal(err)
			}
			if err := s.DeleteNode(context.Background(), "admin", "target"); !errors.Is(err, inventory.ErrNodeReferenced) {
				t.Fatal(err)
			}
			if _, err := s.Node(context.Background(), "target"); err != nil {
				t.Fatal("rejected deletion changed node", err)
			}
		})
	}
}

func TestDeleteNodeRejectsActiveTasks(t *testing.T) {
	for _, state := range []string{"queued", "dispatched", "accepted", "running"} {
		t.Run(state, func(t *testing.T) {
			s := deletionStore(t)
			ctx := context.Background()
			if _, err := s.CreateTask(ctx, "admin", "target", "inspect"); err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec(`UPDATE tasks SET state=?`, state); err != nil {
				t.Fatal(err)
			}
			if err := s.DeleteNode(ctx, "admin", "target"); !errors.Is(err, inventory.ErrNodeBusy) {
				t.Fatal(err)
			}
		})
	}
}

func TestDeleteNodeAuditFailureRollsBack(t *testing.T) {
	ctx := t.Context()
	s, edit := publishedSubscriptionFixture(t)
	sub, _, err := createTestSub(ctx, s, "admin", edit)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`CREATE TRIGGER fail_delete_audit BEFORE INSERT ON audit_logs WHEN NEW.action='node.delete' BEGIN SELECT RAISE(ABORT,'test failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteNode(ctx, "admin", "node"); err == nil || !strings.Contains(err.Error(), "test failure") {
		t.Fatal("expected audit failure", err)
	}
	if _, err := s.Node(ctx, "node"); err != nil {
		t.Fatal("failed transaction deleted node", err)
	}
	got, err := s.Subscription(ctx, "admin", sub.ID)
	if err != nil || got.Version != sub.Version || len(got.Services) != 1 || got.Services[0].Status != "available" {
		t.Fatal("failed transaction changed subscription", got, err)
	}
}

func TestDeleteNodeConcurrentTaskCreation(t *testing.T) {
	s := deletionStore(t)
	for i := 0; i < 20; i++ {
		id := auth.Random()
		metricNode(t, s, id)
		var deletion, creation error
		var wg sync.WaitGroup
		start := make(chan struct{})
		wg.Add(2)
		go func() { defer wg.Done(); <-start; deletion = s.DeleteNode(context.Background(), "admin", id) }()
		go func() {
			defer wg.Done()
			<-start
			_, creation = s.CreateTask(context.Background(), "admin", id, "inspect")
		}()
		close(start)
		wg.Wait()
		if deletion == nil && errors.Is(creation, auth.ErrNotFound) {
			continue
		}
		if creation == nil && errors.Is(deletion, inventory.ErrNodeBusy) {
			continue
		}
		t.Fatalf("non-atomic deletion/task creation: delete=%v create=%v", deletion, creation)
	}
}

func TestRetireOfflineNodeWithSharedService(t *testing.T) {
	ctx := t.Context()
	f := publishedSharedDispatch(t)
	s := f.store
	alice, err := f.enroll(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := f.enroll(ctx, "bob")
	if err != nil {
		t.Fatal(err)
	}
	f.claim(t, "ensure") // The Agent never returned the result of this grant.
	if err = s.ManagementDisconnected(ctx, "node"); err != nil {
		t.Fatal(err)
	}
	if err = s.Offline(ctx, "node"); err != nil {
		t.Fatal(err)
	}
	if err = s.DeleteNode(ctx, "admin", "node"); !errors.Is(err, inventory.ErrNodeBusy) {
		t.Fatal("ordinary deletion must still protect dispatched work", err)
	}
	if err = s.RetireOfflineNodes(ctx, "admin", []string{"node"}); err != nil {
		t.Fatal(err)
	}
	if err = s.RetireOfflineNodes(ctx, "admin", []string{"node"}); !errors.Is(err, auth.ErrNotFound) {
		t.Fatal("repeat retirement", err)
	}
	for _, table := range []string{"engines", "engine_operations", "engine_targets", "engine_port_reservations", "shared_user_grants", "shared_user_jobs", "config_revisions", "tasks", "subscription_service_links"} {
		var count int
		if err = s.db.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&count); err != nil || count != 0 {
			t.Fatalf("%s still has %d rows: %v", table, count, err)
		}
	}
	for _, id := range []string{alice, bob} {
		sub, err := s.Subscription(ctx, "admin", id)
		if err != nil || sub.Version != 2 || len(sub.Services) != 0 {
			t.Fatal("expected an empty subscription for each shared user", sub, err)
		}
	}
	var count int
	if err = s.db.QueryRowContext(ctx, `SELECT count(*) FROM engine_recovery_metadata WHERE engine_id='xray'`).Scan(&count); err != nil || count != 1 {
		t.Fatal("confirmed endpoint metadata was lost", err)
	}
	if err = s.db.QueryRowContext(ctx, `SELECT count(*) FROM audit_logs WHERE action='node.retire_offline' AND actor_id='admin' AND resource_type='node' AND resource_id='node'`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("expected one retirement audit, got %d: %v", count, err)
	}
}

func TestRetireOfflineNodeStateGuard(t *testing.T) {
	ctx := t.Context()
	s := engineFixture(t)
	if _, err := s.db.ExecContext(ctx, `INSERT INTO engines(id,node_id,name) VALUES('external','other','xray')`); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		state     string
		connected int
	}{{"online", 0}, {"pending", 0}, {"offline", 1}} {
		if _, err := s.db.ExecContext(ctx, `UPDATE nodes SET state=?,agent_management_connected=? WHERE id='other'`, tc.state, tc.connected); err != nil {
			t.Fatal(err)
		}
		if err := s.RetireOfflineNodes(ctx, "admin", []string{"other"}); !errors.Is(err, inventory.ErrNodeConnected) {
			t.Fatalf("state=%s connected=%d: %v", tc.state, tc.connected, err)
		}
	}
	if err := s.RevokeNode(ctx, "admin", "other"); err != nil {
		t.Fatal(err)
	}
	if err := s.RetireOfflineNodes(ctx, "operator", []string{"other"}); !errors.Is(err, proxy.ErrForbidden) {
		t.Fatal("operator could retire a revoked node", err)
	}
	if err := s.DeleteNode(ctx, "admin", "other"); !errors.Is(err, inventory.ErrNodeReferenced) {
		t.Fatal("ordinary deletion must still protect external engines", err)
	}
	if err := s.RetireOfflineNodes(ctx, "admin", []string{"other"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Node(ctx, "other"); !errors.Is(err, auth.ErrNotFound) {
		t.Fatal("revoked node was not removed", err)
	}
}

func TestRetireOfflineNodeRelayDependencies(t *testing.T) {
	ctx := t.Context()
	s, route, edit := relayFixture(t)
	task, err := s.PublishRelay(ctx, "admin", route.ID, reviewRelay(route, "publish"))
	if err != nil {
		t.Fatal(err)
	}
	replyRelay(t, s, task.ID, 1, "running")
	route, err = s.RelayRoute(ctx, "admin", route.ID)
	if err != nil {
		t.Fatal(err)
	}
	passPublicProbe(t, s, route)
	edit.Services = []subscription.ServiceRef{
		{NodeID: "other", EngineID: "realm", ServiceID: route.ID},
		{NodeID: "node", EngineID: "sing", ServiceID: "two"},
	}
	sub, token, err := createTestSub(ctx, s, "admin", edit)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.ManagementDisconnected(ctx, "node"); err != nil {
		t.Fatal(err)
	}
	if err = s.Offline(ctx, "node"); err != nil {
		t.Fatal(err)
	}
	if err = s.RetireOfflineNodes(ctx, "admin", []string{"node"}); !errors.Is(err, inventory.ErrNodeRelayLanding) {
		t.Fatal("removed a landing used by another node", err)
	}
	if got, err := s.Subscription(ctx, "admin", sub.ID); err != nil || got.Version != sub.Version || len(got.Services) != 2 {
		t.Fatal("blocked removal changed subscription", got, err)
	}
	if err = s.ManagementDisconnected(ctx, "other"); err != nil {
		t.Fatal(err)
	}
	if err = s.Offline(ctx, "other"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.WithdrawRelay(ctx, "admin", route.ID, proxy.RelayAction{Version: route.Draft.Version, RequestKey: "withdraw"}); err != nil {
		t.Fatal(err)
	}
	// The draft now names a different landing. The last applied publication
	// still uses the old one until the entry confirms the withdrawal.
	if _, err = s.db.ExecContext(ctx, `INSERT INTO engines(id,node_id,name,ownership) VALUES('replacement','other','xray','managed');
		UPDATE relay_routes SET landing_engine_id='replacement', draft_json=json_set(draft_json,'$.landing_engine_id','replacement')`); err != nil {
		t.Fatal(err)
	}
	if err = s.RetireOfflineNodes(ctx, "admin", []string{"node"}); !errors.Is(err, inventory.ErrNodeRelayLanding) {
		t.Fatal("ignored an unconfirmed withdrawal", err)
	}
	if err = s.RetireOfflineNodes(ctx, "admin", []string{"other"}); err != nil {
		t.Fatal("could not retire relay entry", err)
	}
	var count int
	if err = s.db.QueryRowContext(ctx, `SELECT count(*) FROM relay_routes`).Scan(&count); err != nil || count != 0 {
		t.Fatal("entry route survived", err)
	}
	if e, err := s.Engine(ctx, "admin", "sing"); err != nil || e.Status != "running" {
		t.Fatal("retiring entry affected the landing", err)
	}
	got, err := s.Subscription(ctx, "admin", sub.ID)
	if err != nil || got.Version != sub.Version+1 || len(got.Services) != 1 || got.Services[0].ServiceRef != edit.Services[1] {
		t.Fatal("expected only the other node's direct service", got, err)
	}
	result, err := s.FetchSubscription(ctx, token, "clash-verge", "")
	if err != nil || !strings.Contains(string(result.Body), "node / two") || strings.Contains(string(result.Body), "relay.example") {
		t.Fatal("original link did not export the remaining service", err)
	}
	if err = s.RetireOfflineNodes(ctx, "admin", []string{"node"}); err != nil {
		t.Fatal("landing still blocked after removing entry", err)
	}
}

func TestRetireOfflineNodesRelayCycle(t *testing.T) {
	ctx := t.Context()
	s := engineFixture(t)
	group := []string{"node", "other"}
	sub, _, err := createTestSub(ctx, s, "admin", subscription.Edit{Name: "relay", Port: 7890, RuleIDs: []string{"mihomo"}})
	if err != nil {
		t.Fatal(err)
	}
	// Each node runs a Realm entry that forwards to the other node's Xray.
	if _, err := s.db.ExecContext(ctx, `
		UPDATE nodes SET state='offline',agent_management_connected=0;
		INSERT INTO engines(id,node_id,name,ownership) VALUES
			('other-realm','other','realm','managed'),('other-xray','other','xray','managed');
		INSERT INTO relay_routes(id,engine_id,landing_engine_id,landing_service_id,draft_version,draft_json,target_revision) VALUES
			('forward','realm','other-xray','svc',1,'{"landing_engine_id":"other-xray","landing_service_id":"svc"}',1),
			('reverse','other-realm','xray','svc',1,'{"landing_engine_id":"xray","landing_service_id":"svc"}',1);
		INSERT INTO tasks(id,node_id,task_type,idempotency_key,state,created_at,updated_at)
			SELECT r.id,e.node_id,'engine.apply',r.id,'succeeded','now','now' FROM relay_routes r JOIN engines e ON e.id=r.engine_id;
		INSERT INTO relay_publications(route_id,revision,draft_version,path_json,task_id,operation,request_key)
			SELECT id,1,1,draft_json,id,'publish',id FROM relay_routes`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO subscription_service_links(subscription_id,node_id,engine_id,service_id,position,assigned_at)
		VALUES(?,'node','realm','forward',0,?), (?,'other','other-realm','reverse',1,?)`, sub.ID, now(), sub.ID, now()); err != nil {
		t.Fatal(err)
	}
	checkGroup := func(nodes, publications, audits int) {
		t.Helper()
		var n, p, a int
		err := s.db.QueryRowContext(ctx, `SELECT
			(SELECT count(*) FROM nodes WHERE id IN ('node','other')),
			(SELECT count(*) FROM relay_publications),
			(SELECT count(*) FROM audit_logs WHERE action='node.retire_offline')`).Scan(&n, &p, &a)
		if err != nil || n != nodes || p != publications || a != audits {
			t.Fatalf("nodes=%d publications=%d retirement audits=%d: %v", n, p, a, err)
		}
	}
	for _, id := range group {
		if err := s.RetireOfflineNodes(ctx, "admin", []string{id}); !errors.Is(err, inventory.ErrNodeRelayLanding) {
			t.Fatal("retired only one side of a relay cycle", err)
		}
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE nodes SET agent_management_connected=1 WHERE id='other'`); err != nil {
		t.Fatal(err)
	}
	if err := s.RetireOfflineNodes(ctx, "admin", group); !errors.Is(err, inventory.ErrNodeConnected) {
		t.Fatal("ignored the second node's management connection", err)
	}
	checkGroup(2, 2, 0)
	if err := s.ManagementDisconnected(ctx, "other"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO nodes(id,name,kind,state,created_at) VALUES('outside','outside','vps','online','now');
		INSERT INTO engines(id,node_id,name,ownership) VALUES('outside-realm','outside','realm','managed');
		INSERT INTO relay_routes(id,engine_id,landing_engine_id,landing_service_id,draft_version,draft_json)
			VALUES('incoming','outside-realm','other-xray','svc',1,'{}')`); err != nil {
		t.Fatal(err)
	}
	if err := s.RetireOfflineNodes(ctx, "admin", group); !errors.Is(err, inventory.ErrNodeRelayLanding) {
		t.Fatal("ignored a relay from outside the selected group", err)
	}
	checkGroup(2, 2, 0)
	if err := s.DeleteRelay(ctx, "admin", "incoming", 1); err != nil {
		t.Fatal("external draft was not preserved", err)
	}
	if err := s.RetireOfflineNodes(ctx, "admin", group); err != nil {
		t.Fatal(err)
	}
	checkGroup(0, 0, 2)
	if got, err := s.Subscription(ctx, "admin", sub.ID); err != nil || len(got.Services) != 0 || got.Version != sub.Version+1 {
		t.Fatal("retiring both nodes must update the subscription once", got, err)
	}
	if _, err := s.Node(ctx, "outside"); err != nil {
		t.Fatal("retirement affected an unselected node", err)
	}
}

func TestRetireOfflineNodeAuditRollback(t *testing.T) {
	ctx := t.Context()
	s := deletionStore(t)
	task, err := s.CreateTask(ctx, "admin", "target", "inspect")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.ExecContext(ctx, `UPDATE nodes SET state='offline' WHERE id='target';
		CREATE TRIGGER fail_retire_audit BEFORE INSERT ON audit_logs WHEN NEW.action='node.retire_offline' BEGIN SELECT RAISE(ABORT,'retirement audit failed'); END`); err != nil {
		t.Fatal(err)
	}
	if err = s.RetireOfflineNodes(ctx, "admin", []string{"target"}); err == nil || !strings.Contains(err.Error(), "retirement audit failed") {
		t.Fatalf("expected an audit failure: %v", err)
	}
	if got, err := s.Task(ctx, task.ID); err != nil || got.State != "queued" {
		t.Fatal("failed retirement removed node or changed its task", err)
	}
}
