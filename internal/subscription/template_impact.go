package subscription

import (
	"bytes"
	"encoding/base64"
	"strconv"
	"strings"
	"unicode/utf8"

	v1 "github.com/vioira/viorka/protocol/v1"
)

// TemplateSubscriber identifies a subscription that selects an enabled rule for this template.
type TemplateSubscriber struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	OwnerName string `json:"owner_name"`
}
type TemplateImpactPage struct {
	Items []TemplateSubscriber `json:"items"`
	Total int                  `json:"total"`
}
type TemplateRevision struct {
	Version    int64  `json:"version"`
	ArchivedAt string `json:"archived_at"`
}
type TemplateRevisions struct {
	Items []TemplateRevision `json:"items"`
}
type TemplateRestore struct {
	Version            int64 `json:"version" minimum:"1"`
	SourceVersion      int64 `json:"source_version" minimum:"1"`
	ExpectedReferences int   `json:"expected_references" minimum:"0"`
	Confirm            bool  `json:"confirm"`
}
type TemplateComparison struct {
	Services      int    `json:"services"`
	Changed       bool   `json:"changed"`
	StartLine     int    `json:"start_line"`
	Before        string `json:"before"`
	After         string `json:"after"`
	Truncated     bool   `json:"truncated"`
	BeforeInvalid bool   `json:"before_invalid"`
	AfterInvalid  bool   `json:"after_invalid"`
}

// MaskTemplateNodes builds a fresh allowlisted representation before the template,
// regular expressions or scripts can inspect node data. Keep engine metadata for
// version-specific client options. Connection details use reserved examples.
func MaskTemplateNodes(nodes []ClientNode) []ClientNode {
	out := make([]ClientNode, 0, len(nodes))
	example := previewNodes()[0]
	for i, node := range nodes {
		preview := example
		preview.ServiceRef = node.ServiceRef
		preview.Name = node.Name
		preview.Relay, preview.Country, preview.Region, preview.Group = node.Relay, node.Country, node.Region, node.Group
		preview.Protocol, preview.Method = node.Protocol, node.Method
		preview.SharedUsers = node.SharedUsers
		if node.ObfsPassword != "" {
			preview.ObfsPassword = strings.Repeat("0", 64)
		}
		preview.Username, preview.Password = "example-user", "example-password"
		if size := v1.ShadowsocksKeySize(node.Method); size > 0 {
			key := make([]byte, size)
			preview.Password = base64.StdEncoding.EncodeToString(key)
			if node.usesShadowsocksIdentityHeader() {
				key[0] = 1
				preview.Password += ":" + base64.StdEncoding.EncodeToString(key)
			}
		}
		preview.Engine = node.Engine
		preview.EngineVersion = node.EngineVersion
		preview.Host = "node-" + strconv.Itoa(i+1) + ".example.invalid"
		preview.ServerName = "example.invalid"
		out = append(out, preview)
	}
	return out
}

// CompareTemplateOutput removes equal leading and trailing lines in linear time.
// A large template or single long line never produces an unbounded diff response.
func CompareTemplateOutput(before, after []byte) TemplateComparison {
	result := TemplateComparison{Changed: !bytes.Equal(before, after), StartLine: 1}
	if !result.Changed {
		return result
	}
	for len(before) > 0 && len(after) > 0 {
		i := bytes.IndexByte(before, '\n')
		if i < 0 || i >= len(after) || !bytes.Equal(before[:i+1], after[:i+1]) {
			break
		}
		before, after = before[i+1:], after[i+1:]
		result.StartLine++
	}
	for len(before) > 0 && len(after) > 0 {
		end := len(before)
		if before[end-1] == '\n' {
			end--
		}
		i := bytes.LastIndexByte(before[:end], '\n') + 1
		last := before[i:]
		j := len(after) - len(last)
		if j < 0 || (j > 0 && after[j-1] != '\n') || !bytes.Equal(last, after[j:]) {
			break
		}
		before, after = before[:i], after[:j]
	}
	const limit = 16 * 1024
	excerpt := func(b []byte) string {
		if len(b) > limit {
			result.Truncated = true
			cut := limit
			for cut > 0 && !utf8.RuneStart(b[cut]) {
				cut--
			}
			b = b[:cut]
		}
		return string(b)
	}
	result.Before, result.After = excerpt(before), excerpt(after)
	return result
}
