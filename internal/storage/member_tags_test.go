package storage

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/subscription"
)

func TestMemberTagsLifecycleAndFiltering(t *testing.T) {
	ctx := t.Context()
	s := testStore(t)
	adminID := "admin"

	// 1. Create tags with semantic tones and verify case-insensitive uniqueness
	tagCore, err := s.CreateMemberTag(ctx, adminID, subscription.MemberTagEdit{Name: "核心团队", Tone: "success"})
	if err != nil || tagCore.Tone != "success" || tagCore.MemberCount != 0 {
		t.Fatalf("create core tag: %+v %v", tagCore, err)
	}
	tagVIP, err := s.CreateMemberTag(ctx, adminID, subscription.MemberTagEdit{Name: "VIP", Tone: "info"})
	if err != nil || tagVIP.Tone != "info" {
		t.Fatalf("create vip tag: %+v %v", tagVIP, err)
	}
	if _, err := s.CreateMemberTag(ctx, adminID, subscription.MemberTagEdit{Name: "vip", Tone: "warning"}); !errors.Is(err, subscription.ErrConflict) {
		t.Fatalf("expected duplicate tag conflict, got %v", err)
	}
	if _, err := s.CreateMemberTag(ctx, adminID, subscription.MemberTagEdit{Name: "bad", Tone: "purple"}); !errors.Is(err, subscription.ErrInvalid) {
		t.Fatalf("expected invalid tone error, got %v", err)
	}

	// 2. Onboard members with and without tags
	alice, err := s.OnboardMember(ctx, adminID, subscription.MemberOnboardRequest{
		Username:          "alice",
		Email:             "alice@example.com",
		SubscriptionQuota: auth.QuotaConfig{ResetDay: 1},
		RelayQuota:        auth.QuotaConfig{ResetDay: 1},
		TagIDs:            []string{tagCore.ID, tagVIP.ID},
	})
	if err != nil || len(alice.Member.Tags) != 2 {
		t.Fatalf("onboard alice with tags: %+v %v", alice.Member.Tags, err)
	}
	bob, err := s.OnboardMember(ctx, adminID, subscription.MemberOnboardRequest{
		Username:          "bob",
		SubscriptionQuota: auth.QuotaConfig{ResetDay: 1},
		RelayQuota:        auth.QuotaConfig{ResetDay: 1},
	})
	if err != nil || len(bob.Member.Tags) != 0 {
		t.Fatalf("onboard bob without tags: %+v %v", bob.Member.Tags, err)
	}

	// 3. Filter by tag_mode=any / all / untagged / keyword matching tag name
	listAny, err := s.Members(ctx, adminID, subscription.MemberListQuery{TagIDs: []string{tagCore.ID}, Limit: 20})
	if err != nil || len(listAny.Items) != 1 || listAny.Items[0].ID != alice.Member.ID {
		t.Fatalf("filter by core tag: %+v %v", listAny, err)
	}
	listUntagged, err := s.Members(ctx, adminID, subscription.MemberListQuery{Untagged: true, Limit: 20})
	if err != nil || len(listUntagged.Items) != 1 || listUntagged.Items[0].ID != bob.Member.ID {
		t.Fatalf("filter untagged: %+v %v", listUntagged, err)
	}
	listByTagName, err := s.Members(ctx, adminID, subscription.MemberListQuery{Query: "核心", Limit: 20})
	if err != nil || len(listByTagName.Items) != 1 || listByTagName.Items[0].ID != alice.Member.ID {
		t.Fatalf("search by tag name: %+v %v", listByTagName, err)
	}

	// 4. Batch add and remove tags
	batchRes, err := s.BatchUpdateMemberTags(ctx, adminID, subscription.MemberBatchTagsRequest{
		MemberIDs: []string{alice.Member.ID, bob.Member.ID},
		AddTagIDs: []string{tagVIP.ID},
	})
	if err != nil || batchRes.UpdatedCount != 2 {
		t.Fatalf("batch add vip: %+v %v", batchRes, err)
	}
	listAllMode, err := s.Members(ctx, adminID, subscription.MemberListQuery{
		TagIDs:  []string{tagCore.ID, tagVIP.ID},
		TagMode: "all",
		Limit:   20,
	})
	if err != nil || len(listAllMode.Items) != 1 || listAllMode.Items[0].ID != alice.Member.ID {
		t.Fatalf("filter tag_mode=all: %+v %v", listAllMode, err)
	}
	listAnyBoth, err := s.Members(ctx, adminID, subscription.MemberListQuery{
		TagIDs:  []string{tagVIP.ID},
		TagMode: "any",
		Limit:   20,
	})
	if err != nil || len(listAnyBoth.Items) != 2 {
		t.Fatalf("filter vip any: %+v %v", listAnyBoth, err)
	}

	// 5. Rename & update tone, check member counts, set tags, delete tag
	updatedTag, err := s.UpdateMemberTag(ctx, adminID, tagVIP.ID, subscription.MemberTagEdit{Name: "年付 VIP", Tone: "warning"})
	if err != nil || updatedTag.Name != "年付 VIP" || updatedTag.Tone != "warning" || updatedTag.MemberCount != 2 {
		t.Fatalf("update tag: %+v %v", updatedTag, err)
	}
	detailBob, err := s.SetMemberTags(ctx, adminID, bob.Member.ID, []string{})
	if err != nil || len(detailBob.Tags) != 0 {
		t.Fatalf("clear bob tags: %+v %v", detailBob.Tags, err)
	}

	// 6. Snapshot validation passes with member tags and bindings present
	snapPath := filepath.Join(t.TempDir(), "snap.db")
	if err := s.Backup(ctx, snapPath); err != nil {
		t.Fatal(err)
	}
	if err := ValidateSnapshot(ctx, snapPath); err != nil {
		t.Fatalf("validate snapshot with member tags: %v", err)
	}

	// 7. Deleting a tag cascades bindings
	if err := s.DeleteMemberTag(ctx, adminID, tagVIP.ID); err != nil {
		t.Fatal(err)
	}
	detailAlice, err := s.MemberDetail(ctx, adminID, alice.Member.ID)
	if err != nil || len(detailAlice.Tags) != 1 || detailAlice.Tags[0].ID != tagCore.ID {
		t.Fatalf("alice tags after delete: %+v %v", detailAlice.Tags, err)
	}
}
