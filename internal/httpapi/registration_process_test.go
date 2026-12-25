package httpapi

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/monitoring"
	v1 "github.com/vioira/viorka/protocol/v1"
)

// Run the same host capability check as the installer. Linux alone does not
// imply that the process has permission or a supervisor to manage engines.
func agentProcessCLI(t *testing.T) (string, bool) {
	t.Helper()
	binary := os.Getenv("VIORKA_TEST_AGENT_BINARY")
	if binary == "" {
		t.Skip("set VIORKA_TEST_AGENT_BINARY to a locally built Agent CLI")
	}
	if !filepath.IsAbs(binary) {
		t.Fatal("Agent binary must be absolute")
	}
	if runtime.GOOS != "linux" {
		return binary, true
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, binary, "version", "--engine-mode").Output()
	if err != nil {
		t.Fatalf("Agent engine mode check: %v", err)
	}
	probeOnly, ok := linuxAgentProbeOnly(strings.TrimSpace(string(out)))
	if !ok {
		t.Fatalf("unexpected Agent engine mode: %q", out)
	}
	return binary, probeOnly
}

func linuxAgentProbeOnly(mode string) (probeOnly, ok bool) {
	switch mode {
	case "probe-only":
		return true, true
	case "managed":
		return false, true
	}
	// Before --engine-mode the CLI printed its version and offered REALITY
	// on the two full Linux platforms even when running without root.
	fields := strings.Fields(mode)
	if len(fields) != 3 || fields[0] != "viorka-agent" {
		return false, false
	}
	if _, err := v1.ParseReleaseVersion(fields[1]); err != nil {
		return false, false
	}
	switch fields[2] {
	case "(linux/amd64)", "(linux/arm64)":
		return false, true
	case "(linux/armv6)", "(linux/armv7)", "(linux/mips)", "(linux/mipsle)", "(linux/mips64)", "(linux/mips64le)":
		return true, true
	}
	return false, false
}

func TestLinuxAgentProbeOnly(t *testing.T) {
	for _, tc := range []struct {
		output        string
		probeOnly, ok bool
	}{
		{"managed", false, true},
		{"probe-only", true, true},
		{"viorka-agent 0.4.3 (linux/amd64)", false, true},
		{"viorka-agent 0.4.3 (linux/arm64)", false, true},
		{"viorka-agent 0.4.3 (linux/armv7)", true, true},
		{"viorka-agent 0.4.3 (linux/mipsle)", true, true},
		{"viorka-agent 0.4.3 (darwin/arm64)", false, false},
		{"viorka-agent invalid (linux/amd64)", false, false},
		{"managed\nprobe-only", false, false},
		{"", false, false},
	} {
		if probeOnly, ok := linuxAgentProbeOnly(tc.output); probeOnly != tc.probeOnly || ok != tc.ok {
			t.Errorf("%q: got probeOnly=%t ok=%t", tc.output, probeOnly, ok)
		}
	}
}

// The node row becomes online before the hello acknowledgment. Wait for
// telemetry negotiation so that absence of a REALITY session is meaningful.
func agentProcessReady(t *testing.T, f *fixture, id string, probeOnly bool) bool {
	t.Helper()
	snapshot, err := f.gate.ReadMetrics(id, monitoring.Cursor{}, false)
	if err != nil {
		t.Fatal(err)
	}
	return snapshot.TelemetryControl != nil && f.gate.ProbeOnline(id) == !probeOnly
}

