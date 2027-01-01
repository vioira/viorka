package storage

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/inventory"
	"github.com/vioira/viorka/internal/monitoring"
	"github.com/vioira/viorka/internal/settings"
	"github.com/vioira/viorka/internal/testutil/sqlitefixture"
)

func TestPostgresPlaceholders(t *testing.T) {
	query := "SELECT ?, '?', \"?\", 'it''s ?', $$?$$, $body$?$body$, ? -- ?\n/* ? /* ? */ ? */ WHERE id=?"
	want := "SELECT $1, '?', \"?\", 'it''s ?', $$?$$, $body$?$body$, $2 -- ?\n/* ? /* ? */ ? */ WHERE id=$3"
	if got := postgresSQL(query); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func recordFixtureTime(t *testing.T, phase string, start time.Time) {
	t.Helper()
	t.Attr("fixture."+phase+"_ns", strconv.FormatInt(time.Since(start).Nanoseconds(), 10))
}

var openFixtureDB = sqlitefixture.NewOpener(Open)

func openRepositoryTestStore(t *testing.T, path string) (*Store, error) {
	t.Helper()
	if os.Getenv("VIORKA_STORAGE_TEST_DRIVER") == "postgres" {
		return newPostgresTestStore(t, path), nil
	}
	return openFixtureDB(t, context.Background(), path)
}

func newPostgresTestStore(t *testing.T, path string) *Store {
	t.Helper()
	return newPostgresTestStoreWithReplica(t, path, "")
}

func TestPostgresRepositories(t *testing.T) {
	if os.Getenv("VIORKA_TEST_POSTGRES") == "" {
		t.Skip("VIORKA_TEST_POSTGRES is not set")
	}
	t.Setenv("VIORKA_STORAGE_TEST_DRIVER", "postgres")
	if postgresTemplateEnabled(t) {
		startPostgresFixtureTemplate(t)
	}
	tests := []struct {
		name string
		run  func(*testing.T)
	}{
		{"scheduled backup failure queues a notification", TestBackupFailureEnqueuesNotification},
		{"expiry_preserves_observed", TestExpirePreservesObservedForUnsentAndInspect},
		{"history_cleanup", TestHistoryCleanup},
		{"cleanup_snapshot", TestCleanupSnapshotAndRollback},
		{"task_cancel", TestTaskCancelAndForceFinish},
		{"public_origin", TestStorePublicOrigin},
		{"engine_profile_session", TestEngineProfileSession},
		{"engine_profile_restore", TestEngineProfileRestore},
		{"engine_profile_maintenance", TestEngineProfileMaintenance},
		{"engine_profile_expiry", TestEngineProfileExpiredQueue},
		{"engine_profile_relay", TestEngineProfileRelay},
		{"audit_filters", TestAuditLogsFiltered},
		{"task_filters", TestTaskPageFiltered},
		{"task_attempts", TestTaskAttemptEvents},
		{"task_deadlines", TestLateTaskReplies},
		{"task_idempotency", TestTaskIdempotencyAcrossOperations},
		{"task_reply_payload", TestTaskReplyRejectsMixedPayloads},
		{"agent_update_idempotency", TestAgentUpdateIdempotencyAndEnrollment},
		{"agent_rollout_fence", TestAgentRolloutDispatchFence},
		{"agent_rollout_immediate_pause", TestAgentRolloutImmediatePause},
		{"task_inspection", TestTaskEngineInspection},
		{"node_options", TestNodeOptions},
		{"cancel_recovery", TestCancellingQueuedGrantKeepsIntentAndRecoveryCanRestart},
		{"grant_revocation", TestEngineGrantRevocationAndRoleChecks},
		{"subscription_transfer", TestSubscriptionOwnershipTransferOnAdminDeparture},
		{"tcp_expanded", TestTCPHistoryExpandedTargets},
		{"tcp_display", TestTCPProbeDisplaySelection},
		{"probe_settings_cache", TestProbeSettingsCacheFollowsCommits},
		{"default_icmp_probe_migration", TestDefaultICMPProbeMigration},
		{"probe_delivery", TestReserveProbeDelivery},
		{"probe_delivery_migration", TestProbeDeliveryMigration},
		{"probe_concurrency", TestProbeConcurrency},
		{"probe_concurrency_snapshot", TestProbeConcurrencySnapshot},
		{"enrollment", TestAtomicEnrollmentAndExpiry},
		{"enrollment_settings", TestEnrollmentSettingsTransaction},
		{"agent_update_delivery", TestAgentUpdateProxyAndFailure},
		{"agent_rollout", TestAgentRollout},
		{"agent_rollout_snapshot", TestAgentRolloutSnapshot},
		{"agent_rollout_pause", TestAgentRolloutPause},
		{"agent_rollout_claim", TestAgentRolloutClaimAndResume},
		{"agent_rollout_reenrollment", TestAgentRolloutReenrollment},
		{"native_probe_releases", TestNativeProbesExcludeLinuxReleases},
		{"relay", TestRelayPublicationAndWithdrawal},
		{"relay_landing_roles_and_review", TestLandingRolesAndReviewFence},
		{"relay_page_shared_entry", TestRelayPageSharedEntry},
		{"relay_summary_paging", TestRelaySummaryPaging},
		{"relay_credential_confirmation", TestRelayCredentialConfirmationPreservesPendingDraft},
		{"relay_legacy_shared_ss2022", TestRelayLegacySharedSS2022CredentialReview},
		{"relay_binding_transport", TestRelayBindingTransportConstraint},
		{"port_allocation_management", TestPortAllocationRangeAndPermissions},
		{"shared_shadowsocks_preset", TestPresetUpdateSharedShadowsocks},
		{"member_quota_enforcement", TestMemberQuotaEnforcement},
		{"singbox_tail_settlement", TestSingboxSharedTailSettlement},
		{"member_traffic_storage", TestMemberTrafficStorage},
		{"member_traffic_upgrade", TestMemberTrafficUpgrade},
		{"member_traffic_query", TestMemberTrafficQuery},
		{"member_traffic_snapshot", TestMemberTrafficSnapshot},
		{"member_traffic_archive", TestMemberTrafficArchive},
		{"member_traffic_backup_service", TestMemberTrafficBackupService},
		{"member_traffic_concurrency", TestMemberTrafficConcurrency},
		{"member_traffic_singbox", TestMemberTrafficSingboxCharges},
		{"singbox_admission_accounting", TestSingboxAdmissionAccounting},
		{"singbox_admission_shared", TestSingboxAdmissionSharedLifecycle},
		{"singbox_admission_freshness", TestSingboxAdmissionFreshness},
		{"singbox_admission_legacy_upgrade", TestSingboxAdmissionLegacyUpgrade},
		{"singbox_admission_recovery", TestSingboxAdmissionFailureRecovery},
		{"singbox_admission_undelivered", TestSingboxAdmissionUndeliveredPause},
		{"dual_quota_counters", TestDualQuotaCounters},
		{"meter_health_singbox", TestNodeMeterHealthShared},
		{"meter_health_xray", TestNodeMeterHealthXrayCurrentVersion},
		{"meter_health_relay", TestNodeMeterHealthDedicatedRelay},
		{"shared_grant_quota_meters", TestSharedGrantQuotaMeters},
		{"relay_admission_isolation", TestRealmAdmissionIsolation},
		{"member_relay_export", TestMemberLandingRelayExport},
		{"member_subscription_exclusive", TestMemberSubscriptionExclusiveServices},
		{"member_allocations", TestMemberResourceAllocation},
		{"meter_preflight", TestServiceMeterPreflightAllEdits},
		{"meter_fences", TestServiceMeterPreflightFences},
		{"meter_assignment", TestServiceMeterAssignmentAndProtection},
		{"meter_export", TestServiceMeterMissingAndStaleExports},
		{"meter_reassignment", TestServiceMeterReassignmentAndConcurrentEdit},
		{"personal_subscription", TestPersonalSubscriptionUniqueness},
		{"member_portal_credentials", TestMemberPortalAndConsoleCredentials},
		{"member_cursor", TestMemberPaginationBeyondOldLimit},
		{"member_assignment_timestamp", TestMemberSubscriptionAssignmentTime},
		{"shared_subscription", TestPersonalSharedServiceDistribution},
		{"singbox_stopped_shared_subscription", TestStoppedSingboxSharedServiceAcceptsMultipleMembers},
		{"proxy_services", TestProxyServices},
		{"proxy_service_counts", TestProxyServiceCountsAcrossPages},
		{"engine_presence", TestEnginePresenceScopesPeersAndAssignment},
		{"engine_musl_release", TestEngineInstallPinsMuslAsset},
		{"engine_download_proxy", TestEngineDownloadProxyRequiresNegotiationAndPinsPrefix},
		{"engine_outbound_ip_mode", TestEngineOutboundIPMode},
		{"engine_outbound_ip_mode_sync", TestEngineOutboundIPModeSync},
		{"engine_outbound_ip_mode_stop", TestOutboundIPModeLegacyStop},
		{"engine_outbound_ip_mode_shared", TestOutboundIPModeSharedUsers},
		{"alert_node_scope_deletion", TestDeletingFinalAlertNodeDoesNotBroadenRule},
		{"alert_offline_exclusions", TestOfflineAlertExclusions},
		{"alert_metric_exclusions", TestMetricAlertExclusions},
		{"alert_sampling", TestAlertSamplingPreview},
		{"relay_export_fence", TestSubscriptionFenceTracksRelayMeterAssignmentAndLastAppliedPath},
		{"alert_concurrent_channels", TestBlockedChannelDoesNotDelayOtherChannels},
		{"reality_override", TestRealityOverrideRoundTripAndInheritance},
		{"relay_reviewed_nat", TestRelayReviewedNATPortAndRevokedAssignment},
		{"relay_public_gate", TestRelayPublicProbeSubscriptionGate},
		{"relay_public_refresh", TestPeriodicPublicProbeFailureThreshold},
		{"telemetry_two_partitions", TestTelemetryHistoryTwoPartitionsRangeAndGaps},
		{"daily_traffic_reconciliation", TestDailyTrafficReconciliation},
		{"daily_traffic_window", TestDailyTrafficIntervalWindow},
		{"tcp_history_extrema", TestTCPHistoryPartitionsResolutionAndConstraints},
		{"relay_public_auth", TestRelayPublicProbeRevokedMappingAndGrants},
		{"relay_race", TestRelayConcurrentEditsAndLatePublish},
		{"relay_rollback", TestRelayFailedSwitchUsesOnlyConfirmedRollback},
		{"relay_draft", TestRelayKeepsUnpublishedManualRule},
		{"relay_grants", TestRelayCleanupAfterLandingGrantLoss},
		{"relay_probe", TestRelayProbeCapabilityRevisionAndTransientFailure},
		{"relay_probe_tasks", TestRelayProbeTaskVisibility},
		{"relay_probe_migration", TestRelayProbeTaskMigration},
		{"relay_mapping", TestRelayConcurrentPublicMappingClaims},
		{"relay_nat", TestRelayProviderMappingAcceptsMatchingWildcard},
		{"relay_review", TestRelayPublishReviewsCurrentInstanceWithoutRewritingRoute},
		{"relay_landings", TestRelayLandingSelection},
		{"relay_landing_protocols", TestRelayLandingProtocols},
		{"relay_periodic", TestRelayPeriodicProbeUsesCurrentGrantAndCooldown},
		{"relay_restore", TestRelayRestoredBackupRetainsHistoryAndIsolatesDistribution},
		{"relay_switch", TestRelaySwitchPausesBeforeDispatch},
		{"task_leases", TestTaskLeaseAttemptFencingAndRecovery},
		{"expiry", TestExpiredCredentialsAndOfflineTaskExpiry},
		{"password_cas", TestPasswordCASInvalidatesSessionsAndRejectsStaleLogin},
		{"turnstile_settings", TestTurnstileSettings},
		{"agent_user_agent", TestAgentUserAgentSettings},
		{"turnstile_migration", TestTurnstileMigration},
		{"turnstile_restore", TestTurnstileRestoreGuards},
		{"last_admin", TestConcurrentLastAdminProtection},
		{"offline_notifications", TestOfflineNotificationPreference},
		{"offline_alert_policy", TestOfflineAlertPolicyChanges},
		{"offline_shutdown", TestOfflineShutdownAndRecovery},
		{"offline_reconnect", TestOfflineReconnectBeforeNextTick},
		{"notification_rules", TestAlertIncidentAndOutbox},
		{"monthly_alert_recovery", TestMonthlyAlertRecoveryNeedsCompleteUsageOrReset},
		{"notification_delivery", TestAlertDeliveryRetriesAreIndependent},
		{"notification_queue", TestAlertQueueSummaryAndReviewedCancellations},
		{"bark_device_change", TestBarkDeviceChangeCancelsQueuedAndRetryDeliveries},
		{"notification_snapshot", TestRestoreClearsAlertSecretsAndPendingPush},
		{"origin_migration", TestOriginConfirmationRequiresCurrentSessionAndTarget},
		{"offline_batch", TestOfflineBatchPrioritizesMissingHeartbeat},
		{"task_center", TestTaskCenterPaginationMetadataAndSummary},
		{"offline_window", TestOfflineWindowAndRecovery},
		{"registration", TestBatchRegistrationAtomicQuotaAndIdentity},
		{"registration_categories", TestBatchRegistrationCategories},
		{"registration_snapshot", TestBatchRegistrationSnapshot},
		{"registration_concurrency", TestBatchConcurrentSameKeyAndRevocation},
		{"overview", TestOverviewPermissionsAndSync},
		{"overview_extended", TestOverviewExtendedInsightsAndRBAC},
		{"overview_member_services", TestOverviewMemberServices},
		{"overview_relay_grants", TestOverviewRelayGrantScope},
		{"overview_relay_public_probe", TestOverviewRelayCurrentPublicProbe},
		{"overview_attention_priority", TestOverviewPrioritizesSevereAttention},
		{"overview_lifecycle", TestOverviewLifecycleSchedulesThresholds},
		{"overview_agent_releases", TestOverviewAgentReleaseFreshness},
		{"overview_subscription_fetch_counts", TestOverviewSubscriptionFetchCounts},
		{"subscription_access_batch_retry", TestSubscriptionAccessBatchRetry},
		{"overview_subscription_fetch_window", TestOverviewSubscriptionFetchWindow},
		{"overview_subscription_fetch_migration_and_snapshot", TestOverviewSubscriptionFetchMigrationAndSnapshot},
		{"overview_traffic_top_nodes", TestOverviewTrafficTopNodes},
		{"overview_traffic_day_end_tolerance", TestOverviewTrafficDayEndTolerance},
		{"overview_traffic_sample_time", TestOverviewTrafficSampleTime},
		{"overview_traffic_registration_overlap", TestOverviewTrafficRegistrationOverlapBoundary},
		{"public_status", TestStatusCategoryTransactionAndSnapshot},
		{"public_traffic", TestLifetimeDeduplicatesOverlappingGenerations},
		{"daily_registration_boundary", TestDailyTrafficRegistrationBoundary},
		{"daily_date_boundaries", TestDailyTrafficDateBoundaries},
		{"metric_list_scope", TestMetricListScopeAndCurrentDays},
		{"node_assets", TestNodeAssetsPersistAndRestore},
		{"node_assets_concurrency", TestConcurrentNodeBillingEdits},
		{"subscription_node_deletion", TestSubscriptionNodeDeletionRemovesSelections},
		{"subscription_node_cleanup_migration", TestSubscriptionNodeCleanupMigration},
		{"retire_offline_shared_service", TestRetireOfflineNodeWithSharedService},
		{"retire_offline_relay_dependencies", TestRetireOfflineNodeRelayDependencies},
		{"retire_offline_relay_cycle", TestRetireOfflineNodesRelayCycle},
		{"retire_offline_state_guard", TestRetireOfflineNodeStateGuard},
		{"rename", TestRenameNodeCASAuditAndIdentity},
		{"draft_cas_ports", TestEngineDraftCASAndSharedPortReservations},
		{"engine_authorization", TestEngineAuthorizationAndAtomicSubmission},
		{"engine_inspect_idempotency", TestEngineInspectIdempotencyWithStaleDraft},
		{"engine_publish", TestEnginePublicationVersions},
		{"engine_install_selection", TestEngineInstallLocksCatalogSelection},
		{"engine_version_bounds", TestEngineVersionBoundaries},
		{"engine_upgrade_inspection", TestEngineUpgradeInspectionReconcilesLostResult},
		{"engine_inspection_after_lost_apply", TestEngineInspectionAfterLostApplyKeepsConfigurationUnverified},
		{"reenrollment_verification", TestReenrollmentVerifiesEachEngine},
		{"reenrollment_retry", TestReenrollmentFailedCheckRemainsUnknownAndRetries},
		{"engine_apply", TestEngineApplicationRetainsLaterDraftAndDeletion},
		{"engine_offline", TestEngineManualStopAndOffline},
		{"engine_rotation", TestEngineCredentialRotationCannotBeUndoneByRestore},
		{"engine_cipher", TestEngineCipherBindsResourceAndDetectsTampering},
		{"engine_empty_draft", TestEngineEmptyDraftServiceList},
		{"engine_uninstall", TestEngineUninstallServiceChoices},
		{"singbox_shared_service_removal", TestSingboxSharedServiceRemovalAndUninstall},
		{"engine_reinstall_draft", TestEngineDraftSaveAfterReinstall},
		{"engine_diagnostics", TestEngineDependencyDiagnostic},
		{"engine_endpoint", TestPublicEndpointApplyDoesNotDispatch},
		{"engine_summaries", TestNodeEngineSummariesRespectGrantsAndInstallation},
		{"engine_configuration", TestEngineConfigurationReadIsScopedAndDoesNotApply},
		{"certificate_management", TestCertificateManagement},
		{"available_node_certificates", TestAvailableNodeCertificates},
		{"certificate_revocation", TestCertificateVersionRevocationAndRestore},
		{"anonymous_ceremonies", TestConcurrentAnonymousCeremonies},
		{"account_retirement_restore", TestSnapshotPreservesAccountRetirements},
		{"retired_last_administrator", TestSnapshotRejectsRetiredLastAdministrator},
		{"certificate_recovered_binding", TestRecoveredCertificateBindingRequiresInspection},
		{"certificate_lease", TestCertificateLeaseRecoveryAndQueuedVersion},
		{"certificate_alerts", TestCertificateAlertTransitionsAndScope},
		{"certificate_expiry", TestCertificateExpiryUsesPublishedVersions},
		{"certificate_scanner", TestCertificateScannerHistory},
		{"certificate_versions", TestCertificateVersionStorage},
		{"certificate_baseline", TestCertificateBaselineDefaults},
		{"quic_inbounds", TestQUICPresetMixedEngineDeployment},
		{"hysteria2_options", TestHysteria2OptionsLifecycle},
		{"hysteria2_snapshot", TestHysteria2OptionsSnapshotAndDowngrade},
		{"hopping_publish", TestHoppingPublishAndInterval},
		{"hopping_conflicts", TestHoppingReservationConflicts},
		{"hopping_nat", TestHoppingNATMapping},
		{"hopping_snapshot", TestHoppingSnapshot},
		{"hopping_shared", TestHoppingSharedEndpoint},
		{"hopping_pending", TestHoppingRetainsAppliedPublicPort},
		{"quic_service_sni", TestQUICServiceSNI},
		{"quic_preset_certificate", TestPresetUpdatePinnedCertificateSAN},
		{"plain_proxy_inbound", TestPlainProxyPresetDeployment},
		{"ss_inbound", TestShadowsocksPresetDeployment},
		{"shadowsocks_preset", TestShadowsocksPresetLifecycle},
		{"preset_sync", TestPresetSyncOfflineLatestAndOverrides},
		{"preset_inflight", TestPresetSyncInFlightAndStoppedIntent},
		{"preset_cancel_lifecycle", TestCancelQueuedLifecycleKeepsPresetEdits},
		{"preset_permissions", TestPresetConfirmationAndPermissions},
		{"preset_failures", TestPresetSyncConflictAndFailureAreNotSuccess},
		{"preset_concurrency", TestPresetConcurrentEditsHaveSingleWinner},
		{"config_list_filters", TestConfigListFilters},
		{"outbound_references", TestOutboundEncryptionAndReferenceValidation},
		{"outbound_sync", TestOutboundSyncPreservesUnpublishedDraftAndCredentials},
		{"outbound_preset", TestOutboundRoutingSurvivesPresetUpdate},
		{"outbound_delete", TestOutboundDeletionWaitsForAppliedRemoval},
		{"outbound_concurrency", TestOutboundConcurrentUpdateSingleWinner},
		{"subscriptions", TestSubscriptionTokenRulesAndBoundedAccess},
		{"subscription_queries", TestSubscriptionCandidateCursor},
		{"candidate_export_scope", TestSubscriptionCandidateBatchScope},
		{"subscription_recovery_page", TestSubscriptionRecoveryPageLookahead},
		{"subscription_template_defaults", TestSubscriptionTemplatesDefaultsAndReferences},
		{"subscription_template_impact", TestSubscriptionTemplateImpactAndRestore},
		{"subscription_template_history", TestSubscriptionTemplateHistoryRetentionAndSnapshot},
		{"subscription_permissions", TestSubscriptionPermissionsAreRechecked},
		{"subscription_rules", TestSubscriptionSharedRuleRequiresCurrentImpactConfirmation},
		{"subscription_rule_swap", TestSubscriptionRuleSwap},
		{"subscription_stopped", TestSubscriptionRetainsPublishedServicesWhenStopped},
		{"history_rotation", TestTelemetryWeekRotationForeignKeysAndLateArrival},
		{"memory_ratios", TestMemoryRatioHistory},
		{"history_late_uptime", TestLateSlowUptimePreservesCommittedHistory},
		{"history_clock", TestTelemetryMissedWeeksAndRollback},
		{"history_constraints", TestTelemetryConstraintsAndWholeNodeBudget},
		{"history_ranges", TestTelemetryHistoryTwoPartitionsRangeAndGaps},
	}
	t.Attr("required_contracts", strconv.Itoa(len(tests)))
	for _, test := range tests {
		t.Run(test.name, test.run)
	}
}

func TestPostgresSnapshotAndSchema(t *testing.T) {
	t.Setenv("VIORKA_STORAGE_TEST_DRIVER", "postgres")
	s := engineFixture(t)
	ctx := context.Background()
	if err := s.InitSettings(ctx, "https://panel.example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO web_sessions VALUES('token','admin','csrf','2099-01-01T00:00:00Z'); INSERT INTO login_history(id,token_hash,user_id,method,source,user_agent,first_ip,latest_ip,created_at,last_active_at,expires_at) VALUES('login','token','admin','password','','','','','now','now','2099-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveNodeSettings(ctx, "admin", "node", nil, &inventory.DomainUpdate{Value: "backup.example.org"}, nil, nil, ""); err != nil {
		t.Fatal(err)
	}
	encrypted, err := s.sealEngine("sing", []byte(`{"secret":"snapshot-secret"}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`INSERT INTO engine_credentials(engine_id,encrypted) VALUES('sing',?);
 INSERT INTO users(id,username,role,created_at) VALUES('backup-member','backup-member','member','now');
 INSERT INTO subscriptions(id,user_id,owner_id,name,mihomo_port,created_at,updated_at) VALUES('sub','backup-member','admin','backup',7890,'now','now');
 INSERT INTO subscription_accesses(id,subscription_id,at,user_agent,rule_id,format,result) VALUES(100,'sub','now','','','mihomo','ok')`, encrypted); err != nil {
		t.Fatal(err)
	}
	backups, err := settings.NewBackups(s.localPath, s, ValidateSnapshot)
	if err != nil {
		t.Fatal(err)
	}
	record, err := backups.Create(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if err = backups.PrepareRestore(ctx, "admin", record.ID); err != nil {
		t.Fatal(err)
	}
	snapshot := filepath.Join(t.TempDir(), "snapshot.db")
	if err := s.Backup(ctx, snapshot); err != nil {
		t.Fatal(err)
	}
	if err := s.Backup(ctx, snapshot); err == nil {
		t.Fatal("overwrote existing snapshot")
	}
	if err := ValidateSnapshot(ctx, snapshot); err != nil {
		t.Fatal(err)
	}
	assertPostgresSnapshotSchemaParity(t, s.db, snapshot)
	if err := PrepareRestoredSnapshot(ctx, snapshot); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE users SET username='changed' WHERE id='admin'`); err != nil {
		t.Fatal(err)
	}
	// Inject an import failure after TRUNCATE to verify the whole restore rolls back.
	if _, err := s.db.Exec(`CREATE FUNCTION reject_restore() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected restore failure'; END $$; CREATE TRIGGER reject_restore BEFORE INSERT ON nodes FOR EACH ROW EXECUTE FUNCTION reject_restore()`); err != nil {
		t.Fatal(err)
	}
	if err := backups.ApplyPendingDatabase(ctx, s.localPath, PrepareRestoredSnapshot, s.RestorePostgresSnapshot); err == nil {
		t.Fatal("expected restore failure")
	}
	if pending, err := backups.Pending(); err != nil || pending != record.ID {
		t.Fatalf("failed restore lost pending plan: %s %v", pending, err)
	}
	var unchanged string
	if err := s.db.QueryRow(`SELECT username FROM users WHERE id='admin'`).Scan(&unchanged); err != nil || unchanged != "changed" {
		t.Fatalf("failed restore changed database: %q %v", unchanged, err)
	}
	if _, err := s.db.Exec(`DROP TRIGGER reject_restore ON nodes; DROP FUNCTION reject_restore()`); err != nil {
		t.Fatal(err)
	}
	if err := backups.ApplyPendingDatabase(ctx, s.localPath, PrepareRestoredSnapshot, s.RestorePostgresSnapshot); err != nil {
		t.Fatal(err)
	}
	var name string
	var sessions int
	if err := s.db.QueryRow(`SELECT username FROM users WHERE id='admin'`).Scan(&name); err != nil || name != "admin" {
		t.Fatalf("restored username %q: %v", name, err)
	}
	if err := s.db.QueryRow(`SELECT count(*) FROM web_sessions`).Scan(&sessions); err != nil || sessions != 0 {
		t.Fatalf("restored sessions %d: %v", sessions, err)
	}
	var ended string
	if err := s.db.QueryRow(`SELECT end_reason FROM login_history WHERE id='login'`).Scan(&ended); err != nil || ended != "revoked" {
		t.Fatalf("session trigger %q: %v", ended, err)
	}
	if pending, err := backups.Pending(); err != nil || pending != "" {
		t.Fatalf("completed restore retained plan: %s %v", pending, err)
	}
	node, err := s.Node(ctx, "node")
	if err != nil || node.Domain != "backup.example.org" {
		t.Fatal(node.Domain, err)
	}
	var restoredCipher string
	if err := s.db.QueryRow(`SELECT encrypted FROM engine_credentials WHERE engine_id='sing'`).Scan(&restoredCipher); err != nil {
		t.Fatal(err)
	}
	plaintext, err := s.openEngine("sing", restoredCipher)
	if err != nil || string(plaintext) != `{"secret":"snapshot-secret"}` {
		t.Fatalf("restored engine secret: %v", err)
	}
	var accessID int64
	if err := s.db.QueryRow(`INSERT INTO subscription_accesses(subscription_id,at,user_agent,rule_id,format,result) VALUES('sub','now','','','mihomo','ok') RETURNING id`).Scan(&accessID); err != nil || accessID != 101 {
		t.Fatalf("restored identity sequence: %d %v", accessID, err)
	}
	// Foreign keys and conflict classification must survive a restore.
	_, err = s.db.Exec(`INSERT INTO engine_credentials(engine_id,encrypted) VALUES('missing','invalid')`)
	if !errors.Is(constraint(err), auth.ErrConflict) {
		t.Fatalf("foreign key classification: %v", err)
	}
	if _, err = s.db.Exec(`UPDATE schema_migrations SET sha256='modified' WHERE version='0001_accounts.up.sql'`); err != nil {
		t.Fatal(err)
	}
	if err = s.migratePostgres(ctx); err == nil || !strings.Contains(err.Error(), "modified") {
		t.Fatalf("migration checksum: %v", err)
	}
}

func assertPostgresSnapshotSchemaParity(t *testing.T, postgres *sql.DB, snapshot string) {
	t.Helper()
	sqlite, err := snapshotDB(snapshot, true)
	if err != nil {
		t.Fatal(err)
	}
	defer sqlite.Close()

	type flags struct{ notNull, primaryKey bool }
	columns := func(db *sql.DB, query string) map[[2]string]flags {
		t.Helper()
		rows, err := db.QueryContext(t.Context(), query)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		out := map[[2]string]flags{}
		for rows.Next() {
			var table, column string
			var f flags
			if err := rows.Scan(&table, &column, &f.notNull, &f.primaryKey); err != nil {
				t.Fatal(err)
			}
			out[[2]string{table, column}] = f
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}
	// SQLite reports INTEGER PRIMARY KEY rowid aliases as nullable in table_info.
	want := columns(sqlite, `SELECT t.name, c.name,
		c."notnull"=1 OR (c.pk=1 AND upper(c.type)='INTEGER' AND NOT EXISTS(
			SELECT 1 FROM pragma_table_info(t.name) WHERE pk>1
		)), c.pk>0
		FROM sqlite_master t JOIN pragma_table_info(t.name) c
		WHERE t.type='table' AND t.name NOT GLOB 'sqlite_*'`)
	got := columns(postgres, `SELECT t.relname, c.attname, c.attnotnull, EXISTS(
		SELECT 1 FROM pg_catalog.pg_index i
		WHERE i.indrelid=t.oid AND i.indisprimary AND c.attnum=ANY(i.indkey)
	)
	FROM pg_catalog.pg_class t JOIN pg_catalog.pg_attribute c ON c.attrelid=t.oid
	WHERE t.relnamespace=current_schema()::regnamespace AND t.relkind IN ('r','p')
	  AND c.attnum>0 AND NOT c.attisdropped`)
	for name, expected := range want {
		if flags, exists := got[name]; !exists || flags != expected {
			t.Errorf("PostgreSQL column %s.%s present=%t flags=%+v, want %+v", name[0], name[1], exists, flags, expected)
		}
	}
	for name := range got {
		if _, exists := want[name]; !exists {
			t.Errorf("unexpected PostgreSQL column %s.%s", name[0], name[1])
		}
	}
}

func TestPostgresConnectionCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := OpenPostgres(ctx, "postgresql://panel:private-password@localhost/viorka", filepath.Join(t.TempDir(), "panel"))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("lost cancellation: %v", err)
	}
	if strings.Contains(err.Error(), "private-password") {
		t.Fatal("connection error leaked password")
	}
}

func TestPostgresReadPoolDuringWrite(t *testing.T) {
	s := newPostgresTestStore(t, filepath.Join(t.TempDir(), "panel"))
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	writer, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Rollback()
	if s.db.Stats().MaxOpenConnections != 1 || s.reader().Stats().MaxOpenConnections != 4 || s.historyReader() != s.reader() {
		t.Fatal("unexpected primary connection pools")
	}
	if _, err = writer.ExecContext(ctx, "INSERT INTO users(id,username,role,created_at) VALUES('uncommitted','uncommitted','member','now')"); err != nil {
		t.Fatal(err)
	}
	if totals, err := s.StatusLifetimes(ctx, []string{"absent"}, time.Now()); err != nil || len(totals) != 0 {
		t.Fatalf("public lifetime read during write: %v, %v", totals, err)
	}
	reader, err := s.reader().Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	var found bool
	if err = reader.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM users WHERE id=?)", "uncommitted").Scan(&found); err != nil || found {
		t.Fatalf("read during write: found=%v err=%v", found, err)
	}
	if _, err = reader.ExecContext(ctx, "UPDATE users SET username=username WHERE id='uncommitted'"); err == nil {
		t.Fatal("reader accepted a write")
	}
	if err = reader.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM pg_prepared_statements WHERE statement LIKE 'SELECT EXISTS(SELECT 1 FROM users WHERE id=%')").Scan(&found); err != nil || !found {
		t.Fatalf("prepared read: found=%v err=%v", found, err)
	}
}

