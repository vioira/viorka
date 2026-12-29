package httpapi

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/vioira/viorka/internal/audit"
	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/inventory"
	"github.com/vioira/viorka/internal/monitoring"
	"github.com/vioira/viorka/internal/proxy"
	v1 "github.com/vioira/viorka/protocol/v1"
)

type overviewRepository interface {
	Overview(context.Context, string) (inventory.Overview, error)
	OverviewTraffic(context.Context, int, *time.Location, time.Time) (inventory.OverviewTraffic, error)
}

func (a *api) registerOverview(routes routeRegistry) {
	routes.handle("GET /api/v1/overview", "overview", "viewer", 200, nil, inventory.Overview{}, a.user("viewer", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		if len(r.URL.Query()) != 0 {
			problem(w, auth.ErrInvalid)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		result, err := a.readOverview(ctx, s.User.ID)
		if err != nil {
			problem(w, err)
			return
		}
		writeJSON(w, 200, result)
	}))
	routes.handle("GET /api/v1/overview/traffic", "overviewTraffic", "viewer", 200, nil, inventory.OverviewTraffic{}, a.user("viewer", func(w http.ResponseWriter, r *http.Request, _ auth.Session) {
		q := r.URL.Query()
		for k, v := range q {
			if (k != "range" && k != "timezone") || len(v) != 1 {
				problem(w, auth.ErrInvalid)
				return
			}
		}
		days := overviewDays[q.Get("range")]
		if days == 0 {
			problem(w, auth.ErrInvalid)
			return
		}
		zone := q.Get("timezone")
		if zone == "" {
			zone = "UTC"
		}
		loc, err := time.LoadLocation(zone)
		if err != nil || zone == "Local" {
			problem(w, auth.ErrInvalid)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		result, err := a.readOverviewTraffic(ctx, days, loc, time.Now())
		if err != nil {
			problem(w, err)
			return
		}
		writeJSON(w, 200, result)
	}))
}

var overviewDays = map[string]int{"day": 1, "week": 7, "month": 30}

func (a *api) readOverview(ctx context.Context, actor string) (inventory.Overview, error) {
	result, err := a.readOverviewStats(ctx, actor)
	if err == nil && a.Gateway != nil {
		err = a.overviewLive(ctx, &result, time.Now())
	}
	return result, err
}

func (a *api) readOverviewStats(ctx context.Context, actor string) (inventory.Overview, error) {
	repo, ok := a.Nodes.(overviewRepository)
	if !ok {
		return inventory.Overview{}, proxy.ErrUnavailable
	}
	result, err := repo.Overview(ctx, actor)
	if err != nil {
		return result, err
	}
	for i := range result.RecentTasks {
		task := &result.RecentTasks[i]
		task.OperationName = taskOperationName(task.Operation, task.RelayProbe)
	}
	for i := range result.RecentAudit {
		result.RecentAudit[i].ActionLabel = audit.ActionLabel(result.RecentAudit[i].Action)
	}
	return result, nil
}

func (a *api) readOverviewTraffic(ctx context.Context, days int, loc *time.Location, now time.Time) (inventory.OverviewTraffic, error) {
	result, err := a.readOverviewTrafficStats(ctx, days, loc, now)
	if err == nil {
		err = a.enrichOverviewTraffic(ctx, &result, now)
	}
	return result, err
}

func (a *api) readOverviewTrafficStats(ctx context.Context, days int, loc *time.Location, now time.Time) (inventory.OverviewTraffic, error) {
	repo, ok := a.Nodes.(overviewRepository)
	if !ok {
		return inventory.OverviewTraffic{}, proxy.ErrUnavailable
	}
	return repo.OverviewTraffic(ctx, days, loc, now)
}

func (a *api) enrichOverviewTraffic(ctx context.Context, result *inventory.OverviewTraffic, now time.Time) error {
	if len(result.TopNodes) == 0 {
		return nil
	}
	ids := make([]string, len(result.TopNodes))
	for i, node := range result.TopNodes {
		ids[i] = node.NodeID
	}
	var configured map[string]v1.TelemetryTrafficSettings
	var err error
	if settingsRepo, ok := a.Nodes.(interface {
		TrafficSettingsForNodes(context.Context, []string) (map[string]v1.TelemetryTrafficSettings, error)
	}); ok {
		configured, err = settingsRepo.TrafficSettingsForNodes(ctx, ids)
		if err != nil {
			return err
		}
	}
	var values map[string]monitoring.OverviewMetric
	if a.Gateway != nil {
		values, err = a.Gateway.ReadOverviewMetrics(ctx, ids, now)
		if err != nil {
			return err
		}
	}
	for i := range result.TopNodes {
		node := &result.TopNodes[i]
		metric := values[node.NodeID]
		settings := metric.TrafficSettings
		if saved, ok := configured[node.NodeID]; ok {
			settings = &saved
		}
		if settings == nil {
			continue
		}
		if _, err := v1.TrafficBytes(settings.QuotaBytes); err != nil {
			continue
		}
		node.QuotaLimitBytes = &settings.QuotaBytes
		if metric.QuotaUsedBytes != nil && *settings == *metric.TrafficSettings {
			used := strconv.FormatUint(*metric.QuotaUsedBytes, 10)
			node.QuotaUsedBytes = &used
			node.QuotaQuality = metric.QuotaQuality
			node.QuotaEstimated = len(metric.QuotaQuality) != 0
			result.ScheduleChange(now, metric.FastExpiresAt)
			result.ScheduleChange(now, metric.PeriodEnd)
		}
	}
	return nil
}

const overviewLiveInterval = 5 * time.Second

// Only instance-wide telemetry and node quota warnings are shared. Actor-scoped
// engine, certificate, and member data always come from the authorized stats read.
type overviewLiveCache struct {
	mu        sync.Mutex
	building  chan struct{}
	data      inventory.Overview
	at, until time.Time
	version   uint64
}

func (a *api) cachedOverviewLive(ctx context.Context, now, after time.Time) (inventory.Overview, time.Time, time.Time, error) {
	c := &a.overviewCache
	for {
		c.mu.Lock()
		version := a.Events.NodeVersion()
		if c.version == version && now.Before(c.until) && c.at.After(after) {
			data, at, until := c.data, c.at, c.until
			c.mu.Unlock()
			return data, at, until, nil
		}
		if ready := c.building; ready != nil {
			c.mu.Unlock()
			select {
			case <-ready:
				continue
			case <-ctx.Done():
				return inventory.Overview{}, time.Time{}, time.Time{}, ctx.Err()
			}
		}
		c.building = make(chan struct{})
		c.mu.Unlock()
		data, err := a.readOverviewLive(ctx, now)
		until := now.Add(overviewLiveInterval)
		if expiry := data.NextChange; !expiry.IsZero() && expiry.Before(until) {
			until = expiry
		}
		c.mu.Lock()
		changed := version != a.Events.NodeVersion()
		if err == nil && !changed {
			c.data, c.at, c.until, c.version = data, now, until, version
		}
		close(c.building)
		c.building = nil
		c.mu.Unlock()
		if err == nil && changed {
			if err = ctx.Err(); err == nil {
				continue
			}
		}
		return data, now, until, err
	}
}

func combineOverviewLive(out *inventory.Overview, live inventory.Overview, now time.Time) {
	if out.Online > 0 || live.Throughput.ReportingNodes > 0 {
		throughput := *live.Throughput
		throughput.OnlineNodes = out.Online
		out.Throughput = &throughput
	}
	out.ScheduleChange(now, live.NextChange)
	if len(live.Attention) != 0 {
		out.Attention = slices.Clone(out.Attention)
		for _, item := range live.Attention {
			out.AddAttention(item)
		}
	}
}

func (a *api) overviewLive(ctx context.Context, out *inventory.Overview, now time.Time) error {
	data, err := a.readOverviewLive(ctx, now)
	if err == nil {
		combineOverviewLive(out, data, now)
	}
	return err
}

func (a *api) readOverviewLive(ctx context.Context, now time.Time) (inventory.Overview, error) {
	var out inventory.Overview
	var throughput inventory.OverviewThroughput
	out.Throughput = &throughput
	var totalRX, totalTX float64
	hasRX, hasTX := false, false
	after := ""
	for {
		nodes, err := a.Nodes.OverviewLiveNodes(ctx, 100, after)
		if err != nil {
			return out, err
		}
		if len(nodes) == 0 {
			break
		}
		ids := make([]string, len(nodes))
		for i, n := range nodes {
			ids[i] = n.ID
		}
		values, err := a.Gateway.ReadOverviewMetrics(ctx, ids, now)
		if err != nil {
			return out, err
		}
		for _, n := range nodes {
			metric := values[n.ID]
			if n.State == "online" && (metric.RXBytesPerSecond != nil || metric.TXBytesPerSecond != nil) {
				throughput.ReportingNodes++
				out.ScheduleChange(now, metric.FastExpiresAt)
				if metric.RXBytesPerSecond != nil {
					totalRX += *metric.RXBytesPerSecond
					hasRX = true
				}
				if metric.TXBytesPerSecond != nil {
					totalTX += *metric.TXBytesPerSecond
					hasTX = true
				}
			}
			if metric.QuotaUsedBytes == nil || len(metric.QuotaQuality) != 0 {
				continue
			}
			quota, err := v1.TrafficBytes(metric.TrafficSettings.QuotaBytes)
			if err != nil || quota == 0 || *metric.QuotaUsedBytes < quota-quota/10 {
				continue
			}
			out.ScheduleChange(now, metric.FastExpiresAt)
			out.ScheduleChange(now, metric.PeriodEnd)
			title, tone := "流量接近限额", "warning"
			if *metric.QuotaUsedBytes >= quota {
				title, tone = "流量已达限额", "danger"
			}
			out.AddAttention(inventory.OverviewAttention{
				NodeID:   n.ID,
				Title:    n.Name + " " + title,
				Detail:   "当前计费周期用量已达到额度的 90% 以上",
				Tone:     tone,
				Category: "node",
				Route:    "/nodes/" + n.ID,
			})
		}
		if len(nodes) < 100 {
			break
		}
		after = nodes[len(nodes)-1].ID
	}
	if hasRX {
		throughput.RXBytesPerSecond = &totalRX
	}
	if hasTX {
		throughput.TXBytesPerSecond = &totalTX
	}
	return out, nil
}
