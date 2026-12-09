package alerts

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	v1 "github.com/vioira/viorka/protocol/v1"
)

type SendResult struct {
	Accepted, Retry bool
	Detail          string
	Delay           time.Duration
}

var Client = &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// Send only exposes classified outcomes. Provider URLs, credentials and error
// bodies must never reach the inbox, logs, or configuration API.
func Send(ctx context.Context, client *http.Client, ch Channel, secret string, m Message) SendResult {
	if ch.Kind == "smtp" {
		return sendSMTP(ctx, ch, secret, m)
	}
	endpoint := ""
	signingKey := ""
	message := m.Title + "\n" + m.Body
	var payload map[string]any
	switch ch.Kind {
	case "telegram":
		endpoint = "https://api.telegram.org/bot" + secret + "/sendMessage"
		payload = map[string]any{"chat_id": ch.Target, "text": m.Title + "\n" + m.Body}
		if ch.TopicID > 0 {
			payload["message_thread_id"] = ch.TopicID
		}
		if ch.Proxy != "" {
			proxy, err := url.Parse(ch.Proxy)
			if err != nil || !v1.ValidUpdateProxy(ch.Proxy) || proxy.Path != "" {
				return SendResult{Detail: "代理地址无效"}
			}
			transport := http.DefaultTransport.(*http.Transport).Clone()
			defer transport.CloseIdleConnections()
			transport.Proxy = http.ProxyURL(proxy)
			transport.DialContext = dialPublicProxy
			via := *client
			via.Transport = transport
			via.CheckRedirect = Client.CheckRedirect
			client = &via
		}
	case "bark":
		endpoint = strings.TrimRight(ch.Target, "/") + "/push"
		payload = map[string]any{"device_key": secret, "title": m.Title, "body": m.Body}
	case "webhook":
		hook, ok := parseSignedWebhook(secret)
		if !ok {
			return SendResult{Detail: "Webhook 配置无效"}
		}
		endpoint, signingKey = hook.URL, hook.Key
		payload = map[string]any{"title": m.Title, "body": m.Body}
	case "feishu", "dingtalk", "wecom", "slack", "discord":
		if !validBotURL(ch.Kind, secret) {
			return SendResult{Detail: "机器人地址无效"}
		}
		endpoint = secret
		switch ch.Kind {
		case "feishu":
			payload = map[string]any{"msg_type": "text", "content": map[string]string{"text": message}}
		case "dingtalk", "wecom":
			payload = map[string]any{"msgtype": "text", "text": map[string]string{"content": message}}
		case "slack":
			payload = map[string]any{"text": message, "mrkdwn": false, "unfurl_links": false, "unfurl_media": false}
		case "discord":
			payload = map[string]any{"content": boundedText(message, 2000), "allowed_mentions": map[string]any{"parse": []string{}}}
		}
	default:
		return SendResult{Detail: "不支持的渠道类型"}
	}
	raw, e := json.Marshal(payload)
	if e != nil {
		return SendResult{Detail: "消息编码失败"}
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if e != nil {
		return SendResult{Detail: "渠道地址无效"}
	}
	req.Header.Set("Content-Type", "application/json")
	if signingKey != "" {
		stamp := strconv.FormatInt(time.Now().Unix(), 10)
		mac := hmac.New(sha256.New, []byte(signingKey))
		mac.Write([]byte(stamp + "."))
		mac.Write(raw)
		req.Header.Set("X-Viorka-Timestamp", stamp)
		req.Header.Set("X-Viorka-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	}
	if ch.Kind != "telegram" && ch.Kind != "bark" {
		via := *client
		// An injected RoundTripper can be used for offline provider contract tests.
		if _, ok := via.Transport.(*http.Transport); ok || via.Transport == nil {
			via.Transport = publicWebhookTransport
		}
		via.CheckRedirect = Client.CheckRedirect
		client = &via
	}
	res, e := client.Do(req)
	if e != nil {
		return SendResult{Retry: true, Detail: "连接失败或超时"}
	}
	defer res.Body.Close()
	data, readErr := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	var body struct {
		OK         bool `json:"ok"`
		Code       *int `json:"code"`
		ErrCode    *int `json:"errcode"`
		Parameters struct {
			RetryAfter int `json:"retry_after"`
		} `json:"parameters"`
	}
	decoded := json.Unmarshal(data, &body) == nil
	accepted := false
	switch ch.Kind {
	case "telegram":
		accepted = decoded && body.OK
	case "bark":
		accepted = decoded && body.Code != nil && *body.Code == 200
	case "feishu":
		accepted = decoded && body.Code != nil && *body.Code == 0
	case "wecom", "dingtalk":
		accepted = decoded && body.ErrCode != nil && *body.ErrCode == 0
	case "slack":
		accepted = strings.TrimSpace(string(data)) == "ok"
	case "discord":
		accepted = res.StatusCode == 204
	case "webhook":
		accepted = true
	}
	if res.StatusCode >= 200 && res.StatusCode < 300 && readErr == nil && accepted {
		return SendResult{Accepted: true, Detail: "渠道已接受消息"}
	}
	return SendResult{Retry: readErr != nil || res.StatusCode == 429 || res.StatusCode >= 500, Delay: time.Duration(min(max(body.Parameters.RetryAfter, 0), 86400)) * time.Second, Detail: fmt.Sprintf("渠道未接受消息（HTTP %d）", res.StatusCode)}
}

// Resolve once and connect to a checked address so DNS rebinding cannot send
// a proxy CONNECT request to a private or special-purpose endpoint.
func dialPublicProxy(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	denied := errors.New("proxy must resolve to public addresses")
	if len(ips) == 0 {
		return nil, denied
	}
	for _, ip := range ips {
		if !v1.RealityPublicIP(ip.Unmap()) {
			return nil, denied
		}
	}
	dialer := net.Dialer{Timeout: 5 * time.Second}
	for _, ip := range ips {
		var conn net.Conn
		conn, err = dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
	}
	return nil, err
}
