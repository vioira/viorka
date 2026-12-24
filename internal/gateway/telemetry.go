package gateway

import (
	"context"
	"errors"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/monitoring"
	"github.com/vioira/viorka/internal/realtime"
	v1 "github.com/vioira/viorka/protocol/v1"
)

type telemetryRepository interface {
	TelemetrySettings(context.Context, string) (v1.TelemetrySettings, error)
	ReserveProbeDelivery(context.Context, string, uint64, string, bool) (uint64, error)
	RecordTelemetrySettingsResult(context.Context, string, v1.TelemetrySettingsResult) error
}

// ConfigureTelemetry wires the telemetry ingress before accepting connections.
func (g *Gateway) ConfigureTelemetry(ingress *monitoring.TelemetryIngress) {
	g.telemetry = ingress
	ingress.SetNotifier(func(node string) {
		if g.events != nil {
			g.events.Publish(realtime.Change{Kind: "metrics", NodeID: node})
		}
	})
}

type telemetrySession struct {
	settingsSentAt                   time.Time
	clockSkewUntil                   time.Time
	clockSkewSeconds                 int64
	probeStatusEnabled               bool
	probeStatus                      *v1.TelemetryProbeStatus
	reportingPaused                  bool
	rejectionWindow                  time.Time
	rejectionCount                   int
	authorizedHash                   string
	authorizedUntil                  time.Time
	authorizedGeneration             uint64
	activationAck                    bool
	icmpProbes                       bool
	expandedTCPProbes                bool
	tcpProbeConcurrency              bool
	tcpProbeSettingsSupported        bool
	tcpProbeSettingsUnsupported      bool
	tcpProbeSupported                bool
	userTraffic                      bool
	serviceActivity                  bool
	resourcesSupported               bool
	slowUptimeSupported              bool
	historyReplaySupported           bool
	dailyTrafficSupported            bool
	dailyTrafficReconcile            bool
	trafficSupported                 bool
	demand                           telemetryDemandState
	ingress                          *monitoring.TelemetryIngress
	repo                             telemetryRepository
	node, token, generation, pending string
	expires, pendingAt               time.Time
	settings                         v1.TelemetrySettings
	applied                          bool
}

// prepareSettings records the subset selected for this revision, not the
// capabilities themselves. For example, adding ICMP support on a TCP-only
// node does not change the wire settings.
func (t *telemetrySession) prepareSettings(ctx context.Context) (v1.TelemetrySettings, error) {
	settings, err := t.repo.TelemetrySettings(ctx, t.node)
	if err != nil {
		return settings, err
	}
	if err = settings.Validate(); err != nil {
		return settings, err
	}
	if settings.Traffic != nil && !t.trafficSupported {
		return settings, errors.New("agent does not support traffic settings")
	}
	delivery := "full"
	concurrencyDelivered := false
	t.tcpProbeSettingsUnsupported = !t.tcpProbeSettingsSupported && (t.tcpProbeSupported || settings.TcpProbe != nil)
	if t.tcpProbeSettingsSupported {
		if settings.TcpProbe == nil {
			settings.TcpProbe = &v1.TelemetryTCPProbeSettings{Targets: []string{}, UseGlobal: true}
		} else if !t.icmpProbes {
			projected := settings.TcpProbe.TCPOnly()
			if len(projected.Targets) != len(settings.TcpProbe.Targets) {
				delivery = "tcp_only"
				settings.TcpProbe = &projected
				t.tcpProbeSettingsUnsupported = true
			}
		}
		if !t.expandedTCPProbes && len(settings.TcpProbe.Targets) > 3 {
			// Keep legacy telemetry active, while recording that the desired revision could not be fully applied.
			legacy := *settings.TcpProbe
			legacy.Targets = legacy.Targets[:3]
			if len(legacy.Names) > 3 {
				legacy.Names = legacy.Names[:3]
			}
			if delivery == "tcp_only" {
				delivery = "tcp_first_three"
			} else {
				delivery = "first_three"
			}
			settings.TcpProbe = &legacy
			t.tcpProbeSettingsUnsupported = true
		}
		if settings.TcpProbe.Concurrency != 0 || settings.TcpProbe.LowResourceConcurrency != 0 {
			if t.tcpProbeConcurrency {
				concurrencyDelivered = true
			} else {
				legacy := *settings.TcpProbe
				legacy.Concurrency, legacy.LowResourceConcurrency = 0, 0
				settings.TcpProbe = &legacy
				t.tcpProbeSettingsUnsupported = true
			}
		}
	} else {
		delivery = "omitted"
		settings.TcpProbe = nil
	}
	// Capabilities are fixed for the session. Reserve once per revision,
	// before sending, even when the previous receipt was lost.
	if settings.Revision != t.settings.Revision {
		settings.Revision, err = t.repo.ReserveProbeDelivery(ctx, t.node, settings.Revision, delivery, concurrencyDelivered)
	}
	return settings, err
}

