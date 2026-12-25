package storage

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/inventory"
)

func registrationKey(t *testing.T) string {
	t.Helper()
	key, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(key)
}
func batchToken(t *testing.T, a *auth.Agents, max int) auth.RegistrationSecret {
	t.Helper()
	v, err := a.CreateRegistrationToken(context.Background(), "admin", auth.RegistrationOptions{Name: "batch", Kind: "nat", NamePrefix: "hk-", ExpiresInHours: 24, MaxUses: max})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func categorizedBatchToken(t *testing.T, a *auth.Agents, max int) auth.RegistrationSecret {
	t.Helper()
	v, err := a.CreateRegistrationToken(t.Context(), "admin", auth.RegistrationOptions{
		Name: "batch", Kind: "nat", NamePrefix: "hk-", ExpiresInHours: 24, MaxUses: max,
		Categories: &auth.EnrollmentCategories{Revision: 1, Items: []auth.EnrollmentCategory{
			{Kind: "group", Name: "Asia"}, {Kind: "tag", Name: "Edge"},
		}},
	})
	if err != nil || len(v.CategoryIDs) != 2 {
		t.Fatal("create token with categories", v.CategoryIDs, err)
	}
	return v
}

func TestBatchRegistrationAtomicQuotaAndIdentity(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	a := auth.NewAgents(s)
	token := categorizedBatchToken(t, a, 3)
	keys := make([]string, 12)
	for i := range keys {
		keys[i] = registrationKey(t)
	}
	var wg sync.WaitGroup
	ids := make([]string, len(keys))
	errs := make([]error, len(keys))
	for i := range keys {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ids[i], errs[i] = a.Register(ctx, auth.RegisterRequest{Token: token.Token, PublicKey: keys[i], ProtocolVersion: "1.0", Hostname: "server"})
		}()
	}
	wg.Wait()
	count := 0
	for i, id := range ids {
		if id == "" {
			if !errors.Is(errs[i], auth.ErrRegistrationLimit) {
				t.Fatal(errs[i])
			}
			continue
		}
		count++
		node, err := s.Node(ctx, id)
		if err != nil || node.Name != "hk-server" || node.State != "offline" || node.Kind != "nat" {
			t.Fatal(node, err)
		}
		if len(node.Categories) != 2 || node.Categories[0].Name != "Asia" || node.Categories[1].Name != "Edge" {
			t.Fatal("missing registration categories", node.Categories)
		}
		retry, err := a.Register(ctx, auth.RegisterRequest{Token: token.Token, PublicKey: keys[i], ProtocolVersion: "1.0", Name: "changed"})
		if err != nil || retry != id {
			t.Fatal(retry, err)
		}
	}
	if count != 3 {
		t.Fatal(count)
	}
	items, _, err := a.RegistrationTokens(ctx, 50, 0)
	if err != nil || len(items) != 1 || items[0].UsedCount != 3 {
		t.Fatal(items, err)
	}
	var stored string
	if err = s.db.QueryRow(`SELECT token_hash FROM node_registration_tokens WHERE id=?`, token.ID).Scan(&stored); err != nil || stored != auth.Hash(token.Token) {
		t.Fatal(stored, err)
	}
	records, _, err := a.RegistrationRecords(ctx, token.ID, 1, 0)
	if err != nil || len(records) != 1 {
		t.Fatal(records, err)
	}
	next, _, err := a.RegistrationRecords(ctx, token.ID, 1, 1)
	if err != nil || len(next) != 1 || next[0].ID == records[0].ID {
		t.Fatal(next, err)
	}
	var audits int
	if err = s.db.QueryRow(`SELECT count(*) FROM audit_logs WHERE action='node.register' AND actor_id IS NULL`).Scan(&audits); err != nil || audits != 3 {
		t.Fatal(audits, err)
	}
	if err = s.db.QueryRow(`SELECT count(*) FROM audit_logs WHERE action IN ('node.categories.group','node.categories.add') AND actor_id IS NULL`).Scan(&audits); err != nil || audits != 6 {
		t.Fatal("category audit count", audits, err)
	}
	if c, err := s.CategoryCatalog(ctx); err != nil || c.Revision != 5 {
		t.Fatal("only new identities should advance the revision", c, err)
	}
}

