package alerts

import (
	"strconv"
	"testing"
)

func TestRuleExclusions(t *testing.T) {
	r := Rule{Enabled: true, ExcludeNodes: []string{"spare"}, ExcludeCategories: []string{"maintenance"}}
	if !r.Applies("new") || r.Applies("spare") || r.Applies("other", "maintenance") {
		t.Fatal("all-node scope must include future nodes except excluded nodes and memberships")
	}
	r.Categories = []string{"edge", "production"}
	if !r.Applies("new", "production") || r.Applies("new") || r.Applies("spare", "edge", "production") ||
		r.Applies("new", "edge", "maintenance") || r.Applies("new", "maintenance", "production") {
		t.Fatal("exclusions must take precedence over every match, regardless of membership order")
	}
	changed := r
	changed.ExcludeNodes = nil
	if r.SameCondition(changed) {
		t.Fatal("node exclusion was ignored")
	}
	changed = r
	changed.ExcludeCategories = nil
	if r.SameCondition(changed) {
		t.Fatal("category exclusion was ignored")
	}
}

func TestRuleAndSamplingScopeValidation(t *testing.T) {
	ids := func(n int) []string {
		values := make([]string, n)
		for i := range values {
			values[i] = strconv.Itoa(i)
		}
		return values
	}
	for _, tc := range []struct {
		name  string
		scope SamplingRule
		valid bool
	}{
		{"legacy", SamplingRule{}, true},
		{"all except", SamplingRule{ExcludeNodes: ids(512), ExcludeCategories: ids(64)}, true},
		{"categories except", SamplingRule{Categories: []string{"edge"}, ExcludeNodes: ids(1), ExcludeCategories: ids(1)}, true},
		{"explicit and excluded nodes", SamplingRule{Nodes: ids(1), ExcludeNodes: ids(1)}, false},
		{"explicit and excluded categories", SamplingRule{Nodes: ids(1), ExcludeCategories: ids(1)}, false},
		{"too many nodes", SamplingRule{ExcludeNodes: ids(513)}, false},
		{"too many categories", SamplingRule{ExcludeCategories: ids(65)}, false},
		{"unsafe node", SamplingRule{ExcludeNodes: []string{"bad/id"}}, false},
		{"empty category", SamplingRule{ExcludeCategories: []string{""}}, false},
		{"duplicate node", SamplingRule{ExcludeNodes: []string{"one", "one"}}, false},
		{"duplicate category", SamplingRule{ExcludeCategories: []string{"tag", "tag"}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			draft := tc.scope
			draft.Metric, draft.WindowMinutes = "cpu", 1
			q := SamplingCheck{Rule: &draft}
			cfg := Defaults()
			r := &cfg.Rules[0]
			r.Nodes, r.Categories = append([]string{}, draft.Nodes...), draft.Categories
			r.ExcludeNodes, r.ExcludeCategories = draft.ExcludeNodes, draft.ExcludeCategories
			if (cfg.Validate() == nil) != tc.valid || (q.Validate() == nil) != tc.valid {
				t.Fatalf("want valid=%v, config=%v, sampling=%v", tc.valid, cfg.Validate(), q.Validate())
			}
		})
	}
}
