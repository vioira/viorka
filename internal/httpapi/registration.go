package httpapi

import (
	"errors"
	"net/http"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/inventory"
)

type RegistrationTokenValueResponse struct {
	Token string `json:"token"`
}
type RegistrationTokensResponse struct {
	Total int                      `json:"total"`
	Items []auth.RegistrationToken `json:"items"`
}
type RegistrationRecordsResponse struct {
	Total int                       `json:"total"`
	Items []auth.RegistrationRecord `json:"items"`
}
type RenameNodeRequest struct {
	Name         string `json:"name" doc:"New name, 1–128 UTF-8 bytes after trimming; control characters forbidden"`
	ExpectedName string `json:"expected_name" doc:"Previously read name; stale changes return 409"`
}

func (a *api) registerRegistration(routes routeRegistry) {
	routes.handle("POST /api/v1/node-registration-tokens", "createRegistrationToken", "admin", 201, auth.RegistrationOptions{}, auth.RegistrationSecret{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		var v auth.RegistrationOptions
		if !decodeLimit(w, r, &v, 128<<10) {
			return
		}
		result, err := a.Agents.CreateRegistrationToken(r.Context(), s.User.ID, v)
		if errors.Is(err, auth.ErrConflict) && v.Categories != nil {
			fail(w, 409, "category_conflict", "分类目录已变化，请核对分组与标签后重试。")
			return
		}
		if err != nil {
			problem(w, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 201, result)
	}))
	routes.handle("GET /api/v1/node-registration-tokens", "listRegistrationTokens", "admin", 200, nil, RegistrationTokensResponse{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		limit, offset, err := listPage(r, 50, 100)
		if err != nil {
			problem(w, err)
			return
		}
		items, total, err := a.Agents.RegistrationTokens(r.Context(), limit, offset)
		if err != nil {
			problem(w, err)
			return
		}
		writeJSON(w, 200, RegistrationTokensResponse{Items: items, Total: total})
	}))
	routes.handle("GET /api/v1/node-registration-tokens/{id}/secret", "getRegistrationTokenValue", "admin", 200, nil, RegistrationTokenValueResponse{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		w.Header().Set("Cache-Control", "no-store")
		if len(r.PathValue("id")) > 128 || r.URL.RawQuery != "" {
			problem(w, auth.ErrInvalid)
			return
		}
		token, err := a.Agents.RegistrationTokenValue(r.Context(), r.PathValue("id"))
		if err != nil {
			problem(w, err)
			return
		}
		writeJSON(w, 200, RegistrationTokenValueResponse{Token: token})
	}))
	routes.handle("DELETE /api/v1/node-registration-tokens/{id}", "revokeRegistrationToken", "admin", 204, nil, nil, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		if len(r.PathValue("id")) > 128 || r.URL.RawQuery != "" {
			problem(w, auth.ErrInvalid)
			return
		}
		if err := a.Agents.RevokeRegistrationToken(r.Context(), s.User.ID, r.PathValue("id")); err != nil {
			problem(w, err)
			return
		}
		w.WriteHeader(204)
	}))
	routes.handle("GET /api/v1/node-registration-tokens/{id}/nodes", "listRegistrationRecords", "admin", 200, nil, RegistrationRecordsResponse{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		if len(r.PathValue("id")) > 128 {
			problem(w, auth.ErrInvalid)
			return
		}
		limit, offset, err := listPage(r, 50, 100)
		if err != nil {
			problem(w, err)
			return
		}
		items, total, err := a.Agents.RegistrationRecords(r.Context(), r.PathValue("id"), limit, offset)
		if err != nil {
			problem(w, err)
			return
		}
		writeJSON(w, 200, RegistrationRecordsResponse{Items: items, Total: total})
	}))
	routes.handle("POST /api/v1/agents/register", "registerAgent", "", 201, auth.RegisterRequest{}, EnrollResponse{}, func(w http.ResponseWriter, r *http.Request) {
		if !a.allow(w, r) || !a.agentRequest(w, r) {
			return
		}
		var v auth.RegisterRequest
		if !decodeLimit(w, r, &v, 3<<20) {
			return
		}
		id, err := a.Agents.Register(r.Context(), v)
		if err != nil {
			problem(w, err)
			return
		}
		writeJSON(w, 201, EnrollResponse{NodeID: id, ProtocolVersion: "1.0"})
	})
	routes.handle("PATCH /api/v1/nodes/{id}", "renameNode", "admin", 204, RenameNodeRequest{}, nil, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		var v RenameNodeRequest
		if !decode(w, r, &v) {
			return
		}
		if err := inventory.Rename(r.Context(), a.Nodes, s.User.ID, r.PathValue("id"), v.Name, v.ExpectedName); err != nil {
			problem(w, err)
			return
		}
		w.WriteHeader(204)
	}))
}
