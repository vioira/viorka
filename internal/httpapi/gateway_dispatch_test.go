package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/gateway"
	"github.com/vioira/viorka/internal/storage"
	v1 "github.com/vioira/viorka/protocol/v1"
)

type observedClaims struct {
	*storage.Store
	claims chan struct{}
}

func (r *observedClaims) ClaimNodeOperations(ctx context.Context, node string, inspect, traffic, updates, delivery bool) (*v1.TaskDispatch, error) {
	select {
	case r.claims <- struct{}{}:
	default:
	}
	return r.Store.ClaimNodeOperations(ctx, node, inspect, traffic, updates, delivery)
}

func TestIdleGatewayWakesOnCommittedTaskAndSessionReplacement(t *testing.T) {
	f := setup(t, "admin")
	node, key := f.enroll()
	token := f.token(node, key)
	repo := &observedClaims{f.store, make(chan struct{}, 4)}
	g := gateway.New(repo, f.agents)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.Serve(w, r, token, node, time.Now().Add(time.Minute))
	}))
	defer server.Close()
	defer g.Close()
	client := *f
	client.server = server
	conn := client.socket(node, token)
	select {
	case <-repo.claims:
	case <-time.After(5 * time.Second):
		t.Fatal("initial reconciliation missing")
	}
	select {
	case <-repo.claims:
		t.Fatal("empty queue polled on the next heartbeat tick")
	case <-time.After(1500 * time.Millisecond):
	}
	task, err := f.store.CreateTask(t.Context(), "user", node, "wakeup")
	if err != nil {
		t.Fatal(err)
	}
	frame := receive(t, conn)
	if frame.Type != "task.dispatch" || frame.CorrelationID != task.ID {
		t.Fatal(frame.Type, frame.CorrelationID)
	}
	_ = f.token(node, key)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if _, _, err := conn.Read(ctx); err == nil || ctx.Err() != nil {
		t.Fatal("old socket did not close on session replacement", err)
	}
}
