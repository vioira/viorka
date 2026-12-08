package app

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPanelCertificateRotatesWithoutInterruptingConnections(t *testing.T) {
	dir := t.TempDir()
	certPath, keyPath := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	roots := x509.NewCertPool()
	writePair := func(serial int64, replaceKey bool) []byte {
		t.Helper()
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		leaf := x509.Certificate{SerialNumber: big.NewInt(serial), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}}
		der, err := x509.CreateCertificate(rand.Reader, &leaf, &leaf, key.Public(), key)
		if err != nil {
			t.Fatal(err)
		}
		cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
		if !roots.AppendCertsFromPEM(cert) {
			t.Fatal("invalid fixture")
		}
		if err = os.WriteFile(certPath, cert, 0600); err != nil {
			t.Fatal(err)
		}
		pk, err := x509.MarshalPKCS8PrivateKey(key)
		if err != nil {
			t.Fatal(err)
		}
		raw := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pk})
		if replaceKey {
			if err = os.WriteFile(keyPath, raw, 0600); err != nil {
				t.Fatal(err)
			}
		}
		return raw
	}
	var current panelCertificate
	writePair(1, true)
	if err := current.reload(certPath, keyPath); err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "ready") }))
	// StartTLS installs a fallback certificate for tests. Use a TLS listener so a
	// client without SNI exercises precisely the production GetCertificate path.
	ts.Listener = tls.NewListener(ts.Listener, &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: current.get})
	ts.Start()
	defer ts.Close()
	url := "https://" + ts.Listener.Addr().String()
	second := writePair(2, false)
	get := func(client *http.Client, want int64) {
		t.Helper()
		res, err := client.Get(url)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if _, err = io.ReadAll(res.Body); err != nil {
			t.Fatal(err)
		}
		if got := res.TLS.PeerCertificates[0].SerialNumber.Int64(); got != want {
			t.Fatalf("got serial %d, want %d", got, want)
		}
	}
	existing := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}}, Timeout: time.Second * 5}
	fresh := &http.Client{Transport: &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{RootCAs: roots}}, Timeout: time.Second * 5}
	defer existing.CloseIdleConnections()
	get(existing, 1)
	if err := current.reload(certPath, keyPath); err == nil {
		t.Fatal("accepted mismatched key pair")
	}
	get(fresh, 1)
	if err := os.WriteFile(keyPath, second, 0600); err != nil {
		t.Fatal(err)
	}
	if err := current.reload(certPath, keyPath); err != nil {
		t.Fatal(err)
	}
	get(fresh, 2)
	get(existing, 1)
}
