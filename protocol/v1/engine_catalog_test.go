package v1

import (
	"strings"
	"testing"
)

func TestEngineVersionPolicy(t *testing.T) {
	for _, tc := range []struct {
		name, version string
		allowed       bool
	}{
		{"sing-box", "1.14.4", false}, {"sing-box", "1.14.5", true}, {"sing-box", "1.14.10", true}, {"sing-box", "1.100.0", true}, {"sing-box", "2.0.0", false},
		{"sing-box", "1.014.5", false}, {"sing-box", "1.15.0-beta.1", false}, {"sing-box", "v1.15.0", false}, {"sing-box", "1.15.0+build", false}, {"sing-box", "1.14.5/", false},
		{"xray", "26.10.30", false}, {"xray", "26.10.31", true}, {"xray", "26.11.1", true}, {"xray", "27.1.1", false},
		{"realm", "2.9.5", false}, {"realm", "2.9.6", true}, {"realm", "2.10.0", true}, {"realm", "3.0.0", false}, {"other", "1.0.0", false},
	} {
		if EngineVersionSupported(tc.name, tc.version) != tc.allowed {
			t.Errorf("%s %s: want supported=%t", tc.name, tc.version, tc.allowed)
		}
	}
	for _, name := range []string{"sing-box", "xray", "realm"} {
		for _, arch := range []string{"amd64", "arm64"} {
			version := EngineMinimumVersion(name)
			for _, musl := range []bool{false, true} {
				platform := EnginePlatform{Arch: arch, Musl: musl}
				seed, ok := platform.ReleaseFor(name, version)
				repo, asset, valid := platform.ReleaseAsset(name, version)
				if !ok || !valid || !ValidEngineReleaseDigest(seed.SHA256) || seed.URL != "https://github.com/"+repo+"/releases/download/v"+version+"/"+asset {
					t.Fatalf("invalid seed for %s %+v", name, platform)
				}
				if name == "sing-box" && strings.HasSuffix(asset, "-musl.tar.gz") != musl {
					t.Fatalf("wrong sing-box asset for %+v: %s", platform, asset)
				}
			}
		}
	}
	c := EngineCommand{Name: "realm", Version: "2.10.0", Revision: 1, RunIntent: "stopped", ReleaseSHA256: strings.Repeat("a", 64)}
	if c.Validate("engine.upgrade") != nil || c.Validate("engine.start") == nil {
		t.Fatal("release digest accepted outside installation or rejected during upgrade")
	}
	c.ReleaseSHA256 = ""
	if c.Validate("engine.upgrade") == nil || c.Validate("engine.install") == nil {
		t.Fatal("download accepted without a release digest")
	}
	c.Version = "3.0.0"
	if c.Validate("engine.apply") == nil || c.Validate("engine.upgrade") == nil {
		t.Fatal("unsupported major version")
	}
}
