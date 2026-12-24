package alerts

import (
	"errors"
	"math"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/vioira/viorka/internal/auth"
	v1 "github.com/vioira/viorka/protocol/v1"
)

const Builtin = "node-offline"
const DefaultTemplate = "default"
const OfflineTemplate = "node-offline-notice"
const maxTemplates = 32

const (
	bytesPerMB = 1 << 20
	bytesPerGB = 1 << 30
)

type Rule struct {
	Since             int64    `json:"effective_ms,omitempty"`
	ID                string   `json:"id"`
	Name              string   `json:"name"`
	Metric            string   `json:"metric" enum:"cpu,memory,disk,upload,download,offline,monthly,probe_latency,probe_loss"`
	Mode              string   `json:"mode" enum:"average,all,duration,gb,percent"`
	Threshold         float64  `json:"threshold"`
	ThresholdBase     int      `json:"threshold_base,omitempty" enum:"1024" doc:"For MB/s and GB thresholds, 1024 uses binary multiples. Omission preserves the legacy decimal threshold."`
	WindowMinutes     int      `json:"window_minutes"`
	RepeatMinutes     int      `json:"repeat_minutes"`
	Enabled           bool     `json:"enabled"`
	Recovery          bool     `json:"recovery"`
	Categories        []string `json:"categories,omitempty" maxItems:"64"`
	Nodes             []string `json:"nodes" maxItems:"512"`
	ExcludeNodes      []string `json:"exclude_nodes,omitempty" maxItems:"512" doc:"Node IDs excluded from all-node or category scope."`
	ExcludeCategories []string `json:"exclude_categories,omitempty" maxItems:"64" doc:"Exclude members of any of these groups or tags from all-node or category scope."`
	Channels          []string `json:"channels"`
	Template          string   `json:"template"`
}
type Channel struct {
	SystemEvents bool   `json:"system_events,omitempty"`
	SMTPServer   string `json:"smtp_server,omitempty"`
	SMTPFrom     string `json:"smtp_from,omitempty"`
	SMTPUser     string `json:"smtp_user,omitempty"`
	Proxy        string `json:"proxy,omitempty"`
	TopicID      int64  `json:"topic_id,omitempty"`
	ID           string `json:"id"`
	Name         string `json:"name"`
	Kind         string `json:"kind" enum:"telegram,bark,webhook,smtp,feishu,dingtalk,wecom,discord,slack"`
	Target       string `json:"target"`
}
type Message struct {
	Title string `json:"title"`
	Body  string `json:"body"`
}
type Template struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Trigger  Message `json:"trigger"`
	Repeat   Message `json:"repeat"`
	Recovery Message `json:"recovery"`
}
type Config struct {
	Revision  int        `json:"revision"`
	Silences  []Silence  `json:"silences,omitempty" maxItems:"64"`
	Timezone  string     `json:"timezone"`
	Rules     []Rule     `json:"rules"`
	Channels  []Channel  `json:"channels"`
	Templates []Template `json:"templates"`
}
type Edit struct {
	Config                Config            `json:"config"`
	Secrets               map[string]string `json:"secrets,omitempty"`
	ExpectedCancellations map[string]int    `json:"expected_cancellations,omitempty" doc:"Optional expected number of cancelled queue entries per reviewed channel ID. A mismatch rolls back the save."`
}

var ErrQueueChanged = errors.New("notification queue cancellation count changed")

type DeliveryStatus struct {
	State  string `json:"state"`
	At     string `json:"at"`
	Detail string `json:"detail"`
}
type DeliveryQueue struct {
	Pending     int    `json:"pending" doc:"Persisted queue entries, including retries and deliveries in progress."`
	OldestAt    string `json:"oldest_at,omitempty" format:"date-time"`
	NextRetryAt string `json:"next_retry_at,omitempty" format:"date-time" doc:"Scheduled retry time of the first entry in FIFO order, if any."`
}
type View struct {
	Config      Config                    `json:"config"`
	Delivery    map[string]DeliveryStatus `json:"delivery"`
	Queues      map[string]DeliveryQueue  `json:"queues"`
	Credentials map[string]bool           `json:"credentials"`
}

