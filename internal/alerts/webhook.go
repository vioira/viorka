package alerts

import (
	"encoding/json"
	"net/http"
	"net/netip"
	"net/url"
	"strings"

	v1 "github.com/vioira/viorka/protocol/v1"
)

var publicWebhookTransport = func() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = nil
	t.DialContext = dialPublicProxy
	return t
}()

type signedWebhook struct {
	URL string `json:"url"`
	Key string `json:"key"`
}

func publicHost(host string) bool {
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.Zone() == "" && v1.RealityPublicIP(ip.Unmap())
	}
	return v1.RealityDNSName(host)
}

func webhookURL(raw string) (*url.URL, bool) {
	if len(raw) > 2048 || strings.ContainsAny(raw, "\r\n\\") {
		return nil, false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" || !publicHost(u.Hostname()) {
		return nil, false
	}
	return u, true
}

func parseSignedWebhook(secret string) (signedWebhook, bool) {
	var hook signedWebhook
	if len(secret) > 4096 || json.Unmarshal([]byte(secret), &hook) != nil || len(hook.Key) < 16 || len(hook.Key) > 256 {
		return hook, false
	}
	_, ok := webhookURL(hook.URL)
	return hook, ok
}

func validBotURL(kind, raw string) bool {
	u, ok := webhookURL(raw)
	if !ok || u.Port() != "" || u.RawPath != "" {
		return false
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return false
	}
	pathParts := func(prefix string, count int) bool {
		suffix, found := strings.CutPrefix(u.Path, prefix)
		parts := strings.Split(suffix, "/")
		if !found || len(parts) != count {
			return false
		}
		for _, part := range parts {
			if part == "" || part == "." || part == ".." {
				return false
			}
		}
		return true
	}
	switch kind {
	case "feishu":
		return u.Host == "open.feishu.cn" && pathParts("/open-apis/bot/v2/hook/", 1) && u.RawQuery == ""
	case "dingtalk":
		return u.Host == "oapi.dingtalk.com" && u.Path == "/robot/send" && len(q) == 1 && len(q["access_token"]) == 1 && q.Get("access_token") != ""
	case "wecom":
		return u.Host == "qyapi.weixin.qq.com" && u.Path == "/cgi-bin/webhook/send" && len(q) == 1 && len(q["key"]) == 1 && q.Get("key") != ""
	case "discord":
		return u.Host == "discord.com" && pathParts("/api/webhooks/", 2) && u.RawQuery == ""
	case "slack":
		return (u.Host == "hooks.slack.com" || u.Host == "hooks.slack-gov.com") && pathParts("/services/", 3) && u.RawQuery == ""
	default:
		return false
	}
}
