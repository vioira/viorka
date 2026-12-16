package httpapi

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/inventory"
	"github.com/vioira/viorka/internal/monitoring"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/scheduler"
)

const (
	maxBatchDeleteNodes     = 256
	batchDeleteBodyLimit    = 64 << 10
	nodeTasksActiveMessage  = "节点有未完成任务，请等待任务结束或取消任务后再删除"
	nodeInUseMessage        = "节点仍有第三方引擎、独立代理服务、中转规则或其他配置依赖，请先处理"
	nodeNotOfflineMessage   = "仅可移除离线或已禁用的节点，请确认管理连接已断开后重试"
	nodeRelayLandingMessage = "仍有其他入口引用所选落地节点，请先更换落地或撤除并删除线路。入口也已弃用时，可一起勾选移除"
	nodeDeleteMissingMsg    = "节点不存在或已被删除"
	nodeDeleteUnavailMsg    = "服务暂不可用，请稍后重试"
)

func (a *api) nodeOptions(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	limit, offset, err := listPage(r, 20, 20, "q")
	if err != nil {
		problem(w, err)
		return
	}
	page, err := a.Nodes.NodeOptions(r.Context(), r.URL.Query().Get("q"), limit, offset)
	if err != nil {
		problem(w, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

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
	remaining := req.NodeIDs
	var landings []string
	for len(remaining) > 0 || len(landings) > 0 {
		// Try each node independently. Recheck blocked landings together at
		// the end: entries may have gone away, or routes may be reciprocal.
		group := len(remaining) == 0
		var ids []string
		if group {
			ids, landings = landings, nil
		} else {
			ids, remaining = remaining[:1], remaining[1:]
		}
		var err error
		if req.RetireOffline {
			err = a.Gateway.WithDisconnectedNodes(ids, func() error {
				return a.Nodes.RetireOfflineNodes(r.Context(), s.User.ID, ids)
			})
		} else {
			err = a.Nodes.DeleteNode(r.Context(), s.User.ID, ids[0])
		}
		if err == nil {
			for _, id := range ids {
				a.Gateway.Revoke(id)
				a.Gateway.ForgetMetrics(id)
			}
			deleted = append(deleted, ids...)
			continue
		}
		var code, message string
		notOffline := req.RetireOffline && (errors.Is(err, auth.ErrConflict) || errors.Is(err, inventory.ErrNodeConnected))
		switch {
		case errors.Is(err, inventory.ErrNodeBusy):
			code, message = "node_tasks_active", nodeTasksActiveMessage
		case errors.Is(err, inventory.ErrNodeReferenced):
			code, message = "node_in_use", nodeInUseMessage
		case errors.Is(err, inventory.ErrNodeRelayLanding):
			if !group && req.RetireOffline && len(req.NodeIDs) > 1 {
				landings = append(landings, ids[0])
				continue
			}
			code, message = "node_relay_landing", nodeRelayLandingMessage
		case len(ids) > 1 && (errors.Is(err, auth.ErrNotFound) || notOffline):
			code, message = "node_group_changed", "中转节点状态已变化，请刷新并重新选择已断开连接的节点"
		case notOffline:
			code, message = "node_not_offline", nodeNotOfflineMessage
		case errors.Is(err, auth.ErrNotFound):
			code, message = "not_found", nodeDeleteMissingMsg
		default:
			code, message = "unavailable", nodeDeleteUnavailMsg
			if errors.Is(err, proxy.ErrForbidden) {
				code, message = "forbidden", "当前角色无权执行此操作"
				if len(deleted) == 0 {
					fail(w, http.StatusForbidden, code, message)
					return
				}
			} else if len(deleted) == 0 && len(failed) == 0 && len(landings) == 0 {
				problem(w, err)
				return
			}
			ids = slices.Concat(ids, remaining, landings)
			remaining, landings = nil, nil
		}
		for _, id := range ids {
			failed = append(failed, BatchDeleteNodeFailure{ID: id, Code: code, Message: message})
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
	value, err := a.sharedMetricDetail(r.Context(), n.ID, monitoring.Cursor{}, true)
	if err != nil {
		problem(w, err)
		return
	}
	snapshot := value.Snapshot
	health := a.Gateway.AgentHealth(n.ID)
	snapshot.AgentHealth = &health
	snapshot.ManagementOnline = n.State == "online"
	if n.State != "online" && snapshot.Telemetry == nil {
		snapshot.Stale = true
	}
	n.Monitoring = &snapshot
	writeJSON(w, http.StatusOK, n)
}

func (a *api) nodeTasks(w http.ResponseWriter, r *http.Request, s auth.Session) {
	if len(r.PathValue("id")) > 128 {
		problem(w, auth.ErrInvalid)
		return
	}
	limit, offset, err := listPage(r, 50, 100)
	if err != nil {
		problem(w, err)
		return
	}
	if _, err := a.Nodes.Node(r.Context(), r.PathValue("id")); err != nil {
		problem(w, err)
		return
	}
	page, err := a.Tasks.PageFiltered(r.Context(), limit, offset, "all", scheduler.TaskFilter{NodeID: r.PathValue("id")})
	if err != nil {
		problem(w, err)
		return
	}
	writeJSON(w, http.StatusOK, NodeTasksResponse{Items: taskResponses(page.Items), Total: page.Total})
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
