package storage

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/realtime"
)

var certDirKey = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

const scannerActor = "system:scanner"
const scanHookActor = "system:certificate-hook"

func (s *Store) ConfigureCertificateScanToken(token string) {
	if token != "" {
		s.certificateScanTokenHash = auth.Hash(token)
	} else {
		s.certificateScanTokenHash = ""
	}
}

// TriggerCertificateScan grants the renewal hook only a scan of the configured
// directory. It exposes neither certificate material nor scan records.
func (s *Store) TriggerCertificateScan(ctx context.Context, token string) error {
	if s.certificateScanTokenHash == "" || subtle.ConstantTimeCompare([]byte(auth.Hash(token)), []byte(s.certificateScanTokenHash)) != 1 {
		return auth.ErrUnauthorized
	}
	run, err := s.scanCertificates(ctx, scanHookActor, "manual")
	if err != nil {
		return err
	}
	if run.Status != "succeeded" {
		return proxy.CertScanIO
	}
	return nil
}

// Configure once at startup, before serving requests.
func (s *Store) ConfigureCertificateDirectory(dir string) { s.certificateDir = dir }

func certificateSlots(now time.Time, daily, zone string) (time.Time, time.Time, error) {
	loc, err := time.LoadLocation(zone)
	if zone == "" || zone == "Local" || err != nil {
		return time.Time{}, time.Time{}, auth.ErrInvalid
	}
	clock, err := time.Parse("15:04", daily)
	if err != nil || clock.Format("15:04") != daily {
		return time.Time{}, time.Time{}, auth.ErrInvalid
	}
	local := now.In(loc)
	slot := func(day time.Time) time.Time {
		return time.Date(day.Year(), day.Month(), day.Day(), clock.Hour(), clock.Minute(), 0, 0, loc)
	}
	today := slot(local)
	if today.After(local) {
		return slot(local.AddDate(0, 0, -1)), today, nil
	}
	return today, slot(local.AddDate(0, 0, 1)), nil
}
func (s *Store) scannerSettings(ctx context.Context, q engineQuery) (proxy.CertificateScannerStatus, string, error) {
	out := proxy.CertificateScannerStatus{Configured: s.certificateDir != "", Directory: s.certificateDir, TriggerConfigured: s.certificateScanTokenHash != "", RecentRuns: []proxy.CertificateScanRun{}}
	var last string
	err := q.QueryRowContext(ctx, `SELECT enabled,daily_time,timezone,revision,last_scan_at,last_scheduled_slot FROM certificate_scan_settings WHERE id=1`).Scan(&out.Enabled, &out.DailyTime, &out.Timezone, &out.Revision, &out.LastScanAt, &last)
	if err == nil && out.Enabled && out.Configured {
		_, next, e := certificateSlots(time.Now(), out.DailyTime, out.Timezone)
		if e != nil {
			return out, last, e
		}
		out.NextScanAt = at(next)
	}
	return out, last, err
}
func (s *Store) CertificateScanner(ctx context.Context, actor string) (proxy.CertificateScannerStatus, error) {
	tx, err := s.reader().BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return proxy.CertificateScannerStatus{}, err
	}
	defer tx.Rollback()
	role, err := certificateRole(ctx, tx, actor, false)
	if err != nil {
		return proxy.CertificateScannerStatus{}, err
	}
	out, _, err := s.scannerSettings(ctx, tx)
	if err != nil {
		return out, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,trigger,status,total_dirs,updated_count,unchanged_count,failed_count,started_at,finished_at,triggered_by FROM certificate_scan_runs ORDER BY started_at DESC,id DESC LIMIT 30`)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var r proxy.CertificateScanRun
		r.Items = []proxy.CertificateScanItem{}
		if err = rows.Scan(&r.ID, &r.Trigger, &r.Status, &r.TotalDirs, &r.UpdatedCount, &r.UnchangedCount, &r.FailedCount, &r.StartedAt, &r.FinishedAt, &r.TriggeredBy); err != nil {
			rows.Close()
			return out, err
		}
		out.RecentRuns = append(out.RecentRuns, r)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	if len(out.RecentRuns) > 0 {
		runs := make(map[string]*proxy.CertificateScanRun, len(out.RecentRuns))
		ids := make([]any, 0, len(out.RecentRuns))
		for i := range out.RecentRuns {
			run := &out.RecentRuns[i]
			runs[run.ID] = run
			ids = append(ids, run.ID)
		}
		rows, err = tx.QueryContext(ctx, `SELECT run_id,source_dir_key,coalesce(certificate_id,''),outcome,version,leaf_sha256,error_code,error_message
			FROM certificate_scan_items WHERE run_id IN (`+placeholders(len(ids))+`) ORDER BY run_id,source_dir_key`, ids...)
		if err != nil {
			return out, err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			var item proxy.CertificateScanItem
			if err = rows.Scan(&id, &item.SourceDirKey, &item.CertificateID, &item.Outcome, &item.Version, &item.LeafSHA256, &item.ErrorCode, &item.ErrorMessage); err != nil {
				return out, err
			}
			runs[id].Items = append(runs[id].Items, item)
		}
		if err = rows.Err(); err != nil {
			return out, err
		}
	}
	out.RecentAlerts, err = certificateAlerts(ctx, tx, actor, role == "admin")
	return out, err
}
func (s *Store) UpdateCertificateScanner(ctx context.Context, actor string, r proxy.UpdateCertificateScannerRequest) (proxy.CertificateScannerStatus, error) {
	var out proxy.CertificateScannerStatus
	if r.Enabled == nil || r.Revision < 1 {
		return out, auth.ErrInvalid
	}
	prev, next, err := certificateSlots(time.Now(), r.DailyTime, r.Timezone)
	if err != nil {
		return out, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if _, err = certificateRole(ctx, tx, actor, true); err != nil {
		return out, err
	}
	if s.certificateDir == "" {
		return out, proxy.CertNoDirectory
	}
	lastSlot := ""
	if *r.Enabled {
		lastSlot = prev.Format("2006-01-02T15:04")
	}
	nextAt := ""
	if *r.Enabled {
		nextAt = at(next)
	}
	res, err := tx.ExecContext(ctx, `UPDATE certificate_scan_settings SET enabled=?,daily_time=?,timezone=?,revision=revision+1,last_scheduled_slot=?,next_scan_at=?,updated_by=?,updated_at=? WHERE id=1 AND revision=?`, *r.Enabled, r.DailyTime, r.Timezone, lastSlot, nextAt, actor, now(), r.Revision)
	if err != nil {
		return out, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return out, err
	}
	if n != 1 {
		return out, proxy.CertScanStale
	}
	if err = audit(ctx, tx, actor, "certificate.scanner.update", "certificate_scanner", "1"); err != nil {
		return out, err
	}
	if err = s.commitChanges(tx, realtime.Change{Kind: "certificate.scanner.updated"}); err != nil {
		return out, err
	}
	return s.CertificateScanner(ctx, actor)
}

// Pin the directory's inode before allowing any reads relative to it.
func certChildDirectory(root *os.Root, name string) (*os.Root, error) {
	info, err := root.Lstat(name)
	if err != nil || !info.IsDir() {
		return nil, proxy.CertScanIO
	}
	dir, err := root.OpenRoot(name)
	if err != nil {
		return nil, proxy.CertScanIO
	}
	opened, err := dir.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		dir.Close()
		return nil, proxy.CertScanIO
	}
	return dir, nil
}

func certReadFile(root *os.Root, name string, max int64) (string, error) {
	info, err := root.Stat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() > max {
		return "", proxy.CertScanIO
	}
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", proxy.CertScanIO
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return "", proxy.CertScanIO
	}
	raw, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil || int64(len(raw)) > max {
		return "", proxy.CertScanIO
	}
	return string(raw), nil
}

// Certbot puts live/<lineage> links outside the live tree. Resolve only its
// canonical numbered filename within the matching archive lineage. Never open
// the supplied link relative to the (much broader) configuration directory.
func readCertificatePEM(dir, parent *os.Root, lineage, name string, max int64) (string, error) {
	if parent != nil {
		target, err := dir.Readlink(name)
		if err == nil && strings.HasPrefix(target, "../") {
			stem := strings.TrimSuffix(name, ".pem")
			prefix := "../../archive/" + lineage + "/" + stem
			version, ok := strings.CutPrefix(target, prefix)
			number, hasSuffix := strings.CutSuffix(version, ".pem")
			if !ok || !hasSuffix || number == "" || strings.Trim(number, "0123456789") != "" {
				return "", proxy.CertScanIO
			}
			archive, err := certChildDirectory(parent, "archive")
			if err != nil {
				return "", err
			}
			defer archive.Close()
			line, err := certChildDirectory(archive, lineage)
			if err != nil {
				return "", err
			}
			defer line.Close()
			return certReadFile(line, stem+number+".pem", max)
		}
	}
	return certReadFile(dir, name, max)
}

func readCertificateDirectory(root, parent *os.Root, name string) (proxy.CertificateMaterial, error) {
	var empty proxy.CertificateMaterial
	dir, err := certChildDirectory(root, name)
	if err != nil {
		return empty, err
	}
	defer dir.Close()
	chain, err := readCertificatePEM(dir, parent, name, "fullchain.pem", proxy.MaxCertificateChainBytes)
	if err != nil {
		return empty, err
	}
	key, err := readCertificatePEM(dir, parent, name, "privkey.pem", proxy.MaxCertificateKeyBytes)
	if err != nil {
		return empty, err
	}
	return proxy.ParseCertificate(chain, key, time.Now(), nil)
}
func (s *Store) importCertDirectory(ctx context.Context, name string, m proxy.CertificateMaterial) (proxy.CertificateScanItem, error) {
	item := proxy.CertificateScanItem{SourceDirKey: name, LeafSHA256: m.Meta.LeafSHA256}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return item, err
	}
	defer tx.Rollback()
	err = tx.QueryRowContext(ctx, "SELECT id,latest_version FROM certificates WHERE source_dir_key=?", name).Scan(&item.CertificateID, &item.Version)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		item.CertificateID = newCertificateID()
		item.Version = 1
		item.Outcome = "created"
		if err = createCertRow(ctx, tx, item.CertificateID, name, scannerActor, name); err != nil {
			return item, err
		}
	case err != nil:
		return item, err
	default:
		p, err := s.certPreview(ctx, tx, item.CertificateID, item.Version, m, false)
		if err != nil {
			return item, err
		}
		item.Version = p.NextVersion
		item.Outcome = "updated"
		if p.Unchanged {
			item.Outcome = "unchanged"
		}
	}
	var changes []realtime.Change
	if item.Outcome != "unchanged" {
		if err := audit(ctx, tx, "", "certificate.import", "certificate", item.CertificateID); err != nil {
			return item, err
		}
		if err = s.insertCertificateVersion(ctx, tx, item.CertificateID, item.Version, m, scannerActor, "directory_scan"); err != nil {
			return item, err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE certificates SET latest_version=?,updated_at=? WHERE id=?", item.Version, now(), item.CertificateID); err != nil {
			return item, err
		}
		if _, changes, err = s.deployCertificateVersion(ctx, tx, item.CertificateID, item.Version, nil); err != nil {
			return item, err
		}
	}
	if _, err = tx.ExecContext(ctx, "UPDATE certificates SET last_scan_error='',last_scanned_at=? WHERE id=?", now(), item.CertificateID); err != nil {
		return item, err
	}
	if item.Outcome == "unchanged" {
		return item, tx.Commit()
	}
	return item, s.commitChanges(tx, append(changes, certChanged(item.CertificateID))...)
}

func (s *Store) RunCertificateScan(ctx context.Context, actor string) (proxy.CertificateScanRun, error) {
	if _, err := certificateRole(ctx, s.db, actor, true); err != nil {
		return proxy.CertificateScanRun{}, err
	}
	return s.scanCertificates(ctx, actor, "manual")
}
func (s *Store) scanCertificates(ctx context.Context, actor, trigger string) (proxy.CertificateScanRun, error) {
	var run proxy.CertificateScanRun
	if s.certificateDir == "" {
		return run, proxy.CertNoDirectory
	}
	if !s.certificateScanMu.TryLock() {
		return run, proxy.CertScanning
	}
	defer s.certificateScanMu.Unlock()
	settings, last, err := s.scannerSettings(ctx, s.db)
	if err != nil {
		return run, err
	}
	slot, next, err := certificateSlots(time.Now(), settings.DailyTime, settings.Timezone)
	if err != nil {
		return run, err
	}
	slotKey := slot.Format("2006-01-02T15:04")
	scheduled := trigger == "scheduled" || trigger == "catchup"
	if scheduled && (!settings.Enabled || last >= slotKey) {
		return run, nil
	}
	run = proxy.CertificateScanRun{ID: "scan_" + auth.Random()[:32], Trigger: trigger, StartedAt: now(), TriggeredBy: actor, Status: "succeeded", Items: []proxy.CertificateScanItem{}}
	scanErr := s.scanDirectories(ctx, &run)
	if scanErr != nil || run.FailedCount > 0 && run.FailedCount == run.TotalDirs {
		run.Status = "failed"
	} else if run.FailedCount > 0 {
		run.Status = "partial_failed"
	}
	run.FinishedAt = now()
	// Persist the completed work even if the browser disconnects during a scan.
	saveCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer stop()
	tx, err := s.db.BeginTx(saveCtx, nil)
	if err != nil {
		return run, err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(saveCtx, `INSERT INTO certificate_scan_runs(id,trigger,status,total_dirs,updated_count,unchanged_count,failed_count,started_at,finished_at,triggered_by) VALUES(?,?,?,?,?,?,?,?,?,?)`, run.ID, run.Trigger, run.Status, run.TotalDirs, run.UpdatedCount, run.UnchangedCount, run.FailedCount, run.StartedAt, run.FinishedAt, actor)
	if err != nil {
		return run, err
	}
	for _, i := range run.Items {
		_, err = tx.ExecContext(saveCtx, `INSERT INTO certificate_scan_items(run_id,source_dir_key,certificate_id,outcome,version,leaf_sha256,error_code,error_message) VALUES(?,?,(SELECT id FROM certificates WHERE id=?),?,?,?,?,?)`, run.ID, i.SourceDirKey, i.CertificateID, i.Outcome, i.Version, i.LeafSHA256, i.ErrorCode, i.ErrorMessage)
		if err != nil {
			return run, err
		}
		failed := i.Outcome == "failed"
		title, message := "证书目录导入已恢复", i.SourceDirKey
		if failed {
			title, message = "证书目录导入失败", i.SourceDirKey+"，"+i.ErrorCode+"："+i.ErrorMessage
		}
		if _, err = recordCertificateAlert(saveCtx, tx, "certificate_import_failed", i.SourceDirKey, "", title, message, failed); err != nil {
			return run, err
		}
	}
	// A missing import root has no directory item of its own.
	if scanErr == nil || errors.Is(scanErr, proxy.CertScanIO) {
		failed := scanErr != nil
		title, message := "证书扫描目录已恢复", "已成功读取配置的证书根目录。"
		if failed {
			title, message = "证书扫描目录不可读", "请核对配置的证书根目录及读取权限。"
		}
		if _, err = recordCertificateAlert(saveCtx, tx, "certificate_import_failed", "/", "", title, message, failed); err != nil {
			return run, err
		}
	}
	if _, err = tx.ExecContext(saveCtx, `DELETE FROM certificate_scan_runs WHERE id NOT IN (SELECT id FROM certificate_scan_runs ORDER BY started_at DESC,id DESC LIMIT 30)`); err != nil {
		return run, err
	}
	if _, err = tx.ExecContext(saveCtx, "UPDATE certificate_scan_settings SET last_scan_at=? WHERE id=1", run.FinishedAt); err != nil {
		return run, err
	}
	if scheduled {
		if _, err = tx.ExecContext(saveCtx, "UPDATE certificate_scan_settings SET last_scheduled_slot=?,next_scan_at=? WHERE id=1 AND revision=?", slotKey, at(next), settings.Revision); err != nil {
			return run, err
		}
	}
	auditActor := actor
	if actor == scannerActor || actor == scanHookActor {
		auditActor = ""
	}
	if err = audit(saveCtx, tx, auditActor, "certificate.scan", "certificate_scan", run.ID); err != nil {
		return run, err
	}
	if err = s.commitChanges(tx, realtime.Change{Kind: "certificate.scan.completed", RunID: run.ID}); err != nil {
		return run, err
	}
	return run, scanErr
}
func (s *Store) scanDirectories(ctx context.Context, run *proxy.CertificateScanRun) error {
	info, err := os.Lstat(s.certificateDir)
	if err != nil || !info.IsDir() {
		return proxy.CertScanIO
	}
	var root, parent *os.Root
	if filepath.Base(s.certificateDir) == "live" {
		parent, err = os.OpenRoot(filepath.Dir(s.certificateDir))
		if err != nil {
			return proxy.CertScanIO
		}
		defer parent.Close()
		root, err = certChildDirectory(parent, "live")
	} else {
		root, err = os.OpenRoot(s.certificateDir)
	}
	if err != nil {
		return proxy.CertScanIO
	}
	defer root.Close()
	file, err := root.Open(".")
	if err != nil {
		return proxy.CertScanIO
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return proxy.CertScanIO
	}
	for {
		entries, readErr := file.ReadDir(64)
		for _, e := range entries {
			if err := ctx.Err(); err != nil {
				return err
			}
			name := e.Name()
			if !e.IsDir() || !certDirKey.MatchString(name) {
				continue
			}
			item := proxy.CertificateScanItem{SourceDirKey: name}
			m, err := readCertificateDirectory(root, parent, name)
			if err == nil {
				item, err = s.importCertDirectory(ctx, name, m)
			}
			if err != nil {
				var code proxy.CertificateError
				if !errors.As(err, &code) {
					return err
				}
				item = proxy.CertificateScanItem{SourceDirKey: name, Outcome: "failed", ErrorCode: string(code), ErrorMessage: code.Message()}
				err = s.db.QueryRowContext(ctx, "UPDATE certificates SET last_scan_error=?,last_scanned_at=? WHERE source_dir_key=? RETURNING id", item.ErrorMessage, now(), name).Scan(&item.CertificateID)
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					return err
				}
				run.FailedCount++
			} else if item.Outcome == "unchanged" {
				run.UnchangedCount++
			} else {
				run.UpdatedCount++
			}
			run.TotalDirs++
			run.Items = append(run.Items, item)
		}
		if readErr == io.EOF {
			return nil
		}
		if readErr != nil {
			return proxy.CertScanIO
		}
	}
}
func (s *Store) RunCertificateSchedule(ctx context.Context) {
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	trigger := "catchup"
	var nextExpiryCheck time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case current := <-timer.C:
			if !current.Before(nextExpiryCheck) {
				work, cancel := context.WithTimeout(ctx, time.Minute)
				err := s.evaluateCertificateExpiry(work, current)
				cancel()
				if err == nil {
					nextExpiryCheck = current.Add(time.Hour)
				} else if ctx.Err() == nil {
					slog.Error("certificate expiry check failed")
				}
			}
			if s.certificateDir != "" {
				work, cancel := context.WithTimeout(ctx, 5*time.Minute)
				var restore bool
				err := s.db.QueryRowContext(work, `SELECT EXISTS(SELECT 1 FROM certificate_deployments p
 JOIN certificates c ON c.id=p.certificate_id WHERE c.source='directory' AND p.state='restore_pending'
 AND p.last_error_code='cert_node_ahead' AND NOT EXISTS(SELECT 1 FROM certificate_scan_runs r
 WHERE r.trigger='restore_recovery' AND r.started_at>=p.updated_at))`).Scan(&restore)
				if err == nil && restore {
					_, err = s.scanCertificates(work, scannerActor, "restore_recovery")
				} else if err == nil {
					_, err = s.scanCertificates(work, scannerActor, trigger)
					if err == nil {
						trigger = "scheduled"
					}
				}
				cancel()
				if err != nil && !errors.Is(err, proxy.CertScanning) && ctx.Err() == nil {
					slog.Error("certificate directory scan failed")
				}
			}
			timer.Reset(30 * time.Second)
		}
	}
}
