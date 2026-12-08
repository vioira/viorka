package storage

import (
	"context"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/inventory"
)

func TestMonitoringPolicyCachesFollowCommits(t *testing.T) {
	ctx := t.Context()
	s := testStore(t)
	if err := s.InitSettings(ctx, "https://example.com"); err != nil {
		t.Fatal(err)
	}
	before, _, _, err := s.StatusVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if v, err := s.RealtimeUpdates(ctx); err != nil || !v {
		t.Fatal(v, err)
	}
	// Warm reads must not wait behind an unrelated writer on the only connection.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	short, stop := context.WithTimeout(ctx, time.Second)
	defer stop()
	if _, _, _, err := s.StatusVersion(short); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RealtimeUpdates(short); err != nil {
		t.Fatal(err)
	}
	tx.Rollback()
	cfg, err := s.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.RealtimeUpdates = false
	if err = s.SaveSettings(ctx, "admin", cfg); err != nil {
		t.Fatal(err)
	}
	if enabled, err := s.RealtimeUpdates(ctx); err != nil || enabled {
		t.Fatal("stale realtime policy", err)
	}
	if err = s.SaveStatusPublication(ctx, "admin", inventory.StatusPublication{Revision: before, Enabled: false, Nodes: []inventory.PublishedNode{}}); err != nil {
		t.Fatal(err)
	}
	if after, _, enabled, err := s.StatusVersion(ctx); err != nil || enabled || after != before+1 {
		t.Fatal("stale publication policy", after, err)
	}
}
