package httpapi

import (
	"context"
	"net/http"
	"net/url"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/inventory"
)

func (a *api) registerEntitySearch(routes routeRegistry) {
	routes.handle("GET /api/v1/search", "searchEntities", "viewer", 200, nil, inventory.SearchResult{}, a.user("viewer", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || len(query) != 1 || len(query["q"]) != 1 {
			problem(w, auth.ErrInvalid)
			return
		}
		repo, ok := a.Nodes.(interface {
			SearchEntities(context.Context, string, string) (inventory.SearchResult, error)
		})
		if !ok {
			fail(w, 503, "search_unavailable", "实体搜索暂不可用")
			return
		}
		out, err := repo.SearchEntities(r.Context(), s.User.ID, query.Get("q"))
		if err != nil {
			subscriptionProblem(w, err)
			return
		}
		w.Header().Set("Cache-Control", "private, no-store")
		writeJSON(w, 200, out)
	}))
}
