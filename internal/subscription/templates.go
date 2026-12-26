package subscription

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/dop251/goja"
	"gopkg.in/yaml.v3"
)

var reflectStringType = reflect.TypeOf("")

const MaxTemplateSize = 128 * 1024
const MaxConfigSize = 2 * 1024 * 1024

// Templates are administrator-managed. Credentials are inserted only at download time.
type Template struct {
	ID           string        `json:"id"`
	Name         string        `json:"name"`
	Format       string        `json:"format" enum:"mihomo,sing-box,loon,shadowrocket,quantumult-x,surge,stash,generic"`
	Body         string        `json:"body"`
	Replacements []Replacement `json:"replacements"`
	NodeName     string        `json:"node_name,omitempty" maxLength:"256"`
	Script       string        `json:"script"`
	Version      int64         `json:"version"`
	References   int           `json:"references"`
	Builtin      bool          `json:"builtin"`
}
type TemplateEdit struct {
	Name               string        `json:"name" maxLength:"128"`
	Format             string        `json:"format" enum:"mihomo,sing-box,loon,shadowrocket,quantumult-x,surge,stash,generic"`
	Body               string        `json:"body" maxLength:"131072"`
	Replacements       []Replacement `json:"replacements" maxItems:"32"`
	NodeName           string        `json:"node_name,omitempty" maxLength:"256"`
	Script             string        `json:"script" maxLength:"16384"`
	Version            int64         `json:"version"`
	ExpectedReferences int           `json:"expected_references"`
	Confirm            bool          `json:"confirm"`
}
type Replacement struct {
	Pattern     string `json:"pattern" maxLength:"1024"`
	Replacement string `json:"replacement" maxLength:"4096"`
	Parameter   string `json:"parameter" maxLength:"64"`
	Value       string `json:"value" maxLength:"256"`
}
type TemplateRequest struct {
	UserAgent string            `json:"user_agent" maxLength:"1024"`
	Params    map[string]string `json:"params"`
}

var parameterName = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

