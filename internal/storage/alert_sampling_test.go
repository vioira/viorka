package storage

import (
	"testing"

	"github.com/vioira/viorka/internal/alerts"
	"github.com/vioira/viorka/internal/inventory"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestAlertSamplingPreview(t *testing.T) {
	s, ctx := testStore(t), t.Context()
	if err := s.InitSettings(ctx, "https://panel.test"); err != nil {
		t.Fatal(err)
	}
	metricNode(t, s, "a")
	metricNode(t, s, "b")
	c := v1.DefaultTelemetrySettings()
	c.HttpReportSeconds = 180
	if _, err := s.SaveTelemetrySettings(ctx, "admin", "b", c); err != nil {
		t.Fatal(err)
	}
	catalog, err := s.CategoryCatalog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	catalog.Items = append(catalog.Items, inventory.NodeCategory{ID: "edge", Kind: "tag", Name: "边缘"})
	if err = s.SaveCategories(ctx, "admin", catalog); err != nil {
		t.Fatal(err)
	}
	catalog, err = s.CategoryCatalog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.AssignCategories(ctx, "admin", inventory.CategoryAssignment{Revision: catalog.Revision, Nodes: []string{"b"}, Action: "add", Category: "edge"}); err != nil {
		t.Fatal(err)
	}

	draft := &alerts.SamplingRule{Metric: "disk", WindowMinutes: 1}
	q := alerts.SamplingCheck{Rule: draft}
	check := func(offset, total int, id string, sec int) alerts.SamplingPage {
		t.Helper()
		got, err := s.CheckAlertSampling(ctx, q, offset, 1)
		if err != nil || got.Total != total || got.Items == nil || len(got.Items) != min(1, max(0, total-offset)) {
			t.Fatalf("%+v %v", got, err)
		}
		if len(got.Items) > 0 && (got.Items[0].NodeID != id || got.Items[0].NodeName != id || got.Items[0].IntervalSeconds != sec) {
			t.Fatal(got)
		}
		return got
	}
	check(0, 2, "a", 60)
	check(1, 2, "b", 180)
	check(2, 2, "", 0)
	draft.ExcludeNodes = []string{"a"}
	check(0, 1, "b", 180)
	draft.ExcludeCategories = []string{"edge"}
	check(0, 0, "", 0)
	draft.ExcludeNodes, draft.ExcludeCategories = nil, nil
	draft.WindowMinutes = 2
	check(0, 1, "b", 180)
	draft.Nodes = []string{"a"}
	check(0, 0, "", 0)
	draft.Nodes = nil
	draft.Categories = []string{"edge"}
	check(0, 1, "b", 180)
	draft.ExcludeNodes = []string{"b"}
	check(0, 0, "", 0)
	draft.ExcludeNodes = nil
	draft.Metric = "cpu"
	check(0, 0, "", 0)

	v, err := s.AlertSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	r := alerts.Rule{ID: "cpu", Name: "CPU", Metric: "cpu", Mode: "all", WindowMinutes: 1, Enabled: true, Threshold: 80, Template: "default", Nodes: []string{}, Categories: []string{"edge"}, Channels: []string{}}
	disabled, other := r, r
	disabled.ID, disabled.Enabled = "disabled", false
	other.ID, other.Nodes, other.Categories = "other", []string{"a"}, nil
	excluded, excludedTag := r, r
	excluded.ID, excluded.ExcludeNodes = "excluded", []string{"b"}
	excludedTag.ID, excludedTag.Categories, excludedTag.ExcludeCategories = "excluded-tag", nil, []string{"edge"}
	v.Config.Rules = append(v.Config.Rules, r, disabled, other, excluded, excludedTag)
	if err = s.SaveAlertSettings(ctx, "admin", alerts.Edit{Config: v.Config}); err != nil {
		t.Fatal(err)
	}
	q = alerts.SamplingCheck{Node: &alerts.SamplingNode{ID: "b", CollectionSeconds: 60, HTTPReportSeconds: 180, WSSReportSeconds: 5}}
	if risk := check(0, 1, "b", 60).Items[0]; risk.RuleID != "cpu" || risk.RuleName != "CPU" || risk.SuggestedMinutes != 2 {
		t.Fatal(risk)
	}
	q.Node.CollectionSeconds = 30
	check(0, 0, "", 0)
	if got, err := s.TelemetrySettings(ctx, "b"); err != nil || got.Revision != 2 || got.CollectionSeconds != 30 {
		t.Fatal(got, err)
	}
}
