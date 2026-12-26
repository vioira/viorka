package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"hash/maphash"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/vioira/viorka/internal/agentupdate"
	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/monitoring"
	"github.com/vioira/viorka/internal/realtime"
	v1 "github.com/vioira/viorka/protocol/v1"
)

const agentStopping = websocket.StatusCode(4001)

type Repository interface {
	ClaimEngineCapabilities(context.Context, string, []string, bool) (*v1.TaskDispatch, error)
	KnownCPUCores(context.Context, string) (uint64, error)
	SaveCPUCores(context.Context, string, uint64) error
	OriginRefreshNeeded(context.Context, string, string) (bool, error)
	ConfirmOrigin(context.Context, string, string, string) error
	AgentStopped(context.Context, string) error
	Online(context.Context, string, v1.Hello) error
	SaveInventory(context.Context, string, v1.NodeInventory) error
	Heartbeat(context.Context, string) error
	HeartbeatTimeout(context.Context) (time.Duration, error)
	Claim(context.Context, string) (*v1.TaskDispatch, error)
	NodeHasUnfinishedTasks(context.Context, string) (bool, error)
	Reply(context.Context, string, string, v1.TaskReply) error
}
type Gateway struct {
	meters                map[string]*meterSession
	health                map[string]monitoring.AgentHealth
	probes                map[string]*probeSession
	telemetryStatus       map[string]telemetryStatus
	demands               *monitoring.Demands
	demandWake            map[string]chan struct{}
	telemetryNodes        map[string]bool
	telemetry             *monitoring.TelemetryIngress
	events                *realtime.Hub
	recorder              *monitoring.TelemetryRecorder
	repo                  Repository
	auth                  *auth.Agents
	mu                    sync.Mutex
	identityGates         [256]sync.Mutex
	connections           map[string]context.CancelFunc
	settingsWake          map[string]chan struct{}
	singboxMeteringChecks map[string]*singboxMeteringCheck
	forgetOnDisconnect    map[string]bool
	closed                bool
	wg                    sync.WaitGroup
}

func New(repo Repository, a *auth.Agents) *Gateway {
	var events *realtime.Hub
	if source, ok := repo.(realtime.Source); ok {
		events = source.Events()
	}
	g := &Gateway{probes: map[string]*probeSession{}, telemetryStatus: map[string]telemetryStatus{}, demandWake: map[string]chan struct{}{}, telemetryNodes: map[string]bool{}, events: events, repo: repo, auth: a, connections: map[string]context.CancelFunc{}, settingsWake: map[string]chan struct{}{}, singboxMeteringChecks: map[string]*singboxMeteringCheck{}, forgetOnDisconnect: map[string]bool{}}
	g.health = make(map[string]monitoring.AgentHealth)
	g.meters = make(map[string]*meterSession)
	g.demands = monitoring.NewDemands(g.notifyDemand)
	return g
}
func (g *Gateway) SetRecorder(r *monitoring.TelemetryRecorder) { g.recorder = r }

