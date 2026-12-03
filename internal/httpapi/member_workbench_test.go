package httpapi

import (
	"net/url"
	"testing"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/subscription"
)

func TestMemberWorkbenchLifecycle(t *testing.T) {
	f := setup(t, "admin")

	// 1. Onboard member without activating subscription first
	onboardIdle := subscription.MemberOnboardRequest{
		Username:          "emma",
		Email:             "emma@example.com",
		SubscriptionQuota: auth.QuotaConfig{LimitBytes: 100_000_000_000, ResetDay: 1},
		RelayQuota:        auth.QuotaConfig{ResetDay: 1},
	}
	resIdle := decodeResponse[subscription.MemberOnboardResponse](t, f.request("POST", "/api/v1/members", onboardIdle, true), 201)
	if resIdle.Member.Username != "emma" || resIdle.Member.Subscription != nil || resIdle.Member.Category != "inactive" || resIdle.URL != "" {
		t.Fatalf("unexpected idle onboard: %+v", resIdle)
	}

	// 2. Activate personal subscription in-place
	activated := decodeResponse[subscription.MemberOnboardResponse](t, f.request("POST", "/api/v1/members/"+resIdle.Member.ID+"/subscription", subscription.MemberActivateSubscriptionRequest{}, true), 201)
	if activated.Member.Subscription == nil || activated.URL == "" || len(activated.FormatURLs) == 0 {
		t.Fatalf("expected activated subscription and format urls: %+v", activated)
	}

	// 3. Onboard second member with immediate activation
	onboardActive := subscription.MemberOnboardRequest{
		Username:          "alice",
		Email:             "alice@example.com",
		SubscriptionQuota: auth.QuotaConfig{LimitBytes: 200_000_000_000, ResetDay: 5},
		RelayQuota:        auth.QuotaConfig{ResetDay: 5},
		Subscription:      &subscription.MemberOnboardSubscription{Activate: true},
	}
	resActive := decodeResponse[subscription.MemberOnboardResponse](t, f.request("POST", "/api/v1/members", onboardActive, true), 201)
	if resActive.Member.Subscription == nil || resActive.URL == "" || resActive.Member.Category != "healthy" {
		t.Fatalf("unexpected active onboard: %+v", resActive)
	}
	portalPath := func(rawURL string) string {
		t.Helper()
		link, err := url.Parse(rawURL)
		if err != nil {
			t.Fatal(err)
		}
		return link.Path + "/portal"
	}

	// 4. List members and verify counts & filters
	listAll := decodeResponse[subscription.MemberList](t, f.request("GET", "/api/v1/members", nil, true), 200)
	if listAll.Counts.All != 2 || listAll.Counts.Healthy != 2 || len(listAll.Items) != 2 {
		t.Fatalf("unexpected member list: %+v", listAll)
	}
	listSearch := decodeResponse[subscription.MemberList](t, f.request("GET", "/api/v1/members?q=alice", nil, true), 200)
	if len(listSearch.Items) != 1 || listSearch.Items[0].Username != "alice" {
		t.Fatalf("unexpected search list: %+v", listSearch)
	}
	firstPage := decodeResponse[subscription.MemberList](t, f.request("GET", "/api/v1/members?limit=1", nil, true), 200)
	lastPage := decodeResponse[subscription.MemberList](t, f.request("GET", "/api/v1/members?limit=1&after="+firstPage.NextCursor, nil, true), 200)
	if len(firstPage.Items) != 1 || len(lastPage.Items) != 1 || firstPage.Items[0].ID == lastPage.Items[0].ID || lastPage.NextCursor != "" || lastPage.Counts.All != 2 {
		t.Fatalf("unexpected member pages: %+v and %+v", firstPage, lastPage)
	}

	// 5. Disable member and verify status & re-enable
	expectStatus(t, f.request("DELETE", "/api/v1/users/"+resActive.Member.ID, nil, true), 404)
	disabled := decodeResponse[subscription.MemberDetail](t, f.request("PUT", "/api/v1/members/"+resActive.Member.ID+"/status", subscription.MemberStatusRequest{
		Version:  resActive.Member.Version,
		Disabled: true,
	}, true), 200)
	if !disabled.Disabled || disabled.Category != "inactive" || disabled.Version != resActive.Member.Version+1 {
		t.Fatalf("expected disabled member: %+v", disabled)
	}
	expectStatus(t, f.request("GET", portalPath(resActive.URL), nil, false), 404)
	enabled := decodeResponse[subscription.MemberDetail](t, f.request("PUT", "/api/v1/members/"+resActive.Member.ID+"/status", subscription.MemberStatusRequest{
		Version:  disabled.Version,
		Disabled: false,
	}, true), 200)
	if enabled.Disabled || enabled.Category != "healthy" {
		t.Fatalf("expected re-enabled member: %+v", enabled)
	}

	// 6. Emergency lockdown rotates token atomically
	lockdown := decodeResponse[subscription.MemberLockdownResponse](t, f.request("POST", "/api/v1/members/"+resActive.Member.ID+"/subscription/lockdown", subscription.MemberLockdownRequest{
		Version: enabled.Subscription.Version,
	}, true), 200)
	if lockdown.URL == "" || lockdown.URL == resActive.URL || len(lockdown.FormatURLs) == 0 {
		t.Fatalf("expected rotated lockdown url: old=%q new=%q", resActive.URL, lockdown.URL)
	}

	// 7. Each link authorizes its own portal. No admin session is needed.
	expectStatus(t, f.request("GET", portalPath(resActive.URL), nil, false), 404)
	portal := decodeResponse[auth.MemberPortal](t, f.request("GET", portalPath(lockdown.URL), nil, false), 200)
	if portal.Username != "alice" || portal.SubscriptionQuota.ResetDay != 5 || portal.Subscription == nil ||
		portal.Subscription.URL != lockdown.URL || len(portal.Subscription.FormatURLs) == 0 {
		t.Fatalf("expected member portal with updated url & format_urls: %+v", portal.Subscription)
	}
	other := decodeResponse[auth.MemberPortal](t, f.request("GET", portalPath(activated.URL), nil, true), 200)
	if other.Username != "emma" || other.SubscriptionQuota.LimitBytes != onboardIdle.SubscriptionQuota.LimitBytes {
		t.Fatal("portal did not use the link's member")
	}
	expectStatus(t, f.request("GET", portalPath(lockdown.URL)+"?member_id="+resIdle.Member.ID, nil, false), 400)
	expectStatus(t, f.request("GET", "/api/v1/members", nil, false), 401)
}

