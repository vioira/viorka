package httpapi

import (
	"context"
	"net/http"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
)

type grantRepository interface {
	EngineGrants(context.Context, string, string, string) ([]proxy.NodeGrant, error)
	DeleteEngineGrant(context.Context, string, string, string) error
	TransferSubscriptionOwners(context.Context, string, string, string) (int64, error)
}
type grantList struct {
	Items []proxy.NodeGrant `json:"items"`
}
type transferOwnerRequest struct {
	RecipientID string `json:"recipient_id"`
}
type transferOwnerResponse struct {
	Count int64 `json:"transferred_count"`
}

func (a *api) registerAccountAccess(routes routeRegistry) {
	repository := func(w http.ResponseWriter) (grantRepository, bool) {
		repo, ok := a.Nodes.(grantRepository)
		if !ok {
			problem(w, proxy.ErrUnavailable)
		}
		return repo, ok
	}
	list := func(byNode bool) http.HandlerFunc {
		return a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
			repo, ok := repository(w)
			if !ok {
				return
			}
			node, user := "", r.PathValue("id")
			if byNode {
				node, user = user, ""
			}
			out, err := repo.EngineGrants(r.Context(), s.User.ID, node, user)
			if err != nil {
				problem(w, err)
				return
			}
			writeJSON(w, 200, grantList{out})
		})
	}
	routes.handle("GET /api/v1/nodes/{id}/engine-access", "listNodeEngineAccess", "admin", 200, nil, grantList{}, list(true))
	routes.handle("GET /api/v1/users/{id}/engine-access", "listUserEngineAccess", "admin", 200, nil, grantList{}, list(false))
	del := func(byNode bool) http.HandlerFunc {
		return a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
			repo, ok := repository(w)
			if !ok {
				return
			}
			user, node := r.PathValue("id"), r.PathValue("nodeId")
			if byNode {
				node, user = r.PathValue("id"), r.PathValue("userId")
			}
			if err := repo.DeleteEngineGrant(r.Context(), s.User.ID, node, user); err != nil {
				problem(w, err)
				return
			}
			w.WriteHeader(204)
		})
	}
	routes.handle("DELETE /api/v1/nodes/{id}/engine-access/{userId}", "removeNodeEngineAccess", "admin", 204, nil, nil, del(true))
	routes.handle("DELETE /api/v1/users/{id}/engine-access/{nodeId}", "removeUserEngineAccess", "admin", 204, nil, nil, del(false))
	routes.handle("POST /api/v1/users/{id}/subscription-ownership", "transferSubscriptionOwnership", "admin", 200, transferOwnerRequest{}, transferOwnerResponse{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		var body transferOwnerRequest
		if !decode(w, r, &body) {
			return
		}
		repo, ok := repository(w)
		if !ok {
			return
		}
		count, err := repo.TransferSubscriptionOwners(r.Context(), s.User.ID, r.PathValue("id"), body.RecipientID)
		if err != nil {
			problem(w, err)
			return
		}
		writeJSON(w, 200, transferOwnerResponse{count})
	}))
}
