package proxy

type CertificateDeploymentProgress struct {
	TotalNodes     int64 `json:"total_nodes"`
	ActiveNodes    int64 `json:"active_nodes"`
	PendingNodes   int64 `json:"pending_nodes"`
	FailedNodes    int64 `json:"failed_nodes"`
	UnknownNodes   int64 `json:"unknown_nodes"`
	TotalServices  int64 `json:"total_services"`
	ActiveServices int64 `json:"active_services"`
}

type CertificateSummary struct {
	ID                     string                        `json:"id"`
	Name                   string                        `json:"name"`
	Source                 string                        `json:"source"`
	SourceDirKey           string                        `json:"source_dir_key"`
	Domains                []string                      `json:"domains"`
	Issuer                 string                        `json:"issuer"`
	NotBefore              string                        `json:"not_before"`
	NotAfter               string                        `json:"not_after"`
	DaysRemaining          int64                         `json:"days_remaining"`
	ExpiringSoon           bool                          `json:"expiring_soon"`
	LatestVersion          int64                         `json:"latest_version"`
	TargetVersion          int64                         `json:"target_version"`
	LatestRevoked          bool                          `json:"latest_revoked"`
	LatestFingerprint      string                        `json:"latest_fingerprint"`
	GrantedNodeCount       int64                         `json:"granted_node_count"`
	ReferencedServiceCount int64                         `json:"referenced_service_count"`
	DeploymentSummary      CertificateDeploymentProgress `json:"deployment_summary"`
	LastScanError          string                        `json:"last_scan_error"`
	LastScannedAt          string                        `json:"last_scanned_at"`
	UpdatedAt              string                        `json:"updated_at"`
}

type CertificateVersionMeta struct {
	Version      int64    `json:"version"`
	LeafSHA256   string   `json:"leaf_sha256"`
	SubjectCN    string   `json:"subject_cn"`
	Domains      []string `json:"domains"`
	Issuer       string   `json:"issuer"`
	SerialNumber string   `json:"serial_number"`
	NotBefore    string   `json:"not_before"`
	NotAfter     string   `json:"not_after"`
	Revoked      bool     `json:"revoked"`
	RevokedAt    string   `json:"revoked_at"`
	SourceNote   string   `json:"source_note"`
	CreatedBy    string   `json:"created_by"`
	CreatedAt    string   `json:"created_at"`
}

type CertificateGrantedNode struct {
	NodeID             string `json:"node_id"`
	NodeName           string `json:"node_name"`
	NodeState          string `json:"node_state"`
	CertificateCapable bool   `json:"certificate_capable"`
	ReferencedServices int64  `json:"referenced_services"`
	GrantedAt          string `json:"granted_at"`
}

type CertificateServiceDeployment struct {
	NodeID              string `json:"node_id"`
	NodeName            string `json:"node_name"`
	NodeState           string `json:"node_state"`
	CertificateCapable  bool   `json:"certificate_capable"`
	EngineID            string `json:"engine_id"`
	EngineName          string `json:"engine_name"`
	EngineStatus        string `json:"engine_status"`
	EngineRunIntent     string `json:"engine_run_intent"`
	HasUnpublishedDraft bool   `json:"has_unpublished_draft"`
	ServiceID           string `json:"service_id"`
	ServiceName         string `json:"service_name"`
	Protocol            string `json:"protocol"`
	ListenPort          int64  `json:"listen_port"`
	ServerName          string `json:"server_name"`
	CurrentVersion      int64  `json:"current_version"`
	PendingVersion      int64  `json:"pending_version"`
	ObservedFingerprint string `json:"observed_fingerprint"`
	State               string `json:"state"`
	ErrorCode           string `json:"error_code"`
	ErrorMessage        string `json:"error_message"`
	ActiveTaskID        string `json:"active_task_id"`
	UpdatedAt           string `json:"updated_at"`
}

type CertificateDetail struct {
	NodeDeploymentAvailable bool                           `json:"node_deployment_available"`
	Certificate             CertificateSummary             `json:"certificate"`
	Versions                []CertificateVersionMeta       `json:"versions"`
	GrantedNodes            []CertificateGrantedNode       `json:"granted_nodes"`
	Deployments             []CertificateServiceDeployment `json:"deployments"`
}

type CreateCertificateRequest struct {
	Name         string   `json:"name"`
	FullchainPEM string   `json:"fullchain_pem"`
	PrivkeyPEM   string   `json:"privkey_pem"`
	NodeIDs      []string `json:"node_ids,omitempty"`
}

type PreviewCertificateVersionRequest struct {
	BaseVersion  int64  `json:"base_version"`
	FullchainPEM string `json:"fullchain_pem"`
	PrivkeyPEM   string `json:"privkey_pem"`
}

type CertificateVersionImpactItem struct {
	NodeID              string `json:"node_id"`
	NodeName            string `json:"node_name"`
	NodeState           string `json:"node_state"`
	EngineID            string `json:"engine_id"`
	EngineName          string `json:"engine_name"`
	EngineRunIntent     string `json:"engine_run_intent"`
	HasUnpublishedDraft bool   `json:"has_unpublished_draft"`
	ServiceID           string `json:"service_id"`
	ServiceName         string `json:"service_name"`
	Protocol            string `json:"protocol"`
	ServerName          string `json:"server_name"`
	ExpectedAction      string `json:"expected_action"`
}

