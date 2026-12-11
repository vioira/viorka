package httpapi

import "testing"

func TestTurnstileSettingsAdminAPI(t *testing.T) {
	const path = "/api/v1/settings/turnstile"
	f := setup(t, "admin")
	enableSettings(t, f)
	expectStatus(t, f.request("GET", path, nil, false), 401)
	edit := map[string]any{"revision": 1, "site_key": "test-site", "secret_key": "test-secret"}
	expectStatus(t, f.request("PUT", path, edit, true), 400)
	edit["enabled"] = false
	edit["login_enabled"] = true
	for _, response := range []map[string]any{
		decodeResponse[map[string]any](t, f.request("PUT", path, edit, true), 200),
		decodeResponse[map[string]any](t, f.request("GET", path, nil, true), 200),
	} {
		if len(response) != 5 || response["revision"] != float64(2) || response["enabled"] != false || response["login_enabled"] != true ||
			response["site_key"] != "test-site" || response["secret_configured"] != true {
			t.Fatal("unexpected public settings fields")
		}
	}
	for _, role := range []string{"viewer", "operator"} {
		f := setup(t, role)
		enableSettings(t, f)
		expectStatus(t, f.request("GET", path, nil, true), 403)
		expectStatus(t, f.request("PUT", path, edit, true), 403)
	}
}
