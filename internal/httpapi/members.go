package httpapi

import (
	"errors"
	"net/http"
	"strings"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/settings"
	"github.com/vioira/viorka/internal/subscription"
)

func memberProblem(w http.ResponseWriter, err error) {
	if errors.Is(err, subscription.ErrConflict) || errors.Is(err, auth.ErrConflict) {
		fail(w, 409, "member_conflict", "请刷新后检查用户名、分配版本和资源归属。订阅须使用独享的直连服务，中转隧道只能分配给一位用户。")
		return
	}
	subscriptionProblem(w, err)
}

func (a *api) registerMembers(routes routeRegistry) {
	routes.handle("POST /api/v1/users", "createMember", "admin", 201, auth.MemberCreate{}, auth.Account{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		var input auth.MemberCreate
		if !decode(w, r, &input) {
			return
		}
		account, err := a.Auth.CreateMember(r.Context(), s.User.ID, input)
		if err != nil {
			memberProblem(w, err)
			return
		}
		writeJSON(w, 201, account)
	}))
	routes.handle("PUT /api/v1/users/{id}/allocation", "updateMemberAllocation", "admin", 200, auth.MemberEdit{}, auth.MemberAllocation{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		var input auth.MemberEdit
		if !decode(w, r, &input) {
			return
		}
		allocation, err := a.Auth.UpdateMemberAllocation(r.Context(), s.User.ID, r.PathValue("id"), input)
		if err != nil {
			memberProblem(w, err)
			return
		}
		writeJSON(w, 200, allocation)
	}))
	routes.handle("GET /api/v1/users/{id}/allocation", "getMemberAllocation", "admin", 200, nil, auth.MemberAllocation{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		allocation, err := a.Auth.MemberAllocation(r.Context(), s.User.ID, r.PathValue("id"))
		if err != nil {
			memberProblem(w, err)
			return
		}
		writeJSON(w, 200, allocation)
	}))
	routes.handle("GET /api/v1/member", "getMyAllocation", "member", 200, nil, auth.MemberAllocation{}, a.user("member", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		allocation, err := a.Auth.MemberAllocation(r.Context(), s.User.ID, s.User.ID)
		if err != nil {
			memberProblem(w, err)
			return
		}
		origin := a.activeOrigin()
		for i := range allocation.Subscriptions {
			link := &allocation.Subscriptions[i]
			if link.URL != "" {
				if !settings.ValidOrigin(origin) {
					memberProblem(w, auth.ErrConflict)
					return
				}
				link.URL = strings.TrimRight(origin, "/") + link.URL
			}
		}
		writeJSON(w, 200, allocation)
	}))
}
