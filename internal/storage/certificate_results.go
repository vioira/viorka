package storage

import (
	"encoding/hex"
	"slices"
	"strings"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	v1 "github.com/vioira/viorka/protocol/v1"
)

type certificateObservation struct {
	state, code, fingerprint string
	staged, observed         int64
	knowsStaging             bool
	needsInspection          bool
	engines                  []*v1.CertificateSyncEngineResult
}

func certificateErrorMessage(code string) string {
	switch code {
	case "":
		return ""
	case string(proxy.CertRevoked):
		return proxy.CertRevoked.Message()
	case "cert_node_ahead":
		return "节点证书领先于当前目标或与同版本指纹不同，请核对源证书后重新检查。"
	case "cert_handshake_mismatch":
		return "本地 QUIC 握手未确认期望的证书指纹。"
	case "cert_revision_mismatch":
		return "节点的已发布引擎配置与预期修订不同。"
	case "cert_result_unknown":
		return "尚未确认节点执行结果，请查询节点状态。"
	case "cert_rollback_failed":
		return "节点未能确认回退结果，请检查引擎状态。"
	case "cert_io_failed":
		return "节点未能读取或保存证书文件。"
	case "cert_engine_busy":
		return "节点引擎正在处理其他修改。"
	default:
		return "节点证书部署失败，请核对证书和引擎状态。"
	}
}

func certificateOutcome(v v1.TaskReply, op string, p certificateTaskPlan, prior string) (certificateObservation, error) {
	out := certificateObservation{engines: []*v1.CertificateSyncEngineResult{}}
	if v.State == "failed" || v.State == "rolled_back" {
		if r := v.CertificateSyncResult; r != nil && (r.CertificateID != p.ID || r.ErrorCode != v.ErrorCode) {
			return out, auth.ErrInvalid
		}
		out.state, out.code = "failed", v.ErrorCode
		if prior == "restore_pending" {
			out.state = prior
		} else if op == v1.CertificateInspectOperation || v.ErrorCode == "cert_result_unknown" || v.ErrorCode == "cert_rollback_failed" {
			out.state = "unknown"
		}
		if r := v.CertificateSyncResult; r != nil && r.RolledBack {
			if r.ActiveVersion == 0 || r.ObservedLeafSHA256 == "" || len(r.Engines) != len(p.Engines) {
				out.needsInspection = true
				return out, nil
			}
			if r.ActiveVersion == uint64(p.Version) || r.ActiveVersion > 1<<53-1 || !validCertFingerprint(r.ObservedLeafSHA256) {
				return out, auth.ErrInvalid
			}
			// Reuse the exact engine, service and handshake checks for the old version.
			previous := p
			previous.Version = int64(r.ActiveVersion)
			previous.Fingerprint = r.ObservedLeafSHA256
			copyResult := *r
			copyResult.ErrorCode = ""
			copyResult.RolledBack = false
			copyResult.StagedVersion = r.ActiveVersion
			copyResult.Engines = make([]*v1.CertificateSyncEngineResult, 0, len(r.Engines))
			for _, entry := range r.Engines {
				if entry == nil || !entry.RolledBack {
					return out, auth.ErrInvalid
				}
				checked := *entry
				checked.Applied = true
				checked.RolledBack = false
				checked.ErrorCode = ""
				copyResult.Engines = append(copyResult.Engines, &checked)
			}
			checked, err := confirmedCertificate(&copyResult, previous)
			if err != nil {
				return out, err
			}
			out.observed, out.fingerprint, out.engines = checked.observed, checked.fingerprint, r.Engines
		}
		return out, nil
	}
	if op == v1.CertificateInspectOperation {
		return certificateInspection(v.CertificateInspectResult, p, prior)
	}
	return confirmedCertificate(v.CertificateSyncResult, p)
}

// An engine can have been stopped locally since the last published intent.
// A certificate-only operation must preserve that actual stopped state.
func certificateRuntimeMatches(intent, status string) bool {
	return status == intent || intent == "running" && status == "stopped"
}

