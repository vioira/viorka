package proxy

import (
	"encoding/hex"
	"errors"
	"net"
	"strconv"
	"strings"
	"unicode"

	v1 "github.com/vioira/viorka/protocol/v1"
)

var ErrShadowsocksInboundUnavailable = errors.New("agent lacks Shadowsocks inbound capability")
var ErrPlainProxyInboundUnavailable = errors.New("agent lacks required plain proxy inbound capability")
var ErrQUICUnavailable = errors.New("node lacks required UDP inbound capability")
var ErrPresetUnsupported = errors.New("protocol preset cannot be referenced by this engine")

// PresetConfig contains reusable, non-secret configuration, never node credentials.
type PresetConfig struct {
	Name               string   `json:"name"`
	Protocol           string   `json:"protocol" enum:"vless,shadowsocks,hysteria2,tuic,socks5,http"`
	Method             string   `json:"method,omitempty" doc:"Shadowsocks encryption method. Required for Shadowsocks presets only."`
	Port               int      `json:"port" minimum:"1" maximum:"65535"`
	Transport          string   `json:"transport"`
	Security           string   `json:"security"`
	Site               string   `json:"site"`
	Target             string   `json:"target" doc:"External REALITY host and decimal port. Use a DNS hostname, full dotted-decimal IPv4, or bracketed IPv6."`
	ShortIDs           []string `json:"short_ids"`
	Fingerprint        string   `json:"fingerprint"`
	Certificate        string   `json:"certificate"`
	CertificateID      string   `json:"certificate_id,omitempty" doc:"Optional panel certificate binding for Hysteria2 and TUIC. Without a binding, each service selects a granted certificate."`
	CertificateDomains []string `json:"certificate_domains,omitempty" readOnly:"true" doc:"Server-derived DNS scope of the bound certificate. A replacement cannot expand it."`
	ServerName         string   `json:"server_name" doc:"DNS hostname for external REALITY targets. QUIC presets leave this empty, as their SNI belongs to each service."`
	CDNHost            string   `json:"cdn_host"`
	Path               string   `json:"path"`
}
type Preset struct {
	ID              string            `json:"id"`
	Config          PresetConfig      `json:"config"`
	CreatedAt       string            `json:"created_at"`
	Referenceable   bool              `json:"referenceable"`
	ReferenceIssues map[string]string `json:"reference_issues"`
}

func validProxyMethod(protocol, method string) bool {
	if protocol == "shadowsocks" {
		return v1.ShadowsocksKeySize(method) >= 0
	}
	return method == ""
}

