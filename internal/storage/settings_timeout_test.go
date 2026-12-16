package storage

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/settings"
)

func TestStorePublicOrigin(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	if err := s.InitSettings(ctx, "https://panel.test:0"); !errors.Is(err, auth.ErrInvalid) {
		t.Fatal(err)
	}
	if err := s.InitSettings(ctx, "https://PANEL.test.:443"); err != nil {
		t.Fatal(err)
	}
	cfg, err := s.Settings(ctx)
	if err != nil || cfg.PublicOrigin != "https://panel.test" {
		t.Fatal(cfg.PublicOrigin, err)
	}
	for _, origin := range []string{"https://example.com:65536", "http://localhost", "https://other.test#"} {
		cfg.PublicOrigin = origin
		if err := s.SaveSettings(ctx, "admin", cfg); !errors.Is(err, auth.ErrInvalid) {
			t.Fatal(origin, err)
		}
	}
	saved, err := s.Settings(ctx)
	if err != nil || saved.PublicOrigin != "https://panel.test" || saved.Revision != cfg.Revision {
		t.Fatal(saved.PublicOrigin, saved.Revision, err)
	}
}

func TestHeartbeatTimeoutSettings(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if err := s.InitSettings(ctx, "https://example.com"); err != nil {
		t.Fatal(err)
	}
	service := settings.New(s)
	cfg, err := service.Get(ctx)
	if err != nil || cfg.HeartbeatTimeoutSeconds != 60 {
		t.Fatalf("default: %+v %v", cfg, err)
	}
	for _, seconds := range []int{0, 59, 3601} {
		invalid := cfg
		invalid.HeartbeatTimeoutSeconds = seconds
		if _, err := service.Save(ctx, "admin", invalid); !errors.Is(err, auth.ErrInvalid) {
			t.Fatalf("accepted %d: %v", seconds, err)
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE system_settings SET heartbeat_timeout_seconds=?`, seconds); err == nil {
			t.Fatalf("database accepted %d", seconds)
		}
	}
	for _, minutes := range []int{0, 5, 6, 7, 8, 9, 10, 15, 20, 25, 30, 60} {
		cfg.OfflineAlertMinutes = minutes
		if _, err := service.Save(ctx, "admin", cfg); err != nil {
			t.Fatal(err)
		}
		cfg, err = service.Get(ctx)
		if err != nil || cfg.OfflineAlertMinutes != minutes {
			t.Fatalf("stored delay: %d, want %d: %v", cfg.OfflineAlertMinutes, minutes, err)
		}
	}
	for _, seconds := range []int{60, 3600, 300} {
		cfg.HeartbeatTimeoutSeconds = seconds
		saved, err := service.Save(ctx, "admin", cfg)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := service.Save(ctx, "admin", cfg); !errors.Is(err, auth.ErrConflict) {
			t.Fatalf("stale revision: %v", err)
		}
		cfg = saved
		got, err := s.HeartbeatTimeout(ctx)
		if err != nil || got != time.Duration(seconds)*time.Second {
			t.Fatalf("live policy: %s %v", got, err)
		}
	}
}
