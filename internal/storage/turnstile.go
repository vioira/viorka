package storage

import (
	"context"
	"fmt"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/realtime"
	"github.com/vioira/viorka/internal/settings"
)

func (s *Store) Turnstile(ctx context.Context) (settings.TurnstileConfig, error) {
	var c settings.TurnstileConfig
	err := s.db.QueryRowContext(ctx, `SELECT revision,enabled,login_enabled,site_key,secret_encrypted!=''
		FROM turnstile_settings WHERE id=1`).Scan(&c.Revision, &c.Enabled, &c.LoginEnabled, &c.SiteKey, &c.SecretConfigured)
	return c, err
}

func (s *Store) TurnstileLogin(ctx context.Context) (string, string, error) {
	var enabled, loginEnabled bool
	var siteKey, encrypted string
	err := s.db.QueryRowContext(ctx, `SELECT enabled,login_enabled,site_key,secret_encrypted FROM turnstile_settings WHERE id=1`).
		Scan(&enabled, &loginEnabled, &siteKey, &encrypted)
	if err != nil || !enabled || !loginEnabled {
		return "", "", err
	}
	raw, err := s.openEngine("turnstile", encrypted)
	if err != nil {
		return "", "", err
	}
	if len(raw) == 0 || siteKey == "" {
		return "", "", fmt.Errorf("missing Turnstile login credentials")
	}
	return siteKey, string(raw), nil
}

func (s *Store) SaveTurnstile(ctx context.Context, actor string, c settings.TurnstileConfig, secretKey string) (settings.TurnstileConfig, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return settings.TurnstileConfig{}, err
	}
	defer tx.Rollback()

	var revision int
	var encrypted string
	if err := tx.QueryRowContext(ctx, `SELECT revision,secret_encrypted FROM turnstile_settings WHERE id=1`).Scan(&revision, &encrypted); err != nil {
		return settings.TurnstileConfig{}, err
	}
	if revision != c.Revision {
		return settings.TurnstileConfig{}, auth.ErrConflict
	}
	if secretKey != "" {
		encrypted, err = s.sealEngine("turnstile", []byte(secretKey))
		if err != nil {
			return settings.TurnstileConfig{}, err
		}
	}
	if c.Enabled && encrypted == "" {
		return settings.TurnstileConfig{}, auth.ErrInvalid
	}
	result, err := tx.ExecContext(ctx, `UPDATE turnstile_settings SET revision=revision+1,enabled=?,login_enabled=?,site_key=?,secret_encrypted=? WHERE id=1 AND revision=?`,
		c.Enabled, c.LoginEnabled, c.SiteKey, encrypted, revision)
	if err != nil {
		return settings.TurnstileConfig{}, err
	}
	if count, err := result.RowsAffected(); err != nil {
		return settings.TurnstileConfig{}, err
	} else if count != 1 {
		return settings.TurnstileConfig{}, auth.ErrConflict
	}
	if err := audit(ctx, tx, actor, "settings.turnstile.update", "settings", "turnstile"); err != nil {
		return settings.TurnstileConfig{}, err
	}
	if err := s.commitChanges(tx, realtime.Change{Kind: "settings"}); err != nil {
		return settings.TurnstileConfig{}, err
	}
	c.Revision++
	c.SecretConfigured = encrypted != ""
	return c, nil
}
