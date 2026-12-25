package storage

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
)

func presetAccess(ctx context.Context, q engineQuery, actor string, write bool) error {
	var role string
	var disabled bool
	err := q.QueryRowContext(ctx, `SELECT role,disabled FROM users WHERE id=?`, actor).Scan(&role, &disabled)
	if errors.Is(err, sql.ErrNoRows) {
		return proxy.ErrForbidden
	}
	if err != nil {
		return err
	}
	if disabled || write && role != "admin" && role != "operator" {
		return proxy.ErrForbidden
	}
	return nil
}
func scanPreset(row interface{ Scan(...any) error }) (proxy.Preset, error) {
	var p proxy.Preset
	var raw string
	err := row.Scan(&p.ID, &raw, &p.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return p, auth.ErrNotFound
	}
	if err != nil {
		return p, err
	}
	err = json.Unmarshal([]byte(raw), &p.Config)
	p.Referenceable = proxy.PresetReferenceable(p.Config)
	p.ReferenceIssues = proxy.PresetReferenceIssues(p.Config)
	return p, err
}
func (s *Store) ProtocolPresets(ctx context.Context, actor string, q proxy.PresetListQuery) ([]proxy.Preset, int, error) {
	tx, err := s.reader().BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback()
	if err := presetAccess(ctx, tx, actor, false); err != nil {
		return nil, 0, err
	}
	if q.Limit < 1 || q.Limit > 100 || q.Offset < 0 || !validSubscriptionSearch(q.Search) ||
		q.Compat != "" && q.Compat != "referenceable" && q.Compat != "archived" {
		return nil, 0, proxy.ErrInvalid
	}
	// Referenceability depends on the current execution adapters. Evaluate it
	// with the same code used for the returned rows, keeping only one page.
	search := strings.ToLower(strings.TrimSpace(q.Search))
	filtered := search != "" || q.Compat != ""
	query := `SELECT id,config_json,created_at FROM protocol_presets ORDER BY id`
	var args []any
	var total int
	if !filtered {
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM protocol_presets`).Scan(&total); err != nil {
			return nil, 0, err
		}
		query += " LIMIT ? OFFSET ?"
		args = []any{q.Limit, q.Offset}
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items := []proxy.Preset{}
	for rows.Next() {
		p, e := scanPreset(rows)
		if e != nil {
			return nil, 0, e
		}
		if filtered {
			if q.Compat != "" && p.Referenceable != (q.Compat == "referenceable") ||
				search != "" && !strings.Contains(strings.ToLower(p.Config.SearchText()), search) {
				continue
			}
			total++
			if total <= q.Offset || len(items) == q.Limit {
				continue
			}
		}
		items = append(items, p)
	}
	return items, total, rows.Err()
}

// A renewal or rollback must not bypass the scope captured when the preset
// was bound, even if it has no services yet.
func checkPresetCertificateDomains(ctx context.Context, tx *sql.Tx, id string, names []string) error {
	rows, err := tx.QueryContext(ctx, "SELECT config_json FROM protocol_presets WHERE json_extract(config_json,'$.certificate_id')=?", id)
	if err != nil {
		return err
	}
	defer rows.Close()
	domains := proxy.CertificateDNSNames(names)
	for rows.Next() {
		var raw string
		var c proxy.PresetConfig
		if err := rows.Scan(&raw); err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(raw), &c); err != nil {
			return err
		}
		if !proxy.CertificateDomainsWithin(domains, c.CertificateDomains) {
			return proxy.CertPresetDomains
		}
	}
	return rows.Err()
}

// Bind the target version's public DNS scope, never a client-supplied list or
// the latest upload awaiting deployment. The stored scope survives expiry.
func bindPresetCertificate(ctx context.Context, tx *sql.Tx, c *proxy.PresetConfig, before proxy.PresetConfig) error {
	c.CertificateDomains = nil
	if c.CertificateID == "" {
		if before.CertificateID != "" {
			return proxy.CertPresetDomains
		}
		return nil
	}
	var version int64
	if err := tx.QueryRowContext(ctx, "SELECT target_version FROM certificates WHERE id=?", c.CertificateID).Scan(&version); err != nil {
		return certNotFound(err)
	}
	_, _, leaf, err := certificateVersionFor(ctx, tx, c.CertificateID, version)
	if err != nil {
		return err
	}
	names := proxy.CertificateDNSNames(leaf.DNSNames)
	if len(names) == 0 {
		return proxy.CertChain
	}
	if before.CertificateID != "" && !proxy.CertificateDomainsWithin(names, before.CertificateDomains) {
		return proxy.CertPresetDomains
	}
	c.CertificateDomains = names
	return nil
}

func (s *Store) CreateProtocolPreset(ctx context.Context, actor string, c proxy.PresetConfig) (proxy.Preset, error) {
	return s.createPreset(ctx, actor, "", "", c)
}
func (s *Store) CopyProtocolPreset(ctx context.Context, actor, id, name string) (proxy.Preset, error) {
	return s.createPreset(ctx, actor, id, name, proxy.PresetConfig{})
}
func (s *Store) createPreset(ctx context.Context, actor, source, name string, c proxy.PresetConfig) (proxy.Preset, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return proxy.Preset{}, err
	}
	defer tx.Rollback()
	if err = presetAccess(ctx, tx, actor, true); err != nil {
		return proxy.Preset{}, err
	}
	action := "protocol_preset.create"
	if source != "" {
		prior, err := scanPreset(tx.QueryRowContext(ctx, `SELECT id,config_json,created_at FROM protocol_presets WHERE id=?`, source))
		if err != nil {
			return proxy.Preset{}, err
		}
		c = prior.Config
		c.Name = name
		action = "protocol_preset.copy"
	}
	if err := proxy.ValidatePreset(c); err != nil {
		return proxy.Preset{}, err
	}
	if err := bindPresetCertificate(ctx, tx, &c, proxy.PresetConfig{}); err != nil {
		return proxy.Preset{}, err
	}
	if c.ShortIDs == nil {
		c.ShortIDs = []string{}
	}
	if c.Security == "reality" && len(c.ShortIDs) == 0 {
		var random [16]byte
		if _, err := rand.Read(random[:]); err != nil {
			return proxy.Preset{}, err
		}
		c.ShortIDs = []string{hex.EncodeToString(random[:8]), hex.EncodeToString(random[8:])}
		if err := proxy.ValidatePreset(c); err != nil {
			return proxy.Preset{}, err
		}
	}
	p := proxy.Preset{ID: auth.Random(), Config: c, CreatedAt: now(), Referenceable: proxy.PresetReferenceable(c), ReferenceIssues: proxy.PresetReferenceIssues(c)}
	raw, err := json.Marshal(c)
	if err != nil {
		return p, err
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO protocol_presets(id,name,protocol,config_json,created_at) VALUES(?,?,?,?,?) ON CONFLICT(name) DO NOTHING`, p.ID, c.Name, c.Protocol, string(raw), p.CreatedAt)
	if err != nil {
		return p, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return p, err
	}
	if n != 1 {
		return p, proxy.ErrConflict
	}
	if err = audit(ctx, tx, actor, action, "protocol_preset", p.ID); err != nil {
		return p, err
	}
	return p, tx.Commit()
}

func (s *Store) DeleteProtocolPreset(ctx context.Context, actor, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = presetAccess(ctx, tx, actor, true); err != nil {
		return err
	}
	var used bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM engine_drafts d CROSS JOIN json_each(d.services_json) j WHERE json_extract(j.value,'$.preset_id')=?
        UNION ALL SELECT 1 FROM engine_targets t CROSS JOIN json_each(t.public_snapshot,'$.services') j WHERE json_extract(j.value,'$.preset_id')=?
        UNION ALL SELECT 1 FROM engine_operations o CROSS JOIN json_each(o.public_snapshot,'$.services') j WHERE o.active=1 AND json_extract(j.value,'$.preset_id')=?)`, id, id, id).Scan(&used); err != nil {
		return err
	}
	if used {
		return proxy.ErrPresetInUse
	}
	var deleted string
	if err = tx.QueryRowContext(ctx, `DELETE FROM protocol_presets WHERE id=? RETURNING id`, id).Scan(&deleted); errors.Is(err, sql.ErrNoRows) {
		return auth.ErrNotFound
	}
	if err != nil {
		return err
	}
	if err = audit(ctx, tx, actor, "protocol_preset.delete", "protocol_preset", id); err != nil {
		return err
	}
	return tx.Commit()
}
