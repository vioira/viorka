package httpapi

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/inventory"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestEnrollmentInitialSettings(t *testing.T) {
	f := setup(t, "admin")
	const path = "/api/v1/nodes"
	catalog := inventory.CategoryCatalog{Revision: 1, Items: []inventory.NodeCategory{
		{ID: "region", Kind: "group", Name: "Tokyo"},
		{ID: "shared", Kind: "tag", Name: "Public", Shared: true},
	}}
	expectStatus(t, f.request("PUT", "/api/v1/node-categories", catalog, true), 204)
	traffic := v1.TelemetryTrafficSettings{Interfaces: "eth0,eth1", ResetDay: 31, ResetHour: 5, ResetMinute: 30, Timezone: "Asia/Tokyo", BillingMode: "outbound", QuotaBytes: "9007199254740993"}
	price, months, expiry := "900719925474099.17", 12, "2028-02-29"
	req := EnrollmentRequest{
		Name: " edge ", Kind: "nat", Domain: "EDGE.Example.com.", Traffic: &traffic,
		Billing: &auth.EnrollmentBilling{Price: &price, Currency: "USD", PeriodMonths: &months, ExpiresOn: &expiry, TimeZone: "Asia/Shanghai"},
		Categories: &auth.EnrollmentCategories{Revision: 2, Items: []auth.EnrollmentCategory{
			{Kind: "group", ID: "region"}, {Kind: "tag", ID: "shared"}, {Kind: "tag", Name: "Private"},
		}},
	}
	expectStatus(t, f.request("POST", path, req, false), 401)
	expectStatus(t, setup(t, "operator").request("POST", path, req, true), 403)
	res := f.request("POST", path, req, true)
	if res.Header.Get("Cache-Control") != "no-store" {
		t.Error("enrollment response can be cached")
	}
	e := decodeResponse[auth.Enrollment](t, res, 201)
	if len(e.Token) != 64 || e.ID == "" {
		t.Fatal("missing credentials")
	}
	read := func(state string) {
		t.Helper()
		n := decodeResponse[inventory.Node](t, f.request("GET", path+"/"+e.ID, nil, true), 200)
		if n.Name != "edge" || n.Kind != "nat" || n.Domain != "edge.example.com" || n.State != state ||
			len(n.Categories) != 3 || n.Categories[0] != catalog.Items[0] || n.Categories[2] != catalog.Items[1] ||
			n.Categories[1].Name != "Private" || n.Categories[1].Shared {
			t.Fatalf("unexpected node: %+v", n.NodeMetadata)
		}
		b := n.Billing
		if b.Revision != 2 || b.Price == nil || *b.Price != price || b.Currency != "USD" ||
			b.PeriodMonths == nil || *b.PeriodMonths != months || b.ExpiresAt == nil || *b.ExpiresAt != "2028-02-29T15:59:59Z" {
			t.Fatalf("unexpected rental billing: %+v", b)
		}
		settings := decodeResponse[TelemetrySettingsResponse](t, f.request("GET", path+"/"+e.ID+"/telemetry-settings", nil, true), 200)
		if settings.TrafficSettings() != traffic || settings.Status.State != "pending" || settings.Revision != 2 {
			t.Fatalf("unexpected desired settings: %+v", settings)
		}
	}
	read("pending")
	conflict := decodeResponse[ErrorResponse](t, f.request("POST", path, req, true), 409)
	if conflict.Code != "category_conflict" {
		t.Fatal(conflict)
	}
	key, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	register := auth.RegisterRequest{Token: e.Token, PublicKey: base64.StdEncoding.EncodeToString(key), ProtocolVersion: "1.0", Name: "other"}
	bound := decodeResponse[EnrollResponse](t, f.request("POST", "/api/v1/agents/register", register, false), 201)
	if bound.NodeID != e.ID {
		t.Fatal("registration did not bind the pending node")
	}
	read("offline")
}

func TestEnrollmentPriceAndExpiryAreIndependent(t *testing.T) {
	f := setup(t, "admin")
	create := func(billing map[string]any) inventory.Node {
		t.Helper()
		req := map[string]any{"name": "rental", "kind": "vps", "billing": billing}
		e := decodeResponse[auth.Enrollment](t, f.request("POST", "/api/v1/nodes", req, true), 201)
		return decodeResponse[inventory.Node](t, f.request("GET", "/api/v1/nodes/"+e.ID, nil, true), 200)
	}
	fee := create(map[string]any{"price": "0", "currency": "JPY", "period_months": 3})
	if b := fee.Billing; b.Price == nil || *b.Price != "0" || b.Currency != "JPY" || b.PeriodMonths == nil || *b.PeriodMonths != 3 || b.ExpiresAt != nil {
		t.Fatalf("unexpected price-only billing: %+v", b)
	}
	date := create(map[string]any{"expires_on": "2026-11-01", "time_zone": "America/New_York"})
	if b := date.Billing; b.Price != nil || b.Currency != "" || b.PeriodMonths != nil || b.ExpiresAt == nil || *b.ExpiresAt != "2026-11-02T04:59:59Z" {
		t.Fatalf("unexpected expiry-only billing: %+v", b)
	}
	// The stored initial revision can be edited immediately via node settings.
	update := map[string]any{"billing": map[string]any{"expected_revision": date.Billing.Revision, "price": "12.50", "currency": "EUR", "period_months": 6, "keep_expiry": true}}
	path := "/api/v1/nodes/" + date.ID + "/settings"
	saved := decodeResponse[inventory.NodeSettingsResult](t, f.request("PATCH", path, update, true), 200)
	if b := saved.Billing; b == nil || b.Price == nil || *b.Price != "12.5" || b.ExpiresAt == nil || *b.ExpiresAt != *date.Billing.ExpiresAt {
		t.Fatalf("could not update the fee while retaining expiry: %+v", b)
	}
	expectStatus(t, f.request("PATCH", path, update, true), 409)
}

