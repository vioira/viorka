package relayprobe

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestExternalQUICRequiresApprovedNumericTargetAndVerification(t *testing.T) {
	const auth, endpoint = "Bearer test-token", "93.184.216.34:30443"
	if _, err := ExternalHandler(auth, []string{"127.0.0.1:443"}); err == nil {
		t.Fatal("accepted private allowlist")
	}
	tcp := func(context.Context, string) (string, string) { t.Fatal("unexpected TCP check"); return "", "" }
	attempts := 0
	quic := func(ctx context.Context, address string) (string, string) {
		if _, ok := ctx.Deadline(); address != endpoint || !ok {
			t.Error("unbounded or wrong target", address)
		}
		attempts++
		return "passed", ""
	}
	handler, err := externalHandler(auth, []string{endpoint}, tcp, quic)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewTLSServer(handler)
	defer server.Close()
	for _, tc := range []struct {
		credential, address string
		pass                bool
	}{
		{auth, endpoint, true}, {"Bearer wrong", endpoint, false}, {auth, "93.184.216.34:443", false}, {auth, "localhost:30443", false}, {auth, "127.0.0.1:30443", false},
	} {
		state, _ := requestQUIC(t.Context(), server.Client().Transport, server.URL, tc.credential, tc.address)
		if (state == "passed") != tc.pass {
			t.Errorf("unexpected state %s for %s", state, tc.address)
		}
	}
	if attempts != 1 {
		t.Fatal("unexpected QUIC probes", attempts)
	}
	unverified := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	defer unverified.Close()
	if state, _ := requestQUIC(t.Context(), unverified.Client().Transport, unverified.URL, auth, endpoint); state == "passed" {
		t.Fatal("accepted unverified response")
	}
}
