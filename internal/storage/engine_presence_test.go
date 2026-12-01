package storage

import (
	"errors"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/monitoring"
	"github.com/vioira/viorka/internal/proxy"
)

func TestEnginePresenceScopesPeersAndAssignment(t *testing.T) {
	s, route, _ := relayFixture(t)
	ctx := t.Context()
	task, err := s.PublishRelay(ctx, "admin", route.ID, reviewRelay(route, "presence"))
	if err != nil {
		t.Fatal(err)
	}
	replyRelay(t, s, task.ID, 1, "running")
	eng, err := s.Engine(ctx, "admin", "realm")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	assigned := now.Add(-time.Minute)
	if _, err = s.db.Exec(`UPDATE relay_routes SET quota_user_id='viewer',quota_assigned_at=? WHERE id=?`, at(assigned), route.ID); err != nil {
		t.Fatal(err)
	}
	count := uint64(1)
	sample := monitoring.ServiceActivitySnapshot{ObservedAt: now, ExpiresAt: now.Add(time.Minute), Services: []monitoring.ServicePeers{
		{EngineID: "realm", ServiceID: route.ID, Revision: uint64(eng.ObservedRevision), PeerCount: &count, Peers: []string{"192.0.2.1"}, Recent: []monitoring.ObservedPeer{{IP: "192.0.2.1", LastSeenAt: now}, {IP: "192.0.2.2", LastSeenAt: assigned.Add(-time.Second)}}},
	}}
	read := func() monitoring.EnginePresence {
		t.Helper()
		result, err := s.EnginePresence(ctx, "admin", "other", "realm", sample, now)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	r := read()
	if r.State != "available" || len(r.Services) != 1 || len(r.Services[0].Peers) != 1 || len(r.Services[0].RecentPeers) != 1 || r.Services[0].AssignedUser.ID != "viewer" {
		t.Fatal(r)
	}
	for _, role := range []string{"viewer", "operator"} {
		if _, err = s.EnginePresence(ctx, role, "other", "realm", sample, now); !errors.Is(err, proxy.ErrForbidden) {
			t.Fatal(role, err)
		}
	}
	if _, err = s.EnginePresence(ctx, "admin", "node", "realm", sample, now); !errors.Is(err, auth.ErrNotFound) {
		t.Fatal("cross-node report accepted", err)
	}
	sample.Services[0].Revision++
	if got := read(); got.State != "unavailable" || len(got.Services[0].RecentPeers) > 0 {
		t.Fatal(got)
	}
	sample.Services[0].Revision--
	sample.ExpiresAt = now
	if got := read(); got.State != "stale" || got.Services[0].PeerCount != nil || len(got.Services[0].Peers) > 0 || len(got.Services[0].RecentPeers) != 1 {
		t.Fatal(got)
	}
	sample.ObservedAt = assigned.Add(-time.Second)
	if got := read(); got.State != "unavailable" || len(got.Services[0].RecentPeers) != 0 {
		t.Fatal(got)
	}
}
