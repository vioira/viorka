package httpapi

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/subscription"
)

func trafficMember(t *testing.T, f *fixture) (subscription.MemberOnboardResponse, string) {
	t.Helper()
	req := subscription.MemberOnboardRequest{Username: "traffic-user", SubscriptionQuota: auth.QuotaConfig{LimitBytes: 5, ResetDay: 1}, Subscription: &subscription.MemberOnboardSubscription{Activate: true}}
	created := decodeResponse[subscription.MemberOnboardResponse](t, f.request("POST", "/api/v1/members", req, true), 201)
	link, err := url.Parse(created.URL)
	if err != nil {
		t.Fatal("invalid fixture URL")
	}
	return created, link.Path + "/portal/traffic"
}

func TestMemberTrafficHTTP(t *testing.T) {
	f := setup(t, "admin")
	member, portal := trafficMember(t, f)
	memberPath := "/api/v1/members/" + member.Member.ID
	path := memberPath + "/traffic"
	expectStatus(t, f.request("GET", path, nil, false), 401)
	expectStatus(t, setup(t, "operator").request("GET", path, nil, true), 403)
	expectStatus(t, f.request("GET", "/api/v1/members/missing/traffic", nil, true), 404)
	for _, token := range []string{"invalid", strings.Repeat("b", 64)} {
		expectStatus(t, f.request("GET", "/api/v1/subscription-links/"+token+"/portal/traffic", nil, false), 404)
	}
	db, err := sql.Open("sqlite", f.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	hour := time.Now().UTC().Truncate(24 * time.Hour).Add(-12 * time.Hour)
	if _, err = db.Exec(`UPDATE member_traffic_coverage SET enabled_at_ms=?`, hour.AddDate(0, 0, -40).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`UPDATE user_quotas SET used_bytes=15 WHERE kind='subscription'`); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO member_traffic_hourly VALUES(?,'subscription',?,3,5,7,0,4,1,0,1,?,0)`, member.Member.ID, hour.Unix(), hour.Unix()+20); err != nil {
		t.Fatal(err)
	}
	for _, params := range []string{"", "?kind=subscription&granularity=day&range=30d&tz=UTC", "?granularity=hour&tz=Asia%2FShanghai&date=" + hour.Format(time.DateOnly), "?range=month&month=" + hour.Format("2006-01")} {
		admin := decodeResponse[subscription.MemberTraffic](t, f.request("GET", path+params, nil, true), 200)
		res := f.request("GET", portal+params, nil, false)
		if res.StatusCode != 200 || res.Header.Get("Cache-Control") != "private, no-store" || res.Header.Get("Referrer-Policy") != "no-referrer" {
			t.Fatal("unsafe portal response", res.StatusCode)
		}
		body := read(res)
		for _, secret := range []string{member.Member.Username, member.Member.ID, strings.Split(portal, "/")[4], "token", "node_id", "service_id", "grant_id", "subscription-links", "credential"} {
			if strings.Contains(body, secret) {
				t.Fatal("portal history leaked identifying fields")
			}
		}
		var got subscription.MemberTraffic
		if err = json.Unmarshal([]byte(body), &got); err != nil {
			t.Fatal(err)
		}
		admin.ServerTime = got.ServerTime
		if !reflect.DeepEqual(got, admin) || got.TotalBytes == nil || *got.TotalBytes != "15" || *got.DelayedBytes != "4" {
			t.Fatal("portal history differs from admin")
		}
	}
	for _, query := range []string{"id=other", "member_id=other", "user_id=other", "kind=all", "kind=", "kind=relay&kind=relay", "foo=%zz", "range=30d;id=other", "granularity=hour", "month=2026-01", "date=2026-01-01", "range=7d&month=2000-02", "granularity=hour&date=9999-01-01", "range=month&month=1900-01", "tz=UTC%2B8"} {
		expectStatus(t, f.request("GET", path+"?"+query, nil, true), 400)
		expectStatus(t, f.request("GET", portal+"?"+query, nil, true), 400)
	}
	if accesses, err := f.store.MemberSubscriptionAccess(t.Context(), "user", member.Member.ID); err != nil || len(accesses) != 0 {
		t.Fatal("history counted as a download", len(accesses), err)
	}
	rotated := decodeResponse[subscription.MemberOnboardResponse](t, f.request("POST", memberPath+"/subscription/rotate", SubscriptionVersionRequest{Version: member.Member.Subscription.Version}, true), 200)
	expectStatus(t, f.request("GET", portal, nil, false), 404)
	next, err := url.Parse(rotated.URL)
	if err != nil {
		t.Fatal("invalid rotated URL")
	}
	portal = next.Path + "/portal/traffic"
	fresh := decodeResponse[subscription.MemberTraffic](t, f.request("GET", portal, nil, false), 200)
	if fresh.TotalBytes == nil || *fresh.TotalBytes != "15" {
		t.Fatal("link rotation lost history")
	}
	expectStatus(t, f.request("POST", memberPath+"/subscription/revoke", SubscriptionVersionRequest{Version: rotated.Member.Subscription.Version}, true), 200)
	expectStatus(t, f.request("GET", portal, nil, false), 404)
	expectStatus(t, f.request("GET", path, nil, true), 200)
}

func TestMemberTrafficPortalLimits(t *testing.T) {
	f := setup(t, "admin")
	_, history := trafficMember(t, f)
	a := &api{Dependencies: Dependencies{Nodes: f.store, Origin: f.server.URL}}
	mux := http.NewServeMux()
	a.registerSubscriptions(routeRegistry{mux: mux, doc: newOpenAPI()})
	// Leave exactly one token for the two endpoints. The limiter clamps an
	// earlier clock to its previous timestamp, so slow race builds cannot refill it.
	hash := auth.Hash(strings.Split(history, "/")[4])
	frozen := time.Now().Add(time.Hour)
	for range subscriptionBursts[limitToken] - 1 {
		if !a.subscriptionLimits.take(limitToken, hash, frozen) {
			t.Fatal("failed to prepare token limit")
		}
	}
	request := func(path string) *http.Response {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w.Result()
	}
	expectStatus(t, request(strings.TrimSuffix(history, "/traffic")), 200)
	expectStatus(t, request(history), 429)
}

// The isolated Agent fixtures start with fresh accounts. Compare quota and
// history in one SQLite snapshot while live telemetry may still be arriving.
func assertMeterHistory(t *testing.T, db *sql.DB, member, kind string, directed bool) {
	t.Helper()
	var used, uploaded, up, down, other int64
	err := db.QueryRowContext(t.Context(), `SELECT q.used_bytes,q.upload_bytes,
		COALESCE(sum(h.upload_bytes),0),COALESCE(sum(h.download_bytes),0),COALESCE(sum(h.undirected_bytes),0)
		FROM user_quotas q LEFT JOIN member_traffic_hourly h ON h.user_id=q.user_id AND h.kind=q.kind
		WHERE q.user_id=? AND q.kind=? GROUP BY q.user_id,q.kind,q.used_bytes,q.upload_bytes`, member, kind).Scan(&used, &uploaded, &up, &down, &other)
	if err != nil || used == 0 || uploaded != up || used != up+down+other || (directed && other != 0) || (!directed && used != other) {
		t.Fatalf("%s meter %d (upload %d), hourly up=%d down=%d undirected=%d: %v", kind, used, uploaded, up, down, other, err)
	}
	t.Logf("%s quota and hourly history agree on %d bytes", kind, used)
}
