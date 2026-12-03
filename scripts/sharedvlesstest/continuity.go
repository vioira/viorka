package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

type flowMeasurements struct {
	count   int
	longest time.Duration
	err     error
}

// Keep the original authenticated sockets open throughout. The second probe
// for each inbound always authenticates a fresh connection and echoes data.
func verifyContinuity(ctx context.Context, pid int, clients []int, established []net.Conn, change func() error) error {
	processIdentity := func() (string, error) {
		raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
		if err != nil {
			return "", err
		}
		end := strings.LastIndexByte(string(raw), ')')
		if end < 0 {
			return "", fmt.Errorf("invalid proc stat")
		}
		fields := strings.Fields(string(raw[end+1:]))
		if len(fields) < 20 {
			return "", fmt.Errorf("missing process start time")
		}
		return fields[19], nil
	}
	start, err := processIdentity()
	if err != nil {
		return err
	}
	ctx, stop := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer func() { stop(); wg.Wait() }()
	var lock sync.Mutex
	var phase int
	metrics := make([][2]flowMeasurements, 2*len(clients))
	for i, port := range clients {
		for mode := range 2 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				idx := 2*i + mode
				previous := time.Now()
				for seq := uint64(1); ; seq++ {
					select {
					case <-ctx.Done():
						return
					case <-time.After(12 * time.Millisecond):
					}
					var err error
					if mode == 0 {
						err = exchange(established[i], seq)
					} else {
						conn, e := connect(port, seq)
						err = e
						if conn != nil {
							conn.Close()
						}
					}
					arrived := time.Now()
					lock.Lock()
					m := &metrics[idx][phase]
					m.count++
					m.longest = max(m.longest, arrived.Sub(previous))
					if err != nil {
						m.err = err
					}
					lock.Unlock()
					if err != nil {
						return
					}
					previous = arrived
				}
			}()
		}
	}
	// Fix the tolerance using concurrent traffic at identical load before any
	// change. Include scheduling and full REALITY handshake variance.
	time.Sleep(time.Second)
	lock.Lock()
	var baseline time.Duration
	for i, samples := range metrics {
		if samples[0].err != nil || samples[0].count < 5 {
			lock.Unlock()
			return fmt.Errorf("probe %d baseline incomplete: %v", i, samples[0].err)
		}
		baseline = max(baseline, samples[0].longest)
	}
	limit := max(75*time.Millisecond, 4*baseline)
	fmt.Printf("server pid=%d start_ticks=%s baseline_max=%s threshold=%s\n", pid, start, baseline, limit)
	phase = 1
	lock.Unlock()
	if err := change(); err != nil {
		return err
	}
	time.Sleep(600 * time.Millisecond)
	stop()
	wg.Wait()
	after, err := processIdentity()
	if err != nil {
		return err
	}
	if after != start {
		return fmt.Errorf("server process replaced during operation")
	}
	for i, samples := range metrics {
		m := samples[1]
		fmt.Printf("probe=%d completed=%d longest_gap=%s\n", i, m.count, m.longest)
		if m.err != nil || m.count < 5 || m.longest > limit {
			return fmt.Errorf("probe %d discontinuity: %v", i, m.err)
		}
	}
	return nil
}
