// Command sharedvlesstest exercises online identity changes using the pinned Xray
// binary. Run inside a disposable network namespace with only loopback available.
// Usage: go run ./scripts/sharedvlesstest -xray /absolute/path/to/xray
package main

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	host    = "127.0.0.1"
	flow    = "xtls-rprx-vision"
	sni     = "example.com"
	shortID = "0123456789abcdef"
	version = "26.10.31"
)

type object = map[string]any

type lab struct {
	binary     string
	dir        string
	apiAddress string
	processes  []*exec.Cmd
}

func (l *lab) write(name string, value any) (string, error) {
	b, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	path := filepath.Join(l.dir, name+".json")
	return path, os.WriteFile(path, b, 0600)
}

func (l *lab) start(ctx context.Context, name string, cfg object, listenPort int) error {
	path, err := l.write(name, cfg)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, l.binary, "run", "-c", path)
	if err := cmd.Start(); err != nil {
		return err
	}
	l.processes = append(l.processes, cmd)
	addr := net.JoinHostPort(host, strconv.Itoa(listenPort))
	for end := time.Now().Add(4 * time.Second); time.Now().Before(end); {
		c, err := net.DialTimeout("tcp4", addr, 100*time.Millisecond)
		if err == nil {
			c.Close()
			return nil
		}
		time.Sleep(25 * time.Millisecond)
	}
	return fmt.Errorf("%s listener failed to start", name)
}

func (l *lab) api(ctx context.Context, operation string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, l.binary, append([]string{"api", operation, "-s", l.apiAddress}, args...)...).CombinedOutput()
}

func clientID() string {
	id := make([]byte, 16)
	rand.Read(id)
	id[6] = (id[6] & 0x0f) | 0x40
	id[8] = (id[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:])
}

func account(name, id string) object {
	return object{"id": id, "email": name, "flow": flow}
}

func inbound(tag string, port int, tlsTarget, privateKey string, users []object) object {
	return object{"tag": tag, "listen": host, "port": port, "protocol": "vless",
		"settings": object{"clients": users, "decryption": "none"},
		"streamSettings": object{"network": "raw", "security": "reality", "realitySettings": object{
			"target": tlsTarget, "serverNames": []string{sni}, "privateKey": privateKey, "shortIds": []string{shortID},
		}},
	}
}

func (l *lab) startClient(ctx context.Context, name, id, publicKey string, localPort, servicePort, echoPort int) error {
	cfg := object{"inbounds": []object{{"listen": host, "port": localPort, "protocol": "dokodemo-door", "settings": object{"address": host, "port": echoPort, "network": "tcp"}}},
		"outbounds": []object{{"protocol": "vless", "settings": object{"vnext": []object{{"address": host, "port": servicePort, "users": []object{{"id": id, "encryption": "none", "flow": flow}}}}},
			"streamSettings": object{"network": "raw", "security": "reality", "realitySettings": object{"fingerprint": "chrome", "serverName": sni, "password": publicKey, "shortId": shortID}},
		}},
	}
	return l.start(ctx, name, cfg, localPort)
}

// reservePorts holds all sockets until the complete set is allocated, ensuring
// distinct ports even on hosts configured to rapidly recycle ephemeral ports.
func reservePorts(count int) ([]int, error) {
	var result []int
	for range count {
		ln, err := net.Listen("tcp4", host+":0")
		if err != nil {
			return nil, err
		}
		defer ln.Close()
		result = append(result, ln.Addr().(*net.TCPAddr).Port)
	}
	return result, nil
}

func exchange(c net.Conn, seq uint64) error {
	if err := c.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
		return err
	}
	payload := []byte(fmt.Sprintf("shared-vless-test %016x\n", seq))
	if _, err := c.Write(payload); err != nil {
		return err
	}
	got := make([]byte, len(payload))
	if _, err := io.ReadFull(c, got); err != nil {
		return err
	}
	if !bytes.Equal(got, payload) {
		return errors.New("echo sequence mismatch")
	}
	return nil
}

