package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/vioira/viorka/internal/platform/githubrelease"
	v1 "github.com/vioira/viorka/protocol/v1"
)

var ErrPartialReleaseCatalog = errors.New("some engine repositories could not be refreshed")

var engineNames = [...]string{"sing-box", "xray", "realm"}
var linuxArchitectures = [...]string{"amd64", "arm64"}

type EngineVersionList struct {
	BlockedReason  string   `json:"blocked_reason,omitempty" enum:"engine_profile_mismatch"`
	Name           string   `json:"name"`
	MinimumVersion string   `json:"minimum_version"`
	Versions       []string `json:"versions"`
}

type NodeEngineCatalog struct {
	EngineProfile      string              `json:"engine_profile,omitempty" enum:"realm,sing-box,xray"`
	UnavailableEngines []string            `json:"unavailable_engines,omitempty"`
	CheckedAt          string              `json:"checked_at,omitempty"`
	Items              []EngineVersionList `json:"items"`
}

type releaseSnapshot struct {
	UnavailableEngines []string           `json:"unavailable_engines,omitempty"`
	CheckedAt          time.Time          `json:"checked_at"`
	Releases           []v1.EngineRelease `json:"releases"`
}

// EngineCatalog shares one immutable, verified snapshot across node reads and task creation.
type EngineCatalog struct {
	mu        sync.RWMutex
	current   releaseSnapshot
	cachePath string
	client    *githubrelease.Client
	refresh   *catalogRefresh
}

type catalogRefresh struct {
	done chan struct{}
	err  error
}

func NewEngineCatalog(cachePath string) *EngineCatalog {
	return NewEngineCatalogWithClient(cachePath, githubrelease.New("", nil))
}
func NewEngineCatalogWithClient(cachePath string, client *githubrelease.Client) *EngineCatalog {
	c := &EngineCatalog{cachePath: cachePath, client: client}
	c.current.Releases = bundledReleases()
	if cachePath == "" {
		return c
	}
	f, err := os.Open(cachePath)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			slog.Warn("engine release cache unavailable", "error", err)
		}
		return c
	}
	defer f.Close()
	var saved releaseSnapshot
	if err := readReleaseJSON(f, 2<<20, &saved); err != nil || !restoreReleaseSnapshot(&saved, c.current.Releases) {
		slog.Warn("invalid engine release cache, using bundled releases")
		return c
	}
	c.current = saved
	return c
}

func restoreReleaseSnapshot(saved *releaseSnapshot, seeds []v1.EngineRelease) bool {
	if saved.CheckedAt.IsZero() || len(saved.Releases) > 3200+len(seeds) || len(saved.UnavailableEngines) >= len(engineNames) {
		return false
	}
	for _, name := range saved.UnavailableEngines {
		if !slices.Contains(engineNames[:], name) {
			return false
		}
	}
	assets := make(map[string]string, len(saved.Releases))
	for _, r := range saved.Releases {
		platform := v1.EnginePlatform{Arch: r.Arch, Musl: r.Musl}
		repo, asset, ok := platform.ReleaseAsset(r.Name, r.Version)
		if !ok || r.Musl != platform.UsesMuslAsset(r.Name) || !v1.ValidEngineReleaseDigest(r.SHA256) || r.URL != releaseURL(repo, r.Version, asset) || assets[r.URL] != "" {
			return false
		}
		assets[r.URL] = r.SHA256
	}
	for _, r := range seeds {
		// Caches from before musl selection have only the original seeds.
		if r.Musl && assets[r.URL] == "" {
			saved.Releases = append(saved.Releases, r)
			continue
		}
		if assets[r.URL] != r.SHA256 {
			return false
		}
	}
	return true
}

func releasePlatforms(name string) []v1.EnginePlatform {
	var platforms []v1.EnginePlatform
	for _, arch := range linuxArchitectures {
		platforms = append(platforms, v1.EnginePlatform{Arch: arch})
		musl := v1.EnginePlatform{Arch: arch, Musl: true}
		if musl.UsesMuslAsset(name) {
			platforms = append(platforms, musl)
		}
	}
	return platforms
}

