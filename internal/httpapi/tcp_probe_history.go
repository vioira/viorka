package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/inventory"
	"github.com/vioira/viorka/internal/monitoring"
	v1 "github.com/vioira/viorka/protocol/v1"
)

// Nil follows the first three configured addresses. An explicit selection,
// including an empty one, is intersected with each node's own ordering.
func listProbeTargets(configured, selected []string) []string {
	if selected == nil {
		return configured[:min(len(configured), 3)]
	}
	// A global selection names source addresses. Project each to the node's
	// possible methods before matching the effective targets.
	keys := make(map[string]bool, 2*len(selected))
	for _, address := range selected {
		for _, method := range []string{"tcp", "icmp"} {
			if key, err := v1.ProbeTargetKey(inventory.ProbeTarget(address, method)); err == nil {
				keys[key] = true
			}
		}
	}
	targets := make([]string, 0, len(selected))
	for _, target := range configured {
		if key, err := v1.ProbeTargetKey(target); err == nil && keys[key] {
			targets = append(targets, target)
		}
	}
	return targets
}

func (a *api) listProbeSelection(ctx context.Context) ([]string, error) {
	if a.Settings == nil {
		return nil, nil
	}
	return a.Settings.TCPProbeDisplayTargets(ctx)
}

func listMetricSummary(snapshot monitoring.Snapshot, config *v1.TelemetryTCPProbeSettings, selected []string) monitoring.MetricSummary {
	metrics := monitoring.Summarize(snapshot)
	metrics.TCPProbes = currentTCPProbeSummary(metrics.TCPProbes, config, selected)
	return metrics
}

func currentTCPProbeSummary(summary *monitoring.TCPProbeSummary, config *v1.TelemetryTCPProbeSettings, selected []string) *monitoring.TCPProbeSummary {
	if summary == nil || config == nil {
		return nil
	}
	configured := config.Targets
	index := monitoring.IndexProbeTargets(configured)
	byTarget := make(map[string]monitoring.TCPProbeTargetView, len(summary.Targets))
	for _, probe := range summary.Targets {
		i := index.Index(probe.Target)
		if i < 0 {
			continue
		}
		probe.Target = configured[i]
		probe.Name = probe.Target
		if i < len(config.Names) && config.Names[i] != "" {
			probe.Name = config.Names[i]
		}
		byTarget[probe.Target] = probe
	}
	out := *summary
	out.Targets = nil
	for _, target := range listProbeTargets(configured, selected) {
		if probe, ok := byTarget[target]; ok {
			out.Targets = append(out.Targets, probe)
		}
	}
	if len(out.Targets) == 0 {
		return nil
	}
	return &out
}

func configuredTCPProbeTargets(config *v1.TelemetryTCPProbeSettings) []string {
	if config == nil {
		return nil
	}
	return config.Targets
}

func (a *api) currentProbeSettings(ctx context.Context, node string) (*v1.TelemetryTCPProbeSettings, error) {
	if a.Nodes == nil {
		return nil, errors.New("telemetry settings unavailable")
	}
	settings, err := a.Nodes.ProbeSettingsForNodes(ctx, []string{node})
	if err != nil {
		return nil, err
	}
	config, ok := settings[node]
	if !ok {
		return nil, auth.ErrNotFound
	}
	return config, nil
}

func (a *api) currentTCPProbeTargets(ctx context.Context, node string) ([]string, error) {
	config, err := a.currentProbeSettings(ctx, node)
	return configuredTCPProbeTargets(config), err
}

func currentTCPProbes(batch *v1.TelemetryTCPProbeBatch, targets []string) *v1.TelemetryTCPProbeBatch {
	if batch == nil {
		return nil
	}
	filtered := &v1.TelemetryTCPProbeBatch{SampledAt: batch.SampledAt, Targets: monitoring.IndexProbeTargets(targets).Match(batch.Targets)}
	if len(filtered.Targets) == 0 {
		return nil
	}
	return filtered
}

func tcpHistoryWindow(window string) (time.Duration, int, bool) {
	switch window {
	case "1h":
		return time.Hour, 60, true
	case "6h":
		return 6 * time.Hour, 300, true
	case "24h":
		return 24 * time.Hour, 900, true
	case "2d":
		return 48 * time.Hour, 900, true
	case "7d":
		return 168 * time.Hour, 3600, true
	default:
		return 0, 0, false
	}
}

func (a *api) registerTCPProbeHistory(routes routeRegistry) {
	routes.handle("GET /api/v1/nodes/{id}/tcp-probes/history", "nodeTCPProbeHistory", "viewer", 200, nil, monitoring.TCPHistory{}, a.user("viewer", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		targets, err := a.currentTCPProbeTargets(ctx, r.PathValue("id"))
		if err != nil {
			if errors.Is(err, auth.ErrNotFound) {
				problem(w, err)
			} else {
				fail(w, 503, "history_unavailable", "TCP 探测目标读取失败，请稍后重试")
			}
			return
		}
		q := r.URL.Query()
		invalid := func() {
			fail(w, 400, "invalid_range", "TCP 历史范围须在最近 7 天内，粒度为 60、300、900 或 3600 秒，每条线路最多 240 格")
		}
		for key, values := range q {
			if len(values) != 1 {
				invalid()
				return
			}
			switch key {
			case "range", "start", "end", "period_seconds", "target":
			default:
				invalid()
				return
			}
		}
		window := q.Get("range")
		if window == "" {
			window = "1h"
		}
		duration, period, ok := tcpHistoryWindow(window)
		if !ok {
			invalid()
			return
		}
		now := time.Now().UTC()
		start, end := now.Add(-duration), now
		if q.Has("start") || q.Has("end") {
			var err error
			if q.Has("range") {
				invalid()
				return
			}
			start, err = time.Parse(time.RFC3339Nano, q.Get("start"))
			if err != nil {
				invalid()
				return
			}
			end, err = time.Parse(time.RFC3339Nano, q.Get("end"))
			if err != nil {
				invalid()
				return
			}
		}
		if q.Has("period_seconds") {
			var err error
			period, err = strconv.Atoi(q.Get("period_seconds"))
			if err != nil {
				invalid()
				return
			}
		}
		if err := monitoring.ValidateTCPHistoryRange(start, end, now, period); err != nil {
			invalid()
			return
		}
		target := q.Get("target")
		if target != "" && v1.ValidateTCPProbeTargets([]string{target}) != nil {
			fail(w, 400, "invalid_target", "探测目标格式无效")
			return
		}
		if a.TCPHistory == nil {
			fail(w, 503, "history_unavailable", "历史存储不可用，请稍后重试")
			return
		}
		if target != "" {
			if i := monitoring.IndexProbeTargets(targets).Index(target); i >= 0 {
				targets = []string{targets[i]}
			} else {
				targets = nil
			}
		}
		result, err := a.sharedTCPHistory(ctx, r.PathValue("id"), targets, start, end, now, period, !q.Has("start"))
		if errors.Is(err, monitoring.ErrTCPHistoryRange) {
			invalid()
			return
		}
		if err != nil {
			problem(w, err)
			return
		}
		writeJSON(w, 200, result)
	}))
}
