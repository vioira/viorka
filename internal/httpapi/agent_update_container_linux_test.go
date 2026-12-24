package httpapi

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/agentupdate"
	v1 "github.com/vioira/viorka/protocol/v1"
)

// Run only via scripts/test_container_update.sh. The release host resolves to
// loopback in a disposable network namespace with no external interfaces.
func TestContainerAgentProcessUpdate(t *testing.T) {
	if os.Getenv("VIORKA_DISPOSABLE_CONTAINER_TEST") != "yes" {
		t.Skip("requires the isolated signed Agent fixture")
	}
	const dir = "/root/.viorka-agent"
	const binary = dir + "/viorka-agent"
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		t.Fatal("expected an empty Agent installation")
	}
	addrs, err := net.LookupHost("github.com")
	if err != nil || len(addrs) != 1 || addrs[0] != "127.0.0.1" {
		t.Fatal("isolated release fixture missing")
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	load := func(path string) []byte {
		t.Helper()
		b, err := os.ReadFile(path)
		must(err)
		return b
	}
	f := setupConfigured(t, "admin", true)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	enroll, err := f.agents.CreateEnrollment(ctx, "user", "container-update", "nat")
	must(err)
	must(os.Mkdir(dir, 0700))
	must(os.WriteFile(binary, load("/fixture/agent"), 0700))
	must(os.WriteFile(dir+"/ca.pem", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: f.server.Certificate().Raw}), 0600))
	cfg, err := json.Marshal(map[string]any{"panel_url": f.server.URL, "node_name": "container-update", "state_dir": dir + "/state", "ca_file": dir + "/ca.pem", "probe_only": true})
	must(err)
	must(os.WriteFile(dir+"/agent.json", cfg, 0600))
	run := func(input, name string, args ...string) {
		t.Helper()
		cmd := exec.CommandContext(ctx, name, args...)
		cmd.Stdin = strings.NewReader(input)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s %v: %v: %s", name, args, err, out)
		}
	}
	run(enroll.Token+"\n", binary, "register", "--config", dir+"/agent.json", "--token-stdin")
	identity := load(dir + "/state/identity.json")
	run("", "/bin/sh", "/fixture/install.sh", "service")
	path := "/api/v1/nodes/" + enroll.ID + "/agent-update"
	waitFor := func(id string) agentupdate.AgentUpdateStatus {
		t.Helper()
		var s agentupdate.AgentUpdateStatus
		for deadline := time.Now().Add(35 * time.Second); time.Now().Before(deadline); {
			s, err = f.store.AgentUpdateStatus(ctx, enroll.ID)
			must(err)
			if s.Online && s.Capable && s.DeliveryCapable && s.ActiveTask == "" && (id == "" || s.Recent != nil && s.Recent.ID == id) {
				return s
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("timeout waiting for signed update %q: %+v, recent %+v", id, s, s.Recent)
		return s
	}
	current := waitFor("").Current
	key, err := x509.ParsePKCS8PrivateKey(load("/fixture/signing.der"))
	must(err)
	asset := "viorka-agent-linux-" + runtime.GOARCH
	mux := http.NewServeMux()
	listener, err := net.Listen("tcp4", "127.0.0.1:443")
	must(err)
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	defer server.Close()
	go func() {
		if err := server.ServeTLS(listener, "/fixture/trust/release.crt", "/fixture/release.key"); err != http.ErrServerClosed {
			t.Errorf("release fixture: %v", err)
		}
	}()
	next := load("/fixture/99.1.0")
	later := load("/fixture/99.3.0")
	// This signed fixture passes the CLI probes, then exits before readiness.
	broken := fmt.Appendf(nil, `#!/bin/sh
case "$1" in
    version) echo 'viorka-agent 99.2.0 (linux/%s)' ;;
    update-supervisor) echo container.update.v1 ;;
    config-check) exit 0 ;;
    *) exit 42 ;;
esac
`, runtime.GOARCH)
	for _, tc := range []struct {
		version     string
		data        []byte
		automatic   bool
		code, stage string
	}{
		{"v99.0.1", next, false, "update_failed", "verify_signature"},
		{"v99.0.2", next, false, "update_failed", "verify_digest"},
		{"v99.1.0", next, true, "", ""},
		{"v99.2.0", broken, false, "update_rolled_back", "activate"},
		{"v99.3.0", later, false, "", ""},
	} {
		target := v1.AgentUpdate{Version: tc.version, SHA256: fmt.Sprintf("%x", sha256.Sum256(tc.data))}
		sig := ed25519.Sign(key.(ed25519.PrivateKey), fmt.Appendf(nil, "%s\n%s\n%s\n", target.Version, asset, target.SHA256))
		if tc.stage == "verify_signature" {
			sig[0] ^= 1
		}
		base := "/vioira/viorka-agent/releases/download/" + target.Version + "/" + asset
		mux.HandleFunc(base+".sig", func(w http.ResponseWriter, r *http.Request) { w.Write(sig) })
		mux.HandleFunc(base, func(w http.ResponseWriter, r *http.Request) {
			if tc.stage == "verify_digest" {
				w.Write([]byte("corrupt"))
				return
			}
			w.Write(tc.data)
		})
		must(f.store.SaveAgentReleases(ctx, map[string]v1.AgentUpdate{runtime.GOARCH: target}))
		before := load(dir + "/.agent-ready")
		var id string
		if tc.automatic {
			expectStatus(t, f.request("PUT", path, map[string]bool{"auto_update": true}, true), http.StatusOK)
			node, err := f.store.ScheduleAgentUpdate(ctx, "")
			must(err)
			s, err := f.store.AgentUpdateStatus(ctx, enroll.ID)
			must(err)
			if node != enroll.ID || !s.Auto || s.ActiveTask == "" {
				t.Fatal("automatic update was not scheduled")
			}
			id = s.ActiveTask
		} else {
			id = decodeResponse[TaskResponse](t, f.request("POST", path, target, true), http.StatusAccepted).ID
		}
		s := waitFor(id)
		want := "failed"
		if tc.code == "" {
			want = "succeeded"
			current = strings.TrimPrefix(tc.version, "v")
		}
		recent := s.Recent
		if s.Current != current || recent.State != want || recent.ErrorCode != tc.code || recent.Version != tc.version ||
			tc.stage != "" && (recent.Diagnostic == nil || recent.Diagnostic.Stage != tc.stage) {
			t.Fatalf("%s: current %s, result %+v, diagnostic %+v", tc.version, s.Current, recent, recent.Diagnostic)
		}
		if unchanged := bytes.Equal(before, load(dir+"/.agent-ready")); unchanged != (tc.code == "update_failed") {
			t.Fatalf("unexpected worker replacement for %s", tc.version)
		}
		if tc.code == "update_rolled_back" {
			if !bytes.Equal(load(binary), next) {
				t.Fatal("rollback did not restore the previous executable")
			}
			if node, err := f.store.ScheduleAgentUpdate(ctx, ""); err != nil || node != "" {
				t.Fatalf("automatic retry after rollback: %q, %v", node, err)
			}
		}
		t.Logf("%s: %s, running %s", tc.version, strings.TrimSpace(want+" "+tc.code+" "+tc.stage), s.Current)
	}
	if !bytes.Equal(load(binary), later) || !bytes.Equal(load(binary+".previous"), next) {
		t.Fatal("manual update after rollback did not preserve the last healthy version")
	}
	if !bytes.Equal(load(dir+"/state/identity.json"), identity) {
		t.Fatal("updates changed the node identity")
	}
	run("", binary, "container-service", "stop")
}
