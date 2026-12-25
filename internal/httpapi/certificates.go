package httpapi

import (
	"context"
	"errors"
	"net"
	"net/http"

	"strings"
	"time"
	"unicode/utf8"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
)

type certificateRepository interface {
	ListCertificates(context.Context, string, proxy.ListCertificatesParams) (proxy.CertificateList, error)
	Certificate(context.Context, string, string) (proxy.CertificateDetail, error)
	CreateCertificate(context.Context, string, string, []string, proxy.CertificateMaterial) (proxy.CertificateDetail, error)
	PreviewCertificateVersion(context.Context, string, string, int64, proxy.CertificateMaterial) (proxy.CertificateVersionPreview, error)
	UploadCertificateVersion(context.Context, string, string, int64, string, bool, proxy.CertificateMaterial) (proxy.CertificateDetail, error)
	SetCertificateGrants(context.Context, string, string, []string) (proxy.CertificateDetail, error)
	DeleteCertificate(context.Context, string, string) error
	DeployCertificate(context.Context, string, string, proxy.DeployCertificateRequest) (proxy.DeployCertificateResponse, error)
	ReconcileCertificateNode(context.Context, string, string, string, proxy.CertificateReconcile) (proxy.ReconcileCertificateNodeResponse, error)
	CertificateScanner(context.Context, string) (proxy.CertificateScannerStatus, error)
	UpdateCertificateScanner(context.Context, string, proxy.UpdateCertificateScannerRequest) (proxy.CertificateScannerStatus, error)
	TriggerCertificateScan(context.Context, string) error
	RevokeCertificateVersion(context.Context, string, string, int64) (proxy.CertificateDetail, error)
	RunCertificateScan(context.Context, string) (proxy.CertificateScanRun, error)
}

