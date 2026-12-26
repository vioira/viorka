package httpapi

import (
	"hash/maphash"
	"time"
)

const maxRateIdentities = 4096

type rateBucket struct {
	at     time.Time
	tokens float64
}

var overflowSeed = maphash.MakeSeed()

type rateBucketGroup struct {
	buckets   map[string]rateBucket
	overflow  [128]rateBucket
	nextSweep time.Time
}

// Callers serialize access. All policies refill to capacity within a minute.
func (group *rateBucketGroup) take(key string, now time.Time, capacity, perMinute int) bool {
	if group.buckets == nil {
		group.buckets = make(map[string]rateBucket)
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
	var overflow *rateBucket
	if !exists && len(group.buckets) >= maxRateIdentities {
		overflow = &group.overflow[maphash.String(overflowSeed, key)%uint64(len(group.overflow))]
		b = *overflow
	}
	burst := float64(capacity)
	if b.at.IsZero() {
		b.tokens = burst
	} else {
		if now.Before(b.at) {
			now = b.at
		}
		b.tokens = min(burst, b.tokens+now.Sub(b.at).Minutes()*float64(perMinute))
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
