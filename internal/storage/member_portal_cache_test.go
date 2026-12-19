package storage

import (
	"database/sql"
	"errors"
	"testing"

	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/subscription"
)

func TestMemberPortalPublishedConnectionsRespectOwner(t *testing.T) {
	s, edit := publishedSubscriptionFixture(t)
	ctx := t.Context()
	edit.Services = append(edit.Services, subscription.ServiceRef{NodeID: "node", EngineID: "sing", ServiceID: "two"})
	if err := s.SetEngineGrant(ctx, "admin", "node", proxy.Grant{UserID: "operator", CanExport: true}); err != nil {
		t.Fatal(err)
	}
	_, token, err := createTestSub(ctx, s, "operator", edit)
	if err != nil {
		t.Fatal(err)
	}
	check := func(status, reason string) {
		t.Helper()
		portal, err := s.MemberPortal(ctx, token)
		if err != nil || portal.Subscription == nil || len(portal.Subscription.Services) != len(edit.Services) {
			t.Fatalf("portal services missing: %v", err)
		}
		for i, svc := range portal.Subscription.Services {
			if svc.ID != edit.Services[i].ServiceID || svc.Status != status || svc.Reason != reason {
				t.Fatalf("service %d: %q %q %q", i, svc.ID, svc.Status, svc.Reason)
			}
			if status == "forbidden" && (svc.Name != "" || svc.PublicHost != "" || svc.PublicPort != 0 || svc.VerifiedAt != "") {
				t.Fatal("service metadata exposed without export permission")
			}
		}
	}
	check("available", "")
	if err := s.SetEngineGrant(ctx, "admin", "node", proxy.Grant{UserID: "operator"}); err != nil {
		t.Fatal(err)
	}
	check("forbidden", "permission_lost")
}

func TestExportReadsScopedToPublishedConnections(t *testing.T) {
	s, _ := publishedSubscriptionFixture(t)
	ctx := t.Context()
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	scoped := withExportReads(ctx, tx, "admin")
	if _, err := s.engineConnectionsTx(scoped, tx, "admin", "sing", true); err != nil {
		t.Fatal(err)
	}
	cache := cachedExportReads(scoped, tx)
	if cache == nil || cache.connections["sing"] == nil || len(cache.connections["sing"].connections) != 2 || len(cache.targets) != 1 {
		t.Fatal("published connections were not retained in their read transaction")
	}
	if cachedExportReads(ctx, tx) != nil || cachedExportReads(scoped, s.db) != nil {
		t.Fatal("cache escaped its context or transaction")
	}
	if other, err := s.engineConnectionsTx(scoped, tx, "viewer", "sing", true); !errors.Is(err, proxy.ErrForbidden) || len(other) > 0 {
		t.Fatal("different actor received cached credentials", err)
	}
	cache.connections["sing"] = nil
	if local, err := s.engineConnectionsTx(scoped, tx, "admin", "sing", false); err != nil || len(local) != 2 {
		t.Fatal("local connection read reused published-only results", err)
	}
}
