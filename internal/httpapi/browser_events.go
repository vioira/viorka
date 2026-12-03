package httpapi

import (
	"context"
	"encoding/json"
	"sort"

	"github.com/vioira/viorka/internal/inventory"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/realtime"
	"github.com/vioira/viorka/internal/settings"
)

// NotificationDelta contains only changed records and IDs no longer retained.
type NotificationDelta struct {
	Items      []settings.Notification `json:"items"`
	RemovedIDs []string                `json:"removed_ids"`
}

// A nil previous map starts a new connection with an authoritative snapshot.
// Retaining only the current window bounds per-connection memory to 100 records.
func notificationUpdate(previous map[string]settings.Notification, items []settings.Notification) (string, any, map[string]settings.Notification) {
	next := make(map[string]settings.Notification, len(items))
	delta := NotificationDelta{Items: []settings.Notification{}, RemovedIDs: []string{}}
	for _, item := range items {
		next[item.ID] = item
		if old, ok := previous[item.ID]; !ok || old != item {
			delta.Items = append(delta.Items, item)
		}
	}
	for id := range previous {
		if _, ok := next[id]; !ok {
			delta.RemovedIDs = append(delta.RemovedIDs, id)
		}
	}
	sort.Strings(delta.RemovedIDs)
	event := "notifications"
	var value any = delta
	if previous == nil {
		event = "snapshot"
		if items == nil {
			items = []settings.Notification{}
		}
		value = NotificationsResponse{Items: items}
	} else if len(delta.Items) == 0 && len(delta.RemovedIDs) == 0 {
		return "", nil, next
	}
	return event, value, next
}

type ResourceChange struct {
	Recovery          json.RawMessage `json:"recovery,omitempty"`
	EngineDetail      *proxy.Engine   `json:"engine_detail,omitempty"`
	TelemetrySettings json.RawMessage `json:"telemetry_settings,omitempty"`
	Task              *TaskResponse   `json:"task,omitempty"`
	realtime.Change
	Engine *EngineDetailSummary `json:"engine,omitempty"`
	Node   *inventory.Node      `json:"node,omitempty"`
}

func (a *api) nodeEngines(ctx context.Context, actor string, nodes []inventory.Node) error {
	ids := make([]string, len(nodes))
	for i := range nodes {
		ids[i] = nodes[i].ID
	}
	summaries, err := a.Nodes.EngineSummaries(ctx, actor, ids)
	if err != nil {
		return err
	}
	for i := range nodes {
		if engines, ok := summaries[nodes[i].ID]; ok {
			nodes[i].Engines = &engines
		}
	}
	return nil
}
