package config

import (
	"encoding/hex"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/vioira/viorka/internal/settings"
)

type Config struct {
	GitHubToken                                                                         string
	GitHubAPIProxy                                                                      *url.URL
	CertificatesDir, CertificateScanToken                                               string
	RelayProbeSource, RelayProbeAuthFile                                                string
	ProxyTerminatesTLS                                                                  bool
	WebDir                                                                              string
	DatabaseDriver, DatabaseURL, DatabaseReadURL                                        string
	IPInfoFallback                                                                      bool
	IPInfoToken                                                                         string
	GeoIPDatabase                                                                       string
	TelemetryV3                                                                         bool
	BackupV2                                                                            bool
	ListenAddr, DatabasePath, Origin, AdminUsername, AdminPasswordFile, TLSCert, TLSKey string
	AllowedOrigins                                                                      []string
	TrustedProxies                                                                      []netip.Prefix
}

func FromEnv() (Config, error) {
	values, err := readEnvFile()
	if err != nil {
		return Config{}, err
	}
	get := func(key string) string {
		if v, ok := os.LookupEnv(key); ok {
			return v
		}
		return values[key]
	}
	c := Config{GeoIPDatabase: get("VIORKA_GEOIP_DATABASE"), ListenAddr: get("VIORKA_LISTEN"), DatabasePath: get("VIORKA_DATABASE"), Origin: get("VIORKA_ORIGIN"), AdminUsername: get("VIORKA_ADMIN_USERNAME"), AdminPasswordFile: get("VIORKA_ADMIN_PASSWORD_FILE"), TLSCert: get("VIORKA_TLS_CERT"), TLSKey: get("VIORKA_TLS_KEY")}
	c.CertificatesDir = get("VIORKA_CERTIFICATES_DIR")
	if c.CertificatesDir != "" {
		info, err := os.Lstat(c.CertificatesDir)
		if !filepath.IsAbs(c.CertificatesDir) || filepath.Clean(c.CertificatesDir) != c.CertificatesDir || err != nil || !info.IsDir() {
			return c, fmt.Errorf("VIORKA_CERTIFICATES_DIR must be a clean absolute path to a non-symlink directory")
		}
	}
	c.CertificateScanToken = get("VIORKA_CERTIFICATE_SCAN_TOKEN")
	if c.CertificateScanToken != "" {
		if _, err := hex.DecodeString(c.CertificateScanToken); err != nil || len(c.CertificateScanToken) != 64 || c.CertificatesDir == "" {
			return c, fmt.Errorf("VIORKA_CERTIFICATE_SCAN_TOKEN requires 64 hexadecimal characters and VIORKA_CERTIFICATES_DIR")
		}
	}
	c.RelayProbeSource = get("VIORKA_RELAY_PROBE_SOURCE")
	c.RelayProbeAuthFile = get("VIORKA_RELAY_PROBE_AUTH_FILE")
	c.WebDir = get("VIORKA_WEB_DIR")
	if c.WebDir == "" {
		c.WebDir = "web/dist"
	}
	switch get("VIORKA_BACKUP_FORMAT") {
	case "", "v3":
	case "v2":
		c.BackupV2 = true
	default:
		return c, fmt.Errorf("VIORKA_BACKUP_FORMAT must be v2 or v3")
	}
	c.DatabaseDriver = get("VIORKA_DATABASE_DRIVER")
	c.DatabaseURL = get("VIORKA_DATABASE_URL")
	c.DatabaseReadURL = get("VIORKA_DATABASE_READ_URL")
	if c.DatabaseDriver == "" {
		c.DatabaseDriver = "sqlite"
	}
	switch c.DatabaseDriver {
	case "sqlite":
		if c.DatabaseURL != "" || c.DatabaseReadURL != "" {
			return c, fmt.Errorf("PostgreSQL connection URLs require VIORKA_DATABASE_DRIVER=postgres")
		}
	case "postgres":
		for key, raw := range map[string]string{"VIORKA_DATABASE_URL": c.DatabaseURL, "VIORKA_DATABASE_READ_URL": c.DatabaseReadURL} {
			if key == "VIORKA_DATABASE_READ_URL" && raw == "" {
				continue
			}
			u, e := url.Parse(raw)
			if e != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.Hostname() == "" || u.Path == "" || u.Path == "/" || u.Fragment != "" {
				return c, fmt.Errorf("%s must be a PostgreSQL URL with a host and database name", key)
			}
		}
	default:
		return c, fmt.Errorf("VIORKA_DATABASE_DRIVER must be sqlite or postgres")
	}
	c.GitHubToken = strings.TrimSpace(get("VIORKA_GITHUB_TOKEN"))
	if strings.ContainsAny(c.GitHubToken, "\r\n") {
		return c, fmt.Errorf("invalid VIORKA_GITHUB_TOKEN")
	}
	if raw := get("VIORKA_GITHUB_API_PROXY"); raw != "" {
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.Path != "" && u.Path != "/" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
			return c, fmt.Errorf("VIORKA_GITHUB_API_PROXY must be an HTTP(S) forward proxy address")
		}
		c.GitHubAPIProxy = u
	}
	c.IPInfoToken = strings.TrimSpace(get("VIORKA_IPINFO_TOKEN"))
	switch get("VIORKA_IPINFO_FALLBACK") {
	case "", "false":
	case "true":
		c.IPInfoFallback = true
	default:
		return c, fmt.Errorf("VIORKA_IPINFO_FALLBACK must be true or false")
	}
	if raw := strings.TrimSpace(get("VIORKA_TRUSTED_PROXIES")); raw != "" {
		entries := strings.Split(raw, ",")
		if len(entries) > 32 {
			return c, fmt.Errorf("VIORKA_TRUSTED_PROXIES supports at most 32 CIDRs")
		}
		for _, entry := range entries {
			prefix, e := netip.ParsePrefix(strings.TrimSpace(entry))
			if e != nil || prefix.Bits() == 0 {
				return c, fmt.Errorf("VIORKA_TRUSTED_PROXIES requires explicit proxy CIDRs, not a default route")
			}
			c.TrustedProxies = append(c.TrustedProxies, prefix.Masked())
		}
	}
	switch get("VIORKA_TELEMETRY_V3") {
	case "false":
	case "", "true":
		c.TelemetryV3 = true
	default:
		return c, fmt.Errorf("VIORKA_TELEMETRY_V3 must be true or false")
	}
	if c.ListenAddr == "" {
		c.ListenAddr = "127.0.0.1:8080"
	}
	host, _, err := net.SplitHostPort(c.ListenAddr)
	if err != nil {
		return c, fmt.Errorf("VIORKA_LISTEN: %w", err)
	}
	if c.DatabasePath == "" {
		c.DatabasePath = "data/viorka.db"
	}
	if c.Origin == "" {
		c.Origin = "http://127.0.0.1:8080"
	}
	origin, ok := settings.NormalizeOrigin(c.Origin)
	if !ok {
		return c, fmt.Errorf("VIORKA_ORIGIN must be an exact HTTPS origin or loopback HTTP origin with port 1–65535")
	}
	c.Origin = origin
	secure := strings.HasPrefix(origin, "https://")
	switch get("VIORKA_PROXY_TERMINATES_TLS") {
	case "", "false":
	case "true":
		c.ProxyTerminatesTLS = true
		if !secure || c.TLSCert != "" || c.TLSKey != "" {
			return c, fmt.Errorf("VIORKA_PROXY_TERMINATES_TLS requires HTTPS VIORKA_ORIGIN and empty VIORKA_TLS_CERT and VIORKA_TLS_KEY")
		}
	default:
		return c, fmt.Errorf("VIORKA_PROXY_TERMINATES_TLS must be true or false")
	}
	loopback := net.ParseIP(host) != nil && net.ParseIP(host).IsLoopback()
	if !loopback && !c.ProxyTerminatesTLS && (c.TLSCert == "" || !secure) {
		return c, fmt.Errorf("public listener requires TLS and HTTPS VIORKA_ORIGIN")
	}
	if (c.TLSCert == "") != (c.TLSKey == "") {
		return c, fmt.Errorf("TLS certificate and key must be configured together")
	}
	if c.AdminUsername == "" {
		c.AdminUsername = "admin"
	}
	if len(c.AdminUsername) > 64 || strings.TrimSpace(c.AdminUsername) == "" {
		return c, fmt.Errorf("invalid bootstrap username")
	}
	rawOrigins := strings.TrimSpace(get("VIORKA_ALLOWED_ORIGINS"))
	if rawOrigins != "" {
		entries := strings.Split(rawOrigins, ",")
		if len(entries) > 32 {
			return c, fmt.Errorf("VIORKA_ALLOWED_ORIGINS supports at most 32 origins")
		}
		seen := make(map[string]bool)
		for _, entry := range entries {
			origin := strings.TrimSpace(entry)
			u, err := url.Parse(origin)
			if err != nil || len(origin) > 2048 || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery || strings.ContainsAny(origin, "*#") || (u.Scheme != "http" && u.Scheme != "https") {
				return c, fmt.Errorf("VIORKA_ALLOWED_ORIGINS must contain exact HTTP(S) origins")
			}
			ip := net.ParseIP(u.Hostname())
			if u.Scheme == "http" && u.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback()) {
				return c, fmt.Errorf("VIORKA_ALLOWED_ORIGINS HTTP origins must be loopback")
			}
			if !seen[origin] {
				c.AllowedOrigins = append(c.AllowedOrigins, origin)
				seen[origin] = true
			}
		}
	}
	return c, nil
}
