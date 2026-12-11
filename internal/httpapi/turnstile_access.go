package httpapi

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/realtime"
)

const accessCookie = "viorka_access"
const accessLifetime = 12 * time.Hour

type AccessOptions struct {
	TurnstileSiteKey string `json:"turnstile_site_key"`
	ValidForMS       int64  `json:"valid_for_ms,omitempty"`
}

type AccessVerification struct {
	Token string `json:"turnstile_token" minLength:"1" maxLength:"2048"`
}

func accessSignature(key []byte, host, payload string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(strings.ToLower(host) + "\x00" + payload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func accessExpiry(r *http.Request, p auth.TurnstilePolicy) time.Time {
	c, err := r.Cookie(accessCookie)
	if err != nil || len(c.Value) > 160 || len(p.AccessSigningKey) == 0 {
		return time.Time{}
	}
	payload, sig, ok := strings.Cut(c.Value, ".")
	if !ok || !hmac.Equal([]byte(sig), []byte(accessSignature(p.AccessSigningKey, r.Host, payload))) {
		return time.Time{}
	}
	stamp, _, _ := strings.Cut(payload, "-")
	seconds, err := strconv.ParseInt(stamp, 10, 64)
	expires := time.Unix(seconds, 0)
	if err != nil || !time.Now().Before(expires) {
		return time.Time{}
	}
	return expires
}

func accessRequired(w http.ResponseWriter) {
	fail(w, http.StatusForbidden, "turnstile_access_required", "请先完成访问验证")
}

func (a *api) accessOptions(w http.ResponseWriter, r *http.Request) {
	p, ok := a.readTurnstile(w, r, false)
	if !ok {
		return
	}
	var options AccessOptions
	if p.Global {
		if expires := accessExpiry(r, p); !expires.IsZero() {
			options.ValidForMS = max(1, time.Until(expires).Milliseconds())
		} else {
			if !a.allow(w, r) {
				return
			}
			options.TurnstileSiteKey = p.SiteKey
		}
	}
	writeJSON(w, http.StatusOK, options)
}

func (a *api) verifyAccess(w http.ResponseWriter, r *http.Request) {
	if !a.allowedOrigin(r) {
		fail(w, http.StatusForbidden, "origin_rejected", "请求来源不受信任")
		return
	}
	if !a.allow(w, r) {
		return
	}
	var input AccessVerification
	if !decode(w, r, &input) {
		return
	}
	p, ok := a.readTurnstile(w, r, true)
	if !ok {
		return
	}
	if p.Global && accessExpiry(r, p).IsZero() {
		if !a.checkTurnstileToken(w, r, p, input.Token, "access") {
			return
		}
		payload := strconv.FormatInt(time.Now().Add(accessLifetime).Unix(), 10) + "-" + auth.Random()
		http.SetCookie(w, &http.Cookie{Name: accessCookie, Value: payload + "." + accessSignature(p.AccessSigningKey, r.Host, payload), Path: "/", HttpOnly: true, Secure: strings.HasPrefix(r.Header.Get("Origin"), "https://") || strings.HasPrefix(a.activeOrigin(), "https://"), SameSite: http.SameSiteStrictMode})
	}
	w.WriteHeader(http.StatusNoContent)
}

// Classify registered operations, not user-controlled request headers or raw URL prefixes.
func browserAccessRoute(path, id, role string) bool {
	if !strings.HasPrefix(path, "/api/v1/") || strings.HasPrefix(path, "/api/v1/agents/") || role == "scan_hook" {
		return false
	}
	switch id {
	case "downloadSubscription", "accessOptions", "verifyAccess", "loginOptions", "login", "beginPasskeyLogin", "finishPasskeyLogin":
		return false
	}
	return true
}

func (a *api) requireBrowserAccess(next http.HandlerFunc, stream bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var sub *realtime.Subscription
		if stream {
			sub = a.Events.Subscribe(func(c realtime.Change) bool { return c.Kind == "settings" })
			defer sub.Close()
		}
		p, ok := a.readTurnstile(w, r, false)
		if !ok {
			return
		}
		expires := accessExpiry(r, p)
		if p.Global && expires.IsZero() {
			accessRequired(w)
			return
		}
		if !stream {
			next(w, r)
			return
		}
		// End live streams at expiry and recheck policy after settings changes.
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		if p.Global {
			var stop context.CancelFunc
			ctx, stop = context.WithDeadline(ctx, expires)
			defer stop()
		}
		go func() {
			for {
				select {
				case <-ctx.Done():
					return
				case <-sub.Wake:
					sub.Drain()
					read, stop := context.WithTimeout(ctx, 5*time.Second)
					current, err := a.Auth.TurnstilePolicy(read, false)
					stop()
					if err != nil || (current.Global && accessExpiry(r, current).IsZero()) {
						cancel()
						return
					}
				}
			}
		}()
		next(w, r.WithContext(ctx))
	}
}

func (a *api) documentationPage(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if a.Auth != nil {
			p, ok := a.readTurnstile(w, r, false)
			if !ok {
				return
			}
			if p.Global && accessExpiry(r, p).IsZero() {
				if a.Web == nil {
					accessRequired(w)
					return
				}
				webHandler(a.Web).ServeHTTP(w, r)
				return
			}
		}
		next(w, r)
	}
}
