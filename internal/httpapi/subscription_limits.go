package httpapi

import (
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/subscription"
)

type subscriptionLimit int

const (
	limitSource subscriptionLimit = iota
	limitInvalid
	limitToken
	limitLookup
	limitDownload
	subscriptionLimitCount
)

var subscriptionBursts = [subscriptionLimitCount]int{limitSource: 120, limitInvalid: 12, limitToken: 60, limitLookup: 1800, limitDownload: 600}

type subscriptionLimits struct {
	mu     sync.Mutex
	groups [subscriptionLimitCount]rateBucketGroup
}

// A full group shares bounded overflow buckets. Anonymous clients cannot fill
// the valid-token group or prevent the global counters from being initialized.
func (l *subscriptionLimits) take(kind subscriptionLimit, key string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.groups[kind].take(key, now, subscriptionBursts[kind], subscriptionBursts[kind])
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
