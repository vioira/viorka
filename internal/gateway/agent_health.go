package gateway

import (
	"slices"
	"time"

	"github.com/vioira/viorka/internal/agentupdate"
	"github.com/vioira/viorka/internal/monitoring"
	"github.com/vioira/viorka/internal/realtime"
	v1 "github.com/vioira/viorka/protocol/v1"
)

// The registry holds one immutable snapshot per authenticated management session.
// Only known capabilities cross into browser responses, never raw hello strings.
func sessionHealth(h v1.Hello, ack v1.HelloAck, now time.Time) monitoring.AgentHealth {
	result := monitoring.AgentHealth{ConnectedAt: &now, DiagnosticsEnabled: ack.Diagnostics, Capabilities: []string{}}
	for _, name := range []string{
		v1.EngineCapability, v1.EngineRecoveryCapability, v1.Hysteria2Capability, v1.Hysteria2OptionsCapability, v1.Hysteria2HoppingCapability, v1.TUICCapability, v1.SOCKS5InboundCapability, v1.HTTPInboundCapability, v1.ShadowsocksInboundCapability, v1.ShadowsocksOutboundCapability, v1.RealmUDPCapability,
		v1.TrafficCapability, v1.DailyTrafficCapability, v1.EngineUserCapability, v1.EngineSingboxUserCapability, v1.EngineSingboxAdmissionCapability, v1.EngineRelayAdmissionCapability, v1.TelemetryCapability,
	} {
		if slices.Contains(h.Capabilities, name) {
			result.Capabilities = append(result.Capabilities, name)
		}
	}
	if ack.ServiceMeter {
		result.Capabilities = append(result.Capabilities, v1.EngineServiceMeterCapability)
		result.ServiceMeter = v1.ServiceMeterWaiting
	}
	if agentupdate.Supported(h) {
		result.Capabilities = append(result.Capabilities, v1.AgentUpdateCapability)
		if slices.Contains(h.Capabilities, v1.UpdateDeliveryCapability) {
			result.Capabilities = append(result.Capabilities, v1.UpdateDeliveryCapability)
		}
	}
	return result
}

func (g *Gateway) AgentHealth(node string) monitoring.AgentHealth {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.health[node]
}

func (g *Gateway) publishHealth(node string, health monitoring.AgentHealth) {
	g.mu.Lock()
	g.health[node] = health
	g.mu.Unlock()
	g.events.Publish(realtime.Change{Kind: "agent_health", NodeID: node})
}
