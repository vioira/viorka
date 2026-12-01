package httpapi

import (
	"context"
	"net/http"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/monitoring"
	"github.com/vioira/viorka/internal/proxy"
)

type enginePresenceRepository interface {
	Engine(context.Context, string, string) (proxy.Engine, error)
	EnginePresence(context.Context, string, string, string, monitoring.ServiceActivitySnapshot, time.Time) (monitoring.EnginePresence, error)
}

func (a *api) registerEnginePresence(routes routeRegistry) {
	routes.handle("GET /api/v1/engines/{id}/presence", "getEnginePresence", "admin", 200, nil, monitoring.EnginePresence{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, session auth.Session) {
		w.Header().Set("Cache-Control", "private, no-store")
		id := r.PathValue("id")
		repo, ok := a.Nodes.(enginePresenceRepository)
		if !ok {
			problem(w, proxy.ErrUnavailable)
			return
		}
		engine, err := repo.Engine(r.Context(), session.User.ID, id)
		if err != nil {
			problem(w, err)
			return
		}
		var snapshot monitoring.ServiceActivitySnapshot
		now := time.Now()
		if a.Telemetry != nil {
			snapshot, err = a.Telemetry.ServiceActivity(engine.NodeID, now)
			if err != nil {
				problem(w, err)
				return
			}
		}
		result, err := repo.EnginePresence(r.Context(), session.User.ID, engine.NodeID, id, snapshot, now)
		if err != nil {
			problem(w, err)
			return
		}
		writeJSON(w, http.StatusOK, result)
	}))
}
