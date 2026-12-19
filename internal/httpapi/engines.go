package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/scheduler"
	v1 "github.com/vioira/viorka/protocol/v1"
)

type engineRepository interface {
	RelayImpacts(context.Context, string, string, string, bool) (proxy.RelayImpactReview, error)
	EngineVersionNode(context.Context, string, string) (v1.EnginePlatform, string, error)
	EngineConfiguration(context.Context, string, string, string) (proxy.EngineConfigurationResult, error)
	RetryEngineSync(context.Context, string, string) error
	proxy.Repository
	EngineConnections(context.Context, string, string) ([]proxy.Connection, error)
	InstallEngine(context.Context, string, string, string, proxy.Action) (scheduler.Task, error)
	EngineAction(context.Context, string, string, proxy.Action) (scheduler.Task, error)
	SetEngineGrant(context.Context, string, string, proxy.Grant) error
}
type EngineDetailSummary struct {
	SingboxAdmissionCapable  bool              `json:"singbox_admission_capable,omitempty"`
	QuotaSharedPaused        int               `json:"quota_shared_paused,omitempty"`
	QuotaAdmissionState      string            `json:"quota_admission_state,omitempty" enum:"pausing,blocked,resuming,checking,cleanup_pending,meter_pending,publication_required,error"`
	QuotaAdmissionError      string            `json:"quota_admission_error,omitempty"`
	QuotaPauses              map[string]string `json:"quota_pauses,omitempty"`
	QuotaPaused              bool              `json:"quota_paused,omitempty"`
	QuotaSyncPending         bool              `json:"quota_sync_pending,omitempty"`
	SSInboundCapable         bool              `json:"ss_inbound_capable"`
	SSOutboundCapable        bool              `json:"ss_outbound_capable"`
	OutboundIPModeCapable    bool              `json:"outbound_ip_mode_capable"`
	SingboxUsersCapable      bool              `json:"singbox_users_capable"`
	SingboxMetering          bool              `json:"singbox_metering"`
	RecoverySlotFree         bool              `json:"recovery_slot_available" doc:"当前面板记录可由已核对的本机托管引擎替换"`
	ReenrollmentCheck        string            `json:"reenrollment_check" doc:"重新注册后的核对状态：pending、unsupported、failed 或 mismatch"`
	PublishedRevision        int64             `json:"published_revision"`
	PublishedEnabledServices int               `json:"published_enabled_services"`
	LastError                string            `json:"last_error"`
	SyncState                string            `json:"sync_state"`
	BlockedReason            string            `json:"blocked_reason,omitempty"`
	ActiveTaskState          string            `json:"active_task_state" doc:"当前未完成引擎任务的真实状态；没有活动任务时为空"`
	SyncError                string            `json:"sync_error"`
	ObservedAt               string            `json:"observed_at"`
	ID                       string            `json:"id"`
	NodeID                   string            `json:"node_id"`
	Name                     string            `json:"name"`
	Version                  string            `json:"version"`
	Ownership                string            `json:"ownership"`
	Status                   string            `json:"status"`
	RunIntent                string            `json:"run_intent"`
	DesiredRevision          int64             `json:"desired_revision"`
	ObservedRevision         int64             `json:"observed_revision"`
	ExternalConnectivity     string            `json:"external_connectivity"`
	DraftVersion             int64             `json:"draft_version"`
	ServiceCount             int               `json:"service_count"`
}

func summarizeEngine(e proxy.Engine) EngineDetailSummary {
	count := 0
	for _, service := range e.Draft.Services {
		if !service.PendingDelete {
			count++
		}
	}
	published := 0
	if e.PublishedDraft != nil {
		for _, svc := range e.PublishedDraft.Services {
			if svc.Enabled && !svc.PendingDelete {
				published++
			}
		}
	}
	return EngineDetailSummary{SingboxAdmissionCapable: e.SingboxAdmissionCapable, QuotaSharedPaused: e.QuotaSharedPaused, QuotaAdmissionError: e.QuotaAdmissionError, QuotaAdmissionState: e.QuotaAdmissionState, QuotaPauses: e.QuotaPauses, QuotaPaused: e.QuotaPaused, QuotaSyncPending: e.QuotaSyncPending, SSInboundCapable: e.SSInboundCapable, SSOutboundCapable: e.SSOutboundCapable, OutboundIPModeCapable: e.OutboundIPModeCapable, SingboxUsersCapable: e.SingboxUsersCapable, SingboxMetering: e.SingboxMetering, RecoverySlotFree: e.RecoverySlotFree, ReenrollmentCheck: e.ReenrollmentCheck, PublishedRevision: e.PublishedRevision, PublishedEnabledServices: published, LastError: e.LastError, SyncState: e.SyncState, ActiveTaskState: e.ActiveTaskState, BlockedReason: e.BlockedReason, SyncError: e.SyncError, ObservedAt: e.ObservedAt, ID: e.ID, NodeID: e.NodeID, Name: e.Name, Version: e.Version, Ownership: e.Ownership, Status: e.Status, RunIntent: e.RunIntent, DesiredRevision: e.DesiredRevision, ObservedRevision: e.ObservedRevision, ExternalConnectivity: e.ExternalConnectivity, DraftVersion: e.Draft.Version, ServiceCount: count}
}