// NotifySettings never writes a socket from an HTTP request goroutine.
func (g *Gateway) NotifySettings(id string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if ch := g.settingsWake[id]; ch != nil {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

var identitySeed = maphash.MakeSeed()

// These bounded gates serialize a node's credential checks, negotiation and
// cleanup. The connection registry is never held across persistence or ingress.
func (g *Gateway) identityGate(node string) *sync.Mutex {
	return &g.identityGates[g.identitySlot(node)]
}

func (g *Gateway) identitySlot(node string) uint64 {
	return maphash.String(identitySeed, node) % uint64(len(g.identityGates))
}

// WithDisconnectedNode excludes connecting sessions while replacing credentials.
func (g *Gateway) WithDisconnectedNode(node string, reset func() error) error {
	return g.WithDisconnectedNodes([]string{node}, reset)
}

// WithDisconnectedNodes excludes handshakes for the entire group until reset
// completes. Lock each slot once in index order, even for overlapping groups.
func (g *Gateway) WithDisconnectedNodes(nodes []string, reset func() error) error {
	if len(nodes) == 0 {
		return auth.ErrInvalid
	}
	var needed [len(g.identityGates)]bool
	for _, node := range nodes {
		needed[g.identitySlot(node)] = true
	}
	for i, lock := range needed {
		if lock {
			g.identityGates[i].Lock()
			defer g.identityGates[i].Unlock()
		}
	}
	g.mu.Lock()
	for _, node := range nodes {
		if g.connections[node] != nil {
			g.mu.Unlock()
			return auth.ErrConflict
		}
	}
	g.mu.Unlock()
	err := reset()
	if err == nil && g.telemetry != nil {
		for _, node := range nodes {
			g.telemetry.Forget(node)
		}
	}
	return err
}
func (g *Gateway) Revoke(id string) {
	gate := g.identityGate(id)
	gate.Lock()
	defer gate.Unlock()
	g.mu.Lock()
	if cancel := g.connections[id]; cancel != nil {
		cancel()
	}
	g.finishSingboxMeteringCheckLocked(id, ErrSingboxCheckOffline)
	g.mu.Unlock()
	if g.telemetry != nil {
		g.telemetry.Forget(id)
	}
}
func (g *Gateway) Close() {
	g.mu.Lock()
	g.closed = true
	for node := range g.singboxMeteringChecks {
		g.finishSingboxMeteringCheckLocked(node, ErrSingboxCheckOffline)
	}
	for _, cancel := range g.connections {
		cancel()
	}
	g.mu.Unlock()
	g.wg.Wait()
}

func handshakeProblem(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"code": code, "message": message})
}

