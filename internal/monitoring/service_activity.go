package monitoring

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	v1 "github.com/vioira/viorka/protocol/v1"
)

type ServiceUsageRepository interface {
	RecordServiceUsage(context.Context, string, []*v1.TelemetryFull, uint64) error
}

func (s *TelemetryIngress) ConfigureServiceUsage(repo ServiceUsageRepository) { s.serviceUsage = repo }

type ObservedPeer struct {
	IP         string    `json:"ip"`
	LastSeenAt time.Time `json:"last_seen_at"`
}

// Only the private, budgeted cache contains service peer addresses. The public,
// viewer and persisted node metric projections do not include these fields.
type ServicePeers struct {
	EngineID  string         `json:"engine_id"`
	ServiceID string         `json:"service_id"`
	Revision  uint64         `json:"revision"`
	PeerCount *uint64        `json:"peer_count,omitempty"`
	Peers     []string       `json:"peers,omitempty"`
	Recent    []ObservedPeer `json:"recent,omitempty"`
}

func (e *telemetryLiveEntry) replaceServiceActivity(sample *v1.TelemetryFull, received time.Time) error {
	if len(sample.ServiceActivity) == 0 && len(e.activity) == 0 {
		return nil
	}
	var prior []ServicePeers
	if len(e.activity) > 0 {
		if err := json.Unmarshal(e.activity, &prior); err != nil {
			return err
		}
	}
	byService := make(map[[2]string]ServicePeers, len(prior))
	for _, p := range prior {
		byService[[2]string{p.EngineID, p.ServiceID}] = p
	}
	observed := sample.SampledAt
	if received.Before(observed) {
		observed = received
	}
	services := make([]ServicePeers, 0, len(sample.ServiceActivity))
	for _, a := range sample.ServiceActivity {
		peers := ServicePeers{EngineID: a.EngineID, ServiceID: a.ServiceID, Revision: a.Revision, PeerCount: a.PeerCount, Peers: a.Peers}
		seen := map[string]time.Time{}
		old := byService[[2]string{a.EngineID, a.ServiceID}]
		if old.Revision == a.Revision {
			for _, peer := range old.Recent {
				if peer.LastSeenAt.After(received.Add(-24 * time.Hour)) {
					seen[peer.IP] = peer.LastSeenAt
				}
			}
		}
		for _, ip := range a.Peers {
			if seen[ip].Before(observed) {
				seen[ip] = observed
			}
		}
		for ip, last := range seen {
			peers.Recent = append(peers.Recent, ObservedPeer{ip, last})
		}
		slices.SortFunc(peers.Recent, func(a, b ObservedPeer) int {
			if a.LastSeenAt.Equal(b.LastSeenAt) {
				return strings.Compare(a.IP, b.IP)
			}
			return b.LastSeenAt.Compare(a.LastSeenAt)
		})
		peers.Recent = peers.Recent[:min(16, len(peers.Recent))]
		services = append(services, peers)
	}
	// A temporarily unavailable socket collector must clear the current counts.
	// Keep the last observed addresses for the history tab.
	if len(sample.ServiceActivity) == 0 {
		for _, p := range prior {
			p.Recent = slices.DeleteFunc(p.Recent, func(peer ObservedPeer) bool {
				return !peer.LastSeenAt.After(received.Add(-24 * time.Hour))
			})
			if len(p.Recent) > 0 {
				p.PeerCount, p.Peers = nil, nil
				services = append(services, p)
			}
		}
	}
	if len(services) == 0 {
		e.activity, e.activityAt = nil, time.Time{}
		return nil
	}
	raw, err := json.Marshal(services)
	if err == nil {
		e.activity, e.activityAt = raw, observed
	}
	return err
}

type ServiceActivitySnapshot struct {
	ObservedAt, ExpiresAt time.Time
	Services              []ServicePeers
}

func (s *TelemetryIngress) ServiceActivity(node string, now time.Time) (ServiceActivitySnapshot, error) {
	s.live.mu.RLock()
	entry := s.live.entries[node]
	binding := s.bindings[node]
	if len(entry.activity) == 0 {
		s.live.mu.RUnlock()
		return ServiceActivitySnapshot{}, nil
	}
	out := ServiceActivitySnapshot{ObservedAt: entry.activityAt, ExpiresAt: entry.activityAt.Add(fullTTL(entry.settings))}
	if binding == nil || !binding.serviceActivity || binding.run != entry.run {
		// The session expired or was replaced. Authenticated historical samples
		// remain readable until their retention deadline.
		out.ExpiresAt = out.ObservedAt
	} else if binding.expires.Before(out.ExpiresAt) {
		out.ExpiresAt = binding.expires
	}
	s.live.mu.RUnlock()
	if err := json.Unmarshal(entry.activity, &out.Services); err != nil {
		return ServiceActivitySnapshot{}, err
	}
	for i := range out.Services {
		service := &out.Services[i]
		service.Recent = slices.DeleteFunc(service.Recent, func(p ObservedPeer) bool { return !p.LastSeenAt.After(now.Add(-24 * time.Hour)) })
		if !now.Before(out.ExpiresAt) {
			service.Peers, service.PeerCount = nil, nil
		}
	}
	return out, nil
}

type AssignedUser struct {
	ID       string `json:"id"`
	Username string `json:"username"`
}

type ServicePresence struct {
	ServiceID    string         `json:"service_id"`
	ServiceName  string         `json:"service_name"`
	AssignedUser *AssignedUser  `json:"assigned_user,omitempty"`
	PeerCount    *uint64        `json:"peer_count,omitempty"`
	Peers        []string       `json:"peers"`
	RecentPeers  []ObservedPeer `json:"recent_peers"`
}

type EnginePresence struct {
	State      string            `json:"state" enum:"available,stale,unavailable"`
	ObservedAt *time.Time        `json:"observed_at,omitempty"`
	ExpiresAt  *time.Time        `json:"expires_at,omitempty"`
	Services   []ServicePresence `json:"services"`
}
