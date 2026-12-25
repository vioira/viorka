package proxy

import (
	"strconv"
	"strings"
)

type PresetListQuery struct {
	Offset, Limit  int
	Search, Compat string
}

type OutboundListQuery struct {
	Offset, Limit    int
	Search, Protocol string
}

// The search projection follows the preset card, including its localized
// labels. Do not search arbitrary JSON (e.g. Short IDs or paths).
func (c PresetConfig) SearchText() string {
	protocol, transport := c.Protocol, c.Transport
	var subtitle string
	switch c.Protocol {
	case "socks5", "http":
		if c.Protocol == "http" {
			protocol = "HTTP 代理"
		}
		subtitle = "明文代理"
	case "shadowsocks":
		protocol = "Shadowsocks (SS)"
		subtitle = "加密方式 " + c.Method
	default:
		if c.Protocol == "tuic" {
			protocol = "TUIC v5"
		}
		switch c.Transport {
		case "tcp":
			transport = "TCP (RAW + Vision)"
		case "ws":
			transport = "WebSocket"
		case "quic":
			transport = "QUIC (UDP)"
		}
		switch {
		case c.Security == "reality" && c.Site == "external":
			subtitle = "握手目标 " + c.Target
		case c.Security == "reality":
			subtitle = "本节点站点"
		case c.CDNHost != "":
			subtitle = "CDN " + c.CDNHost
		case c.Transport == "quic" && c.CertificateID == "":
			subtitle = "在服务中选择证书"
		case c.Transport == "quic":
			subtitle = "默认证书 " + strings.Join(c.CertificateDomains, "、")
		case c.ServerName != "":
			subtitle = "SNI " + c.ServerName
		default:
			subtitle = "SNI 跟随节点"
		}
	}
	return strings.Join([]string{c.Name, protocol, strconv.Itoa(c.Port), subtitle, transport, c.Security, c.Fingerprint}, " ")
}

// Only the visible name, endpoint and protocol label are searchable. Matching
// credentials would expose them through the result count alone.
func (c OutboundConfig) SearchText() string {
	protocol := c.Type
	switch c.Type {
	case "socks":
		protocol = "SOCKS5"
	case "http":
		protocol = "HTTP CONNECT (明文)"
		if c.Tls {
			protocol = "HTTP CONNECT (TLS)"
		}
	case "vless":
		protocol = "VLESS TCP (无 TLS)"
		if c.Tls {
			protocol = "VLESS TCP + REALITY"
		}
	}
	return c.Name + " " + c.Server + ":" + strconv.FormatUint(c.ServerPort, 10) + " " + protocol
}
