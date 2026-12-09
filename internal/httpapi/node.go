package httpapi

import (
	"errors"
	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/inventory"
	"github.com/vioira/viorka/internal/monitoring"
	"net/http"
	"strconv"
	"strings"
)

const (
	maxBatchDeleteNodes    = 256
	batchDeleteBodyLimit   = 64 << 10
	nodeTasksActiveMessage = "节点有未完成任务，请等待任务结束或取消任务后再删除"
	nodeInUseMessage       = "节点仍有第三方引擎、独立代理服务、中转规则或其他配置依赖，请先处理"
	nodeDeleteMissingMsg   = "节点不存在或已被删除"
	nodeDeleteUnavailMsg   = "服务暂不可用，请稍后重试"
)

func (a *api) deleteNode(w http.ResponseWriter, r *http.Request, s auth.Session) {
	id := r.PathValue("id")
	if len(id) > 128 {
		problem(w, auth.ErrInvalid)
		return
	}
	err := a.Nodes.DeleteNode(r.Context(), s.User.ID, id)
	switch {
	case errors.Is(err, inventory.ErrNodeBusy):
		fail(w, 409, "node_tasks_active", nodeTasksActiveMessage)
		return
	case errors.Is(err, inventory.ErrNodeReferenced):
		fail(w, 409, "node_in_use", nodeInUseMessage)
		return
	case err != nil:
		problem(w, err)
		return
	}
	a.Gateway.Revoke(id)
	a.Gateway.ForgetMetrics(id)
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) batchDeleteNodes(w http.ResponseWriter, r *http.Request, s auth.Session) {
	var req BatchDeleteNodesRequest
	if !decodeLimit(w, r, &req, batchDeleteBodyLimit) {
		return
	}
	if len(req.NodeIDs) == 0 || len(req.NodeIDs) > maxBatchDeleteNodes {
		problem(w, auth.ErrInvalid)
		return
	}
	seen := make(map[string]struct{}, len(req.NodeIDs))
	for _, id := range req.NodeIDs {
		if id == "" || len(id) > 128 || strings.TrimSpace(id) != id {
			problem(w, auth.ErrInvalid)
			return
		}
		if _, dup := seen[id]; dup {
			problem(w, auth.ErrInvalid)
			return
		}
		seen[id] = struct{}{}
	}
	deleted := make([]string, 0, len(req.NodeIDs))
	failed := make([]BatchDeleteNodeFailure, 0)
	for i, id := range req.NodeIDs {
		err := a.Nodes.DeleteNode(r.Context(), s.User.ID, id)
		switch {
		case err == nil:
			a.Gateway.Revoke(id)
			a.Gateway.ForgetMetrics(id)
			deleted = append(deleted, id)
		case errors.Is(err, inventory.ErrNodeBusy):
			failed = append(failed, BatchDeleteNodeFailure{ID: id, Code: "node_tasks_active", Message: nodeTasksActiveMessage})
		case errors.Is(err, inventory.ErrNodeReferenced):
			failed = append(failed, BatchDeleteNodeFailure{ID: id, Code: "node_in_use", Message: nodeInUseMessage})
		case errors.Is(err, auth.ErrNotFound):
			failed = append(failed, BatchDeleteNodeFailure{ID: id, Code: "not_found", Message: nodeDeleteMissingMsg})
		default:
			if len(deleted) == 0 && len(failed) == 0 {
				problem(w, err)
				return
			}
			for _, remaining := range req.NodeIDs[i:] {
				failed = append(failed, BatchDeleteNodeFailure{ID: remaining, Code: "unavailable", Message: nodeDeleteUnavailMsg})
			}
			writeJSON(w, http.StatusOK, BatchDeleteNodesResponse{DeletedIDs: deleted, Failed: failed})
			return
		}
	}
	writeJSON(w, http.StatusOK, BatchDeleteNodesResponse{DeletedIDs: deleted, Failed: failed})
}

func (a *api) node(w http.ResponseWriter, r *http.Request, s auth.Session) {
	id := r.PathValue("id")
	if len(id) > 128 {
		problem(w, auth.ErrInvalid)
		return
	}
	n, err := a.Nodes.Node(r.Context(), id)
	if err != nil {
		problem(w, err)
		return
	}
	value, err := a.Gateway.ReadMetrics(n.ID, monitoring.Cursor{}, true)
	if err != nil {
		problem(w, err)
		return
	}
	snapshot := value.Snapshot
	snapshot.ManagementOnline = n.State == "online"
	if n.State != "online" && snapshot.Telemetry == nil {
		snapshot.Stale = true
	}
	n.Monitoring = &snapshot
	writeJSON(w, http.StatusOK, n)
}

func (a *api) nodeTasks(w http.ResponseWriter, r *http.Request, s auth.Session) {
	limit := 50
	var err error
	if value := r.URL.Query().Get("limit"); value != "" {
		limit, err = strconv.Atoi(value)
	}
	if err != nil || limit < 1 || limit > 100 || len(r.URL.Query().Get("after")) > 128 || len(r.PathValue("id")) > 128 {
		problem(w, auth.ErrInvalid)
		return
	}
	if _, err := a.Nodes.Node(r.Context(), r.PathValue("id")); err != nil {
		problem(w, err)
		return
	}
	items, err := a.Tasks.List(r.Context(), r.PathValue("id"), limit, r.URL.Query().Get("after"))
	if err != nil {
		problem(w, err)
		return
	}
	writeJSON(w, http.StatusOK, NodeTasksResponse{Items: taskResponses(items)})
}

func (a *api) saveNodeBilling(w http.ResponseWriter, r *http.Request, session auth.Session) {
	var update inventory.BillingUpdate
	if !decode(w, r, &update) {
		return
	}
	id := r.PathValue("id")
	if len(id) > 128 {
		problem(w, auth.ErrInvalid)
		return
	}
	billing, err := a.Nodes.SaveNodeBilling(r.Context(), session.User.ID, id, update)
	if err != nil {
		problem(w, err)
		return
	}
	writeJSON(w, http.StatusOK, billing)
}
