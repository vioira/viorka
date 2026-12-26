package httpapi

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/realtime"
	"github.com/vioira/viorka/internal/settings"
)

func (a *api) browserSocket(w http.ResponseWriter, r *http.Request, session auth.Session, commands map[string]browserCommand) {
	if !a.allowedOrigin(r) || r.URL.RawQuery != "" {
		fail(w, 403, "origin_rejected", "请求来源不受信任")
		return
	}
	select {
	case a.streams <- struct{}{}:
	default:
		fail(w, 429, "stream_limit", "连接过多，请关闭多余页面")
		return
	}
	defer func() { <-a.streams }()
	// Origin was checked against the exact configured allowlist above.
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true, Subprotocols: []string{"viorka.browser.v1"}})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(64 << 10)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	r = r.Clone(ctx)
	actor := session.User.ID
	var authEvent atomic.Uint64
	type accessVersion struct{ store, event uint64 }
	accessRevision := func() (accessVersion, bool) {
		gen, ok := a.Auth.WebSessionGeneration(actor)
		return accessVersion{gen, authEvent.Load()}, ok
	}
	var checkedRevision accessVersion
	var validUntil time.Time
	send := func(frame browserFrame) bool {
		b, err := json.Marshal(frame)
		if err != nil {
			return false
		}
		writeCtx, stop := context.WithTimeout(ctx, 5*time.Second)
		defer stop()
		if rev, _ := accessRevision(); rev != checkedRevision || !time.Now().Before(session.ExpiresAt) {
			return false
		}
		return conn.Write(writeCtx, websocket.MessageText, b) == nil
	}
	read := func(ctx context.Context) (browserMessage, error) {
		var m browserMessage
		kind, b, err := conn.Read(ctx)
		if err != nil {
			return m, err
		}
		if kind != websocket.MessageText {
			return m, auth.ErrInvalid
		}
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.DisallowUnknownFields()
		if err = dec.Decode(&m); err != nil {
			return m, err
		}
		if dec.Decode(new(any)) != io.EOF {
			return m, auth.ErrInvalid
		}
		return m, nil
	}
	helloCtx, stop := context.WithTimeout(ctx, 5*time.Second)
	hello, err := read(helloCtx)
	stop()
	if err != nil || hello.Type != "hello" || subtle.ConstantTimeCompare([]byte(hello.CSRF), []byte(session.CSRF)) != 1 {
		conn.Close(websocket.StatusPolicyViolation, "会话校验失败")
		return
	}
	conn.SetReadLimit(engineDraftBodyLimit + (64 << 10))
	cookie, _ := r.Cookie("viorka_session")
	access := func() bool {
		rev, cacheable := accessRevision()
		now := time.Now()
		if cacheable && rev == checkedRevision && now.Before(validUntil) && now.Before(session.ExpiresAt) {
			return true
		}
		checkCtx, stop := context.WithTimeout(ctx, 5*time.Second)
		defer stop()
		current, err := a.Auth.Session(checkCtx, cookie.Value)
		if err != nil || subtle.ConstantTimeCompare([]byte(current.CSRF), []byte(hello.CSRF)) != 1 {
			conn.Close(websocket.StatusPolicyViolation, "会话已失效")
			return false
		}
		if latest, _ := accessRevision(); rev != latest {
			return false
		}
		checkedRevision, validUntil = rev, now.Add(3*time.Second)
		session = current
		return true
	}
	automatic := hello.Enabled
	allowedUpdates := func() bool {
		if a.Settings == nil {
			return true
		}
		checkCtx, stop := context.WithTimeout(ctx, 5*time.Second)
		defer stop()
		enabled, err := a.Settings.RealtimeUpdates(checkCtx)
		return err == nil && enabled
	}
	admin := session.User.Role == "admin"
	metrics := browserMetrics{a: a}
	var overviewSignals browserOverviewSignals
	var historyInterest atomic.Pointer[browserHistoryInterest]
	var tcpWanted atomic.Pointer[browserTCPHistorySubscription]
	sub := a.Events.Subscribe(func(c realtime.Change) bool {
		if c.Kind == "agent_health" {
			scope := metrics.interest.Load()
			return scope != nil && scope.view == "health" && scope.node == c.NodeID
		}
		if c.Kind == "metrics" {
			if c.UserID != "" && c.UserID != actor {
				return false
			}
			overviewSignals.markMetrics(c.NodeID)
			scope := metrics.interest.Load()
			return scope != nil && scope.contains(c.NodeID)
		}
		if c.Kind == "history" {
			if c.UserID != "" && c.UserID != actor {
				return false
			}
			if c.DailyTraffic && overviewSignals.wanted.Load() {
				overviewSignals.daily.Store(true)
			}
			interest := historyInterest.Load()
			return interest != nil && interest.includes(c)
		}
		if c.Kind == "access" && (c.UserID == "" || c.UserID == actor) {
			authEvent.Add(1)
			overviewSignals.access.Store(true)
		}
		if c.Kind == "tcp_history" {
			wanted := tcpWanted.Load()
			return wanted != nil && wanted.Node == c.NodeID
		}
		if c.Kind == "alert.delivery" || c.Kind == "agent.rollout" || c.Kind == "backup.updated" {
			return admin
		}
		if c.Kind == "subscription.access" {
			return admin && overviewSignals.wanted.Load()
		}
		if c.Kind == "agent.releases" {
			return overviewSignals.wanted.Load()
		}
		return c.UserID == "" || c.UserID == actor
	})
	defer sub.Close()
	demand, err := a.Gateway.SubscribeTelemetry(nil)
	if err != nil {
		return
	}
	defer func() { demand.Close(time.Now()) }()
	metrics.demand = demand
	tcpHistory := browserTCPHistory{a: a}
	var overview browserOverview
	overviewRole := session.User.Role
	sendOverview := func(initialOnly bool) bool {
		// Invalidate as soon as a matching access change is published, even
		// when the refresh tick wins the race with draining that event.
		if overviewSignals.access.Swap(false) || overviewRole != session.User.Role || overview.accessVersion != checkedRevision.store {
			overview.reset()
			overview.accessVersion = checkedRevision.store
			overviewRole = session.User.Role
		}
		now := time.Now()
		if overview.trafficStats.due(now) {
			// In-flight ranking changes can include nodes outside the old ranking.
			overviewSignals.ranking.Store(nil)
		}
		ok := overview.send(ctx, a, actor, func(frame browserFrame) bool {
			// Reconnect and read a new baseline if a revoke races this read.
			return !overviewSignals.access.Load() && send(frame)
		}, now, initialOnly)
		overviewSignals.ranking.Store(overview.trafficBase)
		return ok
	}
	views := browserViews{}
	sendViews := func(initialOnly bool) bool {
		return views.send(a, r, hello.CSRF, commands, send, time.Now(), initialOnly)
	}
	defer metrics.clear()
	var previousNotifications map[string]settings.Notification
	notify := func(reset bool) bool {
		items := []settings.Notification{}
		if a.Settings != nil {
			queryCtx, stop := context.WithTimeout(ctx, 5*time.Second)
			var err error
			items, err = a.Settings.Notifications(queryCtx, session.User.ID)
			stop()
			if err != nil {
				return false
			}
		}
		if reset {
			previousNotifications = nil
		}
		event, data, next := notificationUpdate(previousNotifications, items)
		if event != "" && !send(browserFrame{Type: "event", Event: event, Data: data}) {
			return false
		}
		previousNotifications = next
		return true
	}
	if !access() || !notify(true) || !send(browserFrame{Type: "event", Event: "ready", Data: struct{}{}}) {
		return
	}
	incoming := make(chan browserMessage, 16)
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		window := time.Now()
		count := 0
		for {
			message, err := read(ctx)
			if err != nil {
				cancel()
				return
			}
			if time.Since(window) >= 10*time.Second {
				window = time.Now()
				count = 0
			}
			count++
			if count > 120 {
				timer := time.NewTimer(time.Until(window.Add(10 * time.Second)))
				select {
				case <-timer.C:
					window = time.Now()
					count = 1
				case <-ctx.Done():
					timer.Stop()
					return
				}
			}
			select {
			case incoming <- message:
			case <-ctx.Done():
				return
			}
		}
	}()
	defer func() { cancel(); conn.CloseNow(); <-readerDone }()
	// One bounded command worker leaves the stream reader and event writer free
	// while a database request is in progress. Mutations are never replayed.
	jobs := make(chan browserMessage, 16)
	type commandResult struct {
		frame  browserFrame
		access accessVersion
	}
	results := make(chan commandResult, 16)
	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		for {
			select {
			case <-ctx.Done():
				return
			case m := <-jobs:
				rev, _ := accessRevision()
				result := executeBrowserCommand(r, hello.CSRF, commands[m.Method], m)
				select {
				case results <- commandResult{result, rev}:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	defer func() { cancel(); <-workerDone }()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	node := ""
	selectedEngine := ""
	var changesWanted []browserChangeSubscription
	updates := automatic && allowedUpdates()
	reset := func() bool {
		overview.reset()
		views.reset()
		metrics.reset = true
		metrics.membership = true
		tcpHistory.reset = true
		tcpHistory.failed = false
		return notify(true) && send(browserFrame{Type: "event", Event: "ready", Data: struct{}{}})
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-a.Shutdown.Done():
			return
		case <-heartbeat.C:
			if !access() {
				conn.Close(websocket.StatusPolicyViolation, "会话已失效")
				return
			}
			pingCtx, stop := context.WithTimeout(ctx, 5*time.Second)
			err := conn.Ping(pingCtx)
			stop()
			if err != nil {
				return
			}
		case result := <-results:
			if !access() || (result.frame.Data != nil && result.access != checkedRevision) || !send(result.frame) {
				return
			}
		case m := <-incoming:
			if !access() {
				return
			}
			switch m.Type {
			case "request":
				if !browserID.MatchString(m.ID) || !browserOperations[m.Method] {
					if !send(browserFrame{Type: "response", ID: m.ID, Status: 400, Data: ErrorResponse{Code: "invalid_request", Message: "不支持的操作"}}) {
						return
					}
					continue
				}
				select {
				case jobs <- m:
				default:
					if !send(browserFrame{Type: "response", ID: m.ID, Status: 429, Data: ErrorResponse{Code: "request_limit", Message: "操作过多，请稍后重试"}}) {
						return
					}
				}
			case "subscribe":
				if m.Node != "" && !browserID.MatchString(m.Node) {
					return
				}
				if !validBrowserChanges(m.Changes) {
					conn.Close(websocket.StatusPolicyViolation, "无效的业务事件订阅")
					return
				}
				if !views.set(m.Views) {
					conn.Close(websocket.StatusPolicyViolation, "无效的页面订阅")
					return
				}
				historyInterest.Store(&browserHistoryInterest{views: m.Views, changes: m.Changes})
				if !overview.set(m.Overview) {
					conn.Close(websocket.StatusPolicyViolation, "无效的总览订阅")
					return
				}
				overviewSignals.wanted.Store(m.Overview != nil)
				if !tcpHistory.set(m.TCPHistory) {
					conn.Close(websocket.StatusPolicyViolation, "无效的 TCP 历史订阅")
					return
				}
				tcpWanted.Store(m.TCPHistory)
				backupChange := realtime.Change{Kind: "backup.updated"}
				wasWatchingBackups := updates && matchesBrowserChange(changesWanted, backupChange)
				changesWanted = m.Changes
				node = m.Node
				selectedEngine = m.Engine
				automatic = m.Enabled
				wasUpdates := updates
				updates = automatic && allowedUpdates()
				if !send(browserFrame{Type: "event", Event: "updates", Data: updates}) {
					return
				}
				// Close the gap between an initial REST read and installing the
				// subscription, including after reconnect or re-enabling updates.
				if updates && !wasWatchingBackups && session.User.Role == "admin" && matchesBrowserChange(changesWanted, backupChange) {
					if !send(browserFrame{Type: "event", Event: "change", Data: backupChange}) {
						return
					}
				}
				if updates && !wasUpdates {
					overview.refresh()
					for _, v := range views {
						v.dirty = true
					}
					tcpHistory.reset = true
					tcpHistory.failed = false
					if !notify(true) {
						return
					}
				}
				if !sendViews(!updates) || !sendOverview(!updates) {
					return
				}
				if tcpHistory.subscription.Node != "" && tcpHistory.reset && !tcpHistory.send(ctx, send, time.Now()) {
					return
				}
				if !metrics.set(ctx, m.Scope, m.Generation, updates) {
					if !send(browserFrame{Type: "event", Event: "metrics_error", Generation: m.Generation, Data: ErrorResponse{Code: "invalid_scope", Message: "指标订阅不可用，请重新读取"}}) {
						return
					}
				} else if updates && metrics.scope != "" && metrics.reset && !metrics.send(ctx, send) {
					return
				}
			default:
				return
			}
		case <-sub.Wake:
			if !access() {
				return
			}
			changes, overflow := sub.Drain()
			nextUpdates := automatic && allowedUpdates()
			if nextUpdates != updates {
				updates = nextUpdates
				if !metrics.set(ctx, metrics.scope, metrics.generation, updates) {
					return
				}
				if !send(browserFrame{Type: "event", Event: "updates", Data: updates}) {
					return
				}
				if updates && !reset() {
					return
				}
			}
			if !updates {
				continue
			}
			if overflow {
				if !reset() {
					return
				}
				continue
			}
			for _, change := range changes {
				overview.change(change)
				views.change(change)
				if change.Kind == "tcp_history" {
					tcpHistory.change(change)
					continue
				}
				metrics.change(change)
				if (change.Kind == "nodes" || change.Kind == "node" || change.Kind == "telemetry_settings") && change.NodeID == tcpHistory.subscription.Node {
					tcpHistory.dirty = true
				}
				if change.Kind == "access" {
					if !reset() {
						return
					}
					continue
				}
				if change.Kind == "notifications" {
					if !notify(false) {
						return
					}
					continue
				}
				if change.Kind == "metrics" || change.Kind == "agent_health" {
					continue
				}
				if change.Kind == "engines" && !sendRecoveryChange(r, hello.CSRF, commands["getSubscriptionRecovery"], changesWanted, change, session.User.Role, send) {
					return
				}
				if change.Kind == "backup.updated" && session.User.Role != "admin" {
					continue
				}
				if !matchesBrowserChange(changesWanted, change) {
					continue
				}
				update := ResourceChange{Change: change}
				queryCtx, stop := context.WithTimeout(ctx, 5*time.Second)
				switch change.Kind {
				case "node":
					value, err := a.Nodes.Node(queryCtx, change.NodeID)
					if err == nil {
						summaries, err := a.Nodes.EngineSummaries(queryCtx, session.User.ID, []string{change.NodeID})
						if err != nil {
							stop()
							return
						}
						if summary, ok := summaries[value.ID]; ok {
							value.Engines = &summary
						}
						update.Node = &value
					} else if errors.Is(err, auth.ErrNotFound) {
						update.Kind = "nodes"
					} else {
						stop()
						return
					}
				case "tasks":
					if change.TaskID != "" {
						task, err := a.Tasks.Get(queryCtx, change.TaskID)
						if err != nil {
							stop()
							return
						}
						value := taskResponse(task)
						update.Task = &value
					}
				case "telemetry_settings", "telemetry_settings_result":
					if change.NodeID == node {
						result := executeBrowserCommand(r, hello.CSRF, commands["getTelemetrySettings"], browserMessage{Params: browserParams{ID: node}})
						if result.Status == 200 {
							update.TelemetrySettings = result.Data.(json.RawMessage)
						}
					}
				case "engines":
					if change.EngineID != "" {
						repo, ok := a.Nodes.(engineRepository)
						if !ok {
							stop()
							return
						}
						engine, err := repo.Engine(queryCtx, session.User.ID, change.EngineID)
						if errors.Is(err, proxy.ErrForbidden) {
							stop()
							continue
						}
						if err != nil {
							stop()
							return
						}
						summary := summarizeEngine(engine)
						update.Engine = &summary
						if engine.ID == selectedEngine {
							update.EngineDetail = &engine
						}
					}
				}
				stop()
				if !send(browserFrame{Type: "event", Event: "change", Data: update}) {
					return
				}
			}
		case <-tick.C:
			if overviewSignals.live.Swap(false) {
				overview.live.dirty = true
			}
			if overviewSignals.traffic.Swap(false) {
				overview.traffic.dirty = true
			}
			if overviewSignals.daily.Swap(false) {
				overview.trafficStats.dirty = true
			}
			if updates && views.due(time.Now()) && (!access() || !sendViews(false)) {
				return
			}
			if updates && overview.due(time.Now()) {
				if !access() || !sendOverview(false) {
					return
				}
			}
			if updates && tcpHistory.due(time.Now()) {
				if !access() || !tcpHistory.send(ctx, send, time.Now()) {
					return
				}
			}
			if updates && metrics.due(time.Now()) {
				if !access() || !metrics.send(ctx, send) {
					return
				}
			}
		}
	}
}

type browserHistoryInterest struct {
	views   map[string]browserView
	changes []browserChangeSubscription
}

func (i *browserHistoryInterest) includes(c realtime.Change) bool {
	if !c.DailyTraffic {
		for _, key := range []string{"minute_history", "metric_trends"} {
			if view, ok := i.views[key]; ok && (c.NodeID == "" || c.NodeID == view.Node) {
				return true
			}
		}
	}
	return matchesBrowserChange(i.changes, c)
}

// Browser subscriptions select resources; existing session and resource checks
// still authorize the data assembled for a matching event.
func validBrowserChanges(items []browserChangeSubscription) bool {
	if len(items) > 32 {
		return false
	}
	for _, item := range items {
		switch item.Kind {
		case "alert.delivery", "agent.rollout", "backup.updated", "agent_update_result", "certificate.alerts.updated", "certificate.updated", "certificate.scan.completed", "certificate.scanner.updated":
			if !item.All {
				return false
			}
		case "node", "nodes", "history", "tasks", "recovery", "engines", "telemetry_settings", "telemetry_settings_result":
		default:
			return false
		}
		scopes := 0
		if item.TaskID != "" {
			if item.Kind != "tasks" || !browserID.MatchString(item.TaskID) {
				return false
			}
			scopes++
		}
		if item.All {
			scopes++
		}
		if item.NodeID != "" {
			if !browserID.MatchString(item.NodeID) {
				return false
			}
			scopes++
		}
		if item.Through != "" {
			if item.Kind != "node" || !browserID.MatchString(item.Through) {
				return false
			}
			scopes++
		}
		if scopes != 1 {
			return false
		}
	}
	return true
}
func matchesBrowserChange(items []browserChangeSubscription, change realtime.Change) bool {
	for _, item := range items {
		if item.Kind == "agent_update_result" && change.UpdateResult && change.Kind == "tasks" {
			return true
		}
		if item.Kind != change.Kind {
			continue
		}
		if item.TaskID != "" {
			if change.TaskID == "" || item.TaskID == change.TaskID {
				return true
			}
			continue
		}
		if item.All || change.NodeID == "" || item.NodeID == change.NodeID || (item.Through != "" && change.NodeID <= item.Through) {
			return true
		}
	}
	return false
}
