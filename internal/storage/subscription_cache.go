package storage

import (
	"bytes"
	"container/list"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/gob"
	"net/url"
	"sync"

	"github.com/vioira/viorka/internal/subscription"
)

type subscriptionRenderEntry struct {
	key   [32]byte
	value subscription.Rendered
}

type subscriptionRenderCache struct {
	mu      sync.Mutex
	entries map[[32]byte]*list.Element
	order   list.List
	size    int
}

// Hash the exact, ordered, freshly authorized inputs. Gob includes credential
// fields omitted by ClientNode's JSON tags. Request parameters need stable ordering.
func subscriptionRenderKey(tokenHash string, template subscription.Template, port int, nodes []subscription.ClientNode, request subscription.TemplateRequest) ([32]byte, error) {
	params := url.Values{}
	for k, v := range request.Params {
		params.Set(k, v)
	}
	hash := sha256.New()
	err := gob.NewEncoder(hash).Encode(struct {
		TokenHash, TemplateID, Format, UserAgent, Params string
		Version                                          int64
		Port                                             int
		Nodes                                            []subscription.ClientNode
	}{tokenHash, template.ID, template.Format, request.UserAgent, params.Encode(), template.Version, port, nodes})
	var key [32]byte
	hash.Sum(key[:0])
	return key, err
}

func (c *subscriptionRenderCache) get(key [32]byte) (subscription.Rendered, bool) {
	c.mu.Lock()
	e := c.entries[key]
	if e == nil {
		c.mu.Unlock()
		return subscription.Rendered{}, false
	}
	c.order.MoveToFront(e)
	out := e.Value.(subscriptionRenderEntry).value
	c.mu.Unlock()
	out.Body = bytes.Clone(out.Body)
	return out, true
}

func (c *subscriptionRenderCache) put(key [32]byte, value subscription.Rendered) {
	value.Body = bytes.Clone(value.Body)
	value.Profile = subscription.Profile{}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[[32]byte]*list.Element)
	}
	if e := c.entries[key]; e != nil {
		c.order.MoveToFront(e)
		return
	}
	c.entries[key] = c.order.PushFront(subscriptionRenderEntry{key, value})
	c.size += len(value.Body)
	for c.size > 16<<20 || len(c.entries) > 128 {
		old := c.order.Remove(c.order.Back()).(subscriptionRenderEntry)
		c.size -= len(old.value.Body)
		delete(c.entries, old.key)
	}
}

// Decrypted targets and published connections belong to a single read
// transaction. Never attach this context to the Store or a background task.
type exportReadCacheKey struct{}
type exportReadCache struct {
	candidates  map[string]*candidateEngine
	meters      map[string]map[subscription.ServiceRef]dedicatedMeter
	tx          *sql.Tx
	owner       string
	targets     map[string]engineTarget
	connections map[string]*engineConnectionSet
	exportable  map[string]bool
	engines     map[subscriptionEngineKey]*subscriptionEngine
	recovery    map[string]sql.NullString
}

func withExportReads(ctx context.Context, tx *sql.Tx, owner string) context.Context {
	return context.WithValue(ctx, exportReadCacheKey{}, &exportReadCache{
		tx: tx, owner: owner, meters: make(map[string]map[subscription.ServiceRef]dedicatedMeter),
		targets:     make(map[string]engineTarget),
		connections: make(map[string]*engineConnectionSet),
		exportable:  make(map[string]bool),
		engines:     make(map[subscriptionEngineKey]*subscriptionEngine),
		recovery:    make(map[string]sql.NullString),
	})
}

func cachedExportReads(ctx context.Context, q engineQuery) *exportReadCache {
	cache, _ := ctx.Value(exportReadCacheKey{}).(*exportReadCache)
	if cache != nil && q == cache.tx {
		return cache
	}
	return nil
}
