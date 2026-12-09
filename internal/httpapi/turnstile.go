package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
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

func (a *api) loginTurnstileKeys(w http.ResponseWriter, r *http.Request) (siteKey, secret string, ok bool) {
	if a.Auth != nil {
		siteKey, secret, err := a.Auth.TurnstileLogin(r.Context())
		if err == nil {
			return siteKey, secret, true
		}
	}
	turnstileUnavailable(w)
	return "", "", false
}

func (a *api) loginOptions(w http.ResponseWriter, r *http.Request) {
	if !a.allow(w, r) {
		return
	}
	if siteKey, _, ok := a.loginTurnstileKeys(w, r); ok {
		writeJSON(w, http.StatusOK, LoginOptions{TurnstileSiteKey: siteKey})
	}
}

func (a *api) verifyLoginTurnstile(w http.ResponseWriter, r *http.Request, token string) (string, bool) {
	siteKey, secret, ok := a.loginTurnstileKeys(w, r)
	if !ok {
		return "", false
	}
	if siteKey == "" {
		return "", true
	}
	// Both login endpoints have already checked Origin against the panel allowlist.
	origin, err := url.Parse(r.Header.Get("Origin"))
	if err != nil || origin.Hostname() == "" {
		fail(w, http.StatusForbidden, "origin_rejected", "请求来源不受信任")
		return "", false
	}
	if len(token) > 0 && len(token) <= 2048 {
		valid, err := a.verifyTurnstile(r.Context(), secret, token, a.requestIP(r), origin.Hostname())
		if err != nil {
			turnstileUnavailable(w)
			return "", false
		}
		if valid {
			return siteKey, true
		}
	}
	fail(w, http.StatusForbidden, "turnstile_failed", "请重新完成人机验证")
	return "", false
}

func (a *api) verifyTurnstile(ctx context.Context, secret, token, ip, hostname string) (bool, error) {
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
	return *result.Success && result.Action == "login" && strings.EqualFold(result.Hostname, hostname), nil
}
