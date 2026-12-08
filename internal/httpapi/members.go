package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/settings"
	"github.com/vioira/viorka/internal/subscription"
)

type memberWorkbenchRepository interface {
	UpdateMemberProfile(context.Context, string, string, subscription.MemberProfileRequest) (subscription.MemberDetail, error)
	DeleteDisabledMember(context.Context, string, string, int64) error
	Members(context.Context, string, subscription.MemberListQuery) (subscription.MemberList, error)
	MemberDetail(context.Context, string, string) (subscription.MemberDetail, error)
	OnboardMember(context.Context, string, subscription.MemberOnboardRequest) (subscription.MemberOnboardResponse, error)
	ActivateMemberSubscription(context.Context, string, string, subscription.MemberActivateSubscriptionRequest) (subscription.MemberOnboardResponse, error)
	AddMemberGrant(context.Context, string, string, subscription.ServiceRef) (subscription.MemberDetail, error)
	RemoveMemberGrant(context.Context, string, string, string, string) (subscription.MemberDetail, error)
	LockdownMemberSubscription(context.Context, string, string, int64) (subscription.MemberOnboardResponse, int, error)
	SubscriptionCandidates(context.Context, string, string, int, string) ([]subscription.ServiceView, string, error)
	UpdateMemberSubscription(context.Context, string, string, subscription.Edit) (subscription.MemberDetail, error)
	ClaimRestoredMemberSubscription(context.Context, string, string, int64) (subscription.MemberDetail, error)
	MemberSubscriptionLink(context.Context, string, string) (subscription.MemberOnboardResponse, error)
	RotateMemberSubscription(context.Context, string, string, int64, bool) (subscription.MemberOnboardResponse, error)
	DeleteMemberSubscription(context.Context, string, string, int64) error
	MemberSubscriptionAccess(context.Context, string, string) ([]subscription.Access, error)
	ClearMemberSubscriptionAccess(context.Context, string, string) error
	MemberGrantLink(context.Context, string, string, string, string) (string, error)
	RotateMemberGrant(context.Context, string, string, string, string, int64) error
	MemberTags(context.Context, string) (subscription.MemberTagList, error)
	CreateMemberTag(context.Context, string, subscription.MemberTagEdit) (subscription.MemberTag, error)
	UpdateMemberTag(context.Context, string, string, subscription.MemberTagEdit) (subscription.MemberTag, error)
	DeleteMemberTag(context.Context, string, string) error
	SetMemberTags(context.Context, string, string, []string) (subscription.MemberDetail, error)
	BatchUpdateMemberTags(context.Context, string, subscription.MemberBatchTagsRequest) (subscription.MemberBatchTagsResponse, error)
}

func memberProblem(w http.ResponseWriter, err error) {
	if errors.Is(err, subscription.ErrDedicatedServiceAssigned) {
		fail(w, 409, "member_conflict", "此代理服务使用服务级凭据，已分配给另一位订阅用户。如需共用入口，请新建服务并勾选「使用个人凭据共享入口」。")
		return
	}
	if errors.Is(err, subscription.ErrConflict) || errors.Is(err, auth.ErrConflict) {
		fail(w, 409, "member_conflict", "请刷新后检查用户名、分配版本和资源归属。个人订阅和独享中转线路各自只能分配给一位用户。")
		return
	}
	subscriptionProblem(w, err)
}

func qualifySubscriptionLinks(origin string, path *string, formats map[string]string) {
	if *path == "" {
		return
	}
	prefix := strings.TrimRight(origin, "/")
	*path = prefix + *path
	for format, link := range formats {
		formats[format] = prefix + link
	}
}

