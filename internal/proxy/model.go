package proxy

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	v1 "github.com/vioira/viorka/protocol/v1"
)

type EngineProfileMismatch string

func (e EngineProfileMismatch) Error() string {
	return "当前 Agent 仅允许运行 " + string(e) + "，请改选引擎或调整节点运行模式后重新连接。"
}

var (
	ErrHysteria2OptionsUnavailable = errors.New("Hysteria2 options unavailable")
	ErrHysteria2OptionsInvalid     = errors.New("invalid Hysteria2 options")
	ErrHysteria2OptionsTooLarge    = errors.New("Hysteria2 settings exceed recovery reply size")
	ErrHoppingUnavailable          = errors.New("Hysteria2 port hopping unavailable")
	ErrHoppingMapping              = errors.New("invalid Hysteria2 port mapping")
	ErrHoppingInvalid              = errors.New("invalid Hysteria2 port hopping settings")
	ErrInvalid                     = errors.New("invalid engine configuration")
	ErrConflict                    = errors.New("engine revision conflict")
	ErrEngineDraftChanged          = fmt.Errorf("engine draft changed: %w", ErrConflict)
	ErrEngineTaskActive            = fmt.Errorf("engine task active: %w", ErrConflict)
	ErrEngineTargetPending         = fmt.Errorf("engine target not confirmed: %w", ErrConflict)
	ErrSingboxAdmissionPending     = fmt.Errorf("sing-box admission change not confirmed: %w", ErrConflict)
	ErrSingboxSyncPending          = fmt.Errorf("sing-box user sync not confirmed: %w", ErrConflict)
	ErrSingboxServiceInUse         = fmt.Errorf("sing-box shared service assigned: %w", ErrConflict)
	ErrSingboxWithdrawalPending    = fmt.Errorf("sing-box grant withdrawal or settlement pending: %w", ErrConflict)
	ErrForbidden                   = errors.New("engine access denied")
	ErrUnavailable                 = errors.New("engine capability unavailable")
	ErrSingboxUsersUnavailable     = fmt.Errorf("sing-box user management unavailable: %w", ErrUnavailable)
	ErrQuotaPaused                 = errors.New("all published listeners paused by quota")
	ErrConfigSharedUsers           = errors.New("engine configuration contains personal credentials")
	ErrOutboundIPModeUnavailable   = errors.New("engine outbound IP mode unavailable")
	ErrOutboundIPv6Server          = errors.New("IPv6 outbound server incompatible with IPv4-only mode")
)

const MaxServices = 32

// Service is the non-secret, structured input. Node and engine are immutable
// parents; credentials never travel in ordinary list or draft responses.
type Service struct {
	Masquerade        string  `json:"masquerade,omitempty" enum:"static,proxy" doc:"Optional HTTP/3 response for unauthenticated Hysteria2 requests. Off by default."`
	MasqueradeURL     string  `json:"masquerade_url,omitempty" maxLength:"269" doc:"Required only in proxy mode. Public HTTPS DNS origin on port 443 without user info, path, query or fragment."`
	MasqueradeTitle   string  `json:"masquerade_title,omitempty" maxLength:"80" doc:"Optional public page title in plain text."`
	MasqueradeBody    string  `json:"masquerade_body,omitempty" maxLength:"400" doc:"Optional public page body in plain text."`
	Obfs              string  `json:"obfs,omitempty" enum:"salamander" doc:"Optional Hysteria2 packet obfuscation. The Panel generates a separate per-service secret."`
	HoppingPorts      string  `json:"hopping_ports,omitempty" maxLength:"191" doc:"Hysteria2 public UDP ports. Up to 16 non-overlapping decimal ports or ranges separated by commas."`
	HopInterval       int     `json:"hop_interval,omitempty" minimum:"5" maximum:"86400" doc:"Client hopping interval in seconds. Required with hopping_ports."`
	SharedUsers       bool    `json:"shared_users,omitempty"`
	CertificateSource string  `json:"certificate_source,omitempty" enum:"panel"`
	CertificateID     string  `json:"certificate_id,omitempty"`
	Protocol          string  `json:"protocol,omitempty"`
	Method            string  `json:"method,omitempty"`
	PresetID          string  `json:"preset_id,omitempty"`
	PortOverride      *int    `json:"port_override,omitempty"`
	TargetOverride    *string `json:"target_override,omitempty"`
	SNIOverride       *string `json:"sni_override,omitempty" doc:"VLESS service SNI override. Hysteria2 and TUIC use server_name directly."`
	ID                string  `json:"id"`
	Name              string  `json:"name"`
	Enabled           bool    `json:"enabled"`
	PendingDelete     bool    `json:"pending_delete"`
	ListenHost        string  `json:"listen_host"`
	ListenPort        int     `json:"listen_port"`
	TargetHost        string  `json:"target_host"`
	TargetPort        int     `json:"target_port"`
	ServerName        string  `json:"server_name" doc:"For Hysteria2 and TUIC, a concrete DNS name covered by the selected panel certificate."`
	PublicHost        string  `json:"public_host"`
	PublicPort        int     `json:"public_port"`
}