func TestEnrollmentValidationAndDefaults(t *testing.T) {
	f := setup(t, "admin")
	const path = "/api/v1/nodes"
	for _, billing := range []map[string]any{
		{}, {"price": "12"}, {"currency": "CNY"}, {"period_months": 3}, {"time_zone": "UTC"},
		{"price": "0.1", "currency": "JPY", "period_months": 1},
		{"price": "1", "currency": "USD", "period_months": 2},
		{"price": "92233720368547758.08", "currency": "USD", "period_months": 1},
		{"expires_on": "2027-02-29", "time_zone": "UTC"}, {"expires_on": "2028-02-29"},
		{"expires_on": "2028-02-29", "time_zone": "Bad/Zone"},
	} {
		req := map[string]any{"name": "billing", "kind": "vps", "billing": billing}
		err := decodeResponse[ErrorResponse](t, f.request("POST", path, req, true), 400)
		if err.Code != "invalid_billing" {
			t.Fatalf("unexpected billing error for %v: %+v", billing, err)
		}
	}
	for _, extra := range []map[string]any{
		{"domain": "https://example.com"}, {"domain": "127.0.0.1"}, {"domain": "node.example:443"},
		{"billing": map[string]any{"price": 1.25, "currency": "EUR", "period_months": 1}},
		{"billing": map[string]any{"price": "1", "currency": "EUR", "period_months": 1, "expected_revision": 1}},
		{"billing": map[string]any{"price": "1", "currency": "EUR", "period_months": 1, "keep_expiry": true}},
		{"billing": map[string]any{"expires_at": "2028-03-01T00:00:00Z"}},
		{"traffic": nil}, {"traffic": map[string]any{"reset_day": 1, "timezone": "UTC", "billing_mode": "both", "quota_bytes": "0"}},
		{"traffic": map[string]any{"interfaces": "", "reset_day": 1, "reset_hour": 0, "reset_minute": 0, "timezone": "UTC", "billing_mode": "both", "quota_bytes": "0", "unknown": true}},
		{"categories": map[string]any{"revision": 1, "items": []any{map[string]any{"kind": "group", "name": "bad", "shared": true}}}},
		{"categories": auth.EnrollmentCategories{Revision: 1, Items: []auth.EnrollmentCategory{{Kind: "group", Name: "one"}, {Kind: "group", Name: "two"}}}},
		{"categories": auth.EnrollmentCategories{Revision: 1, Items: []auth.EnrollmentCategory{{Kind: "tag", Name: "new"}, {Kind: "tag", Name: "NEW"}}}},
	} {
		extra["name"], extra["kind"] = "node", "vps"
		expectStatus(t, f.request("POST", path, extra, true), 400)
	}
	for _, change := range []func(*v1.TelemetryTrafficSettings){
		func(v *v1.TelemetryTrafficSettings) { v.ResetDay = 32 },
		func(v *v1.TelemetryTrafficSettings) { v.Interfaces = "eth0,eth0" },
		func(v *v1.TelemetryTrafficSettings) { v.Timezone = "Unknown/City" },
		func(v *v1.TelemetryTrafficSettings) { v.QuotaBytes = "9223372036854775808" },
	} {
		traffic := v1.DefaultTrafficSettings()
		change(&traffic)
		expectStatus(t, f.request("POST", path, EnrollmentRequest{Name: "node", Kind: "vps", Traffic: &traffic}, true), 400)
	}
	expectStatus(t, f.request("POST", path, EnrollmentRequest{Name: strings.Repeat("x", 128<<10), Kind: "nat"}, true), 413)
	e := decodeResponse[auth.Enrollment](t, f.request("POST", path, EnrollmentRequest{Name: "minimal", Kind: "vps"}, true), 201)
	list := decodeResponse[NodesResponse](t, f.request("GET", path, nil, true), 200)
	if list.Total != 1 || list.Items[0].ID != e.ID || list.Items[0].Domain != "" || len(list.Items[0].Categories) != 0 {
		t.Fatal("unexpected nodes after invalid requests", list)
	}
	if b := list.Items[0].Billing; b != (inventory.Billing{Revision: 1}) {
		t.Fatalf("default billing changed: %+v", b)
	}
	settings, err := f.store.TelemetrySettings(t.Context(), e.ID)
	if err != nil || settings.Traffic != nil || settings.Revision != 1 {
		t.Fatal("default telemetry changed", settings, err)
	}
}
