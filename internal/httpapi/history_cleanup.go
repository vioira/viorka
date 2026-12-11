package httpapi

import (
	"context"
	"net/http"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/settings"
)

func (a *api) registerHistoryCleanup(routes routeRegistry) {
	const path = "/api/v1/settings/cleanup/{id}"
	handler := func(next func(http.ResponseWriter, *http.Request, auth.Session)) http.HandlerFunc {
		return a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
			scope := r.PathValue("id")
			if scope != settings.TaskHistory && scope != settings.AuditHistory {
				problem(w, auth.ErrNotFound)
				return
			}
			if a.Cleanup == nil {
				fail(w, 503, "cleanup_unavailable", "清理策略暂不可用，请稍后重试")
				return
			}
			ctx, stop := context.WithTimeout(r.Context(), 8*time.Second)
			defer stop()
			next(w, r.WithContext(ctx), s)
		})
	}
	routes.handle("GET "+path, "getCleanupPolicy", "admin", 200, nil, settings.CleanupStatus{}, handler(func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		status, err := a.Cleanup.CleanupStatus(r.Context(), r.PathValue("id"))
		if err != nil {
			problem(w, err)
			return
		}
		writeJSON(w, 200, status)
	}))
	routes.handle("PUT "+path, "saveCleanupPolicy", "admin", 200, settings.CleanupPolicy{}, settings.CleanupStatus{}, handler(func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		p, ok := decodeCleanupPolicy(w, r)
		if !ok {
			return
		}
		status, err := a.Cleanup.SaveCleanupPolicy(r.Context(), s.User.ID, r.PathValue("id"), p)
		if err != nil {
			problem(w, err)
			return
		}
		writeJSON(w, 200, status)
	}))
	routes.handle("POST "+path+"/preview", "previewCleanupPolicy", "admin", 200, settings.CleanupPolicy{}, settings.CleanupPreview{}, handler(func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		p, ok := decodeCleanupPolicy(w, r)
		if !ok {
			return
		}
		preview, err := a.Cleanup.PreviewCleanup(r.Context(), r.PathValue("id"), p)
		if err != nil {
			problem(w, err)
			return
		}
		writeJSON(w, 200, preview)
	}))
}

// Missing or null members in a replacement must not silently turn off the
// policy or its count floor. Zero is meaningful for both count and UTC hour.
func decodeCleanupPolicy(w http.ResponseWriter, r *http.Request) (settings.CleanupPolicy, bool) {
	var body struct {
		settings.CleanupPolicy
		Enabled *bool `json:"enabled"`
	}
	body.KeepCount, body.HourUTC = -1, -1
	if !decode(w, r, &body) {
		return body.CleanupPolicy, false
	}
	if body.Enabled == nil {
		problem(w, auth.ErrInvalid)
		return body.CleanupPolicy, false
	}
	body.CleanupPolicy.Enabled = *body.Enabled
	return body.CleanupPolicy, true
}
