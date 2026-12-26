package subscription

import (
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/vioira/viorka/internal/proxy"
	v1 "github.com/vioira/viorka/protocol/v1"
)

// Both resources contain one native policy per line, without profile sections.
func renderProxyList(format string, nodes []ClientNode, names []string) []byte {
	var b strings.Builder
	for i, n := range nodes {
		if format == Surge {
			proto := n.Protocol
			var options string
			switch n.Protocol {
			case "shadowsocks":
				proto = "ss"
				options = "encrypt-method=" + n.Method + ", password=" + n.Password
			case "socks5", "http":
				options = n.Username + ", " + n.Password
			case "hysteria2":
				options = "password=" + n.Password + ", sni=" + n.ServerName
				if n.ObfsPassword != "" {
					options += ", salamander-password=" + n.ObfsPassword
				}
				if n.HoppingPorts != "" {
					options += ", port-hopping=" + strings.ReplaceAll(n.HoppingPorts, ",", ";") + ", port-hopping-interval=" + strconv.Itoa(n.HopInterval)
				}
			case "tuic":
				proto = "tuic-v5"
				options = "uuid=" + n.UUID + ", password=" + n.Password + ", alpn=h3, sni=" + n.ServerName
			case "vless":
				options = fmt.Sprintf("username=%s, flow=xtls-rprx-vision, sni=%s, reality-public-key=%s, reality-short-id=%s", n.UUID, n.ServerName, n.PublicKey, n.ShortID)
			}
			fmt.Fprintf(&b, "%s = %s, %s, %d, %s\n", names[i], proto, n.Host, n.Port, options)
			continue
		}
		address := net.JoinHostPort(n.Host, strconv.Itoa(n.Port))
		var options string
		switch n.Protocol {
		case "shadowsocks":
			options = "method=" + n.Method + ", password=" + n.Password
		case "socks5", "http":
			options = "username=" + n.Username + ", password=" + n.Password
		case "vless":
			options = fmt.Sprintf("method=none, password=%s, obfs=over-tls, obfs-host=%s, reality-base64-pubkey=%s, reality-hex-shortid=%s, vless-flow=xtls-rprx-vision", n.UUID, n.ServerName, n.PublicKey, n.ShortID)
		}
		fmt.Fprintf(&b, "%s=%s, %s, udp-relay=false, tag=%s\n", n.Protocol, address, options, names[i])
	}
	return []byte(b.String())
}

func validateProxyList(format string, body []byte) error {
	found := false
	for line := range strings.SplitSeq(string(body), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") || strings.HasPrefix(line, "//") {
			continue
		}
		if !validProxyLine(format, line) {
			return fmt.Errorf("%w: %s 的节点行无效", ErrInvalid, format)
		}
		found = true
	}
	if !found {
		return fmt.Errorf("%w: 节点列表为空", ErrInvalid)
	}
	return nil
}

func validProxyLine(format, line string) bool {
	key, value, ok := strings.Cut(line, "=")
	if !ok {
		return false
	}
	key = strings.TrimSpace(key)
	fields := strings.Split(value, ",")
	var host, port, protocol string
	switch format {
	case Surge:
		if key == "" || len(fields) < 3 {
			return false
		}
		protocol = strings.TrimSpace(fields[0])
		host, port = strings.TrimSpace(fields[1]), strings.TrimSpace(fields[2])
		fields = fields[3:]
	case QuantumultX:
		protocol = key
		var err error
		host, port, err = net.SplitHostPort(strings.TrimSpace(fields[0]))
		if err != nil {
			return false
		}
		fields = fields[1:]
	default:
		return false
	}
	portNum, err := strconv.ParseUint(port, 10, 16)
	if err != nil || portNum == 0 || !proxy.ValidHost(host) {
		return false
	}
	if format == Surge && (protocol == "socks5" || protocol == "http") {
		if len(fields) < 2 || strings.TrimSpace(fields[0]) == "" || strings.TrimSpace(fields[1]) == "" {
			return false
		}
		fields = fields[2:]
	}
	params := make(map[string]string)
	for _, field := range fields {
		k, v, ok := strings.Cut(field, "=")
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if !ok || k == "" || v == "" || params[k] != "" {
			return false
		}
		params[k] = v
	}
	if format == QuantumultX && params["tag"] == "" {
		return false
	}
	switch protocol {
	case "ss":
		return format == Surge && v1.ValidShadowsocksPassword(params["encrypt-method"], params["password"])
	case "shadowsocks":
		return format == QuantumultX && v1.ValidShadowsocksPassword(params["method"], params["password"])
	case "http", "socks5":
		return format == Surge || params["username"] != "" && params["password"] != ""
	case "hysteria2", "tuic-v5":
		return format == Surge && params["password"] != "" && proxy.ValidHost(params["sni"]) && (protocol == "hysteria2" || params["uuid"] != "")
	case "vless":
	default:
		return false
	}
	if format == Surge {
		return params["username"] != "" && params["flow"] == "xtls-rprx-vision" && proxy.ValidHost(params["sni"]) &&
			params["reality-public-key"] != "" && params["reality-short-id"] != ""
	}
	return params["method"] == "none" && params["password"] != "" && params["obfs"] == "over-tls" &&
		proxy.ValidHost(params["obfs-host"]) && params["reality-base64-pubkey"] != "" && params["reality-hex-shortid"] != "" &&
		params["vless-flow"] == "xtls-rprx-vision" && params["tag"] != ""
}

// The install-config URL scheme expects a full profile. Use a group name
// distinct from every policy in the finalized (possibly customized) list.
func surgeInstallProfile(body []byte) []byte {
	used := map[string]bool{}
	for line := range strings.SplitSeq(string(body), "\n") {
		name, _, ok := strings.Cut(line, "=")
		if ok {
			used[strings.ToLower(strings.TrimSpace(name))] = true
		}
	}
	group := "Viorka"
	for i := 2; used[strings.ToLower(group)]; i++ {
		group = fmt.Sprintf("Viorka %d", i)
	}
	return []byte(fmt.Sprintf("[General]\n[Proxy]\n%s\n[Proxy Group]\n%s = select, include-all-proxies=true\n[Rule]\nFINAL,%s\n", body, group, group))
}
