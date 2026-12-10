package httpapi

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/scheduler"
	"github.com/vioira/viorka/internal/settings"
	"github.com/vioira/viorka/internal/subscription"
)

type subscriptionRepository interface {
	SubscriptionRules(context.Context, string) ([]subscription.Rule, error)
	SaveSubscriptionRule(context.Context, string, string, subscription.RuleEdit) (subscription.Rule, error)
	SwapSubscriptionRules(context.Context, string, subscription.RuleSwap) error
	DeleteSubscriptionRule(context.Context, string, string, int64) error
	SubscriptionTokenExists(context.Context, string) (bool, error)
	FetchSubscription(context.Context, string, string, string, ...map[string]string) (subscription.Rendered, error)
	PortalGrantLink(context.Context, string, string, string, string) (string, error)
	MemberPortal(context.Context, string) (auth.MemberPortal, error)
	SubscriptionRecoveries(context.Context, string, string, int) ([]subscription.RestoreStatus, string, error)
	SubscriptionRecovery(context.Context, string, string) (subscription.RestoreStatus, error)
	AdoptSubscriptionRecovery(context.Context, string, string, string, bool) error
	RevokeOrphanUser(context.Context, string, string, string, int64, bool) error
	ConfirmSubscriptionEndpoint(context.Context, string, string, string, string, int, string, int, bool) error
	EngineAction(context.Context, string, string, proxy.Action) (scheduler.Task, error)
}

type GrantLinkResponse struct {
	URL string `json:"url"`
}

type SubscriptionRulesResponse struct {
	Items []subscription.Rule `json:"items"`
}
type SubscriptionServicesResponse struct {
	Items      []subscription.ServiceView `json:"items"`
	NextCursor string                     `json:"next_cursor"`
}
type SubscriptionAccessResponse struct {
	Items []subscription.Access `json:"items"`
}
type SubscriptionVersionRequest struct {
	Version int64 `json:"version" minimum:"1"`
}
type SubscriptionRuleTestRequest struct {
	UserAgent string   `json:"user_agent" maxLength:"1024"`
	RuleIDs   []string `json:"rule_ids" maxItems:"100"`
}
type SubscriptionRuleTestResponse struct {
	RuleID  string `json:"rule_id"`
	Format  string `json:"format"`
	Matched bool   `json:"matched"`
}
type SubscriptionRecoveriesResponse struct {
	Items      []subscription.RestoreStatus `json:"items"`
	NextCursor string                       `json:"next_cursor"`
}
type SubscriptionRecoveryCheckRequest struct {
	IdempotencyKey string `json:"idempotency_key" maxLength:"128"`
}
type SubscriptionRecoveryOrphanRequest struct {
	GrantID string `json:"grant_id" minLength:"1" maxLength:"64"`
	Version int64  `json:"version" minimum:"1"`
	Confirm bool   `json:"confirm"`
}
type SubscriptionRecoveryAdoptRequest struct {
	TaskID  string `json:"task_id" maxLength:"128"`
	Confirm bool   `json:"confirm"`
}
type SubscriptionEndpointRequest struct {
	ServiceID    string `json:"service_id" maxLength:"64"`
	ExpectedHost string `json:"expected_host" maxLength:"253"`
	ExpectedPort int    `json:"expected_port" minimum:"0" maximum:"65535"`
	PublicHost   string `json:"public_host" maxLength:"253"`
	PublicPort   int    `json:"public_port" minimum:"1" maximum:"65535"`
	Confirm      bool   `json:"confirm"`
}

