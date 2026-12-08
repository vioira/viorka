package relayprobe

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"
)

const quicPath = "/v1/probe/quic-vn"
const targetHeader = "Viorka-Probe-Target"
const verifiedHeader = "Viorka-QUIC-VN"

func requestQUIC(ctx context.Context, transport http.RoundTripper, source, authorization, addr string) (string, string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, source+quicPath, nil)
	if err != nil {
		return "unavailable", "probe_connection"
	}
	req.Header.Set("Authorization", authorization)
	req.Header.Set(targetHeader, addr)
	res, err := transport.RoundTrip(req)
	if err != nil {
		return "unavailable", "probe_connection"
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusNoContent:
		if res.Header.Get(verifiedHeader) == "verified" {
			return "passed", ""
		}
	case http.StatusGatewayTimeout:
		return "failed", "timeout"
	case http.StatusBadGateway:
		return "failed", "unreachable"
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		return "unavailable", "udp_source_unsupported"
	}
	return "unavailable", "probe_rejected"
}

// ExternalHandler performs one handshake per authenticated request. Both
// transports pin a literal endpoint listed by the probe operator.
func ExternalHandler(authorization string, targets []string) (http.Handler, error) {
	return externalHandler(authorization, targets, direct, checkQUIC)
}

func externalHandler(authorization string, targets []string, tcpCheck, quicCheck func(context.Context, string) (string, string)) (http.Handler, error) {
	if authorization == "" || len(targets) == 0 || len(targets) > 4096 {
		return nil, errors.New("a credential and 1 to 4096 approved endpoints are required")
	}
	allow := make(map[netip.AddrPort]bool, len(targets))
	for _, raw := range targets {
		endpoint, err := netip.ParseAddrPort(strings.TrimSpace(raw))
		if err != nil || endpoint.Port() == 0 || endpoint.Addr().Zone() != "" || !publicIP(endpoint.Addr()) {
			return nil, errors.New("allowlist requires public numeric IP:port endpoints")
		}
		allow[endpoint] = true
	}
	expected := sha256.Sum256([]byte(authorization))
	slots := make(chan struct{}, 4)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		quic := r.Method == http.MethodPost && r.URL.Path == quicPath
		if !quic && r.Method != http.MethodConnect {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.TLS == nil || r.URL.RawQuery != "" || r.URL.ForceQuery || r.Header.Get("Origin") != "" || r.ContentLength != 0 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		credential, address := r.Header.Get("Proxy-Authorization"), r.Host
		if quic {
			credential, address = r.Header.Get("Authorization"), r.Header.Get(targetHeader)
		}
		actual := sha256.Sum256([]byte(credential))
		if subtle.ConstantTimeCompare(actual[:], expected[:]) != 1 {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		endpoint, err := netip.ParseAddrPort(address)
		if err != nil || !allow[endpoint] {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		interfaces, err := net.InterfaceAddrs()
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		for _, addr := range interfaces {
			if prefix, err := netip.ParsePrefix(addr.String()); err == nil && prefix.Contains(endpoint.Addr()) {
				w.WriteHeader(http.StatusForbidden)
				return
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		check := tcpCheck
		if quic {
			check = quicCheck
		}
		state, detail := check(ctx, endpoint.String())
		switch {
		case state == "passed":
			if quic {
				w.Header().Set(verifiedHeader, "verified")
				w.WriteHeader(http.StatusNoContent)
			} else {
				w.WriteHeader(http.StatusOK)
			}
		case detail == "timeout":
			w.WriteHeader(http.StatusGatewayTimeout)
		case state == "failed":
			w.WriteHeader(http.StatusBadGateway)
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}), nil
}
