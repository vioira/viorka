package settings

import (
	"context"
	"strings"
	"unicode"

	"github.com/vioira/viorka/internal/auth"
)

type TurnstileConfig struct {
	Revision         int    `json:"revision"`
	Enabled          bool   `json:"enabled"`
	LoginEnabled     bool   `json:"login_enabled"`
	SiteKey          string `json:"site_key"`
	SecretConfigured bool   `json:"secret_configured"`
}

type TurnstileEdit struct {
	Revision     int    `json:"revision" minimum:"1"`
	Enabled      *bool  `json:"enabled" nullable:"false"`
	LoginEnabled *bool  `json:"login_enabled" nullable:"false"`
	SiteKey      string `json:"site_key" maxLength:"256"`
	SecretKey    string `json:"secret_key,omitempty" maxLength:"256" writeOnly:"true" doc:"An omitted or empty value preserves the saved secret."`
}

func (s *Service) Turnstile(ctx context.Context) (TurnstileConfig, error) {
	return s.repo.Turnstile(ctx)
}

func (s *Service) SaveTurnstile(ctx context.Context, actor string, edit TurnstileEdit) (TurnstileConfig, error) {
	edit.SiteKey = strings.TrimSpace(edit.SiteKey)
	edit.SecretKey = strings.TrimSpace(edit.SecretKey)
	if edit.Revision < 1 || edit.Enabled == nil || edit.LoginEnabled == nil ||
		!validTurnstileKey(edit.SiteKey) || !validTurnstileKey(edit.SecretKey) || ((*edit.Enabled || *edit.LoginEnabled) && edit.SiteKey == "") {
		return TurnstileConfig{}, auth.ErrInvalid
	}
	c := TurnstileConfig{Revision: edit.Revision, Enabled: *edit.Enabled, LoginEnabled: *edit.LoginEnabled, SiteKey: edit.SiteKey}
	return s.repo.SaveTurnstile(ctx, actor, c, edit.SecretKey)
}

func validTurnstileKey(value string) bool {
	return len(value) <= 256 && strings.IndexFunc(value, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}) == -1
}
