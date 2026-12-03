package httpapi

import (
	"testing"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/subscription"
)

func TestPasswordlessMemberCreation(t *testing.T) {
	f := setup(t, "admin")
	input := subscription.MemberOnboardRequest{
		Username:          " ordinary ",
		RelayQuota:        auth.QuotaConfig{ResetDay: 9},
		SubscriptionQuota: auth.QuotaConfig{ResetDay: 1},
	}
	expectStatus(t, f.request("POST", "/api/v1/members", map[string]any{
		"username": input.Username, "password": "ordinary-password", "relay_quota": input.RelayQuota,
		"subscription_quota": input.SubscriptionQuota,
	}, true), 400)
	onboarded := decodeResponse[subscription.MemberOnboardResponse](t, f.request("POST", "/api/v1/members", input, true), 201)
	if onboarded.Member.Username != "ordinary" || onboarded.Member.Subscription != nil {
		t.Fatal(onboarded)
	}
	expectStatus(t, f.request("POST", "/api/v1/auth/login", map[string]string{"username": onboarded.Member.Username, "password": "ordinary-password"}, false), 401)
	expectStatus(t, f.request("GET", "/api/v1/member", nil, true), 404)
}
