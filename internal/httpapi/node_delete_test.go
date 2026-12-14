package httpapi

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/inventory"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestDeleteNodeClosesSessionAndRejectsOldIdentity(t *testing.T) {
	f := setup(t, "admin")
	node, key := f.enroll()
	other, _ := f.enroll()
	token := f.token(node, key)
	ch, err := f.agents.Challenge(context.Background(), node, f.server.URL)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "wss"+strings.TrimPrefix(f.server.URL, "https")+"/api/v1/agents/ws", &websocket.DialOptions{HTTPClient: f.server.Client(), HTTPHeader: http.Header{"Authorization": []string{"Bearer " + token}}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	send(tWriter{t, c}, v1.Message("system.hello", node, auth.Random(), v1.Hello{ProtocolVersions: []string{v1.Version}, Capabilities: []string{"node.inspect"}, OS: "linux", Arch: "amd64"}))
	receive(t, c)
	path := "/api/v1/nodes/" + node
	expectStatus(t, f.request("DELETE", path, nil, true), 204)
	if _, _, err = c.Read(ctx); err == nil {
		t.Fatal("deleted node retained its connection")
	}
	if _, _, err = f.agents.Authenticate(ctx, token); !errors.Is(err, auth.ErrUnauthorized) {
		t.Fatal("old session accepted", err)
	}
	if _, err = f.agents.Challenge(ctx, node, f.server.URL); !errors.Is(err, auth.ErrUnauthorized) {
		t.Fatal("deleted identity issued a challenge", err)
	}
	signature := base64.StdEncoding.EncodeToString(ed25519.Sign(key, []byte(ch.Message)))
	if _, err = f.agents.Session(ctx, ch.ID, signature); !errors.Is(err, auth.ErrUnauthorized) {
		t.Fatal("outstanding challenge accepted", err)
	}
	for _, suffix := range []string{"", "/tasks", "/telemetry-settings", "/metrics"} {
		expectStatus(t, f.request("GET", path+suffix, nil, true), 404)
	}
	expectStatus(t, f.request("DELETE", path, nil, true), 404)
	nodes := decodeResponse[NodesResponse](t, f.request("GET", "/api/v1/nodes", nil, true), 200)
	if len(nodes.Items) != 1 || nodes.Items[0].ID != other {
		t.Fatal("deletion did not isolate nodes", nodes)
	}
}

func TestDeletePendingAndDisabledNodes(t *testing.T) {
	for _, disabled := range []bool{false, true} {
		f := setup(t, "admin")
		e := decodeResponse[auth.Enrollment](t, f.request("POST", "/api/v1/nodes", EnrollmentRequest{Name: "pending", Kind: "nat"}, true), 201)
		if disabled {
			expectStatus(t, f.request("POST", "/api/v1/nodes/"+e.ID+"/revoke", nil, true), 204)
		}
		expectStatus(t, f.request("DELETE", "/api/v1/nodes/"+e.ID, nil, true), 204)
		expectStatus(t, f.request("POST", "/api/v1/agents/enroll", EnrollRequest{Token: e.Token, PublicKey: base64.StdEncoding.EncodeToString(make([]byte, 32)), ProtocolVersion: v1.Version}, false), 401)
	}
}

func TestDeleteNodeAuthorizationAndValidation(t *testing.T) {
	for _, role := range []string{"viewer", "operator"} {
		t.Run(role, func(t *testing.T) {
			f := setup(t, role)
			node, _ := f.enroll()
			expectStatus(t, f.request("DELETE", "/api/v1/nodes/"+node, nil, true), 403)
			if _, err := f.store.Node(context.Background(), node); err != nil {
				t.Fatal(err)
			}
		})
	}
	f := setup(t, "admin")
	node, _ := f.enroll()
	path := "/api/v1/nodes/" + node
	expectStatus(t, f.request("DELETE", path, nil, false), 401)
	for _, header := range []http.Header{{}, {"Origin": {f.server.URL}, "X-Csrf-Token": {"wrong"}}, {"Origin": {"https://other.test"}, "X-Csrf-Token": {f.session.CSRF}}} {
		r, _ := http.NewRequest("DELETE", f.server.URL+path, nil)
		r.Header = header
		r.AddCookie(f.cookie)
		res, err := f.server.Client().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		expectStatus(t, res, 403)
	}
	expectStatus(t, f.request("DELETE", "/api/v1/nodes/"+strings.Repeat("x", 129), nil, true), 400)
	if _, err := f.store.Node(context.Background(), node); err != nil {
		t.Fatal("rejected requests changed node", err)
	}
	f.store.Close()
	expectStatus(t, f.request("DELETE", path, nil, true), 503)
}

