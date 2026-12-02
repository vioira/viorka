package subscription

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/vioira/viorka/internal/proxy"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func requiresHybridKeyShare(n ClientNode) bool {
	return n.Protocol == "vless" && n.Engine == "xray" && xrayAtLeast(n.EngineVersion, [3]int{26, 9, 8})
}

func (n ClientNode) validConnection() bool {
	if !proxy.ValidHost(n.Host) || n.Port < 1 || n.Port > 65535 {
		return false
	}
	switch n.Protocol {
	case "vless":
		return n.UUID != "" && proxy.ValidHost(n.ServerName) && n.PublicKey != "" && n.ShortID != ""
	case "shadowsocks":
		return v1.ValidShadowsocksPassword(n.Method, n.Password)
	case "http", "socks5":
		return n.Username != "" && n.Password != ""
	case "tuic", "hysteria2":
		return n.Password != "" && proxy.ValidHost(n.ServerName) && (n.Protocol == "hysteria2" || n.UUID != "")
	}
	return false
}

// ParseClientLink reads Panel-generated client credentials and validates the
// final link list after template transformations. Errors never contain the URL.
func ParseClientLink(raw string) (ClientNode, error) {
	u, err := url.Parse(raw)
	if err != nil || u.User == nil || (u.Path != "" && u.Path != "/") {
		return ClientNode{}, ErrInvalid
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		return ClientNode{}, ErrInvalid
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return ClientNode{}, ErrInvalid
	}
	n := ClientNode{Protocol: u.Scheme, Host: u.Hostname(), Port: port}
	user := u.User.Username()
	password, hasPassword := u.User.Password()
	switch u.Scheme {
	case "vless":
		if hasPassword || q.Get("security") != "reality" || q.Get("flow") != "xtls-rprx-vision" {
			return ClientNode{}, ErrInvalid
		}
		n.UUID, n.ServerName, n.PublicKey, n.ShortID = user, q.Get("sni"), q.Get("pbk"), q.Get("sid")
	case "ss":
		if u.RawQuery != "" {
			return ClientNode{}, ErrInvalid
		}
		n.Protocol = "shadowsocks"
		n.Method, n.Password, err = proxy.DecodeShadowsocksUserInfo(u.User)
	case "socks5", "http":
		if u.RawQuery != "" {
			return ClientNode{}, ErrInvalid
		}
		n.Username, n.Password = user, password
	case "tuic":
		n.UUID, n.Password, n.ServerName = user, password, q.Get("sni")
	case "hysteria2":
		if hasPassword {
			return ClientNode{}, ErrInvalid
		}
		n.Password, n.ServerName = user, q.Get("sni")
	}
	if err != nil || !n.validConnection() {
		return ClientNode{}, ErrInvalid
	}
	return n, nil
}

func (n ClientNode) shareLink(name string) string {
	u := url.URL{Scheme: n.Protocol, Host: net.JoinHostPort(n.Host, strconv.Itoa(n.Port)), Fragment: name}
	q := url.Values{}
	switch n.Protocol {
	case "vless":
		u.User = url.User(n.UUID)
		q = url.Values{
			"encryption": {"none"}, "security": {"reality"}, "type": {"tcp"}, "flow": {"xtls-rprx-vision"},
			"sni": {n.ServerName}, "fp": {"chrome"}, "pbk": {n.PublicKey}, "sid": {n.ShortID},
		}
		if requiresHybridKeyShare(n) {
			q.Set("support-x25519mlkem768", "true")
		}
	case "shadowsocks":
		u.Scheme, u.User = "ss", proxy.ShadowsocksUserInfo(n.Method, n.Password)
	case "http", "socks5":
		u.User = url.UserPassword(n.Username, n.Password)
	case "hysteria2":
		u.User = url.User(n.Password)
		q.Set("sni", n.ServerName)
	case "tuic":
		u.User = url.UserPassword(n.UUID, n.Password)
		q.Set("sni", n.ServerName)
		q.Set("alpn", "h3")
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func renderShareLinks(nodes []ClientNode, names []string) []byte {
	links := make([]string, len(nodes))
	for i, n := range nodes {
		links[i] = n.shareLink(names[i])
	}
	return []byte(strings.Join(links, "\n"))
}

func validateShareLinks(body []byte) error {
	for line := range bytes.SplitSeq(bytes.TrimSpace(body), []byte("\n")) {
		if _, err := ParseClientLink(string(bytes.TrimSuffix(line, []byte("\r")))); err != nil {
			return fmt.Errorf("%w: 订阅包含无效的节点链接", ErrInvalid)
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
