package httpapi

import (
	"net/http"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/settings"
)

func (a *api) registerTurnstileSettings(routes routeRegistry) {
	routes.handle("GET /api/v1/settings/turnstile", "getTurnstileSettings", "admin", 200, nil, settings.TurnstileConfig{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		if a.Settings == nil {
			problem(w, auth.ErrNotFound)
			return
		}
		config, err := a.Settings.Turnstile(r.Context())
		if err != nil {
			problem(w, err)
			return
		}
		writeJSON(w, http.StatusOK, config)
	}))
	routes.handle("PUT /api/v1/settings/turnstile", "saveTurnstileSettings", "admin", 200, settings.TurnstileEdit{}, settings.TurnstileConfig{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		if a.Settings == nil {
			problem(w, auth.ErrNotFound)
			return
		}
		var edit settings.TurnstileEdit
		if !decode(w, r, &edit) {
			return
		}
		config, err := a.Settings.SaveTurnstile(r.Context(), s.User.ID, edit)
		if err != nil {
			problem(w, err)
			return
		}
		writeJSON(w, http.StatusOK, config)
	}))
}
