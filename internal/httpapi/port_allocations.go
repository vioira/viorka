package httpapi

import (
	"context"
	"net/http"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
)

type ImportPortsResponse struct {
	Items []proxy.PortAllocation `json:"items"`
}

type portAllocationRepository interface {
	PortAllocations(context.Context, string, string, int, int, bool) (proxy.PortAllocationPage, error)
	SavePortAllocations(context.Context, string, string, string, proxy.PortMappingRange) ([]proxy.PortAllocation, error)
	DeletePortAllocation(context.Context, string, string, string) error
}

func (a *api) registerPortAllocations(routes routeRegistry) {
	const path = "/api/v1/nodes/{nodeId}/port-allocations"
	repo := func(w http.ResponseWriter) (portAllocationRepository, bool) {
		store, ok := a.Nodes.(portAllocationRepository)
		if !ok {
			problem(w, proxy.ErrUnavailable)
		}
		return store, ok
	}
	list := func(available bool, role string) http.HandlerFunc {
		return a.user(role, func(w http.ResponseWriter, r *http.Request, s auth.Session) {
			limit, offset, err := listPage(r, 100, 100)
			if err != nil {
				problem(w, proxy.ErrInvalid)
				return
			}
			store, ok := repo(w)
			if !ok {
				return
			}
			page, err := store.PortAllocations(r.Context(), s.User.ID, r.PathValue("nodeId"), offset, limit, available)
			if err != nil {
				problem(w, err)
				return
			}
			writeJSON(w, 200, page)
		})
	}
	routes.handle("GET "+path, "listPortAllocations", "admin", 200, nil, proxy.PortAllocationPage{}, list(false, "admin"))
	routes.handle("GET /api/v1/nodes/{nodeId}/available-ports", "listAvailablePorts", "operator", 200, nil, proxy.PortAllocationPage{}, list(true, "operator"))
	save := func(batch bool, status int) http.HandlerFunc {
		return a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
			input := proxy.PortMappingRange{Count: 1}
			if batch {
				input.Count = 0
				if !decode(w, r, &input) {
					return
				}
			} else if !decode(w, r, &input.PortMapping) {
				return
			}
			store, ok := repo(w)
			if !ok {
				return
			}
			items, err := store.SavePortAllocations(r.Context(), s.User.ID, r.PathValue("nodeId"), r.PathValue("id"), input)
			if err != nil {
				problem(w, err)
				return
			}
			if batch {
				writeJSON(w, status, ImportPortsResponse{Items: items})
				return
			}
			writeJSON(w, status, items[0])
		})
	}
	routes.handle("POST "+path, "createPortAllocation", "admin", 201, proxy.PortMapping{}, proxy.PortAllocation{}, save(false, 201))
	routes.handle("POST "+path+"/import", "importPortAllocations", "admin", 201, proxy.PortMappingRange{}, ImportPortsResponse{}, save(true, 201))
	routes.handle("PUT "+path+"/{id}", "updatePortAllocation", "admin", 200, proxy.PortMapping{}, proxy.PortAllocation{}, save(false, 200))
	routes.handle("DELETE "+path+"/{id}", "deletePortAllocation", "admin", 204, nil, nil, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		store, ok := repo(w)
		if !ok {
			return
		}
		if err := store.DeletePortAllocation(r.Context(), s.User.ID, r.PathValue("nodeId"), r.PathValue("id")); err != nil {
			problem(w, err)
			return
		}
		w.WriteHeader(204)
	}))
}
