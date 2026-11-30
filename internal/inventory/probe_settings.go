package inventory

import (
	"net"
	"net/netip"
	"strconv"
	"strings"

	v1 "github.com/vioira/viorka/protocol/v1"
)

// NodeTelemetrySettings carries the editable addresses alongside the effective
// settings used by the Agent and by history queries.
type NodeTelemetrySettings struct {
	v1.TelemetrySettings
	ProbeMethod string                        `json:"probe_method" enum:"icmp,tcp"`
	ProbeSource *v1.TelemetryTCPProbeSettings `json:"probe_source,omitempty"`
}

func ProbeTarget(target, method string) string {
	host, port, err := net.SplitHostPort(target)
	if strings.HasPrefix(target, v1.ICMPPrefix) {
		host, port = strings.TrimPrefix(target, v1.ICMPPrefix), "443"
	} else if err != nil {
		return ""
	}
	if method == "icmp" {
		return v1.ICMPPrefix + host
	}
	return net.JoinHostPort(host, port)
}

func EffectiveProbes(source *v1.TelemetryTCPProbeSettings, method string) *v1.TelemetryTCPProbeSettings {
	if source == nil {
		return nil
	}
	out := &v1.TelemetryTCPProbeSettings{UseGlobal: source.UseGlobal, Targets: []string{}}
	seen := map[string]bool{}
	for i, address := range source.Targets {
		target := ProbeTarget(address, method)
		host, port := strings.TrimPrefix(target, v1.ICMPPrefix), ""
		if method == "tcp" {
			host, port, _ = net.SplitHostPort(target)
			n, _ := strconv.Atoi(port)
			port = strconv.Itoa(n)
		}
		host = strings.ToLower(strings.TrimSuffix(host, "."))
		if ip, err := netip.ParseAddr(host); err == nil {
			host = ip.Unmap().String()
		}
		key := net.JoinHostPort(host, port)
		if seen[key] {
			continue
		}
		seen[key] = true
		out.Targets = append(out.Targets, target)
		if len(source.Names) > 0 {
			out.Names = append(out.Names, source.Names[i])
		}
	}
	return out
}
