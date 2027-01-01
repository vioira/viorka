package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/inventory"
	"github.com/vioira/viorka/internal/monitoring"
	"github.com/vioira/viorka/internal/platform/exchange"
	"github.com/vioira/viorka/internal/proxy"
	v1 "github.com/vioira/viorka/protocol/v1"
)

type statusRepository interface {
	exchange.Repository
	StatusVersion(context.Context) (int64, int64, bool, error)
	StatusPublication(context.Context) (inventory.StatusPublication, error)
	SaveStatusPublication(context.Context, string, inventory.StatusPublication) error
	CategoryCatalog(context.Context) (inventory.CategoryCatalog, error)
	SaveCategories(context.Context, string, inventory.CategoryCatalog) error
	AssignCategories(context.Context, string, inventory.CategoryAssignment) error
	StatusNodeData(context.Context, []inventory.PublishedNode, time.Time) (map[string]inventory.StatusNodeData, error)
	StatusLifetimes(context.Context, []string, time.Time) (map[string]*inventory.TrafficLifetime, error)
	PublicHistorySettings(context.Context, string, int64) (v1.TelemetrySettings, int, error)
}
type StatusPage struct {
	ExtendedHistory  bool                    `json:"extended_history,omitempty" doc:"True on a node detail snapshot when the caller can request 2d and 7d history."`
	DailyTrafficDays int                     `json:"daily_traffic_days" enum:"0,7,30,90,180,366"`
	Title            string                  `json:"title,omitempty"`
	ShowBilling      bool                    `json:"show_billing"`
	At               time.Time               `json:"at"`
	Nodes            []StatusNode            `json:"nodes"`
	Rates            inventory.ExchangeRates `json:"rates"`
	Live             bool                    `json:"live"`
}

// overview projects the shared snapshot without mutating the node-detail feed.
func (page StatusPage) overview() StatusPage {
	page.Nodes = slices.Clone(page.Nodes)
	for i := range page.Nodes {
		page.Nodes[i].Lines = page.Nodes[i].overviewLines
	}
	return page
}

type StatusDirectoryNode struct {
	ID          string `json:"id"`
	Alias       string `json:"alias"`
	Online      bool   `json:"online"`
	Kind        string `json:"kind"`
	Group       string `json:"group"`
	Country     string `json:"country"`
	Subdivision string `json:"subdivision,omitempty"`
	City        string `json:"city,omitempty"`
}
type historyCacheKey struct {
	node        string
	duration    time.Duration
	publication int64
	variant     string
}
type historyCacheEntry struct {
	at   time.Time
	body json.RawMessage
}
type publicHistoryCache struct {
	mu      sync.Mutex
	entries map[historyCacheKey]historyCacheEntry
}

func (c *publicHistoryCache) get(key historyCacheKey, now time.Time) json.RawMessage {
	c.mu.Lock()
	defer c.mu.Unlock()
	if v, ok := c.entries[key]; ok && now.Sub(v.at) < 15*time.Second {
		return v.body
	}
	return nil
}
func (c *publicHistoryCache) put(key historyCacheKey, now time.Time, body json.RawMessage) {
	// The anonymous cache retains at most 8 MiB of serialized history.
	if len(body) > 512<<10 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[historyCacheKey]historyCacheEntry)
	}
	if len(c.entries) >= 16 {
		var oldest historyCacheKey
		var at time.Time
		for k, v := range c.entries {
			if at.IsZero() || v.at.Before(at) {
				oldest, at = k, v.at
			}
		}
		delete(c.entries, oldest)
	}
	c.entries[key] = historyCacheEntry{now, body}
}

type statusCache struct {
	history                     publicHistoryCache
	live                        statusAudience
	build                       chan struct{}
	readers                     chan struct{}
	version, category, settings int64
	page                        *StatusPage
	fx                          exchange.Cache
	streams                     chan struct{}
	historySlots                chan struct{}
}