func (g *Gateway) Serve(w http.ResponseWriter, r *http.Request, token, node string, expires time.Time) {
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	deadline := time.AfterFunc(time.Until(expires), cancel)
	defer deadline.Stop()
	// Subscribe before rechecking the credential and performing the initial claim.
	// A commit racing the handshake remains in the bounded subscription.
	var changes *realtime.Subscription
	var changed <-chan struct{}
	if g.events != nil {
		changes = g.events.Subscribe(func(c realtime.Change) bool {
			if c.NodeID != "" && c.NodeID != node {
				return false
			}
			return c.AgentSessionChanged || c.Kind == "tasks" || c.Kind == "engines"
		})
		defer changes.Close()
		changed = changes.Wake
	}
	gate := g.identityGate(node)
	gate.Lock()
	g.mu.Lock()
	if g.closed || len(g.connections) >= 1024 || g.connections[node] != nil {
		g.mu.Unlock()
		gate.Unlock()
		handshakeProblem(w, http.StatusConflict, "conflict", "节点连接暂不可用")
		return
	}
	g.connections[node] = cancel
	settingsWake := make(chan struct{}, 1)
	g.settingsWake[node] = settingsWake
	demandWake := make(chan struct{}, 1)
	g.demandWake[node] = demandWake
	g.wg.Add(1)
	g.mu.Unlock()
	gate.Unlock()
	defer func() {
		gate.Lock()
		g.mu.Lock()
		delete(g.probes, node)
		delete(g.meters, node)
		delete(g.connections, node)
		delete(g.settingsWake, node)
		delete(g.demandWake, node)
		delete(g.telemetryNodes, node)
		delete(g.telemetryStatus, node)
		delete(g.health, node)
		forget := g.forgetOnDisconnect[node]
		delete(g.forgetOnDisconnect, node)
		g.mu.Unlock()
		if forget && g.recorder != nil {
			g.recorder.Forget(node)
		}
		gate.Unlock()
		if g.events != nil {
			g.events.Publish(realtime.Change{Kind: "metrics", NodeID: node})
		}
		g.wg.Done()
	}()
	// The reserved slot excludes a concurrent identity reset. Revocation can
	// cancel this context even while the credential read is waiting for storage.
	lookup, stopLookup := context.WithTimeout(ctx, 5*time.Second)
	current, _, err := g.auth.Authenticate(lookup, token)
	stopLookup()
	if err != nil && !errors.Is(err, auth.ErrUnauthorized) {
		handshakeProblem(w, http.StatusServiceUnavailable, "unavailable", "身份服务暂不可用")
		return
	}
	if err != nil || current != node || ctx.Err() != nil {
		handshakeProblem(w, http.StatusUnauthorized, "unauthorized", "节点会话无效")
		return
	}
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(v1.MaxEngineRecoveryReplyBytes)
	var recoveryTask atomic.Pointer[string]
	incoming := make(chan v1.Envelope, 8)
	readDone := make(chan struct{})
	var peerStopped, online bool
	go func() {
		defer close(readDone)
		defer cancel()
		for {
			typ, b, e := conn.Read(ctx)
			if e != nil {
				peerStopped = websocket.CloseStatus(e) == agentStopping
				return
			}
			if typ != websocket.MessageText {
				return
			}
			var envelope v1.Envelope
			if task := recoveryTask.Load(); task != nil {
				envelope, e = v1.ParseEngineRecoveryReply(b, node, *task)
			} else {
				envelope, e = v1.Parse(b, node)
			}
			if e != nil {
				return
			}
			select {
			case incoming <- envelope:
			case <-ctx.Done():
				return
			default:
				return
			}
		}
	}()
	defer func() {
		cancel()
		conn.CloseNow()
		<-readDone
		// This handler still owns the node slot, so a new hello cannot race this write.
		if online && peerStopped {
			save, stop := context.WithTimeout(context.Background(), 3*time.Second)
			defer stop()
			if _, _, err := g.auth.Authenticate(save, token); err == nil {
				if err := g.repo.AgentStopped(save, node); err != nil {
					slog.Error("persist agent shutdown failed", "node_id", node, "error", err)
				}
			}
		}
	}()
	send := func(e v1.Envelope) error {
		c, stop := context.WithTimeout(ctx, 5*time.Second)
		defer stop()
		b, err := json.Marshal(e)
		if err != nil {
			return err
		}
		return conn.Write(c, websocket.MessageText, b)
	}
	helloTimeout := time.NewTimer(10 * time.Second)
	defer helloTimeout.Stop()
	var h v1.Hello
	select {
	case e := <-incoming:
		if e.Type != "system.hello" || v1.Decode(e.Payload, &h) != nil || !slices.Contains(h.ProtocolVersions, v1.Version) || len(h.Capabilities) > 48 || len(h.AgentVersion) > 64 || len(h.OS) > 64 || len(h.Arch) > 64 {
			return
		}
	case <-ctx.Done():
		return
	case <-helloTimeout.C:
		return
	}
	if err = g.repo.Online(ctx, node, h); err != nil {
		return
	}
	if repo, ok := g.repo.(interface {
		ManagementDisconnected(context.Context, string) error
	}); ok {
		defer func() {
			work, stop := context.WithTimeout(context.Background(), 3*time.Second)
			defer stop()
			if err := repo.ManagementDisconnected(work, node); err != nil {
				slog.Error("persist management disconnect failed", "node_id", node, "error", err)
			}
		}()
	}
	ack := v1.HelloAck{ProtocolVersion: v1.Version, HeartbeatSeconds: 30}
	canUpdate := agentupdate.Supported(h)
	if canUpdate && slices.Contains(h.Capabilities, v1.UpdateDeliveryCapability) {
		if repo, ok := g.repo.(interface {
			AgentUpdateReceiptTask(context.Context, string) (string, error)
		}); ok {
			query, stop := context.WithTimeout(ctx, 3*time.Second)
			ack.UpdateReceiptTask, err = repo.AgentUpdateReceiptTask(query, node)
			stop()
			if err != nil {
				slog.Error("read pending update receipt", "node_id", node, "error", err)
				return
			}
		}
	}
	ack.OriginMigration = slices.Contains(h.Capabilities, v1.OriginMigrationCapability)
	refreshOrigin := func() bool {
		if !ack.OriginMigration {
			return false
		}
		needed, err := g.repo.OriginRefreshNeeded(ctx, node, auth.Hash(token))
		if err != nil {
			if ctx.Err() == nil {
				slog.Error("read node origin migration failed", "node_id", node, "error", err)
			}
			return true
		}
		if needed {
			conn.Close(v1.OriginRefreshCloseCode, "refresh panel origin")
		}
		return needed
	}
	if refreshOrigin() {
		return
	}
	inventoryEnabled := slices.Contains(h.Capabilities, "node.inventory.v1")
	if inventoryEnabled {
		version := uint64(1)
		ack.InventoryVersion = &version
	}
	if slices.Contains(h.Capabilities, "node.cpu_cores.v1") {
		cores, err := g.repo.KnownCPUCores(ctx, node)
		if err != nil {
			return
		}
		ack.KnownCPUCores = &cores
	}
	certificates, canDispatchCertificates := g.repo.(interface {
		ClaimCertificate(context.Context, string) (*v1.TaskDispatch, error)
	})
	ack.CertificateManagement = canDispatchCertificates && v1.SupportsCertificateManagement(h)
	ack.RealityProbe = slices.Contains(h.Capabilities, v1.RealityProbeCapability)
	telemetryEnabled := g.telemetry != nil && slices.Contains(h.Capabilities, v1.TelemetryCapability) && slices.Contains(h.Capabilities, v1.TelemetryWebSocketCapability)
	ack.ServiceMeter = telemetryEnabled && h.OS == "linux" && slices.Contains(h.Capabilities, v1.EngineCapability) &&
		slices.Contains(h.Capabilities, v1.EngineServiceActivityCapability) && slices.Contains(h.Capabilities, v1.EngineServiceMeterCapability)
	ack.CalibrationErrors = slices.Contains(h.Capabilities, v1.CalibrationErrorsCapability)
	ack.Diagnostics = telemetryEnabled && slices.Contains(h.Capabilities, v1.DiagnosticsCapability)
	helloReply := v1.Message("system.hello_ack", node, auth.Random(), ack)
	if err = send(helloReply); err != nil {
		return
	}
	online = true
	health := sessionHealth(h, ack, time.Now())
	var meterRequests <-chan meterCall
	var meters *meterSession
	if ack.ServiceMeter {
		meters = &meterSession{requests: make(chan meterCall, 1), done: ctx.Done()}
		meterRequests = meters.requests
		g.mu.Lock()
		g.meters[node] = meters
		g.mu.Unlock()
	}
	g.publishHealth(node, health)
	var probeRequests <-chan probeCall
	var windowProbes probeWindow
	if ack.RealityProbe {
		s := &probeSession{requests: make(chan probeCall, 4), done: ctx.Done()}
		windowProbes.pending = make(map[string]probeCall)
		probeRequests = s.requests
		g.mu.Lock()
		g.probes[node] = s
		g.mu.Unlock()
	}
	var telemetry *telemetrySession
	if telemetryEnabled {
		repo, ok := g.repo.(telemetryRepository)
		if !ok {
			return
		}
		g.mu.Lock()
		g.telemetryNodes[node] = true
		g.mu.Unlock()
		telemetry = &telemetrySession{
			activationAck:             slices.Contains(h.Capabilities, v1.TelemetryActivationCapability),
			userTraffic:               h.OS == "linux" && (slices.Contains(h.Capabilities, v1.EngineUserCapability) || slices.Contains(h.Capabilities, v1.EngineSingboxUserCapability)),
			serviceActivity:           h.OS == "linux" && slices.Contains(h.Capabilities, v1.EngineServiceActivityCapability),
			resourcesSupported:        h.OS == "linux" && slices.Contains(h.Capabilities, v1.ResourceCapability),
			slowUptimeSupported:       g.telemetry.UptimeEnabled() && slices.Contains(h.Capabilities, v1.SlowUptimeCapability),
			historyReplaySupported:    g.telemetry.HistoryReplayEnabled() && slices.Contains(h.Capabilities, v1.TelemetryHistoryCapability),
			dailyTrafficSupported:     g.telemetry.DailyTrafficEnabled() && slices.Contains(h.Capabilities, v1.DailyTrafficCapability),
			dailyTrafficReconcile:     g.telemetry.DailyTrafficEnabled() && slices.Contains(h.Capabilities, v1.DailyTrafficCapability) && slices.Contains(h.Capabilities, v1.DailyTrafficReconcileCapability),
			icmpProbes:                slices.Contains(h.Capabilities, v1.ICMPProbeCapability),
			expandedTCPProbes:         slices.Contains(h.Capabilities, v1.ExpandedTCPProbeCapability),
			tcpProbeConcurrency:       slices.Contains(h.Capabilities, v1.TCPProbeConcurrencyCapability),
			probeStatusEnabled:        slices.Contains(h.Capabilities, v1.TCPProbeStatusCapability) && slices.Contains(h.Capabilities, v1.TCPProbeCapability) && slices.Contains(h.Capabilities, v1.TCPProbeSettingsCapability),
			tcpProbeSettingsSupported: slices.Contains(h.Capabilities, v1.TCPProbeSettingsCapability),
			tcpProbeSupported:         slices.Contains(h.Capabilities, v1.TCPProbeCapability),
			trafficSupported:          slices.Contains(h.Capabilities, v1.TrafficCapability),
			ingress:                   g.telemetry,
			repo:                      repo,
			node:                      node,
			token:                     token,
			generation:                auth.Random(),
			expires:                   expires,
		}
		if err = telemetry.push(ctx, send, true); err != nil {
			return
		}
	}
	uaRepo, _ := g.repo.(agentUserAgentRepository)
	ua := agentUserAgentSession{repo: uaRepo, node: node, headers: r.Header.Values("User-Agent"),
		supported: slices.Contains(h.Capabilities, v1.PanelUserAgentCapability), checkedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	if err = ua.push(ctx, g.auth, token, send); err != nil {
		return
	}
	g.completeSingboxMeteringCheck(node, settingsWake)
	renewalEnabled := g.auth.SupportsSessionRenewal() && slices.Contains(h.Capabilities, v1.SessionRenewalCapability) &&
		(!slices.Contains(h.Capabilities, v1.TelemetryCapability) || telemetry != nil)
	var renewal gatewaySessionRenewal
	backupRepo, hasBackupRepo := g.repo.(interface {
		EngineEndpointBackups(context.Context, string) ([]v1.EngineEndpointBackup, error)
	})
	syncEndpoints := hasBackupRepo && slices.Contains(h.Capabilities, v1.EngineEndpointsCapability)
	canInspectNode := slices.Contains(h.Capabilities, "node.inspect")
	canManageEngine := slices.Contains(h.Capabilities, v1.EngineCapability)
	var nextEndpointSync, nextClaim, nextAuth time.Time
	checkAfter := time.Minute
	if changes == nil {
		// Repositories without commit notifications keep the original polling contract.
		checkAfter = time.Second
	}
	deadlines, hasDeadlines := g.repo.(interface {
		NextAgentTaskDeadline(context.Context, string, time.Time) (time.Time, error)
	})
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	last := time.Now()
	confirmedOrigin := ""
	window := time.Now()
	count := 0
	for {
		if telemetry != nil {
			g.publishTelemetryStatus(node, telemetry)
		}
		select {
		case <-ctx.Done():
			return
		case call := <-meterRequests:
			if err = meters.dispatch(call, node, telemetry.applied, send); err != nil {
				return
			}
		case call := <-probeRequests:
			if err = windowProbes.dispatch(call, node, send); err != nil {
				return
			}
		case <-changed:
			batch, reset := changes.Drain()
			checkSession := reset
			nextClaim = time.Time{}
			for _, change := range batch {
				checkSession = checkSession || change.AgentSessionChanged
				// Quota readings can unblock claims without changing published endpoints.
				if change.Kind == "engines" && !change.QuotaMeterChanged {
					nextEndpointSync = time.Time{}
				}
			}
			if reset {
				nextEndpointSync = time.Time{}
			}
			if checkSession {
				if _, _, err = g.auth.Authenticate(ctx, token); err != nil {
					return
				}
			}
		case <-demandWake:
			if telemetry != nil {
				if err = telemetry.pushDemand(g.demands.State(node), time.Now(), send); err != nil {
					return
				}
			}
		case <-settingsWake:
			if refreshOrigin() || ua.push(ctx, g.auth, token, send) != nil {
				return
			}
			if g.shouldReconnectForSingbox(node, settingsWake, &windowProbes) {
				_ = conn.Close(websocket.StatusServiceRestart, "refresh agent capabilities")
				return
			}
			if telemetry != nil {
				if err = telemetry.push(ctx, send, false); err != nil {
					return
				}
			}
		case e := <-incoming:
			metricAdmission := telemetry != nil && e.Type == "node.metrics.v3" && telemetry.applied
			if !metricAdmission {
				count++
			}
			if time.Since(window) >= time.Minute {
				window = time.Now()
				count = 0
				if !metricAdmission {
					count = 1
				}
			}
			if count > 120 && !metricAdmission {
				return
			}
			switch e.Type {
			case "engine.service_meter_result":
				if !ack.ServiceMeter || !telemetry.applied {
					return
				}
				if current, _, err := g.auth.Authenticate(ctx, token); err != nil || current != node || ctx.Err() != nil {
					return
				}
				status, valid := meters.receive(e)
				if !valid {
					return
				}
				if status != "" && health.ServiceMeter != status {
					health.ServiceMeter = status
					g.publishHealth(node, health)
				}
			case "engine.reality_probe_result":
				if !ack.RealityProbe || !windowProbes.receive(e) {
					return
				}
			case "node.settings.v3_result":
				if telemetry == nil {
					return
				}
				wasApplied := telemetry.applied
				// Serialize activation with revoke/reset/delete cleanup so a late
				// settings receipt cannot recreate a forgotten negotiation.
				gate.Lock()
				_, _, err = g.auth.Authenticate(ctx, token)
				if err == nil {
					err = telemetry.result(ctx, e)
				}
				gate.Unlock()
				if err != nil {
					return
				}
				if telemetry.activationAck && !wasApplied && telemetry.applied {
					activated := v1.Message("node.telemetry.activated", node, auth.Random(), v1.TelemetryActivated{SessionGeneration: telemetry.generation})
					activated.CorrelationID = e.MessageID
					if err = send(activated); err != nil {
						return
					}
				}
				if err = telemetry.pushDemand(g.demands.State(node), time.Now(), send); err != nil {
					return
				}
			case "node.metrics.demand_result":
				if telemetry == nil || telemetry.demandResult(e, time.Now()) != nil {
					return
				}
			case v1.PanelUserAgentResultType:
				if ua.result(ctx, token, e) != nil || ua.push(ctx, g.auth, token, send) != nil {
					return
				}
			case v1.SessionRenewalProofType:
				if !renewalEnabled || refreshOrigin() {
					return
				}
				next, err := renewal.accept(ctx, g.auth, node, token, e)
				if err != nil || !deadline.Stop() {
					return
				}
				oldToken := token
				token, expires = next.Token, next.ExpiresAt
				deadline.Reset(time.Until(expires))
				if telemetry != nil {
					if err := telemetry.ingress.RotateSession(node, auth.Hash(oldToken), auth.Hash(token), telemetry.generation, expires, time.Now()); err != nil {
						return
					}
					telemetry.token, telemetry.expires = token, expires
				}
				reply := v1.Message(v1.SessionRenewedType, node, auth.Random(), v1.SessionRenewed{Token: token, ExpiresAt: expires})
				reply.CorrelationID = e.MessageID
				if err = send(reply); err != nil {
					return
				}
			case "node.metrics.v3":
				if telemetry == nil || telemetry.receive(ctx, g.auth, e, send) != nil {
					return
				}
			case "node.inventory":
				var inventory v1.NodeInventory
				if !inventoryEnabled || e.Revision != nil || e.CorrelationID != "" || v1.Decode(e.Payload, &inventory) != nil || inventory.Validate(time.Now()) != nil {
					return
				}
				if err = g.repo.SaveInventory(ctx, node, inventory); err != nil && !errors.Is(err, auth.ErrConflict) {
					return
				}
			case "node.heartbeat":
				var h v1.Heartbeat
				if v1.Decode(e.Payload, &h) != nil || (ack.ServiceMeter || h.Diagnostics != nil) && v1.ValidateTelemetryJSON(e.Payload, "Heartbeat", false) != nil {
					return
				}
				if h.ServiceMeter != "" {
					if !ack.ServiceMeter || !telemetry.applied {
						return
					}
					health.ServiceMeter = h.ServiceMeter
				}
				if h.Diagnostics != nil && (!ack.Diagnostics || !telemetry.applied) {
					return
				}
				if h.CPUCores != nil {
					if ack.KnownCPUCores == nil || *h.CPUCores < 1 || *h.CPUCores > 65536 {
						return
					}
					if err = g.repo.SaveCPUCores(ctx, node, *h.CPUCores); err != nil {
						return
					}
				}
				if h.AppliedOrigin != "" {
					if !ack.OriginMigration || len(h.AppliedOrigin) > 2048 {
						return
					}
					if h.AppliedOrigin != confirmedOrigin {
						if err = g.repo.ConfirmOrigin(ctx, node, auth.Hash(token), h.AppliedOrigin); err != nil {
							return
						}
						confirmedOrigin = h.AppliedOrigin
					}
				}
				last = time.Now()
				if err = g.repo.Heartbeat(ctx, node); err != nil {
					return
				}
				heartbeat := last
				health.HeartbeatAt = &heartbeat
				health.Diagnostics = h.Diagnostics
				g.publishHealth(node, health)
			case "task.ack", "task.result":
				var reply v1.TaskReply
				var decodeErr error
				dispatchedRecovery := recoveryTask.Load()
				if e.Type == "task.result" && dispatchedRecovery != nil && *dispatchedRecovery == e.CorrelationID {
					decodeErr = v1.DecodeEngineRecoveryReply(e.Payload, &reply)
				} else {
					decodeErr = v1.Decode(e.Payload, &reply)
				}
				if decodeErr != nil || e.CorrelationID != reply.TaskID || e.Revision != nil || (!ack.CertificateManagement && (reply.CertificateSyncResult != nil || reply.CertificateInspectResult != nil)) {
					return
				}
				if err = g.repo.Reply(ctx, node, e.Type, reply); err != nil && !errors.Is(err, auth.ErrConflict) {
					return
				}
				if err == nil && e.Type == "task.result" && dispatchedRecovery != nil && *dispatchedRecovery == reply.TaskID {
					recoveryTask.Store(nil)
				}
			default:
				return
			}
		case <-tick.C:
			if telemetry != nil {
				if err = telemetry.pushDemand(g.demands.State(node), time.Now(), send); err != nil {
					return
				}
			}
			if ua.pending != "" && time.Since(ua.sentAt) > 30*time.Second {
				return
			}
			if telemetry != nil && telemetry.pending != "" && time.Since(telemetry.pendingAt) > 30*time.Second {
				return
			}
			expired, timeoutErr := g.heartbeatExpired(ctx, last, time.Now())
			if timeoutErr != nil {
				slog.Error("read heartbeat timeout failed", "node_id", node)
				return
			}
			if expired {
				return
			}
			now := time.Now()
			if renewalEnabled && (telemetry == nil || telemetry.applied) {
				if err = renewal.push(node, now, expires, send); err != nil {
					return
				}
			}
			claimDue := (canInspectNode || canManageEngine || canUpdate) && !now.Before(nextClaim)
			if claimDue || !now.Before(nextAuth) {
				if _, _, err = g.auth.Authenticate(ctx, token); err != nil {
					return
				}
				nextAuth = now.Add(checkAfter)
			}
			if claimDue {
				var task *v1.TaskDispatch
				var e error
				if ack.CertificateManagement {
					task, e = certificates.ClaimCertificate(ctx, node)
				}
				if e == nil && task == nil && canManageEngine {
					task, e = g.repo.ClaimEngineCapabilities(ctx, node, h.Capabilities, ack.CertificateManagement)
				}
				if e != nil {
					return
				}
				if task == nil && (canInspectNode || canUpdate) {
					if repo, ok := g.repo.(interface {
						ClaimNodeOperations(context.Context, string, bool, bool, bool, bool) (*v1.TaskDispatch, error)
					}); ok {
						task, e = repo.ClaimNodeOperations(ctx, node, canInspectNode, slices.Contains(h.Capabilities, v1.TrafficCapability), canUpdate, slices.Contains(h.Capabilities, v1.UpdateDeliveryCapability))
					} else if repo, ok := g.repo.(interface {
						ClaimSupported(context.Context, string, bool) (*v1.TaskDispatch, error)
					}); ok {
						task, e = repo.ClaimSupported(ctx, node, slices.Contains(h.Capabilities, v1.TrafficCapability))
					} else {
						task, e = g.repo.Claim(ctx, node)
					}
				}
				if e != nil {
					return
				}
				if task != nil {
					if task.Operation == v1.EngineRecoverOperation {
						recoveryTask.Store(&task.TaskID)
					} else {
						recoveryTask.Store(nil)
					}
					msg := v1.Message("task.dispatch", node, auth.Random(), task)
					msg.CorrelationID = task.TaskID
					if send(msg) != nil {
						return
					}
				}
				nextClaim = now.Add(checkAfter)
				if hasDeadlines {
					due, err := deadlines.NextAgentTaskDeadline(ctx, node, now)
					if err != nil {
						return
					}
					if !due.IsZero() && due.Before(nextClaim) {
						nextClaim = due
					}
				}
			}
			if syncEndpoints && !time.Now().Before(nextEndpointSync) {
				backups, err := backupRepo.EngineEndpointBackups(ctx, node)
				if err != nil {
					return
				}
				for _, b := range backups {
					// Endpoint backups replace a whole engine's previous snapshot.
					// Do not erase a valid range if a later session lacks support.
					if !slices.Contains(h.Capabilities, v1.Hysteria2HoppingCapability) && slices.ContainsFunc(b.Endpoints, func(ep *v1.EnginePublicEndpoint) bool { return ep.HoppingPorts != "" }) {
						continue
					}
					if err := send(v1.Message("engine.endpoints", node, auth.Random(), b)); err != nil {
						return
					}
				}
				nextEndpointSync = time.Now().Add(30 * time.Second)
			}
		}
	}
}

// ForgetMetrics defers cache removal until the active ingestion loop has
// stopped, preventing an in-flight message from recreating it.
func (g *Gateway) ForgetMetrics(node string) {
	gate := g.identityGate(node)
	gate.Lock()
	defer gate.Unlock()
	if g.telemetry != nil {
		g.telemetry.Forget(node)
	}
	g.mu.Lock()
	connected := g.connections[node] != nil
	if connected {
		g.forgetOnDisconnect[node] = true
	}
	g.mu.Unlock()
	if !connected && g.recorder != nil {
		g.recorder.Forget(node)
	}
}

// Avoid policy reads while no supported timeout could have elapsed.
func (g *Gateway) heartbeatExpired(ctx context.Context, last, now time.Time) (bool, error) {
	if now.Sub(last) <= 60*time.Second {
		return false, nil
	}
	c, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	timeout, err := g.repo.HeartbeatTimeout(c)
	if err != nil {
		return false, err
	}
	return now.Sub(last) > timeout, nil
}