type Draft struct {
	OutboundIPMode string    `json:"outbound_ip_mode,omitempty" enum:"ipv4_only,dual_stack" doc:"出站 IP 模式。省略表示 IPv4 + IPv6。"`
	Routing        *Routing  `json:"routing,omitempty"`
	Version        int64     `json:"version"`
	Services       []Service `json:"services"`
	UpdatedBy      string    `json:"updated_by"`
	UpdatedAt      string    `json:"updated_at"`
}

type SharedGrantCount struct {
	Confirmed       int `json:"confirmed"`
	Pending         int `json:"pending"`
	MeterPending    int `json:"meter_pending,omitempty"`
	WithdrawPending int `json:"withdraw_pending,omitempty"`
}

type Engine struct {
	SingboxAdmissionCapable bool                        `json:"singbox_admission_capable,omitempty" doc:"本次节点能力支持不重启的配额暂停"`
	QuotaSharedPaused       int                         `json:"quota_shared_paused,omitempty" doc:"节点已确认暂停的共享授权数"`
	QuotaAdmissionState     string                      `json:"quota_admission_state,omitempty" enum:"pausing,blocked,resuming,checking,cleanup_pending,meter_pending,publication_required,error" doc:"在线配额保护的执行状态"`
	QuotaAdmissionError     string                      `json:"quota_admission_error,omitempty" doc:"最近一次在线配额执行错误代码"`
	QuotaPauses             map[string]string           `json:"quota_pauses,omitempty" doc:"按已发布服务 ID 标明配额暂停原因"`
	QuotaPaused             bool                        `json:"quota_paused,omitempty" doc:"全部已启用的代理入口受限，不能直接启动"`
	QuotaSyncPending        bool                        `json:"quota_sync_pending,omitempty" doc:"入口保护变更尚未应用"`
	RecoverySlotFree        bool                        `json:"recovery_slot_available" doc:"当前面板记录可由已核对的本机托管引擎替换"`
	SharedGrants            map[string]SharedGrantCount `json:"shared_grants,omitempty" doc:"按共享服务统计当前获配身份的确认、待核对数量"`
	SharedUsersCapable      bool                        `json:"shared_users_capable"`
	SingboxUsersCapable     bool                        `json:"singbox_users_capable"`
	SingboxMetering         bool                        `json:"singbox_metering"`
	SingboxMeteringDrained  bool                        `json:"singbox_metering_drained"`
	RealmUDPCapable         bool                        `json:"realm_udp_capable"`
	CertificateCapable      bool                        `json:"certificate_capable"`
	SSInboundCapable        bool                        `json:"ss_inbound_capable"`
	SSOutboundCapable       bool                        `json:"ss_outbound_capable"`
	OutboundIPModeCapable   bool                        `json:"outbound_ip_mode_capable"`
	Hysteria2OptionsCapable bool                        `json:"hysteria2_options_capable"`
	HoppingCapable          bool                        `json:"hopping_capable"`
	Hysteria2Capable        bool                        `json:"hysteria2_capable"`
	TUICCapable             bool                        `json:"tuic_capable"`
	SOCKS5Capable           bool                        `json:"socks5_capable"`
	HTTPCapable             bool                        `json:"http_capable"`
	ReenrollmentCheck       string                      `json:"reenrollment_check" doc:"重新注册后的核对状态：pending、unsupported、failed 或 mismatch"`
	PublishedRevision       int64                       `json:"published_revision" doc:"最近发布目标的修订号；未发布时为 0"`
	PublishedDraft          *Draft                      `json:"published_draft" doc:"最近发布的非敏感配置目标；未发布时为 null，与当前草稿独立"`
	SyncErrorMessage        string                      `json:"sync_error_message"`
	LastError               string                      `json:"last_error"`
	SyncState               string                      `json:"sync_state"`
	BlockedReason           string                      `json:"blocked_reason,omitempty"`
	ActiveTaskState         string                      `json:"active_task_state" doc:"当前未完成引擎任务的真实状态；没有活动任务时为空"`
	SyncError               string                      `json:"sync_error"`
	ObservedAt              string                      `json:"observed_at"`
	ID                      string                      `json:"id"`
	NodeID                  string                      `json:"node_id"`
	Name                    string                      `json:"name"`
	Version                 string                      `json:"version"`
	Ownership               string                      `json:"ownership"`
	Status                  string                      `json:"status"`
	RunIntent               string                      `json:"run_intent"`
	DesiredRevision         int64                       `json:"desired_revision"`
	ObservedRevision        int64                       `json:"observed_revision"`
	ExternalConnectivity    string                      `json:"external_connectivity"`
	Draft                   Draft                       `json:"draft"`
}

