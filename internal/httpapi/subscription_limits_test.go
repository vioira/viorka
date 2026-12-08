package httpapi

import (
	"context"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/auth"
)

type admittedTokens struct {
	subscriptionRepository
	hash string
}

func (s admittedTokens) SubscriptionTokenExists(_ context.Context, hash string) (bool, error) {
	return hash == s.hash, nil
}

func TestSubscriptionLimitIsolation(t *testing.T) {
	a := new(api)
	valid := strings.Repeat("a", 64)
	store := admittedTokens{hash: auth.Hash(valid)}
	status := func(ip, token string) int {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = ip + ":2200"
		r.SetPathValue("token", token)
		w := httptest.NewRecorder()
		if !a.allowSubscription(w, r, store) {
			return w.Code
		}
		return 200
	}
	for client := 1; client <= 6; client++ {
		for i := range 125 {
			code := status(fmt.Sprintf("192.0.2.%d", client), strings.Repeat("b", 64))
			if i < 12 && code != 404 || i >= 12 && code != 429 {
				t.Fatal(client, i, code)
			}
		}
	}
	for i := range 61 {
		code := status("192.0.2.20", valid)
		if i < 60 && code != 200 || i == 60 && code != 429 {
			t.Fatal(i, code)
		}
	}
	if status("192.0.2.30", valid) != 429 {
		t.Fatal("token bypassed limit by switching IP")
	}
	for key := range a.subscriptionLimits.groups[limitToken].buckets {
		if strings.Contains(key, valid) {
			t.Fatal("stored raw token")
		}
	}
}

func TestSubscriptionLimitHighCardinality(t *testing.T) {
	var limits subscriptionLimits
	now := time.Now()
	for i := range maxSubscriptionIdentities {
		if !limits.take(limitSource, fmt.Sprint(i), now) {
			t.Fatal("denied source", i)
		}
	}
	for i := range subscriptionBursts[limitSource] {
		if !limits.take(limitSource, "new source", now) {
			t.Fatal("denied overflow source", i)
		}
	}
	if limits.take(limitSource, "new source", now) {
		t.Fatal("unlimited overflow source")
	}
	for _, kind := range []subscriptionLimit{limitLookup, limitInvalid, limitToken, limitDownload} {
		if !limits.take(kind, "new", now) {
			t.Fatal("exhausted unrelated group", kind)
		}
	}
	later := now.Add(time.Minute)
	if !limits.take(limitSource, "new source", later) || len(limits.groups[limitSource].buckets) != 1 {
		t.Fatal("inactive identities were retained or not refilled")
	}
}
