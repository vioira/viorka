package httpapi

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func TestWebRoutes(t *testing.T) {
	h := NewRouter(Dependencies{Web: fstest.MapFS{
		"index.html":    {Data: []byte("<!doctype html><title>Viorka</title>")},
		"assets/app.js": {Data: []byte("console.log('viorka')")},
		".env":          {Data: []byte("secret")},
	}})
	for _, tc := range []struct {
		method, path string
		status       int
		body         string
	}{
		{"GET", "/login", 200, "<title>Viorka</title>"},
		{"GET", "/member", 200, "<title>Viorka</title>"},
		{"GET", "/index.html", 301, ""},
		{"GET", "/api/v1/auth/session", 401, `"code":"unauthorized"`},
		{"GET", "/api/v1/members", 401, `"code":"unauthorized"`},
		{"GET", "/api/v1/assets/app-CpK4Itry.js", 401, `"code":"unauthorized"`},
		{"GET", "/", 200, "<title>Viorka</title>"},
		{"GET", "/nodes/node-1?tab=services", 200, "<title>Viorka</title>"},
		{"HEAD", "/nodes/node-1", 200, ""},
		{"GET", "/assets/app.js", 200, "console.log"},
		{"GET", "/assets/missing.js", 404, "404"},
		{"GET", "/assets/", 404, "404"},
		{"GET", "/.env", 404, "404"},
		{"POST", "/login", 405, "Method Not Allowed"},
		{"GET", "/api/v1/version", 200, `"product":"Viorka"`},
		{"GET", "/api/v1/unknown", 401, `"code":"unauthorized"`},
		{"GET", "/healthz", 200, `"status":"ok"`},
	} {
		t.Run(tc.method+tc.path, func(t *testing.T) {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
			checkWebHeaders(t, w.Result(), "no-store")
			if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.body) {
				t.Fatalf("response: %d %s", w.Code, w.Body.String())
			}
			if tc.method == "HEAD" && w.Body.Len() != 0 {
				t.Fatal("HEAD returned a body")
			}
			if strings.HasSuffix(tc.path, ".js") && tc.status == 200 && !strings.Contains(w.Header().Get("Content-Type"), "javascript") {
				t.Fatal("incorrect JavaScript MIME type")
			}
		})
	}
}

func TestWebMissingBuild(t *testing.T) {
	h := NewRouter(Dependencies{Web: fstest.MapFS{}})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	checkWebHeaders(t, w.Result(), "no-store")
	if w.Code != 503 {
		t.Fatalf("status = %d", w.Code)
	}
}

const immutableCache = "public, max-age=31536000, immutable"

func checkWebHeaders(t *testing.T, res *http.Response, cache string) {
	t.Helper()
	for key, want := range map[string]string{
		"Cache-Control":          cache,
		"X-Content-Type-Options": "nosniff",
		"Referrer-Policy":        "no-referrer",
	} {
		if got := res.Header.Values(key); len(got) != 1 || got[0] != want {
			t.Fatalf("%s = %q, want %q", key, got, want)
		}
	}
}

