package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/realtime"
	"github.com/vioira/viorka/internal/scheduler"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func (s *Store) reviewedAction(ctx context.Context, actor, id string, a proxy.Action) (scheduler.Task, error) {
	if a.Operation == "engine.apply" {
		review, err := s.RelayImpacts(ctx, actor, id, a.RotateServiceID, a.RestorePrevious)
		if err != nil {
			return scheduler.Task{}, err
		}
		a.ImpactSnapshot = review.Snapshot
	}
	return s.EngineAction(ctx, actor, id, a)
}

func engineFixture(t *testing.T) *Store {
	t.Helper()
	s, err := openRepositoryTestStore(t, filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	defer recordFixtureTime(t, "repository.engine_seed", time.Now())
	_, err = s.db.Exec(`INSERT INTO users(id,username,password_hash,role,created_at) VALUES('admin','admin','hash','admin','now'),('operator','operator','hash','operator','now'),('viewer','viewer','hash','viewer','now');
 INSERT INTO nodes(id,name,kind,state,os,arch,engine_capable,agent_management_connected,created_at) VALUES('node','node','vps','online','linux','amd64',1,1,'now'),('other','other','nat','online','linux','amd64',1,1,'now');
 INSERT INTO engines(id,node_id,name,version,ownership,status) VALUES('sing','node','sing-box','1.14.5','managed','installed'),('xray','node','xray','26.10.31','managed','installed'),('realm','node','realm','2.9.6','managed','installed');`)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
func sampleService(id string, port int) proxy.Service {
	return proxy.Service{ID: id, Name: id, Enabled: true, ListenHost: "0.0.0.0", ListenPort: port, TargetHost: "example.com", TargetPort: 443, ServerName: "example.com", PublicHost: "example.net", PublicPort: 443}
}
func saveEngine(t *testing.T, s *Store, id string, d proxy.Draft) proxy.Draft {
	t.Helper()
	d, err := s.SaveEngineDraft(context.Background(), "admin", id, d)
	if err != nil {
		t.Fatal(err)
	}
	return d
}
func actionEngine(t *testing.T, s *Store, id, key, op string, version int64) *v1.TaskDispatch {
	t.Helper()
	ctx := context.Background()
	task, err := s.reviewedAction(ctx, "admin", id, proxy.Action{Operation: op, DraftVersion: version, IdempotencyKey: key, Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.ClaimEngineCapabilities(ctx, "node", []string{v1.EngineCapability}, false)
	if err != nil || d == nil || d.TaskID != task.ID {
		t.Fatalf("dispatch: %+v %v", d, err)
	}
	return d
}
func replyEngine(t *testing.T, s *Store, d *v1.TaskDispatch, status string) {
	t.Helper()
	r := v1.TaskReply{TaskID: d.TaskID, ResourceID: d.ResourceID, Attempt: *d.Attempt, State: "succeeded", Engine: &v1.EngineResult{Name: d.Engine.Name, Version: d.Engine.Version, Revision: d.Engine.Revision, Status: status}}
	if d.Engine.InspectInstalledRevision(d.Operation) && status != "not_installed" {
		revision := uint64(engineAt(t, s, d.ResourceID).ObservedRevision)
		r.Engine.InstalledRevision = &revision
	}
	if err := s.Reply(context.Background(), "node", "task.result", r); err != nil {
		t.Fatal(err)
	}
}
func TestEngineDraftCASAndSharedPortReservations(t *testing.T) {
	s := engineFixture(t)
	ctx := context.Background()
	d := proxy.Draft{Services: []proxy.Service{sampleService("first", 8443)}}
	saved := saveEngine(t, s, "sing", d)
	if _, err := s.SaveEngineDraft(ctx, "admin", "sing", d); !errors.Is(err, proxy.ErrConflict) {
		t.Fatalf("stale accepted %v", err)
	}
	other := d
	other.Services = []proxy.Service{sampleService("other", 8443)}
	other.Services[0].ListenHost = "127.0.0.1"
	if _, err := s.SaveEngineDraft(ctx, "admin", "xray", other); !errors.Is(err, proxy.ErrConflict) {
		t.Fatalf("wildcard conflict %v", err)
	}
	saved.Services[0].Enabled = false
	saveEngine(t, s, "sing", saved)
	if _, err := s.SaveEngineDraft(ctx, "admin", "xray", other); !errors.Is(err, proxy.ErrConflict) {
		t.Fatalf("disabled released port %v", err)
	}
	d = proxy.Draft{Services: []proxy.Service{sampleService("v6", 9443)}}
	d.Services[0].ListenHost = "::"
	saveEngine(t, s, "xray", d)
	var wins int
	var mu sync.Mutex
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.SaveEngineDraft(ctx, "admin", "xray", proxy.Draft{Version: 1, Services: d.Services})
			if err == nil {
				mu.Lock()
				wins++
				mu.Unlock()
			} else if !errors.Is(err, proxy.ErrConflict) {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if wins != 1 {
		t.Fatalf("CAS winners %d", wins)
	}
}
func TestEngineAuthorizationAndAtomicSubmission(t *testing.T) {
	s := engineFixture(t)
	ctx := context.Background()
	if _, err := s.Engines(ctx, "operator", "node"); !errors.Is(err, proxy.ErrForbidden) {
		t.Fatal(err)
	}
	if err := s.SetEngineGrant(ctx, "admin", "node", proxy.Grant{UserID: "operator", CanManage: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Engines(ctx, "operator", "other"); !errors.Is(err, proxy.ErrForbidden) {
		t.Fatal("cross node access")
	}
	if _, err := s.InstallEngine(ctx, "operator", "node", "realm", proxy.Action{Operation: "engine.install", IdempotencyKey: "no-install", Confirm: true}); !errors.Is(err, proxy.ErrForbidden) {
		t.Fatal("operator installed", err)
	}
	d := saveEngine(t, s, "sing", proxy.Draft{Services: []proxy.Service{sampleService("service", 8443)}})
	a := proxy.Action{Operation: "engine.apply", DraftVersion: d.Version, IdempotencyKey: "apply", Confirm: true}
	first, err := s.reviewedAction(ctx, "operator", "sing", a)
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.reviewedAction(ctx, "operator", "sing", a)
	if err != nil || again.ID != first.ID {
		t.Fatal("idempotency", err)
	}
	a.AllowUnreachable = true
	if _, err = s.reviewedAction(ctx, "operator", "sing", a); !errors.Is(err, proxy.ErrConflict) {
		t.Fatal("changed intent", err)
	}
	a.IdempotencyKey = "second"
	if _, err = s.reviewedAction(ctx, "operator", "sing", a); !errors.Is(err, proxy.ErrConflict) {
		t.Fatal("mutex", err)
	}
	var count int
	s.db.QueryRow(`SELECT count(*) FROM config_revisions`).Scan(&count)
	if count != 1 {
		t.Fatalf("partial revision %d", count)
	}
	var raw string
	s.db.QueryRow(`SELECT desired_json FROM config_revisions`).Scan(&raw)
	if strings.Contains(raw, "private_key") || json.Valid([]byte(raw)) {
		t.Fatal("plaintext desired")
	}
	dispatch, err := s.ClaimEngineCapabilities(ctx, "node", []string{v1.EngineCapability}, false)
	if err != nil || dispatch.Engine == nil {
		t.Fatal(err)
	}
	if dispatch.Engine.Services[0].PrivateKey == "" {
		t.Fatal("missing generated credential")
	}
	task, err := s.Task(ctx, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	public, _ := json.Marshal(task)
	if strings.Contains(string(public), dispatch.Engine.Services[0].PrivateKey) {
		t.Fatal("secret in task DTO")
	}
	bad := v1.TaskReply{TaskID: dispatch.TaskID, ResourceID: "xray", Attempt: *dispatch.Attempt, State: "accepted"}
	if err = s.ReplyEngine(ctx, "node", "task.ack", bad); err == nil {
		t.Fatal("wrong resource ack")
	}
	bad.ResourceID = "sing"
	bad.Attempt++
	if err = s.ReplyEngine(ctx, "node", "task.ack", bad); err == nil {
		t.Fatal("wrong attempt ack")
	}
	checkTaskAckEvent(t, s, dispatch)
	if e := engineAt(t, s, "sing"); e.ObservedRevision != 0 || e.ActiveTaskState != "accepted" {
		t.Fatal("acceptance must not confirm a configuration")
	}
	replyEngine(t, s, dispatch, "running")
	e, err := s.Engine(ctx, "admin", "sing")
	if err != nil || e.ObservedRevision != 1 {
		t.Fatal("not observed", err)
	}
	if _, err = s.EngineConnections(ctx, "operator", "sing"); !errors.Is(err, proxy.ErrForbidden) {
		t.Fatal("implicit export", err)
	}
	links, err := s.EngineConnections(ctx, "admin", "sing")
	if err != nil || len(links) != 1 || !strings.HasPrefix(links[0].URL, "vless://") {
		t.Fatal("links", err)
	}
}
func TestEnginePublicationVersions(t *testing.T) {
	for _, id := range []string{"sing", "xray", "realm"} {
		for _, empty := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/empty=%t", id, empty), func(t *testing.T) {
				s := engineFixture(t)
				ctx := context.Background()
				var services []proxy.Service
				if !empty {
					services = []proxy.Service{sampleService("service", 8443)}
					if id == "realm" {
						services[0].ServerName = ""
					}
				}
				draft := saveEngine(t, s, id, proxy.Draft{Services: services})
				if draft.Version != 1 {
					t.Fatalf("first save version=%d", draft.Version)
				}
				dispatch := actionEngine(t, s, id, "publish", "engine.apply", draft.Version)
				assertVersions := func(observed int64) {
					t.Helper()
					e := engineAt(t, s, id)
					if e.Draft.Version != draft.Version || e.Draft.UpdatedAt != draft.UpdatedAt || e.DesiredRevision != 1 || e.PublishedRevision != 1 || e.ObservedRevision != observed {
						t.Fatalf("unexpected publication versions: %+v", e)
					}
				}
				assertVersions(0)
				repeated, err := s.reviewedAction(ctx, "admin", id, proxy.Action{Operation: "engine.apply", DraftVersion: draft.Version, IdempotencyKey: "publish", Confirm: true})
				if err != nil || repeated.ID != dispatch.TaskID {
					t.Fatalf("repeated submission: %+v %v", repeated, err)
				}
				assertVersions(0)
				replyEngine(t, s, dispatch, "running")
				assertVersions(1)
				replyEngine(t, s, dispatch, "running")
				assertVersions(1)
				if empty {
					_, err := s.EngineAction(ctx, "admin", id, proxy.Action{Operation: "engine.uninstall", DraftVersion: draft.Version, IdempotencyKey: "uninstall", Confirm: true, DeleteServices: true})
					if err != nil {
						t.Fatal(err)
					}
					d := claimSync(t, s)
					replyEngine(t, s, d, "not_installed")
					if e := engineAt(t, s, id); e.Draft.Version != draft.Version {
						t.Fatal("empty uninstall changed draft version")
					}
				}
			})
		}
	}
}

func TestEngineDraftSaveDoesNotPublish(t *testing.T) {
	for _, id := range []string{"sing", "xray", "realm"} {
		t.Run(id, func(t *testing.T) {
			s := engineFixture(t)
			service := sampleService("entry", 8443)
			if id == "realm" {
				service.ServerName = ""
			}
			draft := saveEngine(t, s, id, proxy.Draft{Services: []proxy.Service{service}})
			checkCounts := func(want int) {
				t.Helper()
				var revisions, tasks int
				if err := s.db.QueryRow(`SELECT (SELECT count(*) FROM config_revisions), (SELECT count(*) FROM tasks)`).Scan(&revisions, &tasks); err != nil {
					t.Fatal(err)
				}
				if revisions != want || tasks != want {
					t.Fatalf("config revisions=%d tasks=%d, want %d each", revisions, tasks, want)
				}
			}
			engine := engineAt(t, s, id)
			if engine.PublishedDraft != nil || engine.PublishedRevision != 0 || engine.DesiredRevision != 0 || engine.ObservedRevision != 0 {
				t.Fatal("first draft save created a configuration target")
			}
			checkCounts(0)

			dispatch := actionEngine(t, s, id, "publish", "engine.apply", draft.Version)
			replyEngine(t, s, dispatch, "running")
			draft.Services[0].ListenPort = 9443
			saved := saveEngine(t, s, id, draft)
			engine = engineAt(t, s, id)
			if saved.Version != draft.Version+1 || engine.Draft.Version != saved.Version || engine.Draft.Services[0].ListenPort != 9443 {
				t.Fatal("edited draft was not saved")
			}
			revision := int64(dispatch.Engine.Revision)
			if engine.PublishedRevision != revision || engine.DesiredRevision != revision || engine.ObservedRevision != revision || engine.SyncState != "synced" {
				t.Fatalf("save changed the confirmed target: published=%d desired=%d observed=%d sync=%s", engine.PublishedRevision, engine.DesiredRevision, engine.ObservedRevision, engine.SyncState)
			}
			if engine.PublishedDraft == nil || len(engine.PublishedDraft.Services) != 1 || engine.PublishedDraft.Services[0].ListenPort != 8443 {
				t.Fatal("draft edit leaked into published services")
			}
			checkCounts(1)
		})
	}
}

func TestEngineApplicationRetainsLaterDraftAndDeletion(t *testing.T) {
	s := engineFixture(t)
	ctx := context.Background()
	d := saveEngine(t, s, "sing", proxy.Draft{Services: []proxy.Service{sampleService("service", 8443)}})
	dispatch := actionEngine(t, s, "sing", "apply1", "engine.apply", d.Version)
	d.Services = append(d.Services, sampleService("new", 9443))
	saved := saveEngine(t, s, "sing", d)
	replyEngine(t, s, dispatch, "running")
	e, _ := s.Engine(ctx, "admin", "sing")
	if e.Draft.Version != saved.Version || len(e.Draft.Services) != 2 {
		t.Fatal("later draft lost")
	}
	// A service in a successful snapshot must be marked, not removed immediately.
	if _, err := s.SaveEngineDraft(ctx, "admin", "sing", proxy.Draft{Version: saved.Version, Services: saved.Services[1:]}); !errors.Is(err, proxy.ErrConflict) {
		t.Fatal("deployed delete released early", err)
	}
	saved.Services[0].PendingDelete = true
	saved = saveEngine(t, s, "sing", saved)
	dispatch = actionEngine(t, s, "sing", "apply2", "engine.apply", saved.Version)
	if len(dispatch.Engine.Services) != 1 {
		t.Fatal("pending deletion still deployed")
	}
	replyEngine(t, s, dispatch, "running")
	e, _ = s.Engine(ctx, "admin", "sing")
	if len(e.Draft.Services) != 1 || e.Draft.Services[0].ID != "new" || e.Draft.Version != saved.Version+1 {
		t.Fatal("deletion not finalized")
	}
	saveEngine(t, s, "xray", proxy.Draft{Services: []proxy.Service{sampleService("reuse", 8443)}})
}
func TestEngineManualStopAndOffline(t *testing.T) {
	s := engineFixture(t)
	ctx := context.Background()
	d := saveEngine(t, s, "sing", proxy.Draft{Services: []proxy.Service{sampleService("service", 8443)}})
	stop := actionEngine(t, s, "sing", "stop", "engine.stop", d.Version)
	replyEngine(t, s, stop, "stopped")
	apply := actionEngine(t, s, "sing", "apply", "engine.apply", d.Version)
	if apply.Engine.RunIntent != "stopped" {
		t.Fatal("manual stop lost")
	}
	replyEngine(t, s, apply, "stopped")
	s.Offline(ctx, "node")
	e, _ := s.Engine(ctx, "admin", "sing")
	e.Draft.Services[0].Name = "offline edit"
	saveEngine(t, s, "sing", e.Draft)
	_, err := s.EngineAction(ctx, "admin", "sing", proxy.Action{Operation: "engine.start", IdempotencyKey: "offline", Confirm: true})
	if !errors.Is(err, proxy.ErrUnavailable) {
		t.Fatal("offline execution", err)
	}
}
func TestEngineCredentialRotationCannotBeUndoneByRestore(t *testing.T) {
	s := engineFixture(t)
	ctx := context.Background()
	d := saveEngine(t, s, "sing", proxy.Draft{Services: []proxy.Service{sampleService("service", 8443)}})
	first := actionEngine(t, s, "sing", "initial", "engine.apply", d.Version)
	old := first.Engine.Services[0].PrivateKey
	replyEngine(t, s, first, "running")
	e, _ := s.Engine(ctx, "admin", "sing")
	if _, err := s.reviewedAction(ctx, "admin", "sing", proxy.Action{Operation: "engine.apply", DraftVersion: e.Draft.Version, IdempotencyKey: "rotate", RotateServiceID: "service", Confirm: true}); err != nil {
		t.Fatal(err)
	}
	rotation, err := s.ClaimEngineCapabilities(ctx, "node", []string{v1.EngineCapability}, false)
	if err != nil || rotation == nil {
		t.Fatal(err)
	}
	current := rotation.Engine.Services[0].PrivateKey
	if current == old {
		t.Fatal("rotation reused key")
	}
	replyEngine(t, s, rotation, "running")
	e, _ = s.Engine(ctx, "admin", "sing")
	if _, err = s.reviewedAction(ctx, "admin", "sing", proxy.Action{Operation: "engine.apply", DraftVersion: e.Draft.Version, IdempotencyKey: "restore", RestorePrevious: true, Confirm: true}); err != nil {
		t.Fatal(err)
	}
	restore, err := s.ClaimEngineCapabilities(ctx, "node", []string{v1.EngineCapability}, false)
	if err != nil || restore == nil {
		t.Fatal(err)
	}
	if restore.Engine.Services[0].PrivateKey != current {
		t.Fatal("restore revived revoked key")
	}
	replyEngine(t, s, restore, "running")
	if _, err = s.db.Exec(`UPDATE engines SET last_absent_revision=? WHERE id='sing'`, rotation.Engine.Revision); err != nil {
		t.Fatal(err)
	}
	e = engineAt(t, s, "sing")
	if _, err = s.reviewedAction(ctx, "admin", "sing", proxy.Action{Operation: "engine.apply", DraftVersion: e.Draft.Version, IdempotencyKey: "restore-after-reinstall", RestorePrevious: true, Confirm: true}); !errors.Is(err, proxy.ErrConflict) {
		t.Fatal("restored across installation generations", err)
	}
}
func TestEngineCipherBindsResourceAndDetectsTampering(t *testing.T) {
	s := engineFixture(t)
	sealed, err := s.sealEngine("first", []byte("sensitive"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.openEngine("second", sealed); err == nil {
		t.Fatal("cross-resource decrypt")
	}
	if _, err = s.openEngine("first", sealed[:len(sealed)-4]+"AAAA"); err == nil {
		t.Fatal("tampered cipher")
	}
}

func TestEngineEmptyDraftServiceList(t *testing.T) {
	s := engineFixture(t)
	draft := saveEngine(t, s, "sing", proxy.Draft{})
	if draft.Services == nil || len(draft.Services) != 0 {
		t.Error("saving an empty draft must return an empty service list")
	}
	// An empty draft written by older versions can contain JSON null.
	if _, err := s.db.ExecContext(t.Context(), `UPDATE engine_drafts SET services_json='null' WHERE engine_id='sing'`); err != nil {
		t.Fatal(err)
	}
	e := engineAt(t, s, "sing")
	if e.Draft.Services == nil || len(e.Draft.Services) != 0 || e.Draft.Version != draft.Version {
		t.Fatal("empty draft was not readable as a service list")
	}
}

func TestEngineUninstallServiceChoices(t *testing.T) {
	for _, mode := range []string{"keep", "delete", "failed-delete"} {
		t.Run(mode, func(t *testing.T) {
			s := engineFixture(t)
			ctx := context.Background()
			draft := saveEngine(t, s, "sing", proxy.Draft{Services: []proxy.Service{sampleService("service", 8443)}})
			apply := actionEngine(t, s, "sing", "apply", "engine.apply", draft.Version)
			replyEngine(t, s, apply, "running")
			e, err := s.Engine(ctx, "admin", "sing")
			if err != nil {
				t.Fatal(err)
			}
			a := proxy.Action{Operation: "engine.uninstall", DraftVersion: e.Draft.Version - 1, IdempotencyKey: "uninstall", Confirm: true, DeleteServices: mode != "keep"}
			if _, err = s.EngineAction(ctx, "admin", "sing", a); !errors.Is(err, proxy.ErrEngineDraftChanged) {
				t.Fatalf("stale uninstall: %v", err)
			}
			a.DraftVersion = e.Draft.Version
			task, err := s.EngineAction(ctx, "admin", "sing", a)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = s.SaveEngineDraft(ctx, "admin", "sing", e.Draft); !errors.Is(err, proxy.ErrConflict) {
				t.Fatalf("edit during uninstall: %v", err)
			}
			before, err := s.Engine(ctx, "admin", "sing")
			if err != nil || len(before.Draft.Services) != 1 {
				t.Fatalf("deleted before success: %+v %v", before, err)
			}
			repeated, err := s.EngineAction(ctx, "admin", "sing", a)
			if err != nil || repeated.ID != task.ID {
				t.Fatalf("idempotency: %+v %v", repeated, err)
			}
			dispatch, err := s.ClaimEngineCapabilities(ctx, "node", []string{v1.EngineCapability}, false)
			if err != nil || dispatch == nil || dispatch.TaskID != task.ID {
				t.Fatalf("dispatch: %+v %v", dispatch, err)
			}
			if mode == "failed-delete" {
				err = s.Reply(ctx, "node", "task.result", v1.TaskReply{TaskID: dispatch.TaskID, ResourceID: dispatch.ResourceID, Attempt: *dispatch.Attempt, State: "failed", ErrorCode: "engine_io_failed", Engine: &v1.EngineResult{Name: dispatch.Engine.Name, Version: dispatch.Engine.Version, Revision: dispatch.Engine.Revision, Status: "running", ErrorCode: "engine_io_failed"}})
				if err != nil {
					t.Fatal(err)
				}
			} else {
				replyEngine(t, s, dispatch, "not_installed")
			}
			e, err = s.Engine(ctx, "admin", "sing")
			if err != nil {
				t.Fatal(err)
			}
			want := 1
			if mode == "delete" {
				want = 0
			}
			if len(e.Draft.Services) != want {
				t.Fatalf("services: %+v", e.Draft)
			}
			var credentials, reservations, targets int
			if err = s.db.QueryRow(`SELECT (SELECT count(*) FROM engine_credentials WHERE engine_id='sing'),(SELECT count(*) FROM engine_port_reservations WHERE engine_id='sing'),(SELECT count(*) FROM engine_targets WHERE engine_id='sing')`).Scan(&credentials, &reservations, &targets); err != nil {
				t.Fatal(err)
			}
			if credentials != want || reservations != want {
				t.Fatalf("credentials=%d reservations=%d want=%d", credentials, reservations, want)
			}
			if mode == "failed-delete" {
				return
			}
			if targets != 0 {
				t.Fatal("uninstalled target retained")
			}
			replyEngine(t, s, actionEngine(t, s, "sing", "reinstall", "engine.install", e.Draft.Version), "installed")
			reapply := actionEngine(t, s, "sing", "reapply", "engine.apply", e.Draft.Version)
			if len(reapply.Engine.Services) != want {
				t.Fatalf("reapply services: %+v", reapply.Engine.Services)
			}
			if mode == "keep" && reapply.Engine.Services[0].Uuid != apply.Engine.Services[0].Uuid {
				t.Fatal("retained service credentials changed")
			}
			replyEngine(t, s, reapply, "running")
		})
	}
}

func TestEngineDraftSaveAfterReinstall(t *testing.T) {
	for _, mode := range []string{"recorded", "legacy"} {
		t.Run(mode, func(t *testing.T) {
			s := engineFixture(t)
			ctx := context.Background()
			draft := saveEngine(t, s, "sing", proxy.Draft{Services: []proxy.Service{sampleService("old", 8443)}})
			replyEngine(t, s, actionEngine(t, s, "sing", "apply", "engine.apply", draft.Version), "running")
			if _, err := s.EngineAction(ctx, "admin", "sing", proxy.Action{
				Operation: "engine.uninstall", DraftVersion: draft.Version, IdempotencyKey: "uninstall", Confirm: true, DeleteServices: true,
			}); err != nil {
				t.Fatal(err)
			}
			uninstall := claimSync(t, s)
			replyEngine(t, s, uninstall, "not_installed")
			if mode == "legacy" {
				if _, err := s.db.Exec(`UPDATE engines SET last_absent_revision=0 WHERE id='sing'`); err != nil {
					t.Fatal(err)
				}
			} else {
				var absent uint64
				if err := s.db.QueryRow(`SELECT last_absent_revision FROM engines WHERE id='sing'`).Scan(&absent); err != nil || absent != uninstall.Engine.Revision {
					t.Fatalf("last absent revision = %d, want %d: %v", absent, uninstall.Engine.Revision, err)
				}
			}
			draft = engineAt(t, s, "sing").Draft
			replyEngine(t, s, actionEngine(t, s, "sing", "reinstall", "engine.install", draft.Version), "installed")
			draft.Services = []proxy.Service{sampleService("new", 8443)}
			saved := saveEngine(t, s, "sing", draft)
			if len(saved.Services) != 1 || saved.Services[0].ID != "new" || saved.Version != draft.Version+1 {
				t.Fatalf("unexpected draft after reinstall: %+v", saved)
			}
			replyEngine(t, s, actionEngine(t, s, "sing", "publish-new", "engine.apply", saved.Version), "running")
			if _, err := s.SaveEngineDraft(ctx, "admin", "sing", proxy.Draft{Version: saved.Version}); !errors.Is(err, proxy.ErrConflict) {
				t.Fatalf("published service lost protection after reinstall: %v", err)
			}
		})
	}
}

func TestEngineDependencyDiagnostic(t *testing.T) {
	s := engineFixture(t)
	ctx := context.Background()
	d := actionEngine(t, s, "sing", "dependency", "engine.inspect", 0)
	reply := v1.TaskReply{TaskID: d.TaskID, ResourceID: d.ResourceID, Attempt: *d.Attempt, State: "failed", ErrorCode: "engine_dependency_missing", Engine: &v1.EngineResult{Name: d.Engine.Name, Version: d.Engine.Version, Revision: d.Engine.Revision, Status: "stopped", ErrorCode: "engine_dependency_missing", Diagnostic: &v1.EngineDiagnostic{Stage: "verify_binary", Message: "引擎缺少动态加载器 /lib/ld-linux-aarch64.so.1"}}}
	if err := s.Reply(ctx, "node", "task.result", reply); err != nil {
		t.Fatal(err)
	}
	task, err := s.Task(ctx, d.TaskID)
	if err != nil || !strings.Contains(string(task.Result), "/lib/ld-linux-aarch64.so.1") {
		t.Fatalf("lost dependency diagnosis: %+v %v", task, err)
	}
}

func TestPublicEndpointApplyDoesNotDispatch(t *testing.T) {
	s := engineFixture(t)
	ctx := context.Background()
	draft := saveEngine(t, s, "sing", proxy.Draft{Services: []proxy.Service{sampleService("svc", 8443)}})
	first := actionEngine(t, s, "sing", "initial", "engine.apply", draft.Version)
	replyEngine(t, s, first, "running")
	installed, err := s.Engine(ctx, "admin", "sing")
	if err != nil {
		t.Fatal(err)
	}
	draft = installed.Draft
	for i, endpoint := range []struct {
		host string
		port int
	}{{"entry.example.net", 443}, {"entry.example.net", 18443}} {
		draft.Services[0].PublicHost = endpoint.host
		draft.Services[0].PublicPort = endpoint.port
		draft = saveEngine(t, s, "sing", draft)
		result, err := s.reviewedAction(ctx, "admin", "sing", proxy.Action{Operation: "engine.apply", IdempotencyKey: fmt.Sprintf("endpoint-%d", i), DraftVersion: draft.Version, Confirm: true})
		if err != nil || result.ID != "" {
			t.Fatalf("metadata queued task: %+v %v", result, err)
		}
		var tasks int
		if err = s.db.QueryRow(`SELECT count(*) FROM tasks`).Scan(&tasks); err != nil {
			t.Fatal(err)
		}
		if tasks != 1 {
			t.Fatalf("tasks=%d", tasks)
		}
		engine, err := s.Engine(ctx, "admin", "sing")
		if err != nil {
			t.Fatal(err)
		}
		if engine.Draft.Version != draft.Version || engine.PublishedRevision != int64(first.Engine.Revision) || engine.DesiredRevision != int64(first.Engine.Revision) || engine.ObservedRevision != int64(first.Engine.Revision) {
			t.Fatalf("revision changed: %+v", engine)
		}
		if engine.PublishedDraft == nil || engine.PublishedDraft.Services[0].PublicHost != endpoint.host || engine.PublishedDraft.Services[0].PublicPort != endpoint.port {
			t.Fatal("published metadata snapshot is stale")
		}
		connections, err := s.EngineConnections(ctx, "admin", "sing")
		if err != nil {
			t.Fatal(err)
		}
		if len(connections) != 1 || !strings.Contains(connections[0].URL, fmt.Sprintf("@%s:%d", endpoint.host, endpoint.port)) {
			t.Fatalf("stale endpoint: %+v", connections)
		}
		if dispatch, err := s.ClaimEngineCapabilities(ctx, "node", []string{v1.EngineCapability}, false); err != nil || dispatch != nil {
			t.Fatalf("dispatched: %+v %v", dispatch, err)
		}
	}
	draft.Services[0].ListenPort = 9443
	draft = saveEngine(t, s, "sing", draft)
	next := actionEngine(t, s, "sing", "listener-change", "engine.apply", draft.Version)
	if next.Engine.Services[0].ListenPort != 9443 || next.Engine.Revision <= first.Engine.Revision {
		t.Fatalf("listener change skipped: %+v", next)
	}
}

func TestNodeEngineSummariesRespectGrantsAndInstallation(t *testing.T) {
	s := engineFixture(t)
	ctx := context.Background()
	if _, err := s.db.Exec(`UPDATE engines SET status='not_installed' WHERE id='realm'`); err != nil {
		t.Fatal(err)
	}
	items, err := s.EngineSummaries(ctx, "admin", []string{"node", "other"})
	if err != nil || len(items["node"]) != 2 || items["node"][0].Name != "sing-box" || items["node"][0].Version != "1.14.5" || items["other"] == nil {
		t.Fatal(items, err)
	}
	items, err = s.EngineSummaries(ctx, "viewer", []string{"node", "other"})
	if err != nil || len(items) != 0 {
		t.Fatal("ungranted engine labels leaked", items, err)
	}
	if _, err := s.db.Exec(`INSERT INTO engine_node_grants(user_id,node_id,can_manage) VALUES('viewer','node',0)`); err != nil {
		t.Fatal(err)
	}
	items, err = s.EngineSummaries(ctx, "viewer", []string{"node", "other"})
	if err != nil || len(items) != 1 || len(items["node"]) != 2 {
		t.Fatal(items, err)
	}
	if _, err := s.db.Exec(`UPDATE engines SET version='new-version' WHERE id='sing'`); err != nil {
		t.Fatal(err)
	}
	items, err = s.EngineSummaries(ctx, "viewer", []string{"node"})
	if err != nil || items["node"][0].Version != "new-version" {
		t.Fatal(items, err)
	}
	if _, err := s.db.Exec(`UPDATE users SET disabled=1 WHERE id='viewer'`); err != nil {
		t.Fatal(err)
	}
	items, err = s.EngineSummaries(ctx, "viewer", []string{"node"})
	if err != nil || len(items) != 0 {
		t.Fatal("disabled user received summaries", items, err)
	}
}

func TestHeartbeatPersistsWithoutPublishingNodeChange(t *testing.T) {
	s := engineFixture(t)
	ctx := context.Background()
	subscription := s.Events().Subscribe(func(realtime.Change) bool { return true })
	defer subscription.Close()
	if err := s.Heartbeat(ctx, "node"); err != nil {
		t.Fatal(err)
	}
	node, err := s.Node(ctx, "node")
	if err != nil || node.LastSeenAt == "" {
		t.Fatal("heartbeat not persisted", node, err)
	}
	changes, reset := subscription.Drain()
	if reset || len(changes) != 0 {
		t.Fatal("heartbeat broadcast a change", changes)
	}
	if err := s.Offline(ctx, "node"); err != nil {
		t.Fatal(err)
	}
	changes, _ = subscription.Drain()
	found := false
	for _, change := range changes {
		if change.Kind == "node" && change.NodeID == "node" {
			found = true
		}
	}
	if !found {
		t.Fatal("offline state did not publish", changes)
	}
}

func TestEnginePublishedDraftRemainsSeparate(t *testing.T) {
	s := engineFixture(t)
	ctx := context.Background()
	draft := saveEngine(t, s, "sing", proxy.Draft{Services: []proxy.Service{sampleService("svc", 8443)}})
	e, err := s.Engine(ctx, "admin", "sing")
	if err != nil || e.PublishedDraft != nil {
		t.Fatalf("unpublished: %+v %v", e, err)
	}
	task := actionEngine(t, s, "sing", "publish", "engine.apply", draft.Version)
	draft.Services[0].PublicPort = 9443
	saveEngine(t, s, "sing", draft)
	replyEngine(t, s, task, "running")
	e, err = s.Engine(ctx, "admin", "sing")
	if err != nil {
		t.Fatal(err)
	}
	if e.PublishedDraft == nil || e.PublishedDraft.Services[0].PublicPort != 443 || e.Draft.Services[0].PublicPort != 9443 || e.SyncState != "synced" {
		t.Fatalf("draft overwritten or published snapshot changed: %+v", e)
	}
	raw, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "private_key") || strings.Contains(string(raw), "uuid") {
		t.Fatal("secret in engine response")
	}
}

func TestEngineConfigurationReadIsScopedAndDoesNotApply(t *testing.T) {
	s := engineFixture(t)
	ctx := context.Background()
	task, err := s.EngineAction(ctx, "admin", "sing", proxy.Action{Operation: "engine.inspect", IncludeConfig: true, Confirm: true, IdempotencyKey: "read-config"})
	if err != nil {
		t.Fatal(err)
	}
	pending, err := s.EngineConfiguration(ctx, "admin", "sing", task.ID)
	if err != nil || pending.State != "queued" || pending.Configuration != nil {
		t.Fatalf("pending: %+v %v", pending, err)
	}
	dispatch, err := s.ClaimEngineCapabilities(ctx, "node", []string{v1.EngineCapability}, false)
	if err != nil || dispatch == nil || !dispatch.Engine.IncludeConfig {
		t.Fatalf("dispatch: %+v %v", dispatch, err)
	}
	reply := v1.TaskReply{TaskID: task.ID, ResourceID: "sing", Attempt: *dispatch.Attempt, State: "succeeded", Engine: &v1.EngineResult{Name: "sing-box", Version: dispatch.Engine.Version, Revision: dispatch.Engine.Revision, Status: "running", Configuration: &v1.EngineConfiguration{Revision: 1, Files: []*v1.EngineConfigFile{{Name: "01-service.json", Content: `{"users":[{"uuid":"private-uuid"}],"listen_port":443}`}}}}}
	if err := s.ReplyEngine(ctx, "node", "task.result", reply); err != nil {
		t.Fatal(err)
	}
	result, err := s.EngineConfiguration(ctx, "admin", "sing", task.ID)
	if err != nil || result.State != "succeeded" || result.Configuration == nil {
		t.Fatalf("result: %+v %v", result, err)
	}
	if !strings.Contains(result.Configuration.Files[0].Content, "private-uuid") {
		t.Fatal("native credential missing")
	}
	var storedResult string
	if err := s.db.QueryRow(`SELECT result_json FROM tasks WHERE id=?`, task.ID).Scan(&storedResult); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(storedResult, "private-uuid") || !strings.Contains(storedResult, "configuration_encrypted") {
		t.Fatal("native configuration not encrypted at rest")
	}
	if _, err := s.db.Exec(`INSERT INTO engine_node_grants(user_id,node_id,can_manage) VALUES('viewer','node',0),('operator','node',0)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.EngineConfiguration(ctx, "operator", "sing", task.ID); !errors.Is(err, proxy.ErrForbidden) {
		t.Fatalf("read-only operator: %v", err)
	}
	if _, err := s.db.Exec(`UPDATE engine_node_grants SET can_manage=1 WHERE user_id='operator'`); err != nil {
		t.Fatal(err)
	}
	if allowed, err := s.EngineConfiguration(ctx, "operator", "sing", task.ID); err != nil || allowed.Configuration == nil {
		t.Fatalf("authorized operator: %v", err)
	}
	if _, err := s.EngineConfiguration(ctx, "viewer", "sing", task.ID); !errors.Is(err, proxy.ErrForbidden) {
		t.Fatalf("unauthorized viewer: %v", err)
	}
	if _, err := s.EngineConfiguration(ctx, "admin", "xray", task.ID); err == nil {
		t.Fatal("cross-engine task accepted")
	}
	engine, err := s.Engine(ctx, "admin", "sing")
	if err != nil || engine.ObservedRevision != 0 || engine.PublishedDraft != nil {
		t.Fatalf("read applied configuration: %+v %v", engine, err)
	}
}

func TestEngineConfigurationReadWithPersonalCredentialsKeepsStatusInspectionAvailable(t *testing.T) {
	s := singboxDispatchFixture(t)
	ctx := t.Context()
	request := proxy.Action{Operation: "engine.inspect", IncludeConfig: true, Confirm: true, IdempotencyKey: "inspect"}
	if _, err := s.EngineAction(ctx, "admin", "sing", request); !errors.Is(err, proxy.ErrConfigSharedUsers) {
		t.Fatalf("native configuration request: %v", err)
	}
	request.IncludeConfig = false
	task, err := s.EngineAction(ctx, "admin", "sing", request)
	if err != nil {
		t.Fatal(err)
	}
	dispatch, err := s.ClaimEngineCapabilities(ctx, "node", []string{v1.EngineSingboxUserCapability, v1.EngineCapability}, false)
	if err != nil || dispatch == nil || dispatch.TaskID != task.ID || dispatch.Engine.IncludeConfig {
		t.Fatalf("status inspection was not dispatched: %v", err)
	}
	replyEngine(t, s, dispatch, "running")
}

func TestEngineInspectionPreservesTargetRevision(t *testing.T) {
	for _, includeConfig := range []bool{false, true} {
		t.Run(fmt.Sprintf("include_config=%t", includeConfig), func(t *testing.T) {
			s := engineFixture(t)
			ctx := t.Context()
			draft := saveEngine(t, s, "sing", proxy.Draft{Services: []proxy.Service{sampleService("entry", 8443)}})
			applied := actionEngine(t, s, "sing", "publish", "engine.apply", draft.Version)
			replyEngine(t, s, applied, "running")
			revision := int64(applied.Engine.Revision)
			checkRevision := func() {
				t.Helper()
				engine := engineAt(t, s, "sing")
				if engine.DesiredRevision != revision || engine.ObservedRevision != revision || engine.PublishedRevision != revision || engine.Draft.Version != draft.Version {
					t.Fatalf("inspect changed revisions: desired=%d observed=%d published=%d draft=%d", engine.DesiredRevision, engine.ObservedRevision, engine.PublishedRevision, engine.Draft.Version)
				}
				var count int
				if err := s.db.QueryRow(`SELECT count(*) FROM config_revisions WHERE resource_id='sing' AND resource_kind='engine'`).Scan(&count); err != nil || count != 1 {
					t.Fatalf("configuration revisions=%d: %v", count, err)
				}
			}
			for _, state := range []string{"failed", "succeeded"} {
				task, err := s.EngineAction(ctx, "admin", "sing", proxy.Action{Operation: "engine.inspect", IncludeConfig: includeConfig, DraftVersion: draft.Version, Confirm: true, IdempotencyKey: state})
				if err != nil {
					t.Fatal(err)
				}
				checkRevision()
				dispatch, err := s.ClaimEngineCapabilities(ctx, "node", []string{v1.EngineCapability}, false)
				if err != nil || dispatch == nil || dispatch.TaskID != task.ID {
					t.Fatal("inspect was not dispatched", err)
				}
				result := &v1.EngineResult{Name: dispatch.Engine.Name, Revision: dispatch.Engine.Revision, Version: dispatch.Engine.Version, Status: "running"}
				if state == "failed" {
					result.ErrorCode = "engine_config_unavailable"
				} else if includeConfig {
					result.Configuration = &v1.EngineConfiguration{Revision: applied.Engine.Revision, Files: []*v1.EngineConfigFile{{Name: "01-service.json", Content: "{}"}}}
				} else {
					result.InstalledRevision = &applied.Engine.Revision
				}
				reply := v1.TaskReply{TaskID: task.ID, ResourceID: dispatch.ResourceID, Attempt: *dispatch.Attempt, State: state, Engine: result, ErrorCode: result.ErrorCode}
				if err = s.ReplyEngine(ctx, "node", "task.result", reply); err != nil {
					t.Fatal(err)
				}
				checkRevision()
			}
			draft.Services[0].ListenPort++
			draft = saveEngine(t, s, "sing", draft)
			next := actionEngine(t, s, "sing", "publish-again", "engine.apply", draft.Version)
			if next.Engine.Revision != applied.Engine.Revision+1 {
				t.Fatalf("next publication revision=%d, want %d", next.Engine.Revision, applied.Engine.Revision+1)
			}
		})
	}
}

func TestEngineInspectIdempotencyWithStaleDraft(t *testing.T) {
	s := engineFixture(t)
	ctx := t.Context()
	draft := saveEngine(t, s, "sing", proxy.Draft{Services: []proxy.Service{sampleService("service", 8443)}})
	request := proxy.Action{Operation: "engine.inspect", Confirm: true, IdempotencyKey: "read-state"}
	first, err := s.EngineAction(ctx, "admin", "sing", request)
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.EngineAction(ctx, "admin", "sing", request)
	if err != nil || again.ID != first.ID || countTasks(t, s) != 1 {
		t.Fatal("exact retry must return the existing task", err)
	}
	request.DraftVersion = draft.Version
	if _, err = s.EngineAction(ctx, "admin", "sing", request); !errors.Is(err, proxy.ErrConflict) {
		t.Fatal("changed request reused an idempotency key", err)
	}
}

func checkTaskAckEvent(t *testing.T, s *Store, d *v1.TaskDispatch) {
	t.Helper()
	ctx := t.Context()
	sub := s.Events().Subscribe(func(c realtime.Change) bool { return c.Kind == "tasks" })
	defer sub.Close()
	ack := v1.TaskReply{TaskID: d.TaskID, ResourceID: d.ResourceID, Attempt: *d.Attempt, State: "accepted"}
	if err := s.Reply(ctx, "node", "task.ack", ack); err != nil {
		t.Fatal(err)
	}
	if changes, reset := sub.Drain(); reset || len(changes) != 1 || changes[0].NodeID != "node" || changes[0].TaskID != d.TaskID {
		t.Fatal("missing task acceptance event", changes)
	}
	if task, err := s.Task(ctx, d.TaskID); err != nil || task.State != "accepted" || task.Result != nil {
		t.Fatal("expected acceptance without final result", err)
	}
	if err := s.Reply(ctx, "node", "task.ack", ack); err != nil {
		t.Fatal(err)
	}
	if changes, reset := sub.Drain(); reset || len(changes) != 0 {
		t.Fatal("duplicate ACK generated an event")
	}
}

func TestEngineActiveTaskState(t *testing.T) {
	s := engineFixture(t)
	ctx := context.Background()
	task, err := s.EngineAction(ctx, "admin", "sing", proxy.Action{Operation: "engine.stop", IdempotencyKey: "task-state", Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"queued", "dispatched", "accepted", "running"} {
		if _, err := s.db.ExecContext(ctx, "UPDATE tasks SET state=? WHERE id=?", state, task.ID); err != nil {
			t.Fatal(err)
		}
		engine, err := s.Engine(ctx, "admin", "sing")
		if err != nil {
			t.Fatal(err)
		}
		if engine.ActiveTaskState != state || engine.SyncState != "syncing" {
			t.Fatalf("state %s: %+v", state, engine)
		}
		engines, err := s.Engines(ctx, "admin", "node")
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range engines {
			if e.ID == "sing" && e.ActiveTaskState != state {
				t.Fatalf("list state: %+v", e)
			}
			if e.ID != "sing" && e.ActiveTaskState != "" {
				t.Fatalf("unrelated engine state: %+v", e)
			}
		}
	}
	if _, err := s.db.ExecContext(ctx, "UPDATE engine_operations SET active=0 WHERE task_id=?", task.ID); err != nil {
		t.Fatal(err)
	}
	engine, err := s.Engine(ctx, "admin", "sing")
	if err != nil {
		t.Fatal(err)
	}
	if engine.ActiveTaskState != "" {
		t.Fatalf("inactive task state: %s", engine.ActiveTaskState)
	}
}
