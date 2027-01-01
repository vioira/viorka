package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/monitoring"
	"github.com/vioira/viorka/internal/realtime"
)

// A single producer owns the public demand and projections for all visitors.
type statusAudience struct {
	mu      sync.Mutex
	current *statusBroadcast
}
type statusBroadcast struct {
	cancel   context.CancelFunc
	viewers  map[chan statusFrame]statusScope
	snapshot statusFrame
	changed  chan struct{}
}
type statusFrame struct {
	overviewNodes      map[string]map[string]json.RawMessage
	event              string
	value              any
	revision, category int64
	final              bool
	touched            map[string]bool
}

func (a *api) joinStatus(repo statusRepository, scope statusScope) (<-chan statusFrame, func()) {
	h := &a.status.live
	h.mu.Lock()
	defer h.mu.Unlock()
	b := h.current
	if b == nil {
		ctx, cancel := context.WithCancel(a.Shutdown)
		b = &statusBroadcast{cancel: cancel, viewers: make(map[chan statusFrame]statusScope), changed: make(chan struct{}, 1)}
		h.current = b
		go func() {
			if err := a.runStatusBroadcast(ctx, repo, b); err != nil && ctx.Err() == nil {
				slog.Warn("Public status stream interrupted", "error", err)
			}
			h.mu.Lock()
			defer h.mu.Unlock()
			if h.current == b {
				h.current = nil
			}
			for ch := range b.viewers {
				close(ch)
			}
			cancel()
		}()
	}
	ch := make(chan statusFrame, 8)
	b.viewers[ch] = scope
	b.notifyViewers()
	if b.snapshot.event != "" {
		ch <- scope.baseline(b.snapshot)
	}
	return ch, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		delete(b.viewers, ch)
		b.notifyViewers()
		if len(b.viewers) == 0 {
			b.cancel()
			if h.current == b {
				h.current = nil
			}
		}
	}
}

func (b *statusBroadcast) notifyViewers() {
	select {
	case b.changed <- struct{}{}:
	default:
	}
}

// Only published nodes may receive a public lease. Detail viewers share their
// union; an overview viewer requests the whole publication.
func (a *api) publicDemandNodes(b *statusBroadcast, published map[string]*statusStreamNode) []string {
	a.status.live.mu.Lock()
	defer a.status.live.mu.Unlock()
	wanted := make(map[string]bool)
	for _, viewer := range b.viewers {
		if viewer.node == "" {
			return slices.Collect(maps.Keys(published))
		}
		if _, ok := published[viewer.node]; ok {
			wanted[viewer.node] = true
		}
	}
	return slices.Collect(maps.Keys(wanted))
}

func (a *api) publishStatus(b *statusBroadcast, snapshot, update statusFrame) {
	h := &a.status.live
	h.mu.Lock()
	defer h.mu.Unlock()
	b.snapshot = snapshot
	for ch, scope := range b.viewers {
		frame, send := scope.project(update)
		if !send {
			continue
		}
		select {
		case ch <- frame:
		default:
			// This producer is the only sender. Discard queued patches when
			// the visitor falls behind and establish a fresh baseline.
		drain:
			for {
				select {
				case <-ch:
				default:
					break drain
				}
			}
			ch <- scope.baseline(snapshot)
		}
	}
}

type statusScope struct {
	node   string
	trends bool
}

func (s statusScope) baseline(frame statusFrame) statusFrame {
	if frame.event != "snapshot" {
		return frame
	}
	page := frame.value.(StatusPage)
	if s.node == "" {
		frame.value = page.overview()
		return frame
	}
	for _, n := range page.Nodes {
		if n.ID == s.node {
			page.Nodes = []StatusNode{n}
			frame.value = page
			return frame
		}
	}
	frame.event, frame.value, frame.final = "withdrawn", struct{}{}, true
	return frame
}

