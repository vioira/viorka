package relayprobe

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/binary"
	"net"
	"time"

	"github.com/apernet/hysteria/extras/v2/obfs"
	"golang.org/x/net/quic"
)

// Hysteria2 and TUIC both speak QUIC. A Version Negotiation response from
// the pinned peer demonstrates a UDP round trip without client credentials.
// See RFC 9000 sections 6 and 17.2.1.
func checkQUIC(ctx context.Context, addr string) (string, string) {
	conn, err := new(net.Dialer).DialContext(ctx, "udp", addr)
	if err != nil {
		return "failed", "unreachable"
	}
	defer conn.Close()
	deadline, ok := ctx.Deadline()
	if !ok || conn.SetDeadline(deadline) != nil {
		return "unavailable", "probe_connection"
	}
	stop := context.AfterFunc(ctx, func() { conn.SetDeadline(time.Now()) })
	defer stop()

	const idLength = 8
	var packet [1200]byte
	packet[0] = 0xc0
	const reservedVersion = 0x1a2a3a4a
	binary.BigEndian.PutUint32(packet[1:5], reservedVersion)
	packet[5], packet[6+idLength] = idLength, idLength
	destinationID := packet[6 : 6+idLength]
	sourceID := packet[7+idLength : 7+2*idLength]
	rand.Read(destinationID)
	rand.Read(sourceID)
	if _, err = conn.Write(packet[:]); err != nil {
		return "failed", "unreachable"
	}
	var response [2048]byte
	n, err := conn.Read(response[:])
	if err != nil {
		if e, ok := err.(net.Error); ok && e.Timeout() {
			return "failed", "timeout"
		}
		return "failed", "unreachable"
	}
	const versionsOffset = 7 + 2*idLength
	if n < versionsOffset+4 || (n-versionsOffset)%4 != 0 || response[0]&0x80 == 0 ||
		binary.BigEndian.Uint32(response[1:5]) != 0 || response[5] != idLength || response[6+idLength] != idLength ||
		!bytes.Equal(response[6:6+idLength], sourceID) || !bytes.Equal(response[7+idLength:versionsOffset], destinationID) {
		return "failed", "quic_response"
	}
	var supportsQUIC bool
	for i := versionsOffset; i < n; i += 4 {
		switch binary.BigEndian.Uint32(response[i : i+4]) {
		case reservedVersion:
			return "failed", "quic_response"
		case 1, 0x6b3343cf: // QUIC v1 and v2
			supportsQUIC = true
		}
	}
	if !supportsQUIC {
		return "failed", "quic_response"
	}
	return "passed", ""
}

// Adapt a connected UDP socket to PacketConn without allowing a peer change.
type pinnedUDP struct{ net.Conn }

func (p pinnedUDP) WriteTo(b []byte, _ net.Addr) (int, error) { return p.Write(b) }
func (p pinnedUDP) ReadFrom(b []byte) (int, net.Addr, error) {
	n, err := p.Read(b)
	return n, p.RemoteAddr(), err
}

// sing-box does not consistently answer version negotiation behind Salamander.
// Verify a real QUIC handshake using the landing SNI and the pinned relay IP.
// No HTTP request or Hysteria2 user authentication is sent.
func checkObfuscatedQUIC(ctx context.Context, addr, password string, config *tls.Config) (string, string) {
	if config.ServerName == "" {
		return "failed", "quic_handshake"
	}
	conn, err := new(net.Dialer).DialContext(ctx, "udp", addr)
	if err != nil {
		return "failed", "unreachable"
	}
	packet, err := obfs.WrapPacketConnSalamander(pinnedUDP{conn}, []byte(password))
	if err != nil {
		conn.Close()
		return "failed", "quic_handshake"
	}
	endpoint, err := quic.NewEndpoint(packet, nil)
	if err != nil {
		packet.Close()
		return "failed", "quic_handshake"
	}
	ctx, cancel := context.WithCancel(ctx)
	defer func() { cancel(); endpoint.Close(ctx) }()
	client, err := endpoint.Dial(ctx, "udp", addr, &quic.Config{TLSConfig: config})
	if err != nil {
		if ctx.Err() != nil {
			return "failed", "timeout"
		}
		return "failed", "quic_handshake"
	}
	client.Abort(nil)
	return "passed", ""
}
