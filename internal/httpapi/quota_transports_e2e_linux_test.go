package httpapi

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/subscription"
	v1 "github.com/vioira/viorka/protocol/v1"
)

const quotaSNI = "quota.example.test"

func setupQuotaTLS(t *testing.T) proxy.CertificateMaterial {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leaf := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{quotaSNI}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	cert, err := x509.CreateCertificate(rand.Reader, leaf, leaf, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	private, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	chain := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private})
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(chain) {
		t.Fatal("invalid fixture certificate")
	}
	material, err := proxy.ParseCertificate(string(chain), string(keyPEM), time.Now(), roots)
	if err != nil {
		t.Fatal(err)
	}
	// Set the test trust anchor before starting the Agent. Its certificate
	// and private key arrive later via the normal panel sync task.
	ca := filepath.Join(t.TempDir(), "quota.pem")
	if err = os.WriteFile(ca, chain, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSL_CERT_FILE", ca)
	return material
}

func quotaUDPPort(t *testing.T) int {
	t.Helper()
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	return conn.LocalAddr().(*net.UDPAddr).Port
}

func quotaUDPServer(t *testing.T) int {
	t.Helper()
	l, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		var data [2048]byte
		for {
			n, peer, err := l.ReadFrom(data[:])
			if err != nil {
				return
			}
			if _, err := l.WriteTo(data[:n], peer); err != nil {
				return
			}
		}
	}()
	return l.LocalAddr().(*net.UDPAddr).Port
}

func quotaUDPCheck(c net.Conn) bool {
	token := auth.Random()
	_ = c.SetDeadline(time.Now().Add(800 * time.Millisecond))
	if _, err := c.Write([]byte(token)); err != nil {
		return false
	}
	var b [256]byte
	n, err := c.Read(b[:])
	return err == nil && string(b[:n]) == token
}

func quotaQUICClient(t *testing.T, ctx context.Context, binary string, node subscription.ClientNode, udp int) (subscription.ClientNode, net.Conn) {
	t.Helper()
	local := subscription.ClientNode{Host: "127.0.0.1", Port: freeSingboxE2EPort(t), Username: "fixture", Password: auth.Random()}
	out := map[string]any{"type": node.Protocol, "tag": "proxy", "server": node.Host, "server_port": node.Port, "password": node.Password,
		"tls": map[string]any{"enabled": true, "server_name": node.ServerName, "alpn": []string{"h3"}, "certificate_path": os.Getenv("SSL_CERT_FILE")}}
	if node.Protocol == "tuic" {
		out["uuid"] = node.UUID
	}
	udpPort := quotaUDPPort(t)
	data, err := json.Marshal(map[string]any{"inbounds": []any{
		map[string]any{"type": "socks", "listen": local.Host, "listen_port": local.Port, "users": []any{map[string]any{"username": local.Username, "password": local.Password}}},
		map[string]any{"type": "direct", "network": "udp", "listen": local.Host, "listen_port": udpPort, "override_address": local.Host, "override_port": udp},
	}, "outbounds": []any{out}, "route": map[string]any{"final": "proxy"}})
	if err != nil {
		t.Fatal(err)
	}
	startQuotaClient(t, ctx, binary, data, local.Port)
	conn, err := net.Dial("udp4", fmt.Sprintf("127.0.0.1:%d", udpPort))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	if !quotaUDPCheck(conn) {
		t.Fatal("initial QUIC UDP route failed")
	}
	return local, conn
}

func quotaProcessID(t *testing.T) string {
	t.Helper()
	entries, _ := filepath.Glob("/proc/[0-9]*/exe")
	const binary = "/var/lib/viorka-engines/sing-box/sing-box"
	for _, file := range entries {
		proc := filepath.Dir(file)
		if target, _ := os.Readlink(file); target == binary {
			args, _ := os.ReadFile(filepath.Join(proc, "cmdline"))
			if !strings.HasPrefix(string(args), binary+"\x00run\x00") {
				continue
			}
			stat, err := os.ReadFile(filepath.Join(proc, "stat"))
			if err != nil {
				continue
			}
			fields := strings.Fields(string(stat)[strings.LastIndexByte(string(stat), ')')+1:])
			if len(fields) > 19 {
				return filepath.Base(proc) + ":" + fields[19]
			}
		}
	}
	return ""
}

