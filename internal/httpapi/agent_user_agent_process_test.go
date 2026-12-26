package httpapi

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/settings"
)

// Exercise the real CLI and TLS stack. Only use a local, separately built
// binary. Nothing from the header, private state or token goes into test logs.
func TestAgentUserAgentProcess(t *testing.T) {
	runAgentUserAgentProcess(t, false)
}

func TestLegacyAgentUserAgentProcess(t *testing.T) {
	legacy := os.Getenv("VIORKA_TEST_LEGACY_AGENT_BINARY")
	if legacy == "" {
		t.Skip("set VIORKA_TEST_LEGACY_AGENT_BINARY to an older local Agent")
	}
	t.Setenv("VIORKA_TEST_AGENT_BINARY", legacy)
	runAgentUserAgentProcess(t, true)
}

func runAgentUserAgentProcess(t *testing.T, legacy bool) {
	t.Helper()
	binary, probeOnly := agentProcessCLI(t)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	f := setupConfigured(t, "admin", true)
	enableSettings(t, f)
	const a, b = "fixture-ua-first (Node/1)", "fixture-ua-second"
	type attempt struct{ path, header string }
	var mu sync.Mutex
	var attempts []attempt
	handler := f.server.Config.Handler
	f.server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/v1/agents/") {
			mu.Lock()
			attempts = append(attempts, attempt{strings.TrimPrefix(r.URL.Path, "/api/v1/agents/"), r.UserAgent()})
			mu.Unlock()
		}
		handler.ServeHTTP(w, r)
	})
	seen := func(path, header string) int {
		mu.Lock()
		defer mu.Unlock()
		n := 0
		for _, x := range attempts {
			if x.path == path && (header == x.header || header == "" && x.header != a && x.header != b) {
				n++
			}
		}
		return n
	}
	safe := func(raw []byte) bool {
		return !bytes.Contains(raw, []byte("fixture-ua-")) && !bytes.Contains(raw, []byte(hex.EncodeToString([]byte("fixture-ua-"))))
	}
	register := func(name, header string) (string, string) {
		t.Helper()
		enroll, err := f.agents.CreateEnrollment(ctx, "user", name, "nat")
		if err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		cfg, ca := filepath.Join(dir, "agent.json"), filepath.Join(dir, "ca.pem")
		if err = os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: f.server.Certificate().Raw}), 0600); err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(map[string]any{"panel_url": f.server.URL, "node_name": name, "probe_only": probeOnly, "state_dir": filepath.Join(dir, "state"), "ca_file": ca})
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(cfg, data, 0600); err != nil {
			t.Fatal(err)
		}
		input := enroll.Token
		if header != "" {
			input += "." + hex.EncodeToString([]byte(header))
		}
		command := exec.CommandContext(ctx, binary, "register", "--config", cfg, "--token-stdin", "--name", name)
		command.Stdin = strings.NewReader(input + "\n")
		if raw, err := command.CombinedOutput(); err != nil || !safe(raw) || bytes.Contains(raw, []byte(enroll.Token)) {
			t.Fatal("registration failed or leaked private input", err)
		}
		return cfg, enroll.ID
	}
	run := func(cfg string) func() {
		t.Helper()
		process, stop := context.WithCancel(ctx)
		var output bytes.Buffer
		cmd := exec.CommandContext(process, binary, "run", "--config", cfg)
		cmd.WaitDelay = 3 * time.Second
		cmd.Stdout, cmd.Stderr = &output, &output
		if err := cmd.Start(); err != nil {
			stop()
			t.Fatal(err)
		}
		finish := sync.OnceFunc(func() {
			stop()
			_ = cmd.Wait()
			if !safe(output.Bytes()) {
				t.Error("sensitive value logged")
			}
		})
		t.Cleanup(finish)
		return finish
	}
	wait := func(step string, ready func(settings.AgentUserAgentStats) bool) {
		t.Helper()
		service := settings.New(f.store)
		for end := time.Now().Add(30 * time.Second); ; time.Sleep(75 * time.Millisecond) {
			conf, err := service.AgentUserAgentConfig(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if ready(conf.Stats) {
				return
			}
			if time.Now().After(end) {
				t.Fatalf("%s timeout, current %d secondary %d unmatched %d unseen %d failed %d", step, conf.Stats.Current, conf.Stats.Secondary, conf.Stats.Mismatch, conf.Stats.Unseen, conf.Stats.Failed)
			}
		}
	}
	cfg, id := register("existing", "")
	stop := run(cfg)
	wait("initial handshake", func(settings.AgentUserAgentStats) bool {
		return agentProcessReady(t, f, id, probeOnly) && seen("ws", "") != 0
	})
	editAgentHeader(t, f, 1, "configure", "", a)
	if legacy {
		wait("legacy observation", func(s settings.AgentUserAgentStats) bool {
			return s.Unsupported == 1 && s.Mismatch == 1 && agentProcessReady(t, f, id, probeOnly)
		})
		stop()
		return
	}
	current := func(s settings.AgentUserAgentStats) bool {
		return s.Total == 1 && s.Current == 1 && len(s.Attention) == 0 && agentProcessReady(t, f, id, probeOnly)
	}
	wait("existing Agent received UA over WSS", func(s settings.AgentUserAgentStats) bool { return seen("ws", a) > 0 && current(s) })
	editAgentHeader(t, f, 2, "mode", "enforce", "")
	editAgentHeader(t, f, 3, "prepare", "", b)
	if seen("ws", b) != 0 {
		t.Fatal("premature header switch")
	}
	editAgentHeader(t, f, 4, "activate", "", "")
	wait("activated new UA", func(s settings.AgentUserAgentStats) bool { return seen("ws", b) > 0 && current(s) })
	editAgentHeader(t, f, 5, "retire", "", "")
	stop()
	before := seen("ws", b)
	stop = run(cfg)
	wait("persisted UA after restart", func(s settings.AgentUserAgentStats) bool { return seen("ws", b) > before && current(s) })
	next, node := register("enforced", b)
	stopNew := run(next)
	wait("new registration under enforcement", func(s settings.AgentUserAgentStats) bool {
		return s.Total == 2 && s.Current == 2 && len(s.Attention) == 0 && agentProcessReady(t, f, node, probeOnly)
	})
	for _, path := range []string{"register", "challenge", "session", "ws"} {
		if seen(path, b) == 0 {
			t.Fatal("missing enforced request", path)
		}
	}
	previous := seen("ws", "")
	editAgentHeader(t, f, 6, "mode", "off", "")
	wait("transport defaults restored", func(s settings.AgentUserAgentStats) bool {
		return seen("ws", "") >= previous+2 && agentProcessReady(t, f, id, probeOnly) && agentProcessReady(t, f, node, probeOnly)
	})
	stopNew()
	stop()
}
