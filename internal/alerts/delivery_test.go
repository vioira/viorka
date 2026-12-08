package alerts

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type captureTransport func(*http.Request) (*http.Response, error)

func (f captureTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestChannelRequestsAndProviderReceipt(t *testing.T) {
	for _, ch := range []Channel{{Kind: "telegram", Target: "-42"}, {Kind: "bark", Target: "https://bark.example"}} {
		client := &http.Client{Transport: captureTransport(func(r *http.Request) (*http.Response, error) {
			if r.Method != "POST" || r.URL.Scheme != "https" || r.URL.RawQuery != "" {
				t.Fatal(r.Method, r.URL)
			}
			var fields map[string]string
			if err := json.NewDecoder(r.Body).Decode(&fields); err != nil {
				t.Fatal(err)
			}
			payload := `{"code":200}`
			if ch.Kind == "telegram" {
				if r.URL.Host != "api.telegram.org" || fields["chat_id"] != "-42" || fields["text"] != "A\nB" {
					t.Fatal(fields)
				}
				payload = `{"ok":true}`
			} else if fields["device_key"] != "test-key" || r.URL.Path != "/push" || fields["body"] != "B" {
				t.Fatal(fields)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(payload))}, nil
		})}
		if result := Send(context.Background(), client, ch, "test-key", Message{"A", "B"}); !result.Accepted {
			t.Fatal(result)
		}
	}
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(429)
		io.WriteString(w, `{"message":"never echo test-key"}`)
	}))
	defer ts.Close()
	res := Send(context.Background(), ts.Client(), Channel{Kind: "bark", Target: ts.URL}, "test-key", Message{})
	if res.Accepted || !res.Retry || strings.Contains(res.Detail, "test-key") {
		t.Fatal(res)
	}
}

func TestTopicBarkPathAndProxyAddressPolicy(t *testing.T) {
	for _, tc := range []struct {
		ch   Channel
		path string
	}{
		{Channel{Kind: "telegram", Target: "-42", TopicID: 17}, "/bottest-key/sendMessage"},
		{Channel{Kind: "bark", Target: "https://bark.example/mobile/alerts/"}, "/mobile/alerts/push"},
	} {
		client := &http.Client{Transport: captureTransport(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path != tc.path {
				t.Fatal(r.URL.Path)
			}
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if tc.ch.TopicID > 0 && body["message_thread_id"] != float64(17) {
				t.Fatal(body)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"code":200}`))}, nil
		})}
		if !Send(t.Context(), client, tc.ch, "test-key", Message{}).Accepted {
			t.Fatal(tc.ch)
		}
	}
	for _, addr := range []string{"127.0.0.1:80", "169.254.169.254:80", "168.63.129.16:80", "[::1]:443"} {
		if _, err := dialPublicProxy(t.Context(), "tcp", addr); err == nil || !strings.Contains(err.Error(), "public addresses") {
			t.Fatalf("%s: %v", addr, err)
		}
	}
}
