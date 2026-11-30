package realityprobe

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http/httptest"
	"slices"
	"testing"
	"time"
)

func TestHandshakeNames(t *testing.T) {
	s := httptest.NewUnstartedServer(nil)
	s.EnableHTTP2 = true
	s.StartTLS()
	defer s.Close()
	cert := s.Certificate()
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for _, tc := range []struct {
		name  string
		trust *x509.CertPool
		code  string
	}{
		{cert.DNSNames[0], roots, ""}, {"", roots, ""}, {"bad.invalid", roots, "certificate"}, {cert.DNSNames[0], x509.NewCertPool(), "certificate"},
	} {
		raw, err := net.Dial("tcp", s.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		names, code := handshakeNames(ctx, raw, tc.name, tc.trust)
		raw.Close()
		if code != tc.code || code == "" && !slices.Contains(names, cert.DNSNames[0]) {
			t.Errorf("SNI %q: names %v code %q", tc.name, names, code)
		}
	}
	noH2 := httptest.NewUnstartedServer(nil)
	noH2.TLS = &tls.Config{Certificates: s.TLS.Certificates, NextProtos: []string{}}
	noH2.StartTLS()
	defer noH2.Close()
	raw, err := net.Dial("tcp", noH2.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if _, code := handshakeNames(ctx, raw, cert.DNSNames[0], roots); code == "" {
		t.Error("accepted handshake without h2")
	}
}
