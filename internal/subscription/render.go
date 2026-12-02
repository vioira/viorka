package subscription

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

const selectorName = "节点选择"

var privateNetworks = []string{
	"10.0.0.0/8", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12", "192.168.0.0/16",
	"::1/128", "fc00::/7", "fe80::/10",
}

// Compatible filters a published service before client selection and rendering.
func Compatible(format string, n ClientNode) bool {
	if n.Protocol != "vless" {
		// Native INI policy lists have unquoted, comma-delimited fields.
		if format == Surge || format == QuantumultX {
			for _, field := range []string{n.Username, n.Password, n.UUID} {
				if strings.TrimSpace(field) != field || strings.ContainsAny(field, ",#;\"\\") || strings.IndexFunc(field, unicode.IsControl) >= 0 {
					return false
				}
			}
		}
		switch n.Protocol {
		case "shadowsocks":
			if n.Method == "2022-blake3-chacha20-poly1305" {
				return format == Mihomo || format == SingBox || format == Generic
			}
			return true
		case "http", "socks5":
			return true
		case "hysteria2":
			return format != QuantumultX
		case "tuic":
			return format != Loon && format != QuantumultX
		default:
			return false
		}
	}
	if n.Engine != "xray" {
		return true
	}
	switch format {
	case Mihomo:
		return !xrayAtLeast(n.EngineVersion, [3]int{26, 7, 11})
	case SingBox:
		return !xrayAtLeast(n.EngineVersion, [3]int{26, 9, 8})
	default:
		return true
	}
}

func xrayAtLeast(version string, want [3]int) bool {
	parts := strings.Split(strings.TrimPrefix(version, "v"), ".")
	if len(parts) != 3 {
		return true // Unknown Xray versions are not advertised as compatible.
	}
	for i, part := range parts {
		v, err := strconv.Atoi(part)
		if err != nil || v < 0 {
			return true
		}
		if v != want[i] {
			return v > want[i]
		}
	}
	return true
}

// Render generates a client configuration or a remote proxy list. All nodes must already
// have passed resource authorization, publication, recovery and compatibility
// checks. No private key or unrelated service credential is accepted.
func Render(format string, port int, nodes []ClientNode) ([]byte, string, error) {
	body, contentType, err := renderConfig(format, port, nodes)
	if err != nil {
		return nil, "", err
	}
	body, err = finalizeConfig(format, body)
	return body, contentType, err
}

// Share links stay in plain text through template substitution, replacements and scripts.
func finalizeConfig(format string, body []byte) ([]byte, error) {
	if err := validateConfig(format, body); err != nil {
		return nil, err
	}
	if format == Shadowrocket || format == Generic {
		return encodeShareLinks(body)
	}
	return body, nil
}

func renderConfig(format string, port int, nodes []ClientNode) ([]byte, string, error) {
	if !ValidFormat(format) || port < 1 || port > 65535 {
		return nil, "", ErrInvalid
	}
	if len(nodes) == 0 || len(nodes) > MaxServices {
		return nil, "", ErrNoServices
	}
	for _, n := range nodes {
		if n.Name == "" || n.NodeID == "" || n.EngineID == "" || n.ServiceID == "" || !n.validConnection() || !Compatible(format, n) {
			return nil, "", ErrInvalid
		}
	}
	names := clientNames(nodes, format)
	switch format {
	case Mihomo, Stash:
		return renderClashYAML(format, port, nodes, names), "application/yaml; charset=utf-8", nil
	case SingBox:
		b, err := renderSingBox(nodes, names)
		return b, "application/json; charset=utf-8", err
	case Shadowrocket, Generic:
		return renderShareLinks(nodes, names), "text/plain; charset=utf-8", nil
	case Surge, QuantumultX:
		return renderProxyList(format, nodes, names), "text/plain; charset=utf-8", nil
	case Loon:
		return renderLoon(nodes, names), "text/plain; charset=utf-8", nil
	default:
		return nil, "", ErrInvalid
	}
}