func confirmedCertificate(r *v1.CertificateSyncResult, p certificateTaskPlan) (certificateObservation, error) {
	out := certificateObservation{engines: []*v1.CertificateSyncEngineResult{}}
	if r == nil || r.CertificateID != p.ID || r.StagedVersion != uint64(p.Version) || r.ErrorCode != "" || r.RolledBack || len(r.Engines) != len(p.Engines) {
		return out, auth.ErrInvalid
	}
	out.staged = p.Version
	out.knowsStaging = true
	if len(p.Engines) == 0 {
		if r.ActiveVersion != 0 || r.ObservedLeafSHA256 != "" {
			return out, auth.ErrInvalid
		}
		out.state = "syncing"
		return out, nil
	}
	seen := map[string]bool{}
	out.state = "stopped_ready"
	for _, actual := range r.Engines {
		if actual == nil || seen[actual.Name] || !actual.Applied || actual.RolledBack || actual.ErrorCode != "" {
			return out, auth.ErrInvalid
		}
		seen[actual.Name] = true
		i := slices.IndexFunc(p.Engines, func(e certificateEnginePlan) bool { return e.Name == actual.Name })
		if i < 0 {
			return out, auth.ErrInvalid
		}
		e := p.Engines[i]
		if actual.EngineID != e.ID || actual.Revision != e.Revision || !certificateRuntimeMatches(e.Intent, actual.Status) || len(actual.Services) != len(e.Services) {
			return out, auth.ErrInvalid
		}
		ids := map[string]bool{}
		for _, svc := range actual.Services {
			if svc == nil || ids[svc.ServiceID] || svc.ErrorCode != "" {
				return out, auth.ErrInvalid
			}
			ids[svc.ServiceID] = true
			i := slices.IndexFunc(e.Services, func(s certificateServicePlan) bool { return s.ID == svc.ServiceID && s.SNI == svc.Sni })
			if i < 0 {
				return out, auth.ErrInvalid
			}
			if actual.Status == "running" && e.Services[i].Enabled {
				if !svc.HandshakeVerified || svc.ObservedLeafSHA256 != p.Fingerprint {
					return out, auth.ErrInvalid
				}
				out.state = "active"
			} else if svc.HandshakeVerified || svc.ObservedLeafSHA256 != "" {
				return out, auth.ErrInvalid
			}
		}
	}
	if out.state == "active" && (r.ActiveVersion != uint64(p.Version) || r.ObservedLeafSHA256 != p.Fingerprint) {
		return out, auth.ErrInvalid
	}
	if out.state == "stopped_ready" && ((r.ActiveVersion != 0 && r.ActiveVersion != uint64(p.Version)) || (r.ObservedLeafSHA256 != "" && r.ObservedLeafSHA256 != p.Fingerprint)) {
		return out, auth.ErrInvalid
	}
	out.observed = p.Version
	out.fingerprint = p.Fingerprint
	out.engines = r.Engines
	return out, nil
}

