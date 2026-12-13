package inventory

import (
	"net"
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
	host, icmp := strings.CutPrefix(target, v1.ICMPPrefix)
	if icmp == (method == "icmp") {
		return target
	}
	if icmp {
		return net.JoinHostPort(host, "443")
	}
	host, _, err := net.SplitHostPort(target)
	if err != nil {
		return ""
	}
	return v1.ICMPPrefix + host
}

// EffectiveProbes projects validated addresses in source order. Multiple TCP
// ports can become one ICMP target, which keeps the first spelling and name.
func EffectiveProbes(source *v1.TelemetryTCPProbeSettings, method string) *v1.TelemetryTCPProbeSettings {
	if source == nil {
		return nil
	}
	out := *source
	out.Targets, out.Names = []string{}, nil
	seen := map[string]bool{}
	for i, address := range source.Targets {
		target := ProbeTarget(address, method)
		key, err := v1.ProbeTargetKey(target)
		if err == nil && seen[key] {
			continue
		}
		seen[key] = true
		out.Targets = append(out.Targets, target)
		if len(source.Names) > 0 {
			out.Names = append(out.Names, source.Names[i])
		}
	}
	return &out
}
