package main

import (
	"encoding/pem"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/vioira/viorka/internal/platform/config"
)

func TestHealthcheckReadsLocalReadiness(t *testing.T) {
	for _, status := range []int{200, 307, 503} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/readyz" {
				t.Errorf("unexpected path %s", r.URL.Path)
			}
			if status == 307 {
				w.Header().Set("Location", "/other")
			}
			w.WriteHeader(status)
		}))
		_, port, err := net.SplitHostPort(server.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		err = checkReady(config.Config{ListenAddr: net.JoinHostPort("0.0.0.0", port), Origin: "https://panel.example"})
		server.Close()
		if (err == nil) != (status == 200) {
			t.Fatal(status, err)
		}
	}
}

func TestHealthcheckVerifiesCertificateForPublicOrigin(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	defer srv.Close()
	certFile := filepath.Join(t.TempDir(), "cert.pem")
	if err := os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{ListenAddr: srv.Listener.Addr().String(), Origin: "https://example.com", TLSCert: certFile}
	if err := checkReady(cfg); err != nil {
		t.Fatal(err)
	}
	cfg.Origin = "https://mismatch.example"
	if err := checkReady(cfg); err == nil {
		t.Fatal("accepted wrong name")
	}
}
