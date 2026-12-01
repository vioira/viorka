package httpapi

import (
	"testing"

	"github.com/vioira/viorka/internal/auth"
)

func TestMemberLoginScope(t *testing.T) {
	f := setup(t, "admin")
	input := auth.MemberCreate{Username: " ordinary ", Password: "ordinary-password", AllocationInput: auth.AllocationInput{
		RelayQuota: auth.QuotaConfig{ResetDay: 9}, SubscriptionQuota: auth.QuotaConfig{ResetDay: 1},
	}}
	account := decodeResponse[auth.Account](t, f.request("POST", "/api/v1/users", input, true), 201)
	if account.Username != "ordinary" || account.Role != "member" {
		t.Fatal(account)
	}
	res := f.request("POST", "/api/v1/auth/login", map[string]string{"username": account.Username, "password": input.Password}, false)
	f.session = decodeResponse[auth.Session](t, res, 200)
	f.cookie = res.Cookies()[0]
	if f.session.User.Role != "member" {
		t.Fatal(f.session.User)
	}
	view := decodeResponse[auth.MemberAllocation](t, f.request("GET", "/api/v1/member", nil, true), 200)
	if view.Version != 1 || view.RelayQuota.ResetDay != 9 || view.SubscriptionQuota.ResetDay != 1 {
		t.Fatal(view)
	}
	for _, route := range []string{"users", "users/" + account.ID + "/allocation", "nodes", "subscriptions", "ws", "events", "metrics/events"} {
		expectStatus(t, f.request("GET", "/api/v1/"+route, nil, true), 403)
	}
	expectStatus(t, f.request("POST", "/api/v1/users", input, true), 403)
	expectStatus(t, f.request("GET", "/api/v1/auth/session", nil, true), 200)
	expectStatus(t, f.request("POST", "/api/v1/auth/logout", nil, true), 204)
	expectStatus(t, f.request("GET", "/api/v1/member", nil, true), 401)
}