func TestDeleteNodeActiveTaskConflict(t *testing.T) {
	f := setup(t, "admin")
	node, _ := f.enroll()
	if _, err := f.store.CreateTask(context.Background(), "user", node, "inspect"); err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/nodes/" + node
	response := decodeResponse[ErrorResponse](t, f.request("DELETE", path, nil, true), 409)
	if response.Code != "node_tasks_active" {
		t.Fatal(response)
	}
	decodeResponse[inventory.Node](t, f.request("GET", path, nil, true), 200)
}

func TestDeleteNodeContract(t *testing.T) {
	op := OpenAPIDocument().Paths["/api/v1/nodes/{id}"].Delete
	if op == nil || op.OperationID != "deleteNode" || len(op.Security) != 1 {
		t.Fatal("missing delete contract")
	}
	for _, code := range []string{"204", "400", "401", "403", "404", "409", "503"} {
		if op.Responses[code] == nil {
			t.Fatal("missing response", code)
		}
	}
}

func TestBatchDeleteNodesClosesSessionsAndIsolatesRemaining(t *testing.T) {
	f := setup(t, "admin")
	online, key := f.enroll()
	keep, _ := f.enroll()
	pending := decodeResponse[auth.Enrollment](t, f.request("POST", "/api/v1/nodes", EnrollmentRequest{Name: "pending", Kind: "nat"}, true), 201)
	disabled := decodeResponse[auth.Enrollment](t, f.request("POST", "/api/v1/nodes", EnrollmentRequest{Name: "disabled", Kind: "vps"}, true), 201)
	expectStatus(t, f.request("POST", "/api/v1/nodes/"+disabled.ID+"/revoke", nil, true), 204)

	token := f.token(online, key)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "wss"+strings.TrimPrefix(f.server.URL, "https")+"/api/v1/agents/ws", &websocket.DialOptions{HTTPClient: f.server.Client(), HTTPHeader: http.Header{"Authorization": []string{"Bearer " + token}}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	send(tWriter{t, c}, v1.Message("system.hello", online, auth.Random(), v1.Hello{ProtocolVersions: []string{v1.Version}, Capabilities: []string{"node.inspect"}, OS: "linux", Arch: "amd64"}))
	receive(t, c)

	res := decodeResponse[BatchDeleteNodesResponse](t, f.request("POST", "/api/v1/nodes/batch-delete", BatchDeleteNodesRequest{
		NodeIDs: []string{online, pending.ID, disabled.ID},
	}, true), 200)
	if !slices.Equal(res.DeletedIDs, []string{online, pending.ID, disabled.ID}) || len(res.Failed) != 0 {
		t.Fatalf("unexpected batch delete response: %+v", res)
	}
	if _, _, err = c.Read(ctx); err == nil {
		t.Fatal("deleted online node retained its connection")
	}
	if _, _, err = f.agents.Authenticate(ctx, token); !errors.Is(err, auth.ErrUnauthorized) {
		t.Fatal("deleted node session accepted", err)
	}
	nodes := decodeResponse[NodesResponse](t, f.request("GET", "/api/v1/nodes", nil, true), 200)
	if len(nodes.Items) != 1 || nodes.Items[0].ID != keep {
		t.Fatalf("batch delete did not isolate remaining node: %+v", nodes)
	}
}

func TestBatchDeleteNodesPartialFailure(t *testing.T) {
	f := setup(t, "admin")
	deletable, _ := f.enroll()
	busyNode, _ := f.enroll()
	if _, err := f.store.CreateTask(context.Background(), "user", busyNode, "inspect"); err != nil {
		t.Fatal(err)
	}

	res := decodeResponse[BatchDeleteNodesResponse](t, f.request("POST", "/api/v1/nodes/batch-delete", BatchDeleteNodesRequest{
		NodeIDs: []string{deletable, busyNode, "missing-node"},
	}, true), 200)
	if !slices.Equal(res.DeletedIDs, []string{deletable}) {
		t.Fatalf("expected only deletable node removed, got %+v", res)
	}
	if len(res.Failed) != 2 {
		t.Fatalf("expected 2 failures, got %+v", res.Failed)
	}
	if res.Failed[0].ID != busyNode || res.Failed[0].Code != "node_tasks_active" {
		t.Fatalf("unexpected busy failure: %+v", res.Failed[0])
	}
	if res.Failed[1].ID != "missing-node" || res.Failed[1].Code != "not_found" {
		t.Fatalf("unexpected missing failure: %+v", res.Failed[1])
	}
	expectStatus(t, f.request("GET", "/api/v1/nodes/"+deletable, nil, true), 404)
	decodeResponse[inventory.Node](t, f.request("GET", "/api/v1/nodes/"+busyNode, nil, true), 200)
}

func TestBatchDeleteNodesRetiresOnlyDisconnectedOfflineOrDisabled(t *testing.T) {
	f := setup(t, "admin")
	ctx := context.Background()
	offline, key := f.enroll()
	token := f.token(offline, key)
	if _, err := f.store.CreateTask(ctx, f.session.User.ID, offline, "inspect"); err != nil {
		t.Fatal(err)
	}
	disabled, _ := f.enroll()
	expectStatus(t, f.request("POST", "/api/v1/nodes/"+disabled+"/revoke", nil, true), 204)
	pending := decodeResponse[auth.Enrollment](t, f.request("POST", "/api/v1/nodes", EnrollmentRequest{Name: "pending", Kind: "nat"}, true), 201)
	online, onlineKey := f.enroll()
	if err := f.store.Online(ctx, online, v1.Hello{OS: "linux", Arch: "amd64"}); err != nil {
		t.Fatal(err)
	}

	res := decodeResponse[BatchDeleteNodesResponse](t, f.request("POST", "/api/v1/nodes/batch-delete", BatchDeleteNodesRequest{
		NodeIDs: []string{online, offline, pending.ID, disabled}, RetireOffline: true,
	}, true), 200)
	if !slices.Equal(res.DeletedIDs, []string{offline, disabled}) || len(res.Failed) != 2 {
		t.Fatalf("unexpected retirement result: %+v", res)
	}
	for i, id := range []string{online, pending.ID} {
		if res.Failed[i].ID != id || res.Failed[i].Code != "node_not_offline" {
			t.Fatalf("unexpected rejection: %+v", res.Failed[i])
		}
		if _, err := f.store.Node(ctx, id); err != nil {
			t.Fatal("rejected node missing", err)
		}
	}
	_ = f.token(online, onlineKey)
	if _, _, err := f.agents.Authenticate(ctx, token); !errors.Is(err, auth.ErrUnauthorized) {
		t.Fatal("retired session accepted", err)
	}
	if _, err := f.agents.Challenge(ctx, offline, f.server.URL); !errors.Is(err, auth.ErrUnauthorized) {
		t.Fatal("retired identity issued a challenge", err)
	}
}

func TestBatchDeleteNodesRejectsRetirementDuringHandshake(t *testing.T) {
	f := setup(t, "admin")
	node, key := f.enroll()
	token := f.token(node, key)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "wss"+strings.TrimPrefix(f.server.URL, "https")+"/api/v1/agents/ws", &websocket.DialOptions{HTTPClient: f.server.Client(), HTTPHeader: http.Header{"Authorization": []string{"Bearer " + token}}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()

	// The gateway has reserved the connection, but the node is still offline in storage.
	res := decodeResponse[BatchDeleteNodesResponse](t, f.request("POST", "/api/v1/nodes/batch-delete", BatchDeleteNodesRequest{
		NodeIDs: []string{node}, RetireOffline: true,
	}, true), 200)
	if len(res.DeletedIDs) != 0 || len(res.Failed) != 1 || res.Failed[0].ID != node || res.Failed[0].Code != "node_not_offline" {
		t.Fatalf("unexpected retirement result: %+v", res)
	}
	send(tWriter{t, c}, v1.Message("system.hello", node, auth.Random(), v1.Hello{ProtocolVersions: []string{v1.Version}, OS: "linux", Arch: "amd64"}))
	if ack := receive(t, c); ack.Type != "system.hello_ack" {
		t.Fatal("rejection disrupted the handshake", ack.Type)
	}
}

func TestBatchDeleteNodesRetiresRelatedEntriesTogether(t *testing.T) {
	for _, reciprocal := range []bool{false, true} {
		t.Run(fmt.Sprintf("reciprocal=%t", reciprocal), func(t *testing.T) {
			f := setup(t, "admin")
			landing, _ := f.enroll()
			entry, _ := f.enroll()
			db, err := sql.Open("sqlite", f.dbPath)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			for _, id := range []string{landing, entry} {
				if _, err := db.Exec(`INSERT INTO engines(id,node_id,name,ownership) VALUES (?,?,'realm','managed'),(?,?,'xray','managed')`, id+"-in", id, id+"-out", id); err != nil {
					t.Fatal(err)
				}
			}
			link := func(source, dest string) {
				t.Helper()
				if _, err := db.Exec(`INSERT INTO relay_routes(id,engine_id,landing_engine_id,landing_service_id,draft_version,draft_json) VALUES(?,?,?,'service',1,'{}')`, source, source+"-in", dest+"-out"); err != nil {
					t.Fatal(err)
				}
			}
			link(entry, landing)
			if reciprocal {
				link(landing, entry)
			}
			retire := func(ids ...string) BatchDeleteNodesResponse {
				t.Helper()
				return decodeResponse[BatchDeleteNodesResponse](t, f.request("POST", "/api/v1/nodes/batch-delete", BatchDeleteNodesRequest{NodeIDs: ids, RetireOffline: true}, true), 200)
			}
			if res := retire(landing); len(res.Failed) != 1 || res.Failed[0].Code != "node_relay_landing" {
				t.Fatalf("unselected entry was not protected: %+v", res)
			}
			res := retire(landing, "missing", entry)
			if len(res.DeletedIDs) != 2 || !slices.Contains(res.DeletedIDs, landing) || !slices.Contains(res.DeletedIDs, entry) ||
				len(res.Failed) != 1 || res.Failed[0].ID != "missing" || res.Failed[0].Code != "not_found" {
				t.Fatalf("incorrect grouped receipt: %+v", res)
			}
		})
	}
}

func TestBatchDeleteNodesAuthorizationAndValidation(t *testing.T) {
	for _, role := range []string{"viewer", "operator"} {
		t.Run(role, func(t *testing.T) {
			f := setup(t, role)
			node, _ := f.enroll()
			expectStatus(t, f.request("POST", "/api/v1/nodes/batch-delete", BatchDeleteNodesRequest{NodeIDs: []string{node}}, true), 403)
			expectStatus(t, f.request("POST", "/api/v1/nodes/batch-delete", BatchDeleteNodesRequest{NodeIDs: []string{node}, RetireOffline: true}, true), 403)
			if _, err := f.store.Node(context.Background(), node); err != nil {
				t.Fatal(err)
			}
		})
	}
	f := setup(t, "admin")
	node, _ := f.enroll()
	expectStatus(t, f.request("POST", "/api/v1/nodes/batch-delete", BatchDeleteNodesRequest{NodeIDs: []string{node}}, false), 401)
	for _, header := range []http.Header{
		{"Content-Type": {"application/json"}},
		{"Content-Type": {"application/json"}, "Origin": {f.server.URL}, "X-Csrf-Token": {"wrong"}},
		{"Content-Type": {"application/json"}, "Origin": {"https://other.test"}, "X-Csrf-Token": {f.session.CSRF}},
	} {
		r, _ := http.NewRequest("POST", f.server.URL+"/api/v1/nodes/batch-delete", bytes.NewBufferString(`{"node_ids":["`+node+`"]}`))
		r.Header = header
		r.AddCookie(f.cookie)
		res, err := f.server.Client().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		expectStatus(t, res, 403)
	}

	tooMany := make([]string, maxBatchDeleteNodes+1)
	for i := range tooMany {
		tooMany[i] = fmt.Sprintf("node-%d", i)
	}
	for name, body := range map[string]any{
		"empty":        BatchDeleteNodesRequest{NodeIDs: []string{}},
		"too_many":     BatchDeleteNodesRequest{NodeIDs: tooMany},
		"duplicate":    BatchDeleteNodesRequest{NodeIDs: []string{node, node}},
		"blank_id":     BatchDeleteNodesRequest{NodeIDs: []string{""}},
		"padded_id":    BatchDeleteNodesRequest{NodeIDs: []string{" " + node}},
		"overlong_id":  BatchDeleteNodesRequest{NodeIDs: []string{strings.Repeat("x", 129)}},
		"unknown_prop": map[string]any{"node_ids": []string{node}, "extra": true},
		"retire_type":  map[string]any{"node_ids": []string{node}, "retire_offline": "true"},
	} {
		t.Run(name, func(t *testing.T) {
			expectStatus(t, f.request("POST", "/api/v1/nodes/batch-delete", body, true), 400)
		})
	}
	if _, err := f.store.Node(context.Background(), node); err != nil {
		t.Fatal("rejected requests changed node", err)
	}
	f.store.Close()
	expectStatus(t, f.request("POST", "/api/v1/nodes/batch-delete", BatchDeleteNodesRequest{NodeIDs: []string{node}}, true), 503)
}

func TestBatchDeleteNodesContract(t *testing.T) {
	doc := OpenAPIDocument()
	op := doc.Paths["/api/v1/nodes/batch-delete"].Post
	if op == nil || op.OperationID != "batchDeleteNodes" || len(op.Security) != 1 {
		t.Fatal("missing batch delete contract")
	}
	req := doc.Components.Schemas.Map()["BatchDeleteNodesRequest"]
	if req == nil || req.Properties["retire_offline"] == nil || req.Properties["retire_offline"].Type != "boolean" || slices.Contains(req.Required, "retire_offline") {
		t.Fatal("retire_offline must be an optional boolean")
	}
	for _, code := range []string{"200", "400", "401", "403", "413", "415", "503"} {
		if op.Responses[code] == nil {
			t.Fatal("missing response", code)
		}
	}
}