type CertificateParsedMeta struct {
	LeafSHA256 string   `json:"leaf_sha256"`
	SubjectCN  string   `json:"subject_cn"`
	Domains    []string `json:"domains"`
	Issuer     string   `json:"issuer"`
	NotBefore  string   `json:"not_before"`
	NotAfter   string   `json:"not_after"`
}

type CertificateImpact struct {
	NodeCount            int64                          `json:"node_count"`
	ServiceCount         int64                          `json:"service_count"`
	OnlineRunningEngines int64                          `json:"online_running_engines"`
	StoppedEngines       int64                          `json:"stopped_engines"`
	OfflineNodes         int64                          `json:"offline_nodes"`
	Items                []CertificateVersionImpactItem `json:"items"`
}

type CertificateVersionPreview struct {
	NodeDeploymentAvailable bool                  `json:"node_deployment_available"`
	BaseVersion             int64                 `json:"base_version"`
	NextVersion             int64                 `json:"next_version"`
	Unchanged               bool                  `json:"unchanged"`
	Confirmation            string                `json:"confirmation"`
	Parsed                  CertificateParsedMeta `json:"parsed"`
	Impact                  CertificateImpact     `json:"impact"`
}

type UploadCertificateVersionRequest struct {
	BaseVersion  int64  `json:"base_version"`
	Confirmation string `json:"confirmation"`
	FullchainPEM string `json:"fullchain_pem"`
	PrivkeyPEM   string `json:"privkey_pem"`
	Deploy       *bool  `json:"deploy"`
}

type DeployCertificateRequest struct {
	Version int64    `json:"version,omitempty"`
	NodeIDs []string `json:"node_ids,omitempty"`
}

type DeployCertificateResponse struct {
	CertificateID         string `json:"certificate_id"`
	TargetVersion         int64  `json:"target_version"`
	DispatchedNodes       int64  `json:"dispatched_nodes"`
	PendingOfflineNodes   int64  `json:"pending_offline_nodes"`
	PendingNodes          int64  `json:"pending_nodes"`
	SkippedUnchangedNodes int64  `json:"skipped_unchanged_nodes"`
}

type ReconcileCertificateNodeResponse struct {
	TaskID    string `json:"task_id"`
	Operation string `json:"operation"`
}

type CertificateScanItem struct {
	SourceDirKey  string `json:"source_dir_key"`
	CertificateID string `json:"certificate_id"`
	Outcome       string `json:"outcome"`
	Version       int64  `json:"version"`
	LeafSHA256    string `json:"leaf_sha256"`
	ErrorCode     string `json:"error_code"`
	ErrorMessage  string `json:"error_message"`
}

type CertificateScanRun struct {
	ID             string                `json:"id"`
	Trigger        string                `json:"trigger"`
	Status         string                `json:"status"`
	TotalDirs      int64                 `json:"total_dirs"`
	UpdatedCount   int64                 `json:"updated_count"`
	UnchangedCount int64                 `json:"unchanged_count"`
	FailedCount    int64                 `json:"failed_count"`
	StartedAt      string                `json:"started_at"`
	FinishedAt     string                `json:"finished_at"`
	TriggeredBy    string                `json:"triggered_by"`
	Items          []CertificateScanItem `json:"items"`
}

type CertificateAlert struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	State     string `json:"state"`
	Title     string `json:"title"`
	Message   string `json:"message"`
	UpdatedAt string `json:"updated_at"`
}

type CertificateScannerStatus struct {
	TriggerConfigured bool                 `json:"trigger_configured"`
	RecentAlerts      []CertificateAlert   `json:"recent_alerts"`
	Configured        bool                 `json:"configured"`
	Directory         string               `json:"directory"`
	Enabled           bool                 `json:"enabled"`
	DailyTime         string               `json:"daily_time"`
	Timezone          string               `json:"timezone"`
	Revision          int64                `json:"revision"`
	LastScanAt        string               `json:"last_scan_at"`
	NextScanAt        string               `json:"next_scan_at"`
	RecentRuns        []CertificateScanRun `json:"recent_runs"`
}

type RevokeCertificateVersionRequest struct {
	Version int64 `json:"version"`
}

type UpdateCertificateScannerRequest struct {
	Revision  int64  `json:"revision"`
	Enabled   *bool  `json:"enabled"`
	DailyTime string `json:"daily_time"`
	Timezone  string `json:"timezone"`
}

type ListCertificatesParams struct {
	Limit  int64  `json:"limit,omitempty"`
	After  string `json:"after,omitempty"`
	Source string `json:"source,omitempty"`
	Status string `json:"status,omitempty"`
	Query  string `json:"query,omitempty"`
	NodeID string `json:"node_id,omitempty"`
	SNI    string `json:"sni,omitempty"`
}

type CertificateList struct {
	Items      []CertificateSummary `json:"items"`
	NextCursor string               `json:"next_cursor"`
}
type CertificateGrants struct {
	NodeIDs []string `json:"node_ids"`
}
type CertificateReconcile struct {
	ForceRetry bool `json:"force_retry"`
}
