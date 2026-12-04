package gateway

import (
	"context"
	"errors"
	"time"
)

var (
	ErrSingboxCheckOffline = errors.New("agent management session unavailable")
	ErrSingboxCheckBusy    = errors.New("agent busy with a task, probe, or metering check")
)

type singboxMeteringCheck struct {
	ctx     context.Context
	session <-chan struct{}
	result  chan error
}

// CheckSingboxMetering asks the current session to reconnect and waits for a
// different authenticated session to commit its capabilities and send its hello acknowledgment.
func (g *Gateway) CheckSingboxMetering(ctx context.Context, node string) error {
	g.mu.Lock()
	if g.singboxMeteringChecks[node] != nil {
		g.mu.Unlock()
		return ErrSingboxCheckBusy
	}
	wake := g.settingsWake[node]
	if wake == nil || g.closed {
		g.mu.Unlock()
		return ErrSingboxCheckOffline
	}
	check := &singboxMeteringCheck{ctx: ctx, session: wake, result: make(chan error, 1)}
	g.singboxMeteringChecks[node] = check
	select {
	case wake <- struct{}{}:
	default:
	}
	g.mu.Unlock()
	defer func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		if g.singboxMeteringChecks[node] == check {
			delete(g.singboxMeteringChecks, node)
		}
	}()
	select {
	case err := <-check.result:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// The session writer also owns task claims, so it cannot dispatch a new task
// after finding the node idle and deciding to close the management socket.
func (g *Gateway) shouldReconnectForSingbox(node string, session <-chan struct{}, probes *probeWindow) bool {
	g.mu.Lock()
	check := g.singboxMeteringChecks[node]
	g.mu.Unlock()
	if check == nil || check.session != session || check.ctx.Err() != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(check.ctx, 3*time.Second)
	defer cancel()
	busy, err := g.repo.NodeHasUnfinishedTasks(ctx, node)
	if err == nil && (busy || probes.hasPending()) {
		err = ErrSingboxCheckBusy
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if g.singboxMeteringChecks[node] != check || check.ctx.Err() != nil {
		return false
	}
	if err != nil {
		g.finishSingboxMeteringCheckLocked(node, err)
		return false
	}
	return true
}

func (g *Gateway) completeSingboxMeteringCheck(node string, session <-chan struct{}) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if check := g.singboxMeteringChecks[node]; check != nil && check.session != session {
		g.finishSingboxMeteringCheckLocked(node, nil)
	}
}

func (g *Gateway) finishSingboxMeteringCheckLocked(node string, err error) {
	if check := g.singboxMeteringChecks[node]; check != nil {
		delete(g.singboxMeteringChecks, node)
		check.result <- err
	}
}
