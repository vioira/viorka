package storage

import (
	"database/sql"
	"errors"
	"testing"

	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/subscription"
)

func TestSubscriptionExportReadScope(t *testing.T) {
	s := engineFixture(t)
	ctx := t.Context()
	if err := s.SetEngineGrant(ctx, "admin", "node", proxy.Grant{UserID: "operator", CanExport: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO subscription_restore_engines(engine_id,restored_at,state) VALUES('xray',?,'pending')`, now()); err != nil {
		t.Fatal(err)
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	ctx = withExportReads(ctx, tx, "operator")
	if err := subscriptionExportAccessTx(ctx, tx, "operator", "node"); err != nil {
		t.Fatal(err)
	}
	if err := subscriptionExportAccessTx(ctx, tx, "viewer", "node"); !errors.Is(err, subscription.ErrForbidden) {
		t.Fatal("export permission crossed owners", err)
	}
	if err := subscriptionExportAccessTx(ctx, tx, "operator", "other"); !errors.Is(err, subscription.ErrForbidden) {
		t.Fatal("export permission crossed nodes", err)
	}
	for range 2 {
		ref := subscription.ServiceRef{NodeID: "node", EngineID: "sing"}
		if e, err := subscriptionEngineTx(ctx, tx, ref); err != nil || e.ID != "sing" {
			t.Fatal("engine metadata missing", err)
		}
		ref.NodeID = "other"
		if _, err := subscriptionEngineTx(ctx, tx, ref); !errors.Is(err, sql.ErrNoRows) {
			t.Fatal("engine accepted an unrelated node", err)
		}
		if got, err := subscriptionRecoveryStateTx(ctx, tx, "sing"); err != nil || got.Valid {
			t.Fatal("absent recovery became a record", err)
		}
		if got, err := subscriptionRecoveryStateTx(ctx, tx, "xray"); err != nil || !got.Valid || got.String != "pending" {
			t.Fatal("pending recovery lost", err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := subscriptionRecoveryStateTx(ctx, tx, "realm"); !errors.Is(err, sql.ErrTxDone) {
			t.Fatal("failed read treated as absent recovery", err)
		}
		if _, err := subscriptionEngineTx(ctx, tx, subscription.ServiceRef{NodeID: "node", EngineID: "realm"}); !errors.Is(err, sql.ErrTxDone) {
			t.Fatal("failed read treated as absent engine", err)
		}
	}
}

func TestSubscriptionDownloadPreflightBeforeCredentials(t *testing.T) {
	s, edit := publishedSubscriptionFixture(t)
	ctx := t.Context()
	if err := s.SetEngineGrant(ctx, "admin", "node", proxy.Grant{UserID: "operator", CanExport: true}); err != nil {
		t.Fatal(err)
	}
	item, token, err := createTestSub(ctx, s, "operator", edit)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.FetchSubscription(ctx, token, "client", subscription.Mihomo); err != nil {
		t.Fatal(err)
	}
	// Even an invalidated selection on a second existing node must be
	// checked before attempting to decrypt the first (now unreadable) one.
	if _, err := s.db.ExecContext(ctx, `INSERT INTO subscription_service_links(subscription_id,node_id,engine_id,service_id,position,invalidated,assigned_at)
		VALUES(?,'other','removed','removed',1,1,?)`, item.ID, now()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE engine_targets SET credential_encrypted='invalid' WHERE engine_id='sing'`); err != nil {
		t.Fatal(err)
	}
	rendered, err := s.FetchSubscription(ctx, token, "client", subscription.Mihomo)
	if !errors.Is(err, subscription.ErrForbidden) || len(rendered.Body) != 0 || rendered.ETag != "" {
		t.Fatal("preflight did not deny the entire download", err)
	}
	portal, err := s.MemberPortal(ctx, token)
	if err != nil || portal.Subscription == nil || len(portal.Subscription.Services) != 2 {
		t.Fatal("portal read credentials before preflight", err)
	}
	for _, service := range portal.Subscription.Services {
		if service.Status != "forbidden" || service.Reason != "permission_lost" || service.PublicHost != "" || service.Name != "" {
			t.Fatal("unauthorized portal metadata", service)
		}
	}
	detail, err := s.MemberDetail(ctx, "admin", item.UserID)
	if err != nil || detail.Subscription == nil || len(detail.Subscription.Services) != 2 || detail.Subscription.Services[0].Status != "forbidden" {
		t.Fatal("console bypassed preflight", err)
	}
	page, err := s.Members(ctx, "admin", subscription.MemberListQuery{Limit: 10})
	if err != nil || len(page.Items) != 1 || page.Items[0].ServiceAvailable != 0 || page.Items[0].ServiceAttention != 2 {
		t.Fatal("member listing advertised services blocked by preflight", err)
	}
}
