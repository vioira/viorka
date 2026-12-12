package monitoring

import (
	"context"
	"errors"
	"log/slog"
	"reflect"
	"strings"
	"time"

	"github.com/vioira/viorka/internal/alerts"
	v1 "github.com/vioira/viorka/protocol/v1"
)

var ErrTelemetrySession = errors.New("telemetry session is not negotiated")
var ErrTelemetryRate = errors.New("telemetry admission rate exceeded")

type TelemetryCapabilities struct {
	HistoryReplay, DailyTrafficReconcile                                                   bool
	ICMPProbe, TCPProbe, DailyTraffic, SlowUptime, Resources, ServiceActivity, UserTraffic bool
}

type telemetryBinding struct {
	historyReplay            bool
	userTraffic              bool
	serviceActivity          bool
	resources                bool
	slowUptime               bool
	lastLegacyUptime         time.Time
	windows                  alerts.Windows
	dailyTraffic             bool
	dailyTrafficReconcile    bool
	icmpProbe                bool
	tcpProbe                 bool
	session, generation, run string
	expires                  time.Time
	settings                 v1.TelemetrySettings
	creditAt                 time.Time
	lastRejectionLog         time.Time
	lastDailyResultLog       time.Time
	requests, bytes          float64
}

type AlertEvaluator interface {
	EvaluateAlerts(context.Context, v1.TelemetryBatch, v1.TelemetrySettings, bool, [3]uint64, time.Time, *alerts.Windows) error
}

// Transports authenticate the bearer separately. Cached negotiation only
// establishes capabilities and limits for an authenticated session.
type TelemetryIngress struct {
	nodeLocks      telemetryNodeLocks
	serviceUsage   ServiceUsageRepository
	uptime         UptimeRepository
	alertEvaluator AlertEvaluator
	dailyTraffic   DailyTrafficRepository
	live           *telemetryLiveCache
	notify         func(string)
	recorder       *TelemetryRecorder
	bindings       map[string]*telemetryBinding
	parsing        chan struct{}
}

func NewTelemetryIngress(r *TelemetryRecorder) *TelemetryIngress {
	return &TelemetryIngress{live: newTelemetryLiveCache(), recorder: r, bindings: map[string]*telemetryBinding{}, parsing: make(chan struct{}, 8)}
}

// Activate follows a successful ready/settings-result exchange on an
// authenticated management connection. The caller supplies server-owned settings
// and generation. A repeated exchange preserves the run and rate budget.
func (s *TelemetryIngress) Activate(node, session, generation string, expires time.Time, settings v1.TelemetrySettings, now time.Time, negotiated ...TelemetryCapabilities) error {
	var capabilities TelemetryCapabilities
	if len(negotiated) > 0 {
		capabilities = negotiated[0]
	}
	if node == "" || len(node) > 128 || len(session) != 64 || generation == "" || len(generation) > 128 || !expires.After(now) || settings.Validate() != nil {
		return ErrTelemetrySession
	}
	unlock := s.nodeLocks.lock(node)
	s.live.mu.Lock()
	changed := false
	defer func() {
		if entry, ok := s.live.entries[node]; changed && ok {
			entry.settings = settings
			if !capabilities.ServiceActivity {
				// Downgrading the negotiated protocol discards private observations.
				entry.bytes -= len(entry.activity)
				s.live.bytes -= len(entry.activity)
				entry.activity, entry.activityAt = nil, time.Time{}
			}
			s.live.entries[node] = entry
		}
		notify := s.notify
		s.live.mu.Unlock()
		unlock()
		if changed && notify != nil {
			notify(node)
		}
	}()
	for id, b := range s.bindings {
		if !b.expires.After(now) && (id == node || s.nodeLocks.idle(id) == nil) {
			delete(s.bindings, id)
		}
	}
	if old := s.bindings[node]; old != nil && old.session == session {
		if settings.Revision < old.settings.Revision || (settings.Revision == old.settings.Revision && !reflect.DeepEqual(settings, old.settings)) {
			return ErrTelemetrySession
		}
		old.historyReplay = capabilities.HistoryReplay
		old.userTraffic = capabilities.UserTraffic
		old.serviceActivity = capabilities.ServiceActivity
		old.resources = capabilities.Resources
		old.slowUptime = capabilities.SlowUptime
		old.dailyTraffic = capabilities.DailyTraffic
		old.dailyTrafficReconcile = capabilities.DailyTrafficReconcile
		old.icmpProbe = capabilities.ICMPProbe
		old.tcpProbe = capabilities.TCPProbe
		old.generation = generation
		old.expires = expires
		old.settings = settings
		changed = true
		return nil
	}
	if len(s.bindings) >= MaxNodes && s.bindings[node] == nil {
		return ErrTelemetryOverloaded
	}
	s.bindings[node] = &telemetryBinding{historyReplay: capabilities.HistoryReplay, userTraffic: capabilities.UserTraffic, serviceActivity: capabilities.ServiceActivity, resources: capabilities.Resources, slowUptime: capabilities.SlowUptime, dailyTraffic: capabilities.DailyTraffic, dailyTrafficReconcile: capabilities.DailyTrafficReconcile, icmpProbe: capabilities.ICMPProbe, tcpProbe: capabilities.TCPProbe, session: session, generation: generation, expires: expires, settings: settings, creditAt: now, requests: 32, bytes: 2 * v1.TelemetryMaxBodyBytes}
	changed = true
	return nil
}

