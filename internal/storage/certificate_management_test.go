package storage

import (
	"bytes"
	"crypto/x509"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/realtime"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestAvailableNodeCertificates(t *testing.T) {
	s := engineFixture(t)
	ctx := t.Context()
	if _, err := s.db.Exec("UPDATE nodes SET certificate_capable=1 WHERE id='node'"); err != nil {
		t.Fatal(err)
	}
	m := proxy.CertificateMaterial{Meta: proxy.CertificateVersionMeta{
		LeafSHA256: strings.Repeat("a", 64), Domains: []string{"edge.example", "*.jp.example"},
		NotBefore: at(time.Now().Add(-time.Hour)), NotAfter: at(time.Now().Add(time.Hour)),
	}, Chain: []byte("test-chain"), Key: []byte("test-key"), ContentSHA256: strings.Repeat("b", 64)}
	m.Leaf = &x509.Certificate{DNSNames: m.Meta.Domains}
	created, err := s.CreateCertificate(ctx, "admin", "Edge", []string{"node"}, m)
	if err != nil {
		t.Fatal(err)
	}
	id := created.Certificate.ID
	if _, err := s.CreateCertificate(ctx, "admin", "Not granted", nil, m); err != nil {
		t.Fatal(err)
	}
	f := proxy.ListCertificatesParams{NodeID: "node", Status: "available"}
	if _, err := s.ListCertificates(ctx, "viewer", f); !errors.Is(err, proxy.ErrForbidden) {
		t.Fatal("missing node permission check", err)
	}
	check := func(sni string, count int) {
		t.Helper()
		f.SNI = sni
		list, err := s.ListCertificates(ctx, "admin", f)
		if err != nil || list.Total != count || len(list.Items) != count {
			t.Fatalf("sni %q: got %+v, %v", sni, list, err)
		}
		if count == 1 {
			c := list.Items[0]
			if c.ID != id || c.TargetVersion != 1 || strings.Join(c.Domains, ",") != "*.jp.example,edge.example" {
				t.Fatal("wrong candidate version", c)
			}
		}
	}
	check("", 1)
	m.ContentSHA256 = strings.Repeat("c", 64)
	m.Meta.Domains = []string{"future.example"}
	m.Chain = []byte("future-chain")
	m.Meta.LeafSHA256 = strings.Repeat("d", 64)
	m.Leaf = &x509.Certificate{DNSNames: m.Meta.Domains}
	preview, err := s.PreviewCertificateVersion(ctx, "admin", id, 1, m)
	if err != nil {
		t.Fatal(err)
	}
	if preview.Unchanged || preview.NextVersion != 2 {
		t.Fatal("renewal test did not create a new version")
	}
	if _, err := s.UploadCertificateVersion(ctx, "admin", id, 1, preview.Confirmation, false, m); err != nil {
		t.Fatal(err)
	}
	check("", 1)
	check("osaka.jp.example", 1)
	check("future.example", 0)
	presets, err := s.ListCertificates(ctx, "admin", proxy.ListCertificatesParams{Status: "preset"})
	if err != nil || presets.Total != 2 || len(presets.Items) != 2 {
		t.Fatal("preset picker must include all valid targets", presets, err)
	}
	for _, c := range presets.Items {
		if c.TargetVersion != 1 || c.ID == id && c.LatestVersion != 2 || strings.Join(c.Domains, ",") != "*.jp.example,edge.example" {
			t.Fatal("preset selector used an undeployed version", c)
		}
	}
	check("a.b.jp.example", 0)
	m.Meta.NotAfter = at(time.Now().Add(-time.Minute))
	if _, err := s.CreateCertificate(ctx, "admin", "Expired", []string{"node"}, m); err != nil {
		t.Fatal(err)
	}
	check("", 1)
	if _, err := s.RevokeCertificateVersion(ctx, "admin", id, 1); err != nil {
		t.Fatal(err)
	}
	check("", 0)
}

