package storage

import (
	"context"
	"errors"
	"testing"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
)

func TestPortAllocationRangeAndPermissions(t *testing.T) {
	ctx := context.Background()
	s := engineFixture(t)
	input := proxy.PortMappingRange{PortMapping: proxy.PortMapping{PublicHost: "Edge.example", PrivateHost: "10.0.0.2", PublicPort: 40002, PrivatePort: 30002, Transport: "udp", Owner: "provider", State: "assigned"}, Count: 1}
	if _, err := s.SavePortAllocations(ctx, "operator", "node", "", input); !errors.Is(err, proxy.ErrForbidden) {
		t.Fatal(err)
	}
	items, err := s.SavePortAllocations(ctx, "admin", "node", "", input)
	if err != nil || len(items) != 1 {
		t.Fatal(items, err)
	}
	input.PublicPort -= 2
	input.PrivatePort -= 2
	input.Count = 3
	if _, err = s.SavePortAllocations(ctx, "admin", "other", "", input); !errors.Is(err, proxy.ErrRelayMapping) {
		t.Fatal(err)
	}
	page, err := s.PortAllocations(ctx, "admin", "other", "", 100, false)
	if err != nil || len(page.Items) != 0 {
		t.Fatal("partial import", page, err)
	}
	if err = s.DeletePortAllocation(ctx, "admin", "other", items[0].ID); !errors.Is(err, auth.ErrNotFound) {
		t.Fatal(err)
	}
	if err = s.DeletePortAllocation(ctx, "admin", "node", items[0].ID); err != nil {
		t.Fatal(err)
	}
	items, err = s.SavePortAllocations(ctx, "admin", "node", "", input)
	if err != nil || len(items) != 3 || items[1].PublicHost != "edge.example" || items[1].PrivatePort != 30001 {
		t.Fatal(items, err)
	}
	page, err = s.PortAllocations(ctx, "admin", "node", "", 1, false)
	if err != nil || len(page.Items) != 1 || page.NextCursor == "" {
		t.Fatal("pagination", page, err)
	}
	if _, err = s.PortAllocations(ctx, "operator", "node", "", 100, true); !errors.Is(err, proxy.ErrForbidden) {
		t.Fatal("ungranted list", err)
	}
	if err = s.SetEngineGrant(ctx, "admin", "node", proxy.Grant{UserID: "operator", CanManage: true}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`INSERT INTO engine_port_reservations(node_id,engine_id,service_id,listen_host,listen_port,network) VALUES('node','sing','svc','::',30000,'udp')`); err != nil {
		t.Fatal(err)
	}
	page, err = s.PortAllocations(ctx, "operator", "node", "", 100, true)
	if err != nil || len(page.Items) != 2 {
		t.Fatal("reserved wildcard returned", page, err)
	}
	input.Count = 1
	input.PrivatePort = 3456
	input.PublicPort = 45000
	if _, err = s.SavePortAllocations(ctx, "admin", "node", items[0].ID, input); err != nil {
		t.Fatal("edit port", err)
	}
	input.PublicPort = 65535
	input.Count = 2
	if _, err = s.SavePortAllocations(ctx, "admin", "node", "", input); !errors.Is(err, proxy.ErrInvalid) {
		t.Fatal("range overflow", err)
	}
}

func TestPortAllocationCanAuthorizePublishedRelay(t *testing.T) {
	s, r, _ := relayFixture(t)
	ctx := t.Context()
	if _, err := s.PublishRelay(ctx, "admin", r.ID, reviewRelay(r, "publish")); err != nil {
		t.Fatal(err)
	}
	m := proxy.PortMappingRange{Count: 1, PortMapping: proxy.PortMapping{PublicHost: r.Draft.Public.Host, PublicPort: r.Draft.Public.Port, PrivateHost: r.Draft.Listen.Host, PrivatePort: r.Draft.Listen.Port, Transport: "tcp", State: "assigned", Owner: "provider"}}
	if _, err := s.SavePortAllocations(ctx, "admin", "node", "", m); !errors.Is(err, proxy.ErrRelayMapping) {
		t.Fatal("assigned to wrong node", err)
	}
	m.PrivatePort++
	if _, err := s.SavePortAllocations(ctx, "admin", "other", "", m); !errors.Is(err, proxy.ErrRelayMapping) {
		t.Fatal("assigned to wrong listener", err)
	}
	m.PrivatePort--
	result, err := s.SavePortAllocations(ctx, "admin", "other", "", m)
	if err != nil {
		t.Fatal(err)
	}
	m.State = "inactive"
	if _, err = s.SavePortAllocations(ctx, "admin", "other", result[0].ID, m); err != nil {
		t.Fatal("could not retire recorded mapping", err)
	}
}