func (t *telemetrySession) push(ctx context.Context, send func(v1.Envelope) error, initial bool) error {
	settings, err := t.prepareSettings(ctx)
	if errors.Is(err, auth.ErrConflict) {
		// A concurrent administrator edit won the race with reservation.
		// Project the new revision instead of sending the obsolete one.
		settings, err = t.prepareSettings(ctx)
	}
	if err != nil {
		return err
	}
	if !initial && settings.Revision == t.settings.Revision {
		return nil
	}
	kind := "node.settings.v3"
	var payload any = settings
	if initial {
		kind = "node.telemetry.ready"
		payload = v1.TelemetryReady{ProbeStatus: t.probeStatusEnabled, WebsocketOnly: true, HistoryReplay: t.historyReplaySupported, UserTraffic: t.userTraffic, ServiceActivity: t.serviceActivity, Resources: t.resourcesSupported, IcmpProbe: t.icmpProbes && t.tcpProbeSupported, SlowUptime: t.slowUptimeSupported, DailyTraffic: t.dailyTrafficSupported, DailyTrafficReconcile: t.dailyTrafficReconcile, TcpProbe: t.tcpProbeSupported, SessionGeneration: t.generation, Settings: &settings, ActivationAck: t.activationAck}
	}
	message := v1.Message(kind, t.node, auth.Random(), payload)
	if err = send(message); err != nil {
		return err
	}
	t.settings = settings
	t.pending = message.MessageID
	t.settingsSentAt = message.SentAt
	t.pendingAt = time.Now()
	return nil
}
func (t *telemetrySession) result(ctx context.Context, e v1.Envelope) error {
	received := time.Now()
	if e.Revision != nil || e.CorrelationID == "" || v1.ValidateTelemetryJSON(e.Payload, "TelemetrySettingsResult", false) != nil {
		return v1.ErrTelemetryPayload
	}
	var result v1.TelemetrySettingsResult
	if v1.DecodeTelemetry(e.Payload, &result, false) != nil || result.Validate() != nil {
		return v1.ErrTelemetryPayload
	}
	if e.CorrelationID != t.pending {
		return nil
	}
	if result.Revision != t.settings.Revision {
		return v1.ErrTelemetryPayload
	}
	if t.probeStatusEnabled && result.State == "applied" {
		report, policy := result.ProbeStatus, t.settings.TcpProbe
		if report == nil || policy == nil || (report.Source == "node") == policy.UseGlobal ||
			report.Source != "local" && report.Count != uint64(len(policy.Targets)) {
			return v1.ErrTelemetryPayload
		}
	} else if result.ProbeStatus != nil {
		return v1.ErrTelemetryPayload
	}
	// A local target list can change without a Panel settings revision.
	// Publish the report only on the negotiated session, never on the
	// durable receipt reused across reconnects.
	recorded := result
	recorded.ProbeStatus = nil
	if t.tcpProbeSettingsUnsupported && result.State == "applied" {
		recorded.State = "failed"
		recorded.ErrorCode = "invalid_settings"
	}
	if err := t.repo.RecordTelemetrySettingsResult(ctx, t.node, recorded); err != nil {
		return err
	}
	t.pending = ""
	if result.State != "applied" {
		return nil
	}
	caps := monitoring.TelemetryCapabilities{HistoryReplay: t.historyReplaySupported, UserTraffic: t.userTraffic, ServiceActivity: t.serviceActivity, Resources: t.resourcesSupported, ICMPProbe: t.icmpProbes, TCPProbe: t.tcpProbeSupported, DailyTraffic: t.dailyTrafficSupported, DailyTrafficReconcile: t.dailyTrafficReconcile, SlowUptime: t.slowUptimeSupported}
	if err := t.ingress.Activate(t.node, auth.Hash(t.token), t.generation, t.expires, t.settings, time.Now(), caps); err != nil {
		return err
	}
	t.probeStatus = result.ProbeStatus
	t.observeClock(t.settingsSentAt, e.SentAt, received)
	t.applied = true
	return nil
}