func (a *api) registerPublicStatus(routes routeRegistry) {
	repo, _ := a.Nodes.(statusRepository)
	guard := func(handler http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if repo == nil {
				problem(w, proxy.ErrUnavailable)
				return
			}
			handler(w, r)
		}
	}
	session := func(role string, handler func(http.ResponseWriter, *http.Request, auth.Session)) http.HandlerFunc {
		return a.user(role, func(w http.ResponseWriter, r *http.Request, s auth.Session) {
			if repo == nil {
				problem(w, proxy.ErrUnavailable)
				return
			}
			handler(w, r, s)
		})
	}
	routes.handle("GET /api/v1/node-categories", "nodeCategories", "viewer", 200, nil, inventory.CategoryCatalog{}, session("viewer", func(w http.ResponseWriter, r *http.Request, _ auth.Session) {
		v, e := repo.CategoryCatalog(r.Context())
		statusResult(w, v, e)
	}))
	routes.handle("PUT /api/v1/node-categories", "saveNodeCategories", "admin", 204, inventory.CategoryCatalog{}, nil, session("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		var c inventory.CategoryCatalog
		if decodeLimit(w, r, &c, 131072) {
			statusSaved(w, repo.SaveCategories(r.Context(), s.User.ID, c))
		}
	}))
	routes.handle("PATCH /api/v1/node-categories/members", "assignNodeCategories", "admin", 204, inventory.CategoryAssignment{}, nil, session("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		var v inventory.CategoryAssignment
		if decodeLimit(w, r, &v, 32768) {
			statusSaved(w, repo.AssignCategories(r.Context(), s.User.ID, v))
		}
	}))
	routes.handle("GET /api/v1/settings/status-page", "getStatusPublication", "admin", 200, nil, inventory.StatusPublication{}, session("admin", func(w http.ResponseWriter, r *http.Request, _ auth.Session) {
		v, e := repo.StatusPublication(r.Context())
		statusResult(w, v, e)
	}))
	routes.handle("PUT /api/v1/settings/status-page", "publishStatusPage", "admin", 204, inventory.StatusPublication{}, nil, session("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		var p inventory.StatusPublication
		if decodeLimit(w, r, &p, 131072) {
			statusSaved(w, repo.SaveStatusPublication(r.Context(), s.User.ID, p))
		}
	}))
	routes.handle("POST /api/v1/settings/status-page/preview", "previewStatusPage", "admin", 200, inventory.StatusPublication{}, StatusPage{}, session("admin", func(w http.ResponseWriter, r *http.Request, _ auth.Session) {
		var p inventory.StatusPublication
		if !decodeLimit(w, r, &p, 131072) {
			return
		}
		if err := p.Validate(); err != nil {
			problem(w, err)
			return
		}
		v, e := a.buildStatusPage(r.Context(), repo, p)
		if e != nil {
			problem(w, e)
			return
		}
		writeJSON(w, 200, v.overview())
	}))
	snapshot := func(render func(http.ResponseWriter, *http.Request, *StatusPage)) http.HandlerFunc {
		return guard(func(w http.ResponseWriter, r *http.Request) {
			select {
			case a.status.readers <- struct{}{}:
				defer func() { <-a.status.readers }()
			default:
				fail(w, 429, "snapshot_limit", "状态查询繁忙，请稍后重试")
				return
			}
			v, e := a.readStatusPage(r.Context(), repo)
			if e != nil {
				problem(w, e)
				return
			}
			render(w, r, v)
		})
	}
	routes.handle("GET /api/v1/status", "publicStatus", "", 200, nil, StatusPage{}, snapshot(func(w http.ResponseWriter, r *http.Request, page *StatusPage) {
		if id := r.URL.Query().Get("node"); id != "" {
			for _, n := range page.Nodes {
				if n.ID == id {
					detail := *page
					detail.Nodes = []StatusNode{n}
					extended, err := a.statusExtendedHistory(r.Context(), r)
					if err != nil {
						problem(w, err)
						return
					}
					detail.ExtendedHistory = extended
					writeJSON(w, 200, detail)
					return
				}
			}
			problem(w, auth.ErrNotFound)
			return
		}
		writeJSON(w, 200, page.overview())
	}))
	routes.handle("GET /api/v1/status/nodes", "publicStatusDirectory", "", 200, nil, []StatusDirectoryNode{}, snapshot(func(w http.ResponseWriter, _ *http.Request, page *StatusPage) {
		nodes := make([]StatusDirectoryNode, 0, len(page.Nodes))
		for _, n := range page.Nodes {
			nodes = append(nodes, StatusDirectoryNode{ID: n.ID, Alias: n.Alias, Online: n.Online, Kind: n.Kind, Group: n.Group, Country: n.Country, Subdivision: n.Subdivision, City: n.City})
		}
		writeJSON(w, 200, nodes)
	}))
	routes.handle("GET /api/v1/status/events", "publicStatusEvents", "", 200, nil, nil, guard(func(w http.ResponseWriter, r *http.Request) { a.statusEvents(w, r, repo) }))
	routes.handle("GET /api/v1/status/nodes/{id}/history", "publicStatusHistory", "", 200, nil, StatusHistory{}, guard(a.statusHistory(repo, a.statusMetricsHistory)))
	routes.handle("GET /api/v1/status/nodes/{id}/traffic/daily", "publicStatusDailyTraffic", "", 200, nil, StatusDailyTrafficResponse{}, guard(a.statusHistory(repo, a.statusDailyTraffic)))
}
func statusSaved(w http.ResponseWriter, err error) {
	if err != nil {
		problem(w, err)
		return
	}
	w.WriteHeader(204)
}
func statusResult(w http.ResponseWriter, v any, err error) {
	if err != nil {
		problem(w, err)
		return
	}
	writeJSON(w, 200, v)
}
func (a *api) buildStatusPage(ctx context.Context, repo statusRepository, p inventory.StatusPublication) (*StatusPage, error) {
	feed, err := a.buildStatusFeed(ctx, repo, p)
	if err != nil {
		return nil, err
	}
	return &feed.page, nil
}
func (a *api) readStatusPage(ctx context.Context, repo statusRepository) (*StatusPage, error) {
	select {
	case a.status.build <- struct{}{}:
		defer func() { <-a.status.build }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	rev, cat, on, err := repo.StatusVersion(ctx)
	if err != nil {
		return nil, err
	}
	if !on {
		return nil, auth.ErrNotFound
	}
	var settingsRev int64
	if a.Settings != nil {
		cfg, err := a.Settings.Get(ctx)
		if err != nil {
			return nil, err
		}
		settingsRev = int64(cfg.Revision)
	}
	if cached := a.status.page; cached != nil && a.status.version == rev && a.status.category == cat && a.status.settings == settingsRev && time.Since(cached.At) < 5*time.Second {
		return cached, nil
	}
	p, err := repo.StatusPublication(ctx)
	if err != nil {
		return nil, err
	}
	if !p.Enabled {
		return nil, auth.ErrNotFound
	}
	page, err := a.buildStatusPage(ctx, repo, p)
	if err != nil {
		return nil, err
	}
	latest, classes, enabled, err := repo.StatusVersion(ctx)
	if err != nil {
		return nil, err
	}
	if !enabled {
		return nil, auth.ErrNotFound
	}
	if latest != p.Revision || classes != cat {
		return nil, auth.ErrConflict
	}
	a.status.page, a.status.version, a.status.category, a.status.settings = page, latest, classes, settingsRev
	return page, nil
}

type StatusHistory struct {
	Charts monitoring.MetricTrends `json:"charts"`
	Lines  []StatusLine            `json:"lines"`
	Start  time.Time               `json:"start"`
	End    time.Time               `json:"end"`
	Period int                     `json:"probe_period"`
}

// Only the per-visitor detail snapshot carries the hint. Long history reads
// check the current session independently, even when the result is cached.
func (a *api) statusExtendedHistory(ctx context.Context, r *http.Request) (bool, error) {
	cookie, err := r.Cookie("viorka_session")
	if err != nil || a.Auth == nil {
		return false, nil
	}
	_, err = a.Auth.Session(ctx, cookie.Value)
	if errors.Is(err, auth.ErrUnauthorized) {
		return false, nil
	}
	return err == nil, err
}

const publicHistoryLimit = 24 * time.Hour

type statusHistoryReader func(*http.Request, int64, v1.TelemetrySettings, int) ([]byte, error)

func (a *api) statusHistory(repo statusRepository, read statusHistoryReader) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		select {
		case a.status.historySlots <- struct{}{}:
			defer func() { <-a.status.historySlots }()
		default:
			fail(w, 429, "history_limit", "历史查询繁忙，请稍后重试")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		publication, _, on, err := repo.StatusVersion(ctx)
		if err != nil {
			problem(w, err)
			return
		}
		if !on {
			problem(w, auth.ErrNotFound)
			return
		}
		settings, days, err := repo.PublicHistorySettings(ctx, r.PathValue("id"), publication)
		if err != nil {
			problem(w, err)
			return
		}
		body, err := read(r.WithContext(ctx), publication, settings, days)
		if err != nil {
			problem(w, err)
			return
		}
		rev, _, enabled, err := repo.StatusVersion(ctx)
		if err != nil {
			problem(w, err)
			return
		}
		if !enabled || rev != publication {
			problem(w, auth.ErrNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write(body)
	}
}

func (a *api) statusMetricsHistory(r *http.Request, publication int64, settings v1.TelemetrySettings, _ int) ([]byte, error) {
	ctx, id := r.Context(), r.PathValue("id")
	probes := settings.TcpProbe
	duration, period, probe := time.Hour, 30, 60
	for key, values := range r.URL.Query() {
		if key != "range" || len(values) != 1 {
			return nil, auth.ErrInvalid
		}
	}
	switch r.URL.Query().Get("range") {
	case "", "1h":
	case "6h":
		duration, period, probe = 6*time.Hour, 180, 300
	case "24h":
		duration, period, probe = 24*time.Hour, 720, 900
	case "2d":
		duration, period, probe = 48*time.Hour, 1440, 900
	case "7d":
		duration, period, probe = 168*time.Hour, 5040, 3600
	default:
		return nil, auth.ErrInvalid
	}
	if duration > publicHistoryLimit {
		extended, err := a.statusExtendedHistory(ctx, r)
		if err != nil {
			return nil, err
		}
		if !extended {
			return nil, auth.ErrUnauthorized
		}
	}
	if a.History == nil || a.TCPHistory == nil {
		return nil, proxy.ErrUnavailable
	}
	now := time.Now().UTC()
	config, err := json.Marshal(probes)
	if err != nil {
		return nil, err
	}
	key := historyCacheKey{id, duration, publication, string(config)}
	body := a.status.history.get(key, now)
	if body == nil {
		end := time.Unix(now.Unix()/int64(period)*int64(period), 0).UTC()
		start := end.Add(-duration)
		// Rounding the end down can move the first bucket outside the public window.
		if duration == publicHistoryLimit && start.Before(now.Add(-publicHistoryLimit)) {
			start = start.Add(time.Duration(period) * time.Second)
		}
		buckets, err := a.History.MetricHistory(ctx, id, start, end, period)
		if err != nil {
			return nil, err
		}
		_, charts := monitoring.NewMetricTrendWindows(buckets, start, end)
		history, err := a.TCPHistory.TCPProbeHistory(ctx, id, configuredTCPProbeTargets(probes), now.Add(-duration), now, now, probe)
		if err != nil {
			return nil, err
		}
		body, err = json.Marshal(StatusHistory{charts, statusLines(probes, history, nil), now.Add(-duration), now, probe})
		if err != nil {
			return nil, err
		}
		a.status.history.put(key, now, body)
	}
	return body, nil
}
