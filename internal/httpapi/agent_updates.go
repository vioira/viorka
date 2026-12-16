package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/vioira/viorka/internal/agentupdate"
	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/scheduler"
	v1 "github.com/vioira/viorka/protocol/v1"
)

type updateRepository interface {
	AgentRollout(context.Context) (agentupdate.RolloutStatus, error)
	StartAgentRollout(context.Context, string, agentupdate.RolloutRequest) error
	ControlAgentRollout(context.Context, string, agentupdate.RolloutControl) error
	AgentUpdateStatus(context.Context, string) (agentupdate.AgentUpdateStatus, error)
	SetAgentUpdatePolicy(context.Context, string, string, *bool, *string) error
	QueueAgentUpdate(context.Context, string, string, v1.AgentUpdate) (scheduler.Task, error)
}
type AgentPolicyRequest struct {
	Proxy *string `json:"proxy,omitempty" maxLength:"512"`
	Auto  *bool   `json:"auto_update,omitempty"`
}

func (a *api) registerAgentUpdates(routes routeRegistry) {
	repo, _ := a.Nodes.(updateRepository)
	path := "/api/v1/nodes/{id}/agent-update"
	wrap := func(role string, f func(http.ResponseWriter, *http.Request, auth.Session)) http.HandlerFunc {
		return a.user(role, func(w http.ResponseWriter, r *http.Request, s auth.Session) {
			if repo == nil {
				fail(w, 503, "unavailable", "Agent 更新服务暂不可用")
				return
			}
			if r.URL.RawQuery != "" {
				problem(w, auth.ErrInvalid)
				return
			}
			f(w, r, s)
		})
	}
	const rolloutPath = "/api/v1/agent-rollout"
	rollout := wrap("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		unavailable := func() {
			fail(w, 503, "telemetry_disabled", "分批升级需要确认遥测恢复，请先启用 Panel 的 Telemetry v3。")
		}
		status := http.StatusOK
		var err error
		switch r.Method {
		case "POST":
			var req agentupdate.RolloutRequest
			if !decodeLimit(w, r, &req, 64<<10) {
				return
			}
			if a.Telemetry == nil {
				unavailable()
				return
			}
			err = repo.StartAgentRollout(r.Context(), s.User.ID, req)
			status = http.StatusAccepted
		case "PATCH":
			var req agentupdate.RolloutControl
			if !decode(w, r, &req) {
				return
			}
			if a.Telemetry == nil && req.Action == "resume" {
				unavailable()
				return
			}
			err = repo.ControlAgentRollout(r.Context(), s.User.ID, req)
		}
		if errors.Is(err, auth.ErrConflict) {
			fail(w, 409, "rollout_conflict", "计划、节点或版本已变化，请刷新并核对升级结果。")
			return
		}
		if err != nil {
			problem(w, err)
			return
		}
		data, err := repo.AgentRollout(r.Context())
		if err != nil {
			problem(w, err)
			return
		}
		if a.Telemetry == nil {
			if r.Method == "GET" && data.Plan == nil {
				unavailable()
				return
			}
			data.Candidates = []agentupdate.RolloutTarget{}
		}
		writeJSON(w, status, data)
	})
	routes.handle("GET "+rolloutPath, "getAgentRollout", "admin", 200, nil, agentupdate.RolloutStatus{}, rollout)
	routes.handle("POST "+rolloutPath, "startAgentRollout", "admin", 202, agentupdate.RolloutRequest{}, agentupdate.RolloutStatus{}, rollout)
	routes.handle("PATCH "+rolloutPath, "controlAgentRollout", "admin", 200, agentupdate.RolloutControl{}, agentupdate.RolloutStatus{}, rollout)
	read := func(w http.ResponseWriter, r *http.Request, _ auth.Session) {
		status, err := repo.AgentUpdateStatus(r.Context(), r.PathValue("id"))
		if err != nil {
			problem(w, err)
			return
		}
		writeJSON(w, 200, status)
	}
	routes.handle("GET "+path, "getAgentUpdate", "viewer", 200, nil, agentupdate.AgentUpdateStatus{}, wrap("viewer", read))
	routes.handle("PUT "+path, "setAgentUpdatePolicy", "admin", 200, AgentPolicyRequest{}, agentupdate.AgentUpdateStatus{}, wrap("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		var p AgentPolicyRequest
		if !decode(w, r, &p) {
			return
		}
		if p.Proxy != nil && !v1.ValidUpdateProxy(*p.Proxy) {
			fail(w, 400, "invalid_update_proxy", "下载代理须为公网 HTTPS 前缀，可带端口和路径。请移除凭据、查询参数和片段后重试。")
			return
		}
		if p.Auto == nil && p.Proxy == nil {
			problem(w, auth.ErrInvalid)
			return
		}
		if err := repo.SetAgentUpdatePolicy(r.Context(), s.User.ID, r.PathValue("id"), p.Auto, p.Proxy); err != nil {
			problem(w, err)
			return
		}
		read(w, r, s)
	}))
	routes.handle("POST "+path, "startAgentUpdate", "admin", 202, v1.AgentUpdate{}, TaskResponse{}, wrap("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		var target v1.AgentUpdate
		if !decode(w, r, &target) {
			return
		}
		if !target.Valid() {
			problem(w, auth.ErrInvalid)
			return
		}
		task, err := repo.QueueAgentUpdate(r.Context(), s.User.ID, r.PathValue("id"), target)
		if err != nil {
			problem(w, err)
			return
		}
		writeJSON(w, 202, taskResponse(task))
	}))
}
