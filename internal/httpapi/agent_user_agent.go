package httpapi

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/settings"
)

type AgentUserAgentResponse struct {
	settings.AgentUserAgentConfig
	Requests AgentUserAgentRequests `json:"requests"`
}

type AgentUserAgentRequests struct {
	HTTP         uint64 `json:"http"`
	HTTPMismatch uint64 `json:"http_mismatch"`
	WSS          uint64 `json:"wss"`
	WSSMismatch  uint64 `json:"wss_mismatch"`
}

// Count origin requests separately from authenticated nodes. No request keys,
// header values, source addresses or per-attempt writes are needed.
type agentHeaderTraffic struct {
	mu       sync.Mutex
	revision int64
	requests AgentUserAgentRequests
}

func (t *agentHeaderTraffic) count(revision int64, ws, mismatch bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if revision < t.revision {
		return
	}
	if revision != t.revision {
		t.revision, t.requests = revision, AgentUserAgentRequests{}
	}
	if ws {
		t.requests.WSS++
		if mismatch {
			t.requests.WSSMismatch++
		}
	} else {
		t.requests.HTTP++
		if mismatch {
			t.requests.HTTPMismatch++
		}
	}
}

func (t *agentHeaderTraffic) snapshot(revision int64) AgentUserAgentRequests {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.revision != revision {
		return AgentUserAgentRequests{}
	}
	return t.requests
}

type AgentUserAgentSecret struct {
	Revision       int64  `json:"revision"`
	Current        string `json:"current"`
	Secondary      string `json:"secondary"`
	CloudflareRule string `json:"cloudflare_rule"`
}

func agentCloudflareRule(origin string, p settings.AgentUserAgentPolicy) string {
	u, err := url.Parse(origin)
	if err != nil || !settings.ValidOrigin(origin) || u.Hostname() == "" || !p.Valid() || p.Current == "" {
		return ""
	}
	// Both header values have already passed the common ASCII literal validator.
	host := strings.ToLower(u.Hostname())
	if strings.Trim(host, "abcdefghijklmnopqrstuvwxyz0123456789.:-") != "" {
		return ""
	}
	allowed := `http.user_agent eq "` + p.Current + `"`
	if p.Secondary != "" {
		allowed += ` or http.user_agent eq "` + p.Secondary + `"`
	}
	return `(http.host eq "` + host + `" and starts_with(http.request.uri.path, "/api/v1/agents/") and not (` + allowed + `))`
}

func (a *api) registerAgentUserAgent(routes routeRegistry) {
	const path = "/api/v1/settings/agent-user-agent"
	config := func(w http.ResponseWriter, r *http.Request, _ auth.Session) {
		if a.Settings == nil {
			problem(w, auth.ErrNotFound)
			return
		}
		c, err := a.Settings.AgentUserAgentConfig(r.Context())
		if err != nil {
			problem(w, err)
			return
		}
		writeJSON(w, http.StatusOK, AgentUserAgentResponse{c, a.agentHeaderTraffic.snapshot(c.Revision)})
	}
	routes.handle("GET "+path, "getAgentUserAgent", "admin", 200, nil, AgentUserAgentResponse{}, a.user("admin", config))
	routes.handle("PUT "+path, "saveAgentUserAgent", "admin", 200, settings.AgentUserAgentEdit{}, AgentUserAgentResponse{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		if a.Settings == nil {
			problem(w, auth.ErrNotFound)
			return
		}
		var edit settings.AgentUserAgentEdit
		if !decodeLimit(w, r, &edit, 4096) {
			return
		}
		if err := a.Settings.SaveAgentUserAgent(r.Context(), s.User.ID, edit); err != nil {
			problem(w, err)
			return
		}
		if a.Gateway != nil {
			a.Gateway.NotifyAllSettings()
		}
		config(w, r, s)
	}))
	routes.handle("GET "+path+"/secret", "getAgentUserAgentSecret", "admin", 200, nil, AgentUserAgentSecret{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		w.Header().Set("Cache-Control", "no-store")
		if a.Settings == nil {
			problem(w, auth.ErrNotFound)
			return
		}
		if r.URL.RawQuery != "" || r.URL.ForceQuery {
			problem(w, auth.ErrInvalid)
			return
		}
		p, err := a.Settings.AgentUserAgentPolicy(r.Context())
		if err != nil {
			problem(w, err)
			return
		}
		writeJSON(w, http.StatusOK, AgentUserAgentSecret{p.Revision, p.Current, p.Secondary, agentCloudflareRule(a.activeOrigin(), p)})
	}))
}

// Called after source throttling and before parsing Agent credentials. A
// distinct retriable precondition response avoids invalidating a valid identity.
func (a *api) checkAgentUserAgent(w http.ResponseWriter, r *http.Request) bool {
	if a.Settings == nil {
		return true
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	p, err := a.Settings.AgentUserAgentPolicy(ctx)
	if err != nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "节点接入策略暂不可用")
		return false
	}
	if p.Mode == settings.UserAgentOff {
		return true
	}
	mismatch := p.Match(r.Header.Values("User-Agent")) == ""
	a.agentHeaderTraffic.count(p.Revision, r.URL.Path == "/api/v1/agents/ws", mismatch)
	if p.Mode == settings.UserAgentEnforce && mismatch {
		fail(w, http.StatusPreconditionFailed, "user_agent_required", "节点请求未满足接入策略")
		return false
	}
	return true
}
