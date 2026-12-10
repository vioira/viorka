package storage

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/subscription"
)

func TestSubscriptionFinalAccessAfterRotation(t *testing.T) {
	ctx := context.Background()
	s, edit := publishedSubscriptionFixture(t)
	item, original, err := createTestSub(ctx, s, "admin", edit)
	if err != nil {
		t.Fatal(err)
	}
	current, err := s.RotateSubscription(ctx, "admin", item.ID, item.Version, false)
	if err != nil {
		t.Fatal(err)
	}

	// Reproduce the final authorization check of a download whose first read preceded rotation.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	err = checkSubscriptionDownloadToken(ctx, tx, item.ID, auth.Hash(original))
	if !errors.Is(err, subscription.ErrNotFound) {
		t.Fatalf("old token passed the final check: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	records, err := s.SubscriptionAccess(ctx, "admin", item.ID)
	if err != nil || len(records) != 0 {
		t.Fatalf("stale download left an access record: %v %v", records, err)
	}
	if _, err := s.FetchSubscription(ctx, current, "client", subscription.Mihomo); err != nil {
		t.Fatal(err)
	}
	records, err = s.SubscriptionAccess(ctx, "admin", item.ID)
	if err != nil || len(records) != 1 || records[0].Result != "ok" {
		t.Fatalf("current token did not record its download: %v %v", records, err)
	}
}

func TestSubscriptionRenderCacheCredentialAndParameterIsolation(t *testing.T) {
	template := subscription.Template{ID: "preset", Version: 2, Format: subscription.Generic}
	request := subscription.TemplateRequest{Params: map[string]string{"flavor": "full", "client_version": "1"}}
	node := subscription.ClientNode{Password: "first"}
	key := func() [32]byte {
		t.Helper()
		k, err := subscriptionRenderKey("token hash", template, 7890, []subscription.ClientNode{node}, request)
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	original := key()
	var cache subscriptionRenderCache
	originalBody := []byte("old response")
	cache.put(original, subscription.Rendered{Body: originalBody, ETag: `"a"`})
	originalBody[0] = 'x'
	item, found := cache.get(original)
	if !found || string(item.Body) != "old response" {
		t.Fatal("cached body shares the caller's buffer")
	}
	item.Body[0] = 'x'
	item, _ = cache.get(original)
	if string(item.Body) != "old response" {
		t.Fatal("reader mutated the cached body")
	}
	node.Password = "second"
	if _, found := cache.get(key()); found {
		t.Fatal("rotated credential hit previous render")
	}
	node.Password = "first"
	request.Params["client_version"] = "2"
	if _, found := cache.get(key()); found {
		t.Fatal("distinct request parameters shared a render")
	}
}

func TestSubscriptionAccessBatchRetry(t *testing.T) {
	s, edit := publishedSubscriptionFixture(t)
	id, _, err := createTestSub(t.Context(), s, "admin", edit)
	if err != nil {
		t.Fatal(err)
	}
	// Hold a failure inside the transaction after the details were inserted.
	// No partial detail or count may survive a failed flush.
	if _, err := s.db.Exec("ALTER TABLE subscription_fetch_counts RENAME TO paused_fetch_counts"); err != nil {
		t.Fatal(err)
	}
	for _, result := range []string{"ok", "unavailable", "ok"} {
		if err := s.enqueueSubscriptionAccess(t.Context(), subscriptionAccessRecord{id.ID, "client", "rule", subscription.Mihomo, result, time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.flushSubscriptionAccess(t.Context()); err == nil {
		t.Fatal("missing aggregate table accepted")
	}
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM subscription_accesses WHERE subscription_id=?", id.ID).Scan(&count); err != nil || count != 0 {
		t.Fatal("partial access batch", count, err)
	}
	if _, err := s.db.Exec("ALTER TABLE paused_fetch_counts RENAME TO subscription_fetch_counts"); err != nil {
		t.Fatal(err)
	}
	if err := s.closeSubscriptionAccess(); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow("SELECT sum(successes) FROM subscription_fetch_counts").Scan(&count); err != nil || count != 2 {
		t.Fatal("incorrect retried download count", count, err)
	}
	records, err := s.SubscriptionAccess(t.Context(), "admin", id.ID)
	if err != nil || len(records) != 3 || records[1].Result != "unavailable" {
		t.Fatal("retry lost or reordered access details", len(records), err)
	}
}