func TestPostgresReplicaHistory(t *testing.T) {
	replicaURL := os.Getenv("VIORKA_TEST_POSTGRES_REPLICA")
	if replicaURL == "" {
		t.Skip("VIORKA_TEST_POSTGRES_REPLICA is not set")
	}
	s := newPostgresTestStoreWithReplica(t, filepath.Join(t.TempDir(), "panel"), replicaURL)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	var standby bool
	if err := s.historyReader().QueryRowContext(ctx, "SELECT pg_is_in_recovery()").Scan(&standby); err != nil || !standby {
		t.Fatalf("history database must be a PostgreSQL standby: in_recovery=%t err=%v", standby, err)
	}

	metricNode(t, s, "replica-node")
	sampled := time.Now().UTC().Truncate(time.Minute)
	point := tcpPoint(sampled, 37)
	if err := s.SaveTelemetryHistory(ctx, []monitoring.NodeHistory{{Node: "replica-node", TCPProbes: []monitoring.TCPHistoryPoint{point}}}, sampled); err != nil {
		t.Fatal(err)
	}
	var lsn string
	if err := s.db.QueryRowContext(ctx, "SELECT pg_current_wal_insert_lsn()::text").Scan(&lsn); err != nil {
		t.Fatal(err)
	}
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		var caughtUp bool
		if err := s.historyReader().QueryRowContext(ctx, "SELECT coalesce(pg_last_wal_replay_lsn() >= ?::text::pg_lsn, false)", lsn).Scan(&caughtUp); err != nil {
			t.Fatal(err)
		}
		if caughtUp {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("standby did not replay test row at %s: %v", lsn, ctx.Err())
		case <-ticker.C:
		}
	}

	// With every primary slot leased, only the replica can serve the public storage method.
	for _, db := range []*sql.DB{s.db, s.reader()} {
		for range db.Stats().MaxOpenConnections {
			conn, err := db.Conn(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
		}
	}
	read, stop := context.WithTimeout(ctx, 3*time.Second)
	defer stop()
	end := sampled.Add(time.Minute)
	history, err := s.TCPProbeHistory(read, "replica-node", []string{point.Targets[0].Target}, sampled, end, end, 60)
	if err != nil || len(history.Points) != 1 || !history.Points[0].SampledAt.Equal(sampled) ||
		len(history.Points[0].Targets) != 1 || *history.Points[0].Targets[0] != *point.Targets[0] {
		t.Fatalf("replicated history with primary pools occupied: %+v, %v", history.Points, err)
	}
}

