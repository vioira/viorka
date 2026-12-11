package httpapi

import (
	"net/http"

	"github.com/vioira/viorka/internal/audit"
	"github.com/vioira/viorka/internal/auth"
)

type AuditRecord struct {
	TargetUserID   string `json:"target_user_id,omitempty" doc:"节点授权的目标用户或订阅归属移交的接收者"`
	ID             string `json:"id"`
	Kind           string `json:"kind" enum:"user,system"`
	ActorID        string `json:"actor_id"`
	Actor          string `json:"actor"`
	Action         string `json:"action" doc:"稳定的审计操作标识"`
	ActionLabel    string `json:"action_label" doc:"后端提供的中文操作文案，未知操作返回未知操作；任务提交不代表执行成功"`
	ResourceType   string `json:"resource_type"`
	ResourceID     string `json:"resource_id"`
	SourceIP       string `json:"source_ip"`
	SourceLocation string `json:"source_location" doc:"读取时按来源 IP 解析的近似归属地，与登录会话格式一致"`
	CreatedAt      string `json:"created_at"`
}
type AuditLogsResponse struct {
	Items []AuditRecord `json:"items"`
	Total int           `json:"total"`
}

func (a *api) registerAudit(routes routeRegistry) {
	routes.handle("GET /api/v1/audit-logs", "listAuditLogs", "admin", 200, nil, AuditLogsResponse{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		q := r.URL.Query()
		limit, offset, err := listPage(r, 50, 100, "kind", "actor", "action", "resource_type", "q", "since", "until")
		if err != nil {
			problem(w, err)
			return
		}
		kind := q.Get("kind")
		if kind == "" {
			kind = "all"
		}
		if kind != "all" && kind != "user" && kind != "system" {
			problem(w, auth.ErrInvalid)
			return
		}
		if a.Audit == nil {
			fail(w, 503, "audit_unavailable", "审计存储不可用，请稍后重试")
			return
		}
		filter := audit.Filter{
			Actor:        q.Get("actor"),
			Action:       q.Get("action"),
			ResourceType: q.Get("resource_type"),
			Query:        q.Get("q"),
			Since:        q.Get("since"),
			Until:        q.Get("until"),
		}
		items, total, err := a.Audit.AuditLogsFiltered(r.Context(), limit, offset, kind, filter)
		if err != nil {
			problem(w, err)
			return
		}
		result := AuditLogsResponse{Items: []AuditRecord{}, Total: total}
		locations := make(map[string]string)
		for _, v := range items {
			k := "user"
			if v.ActorID == "" {
				k = "system"
			}
			location, ok := locations[v.SourceIP]
			if !ok {
				location = a.ipLocation(v.SourceIP)
				locations[v.SourceIP] = location
			}
			result.Items = append(result.Items, AuditRecord{
				TargetUserID: v.TargetUserID, ID: v.ID, Kind: k,
				ActorID: v.ActorID, Actor: v.Actor, Action: v.Action, ActionLabel: audit.ActionLabel(v.Action),
				ResourceType: v.ResourceType, ResourceID: v.ResourceID,
				SourceIP: v.SourceIP, SourceLocation: location, CreatedAt: v.CreatedAt,
			})
		}
		writeJSON(w, 200, result)
	}))
}
