package httpapi

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"net/netip"

	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/vioira/viorka/internal/audit"
	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/gateway"
	"github.com/vioira/viorka/internal/inventory"
	"github.com/vioira/viorka/internal/monitoring"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/realtime"
	"github.com/vioira/viorka/internal/scheduler"
	"github.com/vioira/viorka/internal/settings"
	v1 "github.com/vioira/viorka/protocol/v1"
)

const Version = "0.11.1"

func releaseStage(version string) string {
	if _, suffix, ok := strings.Cut(version, "-"); ok {
		return strings.SplitN(suffix, "+", 2)[0]
	}
	return "release"
}

type Dependencies struct {
	EngineCatalog  *proxy.EngineCatalog
	Web            fs.FS
	Locations      inventory.LocationResolver
	TrustedProxies []netip.Prefix
	Telemetry      *monitoring.TelemetryIngress
	Events         *realtime.Hub
	Cleanup        settings.CleanupRepository
	Audit          audit.Repository
	DailyTraffic   monitoring.DailyTrafficRepository
	History        monitoring.HistoryRepository
	TCPHistory     monitoring.TCPHistoryRepository
	Settings       *settings.Service
	Backups        *settings.Backups
	Auth           *auth.Service
	Agents         *auth.Agents
	Nodes          inventory.Repository
	Tasks          *scheduler.Service
	Gateway        *gateway.Gateway
	Ready          interface {
		Ping(context.Context) error
		DriverName() string
	}
	Origin         string
	AllowedOrigins []string
	Shutdown       context.Context
}
type api struct {
	turnstileClient      *http.Client
	probeSlots           chan struct{}
	status               statusCache
	overviewCache        overviewLiveCache
	browserStats         browserSnapshots[overviewActor, inventory.Overview]
	browserTraffic       browserSnapshots[string, inventory.OverviewTraffic]
	browserTrafficQuotas browserSnapshots[string, inventory.OverviewTraffic]
	taskSummaries        browserSnapshots[struct{}, scheduler.Summary]
	metricSummaries      browserSnapshots[string, map[string]monitoring.MetricSummary]
	metricDetails        browserSnapshots[metricSnapshotKey, monitoring.LiveSnapshot]
	probeHistories       browserSnapshots[probeHistoryKey, monitoring.TCPHistory]
	Dependencies
	originMu           sync.RWMutex
	limitMu            sync.Mutex
	authLimits         map[string]map[string]authLimit
	subscriptionLimits subscriptionLimits
	agentHandshakes    agentHandshakeLimits
	agentHeaderTraffic agentHeaderTraffic
	streams            chan struct{}
}

func (a *api) activeOrigin() string {
	a.originMu.RLock()
	defer a.originMu.RUnlock()
	return a.Origin
}

func NewRouter(d Dependencies) http.Handler {
	if d.EngineCatalog == nil {
		d.EngineCatalog = proxy.NewEngineCatalog("")
	}
	if d.Events == nil {
		if source, ok := d.Nodes.(realtime.Source); ok {
			d.Events = source.Events()
		}
	}
	if d.Events == nil {
		d.Events = realtime.New()
	}
	if d.Shutdown == nil {
		d.Shutdown = context.Background()
	}
	a := &api{turnstileClient: newTurnstileClient(), probeSlots: make(chan struct{}, 16), Dependencies: d, status: statusCache{
		build: make(chan struct{}, 1), readers: make(chan struct{}, 32),
		streams: make(chan struct{}, 64), historySlots: make(chan struct{}, 4),
	}, streams: make(chan struct{}, 128)}
	m := http.NewServeMux()
	registerRoutes(a, m, newOpenAPI())
	if d.Web != nil {
		m.Handle("/", webHandler(d.Web))
	}
	return secureHandler(a.cors(a.auditSource(m)))
}

