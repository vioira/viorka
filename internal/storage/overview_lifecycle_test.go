package storage

import (
	"crypto/x509"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/inventory"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/realtime"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func addOverviewCertificate(t *testing.T, s *Store, expiry time.Time) {
	t.Helper()
	material := proxy.CertificateMaterial{
		Meta: proxy.CertificateVersionMeta{
			LeafSHA256: strings.Repeat("a", 64), Domains: []string{"overview.example.test"},
			NotBefore: at(expiry.AddDate(0, -1, 0)), NotAfter: at(expiry),
		},
		Leaf:  &x509.Certificate{DNSNames: []string{"overview.example.test"}},
		Chain: []byte("test-chain"), Key: []byte("test-key"), ContentSHA256: strings.Repeat("b", 64),
	}
	if _, err := s.CreateCertificate(t.Context(), "admin", "测试证书", nil, material); err != nil {
		t.Fatal(err)
	}
}

func TestOverviewPrioritizesSevereAttention(t *testing.T) {
	s := engineFixture(t)
	for i := range 20 {
		id := fmt.Sprintf("pending-%02d", i)
		if _, err := s.db.Exec(`INSERT INTO nodes(id,name,kind,state,os,arch,engine_capable,created_at) VALUES(?,?,'vps','online','linux','amd64',1,?)`, id, id, now()); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(`INSERT INTO engines(id,node_id,name,version,ownership,status) VALUES(?,?,'sing-box','1.14.5','managed','installed')`, id, id); err != nil {
			t.Fatal(err)
		}
		saveEngine(t, s, id, proxy.Draft{Services: []proxy.Service{sampleService("svc", 8443)}})
	}
	expired := time.Now().Add(-time.Hour)
	addOverviewCertificate(t, s, expired)
	if _, err := s.db.Exec(`UPDATE nodes SET rental_expires_at=? WHERE id='node'`, at(expired)); err != nil {
		t.Fatal(err)
	}
	out, err := s.Overview(t.Context(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	if out.PendingServices != 20 || len(out.Attention) != 20 {
		t.Fatalf("expected 20 pending services and a bounded attention list: %+v", out)
	}
	if first, second := out.Attention[0], out.Attention[1]; first.Title != "证书 测试证书 已过期" || first.Tone != "danger" || second.Title != "node 续费已到期" || second.Tone != "danger" {
		t.Fatalf("warnings displaced severe attention: %+v", out.Attention)
	}
	if out.Attention[2].NodeID != "pending-00" || out.Attention[19].NodeID != "pending-17" {
		t.Fatalf("equal-severity ordering changed: %+v", out.Attention)
	}
}

func TestOverviewLifecycleSchedulesThresholds(t *testing.T) {
	expiry := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name         string
		warningDays  int
		oneDayChange time.Duration
		read         func(*testing.T, *Store, time.Time) inventory.Overview
		prepare      func(*testing.T, *Store)
		counts       func(inventory.Overview) (int, int)
	}{
		{
			name: "certificate", warningDays: 14, oneDayChange: time.Nanosecond,
			prepare: func(t *testing.T, s *Store) { addOverviewCertificate(t, s, expiry) },
			read: func(t *testing.T, s *Store, at time.Time) inventory.Overview {
				var out inventory.Overview
				if err := s.overviewCertificates(t.Context(), "admin", true, at, &out); err != nil {
					t.Fatal(err)
				}
				return out
			},
			counts: func(out inventory.Overview) (int, int) {
				return out.Certificates.ExpiringSoon, out.Certificates.Expired
			},
		},
		{
			name: "node rental", warningDays: 7, oneDayChange: overviewDay,
			prepare: func(t *testing.T, s *Store) {
				if _, err := s.db.Exec(`UPDATE nodes SET rental_expires_at=? WHERE id='node'`, at(expiry)); err != nil {
					t.Fatal(err)
				}
			},
			read: func(t *testing.T, s *Store, at time.Time) inventory.Overview {
				var out inventory.Overview
				if err := s.overviewAgentsAndBilling(t.Context(), at, &out); err != nil {
					t.Fatal(err)
				}
				return out
			},
			counts: func(out inventory.Overview) (int, int) { return out.Billing.Expiring7d, out.Billing.Expired },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := engineFixture(t)
			tc.prepare(t, s)
			warningAt := expiry.AddDate(0, 0, -tc.warningDays)
			for _, stage := range []struct {
				now, deadline  time.Time
				warning, ended int
			}{
				{warningAt.Add(-time.Hour), warningAt, 0, 0},
				{warningAt, warningAt.Add(tc.oneDayChange), 1, 0},
				{expiry.Add(-time.Hour), expiry, 1, 0},
				{expiry, time.Time{}, 1, 1},
			} {
				out := tc.read(t, s, stage.now)
				warning, ended := tc.counts(out)
				if warning != stage.warning || ended != stage.ended || !out.NextChange.Equal(stage.deadline) {
					t.Fatalf("at %v: warning=%d expired=%d next=%v", stage.now, warning, ended, out.NextChange)
				}
			}
		})
	}
}

func TestOverviewAgentReleaseFreshness(t *testing.T) {
	s := engineFixture(t)
	moment := time.Now().UTC()
	read := func(at time.Time) inventory.Overview {
		t.Helper()
		var out inventory.Overview
		if err := s.overviewAgentsAndBilling(t.Context(), at, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if _, err := s.db.Exec(`UPDATE nodes SET agent_version=CASE id WHEN 'node' THEN 'v1.0.0' ELSE 'unknown-build' END`); err != nil {
		t.Fatal(err)
	}
	unknown := inventory.OverviewAgentSummary{Total: 2}
	if got := read(moment).Agents; got != unknown {
		t.Fatalf("missing release marked current: %+v", got)
	}
	sub := s.Events().Subscribe(func(c realtime.Change) bool { return c.Kind == "agent.releases" })
	defer sub.Close()
	if err := s.SaveAgentReleases(t.Context(), map[string]v1.AgentUpdate{
		"amd64": {Version: "v2.0.0", SHA256: strings.Repeat("a", 64)},
	}); err != nil {
		t.Fatal(err)
	}
	if events, reset := sub.Drain(); reset || len(events) != 1 {
		t.Fatalf("release change did not invalidate overview: %+v", events)
	}
	if _, err := s.db.Exec(`UPDATE agent_release_assets SET checked_at=?`, at(moment)); err != nil {
		t.Fatal(err)
	}
	deadline := moment.Add(agentReleaseMaxAge)
	if out := read(moment); out.Agents.Updatable != 1 || out.Agents.UpToDate != 0 || out.Agents.LatestVersion != "v2.0.0" || !out.NextChange.Equal(deadline) {
		t.Fatalf("unexpected fresh release: %+v", out)
	}
	if _, err := s.db.Exec(`UPDATE nodes SET agent_version='2.0.0' WHERE id='other'`); err != nil {
		t.Fatal(err)
	}
	if got := read(deadline.Add(-time.Nanosecond)).Agents; got.Updatable != 1 || got.UpToDate != 1 {
		t.Fatalf("fresh release was not comparable: %+v", got)
	}
	if got := read(deadline).Agents; got != unknown {
		t.Fatalf("expired release marked current: %+v", got)
	}
	if _, err := s.db.Exec(`UPDATE nodes SET os='freebsd' WHERE id='node'`); err != nil {
		t.Fatal(err)
	}
	if got := read(moment).Agents; got.Total != 2 || got.Updatable != 0 || got.UpToDate != 1 {
		t.Fatalf("mixed-platform release counts: %+v", got)
	}
	if _, err := s.db.Exec(`UPDATE nodes SET os='windows' WHERE id='other'`); err != nil {
		t.Fatal(err)
	}
	if out := read(moment); out.Agents != unknown || !out.NextChange.IsZero() {
		t.Fatalf("native probes counted against Linux release: %+v", out.Agents)
	}
}
