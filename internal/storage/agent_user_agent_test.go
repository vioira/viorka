package storage

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/settings"
)

func TestAgentUserAgentSettings(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	const a, b = "header-fixture-alpha", "header-fixture-beta"
	get := func() settings.AgentUserAgentConfig {
		t.Helper()
		c, err := settings.New(s).AgentUserAgentConfig(ctx)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(c)
		if err != nil || strings.Contains(string(raw), "header-fixture-") {
			t.Fatal("header in settings response", err)
		}
		return c
	}
	if initial := get(); initial.Mode != "off" || initial.Revision != 1 || initial.Configured {
		t.Fatal("unexpected default")
	}
	e, err := auth.NewAgents(s).CreateEnrollment(ctx, "admin", "edge", "vps")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Enroll(ctx, auth.Hash(e.Token), "key"); err != nil {
		t.Fatal(err)
	}
	hash := auth.Hash(auth.Random())
	if _, err = s.db.ExecContext(ctx, `INSERT INTO agent_sessions(token_hash,node_id,expires_at) VALUES(?,?,?)`, hash, e.ID, at(time.Now().Add(time.Hour))); err != nil {
		t.Fatal(err)
	}
	edit := func(action, mode, value string) {
		t.Helper()
		in := settings.AgentUserAgentEdit{Revision: get().Revision, Action: action, Mode: mode, Value: value}
		if err := s.SaveAgentUserAgent(ctx, "admin", in); err != nil {
			t.Fatal(action, err)
		}
		if err := s.SaveAgentUserAgent(ctx, "admin", in); !errors.Is(err, auth.ErrConflict) {
			t.Fatal("stale edit accepted", err)
		}
	}
	edit("configure", "", a)
	if st := get().Stats; st.Total != 1 || st.Unseen != 1 {
		t.Fatal(st)
	}
	observe := func(token, match, delivery string, revision int64) {
		t.Helper()
		if err := s.ObserveAgentUserAgent(ctx, e.ID, token, revision, match, delivery, stamp(time.Now())); err != nil {
			t.Fatal(err)
		}
	}
	observe("invalid", a, "applied", 2)
	observe(hash, a, "applied", 3)
	if get().Stats.Unseen != 1 {
		t.Fatal("stale or unauthorized observation accepted")
	}
	observe(hash, "", "unsupported", 2)
	if st := get().Stats; st.Mismatch != 1 || st.Unsupported != 1 {
		t.Fatal(st)
	}
	observe(hash, "", "applied", 2)
	if get().Stats.Current != 0 {
		t.Fatal("ACK counted as handshake")
	}
	observe(hash, a, "applied", 2)
	if get().Stats.Current != 1 {
		t.Fatal("matching handshake not counted")
	}
	edit("mode", "enforce", "")
	old, live := filepath.Join(t.TempDir(), "old"), filepath.Join(t.TempDir(), "live")
	if err := s.Backup(ctx, old); err != nil {
		t.Fatal(err)
	}
	edit("prepare", "", b)
	if c := get(); c.Current != a || c.Secondary != b || c.Stats.Current != 1 {
		t.Fatal("incorrect staged values")
	}
	edit("activate", "", "")
	if c := get(); c.Current != b || c.Stats.Secondary != 1 {
		t.Fatal("lost prior marker")
	}
	observe(hash, a, "failed", 5)
	if st := get().Stats; st.Failed != 1 || st.Secondary != 1 || len(st.Attention) != 1 {
		t.Fatal(st)
	}
	edit("retire", "", "")
	s.agentUserAgent.policy.Store(nil)
	if c := get(); c.Current != b || c.Secondary != "" || c.Stats.Mismatch != 1 {
		t.Fatal("retirement or reload failed")
	}
	var encrypted, marker string
	if err := s.db.QueryRowContext(ctx, "SELECT values_encrypted,matched FROM agent_user_agent_settings CROSS JOIN agent_user_agent_nodes").Scan(&encrypted, &marker); err != nil || strings.Contains(encrypted+marker, "header-fixture-") || len(marker) != 64 {
		t.Fatal("unprotected settings", err)
	}
	if err := s.Backup(ctx, live); err != nil {
		t.Fatal(err)
	}
	if err := PreserveRestoreRevocations(ctx, old, live); err != nil {
		t.Fatal(err)
	}
	if err := ValidateSnapshot(ctx, old); err != nil {
		t.Fatal(err)
	}
	db, err := snapshotDB(old, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	restored := &Store{db: db, engineKey: s.engineKey}
	p, err := restored.AgentUserAgentPolicy(ctx)
	if err != nil || p.Current != b || p.Secondary != "" || p.Revision <= 6 || p.Mode != "enforce" {
		t.Fatal("restore revived prior policy", err)
	}
	var count int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM agent_user_agent_nodes").Scan(&count); err != nil || count != 0 {
		t.Fatal("obsolete observation restored", err)
	}
	if _, err := db.ExecContext(ctx, "DELETE FROM agent_user_agent_settings"); err != nil {
		t.Fatal(err)
	}
	if err := ValidateSnapshot(ctx, old); err == nil {
		t.Fatal("accepted missing policy")
	}
	edit("mode", "off", "")
	edit("mode", "observe", "")
	if get().Stats.Unseen != 1 {
		t.Fatal("old observations survived disable")
	}

	from := get().Revision
	results := make(chan error, 2)
	for _, choice := range []string{"C", "D"} {
		go func() {
			results <- s.SaveAgentUserAgent(ctx, "admin", settings.AgentUserAgentEdit{Revision: from, Action: "prepare", Value: choice})
		}()
	}
	x, y := <-results, <-results
	if !(x == nil && errors.Is(y, auth.ErrConflict) || y == nil && errors.Is(x, auth.ErrConflict)) || get().Revision != from+1 {
		t.Fatal("concurrent writes", x, y)
	}
	if _, err := s.db.ExecContext(ctx, "UPDATE agent_user_agent_settings SET values_encrypted='invalid'"); err != nil {
		t.Fatal(err)
	}
	s.agentUserAgent.policy.Store(nil)
	if _, err := s.AgentUserAgentPolicy(ctx); err == nil {
		t.Fatal("corrupt policy accepted")
	}
}
