package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	v1 "github.com/vioira/viorka/protocol/v1"
)

type engineReleaseResolver func(name, version string, platform v1.EnginePlatform) (v1.EngineRelease, bool)

// SetEngineReleaseResolver supplies an in-memory catalog lookup. It must never
// perform network or database I/O: resolution is part of the task transaction.
func (s *Store) SetEngineReleaseResolver(resolve func(name, version string, platform v1.EnginePlatform) (v1.EngineRelease, bool)) {
	if resolve == nil {
		s.engineReleaseResolver.Store(nil)
		return
	}
	resolver := engineReleaseResolver(resolve)
	s.engineReleaseResolver.Store(&resolver)
}

func (s *Store) EngineVersionNode(ctx context.Context, actor, node string) (platform v1.EnginePlatform, profile string, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return platform, "", err
	}
	defer tx.Rollback()
	if err = engineAccess(ctx, tx, actor, node, false); err != nil {
		return platform, "", err
	}
	err = tx.QueryRowContext(ctx, `SELECT CASE WHEN state='online' AND agent_management_connected=1 AND os='linux' AND engine_capable=1 THEN coalesce(arch,'') ELSE '' END,engine_musl,
		CASE WHEN state='online' AND agent_management_connected=1 AND engine_capable=1 THEN engine_profile ELSE '' END FROM nodes WHERE id=?`, node).Scan(&platform.Arch, &platform.Musl, &profile)
	if errors.Is(err, sql.ErrNoRows) {
		err = auth.ErrNotFound
	}
	return
}

func (s *Store) resolveEngineCommandVersion(e proxy.Engine, a proxy.Action, platform v1.EnginePlatform) (string, string, error) {
	if platform.Arch != "amd64" && platform.Arch != "arm64" {
		return "", "", proxy.ErrUnavailable
	}
	if a.Operation != "engine.install" && a.Operation != "engine.upgrade" {
		version := e.Version
		if version == "" && a.Operation == "engine.inspect" {
			version = v1.EngineMinimumVersion(e.Name)
		}
		if !v1.EngineVersionSupported(e.Name, version) || a.Version != "" && a.Version != version {
			return "", "", proxy.ErrInvalid
		}
		return version, "", nil
	}
	if a.Version != "" && !v1.EngineVersionSupported(e.Name, a.Version) {
		return "", "", proxy.ErrInvalid
	}
	var r v1.EngineRelease
	var found bool
	if resolve := s.engineReleaseResolver.Load(); resolve != nil {
		r, found = (*resolve)(e.Name, a.Version, platform)
	} else {
		version := a.Version
		if version == "" {
			version = v1.EngineMinimumVersion(e.Name)
		}
		r, found = platform.ReleaseFor(e.Name, version)
	}
	if !found || !v1.ValidEngineReleaseDigest(r.SHA256) || r.Name != e.Name || r.Arch != platform.Arch || r.Musl != platform.UsesMuslAsset(e.Name) || !v1.EngineVersionSupported(e.Name, r.Version) || a.Version != "" && a.Version != r.Version {
		return "", "", proxy.ErrUnavailable
	}
	if a.Operation == "engine.upgrade" {
		if !v1.EngineVersionSupported(e.Name, e.Version) || v1.CompareEngineVersions(r.Version, e.Version) <= 0 {
			return "", "", proxy.ErrConflict
		}
	}
	return r.Version, r.SHA256, nil
}

// Confirm a lost install or upgrade only against the exact task that could
// have installed the observed binary. Inspection has its own wire revision.
func (s *Store) confirmInspectedVersion(ctx context.Context, tx *sql.Tx, id string, inspect v1.EngineCommand, r v1.EngineResult) error {
	if r.InstalledRevision == nil || *r.InstalledRevision >= inspect.Revision || !v1.EngineVersionSupported(r.Name, r.Version) {
		return auth.ErrInvalid
	}
	revision := *r.InstalledRevision
	var installed string
	var observed uint64
	if err := tx.QueryRowContext(ctx, `SELECT coalesce(version,''),observed_revision FROM engines WHERE id=?`, id).Scan(&installed, &observed); err != nil {
		return err
	}
	if observed == revision && installed == r.Version {
		return nil
	}
	if observed >= revision {
		return auth.ErrInvalid
	}
	var operation, sealed string
	err := tx.QueryRowContext(ctx, `SELECT o.operation, o.command_encrypted FROM engine_operations o JOIN tasks t ON t.id=o.task_id WHERE o.engine_id=? AND o.revision=? AND o.operation IN ('engine.install','engine.upgrade','engine.start','engine.stop','engine.apply') AND t.attempt>0 AND t.state='failed'`, id, revision).Scan(&operation, &sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return auth.ErrInvalid
	}
	if err != nil {
		return err
	}
	raw, err := s.openEngine(id, sealed)
	if err != nil {
		return err
	}
	var requested v1.EngineCommand
	if err = json.Unmarshal(raw, &requested); err != nil {
		return err
	}
	if requested.Version != r.Version || requested.Name != r.Name || requested.Revision != revision {
		return auth.ErrInvalid
	}
	if operation != "engine.install" && operation != "engine.upgrade" {
		// A lost configuration or lifecycle result can be inspected without
		// accepting its configuration revision or changing the installed version.
		if installed != r.Version {
			return auth.ErrInvalid
		}
		return nil
	}
	if _, err = tx.ExecContext(ctx, `UPDATE engines SET version=?,observed_revision=?,run_intent=? WHERE id=?`, r.Version, revision, requested.RunIntent, id); err != nil {
		return err
	}
	if requested.SingboxMetering {
		if _, err = tx.ExecContext(ctx, `UPDATE engines SET singbox_metering=1 WHERE id=?`, id); err != nil {
			return err
		}
	}
	target, err := s.readTarget(ctx, tx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	target.Command.Version = requested.Version
	target.preserveCertificates = true
	if target.Revision < int64(revision) {
		target.Revision = int64(revision)
		target.Command.RunIntent = requested.RunIntent
	}
	return s.writeTarget(ctx, tx, target, false)
}
