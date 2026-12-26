package app

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"github.com/vioira/viorka/internal/agentupdate"
	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/gateway"
	"github.com/vioira/viorka/internal/httpapi"
	"github.com/vioira/viorka/internal/inventory"
	"github.com/vioira/viorka/internal/monitoring"
	"github.com/vioira/viorka/internal/platform/config"
	"github.com/vioira/viorka/internal/platform/geoip"
	"github.com/vioira/viorka/internal/platform/githubrelease"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/relayprobe"
	"github.com/vioira/viorka/internal/scheduler"
	"github.com/vioira/viorka/internal/settings"
	"github.com/vioira/viorka/internal/storage"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

func Run(cfg config.Config) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	publicChecker, err := relayprobe.New(cfg.RelayProbeSource, cfg.RelayProbeAuthFile)
	if err != nil {
		return err
	}
	store, backups, err := openStorage(ctx, cfg)
	if err != nil {
		return err
	}
	defer store.Close()
	startup, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err = store.InitSettings(startup, cfg.Origin); err != nil {
		return err
	}
	saved, err := store.Settings(startup)
	if err != nil {
		return err
	}
	if cfg.ProxyTerminatesTLS && !strings.HasPrefix(saved.PublicOrigin, "https://") {
		return fmt.Errorf("proxy TLS termination requires an HTTPS public origin in saved settings")
	}
	cfg.Origin = saved.PublicOrigin
	users, err := auth.New(store)
	if err != nil {
		return err
	}
	if err = bootstrapAdmin(startup, cfg, store, users); err != nil {
		return err
	}

	if err = store.Recover(startup); err != nil {
		return err
	}
	releaseClient := githubrelease.New(cfg.GitHubToken, cfg.GitHubAPIProxy)
	defer releaseClient.CloseIdleConnections()
	catalog := proxy.NewEngineCatalogWithClient(cfg.DatabasePath+".engine-releases.json", releaseClient)
	store.SetEngineReleaseResolver(catalog.Resolve)
	background, finish := context.WithCancel(ctx)
	catalogDone := make(chan struct{})
	go func() { defer close(catalogDone); catalog.Run(background) }()
	cleanupDone := make(chan struct{})
	go func() { defer close(cleanupDone); store.RunHistoryCleanup(background) }()
	expiryDone := make(chan struct{})
	go func() { defer close(expiryDone); store.RunTaskExpiry(background) }()
	backgroundDone := make(chan struct{})
	go func() {
		defer close(backgroundDone)
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		probes := time.NewTicker(time.Minute)
		defer probes.Stop()
		for {
			select {
			case <-background.Done():
				return
			case t := <-probes.C:
				alertCtx, stop := context.WithTimeout(background, 5*time.Second)
				if err := store.EvaluateOperationalAlerts(alertCtx, t); err != nil && background.Err() == nil {
					slog.Error("operational alert evaluation failed")
				}
				stop()
				work, cancel := context.WithTimeout(background, 5*time.Second)
				if err := store.ScheduleRelayProbes(work, t); err != nil && background.Err() == nil {
					slog.Error("relay probe scheduling failed")
				}
				cancel()
			case <-tick.C:
				work, cancel := context.WithTimeout(background, 5*time.Second)
				if offlineErr := store.ExpireOffline(work, time.Now()); offlineErr != nil && background.Err() == nil {
					slog.Error("node offline expiry failed")
				}
				cancel()

			}
		}
	}()
	store.ConfigureCertificateDirectory(cfg.CertificatesDir)
	store.ConfigureCertificateScanToken(cfg.CertificateScanToken)
	certificateDone := make(chan struct{})
	go func() { defer close(certificateDone); store.RunCertificateSchedule(background) }()
	publicDone := make(chan struct{})
	go func() { defer close(publicDone); store.RunRelayPublicProbes(background, publicChecker) }()
	deliveryDone := make(chan struct{})
	go func() { defer close(deliveryDone); store.RunAlertDelivery(background) }()
	backupDone := make(chan struct{})
	go func() { defer close(backupDone); backups.RunSchedule(background, settings.New(store)) }()
	defer func() {
		finish()
		<-certificateDone
		<-catalogDone
		<-backgroundDone
		<-cleanupDone
		<-expiryDone
		<-backupDone
		<-deliveryDone
		<-publicDone
	}()
	var loginLocations inventory.LocationResolver
	var nodeLocations inventory.NodeLocationResolver
	if cfg.GeoIPDatabase != "" {
		resolver, err := geoip.Open(cfg.GeoIPDatabase)
		if err != nil {
			return err
		}
		loginLocations = resolver
		nodeLocations = resolver
		defer resolver.Close()
	}
	if cfg.IPInfoFallback {
		nodeLocations = geoip.NewIPInfoFallback(loginLocations, cfg.IPInfoToken)
	}
	if nodeLocations != nil {
		locationCtx, stopLocations := context.WithCancel(background)
		locationDone := make(chan struct{})
		go func() { defer close(locationDone); inventory.RunLocations(locationCtx, store, nodeLocations) }()
		defer func() { stopLocations(); <-locationDone }()
	}
	agents := auth.NewAgents(store)
	gate := gateway.New(store, agents)
	store.ConfigureServiceMeters(gate)
	recorder, err := monitoring.NewTelemetryRecorder(startup, store, time.Now())
	if err != nil {
		return err
	}
	gate.SetRecorder(recorder)
	var telemetry *monitoring.TelemetryIngress
	if cfg.TelemetryV3 {
		telemetry = monitoring.NewTelemetryIngress(recorder)
		telemetry.ConfigureDailyTraffic(store)
		telemetry.ConfigureServiceUsage(store)
		telemetry.ConfigureUptime(store)
		telemetry.ConfigureAlerts(store)
		gate.ConfigureTelemetry(telemetry)
	} else if err = store.SuspendUnobservableRollout(startup); err != nil {
		return fmt.Errorf("suspend Agent rollout: %w", err)
	}
	observeRollout := func(node string, now time.Time) (heartbeat, sample time.Time) {
		if health := gate.AgentHealth(node); health.HeartbeatAt != nil {
			heartbeat = *health.HeartbeatAt
		}
		if telemetry != nil {
			sample = telemetry.FreshFastAt(node, now)
		}
		return
	}
	store.ConfigureRolloutObserver(observeRollout)
	updatesDone := make(chan struct{})
	go func() {
		defer close(updatesDone)
		agentupdate.Run(background, store, releaseClient, observeRollout)
	}()
	defer func() {
		finish()
		<-updatesDone
	}()
	metricsCtx, stopMetrics := context.WithCancel(context.Background())
	metricsDone := make(chan struct{})
	go func() { defer close(metricsDone); recorder.Run(metricsCtx) }()
	defer func() {
		gate.Close()
		stopMetrics()
		<-metricsDone
		flush, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := recorder.Flush(flush, time.Now(), true); err != nil {
			slog.Error("final metric history flush failed")
		}
	}()
	srv := &http.Server{Addr: cfg.ListenAddr, Handler: httpapi.NewRouter(httpapi.Dependencies{EngineCatalog: catalog, Web: os.DirFS(cfg.WebDir), Locations: loginLocations, TrustedProxies: cfg.TrustedProxies, Telemetry: telemetry, Cleanup: store, Audit: store, History: store, DailyTraffic: store, TCPHistory: store, Settings: settings.New(store), Backups: backups, Auth: users, Agents: agents, Nodes: store, Tasks: scheduler.New(store), Gateway: gate, Ready: store, Origin: cfg.Origin, AllowedOrigins: cfg.AllowedOrigins, Shutdown: ctx}), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16384, TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12}}
	var cert panelCertificate
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	defer signal.Stop(hup)
	var renew <-chan time.Time
	if cfg.TLSCert != "" {
		if err := cert.reload(cfg.TLSCert, cfg.TLSKey); err != nil {
			return fmt.Errorf("load panel TLS key pair: %w", err)
		}
		srv.TLSConfig.GetCertificate = cert.get
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		renew = ticker.C
	}
	result := make(chan error, 1)
	go func() {
		if cfg.TLSCert != "" {
			result <- srv.ListenAndServeTLS("", "")
		} else {
			result <- srv.ListenAndServe()
		}
	}()
	slog.Info("viorka API starting", "listen", cfg.ListenAddr)
	for {
		select {
		case <-hup:
		case <-renew:
		case err = <-result:
			if errors.Is(err, http.ErrServerClosed) {
				return nil
			}
			return err
		case <-ctx.Done():
			gate.Close()
			shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			err = srv.Shutdown(shutdown)
			if err != nil {
				srv.Close()
			}
			return err
		}
		if cfg.TLSCert != "" {
			if err := cert.reload(cfg.TLSCert, cfg.TLSKey); err != nil {
				slog.Warn("panel TLS reload failed, retaining active certificate", "error", err)
			}
		}
	}
}