func registerRoutes(a *api, m *http.ServeMux, doc *huma.OpenAPI) {
	d := a.Dependencies
	commands := map[string]browserCommand{}
	routes := routeRegistry{mux: m, doc: doc, commands: commands}
	if a.Auth != nil {
		routes.guard = a.requireBrowserAccess
	}
	a.registerRegistration(routes)
	a.registerSettings(routes)
	a.registerMembers(routes)
	a.registerLoginSecurity(routes)
	a.registerHistoryCleanup(routes)
	a.registerAudit(routes)
	a.registerTaskCenter(routes)
	a.registerAgentUpdates(routes)
	a.registerOverview(routes)
	a.registerEntitySearch(routes)
	a.registerPublicStatus(routes)
	a.registerEngines(routes)
	a.registerProtocolPresets(routes)
	a.registerPortAllocations(routes)
	a.registerCertificates(routes)
	a.registerRealityProbe(routes)
	a.registerOutbounds(routes)
	a.registerSubscriptions(routes)
	routes.handle("GET /healthz", "health", "", 200, nil, HealthResponse{}, func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, HealthResponse{Status: "ok"}) })
	routes.handle("GET /readyz", "ready", "", 200, nil, ReadyResponse{}, func(w http.ResponseWriter, r *http.Request) {
		c, stop := context.WithTimeout(r.Context(), 2*time.Second)
		defer stop()
		if d.Ready == nil || d.Ready.Ping(c) != nil {
			fail(w, 503, "not_ready", "数据库不可用，请检查服务状态")
			return
		}
		writeJSON(w, 200, ReadyResponse{Status: "ready", Scope: d.Ready.DriverName(), Version: Version})
	})
	routes.handle("GET /api/v1/version", "version", "", 200, nil, VersionResponse{}, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, VersionResponse{Product: "Viorka", Version: Version, Stage: releaseStage(Version)})
	})
	routes.handle("POST /api/v1/auth/login", "login", "", 200, LoginRequest{}, auth.Session{}, a.login)
	routes.handle("GET /api/v1/auth/session", "session", "viewer", 200, nil, auth.Session{}, a.user("viewer", func(w http.ResponseWriter, r *http.Request, s auth.Session) { writeJSON(w, 200, s) }))
	routes.handle("POST /api/v1/auth/logout", "logout", "viewer", 204, nil, nil, a.user("viewer", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		c, _ := r.Cookie("viorka_session")
		if err := a.Auth.Logout(r.Context(), c.Value); err != nil {
			problem(w, err)
			return
		}
		a.cookie(w, "", -1)
		w.WriteHeader(204)
	}))
	routes.handle("POST /api/v1/nodes", "createNode", "admin", 201, EnrollmentRequest{}, auth.Enrollment{}, a.user("admin", a.enrollment))
	routes.handle("POST /api/v1/nodes/{id}/reenrollment", "resetEnrollment", "admin", 201, nil, auth.Enrollment{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		var enrollment auth.Enrollment
		err := a.Gateway.WithDisconnectedNode(r.PathValue("id"), func() error {
			var err error
			enrollment, err = a.Agents.ResetEnrollment(r.Context(), s.User.ID, r.PathValue("id"))
			return err
		})
		if errors.Is(err, auth.ErrConflict) {
			fail(w, 409, "reenrollment_conflict", "节点在线、正在连接或有未完成任务，请等待断开并处理任务后重试")
			return
		}
		if err != nil {
			problem(w, err)
			return
		}
		writeJSON(w, 201, enrollment)
	}))
	routes.handle("POST /api/v1/nodes/{id}/enrollment-token", "renewEnrollment", "admin", 201, nil, auth.Enrollment{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		e, err := a.Agents.RenewEnrollment(r.Context(), s.User.ID, r.PathValue("id"))
		if err != nil {
			problem(w, err)
			return
		}
		writeJSON(w, 201, e)
	}))
	routes.handle("DELETE /api/v1/nodes/{id}/enrollment-token", "revokeEnrollment", "admin", 204, nil, nil, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		if err := a.Agents.RevokeEnrollment(r.Context(), s.User.ID, r.PathValue("id")); err != nil {
			problem(w, err)
			return
		}
		w.WriteHeader(204)
	}))
	routes.handle("POST /api/v1/agents/enroll", "enrollAgent", "", 201, EnrollRequest{}, EnrollResponse{}, a.enroll)
	routes.handle("POST /api/v1/agents/challenge", "agentChallenge", "", 200, ChallengeRequest{}, auth.Challenge{}, a.challenge)
	routes.handle("POST /api/v1/agents/session", "agentSession", "", 200, AgentSessionRequest{}, auth.AgentSession{}, a.agentSession)
	routes.handle("GET /api/v1/agents/ws", "agentWebSocket", "agent", 101, nil, nil, a.agentWebSocket)
	routes.handle("GET /api/v1/nodes", "listNodes", "viewer", 200, nil, NodesResponse{}, a.user("viewer", a.nodes))
	routes.handle("GET /api/v1/node-options", "listNodeOptions", "viewer", 200, nil, inventory.NodeOptions{}, a.user("viewer", a.nodeOptions))
	routes.handle("PATCH /api/v1/nodes/{id}/settings", "saveNodeSettings", "admin", 200, NodeSettingsRequest{}, inventory.NodeSettingsResult{}, a.user("admin", a.saveNodeSettings))
	routes.handle("PUT /api/v1/nodes/{id}/billing", "saveNodeBilling", "admin", 200, inventory.BillingUpdate{}, inventory.Billing{}, a.user("admin", a.saveNodeBilling))
	routes.handle("GET /api/v1/nodes/{id}", "getNode", "viewer", 200, nil, inventory.Node{}, a.user("viewer", a.node))
	routes.handle("POST /api/v1/nodes/{id}/singbox-metering-check", "checkSingboxMetering", "admin", 200, nil, SingboxMeteringCheckResponse{}, a.user("admin", a.checkSingboxMetering))
	routes.handle("DELETE /api/v1/nodes/{id}", "deleteNode", "admin", 204, nil, nil, a.user("admin", a.deleteNode))
	routes.handle("POST /api/v1/nodes/batch-delete", "batchDeleteNodes", "admin", 200, BatchDeleteNodesRequest{}, BatchDeleteNodesResponse{}, a.user("admin", a.batchDeleteNodes))
	routes.handle("GET /api/v1/nodes/{id}/tasks", "listNodeTasks", "viewer", 200, nil, NodeTasksResponse{}, a.user("viewer", a.nodeTasks))
	a.registerTelemetrySettings(routes)
	a.registerMetricHistory(routes)
	a.registerMetricTrends(routes)
	a.registerTCPProbeHistory(routes)
	a.registerDailyTraffic(routes)
	routes.handle("GET /api/v1/nodes/{id}/metrics", "nodeMetrics", "viewer", 200, nil, monitoring.Snapshot{}, a.user("viewer", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		n, err := a.Nodes.Node(r.Context(), r.PathValue("id"))
		if err != nil {
			problem(w, err)
			return
		}
		value, err := a.sharedMetricDetail(r.Context(), n.ID, monitoring.Cursor{}, false)
		if err != nil {
			problem(w, err)
			return
		}
		snapshot := value.Snapshot
		health := a.Gateway.AgentHealth(n.ID)
		snapshot.AgentHealth = &health
		snapshot.ManagementOnline = n.State == "online"
		if n.State != "online" && snapshot.Telemetry == nil {
			snapshot.Stale = true
		}
		writeJSON(w, 200, snapshot)
	}))
	routes.handle("POST /api/v1/nodes/{id}/revoke", "revokeNode", "admin", 204, nil, nil, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		id := r.PathValue("id")
		if err := a.Agents.Revoke(r.Context(), s.User.ID, id); err != nil {
			problem(w, err)
			return
		}
		a.Gateway.Revoke(id)
		w.WriteHeader(204)
	}))
	routes.handle("POST /api/v1/nodes/{id}/tasks", "createTask", "operator", 202, TaskRequest{}, TaskResponse{}, a.user("operator", a.createTask))
	routes.handle("GET /api/v1/tasks/{id}", "getTask", "viewer", 200, nil, TaskResponse{}, a.user("viewer", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		v, err := a.Tasks.Get(r.Context(), r.PathValue("id"))
		if err != nil {
			problem(w, err)
			return
		}
		writeJSON(w, 200, taskResponse(v))
	}))
	routes.handle("GET /api/v1/ws", "browserWebSocket", "viewer", 101, nil, nil, a.user("viewer", func(w http.ResponseWriter, r *http.Request, session auth.Session) {
		a.browserSocket(w, r, session, commands)
	}))
	m.HandleFunc("/api/", a.user("viewer", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		fail(w, 404, "not_found", "接口不存在")
	}))
	a.serveDocumentation(m, doc)
}