func subscriptionProblem(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, subscription.ErrTemplate):
		fail(w, 503, "subscription_template_failed", "配置模板处理失败，请联系管理员检查模板和脚本。")
	case errors.Is(err, subscription.ErrInvalid):
		fail(w, 400, "subscription_invalid", "订阅或应用规则无效，请检查名称、条件、服务和端口。")
	case errors.Is(err, subscription.ErrConflict):
		fail(w, 409, "subscription_conflict", "订阅内容或引用已变化，请刷新并检查服务状态。")
	case errors.Is(err, subscription.ErrForbidden):
		fail(w, 403, "subscription_forbidden", "没有订阅或所选节点的导出权限。")
	case errors.Is(err, subscription.ErrNotFound):
		fail(w, 404, "subscription_not_found", "订阅不存在或链接已失效。")
	case errors.Is(err, subscription.ErrUnsupported):
		fail(w, 406, "subscription_client_unknown", "未识别客户端，请检查应用规则或指定已启用的格式。")
	case errors.Is(err, subscription.ErrSingBoxVersion):
		fail(w, 409, "subscription_no_services", "这些节点需要 sing-box 内核 "+subscription.MinSingBoxHybridClientVersion+" 或更高版本。请检查内核版本。若 User-Agent 未上报内核版本，可在订阅链接中用 client_version 填写实际版本。")
	case errors.Is(err, subscription.ErrNoServices):
		fail(w, 409, "subscription_no_services", "没有可用于此客户端的服务，请检查发布、权限和兼容状态。")
	default:
		problem(w, err)
	}
}

func subscriptionPage(r *http.Request, maximum int, extras ...string) (int, string, error) {
	limit := maximum
	valuesByKey, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return 0, "", subscription.ErrInvalid
	}
	for key, values := range valuesByKey {
		if (key != "limit" && key != "after" && !slices.Contains(extras, key)) || len(values) != 1 {
			return 0, "", subscription.ErrInvalid
		}
	}
	if value := valuesByKey.Get("limit"); value != "" {
		limit, err = strconv.Atoi(value)
	}
	after := valuesByKey.Get("after")
	if err != nil || limit < 1 || limit > maximum || len(after) > 512 {
		return 0, "", subscription.ErrInvalid
	}
	return limit, after, nil
}

func subscriptionBrowserNavigation(r *http.Request) bool {
	if r.Method != http.MethodGet || r.URL.RawQuery != "" {
		return false
	}
	mode, dest := r.Header.Get("Sec-Fetch-Mode"), r.Header.Get("Sec-Fetch-Dest")
	if mode != "" || dest != "" {
		return mode == "navigate" && dest == "document"
	}
	for _, value := range r.Header.Values("Accept") {
		for mediaRange := range strings.SplitSeq(value, ",") {
			mediaType, params, err := mime.ParseMediaType(mediaRange)
			if err != nil || mediaType != "text/html" {
				continue
			}
			quality, ok := params["q"]
			if !ok {
				return true
			}
			if q, err := strconv.ParseFloat(quality, 64); err == nil && q > 0 && q <= 1 {
				return true
			}
		}
	}
	return false
}

