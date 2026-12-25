package storage

import (
	"errors"
	"testing"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/inventory"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestEnrollmentSettingsTransaction(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	agents := auth.NewAgents(s)
	if err := s.SaveCategories(ctx, "admin", inventory.CategoryCatalog{Revision: 1, Items: []inventory.NodeCategory{
		{ID: "existing", Kind: "tag", Name: "Existing"},
	}}); err != nil {
		t.Fatal(err)
	}
	_, before, err := s.AuditLogs(ctx, 10, 0, "all")
	if err != nil {
		t.Fatal(err)
	}
	traffic := v1.DefaultTrafficSettings()
	traffic.QuotaBytes = "1073741824"
	input := auth.EnrollmentOptions{Name: "test", Kind: "nat", Domain: "Edge.Example.com.", Traffic: &traffic}
	tag := auth.EnrollmentCategory{Kind: "tag", ID: "existing"}
	group := auth.EnrollmentCategory{Kind: "group", Name: "Tokyo"}
	for _, items := range [][]auth.EnrollmentCategory{
		nil, {tag, tag}, {group, {Kind: "tag", ID: "missing"}}, {{Kind: "group", ID: "existing"}},
		{{Kind: "tag", ID: "existing", Name: "Rename"}}, {{Kind: "tag", Name: "existing"}},
	} {
		input.Categories = &auth.EnrollmentCategories{Revision: 2, Items: items}
		if e, err := agents.CreateEnrollmentWithOptions(ctx, "admin", input); !errors.Is(err, auth.ErrInvalid) || e.Token != "" {
			t.Fatal("accepted invalid categories", items, err)
		}
	}
	input.Categories = &auth.EnrollmentCategories{Revision: 2, Items: []auth.EnrollmentCategory{group, tag}}
	price, months, expiry := "19.95", 3, "2027-06-15"
	input.Billing = &auth.EnrollmentBilling{Price: &price, Currency: "JPY", PeriodMonths: &months, ExpiresOn: &expiry, TimeZone: "Asia/Tokyo"}
	if e, err := agents.CreateEnrollmentWithOptions(ctx, "admin", input); !errors.Is(err, auth.ErrInvalidEnrollmentBilling) || e.Token != "" {
		t.Fatal("accepted fractional yen", err)
	}
	// Fail after the node, categories, billing and audits have been written.
	input.Billing.Currency = "CNY"
	traffic.ResetDay = 32
	if _, err := agents.CreateEnrollmentWithOptions(ctx, "admin", input); !errors.Is(err, auth.ErrInvalid) {
		t.Fatal("invalid traffic", err)
	}
	if _, count, err := s.AuditLogs(ctx, 10, 0, "all"); err != nil || count != before {
		t.Fatal("rolled back enrollment was audited", count, err)
	}
	if _, count, err := s.Nodes(ctx, 10, 0); err != nil || count != 0 {
		t.Fatal("rolled back node exists", count, err)
	}
	if c, err := s.CategoryCatalog(ctx); err != nil || c.Revision != 2 || len(c.Items) != 1 {
		t.Fatal("rolled back categories persisted", c, err)
	}
	traffic.ResetDay = 15
	created := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := agents.CreateEnrollmentWithOptions(ctx, "admin", input)
			created <- err
		}()
	}
	first, second := <-created, <-created
	if first != nil {
		first, second = second, first
	}
	if first != nil || !errors.Is(second, auth.ErrConflict) {
		t.Fatal("exactly one creation should commit at the same catalog revision", first, second)
	}
	nodes, count, err := s.Nodes(ctx, 10, 0)
	if err != nil || count != 1 || len(nodes) != 1 || nodes[0].Domain != "edge.example.com" ||
		len(nodes[0].Categories) != 2 || nodes[0].Categories[0].Name != group.Name || nodes[0].Categories[0].Shared || nodes[0].Categories[1].ID != tag.ID {
		t.Fatal(nodes, count, err)
	}
	if c, err := s.CategoryCatalog(ctx); err != nil || c.Revision != 3 || len(c.Items) != 2 {
		t.Fatal("catalog should advance once", c, err)
	}
	b := nodes[0].Billing
	if b.Price == nil || *b.Price != price || b.Currency != "CNY" || b.PeriodMonths == nil || *b.PeriodMonths != months ||
		b.ExpiresAt == nil || *b.ExpiresAt != "2027-06-15T14:59:59Z" || b.Revision != 2 {
		t.Fatalf("billing was not saved: %+v", b)
	}
	var audits int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM audit_logs WHERE resource_id=? AND action='node.billing.update'", nodes[0].ID).Scan(&audits); err != nil || audits != 1 {
		t.Fatal("expected a single billing audit", audits, err)
	}
	settings, err := s.TelemetrySettings(ctx, nodes[0].ID)
	if err != nil || settings.TrafficSettings() != traffic || settings.Revision != 2 {
		t.Fatal("traffic was not saved", settings, err)
	}
}