func (s statusScope) project(frame statusFrame) (statusFrame, bool) {
	d, ok := frame.value.(statusDelta)
	if !ok {
		return s.baseline(frame), true
	}
	if s.node == "" {
		if frame.overviewNodes != nil {
			d.Nodes = frame.overviewNodes
			frame.value = d
		}
		return frame, len(d.Nodes) > 0 || d.Rates != nil
	}
	patch := d.Nodes[s.node]
	if patch == nil && d.Rates == nil && !(s.trends && frame.touched[s.node]) {
		return frame, false
	}
	d.Nodes = nil
	if patch != nil {
		d.Nodes = map[string]map[string]json.RawMessage{s.node: maps.Clone(patch)}
	}
	frame.value = d
	return frame, true
}

func (a *api) statusEvents(w http.ResponseWriter, r *http.Request, repo statusRepository) {
	query := r.URL.Query()
	for key, values := range query {
		if (key != "node" && key != "view") || len(values) != 1 || values[0] == "" {
			problem(w, auth.ErrInvalid)
			return
		}
	}
	scope := statusScope{node: query.Get("node"), trends: query.Get("view") != "summary" && query.Get("node") != ""}
	if query.Has("view") && (scope.node == "" || query.Get("view") != "summary") {
		problem(w, auth.ErrInvalid)
		return
	}
	var trends statusTrendStream
	select {
	case a.status.streams <- struct{}{}:
		defer func() { <-a.status.streams }()
	default:
		fail(w, 429, "stream_limit", "连接过多，请稍后重试")
		return
	}
	frames, leave := a.joinStatus(repo, scope)
	defer leave()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-a.Shutdown.Done():
			return
		case <-heartbeat.C:
			if !streamFrame(w, ": heartbeat\n\n") {
				return
			}
		case frame, ok := <-frames:
			if !ok {
				// Flush an SSE response even when the initial build failed so EventSource retries.
				streamFrame(w, ": reconnect\n\n")
				return
			}
			if scope.trends && !frame.final && (frame.event == "snapshot" || frame.touched[scope.node]) {
				ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
				err := trends.attach(ctx, a, scope.node, &frame)
				cancel()
				if err != nil {
					slog.Warn("Public trend stream interrupted", "node", scope.node, "error", err)
					return
				}
				if d, ok := frame.value.(statusDelta); ok && len(d.Nodes) == 0 && d.Rates == nil {
					continue
				}
			}
			if frame.event != "withdrawn" || frame.revision != 0 {
				ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
				if scope.node != "" && frame.event == "snapshot" {
					extended, err := a.statusExtendedHistory(ctx, r)
					if err != nil {
						cancel()
						slog.Warn("Public status session check failed", "error", err)
						return
					}
					page := frame.value.(StatusPage)
					page.ExtendedHistory = extended
					frame.value = page
				}
				rev, cat, on, err := repo.StatusVersion(ctx)
				cancel()
				if err != nil {
					return
				}
				if !on {
					streamFrame(w, "event: withdrawn\ndata: {}\n\n")
					return
				}
				if rev != frame.revision || cat != frame.category {
					continue
				}
			}
			if !streamJSON(w, frame.event, frame.value) || frame.final {
				return
			}

		}
	}
}