func ValidatePreset(p PresetConfig) error {
	if len(p.Name) < 1 || len(p.Name) > 128 || strings.TrimSpace(p.Name) != p.Name || strings.IndexFunc(p.Name, unicode.IsControl) >= 0 || p.Port < 1 || p.Port > 65535 {
		return ErrInvalid
	}
	if p.ServerName != "" && (!validEndpointHost(p.ServerName) || net.ParseIP(p.ServerName) != nil) {
		return ErrInvalid
	}
	if v1.IsQUICInbound(p.Protocol) {
		if p.Transport != "quic" || p.Security != "tls" || p.ServerName != "" || p.CertificateID != "" && !v1.ValidCertificateID(p.CertificateID) || p.Method != "" || p.Site != "" || p.Target != "" || len(p.ShortIDs) != 0 || p.Fingerprint != "" || p.Certificate != "" || p.CDNHost != "" || p.Path != "" {
			return ErrInvalid
		}
		return nil
	}
	if p.CertificateID != "" || len(p.CertificateDomains) != 0 {
		return ErrInvalid
	}
	if p.Protocol == "shadowsocks" || v1.IsPlainProxyInbound(p.Protocol) {
		if !validProxyMethod(p.Protocol, p.Method) || p.Transport != "tcp" || p.Security != "" || p.Site != "" || p.Target != "" || len(p.ShortIDs) != 0 || p.Fingerprint != "" || p.Certificate != "" || p.ServerName != "" || p.CDNHost != "" || p.Path != "" {
			return ErrInvalid
		}
		return nil
	}
	if p.Protocol != "vless" || p.Method != "" {
		return ErrInvalid
	}
	if p.Transport != "xhttp" && p.Transport != "tcp" && p.Transport != "ws" {
		return ErrInvalid
	}
	if p.Security != "reality" && p.Security != "tls" {
		return ErrInvalid
	}
	if p.Transport == "tcp" && p.Security != "reality" || p.Transport == "ws" && p.Security != "tls" {
		return ErrInvalid
	}
	switch p.Fingerprint {
	case "chrome", "firefox", "safari", "edge", "randomized":
	default:
		return ErrInvalid
	}
	if p.Security == "reality" {
		if p.Site != "local" && p.Site != "external" || p.Certificate != "" || p.CDNHost != "" {
			return ErrInvalid
		}
		if p.Site == "external" {
			host, port, err := net.SplitHostPort(p.Target)
			n, e := strconv.ParseUint(port, 10, 16)
			if err != nil || e != nil || !validEndpointHost(host) || strings.HasPrefix(p.Target, "[") && !strings.Contains(host, ":") || n == 0 || p.ServerName == "" {
				return ErrInvalid
			}
		} else if p.Target != "" {
			return ErrInvalid
		}
		if len(p.ShortIDs) > 8 {
			return ErrInvalid
		}
		seen := map[string]bool{}
		for _, id := range p.ShortIDs {
			b, e := hex.DecodeString(id)
			if e != nil || len(b) < 1 || len(b) > 8 || seen[strings.ToLower(id)] {
				return ErrInvalid
			}
			seen[strings.ToLower(id)] = true
		}
	} else {
		if p.Site != "" || p.Target != "" || len(p.ShortIDs) != 0 {
			return ErrInvalid
		}
		if p.Certificate != "letsencrypt" && p.Certificate != "self_signed" {
			return ErrInvalid
		}
		if p.CDNHost != "" && (!validEndpointHost(p.CDNHost) || net.ParseIP(p.CDNHost) != nil) || p.Certificate == "self_signed" && p.CDNHost == "" {
			return ErrInvalid
		}
	}
	if p.Transport == "tcp" {
		if p.Path != "" {
			return ErrInvalid
		}
	} else if len(p.Path) < 1 || len(p.Path) > 256 || !strings.HasPrefix(p.Path, "/") || strings.ContainsAny(p.Path, "?#") || strings.IndexFunc(p.Path, unicode.IsSpace) >= 0 || strings.IndexFunc(p.Path, unicode.IsControl) >= 0 {
		return ErrInvalid
	}
	return nil
}

// PresetReferenceIssue describes the current Panel execution adapter, not just
// the upstream engine's theoretical capabilities. Empty means referenceable.
func PresetReferenceIssue(engine string, p PresetConfig) string {
	if engine == "realm" {
		return "Realm 转发规则不能引用入站协议配置"
	}
	if engine != "sing-box" && engine != "xray" {
		return "当前引擎尚未接入协议配置"
	}
	if ValidatePreset(p) != nil {
		return "协议配置参数无效，请重新创建配置"
	}
	if p.Protocol == "tuic" && engine != "sing-box" {
		return "TUIC v5 仅支持 sing-box 引擎"
	}
	if p.Protocol == "shadowsocks" || v1.IsQUICInbound(p.Protocol) || v1.IsPlainProxyInbound(p.Protocol) {
		return ""
	}
	if p.Transport == "xhttp" && engine == "sing-box" {
		return "sing-box 不支持 XHTTP 传输"
	}
	if p.Transport == "xhttp" {
		return "当前节点执行链路尚未接入 XHTTP 传输"
	}
	if p.Transport == "ws" {
		return "当前节点执行链路尚未接入 WebSocket 传输"
	}
	if p.Security != "reality" {
		return "当前节点执行链路尚未接入 TLS 证书配置"
	}
	if p.Site != "external" {
		return "当前节点执行链路仅支持外部 REALITY 握手目标"
	}
	if p.Fingerprint != "chrome" {
		return "当前连接导出仅支持 Chrome 指纹"
	}
	if len(p.ShortIDs) == 0 {
		return "协议配置缺少 Short ID，请重新创建配置"
	}
	return ""
}
func PresetReferenceIssues(p PresetConfig) map[string]string {
	return map[string]string{
		"sing-box": PresetReferenceIssue("sing-box", p),
		"xray":     PresetReferenceIssue("xray", p),
		"realm":    PresetReferenceIssue("realm", p),
	}
}
func PresetReferenceable(p PresetConfig) bool {
	return PresetReferenceIssue("sing-box", p) == "" || PresetReferenceIssue("xray", p) == ""
}