// Client names are kept safe for Loon's comma-delimited configuration as well
// as YAML and JSON. Collision suffixes are derived from resource identity, not
// from secrets or ordering.
func clientNames(nodes []ClientNode, format string) []string {
	names := make([]string, len(nodes))
	count := make(map[string]int, len(nodes))
	shareLinks := format == Shadowrocket || format == Generic
	for i, n := range nodes {
		name := strings.Map(func(r rune) rune {
			if unicode.IsControl(r) || (!shareLinks && strings.ContainsRune(",=\"'\\[]#", r)) {
				return '_'
			}
			return r
		}, n.Name)
		if format == Surge {
			// Surge also recognizes semicolons and double slashes as comments.
			name = strings.ReplaceAll(strings.ReplaceAll(name, ";", "_"), "//", "__")
		}
		name = strings.TrimSpace(name)
		if name == "" {
			name = "服务"
		}
		names[i] = name
		count[strings.ToLower(name)]++
	}
	seen := map[string]bool{strings.ToLower(selectorName): true, "direct": true, "reject": true}
	for i, n := range nodes {
		key := strings.ToLower(names[i])
		if count[key] > 1 || seen[key] {
			hash := sha256.Sum256([]byte(n.NodeID + "\x00" + n.EngineID + "\x00" + n.ServiceID))
			names[i] += " (" + hex.EncodeToString(hash[:4]) + ")"
			key = strings.ToLower(names[i])
		}
		// Duplicate resource references are rejected before rendering. Still
		// disambiguate defensively if an eight-digit hash collides.
		if seen[key] {
			hash := sha256.Sum256([]byte(n.NodeID + "\x00" + n.EngineID + "\x00" + n.ServiceID))
			names[i] += "-" + hex.EncodeToString(hash[4:])
			key = strings.ToLower(names[i])
		}
		seen[key] = true
	}
	return names
}

// JSON quoted strings are also valid YAML double-quoted scalars. Using a
// serializer rather than interpolation prevents configuration injection.
func yamlString(v string) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func renderClashYAML(format string, port int, nodes []ClientNode, names []string) []byte {
	var b strings.Builder
	sniKey := "servername"
	if format == Stash {
		sniKey = "sni"
		b.WriteString("mode: rule\n")
	} else {
		fmt.Fprintf(&b, "mixed-port: %d\nallow-lan: false\nbind-address: %s\nmode: rule\nipv6: true\ndns:\n  enable: false\n", port, yamlString("127.0.0.1"))
	}
	b.WriteString("proxies:\n")
	for i, n := range nodes {
		if n.Protocol != "vless" {
			p := map[string]any{"name": names[i], "type": n.Protocol, "server": n.Host, "port": n.Port, "password": n.Password}
			switch n.Protocol {
			case "shadowsocks":
				p["type"], p["cipher"], p["udp"] = "ss", n.Method, false
			case "http", "socks5":
				p["username"] = n.Username
			case "hysteria2":
				p["sni"] = n.ServerName
				if format == Stash {
					p["auth"] = n.Password
					delete(p, "password")
				}
			case "tuic":
				p["sni"], p["uuid"], p["alpn"] = n.ServerName, n.UUID, []string{"h3"}
				if format == Stash {
					p["version"] = 5
				}
			}
			// JSON objects are YAML flow mappings, including for quoted credentials.
			entry, _ := json.Marshal(p)
			fmt.Fprintf(&b, "  - %s\n", entry)
			continue
		}
		fmt.Fprintf(&b, "  - name: %s\n    type: vless\n    server: %s\n    port: %d\n    uuid: %s\n    network: tcp\n    udp: false\n    tls: true\n    %s: %s\n    client-fingerprint: chrome\n    flow: xtls-rprx-vision\n    reality-opts:\n      public-key: %s\n      short-id: %s\n", yamlString(names[i]), yamlString(n.Host), n.Port, yamlString(n.UUID), sniKey, yamlString(n.ServerName), yamlString(n.PublicKey), yamlString(n.ShortID))
		if format == Stash && requiresHybridKeyShare(n) {
			b.WriteString("      support-x25519mlkem768: true\n")
		}
	}
	fmt.Fprintf(&b, "proxy-groups:\n  - name: %s\n    type: select\n    proxies:\n", yamlString(selectorName))
	for _, name := range names {
		fmt.Fprintf(&b, "      - %s\n", yamlString(name))
	}
	b.WriteString("      - DIRECT\nrules:\n")
	for _, network := range privateNetworks {
		kind := "IP-CIDR"
		if strings.Contains(network, ":") {
			kind = "IP-CIDR6"
		}
		fmt.Fprintf(&b, "  - %s\n", yamlString(kind+","+network+",DIRECT,no-resolve"))
	}
	fmt.Fprintf(&b, "  - %s\n", yamlString("MATCH,"+selectorName))
	return []byte(b.String())
}

