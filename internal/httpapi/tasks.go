package httpapi

import (
	"context"
	"net/http"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/scheduler"
)

type CancelTaskRequest struct {
	Force bool `json:"force"`
}

func (a *api) registerTaskCenter(routes routeRegistry) {
	routes.handle("POST /api/v1/tasks/{id}/cancel", "cancelTask", "operator", 204, CancelTaskRequest{}, nil, a.user("operator", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		var req CancelTaskRequest
		if !decode(w, r, &req) {
			return
		}
		repo, ok := a.Nodes.(interface {
			CancelTask(context.Context, string, string, bool) error
		})
		if !ok {
			problem(w, auth.ErrNotFound)
			return
		}
		if err := repo.CancelTask(r.Context(), s.User.ID, r.PathValue("id"), req.Force); err != nil {
			problem(w, err)
			return
		}
		w.WriteHeader(204)
	}))
	routes.handle("GET /api/v1/tasks", "listTasks", "viewer", 200, nil, TaskPageResponse{}, a.user("viewer", func(w http.ResponseWriter, r *http.Request, _ auth.Session) {
		q := r.URL.Query()
		limit, offset, err := listPage(r, 50, 100, "state", "node_id", "operation", "q", "since", "until")
		if err != nil {
			problem(w, err)
			return
		}
		state := q.Get("state")
		if state == "" {
			state = "all"
		}
		filter := scheduler.TaskFilter{
			NodeID:    q.Get("node_id"),
			Operation: q.Get("operation"),
			Query:     q.Get("q"),
			Since:     q.Get("since"),
			Until:     q.Get("until"),
		}
		result, err := a.Tasks.PageFiltered(r.Context(), limit, offset, state, filter)
		if err != nil {
			problem(w, err)
			return
		}
		if sink, ok := w.(*browserResponse); ok {
			sink.oldestTask = result.OldestCreatedAt
		}
		writeJSON(w, 200, TaskPageResponse{Items: taskResponses(result.Items), Total: result.Total})
	}))
	routes.handle("GET /api/v1/tasks/summary", "taskSummary", "viewer", 200, nil, scheduler.Summary{}, a.user("viewer", func(w http.ResponseWriter, r *http.Request, _ auth.Session) {
		if len(r.URL.Query()) != 0 {
			problem(w, auth.ErrInvalid)
			return
		}
		result, err := a.Tasks.Summary(r.Context())
		if err != nil {
			problem(w, err)
			return
		}
		writeJSON(w, 200, result)
	}))
}