func certificateProblem(w http.ResponseWriter, err error) {
	var e proxy.CertificateError
	if !errors.As(err, &e) {
		if errors.Is(err, proxy.ErrForbidden) {
			fail(w, 403, "certificate_forbidden", "当前用户无权执行此证书操作")
			return
		}
		problem(w, err)
		return
	}
	status := 409
	switch e {
	case proxy.CertInvalid, proxy.CertMismatch, proxy.CertExpired, proxy.CertChain, proxy.CertSNI, proxy.CertSNIMismatch, proxy.CertNoDirectory:
		status = 400
	case proxy.CertNotGranted:
		status = 403
	case proxy.CertMissing:
		status = 404
	case proxy.CertScanIO:
		status = 503
	}
	fail(w, status, string(e), e.Message())
}
func certificateFilters(r *http.Request) (proxy.ListCertificatesParams, error) {
	limit, offset, err := listPage(r, 50, 100, "source", "status", "query", "node_id", "sni")
	f := proxy.ListCertificatesParams{Limit: limit, Offset: offset}
	if err != nil {
		return f, err
	}
	q := r.URL.Query()
	for k, v := range q {
		if len(v) != 1 {
			return f, auth.ErrInvalid
		}
		value := v[0]
		switch k {
		case "pageSize", "pageIndex":
			continue
		case "source":
			if value != "" && value != "manual" && value != "directory" {
				return f, auth.ErrInvalid
			}
			f.Source = value
		case "status":
			if value != "" && value != "issue" && value != "expiring" && value != "unreferenced" && value != "available" && value != "preset" {
				return f, auth.ErrInvalid
			}
			f.Status = value
		case "query":
			if utf8.RuneCountInString(value) > 128 {
				return f, auth.ErrInvalid
			}
			f.Query = value
		case "node_id":
			if value != "" && !proxy.ValidID(value) {
				return f, auth.ErrInvalid
			}
			f.NodeID = value
		case "sni":
			if value != "" && (!proxy.ValidHost(value) || net.ParseIP(value) != nil) {
				return f, auth.ErrInvalid
			}
			f.SNI = value
		default:
			return f, auth.ErrInvalid
		}
	}
	if f.Status == "available" && f.NodeID == "" || f.Status == "preset" && f.NodeID != "" {
		return f, auth.ErrInvalid
	}
	return f, nil
}
func (a *api) registerCertificates(routes routeRegistry) {
	type handler func(http.ResponseWriter, *http.Request, string, certificateRepository) (any, error)
	route := func(pattern, id, role string, status int, input, output any, fn handler) {
		routes.handle(pattern, id, role, status, input, output, a.user(role, func(w http.ResponseWriter, r *http.Request, s auth.Session) {
			repo, ok := a.Nodes.(certificateRepository)
			if !ok {
				problem(w, proxy.ErrUnavailable)
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			if (id != "listCertificates" && r.URL.RawQuery != "") || (input == nil && (r.ContentLength > 0 || len(r.TransferEncoding) > 0)) {
				problem(w, auth.ErrInvalid)
				return
			}
			obj, err := fn(w, r, s.User.ID, repo)
			if err != nil {
				certificateProblem(w, err)
				return
			}
			if status == 204 {
				w.WriteHeader(status)
			} else if obj != nil {
				writeJSON(w, status, obj)
			}
		}))
	}
	route("GET /api/v1/certificates", "listCertificates", "viewer", 200, nil, proxy.CertificateList{}, func(_ http.ResponseWriter, r *http.Request, actor string, repo certificateRepository) (any, error) {
		f, err := certificateFilters(r)
		if err != nil {
			return nil, err
		}
		return repo.ListCertificates(r.Context(), actor, f)
	})
	route("GET /api/v1/certificates/{id}", "getCertificate", "viewer", 200, nil, proxy.CertificateDetail{}, func(_ http.ResponseWriter, r *http.Request, actor string, repo certificateRepository) (any, error) {
		return repo.Certificate(r.Context(), actor, r.PathValue("id"))
	})
	route("POST /api/v1/certificates", "createCertificate", "admin", 201, proxy.CreateCertificateRequest{}, proxy.CertificateDetail{}, func(w http.ResponseWriter, r *http.Request, actor string, repo certificateRepository) (any, error) {
		var req proxy.CreateCertificateRequest
		if !decodeLimit(w, r, &req, 512<<10) {
			return nil, nil
		}
		m, err := proxy.ParseCertificate(req.FullchainPEM, req.PrivkeyPEM, time.Now(), nil)
		if err != nil {
			return nil, err
		}
		return repo.CreateCertificate(r.Context(), actor, req.Name, req.NodeIDs, m)
	})
	route("POST /api/v1/certificates/{id}/versions/revoke", "revokeCertificateVersion", "admin", 200, proxy.RevokeCertificateVersionRequest{}, proxy.CertificateDetail{}, func(w http.ResponseWriter, r *http.Request, actor string, repo certificateRepository) (any, error) {
		var req proxy.RevokeCertificateVersionRequest
		if !decode(w, r, &req) {
			return nil, nil
		}
		return repo.RevokeCertificateVersion(r.Context(), actor, r.PathValue("id"), req.Version)
	})
	route("POST /api/v1/certificates/{id}/versions/preview", "previewCertificateVersion", "admin", 200, proxy.PreviewCertificateVersionRequest{}, proxy.CertificateVersionPreview{}, func(w http.ResponseWriter, r *http.Request, actor string, repo certificateRepository) (any, error) {
		var req proxy.PreviewCertificateVersionRequest
		if !decodeLimit(w, r, &req, 512<<10) {
			return nil, nil
		}
		m, err := proxy.ParseCertificate(req.FullchainPEM, req.PrivkeyPEM, time.Now(), nil)
		if err != nil {
			return nil, err
		}
		return repo.PreviewCertificateVersion(r.Context(), actor, r.PathValue("id"), req.BaseVersion, m)
	})
	route("POST /api/v1/certificates/{id}/versions", "uploadCertificateVersion", "admin", 201, proxy.UploadCertificateVersionRequest{}, proxy.CertificateDetail{}, func(w http.ResponseWriter, r *http.Request, actor string, repo certificateRepository) (any, error) {
		var req proxy.UploadCertificateVersionRequest
		if !decodeLimit(w, r, &req, 512<<10) {
			return nil, nil
		}
		if req.Deploy == nil {
			return nil, auth.ErrInvalid
		}
		m, err := proxy.ParseCertificate(req.FullchainPEM, req.PrivkeyPEM, time.Now(), nil)
		if err != nil {
			return nil, err
		}
		return repo.UploadCertificateVersion(r.Context(), actor, r.PathValue("id"), req.BaseVersion, req.Confirmation, *req.Deploy, m)
	})
	route("PUT /api/v1/certificates/{id}/grants", "setCertificateGrants", "admin", 200, proxy.CertificateGrants{}, proxy.CertificateDetail{}, func(w http.ResponseWriter, r *http.Request, actor string, repo certificateRepository) (any, error) {
		var req proxy.CertificateGrants
		if !decodeLimit(w, r, &req, 64<<10) {
			return nil, nil
		}
		return repo.SetCertificateGrants(r.Context(), actor, r.PathValue("id"), req.NodeIDs)
	})
	route("DELETE /api/v1/certificates/{id}", "deleteCertificate", "admin", 204, nil, nil, func(_ http.ResponseWriter, r *http.Request, actor string, repo certificateRepository) (any, error) {
		return nil, repo.DeleteCertificate(r.Context(), actor, r.PathValue("id"))
	})
	route("POST /api/v1/certificates/{id}/deploy", "deployCertificate", "admin", 202, proxy.DeployCertificateRequest{}, proxy.DeployCertificateResponse{}, func(w http.ResponseWriter, r *http.Request, actor string, repo certificateRepository) (any, error) {
		var req proxy.DeployCertificateRequest
		if r.ContentLength != 0 && !decodeLimit(w, r, &req, 64<<10) {
			return nil, nil
		}
		return repo.DeployCertificate(r.Context(), actor, r.PathValue("id"), req)
	})
	route("POST /api/v1/certificates/{id}/nodes/{nodeId}/reconcile", "reconcileCertificateNode", "admin", 202, proxy.CertificateReconcile{}, proxy.ReconcileCertificateNodeResponse{}, func(w http.ResponseWriter, r *http.Request, actor string, repo certificateRepository) (any, error) {
		var req proxy.CertificateReconcile
		if r.ContentLength != 0 && !decode(w, r, &req) {
			return nil, nil
		}
		return repo.ReconcileCertificateNode(r.Context(), actor, r.PathValue("id"), r.PathValue("nodeId"), req)
	})
	route("GET /api/v1/certificates/scanner", "getCertificateScanner", "viewer", 200, nil, proxy.CertificateScannerStatus{}, func(_ http.ResponseWriter, r *http.Request, actor string, repo certificateRepository) (any, error) {
		return repo.CertificateScanner(r.Context(), actor)
	})
	route("PUT /api/v1/certificates/scanner", "updateCertificateScanner", "admin", 200, proxy.UpdateCertificateScannerRequest{}, proxy.CertificateScannerStatus{}, func(w http.ResponseWriter, r *http.Request, actor string, repo certificateRepository) (any, error) {
		var req proxy.UpdateCertificateScannerRequest
		if !decode(w, r, &req) {
			return nil, nil
		}
		return repo.UpdateCertificateScanner(r.Context(), actor, req)
	})
	route("POST /api/v1/certificates/scanner/run", "runCertificateScan", "admin", 200, nil, proxy.CertificateScanRun{}, func(_ http.ResponseWriter, r *http.Request, actor string, repo certificateRepository) (any, error) {
		ctx, cancel := context.WithTimeout(a.Shutdown, 30*time.Second)
		defer cancel()
		return repo.RunCertificateScan(ctx, actor)
	})
	routes.handle("POST /api/v1/certificates/scanner/trigger", "triggerCertificateScan", "scan_hook", 204, nil, nil, a.triggerCertificateScan)
}

func (a *api) triggerCertificateScan(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.RawQuery != "" || r.URL.ForceQuery || len(r.Header.Values("Origin")) != 0 || len(r.Header.Values("Cookie")) != 0 || r.ContentLength != 0 || len(r.TransferEncoding) != 0 {
		problem(w, auth.ErrInvalid)
		return
	}
	if !a.allow(w, r) {
		return
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || len(token) != 64 || len(r.Header.Values("Authorization")) != 1 {
		problem(w, auth.ErrUnauthorized)
		return
	}
	repo, ok := a.Nodes.(certificateRepository)
	if !ok {
		problem(w, proxy.ErrUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(a.Shutdown, 30*time.Second)
	defer cancel()
	if err := repo.TriggerCertificateScan(ctx, token); err != nil {
		certificateProblem(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
