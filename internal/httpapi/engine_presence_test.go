package httpapi

import "testing"

func TestEnginePresenceRequiresAdmin(t *testing.T) {
	const path = "/api/v1/engines/absent/presence"
	f := setup(t, "viewer")
	expectStatus(t, f.request("GET", path, nil, false), 401)
	expectStatus(t, f.request("GET", path, nil, true), 403)
	admin := setup(t, "admin")
	expectStatus(t, admin.request("GET", path, nil, true), 404)
}
