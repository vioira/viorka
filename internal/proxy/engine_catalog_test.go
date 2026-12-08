package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	v1 "github.com/vioira/viorka/protocol/v1"
)

type catalogTransport func(*http.Request) (*http.Response, error)

func (f catalogTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestEngineCatalogRefreshAndPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "engine-releases.json")
	c := NewEngineCatalog(path)
	if got := c.ForNode(v1.EnginePlatform{Arch: "amd64"}); !slices.Equal(got.Items[0].Versions, []string{"1.14.5"}) || !slices.Equal(got.Items[1].Versions, []string{"26.10.31"}) {
		t.Fatal("unexpected bundled catalog", got)
	}
	muslHash := "sha256:" + strings.Repeat("b", 64)
	release := func(v string, pre bool, digest string) map[string]any {
		base := "sing-box-" + v + "-linux-amd64"
		assets := []map[string]string{{"name": base + ".tar.gz", "digest": digest}}
		if v == "1.14.9" {
			assets = append(assets, map[string]string{"name": base + "-musl.tar.gz", "digest": muslHash})
		}
		return map[string]any{"tag_name": "v" + v, "prerelease": pre, "assets": assets}
	}
	hash := "sha256:" + strings.Repeat("a", 64)
	c.client.Transport = catalogTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Scheme != "https" || r.URL.Host != "api.github.com" {
			return nil, errors.New("unexpected release origin")
		}
		entries := []map[string]any{}
		if r.URL.Path == "/repos/SagerNet/sing-box/releases" {
			if r.URL.Query().Get("page") == "1" {
				for range 10 {
					entries = append(entries, release("2.0.0", false, hash))
				}
			} else {
				entries = append(entries, release("1.14.99", true, hash), release("1.14.4", false, hash), release("1.14.11", false, hash), release("1.14.9", false, hash), release("1.14.15", false, "sha256:invalid"))
			}
		}
		data, _ := json.Marshal(entries)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(string(data)))}, nil
	})
	if err := c.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, catalog := range []*EngineCatalog{c, NewEngineCatalog(path)} {
		x := catalog.ForNode(v1.EnginePlatform{Arch: "amd64"})
		if x.CheckedAt == "" || !slices.Equal(x.Items[0].Versions, []string{"1.14.11", "1.14.9", "1.14.5"}) {
			t.Fatal(x)
		}
		if !slices.Equal(catalog.ForNode(v1.EnginePlatform{Arch: "arm64"}).Items[0].Versions, []string{"1.14.5"}) {
			t.Fatal("wrong architecture")
		}
		best, ok := catalog.Resolve("sing-box", "", v1.EnginePlatform{Arch: "amd64"})
		if !ok || best.Version != "1.14.11" || best.SHA256 != strings.TrimPrefix(hash, "sha256:") {
			t.Fatal(best)
		}
		musl := v1.EnginePlatform{Arch: "amd64", Musl: true}
		if got := catalog.ForNode(musl).Items[0].Versions; !slices.Equal(got, []string{"1.14.9", "1.14.5"}) {
			t.Fatal("musl versions", got)
		}
		if r, ok := catalog.Resolve("sing-box", "", musl); !ok || r.Version != "1.14.9" || !r.Musl || r.SHA256 != strings.TrimPrefix(muslHash, "sha256:") {
			t.Fatal("musl release", r)
		}
		if _, ok := catalog.Resolve("sing-box", "2.0.0", v1.EnginePlatform{Arch: "amd64"}); ok {
			t.Fatal("cross-major release")
		}
	}
	before := c.ForNode(v1.EnginePlatform{Arch: "amd64"})
	c.client.Transport = catalogTransport(func(*http.Request) (*http.Response, error) { return nil, errors.New("offline") })
	if err := c.Refresh(context.Background()); err == nil {
		t.Fatal("offline refresh reported success")
	}
	after := c.ForNode(v1.EnginePlatform{Arch: "amd64"})
	if after.CheckedAt != before.CheckedAt || !slices.Equal(before.Items[0].Versions, after.Items[0].Versions) {
		t.Fatal(after)
	}
	if r, ok := c.Resolve("realm", "", v1.EnginePlatform{Arch: "arm64"}); !ok || r.Version != v1.EngineMinimumVersion("realm") {
		t.Fatal("missing bundled fallback", r)
	}
}

func TestRestoreEngineCacheWithLegacyAssets(t *testing.T) {
	seeds := bundledReleases()
	var saved releaseSnapshot
	saved.CheckedAt = time.Now()
	for _, r := range seeds {
		if !r.Musl {
			saved.Releases = append(saved.Releases, r)
		}
	}
	saved.Releases = append(saved.Releases, v1.EngineRelease{
		Name: "sing-box", Version: "1.15.0", Arch: "amd64",
		URL:    releaseURL("SagerNet/sing-box", "1.15.0", "sing-box-1.15.0-linux-amd64.tar.gz"),
		SHA256: strings.Repeat("b", 64),
	})
	if !restoreReleaseSnapshot(&saved, seeds) || len(saved.Releases) != len(seeds)+1 {
		t.Fatal("legacy cache lost a verified release")
	}
	for i, r := range saved.Releases {
		if r.Musl {
			saved.Releases[i].SHA256 = strings.Repeat("0", 64)
			if restoreReleaseSnapshot(&saved, seeds) {
				t.Fatal("modified musl seed accepted")
			}
			saved.Releases[i] = r
			saved.Releases[i].Musl = false
			if restoreReleaseSnapshot(&saved, seeds) {
				t.Fatal("musl asset incorrectly labeled as the default build")
			}
			return
		}
	}
	t.Fatal("missing bundled musl asset")
}

func TestPartialCatalogRefreshKeepsVerifiedVersions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "releases.json")
	c := NewEngineCatalog(path)
	c.client.Transport = catalogTransport(func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.URL.Path, "/Xray-core/") {
			return nil, errors.New("repository unavailable")
		}
		body := "[]"
		if strings.Contains(r.URL.Path, "/sing-box/") {
			body = `[{"tag_name":"v1.14.9","assets":[{"name":"sing-box-1.14.9-linux-amd64.tar.gz","digest":"sha256:` + strings.Repeat("a", 64) + `"}]}]`
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	if err := c.Refresh(t.Context()); !errors.Is(err, ErrPartialReleaseCatalog) {
		t.Fatal(err)
	}
	for _, catalog := range []*EngineCatalog{c, NewEngineCatalog(path)} {
		view := catalog.ForNode(v1.EnginePlatform{Arch: "amd64"})
		if !slices.Equal(view.UnavailableEngines, []string{"xray"}) || !slices.Contains(view.Items[0].Versions, "1.14.9") || !slices.Contains(view.Items[1].Versions, v1.EngineMinimumVersion("xray")) {
			t.Fatal(view)
		}
	}
}
