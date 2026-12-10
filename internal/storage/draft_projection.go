package storage

import (
	"encoding/binary"
	"sync"
)

// Retain only derived counts. Content keys cover legacy rows and a restored
// snapshot with the same entity ID and revision but different configuration.
type draftProjectionCache[V any] struct {
	mu    sync.RWMutex
	slots map[uint16]draftProjectionEntry[V]
}

type draftProjectionEntry[V any] struct {
	key   [32]byte
	value V
}

func (c *draftProjectionCache[V]) get(key [32]byte) (V, bool) {
	slot := binary.BigEndian.Uint16(key[:2]) & 4095
	c.mu.RLock()
	entry, ok := c.slots[slot]
	c.mu.RUnlock()
	return entry.value, ok && entry.key == key
}

func (c *draftProjectionCache[V]) put(key [32]byte, value V) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.slots == nil {
		c.slots = make(map[uint16]draftProjectionEntry[V])
	}
	slot := binary.BigEndian.Uint16(key[:2]) & 4095
	c.slots[slot] = draftProjectionEntry[V]{key, value}
}