func TestPostgresRestoreCopyBoundaries(t *testing.T) {
	_, raw := fixtureAdmin(t)
	ctx := t.Context()
	conn, err := pgx.Connect(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	dest, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer dest.Rollback(ctx)
	if _, err = dest.Exec(ctx, `CREATE TEMP TABLE restore_test (id bigint PRIMARY KEY, title text, score double precision)`); err != nil {
		t.Fatal(err)
	}
	db, err := snapshotDB(filepath.Join(t.TempDir(), "copy.db"), false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	src, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Rollback()
	if _, err = src.ExecContext(ctx, `CREATE TABLE restore_test (id INTEGER PRIMARY KEY, title TEXT, score REAL)`); err != nil {
		t.Fatal(err)
	}
	// Empty, exact row boundary, and a final batch after a large text field.
	for _, size := range []int{0, restoreBatchRows, 2*restoreBatchRows + 1} {
		if size > 0 {
			if _, err = src.ExecContext(ctx, `WITH RECURSIVE nums(n) AS (
				VALUES(1) UNION ALL SELECT n+1 FROM nums WHERE n<?)
				INSERT INTO restore_test SELECT n,CASE WHEN n%2=0 THEN '会员' END,n+0.5 FROM nums`, size); err != nil {
				t.Fatal(err)
			}
		}
		if size > restoreBatchRows {
			if _, err = src.ExecContext(ctx, "UPDATE restore_test SET title=? WHERE id=2", strings.Repeat("a", restoreBatchTextBytes)); err != nil {
				t.Fatal(err)
			}
		}
		if err = restoreSnapshotTable(ctx, src, dest, "restore_test"); err != nil {
			t.Fatal(err)
		}
		var got, invalid int
		if err = dest.QueryRow(ctx, `SELECT count(*), count(*) FILTER (
			WHERE id NOT BETWEEN 1 AND $1 OR score IS DISTINCT FROM id+0.5 OR
			CASE WHEN id=2 AND $1>$2 THEN length(title) IS DISTINCT FROM $3
				WHEN id%2=0 THEN title IS DISTINCT FROM '会员' ELSE title IS NOT NULL END)
			FROM restore_test`, size, restoreBatchRows, restoreBatchTextBytes).Scan(&got, &invalid); err != nil {
			t.Fatal(err)
		}
		if got != size || invalid != 0 {
			t.Fatalf("wanted %d rows, got %d with %d invalid", size, got, invalid)
		}
		if _, err = dest.Exec(ctx, "TRUNCATE restore_test"); err != nil {
			t.Fatal(err)
		}
		if _, err = src.ExecContext(ctx, "DELETE FROM restore_test"); err != nil {
			t.Fatal(err)
		}
	}
}
