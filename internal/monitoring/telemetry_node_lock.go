package monitoring

import "sync"

// Entries live only while an operation owns or waits for a node. Never wait for
// a node's I/O while holding the registry mutex.
type telemetryNodeLocks struct {
	mu    sync.Mutex
	nodes map[string]*telemetryNodeLock
}

type telemetryNodeLock struct {
	mu    sync.Mutex
	users int
	idle  chan struct{}
}

func (l *telemetryNodeLocks) lock(id string) func() { return l.acquire(id, true) }

func (l *telemetryNodeLocks) acquire(id string, wait bool) func() {
	l.mu.Lock()
	if l.nodes == nil {
		l.nodes = make(map[string]*telemetryNodeLock)
	}
	entry := l.nodes[id]
	if entry != nil && !wait {
		l.mu.Unlock()
		return nil
	}
	if entry == nil {
		entry = &telemetryNodeLock{idle: make(chan struct{})}
		l.nodes[id] = entry
	}
	entry.users++
	l.mu.Unlock()
	entry.mu.Lock()
	return func() {
		entry.mu.Unlock()
		l.mu.Lock()
		entry.users--
		if entry.users == 0 {
			delete(l.nodes, id)
			close(entry.idle)
		}
		l.mu.Unlock()
	}
}

func (l *telemetryNodeLocks) idle(id string) <-chan struct{} {
	l.mu.Lock()
	defer l.mu.Unlock()
	if entry := l.nodes[id]; entry != nil {
		return entry.idle
	}
	return nil
}
