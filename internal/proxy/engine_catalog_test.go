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

	v1 "github.com/vioira/viorka/protocol/v1"
)

type catalogTransport func(*http.Request) (*http.Response, error)

func (f catalogTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestEngineCatalogRefreshAndPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "engine-releases.json")
	c := NewEngineCatalog(path)
	if got := c.ForNode("amd64"); !slices.Equal(got.Items[0].Versions, []string{"1.14.5"}) || !slices.Equal(got.Items[1].Versions, []string{"26.10.31"}) {
		t.Fatal("unexpected bundled catalog", got)
	}
	release := func(v string, pre bool, digest string) map[string]any {
		return map[string]any{"tag_name": "v" + v, "prerelease": pre, "assets": []map[string]string{{"name": "sing-box-" + v + "-linux-amd64.tar.gz", "digest": digest}}}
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
		x := catalog.ForNode("amd64")
		if x.CheckedAt == "" || !slices.Equal(x.Items[0].Versions, []string{"1.14.11", "1.14.9", "1.14.5"}) {
			t.Fatal(x)
		}
		if !slices.Equal(catalog.ForNode("arm64").Items[0].Versions, []string{"1.14.5"}) {
			t.Fatal("wrong architecture")
		}
		best, ok := catalog.Resolve("sing-box", "", "amd64")
		if !ok || best.Version != "1.14.11" || best.SHA256 != strings.TrimPrefix(hash, "sha256:") {
			t.Fatal(best)
		}
		if _, ok := catalog.Resolve("sing-box", "2.0.0", "amd64"); ok {
			t.Fatal("cross-major release")
		}
	}
	before := c.ForNode("amd64")
	c.client.Transport = catalogTransport(func(*http.Request) (*http.Response, error) { return nil, errors.New("offline") })
	if err := c.Refresh(context.Background()); err == nil {
		t.Fatal("offline refresh reported success")
	}
	after := c.ForNode("amd64")
	if after.CheckedAt != before.CheckedAt || !slices.Equal(before.Items[0].Versions, after.Items[0].Versions) {
		t.Fatal(after)
	}
	if r, ok := c.Resolve("realm", "", "arm64"); !ok || r.Version != v1.EngineMinimumVersion("realm") {
		t.Fatal("missing bundled fallback", r)
	}
}
