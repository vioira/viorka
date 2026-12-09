package subscription

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// Only these display attributes enter context.nodes. ClientNode also holds private
// authentication material and must never be marshalled into the script context.
type templateNode struct {
	Name     string `json:"name"`
	Country  string `json:"country"`
	Region   string `json:"region"`
	Group    string `json:"group"`
	Protocol string `json:"protocol"`
	Relay    bool   `json:"relay"`
}

func templateNodes(nodes []ClientNode, names []string) []templateNode {
	out := make([]templateNode, len(nodes))
	for i, n := range nodes {
		out[i] = templateNode{names[i], n.Country, n.Region, n.Group, n.Protocol, n.Relay}
	}
	return out
}

var nameToken = regexp.MustCompile(`\{(name|country|region|group|protocol|route)\}`)

func validateNodeName(pattern string) error {
	if len(pattern) > 256 || strings.IndexFunc(pattern, unicode.IsControl) >= 0 || strings.ContainsAny(nameToken.ReplaceAllString(pattern, ""), "{}") {
		return fmt.Errorf("%w: 节点命名包含未知字段或无效字符", ErrInvalid)
	}
	return nil
}
func namedTemplateNodes(pattern string, nodes []ClientNode) ([]ClientNode, error) {
	if pattern == "" {
		return nodes, nil
	}
	if err := validateNodeName(pattern); err != nil {
		return nil, err
	}
	out := slices.Clone(nodes)
	for i, n := range out {
		route := "直连"
		if n.Relay {
			route = "中转"
		}
		name := strings.NewReplacer("{name}", n.Name, "{country}", n.Country, "{region}", n.Region, "{group}", n.Group, "{protocol}", n.Protocol, "{route}", route).Replace(pattern)
		if strings.TrimSpace(name) != "" {
			out[i].Name = name
		}
	}
	return out, nil
}
func filterProxyNames(expr string, nodes []ClientNode, names []string) ([]string, error) {
	fields := strings.Split(expr, "|")[1:]
	filters := map[string]string{}
	for _, field := range fields {
		key, value, ok := strings.Cut(field, "=")
		if !ok || filters[key] != "" || value == "" || !slices.Contains([]string{"country", "region", "group", "protocol", "relay"}, key) || key == "relay" && value != "true" && value != "false" {
			return nil, fmt.Errorf("%w: 分组筛选字段或取值无效", ErrInvalid)
		}
		filters[key] = value
	}
	matches := func(key, value string) bool { return filters[key] == "" || filters[key] == value }
	out := []string{}
	for i, n := range nodes {
		if matches("country", n.Country) && matches("region", n.Region) && matches("group", n.Group) && matches("protocol", n.Protocol) && matches("relay", strconv.FormatBool(n.Relay)) {
			out = append(out, names[i])
		}
	}
	return out, nil
}
