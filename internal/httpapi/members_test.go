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

func TestSubscriptionConsoleRoleBoundaries(t *testing.T) {
	for _, role := range []string{"viewer", "operator"} {
		t.Run(role, func(t *testing.T) {
			f := setup(t, role)
			for _, path := range []string{"/members", "/members/example", "/members/example/subscription/link"} {
				expectStatus(t, f.request("GET", "/api/v1"+path, nil, true), 403)
			}
			expectStatus(t, f.request("POST", "/api/v1/members/example/subscription/rotate", SubscriptionVersionRequest{Version: 1}, true), 403)
			for _, path := range []string{"/subscription-rules", "/subscription-templates"} {
				expectStatus(t, f.request("GET", "/api/v1"+path, nil, true), 200)
			}
			status := 403
			if role == "operator" {
				status = 200
			}
			for _, path := range []string{"/members/service-candidates", "/subscription-recovery"} {
				expectStatus(t, f.request("GET", "/api/v1"+path, nil, true), status)
			}
		})
	}
}
