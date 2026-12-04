package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/gateway"
)

type SingboxMeteringCheckResponse struct {
	SingboxUsersCapable bool `json:"singbox_users_capable"`
}

func (a *api) checkSingboxMetering(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	node := r.PathValue("id")
	if len(node) > 128 || r.URL.RawQuery != "" || r.ContentLength != 0 {
		problem(w, auth.ErrInvalid)
		return
	}
	if !a.allow(w, r) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	current, err := a.Nodes.Node(ctx, node)
	if err != nil {
		problem(w, err)
		return
	}
	if a.Gateway == nil || current.State == "disabled" {
		fail(w, http.StatusConflict, "singbox_check_offline", "Agent 管理连接不可用，请等节点重新连接后重试。")
		return
	}
	switch err = a.Gateway.CheckSingboxMetering(ctx, node); {
	case errors.Is(err, gateway.ErrSingboxCheckOffline):
		fail(w, http.StatusConflict, "singbox_check_offline", "Agent 管理连接不可用，请等节点重新连接后重试。")
	case errors.Is(err, gateway.ErrSingboxCheckBusy):
		fail(w, http.StatusConflict, "singbox_check_busy", "节点有未完成的任务或正在检测，请稍后重试。")
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		fail(w, http.StatusGatewayTimeout, "singbox_check_timeout", "暂未收到 Agent 的重新握手，请等节点重新连接后重试。")
	case err != nil:
		problem(w, err)
	default:
		current, err = a.Nodes.Node(ctx, node)
		if err != nil {
			problem(w, err)
			return
		}
		writeJSON(w, http.StatusOK, SingboxMeteringCheckResponse{SingboxUsersCapable: current.SingboxUsersCapable})
	}
}
