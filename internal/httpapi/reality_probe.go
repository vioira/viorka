package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/gateway"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/realityprobe"
	v1 "github.com/vioira/viorka/protocol/v1"
)

type probeRepository interface {
	RealityProbeNodes(context.Context, string) (map[string]string, error)
	AuthorizeRealityProbe(context.Context, string, string) error
}
type RealityProbeOptions struct {
	Catalog []v1.RealityCandidate `json:"catalog"`
	Nodes   map[string]string     `json:"nodes"`
}
type RealityCheck struct {
	NodeID string                 `json:"node_id,omitempty"`
	Probe  v1.RealityProbeRequest `json:"probe"`
}

func (a *api) registerRealityProbe(routes routeRegistry) {
	routes.handle("GET /api/v1/reality-probe/options", "realityProbeOptions", "operator", 200, nil, RealityProbeOptions{}, a.user("operator", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		repo, ok := a.Nodes.(probeRepository)
		if !ok {
			presetProblem(w, proxy.ErrUnavailable)
			return
		}
		nodes, err := repo.RealityProbeNodes(r.Context(), s.User.ID)
		if err != nil {
			problem(w, err)
			return
		}
		for id := range nodes {
			if a.Gateway == nil || !a.Gateway.ProbeOnline(id) {
				delete(nodes, id)
			}
		}
		writeJSON(w, 200, RealityProbeOptions{v1.RealityCatalog, nodes})
	}))
	routes.handle("POST /api/v1/reality-probe", "checkRealityTarget", "operator", 200, RealityCheck{}, v1.RealityProbeResult{}, a.user("operator", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		var body RealityCheck
		if !decode(w, r, &body) {
			return
		}
		if !body.Probe.Valid() || body.NodeID != "" && !proxy.ValidID(body.NodeID) {
			fail(w, 400, "invalid_probe", "请填写有效的公网握手目标和端口")
			return
		}
		if !a.allow(w, r) {
			return
		}
		ctx, stop := context.WithTimeout(r.Context(), 9*time.Second)
		defer stop()
		select {
		case a.probeSlots <- struct{}{}:
			defer func() { <-a.probeSlots }()
		default:
			fail(w, 429, "probe_busy", "检测任务已满，请稍后重试")
			return
		}
		if body.NodeID == "" {
			writeJSON(w, 200, realityprobe.Measure(ctx, body.Probe))
			return
		}
		repo, ok := a.Nodes.(probeRepository)
		if !ok || a.Gateway == nil {
			presetProblem(w, proxy.ErrUnavailable)
			return
		}
		if err := repo.AuthorizeRealityProbe(ctx, s.User.ID, body.NodeID); err != nil {
			presetProblem(w, err)
			return
		}
		result, err := a.Gateway.ProbeReality(ctx, body.NodeID, body.Probe)
		if errors.Is(err, gateway.ErrProbeBusy) || result.Failure == "busy" {
			fail(w, 429, "probe_busy", "节点检测任务已满，请稍后重试")
			return
		}
		if err != nil {
			fail(w, 503, "probe_unavailable", "节点检测未完成，请检查 Agent 版本与连接后重试")
			return
		}
		writeJSON(w, 200, result)
	}))
}
