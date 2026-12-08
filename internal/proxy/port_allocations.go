package proxy

import (
	v1 "github.com/vioira/viorka/protocol/v1"
	"net/netip"
	"strings"
	"unicode"
)

type PortMapping struct {
	PublicHost   string `json:"public_host"`
	PublicPort   int    `json:"public_port" minimum:"1" maximum:"65535"`
	PrivateHost  string `json:"private_host"`
	PrivatePort  int    `json:"private_port" minimum:"1" maximum:"65535"`
	Transport    string `json:"transport" enum:"tcp,udp"`
	Owner        string `json:"owner" enum:"provider,node,manual"`
	State        string `json:"state" enum:"assigned,active,inactive"`
	ProviderName string `json:"provider_name,omitempty" maxLength:"128"`
	Note         string `json:"note,omitempty" maxLength:"512"`
}
type PortAllocation struct {
	PortMapping
	ID string `json:"id"`
}
type PortAllocationPage struct {
	Items      []PortAllocation `json:"items"`
	NextCursor string           `json:"next_cursor"`
}
type PortMappingRange struct {
	PortMapping
	Count int `json:"count" minimum:"1" maximum:"256"`
}

func (m *PortMapping) Normalize(count int) error {
	if count < 1 || count > 256 || m.PrivatePort < 1 || m.PrivatePort > 65536-count || m.PublicPort < 1 || m.PublicPort > 65536-count ||
		(m.Transport != "tcp" && m.Transport != "udp") || (m.Owner != "provider" && m.Owner != "node" && m.Owner != "manual") ||
		(m.State != "assigned" && m.State != "active" && m.State != "inactive") ||
		len(m.ProviderName) > 128 || len(m.Note) > 512 || strings.IndexFunc(m.ProviderName, unicode.IsControl) >= 0 || strings.IndexFunc(m.Note, unicode.IsControl) >= 0 {
		return ErrInvalid
	}
	if !validEndpointHost(m.PublicHost) {
		return ErrInvalid
	}
	if ip, err := netip.ParseAddr(m.PublicHost); err == nil {
		ip = ip.Unmap()
		if !v1.PublicAddress(ip.String(), ip.Is4()) {
			return ErrInvalid
		}
		m.PublicHost = ip.String()
	} else {
		m.PublicHost = strings.ToLower(m.PublicHost)
	}
	ip, err := netip.ParseAddr(m.PrivateHost)
	ip = ip.Unmap()
	if err != nil || ip.Zone() != "" || ip.IsUnspecified() || ip.IsMulticast() {
		return ErrInvalid
	}
	m.PrivateHost = ip.String()
	return nil
}
