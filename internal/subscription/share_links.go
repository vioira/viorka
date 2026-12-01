package subscription

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
)

func requiresHybridKeyShare(n ClientNode) bool {
	return n.Engine == "xray" && xrayAtLeast(n.EngineVersion, [3]int{26, 9, 8})
}

// Share links use the public entry point even when the credentials come from a relay landing.
func renderShareLinks(nodes []ClientNode, names []string) []byte {
	var links strings.Builder
	for i, n := range nodes {
		query := url.Values{
			"encryption": {"none"}, "security": {"reality"}, "type": {"tcp"}, "flow": {"xtls-rprx-vision"},
			"sni": {n.ServerName}, "fp": {"chrome"}, "pbk": {n.PublicKey}, "sid": {n.ShortID},
		}
		if requiresHybridKeyShare(n) {
			query.Set("support-x25519mlkem768", "true")
		}
		u := url.URL{Scheme: "vless", User: url.User(n.UUID), Host: net.JoinHostPort(n.Host, strconv.Itoa(n.Port)), RawQuery: query.Encode(), Fragment: names[i]}
		if i > 0 {
			links.WriteByte('\n')
		}
		links.WriteString(u.String())
	}
	return []byte(links.String())
}

func validateShareLinks(body []byte) error {
	invalid := fmt.Errorf("%w: 订阅必须包含有效的 VLESS 节点链接", ErrInvalid)
	body = bytes.TrimSpace(body)
	if len(body) == 0 {
		return invalid
	}
	for line := range bytes.SplitSeq(body, []byte("\n")) {
		u, err := url.Parse(string(bytes.TrimSuffix(line, []byte("\r"))))
		if err != nil || u.Scheme != "vless" || u.User == nil || u.User.Username() == "" || u.Hostname() == "" || (u.Path != "" && u.Path != "/") {
			return invalid
		}
		port, err := strconv.Atoi(u.Port())
		if _, hasPassword := u.User.Password(); hasPassword || err != nil || port < 1 || port > 65535 {
			return invalid
		}
		q, err := url.ParseQuery(u.RawQuery)
		if err != nil || q.Get("security") != "reality" || q.Get("flow") != "xtls-rprx-vision" || q.Get("sni") == "" || q.Get("pbk") == "" || q.Get("sid") == "" {
			return invalid
		}
	}
	return nil
}

func encodeShareLinks(body []byte) ([]byte, error) {
	length := base64.StdEncoding.EncodedLen(len(body))
	if length > MaxConfigSize {
		return nil, fmt.Errorf("%w: Base64 订阅超过 2 MiB", ErrInvalid)
	}
	encoded := make([]byte, length)
	base64.StdEncoding.Encode(encoded, body)
	return encoded, nil
}