func connect(port int, seq uint64) (net.Conn, error) {
	c, err := net.DialTimeout("tcp4", net.JoinHostPort(host, strconv.Itoa(port)), time.Second)
	if err != nil {
		return nil, err
	}
	if err = exchange(c, seq); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

func mustReject(port int) error {
	c, err := connect(port, 0)
	if err != nil {
		return nil
	}
	c.Close()
	return errors.New("an unauthorized client reached the echo service")
}

func (l *lab) add(ctx context.Context, name, id string) error {
	path, err := l.write("add-"+name, object{"inbounds": []object{{"tag": "shared", "listen": host, "port": 1, "protocol": "vless", "settings": object{"clients": []object{account(name, id)}, "decryption": "none"}}}})
	if err != nil {
		return err
	}
	out, err := l.api(ctx, "adu", path)
	if err == nil && !strings.Contains(string(out), "Added 1 user(s) in total.") {
		return errors.New("Xray did not add the requested identity")
	}
	if err != nil {
		return fmt.Errorf("add %s: %w", name, err)
	}
	return nil
}

func (l *lab) count(ctx context.Context, want int) error {
	out, err := l.api(ctx, "inboundusercount", "-tag", "shared")
	if err != nil {
		return err
	}
	var response struct{ Count json.Number }
	if err = json.Unmarshal(out, &response); err != nil {
		return err
	}
	// Protobuf JSON may omit scalar fields that have their default value.
	got := int64(0)
	if response.Count != "" {
		got, err = response.Count.Int64()
		if err != nil {
			return err
		}
	}
	if got != int64(want) {
		return fmt.Errorf("shared inbound has %d users, want %d", got, want)
	}
	return nil
}

func (l *lab) stat(ctx context.Context, name, direction string) (int64, bool, error) {
	counter := "user>>>" + name + ">>>traffic>>>" + direction
	data, err := l.api(ctx, "stats", "-name", counter)
	if err != nil {
		normalized := strings.ToLower(string(data))
		if strings.Contains(normalized, "not found") || strings.Contains(normalized, "not exist") {
			return 0, false, nil
		}
		return 0, false, fmt.Errorf("retrieve %s %s counter: %w", name, direction, err)
	}
	var response struct {
		Stat struct {
			Name  string
			Value json.Number
		}
	}
	if err = json.Unmarshal(data, &response); err != nil {
		return 0, false, err
	}
	if response.Stat.Name != counter {
		return 0, false, errors.New("counter response did not match requested identity")
	}
	if response.Stat.Value == "" {
		return 0, true, nil
	}
	n, err := response.Stat.Value.Int64()
	return n, true, err
}

func run(ctx context.Context, binary string) error {
	data, err := exec.CommandContext(ctx, binary, "version").Output()
	if err != nil {
		return err
	}
	if !strings.HasPrefix(string(data), "Xray "+version+" ") {
		return errors.New("requires Xray " + version)
	}
	fmt.Println(strings.SplitN(string(data), "\n", 2)[0])
	dir, err := os.MkdirTemp("", "viorka-shared-vless-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	l := lab{binary: binary, dir: dir}
	defer func() {
		for _, p := range l.processes {
			_ = p.Process.Kill()
			_ = p.Wait()
		}
	}()

	cover := httptest.NewUnstartedServer(http.NotFoundHandler())
	cover.EnableHTTP2 = true
	cover.Config.ErrorLog = log.New(io.Discard, "", 0)
	cover.StartTLS()
	defer cover.Close()
	echo, err := net.Listen("tcp4", host+":0")
	if err != nil {
		return err
	}
	defer echo.Close()
	go func() {
		for {
			c, err := echo.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); _, _ = io.Copy(c, c) }()
		}
	}()
	echoPort := echo.Addr().(*net.TCPAddr).Port
	ports, err := reservePorts(6)
	if err != nil {
		return err
	}
	api, service, control, alice, bob, other := ports[0], ports[1], ports[2], ports[3], ports[4], ports[5]
	l.apiAddress = net.JoinHostPort(host, strconv.Itoa(api))
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	private := base64.RawURLEncoding.EncodeToString(key.Bytes())
	public := base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes())
	aliceID, bobID, otherID := clientID(), clientID(), clientID()
	cfg := object{"api": object{"tag": "runtime-api", "listen": l.apiAddress, "services": []string{"HandlerService", "StatsService"}}, "stats": object{},
		"policy":    object{"levels": object{"0": object{"statsUserUplink": true, "statsUserDownlink": true}}},
		"inbounds":  []object{inbound("shared", service, cover.Listener.Addr().String(), private, []object{}), inbound("control", control, cover.Listener.Addr().String(), private, []object{account("control", otherID)})},
		"outbounds": []object{{"protocol": "freedom", "settings": object{"finalRules": []object{{"action": "allow", "network": "tcp", "ip": []string{host}, "port": echoPort}, {"action": "block"}}}}},
	}
	if err = l.start(ctx, "server", cfg, api); err != nil {
		return err
	}
	for _, client := range []struct {
		name, id      string
		local, remote int
	}{{"alice", aliceID, alice, service}, {"bob", bobID, bob, service}, {"control", otherID, other, control}} {
		if err = l.startClient(ctx, client.name, client.id, public, client.local, client.remote, echoPort); err != nil {
			return err
		}
	}
	if err = l.count(ctx, 0); err != nil {
		return err
	}
	if err = mustReject(alice); err != nil {
		return fmt.Errorf("empty inbound: %w", err)
	}
	if err = l.add(ctx, "alice", aliceID); err != nil {
		return err
	}
	if err = l.count(ctx, 1); err != nil {
		return err
	}
	for _, dir := range []string{"uplink", "downlink"} {
		n, found, err := l.stat(ctx, "alice", dir)
		if err != nil {
			return err
		}
		fmt.Printf("before first authenticated flow: alice %s exists=%t value=%d\n", dir, found, n)
	}
	a, err := connect(alice, 1)
	if err != nil {
		return fmt.Errorf("alice authentication: %w", err)
	}
	defer a.Close()
	c, err := connect(other, 1)
	if err != nil {
		return fmt.Errorf("control authentication: %w", err)
	}
	defer c.Close()
	if err = verifyContinuity(ctx, l.processes[0].Process.Pid, []int{alice, other}, []net.Conn{a, c}, func() error {
		if err := l.add(ctx, "bob", bobID); err != nil {
			return err
		}
		if err := l.add(ctx, "bob", bobID); err == nil {
			return errors.New("duplicate enrollment unexpectedly succeeded")
		}
		return l.count(ctx, 2)
	}); err != nil {
		return err
	}
	if err = l.count(ctx, 2); err != nil {
		return err
	}
	b, err := connect(bob, 1)
	if err != nil {
		return fmt.Errorf("bob authentication: %w", err)
	}
	defer b.Close()
	for _, conn := range []net.Conn{a, b, c} {
		if err = exchange(conn, 2); err != nil {
			return err
		}
	}
	for _, name := range []string{"alice", "bob", "control"} {
		for _, dir := range []string{"uplink", "downlink"} {
			n, found, err := l.stat(ctx, name, dir)
			if err != nil {
				return err
			}
			if !found || n <= 0 {
				return fmt.Errorf("missing active %s %s statistics", name, dir)
			}
			fmt.Printf("authenticated traffic: %s %s=%d\n", name, dir, n)
		}
	}
	if _, err = l.api(ctx, "rmu", "-tag", "shared", "bob"); err != nil {
		return fmt.Errorf("remove bob: %w", err)
	}
	if err = l.count(ctx, 1); err != nil {
		return err
	}
	if err = mustReject(bob); err != nil {
		return fmt.Errorf("revoked bob: %w", err)
	}
	for i := uint64(3); i < 8; i++ {
		for _, conn := range []net.Conn{a, b, c} {
			if err = exchange(conn, i); err != nil {
				return fmt.Errorf("established connection after removal: %w", err)
			}
		}
		for _, port := range []int{alice, other} {
			fresh, err := connect(port, i)
			if err != nil {
				return fmt.Errorf("fresh connection after removal: %w", err)
			}
			fresh.Close()
		}
	}
	fmt.Println("bob new connection denied; bob established connection survived; alice and control established and new connections succeeded")
	if _, err = l.api(ctx, "rmu", "-tag", "shared", "alice"); err != nil {
		return err
	}
	if err = l.count(ctx, 0); err != nil {
		return err
	}
	if err = mustReject(alice); err != nil {
		return err
	}
	fmt.Println("last removal: shared inbound has zero clients and rejects previous identity")
	return nil
}

func main() {
	binary := flag.String("xray", "", "absolute path to the pinned Xray binary")
	flag.Parse()
	if !filepath.IsAbs(*binary) {
		log.Fatal("provide an absolute -xray binary path")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := run(ctx, *binary); err != nil {
		log.Fatal(err)
	}
}