func (e Engine) SupportsPlainProxyInbound(protocol string) bool {
	return protocol == "socks5" && e.SOCKS5Capable || protocol == "http" && e.HTTPCapable
}

type Repository interface {
	Engines(context.Context, string, string) ([]Engine, error)
	Engine(context.Context, string, string) (Engine, error)
	SaveEngineDraft(context.Context, string, string, Draft) (Draft, error)
}

type Manager struct{ repo Repository }

func New(repo Repository) *Manager { return &Manager{repo} }
func (m *Manager) List(ctx context.Context, actor, node string) ([]Engine, error) {
	return m.repo.Engines(ctx, actor, node)
}
func (m *Manager) Get(ctx context.Context, actor, id string) (Engine, error) {
	return m.repo.Engine(ctx, actor, id)
}
func (m *Manager) SaveDraft(ctx context.Context, actor, id string, d Draft) (Draft, error) {
	e, err := m.repo.Engine(ctx, actor, id)
	if err != nil {
		return Draft{}, err
	}
	if e.Ownership != "managed" || e.Status == "not_installed" || e.Version == "" {
		return Draft{}, ErrConflict
	}
	if err = ValidateDraft(e.Name, d); err != nil {
		return Draft{}, err
	}
	return m.repo.SaveEngineDraft(ctx, actor, id, d)
}

func ValidEngine(name string) bool { return name == "sing-box" || name == "xray" || name == "realm" }
func ValidHost(host string) bool {
	if a, err := netip.ParseAddr(host); err == nil {
		return a.Zone() == "" && !a.IsUnspecified() && !a.IsMulticast()
	}
	if len(host) < 1 || len(host) > 253 || strings.HasSuffix(host, ".") {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) < 1 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}

// Numeric IP spellings must parse as IPs, even when their labels would pass DNS syntax.
var numericEndpointHost = regexp.MustCompile(`(?i)^([0-9]+|0x[0-9a-f]+)(\.([0-9]+|0x[0-9a-f]+))*$`)

func validEndpointHost(host string) bool {
	if !ValidHost(host) {
		return false
	}
	if !numericEndpointHost.MatchString(host) {
		return true
	}
	_, err := netip.ParseAddr(host)
	return err == nil
}