func secureHandler(m http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		if r.URL.Path != "/api/v1/status/events" && r.URL.Path != "/api/v1/ws" && r.URL.Path != "/api/v1/agents/ws" {
			timeout := 10 * time.Second
			if r.Method == http.MethodPost && r.URL.Path == "/api/v1/backups/restore" {
				timeout = 30 * time.Minute
			} else if strings.HasPrefix(r.URL.Path, "/api/v1/backups/") && strings.HasSuffix(r.URL.Path, "/download") {
				timeout = 15 * time.Minute
			} else if strings.HasPrefix(r.URL.Path, "/api/v1/backups/") && r.Method == http.MethodDelete {
				timeout = 3 * time.Minute
			}
			ctx, stop := context.WithTimeout(r.Context(), timeout)
			defer stop()
			r = r.WithContext(ctx)
			controller := http.NewResponseController(w)
			// For bodyless HTTP/1.1 requests net/http is already reading in the
			// background to detect disconnects. Timing out that read also cancels
			// the request, even if the handler has a much longer deadline.
			if r.ContentLength != 0 && r.Body != nil && r.Body != http.NoBody {
				_ = controller.SetReadDeadline(time.Now().Add(10 * time.Second))
			}
			_ = controller.SetWriteDeadline(time.Now().Add(timeout + 5*time.Second))
		}
		m.ServeHTTP(w, r)
	})
}
func (a *api) cookie(w http.ResponseWriter, value string, age int) {
	http.SetCookie(w, &http.Cookie{Name: "viorka_session", Value: value, Path: "/", HttpOnly: true, Secure: strings.HasPrefix(a.activeOrigin(), "https://"), SameSite: http.SameSiteStrictMode, MaxAge: age})
}
func (a *api) user(role string, next func(http.ResponseWriter, *http.Request, auth.Session)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie("viorka_session")
		if err != nil {
			problem(w, auth.ErrUnauthorized)
			return
		}
		s, err := a.Auth.Session(r.Context(), c.Value)
		if err != nil {
			problem(w, err)
			return
		}
		rank := map[string]int{"viewer": 1, "operator": 2, "admin": 3}
		actual, known := rank[s.User.Role]
		minimum, recognized := rank[role]
		if !known || !recognized || actual < minimum {
			if strings.HasPrefix(r.URL.Path, "/api/v1/certificates") {
				certificateProblem(w, proxy.ErrForbidden)
			} else {
				fail(w, 403, "forbidden", "当前角色无权执行此操作")
			}
			return
		}
		if r.Method != "GET" && r.Method != "HEAD" {
			if !a.allowedOrigin(r) || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-CSRF-Token")), []byte(s.CSRF)) != 1 {
				fail(w, 403, "csrf_rejected", "会话校验失败，请刷新页面后重试")
				return
			}
		}
		if err = a.Auth.TouchSession(auth.WithLoginMetadata(r.Context(), a.requestMetadata(r, "")), c.Value); err != nil {
			problem(w, err)
			return
		}
		next(w, r, s)
	}
}