func bundledReleases() []v1.EngineRelease {
	var releases []v1.EngineRelease
	for _, name := range engineNames {
		for _, platform := range releasePlatforms(name) {
			if r, ok := platform.ReleaseFor(name, v1.EngineMinimumVersion(name)); ok {
				releases = append(releases, r)
			}
		}
	}
	return releases
}

func (c *EngineCatalog) Resolve(name, version string, platform v1.EnginePlatform) (v1.EngineRelease, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	var best v1.EngineRelease
	for _, r := range c.current.Releases {
		if r.Name == name && r.Arch == platform.Arch && r.Musl == platform.UsesMuslAsset(name) && (version == "" || version == r.Version) && (best.Version == "" || v1.CompareEngineVersions(r.Version, best.Version) > 0) {
			best = r
		}
	}
	return best, best.Version != ""
}

func (c *EngineCatalog) ForNode(platform v1.EnginePlatform) NodeEngineCatalog {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := NodeEngineCatalog{UnavailableEngines: slices.Clone(c.current.UnavailableEngines)}
	if !c.current.CheckedAt.IsZero() {
		out.CheckedAt = c.current.CheckedAt.UTC().Format(time.RFC3339)
	}
	for _, name := range engineNames {
		item := EngineVersionList{Name: name, MinimumVersion: v1.EngineMinimumVersion(name), Versions: []string{}}
		for _, r := range c.current.Releases {
			if r.Name == name && r.Arch == platform.Arch && r.Musl == platform.UsesMuslAsset(name) {
				item.Versions = append(item.Versions, r.Version)
			}
		}
		slices.SortFunc(item.Versions, func(a, b string) int { return v1.CompareEngineVersions(b, a) })
		out.Items = append(out.Items, item)
	}
	return out
}

// ForProfile keeps historical engines discoverable but never offers their
// releases for installation in a different single-engine session.
func (c NodeEngineCatalog) ForProfile(profile string) NodeEngineCatalog {
	if profile == "" {
		return c
	}
	c.EngineProfile = profile
	c.Items = slices.Clone(c.Items)
	for i := range c.Items {
		if c.Items[i].Name != profile {
			c.Items[i].Versions = []string{}
			c.Items[i].BlockedReason = "engine_profile_mismatch"
		}
	}
	slices.SortStableFunc(c.Items, func(a, b EngineVersionList) int { return strings.Compare(a.BlockedReason, b.BlockedReason) })
	return c
}

func releaseURL(repo, version, asset string) string {
	return "https://github.com/" + repo + "/releases/download/v" + version + "/" + asset
}

func readReleaseJSON(r io.Reader, limit int64, target any) error {
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return err
	}
	if int64(len(b)) > limit {
		return errors.New("release metadata exceeds limit")
	}
	return json.Unmarshal(b, target)
}

type upstreamRelease struct {
	Tag               string `json:"tag_name"`
	Draft, Prerelease bool
	Assets            []struct{ Name, Digest string }
}

func (c *EngineCatalog) fetch(ctx context.Context, name string) ([]v1.EngineRelease, error) {
	minimum := v1.EngineMinimumVersion(name)
	repo, _, ok := v1.EngineReleaseAsset(name, minimum, "amd64")
	if !ok {
		return nil, errors.New("unknown engine release repository")
	}
	var found []v1.EngineRelease
	// Follow page numbers on the fixed API origin. Never follow a URL from release metadata.
	const pageSize = 10
	platforms := releasePlatforms(name)
	for page := 1; page <= 40; page++ {
		path := fmt.Sprintf("%s/releases?per_page=%d&page=%d", repo, pageSize, page)
		var entries []upstreamRelease
		if err := c.client.Get(ctx, path, 8<<20, &entries); err != nil {
			return nil, err
		}
		if entries == nil || len(entries) > pageSize {
			return nil, errors.New("invalid release list")
		}
		reachedMinimum := false
		for _, entry := range entries {
			version, tag := strings.CutPrefix(entry.Tag, "v")
			if entry.Draft || entry.Prerelease || !tag || !v1.EngineVersionSupported(name, version) {
				continue
			}
			if version == minimum {
				reachedMinimum = true
			}
			for _, platform := range platforms {
				_, asset, _ := platform.ReleaseAsset(name, version)
				for _, a := range entry.Assets {
					digest, ok := strings.CutPrefix(a.Digest, "sha256:")
					if a.Name == asset && ok && v1.ValidEngineReleaseDigest(digest) {
						if pinned, ok := platform.ReleaseFor(name, version); ok && digest != pinned.SHA256 {
							return nil, errors.New("bundled engine digest changed upstream")
						}
						found = append(found, v1.EngineRelease{Name: name, Version: version, Arch: platform.Arch, Musl: platform.Musl, URL: releaseURL(repo, version, asset), SHA256: digest})
						break
					}
				}
			}
		}
		if reachedMinimum || len(entries) < pageSize {
			return found, nil
		}
	}
	return nil, errors.New("engine release page limit exceeded")
}

