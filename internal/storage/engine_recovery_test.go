package storage

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestDeletedNodeRecoversManagedEngines(t *testing.T) {
	s := engineFixture(t)
	ctx := context.Background()
	var snapshots []*v1.EngineRecovery
	for i, name := range []string{"sing", "realm"} {
		service := sampleService(name+"-service", 8443+i)
		if name == "realm" {
			service.ServerName = ""
		}
		draft := saveEngine(t, s, name, proxy.Draft{Services: []proxy.Service{service}})
		dispatch := actionEngine(t, s, name, "apply-"+name, "engine.apply", draft.Version)
		replyEngine(t, s, dispatch, "running")
		snapshots = append(snapshots, &v1.EngineRecovery{EngineID: name, Command: dispatch.Engine, Status: "running"})
	}
	before, err := s.EngineConnections(ctx, "admin", "sing")
	if err != nil || len(before) != 1 {
		t.Fatal("connection before", err)
	}
	if err = s.DeleteNode(ctx, "admin", "node"); err != nil {
		t.Fatal(err)
	}
	agents := auth.NewAgents(s)
	enrollment, err := agents.CreateEnrollment(ctx, "admin", "replacement", "vps")
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.Enroll(ctx, auth.Hash(enrollment.Token), "new-key", snapshots...)
	if err != nil {
		t.Fatal(err)
	}
	if id != enrollment.ID {
		t.Fatal("wrong node")
	}
	for _, snapshot := range snapshots {
		engine, err := s.Engine(ctx, "admin", snapshot.EngineID)
		if err != nil {
			t.Fatal(err)
		}
		if engine.NodeID != id || engine.ObservedRevision != int64(snapshot.Command.Revision) || len(engine.Draft.Services) != 1 || engine.Status != "running" {
			t.Fatalf("recovery mismatch: %+v", engine)
		}
		// A retry must not erase edits made after recovery.
		engine.Draft.Services[0].Name = "edited"
		if _, err = s.SaveEngineDraft(ctx, "admin", engine.ID, engine.Draft); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = s.Enroll(ctx, auth.Hash(enrollment.Token), "new-key", snapshots...); err != nil {
		t.Fatal(err)
	}
	engine, err := s.Engine(ctx, "admin", "sing")
	if err != nil || engine.Draft.Services[0].Name != "edited" {
		t.Fatal("retry overwrote draft", err)
	}
	after, err := s.EngineConnections(ctx, "admin", "sing")
	if err != nil || len(after) != 1 || after[0].URL != before[0].URL {
		t.Fatal("connection changed", err)
	}
	if _, err = s.db.Exec(`UPDATE nodes SET state='online',os='linux',arch='amd64',engine_capable=1,agent_management_connected=1 WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	task, err := s.EngineAction(ctx, "admin", "sing", proxy.Action{Operation: "engine.stop", DraftVersion: engine.Draft.Version, IdempotencyKey: "stop-recovered", Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	dispatch, err := s.ClaimEngineCapabilities(ctx, id, []string{v1.EngineCapability}, false)
	if err != nil || dispatch == nil || dispatch.TaskID != task.ID || dispatch.ResourceID != "sing" || dispatch.Engine.Revision <= snapshots[0].Command.Revision {
		t.Fatal("cannot manage recovered engine", err)
	}
	reply := v1.TaskReply{TaskID: dispatch.TaskID, ResourceID: dispatch.ResourceID, Attempt: *dispatch.Attempt, State: "succeeded", Engine: &v1.EngineResult{Name: dispatch.Engine.Name, Version: dispatch.Engine.Version, Revision: dispatch.Engine.Revision, Status: "stopped"}}
	if err = s.Reply(ctx, id, "task.result", reply); err != nil {
		t.Fatal(err)
	}
	stopped, err := s.EngineConnections(ctx, "admin", "sing")
	if err != nil || len(stopped) != 1 || stopped[0].URL != before[0].URL {
		t.Fatal("stop lost recovered connection", err)
	}

}

func TestEngineRecoveryConflictRollsBackEnrollment(t *testing.T) {
	s := engineFixture(t)
	ctx := context.Background()
	a := auth.NewAgents(s)
	e, err := a.CreateEnrollment(ctx, "admin", "replacement", "vps")
	if err != nil {
		t.Fatal(err)
	}
	cmd := &v1.EngineCommand{Name: "realm", Version: v1.EngineMinimumVersion("realm"), Revision: 1, RunIntent: "stopped", Services: []*v1.EngineService{}}
	first := &v1.EngineRecovery{EngineID: "new-sing", Status: "stopped", Command: &v1.EngineCommand{Name: "sing-box", Version: v1.EngineMinimumVersion("sing-box"), Revision: 1, RunIntent: "stopped", Services: []*v1.EngineService{}}}
	_, err = s.Enroll(ctx, auth.Hash(e.Token), "key", first, &v1.EngineRecovery{EngineID: "realm", Command: cmd, Status: "stopped"})
	if !errors.Is(err, proxy.ErrConflict) {
		t.Fatal("ownership conflict accepted", err)
	}
	var count int
	if err = s.db.QueryRow(`SELECT count(*) FROM engines WHERE id='new-sing'`).Scan(&count); err != nil || count != 0 {
		t.Fatal("earlier engine not rolled back", err)
	}

	n, err := s.Node(ctx, e.ID)
	if err != nil || n.State != "pending" {
		t.Fatal("registration not rolled back", err)
	}
	if _, err = s.AgentKey(ctx, e.ID); !errors.Is(err, auth.ErrUnauthorized) {
		t.Fatal("credential leaked", err)
	}
	if _, err = s.Enroll(ctx, auth.Hash(e.Token), "key"); err != nil {
		t.Fatal("token consumed", err)
	}
}

func TestSameNodeReenrollmentPreservesEngineDraft(t *testing.T) {
	s := engineFixture(t)
	ctx := context.Background()
	d := saveEngine(t, s, "sing", proxy.Draft{Services: []proxy.Service{sampleService("service", 8443)}})
	if _, err := s.db.Exec(`UPDATE nodes SET state='offline' WHERE id='node'`); err != nil {
		t.Fatal(err)
	}
	a := auth.NewAgents(s)
	e, err := a.ResetEnrollment(ctx, "admin", "node")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Enroll(ctx, auth.Hash(e.Token), "replacement-key"); err != nil {
		t.Fatal(err)
	}
	engine, err := s.Engine(ctx, "admin", "sing")
	if err != nil || engine.NodeID != "node" || engine.Draft.Version != d.Version || len(engine.Draft.Services) != 1 {
		t.Fatal("reenrollment changed engine", err)
	}
}

func TestRecoverySecretsRemainEncrypted(t *testing.T) {
	s := engineFixture(t)
	ctx := context.Background()
	d := saveEngine(t, s, "sing", proxy.Draft{Services: []proxy.Service{sampleService("service", 8443)}})
	dispatch := actionEngine(t, s, "sing", "apply", "engine.apply", d.Version)
	replyEngine(t, s, dispatch, "running")
	snapshot := &v1.EngineRecovery{EngineID: "sing", Command: dispatch.Engine, Status: "running"}
	if err := s.DeleteNode(ctx, "admin", "node"); err != nil {
		t.Fatal(err)
	}
	snapshotPath := filepath.Join(t.TempDir(), "restored.db")
	if err := s.Backup(ctx, snapshotPath); err != nil {
		t.Fatal(err)
	}
	if err := ValidateSnapshot(ctx, snapshotPath); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(snapshotPath+".engine-key", s.engineKey, 0600); err != nil {
		t.Fatal(err)
	}
	restored, err := Open(ctx, snapshotPath)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	s = restored
	e, err := auth.NewAgents(s).CreateEnrollment(ctx, "admin", "new", "vps")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Enroll(ctx, auth.Hash(e.Token), "new-key", snapshot); err != nil {
		t.Fatal(err)
	}
	var encrypted, public string
	if err = s.db.QueryRow(`SELECT command_encrypted,public_snapshot FROM engine_targets WHERE engine_id='sing'`).Scan(&encrypted, &public); err != nil {
		t.Fatal(err)
	}
	secret := dispatch.Engine.Services[0].PrivateKey
	if strings.Contains(encrypted, secret) || strings.Contains(public, secret) {
		t.Fatal("plaintext secret")
	}
	raw, err := s.openEngine("sing", encrypted)
	if err != nil {
		t.Fatal(err)
	}
	var recovered v1.EngineCommand
	if err = json.Unmarshal(raw, &recovered); err != nil || recovered.Services[0].PrivateKey != secret {
		t.Fatal("secret not retained", err)
	}
}

func TestRecoveryRejectsConflictingServicePorts(t *testing.T) {
	s := engineFixture(t)
	ctx := context.Background()
	e, err := auth.NewAgents(s).CreateEnrollment(ctx, "admin", "new", "vps")
	if err != nil {
		t.Fatal(err)
	}
	command := func() *v1.EngineCommand {
		return &v1.EngineCommand{Name: "realm", Version: v1.EngineMinimumVersion("realm"), Revision: 1, RunIntent: "stopped", Services: []*v1.EngineService{{ID: "a", Name: "a", ListenHost: "0.0.0.0", ListenPort: 8443, TargetHost: "example.com", TargetPort: 443}}}
	}
	c := command()
	c.Services = append(c.Services, &v1.EngineService{ID: "b", Name: "b", ListenHost: "127.0.0.1", ListenPort: 8443, TargetHost: "example.net", TargetPort: 443})
	if _, err = s.Enroll(ctx, auth.Hash(e.Token), "key", &v1.EngineRecovery{EngineID: "new-realm", Command: c, Status: "stopped"}); !errors.Is(err, auth.ErrInvalid) {
		t.Fatal("conflicting config accepted", err)
	}
	var count int
	if err = s.db.QueryRow(`SELECT count(*) FROM engines WHERE node_id=?`, e.ID).Scan(&count); err != nil || count != 0 {
		t.Fatal("partial recovery", err)
	}
	if _, err = s.Enroll(ctx, auth.Hash(e.Token), "key"); err != nil {
		t.Fatal("token consumed", err)
	}
}

func TestRecoveryKeepsOutboundCredentialsIndependent(t *testing.T) {
	s := engineFixture(t)
	ctx := context.Background()
	e, err := auth.NewAgents(s).CreateEnrollment(ctx, "admin", "new", "vps")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`INSERT INTO outbound_configs(id,name,version,config_encrypted,created_at) VALUES('existing','exit',1,'existing-ciphertext','now')`); err != nil {
		t.Fatal(err)
	}
	c := &v1.EngineCommand{Name: "sing-box", Version: v1.EngineMinimumVersion("sing-box"), Revision: 4, RunIntent: "stopped", Services: []*v1.EngineService{}, Outbounds: []*v1.EngineOutbound{{ID: "old-exit", Name: "exit", Type: "socks", Server: "example.net", ServerPort: 1080, Username: "user", Password: "retained-secret"}}, Routing: &v1.EngineRouting{OutboundIds: []string{"old-exit"}, Rules: []*v1.EngineRouteRule{}, Final: "old-exit"}}
	c.OutboundIpMode = v1.OutboundIPv4Only
	if _, err = s.Enroll(ctx, auth.Hash(e.Token), "key", &v1.EngineRecovery{EngineID: "recovered-sing", Command: c, Status: "stopped"}); err != nil {
		t.Fatal(err)
	}
	engine, err := s.Engine(ctx, "admin", "recovered-sing")
	if err != nil {
		t.Fatal(err)
	}
	if engine.Draft.OutboundIPMode != v1.OutboundIPv4Only || engine.PublishedDraft == nil || engine.PublishedDraft.OutboundIPMode != v1.OutboundIPv4Only {
		t.Fatal("recovery lost the outbound mode")
	}
	if engine.Draft.Routing == nil || engine.Draft.Routing.Final == "old-exit" || len(engine.Draft.Routing.OutboundIds) != 1 || engine.Draft.Routing.OutboundIds[0] != engine.Draft.Routing.Final {
		t.Fatal("routing mapping lost")
	}
	outbound, err := s.readOutbound(ctx, s.db, engine.Draft.Routing.Final)
	if err != nil || outbound.Config.Password != "retained-secret" || outbound.Config.Name == "exit" {
		t.Fatal("outbound credentials lost", err)
	}
	var next v1.EngineCommand
	if err = s.resolveOutbounds(ctx, s.db, engine.Draft, &next); err != nil || len(next.Outbounds) != 1 || next.Outbounds[0].Password != "retained-secret" {
		t.Fatal("cannot publish recovered routing", err)
	}
}

func TestBatchRegistrationRecoversPublishedEndpointAfterStart(t *testing.T) {
	s := engineFixture(t)
	ctx := context.Background()
	service := sampleService("aliy-vless", 5443)
	service.PublicHost, service.PublicPort = "", 0
	draft := saveEngine(t, s, "sing", proxy.Draft{Services: []proxy.Service{service}})
	applied := actionEngine(t, s, "sing", "apply", "engine.apply", draft.Version)
	replyEngine(t, s, applied, "stopped")
	started := actionEngine(t, s, "sing", "start", "engine.start", draft.Version)
	replyEngine(t, s, started, "running")

	engine, err := s.Engine(ctx, "admin", "sing")
	if err != nil {
		t.Fatal(err)
	}
	draft = engine.Draft
	draft.Services[0].PublicHost, draft.Services[0].PublicPort = "entry.example.net", 15443
	draft = saveEngine(t, s, "sing", draft)
	task, err := s.reviewedAction(ctx, "admin", "sing", proxy.Action{Operation: "engine.apply", DraftVersion: draft.Version, IdempotencyKey: "endpoint", Confirm: true})
	if err != nil || task.ID != "" {
		t.Fatal("endpoint-only publication", err)
	}
	before, err := s.EngineConnections(ctx, "admin", "sing")
	if err != nil || len(before) != 1 {
		t.Fatal("published endpoint missing", err)
	}

	draft.Services[0].PublicHost = "unpublished.example.net"
	saveEngine(t, s, "sing", draft)
	if err = s.DeleteNode(ctx, "admin", "node"); err != nil {
		t.Fatal(err)
	}
	command := *applied.Engine
	command.Revision, command.RunIntent = started.Engine.Revision, started.Engine.RunIntent
	a := auth.NewAgents(s)
	token := batchToken(t, a, 1)
	_, err = a.Register(ctx, auth.RegisterRequest{Token: token.Token, PublicKey: registrationKey(t), ProtocolVersion: v1.Version, Engines: []*v1.EngineRecovery{{EngineID: "sing", Status: "running", Command: &command}}})
	if err != nil {
		t.Fatal(err)
	}
	engine, err = s.Engine(ctx, "admin", "sing")
	if err != nil || len(engine.Draft.Services) != 1 || engine.Draft.Services[0].PublicHost != "entry.example.net" || engine.Draft.Services[0].PublicPort != 15443 {
		t.Fatal("published endpoint missing from restored draft", err)
	}
	after, err := s.EngineConnections(ctx, "admin", "sing")
	if err != nil || len(after) != 1 || after[0].URL != before[0].URL {
		t.Fatal("published connection was not restored", err)
	}
}

func TestFreshPanelRestoresAgentEndpointBackup(t *testing.T) {
	ctx := context.Background()
	origin := engineFixture(t)
	draft := saveEngine(t, origin, "sing", proxy.Draft{Services: []proxy.Service{sampleService("svc", 5443)}})
	op := actionEngine(t, origin, "sing", "initial", "engine.apply", draft.Version)
	replyEngine(t, origin, op, "running")
	engine, err := origin.Engine(ctx, "admin", "sing")
	if err != nil {
		t.Fatal(err)
	}
	draft = engine.Draft
	draft.Services[0].PublicHost, draft.Services[0].PublicPort = "entry.example.org", 15443
	draft = saveEngine(t, origin, "sing", draft)
	readBackup := func() *v1.EngineEndpointBackup {
		t.Helper()
		backups, err := origin.EngineEndpointBackups(ctx, "node")
		if err != nil || len(backups) != 1 {
			t.Fatal("read backup", err)
		}
		return &backups[0]
	}
	if readBackup().Endpoints[0].Host != "example.net" {
		t.Fatal("unpublished draft exported")
	}
	publish := func(key string) {
		t.Helper()
		task, err := origin.reviewedAction(ctx, "admin", "sing", proxy.Action{Operation: "engine.apply", DraftVersion: draft.Version, Confirm: true, IdempotencyKey: key})
		if err != nil || task.ID != "" {
			t.Fatal("endpoint publication", err)
		}
	}
	publish("new-endpoint")
	backup := readBackup()
	before, err := origin.EngineConnections(ctx, "admin", "sing")
	if err != nil || len(before) != 1 {
		t.Fatal("original connection", err)
	}
	fresh := testStore(t)
	agents := auth.NewAgents(fresh)
	token := batchToken(t, agents, 1)
	snapshot := &v1.EngineRecovery{EngineID: "sing", Command: op.Engine, Status: "running", EndpointBackup: backup}
	req := auth.RegisterRequest{Token: token.Token, PublicKey: registrationKey(t), ProtocolVersion: v1.Version, Engines: []*v1.EngineRecovery{snapshot}}
	backup.Endpoints[0].ServiceID = "wrong-service"
	if _, err = agents.Register(ctx, req); !errors.Is(err, auth.ErrInvalid) {
		t.Fatal("accepted foreign service", err)
	}
	backup.Endpoints[0].ServiceID = "svc"
	if _, err = agents.Register(ctx, req); err != nil {
		t.Fatal(err)
	}
	after, err := fresh.EngineConnections(ctx, "admin", "sing")
	if err != nil || len(after) != 1 || after[0].URL != before[0].URL {
		t.Fatal("fresh Panel did not restore original link", err)
	}
	draft.Services[0].PublicHost, draft.Services[0].PublicPort = "", 0
	draft = saveEngine(t, origin, "sing", draft)
	publish("clear-endpoint")
	if b := readBackup(); b.Endpoints == nil || len(b.Endpoints) != 0 {
		t.Fatal("missing explicit clear")
	}
}

func TestFreshPanelSuggestsDistinctPublicPortInRecoveredDraft(t *testing.T) {
	ctx := t.Context()
	origin := engineFixture(t)
	other, direct, nat := sampleService("other", 31443), sampleService("direct", 8443), sampleService("nat", 51443)
	other.Name, direct.Name = "same name", "same name"
	other.PublicHost, other.PublicPort = "8.8.8.8", 8443
	direct.PublicHost, direct.PublicPort = "8.8.8.8", 8443
	nat.PublicHost, nat.PublicPort = "8.8.8.8", 15443
	draft := saveEngine(t, origin, "sing", proxy.Draft{Services: []proxy.Service{other, direct, nat}})
	dispatch := actionEngine(t, origin, "sing", "publish", "engine.apply", draft.Version)
	replyEngine(t, origin, dispatch, "running")
	backups, err := origin.EngineEndpointBackups(ctx, "node")
	if err != nil || len(backups) != 1 {
		t.Fatalf("read endpoint backup: %v", err)
	}

	register := func(panel *Store, snapshots ...*v1.EngineRecovery) string {
		t.Helper()
		agents := auth.NewAgents(panel)
		token, err := agents.CreateRegistrationToken(ctx, "admin", auth.RegistrationOptions{Name: "vps", Kind: "vps", ExpiresInHours: 1, MaxUses: 1})
		if err != nil {
			t.Fatal(err)
		}
		req := auth.RegisterRequest{Token: token.Token, PublicKey: registrationKey(t), ProtocolVersion: v1.Version, Engines: snapshots}
		node, err := agents.Register(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		return node
	}
	fresh := testStore(t)
	snapshot := &v1.EngineRecovery{EngineID: "sing", Command: dispatch.Engine, Status: "running", EndpointBackup: &backups[0]}
	node := register(fresh, snapshot)
	engine, err := fresh.Engine(ctx, "admin", "sing")
	if err != nil {
		t.Fatal(err)
	}
	if len(engine.Draft.Services) != 3 || engine.PublishedDraft == nil || len(engine.PublishedDraft.Services) != 3 {
		t.Fatal("missing recovered draft or published services")
	}
	want := map[string]int{"direct": 8443, "other": 31443, "nat": 15443}
	for _, service := range engine.Draft.Services {
		if service.PublicHost != "8.8.8.8" || service.PublicPort != want[service.ID] {
			t.Fatalf("draft endpoint for %s: got %s:%d", service.ID, service.PublicHost, service.PublicPort)
		}
	}
	for _, service := range engine.PublishedDraft.Services {
		if service.ID == other.ID && service.PublicPort != other.PublicPort {
			t.Fatalf("recovery changed the published endpoint to %d", service.PublicPort)
		}
	}
	if err := fresh.Online(ctx, node, v1.Hello{OS: "linux", Arch: "amd64", Capabilities: []string{v1.EngineCapability}}); err != nil {
		t.Fatal(err)
	}
	task, err := fresh.reviewedAction(ctx, "admin", "sing", proxy.Action{Operation: "engine.apply", Confirm: true, DraftVersion: engine.Draft.Version, IdempotencyKey: "confirm-recovered-port"})
	if err != nil || task.ID != "" {
		t.Fatalf("publishing endpoint-only change: task %q, error %v", task.ID, err)
	}
	engine, err = fresh.Engine(ctx, "admin", "sing")
	if err != nil || engine.PublishedDraft == nil || len(engine.PublishedDraft.Services) != 3 {
		t.Fatalf("read updated published endpoints: %v", err)
	}
	for _, service := range engine.PublishedDraft.Services {
		if service.PublicPort != want[service.ID] {
			t.Fatalf("published endpoint for %s: got port %d", service.ID, service.PublicPort)
		}
	}

	blocked := sampleService("forwarded", 41443)
	blocked.PublicHost, blocked.PublicPort = "8.8.8.8", 31443
	xray := saveEngine(t, origin, "xray", proxy.Draft{Services: []proxy.Service{blocked}})
	xrayDispatch := actionEngine(t, origin, "xray", "publish-xray", "engine.apply", xray.Version)
	replyEngine(t, origin, xrayDispatch, "running")
	backups, err = origin.EngineEndpointBackups(ctx, "node")
	if err != nil || len(backups) != 2 || backups[1].EngineID != "xray" {
		t.Fatalf("read both endpoint backups: %v", err)
	}
	withXray := testStore(t)
	register(withXray, snapshot, &v1.EngineRecovery{EngineID: "xray", Command: xrayDispatch.Engine, Status: "running", EndpointBackup: &backups[1]})
	engine, err = withXray.Engine(ctx, "admin", "sing")
	if err != nil || len(engine.Draft.Services) != 3 || engine.Draft.Services[0].ID != other.ID || engine.Draft.Services[0].PublicPort != other.PublicPort {
		t.Fatalf("draft collided with a concurrently restored endpoint: %v", err)
	}
}

func TestRecoverDraftPublicPortsPreservesOtherMappings(t *testing.T) {
	s := engineFixture(t)
	ctx := t.Context()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	direct, other, third := sampleService("direct", 8443), sampleService("other", 31443), sampleService("third", 51443)
	direct.PublicHost, direct.PublicPort = "8.8.8.8", 8443
	other.PublicHost, other.PublicPort = "8.8.8.8", 8443
	third.PublicHost, third.PublicPort = "8.8.8.8", 31443
	missingAnchor, anotherTransport, unrelatedHost, loopback := direct, direct, direct, other
	missingAnchor.ListenPort = 41443
	anotherTransport.Protocol = "hysteria2"
	unrelatedHost.PublicHost = "1.1.1.1"
	loopback.ListenHost = "127.0.0.1"
	for _, tc := range []struct {
		name     string
		node     string
		services []proxy.Service
	}{
		{"no direct match", "node", []proxy.Service{missingAnchor, other}},
		{"separate transports", "node", []proxy.Service{anotherTransport, other}},
		{"separate addresses", "node", []proxy.Service{unrelatedHost, other}},
		{"local-only listener", "node", []proxy.Service{direct, loopback}},
		{"fallback in use", "node", []proxy.Service{direct, other, third}},
		{"NAT without inventory", "other", []proxy.Service{direct, other}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			draft, err := recoverDraftPublicPorts(ctx, tx, tc.node, "sing", tc.services)
			if err != nil || draft[1].PublicPort != other.PublicPort {
				t.Fatalf("changed existing endpoint: %v", err)
			}
		})
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO node_public_addresses VALUES('node',4,'1.1.1.1',0,0)`); err != nil {
		t.Fatal(err)
	}
	draft, err := recoverDraftPublicPorts(ctx, tx, "node", "sing", []proxy.Service{direct, other})
	if err != nil || draft[1].PublicPort != other.PublicPort {
		t.Fatalf("changed an endpoint on another address: %v", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE node_public_addresses SET address='8.8.8.8' WHERE node_id='node'`); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO port_allocations(id,node_id,public_host,public_port,private_host,private_port,transport,owner,created_at) VALUES('nat','node','8.8.8.8',31443,'10.0.0.2',51443,'tcp','provider','now')`); err != nil {
		t.Fatal(err)
	}
	draft, err = recoverDraftPublicPorts(ctx, tx, "node", "sing", []proxy.Service{direct, other})
	if err != nil || draft[1].PublicPort != other.PublicPort {
		t.Fatalf("changed an explicitly mapped endpoint: %v", err)
	}
}

func TestRestoredPlainProxyExportsConfirmedLocalListener(t *testing.T) {
	ctx := context.Background()
	s := engineFixture(t)
	hello := v1.Hello{OS: "linux", Arch: "amd64", Capabilities: []string{v1.EngineCapability, v1.HTTPInboundCapability, v1.SOCKS5InboundCapability}}
	if err := s.Online(ctx, "node", hello); err != nil {
		t.Fatal(err)
	}
	draft := saveEngine(t, s, "sing", proxy.Draft{Services: []proxy.Service{
		{ID: "local", Name: "Local", Protocol: "http", Enabled: true, ListenHost: "::1", ListenPort: 8080},
		{ID: "external", Name: "External", Protocol: "socks5", Enabled: true, ListenHost: "0.0.0.0", ListenPort: 1080, PublicHost: "external.example", PublicPort: 9000},
	}})
	if _, err := s.reviewedAction(ctx, "admin", "sing", proxy.Action{Operation: "engine.apply", Confirm: true, DraftVersion: draft.Version, IdempotencyKey: "publish"}); err != nil {
		t.Fatal(err)
	}
	dispatch, err := s.ClaimEngineCapabilities(ctx, "node", hello.Capabilities, false)
	if err != nil || dispatch == nil {
		t.Fatal("deploy", err)
	}
	replyEngine(t, s, dispatch, "running")
	path := filepath.Join(t.TempDir(), "plain.db")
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
	defer restored.Close()
	if err = restored.Online(ctx, "node", hello); err != nil {
		t.Fatal(err)
	}
	if _, err = restored.EngineConnections(ctx, "admin", "sing"); !errors.Is(err, proxy.ErrConflict) {
		t.Fatal("export before matching observation", err)
	}
	d := recoveryDispatch(t, restored)
	if err = restored.Reply(ctx, "node", "task.result", recoveryReply(d, dispatch.Engine)); err != nil {
		t.Fatal(err)
	}
	links, err := restored.EngineConnections(ctx, "admin", "sing")
	if err != nil || len(links) != 1 || links[0].ServiceID != "local" {
		t.Fatal("expected only the confirmed local listener", err)
	}
	wire := dispatch.Engine.Services[0]
	expected := url.URL{Scheme: "http", Host: "[::1]:8080", User: url.UserPassword(wire.Username, wire.Password)}
	if links[0].URL != expected.String() {
		t.Fatal("local listener credentials changed after restore")
	}
}
