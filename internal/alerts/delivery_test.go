package alerts

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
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

func TestExternalWebhookContracts(t *testing.T) {
	const key = "local-test-signing-secret"
	cases := []struct {
		kind, secret, field, receipt string
		status                       int
	}{
		{"webhook", `{"url":"https://receiver.example.net/hook","key":"local-test-signing-secret"}`, "title", "", 202},
		{"feishu", "https://open.feishu.cn/open-apis/bot/v2/hook/test", "msg_type", `{"code":0}`, 200},
		{"dingtalk", "https://oapi.dingtalk.com/robot/send?access_token=test", "msgtype", `{"errcode":0}`, 200},
		{"wecom", "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=test", "msgtype", `{"errcode":0}`, 200},
		{"discord", "https://discord.com/api/webhooks/123/test", "content", "", 204},
		{"slack", "https://hooks.slack.com/services/T/B/test", "text", "ok", 200},
	}
	for _, tc := range cases {
		t.Run(tc.kind, func(t *testing.T) {
			ch := Channel{Kind: tc.kind}
			if !ch.ValidSecret(tc.secret) {
				t.Fatal("credential shape rejected")
			}
			code, receipt := tc.status, tc.receipt
			client := &http.Client{Transport: captureTransport(func(r *http.Request) (*http.Response, error) {
				raw, err := io.ReadAll(r.Body)
				if err != nil {
					t.Fatal(err)
				}
				var payload map[string]any
				if json.Unmarshal(raw, &payload) != nil || payload[tc.field] == nil {
					t.Fatal("missing provider field", tc.field)
				}
				if tc.kind == "webhook" {
					stamp := r.Header.Get("X-Viorka-Timestamp")
					if _, err = strconv.ParseInt(stamp, 10, 64); err != nil {
						t.Fatal(err)
					}
					mac := hmac.New(sha256.New, []byte(key))
					mac.Write([]byte(stamp + "."))
					mac.Write(raw)
					if r.Header.Get("X-Viorka-Signature") != "sha256="+hex.EncodeToString(mac.Sum(nil)) || payload["body"] != "第二行" {
						t.Fatal("signature or message mismatch")
					}
				}
				return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(receipt))}, nil
			})}
			if got := Send(t.Context(), client, ch, tc.secret, Message{"标题", "第二行"}); !got.Accepted {
				t.Fatal(got)
			}
			if tc.kind != "webhook" {
				code, receipt = 200, `{}`
				if got := Send(t.Context(), client, ch, tc.secret, Message{"标题", "第二行"}); got.Accepted {
					t.Fatal("missing provider receipt accepted")
				}
			}
			code, receipt = 429, tc.secret
			if got := Send(t.Context(), client, ch, tc.secret, Message{"标题", "第二行"}); got.Accepted || !got.Retry || strings.Contains(got.Detail, tc.secret) {
				t.Fatal("expected sanitized retry")
			}
		})
	}
	for _, raw := range []string{"http://public.example.net/hook", "https://localhost/hook", "https://127.0.0.1/hook", "https://[::ffff:127.0.0.1]/hook", "https://user@public.example.net/"} {
		if _, ok := webhookURL(raw); ok {
			t.Fatal("unsafe destination accepted")
		}
	}
	for _, tc := range []struct{ k, u string }{{"discord", "https://discord.com/api/webhooks/"}, {"slack", "https://hooks.slack.com/services/"}, {"wecom", "https://other.example.net/cgi-bin/webhook/send?key=test"}} {
		if validBotURL(tc.k, tc.u) {
			t.Fatal("invalid bot destination accepted")
		}
	}
}
