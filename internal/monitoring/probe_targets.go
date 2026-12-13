package monitoring

import (
	"slices"

	v1 "github.com/vioira/viorka/protocol/v1"
)

// ProbeTargetIndex maps validated observations back to the current configuration.
// Most history rows use the exact spelling and need no second address parse.
type ProbeTargetIndex struct {
	targets []string
	exact   map[string]int
	byKey   map[string]int
}

func IndexProbeTargets(targets []string) ProbeTargetIndex {
	index := ProbeTargetIndex{targets, make(map[string]int, len(targets)), make(map[string]int, len(targets))}
	for i, target := range targets {
		key, err := v1.ProbeTargetKey(target)
		if err != nil {
			continue
		}
		if _, seen := index.byKey[key]; !seen {
			index.byKey[key] = i
		}
		index.exact[target] = index.byKey[key]
	}
	return index
}

// Index returns the original target's position, or -1 for a retired target.
func (index ProbeTargetIndex) Index(target string) int {
	if i, ok := index.exact[target]; ok {
		return i
	}
	if key, err := v1.ProbeTargetKey(target); err == nil {
		if i, ok := index.byKey[key]; ok {
			return i
		}
	}
	return -1
}

// Match preserves configuration order and spelling, without mutating shared
// observations. Missing observations stay absent.
func (index ProbeTargetIndex) Match(probes []*v1.TelemetryTCPProbe) []*v1.TelemetryTCPProbe {
	matched := make([]*v1.TelemetryTCPProbe, len(index.targets))
	for _, probe := range probes {
		if probe == nil {
			continue
		}
		i := index.Index(probe.Target)
		if i < 0 || matched[i] != nil {
			continue
		}
		if probe.Target != index.targets[i] {
			copy := *probe
			copy.Target = index.targets[i]
			probe = &copy
		}
		matched[i] = probe
	}
	return slices.DeleteFunc(matched, func(probe *v1.TelemetryTCPProbe) bool { return probe == nil })
}
