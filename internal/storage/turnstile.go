package storage

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"fmt"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/realtime"
	"github.com/vioira/viorka/internal/settings"
)

func (s *Store) Turnstile(ctx context.Context) (settings.TurnstileConfig, error) {
	var c settings.TurnstileConfig
	err := s.reader().QueryRowContext(ctx, `SELECT revision,enabled,login_enabled,site_key,secret_encrypted!=''
		FROM turnstile_settings WHERE id=1`).Scan(&c.Revision, &c.Enabled, &c.LoginEnabled, &c.SiteKey, &c.SecretConfigured)
	return c, err
}

func (s *Store) TurnstilePolicy(ctx context.Context, includeSecret bool) (auth.TurnstilePolicy, error) {
	var p auth.TurnstilePolicy
	var encrypted string
	err := s.reader().QueryRowContext(ctx, `SELECT revision,enabled,login_enabled,site_key,secret_encrypted FROM turnstile_settings WHERE id=1`).
		Scan(&p.Revision, &p.Global, &p.Login, &p.SiteKey, &encrypted)
	if err != nil || (!p.Global && !p.Login) {
		return p, err
	}
	if p.SiteKey == "" || encrypted == "" {
		return p, fmt.Errorf("missing Turnstile credentials")
	}
	if includeSecret {
		raw, err := s.openEngine("turnstile", encrypted)
		if err != nil {
			return p, err
		}
		if len(raw) == 0 {
			return p, fmt.Errorf("empty Turnstile secret")
		}
		p.Secret = string(raw)
	}
	if p.Global {
		key := hmac.New(sha256.New, s.engineKey)
		fmt.Fprintf(key, "turnstile-access-v1:%d:%s", p.Revision, encrypted)
		p.AccessSigningKey = key.Sum(nil)
	}
	return p, nil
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
	if (c.Enabled || c.LoginEnabled) && encrypted == "" {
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