func TestProxyServiceGrantsEndpointValidation(t *testing.T) {
	f := setup(t, "admin")
	expectStatus(t, f.request("GET", "/api/v1/proxy/services/missing-engine/missing-svc/grants", nil, true), 404)
	_ = proxy.ServiceGrants{}
}

func TestMemberTagsHTTPFlow(t *testing.T) {
	f := setup(t, "admin")

	// 1. Create tags
	tagA := decodeResponse[subscription.MemberTag](t, f.request("POST", "/api/v1/member-tags", subscription.MemberTagEdit{
		Name: "核心团队",
		Tone: "success",
	}, true), 201)
	tagB := decodeResponse[subscription.MemberTag](t, f.request("POST", "/api/v1/member-tags", subscription.MemberTagEdit{
		Name: "待续费",
		Tone: "warning",
	}, true), 201)
	expectStatus(t, f.request("POST", "/api/v1/member-tags", subscription.MemberTagEdit{
		Name: "核心团队",
		Tone: "info",
	}, true), 409)
	expectStatus(t, f.request("POST", "/api/v1/member-tags", subscription.MemberTagEdit{
		Name: "bad-tone",
		Tone: "magenta",
	}, true), 400)

	// 2. Onboard members with and without tags
	m1 := decodeResponse[subscription.MemberOnboardResponse](t, f.request("POST", "/api/v1/members", subscription.MemberOnboardRequest{
		Username:          "tag-alice",
		SubscriptionQuota: auth.QuotaConfig{ResetDay: 1},
		RelayQuota:        auth.QuotaConfig{ResetDay: 1},
		TagIDs:            []string{tagA.ID},
	}, true), 201)
	if len(m1.Member.Tags) != 1 || m1.Member.Tags[0].ID != tagA.ID {
		t.Fatalf("expected tag on onboarded member: %+v", m1.Member.Tags)
	}
	m2 := decodeResponse[subscription.MemberOnboardResponse](t, f.request("POST", "/api/v1/members", subscription.MemberOnboardRequest{
		Username:          "tag-bob",
		SubscriptionQuota: auth.QuotaConfig{ResetDay: 1},
		RelayQuota:        auth.QuotaConfig{ResetDay: 1},
	}, true), 201)

	// 3. Batch add tagB to both, then query by tags / tag_mode / untagged / keyword
	batchRes := decodeResponse[subscription.MemberBatchTagsResponse](t, f.request("POST", "/api/v1/members/batch-tags", subscription.MemberBatchTagsRequest{
		MemberIDs: []string{m1.Member.ID, m2.Member.ID},
		AddTagIDs: []string{tagB.ID},
	}, true), 200)
	if batchRes.UpdatedCount != 2 {
		t.Fatalf("unexpected batch updated count: %+v", batchRes)
	}
	allMode := decodeResponse[subscription.MemberList](t, f.request("GET", "/api/v1/members?tags="+tagA.ID+","+tagB.ID+"&tag_mode=all", nil, true), 200)
	if len(allMode.Items) != 1 || allMode.Items[0].ID != m1.Member.ID {
		t.Fatalf("unexpected all-mode filter result: %+v", allMode)
	}
	anyMode := decodeResponse[subscription.MemberList](t, f.request("GET", "/api/v1/members?tags="+tagA.ID+","+tagB.ID+"&tag_mode=any", nil, true), 200)
	if len(anyMode.Items) != 2 {
		t.Fatalf("unexpected any-mode filter result: %+v", anyMode)
	}
	expectStatus(t, f.request("GET", "/api/v1/members?tags="+tagA.ID+"&untagged=true", nil, true), 400)

	// 4. Replace tags on m2 to empty, verify untagged filter
	updatedM2 := decodeResponse[subscription.MemberDetail](t, f.request("PUT", "/api/v1/members/"+m2.Member.ID+"/tags", subscription.MemberTagsUpdateRequest{
		TagIDs: []string{},
	}, true), 200)
	if len(updatedM2.Tags) != 0 {
		t.Fatalf("expected empty tags on m2: %+v", updatedM2.Tags)
	}
	untagged := decodeResponse[subscription.MemberList](t, f.request("GET", "/api/v1/members?untagged=true", nil, true), 200)
	if len(untagged.Items) != 1 || untagged.Items[0].ID != m2.Member.ID {
		t.Fatalf("unexpected untagged result: %+v", untagged)
	}

	// 5. Update tag, list tags, delete tag
	renamed := decodeResponse[subscription.MemberTag](t, f.request("PATCH", "/api/v1/member-tags/"+tagA.ID, subscription.MemberTagEdit{
		Name: "核心研发",
		Tone: "info",
	}, true), 200)
	if renamed.Name != "核心研发" || renamed.Tone != "info" || renamed.MemberCount != 1 {
		t.Fatalf("unexpected renamed tag: %+v", renamed)
	}
	tagList := decodeResponse[subscription.MemberTagList](t, f.request("GET", "/api/v1/member-tags", nil, true), 200)
	if len(tagList.Items) != 2 {
		t.Fatalf("unexpected tag list: %+v", tagList)
	}
	expectStatus(t, f.request("DELETE", "/api/v1/member-tags/"+tagB.ID, nil, true), 204)
	expectStatus(t, f.request("DELETE", "/api/v1/member-tags/"+tagB.ID, nil, true), 404)
}
