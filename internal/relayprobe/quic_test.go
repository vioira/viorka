package relayprobe

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/apernet/hysteria/extras/v2/obfs"
	"golang.org/x/net/quic"
)

func TestQUICProbeRequiresMatchingResponse(t *testing.T) {
	for _, tc := range []struct {
		name    string
		version uint32
		wrongID bool
		state   string
	}{
		{"matching QUIC v1", 1, false, "passed"},
		{"wrong connection ID", 1, true, "failed"},
		{"echoed reserved version", 0x1a2a3a4a, false, "failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			socket, err := net.ListenPacket("udp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer socket.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			done := make(chan error, 1)
			go func() {
				var packet [1500]byte
				n, peer, err := socket.ReadFrom(packet[:])
				if err == nil && n == 1200 && packet[5] == 8 && packet[14] == 8 {
					var response [27]byte
					response[0], response[5], response[14] = 0x80, 8, 8
					copy(response[6:14], packet[15:23])
					copy(response[15:23], packet[6:14])
					if tc.wrongID {
						response[6] ^= 1
					}
					binary.BigEndian.PutUint32(response[23:], tc.version)
					_, err = socket.WriteTo(response[:], peer)
				}
				done <- err
			}()
			if state, detail := checkQUIC(ctx, socket.LocalAddr().String()); state != tc.state || (state == "failed" && detail != "quic_response") {
				t.Fatalf("got %s (%s)", state, detail)
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestUDPProbeRejectsTCPOnlySource(t *testing.T) {
	c := Checker{source: "external", connect: func(context.Context, string) (string, string) {
		t.Fatal("sent a UDP route to HTTPS CONNECT")
		return "", ""
	}}
	if result := c.Check(t.Context(), Target{Transport: "udp"}); result.State != "unavailable" || result.Detail != "udp_source_unsupported" {
		t.Fatal(result)
	}
}

func TestExternalQUICProbeNeverReceivesObfsPassword(t *testing.T) {
	c := Checker{source: "external", quic: func(context.Context, string) (string, string) {
		t.Fatal("attempted to probe an obfuscated listener from an external service")
		return "", ""
	}}
	if result := c.Check(t.Context(), Target{Transport: "udp", ObfsPassword: "probe-fixture"}); result.State != "unavailable" || result.Detail != "obfs_requires_panel" {
		t.Fatal(result)
	}
}

func TestObfuscatedQUICProbeValidatesLanding(t *testing.T) {
	fixture := httptest.NewTLSServer(nil)
	fixture.Close()
	roots := x509.NewCertPool()
	roots.AddCert(fixture.Certificate())
	sni := fixture.Certificate().DNSNames[0]
	key := strings.Repeat("a", 64)

	udp, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	socket, err := obfs.WrapPacketConnSalamander(udp, []byte(key))
	if err != nil {
		udp.Close()
		t.Fatal(err)
	}
	server, err := quic.NewEndpoint(socket, &quic.Config{TLSConfig: &tls.Config{
		Certificates: fixture.TLS.Certificates, MinVersion: tls.VersionTLS13, NextProtos: []string{"h3"},
	}})
	if err != nil {
		socket.Close()
		t.Fatal(err)
	}
	defer func() {
		closeCtx, cancel := context.WithCancel(t.Context())
		cancel()
		server.Close(closeCtx)
	}()

	for _, test := range []struct {
		name, sni, key, state, reason string
	}{
		{"matching", sni, key, "passed", ""},
		{"invalid SNI", "wrong.invalid", key, "failed", "quic_handshake"},
		{"wrong password", sni, strings.Repeat("b", 64), "failed", "timeout"},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			state, reason := checkObfuscatedQUIC(ctx, socket.LocalAddr().String(), test.key, &tls.Config{
				ServerName: test.sni, RootCAs: roots, MinVersion: tls.VersionTLS13, NextProtos: []string{"h3"},
			})
			if state != test.state || reason != test.reason {
				t.Fatal(state, reason)
			}
		})
	}
}
