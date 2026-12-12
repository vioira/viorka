package storage

import (
	"cmp"
	"context"
	"database/sql"
	"net"
	"slices"
	"strconv"
	"strings"

	"github.com/vioira/viorka/internal/proxy"
)

func relaySearch(r proxy.RelaySummary, keyword string) bool {
	if keyword == "" {
		return true
	}
	endpoint := func(p proxy.Endpoint) string {
		if p.Host == "" || p.Port == 0 {
			return "未填写"
		}
		return net.JoinHostPort(p.Host, strconv.Itoa(p.Port))
	}
	return strings.Contains(strings.ToLower(strings.Join([]string{r.Draft.Name, r.EntryName, r.Draft.LandingName, endpoint(r.Draft.Public), endpoint(r.Draft.Dial), r.ID}, " ")), keyword)
}

func (s *Store) RelayRoutes(ctx context.Context, actor string, q proxy.RelayListQuery) (proxy.RelayList, error) {
	out := proxy.RelayList{Items: []proxy.RelaySummary{}, Entries: []proxy.RelayOption{}, Landings: []proxy.RelayOption{}}
	engine, service, _ := strings.Cut(q.Landing, "/")
	if q.Offset < 0 || q.Limit < 1 || q.Limit > 50 || !validSubscriptionSearch(q.Search) ||
		!slices.Contains([]string{"", "available", "pending", "attention"}, q.Status) ||
		!slices.Contains([]string{"", "attention", "name"}, q.Sort) ||
		q.Landing != "" && (!proxy.ValidID(engine) || !proxy.ValidID(service)) {
		return out, proxy.ErrInvalid
	}
	tx, err := s.reader().BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	entries, landings := map[string]bool{}, map[string]bool{}
	search := strings.ToLower(strings.TrimSpace(q.Search))
	err = s.summaryReader(tx, actor).visitScope(ctx, q, func(r proxy.RelaySummary) {
		scoped := q.LandingEngine != "" || q.Service != ""
		role := r.Role(q.LandingEngine, q.Service)
		if scoped && role == "" {
			return
		}
		if !entries[r.EntryNode] {
			entries[r.EntryNode] = true
			out.Entries = append(out.Entries, proxy.RelayOption{Value: r.EntryNode, Label: cmp.Or(r.EntryName, r.EntryNode)})
		}
		for _, p := range []*proxy.RelayPathSummary{r.ServingPath, r.Published, &r.Draft} {
			if p == nil || r.CleanupOnly {
				continue
			}
			key := p.LandingEngineID + "/" + p.LandingServiceID
			if !landings[key] {
				landings[key] = true
				out.Landings = append(out.Landings, proxy.RelayOption{Value: key, Label: cmp.Or(p.LandingName, p.LandingServiceID)})
			}
		}
		available := r.Available() && (!scoped || role == "serving")
		pending := r.Pending() || scoped && role != "serving"
		out.Counts.All++
		if available {
			out.Counts.Available++
		}
		if pending {
			out.Counts.Pending++
		}
		if r.Attention() {
			out.Counts.Attention++
		}
		if q.EntryNode != "" && q.EntryNode != r.EntryNode {
			return
		}
		if q.Landing != "" {
			selected := r.Role(engine, service)
			if selected == "" {
				return
			}
			available = available && selected == "serving"
			pending = pending || selected != "serving"
		}
		if q.Status == "available" && !available || q.Status == "pending" && !pending || q.Status == "attention" && !r.Attention() || !relaySearch(r, search) {
			return
		}
		out.Items = append(out.Items, r)
	})
	if err != nil {
		return proxy.RelayList{}, err
	}
	if err = tx.Commit(); err != nil {
		return proxy.RelayList{}, err
	}
	// The same Chinese collation and bytewise ID tiebreak apply on both DBs.
	compareNames := relayNameOrder()
	slices.SortFunc(out.Items, func(a, b proxy.RelaySummary) int {
		if q.Sort != "name" {
			if c := cmp.Compare(a.Priority(), b.Priority()); c != 0 {
				return c
			}
		}
		if c := compareNames(a.Draft.Name, b.Draft.Name); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	out.Total = len(out.Items)
	start := min(q.Offset, out.Total)
	out.Items = slices.Clone(out.Items[start : start+min(q.Limit, out.Total-start)])
	return out, nil
}
