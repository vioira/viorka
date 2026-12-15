package httpapi

import (
	"net/url"
	"reflect"
	"testing"

	"github.com/vioira/viorka/internal/proxy"
)

func TestConfigListFiltersRESTAndBrowser(t *testing.T) {
	f := setup(t, "operator")
	for _, name := range []string{"Edge A", "Edge B"} {
		decodeResponse[proxy.Preset](t, f.request("POST", "/api/v1/protocol-presets", proxy.PresetConfig{
			Name: name, Protocol: "socks5", Transport: "tcp", Port: 1080,
		}, true), 201)
		decodeResponse[proxy.Outbound](t, f.request("POST", "/api/v1/outbounds", proxy.OutboundEdit{Config: proxy.OutboundConfig{
			Name: name, Type: "socks", Server: "example.com", ServerPort: 1080, Username: "test", Password: "private",
		}}, true), 201)
	}

	type page struct {
		Total int
		Items []struct {
			ID     string
			Config struct{ Name, Password string }
		}
	}
	c := browserTestSocket(t, f)
	for _, tc := range []struct{ path, method, key, value string }{
		{"/api/v1/protocol-presets", "listProtocolPresets", "compat", "referenceable"},
		{"/api/v1/outbounds", "listOutbounds", "protocol", "socks"},
	} {
		// IDs are random. Discover the actual second-page record first.
		later := decodeResponse[page](t, f.request("GET", tc.path+"?pageIndex=2&pageSize=1", nil, true), 200)
		if later.Total != 2 || len(later.Items) != 1 {
			t.Fatalf("%s: expected a second page", tc.path)
		}
		target := later.Items[0]
		query := url.Values{"pageSize": {"1"}, "q": {target.Config.Name}, tc.key: {tc.value}}
		filtered := decodeResponse[page](t, f.request("GET", tc.path+"?"+query.Encode(), nil, true), 200)
		if filtered.Total != 1 || len(filtered.Items) != 1 || filtered.Items[0].ID != target.ID || filtered.Items[0].Config.Password != "" {
			t.Fatalf("%s: invalid filtered result", tc.path)
		}
		browserSend(t, c, browserMessage{Type: "request", ID: tc.method, Method: tc.method, Params: browserParams{
			Query: map[string]string{"pageSize": "1", "q": target.Config.Name, tc.key: tc.value},
		}})
		frame := browserReceive(t, c, "", tc.method)
		var ws page
		decodeBrowserData(t, frame, &ws)
		if frame.Status != 200 || !reflect.DeepEqual(ws, filtered) {
			t.Fatalf("%s: WS and REST filters differ", tc.method)
		}
		for _, invalid := range []string{tc.key + "=unknown", tc.key + "=" + tc.value + "&" + tc.key + "=" + tc.value, "q=a&q=b", "q=%00"} {
			decodeResponse[ErrorResponse](t, f.request("GET", tc.path+"?"+invalid, nil, true), 400)
		}
	}
}