type EnginesResponse struct {
	Items []EngineDetailSummary `json:"items"`
}
type EngineLocalApplyResponse struct {
	LocalOnly bool `json:"local_only"`
}

type InstallEngineRequest struct {
	Version         string `json:"version,omitempty" doc:"Target stable release; defaults to the newest compatible release for this node."`
	SingboxMetering *bool  `json:"singbox_metering,omitempty"`
	Name            string `json:"name"`
	IdempotencyKey  string `json:"idempotency_key"`
	Confirm         bool   `json:"confirm"`
}
type EngineDraftRequest struct {
	OutboundIPMode string          `json:"outbound_ip_mode,omitempty" enum:"ipv4_only,dual_stack" doc:"sing-box 和 Xray 的出站 IP 模式。省略时保留当前设置，传 dual_stack 恢复双栈。"`
	Routing        *proxy.Routing  `json:"routing,omitempty"`
	Version        int64           `json:"version"`
	Services       []proxy.Service `json:"services"`
}

const engineDraftBodyLimit = 8 << 20

func (a *api) registerEngines(routes routeRegistry) {
	repository := func(w http.ResponseWriter) (engineRepository, bool) {
		r, ok := a.Nodes.(engineRepository)
		if !ok {
			problem(w, proxy.ErrUnavailable)
		}
		return r, ok
	}
	a.registerAccountAccess(routes)
	a.registerEnginePresence(routes)
	a.registerRelays(routes)
	nodeCatalog := func(role string, refresh bool) http.HandlerFunc {
		return a.user(role, func(w http.ResponseWriter, r *http.Request, s auth.Session) {
			repo, ok := repository(w)
			if !ok {
				return
			}
			platform, profile, err := repo.EngineVersionNode(r.Context(), s.User.ID, r.PathValue("id"))
			if err != nil {
				problem(w, err)
				return
			}
			if refresh {
				if err := a.EngineCatalog.Refresh(r.Context()); err != nil && !errors.Is(err, proxy.ErrPartialReleaseCatalog) {
					fail(w, 503, "engine_catalog_unavailable", "检查引擎更新失败，请稍后重试。上次可用的版本目录仍然保留。")
					return
				}
				// A release lookup can outlive the Agent's management session.
				platform, profile, err = repo.EngineVersionNode(r.Context(), s.User.ID, r.PathValue("id"))
				if err != nil {
					problem(w, err)
					return
				}
			}
			w.Header().Set("Cache-Control", "no-store")
			writeJSON(w, http.StatusOK, a.EngineCatalog.ForNode(platform).ForProfile(profile))
		})
	}
	routes.handle("GET /api/v1/nodes/{id}/engine-catalog", "nodeEngineCatalog", "viewer", 200, nil, proxy.NodeEngineCatalog{}, nodeCatalog("viewer", false))
	routes.handle("POST /api/v1/nodes/{id}/engine-catalog/refresh", "refreshNodeEngineCatalog", "admin", 200, nil, proxy.NodeEngineCatalog{}, nodeCatalog("admin", true))
	a.registerProxyServices(routes)
	a.registerManagedEngineRecovery(routes)
	routes.handle("GET /api/v1/engines/{id}/configuration/{task}", "getEngineConfiguration", "operator", 200, nil, proxy.EngineConfigurationResult{}, a.user("operator", func(w http.ResponseWriter, r *http.Request, session auth.Session) {
		repo, ok := repository(w)
		if !ok {
			return
		}
		result, err := repo.EngineConfiguration(r.Context(), session.User.ID, r.PathValue("id"), r.PathValue("task"))
		if err != nil {
			problem(w, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 200, result)
	}))

	routes.handle("POST /api/v1/engines/{id}/sync", "retryEngineSync", "operator", 204, nil, nil, a.user("operator", func(w http.ResponseWriter, r *http.Request, session auth.Session) {
		repo, ok := repository(w)
		if !ok {
			return
		}
		if err := repo.RetryEngineSync(r.Context(), session.User.ID, r.PathValue("id")); err != nil {
			problem(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	routes.handle("POST /api/v1/engines/{id}/connections", "engineConnections", "viewer", 200, nil, []proxy.Connection{}, a.user("viewer", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		repo, ok := repository(w)
		if !ok {
			return
		}
		items, err := repo.EngineConnections(r.Context(), s.User.ID, r.PathValue("id"))
		if err != nil {
			problem(w, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 200, items)
	}))
	routes.handle("GET /api/v1/nodes/{id}/engines", "listEngines", "viewer", 200, nil, EnginesResponse{}, a.user("viewer", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		repo, ok := repository(w)
		if !ok {
			return
		}
		items, err := proxy.New(repo).List(r.Context(), s.User.ID, r.PathValue("id"))
		if err != nil {
			problem(w, err)
			return
		}
		summaries := make([]EngineDetailSummary, 0, len(items))
		for _, item := range items {
			summaries = append(summaries, summarizeEngine(item))
		}
		writeJSON(w, 200, EnginesResponse{summaries})
	}))
	routes.handle("POST /api/v1/nodes/{id}/engines", "installEngine", "admin", 202, InstallEngineRequest{}, TaskResponse{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		var v InstallEngineRequest
		if !decode(w, r, &v) {
			return
		}
		repo, ok := repository(w)
		if !ok {
			return
		}
		t, err := repo.InstallEngine(r.Context(), s.User.ID, r.PathValue("id"), v.Name, proxy.Action{Operation: "engine.install", Version: v.Version, IdempotencyKey: v.IdempotencyKey, Confirm: v.Confirm, SingboxMetering: v.SingboxMetering})
		if err != nil {
			problem(w, err)
			return
		}
		writeJSON(w, 202, taskResponse(t))
	}))
	routes.handle("GET /api/v1/engines/{id}", "getEngine", "viewer", 200, nil, proxy.Engine{}, a.user("viewer", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		repo, ok := repository(w)
		if !ok {
			return
		}
		e, err := proxy.New(repo).Get(r.Context(), s.User.ID, r.PathValue("id"))
		if err != nil {
			problem(w, err)
			return
		}
		writeJSON(w, 200, e)
	}))
	routes.handle("PUT /api/v1/engines/{id}/draft", "saveEngineDraft", "operator", 200, EngineDraftRequest{}, proxy.Draft{}, a.user("operator", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		var v EngineDraftRequest
		if !decodeLimit(w, r, &v, engineDraftBodyLimit) {
			return
		}
		repo, ok := repository(w)
		if !ok {
			return
		}
		d, err := proxy.New(repo).SaveDraft(r.Context(), s.User.ID, r.PathValue("id"), proxy.Draft{Version: v.Version, Services: v.Services, Routing: v.Routing, OutboundIPMode: v.OutboundIPMode})
		if err != nil {
			problem(w, err)
			return
		}
		writeJSON(w, 200, d)
	}))
	routes.handle("GET /api/v1/engines/{id}/relay-impacts", "getRelayImpacts", "operator", 200, nil, proxy.RelayImpactReview{}, a.user("operator", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		repo, ok := repository(w)
		if !ok {
			return
		}
		q, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			problem(w, proxy.ErrInvalid)
			return
		}
		for key, v := range q {
			if len(v) != 1 || !(key == "rotate_service_id" && browserID.MatchString(v[0]) || key == "restore_previous" && v[0] == "true") {
				problem(w, proxy.ErrInvalid)
				return
			}
		}
		review, err := repo.RelayImpacts(r.Context(), s.User.ID, r.PathValue("id"), q.Get("rotate_service_id"), q.Get("restore_previous") == "true")
		if err != nil {
			problem(w, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 200, review)
	}))
	routes.handle("POST /api/v1/engines/{id}/actions", "engineAction", "operator", 202, proxy.Action{}, TaskResponse{}, a.user("operator", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		var v proxy.Action
		if !decode(w, r, &v) {
			return
		}
		repo, ok := repository(w)
		if !ok {
			return
		}
		if v.Operation == "engine.apply" && len(v.ImpactSnapshot) != 64 {
			problem(w, proxy.ErrConflict)
			return
		}
		if v.Operation != "engine.apply" && v.ImpactSnapshot != "" {
			problem(w, proxy.ErrInvalid)
			return
		}
		t, err := repo.EngineAction(r.Context(), s.User.ID, r.PathValue("id"), v)
		if err != nil {
			problem(w, err)
			return
		}
		if t.ID == "" {
			writeJSON(w, http.StatusOK, EngineLocalApplyResponse{LocalOnly: true})
			return
		}
		writeJSON(w, 202, taskResponse(t))
	}))
	routes.handle("PUT /api/v1/nodes/{id}/engine-access", "grantEngineAccess", "admin", 204, proxy.Grant{}, nil, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		var v proxy.Grant
		if !decode(w, r, &v) {
			return
		}
		repo, ok := repository(w)
		if !ok {
			return
		}
		if err := repo.SetEngineGrant(r.Context(), s.User.ID, r.PathValue("id"), v); err != nil {
			problem(w, err)
			return
		}
		w.WriteHeader(204)
	}))
}