func TestWebViteManifest(t *testing.T) {
	// Names from a production Vite build, including hashes ending in '-'.
	listed := []string{
		"assets/audit-logs-DSUhQXP-.js",
		"assets/inter-latin-wght-normal-Dx4kXJAl.woff2",
		"assets/de-B-2o-4Z9.svg",
		"assets/logo-1a_2-b3C.png",
	}
	excluded := []string{
		"assets/app.js", "assets/app-v1.2.3.js", "assets/app-1234567.css",
		"assets/app-123456789.js", "assets/app-abcd1234.js.map", "assets/app-abcd1234.json",
		"assets/app-abcd1234.html", "assets/app-abcd1234.txt", "assets/sub/app-abcd1234.js",
		"image/logo-abcd1234.svg", "app-abcd1234.js", "member/app-abcd1234.js",
	}
	manifest := map[string]any{
		"index.html": map[string]any{"file": listed[0], "css": []string{"assets/index-COn5wmhc.css"}},
		"missing":    map[string]string{"file": "assets/missing-COn5wmhc.js"},
		"directory":  map[string]string{"file": "assets/dir-COn5wmhc.js"},
		"symlink":    map[string]string{"file": "assets/link-COn5wmhc.js"},
	}
	web := fstest.MapFS{
		"index.html":                {Data: []byte("entry")},
		"assets/index-COn5wmhc.css": {Data: []byte("body{}")},
		"assets/looks-hashed.js":    {Data: []byte("legacy")},
		"assets/copy-COn5wmhc.js":   {Data: []byte("unlisted")},
		"assets/dir-COn5wmhc.js":    {Mode: fs.ModeDir},
		"assets/link-COn5wmhc.js":   {Mode: fs.ModeSymlink, Data: []byte("copy-COn5wmhc.js")},
	}
	for _, group := range [][]string{listed, excluded} {
		for _, name := range group {
			web[name] = &fstest.MapFile{Data: []byte(name)}
			manifest[name] = map[string]string{"file": name}
		}
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	web[".vite/manifest.json"] = &fstest.MapFile{Data: data}
	h := NewRouter(Dependencies{Web: web})
	check := func(method, path string, status int, cache string) {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(method, path, nil))
		if w.Code != status || (method == "HEAD" && w.Body.Len() != 0) {
			t.Fatalf("%s %s: %d, %q", method, path, w.Code, w.Body.String())
		}
		t.Run(method+path, func(t *testing.T) { checkWebHeaders(t, w.Result(), cache) })
	}
	for _, name := range append(listed, "assets/index-COn5wmhc.css") {
		check("GET", "/"+name, 200, immutableCache)
		check("HEAD", "/"+name, 200, immutableCache)
	}
	for _, name := range excluded {
		check("GET", "/"+name, 200, "no-store")
	}
	for _, path := range []string{
		"/", "/overview", "/member", "/login", "/assets/copy-COn5wmhc.js",
		"/assets/looks-hashed.js",
		"/assets/audit-logs-DSUhQXP-.js?v=2", "/assets/%61udit-logs-DSUhQXP-.js",
		"/assets%2faudit-logs-DSUhQXP-.js", "/other/%2e%2e/assets/audit-logs-DSUhQXP-.js",
	} {
		check("GET", path, 200, "no-store")
	}
	check("GET", "/.vite/manifest.json", 404, "no-store")
	check("GET", "/assets/missing-COn5wmhc.js", 404, "no-store")
	check("GET", "/assets/link-COn5wmhc.js", 404, "no-store")
	check("GET", "/assets/dir-COn5wmhc.js", 404, "no-store")
	// The canonical redirect status depends on the Go version.
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/assets//audit-logs-DSUhQXP-.js", nil))
	if w.Code/100 != 3 {
		t.Fatalf("expected redirect, got %d", w.Code)
	}
	checkWebHeaders(t, w.Result(), "no-store")
	check("GET", "/"+listed[0]+"/", 301, "no-store")
	check("POST", "/"+listed[0], 405, "no-store")
}

func TestWebAssetRevalidationAndUpgrade(t *testing.T) {
	const old = "assets/index-CpK4Itry.js"
	const next = "assets/index-3d1d5pde.js"
	web := fstest.MapFS{"index.html": {Data: []byte("entry")}}
	build := func(name string) http.Handler {
		web[".vite/manifest.json"] = &fstest.MapFile{Data: []byte(`{"index.html":{"file":"` + name + `"}}`)}
		web[name] = &fstest.MapFile{Data: []byte(name), ModTime: time.Unix(1700000000, 0)}
		return secureHandler(webHandler(web))
	}
	h := build(old)
	get := func(name, header, value string, status int, cache string) *http.Response {
		t.Helper()
		r := httptest.NewRequest("GET", "/"+name, nil)
		if header != "" {
			r.Header.Set(header, value)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: %d %s", name, header, w.Code, w.Body.String())
		}
		res := w.Result()
		checkWebHeaders(t, res, cache)
		if status >= 400 && res.Header.Get("ETag") != "" {
			t.Fatal("asset validator on error")
		}
		return res
	}
	res := get(old, "", "", 200, immutableCache)
	tag, modified := res.Header.Get("ETag"), res.Header.Get("Last-Modified")
	if tag == "" || modified == "" {
		t.Fatal("missing asset validator")
	}
	if get(old, "If-None-Match", tag, 304, immutableCache).Header.Get("ETag") != tag {
		t.Fatal("validator changed")
	}
	get(old, "If-Modified-Since", modified, 304, immutableCache)
	get(old, "If-Match", `"other"`, 412, "no-store")
	get(old, "Range", "bytes=0-3", 206, immutableCache)
	for _, name := range []string{old, "", "overview"} {
		get(name, "Range", "bytes=9999-", 416, "no-store")
	}
	h = build(next)
	if get(next, "If-None-Match", tag, 200, immutableCache).Header.Get("ETag") == tag {
		t.Fatal("reused old validator")
	}
	get(old, "If-None-Match", tag, 200, "no-store")
	delete(web, next)
	get(next, "If-None-Match", "*", 404, "no-store")
}

func TestWebMissingOrInvalidManifest(t *testing.T) {
	const name = "assets/index-CpK4Itry.js"
	for _, data := range []string{"", `{"index.html":{"file":"assets/index-CpK4Itry.js"}} trailing`, strings.Repeat(" ", 2<<20) + `{}`} {
		web := fstest.MapFS{name: {Data: []byte("bundle")}}
		if data != "" {
			web[".vite/manifest.json"] = &fstest.MapFile{Data: []byte(data)}
		}
		w := httptest.NewRecorder()
		secureHandler(webHandler(web)).ServeHTTP(w, httptest.NewRequest("GET", "/"+name, nil))
		if w.Code != 200 || w.Body.String() != "bundle" {
			t.Fatalf("unavailable asset: %d", w.Code)
		}
		checkWebHeaders(t, w.Result(), "no-store")
	}
}
