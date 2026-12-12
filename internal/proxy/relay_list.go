package proxy

// Engine scopes constrain the result including facets. Filters only narrow
// the displayed rows, so the entire set of authorized options stays usable.
type RelayListQuery struct {
	LandingEngine, Service, EntryEngine      string
	EntryNode, Landing, Search, Status, Sort string
	Offset, Limit                            int
}

type RelayCounts struct {
	All       int `json:"all"`
	Available int `json:"available"`
	Pending   int `json:"pending"`
	Attention int `json:"attention"`
}

type RelayOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type RelayList struct {
	Items    []RelaySummary `json:"items"`
	Total    int            `json:"total"`
	Counts   RelayCounts    `json:"counts"`
	Entries  []RelayOption  `json:"entries"`
	Landings []RelayOption  `json:"landings"`
}

type RelayPathSummary struct {
	EngineID         string   `json:"engine_id"`
	Name             string   `json:"name"`
	Version          int64    `json:"version"`
	Public           Endpoint `json:"public"`
	Listen           Endpoint `json:"listen"`
	Dial             Endpoint `json:"dial"`
	LandingEngineID  string   `json:"landing_engine_id"`
	LandingServiceID string   `json:"landing_service_id"`
	LandingName      string   `json:"landing_name"`
	LandingProtocol  string   `json:"landing_protocol,omitempty"`
}

type RelaySummary struct {
	ID                string            `json:"id"`
	EntryNode         string            `json:"entry_node"`
	EntryName         string            `json:"entry_name"`
	Draft             RelayPathSummary  `json:"draft"`
	Published         *RelayPathSummary `json:"published,omitempty"`
	ServingPath       *RelayPathSummary `json:"serving_path,omitempty"`
	ServingRevision   int64             `json:"serving_revision"`
	TargetRevision    int64             `json:"target_revision"`
	ObservedRevision  int64             `json:"observed_revision"`
	Online            bool              `json:"online"`
	PublicStale       bool              `json:"public_stale"`
	AppliedRunning    bool              `json:"applied_running"`
	TaskState         string            `json:"task_state"`
	StoppedAt         string            `json:"stopped_at"`
	RemovedAt         string            `json:"removed_at"`
	Reason            string            `json:"reason"`
	CanManage         bool              `json:"can_manage"`
	CleanupOnly       bool              `json:"cleanup_only"`
	CanPublish        bool              `json:"can_publish"`
	CredentialPending bool              `json:"credential_pending"`
	PublicState       string            `json:"public_state,omitempty"`
	ListenState       string            `json:"listen_state,omitempty"`
	DialState         string            `json:"dial_state,omitempty"`
}

// Service rows carry fixed-size aggregates even for highly shared landings.
type ServiceRelaySummary struct {
	Total     int    `json:"total"`
	Available int    `json:"available"`
	Pending   int    `json:"pending"`
	Attention int    `json:"attention"`
	Role      string `json:"role,omitempty" enum:"serving,target,draft"`
}

func (r RelaySummary) Role(engine, service string) string {
	if r.CleanupOnly {
		return ""
	}
	matches := func(p *RelayPathSummary) bool {
		return p != nil && (engine == "" || p.LandingEngineID == engine) && (service == "" || p.LandingServiceID == service)
	}
	switch {
	case matches(r.ServingPath):
		return "serving"
	case matches(r.Published):
		return "target"
	case matches(&r.Draft):
		return "draft"
	}
	return ""
}

func (r RelaySummary) Available() bool {
	return r.ServingPath != nil && r.Reason == "available" && r.Online && !r.PublicStale
}
func (r RelaySummary) failed() bool { return r.TaskState == "failed" || r.TaskState == "cancelled" }
func (r RelaySummary) Pending() bool {
	if r.StoppedAt != "" && r.RemovedAt == "" && !r.failed() {
		return true
	}
	switch r.Reason {
	case "awaiting_apply":
		return !r.failed()
	case "draft", "awaiting_public", "restore_verification_required":
		return true
	}
	return false
}
func (r RelaySummary) Attention() bool {
	if r.StoppedAt != "" && r.RemovedAt == "" && r.failed() {
		return true
	}
	switch r.Reason {
	case "awaiting_apply":
		return r.failed()
	case "available":
		return !r.Available()
	case "permission_lost", "probe_unconfirmed", "runtime_unconfirmed", "landing_unavailable", "landing_changed", "public_mapping_changed", "public_failed", "probe_unavailable":
		return true
	}
	return false
}
func (r RelaySummary) Priority() int {
	switch {
	case r.Attention():
		return 0
	case r.Pending():
		return 1
	case r.Available():
		return 2
	}
	return 3
}

func (summary *ServiceRelaySummary) Add(r RelaySummary, engine, service string) {
	role := r.Role(engine, service)
	if role == "" {
		return
	}
	summary.Total++
	if summary.Total == 1 {
		summary.Role = role
	} else {
		summary.Role = ""
	}
	switch {
	case role == "draft" || r.Reason == "available" && role != "serving":
		summary.Pending++
	case r.Available() && role == "serving":
		summary.Available++
	case r.Attention():
		summary.Attention++
	case r.Pending():
		summary.Pending++
	}
}
