package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"regexp"
	"strings"
	"sync"
)

// Vite uses eight URL-safe hash characters, including '-' and '_'. A matching
// name alone is insufficient: public/ files are copied verbatim to dist too.
var viteAsset = regexp.MustCompile(`^assets/[a-zA-Z0-9_][a-zA-Z0-9_.-]*-[a-zA-Z0-9_-]{8}\.(js|css|woff2?|ttf|otf|png|jpe?g|gif|webp|avif|svg|ico)$`)

func viteAssets(web fs.FS) map[string]bool {
	if dir, err := fs.Lstat(web, "assets"); err != nil || !dir.IsDir() {
		return nil
	}
	file, err := web.Open(".vite/manifest.json")
	if errors.Is(err, fs.ErrNotExist) {
		return nil // Older builds still work, with the default no-store policy.
	}
	if err != nil {
		slog.Warn("cannot open Web manifest, disabling asset caching")
		return nil
	}
	defer file.Close()
	const limit = 2 << 20
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	var chunks map[string]struct {
		File string   `json:"file"`
		CSS  []string `json:"css"`
	}
	if err != nil || len(data) > limit || json.Unmarshal(data, &chunks) != nil {
		slog.Warn("invalid Web manifest, disabling asset caching")
		return nil
	}
	assets := make(map[string]bool)
	for _, chunk := range chunks {
		// Entry CSS can be listed only as a dependency of its JS chunk.
		for _, name := range append(chunk.CSS, chunk.File) {
			if viteAsset.MatchString(name) {
				assets[name] = true
			}
		}
	}
	return assets
}

type webResponse struct {
	http.ResponseWriter
	immutable bool
}

// FileServer can still redirect, reject a precondition or strip Cache-Control
// on a range/open error. Decide only when it commits the actual status.
func (w webResponse) WriteHeader(status int) {
	if w.immutable && (status == http.StatusOK || status == http.StatusPartialContent || status == http.StatusNotModified) {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Del("ETag")
	}
	w.ResponseWriter.WriteHeader(status)
}

// webHandler serves the built SPA without turning missing assets into HTML.
func webHandler(web fs.FS) http.Handler {
	files := http.FileServerFS(web)
	// The access gate also uses this handler for a single HTML fallback.
	assets := sync.OnceValue(func() map[string]bool { return viteAssets(web) })
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		for _, part := range strings.Split(name, "/") {
			if strings.HasPrefix(part, ".") {
				http.NotFound(w, r)
				return
			}
		}
		if name != "" {
			info, err := fs.Lstat(web, name)
			if err == nil && info.Mode().IsRegular() {
				immutable := strings.HasPrefix(name, "assets/") && r.URL.RequestURI() == "/"+name && assets()[name]
				if immutable {
					w.Header().Set("ETag", `"`+name+`"`)
				}
				files.ServeHTTP(webResponse{w, immutable}, r)
				return
			}
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				http.Error(w, "Web 文件读取失败", http.StatusInternalServerError)
				return
			}
			if path.Ext(name) != "" || name == "assets" || strings.HasPrefix(name, "assets/") {
				http.NotFound(w, r)
				return
			}
		}
		if _, err := fs.Stat(web, "index.html"); err != nil {
			http.Error(w, "Web 尚未构建，请运行 pnpm --dir web build", http.StatusServiceUnavailable)
			return
		}
		// Serve index through / to avoid FileServer's index.html redirect.
		r = r.Clone(r.Context())
		r.URL.Path = "/"
		files.ServeHTTP(webResponse{w, false}, r)
	})
}