func openStorage(ctx context.Context, cfg config.Config) (*storage.Store, *settings.Backups, error) {
	pending, err := settings.NewVersionedBackups(cfg.DatabasePath, nil, storage.ValidateBackupSnapshot, storage.ExpandPackedSnapshot, false)
	if err != nil {
		return nil, nil, err
	}
	prepare := func(ctx context.Context, snapshot string) error {
		if cfg.DatabaseDriver != "postgres" {
			if err := storage.PreserveRestoreRevocations(ctx, snapshot, cfg.DatabasePath); err != nil {
				return fmt.Errorf("preserve local revocations: %w", err)
			}
		}
		return storage.PrepareRestoreWithKey(ctx, snapshot, cfg.DatabasePath+".engine-key")
	}
	var store *storage.Store
	if cfg.DatabaseDriver == "postgres" {
		restore := func(ctx context.Context, snapshot string) error {
			// Open only after the prepared archive passed its key check.
			store, err = storage.OpenPostgresWithReader(ctx, cfg.DatabaseURL, cfg.DatabaseReadURL, cfg.DatabasePath)
			if err != nil {
				return err
			}
			return store.RestorePostgresSnapshot(ctx, snapshot)
		}
		err = pending.ApplyPendingDatabase(ctx, cfg.DatabasePath, prepare, restore)
		if err == nil && store == nil {
			store, err = storage.OpenPostgresWithReader(ctx, cfg.DatabaseURL, cfg.DatabaseReadURL, cfg.DatabasePath)
		}
	} else {
		err = pending.ApplyPending(ctx, cfg.DatabasePath, prepare, storage.CheckpointBeforeRestore)
		if err == nil {
			store, err = storage.Open(ctx, cfg.DatabasePath)
		}
	}
	if err != nil {
		if store != nil {
			store.Close()
		}
		return nil, nil, err
	}
	backups, err := settings.NewVersionedBackups(cfg.DatabasePath, store, storage.ValidateBackupSnapshot, storage.ExpandPackedSnapshot, !cfg.BackupV2)
	if err != nil {
		store.Close()
		return nil, nil, err
	}
	return store, backups, nil
}
