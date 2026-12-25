package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/coder/websocket"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestCertificateWebRoutes(t *testing.T) {
	f := setup(t, "admin")
	node, _ := f.enroll()
	cases := []struct {
		method, path, body string
		status             int
		want               string
	}{
		{"GET", "?source=manual&status=expiring&query=edge", "", 200, `"items":[]`},
		{"GET", "?status=available&node_id=" + node, "", 200, `"items":[]`},
		{"GET", "?status=preset", "", 200, `"items":[]`},
		{"GET", "?status=preset&node_id=" + node, "", 400, "invalid"},
		{"GET", "?status=available", "", 400, "invalid"},
		{"GET", "?status=available&node_id=", "", 400, "invalid"},
		{"GET", "?status=available&node_id=" + node + "&sni=*.example", "", 400, "invalid"},
		{"GET", "?source=invalid", "", 400, "invalid"},
		{"GET", "/scanner", "", 200, `"configured":false`},
		{"GET", "/missing", "", 404, "certificate_not_found"},
		{"PUT", "/missing/grants", `{"node_ids":[]}`, 404, "certificate_not_found"},
		{"POST", "/missing/deploy", "", 404, "certificate_not_found"},
		{"POST", "/missing/nodes/node/reconcile", `{}`, 404, "certificate_not_found"},
		{"POST", "", `{"name":"test","fullchain_pem":"bad","privkey_pem":"private-test-value"}`, 400, "certificate_invalid_pem"},
		{"POST", "/missing/versions/preview", `{"base_version":1,"fullchain_pem":"bad","privkey_pem":"private-test-value"}`, 400, "certificate_invalid_pem"},
		{"POST", "/missing/versions/revoke", `{"version":1}`, 404, "certificate_not_found"},
		{"POST", "/missing/versions", `{"base_version":1,"deploy":false,"fullchain_pem":"bad","privkey_pem":"private-test-value"}`, 400, "certificate_invalid_pem"},
		{"DELETE", "/missing", "", 404, "certificate_not_found"},
		{"POST", "/scanner/run", "", 400, "certificate_dir_unconfigured"},
		{"PUT", "/scanner", `{"revision":1,"enabled":true,"daily_time":"03:30","timezone":"UTC"}`, 400, "certificate_dir_unconfigured"},
	}
	for _, tc := range cases {
		req, err := http.NewRequest(tc.method, f.server.URL+"/api/v1/certificates"+tc.path, strings.NewReader(tc.body))
		if err != nil {
			t.Fatal(err)
		}
		req.AddCookie(f.cookie)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", f.server.URL)
		req.Header.Set("X-CSRF-Token", f.session.CSRF)
		res, err := f.server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body := read(res)
		if res.StatusCode != tc.status || !strings.Contains(body, tc.want) || strings.Contains(body, "private-test-value") {
			t.Errorf("%s %s returned status %d, body %s", tc.method, tc.path, res.StatusCode, body)
		}
	}
	c := browserTestSocket(t, f)
	for _, tc := range []struct {
		method string
		params browserParams
		status int
	}{
		{"listCertificates", browserParams{Query: map[string]string{"pageIndex": "1", "pageSize": "10"}}, 200},
		{"listCertificates", browserParams{Query: map[string]string{"status": "available", "node_id": node}}, 200},
		{"listCertificates", browserParams{Query: map[string]string{"status": "available"}}, 400},
		{"listCertificates", browserParams{Query: map[string]string{"status": "preset"}}, 200},
		{"getCertificateScanner", browserParams{}, 200},
		{"runCertificateScan", browserParams{}, 400},
		{"reconcileCertificateNode", browserParams{ID: "missing", NodeID: "node", Body: json.RawMessage(`{}`)}, 404},
		{"reconcileCertificateNode", browserParams{ID: "missing", NodeID: "../bad"}, 400},
		{"createCertificate", browserParams{}, 400},
	} {
		browserSend(t, c, browserMessage{Type: "request", ID: "cert", Method: tc.method, Params: tc.params})
		if got := browserReceive(t, c, "", "cert"); got.Status != tc.status {
			t.Fatalf("%s: %+v", tc.method, got)
		}
	}
}
func TestCertificateWebRoleAndCSRF(t *testing.T) {
	f := setup(t, "viewer")
	c := browserTestSocket(t, f)
	browserSend(t, c, browserMessage{Type: "request", ID: "denied", Method: "setCertificateGrants", Params: browserParams{ID: "cert", Body: json.RawMessage(`{"node_ids":[]}`)}})
	if got := browserReceive(t, c, "", "denied"); got.Status != 403 {
		t.Fatalf("viewer grants: %+v", got)
	}
	f = setup(t, "admin")
	req, err := http.NewRequest("DELETE", f.server.URL+"/api/v1/certificates/cert", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(f.cookie)
	req.Header.Set("Origin", f.server.URL)
	res, err := f.server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if body := read(res); res.StatusCode != 403 || !strings.Contains(body, "csrf_rejected") {
		t.Fatal(res.StatusCode, body)
	}
}

func TestCertificateGatewayNegotiatesWithManagedLinuxAgents(t *testing.T) {
	f := setup(t, "admin")
	for _, tc := range []struct {
		os           string
		capabilities []string
		want         bool
	}{
		{"linux", []string{v1.EngineCapability, v1.CertificateCapability}, true},
		{"linux", []string{v1.EngineCapability}, false},
		{"linux", []string{v1.CertificateCapability}, false},
		{"darwin", []string{v1.EngineCapability, v1.CertificateCapability}, false},
	} {
		node, key := f.enroll()
		opt := websocket.DialOptions{HTTPClient: f.server.Client(), HTTPHeader: http.Header{"Authorization": {"Bearer " + f.token(node, key)}}}
		conn, _, err := websocket.Dial(t.Context(), "wss"+strings.TrimPrefix(f.server.URL, "https")+"/api/v1/agents/ws", &opt)
		if err != nil {
			t.Fatal(err)
		}
		send(tWriter{t, conn}, v1.Message("system.hello", node, "hello", v1.Hello{OS: tc.os, Arch: "arm64", AgentVersion: "test", ProtocolVersions: []string{v1.Version}, Capabilities: tc.capabilities}))
		msg := receive(t, conn)
		conn.CloseNow()
		var ack v1.HelloAck
		if msg.Type != "system.hello_ack" || v1.Decode(msg.Payload, &ack) != nil || ack.CertificateManagement != tc.want {
			t.Fatalf("unexpected certificate negotiation for %s %v", tc.os, tc.capabilities)
		}
		metadata, err := f.store.Node(t.Context(), node)
		if err != nil || metadata.CertificateCapable != tc.want {
			t.Fatal("stored capability differs from acknowledged capability", err)
		}
	}
}

func TestScanHookHasOnlyTriggerAccess(t *testing.T) {
	f := setup(t, "admin")
	token := strings.Repeat("f", 64)
	f.store.ConfigureCertificateDirectory(t.TempDir())
	f.store.ConfigureCertificateScanToken(token)
	for _, tc := range []struct {
		path, bearer, header string
		status               int
	}{
		{"/scanner/trigger", token, "", 204},
		{"/scanner/trigger", strings.Repeat("a", 64), "", 401},
		{"/scanner/trigger", token, "Origin", 400},
		{"/scanner/trigger", token, "Cookie", 400},
		{"/scanner/trigger?foo=1", token, "", 400},
		{"/scanner/run", token, "", 401},
	} {
		req, err := http.NewRequest("POST", f.server.URL+"/api/v1/certificates"+tc.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+tc.bearer)
		if tc.header != "" {
			req.Header.Set(tc.header, f.server.URL)
		}
		res, err := f.server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if body := read(res); res.StatusCode != tc.status || strings.Contains(body, token) {
			t.Fatal(tc.path, res.StatusCode, body)
		}
	}
}