func (a *api) registerMembers(routes routeRegistry) {
	workbench := func(w http.ResponseWriter) (memberWorkbenchRepository, bool) {
		repo, ok := a.Nodes.(memberWorkbenchRepository)
		if !ok {
			problem(w, auth.ErrNotFound)
		}
		return repo, ok
	}

	routes.handle("GET /api/v1/members", "listMembers", "admin", 200, nil, subscription.MemberList{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		repo, ok := workbench(w)
		if !ok {
			return
		}
		limit, after, err := subscriptionPage(r, 100, "q", "status", "tags", "tag_mode", "untagged")
		if err != nil {
			memberProblem(w, err)
			return
		}
		q := r.URL.Query()
		if q.Get("limit") == "" {
			limit = 50
		}
		var tagIDs []string
		if rawTags := strings.TrimSpace(q.Get("tags")); rawTags != "" {
			for _, part := range strings.Split(rawTags, ",") {
				if trimmed := strings.TrimSpace(part); trimmed != "" {
					tagIDs = append(tagIDs, trimmed)
				}
			}
		}
		untagged := false
		if rawUntagged := q.Get("untagged"); rawUntagged != "" {
			switch rawUntagged {
			case "true", "1":
				untagged = true
			case "false", "0":
				untagged = false
			default:
				memberProblem(w, subscription.ErrInvalid)
				return
			}
		}
		list, err := repo.Members(r.Context(), s.User.ID, subscription.MemberListQuery{
			Query:    q.Get("q"),
			Status:   q.Get("status"),
			TagIDs:   tagIDs,
			TagMode:  q.Get("tag_mode"),
			Untagged: untagged,
			After:    after,
			Limit:    limit,
		})
		if err != nil {
			memberProblem(w, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 200, list)
	}))

	routes.handle("POST /api/v1/members", "onboardMember", "admin", 201, subscription.MemberOnboardRequest{}, subscription.MemberOnboardResponse{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		var input subscription.MemberOnboardRequest
		if !decode(w, r, &input) {
			return
		}
		repo, ok := workbench(w)
		if !ok {
			return
		}
		origin := a.activeOrigin()
		if input.Subscription != nil && input.Subscription.Activate && !settings.ValidOrigin(origin) {
			subscriptionProblem(w, subscription.ErrConflict)
			return
		}
		resp, err := repo.OnboardMember(r.Context(), s.User.ID, input)
		if err != nil {
			memberProblem(w, err)
			return
		}
		qualifySubscriptionLinks(origin, &resp.URL, resp.FormatURLs)
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 201, resp)
	}))

	routes.handle("GET /api/v1/members/{id}", "getMember", "admin", 200, nil, subscription.MemberDetail{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		repo, ok := workbench(w)
		if !ok {
			return
		}
		detail, err := repo.MemberDetail(r.Context(), s.User.ID, r.PathValue("id"))
		if err != nil {
			memberProblem(w, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 200, detail)
	}))

	routes.handle("PATCH /api/v1/members/{id}", "updateMemberProfile", "admin", 200, subscription.MemberProfileRequest{}, subscription.MemberDetail{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		var in subscription.MemberProfileRequest
		if !decode(w, r, &in) {
			return
		}
		repo, ok := workbench(w)
		if !ok {
			return
		}
		next, err := repo.UpdateMemberProfile(r.Context(), s.User.ID, r.PathValue("id"), in)
		if err != nil {
			memberProblem(w, err)
			return
		}
		writeJSON(w, 200, next)
	}))
	routes.handle("DELETE /api/v1/members/{id}", "deleteDisabledMember", "admin", 204, SubscriptionVersionRequest{}, nil, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		var in SubscriptionVersionRequest
		if !decode(w, r, &in) {
			return
		}
		repo, ok := workbench(w)
		if !ok {
			return
		}
		if err := repo.DeleteDisabledMember(r.Context(), s.User.ID, r.PathValue("id"), in.Version); err != nil {
			memberProblem(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	routes.handle("PUT /api/v1/members/{id}/status", "setMemberStatus", "admin", 200, subscription.MemberStatusRequest{}, subscription.MemberDetail{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		var input subscription.MemberStatusRequest
		if !decode(w, r, &input) {
			return
		}
		repo, ok := workbench(w)
		if !ok {
			return
		}
		if err := a.Auth.SetMemberDisabled(r.Context(), s.User.ID, r.PathValue("id"), input.Version, input.Disabled); err != nil {
			memberProblem(w, err)
			return
		}
		detail, err := repo.MemberDetail(r.Context(), s.User.ID, r.PathValue("id"))
		if err != nil {
			memberProblem(w, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 200, detail)
	}))

	routes.handle("POST /api/v1/members/{id}/subscription", "activateMemberSubscription", "admin", 201, subscription.MemberActivateSubscriptionRequest{}, subscription.MemberOnboardResponse{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		var input subscription.MemberActivateSubscriptionRequest
		if !decode(w, r, &input) {
			return
		}
		origin := a.activeOrigin()
		if !settings.ValidOrigin(origin) {
			subscriptionProblem(w, subscription.ErrConflict)
			return
		}
		repo, ok := workbench(w)
		if !ok {
			return
		}
		resp, err := repo.ActivateMemberSubscription(r.Context(), s.User.ID, r.PathValue("id"), input)
		if err != nil {
			memberProblem(w, err)
			return
		}
		qualifySubscriptionLinks(origin, &resp.URL, resp.FormatURLs)
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 201, resp)
	}))

	routes.handle("POST /api/v1/members/{id}/subscription/lockdown", "lockdownMemberSubscription", "admin", 200, subscription.MemberLockdownRequest{}, subscription.MemberLockdownResponse{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		var input subscription.MemberLockdownRequest
		if !decode(w, r, &input) {
			return
		}
		origin := a.activeOrigin()
		if !settings.ValidOrigin(origin) {
			subscriptionProblem(w, subscription.ErrConflict)
			return
		}
		repo, ok := workbench(w)
		if !ok {
			return
		}
		resp, rotatedCount, err := repo.LockdownMemberSubscription(r.Context(), s.User.ID, r.PathValue("id"), input.Version)
		if err != nil {
			memberProblem(w, err)
			return
		}
		qualifySubscriptionLinks(origin, &resp.URL, resp.FormatURLs)
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 200, subscription.MemberLockdownResponse{
			Member:       resp.Member,
			URL:          resp.URL,
			FormatURLs:   resp.FormatURLs,
			RotatedCount: rotatedCount,
		})
	}))

	routes.handle("POST /api/v1/members/{id}/grants", "addMemberGrant", "admin", 200, subscription.MemberGrantAddRequest{}, subscription.MemberDetail{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		var input subscription.MemberGrantAddRequest
		if !decode(w, r, &input) {
			return
		}
		repo, ok := workbench(w)
		if !ok {
			return
		}
		detail, err := repo.AddMemberGrant(r.Context(), s.User.ID, r.PathValue("id"), input.ServiceRef)
		if err != nil {
			memberProblem(w, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 200, detail)
	}))

	routes.handle("POST /api/v1/members/{id}/grants/{engine_id}/{service_id}/connection", "getMemberGrantLink", "admin", 200, nil, GrantLinkResponse{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		w.Header().Set("Cache-Control", "private, no-store")
		repo, ok := workbench(w)
		if !ok {
			return
		}
		link, err := repo.MemberGrantLink(r.Context(), s.User.ID, r.PathValue("id"), r.PathValue("engine_id"), r.PathValue("service_id"))
		if err != nil {
			subscriptionProblem(w, err)
			return
		}
		writeJSON(w, 200, GrantLinkResponse{URL: link})
	}))

	routes.handle("DELETE /api/v1/members/{id}/grants/{engine_id}/{service_id}", "removeMemberGrant", "admin", 200, nil, subscription.MemberDetail{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		repo, ok := workbench(w)
		if !ok {
			return
		}
		detail, err := repo.RemoveMemberGrant(r.Context(), s.User.ID, r.PathValue("id"), r.PathValue("engine_id"), r.PathValue("service_id"))
		if err != nil {
			memberProblem(w, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 200, detail)
	}))

	routes.handle("GET /api/v1/members/service-candidates", "listMemberServiceCandidates", "operator", 200, nil, SubscriptionServicesResponse{}, a.user("operator", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		limit, after, err := subscriptionPage(r, 20, "q")
		if err != nil {
			memberProblem(w, err)
			return
		}
		repo, ok := workbench(w)
		if !ok {
			return
		}
		items, next, err := repo.SubscriptionCandidates(r.Context(), s.User.ID, after, limit, r.URL.Query().Get("q"))
		if err != nil {
			memberProblem(w, err)
			return
		}
		writeJSON(w, 200, SubscriptionServicesResponse{Items: items, NextCursor: next})
	}))

	routes.handle("PUT /api/v1/members/{id}/subscription", "updateMemberSubscription", "admin", 200, subscription.Edit{}, subscription.MemberDetail{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		var input subscription.Edit
		if !decode(w, r, &input) {
			return
		}
		repo, ok := workbench(w)
		if !ok {
			return
		}
		detail, err := repo.UpdateMemberSubscription(r.Context(), s.User.ID, r.PathValue("id"), input)
		if err != nil {
			memberProblem(w, err)
			return
		}
		writeJSON(w, 200, detail)
	}))

	routes.handle("POST /api/v1/members/{id}/subscription/claim-restored", "claimRestoredMemberSubscription", "admin", 200, SubscriptionVersionRequest{}, subscription.MemberDetail{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		var input SubscriptionVersionRequest
		if !decode(w, r, &input) {
			return
		}
		repo, ok := workbench(w)
		if !ok {
			return
		}
		detail, err := repo.ClaimRestoredMemberSubscription(r.Context(), s.User.ID, r.PathValue("id"), input.Version)
		if err != nil {
			memberProblem(w, err)
			return
		}
		writeJSON(w, 200, detail)
	}))

	routes.handle("DELETE /api/v1/members/{id}/subscription", "deleteMemberSubscription", "admin", 204, SubscriptionVersionRequest{}, nil, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		var input SubscriptionVersionRequest
		if !decode(w, r, &input) {
			return
		}
		repo, ok := workbench(w)
		if !ok {
			return
		}
		if err := repo.DeleteMemberSubscription(r.Context(), s.User.ID, r.PathValue("id"), input.Version); err != nil {
			memberProblem(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	routes.handle("GET /api/v1/members/{id}/subscription/link", "getMemberSubscriptionLink", "admin", 200, nil, subscription.MemberOnboardResponse{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		origin := a.activeOrigin()
		if !settings.ValidOrigin(origin) {
			memberProblem(w, subscription.ErrConflict)
			return
		}
		repo, ok := workbench(w)
		if !ok {
			return
		}
		resp, err := repo.MemberSubscriptionLink(r.Context(), s.User.ID, r.PathValue("id"))
		if err != nil {
			memberProblem(w, err)
			return
		}
		qualifySubscriptionLinks(origin, &resp.URL, resp.FormatURLs)
		writeJSON(w, 200, resp)
	}))

	for _, route := range []struct {
		path, operation string
		revoke          bool
	}{
		{"rotate", "rotateMemberSubscription", false},
		{"revoke", "revokeMemberSubscription", true},
	} {
		routes.handle("POST /api/v1/members/{id}/subscription/"+route.path, route.operation, "admin", 200, SubscriptionVersionRequest{}, subscription.MemberOnboardResponse{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
			var input SubscriptionVersionRequest
			if !decode(w, r, &input) {
				return
			}
			origin := a.activeOrigin()
			if !route.revoke && !settings.ValidOrigin(origin) {
				memberProblem(w, subscription.ErrConflict)
				return
			}
			repo, ok := workbench(w)
			if !ok {
				return
			}
			resp, err := repo.RotateMemberSubscription(r.Context(), s.User.ID, r.PathValue("id"), input.Version, route.revoke)
			if err != nil {
				memberProblem(w, err)
				return
			}
			qualifySubscriptionLinks(origin, &resp.URL, resp.FormatURLs)
			writeJSON(w, 200, resp)
		}))
	}

	routes.handle("GET /api/v1/members/{id}/subscription/access", "listMemberSubscriptionAccess", "admin", 200, nil, SubscriptionAccessResponse{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		repo, ok := workbench(w)
		if !ok {
			return
		}
		items, err := repo.MemberSubscriptionAccess(r.Context(), s.User.ID, r.PathValue("id"))
		if err != nil {
			memberProblem(w, err)
			return
		}
		writeJSON(w, 200, SubscriptionAccessResponse{Items: items})
	}))

	routes.handle("DELETE /api/v1/members/{id}/subscription/access", "clearMemberSubscriptionAccess", "admin", 204, nil, nil, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		repo, ok := workbench(w)
		if !ok {
			return
		}
		if err := repo.ClearMemberSubscriptionAccess(r.Context(), s.User.ID, r.PathValue("id")); err != nil {
			memberProblem(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	routes.handle("POST /api/v1/members/{id}/grants/{engine_id}/{service_id}/rotate", "rotateMemberGrant", "admin", 204, SubscriptionVersionRequest{}, nil, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		var input SubscriptionVersionRequest
		if !decode(w, r, &input) {
			return
		}
		repo, ok := workbench(w)
		if !ok {
			return
		}
		if err := repo.RotateMemberGrant(r.Context(), s.User.ID, r.PathValue("id"), r.PathValue("engine_id"), r.PathValue("service_id"), input.Version); err != nil {
			memberProblem(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	routes.handle("PUT /api/v1/members/{id}/allocation", "updateMemberAllocation", "admin", 200, auth.MemberEdit{}, auth.MemberAllocation{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		var input auth.MemberEdit
		if !decode(w, r, &input) {
			return
		}
		allocation, err := a.Auth.UpdateMemberAllocation(r.Context(), s.User.ID, r.PathValue("id"), input)
		if err != nil {
			memberProblem(w, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 200, allocation)
	}))

	routes.handle("GET /api/v1/member-tags", "listMemberTags", "admin", 200, nil, subscription.MemberTagList{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		repo, ok := workbench(w)
		if !ok {
			return
		}
		list, err := repo.MemberTags(r.Context(), s.User.ID)
		if err != nil {
			memberProblem(w, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 200, list)
	}))

	routes.handle("POST /api/v1/member-tags", "createMemberTag", "admin", 201, subscription.MemberTagEdit{}, subscription.MemberTag{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		var input subscription.MemberTagEdit
		if !decode(w, r, &input) {
			return
		}
		repo, ok := workbench(w)
		if !ok {
			return
		}
		tag, err := repo.CreateMemberTag(r.Context(), s.User.ID, input)
		if err != nil {
			memberProblem(w, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 201, tag)
	}))

	routes.handle("PATCH /api/v1/member-tags/{id}", "updateMemberTag", "admin", 200, subscription.MemberTagEdit{}, subscription.MemberTag{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		var input subscription.MemberTagEdit
		if !decode(w, r, &input) {
			return
		}
		repo, ok := workbench(w)
		if !ok {
			return
		}
		tag, err := repo.UpdateMemberTag(r.Context(), s.User.ID, r.PathValue("id"), input)
		if err != nil {
			memberProblem(w, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 200, tag)
	}))

	routes.handle("DELETE /api/v1/member-tags/{id}", "deleteMemberTag", "admin", 204, nil, nil, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		repo, ok := workbench(w)
		if !ok {
			return
		}
		if err := repo.DeleteMemberTag(r.Context(), s.User.ID, r.PathValue("id")); err != nil {
			memberProblem(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	routes.handle("PUT /api/v1/members/{id}/tags", "setMemberTags", "admin", 200, subscription.MemberTagsUpdateRequest{}, subscription.MemberDetail{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		var input subscription.MemberTagsUpdateRequest
		if !decode(w, r, &input) {
			return
		}
		repo, ok := workbench(w)
		if !ok {
			return
		}
		detail, err := repo.SetMemberTags(r.Context(), s.User.ID, r.PathValue("id"), input.TagIDs)
		if err != nil {
			memberProblem(w, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 200, detail)
	}))

	routes.handle("POST /api/v1/members/batch-tags", "batchUpdateMemberTags", "admin", 200, subscription.MemberBatchTagsRequest{}, subscription.MemberBatchTagsResponse{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		var input subscription.MemberBatchTagsRequest
		if !decode(w, r, &input) {
			return
		}
		repo, ok := workbench(w)
		if !ok {
			return
		}
		res, err := repo.BatchUpdateMemberTags(r.Context(), s.User.ID, input)
		if err != nil {
			memberProblem(w, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 200, res)
	}))
}