// Forget removes negotiation on identity reset/deletion, never merely on WSS
// disconnect. The caller coordinates deletion with active gateway sessions.
func (s *TelemetryIngress) Forget(node string) {
	unlock := s.nodeLocks.lock(node)
	defer unlock()
	s.live.mu.Lock()
	delete(s.bindings, node)
	s.live.forget(node)
	s.live.mu.Unlock()
}

// ReceiveWebSocket admits an authenticated management frame. Both cadences use
// the same frame limit, session generation, and admission budget.
func (s *TelemetryIngress) ReceiveWebSocket(ctx context.Context, node, session, generation, requestID string, raw []byte, realtime bool, now time.Time) (v1.TelemetryReceipt, error) {
	reason := ""
	defer func() {
		if reason == "" {
			return
		}
		s.live.mu.Lock()
		binding := s.bindings[node]
		log := binding != nil && (binding.lastRejectionLog.IsZero() || now.Sub(binding.lastRejectionLog) >= time.Minute)
		if log {
			binding.lastRejectionLog = now
		}
		s.live.mu.Unlock()
		if log {
			slog.WarnContext(ctx, "Telemetry batch rejected", "node_id", node, "reason", reason)
		}
	}()

	empty := v1.TelemetryReceipt{}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	if !v1.ValidTelemetryID(requestID) || len(raw) == 0 || len(raw) > v1.TelemetryMaxFrameBytes {
		return empty, v1.ErrTelemetryPayload
	}
	s.live.mu.Lock()
	b := s.bindings[node]
	if b == nil || b.session != session || !b.expires.After(now) || b.generation != generation {
		s.live.mu.Unlock()
		return empty, ErrTelemetrySession
	}
	reply := v1.TelemetryReceipt{BatchID: requestID, State: "rejected"}
	elapsed := now.Sub(b.creditAt).Seconds()
	if elapsed > 0 {
		b.requests = min(32, b.requests+elapsed*16)
		b.bytes = min(2*v1.TelemetryMaxBodyBytes, b.bytes+elapsed*v1.TelemetryMaxBodyBytes)
		b.creditAt = now
	}
	if b.requests < 1 || b.bytes < float64(len(raw)) {
		s.live.mu.Unlock()
		reply.ErrorCode = "rate_limited"
		return reply, ErrTelemetryRate
	}
	b.requests--
	b.bytes -= float64(len(raw))
	settings := b.settings
	slowUptime := b.slowUptime
	gen := b.generation
	s.live.mu.Unlock()
	select {
	case s.parsing <- struct{}{}:
	default:
		reply.ErrorCode = "overloaded"
		return reply, ErrTelemetryOverloaded
	}
	batch, err := v1.DecodeTelemetryBatch(raw, node, now, settings.HttpReportSeconds, false, slowUptime)
	<-s.parsing
	if err != nil {
		reason = "decode"
		var validation *v1.TelemetryValidationError
		if errors.As(err, &validation) {
			reason = validation.Error()
		}
		return empty, err
	}
	if batch.BatchID != requestID {
		reply.ErrorCode = "invalid_batch"
		return reply, v1.ErrTelemetryPayload
	}
	reply.ErrorCode = "stale_session"
	var notify func(string)
	// A second upload for a busy node retries without queuing another batch.
	unlock := s.nodeLocks.acquire(node, false)
	if unlock == nil {
		reply.ErrorCode = "overloaded"
		return reply, ErrTelemetryOverloaded
	}
	defer func() {
		unlock()
		if notify != nil {
			notify(node)
		}
	}()
	// Decode happens outside the lock. A superseding session/settings exchange
	// must not let this already-in-flight request mutate history afterward.
	s.live.mu.RLock()
	current := s.bindings[node]
	s.live.mu.RUnlock()
	if current != b || b.session != session || b.generation != gen || b.slowUptime != slowUptime || !reflect.DeepEqual(b.settings, settings) || !b.expires.After(now) {
		return reply, ErrTelemetrySession
	}
	if err = ctx.Err(); err != nil {
		return reply, err
	}
	for _, full := range batch.Full {
		if full.UserTraffic != nil && !b.userTraffic {
			reason = "user_traffic_not_negotiated"
			return reply, v1.ErrTelemetryPayload
		}
		if full.ServiceActivity != nil && !b.serviceActivity {
			reason = "service_activity_not_negotiated"
			return reply, v1.ErrTelemetryPayload
		}
		if full.Resources != nil && !b.resources {
			reason = "resources_not_negotiated"
			return reply, v1.ErrTelemetryPayload
		}
		if full.TcpProbes != nil && !b.icmpProbe {
			for _, probe := range full.TcpProbes.Targets {
				if strings.HasPrefix(probe.Target, v1.ICMPPrefix) {
					reason = "icmp_probe_not_negotiated"
					return reply, v1.ErrTelemetryPayload
				}
			}
		}
		if full.TcpProbes != nil && !b.tcpProbe {
			reason = "tcp_probe_not_negotiated"
			return reply, v1.ErrTelemetryPayload
		}
	}
	if len(batch.DailyTraffic) > 0 && (!b.dailyTraffic || s.dailyTraffic == nil) {
		reason = "daily_traffic_not_available"
		return reply, v1.ErrTelemetryPayload
	}
	if b.run != "" && b.run != batch.RunID {
		return reply, ErrTelemetryRun
	}
	if len(batch.History) != 0 {
		if !b.historyReplay {
			reason = "history_replay_not_negotiated"
			reply.ErrorCode = "invalid_batch"
			return reply, v1.ErrTelemetryPayload
		}
		received, err := s.receiveHistoryReplay(ctx, b, batch, now)
		if err != nil {
			switch {
			case errors.Is(err, ErrTelemetryOverloaded):
				reply.ErrorCode = "overloaded"
			case errors.Is(err, v1.ErrTelemetryPayload):
				reply.ErrorCode = "invalid_batch"
			}
			return reply, err
		}
		if received.AcceptedCount > 0 {
			s.live.mu.RLock()
			notify = s.notify
			s.live.mu.RUnlock()
		}
		return received, nil
	}
	floor, hostAt := s.recorder.watermarks(node, batch.RunID)
	next, err := s.live.prepare(batch, now, settings, floor, hostAt)
	if err != nil {
		reply.ErrorCode = "overloaded"
		return reply, err
	}
	if b.run == "" {
		if err = s.recorder.BindRun(node, batch.RunID, now); err != nil {
			reply.ErrorCode = "overloaded"
			return reply, err
		}
		s.live.mu.Lock()
		b.run = batch.RunID
		s.live.mu.Unlock()
	}
	var dailyAcks []*v1.TelemetryDailyTrafficAck
	if len(batch.DailyTraffic) > 0 {
		persistCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		save := s.dailyTraffic.SaveDailyTraffic
		if b.dailyTrafficReconcile {
			save = s.dailyTraffic.ReconcileDailyTraffic
		}
		dailyAcks, err = save(persistCtx, node, batch.DailyTraffic)
		cancel()
		if err != nil {
			if errors.Is(err, ErrDailyTrafficConflict) || errors.Is(err, v1.ErrTelemetryPayload) {
				reason = "daily_traffic_conflict"
				var conflict *DailyTrafficConflictError
				if errors.As(err, &conflict) {
					reason += ": " + conflict.Reason
				}
				return reply, v1.ErrTelemetryPayload
			}
			return reply, errors.Join(ErrTelemetryOverloaded, err)
		}
		if b.dailyTrafficReconcile && now.Sub(b.lastDailyResultLog) >= time.Minute && logDailyResults(ctx, node, dailyAcks) {
			b.lastDailyResultLog = now
		}
	}
	onAccepted := func() error {
		ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		if (b.serviceActivity || b.userTraffic) && s.serviceUsage != nil && len(batch.Full) > 0 {
			if err := s.serviceUsage.RecordServiceUsage(ctx, node, batch.Full, floor[1]); err != nil {
				return err
			}
		}
		if s.alertEvaluator != nil {
			if err := s.alertEvaluator.EvaluateAlerts(ctx, batch, settings, !realtime, floor, now, &b.windows); err != nil {
				return err
			}
		}
		if s.uptime != nil {
			return b.persistUptime(ctx, s.uptime, batch, floor)
		}
		return nil
	}
	accepted, err := s.recorder.accept(batch, now, settings.HttpReportSeconds, onAccepted)
	if err == nil && accepted.State == "accepted" {
		accepted.DailyTrafficAcks = dailyAcks
		s.live.mu.Lock()
		s.live.commit(node, next, now)
		notify = s.notify
		s.live.mu.Unlock()
	}
	return accepted, err
}