// ResolvePreset applies inheritance without inferring overrides from equal values.
func ResolvePreset(service Service, c PresetConfig) Service {
	service.Protocol, service.Method = "", ""
	if c.Protocol != "vless" {
		service.Protocol, service.Method = c.Protocol, c.Method
	}
	service.ListenPort = c.Port
	if service.PortOverride != nil {
		service.ListenPort = *service.PortOverride
	}
	if v1.IsQUICInbound(c.Protocol) {
		// A QUIC service owns its concrete SNI, even when the certificate is shared.
		if c.CertificateID != "" {
			service.CertificateID = c.CertificateID
		}
	} else {
		service.ServerName = c.ServerName
		if service.SNIOverride != nil {
			service.ServerName = *service.SNIOverride
		}
	}
	target := c.Target
	if service.TargetOverride != nil {
		target = *service.TargetOverride
	}
	host, port, _ := net.SplitHostPort(target)
	service.TargetHost = host
	service.TargetPort, _ = strconv.Atoi(port)
	return service
}

type PresetEdit struct {
	Config       PresetConfig `json:"config"`
	BaseDigest   string       `json:"base_digest"`
	Confirmation string       `json:"confirmation"`
}
type PresetDetail struct {
	Preset
	Digest string `json:"digest"`
}
type PresetImpact struct {
	EngineID       string                `json:"engine_id"`
	NodeID         string                `json:"node_id"`
	NodeName       string                `json:"node_name"`
	NodeState      string                `json:"node_state"`
	Engine         string                `json:"engine"`
	RunIntent      string                `json:"run_intent"`
	Services       []PresetServiceImpact `json:"services"`
	SharedServices []string              `json:"shared_services"`
	Changed        bool                  `json:"changed"`
	DraftOnly      bool                  `json:"draft_only"`
	Issue          string                `json:"issue"`
	BlocksSave     bool                  `json:"blocks_save"`
}
type PresetServiceImpact struct {
	TargetOverridden bool   `json:"target_overridden"`
	BeforeTarget     string `json:"before_target"`
	AfterTarget      string `json:"after_target"`
	ID               string `json:"id"`
	Name             string `json:"name"`
	PortOverridden   bool   `json:"port_overridden"`
	SNIOverridden    bool   `json:"sni_overridden"`
	BeforePort       int    `json:"before_port"`
	AfterPort        int    `json:"after_port"`
	BeforeSNI        string `json:"before_sni"`
	AfterSNI         string `json:"after_sni"`
}
type PresetPreview struct {
	Before       PresetConfig   `json:"before"`
	Config       PresetConfig   `json:"config"`
	Confirmation string         `json:"confirmation"`
	Impacts      []PresetImpact `json:"impacts"`
}

var ErrPresetStale = errors.New("protocol preset preview is stale")
var ErrPresetInUse = errors.New("protocol preset is referenced")
var ErrPresetBlocked = errors.New("preset update failed validation")
var ErrPresetLimit = errors.New("too many referenced engines for one update")
