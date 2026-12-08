package githubrelease

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestConditionalRequestAndSharedBackoff(t *testing.T) {
	c := New("fixture", nil)
	calls := 0
	c.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Host != "api.github.com" || r.Header.Get("User-Agent") == "" || r.Header.Get("Authorization") != "Bearer fixture" {
			t.Fatal("missing API identity")
		}
		status := 200
		h := http.Header{}
		body := `"first"`
		switch calls {
		case 1:
			h.Set("ETag", `"v1"`)
		case 2:
			if r.Header.Get("If-None-Match") != `"v1"` {
				t.Fatal("missing conditional request")
			}
			status = 304
			body = ""
		case 3:
			status = 429
			h.Set("Retry-After", "60")
		default:
			t.Fatal("made a request during cooldown")
		}
		return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	var value string
	for range 2 {
		if err := c.Get(t.Context(), "example/project/releases", 512, &value); err != nil || value != "first" {
			t.Fatal(value, err)
		}
		value = ""
	}
	for _, path := range []string{"other/releases", "another/releases"} {
		if err := c.Get(t.Context(), path, 512, &value); err == nil {
			t.Fatal("expected rate limit")
		}
	}
}