// Uses the actual separately built Agent CLI over verified TLS and WSS.
func TestRegistrationAgentProcess(t *testing.T) {
	binary, probeOnly := agentProcessCLI(t)
	f := switchPublicOrigin(t, setupConfigured(t, "admin", true))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	token, err := f.agents.CreateRegistrationToken(ctx, "user", auth.RegistrationOptions{
		Name: "process", Kind: "nat", MaxUses: 2, ExpiresInHours: 1,
		Categories: &auth.EnrollmentCategories{Revision: 1, Items: []auth.EnrollmentCategory{
			{Kind: "group", Name: "Batch"}, {Kind: "tag", Name: "Edge"},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"batch-one", "batch-two", "single"} {
		secret, id := token.Token, ""
		if name == "single" {
			traffic := v1.DefaultTrafficSettings()
			traffic.QuotaBytes, traffic.BillingMode, traffic.ResetDay = "107374182400", "outbound", 15
			input := EnrollmentRequest{Name: name, Kind: "nat", Domain: "edge.example.com", Traffic: &traffic}
			enrollment := decodeResponse[auth.Enrollment](t, f.request("POST", "/api/v1/nodes", input, true), 201)
			secret, id = enrollment.Token, enrollment.ID
		}
		dir := t.TempDir()
		ca := filepath.Join(dir, "ca.pem")
		cfg := filepath.Join(dir, "agent.json")
		if err = os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: f.server.Certificate().Raw}), 0600); err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(map[string]any{"probe_only": probeOnly, "panel_url": f.server.URL, "node_name": name, "state_dir": filepath.Join(dir, "state"), "ca_file": ca})
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(cfg, raw, 0600); err != nil {
			t.Fatal(err)
		}
		register := exec.CommandContext(ctx, binary, "register", "--config", cfg, "--token-stdin", "--name", name)
		register.Stdin = strings.NewReader(secret + "\n")
		if output, err := register.CombinedOutput(); err != nil {
			t.Fatalf("register failed: %v: %s", err, output)
		}
		records, _, err := f.agents.RegistrationRecords(ctx, token.ID, 10, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range records {
			if r.Name == name {
				id = r.NodeID
			}
		}
		if id == "" {
			t.Fatal("node missing")
		}
		command := exec.CommandContext(ctx, binary, "run", "--config", cfg)
		command.WaitDelay = 3 * time.Second
		if err = command.Start(); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- command.Wait() }()
		online := false
		deadline := time.NewTimer(15 * time.Second)
		ticker := time.NewTicker(50 * time.Millisecond)
	loop:
		for {
			select {
			case err := <-done:
				deadline.Stop()
				ticker.Stop()
				t.Fatalf("Agent exited: %v", err)
			case <-deadline.C:
				break loop
			case <-ticker.C:
				n, err := f.store.Node(ctx, id)
				if err != nil {
					t.Error(err)
					break loop
				}
				if n.State == "online" && agentProcessReady(t, f, id, probeOnly) {
					if name == "single" {
						result, err := f.store.TelemetrySettingsResult(ctx, id)
						if err != nil {
							t.Error(err)
							break loop
						}
						if result == nil {
							continue
						}
						if len(n.Categories) != 0 || n.Domain != "edge.example.com" || result.State != "applied" || result.AppliedRevision < 2 {
							t.Errorf("initial settings not applied: %q, %+v", n.Domain, result)
						}
					} else if len(n.Categories) != 2 || n.Categories[0].Name != "Batch" || n.Categories[1].Name != "Edge" {
						t.Errorf("%s missing batch categories: %+v", name, n.Categories)
					}
					if probeOnly && (n.EngineCapable == nil || *n.EngineCapable) {
						t.Error("online probe must explicitly lack engine management")
					}
					online = true
					break loop
				}
			}
		}
		deadline.Stop()
		ticker.Stop()
		if online && name == "single" {
			// Exercise the negotiated round trip without contacting a public host.
			q := RealityCheck{NodeID: id, Probe: v1.RealityProbeRequest{Target: "test.localhost:443"}}
			res := f.request("POST", "/api/v1/reality-probe", q, true)
			if probeOnly {
				if reply := decodeResponse[ErrorResponse](t, res, http.StatusServiceUnavailable); reply.Code != "probe_unavailable" {
					t.Errorf("unexpected REALITY response for pure probe: %+v", reply)
				}
			} else {
				result := decodeResponse[v1.RealityProbeResult](t, res, http.StatusOK)
				if !result.Valid(q.Probe) || result.Failure != "address" {
					t.Errorf("unexpected agent probe result: %+v", result)
				}
			}
		}
		command.Process.Kill()
		<-done
		if !online {
			t.Fatal("registered Agent did not establish WSS")
		}
	}
	tokens, _, err := f.agents.RegistrationTokens(ctx, 10, 0)
	if err != nil || len(tokens) != 1 || tokens[0].UsedCount != 2 {
		t.Fatal(tokens, err)
	}
}