func (a *api) registerSubscriptions(routes routeRegistry) {
	a.registerSubscriptionTemplates(routes)
	repository := func(w http.ResponseWriter) (subscriptionRepository, bool) {
		repo, ok := a.Nodes.(subscriptionRepository)
		if !ok {
			problem(w, auth.ErrNotFound)
		}
		return repo, ok
	}
	routes.handle("GET /api/v1/subscription-rules", "listSubscriptionRules", "viewer", 200, nil, SubscriptionRulesResponse{}, a.user("viewer", func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		repo, ok := repository(w)
		if !ok {
			return
		}
		items, err := repo.SubscriptionRules(r.Context(), sess.User.ID)
		if err != nil {
			subscriptionProblem(w, err)
			return
		}
		writeJSON(w, 200, SubscriptionRulesResponse{Items: items})
	}))
	routes.handle("POST /api/v1/subscription-rules/test", "testSubscriptionRules", "viewer", 200, SubscriptionRuleTestRequest{}, SubscriptionRuleTestResponse{}, a.user("viewer", func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		var input SubscriptionRuleTestRequest
		if !decode(w, r, &input) {
			return
		}
		if len(input.UserAgent) > subscription.MaxUserAgent || len(input.RuleIDs) > subscription.MaxRules {
			subscriptionProblem(w, subscription.ErrInvalid)
			return
		}
		repo, ok := repository(w)
		if !ok {
			return
		}
		rules, err := repo.SubscriptionRules(r.Context(), sess.User.ID)
		if err != nil {
			subscriptionProblem(w, err)
			return
		}
		if len(input.RuleIDs) > 0 {
			selected := map[string]bool{}
			for _, id := range input.RuleIDs {
				if id == "" || selected[id] {
					subscriptionProblem(w, subscription.ErrInvalid)
					return
				}
				selected[id] = true
			}
			filtered := []subscription.Rule{}
			for _, rule := range rules {
				if selected[rule.ID] {
					filtered = append(filtered, rule)
					delete(selected, rule.ID)
				}
			}
			if len(selected) > 0 {
				subscriptionProblem(w, subscription.ErrInvalid)
				return
			}
			rules = filtered
		}
		format, id, err := subscription.SelectFormat(rules, input.UserAgent, "")
		if errors.Is(err, subscription.ErrUnsupported) {
			writeJSON(w, 200, SubscriptionRuleTestResponse{})
			return
		}
		if err != nil {
			subscriptionProblem(w, err)
			return
		}
		writeJSON(w, 200, SubscriptionRuleTestResponse{RuleID: id, Format: format, Matched: true})
	}))
	for _, route := range []struct {
		method, path, id string
		status           int
	}{{"POST", "/api/v1/subscription-rules", "createSubscriptionRule", 201}, {"PUT", "/api/v1/subscription-rules/{id}", "updateSubscriptionRule", 200}} {
		routes.handle(route.method+" "+route.path, route.id, "admin", route.status, subscription.RuleEdit{}, subscription.Rule{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
			var input subscription.RuleEdit
			if !decode(w, r, &input) {
				return
			}
			repo, ok := repository(w)
			if !ok {
				return
			}
			item, err := repo.SaveSubscriptionRule(r.Context(), sess.User.ID, r.PathValue("id"), input)
			if err != nil {
				subscriptionProblem(w, err)
				return
			}
			writeJSON(w, route.status, item)
		}))
	}
	routes.handle("POST /api/v1/subscription-rules/swap", "swapSubscriptionRules", "admin", 204, subscription.RuleSwap{}, nil, a.user("admin", func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		var input subscription.RuleSwap
		if !decode(w, r, &input) {
			return
		}
		repo, ok := repository(w)
		if !ok {
			return
		}
		if err := repo.SwapSubscriptionRules(r.Context(), sess.User.ID, input); err != nil {
			subscriptionProblem(w, err)
			return
		}
		w.WriteHeader(204)
	}))
	routes.handle("DELETE /api/v1/subscription-rules/{id}", "deleteSubscriptionRule", "admin", 204, SubscriptionVersionRequest{}, nil, a.user("admin", func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		var input SubscriptionVersionRequest
		if !decode(w, r, &input) {
			return
		}
		repo, ok := repository(w)
		if !ok {
			return
		}
		if err := repo.DeleteSubscriptionRule(r.Context(), sess.User.ID, r.PathValue("id"), input.Version); err != nil {
			subscriptionProblem(w, err)
			return
		}
		w.WriteHeader(204)
	}))
	routes.handle("GET /api/v1/subscription-recovery", "listSubscriptionRecoveries", "operator", 200, nil, SubscriptionRecoveriesResponse{}, a.user("operator", func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		limit, after, err := subscriptionPage(r, 20)
		if err != nil {
			subscriptionProblem(w, err)
			return
		}
		repo, ok := repository(w)
		if !ok {
			return
		}
		items, next, err := repo.SubscriptionRecoveries(r.Context(), sess.User.ID, after, limit)
		if err != nil {
			subscriptionProblem(w, err)
			return
		}
		writeJSON(w, 200, SubscriptionRecoveriesResponse{Items: items, NextCursor: next})
	}))
	routes.handle("GET /api/v1/subscription-recovery/{id}", "getSubscriptionRecovery", "operator", 200, nil, subscription.RestoreStatus{}, a.user("operator", func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		repo, ok := repository(w)
		if !ok {
			return
		}
		item, err := repo.SubscriptionRecovery(r.Context(), sess.User.ID, r.PathValue("id"))
		if err != nil {
			subscriptionProblem(w, err)
			return
		}
		writeJSON(w, 200, item)
	}))
	routes.handle("POST /api/v1/subscription-recovery/{id}/check", "checkSubscriptionRecovery", "operator", 202, SubscriptionRecoveryCheckRequest{}, TaskResponse{}, a.user("operator", func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		var input SubscriptionRecoveryCheckRequest
		if !decode(w, r, &input) {
			return
		}
		repo, ok := repository(w)
		if !ok {
			return
		}
		task, err := repo.EngineAction(r.Context(), sess.User.ID, r.PathValue("id"), proxy.Action{Operation: "engine.inspect", RecoveryCheck: true, IdempotencyKey: input.IdempotencyKey, Confirm: true})
		if err != nil {
			problem(w, err)
			return
		}
		writeJSON(w, 202, taskResponse(task))
	}))
	routes.handle("POST /api/v1/subscription-recovery/{id}/adopt", "adoptSubscriptionRecovery", "operator", 204, SubscriptionRecoveryAdoptRequest{}, nil, a.user("operator", func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		var input SubscriptionRecoveryAdoptRequest
		if !decode(w, r, &input) {
			return
		}
		repo, ok := repository(w)
		if !ok {
			return
		}
		if err := repo.AdoptSubscriptionRecovery(r.Context(), sess.User.ID, r.PathValue("id"), input.TaskID, input.Confirm); err != nil {
			subscriptionProblem(w, err)
			return
		}
		w.WriteHeader(204)
	}))
	routes.handle("POST /api/v1/subscription-recovery/{id}/revoke-orphan", "revokeRecoveryOrphanUser", "operator", 204, SubscriptionRecoveryOrphanRequest{}, nil, a.user("operator", func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		var input SubscriptionRecoveryOrphanRequest
		if !decode(w, r, &input) {
			return
		}
		repo, ok := repository(w)
		if !ok {
			return
		}
		if err := repo.RevokeOrphanUser(r.Context(), sess.User.ID, r.PathValue("id"), input.GrantID, input.Version, input.Confirm); err != nil {
			subscriptionProblem(w, err)
			return
		}
		w.WriteHeader(204)
	}))
	routes.handle("POST /api/v1/subscription-recovery/{id}/endpoint", "confirmSubscriptionEndpoint", "operator", 204, SubscriptionEndpointRequest{}, nil, a.user("operator", func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		var input SubscriptionEndpointRequest
		if !decode(w, r, &input) {
			return
		}
		repo, ok := repository(w)
		if !ok {
			return
		}
		if err := repo.ConfirmSubscriptionEndpoint(r.Context(), sess.User.ID, r.PathValue("id"), input.ServiceID, input.ExpectedHost, input.ExpectedPort, input.PublicHost, input.PublicPort, input.Confirm); err != nil {
			subscriptionProblem(w, err)
			return
		}
		w.WriteHeader(204)
	}))
	routes.handle("GET /api/v1/subscription-links/{token}", "downloadSubscription", "", 200, nil, nil, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Add("Vary", "Accept, Sec-Fetch-Mode, Sec-Fetch-Dest, User-Agent")
		repo, ok := repository(w)
		if !ok || !a.allowSubscription(w, r, repo) {
			return
		}
		token := r.PathValue("token")
		if subscriptionBrowserNavigation(r) {
			// The portal API authorizes the bearer token. The fragment keeps it
			// out of the SPA document request and supports reloading the page.
			w.Header().Set("Location", "/member#token="+token)
			w.WriteHeader(http.StatusFound)
			return
		}
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			subscriptionProblem(w, subscription.ErrInvalid)
			return
		}
		params := map[string]string{}
		for key, values := range query {
			if len(values) != 1 {
				subscriptionProblem(w, subscription.ErrInvalid)
				return
			}
			if key != "format" {
				params[key] = values[0]
			}
		}
		if err := subscription.ValidateTemplateRequest(subscription.TemplateRequest{UserAgent: r.UserAgent(), Params: params}); err != nil {
			a.publicSubscriptionProblem(w, r, err)
			return
		}
		result, err := repo.FetchSubscription(r.Context(), token, r.UserAgent(), query.Get("format"), params)
		if err != nil {
			a.publicSubscriptionProblem(w, r, err)
			return
		}
		setProfileHeaders(w.Header(), result.Profile, token)
		w.Header().Set("Content-Type", result.ContentType)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("ETag", result.ETag)
		if subscriptionNotModified(r.Header.Values("If-None-Match"), result.ETag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.WriteHeader(200)
		_, _ = w.Write(result.Body)
	})
	routes.handle("GET /api/v1/subscription-links/{token}/grants/{engine_id}/{service_id}/connection", "getPortalGrantLink", "", 200, nil, GrantLinkResponse{}, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		if r.URL.RawQuery != "" {
			subscriptionProblem(w, subscription.ErrInvalid)
			return
		}
		repo, ok := repository(w)
		if !ok || !a.allowSubscription(w, r, repo) {
			return
		}
		link, err := repo.PortalGrantLink(r.Context(), r.PathValue("token"), r.PathValue("engine_id"), r.PathValue("service_id"), r.UserAgent())
		if err != nil {
			a.publicSubscriptionProblem(w, r, err)
			return
		}
		writeJSON(w, 200, GrantLinkResponse{URL: link})
	})
	routes.handle("GET /api/v1/subscription-links/{token}/portal", "getMemberPortal", "", 200, nil, auth.MemberPortal{}, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		if r.URL.RawQuery != "" {
			subscriptionProblem(w, subscription.ErrInvalid)
			return
		}
		repo, ok := repository(w)
		if !ok || !a.allowSubscription(w, r, repo) {
			return
		}
		portal, err := repo.MemberPortal(r.Context(), r.PathValue("token"))
		if err != nil {
			a.publicSubscriptionProblem(w, r, err)
			return
		}
		origin := a.activeOrigin()
		if !settings.ValidOrigin(origin) {
			subscriptionProblem(w, subscription.ErrConflict)
			return
		}
		if link := portal.Subscription; link != nil {
			qualifySubscriptionLinks(origin, &link.URL, link.FormatURLs)
		}
		writeJSON(w, 200, portal)
	})
}

