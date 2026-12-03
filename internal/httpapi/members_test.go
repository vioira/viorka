package httpapi

import (
	"testing"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/subscription"
)

func TestMemberLoginScope(t *testing.T) {
	f := setup(t, "admin")
	input := subscription.MemberOnboardRequest{
		Username:          " ordinary ",
		Password:          "ordinary-password",
		RelayQuota:        auth.QuotaConfig{ResetDay: 9},
		SubscriptionQuota: auth.QuotaConfig{ResetDay: 1},
	}
	expectStatus(t, f.request("POST", "/api/v1/members", map[string]any{
		"username": input.Username, "password": input.Password, "relay_quota": input.RelayQuota,
		"subscription_quota": input.SubscriptionQuota, "subscription_ids": []string{"one", "two"},
	}, true), 400)
	onboarded := decodeResponse[subscription.MemberOnboardResponse](t, f.request("POST", "/api/v1/members", input, true), 201)
	if onboarded.Member.Username != "ordinary" || onboarded.Member.Subscription != nil {
		t.Fatal(onboarded)
	}
	res := f.request("POST", "/api/v1/auth/login", map[string]string{"username": onboarded.Member.Username, "password": input.Password}, false)
	f.session = decodeResponse[auth.Session](t, res, 200)
	f.cookie = res.Cookies()[0]
	if f.session.User.Role != "member" {
		t.Fatal(f.session.User)
	}
	view := decodeResponse[auth.MemberAllocation](t, f.request("GET", "/api/v1/member", nil, true), 200)
	if view.Version != 1 || view.RelayQuota.ResetDay != 9 || view.SubscriptionQuota.ResetDay != 1 || view.Subscription != nil {
		t.Fatal(view)
	}
	for _, route := range []string{"users", "members", "members/" + onboarded.Member.ID, "nodes", "ws", "events", "metrics/events"} {
		expectStatus(t, f.request("GET", "/api/v1/"+route, nil, true), 403)
	}
	expectStatus(t, f.request("POST", "/api/v1/members", input, true), 403)
	expectStatus(t, f.request("GET", "/api/v1/auth/session", nil, true), 200)
	expectStatus(t, f.request("POST", "/api/v1/auth/logout", nil, true), 204)
	expectStatus(t, f.request("GET", "/api/v1/member", nil, true), 401)
}
