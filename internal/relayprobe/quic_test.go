package relayprobe

import (
	"context"
	"encoding/binary"
	"net"
	"testing"
	"time"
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
