package httpapi

import (
	"errors"
	"hash/maphash"
	"net/http"
	"sync"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/subscription"
)

type subscriptionBucket struct {
	at     time.Time
	tokens float64
}

type subscriptionLimit int

const (
	limitSource subscriptionLimit = iota
	limitInvalid
	limitToken
	limitLookup
	limitDownload
	subscriptionLimitCount
)
const maxSubscriptionIdentities = 4096

var subscriptionBursts = [subscriptionLimitCount]int{limitSource: 120, limitInvalid: 12, limitToken: 60, limitLookup: 1800, limitDownload: 600}
var overflowSeed = maphash.MakeSeed()

type subscriptionBucketGroup struct {
	buckets   map[string]subscriptionBucket
	overflow  [128]subscriptionBucket
	nextSweep time.Time
}

type subscriptionLimits struct {
	mu     sync.Mutex
	groups [subscriptionLimitCount]subscriptionBucketGroup
}

// A full group shares bounded overflow buckets. Anonymous clients cannot fill
// the valid-token group or prevent the global counters from being initialized.
func (l *subscriptionLimits) take(kind subscriptionLimit, key string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	group := &l.groups[kind]
	if group.buckets == nil {
		group.buckets = make(map[string]subscriptionBucket)
	}
	if !now.Before(group.nextSweep) {
		for k, b := range group.buckets {
			if now.Sub(b.at) >= time.Minute {
				delete(group.buckets, k)
			}
		}
		group.nextSweep = now.Add(time.Minute)
	}
	b, exists := group.buckets[key]
	var overflow *subscriptionBucket
	if !exists && len(group.buckets) >= maxSubscriptionIdentities {
		overflow = &group.overflow[maphash.String(overflowSeed, key)%uint64(len(group.overflow))]
		b = *overflow
	}
	burst := float64(subscriptionBursts[kind])
	if b.at.IsZero() {
		b.tokens = burst
	} else {
		if now.Before(b.at) {
			now = b.at
		}
		b.tokens = min(burst, b.tokens+now.Sub(b.at).Minutes()*burst)
	}
	b.at = now
	allowed := b.tokens >= 1
	if allowed {
		b.tokens--
	}
	if overflow != nil {
		*overflow = b
	} else {
		group.buckets[key] = b
	}
	return allowed
}

func (a *api) takeSubscription(w http.ResponseWriter, kind subscriptionLimit, key string) bool {
	if a.subscriptionLimits.take(kind, key, time.Now()) {
		return true
	}
	w.Header().Set("Retry-After", "60")
	fail(w, 429, "subscription_rate_limited", "请求过于频繁，请稍后重试。")
	return false
}

func (a *api) publicSubscriptionProblem(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, subscription.ErrNotFound) && !a.takeSubscription(w, limitInvalid, a.requestIP(r)) {
		return
	}
	subscriptionProblem(w, err)
}

func (a *api) allowSubscription(w http.ResponseWriter, r *http.Request, repo subscriptionRepository) bool {
	ip := a.requestIP(r)
	if !a.takeSubscription(w, limitSource, ip) || !a.takeSubscription(w, limitLookup, "") {
		return false
	}
	token := r.PathValue("token")
	var hash string
	valid := false
	if subscription.ValidToken(token) {
		hash = auth.Hash(token)
		var err error
		valid, err = repo.SubscriptionTokenExists(r.Context(), hash)
		if err != nil {
			problem(w, err)
			return false
		}
	}
	if !valid {
		a.publicSubscriptionProblem(w, r, subscription.ErrNotFound)
		return false
	}
	return a.takeSubscription(w, limitToken, hash) && a.takeSubscription(w, limitDownload, "")
}