type authLimit struct {
	start    time.Time
	requests int
}

// Separate routes and trusted source addresses; bound each route's source table.
func (a *api) allow(w http.ResponseWriter, r *http.Request) bool {
	a.limitMu.Lock()
	defer a.limitMu.Unlock()
	now := time.Now()
	if a.authLimits == nil {
		a.authLimits = make(map[string]map[string]authLimit)
	}
	bucket := a.authLimits[r.Pattern]
	if bucket == nil {
		bucket = make(map[string]authLimit)
		a.authLimits[r.Pattern] = bucket
	}
	source := a.requestIP(r)
	limit := 60
	if strings.HasPrefix(r.URL.Path, "/api/v1/agents/") {
		limit = 600
	}
	entry, exists := bucket[source]
	if !exists || now.Sub(entry.start) >= time.Minute {
		for key, value := range bucket {
			if now.Sub(value.start) >= time.Minute {
				delete(bucket, key)
			}
		}
		entry = authLimit{start: now}
	}
	if entry.requests >= limit || !exists && len(bucket) >= 4096 {
		w.Header().Set("Retry-After", "60")
		fail(w, 429, "rate_limited", "请求过于频繁，请稍后重试")
		return false
	}
	entry.requests++
	bucket[source] = entry
	return true
}
func (a *api) login(w http.ResponseWriter, r *http.Request) {
	if !a.allowedOrigin(r) {
		fail(w, 403, "origin_rejected", "请求来源不受信任")
		return
	}
	if !a.allow(w, r) {
		return
	}
	var v LoginRequest
	if !decode(w, r, &v) {
		return
	}
	if len(v.Username) < 1 || len(v.Username) > 64 || len(v.Password) < 1 || len(v.Password) > 72 {
		problem(w, auth.ErrInvalid)
		return
	}
	if _, ok := a.verifyLoginTurnstile(w, r, v.TurnstileToken); !ok {
		return
	}
	token, s, err := a.Auth.Login(auth.WithLoginMetadata(r.Context(), a.requestMetadata(r, "password")), v.Username, v.Password)
	if err != nil {
		problem(w, err)
		return
	}
	a.cookie(w, token, 43200)
	writeJSON(w, 200, s)
}
func (a *api) enrollment(w http.ResponseWriter, r *http.Request, s auth.Session) {
	// Validate the original JSON so omitted fields cannot silently become
	// valid zero values, such as a missing reset hour becoming midnight.
	var body struct {
		EnrollmentRequest
		Traffic json.RawMessage `json:"traffic"`
	}
	if !decodeLimit(w, r, &body, 128<<10) {
		return
	}
	opts := auth.EnrollmentOptions(body.EnrollmentRequest)
	if body.Traffic != nil {
		opts.Traffic = new(v1.TelemetryTrafficSettings)
		if v1.ValidateTelemetryJSON(body.Traffic, "TelemetryTrafficSettings", true) != nil ||
			v1.DecodeTelemetry(body.Traffic, opts.Traffic, true) != nil || opts.Traffic.Validate() != nil {
			fail(w, 400, "invalid_traffic", "请核对统计网卡、计费方式、重置日期、时间、时区与流量额度。")
			return
		}
	}
	e, err := a.Agents.CreateEnrollmentWithOptions(r.Context(), s.User.ID, opts)
	if errors.Is(err, auth.ErrInvalidEnrollmentBilling) {
		fail(w, 400, "invalid_billing", "请核对每期总价、货币、计费周期和到期日期所在时区。")
		return
	}
	if errors.Is(err, auth.ErrConflict) && opts.Categories != nil {
		fail(w, 409, "category_conflict", "分类目录已变化，请核对分组与标签后重试。")
		return
	}
	if err != nil {
		problem(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 201, e)
}
func (a *api) enroll(w http.ResponseWriter, r *http.Request) {
	if !a.allow(w, r) || !a.agentRequest(w, r) {
		return
	}
	var v EnrollRequest
	if !decodeLimit(w, r, &v, 3<<20) {
		return
	}
	id, err := a.Agents.Enroll(r.Context(), v.Token, v.PublicKey, v.ProtocolVersion, v.Engines...)
	if err != nil {
		problem(w, err)
		return
	}
	writeJSON(w, 201, EnrollResponse{NodeID: id, ProtocolVersion: "1.0"})
}
func (a *api) challenge(w http.ResponseWriter, r *http.Request) {
	if !a.allow(w, r) || !a.agentRequest(w, r) {
		return
	}
	var v ChallengeRequest
	if !decode(w, r, &v) {
		return
	}
	origin := a.activeOrigin()
	c, err := a.Agents.Challenge(r.Context(), v.NodeID, origin)
	if err != nil {
		problem(w, err)
		return
	}
	if previous := r.Header.Get("Viorka-Agent-Origin"); previous != "" && previous != origin && strings.HasPrefix(origin, "https://") {
		c.MigrateTo = origin
	}
	writeJSON(w, 200, c)
}
func (a *api) agentSession(w http.ResponseWriter, r *http.Request) {
	if !a.allow(w, r) || !a.agentRequest(w, r) {
		return
	}
	var v AgentSessionRequest
	if !decode(w, r, &v) {
		return
	}
	s, err := a.Agents.Session(r.Context(), v.ChallengeID, v.Signature)
	if err != nil {
		problem(w, err)
		return
	}
	writeJSON(w, 200, s)
}
func (a *api) nodes(w http.ResponseWriter, r *http.Request, s auth.Session) {
	limit, offset, err := listPage(r, 50, 100, "metrics")
	if err != nil {
		problem(w, err)
		return
	}
	q := r.URL.Query()
	metrics := q.Get("metrics")
	if q.Has("metrics") && (len(q["metrics"]) != 1 || (metrics != "true" && metrics != "false")) {
		problem(w, auth.ErrInvalid)
		return
	}
	items, total, err := a.Nodes.Nodes(r.Context(), limit, offset)
	if err != nil {
		problem(w, err)
		return
	}
	if err := a.nodeEngines(r.Context(), s.User.ID, items); err != nil {
		problem(w, err)
		return
	}
	rows := make([]NodeListItem, len(items))
	for i, node := range items {
		rows[i].NodeMetadata = node.NodeMetadata
	}
	if metrics != "false" && len(rows) > 0 {
		ids := make([]string, len(rows))
		for i := range rows {
			ids[i] = rows[i].ID
		}
		values, err := a.sharedMetricSummaries(r.Context(), ids)
		if err != nil {
			problem(w, err)
			return
		}
		for i := range rows {
			if summary, ok := values[rows[i].ID]; ok {
				rows[i].Metrics = &summary
			}
		}
	}
	writeJSON(w, 200, NodesResponse{Items: rows, Total: total})
}
func (a *api) createTask(w http.ResponseWriter, r *http.Request, s auth.Session) {
	var v TaskRequest
	if !decode(w, r, &v) {
		return
	}
	t, err := a.Tasks.Create(r.Context(), s.User.ID, r.PathValue("id"), v.Operation, v.IdempotencyKey)
	if err != nil {
		problem(w, err)
		return
	}
	writeJSON(w, 202, taskResponse(t))
}
func decode(w http.ResponseWriter, r *http.Request, v any) bool { return decodeLimit(w, r, v, 16384) }
func decodeLimit(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	kind, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || kind != "application/json" {
		fail(w, 415, "content_type", "请使用 application/json")
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	err = d.Decode(v)
	if err == nil {
		var extra any
		if d.Decode(&extra) != io.EOF {
			err = auth.ErrInvalid
		}
	}
	if err != nil {
		var large *http.MaxBytesError
		if errors.As(err, &large) {
			fail(w, 413, "body_too_large", "请求内容过大")
		} else {
			problem(w, auth.ErrInvalid)
		}
		return false
	}
	// The decoder reached EOF. A slow operation such as restore preflight
	// must no longer be subject to the request-body deadline.
	_ = http.NewResponseController(w).SetReadDeadline(time.Time{})
	return true
}
func problem(w http.ResponseWriter, err error) {
	var profile proxy.EngineProfileMismatch
	if errors.As(err, &profile) {
		fail(w, 409, "engine_profile_mismatch", profile.Error())
		return
	}
	var billing *proxy.RelayBillingConflict
	if errors.As(err, &billing) {
		fail(w, 409, "relay_billing_conflict", billing.Error())
		return
	}
	switch {
	case errors.Is(err, proxy.CertPresetBinding), errors.Is(err, proxy.CertPresetDomains), errors.Is(err, proxy.CertUnsupported), errors.Is(err, proxy.CertMissing), errors.Is(err, proxy.CertExpired), errors.Is(err, proxy.CertRevoked), errors.Is(err, proxy.CertSNIMismatch), errors.Is(err, proxy.CertNotGranted):
		certificateProblem(w, err)
	case errors.Is(err, proxy.ErrRelayApplied):
		fail(w, 409, "relay_already_applied", "该草稿已应用，请刷新线路查看验证状态")
	case errors.Is(err, proxy.ErrRelayRevision):
		fail(w, 409, "relay_revision_conflict", "实例或草稿已变化，请重新读取并审查影响")
	case errors.Is(err, proxy.ErrRelayLanding):
		fail(w, 409, "relay_landing_changed", "落地服务的已确认连接已变化，请重新读取")
	case errors.Is(err, proxy.ErrRelayMapping):
		fail(w, 409, "relay_mapping_conflict", "该公网端口已有相同传输协议的映射，请检查入口地址和端口")
	case errors.Is(err, proxy.ErrRelayAdmissionPending):
		fail(w, 409, "relay_admission_pending", "入口节点尚未确认上一项变更，请核对 Realm 运行状态后重新分配线路。")
	case errors.Is(err, proxy.ErrRelayAdmissionUnavailable):
		fail(w, 409, "relay_admission_unavailable", "入口 Agent 未协商逐线路准入。请查看入口节点的「Agent 健康」，核对 nf_conntrack 和防火墙权限后重新分配。")
	case errors.Is(err, proxy.ErrRealmUDPUnavailable):
		fail(w, 409, "realm_udp_unavailable", "入口节点缺少 Realm UDP 转发能力，请检查 Agent 版本和节点 UDP 配置")
	case errors.Is(err, proxy.ErrRelayRule):
		fail(w, 409, "relay_managed_rule", "请从中转线路管理此规则")
	case errors.Is(err, proxy.ErrPresetUnsupported):
		fail(w, 409, "protocol_preset_unsupported", "此协议预设暂不支持节点引用，请选择 TCP + REALITY、其他站点、Chrome 指纹及自动 Short ID")
	case errors.Is(err, proxy.ErrForbidden):
		fail(w, 403, "engine_forbidden", "没有此节点的引擎权限，请联系管理员授权")
	case errors.Is(err, proxy.ErrQuotaPaused):
		fail(w, 409, "engine_quota_paused", "全部入口因配额保护暂停，请检查用户限额和节点计量健康。保护解除并同步后可恢复运行。")
	case errors.Is(err, proxy.ErrConfigSharedUsers):
		fail(w, 409, "engine_config_shared_users", "此引擎的运行配置包含个人凭据，请使用「刷新引擎状态」检查运行情况。")
	case errors.Is(err, proxy.ErrUnknownGeoCode):
		fail(w, 400, "routing_geo_unknown", "分流规则包含已失效的 Geo 分类，请从目录重新选择或移除。")
	case errors.Is(err, proxy.ErrOutboundIPModeUnavailable):
		fail(w, 409, "outbound_ip_mode_unavailable", "节点暂不支持仅 IPv4 出站，请升级 Agent 并重新连接。")
	case errors.Is(err, proxy.ErrOutboundIPv6Server):
		fail(w, 400, "outbound_ipv6_server", "仅 IPv4 出站无法连接 IPv6 共享出口。请改用 IPv4 地址、支持 IPv4 的域名或双栈出站。")
	case errors.Is(err, proxy.ErrInvalid):
		fail(w, 400, "engine_invalid", "引擎配置无效，请检查地址、端口、名称和确认状态")
	case errors.Is(err, proxy.ErrRecoveryOccupied):
		fail(w, 409, "engine_recovery_occupied", "当前节点已有草稿、配置或未完成的引擎任务，无法替换该记录")
	case errors.Is(err, proxy.ErrRecoveryOwned):
		fail(w, 409, "engine_recovery_owned", "原引擎 ID 仍有托管记录，请核对原节点归属")
	case errors.Is(err, proxy.ErrRecoveryExpired):
		fail(w, 409, "engine_recovery_expired", "核对结果已过期，请重新核对")
	case errors.Is(err, proxy.ErrRecoveryDisconnected):
		fail(w, 409, "engine_recovery_unsupported", "Agent 管理连接未建立，请等待 Agent 连接后重试")
	case errors.Is(err, proxy.ErrRecoveryEnvironment):
		fail(w, 409, "engine_recovery_unsupported", "当前 Agent 未提供引擎管理能力。请检查 Agent 是否在 Linux amd64 或 arm64 上以 root 运行，并能访问 systemd 或 OpenRC")
	case errors.Is(err, proxy.ErrRecoveryUnsupported):
		fail(w, 409, "engine_recovery_unsupported", "当前 Agent 支持引擎管理，但未提供恢复能力。请更新至支持托管引擎恢复的 Agent，待其重新连接后重试")
	case errors.Is(err, proxy.ErrEngineDraftChanged):
		fail(w, 409, "engine_draft_changed", "引擎草稿已更新。请刷新引擎列表，核对最新草稿后再试。")
	case errors.Is(err, proxy.ErrEngineTaskActive):
		fail(w, 409, "engine_task_active", "此引擎还有未完成的任务。请在节点「任务」中查看进度，完成后再试。")
	case errors.Is(err, proxy.ErrEngineTargetPending):
		fail(w, 409, "engine_target_pending", "节点尚未确认已发布的配置。请检查同步状态，待节点确认后再试。")
	case errors.Is(err, proxy.ErrSingboxUsersUnavailable):
		fail(w, 409, "singbox_users_unavailable", "节点缺少共享开户与计量能力。请在「更多操作」中打开「共享开户与按用户计量」，重新检测环境。")
	case errors.Is(err, proxy.ErrSingboxAdmissionPending):
		fail(w, 409, "singbox_admission_pending", "节点正在核对 sing-box 配额保护规则。请等待核对完成后再试。")
	case errors.Is(err, proxy.ErrSingboxSyncPending):
		fail(w, 409, "singbox_user_sync_pending", "节点尚未确认 sing-box 授权变更。请保持节点在线，等待授权同步后再试。")
	case errors.Is(err, proxy.ErrSingboxServiceInUse):
		fail(w, 409, "singbox_service_in_use", "共享服务仍关联个人订阅。请管理员在「客户授权」中撤销相关授权，等待节点确认并结清尾量后再试。")
	case errors.Is(err, proxy.ErrSingboxWithdrawalPending):
		fail(w, 409, "singbox_withdrawal_pending", "共享授权尚未确认撤销或流量尾量尚未结清。请保持节点在线，等待结算完成后再试。")
	case errors.Is(err, proxy.ErrConflict):
		fail(w, 409, "engine_conflict", "草稿、端口或引擎状态冲突，请刷新并检查未完成任务")
	case errors.Is(err, proxy.ErrHysteria2OptionsUnavailable):
		fail(w, 409, "hysteria2_options_unavailable", "节点不支持 Hysteria2 网站伪装和流量混淆，请升级 Agent 并重新连接。")
	case errors.Is(err, proxy.ErrHysteria2OptionsTooLarge):
		fail(w, 400, "hysteria2_options_too_large", "当前引擎配置超过恢复消息上限，请缩短静态页面内容或减少服务数量。")
	case errors.Is(err, proxy.ErrHysteria2OptionsInvalid):
		fail(w, 400, "invalid_hysteria2_options", "请检查 Hysteria2 网站伪装和流量混淆配置。静态页标题最多 80 个字符，正文最多 400 个字符。反向代理请填不带路径和参数的公网 HTTPS 域名，仅支持 443 端口。")
	case errors.Is(err, proxy.ErrHoppingUnavailable):
		fail(w, 409, "hopping_unavailable", "请升级 Agent，并检查节点 nftables、连接跟踪和网络管理权限。")
	case errors.Is(err, proxy.ErrHoppingMapping):
		fail(w, 409, "hopping_mapping", "请检查公网主端口与跳跃范围的 UDP 映射。NAT 节点须在端口池中登记完整、连续且有效的映射，变更前请先撤销占用。")
	case errors.Is(err, proxy.ErrHoppingInvalid):
		fail(w, 400, "invalid_hopping", "请填写 Hysteria2 公网入口、至少两个不重复的 UDP 端口和 5 至 86400 秒的跳跃间隔。")
	case errors.Is(err, proxy.ErrQUICUnavailable):
		fail(w, 409, "quic_inbound_unavailable", "节点未声明此 UDP 入站能力，请检查 Agent 版本和 UDP 配置后重新连接。")
	case errors.Is(err, proxy.ErrPlainProxyInboundUnavailable):
		fail(w, 409, "plain_proxy_inbound_unavailable", "节点 Agent 缺少所选代理入口的协议能力，请升级 Agent 并重新连接。")
	case errors.Is(err, proxy.ErrShadowsocksInboundUnavailable):
		fail(w, 409, "shadowsocks_inbound_unavailable", "请升级节点 Agent 并重新连接后部署 Shadowsocks 入站")
	case errors.Is(err, proxy.ErrShadowsocksUnavailable):
		fail(w, 409, "shadowsocks_outbound_unavailable", "该节点的 Agent 尚不支持 Shadowsocks 出口，请升级 Agent 后重新发布。")
	case errors.Is(err, proxy.ErrUnavailable):
		fail(w, 409, "engine_unavailable", "节点须在线且支持 Linux systemd/OpenRC 引擎管理，请检查 Agent 版本、运行权限及服务管理器环境")
	case errors.Is(err, auth.ErrRegistrationLimit):
		fail(w, 409, "registration_limit_reached", "批量注册令牌配额已用尽，请联系管理员生成新令牌")
	case errors.Is(err, auth.ErrUnauthorized):
		fail(w, 401, "unauthorized", "凭证无效或会话已过期，请重新登录或检查节点身份")
	case errors.Is(err, inventory.ErrInvalidNodeDomain):
		fail(w, 400, "invalid_domain", "请输入有效域名，例如 node.example.com，或留空以使用公网 IP。")
	case errors.Is(err, monitoring.ErrDailyTrafficRange):
		fail(w, 400, "daily_traffic_range_too_large", "日流量记录超过 1024 段，请缩短查询时间范围")
	case errors.Is(err, auth.ErrInvalid):
		fail(w, 400, "invalid_request", "参数无效，请检查字段和取值")
	case errors.Is(err, auth.ErrAccountOwnsSubscriptions):
		fail(w, 409, "account_owns_subscriptions", "请先将该账号名下的订阅移交给接收管理员，再删除账号")
	case errors.Is(err, auth.ErrConflict):
		fail(w, 409, "conflict", "资源状态冲突，请刷新后重试")
	case errors.Is(err, auth.ErrNotFound):
		fail(w, 404, "not_found", "资源不存在")
	default:
		fail(w, 503, "unavailable", "服务暂不可用，请稍后重试")
	}
}
func fail(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, ErrorResponse{Code: code, Message: message})
}
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