// SetNotifier installs a startup callback. Notifications happen after both
// accepted history and live state are visible, outside the ingress mutex.
func (s *TelemetryIngress) SetNotifier(notify func(string)) {
	s.live.mu.Lock()
	defer s.live.mu.Unlock()
	s.notify = notify
}
func (s *TelemetryIngress) Live(node string, now time.Time, cursor Cursor, realtime, summary bool) (TelemetryLiveSnapshot, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	daily, err := s.CurrentDailyTraffic(ctx, []string{node}, now)
	if err != nil {
		return TelemetryLiveSnapshot{}, err
	}
	return s.LiveWithDaily(node, now, cursor, realtime, summary, daily[node])
}

func (s *TelemetryIngress) CurrentDailyTraffic(ctx context.Context, nodes []string, now time.Time) (map[string]*v1.TelemetryDailyTraffic, error) {
	if s.dailyTraffic == nil {
		return nil, nil
	}
	return s.dailyTraffic.CurrentDailyTraffic(ctx, nodes, now)
}

func (s *TelemetryIngress) LiveWithDaily(node string, now time.Time, cursor Cursor, realtime, summary bool, daily *v1.TelemetryDailyTraffic) (TelemetryLiveSnapshot, error) {
	return s.liveWithDaily(node, now, cursor, realtime, summary, false, daily)
}

