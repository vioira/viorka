package subscription

import (
	"regexp"
	"strings"
	"unicode"

	v1 "github.com/vioira/viorka/protocol/v1"
)

const MinSingBoxHybridClientVersion = "1.14.5"

var (
	xrayRealityMinClientDefault, _ = v1.ParseReleaseVersion("26.7.11")
	xrayRealityHybridKeyShare, _   = v1.ParseReleaseVersion("26.9.8")
	singBoxHybridClientVersion, _  = v1.ParseReleaseVersion(MinSingBoxHybridClientVersion)
	// Match the core version in both sing-box/1.14.5 and SFA (sing-box 1.14.5; ...).
	singBoxCoreVersion = regexp.MustCompile(`(?i)(?:^|[\s(;])sing-box[/ ](v?[0-9][0-9a-z.+-]*)(?:$|[\s;)])`)
)

// Compatible reports format compatibility independently of a particular client version.
func Compatible(format string, n ClientNode) bool {
	if n.Protocol != "vless" {
		// Native INI policy lists have unquoted, comma-delimited fields.
		if format == Surge || format == QuantumultX {
			for _, field := range []string{n.Username, n.Password, n.UUID} {
				if strings.TrimSpace(field) != field || strings.ContainsAny(field, ",#;\"\\") || strings.IndexFunc(field, unicode.IsControl) >= 0 {
					return false
				}
			}
		}
		switch n.Protocol {
		case "shadowsocks":
			if n.usesShadowsocksIdentityHeader() {
				return format == SingBox || format == Mihomo || format == Generic
			}
			if n.Method == "2022-blake3-chacha20-poly1305" {
				return !n.SharedUsers && (format == Mihomo || format == SingBox || format == Generic)
			}
			return true
		case "http", "socks5":
			return true
		case "hysteria2":
			return format != QuantumultX
		case "tuic":
			return format != Loon && format != QuantumultX
		default:
			return false
		}
	}
	if n.Engine != "xray" || (format != Mihomo && format != SingBox) {
		return true
	}
	version, err := v1.ParseReleaseVersion(n.EngineVersion)
	if err != nil {
		return false
	}
	// Xray 26.7.11 added an implicit REALITY client version floor. Since
	// 26.9.8 the default floor is gone and Mihomo needs the hybrid key share.
	return format != Mihomo || version.Compare(xrayRealityMinClientDefault) < 0 || version.Compare(xrayRealityHybridKeyShare) >= 0
}

func requiresHybridKeyShare(n ClientNode) bool {
	if n.Protocol != "vless" || n.Engine != "xray" {
		return false
	}
	version, err := v1.ParseReleaseVersion(n.EngineVersion)
	return err != nil || version.Compare(xrayRealityHybridKeyShare) >= 0
}

func (n ClientNode) SingBoxMinVersion() string {
	if requiresHybridKeyShare(n) && Compatible(SingBox, n) {
		return MinSingBoxHybridClientVersion
	}
	return ""
}

type ExportClient struct {
	format                string
	singBoxHybridKeyShare bool
}

func NewExportClient(format string, request TemplateRequest) ExportClient {
	client := ExportClient{format: format}
	if format != SingBox {
		return client
	}
	version := request.Params["client_version"]
	if match := singBoxCoreVersion.FindStringSubmatch(request.UserAgent); match != nil {
		version = match[1]
	}
	parsed, err := v1.ParseReleaseVersion(version)
	client.singBoxHybridKeyShare = err == nil && parsed.Compare(singBoxHybridClientVersion) >= 0
	return client
}

func (c ExportClient) Compatible(n ClientNode) bool {
	return Compatible(c.format, n) && (c.format != SingBox || c.singBoxHybridKeyShare || !requiresHybridKeyShare(n))
}

// NeedsNewerSingBox reports when only the client's negotiated version excludes a node.
func (c ExportClient) NeedsNewerSingBox(n ClientNode) bool {
	return c.format == SingBox && !c.singBoxHybridKeyShare && n.SingBoxMinVersion() != ""
}
