package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnvironmentFile(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, key := range []string{"VIORKA_ENV_FILE", "VIORKA_WEB_DIR", "VIORKA_LISTEN", "VIORKA_DATABASE", "VIORKA_BACKUP_FORMAT", "VIORKA_ORIGIN", "VIORKA_ALLOWED_ORIGINS", "VIORKA_ADMIN_USERNAME", "VIORKA_ADMIN_PASSWORD_FILE", "VIORKA_TLS_CERT", "VIORKA_TLS_KEY", "VIORKA_TELEMETRY_V3", "VIORKA_GEOIP_DATABASE", "VIORKA_IPINFO_FALLBACK", "VIORKA_IPINFO_TOKEN", "VIORKA_GITHUB_TOKEN", "VIORKA_GITHUB_API_PROXY"} {
		old, ok := os.LookupEnv(key)
		os.Unsetenv(key)
		t.Cleanup(func() {
			if ok {
				os.Setenv(key, old)
			} else {
				os.Unsetenv(key)
			}
		})
	}
	cfg, err := FromEnv()
	if err != nil || cfg.WebDir != "web/dist" || cfg.Origin != "http://127.0.0.1:8080" || cfg.AdminUsername != "admin" || cfg.GeoIPDatabase != "" || cfg.IPInfoFallback || cfg.IPInfoToken != "" {
		t.Fatalf("defaults: %+v %v", cfg, err)
	}
	if err := os.WriteFile(".env", []byte("# config\nVIORKA_ORIGIN='https://localhost:5173'\nVIORKA_ADMIN_USERNAME=owner\nVIORKA_GITHUB_TOKEN=fixture\nVIORKA_GITHUB_API_PROXY=http://proxy.example:8080\nVIORKA_DATABASE=\"data/my panel.db\"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err = FromEnv()
	if err != nil || cfg.GitHubToken != "fixture" || cfg.GitHubAPIProxy == nil || cfg.GitHubAPIProxy.Host != "proxy.example:8080" {
		t.Fatal("GitHub release settings did not load from .env")
	}
	if err != nil || cfg.AdminUsername != "owner" || cfg.DatabasePath != "data/my panel.db" || cfg.Origin != "https://localhost:5173" {
		t.Fatalf("file: %+v %v", cfg, err)
	}
	t.Setenv("VIORKA_WEB_DIR", "/srv/web")
	t.Setenv("VIORKA_GEOIP_DATABASE", "/data/GeoLite2-City.mmdb")
	t.Setenv("VIORKA_ADMIN_USERNAME", "override")
	cfg, err = FromEnv()
	if err != nil || cfg.WebDir != "/srv/web" || cfg.AdminUsername != "override" || cfg.GeoIPDatabase != "/data/GeoLite2-City.mmdb" {
		t.Fatalf("override: %+v %v", cfg, err)
	}
	t.Setenv("VIORKA_IPINFO_TOKEN", " test-token ")
	for _, test := range []struct {
		raw            string
		enabled, valid bool
	}{
		{"", false, true}, {"false", false, true}, {"true", true, true}, {"1", false, false},
	} {
		t.Setenv("VIORKA_IPINFO_FALLBACK", test.raw)
		cfg, err = FromEnv()
		if (err == nil) != test.valid || cfg.IPInfoFallback != test.enabled || cfg.IPInfoToken != "test-token" {
			t.Fatalf("IPinfo configuration %q: enabled=%v err=%v", test.raw, cfg.IPInfoFallback, err)
		}
	}
	t.Setenv("VIORKA_IPINFO_FALLBACK", "false")
	t.Setenv("VIORKA_ADMIN_USERNAME", "")
	cfg, err = FromEnv()
	if err != nil || cfg.AdminUsername != "admin" {
		t.Fatalf("explicit empty: %+v %v", cfg, err)
	}
	t.Setenv("VIORKA_ENV_FILE", filepath.Join(t.TempDir(), "missing"))
	if _, err = FromEnv(); err == nil {
		t.Fatal("explicit missing file accepted")
	}
	t.Setenv("VIORKA_ENV_FILE", ".env")
	os.WriteFile(".env", []byte("SECRET='must-not-leak\n"), 0600)
	if _, err = FromEnv(); err == nil || strings.Contains(err.Error(), "must-not-leak") {
		t.Fatalf("invalid input: %v", err)
	}
}

func TestPublicOriginNormalization(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("VIORKA_ENV_FILE", "")
	t.Setenv("VIORKA_LISTEN", "127.0.0.1:8080")
	for _, key := range []string{"VIORKA_TLS_CERT", "VIORKA_TLS_KEY", "VIORKA_PROXY_TERMINATES_TLS", "VIORKA_ALLOWED_ORIGINS"} {
		t.Setenv(key, "")
	}
	for _, tc := range [][2]string{
		{"https://面板.测试.:443", "https://xn--msvw97h.xn--0zwm56d"},
		{"https://[2001:db8::1]:65535", "https://[2001:db8::1]:65535"},
		{"http://localhost.:80", "http://localhost"},
		{"http://[::1]:8080", "http://[::1]:8080"},
		{"http://example.com", ""},
		{"https://panel.test:0", ""},
		{"https://panel.test:65536", ""},
		{"https://panel.test?", ""},
		{"https://panel.test#", ""},
	} {
		t.Setenv("VIORKA_ORIGIN", tc[0])
		config, err := FromEnv()
		if (err == nil) != (tc[1] != "") || err == nil && config.Origin != tc[1] {
			t.Errorf("VIORKA_ORIGIN %q: got %q, %v", tc[0], config.Origin, err)
		}
	}
}

func TestAllowedOrigins(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("VIORKA_ENV_FILE", "")
	t.Setenv("VIORKA_LISTEN", "127.0.0.1:8080")
	t.Setenv("VIORKA_ORIGIN", "https://panel.example.com")
	t.Setenv("VIORKA_TLS_CERT", "")
	t.Setenv("VIORKA_TLS_KEY", "")
	for _, value := range []string{"*", "null", "https://*.example.com", "https://example.com/", "https://example.com?", "https://example.com#", "https://user@example.com", "http://example.com", "https://example.com,", strings.Repeat("https://example.com,", 32) + "https://example.com"} {
		t.Setenv("VIORKA_ALLOWED_ORIGINS", value)
		if _, err := FromEnv(); err == nil {
			t.Errorf("accepted %q", value)
		}
	}
	t.Setenv("VIORKA_ALLOWED_ORIGINS", " https://console.example.com, http://localhost:5173,https://console.example.com ")
	c, err := FromEnv()
	if err != nil || len(c.AllowedOrigins) != 2 {
		t.Fatalf("%+v %v", c, err)
	}
	t.Setenv("VIORKA_ALLOWED_ORIGINS", "")
	c, err = FromEnv()
	if err != nil || len(c.AllowedOrigins) != 0 {
		t.Fatalf("empty: %+v %v", c, err)
	}
}

func TestTelemetryStartupGate(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("VIORKA_ENV_FILE", "")
	t.Setenv("VIORKA_LISTEN", "127.0.0.1:8080")
	t.Setenv("VIORKA_ORIGIN", "https://panel.example.com")
	t.Setenv("VIORKA_TLS_CERT", "")
	t.Setenv("VIORKA_TLS_KEY", "")
	for _, test := range []struct {
		raw            string
		enabled, valid bool
	}{
		{"", true, true}, {"false", false, true}, {"true", true, true}, {"1", false, false}, {"TRUE", false, false}, {"typo", false, false},
	} {
		t.Setenv("VIORKA_TELEMETRY_V3", test.raw)
		cfg, err := FromEnv()
		if (err == nil) != test.valid || cfg.TelemetryV3 != test.enabled {
			t.Fatalf("gate %q: %v %v", test.raw, cfg.TelemetryV3, err)
		}
	}
}

func TestTrustedProxyConfiguration(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("VIORKA_ENV_FILE", "")
	t.Setenv("VIORKA_LISTEN", "127.0.0.1:8080")
	t.Setenv("VIORKA_ORIGIN", "https://panel.example.com")
	for _, raw := range []string{"*", "0.0.0.0/0", "::/0", "127.0.0.1", "127.0.0.1/32,"} {
		t.Setenv("VIORKA_TRUSTED_PROXIES", raw)
		if _, e := FromEnv(); e == nil {
			t.Fatalf("accepted %q", raw)
		}
	}
	t.Setenv("VIORKA_TRUSTED_PROXIES", "127.0.0.1/32,::1/128")
	c, e := FromEnv()
	if e != nil || len(c.TrustedProxies) != 2 {
		t.Fatal(c.TrustedProxies, e)
	}
}

func TestDatabaseConfiguration(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("VIORKA_ENV_FILE", "")
	t.Setenv("VIORKA_DATABASE_URL", "")
	t.Setenv("VIORKA_DATABASE_READ_URL", "")
	t.Setenv("VIORKA_DATABASE_DRIVER", "")
	cfg, err := FromEnv()
	if err != nil || cfg.DatabaseDriver != "sqlite" {
		t.Fatalf("default driver: %s %v", cfg.DatabaseDriver, err)
	}
	for _, test := range []struct {
		driver, url string
		valid       bool
	}{
		{"postgres", "postgresql://panel:secret@localhost:5432/viorka?sslmode=verify-full", true},
		{"postgres", "", false}, {"postgres", "postgres://localhost", false},
		{"postgres", "http://localhost/viorka", false}, {"mysql", "", false},
		{"sqlite", "postgres://localhost/viorka", false},
	} {
		t.Setenv("VIORKA_DATABASE_DRIVER", test.driver)
		t.Setenv("VIORKA_DATABASE_URL", test.url)
		_, err := FromEnv()
		if (err == nil) != test.valid {
			t.Fatalf("driver %s: %v", test.driver, err)
		}
		if err != nil && strings.Contains(err.Error(), "secret") {
			t.Fatal("connection secret leaked")
		}
	}
	t.Setenv("VIORKA_DATABASE_DRIVER", "postgres")
	t.Setenv("VIORKA_DATABASE_URL", "postgres://primary/db")
	t.Setenv("VIORKA_DATABASE_READ_URL", "postgres://reader/db")
	if c, err := FromEnv(); err != nil || c.DatabaseReadURL != "postgres://reader/db" {
		t.Fatal("replica configuration", err)
	}
	t.Setenv("VIORKA_DATABASE_READ_URL", "http://reader:secret@invalid/db")
	if _, err := FromEnv(); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatal("invalid replica accepted or secret leaked")
	}

}

func TestProxyTerminatesTLS(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, tc := range []struct {
		name, mode, origin, cert, key string
		ok                            bool
	}{
		{"default", "", "https://panel.example.com", "", "", false},
		{"disabled", "false", "https://panel.example.com", "", "", false},
		{"proxy", "true", "https://panel.example.com", "", "", true},
		{"http", "true", "http://localhost", "", "", false},
		{"typo", "yes", "https://panel.example.com", "", "", false},
		{"cert", "true", "https://panel.example.com", "cert", "", false},
		{"key", "true", "https://panel.example.com", "", "key", false},
		{"direct TLS", "", "https://panel.example.com", "cert", "key", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("VIORKA_LISTEN", "0.0.0.0:8080")
			t.Setenv("VIORKA_PROXY_TERMINATES_TLS", tc.mode)
			t.Setenv("VIORKA_ORIGIN", tc.origin)
			t.Setenv("VIORKA_TLS_CERT", tc.cert)
			t.Setenv("VIORKA_TLS_KEY", tc.key)
			cfg, err := FromEnv()
			if (err == nil) != tc.ok || (tc.ok && cfg.ProxyTerminatesTLS != (tc.mode == "true")) {
				t.Fatalf("mode=%t err=%v", cfg.ProxyTerminatesTLS, err)
			}
		})
	}
}

func TestBackupFormat(t *testing.T) {
	t.Chdir(t.TempDir())
	for value, legacy := range map[string]bool{"": false, "v3": false, "v2": true} {
		t.Setenv("VIORKA_BACKUP_FORMAT", value)
		c, err := FromEnv()
		if err != nil || c.BackupV2 != legacy {
			t.Fatalf("format=%q, legacy=%t, err=%v", value, c.BackupV2, err)
		}
	}
	t.Setenv("VIORKA_BACKUP_FORMAT", "v4")
	if _, err := FromEnv(); err == nil {
		t.Fatal("accepted unsupported backup writer")
	}
}