func ValidID(id string) bool {
	if len(id) < 1 || len(id) > 64 {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}
func ValidateDraft(engine string, d Draft) error {
	if !v1.ValidOutboundIPMode(engine, d.OutboundIPMode) {
		return ErrInvalid
	}
	if d.Routing != nil {
		if engine != "sing-box" {
			return ErrInvalid
		}
		if err := d.Routing.Validate(d.Services); err != nil {
			return err
		}
	}
	if !ValidEngine(engine) || d.Version < 0 || d.Version > 1<<53-1 || len(d.Services) > MaxServices {
		return ErrInvalid
	}
	seen := map[string]bool{}
	for i, s := range d.Services {
		if (s.PresetID != "" && (!ValidID(s.PresetID) || engine == "realm")) || !ValidID(s.ID) || seen[s.ID] || len(s.Name) < 1 || len(s.Name) > 128 || strings.TrimSpace(s.Name) != s.Name || strings.IndexFunc(s.Name, unicode.IsControl) >= 0 {
			return ErrInvalid
		}
		seen[s.ID] = true
		if s.SharedUsers && !(engine == "xray" && s.Protocol == "" || engine == "sing-box" && v1.SingboxSharedServiceSupported(s.Protocol, s.Method)) {
			return ErrInvalid
		}
		if s.PortOverride != nil && (*s.PortOverride < 1 || *s.PortOverride > 65535) || s.SNIOverride != nil && (!ValidHost(*s.SNIOverride) || net.ParseIP(*s.SNIOverride) != nil) || s.PresetID == "" && (s.PortOverride != nil || s.SNIOverride != nil) {
			return ErrInvalid
		}
		if s.TargetOverride != nil {
			host, port, err := net.SplitHostPort(*s.TargetOverride)
			n, portErr := strconv.ParseUint(port, 10, 16)
			if s.Protocol != "" || s.PresetID == "" || s.SNIOverride == nil || err != nil || portErr != nil || n == 0 || !validEndpointHost(host) || net.JoinHostPort(host, port) != *s.TargetOverride {
				return ErrInvalid
			}
		}
		addr, err := netip.ParseAddr(s.ListenHost)
		if err != nil || addr.Zone() != "" || addr.Is4In6() || addr.IsMulticast() || s.ListenPort < 1 || s.ListenPort > 65535 {
			return ErrInvalid
		}
		if !v1.IsQUICInbound(s.Protocol) && (s.CertificateID != "" || s.CertificateSource != "") {
			return ErrInvalid
		}
		if v1.IsQUICInbound(s.Protocol) {
			if engine == "realm" || s.Protocol == "tuic" && engine != "sing-box" || s.CertificateSource != "panel" || !v1.ValidCertificateID(s.CertificateID) || s.SNIOverride != nil || !validEndpointHost(s.ServerName) || net.ParseIP(s.ServerName) != nil || s.Method != "" || s.TargetHost != "" || s.TargetPort != 0 {
				return ErrInvalid
			}
		} else if s.Protocol == "shadowsocks" || v1.IsPlainProxyInbound(s.Protocol) {
			if !validProxyMethod(s.Protocol, s.Method) || engine == "realm" || s.SNIOverride != nil || s.ServerName != "" || s.TargetHost != "" || s.TargetPort != 0 {
				return ErrInvalid
			}
		} else if (s.Protocol != "" && !(engine == "realm" && s.Protocol == "udp")) || s.Method != "" || !ValidHost(s.TargetHost) || s.TargetPort < 1 || s.TargetPort > 65535 {
			return ErrInvalid
		}
		if engine == "realm" {
			if s.ServerName != "" {
				return ErrInvalid
			}
			if s.ListenPort == s.TargetPort {
				target, e := netip.ParseAddr(s.TargetHost)
				if strings.EqualFold(s.TargetHost, "localhost") || (e == nil && (target == addr || addr.IsUnspecified() && target.IsLoopback())) {
					return ErrInvalid
				}
			}
		} else if s.Protocol == "" && (!ValidHost(s.ServerName) || net.ParseIP(s.ServerName) != nil) {
			return ErrInvalid
		}
		if !v1.ValidHysteria2Options(s.Protocol, s.Masquerade, s.MasqueradeTitle, s.MasqueradeBody, s.MasqueradeURL, s.Obfs) {
			return ErrHysteria2OptionsInvalid
		}
		if s.HoppingPorts != "" || s.HopInterval != 0 {
			if _, ok := v1.ParseHoppingPorts(s.HoppingPorts); !ok || s.Protocol != "hysteria2" || s.PublicHost == "" || addr.IsLoopback() || s.HopInterval < 5 || s.HopInterval > 86400 {
				return ErrHoppingInvalid
			}
		}
		if (s.PublicHost == "") != (s.PublicPort == 0) || s.PublicHost != "" && (!ValidHost(s.PublicHost) || s.PublicPort < 1 || s.PublicPort > 65535) {
			return ErrInvalid
		}
		for _, other := range d.Services[:i] {
			if v1.InboundNetwork(s.Protocol) == "udp" && v1.InboundNetwork(other.Protocol) == "udp" && s.PublicPort != 0 && strings.EqualFold(s.PublicHost, other.PublicHost) && v1.PortSetsOverlap(s.PublicPort, s.HoppingPorts, other.PublicPort, other.HoppingPorts) {
				return ErrConflict
			}
			if v1.InboundNetwork(s.Protocol) == v1.InboundNetwork(other.Protocol) && PortsConflict(s.ListenHost, s.ListenPort, other.ListenHost, other.ListenPort) {
				return ErrConflict
			}
		}
	}
	return nil
}

// Conservatively reserves dual-stack wildcard binds. Disabled and pending-delete
// services retain their reservation until a confirmed application releases it.
func PortsConflict(a string, ap int, b string, bp int) bool {
	if ap != bp {
		return false
	}
	x, ex := netip.ParseAddr(a)
	y, ey := netip.ParseAddr(b)
	if ex != nil || ey != nil {
		return true
	}
	x = x.Unmap()
	y = y.Unmap()
	if x == y {
		return true
	}
	if x == netip.IPv6Unspecified() || y == netip.IPv6Unspecified() {
		return true
	}
	return x.Is4() == y.Is4() && (x.IsUnspecified() || y.IsUnspecified())
}

type Action struct {
	ImpactSnapshot   string `json:"impact_snapshot,omitempty" doc:"Required for engine.apply. Confirm the current relay impact review before submitting."`
	SingboxMetering  *bool  `json:"singbox_metering,omitempty" doc:"仅管理员安装或发布 sing-box 时使用，省略时沿用已观察设置"`
	IncludeConfig    bool   `json:"include_config,omitempty" doc:"仅 engine.inspect 使用，读取节点原生配置并脱敏。含个人凭据入口的引擎仅支持状态检查。"`
	RecoveryCheck    bool   `json:"recovery_check,omitempty" doc:"数据库恢复或节点重新注册后的 engine.inspect 使用，核对节点当前受管状态"`
	DeleteServices   bool   `json:"delete_services,omitempty" doc:"仅卸载时使用；成功后删除全部关联服务及凭证，默认保留"`
	RestorePrevious  bool   `json:"restore_previous"`
	RotateServiceID  string `json:"rotate_service_id"`
	Operation        string `json:"operation"`
	Version          string `json:"version"`
	DraftVersion     int64  `json:"draft_version"`
	IdempotencyKey   string `json:"idempotency_key"`
	Confirm          bool   `json:"confirm"`
	AllowUnreachable bool   `json:"allow_unreachable"`
}

type NodeGrant struct {
	Grant
	NodeID   string `json:"node_id"`
	NodeName string `json:"node_name"`
	Username string `json:"username"`
	Role     string `json:"role"`
}

type Grant struct {
	UserID    string `json:"user_id"`
	CanManage bool   `json:"can_manage"`
	CanExport bool   `json:"can_export"`
}

type Connection struct {
	HoppingURL           string   `json:"hopping_url,omitempty"`
	HoppingPorts         string   `json:"-"`
	HopInterval          int      `json:"-"`
	Listen               Endpoint `json:"-"`
	ServiceID            string   `json:"service_id"`
	Name                 string   `json:"name"`
	URL                  string   `json:"url"`
	Revision             int64    `json:"revision"`
	RuntimeStatus        string   `json:"runtime_status"`
	ExternalConnectivity string   `json:"external_connectivity"`
}

// EngineConfiguration is a node-read result, separate from published drafts.
type EngineConfigurationResult struct {
	TaskID        string                  `json:"task_id"`
	State         string                  `json:"state"`
	CapturedAt    string                  `json:"captured_at"`
	RuntimeStatus string                  `json:"runtime_status"`
	ErrorCode     string                  `json:"error_code"`
	Configuration *v1.EngineConfiguration `json:"configuration"`
}
