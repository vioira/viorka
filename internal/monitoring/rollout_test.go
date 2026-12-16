package monitoring

import (
	"testing"
	"time"

	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestFreshFastAt(t *testing.T) {
	s := NewTelemetryIngress(nil)
	now := time.Now()
	settings := v1.DefaultTelemetrySettings()
	s.bindings["node"] = &telemetryBinding{settings: settings, expires: now.Add(time.Hour), run: "new"}
	e := telemetryLiveEntry{run: "old", overviewFast: overviewFastSample{sampledAt: now.Add(-time.Second), receivedAt: now}}
	s.live.entries["node"] = e
	if got := s.FreshFastAt("node", now); !got.IsZero() {
		t.Fatal("previous session", got)
	}
	e.run = "new"
	s.live.entries["node"] = e
	if got := s.FreshFastAt("node", now); got != e.overviewFast.sampledAt {
		t.Fatal("fast sample", got)
	}
	if got := s.FreshFastAt("node", now.Add(10*time.Minute)); !got.IsZero() {
		t.Fatal("stale", got)
	}
	e.overviewFast.sampledAt = now.Add(time.Second)
	s.live.entries["node"] = e
	if got := s.FreshFastAt("node", now); got != now {
		t.Fatal("future clock", got)
	}
}