func TestBatchRegistrationCategories(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	a := auth.NewAgents(s)
	c := inventory.CategoryCatalog{Revision: 1, Items: []inventory.NodeCategory{
		{ID: "asia", Kind: "group", Name: "Asia"}, {ID: "eu", Kind: "group", Name: "Europe"},
		{ID: "edge", Kind: "tag", Name: "Edge", Shared: true},
	}}
	if err := s.SaveCategories(ctx, "admin", c); err != nil {
		t.Fatal(err)
	}
	in := auth.RegistrationOptions{Name: "batch", Kind: "vps", ExpiresInHours: 1, MaxUses: 3}
	group := auth.EnrollmentCategory{Kind: "group", ID: "asia"}
	tag := auth.EnrollmentCategory{Kind: "tag", ID: "edge"}
	newTag := auth.EnrollmentCategory{Kind: "tag", Name: "Relay"}
	for _, items := range [][]auth.EnrollmentCategory{
		nil, {tag, tag}, {group, {Kind: "group", ID: "eu"}}, {{Kind: "tag", ID: "asia"}},
		{newTag, {Kind: "tag", ID: "missing"}}, {{Kind: "group", Name: "ASIA"}},
	} {
		in.Categories = &auth.EnrollmentCategories{Revision: 2, Items: items}
		if v, err := a.CreateRegistrationToken(ctx, "admin", in); !errors.Is(err, auth.ErrInvalid) || v.Token != "" {
			t.Fatal("invalid selection", items, err)
		}
	}
	in.Categories = &auth.EnrollmentCategories{Revision: 2, Items: []auth.EnrollmentCategory{group, tag, newTag}}
	token, err := a.CreateRegistrationToken(ctx, "admin", in)
	if err != nil || len(token.CategoryIDs) != 3 {
		t.Fatal("token defaults", token.CategoryIDs, err)
	}
	if v, err := a.CreateRegistrationToken(ctx, "admin", in); !errors.Is(err, auth.ErrConflict) || v.Token != "" {
		t.Fatal("stale revision", err)
	}
	if items, count, err := a.RegistrationTokens(ctx, 1, 0); err != nil || count != 1 || len(items) != 1 || !slices.Equal(items[0].CategoryIDs, token.CategoryIDs) {
		t.Fatal("token list", items, count, err)
	}
	for _, values := range [][2]string{{"eu", "group"}, {"eu", "tag"}, {"missing", "tag"}} {
		if _, err := s.db.ExecContext(ctx, `INSERT INTO node_registration_categories(token_id,category_id,kind) VALUES(?,?,?)`, token.ID, values[0], values[1]); err == nil {
			t.Fatal("invalid token membership accepted", values)
		}
	}
	req := auth.RegisterRequest{Token: token.Token, PublicKey: registrationKey(t), ProtocolVersion: "1.0"}
	id, err := a.Register(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := s.Node(ctx, id); err != nil || len(n.Categories) != 3 || n.Categories[0].ID != "asia" ||
		n.Categories[1].ID != "edge" || !n.Categories[1].Shared || n.Categories[2].Name != "Relay" || n.Categories[2].Shared {
		t.Fatal("initial categories", n.Categories, err)
	}
	if err = s.AssignCategories(ctx, "admin", inventory.CategoryAssignment{Revision: 4, Action: "group", Category: "eu", Nodes: []string{id}}); err != nil {
		t.Fatal(err)
	}
	if retry, err := a.Register(ctx, req); err != nil || retry != id {
		t.Fatal("retry", retry, err)
	}
	if n, err := s.Node(ctx, id); err != nil || len(n.Categories) != 3 || n.Categories[0].ID != "eu" {
		t.Fatal("retry overwrote manual edits", n.Categories, err)
	}
	// Rename the group, remove one tag, then recreate the tag with another ID.
	c.Revision = 5
	c.Items[0].Name = "East Asia"
	c.Items = append(c.Items, inventory.NodeCategory{ID: "replacement", Kind: "tag", Name: "Relay"})
	if err = s.SaveCategories(ctx, "admin", c); err != nil {
		t.Fatal(err)
	}
	req.PublicKey = registrationKey(t)
	second, err := a.Register(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.RevokeRegistrationToken(ctx, "admin", token.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := s.Node(ctx, second); err != nil || len(n.Categories) != 2 || n.Categories[0].Name != "East Asia" || n.Categories[1].ID != "edge" {
		t.Fatal("live defaults or revocation", n.Categories, err)
	}
	plain := batchToken(t, a, 1)
	for offset := range 2 {
		items, count, err := a.RegistrationTokens(ctx, 1, offset)
		if err != nil || count != 2 || len(items) != 1 {
			t.Fatal("token pagination", count, err)
		}
		got := items[0]
		if got.ID == plain.ID && len(got.CategoryIDs) != 0 || got.ID == token.ID && (got.UsedCount != 2 || !slices.Equal(got.CategoryIDs, []string{"asia", "edge"})) {
			t.Fatal("unexpected token defaults", got)
		}
	}
}

func TestBatchRegistrationLifecycleAndRollback(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	a := auth.NewAgents(s)
	token := categorizedBatchToken(t, a, 10)
	request := auth.RegisterRequest{Token: token.Token, PublicKey: registrationKey(t), ProtocolVersion: "1.0", Name: "自定义名称"}
	if _, err := s.db.Exec(`CREATE TRIGGER fail_registration_audit BEFORE INSERT ON audit_logs WHEN NEW.action='node.register' BEGIN SELECT RAISE(ABORT,'audit failure'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Register(ctx, request); err == nil {
		t.Fatal("audit failure ignored")
	}
	for _, table := range []string{"nodes", "agent_credentials", "node_registrations", "node_category_members"} {
		var count int
		if err := s.db.QueryRow(`SELECT count(*) FROM ` + table).Scan(&count); err != nil || count != 0 {
			t.Fatal(table, count, err)
		}
	}
	tokens, _, _ := a.RegistrationTokens(ctx, 10, 0)
	if tokens[0].UsedCount != 0 {
		t.Fatal("quota leaked")
	}
	if c, err := s.CategoryCatalog(ctx); err != nil || c.Revision != 2 {
		t.Fatal("category revision leaked", c, err)
	}
	if _, err := s.db.Exec(`DROP TRIGGER fail_registration_audit`); err != nil {
		t.Fatal(err)
	}
	id, err := a.Register(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	node, _ := s.Node(ctx, id)
	if node.Name != request.Name {
		t.Fatal(node)
	}
	other := batchToken(t, a, 1)
	wrong := request
	wrong.Token = other.Token
	if _, err = a.Register(ctx, wrong); !errors.Is(err, auth.ErrConflict) {
		t.Fatal(err)
	}
	if err = s.RevokeNode(ctx, "admin", id); err != nil {
		t.Fatal(err)
	}
	if _, err = a.Register(ctx, request); !errors.Is(err, auth.ErrUnauthorized) {
		t.Fatal(err)
	}
	if err = s.DeleteNode(ctx, "admin", id); err != nil {
		t.Fatal(err)
	}
	if _, err = a.Register(ctx, request); !errors.Is(err, auth.ErrConflict) {
		t.Fatal(err)
	}
	records, _, err := a.RegistrationRecords(ctx, token.ID, 10, 0)
	if err != nil || len(records) != 1 || records[0].State != "deleted" {
		t.Fatal(records, err)
	}
	if err = a.RevokeRegistrationToken(ctx, "admin", token.ID); err != nil {
		t.Fatal(err)
	}
	request.PublicKey = registrationKey(t)
	if _, err = a.Register(ctx, request); !errors.Is(err, auth.ErrUnauthorized) {
		t.Fatal(err)
	}
	request.Token = other.Token
	if _, err = s.db.Exec(`UPDATE node_registration_tokens SET expires_at='2000-01-01T00:00:00Z' WHERE id=?`, other.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = a.Register(ctx, request); !errors.Is(err, auth.ErrUnauthorized) {
		t.Fatal(err)
	}
}
func TestBatchRegistrationSnapshot(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	a := auth.NewAgents(s)
	token := categorizedBatchToken(t, a, 2)
	request := auth.RegisterRequest{Token: token.Token, PublicKey: registrationKey(t), ProtocolVersion: "1.0"}
	id, err := a.Register(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "snapshot.db")
	if err := s.Backup(ctx, path); err != nil {
		t.Fatal(err)
	}
	if err := ValidateSnapshot(ctx, path); err != nil {
		t.Fatal(err)
	}
	if err := PrepareRestoredSnapshot(ctx, path); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(ctx, path); err == nil || !strings.Contains(err.Error(), "encryption key missing") {
		t.Fatalf("opening restored tokens without a key: %v", err)
	}
	if err := os.WriteFile(path+".engine-key", s.engineKey, 0600); err != nil {
		t.Fatal(err)
	}
	restored, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	if _, err = restored.RegistrationTokenValue(ctx, token.ID); !errors.Is(err, auth.ErrNotFound) {
		t.Fatal("restored token revealed", err)
	}
	if _, err = auth.NewAgents(restored).Register(ctx, request); !errors.Is(err, auth.ErrUnauthorized) {
		t.Fatal(err)
	}
	check := func(db *Store) {
		t.Helper()
		if items, total, err := db.RegistrationTokens(ctx, 10, 0); err != nil || total != 1 || len(items) != 1 || items[0].RevokedAt == nil || !slices.Equal(items[0].CategoryIDs, token.CategoryIDs) {
			t.Fatal("restored token defaults", items, err)
		}
		if n, err := db.Node(ctx, id); err != nil || len(n.Categories) != 2 {
			t.Fatal("restored node categories", n.Categories, err)
		}
	}
	check(restored)
	if s.postgres {
		if err := s.RestorePostgresSnapshot(ctx, path); err != nil {
			t.Fatal(err)
		}
		check(s)
	}
	if _, err := restored.db.ExecContext(ctx, "DROP INDEX registration_token_single_group"); err != nil {
		t.Fatal(err)
	}
	if err := ValidateSnapshot(ctx, path); err == nil {
		t.Fatal("accepted a snapshot missing the single-group constraint")
	}
}
func TestRenameNodeCASAuditAndIdentity(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	a := auth.NewAgents(s)
	e, err := a.CreateEnrollment(ctx, "admin", "original", "vps")
	if err != nil {
		t.Fatal(err)
	}
	if err = inventory.Rename(ctx, s, "missing", e.ID, "new", "original"); err == nil {
		t.Fatal("missing audit actor accepted")
	}
	n, _ := s.Node(ctx, e.ID)
	if n.Name != "original" {
		t.Fatal("audit did not roll back")
	}
	if err = inventory.Rename(ctx, s, "admin", e.ID, "  renamed  ", "original"); err != nil {
		t.Fatal(err)
	}
	if err = inventory.Rename(ctx, s, "admin", e.ID, "renamed", "original"); err != nil {
		t.Fatal("lost response retry", err)
	}
	if err = inventory.Rename(ctx, s, "admin", e.ID, "other", "original"); !errors.Is(err, auth.ErrConflict) {
		t.Fatal(err)
	}
	if err = inventory.Rename(ctx, s, "admin", e.ID, "\n", "renamed"); !errors.Is(err, auth.ErrInvalid) {
		t.Fatal(err)
	}
	id, err := s.Enroll(ctx, auth.Hash(e.Token), registrationKey(t))
	if err != nil || id != e.ID {
		t.Fatal(id, err)
	}
	n, _ = s.Node(ctx, id)
	if n.Name != "renamed" {
		t.Fatal(n)
	}
	if err = inventory.Rename(ctx, s, "admin", "missing", "new", "old"); !errors.Is(err, auth.ErrNotFound) {
		t.Fatal(err)
	}
}

func TestBatchConcurrentSameKeyAndRevocation(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	a := auth.NewAgents(s)
	token := batchToken(t, a, 1)
	request := auth.RegisterRequest{Token: token.Token, PublicKey: registrationKey(t), ProtocolVersion: "1.0"}
	var wg sync.WaitGroup
	ids := make([]string, 10)
	errs := make([]error, 10)
	for i := range ids {
		wg.Add(1)
		go func() { defer wg.Done(); ids[i], errs[i] = a.Register(ctx, request) }()
	}
	wg.Wait()
	for i := range ids {
		if errs[i] != nil || ids[i] == "" || ids[i] != ids[0] {
			t.Fatal(ids, errs)
		}
	}
	if err := a.RevokeRegistrationToken(ctx, "admin", token.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Register(ctx, request); !errors.Is(err, auth.ErrUnauthorized) {
		t.Fatal("revoked retry accepted", err)
	}
	if _, err := a.Challenge(ctx, ids[0], "https://panel.test"); err != nil {
		t.Fatal("revoking batch token revoked node", err)
	}
	tokens, _, err := a.RegistrationTokens(ctx, 10, 0)
	if err != nil || tokens[0].UsedCount != 1 {
		t.Fatal(tokens, err)
	}
}

func TestRegistrationTokenValue(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	a := auth.NewAgents(s)
	token := batchToken(t, a, 1)
	var encrypted string
	if err := s.db.QueryRow(`SELECT token_encrypted FROM node_registration_tokens WHERE id=?`, token.ID).Scan(&encrypted); err != nil {
		t.Fatal(err)
	}
	if encrypted == token.Token || strings.Contains(encrypted, token.Token) {
		t.Fatal("token stored in plaintext")
	}
	value, err := a.RegistrationTokenValue(ctx, token.ID)
	if err != nil || value != token.Token {
		t.Fatal("token could not be recovered", err)
	}
	other := batchToken(t, a, 1)
	if _, err = s.db.Exec(`UPDATE node_registration_tokens SET token_encrypted=? WHERE id=?`, encrypted, other.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = a.RegistrationTokenValue(ctx, other.ID); err == nil {
		t.Fatal("cross-token ciphertext accepted")
	}
	if err = a.RevokeRegistrationToken(ctx, "admin", token.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = a.RegistrationTokenValue(ctx, token.ID); !errors.Is(err, auth.ErrNotFound) {
		t.Fatal("revoked token revealed", err)
	}
	expired := batchToken(t, a, 1)
	if _, err = s.db.Exec(`UPDATE node_registration_tokens SET expires_at='2000-01-01T00:00:00Z' WHERE id=?`, expired.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = a.RegistrationTokenValue(ctx, expired.ID); !errors.Is(err, auth.ErrNotFound) {
		t.Fatal("expired token revealed", err)
	}
	if _, err = a.RegistrationTokenValue(ctx, "missing"); !errors.Is(err, auth.ErrNotFound) {
		t.Fatal(err)
	}
}
