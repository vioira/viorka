package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/vioira/viorka/internal/auth"
)

type LoginOptions struct {
	TurnstileSiteKey string `json:"turnstile_site_key"`
}

func newTurnstileClient() *http.Client {
	return &http.Client{
		Timeout: 5 * time.Second,
		// Never forward the secret to a redirect target.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func turnstileUnavailable(w http.ResponseWriter) {
	fail(w, http.StatusServiceUnavailable, "turnstile_unavailable", "人机验证服务暂时不可用，请稍后重试或联系管理员")
}

func (a *api) readTurnstile(w http.ResponseWriter, r *http.Request, includeSecret bool) (auth.TurnstilePolicy, bool) {
	if a.Auth != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		p, err := a.Auth.TurnstilePolicy(ctx, includeSecret)
		if err == nil {
			return p, true
		}
	}
	turnstileUnavailable(w)
	return auth.TurnstilePolicy{}, false
}

func (a *api) loginTurnstile(w http.ResponseWriter, r *http.Request, includeSecret bool) (auth.TurnstilePolicy, bool) {
	p, ok := a.readTurnstile(w, r, includeSecret)
	if ok && p.Global && accessExpiry(r, p).IsZero() {
		accessRequired(w)
		return p, false
	}
	return p, ok
}

// Bind both passkey steps to the policy under which the ceremony started.
func loginBinding(p auth.TurnstilePolicy) string {
	if p.Global || p.Login {
		return fmt.Sprintf("turnstile:%d", p.Revision)
	}
	return ""
}

func (a *api) loginOptions(w http.ResponseWriter, r *http.Request) {
	if !a.allow(w, r) {
		return
	}
	if p, ok := a.loginTurnstile(w, r, false); ok {
		siteKey := ""
		if p.Login && !p.Global {
			siteKey = p.SiteKey
		}
		writeJSON(w, http.StatusOK, LoginOptions{TurnstileSiteKey: siteKey})
	}
}

func (a *api) verifyLoginTurnstile(w http.ResponseWriter, r *http.Request, token string) (string, bool) {
	p, ok := a.loginTurnstile(w, r, true)
	if !ok {
		return "", false
	}
	if p.Login && !p.Global && !a.checkTurnstileToken(w, r, p, token, "login") {
		return "", false
	}
	return loginBinding(p), true
}

func (a *api) checkTurnstileToken(w http.ResponseWriter, r *http.Request, p auth.TurnstilePolicy, token, action string) bool {
	// Callers have already checked Origin against the panel allowlist.
	origin, err := url.Parse(r.Header.Get("Origin"))
	if err != nil || origin.Hostname() == "" {
		fail(w, http.StatusForbidden, "origin_rejected", "请求来源不受信任")
		return false
	}
	if len(token) > 0 && len(token) <= 2048 {
		valid, err := a.verifyTurnstile(r.Context(), p.Secret, token, a.requestIP(r), origin.Hostname(), action)
		if err != nil {
			turnstileUnavailable(w)
			return false
		}
		if valid {
			return true
		}
	}
	fail(w, http.StatusForbidden, "turnstile_failed", "请重新完成人机验证")
	return false
}

func (a *api) verifyTurnstile(ctx context.Context, secret, token, ip, hostname, action string) (bool, error) {
	form := url.Values{"secret": {secret}, "response": {token}}
	if ip != "" {
		form.Set("remoteip", ip)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://challenges.cloudflare.com/turnstile/v0/siteverify", strings.NewReader(form.Encode()))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := a.turnstileClient.Do(req)
	if err != nil {
		return false, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return false, errors.New("turnstile siteverify unavailable")
	}
	const maxResponse = 16 << 10
	body, err := io.ReadAll(io.LimitReader(res.Body, maxResponse+1))
	if err != nil || len(body) > maxResponse {
		return false, errors.New("invalid turnstile response")
	}
	var result struct {
		Success  *bool    `json:"success"`
		Action   string   `json:"action"`
		Hostname string   `json:"hostname"`
		Errors   []string `json:"error-codes"`
	}
	if err := json.Unmarshal(body, &result); err != nil || result.Success == nil {
		return false, errors.New("invalid turnstile response")
	}
	for _, code := range result.Errors {
		switch code {
		case "internal-error", "invalid-input-secret", "missing-input-secret", "bad-request":
			return false, errors.New("turnstile siteverify unavailable")
		}
	}
	return *result.Success && result.Action == action && strings.EqualFold(result.Hostname, hostname), nil
}