func runQuotaTransport(t *testing.T, ctx context.Context, f *fixture, binary, id, node, protocol string, template proxy.Service, engine func() proxy.Engine, await func(string, func() bool)) {
	shared := os.Getenv("VIORKA_TEST_QUOTA_SHARED") == "1"
	path := "/api/v1/engines/" + id
	apply := func(key string, version int64, optIn *bool) {
		action := proxy.Action{Operation: "engine.apply", IdempotencyKey: key, DraftVersion: version, SingboxMetering: optIn, Confirm: true}
		action.ImpactSnapshot = decodeResponse[proxy.RelayImpactReview](t, f.request("GET", path+"/relay-impacts", nil, true), 200).Snapshot
		task := decodeResponse[TaskResponse](t, f.request("POST", path+"/actions", action, true), 202)
		await("service publish", func() bool {
			view, err := f.store.Task(ctx, task.ID)
			if err == nil && view.State == "failed" {
				t.Fatalf("service publish failed: %s", view.ErrorCode)
			}
			return err == nil && view.State == "succeeded"
		})
	}
	if shared {
		apply("enable-quotas", engine().Draft.Version, &shared)
	}
	var services []proxy.Service
	for _, name := range []string{"first", "second"} {
		port := freeSingboxE2EPort(t)
		if v1.IsQUICInbound(protocol) {
			port = quotaUDPPort(t)
		}
		svc := template
		svc.ID, svc.Name, svc.SharedUsers, svc.ListenPort, svc.PublicPort = name, name, shared, port, port
		services = append(services, svc)
		if shared {
			break
		}
	}
	var routing *proxy.Routing
	if realm := os.Getenv("VIORKA_TEST_QUOTA_REALM"); realm != "" {
		routing = quotaRelayFixture(t, ctx, f, realm, binary, services)
	}
	draft := decodeResponse[proxy.Draft](t, f.request("PUT", path+"/draft", EngineDraftRequest{Version: engine().Draft.Version, Services: services, Routing: routing}, true), 200)
	apply("publish-quotas", draft.Version, nil)
	onboard := func(name, service string) subscription.MemberOnboardResponse {
		req := subscription.MemberOnboardRequest{Username: name, RelayQuota: auth.QuotaConfig{ResetDay: 1}, SubscriptionQuota: auth.QuotaConfig{LimitBytes: 1 << 30, ResetDay: 1},
			Subscription: &subscription.MemberOnboardSubscription{Activate: true, Services: []subscription.ServiceRef{{NodeID: node, EngineID: id, ServiceID: service}}}}
		return decodeResponse[subscription.MemberOnboardResponse](t, f.request("POST", "/api/v1/members", req, true), 201)
	}
	alice, bob := onboard("alice", services[0].ID), onboard("bob", services[len(services)-1].ID)
	// Two overlapping suspensions must not clear each other's mark when
	// one user is topped up. Exercise this for both TCP and QUIC.
	var carol subscription.MemberOnboardResponse
	overlap := shared && routing == nil && (protocol == "vless" || protocol == "tuic")
	if overlap {
		carol = onboard("carol", services[0].ID)
	}
	ready := func(user string) bool {
		detail, err := f.store.MemberDetail(ctx, "user", user)
		if err != nil {
			t.Fatal(err)
		}
		return detail.Subscription != nil && len(detail.Subscription.Services) == 1 && detail.Subscription.Services[0].Status == "available"
	}
	await("proxy accounts", func() bool {
		return ready(alice.Member.ID) && ready(bob.Member.ID) && (!overlap || ready(carol.Member.ID))
	})
	original, pid := engine(), quotaProcessID(t)
	if pid == "" || !original.SingboxAdmissionCapable {
		t.Fatal("quota engine unavailable")
	}
	udp := 0
	if v1.IsQUICInbound(protocol) {
		udp = quotaUDPServer(t)
	}
	client := func(member subscription.MemberOnboardResponse) (subscription.ClientNode, net.Conn) {
		node, ok := singboxE2ESubscription(t, f, member.FormatURLs[subscription.Generic])
		if !ok || node.Protocol != protocol {
			t.Fatal("unexpected subscription")
		}
		if udp == 0 {
			return quotaTCPClient(t, ctx, binary, node), nil
		}
		return quotaQUICClient(t, ctx, binary, node, udp)
	}
	a, ua := client(alice)
	b, ub := client(bob)
	upstream := startSingboxE2EEchoWithTimeout(t, 90*time.Second)
	if err := singboxE2EProxy(ctx, a, upstream); err != nil {
		t.Fatalf("first authenticated transfer failed: %v", err)
	}
	var c subscription.ClientNode
	if overlap {
		c, _ = client(carol)
		if err := singboxE2EProxy(ctx, c, upstream); err != nil {
			t.Fatal(err)
		}
	}
	charged := func(id string) bool {
		m, err := f.store.MemberDetail(ctx, "user", id)
		return err == nil && m.SubscriptionQuota.UsedBytes > 1
	}
	await("user traffic", func() bool { return charged(alice.Member.ID) && (!overlap || charged(carol.Member.ID)) })
	setLimit := func(user string, version, limit int64) {
		t.Helper()
		edit := auth.MemberEdit{Version: version, AllocationInput: auth.AllocationInput{RelayQuota: auth.QuotaConfig{ResetDay: 1}, SubscriptionQuota: auth.QuotaConfig{LimitBytes: limit, ResetDay: 1}}}
		decodeResponse[auth.MemberAllocation](t, f.request("PUT", "/api/v1/members/"+user+"/allocation", edit, true), 200)
	}
	changeOther := func(limit int64, held bool) {
		t.Helper()
		m, err := f.store.MemberDetail(ctx, "user", carol.Member.ID)
		if err != nil {
			t.Fatal(err)
		}
		setLimit(carol.Member.ID, m.Version, limit)
		await("overlapping hold", func() bool {
			e := engine()
			if e.QuotaAdmissionError != "" || e.ObservedRevision != original.ObservedRevision || quotaProcessID(t) != pid {
				t.Fatalf("overlapping hold changed engine: %s", e.QuotaAdmissionError)
			}
			return !e.QuotaSyncPending && (e.QuotaSharedPaused == 1) == held && ready(carol.Member.ID) != held && ready(alice.Member.ID) && ready(bob.Member.ID)
		})
		if (singboxE2EProxy(ctx, c, upstream) == nil) == held {
			t.Fatal("wrong overlapping hold")
		}
	}
	if overlap {
		changeOther(1, true)
	}
	drift := os.Getenv("VIORKA_TEST_QUOTA_DRIFT") == "1"
	natural := true
	var frozen int64
	exerciseSingboxIsolation(t, ctx, a, b, func(held bool) {
		current, err := f.store.MemberDetail(ctx, "user", alice.Member.ID)
		if err != nil {
			t.Fatal(err)
		}
		limit := int64(1 << 30)
		if held && natural {
			limit = current.SubscriptionQuota.UsedBytes + (96 << 10)
		} else if held {
			limit = 1
		} else if current.SubscriptionQuota.UsedBytes != frozen {
			t.Fatal("blocked traffic changed billed usage")
		}
		setLimit(alice.Member.ID, current.Version, limit)
		if held && natural {
			// Cross a positive remaining balance using real proxy traffic while
			// both clients already have two long-lived TCP connections.
			if !ready(alice.Member.ID) {
				t.Fatal("positive balance should permit traffic")
			}
			err := singboxE2ETunnel(ctx, a, upstream, func(c net.Conn) error {
				payload := bytes.Repeat([]byte("12345678"), 8192)
				if _, err := c.Write(payload); err != nil {
					return err
				}
				echo := make([]byte, len(payload))
				if _, err := io.ReadFull(c, echo); err != nil {
					return err
				}
				if !bytes.Equal(payload, echo) {
					return fmt.Errorf("wrong quota transfer response")
				}
				return nil
			})
			if err != nil {
				t.Fatalf("traffic did not cross the limit: %v", err)
			}
		}
		await("quota admission receipt", func() bool {
			e := engine()
			if e.QuotaAdmissionError != "" || e.Status != "running" || e.DesiredRevision != original.DesiredRevision || e.ObservedRevision != original.ObservedRevision || quotaProcessID(t) != pid {
				t.Fatalf("unexpected quota state: %s %s pid=%s", e.Status, e.QuotaAdmissionError, quotaProcessID(t))
			}
			paused := e.QuotaSharedPaused == 1 || e.QuotaPauses["first"] == "exhausted"
			if overlap {
				if ready(carol.Member.ID) || e.QuotaSharedPaused < 1 {
					t.Fatal("unrelated suspension removed")
				}
				paused = e.QuotaSharedPaused == 2
			}
			return !e.QuotaSyncPending && paused == held && ready(alice.Member.ID) != held && ready(bob.Member.ID)
		})
		if held {
			snapshot, err := f.store.MemberDetail(ctx, "user", alice.Member.ID)
			if err != nil {
				t.Fatal(err)
			}
			frozen = snapshot.SubscriptionQuota.UsedBytes
			if frozen < limit {
				t.Fatal("hold accepted before quota exhaustion")
			}
			if natural {
				t.Logf("real traffic crossed remaining 96 KiB during two-user transfer (used=%d, limit=%d)", frozen, limit)
				natural = false
			}
		}
		if overlap && !held && singboxE2EProxy(ctx, c, upstream) == nil {
			t.Fatal("top-up released another user's mark")
		}
		if held && drift {
			drift = false
			if err := exec.CommandContext(ctx, "/usr/sbin/nft", "delete", "table", "inet", "viorka_singbox_admission").Run(); err != nil {
				t.Fatal(err)
			}
			await("local quota drift repair", func() bool {
				return exec.CommandContext(ctx, "/usr/sbin/nft", "list", "table", "inet", "viorka_singbox_admission").Run() == nil
			})
			if quotaProcessID(t) != pid {
				t.Fatal("repair restarted engine")
			}
			t.Log("Agent restored the removed quota table and retained the running process")
		}
		if udp != 0 && (quotaUDPCheck(ua) == held || !quotaUDPCheck(ub)) {
			t.Fatalf("UDP isolation failed for held=%t", held)
		}
	}, upstream)
	if overlap {
		changeOther(1<<30, false)
		t.Log("overlapping third user stayed blocked through all A releases, then resumed independently")
	}
	t.Logf("verified %s shared=%t at %s, same PID:start_ticks %s and revision %d, TCP isolated, UDP tested=%t", protocol, shared, original.Version, pid, original.ObservedRevision, udp != 0)
}