func renderSingBox(nodes []ClientNode, names []string) ([]byte, error) {
	members := append(append([]string{}, names...), "direct")
	outbounds := []any{map[string]any{"type": "selector", "tag": selectorName, "outbounds": members, "default": names[0]}, map[string]any{"type": "direct", "tag": "direct"}}
	for i, n := range nodes {
		p := map[string]any{"type": n.Protocol, "tag": names[i], "server": n.Host, "server_port": n.Port}
		switch n.Protocol {
		case "vless":
			p["uuid"], p["flow"], p["network"] = n.UUID, "xtls-rprx-vision", "tcp"
			p["tls"] = map[string]any{"enabled": true, "server_name": n.ServerName,
				"utls":    map[string]any{"enabled": true, "fingerprint": "chrome"},
				"reality": map[string]any{"enabled": true, "public_key": n.PublicKey, "short_id": n.ShortID}}
		case "shadowsocks":
			p["method"], p["password"], p["network"] = n.Method, n.Password, "tcp"
		case "http", "socks5":
			p["username"], p["password"] = n.Username, n.Password
			if n.Protocol == "socks5" {
				p["type"], p["version"], p["network"] = "socks", "5", "tcp"
			}
		case "tuic", "hysteria2":
			p["password"] = n.Password
			p["tls"] = map[string]any{"enabled": true, "server_name": n.ServerName, "alpn": []string{"h3"}}
			if n.Protocol == "tuic" {
				p["uuid"] = n.UUID
			}
		}
		outbounds = append(outbounds, p)
	}
	config := map[string]any{
		"log":       map[string]any{"level": "warn"},
		"dns":       map[string]any{"servers": []any{map[string]any{"type": "local", "tag": "system-dns"}}, "final": "system-dns"},
		"inbounds":  []any{map[string]any{"type": "tun", "tag": "tun-in", "address": []string{"172.19.0.1/30", "fdfe:dcba:9876::1/126"}, "auto_route": true}},
		"outbounds": outbounds,
		"route": map[string]any{"auto_detect_interface": true, "default_domain_resolver": "system-dns",
			"rules": []any{map[string]any{"ip_is_private": true, "action": "route", "outbound": "direct"}}, "final": selectorName},
	}
	b, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

func renderLoon(nodes []ClientNode, names []string) []byte {
	var b strings.Builder
	b.WriteString("[General]\ndns-server = system\nudp-fallback-mode = REJECT\n\n[Proxy]\n")
	for i, n := range nodes {
		switch n.Protocol {
		case "shadowsocks":
			fmt.Fprintf(&b, "%s = Shadowsocks,%s,%d,%s,%s,udp=false\n", names[i], n.Host, n.Port, n.Method, strconv.Quote(n.Password))
		case "http", "socks5":
			fmt.Fprintf(&b, "%s = %s,%s,%d,%s,%s\n", names[i], n.Protocol, n.Host, n.Port, strconv.Quote(n.Username), strconv.Quote(n.Password))
		case "hysteria2":
			fmt.Fprintf(&b, "%s = Hysteria2,%s,%d,%s,sni=%s,alpn=h3\n", names[i], n.Host, n.Port, strconv.Quote(n.Password), n.ServerName)
		case "vless":
			fmt.Fprintf(&b, "%s = VLESS,%s,%d,%s,transport=tcp,flow=xtls-rprx-vision,public-key=%s,short-id=%s,over-tls=true,sni=%s,tls-profile=chrome,udp=false\n", names[i], n.Host, n.Port, strconv.Quote(n.UUID), strconv.Quote(n.PublicKey), n.ShortID, n.ServerName)
		}
	}
	fmt.Fprintf(&b, "\n[Proxy Group]\n%s = select, %s, DIRECT\n\n[Rule]\n", selectorName, strings.Join(names, ", "))
	for _, network := range privateNetworks {
		kind := "IP-CIDR"
		if strings.Contains(network, ":") {
			kind = "IP-CIDR6"
		}
		fmt.Fprintf(&b, "%s,%s,DIRECT,no-resolve\n", kind, network)
	}
	fmt.Fprintf(&b, "FINAL,%s\n", selectorName)
	return []byte(b.String())
}
