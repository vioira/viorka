package gateway

import (
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/auth"
)

func TestWithDisconnectedNodesRejectsConnectedMember(t *testing.T) {
	g := New(nil, nil)
	nodes := []string{"entry", "landing"}
	g.connections["landing"] = func() { t.Fatal("connected member was revoked") }
	err := g.WithDisconnectedNodes(nodes, func() error {
		t.Fatal("reset ran with a connected member")
		return nil
	})
	if !errors.Is(err, auth.ErrConflict) {
		t.Fatal(err)
	}
	delete(g.connections, "landing")
	failure := errors.New("reset failed")
	if err = g.WithDisconnectedNodes(nodes, func() error { return failure }); !errors.Is(err, failure) {
		t.Fatalf("reset failure lost: %v", err)
	}
	for _, node := range nodes {
		gate := g.identityGate(node)
		if !gate.TryLock() {
			t.Fatal("failed reset retained identity gate", node)
		}
		gate.Unlock()
	}
}

func TestWithDisconnectedNodesOverlappingGroupsAndSlotCollisions(t *testing.T) {
	g := New(nil, nil)
	// More distinct IDs than slots guarantees collisions regardless of the hash seed.
	nodes := make([]string, len(g.identityGates)+1)
	for i := range nodes {
		nodes[i] = strconv.Itoa(i)
	}
	reverse := slices.Clone(nodes)
	slices.Reverse(reverse)
	reset := func() error {
		if !g.mu.TryLock() {
			return errors.New("reset holds the connection registry")
		}
		g.mu.Unlock()
		for _, node := range nodes {
			if gate := g.identityGate(node); gate.TryLock() {
				gate.Unlock()
				return errors.New("reset left an identity gate unlocked")
			}
		}
		return nil
	}
	start := make(chan struct{})
	done := make(chan error, 2)
	for _, ids := range [][]string{nodes, reverse} {
		go func() {
			<-start
			done <- g.WithDisconnectedNodes(ids, reset)
		}()
	}
	close(start)
	timeout := time.After(5 * time.Second)
	for range 2 {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-timeout:
			t.Fatal("overlapping groups deadlocked")
		}
	}
}