func TestCertificateManagement(t *testing.T) {
	s := engineFixture(t)
	ctx := t.Context()
	m := proxy.CertificateMaterial{Meta: proxy.CertificateVersionMeta{
		LeafSHA256: strings.Repeat("a", 64), Domains: []string{"*.example.test"}, NotBefore: at(time.Now().Add(-time.Hour)), NotAfter: at(time.Now().Add(30 * 24 * time.Hour)),
	}, Leaf: &x509.Certificate{DNSNames: []string{"*.example.test"}}, Chain: []byte("validated-test-chain"), Key: []byte("validated-private-material"), ContentSHA256: strings.Repeat("b", 64)}
	if _, err := s.CreateCertificate(ctx, "admin", "First", []string{"node"}, m); !errors.Is(err, proxy.CertUnsupported) {
		t.Fatal("legacy grant", err)
	}
	if _, err := s.db.Exec("UPDATE nodes SET certificate_capable=1 WHERE id='node'"); err != nil {
		t.Fatal(err)
	}
	created, err := s.CreateCertificate(ctx, "admin", "First", []string{"node"}, m)
	if err != nil {
		t.Fatal(err)
	}
	id := created.Certificate.ID
	if len(created.GrantedNodes) != 1 || len(created.Versions) != 1 || created.Certificate.TargetVersion != 1 {
		t.Fatal("incomplete created detail")
	}
	serialized, err := json.Marshal(created)
	if err != nil || bytes.Contains(serialized, m.Key) || bytes.Contains(serialized, m.Chain) || bytes.Contains(serialized, []byte(m.ContentSHA256)) {
		t.Fatal("private material in detail", err)
	}
	hidden, err := s.Certificate(ctx, "viewer", id)
	if err != nil || len(hidden.GrantedNodes) != 0 || hidden.Certificate.GrantedNodeCount != 0 {
		t.Fatal("viewer grant visibility", err)
	}
	if _, err = s.ListCertificates(ctx, "viewer", proxy.ListCertificatesParams{NodeID: "node"}); !errors.Is(err, proxy.ErrForbidden) {
		t.Fatal("node access", err)
	}
	if _, err = s.CreateCertificate(ctx, "viewer", "test", nil, m); !errors.Is(err, proxy.ErrForbidden) {
		t.Fatal("write access", err)
	}
	if _, err = s.CreateCertificate(ctx, "admin", "Other", nil, m); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListCertificates(ctx, "admin", proxy.ListCertificatesParams{Limit: 1})
	if err != nil || len(list.Items) != 1 || list.Total != 2 {
		t.Fatal("first page", err)
	}
	next, err := s.ListCertificates(ctx, "admin", proxy.ListCertificatesParams{Limit: 1, Offset: 1})
	if err != nil || len(next.Items) != 1 || next.Items[0].ID == list.Items[0].ID || next.Total != 2 {
		t.Fatal("next page", err)
	}
	list, err = s.ListCertificates(ctx, "admin", proxy.ListCertificatesParams{NodeID: "node", SNI: "quic.example.test", Query: "first", Source: "manual"})
	if err != nil || len(list.Items) != 1 || list.Items[0].ID != id {
		t.Fatal("selector filters", err)
	}

	m.ContentSHA256 = strings.Repeat("c", 64)
	m.Chain = []byte("renewed-test-chain")
	preview, err := s.PreviewCertificateVersion(ctx, "admin", id, 1, m)
	if err != nil || preview.Unchanged || preview.NextVersion != 2 {
		t.Fatal("preview", err)
	}
	if _, err = s.UploadCertificateVersion(ctx, "admin", id, 1, "incorrect", false, m); !errors.Is(err, proxy.CertStale) {
		t.Fatal("invalid confirmation", err)
	}
	updated, err := s.UploadCertificateVersion(ctx, "admin", id, 1, preview.Confirmation, false, m)
	if err != nil || updated.Certificate.LatestVersion != 2 || updated.Certificate.TargetVersion != 1 {
		t.Fatal("save only", err)
	}
	if _, err = s.UploadCertificateVersion(ctx, "admin", id, 1, preview.Confirmation, false, m); !errors.Is(err, proxy.CertStale) {
		t.Fatal("accepted stale update", err)
	}
	deployed, err := s.DeployCertificate(ctx, "admin", id, proxy.DeployCertificateRequest{})
	if err != nil || deployed.TargetVersion != 2 || deployed.DispatchedNodes != 0 {
		t.Fatal("unused target", err)
	}
	if _, err = s.db.Exec("UPDATE nodes SET hysteria2_capable=1,certificate_capable=0 WHERE id='node'"); err != nil {
		t.Fatal(err)
	}
	svc := proxy.Service{ID: "hy", Name: "hy", Protocol: "hysteria2", ServerName: "edge.example.test", ListenHost: "0.0.0.0", ListenPort: 8443, Enabled: true, CertificateID: id, CertificateSource: "panel"}
	draft := proxy.Draft{Services: []proxy.Service{svc}}
	if _, err = s.SaveEngineDraft(ctx, "admin", "sing", draft); !errors.Is(err, proxy.CertUnsupported) {
		t.Fatal("expected capability check", err)
	}
	if _, err = s.db.Exec("UPDATE nodes SET certificate_capable=1 WHERE id='node'"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.SetCertificateGrants(ctx, "admin", id, []string{}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.SaveEngineDraft(ctx, "admin", "sing", draft); !errors.Is(err, proxy.CertNotGranted) {
		t.Fatal("accepted missing grant", err)
	}
	if _, err = s.SetCertificateGrants(ctx, "admin", id, []string{"node"}); err != nil {
		t.Fatal(err)
	}
	draft.Services[0].ServerName = "wrong.invalid"
	if _, err = s.SaveEngineDraft(ctx, "admin", "sing", draft); !errors.Is(err, proxy.CertSNIMismatch) {
		t.Fatal("accepted wrong SNI", err)
	}
	draft.Services[0] = svc
	draft = saveEngine(t, s, "sing", draft)
	task, err := s.reviewedAction(ctx, "admin", "sing", proxy.Action{Operation: "engine.apply", DraftVersion: draft.Version, IdempotencyKey: "certificate-apply", Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	claimEngine := func() *v1.TaskDispatch {
		t.Helper()
		d, err := s.ClaimEngineCapabilities(ctx, "node", []string{v1.EngineCapability, v1.Hysteria2Capability}, true)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	if d := claimEngine(); d != nil {
		t.Fatal("engine sent before certificate staging")
	}
	// A waiting immutable command must neither consume attempts nor starve
	// another engine on the same authenticated node.
	other, err := s.EngineAction(ctx, "admin", "xray", proxy.Action{Operation: "engine.inspect", IdempotencyKey: "inspect-while-staging", Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	dispatch := claimEngine()
	if dispatch == nil || dispatch.TaskID != other.ID {
		t.Fatalf("blocked certificate starved inspect: %+v", dispatch)
	}
	replyEngine(t, s, dispatch, "installed")
	blocked, err := s.Task(ctx, task.ID)
	if err != nil || blocked.Attempt != 0 || blocked.State != "queued" || blocked.BlockedReason != "waiting_certificate_staging" {
		t.Fatal(blocked, err)
	}
	stage, err := s.ClaimCertificate(ctx, "node")
	if err != nil || stage == nil || stage.CertificateSync == nil || len(stage.CertificateSync.Engines) != 0 || stage.CertificateSync.PrivkeyPem != string(m.Key) {
		t.Fatal("initial staging", err)
	}
	reply := v1.TaskReply{TaskID: stage.TaskID, ResourceID: id, Attempt: *stage.Attempt, State: "succeeded", CertificateSyncResult: &v1.CertificateSyncResult{CertificateID: id, StagedVersion: 2, Engines: []*v1.CertificateSyncEngineResult{}}}
	if err = s.Reply(ctx, "node", "task.result", reply); err != nil {
		t.Fatal(err)
	}
	if d, err := s.ClaimEngineCapabilities(ctx, "node", []string{v1.EngineCapability, v1.Hysteria2Capability}, false); err != nil || d != nil {
		t.Fatal("legacy capability", err)
	}
	engine := claimEngine()
	if engine == nil || engine.TaskID != task.ID || !engine.Engine.UsesPanelCertificate() || *engine.Engine.Services[0].CertificateVersion != 2 {
		t.Fatal("missing pinned engine config")
	}
	replyEngine(t, s, engine, "running")
	if _, err = s.SetCertificateGrants(ctx, "admin", id, []string{}); !errors.Is(err, proxy.CertGrantInUse) {
		t.Fatal("removed used grant", err)
	}
	if err = s.DeleteCertificate(ctx, "admin", id); !errors.Is(err, proxy.CertInUse) {
		t.Fatal("deleted used certificate", err)
	}
	// Engine success is not evidence of the certificate actually presented.
	detail, err := s.Certificate(ctx, "admin", id)
	if err != nil || len(detail.Deployments) != 1 || detail.Deployments[0].CurrentVersion != 0 {
		t.Fatal("premature observed state", err)
	}
	check, err := s.ClaimCertificate(ctx, "node")
	if err != nil || check == nil || check.CertificateInspect == nil {
		t.Fatal("inspect after first publish", err)
	}
	service := &v1.CertificateInspectService{ConfiguredLeafSHA256: m.Meta.LeafSHA256, ServiceID: "hy", ConfiguredVersion: 2, Sni: svc.ServerName, ObservedLeafSHA256: m.Meta.LeafSHA256, HandshakeVerified: true}
	evidence := &v1.CertificateInspection{CertificateID: id, StagedVersions: []uint64{2}, StagedMaterials: []*v1.CertificateStagedMaterial{{Version: 2, LeafSHA256: m.Meta.LeafSHA256}}, Engines: []*v1.CertificateInspectEngine{{EngineID: "sing", Name: "sing-box", Revision: engine.Engine.Revision, Status: "running", Services: []*v1.CertificateInspectService{service}}}}
	inspectReply := v1.TaskReply{TaskID: check.TaskID, ResourceID: id, Attempt: *check.Attempt, State: "succeeded", CertificateInspectResult: &v1.CertificateInspectResult{Certificates: []*v1.CertificateInspection{evidence}}}
	if err = s.Reply(ctx, "node", "task.result", inspectReply); err != nil {
		t.Fatal(err)
	}
	detail, err = s.Certificate(ctx, "admin", id)
	if err != nil || detail.Deployments[0].ObservedFingerprint != m.Meta.LeafSHA256 || detail.Certificate.DeploymentSummary.ActiveNodes != 1 {
		t.Fatal("unverified certificate", detail.Deployments, err)
	}
	if d, err := s.DeployCertificate(ctx, "admin", id, proxy.DeployCertificateRequest{}); err != nil || d.SkippedUnchangedNodes != 1 {
		t.Fatal("repeated deployment", d, err)
	}
	unsaved := draft
	unsaved.Services = append([]proxy.Service(nil), draft.Services...)
	unsaved.Services[0].ListenPort = 9443
	draft = saveEngine(t, s, "sing", unsaved)
	m.Chain = []byte("rotation")
	m.Meta.LeafSHA256 = strings.Repeat("d", 64)
	m.ContentSHA256 = strings.Repeat("e", 64)
	preview, err = s.PreviewCertificateVersion(ctx, "admin", id, 2, m)
	if err != nil || len(preview.Impact.Items) != 1 || !preview.Impact.Items[0].HasUnpublishedDraft {
		t.Fatal("renewal preview", err)
	}
	if _, err = s.UploadCertificateVersion(ctx, "admin", id, 2, preview.Confirmation, true, m); err != nil {
		t.Fatal(err)
	}
	if _, err = s.RevokeCertificateVersion(ctx, "admin", id, 1); err != nil {
		t.Fatal(err)
	}
	rotate, err := s.ClaimCertificate(ctx, "node")
	if err != nil || rotate == nil || len(rotate.CertificateSync.Engines) != 1 || rotate.CertificateSync.Engines[0].ExpectedRevision != engine.Engine.Revision {
		t.Fatal("rotation", err)
	}
	if rv := rotate.CertificateSync.RevokedVersions; len(rv) != 1 || rv[0] != 1 {
		t.Fatal("missing revoked version on next sync", rv)
	}
	evidenceResult := &v1.CertificateSyncResult{CertificateID: id, StagedVersion: 3, ActiveVersion: 3, ObservedLeafSHA256: m.Meta.LeafSHA256, Engines: []*v1.CertificateSyncEngineResult{{EngineID: "sing", Name: "sing-box", Revision: engine.Engine.Revision, Status: "running", Applied: true, Services: []*v1.CertificateSyncServiceResult{{ServiceID: "hy", Sni: svc.ServerName, ObservedLeafSHA256: m.Meta.LeafSHA256}}}}}
	reply = v1.TaskReply{TaskID: rotate.TaskID, ResourceID: id, Attempt: *rotate.Attempt, State: "succeeded", CertificateSyncResult: evidenceResult}
	if err = s.Reply(ctx, "node", "task.result", reply); err == nil {
		t.Fatal("accepted missing handshake")
	}
	evidenceResult.Engines[0].Services[0].HandshakeVerified = true
	if err = s.Reply(ctx, "node", "task.result", reply); err != nil {
		t.Fatal(err)
	}
	detail, err = s.Certificate(ctx, "admin", id)
	if err != nil || detail.Deployments[0].CurrentVersion != 3 || detail.Deployments[0].ListenPort != 8443 || !detail.Deployments[0].HasUnpublishedDraft {
		t.Fatal("rotation mutated draft or failed to advance", detail.Deployments, err)
	}
	// Explicitly deploying v2 from a healthy v3 can legitimately roll back to v3.
	if _, err = s.DeployCertificate(ctx, "admin", id, proxy.DeployCertificateRequest{Version: 2}); err != nil {
		t.Fatal(err)
	}
	downgrade, err := s.ClaimCertificate(ctx, "node")
	if err != nil || downgrade == nil || downgrade.CertificateSync == nil || downgrade.CertificateSync.Version != 2 {
		t.Fatal("missing downgrade dispatch", err)
	}
	rollback := &v1.CertificateSyncResult{CertificateID: id, StagedVersion: 2, ActiveVersion: 3, ObservedLeafSHA256: m.Meta.LeafSHA256, RolledBack: true, ErrorCode: "cert_handshake_mismatch", Engines: []*v1.CertificateSyncEngineResult{{EngineID: "sing", Name: "sing-box", Revision: engine.Engine.Revision, Status: "running", RolledBack: true, ErrorCode: "cert_handshake_mismatch", Services: []*v1.CertificateSyncServiceResult{{ServiceID: svc.ID, Sni: svc.ServerName, HandshakeVerified: true, ObservedLeafSHA256: m.Meta.LeafSHA256}}}}}
	rolledBack := v1.TaskReply{TaskID: downgrade.TaskID, ResourceID: id, Attempt: *downgrade.Attempt, State: "rolled_back", ErrorCode: rollback.ErrorCode, CertificateSyncResult: rollback}
	for _, invalid := range []uint64{2, 4} {
		rollback.ActiveVersion = invalid
		if err = s.Reply(ctx, "node", "task.result", rolledBack); err == nil {
			t.Fatalf("accepted unverified rollback version %d", invalid)
		}
	}
	rollback.ActiveVersion = 3
	if err = s.Reply(ctx, "node", "task.result", rolledBack); err != nil {
		t.Fatal("rejected proven previous version", err)
	}
	detail, err = s.Certificate(ctx, "admin", id)
	if err != nil || detail.Deployments[0].State != "failed" || detail.Deployments[0].CurrentVersion != 3 || detail.Deployments[0].ObservedFingerprint != m.Meta.LeafSHA256 {
		t.Fatal("lost verified downgrade rollback", detail.Deployments, err)
	}
	if r, err := s.ReconcileCertificateNode(ctx, "admin", id, "node", proxy.CertificateReconcile{}); err != nil || r.Operation != v1.CertificateInspectOperation {
		t.Fatal(r, err)
	}
	check, err = s.ClaimCertificate(ctx, "node")
	if err != nil || check == nil {
		t.Fatal(err)
	}
	evidence.StagedVersions = append(evidence.StagedVersions, 4)
	evidence.StagedMaterials = append(evidence.StagedMaterials, &v1.CertificateStagedMaterial{Version: 4, LeafSHA256: strings.Repeat("f", 64)})
	service.ConfiguredLeafSHA256 = strings.Repeat("f", 64)
	service.ConfiguredVersion = 4
	service.ObservedLeafSHA256 = strings.Repeat("f", 64)
	inspectReply.TaskID = check.TaskID
	inspectReply.Attempt = *check.Attempt
	if err = s.Reply(ctx, "node", "task.result", inspectReply); err != nil {
		t.Fatal(err)
	}
	if d, err := s.ClaimCertificate(ctx, "node"); err != nil || d != nil {
		t.Fatal("overwrote leading node", err)
	}
	draft.Services[0].PendingDelete = true
	draft = saveEngine(t, s, "sing", draft)
	_, err = s.reviewedAction(ctx, "admin", "sing", proxy.Action{Operation: "engine.apply", DraftVersion: draft.Version, IdempotencyKey: "remove-certificate-binding", Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	removal := claimEngine()
	if removal == nil {
		t.Fatal("missing removal task")
	}
	replyEngine(t, s, removal, "running")
	if err = s.DeleteCertificate(ctx, "admin", id); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Certificate(ctx, "admin", id); !errors.Is(err, proxy.CertMissing) {
		t.Fatal("deleted certificate still available", err)
	}
}

func TestCertificateScannerHistory(t *testing.T) {
	s := engineFixture(t)
	root := t.TempDir()
	s.ConfigureCertificateDirectory(root)
	cfg, err := s.CertificateScanner(t.Context(), "admin")
	if err != nil || !cfg.Configured || cfg.Revision != 1 {
		t.Fatal("initial settings", err)
	}
	enabled := true
	update := proxy.UpdateCertificateScannerRequest{Enabled: &enabled, Revision: cfg.Revision, DailyTime: "05:45", Timezone: "Asia/Shanghai"}
	if cfg, err = s.UpdateCertificateScanner(t.Context(), "admin", update); err != nil || cfg.Revision != 2 || cfg.NextScanAt == "" {
		t.Fatal("settings update", err)
	}
	if _, err = s.UpdateCertificateScanner(t.Context(), "admin", update); !errors.Is(err, proxy.CertScanStale) {
		t.Fatal("stale settings accepted", err)
	}
	if err = os.Mkdir(filepath.Join(root, "edge"), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(root, filepath.Join(root, "ignored")); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(filepath.Join(root, "ignored"), filepath.Join(root, "edge", "fullchain.pem")); err != nil {
		t.Fatal(err)
	}
	run, err := s.RunCertificateScan(t.Context(), "admin")
	if err != nil || run.TotalDirs != 1 || run.FailedCount != 1 || run.Items[0].ErrorCode != string(proxy.CertScanIO) {
		t.Fatal("scan", run, err)
	}
	cfg, err = s.CertificateScanner(t.Context(), "viewer")
	if err != nil || len(cfg.RecentRuns) != 1 || len(cfg.RecentRuns[0].Items) != 1 || cfg.RecentRuns[0].ID != run.ID {
		t.Fatal("scan history", err)
	}
}

func TestCertificateRotationEvidence(t *testing.T) {
	fingerprint := strings.Repeat("a", 64)
	previous := strings.Repeat("b", 64)
	plan := certificateTaskPlan{ID: "cert_edge", Version: 2, Fingerprint: fingerprint, Engines: []certificateEnginePlan{
		{ID: "sing", Name: "sing-box", Revision: 9, Intent: "running", Services: []certificateServicePlan{{ID: "hy2", SNI: "edge.example", Enabled: true}, {ID: "disabled", SNI: "off.example"}}},
		{ID: "xray", Name: "xray", Revision: 11, Intent: "stopped", Services: []certificateServicePlan{{ID: "stopped", SNI: "stop.example", Enabled: true}}},
	}}
	result := &v1.CertificateSyncResult{CertificateID: plan.ID, StagedVersion: 2, ActiveVersion: 2, ObservedLeafSHA256: fingerprint}
	for _, e := range plan.Engines {
		ev := &v1.CertificateSyncEngineResult{EngineID: e.ID, Name: e.Name, Revision: e.Revision, Status: e.Intent, Applied: true}
		for _, s := range e.Services {
			entry := &v1.CertificateSyncServiceResult{ServiceID: s.ID, Sni: s.SNI}
			if s.Enabled && e.Intent == "running" {
				entry.HandshakeVerified = true
				entry.ObservedLeafSHA256 = fingerprint
			}
			ev.Services = append(ev.Services, entry)
		}
		result.Engines = append(result.Engines, ev)
	}
	reply := v1.TaskReply{State: "succeeded", CertificateSyncResult: result}
	got, err := certificateOutcome(reply, v1.CertificateSyncOperation, plan, "syncing")
	if err != nil || got.state != "active" || got.observed != 2 {
		t.Fatal(got, err)
	}
	raw, err := json.Marshal(got.engines)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range plan.Engines {
		for _, s := range e.Services {
			row := proxy.CertificateServiceDeployment{State: got.state, CurrentVersion: 2, ObservedFingerprint: fingerprint, EngineID: e.ID, EngineName: e.Name, ServiceID: s.ID, ServerName: s.SNI}
			if err = applyCertificateServiceEvidence(&row, e.Revision, string(raw), s.Enabled); err != nil {
				t.Fatal(err)
			}
			if e.Intent == "stopped" || !s.Enabled {
				if row.State != "stopped_ready" || row.ObservedFingerprint != "" {
					t.Fatal("unverified handshake shown", row)
				}
			} else if row.State != "active" || row.ObservedFingerprint != fingerprint {
				t.Fatal("missing handshake", row)
			}
		}
	}
	result.Engines[1].EngineID = "replacement"
	if _, err = certificateOutcome(reply, v1.CertificateSyncOperation, plan, "syncing"); err == nil {
		t.Fatal("accepted replacement engine")
	}
	result.Engines[1].EngineID = "xray"
	reply.State, reply.ErrorCode = "rolled_back", "cert_handshake_mismatch"
	result.RolledBack, result.ErrorCode, result.ActiveVersion, result.ObservedLeafSHA256 = true, reply.ErrorCode, 1, previous
	for _, e := range result.Engines {
		e.Applied = false
		e.RolledBack = true
		e.Services[0].ObservedLeafSHA256 = ""
		if e.Status == "running" {
			e.Services[0].ObservedLeafSHA256 = previous
		}
	}
	got, err = certificateOutcome(reply, v1.CertificateSyncOperation, plan, "syncing")
	if err != nil || got.state != "failed" || got.observed != 1 || got.fingerprint != previous {
		t.Fatal("confirmed rollback", got, err)
	}
	result.Engines = result.Engines[:1]
	result.ActiveVersion = 0
	got, err = certificateOutcome(reply, v1.CertificateSyncOperation, plan, "syncing")
	if err != nil || !got.needsInspection || got.observed != 0 {
		t.Fatal("partial rollback", got, err)
	}
}

func TestRestoreChecksStagedFingerprint(t *testing.T) {
	expected, other := strings.Repeat("a", 64), strings.Repeat("b", 64)
	plan := certificateTaskPlan{ID: "cert_edge", Version: 2, Fingerprint: expected}
	report := &v1.CertificateInspection{CertificateID: plan.ID, StagedVersions: []uint64{2}, StagedMaterials: []*v1.CertificateStagedMaterial{{Version: 2, LeafSHA256: other}}}
	result := &v1.CertificateInspectResult{Certificates: []*v1.CertificateInspection{report}}
	got, err := certificateInspection(result, plan, "restore_pending")
	if err != nil || got.state != "restore_pending" || got.code != "cert_node_ahead" || got.staged != 0 || got.observed != 2 {
		t.Fatal("restored same number over different material", got, err)
	}
	report.StagedVersions = []uint64{3}
	report.StagedMaterials[0].Version = 3
	got, err = certificateInspection(result, plan, "restore_pending")
	if err != nil || got.observed != 3 || got.fingerprint != other {
		t.Fatal("staged leading version", got, err)
	}
	report.StagedMaterials = nil
	if _, err = certificateInspection(result, plan, "restore_pending"); err == nil {
		t.Fatal("missing attestation of staged files")
	}
}

func TestRecoveredCertificateBindingRequiresInspection(t *testing.T) {
	s := engineFixture(t)
	ctx := t.Context()
	m := proxy.CertificateMaterial{Meta: proxy.CertificateVersionMeta{LeafSHA256: strings.Repeat("a", 64), Domains: []string{"edge.example"}, NotBefore: at(time.Now().Add(-time.Hour)), NotAfter: at(time.Now().Add(time.Hour))}, ContentSHA256: strings.Repeat("b", 64), Key: []byte("key"), Chain: []byte("chain"), Leaf: &x509.Certificate{DNSNames: []string{"edge.example"}}}
	if _, err := s.db.Exec("UPDATE nodes SET certificate_capable=1,hysteria2_capable=1 WHERE id='node'"); err != nil {
		t.Fatal(err)
	}
	cert, err := s.CreateCertificate(ctx, "admin", "edge", nil, m)
	if err != nil {
		t.Fatal(err)
	}
	id := cert.Certificate.ID
	// The snapshot predates this engine binding; the authenticated node already uses v3.
	version := uint64(3)
	fp := strings.Repeat("c", 64)
	command := v1.EngineCommand{Name: "sing-box", Version: v1.EngineMinimumVersion("sing-box"), Revision: 7, RunIntent: "running", Services: []*v1.EngineService{{ID: "hy", Name: "hy", Protocol: "hysteria2", Password: "password", ListenHost: "0.0.0.0", ListenPort: 443, Enabled: true, ServerName: "edge.example", CertificateID: id, CertificateSource: "panel", CertificateVersion: &version, CertificateSHA256: fp}}}
	observed := &v1.EngineRecovery{EngineID: "sing", Command: &command, Status: "running"}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.adoptRecoveryTx(ctx, tx, "admin", "node", "sing", observed, true); err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	deployment, err := s.DeployCertificate(ctx, "admin", id, proxy.DeployCertificateRequest{})
	if err != nil || deployment.TargetVersion != 1 || deployment.PendingNodes != 1 {
		t.Fatal(err)
	}
	if check, err := s.ClaimCertificate(ctx, "node"); err != nil || check != nil {
		t.Fatal("recovered binding dispatched before grant", err)
	}
	changes := s.Events().Subscribe(func(c realtime.Change) bool { return c.Kind == "tasks" })
	defer changes.Close()
	if _, err = s.SetCertificateGrants(ctx, "admin", id, []string{"node"}); err != nil {
		t.Fatal(err)
	}
	if batch, reset := changes.Drain(); reset || len(batch) != 1 || batch[0].NodeID != "node" {
		t.Fatal("new grant did not wake the deployment node", batch, reset)
	}
	if _, err = s.SetCertificateGrants(ctx, "admin", id, []string{"node"}); err != nil {
		t.Fatal(err)
	}
	if batch, reset := changes.Drain(); reset || len(batch) != 0 {
		t.Fatal("unchanged grant woke the deployment node", batch, reset)
	}
	check, err := s.ClaimCertificate(ctx, "node")
	if err != nil || check == nil || check.CertificateInspect == nil {
		t.Fatal("snapshot dispatched stale material", err)
	}
	report := &v1.CertificateInspection{CertificateID: id, StagedVersions: []uint64{version}, StagedMaterials: []*v1.CertificateStagedMaterial{{Version: version, LeafSHA256: fp}}, Engines: []*v1.CertificateInspectEngine{{Name: "sing-box", EngineID: "sing", Status: "running", Revision: 7, Services: []*v1.CertificateInspectService{{ServiceID: "hy", Sni: "edge.example", ConfiguredVersion: version, ConfiguredLeafSHA256: fp, HandshakeVerified: true, ObservedLeafSHA256: fp}}}}}
	reply := v1.TaskReply{TaskID: check.TaskID, Attempt: *check.Attempt, ResourceID: id, State: "succeeded", CertificateInspectResult: &v1.CertificateInspectResult{Certificates: []*v1.CertificateInspection{report}}}
	if err = s.Reply(ctx, "node", "task.result", reply); err != nil {
		t.Fatal(err)
	}
	m.Meta.LeafSHA256 = fp
	m.ContentSHA256 = strings.Repeat("f", 64)
	m.Chain = []byte("chain-v3")
	preview, err := s.PreviewCertificateVersion(ctx, "admin", id, 1, m)
	if err != nil || preview.NextVersion != 3 {
		t.Fatal("recover actual node version", preview.NextVersion, err)
	}
	if _, err = s.UploadCertificateVersion(ctx, "admin", id, 1, preview.Confirmation, true, m); err != nil {
		t.Fatal(err)
	}
	check, err = s.ClaimCertificate(ctx, "node")
	if err != nil || check == nil || check.CertificateInspect == nil {
		t.Fatal("recovery replayed material instead of checking", err)
	}
	reply.TaskID = check.TaskID
	reply.Attempt = *check.Attempt
	if err = s.Reply(ctx, "node", "task.result", reply); err != nil {
		t.Fatal(err)
	}
	detail, err := s.Certificate(ctx, "admin", id)
	if err != nil || len(detail.Deployments) != 1 || detail.Deployments[0].CurrentVersion != 3 || detail.Deployments[0].State != "active" {
		t.Fatal("failed to reconcile newer version", detail.Deployments, err)
	}
}

func TestCertificateLeaseRecoveryAndQueuedVersion(t *testing.T) {
	s := engineFixture(t)
	ctx := t.Context()
	if _, err := s.db.Exec("UPDATE nodes SET certificate_capable=1,hysteria2_capable=1 WHERE id='node'"); err != nil {
		t.Fatal(err)
	}
	m := proxy.CertificateMaterial{Meta: proxy.CertificateVersionMeta{LeafSHA256: strings.Repeat("a", 64), Domains: []string{"edge.example"}, NotBefore: at(time.Now().Add(-time.Hour)), NotAfter: at(time.Now().Add(time.Hour))}, Leaf: &x509.Certificate{DNSNames: []string{"edge.example"}}, ContentSHA256: strings.Repeat("b", 64), Chain: []byte("chain-1"), Key: []byte("private-1")}
	created, err := s.CreateCertificate(ctx, "admin", "lease", []string{"node"}, m)
	if err != nil {
		t.Fatal(err)
	}
	id := created.Certificate.ID
	svc := proxy.Service{ID: "hy", Name: "hy", Protocol: "hysteria2", ServerName: "edge.example", ListenHost: "0.0.0.0", ListenPort: 8443, Enabled: true, CertificateID: id, CertificateSource: "panel"}
	draft := saveEngine(t, s, "sing", proxy.Draft{Services: []proxy.Service{svc}})
	task, err := s.reviewedAction(ctx, "admin", "sing", proxy.Action{Operation: "engine.apply", DraftVersion: draft.Version, IdempotencyKey: "initial", Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	stage, err := s.ClaimCertificate(ctx, "node")
	if err != nil || stage == nil || stage.CertificateSync == nil {
		t.Fatal("stage", err)
	}
	checkTaskAckEvent(t, s, stage)
	// A renewal arrives while the original immutable engine publication is in flight.
	firstFP := m.Meta.LeafSHA256
	m.ContentSHA256 = strings.Repeat("d", 64)
	m.Meta.LeafSHA256 = strings.Repeat("e", 64)
	m.Chain = []byte("chain-2")
	preview, err := s.PreviewCertificateVersion(ctx, "admin", id, 1, m)
	if err != nil {
		t.Fatal(err)
	}
	detail, err := s.UploadCertificateVersion(ctx, "admin", id, 1, preview.Confirmation, true, m)
	if err != nil || detail.Certificate.LatestVersion != 2 || detail.Deployments[0].PendingVersion != 2 {
		t.Fatal("lost newer request", err)
	}
	if _, err = s.db.Exec("UPDATE tasks SET lease_until=? WHERE id=?", at(time.Now().Add(-time.Second)), stage.TaskID); err != nil {
		t.Fatal(err)
	}
	if err = s.Expire(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("UPDATE certificate_deployments SET next_retry_at='' WHERE certificate_id=?", id); err != nil {
		t.Fatal(err)
	}
	check, err := s.ClaimCertificate(ctx, "node")
	if err != nil || check == nil || check.CertificateInspect == nil {
		t.Fatal("replayed a timed-out write", err)
	}
	staged := &v1.CertificateInspection{CertificateID: id, StagedVersions: []uint64{1}, StagedMaterials: []*v1.CertificateStagedMaterial{{Version: 1, LeafSHA256: firstFP}}, Engines: []*v1.CertificateInspectEngine{}}
	reply := v1.TaskReply{TaskID: check.TaskID, ResourceID: id, Attempt: *check.Attempt, State: "succeeded", CertificateInspectResult: &v1.CertificateInspectResult{Certificates: []*v1.CertificateInspection{staged}}}
	if err = s.Reply(ctx, "node", "task.result", reply); err != nil {
		t.Fatal(err)
	}
	engine, err := s.ClaimEngineCapabilities(ctx, "node", []string{v1.EngineCapability, v1.Hysteria2Capability}, true)
	if err != nil || engine == nil || engine.TaskID != task.ID || *engine.Engine.Services[0].CertificateVersion != 1 {
		t.Fatal("did not resume confirmed initial publication", err)
	}
	replyEngine(t, s, engine, "running")
	check, err = s.ClaimCertificate(ctx, "node")
	if err != nil || check == nil || check.CertificateInspect == nil {
		t.Fatal("did not reconcile newer request", err)
	}
	staged.Engines = []*v1.CertificateInspectEngine{{EngineID: "sing", Name: "sing-box", Revision: engine.Engine.Revision, Status: "running", Services: []*v1.CertificateInspectService{{ServiceID: "hy", ConfiguredVersion: 1, ConfiguredLeafSHA256: firstFP, Sni: "edge.example", HandshakeVerified: true, ObservedLeafSHA256: firstFP}}}}
	reply.TaskID = check.TaskID
	reply.Attempt = *check.Attempt
	if err = s.Reply(ctx, "node", "task.result", reply); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("UPDATE certificate_deployments SET next_retry_at='' WHERE certificate_id=?", id); err != nil {
		t.Fatal(err)
	}
	rotation, err := s.ClaimCertificate(ctx, "node")
	if err != nil || rotation == nil || rotation.CertificateSync == nil || rotation.CertificateSync.Version != 2 || len(rotation.CertificateSync.Engines) != 1 {
		t.Fatal("queued version never dispatched", err)
	}
}

func TestCertificateVersionRevocationAndRestore(t *testing.T) {
	ctx := t.Context()
	s := engineFixture(t)
	m := proxy.CertificateMaterial{Meta: proxy.CertificateVersionMeta{Domains: []string{"edge.example"}, LeafSHA256: strings.Repeat("a", 64), NotBefore: at(time.Now().Add(-time.Hour)), NotAfter: at(time.Now().Add(time.Hour))}, Leaf: &x509.Certificate{DNSNames: []string{"edge.example"}}, Key: []byte("private"), Chain: []byte("chain"), ContentSHA256: strings.Repeat("b", 64)}
	cert, err := s.CreateCertificate(ctx, "admin", "edge", nil, m)
	if err != nil {
		t.Fatal(err)
	}
	id := cert.Certificate.ID
	before := filepath.Join(t.TempDir(), "before.db")
	if err = s.Backup(ctx, before); err != nil {
		t.Fatal(err)
	}
	if _, err = s.RevokeCertificateVersion(ctx, "viewer", id, 1); !errors.Is(err, proxy.ErrForbidden) {
		t.Fatal(err)
	}
	if _, err = s.RevokeCertificateVersion(ctx, "admin", id, 2); !errors.Is(err, proxy.CertMissing) {
		t.Fatal(err)
	}
	revoked, err := s.RevokeCertificateVersion(ctx, "admin", id, 1)
	if err != nil || !revoked.Certificate.LatestRevoked || !revoked.Versions[0].Revoked {
		t.Fatal(revoked, err)
	}
	again, err := s.RevokeCertificateVersion(ctx, "admin", id, 1)
	if err != nil || again.Versions[0].RevokedAt != revoked.Versions[0].RevokedAt {
		t.Fatal(again, err)
	}
	if _, err = s.DeployCertificate(ctx, "admin", id, proxy.DeployCertificateRequest{Version: 1}); !errors.Is(err, proxy.CertRevoked) {
		t.Fatal(err)
	}
	if _, err = s.PreviewCertificateVersion(ctx, "admin", id, 1, m); !errors.Is(err, proxy.CertInvalid) {
		t.Fatal(err)
	}
	after := filepath.Join(t.TempDir(), "after.db")
	if err = s.Backup(ctx, after); err != nil {
		t.Fatal(err)
	}
	if err = PreserveRestoreRevocations(ctx, before, after); err != nil {
		t.Fatal(err)
	}
	recovered, err := snapshotDB(before, true)
	if err != nil {
		t.Fatal(err)
	}
	defer recovered.Close()
	var stamp string
	if err = recovered.QueryRow("SELECT revoked_at FROM certificate_versions WHERE certificate_id=? AND version=1", id).Scan(&stamp); err != nil || stamp != again.Versions[0].RevokedAt {
		t.Fatal(stamp, err)
	}
}

func TestCertificateScannerFollowsOnlyConfinedLinks(t *testing.T) {
	base := t.TempDir()
	for _, path := range []string{"live/edge", "archive/edge", "archive/other"} {
		if err := os.MkdirAll(filepath.Join(base, path), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{"archive/edge/fullchain2.pem", "archive/other/fullchain2.pem"} {
		if err := os.WriteFile(filepath.Join(base, path), []byte(path), 0600); err != nil {
			t.Fatal(err)
		}
	}
	parent, err := os.OpenRoot(base)
	if err != nil {
		t.Fatal(err)
	}
	defer parent.Close()
	dir, err := parent.OpenRoot("live/edge")
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	for _, tc := range []struct{ target, want string }{
		{"../../archive/edge/fullchain2.pem", "archive/edge/fullchain2.pem"},
		{"../../archive/other/fullchain2.pem", ""},
		{"../../archive/edge/../other/fullchain2.pem", ""},
		{filepath.Join(base, "archive/edge/fullchain2.pem"), ""},
	} {
		if err := dir.Symlink(tc.target, "fullchain.pem"); err != nil {
			t.Fatal(err)
		}
		got, err := readCertificatePEM(dir, parent, "edge", "fullchain.pem", 512)
		if got != tc.want || (err == nil) != (tc.want != "") {
			t.Fatal(tc.target, got, err)
		}
		if err := dir.Remove("fullchain.pem"); err != nil {
			t.Fatal(err)
		}
	}
	// A nested redirect within archive/edge cannot escape the lineage root.
	if err := parent.Symlink("../other/fullchain2.pem", "archive/edge/fullchain3.pem"); err != nil {
		t.Fatal(err)
	}
	if err := dir.Symlink("../../archive/edge/fullchain3.pem", "fullchain.pem"); err != nil {
		t.Fatal(err)
	}
	if _, err := readCertificatePEM(dir, parent, "edge", "fullchain.pem", 512); !errors.Is(err, proxy.CertScanIO) {
		t.Fatal(err)
	}
}