func validCertFingerprint(s string) bool {
	if len(s) != 64 || s != strings.ToLower(s) {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}
func certificateInspection(r *v1.CertificateInspectResult, p certificateTaskPlan, prior string) (certificateObservation, error) {
	out := certificateObservation{state: "pending", knowsStaging: true, engines: []*v1.CertificateSyncEngineResult{}}
	if r == nil || len(r.Certificates) != 1 || r.Certificates[0] == nil || r.Certificates[0].CertificateID != p.ID {
		return out, auth.ErrInvalid
	}
	c := r.Certificates[0]
	if len(c.StagedVersions) > 64 || len(c.Engines) > 2 {
		return out, auth.ErrInvalid
	}
	if len(c.StagedMaterials) != len(c.StagedVersions) {
		return out, auth.ErrInvalid
	}
	maxStaged := uint64(0)
	hashes := map[uint64]string{}
	mismatched := false
	for i, version := range c.StagedVersions {
		material := c.StagedMaterials[i]
		if version == 0 || version > 1<<53-1 || hashes[version] != "" || material == nil || material.Version != version || !validCertFingerprint(material.LeafSHA256) {
			return out, auth.ErrInvalid
		}
		hashes[version] = material.LeafSHA256
		maxStaged = max(maxStaged, version)
		if version == uint64(p.Version) {
			if material.LeafSHA256 == p.Fingerprint {
				out.staged = p.Version
			} else {
				mismatched = true
			}
		}
	}
	seen := map[string]bool{}
	lower := false
	unverified := false
	running := false
	var highest uint64
	var fingerprint string
	for _, e := range c.Engines {
		if e == nil || seen[e.Name] || (e.Name != "sing-box" && e.Name != "xray") || e.Revision == 0 || e.Revision > 1<<53-1 || len(e.Services) > 32 || (e.Status != "running" && e.Status != "stopped" && e.Status != "unknown" && e.Status != "degraded") {
			return out, auth.ErrInvalid
		}
		seen[e.Name] = true
		idx := slices.IndexFunc(p.Engines, func(w certificateEnginePlan) bool { return w.Name == e.Name })
		if idx >= 0 && p.Engines[idx].ID != e.EngineID {
			return out, auth.ErrInvalid
		}
		if idx < 0 || e.Revision != p.Engines[idx].Revision || !certificateRuntimeMatches(p.Engines[idx].Intent, e.Status) || len(e.Services) != len(p.Engines[idx].Services) {
			unverified = true
		}
		ev := &v1.CertificateSyncEngineResult{EngineID: e.EngineID, Name: e.Name, Revision: e.Revision, Status: e.Status, Applied: true, Services: []*v1.CertificateSyncServiceResult{}}
		serviceIDs := map[string]bool{}
		for _, svc := range e.Services {
			if svc == nil || serviceIDs[svc.ServiceID] || svc.ConfiguredVersion == 0 || svc.ConfiguredVersion > 1<<53-1 || svc.HandshakeVerified && !validCertFingerprint(svc.ObservedLeafSHA256) {
				return out, auth.ErrInvalid
			}
			serviceIDs[svc.ServiceID] = true
			if svc.ConfiguredLeafSHA256 == "" || svc.ConfiguredLeafSHA256 != hashes[svc.ConfiguredVersion] {
				unverified = true
			}
			if svc.ConfiguredVersion == uint64(p.Version) && svc.ConfiguredLeafSHA256 != "" && svc.ConfiguredLeafSHA256 != p.Fingerprint {
				mismatched = true
			}

			if idx < 0 {
				unverified = true
			} else {
				i := slices.IndexFunc(p.Engines[idx].Services, func(s certificateServicePlan) bool { return s.ID == svc.ServiceID && s.SNI == svc.Sni })
				if i < 0 {
					unverified = true
				} else if e.Status == "running" && p.Engines[idx].Services[i].Enabled {
					running = true
					if !svc.HandshakeVerified {
						unverified = true
					}
				} else if svc.HandshakeVerified || svc.ObservedLeafSHA256 != "" {
					return out, auth.ErrInvalid
				}
			}
			if svc.ConfiguredVersion < uint64(p.Version) {
				lower = true
			}
			if svc.ConfiguredVersion > highest {
				highest = svc.ConfiguredVersion
				fingerprint = ""
			}
			if svc.HandshakeVerified {
				if svc.ConfiguredVersion == highest {
					if fingerprint != "" && fingerprint != svc.ObservedLeafSHA256 {
						mismatched = true
					}
					fingerprint = svc.ObservedLeafSHA256
				}
				if svc.ConfiguredVersion == uint64(p.Version) && svc.ObservedLeafSHA256 != p.Fingerprint {
					mismatched = true
				}
			}
			ev.Services = append(ev.Services, &v1.CertificateSyncServiceResult{ServiceID: svc.ServiceID, Sni: svc.Sni, HandshakeVerified: svc.HandshakeVerified, ObservedLeafSHA256: svc.ObservedLeafSHA256})
		}
		out.engines = append(out.engines, ev)
	}
	if highest > uint64(p.Version) || mismatched || prior == "restore_pending" && maxStaged > uint64(p.Version) {
		out.state, out.code = "restore_pending", "cert_node_ahead"
		out.observed = int64(max(highest, maxStaged))
		out.fingerprint = hashes[uint64(out.observed)]
		if highest == uint64(out.observed) && fingerprint != "" && out.fingerprint != fingerprint {
			out.fingerprint = ""
		}
		return out, nil
	}
	if p.AwaitingApply {
		// A queued engine publication can legitimately differ from the currently
		// running services. Its pinned material is the prerequisite, never an
		// assertion that this future publication has already completed.
		out.engines = []*v1.CertificateSyncEngineResult{}
		if out.staged == p.Version {
			out.state = "syncing"
		}
		return out, nil
	}
	if len(p.Engines) == 0 && len(c.Engines) == 0 && out.staged == p.Version {
		out.state = "syncing"
		return out, nil
	}
	if len(c.Engines) != len(p.Engines) || unverified {
		out.state, out.code = "failed", "cert_revision_mismatch"
		if prior == "restore_pending" {
			out.state = prior
		}
		return out, nil
	}
	if lower || out.staged == 0 {
		return out, nil
	}
	out.observed = p.Version
	out.fingerprint = p.Fingerprint
	out.state = "stopped_ready"
	if running {
		out.state = "active"
	}
	return out, nil
}