// Exercise different public/local ports, a real single-hop relay and a
// non-default egress. The test process has only a disposable loopback device.
func quotaRelayFixture(t *testing.T, ctx context.Context, f *fixture, realm, binary string, services []proxy.Service) *proxy.Routing {
	t.Helper()
	if !filepath.IsAbs(realm) {
		t.Fatal("expected absolute Realm path")
	}
	var config, rules strings.Builder
	config.WriteString("[log]\nlevel = \"off\"\n[network]\nno_tcp = false\nuse_udp = false\n")
	rules.WriteString("add table ip quota_fixture\nadd chain ip quota_fixture out { type nat hook output priority -100; policy accept; }\n")
	ports := map[int]bool{}
	for _, svc := range services {
		ports[svc.ListenPort] = true
	}
	fresh := func() int {
		for range 12 {
			if p := freeSingboxE2EPort(t); !ports[p] {
				ports[p] = true
				return p
			}
		}
		t.Fatal("no unique loopback port")
		return 0
	}
	for i := range services {
		svc := &services[i]
		if v1.IsQUICInbound(svc.Protocol) {
			t.Fatal("this relay fixture only forwards TCP")
		}
		relay := fresh()
		svc.PublicPort = fresh()
		fmt.Fprintf(&config, "\n[[endpoints]]\nlisten = \"127.0.0.1:%d\"\nremote = \"127.0.0.1:%d\"\n", relay, svc.ListenPort)
		fmt.Fprintf(&rules, "add rule ip quota_fixture out ip daddr 127.0.0.1 tcp dport %d counter dnat to 127.0.0.1:%d\n", svc.PublicPort, relay)
	}
	path := filepath.Join(t.TempDir(), "realm.toml")
	if err := os.WriteFile(path, []byte(config.String()), 0600); err != nil {
		t.Fatal(err)
	}
	child, stop := context.WithCancel(ctx)
	cmd := exec.CommandContext(child, realm, "-c", path)
	if err := cmd.Start(); err != nil {
		stop()
		t.Fatal(err)
	}
	t.Cleanup(func() { stop(); _ = cmd.Wait() })
	exit := fresh()
	account := map[string]string{"username": "egress", "password": auth.Random()}
	raw, err := json.Marshal(map[string]any{"inbounds": []any{map[string]any{"type": "socks", "listen": "127.0.0.1", "listen_port": exit, "users": []any{account}}}, "outbounds": []any{map[string]any{"type": "direct"}}})
	if err != nil {
		t.Fatal(err)
	}
	startQuotaClient(t, ctx, binary, raw, exit)
	fmt.Fprintf(&rules, "add rule ip quota_fixture out ip daddr 127.0.0.1 tcp dport %d counter\n", exit)
	nft := exec.CommandContext(ctx, "/usr/sbin/nft", "-f", "-")
	nft.Stdin = strings.NewReader(rules.String())
	if out, err := nft.CombinedOutput(); err != nil {
		t.Fatalf("install loopback DNAT: %v %s", err, out)
	}
	t.Cleanup(func() {
		bounded, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		raw, err := exec.CommandContext(bounded, "/usr/sbin/nft", "list", "chain", "ip", "quota_fixture", "out").Output()
		text := string(raw)
		if err != nil || strings.Count(text, "counter packets ") != len(services)+1 || strings.Contains(text, "counter packets 0 ") {
			t.Errorf("unverified NAT or upstream traffic: %v", err)
			return
		}
		t.Log("verified port translation, real Realm relay and authenticated SOCKS egress via independent counters")
	})
	edit := proxy.OutboundEdit{Config: proxy.OutboundConfig{Name: "test-egress", Type: "socks", Server: "127.0.0.1", ServerPort: uint64(exit), Username: account["username"], Password: account["password"]}}
	outbound := decodeResponse[proxy.Outbound](t, f.request("POST", "/api/v1/outbounds", edit, true), 201)
	return &proxy.Routing{OutboundIds: []string{outbound.ID}, Final: outbound.ID, Rules: []*proxy.RouteRule{}}
}