// Only correlated control replies bracket the Agent's timestamp. Metrics can
// be queued or replayed, so their sampling delay is not a clock measurement.
func (t *telemetrySession) observeClock(sent, agent, received time.Time) {
	rtt := received.Sub(sent)
	if sent.IsZero() || agent.IsZero() || rtt < 0 || rtt > 2*time.Second {
		return
	}
	// With a short round trip the midpoint's uncertainty is at most one second.
	offset := agent.Sub(sent.Add(rtt / 2))
	t.clockSkewSeconds = 0
	if offset.Abs() >= 5*time.Second {
		t.clockSkewSeconds = int64(offset.Round(time.Second) / time.Second)
		t.clockSkewUntil = received.Add(90 * time.Second)
	}
}

// A cache entry belongs only to this connection and exact bearer. Store
// invalidation precedes commit and cold reads use the single writer connection.
func (t *telemetrySession) authenticate(ctx context.Context, a *auth.Agents, hash string, now time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	generation, cacheable := a.SessionGeneration(t.node)
	if cacheable && hash == t.authorizedHash && t.authorizedGeneration == generation && now.Before(t.authorizedUntil) {
		return nil
	}
	t.authorizedHash = ""
	node, expiry, err := a.Authenticate(ctx, t.token)
	if err != nil {
		return err
	}
	if node != t.node {
		return auth.ErrUnauthorized
	}
	if cacheable {
		t.authorizedHash, t.authorizedGeneration = hash, generation
		t.authorizedUntil = now.Add(time.Minute)
		if expiry.Before(t.authorizedUntil) {
			t.authorizedUntil = expiry
		}
	}
	return nil
}

func (t *telemetrySession) receive(ctx context.Context, a *auth.Agents, e v1.Envelope, send func(v1.Envelope) error) error {
	if !t.applied || e.Type != "node.metrics.v3" || e.NodeID != t.node || !v1.ValidTelemetryID(e.MessageID) || e.Revision != nil || e.CorrelationID != "" {
		return v1.ErrTelemetryPayload
	}
	hash := auth.Hash(t.token)
	now := time.Now()
	if err := t.authenticate(ctx, a, hash, now); err != nil {
		return err
	}
	realtime := t.demand.mode == "realtime" && t.demandError(now) == ""
	receipt, err := t.ingress.ReceiveWebSocket(ctx, t.node, hash, t.generation, e.MessageID, e.Payload, realtime, now)
	if err != nil {
		if receipt.BatchID == "" {
			return err
		}
		// Bound reply amplification independently of admission credits. Even
		// a sender ignoring backoff cannot monopolize the control writer.
		if now.Sub(t.rejectionWindow) >= time.Minute {
			t.rejectionWindow, t.rejectionCount = now, 0
		}
		if t.rejectionCount >= 120 {
			return nil
		}
		t.rejectionCount++
		receipt = v1.TelemetryReceipt{BatchID: e.MessageID, State: "rejected", ErrorCode: "invalid_batch"}
		switch {
		case errors.Is(err, monitoring.ErrTelemetryRun), errors.Is(err, monitoring.ErrTelemetrySession):
			receipt.ErrorCode = "stale_session"
		case errors.Is(err, monitoring.ErrTelemetryOverloaded):
			receipt.ErrorCode = "overloaded"
		case errors.Is(err, monitoring.ErrTelemetryRate):
			receipt.ErrorCode = "rate_limited"
		}
		if receipt.ErrorCode == "overloaded" || receipt.ErrorCode == "rate_limited" {
			t.reportingPaused = true
		}
	} else {
		t.reportingPaused = false
	}
	reply := v1.Message("node.metrics.receipt", t.node, auth.Random(), receipt)
	reply.CorrelationID = e.MessageID
	return send(reply)
}

// NotifyTelemetrySettings does not disturb management-only connections when an
// administrator prepares v3 desired settings for a future Agent upgrade.
func (g *Gateway) NotifyTelemetrySettings(node string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.telemetryNodes[node] {
		return
	}
	if wake := g.settingsWake[node]; wake != nil {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
}

// NotifyAllSettings wakes existing sessions after global settings change.
func (g *Gateway) NotifyAllSettings() {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, wake := range g.settingsWake {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
}