// Download validators are quoted hex digests. Compare complete entity tags,
// allowing weak validators and commas inside opaque tags.
func subscriptionNotModified(values []string, current string) bool {
	for _, line := range values {
		for {
			line = strings.TrimSpace(line)
			if line == "*" {
				return true
			}
			line = strings.TrimPrefix(line, "W/")
			if !strings.HasPrefix(line, `"`) {
				break
			}
			end := strings.IndexByte(line[1:], '"')
			if end < 0 {
				break
			}
			tag := line[:end+2]
			line = strings.TrimSpace(line[end+2:])
			if line != "" && line[0] != ',' {
				break
			}
			if tag == current {
				return true
			}
			if line == "" {
				break
			}
			line = line[1:]
		}
	}
	return false
}

func setProfileHeaders(h http.Header, p subscription.Profile, token string) {
	ext := "txt"
	switch p.Format {
	case subscription.Mihomo, subscription.Stash:
		ext = "yaml"
	case subscription.SingBox:
		ext = "json"
	case subscription.Loon, subscription.Surge, subscription.QuantumultX:
		ext = "conf"
	}
	name := strings.Trim(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune(`/\:*?"<>|`, r) {
			return '_'
		}
		return r
	}, p.Name), " .")
	if name == "" {
		name = "subscription"
	}
	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": name + "." + ext})
	if encoded, ok := strings.CutPrefix(disposition, "attachment; filename*="); ok {
		disposition = "attachment; filename=subscription." + ext + "; filename*=" + encoded
	}
	h.Set("Content-Disposition", disposition)
	h.Set("Profile-Title", "base64:"+base64.StdEncoding.EncodeToString([]byte(p.Name)))
	h.Set("Profile-Update-Interval", "24")
	info := fmt.Sprintf("upload=%d; download=%d; total=%d", p.Upload, p.Download, p.Total)
	if p.Expire > 0 {
		info += "; expire=" + strconv.FormatInt(p.Expire, 10)
	}
	h.Set("Subscription-Userinfo", info)
	if p.PortalOrigin != "" {
		h.Set("Profile-Web-Page-Url", p.PortalOrigin+"/member#token="+token)
	}
}
