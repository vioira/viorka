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

// ValidConnection validates client parameters and credentials without making
// a network request or serializing a share link.
func (n ClientNode) ValidConnection() bool {
	if n.ObfsPassword != "" && (n.Protocol != "hysteria2" || !v1.ValidHysteria2ObfsPassword(n.ObfsPassword) || n.ObfsPassword == n.Password) {
		return false
	}
	if n.HoppingPorts != "" || n.HopInterval != 0 {
		if _, ok := v1.ParseHoppingPorts(n.HoppingPorts); !ok || n.Protocol != "hysteria2" || n.Relay || n.HopInterval < 5 || n.HopInterval > 86400 {
			return false
		}
	}
	if !proxy.ValidHost(n.Host) || n.Port < 1 || n.Port > 65535 {
		return false
	}
	switch n.Protocol {
	case "vless":
		return n.UUID != "" && proxy.ValidHost(n.ServerName) && n.PublicKey != "" && n.ShortID != ""
	case "shadowsocks":
		if n.usesShadowsocksIdentityHeader() {
			server, user, pair := strings.Cut(n.Password, ":")
			return pair && server != user && v1.ValidShadowsocksPassword(n.Method, server) && v1.ValidShadowsocksPassword(n.Method, user)
		}
		if n.SharedUsers && n.Method == "2022-blake3-chacha20-poly1305" {
			return false
		}
		return v1.ValidShadowsocksPassword(n.Method, n.Password)
	case "http", "socks5":
		return n.Username != "" && n.Password != ""
	case "tuic", "hysteria2":
		return n.Password != "" && proxy.ValidHost(n.ServerName) && (n.Protocol == "hysteria2" || n.UUID != "")
	}
	return false
}

// Shared endpoint metadata can precede decryption of the client's credentials.
// Parsed SIP002 links carry the identity PSK and user PSK in the password alone.
func (n ClientNode) usesShadowsocksIdentityHeader() bool {
	return n.Protocol == "shadowsocks" && (n.Method == "2022-blake3-aes-128-gcm" || n.Method == "2022-blake3-aes-256-gcm") &&
		(n.SharedUsers || strings.Contains(n.Password, ":"))
}

// ParseClientLink reads Panel-generated client credentials and validates the
// final link list after template transformations. Errors never contain the URL.
func ParseClientLink(raw string) (ClientNode, error) {
	// net/url accepts only decimal ports. Isolate the Hy2 authority before
	// parsing the URL so commas in a password or fragment never become ports.
	var hopping string
	if rest, ok := strings.CutPrefix(raw, "hysteria2://"); ok {
		end := strings.IndexAny(rest, "/?#")
		if end < 0 {
			end = len(rest)
		}
		authority := rest[:end]
		i := strings.LastIndexByte(authority, ':')
		if i > strings.LastIndexByte(authority, '@') && strings.ContainsAny(authority[i+1:], ",-") {
			hopping = authority[i+1:]
			ranges, valid := v1.ParseHoppingPorts(hopping)
			if !valid {
				return ClientNode{}, ErrInvalid
			}
			raw = "hysteria2://" + authority[:i+1] + strconv.Itoa(ranges[0].Start) + rest[end:]
		}
	}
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
	if q.Has("obfs") || q.Has("obfs-password") {
		if u.Scheme != "hysteria2" || len(q["obfs"]) != 1 || q.Get("obfs") != "salamander" ||
			len(q["obfs-password"]) != 1 || q.Get("obfs-password") == "" {
			return ClientNode{}, ErrInvalid
		}
		n.ObfsPassword = q.Get("obfs-password")
	}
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
		if hopping != "" {
			n.HoppingPorts, n.HopInterval = hopping, 30
		}
	}
	if err != nil || !n.ValidConnection() {
		return ClientNode{}, ErrInvalid
	}
	return n, nil
}

// ConnectionLink returns the same client URI used by link-based subscriptions.
func (n ClientNode) ConnectionLink() (string, error) {
	if !n.ValidConnection() {
		return "", ErrNoServices
	}
	return n.shareLink(n.Name), nil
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
		u.Scheme = "ss"
		if n.usesShadowsocksIdentityHeader() {
			// SIP002 requires percent encoding for AEAD-2022 userinfo. In
			// particular, url.UserPassword leaves the base64 '+' unescaped.
			authority := strings.TrimPrefix(u.String(), "ss://")
			return "ss://" + n.Method + ":" + url.QueryEscape(n.Password) + "@" + authority
		}
		u.User = proxy.ShadowsocksUserInfo(n.Method, n.Password)
	case "http", "socks5":
		u.User = url.UserPassword(n.Username, n.Password)
	case "hysteria2":
		u.User = url.User(n.Password)
		if n.ObfsPassword != "" {
			q.Set("obfs", "salamander")
			q.Set("obfs-password", n.ObfsPassword)
		}
		if n.HoppingPorts != "" {
			u.Host = net.JoinHostPort(n.Host, n.HoppingPorts)
		}
		q.Set("sni", n.ServerName)
	case "tuic":
		u.User = url.UserPassword(n.UUID, n.Password)
		q.Set("sni", n.ServerName)
		q.Set("alpn", "h3")
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func renderShareLinks(format string, nodes []ClientNode, names []string) []byte {
	links := make([]string, len(nodes))
	for i, n := range nodes {
		if format == Shadowrocket {
			n.HoppingPorts, n.HopInterval = "", 0
		}
		links[i] = n.shareLink(names[i])
	}
	return []byte(strings.Join(links, "\n"))
}

func validateShareLinks(format string, body []byte) error {
	for line := range bytes.SplitSeq(bytes.TrimSpace(body), []byte("\n")) {
		node, err := ParseClientLink(string(bytes.TrimSuffix(line, []byte("\r"))))
		if err != nil || (node.usesShadowsocksIdentityHeader() && !Compatible(format, node)) {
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
