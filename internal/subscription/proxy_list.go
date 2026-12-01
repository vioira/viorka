package subscription

import (
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/vioira/viorka/internal/proxy"
)

// Both resources contain one native policy per line, without profile sections.
func renderProxyList(format string, nodes []ClientNode, names []string) []byte {
	var b strings.Builder
	for i, n := range nodes {
		if format == Surge {
			fmt.Fprintf(&b, "%s = vless, %s, %d, username=%s, flow=xtls-rprx-vision, sni=%s, reality-public-key=%s, reality-short-id=%s\n",
				names[i], n.Host, n.Port, n.UUID, n.ServerName, n.PublicKey, n.ShortID)
		} else {
			address := net.JoinHostPort(n.Host, strconv.Itoa(n.Port))
			fmt.Fprintf(&b, "vless=%s, method=none, password=%s, obfs=over-tls, obfs-host=%s, reality-base64-pubkey=%s, reality-hex-shortid=%s, vless-flow=xtls-rprx-vision, udp-relay=false, tag=%s\n",
				address, n.UUID, n.ServerName, n.PublicKey, n.ShortID, names[i])
		}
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
	var host, port string
	switch format {
	case Surge:
		if key == "" || len(fields) < 3 || strings.TrimSpace(fields[0]) != "vless" {
			return false
		}
		host, port = strings.TrimSpace(fields[1]), strings.TrimSpace(fields[2])
		fields = fields[3:]
	case QuantumultX:
		if key != "vless" {
			return false
		}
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
	params := make(map[string]string)
	for _, field := range fields {
		k, v, ok := strings.Cut(field, "=")
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if !ok || k == "" || v == "" || params[k] != "" {
			return false
		}
		params[k] = v
	}
	if format == Surge {
		return params["username"] != "" && params["flow"] == "xtls-rprx-vision" && proxy.ValidHost(params["sni"]) &&
			params["reality-public-key"] != "" && params["reality-short-id"] != ""
	}
	return params["method"] == "none" && params["password"] != "" && params["obfs"] == "over-tls" &&
		proxy.ValidHost(params["obfs-host"]) && params["reality-base64-pubkey"] != "" && params["reality-hex-shortid"] != "" &&
		params["vless-flow"] == "xtls-rprx-vision" && params["tag"] != ""
}