// LiveStatusWithDaily projects only the fast points needed by the public speed
// strip while retaining the snapshot fields used by public metrics and probes.
func (s *TelemetryIngress) LiveStatusWithDaily(node string, now time.Time, realtime bool, daily *v1.TelemetryDailyTraffic) (TelemetryLiveSnapshot, error) {
	return s.liveWithDaily(node, now, Cursor{}, realtime, false, true, daily)
}

func (s *TelemetryIngress) liveWithDaily(node string, now time.Time, cursor Cursor, realtime, summary, speedsOnly bool, daily *v1.TelemetryDailyTraffic) (TelemetryLiveSnapshot, error) {
	s.live.mu.RLock()
	entry := s.live.entries[node]
	var applied *v1.TelemetrySettings
	tcpProbe := true
	if binding := s.bindings[node]; binding != nil {
		settings := binding.settings
		applied, tcpProbe = &settings, binding.tcpProbe
	}
	s.live.mu.RUnlock()
	// Committed entries are immutable. Snapshot decoding and copying point
	// values do not need to serialize against uploads or other readers.
	out, err := entry.project(now, cursor, realtime, summary, speedsOnly)
	if applied != nil {
		out.Settings = applied
	}
	if !tcpProbe {
		out.TCPProbes = nil
		if summary && out.Full != nil {
			out.Full.TcpProbes = nil
		}
	}
	out.DailyTraffic = daily
	return out, err
}

// ConfigureDailyTraffic runs during startup before accepting connections.
func (s *TelemetryIngress) ConfigureDailyTraffic(repo DailyTrafficRepository) { s.dailyTraffic = repo }

func (s *TelemetryIngress) DailyTrafficEnabled() bool { return s.dailyTraffic != nil }

// ConfigureAlerts installs the Panel evaluator before accepting agent traffic.
func (s *TelemetryIngress) ConfigureAlerts(a AlertEvaluator) { s.alertEvaluator = a }
