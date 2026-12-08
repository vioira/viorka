// Package githubrelease reads bounded release metadata from the official GitHub API.
package githubrelease

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"
)

type entry struct {
	etag string
	body []byte
}

type Client struct {
	*http.Client
	mu      sync.Mutex
	cache   map[string]entry
	bytes   int
	retryAt time.Time
	token   string
}

func New(token string, proxyURL *url.URL) *Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if proxyURL != nil {
		transport.Proxy = http.ProxyURL(proxyURL)
	}
	return &Client{
		Client: &http.Client{
			Timeout:       20 * time.Second,
			Transport:     transport,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		cache: map[string]entry{},
		token: token,
	}
}

// Get accepts only a path under the fixed API origin. Standard HTTPS_PROXY
// applies to its transport. Redirects never receive the authorization header.
func (c *Client) Get(ctx context.Context, path string, limit int64, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/repos/"+path, nil)
	if err != nil {
		return err
	}
	c.mu.Lock()
	cached := c.cache[path]
	paused := time.Now().Before(c.retryAt)
	c.mu.Unlock()
	if paused {
		return errors.New("GitHub release API rate limited")
	}
	req.Header.Set("User-Agent", "Viorka-Panel")
	req.Header.Set("Accept", "application/vnd.github+json")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	if cached.etag != "" {
		req.Header.Set("If-None-Match", cached.etag)
	}
	resp, err := c.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("GitHub release API connection failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotModified && cached.etag != "" {
		return json.Unmarshal(cached.body, out)
	}
	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusForbidden && (resp.Header.Get("X-RateLimit-Remaining") == "0" || resp.Header.Get("Retry-After") != "") {
			now := time.Now()
			until := now.Add(time.Minute)
			if secs, e := strconv.ParseInt(resp.Header.Get("Retry-After"), 10, 32); e == nil && secs >= 0 {
				until = now.Add(time.Duration(secs) * time.Second)
			}
			if retry, e := http.ParseTime(resp.Header.Get("Retry-After")); e == nil && retry.After(until) {
				until = retry
			}
			if reset, e := strconv.ParseInt(resp.Header.Get("X-RateLimit-Reset"), 10, 64); resp.Header.Get("X-RateLimit-Remaining") == "0" && e == nil && time.Unix(reset, 0).After(until) {
				until = time.Unix(reset, 0)
			}
			if until.After(now.Add(24 * time.Hour)) {
				until = now.Add(24 * time.Hour)
			}
			c.mu.Lock()
			if until.After(c.retryAt) {
				c.retryAt = until
			}
			c.mu.Unlock()
		}
		return fmt.Errorf("GitHub release API HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return err
	}
	if int64(len(b)) > limit {
		return errors.New("release metadata exceeds limit")
	}
	if err = json.Unmarshal(b, out); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.bytes -= len(c.cache[path].body)
	delete(c.cache, path)
	if etag := resp.Header.Get("ETag"); etag != "" && len(etag) <= 512 {
		for key, item := range c.cache {
			if c.bytes+len(b) <= 32<<20 && len(c.cache) < 128 {
				break
			}
			c.bytes -= len(item.body)
			delete(c.cache, key)
		}
		c.cache[path] = entry{etag, b}
		c.bytes += len(b)
	}
	return nil
}