func ValidateTemplateRequest(r TemplateRequest) error {
	if len(r.UserAgent) > MaxUserAgent || len(r.Params) > 16 {
		return ErrInvalid
	}
	for k, v := range r.Params {
		if !parameterName.MatchString(k) || len(v) > 256 {
			return ErrInvalid
		}
	}
	return nil
}
func ValidateTemplate(v TemplateEdit) error {
	if !ValidName(v.Name) || !ValidFormat(v.Format) || len(v.Body) == 0 || len(v.Body) > MaxTemplateSize || len(v.Script) > 16384 || len(v.Replacements) > 32 || v.Version < 0 || v.ExpectedReferences < 0 {
		return ErrInvalid
	}
	for _, r := range v.Replacements {
		if r.Pattern == "" || len(r.Pattern) > 1024 || len(r.Replacement) > 4096 || len(r.Value) > 256 || (r.Parameter != "" && !parameterName.MatchString(r.Parameter)) {
			return ErrInvalid
		}
		if _, err := regexp.Compile(r.Pattern); err != nil {
			return fmt.Errorf("%w: 正则表达式无效", ErrInvalid)
		}
	}
	if v.Script != "" {
		if _, err := goja.Compile("template.js", scriptSource(v.Script), true); err != nil {
			return fmt.Errorf("%w: JavaScript 语法错误", ErrInvalid)
		}
	}
	nodes, err := namedTemplateNodes(v.NodeName, previewNodes())
	if err != nil {
		return err
	}
	// Check structure with an explicitly synthetic node; no stored credentials are read.
	body, _, err := renderTemplateBody(ExportClient{format: v.Format}, v.Body, 7890, nodes)
	if err != nil {
		return err
	}
	return validateConfig(v.Format, body)
}
func previewNodes() []ClientNode {
	return []ClientNode{{Protocol: "vless", ServiceRef: ServiceRef{NodeID: "preview", EngineID: "preview", ServiceID: "preview"}, Name: "示例节点", Country: "JP", Region: "Tokyo", Group: "示例分组", Engine: "sing-box", EngineVersion: "1.14.5", Host: "example.com", Port: 443, UUID: "00000000-0000-4000-8000-000000000000", ServerName: "example.com", PublicKey: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", ShortID: "0123456789abcdef"}}
}
func PreviewTemplate(ctx context.Context, edit TemplateEdit, request TemplateRequest) (Rendered, error) {
	if err := ValidateTemplate(edit); err != nil {
		return Rendered{}, err
	}
	return RenderTemplate(ctx, Template{Format: edit.Format, NodeName: edit.NodeName, Body: edit.Body, Replacements: edit.Replacements, Script: edit.Script}, 7890, previewNodes(), request)
}
func renderTemplateBody(client ExportClient, body string, port int, nodes []ClientNode) ([]byte, string, error) {
	if err := validateRenderNodes(client, port, nodes); err != nil {
		return nil, "", err
	}
	contentType := "text/plain; charset=utf-8"
	format := client.format
	names := clientNames(nodes, format)
	encode := func(v any) string { b, _ := json.Marshal(v); return string(b) }
	direct := "DIRECT"
	if format == SingBox {
		direct = "direct"
	}
	choices := append(append([]string{}, names...), direct)
	vars := map[string]string{"port": strconv.Itoa(port), "proxy_names": encode(names), "proxy_choices": encode(choices), "default_proxy": encode(names[0])}
	switch format {
	case Mihomo, Stash:
		contentType = "application/yaml; charset=utf-8"
		vars["proxies"] = encode(clashProxies(format, nodes, names))
	case SingBox:
		contentType = "application/json; charset=utf-8"
		entries := make([]string, 0, len(nodes))
		for _, p := range singBoxProxies(nodes, names) {
			entry, err := json.MarshalIndent(p, "    ", "  ")
			if err != nil {
				return nil, "", err
			}
			entries = append(entries, string(entry))
		}
		vars["proxies"] = strings.Join(entries, ",\n")
	case Shadowrocket, Generic:
		vars["proxies"] = strings.TrimSuffix(string(renderShareLinks(format, nodes, names)), "\n")
	case QuantumultX, Surge:
		vars["proxies"] = strings.TrimSuffix(string(renderProxyList(format, nodes, names)), "\n")
	case Loon:
		base := renderLoon(nodes, names)
		parts := strings.SplitN(string(base), "[Proxy]\n", 2)
		vars["proxies"] = strings.SplitN(parts[1], "\n[Proxy Group]", 2)[0]
		vars["proxy_names"] = strings.Join(names, ", ")
		vars["proxy_choices"] = strings.Join(choices, ", ")
		vars["default_proxy"] = names[0]
	}
	// One pass: user-controlled node names are never interpreted as template syntax.
	var out strings.Builder
	for {
		start := strings.Index(body, "{{")
		if start < 0 {
			out.WriteString(body)
			break
		}
		out.WriteString(body[:start])
		body = body[start+2:]
		end := strings.Index(body, "}}")
		if end < 0 {
			return nil, "", fmt.Errorf("%w: 模板变量缺少结束符", ErrInvalid)
		}
		key := strings.TrimSpace(body[:end])
		value, ok := vars[key]
		if strings.HasPrefix(key, "proxy_names|") {
			selected, err := filterProxyNames(key, nodes, names)
			if err != nil {
				return nil, "", err
			}
			value = encode(selected)
			if format == Loon {
				value = strings.Join(selected, ", ")
			}
			ok = true
		}
		if !ok {
			return nil, "", fmt.Errorf("%w: 模板包含未知变量", ErrInvalid)
		}
		if out.Len()+len(value) > MaxConfigSize {
			return nil, "", ErrInvalid
		}
		out.WriteString(value)
		body = body[end+2:]
	}
	result := []byte(out.String())
	if len(result) == 0 || len(result) > MaxConfigSize {
		return nil, "", ErrInvalid
	}
	return result, contentType, nil
}
func validateConfig(format string, body []byte) error {
	if len(body) == 0 || len(body) > MaxConfigSize {
		return fmt.Errorf("%w: 配置为空或超过 2 MiB", ErrInvalid)
	}
	switch format {
	case SingBox:
		var value map[string]json.RawMessage
		if json.Unmarshal(body, &value) != nil || value == nil {
			return fmt.Errorf("%w: sing-box 配置必须是 JSON 对象", ErrInvalid)
		}
	case Mihomo, Stash:
		var value map[string]any
		decoder := yaml.NewDecoder(bytes.NewReader(body))
		if decoder.Decode(&value) != nil || value == nil {
			return fmt.Errorf("%w: %s YAML 无效", ErrInvalid, format)
		}
		var extra any
		if decoder.Decode(&extra) != io.EOF {
			return fmt.Errorf("%w: 只允许一份 YAML 配置", ErrInvalid)
		}
	case Shadowrocket, Generic:
		return validateShareLinks(format, body)
	case Surge, QuantumultX:
		return validateProxyList(format, body)
	case Loon:
		for _, section := range []string{"[General]", "[Proxy]", "[Proxy Group]", "[Rule]"} {
			if !strings.Contains(string(body), section) {
				return fmt.Errorf("%w: Loon 配置缺少必要区块", ErrInvalid)
			}
		}
	}
	return nil
}
func scriptSource(script string) string {
	return "(function(config, context) {\n\"use strict\";\n" + script + "\n})"
}

// No filesystem, network, process, console, or host-object bindings are exposed.
func runTemplateScript(ctx context.Context, program *goja.Program, body string, request TemplateRequest, nodes []templateNode) (string, error) {
	runtime := goja.New()
	runtime.SetMaxCallStackSize(128)
	stop := context.AfterFunc(ctx, func() { runtime.Interrupt("cancelled") })
	defer stop()
	timer := time.AfterFunc(100*time.Millisecond, func() { runtime.Interrupt("timeout") })
	defer timer.Stop()
	value, err := runtime.RunProgram(program)
	if err != nil {
		return "", fmt.Errorf("%w: JavaScript 执行失败或超时", ErrInvalid)
	}
	fn, _ := goja.AssertFunction(value)
	// JSON decoding creates pure JS objects instead of exposing Go reflection.
	params := request.Params
	if params == nil {
		params = map[string]string{}
	}
	raw, _ := json.Marshal(map[string]any{"userAgent": request.UserAgent, "params": params, "nodes": nodes})
	parse, _ := goja.AssertFunction(runtime.Get("JSON").ToObject(runtime).Get("parse"))
	contextValue, err := parse(goja.Undefined(), runtime.ToValue(string(raw)))
	if err != nil {
		return "", ErrInvalid
	}
	result, err := fn(goja.Undefined(), runtime.ToValue(body), contextValue)
	if err != nil {
		return "", fmt.Errorf("%w: JavaScript 执行失败或超时", ErrInvalid)
	}
	if result.ExportType() != reflectStringType {
		return "", fmt.Errorf("%w: JavaScript 必须返回配置字符串", ErrInvalid)
	}
	return result.String(), nil
}
func RenderTemplate(ctx context.Context, v Template, port int, nodes []ClientNode, request TemplateRequest) (Rendered, error) {
	if err := ValidateTemplateRequest(request); err != nil {
		return Rendered{}, err
	}
	if err := ctx.Err(); err != nil {
		return Rendered{}, err
	}
	nodes, err := namedTemplateNodes(v.NodeName, nodes)
	if err != nil {
		return Rendered{}, err
	}
	body, contentType, err := renderTemplateBody(NewExportClient(v.Format, request), v.Body, port, nodes)
	if err != nil {
		return Rendered{}, err
	}
	compiled, err := compileTemplateTransforms(v)
	if err != nil {
		return Rendered{}, err
	}
	for i, r := range v.Replacements {
		if r.Parameter != "" {
			value, ok := request.Params[r.Parameter]
			if !ok || value != r.Value {
				continue
			}
		}
		rx := compiled.patterns[i]
		// Bound expansion before allocating the full result.
		var replaced bytes.Buffer
		last := 0
		for _, match := range rx.FindAllSubmatchIndex(body, -1) {
			piece := rx.Expand(nil, []byte(r.Replacement), body, match)
			if replaced.Len()+match[0]-last+len(piece) > MaxConfigSize {
				return Rendered{}, ErrInvalid
			}
			replaced.Write(body[last:match[0]])
			replaced.Write(piece)
			last = match[1]
		}
		if replaced.Len()+len(body)-last > MaxConfigSize {
			return Rendered{}, ErrInvalid
		}
		replaced.Write(body[last:])
		body = replaced.Bytes()
	}
	if v.Script != "" {
		result, e := runTemplateScript(ctx, compiled.program, string(body), request, templateNodes(nodes, clientNames(nodes, v.Format)))
		if e != nil {
			return Rendered{}, e
		}
		body = []byte(result)
	}
	body, err = finalizeConfig(v.Format, body)
	if err != nil {
		return Rendered{}, err
	}
	if v.Format == Surge && request.Params["viorka-profile"] == "1" {
		body = surgeInstallProfile(body)
		if len(body) > MaxConfigSize {
			return Rendered{}, ErrInvalid
		}
	}
	return Rendered{Body: body, ContentType: contentType}, nil
}
