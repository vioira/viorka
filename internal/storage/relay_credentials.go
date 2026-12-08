package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	"github.com/vioira/viorka/internal/realtime"
)

// Only client metadata may be updated independently of the immutable Realm
// publication. Dial and ingress endpoints always come from the applied path.
type relayCredentialReceipt struct {
	DraftVersion          int64  `json:"draft_version"`
	LandingRevision       int64  `json:"landing_revision"`
	LandingName           string `json:"landing_name"`
	ExportProof           string `json:"export_proof"`
	CredentialFingerprint string `json:"credential_fingerprint"`
}

func confirmedRelayPath(raw, confirmation string) (relayPath, error) {
	var path relayPath
	if err := json.Unmarshal([]byte(raw), &path); err != nil || confirmation == "" {
		return path, err
	}
	var receipt relayCredentialReceipt
	if err := json.Unmarshal([]byte(confirmation), &receipt); err != nil {
		return path, err
	}
	if receipt.DraftVersion < path.Version || receipt.LandingRevision < 1 || len(receipt.ExportProof) != 64 || len(receipt.CredentialFingerprint) != 64 {
		return path, errors.New("invalid relay credential receipt")
	}
	path.Version, path.LandingRevision, path.LandingName = receipt.DraftVersion, receipt.LandingRevision, receipt.LandingName
	path.CredentialFingerprint, path.ExportProof = receipt.CredentialFingerprint, receipt.ExportProof
	return path, nil
}

func (s *Store) ConfirmRelayCredentials(ctx context.Context, actor, id string, review proxy.RelayCredentialReview) (proxy.RelayRoute, error) {
	var route proxy.RelayRoute
	if review.DraftVersion < 1 || review.TargetRevision < 1 || review.LandingRevision < 1 {
		return route, proxy.ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return route, err
	}
	defer tx.Rollback()
	var engine string
	err = tx.QueryRowContext(ctx, `SELECT engine_id FROM relay_routes WHERE id=? AND deleted=0`, id).Scan(&engine)
	if errors.Is(err, sql.ErrNoRows) {
		return route, auth.ErrNotFound
	}
	if err != nil {
		return route, err
	}
	if err = lockRelayEngine(ctx, tx, engine); err != nil {
		return route, err
	}
	route, _, err = s.relayDetailTx(ctx, tx, actor, id, false)
	if err != nil {
		return route, err
	}
	if !route.CanManage || route.CleanupOnly {
		return route, proxy.ErrForbidden
	}
	if route.CredentialReview == nil || *route.CredentialReview != review {
		return route, proxy.ErrRelayRevision
	}
	current, _, err := relayLanding(ctx, s, tx, actor, route.Published.RelayEdit)
	if err != nil {
		return route, err
	}
	if current.LandingRevision != review.LandingRevision || current.dialFingerprint() != (relayPath{RelayPath: *route.Published}).dialFingerprint() {
		return route, proxy.ErrRelayLanding
	}
	// Keep unrelated pending edits. A draft that describes the same Realm
	// rule can adopt this review, including a previously saved credential edit.
	draft := relayPath{RelayPath: route.Draft}
	current.Version = draft.Version
	if draft.rule(id) == current.rule(id) && draft.dialFingerprint() == current.dialFingerprint() {
		current.Version++
		raw, err := json.Marshal(current)
		if err != nil {
			return route, err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE relay_routes SET draft_version=?,draft_json=? WHERE id=?`, current.Version, string(raw), id); err != nil {
			return route, err
		}
	} else {
		current.Version = route.Published.Version
	}
	receipt := relayCredentialReceipt{DraftVersion: current.Version, LandingRevision: current.LandingRevision, LandingName: current.LandingName, ExportProof: current.ExportProof, CredentialFingerprint: current.CredentialFingerprint}
	raw, err := json.Marshal(receipt)
	if err != nil {
		return route, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE relay_publications SET landing_confirmation=? WHERE route_id=? AND revision=?`, string(raw), id, review.TargetRevision); err != nil {
		return route, err
	}
	if err = audit(ctx, tx, actor, "relay.credentials.confirm", "relay", id); err != nil {
		return route, err
	}
	route, _, err = s.relayDetailTx(ctx, tx, actor, id, false)
	if err != nil {
		return route, err
	}
	return route, s.commitChanges(tx, realtime.Change{Kind: "engines", NodeID: route.EntryNode, EngineID: engine})
}