func (c *EngineCatalog) Refresh(ctx context.Context) error {
	c.mu.Lock()
	if flight := c.refresh; flight != nil {
		c.mu.Unlock()
		select {
		case <-flight.done:
			return flight.err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	flight := &catalogRefresh{done: make(chan struct{})}
	c.refresh = flight
	c.mu.Unlock()
	flight.err = c.refreshSnapshot(ctx)
	c.mu.Lock()
	c.refresh = nil
	close(flight.done)
	c.mu.Unlock()
	return flight.err
}

func (c *EngineCatalog) refreshSnapshot(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	type result struct {
		name    string
		entries []v1.EngineRelease
		err     error
	}
	results := make(chan result, len(engineNames))
	for _, name := range engineNames {
		go func() {
			entries, err := c.fetch(ctx, name)
			if err != nil {
				err = fmt.Errorf("fetch %s releases: %w", name, err)
			}
			results <- result{name, entries, err}
		}()
	}
	// Keep the bundled minimums available when old official releases omit digest metadata.
	releases := bundledReleases()
	var refreshErr error
	failed := map[string]bool{}
	for range engineNames {
		r := <-results
		if r.err != nil {
			refreshErr = errors.Join(refreshErr, r.err)
			failed[r.name] = true
		}
		releases = append(releases, r.entries...)
	}
	if len(failed) == len(engineNames) {
		return refreshErr
	}
	c.mu.RLock()

	for _, r := range c.current.Releases {
		if failed[r.Name] {
			releases = append(releases, r)
		}
	}
	c.mu.RUnlock()
	var unavailable []string
	for _, name := range engineNames {
		if failed[name] {
			unavailable = append(unavailable, name)
		}
	}
	slices.SortFunc(releases, func(a, b v1.EngineRelease) int { return strings.Compare(a.URL, b.URL) })
	releases = slices.CompactFunc(releases, func(a, b v1.EngineRelease) bool { return a.URL == b.URL })
	snapshot := releaseSnapshot{CheckedAt: time.Now().UTC(), UnavailableEngines: unavailable, Releases: releases}
	if c.cachePath != "" {
		f, err := os.CreateTemp(filepath.Dir(c.cachePath), ".engine-releases-*")
		if err != nil {
			return fmt.Errorf("create release cache: %w", err)
		}
		defer os.Remove(f.Name())
		err = json.NewEncoder(f).Encode(snapshot)
		closeErr := f.Close()
		if err = errors.Join(err, closeErr); err != nil {
			return fmt.Errorf("write release cache: %w", err)
		}
		if err = os.Rename(f.Name(), c.cachePath); err != nil {
			return fmt.Errorf("replace release cache: %w", err)
		}
	}
	c.mu.Lock()
	c.current = snapshot
	c.mu.Unlock()
	if refreshErr != nil {
		return errors.Join(ErrPartialReleaseCatalog, refreshErr)
	}
	return nil
}

func (c *EngineCatalog) Run(ctx context.Context) {
	for ctx.Err() == nil {
		delay := time.Hour
		if err := c.Refresh(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("engine release check failed", "error", err)
			delay = 5 * time.Minute
		}
		t := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}