func (a *api) runStatusBroadcast(ctx context.Context, repo statusRepository, b *statusBroadcast) error {
	var scope atomic.Pointer[map[string]*statusStreamNode]
	sub := a.Events.Subscribe(func(c realtime.Change) bool {
		if c.NodeID != "" {
			if nodes := scope.Load(); nodes != nil {
				if _, published := (*nodes)[c.NodeID]; !published {
					return false
				}
			}
		}
		switch c.Kind {
		case "public_status", "settings", "nodes", "node", "metrics", "tcp_history", "telemetry_settings_result", "telemetry_settings":
			return true
		}
		return c.DailyTraffic
	})
	defer sub.Close()
	var demand *monitoring.DemandSubscription
	defer func() {
		if demand != nil {
			demand.Close(time.Now())
		}
	}()
	updateDemand := func(f *statusFeed) error {
		if !f.page.Live || a.Gateway == nil {
			return nil
		}
		ids := a.publicDemandNodes(b, f.nodes)
		if demand == nil {
			var err error
			demand, err = a.Gateway.SubscribeTelemetry(ids)
			return err
		}
		return demand.Update(ids, time.Now())
	}
	var feed *statusFeed
	window := statusWindow{nodes: make(map[string]StatusNode)}
	var timer *time.Timer
	var ready <-chan time.Time
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	flush := func() error {
		read, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		ready = nil
		return a.flushStatusWindow(read, repo, feed, b, &window)
	}
	// Both select cases may be ready at an edge. Close the old window before
	// accepting a new projection even if the change notification wins the race.
	startWindow := func(now time.Time) error {
		if !window.end.IsZero() && !now.Before(window.end) {
			if err := flush(); err != nil {
				return err
			}
		}
		if window.end.IsZero() {
			window.end = statusWindowEnd(now)
			delay := time.Until(window.end)
			if timer == nil {
				timer = time.NewTimer(delay)
			} else {
				timer.Reset(delay)
			}
			ready = timer.C
		}
		return nil
	}
	// Refresh daily currency quotes and retry failed rate lookups on their normal cadence.
	rates := time.NewTicker(15 * time.Minute)
	defer rates.Stop()
	for ctx.Err() == nil {
		if feed == nil {
			scope.Store(nil)
			read, cancel := context.WithTimeout(ctx, 8*time.Second)
			f, err := a.loadStatusFeed(read, repo)
			cancel()
			if errors.Is(err, auth.ErrNotFound) {
				end := statusFrame{event: "withdrawn", value: struct{}{}, final: true}
				a.publishStatus(b, end, end)
				return nil
			}
			if errors.Is(err, auth.ErrConflict) {
				continue
			}
			if err != nil {
				return err
			}
			feed = f
			scope.Store(&f.nodes)
			if err := updateDemand(f); err != nil {
				return err
			}
			snapshot := feed.snapshot()
			a.publishStatus(b, snapshot, snapshot)
			if snapshot.final {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-b.changed:
			if err := updateDemand(feed); err != nil {
				return err
			}
		case <-sub.Wake:
			changes, reset := sub.Drain()
			dirty := map[string]statusDirty{}
			for _, c := range changes {
				switch c.Kind {
				case "public_status", "settings", "nodes":
					reset = true
				default:
					if _, ok := feed.nodes[c.NodeID]; !ok {
						continue
					}
					d := dirty[c.NodeID]
					d.metadata = d.metadata || c.Kind == "node" || c.Kind == "tcp_history" || c.Kind == "telemetry_settings" || c.Kind == "telemetry_settings_result"
					d.lifetime = d.lifetime || c.DailyTraffic
					dirty[c.NodeID] = d
				}
			}
			if reset {
				if timer != nil {
					timer.Stop()
				}
				ready = nil
				clear(window.nodes)
				window.end = time.Time{}
				window.refreshRates = false
				feed = nil
				continue
			}
			read, cancel := context.WithTimeout(ctx, 8*time.Second)
			err := a.refreshStatusSources(read, repo, feed, dirty, time.Now().UTC())
			if err != nil {
				cancel()
				return err
			}
			metrics, err := a.statusMetrics(read, slices.Collect(maps.Keys(dirty)))
			cancel()
			if err != nil {
				return err
			}
			if len(dirty) > 0 {
				if err := startWindow(time.Now()); err != nil {
					return err
				}
				for id := range dirty {
					window.nodes[id] = projectStatusNode(feed.nodes[id].source, metrics[id])
				}
			}
		case <-ready:
			if err := flush(); err != nil {
				return err
			}
		case <-rates.C:
			if err := startWindow(time.Now()); err != nil {
				return err
			}
			window.refreshRates = true
		}
	}
	return nil
}

func streamFrame(w http.ResponseWriter, frame string) bool {
	rc := http.NewResponseController(w)
	if rc.SetWriteDeadline(time.Now().Add(5*time.Second)) != nil {
		return false
	}
	if _, err := io.WriteString(w, frame); err != nil {
		return false
	}
	return rc.Flush() == nil
}
func streamJSON(w http.ResponseWriter, event string, value any) bool {
	b, err := json.Marshal(value)
	return err == nil && streamFrame(w, "event: "+event+"\ndata: "+string(b)+"\n\n")
}