var safeID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,80}$`)
var chatID = regexp.MustCompile(`^(-?[0-9]{1,20}|@[A-Za-z0-9_]{5,32})$`)
var botToken = regexp.MustCompile(`^[0-9]+:[A-Za-z0-9_-]+$`)
var barkKey = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

func (c Channel) ValidSecret(v string) bool {
	switch c.Kind {
	case "telegram":
		return len(v) <= 256 && botToken.MatchString(v)
	case "bark":
		return len(v) <= 256 && barkKey.MatchString(v)
	case "smtp":
		return len(v) > 0 && len(v) <= 512 && !strings.ContainsAny(v, "\x00\r\n")
	case "webhook":
		_, ok := parseSignedWebhook(v)
		return ok
	default:
		return validBotURL(c.Kind, v)
	}
}
func (r Rule) Applies(node string, categories ...string) bool {
	if !r.Enabled || slices.Contains(r.ExcludeNodes, node) {
		return false
	}
	if len(r.Nodes) > 0 {
		return slices.Contains(r.Nodes, node)
	}
	if len(r.Categories) == 0 && len(r.ExcludeCategories) == 0 {
		return true
	}
	match := len(r.Categories) == 0
	for _, id := range categories {
		if slices.Contains(r.ExcludeCategories, id) {
			return false
		}
		match = match || slices.Contains(r.Categories, id)
	}
	return match
}

func (r Rule) validScope() bool {
	if len(r.Nodes) > 0 {
		return len(r.Categories) == 0 && len(r.ExcludeNodes) == 0 && len(r.ExcludeCategories) == 0 &&
			len(r.Nodes) <= 512 && unique(r.Nodes, nil)
	}
	return len(r.Categories) <= 64 && len(r.ExcludeCategories) <= 64 && len(r.ExcludeNodes) <= 512 &&
		unique(r.Categories, nil) && unique(r.ExcludeCategories, nil) && unique(r.ExcludeNodes, nil)
}

// SameBaseCondition compares the trigger and positive scope before exclusions.
func (r Rule) SameBaseCondition(other Rule) bool {
	return r.Enabled == other.Enabled && r.Metric == other.Metric && r.Mode == other.Mode &&
		r.WindowMinutes == other.WindowMinutes && r.Threshold == other.Threshold && r.ThresholdBase == other.ThresholdBase &&
		slices.Equal(r.Nodes, other.Nodes) && slices.Equal(r.Categories, other.Categories)
}

func (r Rule) SameCondition(other Rule) bool {
	return slices.Equal(r.ExcludeNodes, other.ExcludeNodes) && slices.Equal(r.ExcludeCategories, other.ExcludeCategories) &&
		r.SameBaseCondition(other)
}

func (r Rule) thresholdByteFactor() int64 {
	switch {
	case r.Metric == "upload" || r.Metric == "download":
		if r.ThresholdBase == 1024 {
			return bytesPerMB
		}
		return 1_000_000
	case r.Metric == "monthly" && r.Mode == "gb":
		if r.ThresholdBase == 1024 {
			return bytesPerGB
		}
		return 1_000_000_000
	default:
		return 0
	}
}
func named(id, name string) bool {
	return safeID.MatchString(id) && strings.TrimSpace(name) != "" && len(name) <= 128
}
func unique(ids []string, allowed map[string]bool) bool {
	seen := map[string]bool{}
	for _, id := range ids {
		if !safeID.MatchString(id) || seen[id] || (allowed != nil && !allowed[id]) {
			return false
		}
		seen[id] = true
	}
	return true
}
func (c Config) Validate() error {
	if c.Rules == nil || c.Channels == nil || c.Templates == nil || c.Revision < 1 || c.Timezone == "" || c.Timezone == "Local" || len(c.Timezone) > 80 || len(c.Rules) > 64 || len(c.Channels) > 24 || len(c.Templates) > maxTemplates {
		return auth.ErrInvalid
	}
	if _, e := time.LoadLocation(c.Timezone); e != nil {
		return auth.ErrInvalid
	}
	channels := map[string]bool{}
	templates := map[string]bool{}
	rules := map[string]bool{}
	for _, ch := range c.Channels {
		if !named(ch.ID, ch.Name) || channels[ch.ID] {
			return auth.ErrInvalid
		}
		if ch.Kind != "smtp" && (ch.SMTPServer != "" || ch.SMTPFrom != "" || ch.SMTPUser != "") {
			return auth.ErrInvalid
		}
		if ch.Kind != "telegram" && (ch.Proxy != "" || ch.TopicID != 0) {
			return auth.ErrInvalid
		}
		channels[ch.ID] = true
		switch ch.Kind {
		case "telegram":
			if !chatID.MatchString(ch.Target) || ch.TopicID < 0 || ch.TopicID > 2147483647 || !v1.ValidUpdateProxy(ch.Proxy) || strings.Contains(strings.TrimPrefix(ch.Proxy, "https://"), "/") {
				return auth.ErrInvalid
			}
		case "bark":
			u, e := url.Parse(ch.Target)
			if ch.Proxy != "" || ch.TopicID != 0 || e != nil || len(ch.Target) > 512 || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawPath != "" || strings.ContainsAny(u.Path, "\\?#") || u.Path != "" && path.Clean(u.Path) != strings.TrimSuffix(u.Path, "/") && u.Path != "/" {
				return auth.ErrInvalid
			}
		case "smtp":
			if !ch.validSMTP() {
				return auth.ErrInvalid
			}
		case "webhook", "feishu", "dingtalk", "wecom", "discord", "slack":
			if ch.Target != "" {
				return auth.ErrInvalid
			}
		default:
			return auth.ErrInvalid
		}
	}
	for _, t := range c.Templates {
		if !named(t.ID, t.Name) || templates[t.ID] || !t.Valid() {
			return auth.ErrInvalid
		}
		templates[t.ID] = true
	}
	for _, r := range c.Rules {
		if r.Nodes == nil || !r.validScope() || r.Channels == nil || !named(r.ID, r.Name) || rules[r.ID] || !templates[r.Template] || !unique(r.Channels, channels) || r.RepeatMinutes < 0 || r.RepeatMinutes > 43200 || math.IsNaN(r.Threshold) || math.IsInf(r.Threshold, 0) || r.Threshold < 0 || r.Threshold > 1e12 {
			return auth.ErrInvalid
		}
		if r.ThresholdBase != 0 && (r.ThresholdBase != 1024 || r.thresholdByteFactor() == 0) {
			return auth.ErrInvalid
		}
		rules[r.ID] = true
		switch r.Metric {
		case "offline":
			if r.Mode != "duration" || r.WindowMinutes < 1 || r.WindowMinutes > 1440 || r.Threshold != 0 {
				return auth.ErrInvalid
			}
		case "monthly":
			if (r.Mode != "gb" && r.Mode != "percent") || r.Threshold <= 0 || r.WindowMinutes != 0 {
				return auth.ErrInvalid
			}
		case "cpu", "memory", "disk", "upload", "download", "probe_latency", "probe_loss":
			if (r.Mode != "average" && r.Mode != "all") || r.WindowMinutes < 1 || r.WindowMinutes > 60 {
				return auth.ErrInvalid
			}
			if (r.Metric == "cpu" || r.Metric == "disk" || r.Metric == "memory" || r.Metric == "probe_loss") && r.Threshold > 100 {
				return auth.ErrInvalid
			}
		default:
			return auth.ErrInvalid
		}
		if r.ID == Builtin && (r.Metric != "offline" || !slices.Contains([]int{5, 6, 7, 8, 9, 10, 15, 20, 25, 30, 60}, r.WindowMinutes)) {
			return auth.ErrInvalid
		}
	}
	if err := validateSilences(c.Silences, rules); err != nil {
		return err
	}
	if !templates[DefaultTemplate] || !rules[Builtin] {
		return auth.ErrInvalid
	}
	return nil
}
func Defaults() Config {
	return Config{
		Revision: 1, Timezone: "UTC", Channels: []Channel{},
		Rules:     []Rule{{ID: Builtin, Name: "节点离线", Metric: "offline", Mode: "duration", WindowMinutes: 5, Enabled: true, Recovery: true, Template: OfflineTemplate, Nodes: []string{}, Channels: []string{}}},
		Templates: []Template{dutyNotice(), offlineNotice()},
	}
}

type NodeStatus struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	State  string `json:"state"`
	Active bool   `json:"active"`
}
type StatusPage struct {
	Items []NodeStatus `json:"items"`
	Total int          `json:"total"`
}
