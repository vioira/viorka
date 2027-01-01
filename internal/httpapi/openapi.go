package httpapi

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strconv"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/vioira/viorka/internal/monitoring"
	"github.com/vioira/viorka/internal/subscription"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func newOpenAPI() *huma.OpenAPI {
	return &huma.OpenAPI{OpenAPI: "3.1.0", Info: &huma.Info{Title: "Viorka M0 API", Version: Version,
		Description: "Generated from Go route registrations and transport types. All roles are installation-wide. JSON requests reject unknown fields and are limited to 16384 bytes unless the operation declares a different limit. String length limits described in bytes are enforced by the application. When first-visit Turnstile is enabled, browser endpoints require the viorka_access clearance cookie. Agent traffic, certificate hooks, health checks and subscription downloads use their own access contracts. Subscription downloads and member portals use an independent bearer token in the path. Keep credentials out of query strings and logs."},
		Components: &huma.Components{Schemas: huma.NewMapRegistry("#/components/schemas/", func(t reflect.Type, hint string) string {
			name := huma.DefaultSchemaNamer(t, hint)
			if t.PkgPath() == "github.com/vioira/viorka/internal/alerts" {
				return "Alert" + name
			}
			return name
		}), SecuritySchemes: map[string]*huma.SecurityScheme{
			"cookieAuth":     {Type: "apiKey", In: "cookie", Name: "viorka_session"},
			"scanHookBearer": {Type: "http", Scheme: "bearer", Description: "Certificate directory scan trigger only"},
			"agentBearer":    {Type: "http", Scheme: "bearer", Description: "Short-lived Agent session token"},
		}}}
}

// OpenAPIDocument builds the same route registry as the server, without opening
// a database, bootstrapping identities, or invoking any handler.
func OpenAPIDocument() *huma.OpenAPI {
	doc := newOpenAPI()
	registerRoutes(&api{}, http.NewServeMux(), doc)
	return doc
}

type routeRegistry struct {
	guard    func(http.HandlerFunc, bool) http.HandlerFunc
	mux      *http.ServeMux
	doc      *huma.OpenAPI
	commands map[string]browserCommand
}

// handle is the single registration point for both the live route and its
// contract. Huma supplies schemas; existing handlers retain wire validation,
// authorization and streaming behavior instead of adopting framework defaults.
func (r routeRegistry) handle(pattern, id, role string, status int, input, output any, handler http.HandlerFunc) {
	method, path, _ := strings.Cut(pattern, " ")
	if r.guard != nil && browserAccessRoute(path, id, role) {
		handler = r.guard(handler, id == "browserWebSocket" || id == "publicStatusEvents")
	}
	if r.commands != nil && browserOperations[id] {
		r.commands[id] = browserCommand{method: method, path: path, handler: handler}
	}
	op := &huma.Operation{Method: method, Path: path, OperationID: id, Summary: operationSummary(id), Responses: map[string]*huma.Response{}}
	schema := func(value any) *huma.Schema { return r.doc.Components.Schemas.Schema(reflect.TypeOf(value), true, "") }
	if input != nil {
		op.RequestBody = &huma.RequestBody{Required: true, Content: map[string]*huma.MediaType{"application/json": {Schema: schema(input)}}}
	}
	response := &huma.Response{Description: http.StatusText(status)}
	if id == "downloadBackup" {
		response.Content = map[string]*huma.MediaType{"application/octet-stream": {Schema: &huma.Schema{Type: "string", Format: "binary"}}}
	}
	if id == "downloadSubscription" {
		response.Headers = map[string]*huma.Param{}
		for header, description := range map[string]string{
			"ETag":                    "Strong validator for the authorized configuration body",
			"Profile-Title":           "UTF-8 subscription name with base64: prefix",
			"Content-Disposition":     "Attachment filename for the selected format",
			"Profile-Update-Interval": "Suggested refresh interval, in hours",
			"Subscription-Userinfo":   "Current subscription billing period in bytes, with optional UTC expiry in Unix seconds",
			"Profile-Web-Page-Url":    "Bearer portal URL, present only when enabled by an administrator",
		} {
			response.Headers[header] = &huma.Param{Description: description, Schema: &huma.Schema{Type: "string"}}
		}
		response.Content = map[string]*huma.MediaType{
			"application/yaml": {Schema: &huma.Schema{Type: "string"}},
			"application/json": {Schema: &huma.Schema{Type: "object"}},
			"text/plain":       {Schema: &huma.Schema{Type: "string"}},
		}
	}
	if output != nil {
		response.Content = map[string]*huma.MediaType{"application/json": {Schema: schema(output)}}
	}
	op.Responses[strconv.Itoa(status)] = response
	if id == "engineAction" {
		op.Responses["200"] = &huma.Response{Description: "Panel metadata applied; no Agent task created", Content: map[string]*huma.MediaType{"application/json": {Schema: schema(EngineLocalApplyResponse{})}}}
	}
	if strings.Contains(path, "{userId}") {
		op.Parameters = append(op.Parameters, &huma.Param{Name: "userId", In: "path", Required: true, Schema: &huma.Schema{Type: "string"}})
	}
	if strings.Contains(path, "{nodeId}") {
		op.Parameters = append(op.Parameters, &huma.Param{Name: "nodeId", In: "path", Required: true, Schema: &huma.Schema{Type: "string"}})
	}
	if strings.Contains(path, "{id}") {
		op.Parameters = append(op.Parameters, &huma.Param{Name: "id", In: "path", Required: true, Schema: &huma.Schema{Type: "string"}})
	}
	if strings.Contains(path, "{engine_id}") {
		op.Parameters = append(op.Parameters, &huma.Param{Name: "engine_id", In: "path", Required: true, Schema: &huma.Schema{Type: "string"}})
	}
	if strings.Contains(path, "{service_id}") {
		op.Parameters = append(op.Parameters, &huma.Param{Name: "service_id", In: "path", Required: true, Schema: &huma.Schema{Type: "string"}})
	}
	if strings.Contains(path, "/subscription-links/{token}") {
		op.Parameters = append(op.Parameters, &huma.Param{
			Name: "token", In: "path", Required: true,
			Description: "Secret subscription bearer token. Keep the full URL private.",
			Schema:      &huma.Schema{Type: "string", Pattern: "^[0-9a-f]{64}$"},
		})
	}
	errors := []int{}
	if role == "scan_hook" {
		op.Security = []map[string][]string{{"scanHookBearer": {}}}
		errors = append(errors, 400, 401, 409, 429, 503)
		op.Description = "Triggers one scan of the configured certificate directory. Accepts only an Authorization bearer, with no Origin, Cookie, query, or body. Partial and failed scans return an error."
	} else if role == "agent" {
		op.Security = []map[string][]string{{"agentBearer": {}}}
		errors = append(errors, 401, 403, 503)
	} else if role != "" {
		op.Security = []map[string][]string{{"cookieAuth": {}}}
		op.Description = "Minimum role: " + role + ". "
		errors = append(errors, 401, 403, 503)
		if method != http.MethodGet {
			op.Parameters = append(op.Parameters, &huma.Param{Name: "X-CSRF-Token", In: "header", Required: true, Schema: &huma.Schema{Type: "string"}})
		}
	}
	if (role != "" && role != "agent" && role != "scan_hook" && method != http.MethodGet) || id == "login" || id == "verifyAccess" || id == "acceptInvitation" || id == "beginPasskeyLogin" || id == "finishPasskeyLogin" {
		op.Parameters = append(op.Parameters, &huma.Param{Name: "Origin", In: "header", Required: true, Description: "Must exactly match the active public origin or an entry in VIORKA_ALLOWED_ORIGINS", Schema: &huma.Schema{Type: "string"}})
	}
	if input != nil {
		errors = append(errors, 400, 413, 415)
	}
	switch id {
	case "checkRealityTarget":
		op.Description += "Checks one public TLS endpoint. Catalog mode tests one built-in domain on port 443 three times. A node probe requires management access and an active negotiated session."
		errors = append(errors, 429)
	case "listProxyServices":
		op.Description += "Lists authorized managed services with fixed-size relay counts by serving, target and draft landing. Counts cover all visible services. Selected returns a visible off-page service for deep links."
		for _, param := range []struct{ name, description string }{
			{"selected", "Deep-linked engine_id/service_id"},
			{"node", "Node ID"}, {"engine", "sing-box, xray, or realm"}, {"status", "running, pending, or attention"},
			{"access", "direct or relayed"}, {"q", "Service, endpoint, preset, or relay search, up to 256 bytes"},
		} {
			op.Parameters = append(op.Parameters, &huma.Param{Name: param.name, In: "query", Description: param.description, Schema: &huma.Schema{Type: "string"}})
		}
		errors = append(errors, 400)
	case "getRelayImpacts":
		op.Parameters = append(op.Parameters, &huma.Param{Name: "rotate_service_id", In: "query", Schema: &huma.Schema{Type: "string"}}, &huma.Param{Name: "restore_previous", In: "query", Schema: &huma.Schema{Type: "boolean"}})
		op.Description = "Review all visible affected relays for the saved engine draft. Pass snapshot as impact_snapshot to engine.apply. On 409 reload and confirm again."
		errors = append(errors, 400, 404, 409, 503)
	case "listRelays", "listRelayEngines":
		if id == "listRelays" {
			op.Description += "Returns authorized relay summaries. Engine and service scopes apply to global counts and options. Filters and sorting precede pagination. Fetch getRelay for diagnostics and getRelayImpacts for review."
			for _, key := range []string{"landing_engine", "service", "entry_engine", "entry_node", "landing", "status", "sort", "q"} {
				desc := map[string]string{"entry_node": "Entry node filter", "landing": "Landing engine_id/service_id filter. Only serving paths qualify as available.", "status": "available, pending or attention", "sort": "attention (default) or name, then ID", "q": "Search up to 256 bytes"}[key]
				op.Parameters = append(op.Parameters, &huma.Param{Name: key, Description: desc, In: "query", Schema: &huma.Schema{Type: "string"}})
			}
		}
		errors = append(errors, 400)
	case "getRelayLanding":
		op.Parameters = append(op.Parameters, &huma.Param{Name: "service", In: "path", Required: true, Schema: &huma.Schema{Type: "string"}})
		errors = append(errors, 404, 409)
	case "createRelay", "editRelay", "getRelay", "deleteRelay", "publishRelay", "probeRelay", "withdrawRelay", "retestRelayPublic":
		errors = append(errors, 404, 409)
		if id == "publishRelay" {
			op.Description += "Review must match the entry Realm revision, working draft and start intent returned in publish_base. "
		}
		if id == "retestRelayPublic" {
			op.Description += "Queues a TCP check of the immutable published public endpoint. The revision and current check_id must match. Distribution resumes after the check passes."
		}
		if id == "probeRelay" {
			op.Description += "Version binds the published route's target revision. Requires a connected engine.relay.probe.v1 session."
		}
		if id == "publishRelay" || id == "withdrawRelay" {
			op.Description += "Version binds the exact draft. The task and distribution change commit together."
		}
	case "getAgentRollout", "startAgentRollout", "controlAgentRollout":
		errors = append(errors, 400, 404, 409)
		op.Description += "A single maintenance window and pinned targets. Each wave waits for successful receipts, heartbeat and fresh fast telemetry. Stop cancels only unsent updates."
		if id == "startAgentRollout" {
			op.Description += " Maximum body size is 65536 bytes. At least one canary is required."
		}
	case "getAgentUpdate":
		errors = append(errors, 400, 404)
		op.Description += "Current management connection, policy and cached official stable release for the node architecture."
	case "startAgentUpdate", "setAgentUpdatePolicy":
		errors = append(errors, 404, 409)
		op.Description += "The automatic policy defaults to disabled. Manual submission pins the version and digest; completion requires a matching Agent result."
	case "publicStatusDirectory":
		errors = append(errors, 404, 409, 429, 503)
		op.Description += "Published nodes in navigation order with alias, online status, group, kind and region."
	case "publicStatus":
		op.Parameters = append(op.Parameters, &huma.Param{Name: "node", In: "query", Description: "Limit the snapshot to this published node.", Schema: &huma.Schema{Type: "string"}})
		errors = append(errors, 404, 409, 429, 503)
		op.Description += "Anonymous snapshot of explicitly published nodes. The overview includes the first three TCP lines or up to eight selected lines. A node snapshot includes all configured lines. Closed pages return 404. Public fields exclude raw addresses, targets and private categories."
	case "publicStatusHistory":
		op.Security = []map[string][]string{{}, {"cookieAuth": {}}}
		errors = append(errors, 400, 401, 404, 429, 503)
		op.Parameters = append(op.Parameters, &huma.Param{Name: "range", In: "query", Schema: &huma.Schema{Type: "string", Default: "1h", Enum: []any{"1h", "6h", "24h", "2d", "7d"}}})
		op.Description += "Available retained history, including samples preceding publication. Anonymous access is limited to 1h, 6h and 24h. The 2d and 7d ranges require a valid console session. Publication is checked for each request."
	case "publicStatusEvents":
		errors = append(errors, 400, 429, 503)
		op.Parameters = append(op.Parameters, &huma.Param{Name: "node", In: "query", Description: "Limit snapshots and deltas to this published node. Live chart resets and patches are included in the node's metric_trends field.", Schema: &huma.Schema{Type: "string"}}, &huma.Param{Name: "view", In: "query", Description: "With node, omit live chart data for history views.", Schema: &huma.Schema{Type: "string", Enum: []any{"summary"}}})
		response.Content = map[string]*huma.MediaType{"text/event-stream": {Schema: &huma.Schema{Type: "string"}}}
		op.Description += "Public SSE events: snapshot establishes or replaces the baseline, delta updates changed public node fields by ID, and withdrawn clears the page. Node updates are batched into fixed two-second windows aligned to the server clock. Detail visitors share demand for the union of viewed published nodes. An overview viewer adds all published nodes. A disabled live stream terminates after its static snapshot."
	case "saveNodeCategories", "previewStatusPage", "publishStatusPage":
		errors = append(errors, 404, 409)
		op.Description += "Request body limit is 128 KiB."
	case "assignNodeCategories":
		errors = append(errors, 404, 409)
		op.Description += "Revision-checked batch assignment; request body limit is 32 KiB."
	case "checkAlertSampling":
		errors = append(errors, 404)
		op.Description += "Read-only advisory. Provide exactly one rule draft (all nodes, specified nodes or categories) or node timing draft (enabled matching rules). Returns windows no longer than the ordinary sampling interval or the longest expected probe snapshot gap. Request body limit is 64 KiB."
	case "getAlertRuleStatus":
		errors = append(errors, 400, 404)
		op.Description += "Returns matching nodes in ID order."
	case "searchEntities":
		op.Parameters = append(op.Parameters, &huma.Param{Name: "q", In: "query", Required: true, Schema: &huma.Schema{Type: "string"}})
		op.Description += "Returns up to eight visible matches per entity type. Only administrators can search subscription members."
		errors = append(errors, 400)
	case "saveAlertSettings":
		errors = append(errors, 409)
		op.Description += "Revision-checked configuration replacement. Request body limit is 512 KiB. Credentials are write-only. If supplied, expected_cancellations checks reviewed channel counts in the same transaction. A mismatch returns 409 alert_queue_changed."
	case "testAlertChannel":
		errors = append(errors, 404, 409)
		op.Description += "Queues a test notification for the saved channel."
	case "getRoutingGeoCatalog":
		op.Description += "Immutable sing-box catalog snapshot used by draft validation. Each source contains its pinned SagerNet commit, sorted remote rule-set codes and separate built-in codes."
	case "downloadSubscription":
		var formats []any
		for _, format := range subscription.Formats() {
			formats = append(formats, format)
		}
		errors = append(errors, 400, 403, 404, 406, 409, 429, 503)
		op.Parameters = append(op.Parameters,
			&huma.Param{Name: "If-None-Match", In: "header", Description: "Return 304 if the current authorized configuration matches", Schema: &huma.Schema{Type: "string"}},
			&huma.Param{Name: "format", In: "query", Description: "Optional explicit format allowed by an enabled selected rule", Schema: &huma.Schema{Type: "string", Enum: formats}},
			&huma.Param{Name: "client_version", In: "query", Description: "sing-box core version to use when the User-Agent does not include one", Schema: &huma.Schema{Type: "string"}},
			&huma.Param{Name: "viorka-profile", In: "query", Description: "Set to 1 with Surge to install a full profile instead of an external policy list", Schema: &huma.Schema{Type: "string", Enum: []any{"1"}}})
		op.Description += "Returns a client configuration or proxy list in the selected format. User-Agent selects the format and indicates client compatibility. The path token authenticates the request. The owner and node export permissions are rechecked for each download. Browser document navigation to a link without query parameters opens the member portal. Responses are no-store."
		op.Responses["304"] = &huma.Response{Description: "Authorized configuration unchanged", Headers: response.Headers}
		op.Responses["302"] = &huma.Response{
			Description: "Open the member portal with the bearer token in the URL fragment",
			Headers:     map[string]*huma.Param{"Location": {Schema: &huma.Schema{Type: "string"}}},
		}
	case "getMemberGrantLink", "getPortalGrantLink":
		errors = append(errors, 400, 404, 409)
		if id == "getPortalGrantLink" {
			errors = append(errors, 403, 429)
			op.Description += "Authenticated portal requests write a redacted access record with format link and are excluded from download counts. "
		}
		op.Description += "Returns one authorized client URI for the member after checking subscription quota, owner permissions and applied credentials. For an assigned Realm route, the engine and service IDs identify the entry engine and route. The relay quota and verified serving path are also checked. Responses are private and no-store."
	case "getMemberTraffic", "getPortalTraffic":
		errors = append(errors, 400, 404)
		if id == "getPortalTraffic" {
			errors = append(errors, 429, 503)
			op.Description += "Only the active bearer token identifies the member. Disabled members and revoked links return 404. Quota expiry or exhaustion does not block this read. "
		}
		op.Description += "Returns one quota's hourly or daily billed usage within the last 2160 UTC hours, including the current hour. The calendar uses the requested timezone. End times are exclusive. Decimal byte strings are null without a reading. Estimated and delayed bytes are subsets of the total. Elapsed hours exclude the current hour. Responses are private and no-store."
		op.Parameters = append(op.Parameters,
			&huma.Param{Name: "kind", In: "query", Schema: &huma.Schema{Type: "string", Default: "subscription", Enum: []any{"subscription", "relay"}}},
			&huma.Param{Name: "granularity", In: "query", Schema: &huma.Schema{Type: "string", Default: "day", Enum: []any{"day", "hour"}}},
			&huma.Param{Name: "tz", In: "query", Schema: &huma.Schema{Type: "string", Default: "UTC", Enum: []any{"UTC", "Asia/Shanghai"}}},
			&huma.Param{Name: "range", In: "query", Description: "Daily queries only. Defaults to 7d.", Schema: &huma.Schema{Type: "string", Enum: []any{"7d", "30d", "month"}}},
			&huma.Param{Name: "month", In: "query", Description: "Only with range=month. Defaults to the current month.", Schema: &huma.Schema{Type: "string", Pattern: "^[0-9]{4}-(0[1-9]|1[0-2])$"}},
			&huma.Param{Name: "date", In: "query", Description: "Required for hourly queries only.", Schema: &huma.Schema{Type: "string", Format: "date"}})
	case "getMemberPortal":
		errors = append(errors, 400, 404, 409, 429, 503)
		op.Description += "Reads the member's subscription links, quotas and assigned service status using the path token. Revoked or rotated links and disabled members return 404. Quota expiration and exhaustion remain visible in the snapshot. Responses are no-store."
	case "listRelayLandings", "listMemberServiceCandidates", "listSubscriptionRecoveries":
		errors = append(errors, 400, 404, 409)
		if id != "listSubscriptionRecoveries" {
			op.Parameters = append(op.Parameters, &huma.Param{Name: "q", In: "query", Description: "Case-insensitive search before pagination", Schema: &huma.Schema{Type: "string"}})
		}
	case "listTemplateAffectedSubscriptions":
		errors = append(errors, 400, 404)
	case "getSubscriptionTemplateVersion":
		errors = append(errors, 400, 404)
		op.Parameters = append(op.Parameters, &huma.Param{Name: "version", In: "path", Required: true, Schema: &huma.Schema{Type: "integer", Minimum: ptrFloat(1)}})
	case "compareSubscriptionTemplate", "listSubscriptionTemplateHistory", "restoreSubscriptionTemplateVersion":
		errors = append(errors, 400, 404, 409)
		if id == "compareSubscriptionTemplate" {
			op.Description += "Compares the current and proposed output using redacted node inputs. Request body limit is 1 MiB."
		}
	case "listSubscriptionRules", "testSubscriptionRules", "createSubscriptionRule", "updateSubscriptionRule", "swapSubscriptionRules", "deleteSubscriptionRule":
		errors = append(errors, 400, 404, 409)
		op.Description += "User-Agent conditions choose a client format, not an identity. Changes are administrator-only, version-checked, and require confirmation when multiple subscriptions reference the rule."
	case "getMemberSubscriptionLink", "rotateMemberSubscription", "revokeMemberSubscription":
		errors = append(errors, 400, 404, 409)
		op.Description += "Manage the personal subscription download link. Rotation and revocation use the current subscription version. Revocation leaves downloaded service credentials active."
	case "getSubscriptionRecovery", "checkSubscriptionRecovery", "adoptSubscriptionRecovery", "confirmSubscriptionEndpoint":
		errors = append(errors, 400, 404, 409)
		op.Description += "After snapshot restore, a node manager initiates an authenticated read-only Agent check. A mismatch requires explicit adoption and export permission. Public endpoints require separate confirmation and are not connectivity-tested."
	case "listPortAllocations", "listAvailablePorts":
		errors = append(errors, 400, 403, 404)
	case "updatePortAllocation", "createPortAllocation", "deletePortAllocation", "importPortAllocations":
		errors = append(errors, 400, 403, 404, 409)
	case "listRegistrationTokens":
		errors = append(errors, 400, 404)
		op.Description += "Ascending ID order. Optional category_ids reference the current node category catalog. Token secrets are omitted."
	case "listRegistrationRecords":
		errors = append(errors, 400, 404)
		op.Description += "Ascending ID order. Registration records retain deleted-node tombstones."
	case "createRegistrationToken":
		errors = append(errors, 400, 409)
		op.Description += "Administrator-only batch registration credential for 1–720 hours and 1–10000 new identities. Optional categories select or create one group and multiple tags in the same transaction. Supplying categories advances the catalog revision once. A stale revision returns 409 category_conflict without creating a token. Renames follow the category ID and deletion removes the default. The secret is encrypted at rest and can be retrieved until expiry or revocation. Request body limit is 128 KiB."
	case "revokeRegistrationToken":
		errors = append(errors, 404, 409)
		op.Description += "Revocation blocks registration and secret retrieval, preserving existing nodes and their categories."
	case "getRegistrationTokenValue":
		errors = append(errors, 400, 404, 503)
		op.Description += "Returns the secret with Cache-Control: no-store. Missing, expired or revoked tokens return 404. Token lists never include secrets."
	case "registerAgent":
		errors = append(errors, 401, 409, 429, 503)
		op.Description += "Accepts single-node and batch registration tokens with optional managed engine recovery. Single-node tokens bind the existing node and preserve its name. Batch tokens atomically create an offline node and independent identity with the token's current group and tags. Same token/key retries are idempotent while valid, even at batch quota, and preserve later category edits. Batch name: explicit name or prefix + hostname, generated fallback if absent. Request body limit: 3 MiB."
	case "saveNodeSettings":
		errors = append(errors, 400, 404, 409, 503)
		op.Description += "Atomically update the supplied settings. Node type updates compare expected_kind. A domain update compares expected_domain and accepts an empty string to clear the default public hostname. Billing and telemetry use their respective revisions. Omitted groups are preserved. Only telemetry changes notify the Agent. Up to 30 TCP probe targets. Request body limit is 64 KiB."
	case "saveNodeBilling":
		errors = append(errors, 404, 409)
		op.Description += "Replace rental billing using the billing revision. Supply expires_on and time_zone for local 23:59:59, or keep_expiry to preserve it. Omission clears the expiry. JPY accepts integers, CNY/USD/EUR accept up to two fractional digits. Expiry has no operational effect."
	case "renameNode":
		errors = append(errors, 404, 409)
		op.Description += "Compare expected_name before changing the display name. Does not change hostname, credentials or node ID."
	case "browserWebSocket":
		op.Description += "Browser multiplexed JSON requests and subscriptions. Requires an allowed Origin and a CSRF-authenticated hello before commands. See docs/BROWSER_WS.md for message contracts."
		errors = append(errors, 400, 429)

	case "listSessions":
		errors = append(errors, 400)
		op.Description += "Own sessions only; created_at and ID descending. Each record includes the latest 100 distinct IPs and first/last use timestamps. Expired records derive ended_at from expiry. User-Agent is client-reported, at most 2048 bytes."
	case "revokeSession", "removePasskey", "renamePasskey", "listPasskeys":
		errors = append(errors, 404, 409)
		op.Description += "Own resources only. Passkey public key material is never returned."
	case "beginPasskeyLogin", "finishPasskeyLogin", "beginPasskeyRegistration", "finishPasskeyRegistration":
		errors = append(errors, 401, 403, 409, 429, 503)
		op.Description += "WebAuthn with required user verification. RP ID is the configured public-origin hostname; only that origin is accepted by WebAuthn. Challenge cookie is HttpOnly, SameSite=Strict, five-minute and single-use. Registration is bound to the current session and requires password verification at begin; maximum 20 keys per user. Login begins without a username and resolves the signed assertion against the discoverable credential owner. Ceremony failures require a new begin."
		if id == "beginPasskeyLogin" {
			op.Description += " Login-only verification requires a single-use Turnstile token for action login. Site-wide protection accepts the access cookie instead."
		}

	case "listCertificates":
		op.Description += " Use status=preset without node_id for valid panel target certificates. Use status=available with node_id for the granted versions usable by the node. Both return the effective DNS names and expiry. The optional sni filter limits results to certificates covering a specific hostname."
		for _, key := range []string{"source", "status", "query", "node_id", "sni"} {
			op.Parameters = append(op.Parameters, &huma.Param{Name: key, In: "query", Schema: &huma.Schema{Type: "string"}})
		}
		errors = append(errors, 400)
	case "deployCertificate", "reconcileCertificateNode":
		op.RequestBody.Required = false
		errors = append(errors, 404, 409)
	case "revokeCertificateVersion", "getCertificate", "setCertificateGrants", "deleteCertificate", "previewCertificateVersion", "uploadCertificateVersion", "createCertificate", "updateCertificateScanner", "runCertificateScan":
		errors = append(errors, 400, 404, 409)
	case "copyProtocolPreset", "deleteProtocolPreset", "listProtocolPresets", "createProtocolPreset", "getProtocolPreset", "previewProtocolPreset", "updateProtocolPreset":
		errors = append(errors, 400, 404, 409)
		op.Description += "Instance-wide non-secret VLESS, Shadowsocks, SOCKS5, HTTP proxy, Hysteria2 and TUIC v5 presets. SOCKS5 and HTTP proxy use plain TCP with per-service username/password authentication on sing-box and Xray. Deployment requires engine.inbound.socks5.v1 for SOCKS5 and engine.inbound.http.v1 for HTTP proxy. QUIC presets require TLS and a UDP port. An optional certificate_id binds a panel certificate. A replacement must stay within the original DNS scope. Each service supplies a concrete server_name covered by its certificate. Hysteria2 runs on sing-box and Xray. TUIC requires sing-box. QUIC services require engine.certificate.v1 and an authorized, versioned panel certificate. Shadowsocks presets store a TCP port and encryption method for sing-box and Xray. Deployment requires the negotiated engine.inbound.shadowsocks.v1 capability. The protocol is fixed at creation. Creation does not deploy. Updates require a server-generated impact confirmation and a content digest concurrency check. Only changed effective engine configurations advance their target revision. Offline nodes receive no new tasks; online gateway reconciliation applies the latest target. All referenced nodes require management permission; a preview is bounded to 500 engines. Names are unique. Only referenceable presets can populate existing engine drafts. reference_issues maps each engine to its rejection reason; an empty reason allows reference with the current execution adapter."
		if id == "createProtocolPreset" {
			op.Description += " Empty REALITY short_ids generates and persists two distinct 16-character hexadecimal IDs; supplied IDs are preserved."
		}
		if id == "listProtocolPresets" {
			op.Parameters = append(op.Parameters,
				&huma.Param{Name: "q", In: "query", Schema: &huma.Schema{Type: "string"}, Description: "Case-insensitive substring of the displayed name, protocol, port, parameter summary, transport, security or fingerprint. Up to 256 UTF-8 bytes."},
				&huma.Param{Name: "compat", In: "query", Schema: &huma.Schema{Type: "string", Enum: []any{"referenceable", "archived"}}})
			op.Description += " Ordered by ID ascending. Unknown/repeated query parameters are rejected."
		}

	case "listOutbounds":
		errors = append(errors, 400)
		op.Parameters = append(op.Parameters,
			&huma.Param{Name: "q", In: "query", Schema: &huma.Schema{Type: "string"}, Description: "Case-insensitive substring of the name, server:port or displayed protocol. Up to 256 UTF-8 bytes. Credentials are never searched."},
			&huma.Param{Name: "protocol", In: "query", Schema: &huma.Schema{Type: "string", Enum: []any{"vless", "socks", "http", "shadowsocks"}}})
		op.Description += " Ordered by ID ascending. Unknown/repeated query parameters are rejected."

	case "nodeEngineCatalog", "refreshNodeEngineCatalog":
		errors = append(errors, 404, 503)
		op.Description += "Stable engine versions for this node architecture and negotiated capabilities, newest first. Refresh checks official repositories and preserves the last successful catalog on failure."
	case "getEngineConfiguration", "listEngines", "getEngine", "installEngine", "saveEngineDraft", "engineAction", "grantEngineAccess", "retryEngineSync":
		if id == "saveEngineDraft" {
			op.Description += "JSON request body limit: 8388608 bytes (8 MiB). "
		}
		if id == "engineAction" {
			op.Description += "Metered sing-box uninstall requires all personal grants to be withdrawn and final counters settled. Disabling or removing a published shared listener checks that listener. A 409 distinguishes assigned subscriptions (singbox_service_in_use), withdrawal or settlement (singbox_withdrawal_pending), unresolved grant changes (singbox_user_sync_pending), and quota policy changes (singbox_admission_pending). "
		}
		if id == "listEngines" {
			op.Description += "Returns summaries only: runtime/sync state, draft_version, desired/observed revisions and service_count. Read /engines/{id} for the selected configuration. Both enforce node engine access."
		}
		errors = append(errors, 400, 404, 409)
		op.Description += "Engine access is node-scoped; administrator ownership is explicit. Execution requires online " + v1.EngineCapability + " Agent. 202 is acceptance only; poll task state. Draft writes are version-conditional and do not deploy."
	case "startManagedEngineRecovery", "previewManagedEngineRecovery", "confirmManagedEngineRecovery":
		errors = append(errors, 400, 404, 409)
		op.Description += "Administrator only. A capable online Agent reads the original managed engine without changing the running service. A successful preview carries no credentials. The initiating administrator confirms within the task deadline. Confirmation preserves the engine ID and is idempotent."
	case "listTasks":
		errors = append(errors, 400)

		length := 128
		op.Parameters = append(op.Parameters,
			&huma.Param{Name: "state", In: "query", Schema: &huma.Schema{Type: "string", Default: "all", Enum: []any{"all", "queued", "dispatched", "accepted", "running", "succeeded", "failed", "cancelled", "rolled_back"}}},
			&huma.Param{Name: "node_id", In: "query", Description: "Filter tasks by node ID", Schema: &huma.Schema{Type: "string", MaxLength: &length}},
			&huma.Param{Name: "operation", In: "query", Description: "Filter by operation. relay.probe includes all relay probes, including healthy and pending automatic checks. engine.inspect excludes relay probes.", Schema: &huma.Schema{Type: "string"}},
			&huma.Param{Name: "q", In: "query", Description: "Case-insensitive search across task ID, node ID, node name and operation", Schema: &huma.Schema{Type: "string", MaxLength: &length}},
			&huma.Param{Name: "since", In: "query", Description: "Inclusive RFC3339 lower bound on created_at", Schema: &huma.Schema{Type: "string", Format: "date-time"}},
			&huma.Param{Name: "until", In: "query", Description: "Inclusive RFC3339 upper bound on created_at", Schema: &huma.Schema{Type: "string", Format: "date-time"}})
		op.Description += "Instance-wide tasks, newest first by created_at and ID descending. By default, pending automatic relay probes and those with both checks passed are omitted before pagination. Relay probes retain operation engine.inspect and include relay_probe metadata. Unknown/repeated query parameters and invalid filters return 400."
	case "taskSummary":
		errors = append(errors, 400)
		op.Description += "Counts tasks created within the returned UTC 24-hour window. Retries count as one task. success_rate is succeeded/(succeeded+failed)*100, null without completed outcomes. active counts all queued/dispatched/accepted/running tasks regardless of creation time. Rejects query parameters."
	case "saveBackupPolicy", "deleteBackup", "downloadBackup", "getBackupPolicy":
		errors = append(errors, 400, 404, 409)
		op.Description += "Backup policy uses a separate revision. Five-field Cron uses UTC. Zero retention days or copies disables that limit. S3 secret is never returned; an empty secret on update preserves the stored value. Downloads contain encrypted bytes only. Pending restore targets cannot be deleted."
	case "listBackups":
		errors = append(errors, 400, 404)
		op.Description += "Newest first by start time and ID descending."
	case "getAgentUserAgent", "saveAgentUserAgent":
		op.Description += "Global Agent header policy. Node matches use authenticated WSS handshakes. Separate pre-authentication request counters are scoped to this revision and process. No header values are returned."
		if id == "saveAgentUserAgent" {
			op.Description += " Configure starts observation. Prepare both headers before activation. Retire only after checking reconnections. Revision must match."
			errors = append(errors, 409)
		}
	case "getAgentUserAgentSecret":
		errors = append(errors, 400)
		op.Description += "Administrator-only no-store response with configured values and the Cloudflare WAF block expression for the active Panel host."
	case "getTurnstileSettings", "saveTurnstileSettings":
		op.Description += "The enabled switch protects first visits to all browser pages. The independent login_enabled switch protects password and passkey login. A valid site-wide clearance also satisfies login protection. The secret is write-only. An omitted or empty secret preserves the saved value."
		if id == "saveTurnstileSettings" {
			errors = append(errors, 409)
		}
	case "saveSettings":
		errors = append(errors, 400, 404, 409, 429)
		op.Description += "Up to 30 global TCP probe targets. List views default to the first three targets per node. Select up to eight addresses in tcp_probe_display_targets. An empty array hides all lines in lists. Request body limit is 64 KiB."
	case "revokeRecoveryOrphanUser":
		errors = append(errors, 400, 404, 409)
		op.Description += "Select one identity from a completed node inventory. Requires node management and export permission, the observed grant version and explicit confirmation. The response records the intent. Node confirmation removes the item."
	case "rotateMemberGrant":
		errors = append(errors, 400, 404, 409)
		op.Description += "Rotate the member’s credential for this shared service. The current grant version is required. Export resumes after the node confirms the new credential."
	case "listMembers":
		errors = append(errors, 400)
		op.Parameters = append(op.Parameters,
			&huma.Param{Name: "q", In: "query", Description: "Case-insensitive substring search across username, email, and bound tag names", Schema: &huma.Schema{Type: "string"}},
			&huma.Param{Name: "status", In: "query", Schema: &huma.Schema{Type: "string", Enum: []any{"all", "healthy", "attention", "quota", "inactive"}}},
			&huma.Param{Name: "tags", In: "query", Description: "Comma-separated member tag IDs to filter by", Schema: &huma.Schema{Type: "string"}},
			&huma.Param{Name: "tag_mode", In: "query", Description: "Whether to match any or all specified tags", Schema: &huma.Schema{Type: "string", Enum: []any{"any", "all"}}},
			&huma.Param{Name: "untagged", In: "query", Description: "When true, return only members without tags (mutually exclusive with tags)", Schema: &huma.Schema{Type: "boolean"}})
		op.Description += "Lists ordinary members with personal subscription summaries, dual quotas, and tags. Search, status, and tag filters apply before pagination. Results are ordered by creation time then ID, both descending. Category counts cover all members."
	case "listMemberTags":
		op.Description += "Lists all subscription member tags with live member counts."
	case "createMemberTag", "updateMemberTag", "deleteMemberTag", "setMemberTags", "batchUpdateMemberTags":
		errors = append(errors, 400, 404, 409)
		op.Description += "Administrator-only member tag management operation."
	case "claimRestoredMemberSubscription", "onboardMember", "getMember", "setMemberStatus", "activateMemberSubscription", "lockdownMemberSubscription", "addMemberGrant", "removeMemberGrant", "updateMemberSubscription", "deleteMemberSubscription", "listMemberSubscriptionAccess", "clearMemberSubscriptionAccess":
		errors = append(errors, 400, 404, 409)
		op.Description += "Administrator-only unified member and personal subscription lifecycle operation."
	case "listProxyServiceGrants":
		errors = append(errors, 400, 404)
		op.Description += "Lists members authorized on a managed proxy service along with per-user credential versions and metering freshness."
	case "updateMemberAllocation":
		errors = append(errors, 404, 409)
		op.Description += "Updates a member’s dual quotas and exclusive relay assignments atomically. Relay and subscription usage have separate byte limits and UTC monthly reset days. A zero limit is unlimited. Expiry dates are inclusive."
	case "createBackup":
		errors = append(errors, 400, 404, 409, 503)
		op.Parameters = append(op.Parameters, &huma.Param{Name: "Idempotency-Key", In: "header", Description: "Reuse for retries by the same administrator while the record exists.", Schema: &huma.Schema{Type: "string", Pattern: "^[A-Za-z0-9._-]{1,128}$"}})
		op.Description += "Returns 202 after persisting a running record. A replay returns the current record. A competing operation returns 409 backup_busy. Refresh listBackups on the administrator-only backup.updated WebSocket change and on reconnect."
	case "inviteUser", "removeUser", "changeUserRole", "restoreBackup", "cancelRestore":
		errors = append(errors, 400, 404, 409, 429)
	case "changePassword":
		errors = append(errors, 400, 409, 429)
	case "acceptInvitation":
		errors = append(errors, 401, 403, 409, 429, 503)

	case "accessOptions":
		errors = append(errors, 429, 503)
		op.Description += "Returns the site key for action access when a browser first needs clearance, or an empty string when it may proceed."
	case "verifyAccess":
		errors = append(errors, 400, 403, 429, 503)
		op.Description += "Validates the token for action access and issues a host-only HttpOnly session cookie valid for up to 12 hours."
	case "loginOptions":
		errors = append(errors, 403, 429, 503)
		op.Description += "Returns the site key for login-only verification, or an empty string after site-wide clearance or when login verification is disabled."
	case "ready":
		errors = append(errors, 503)
	case "login":
		errors = append(errors, 401, 403, 429, 503)
		op.Description += "Login-only verification requires a single-use Turnstile token for action login. Site-wide protection accepts the access cookie instead. Creates a 12-hour session, allowing concurrent devices and retaining login history. Returns an HttpOnly viorka_session cookie."
		response.Headers = map[string]*huma.Param{"Set-Cookie": {Schema: &huma.Schema{Type: "string"}, Description: "viorka_session; HttpOnly; SameSite=Strict; Secure on HTTPS"}}
	case "resetEnrollment":
		errors = append(errors, 400, 404, 409)
		op.Description += "Explicitly resets a disconnected node for registration, revoking credentials, sessions and challenges. Preserves node ID, drafts, metrics, tasks and audit history. Invalidates managed engine observations and withholds dispatch of configuration changes and subscription export until an authenticated engine inspection. Rejects online/connecting nodes and unfinished tasks with 409 reenrollment_conflict. Returns a single-use 15-minute token. Records node.enrollment.reset atomically."
	case "renewEnrollment":
		errors = append(errors, 400, 404, 409)
		op.Description += "Replaces the unused enrollment token for an existing pending node. The new single-use token expires after 15 minutes; old tokens immediately stop working. Records node.enrollment.renew atomically. Returns 409 for registered or disabled nodes and 404 for missing nodes. Plaintext is returned only in this response."
	case "createNode":
		errors = append(errors, 409)
		op.Description += "Atomically creates a pending node, a 15-minute single-use token and optional domain, categories, rental billing and monthly traffic settings. The returned id is the node ID and the token is returned only once. Selecting or creating categories requires the current catalog revision and advances it once. A stale revision returns 409 category_conflict without creating a node. Supply a price or an expiry date or both in billing. Rental expiry has no operational effect. Omit traffic to keep the default settings. Request body limit is 128 KiB."
	case "enrollAgent":
		errors = append(errors, 401, 409, 429, 503)
		op.Description = "Binds the existing node identified by the token to an Ed25519 identity without creating another node. Same token and public key may retry before expiry; a different key cannot reuse it."
	case "agentChallenge":
		errors = append(errors, 401, 429, 503)
		op.Description = "Creates a one-minute challenge bound to the node and Panel origin."
	case "getNodeMeterHealth":
		errors = append(errors, 400, 404)
		op.Description += "Admin-only snapshot of current node billing meters. A sample must be in the current billing period and no more than ten minutes old. The final two minutes are an early warning. Impact counts deduplicate users and services (including dependent relay routes) requiring expired meters across all pages. Used bytes are per user and quota kind, not additive across services."
	case "getTelemetrySettings", "getTelemetrySettingsStatus", "saveTelemetrySettings":
		if id == "getTelemetrySettings" {
			op.Description += "Returns desired settings with status containing the latest Agent confirmation. Compare its revision with desired; a prior confirmation does not imply the new target is applied."
		}
		errors = append(errors, 400, 404)
		if id == "saveTelemetrySettings" {
			op.Description += "Up to 30 TCP probe targets. Request body limit is 64 KiB. "
			errors = append(errors, 409)
		}
		op.Description += "Telemetry v3 desired settings and revision space. Retired Agent settings endpoints are not available. C=1..60 (default 30), R=30..180 (default 60), W=1..5 (default 2). C and R are independent, including C>R. PUT requires the current revision and returns the incremented revision; application remains pending until the Agent confirms. Saving does not enable v3 capability. History uses fixed 30-second buckets. Query parameters are rejected."
	case "agentSession":
		errors = append(errors, 401, 429, 503)
		op.Description = "Consumes a challenge once and returns a 15-minute bearer token."
	case "revokeEnrollment", "revokeNode", "getTask", "nodeMetrics":
		errors = append(errors, 404)
	case "getNode":
		errors = append(errors, 400, 404)
		op.Description += "Returns persisted node inventory and the latest monitoring summary. Offline metrics are marked stale. No credentials or complete configuration are returned."
	case "checkSingboxMetering":
		errors = append(errors, 400, 404, 409, 429, 504)
		op.Description += "Requests one management WebSocket reconnect on an idle node and waits up to 20 seconds for a fresh authenticated Agent handshake. Returns the sing-box shared-user capability saved from the new handshake. Running proxy processes continue. Full kernel and permission checks occur when metering is enabled."
	case "cancelTask", "transferSubscriptionOwnership", "listNodeEngineAccess", "listUserEngineAccess", "removeNodeEngineAccess", "removeUserEngineAccess":
		errors = append(errors, 400, 404, 409)
	case "deleteNode":
		errors = append(errors, 400, 404, 409)
		op.Description += "Permanently removes Panel node records, enrollment token, Agent credentials/sessions/challenges, addresses, port records, terminal tasks, notifications and metric history. Preserves audit records and records node.delete atomically. Disconnects the management session; does not uninstall Agent or modify services on the host. Returns 409 node_tasks_active for unfinished tasks, or node_in_use for observed engines, active relay references or non-engine revisions. Missing nodes return 404."
	case "batchDeleteNodes":
		errors = append(errors, 400, 413, 415)
		op.Description += "Deletes 1 to 256 unique nodes with an audit record for each deletion. Request body limit is 64 KiB. By default, single-node deletion checks apply, including unfinished tasks (node_tasks_active) and dependencies (node_in_use). With retire_offline=true, only disconnected offline or disabled nodes qualify. This mode removes Panel records for services, relay routes originating on the node and unfinished tasks. It rejects other node states and connecting Agents (node_not_offline). Selected landings blocked by relay dependencies are rechecked together in one transaction. Outside entries (node_relay_landing) or a concurrent reconnection or removal (node_group_changed) prevent that group from being removed. Neither mode uninstalls the Agent or stops services on the host. Successful IDs appear in deleted_ids. Rejections and missing nodes (not_found) appear in failed."
	case "overview":
		errors = append(errors, 400, 503)
		op.Description = "首页真实统计。节点及任务沿用实例级读取权限，代理服务及配置提醒按节点引擎授权过滤。成功率沿用任务中心近 24 小时口径。关注事项最多 10 条。"
	case "overviewTraffic":
		errors = append(errors, 400, 503)
		op.Description = "按日记录起始日期归组，范围包含今日。统计当前在线或离线的已注册节点，不拆分日累计；缺报为 null，部分上报保留已知累计并标记 partial。当前日超过 5 分钟未更新、历史日未结束采样及非零质量标记均为 partial。字节数为十进制字符串。"
		op.Parameters = append(op.Parameters, &huma.Param{Name: "range", In: "query", Required: true, Schema: &huma.Schema{Type: "string", Enum: []any{"day", "week", "month"}}}, &huma.Param{Name: "timezone", In: "query", Schema: &huma.Schema{Type: "string", Default: "UTC"}, Description: "IANA 时区，默认 UTC"})
	case "nodeDailyTraffic", "publicStatusDailyTraffic":
		errors = append(errors, 400, 404, 503)
		public := op.OperationID == "publicStatusDailyTraffic"
		op.Description = "Daily totals by interval start in the current node timezone. Calendar dates are inclusive. Counters are decimal strings and missing days are omitted. More than 1024 intervals returns HTTP 400 (daily_traffic_range_too_large)."
		if public {
			errors = append(errors, 429)
			op.Description += " Requires a published node and enabled access. Months are clipped to the configured lookback including today. Data may precede publication."
		} else {
			op.Description += " Without range, return intervals intersecting [start,end) or the current interval if both are omitted. RFC3339 bounds must be paired and span at most 366 days."
			op.Parameters = append(op.Parameters, &huma.Param{Name: "start", In: "query", Schema: &huma.Schema{Type: "string", Format: "date-time"}}, &huma.Param{Name: "end", In: "query", Schema: &huma.Schema{Type: "string", Format: "date-time"}})
		}
		op.Parameters = append(op.Parameters,
			&huma.Param{Name: "range", In: "query", Required: public, Schema: &huma.Schema{Type: "string", Enum: []any{"7d", "30d", "month"}}},
			&huma.Param{Name: "month", In: "query", Description: "Only for range=month. Defaults to the current month.", Schema: &huma.Schema{Type: "string", Pattern: "^[0-9]{4}-(0[1-9]|1[0-2])$"}},
		)
	case "nodeTCPProbeHistory":
		errors = append(errors, 400, 404, 503)
		op.Parameters = append(op.Parameters,
			&huma.Param{Name: "range", In: "query", Schema: &huma.Schema{Type: "string", Enum: []any{"1h", "6h", "24h", "2d", "7d"}, Default: "1h"}},
			&huma.Param{Name: "start", In: "query", Schema: &huma.Schema{Type: "string", Format: "date-time"}},
			&huma.Param{Name: "end", In: "query", Schema: &huma.Schema{Type: "string", Format: "date-time"}},
			&huma.Param{Name: "target", In: "query", Schema: &huma.Schema{Type: "string"}},
			&huma.Param{Name: "period_seconds", In: "query", Schema: &huma.Schema{Type: "integer", Enum: []any{60, 300, 900, 3600}}})
		op.Description = "Returns TCP probe snapshots for the node's currently configured host:port targets, including inherited global targets. A valid target outside this set returns 200 with empty points. Query the last 168 hours with range or explicit start/end. Range defaults to 1h. The default resolutions for 1h/6h/24h/2d/7d are 60/300/900/900/3600 seconds. period_seconds overrides the resolution. Each of up to 240 UTC display buckets contains the latest stored snapshot matching the requested targets, with only matching probes and the original sampled_at. Per-target extrema give the minimum and maximum observed latency and maximum window loss. Latency extrema are omitted when no window returned a latency. Empty buckets are omitted. bucket_start is UTC Unix seconds."
	case "nodeMetricHistory":
		errors = append(errors, 400, 404, 503)
		op.Parameters = append(op.Parameters, &huma.Param{Name: "range", In: "query", Schema: &huma.Schema{Type: "string", Enum: []any{"10m", "1h", "6h", "24h", "2d", "7d"}, Default: "1h"}})
		op.Parameters = append(op.Parameters, &huma.Param{Name: "period_seconds", In: "query", Schema: &huma.Schema{Type: "integer", Enum: []any{60}}, Description: "Optional 60-second aggregation for range=10m; returns the last ten completed UTC minutes."})
		op.Description = "Typed history from fixed 30-second buckets over at most 168 hours. CPU/RAM-used/Swap-used retain independent sums and counts; rate/socket/device peaks retain maxima and counts; capacity/counters/load retain their original observation times. Missing values are null; slow-only buckets do not invent fast samples. Large byte counters are decimal strings. Complete base buckets beginning within the requested range are merged without interpolation. Resolution: 30 seconds for 10m and 1h, 180 for 6h, 720 for 24h, 1440 for 2d, 3600 for 7d. Maximum 169 points."
	case "createTask":
		errors = append(errors, 404, 409)
		op.Description += "Persists node.inspect and returns 202. Acceptance is not execution success; inspect the task state for its outcome."
	case "listAuditLogs":
		errors = append(errors, 400)

		length := 128
		op.Parameters = append(op.Parameters,
			&huma.Param{Name: "kind", In: "query", Schema: &huma.Schema{Type: "string", Default: "all", Enum: []any{"all", "user", "system"}}},
			&huma.Param{Name: "actor", In: "query", Description: "Case-insensitive actor username or ID filter", Schema: &huma.Schema{Type: "string", MaxLength: &length}},
			&huma.Param{Name: "action", In: "query", Description: "Exact action key or trailing-dot category prefix (e.g. engine.)", Schema: &huma.Schema{Type: "string", MaxLength: &length}},
			&huma.Param{Name: "resource_type", In: "query", Description: "Exact resource_type filter", Schema: &huma.Schema{Type: "string"}},
			&huma.Param{Name: "q", In: "query", Description: "Case-insensitive search across ID, actor, action, resource and source IP", Schema: &huma.Schema{Type: "string", MaxLength: &length}},
			&huma.Param{Name: "since", In: "query", Description: "Inclusive RFC3339 lower bound on created_at", Schema: &huma.Schema{Type: "string", Format: "date-time"}},
			&huma.Param{Name: "until", In: "query", Description: "Inclusive RFC3339 upper bound on created_at", Schema: &huma.Schema{Type: "string", Format: "date-time"}})
		op.Description += "Newest first by created_at and ID descending. System records have no actor_id. Does not expose summary_json."
	case "listNodeOptions":
		errors = append(errors, 400)
		length := 256
		op.Parameters = append(op.Parameters, &huma.Param{Name: "q", In: "query", Description: "Literal substring of a node name or ID, up to 256 UTF-8 bytes without control characters.", Schema: &huma.Schema{Type: "string", MaxLength: &length}})
		op.Description += "Returns only node IDs and names, ordered by ID."
	case "listNodes", "listUsers", "listNodeTasks":
		if id == "listNodes" {
			// Huma cannot infer nullable object references from Go pointers.
			summary := r.doc.Components.Schemas.SchemaFromRef(schema(monitoring.MetricSummary{}).Ref)
			for _, name := range []string{"daily_traffic", "tcp_probes"} {
				summary.Properties[name] = &huma.Schema{AnyOf: []*huma.Schema{summary.Properties[name], {Type: huma.TypeNull}}}
			}
			op.Parameters = append(op.Parameters, &huma.Param{Name: "metrics", In: "query", Description: "Include compact list metrics when available. Set false for inventory-only reads.", Schema: &huma.Schema{Type: "boolean", Default: true}})
			op.Description += "The optional metrics object is the same summary used by list subscriptions. Read /nodes/{id}/metrics for the monitoring snapshot. Includes installed engine name/version summaries in one batch; engines is omitted without node engine access, and is an empty array when authorized but none are installed."
		}
		if id == "listNodeTasks" {
			errors = append(errors, 404)
			op.Description += "Newest first by creation time and ID descending. Omits pending and fully successful automatic relay probes. Use listTasks with node_id and operation=relay.probe for complete probe history."
		}
		errors = append(errors, 400)

	case "agentWebSocket":
		errors = append(errors, 400, 409, 429)
		op.Description = "WebSocket upgrade requires a single Authorization bearer with a 64-character lowercase hexadecimal session token. Origin, Cookie, query strings and request bodies are rejected. Per-source and global handshake limits return 429 with Retry-After in seconds. Agent message schemas are maintained separately under api/agent/v1; this document describes only the HTTP handshake."
	case "nodeMetricTrends":
		errors = append(errors, 400, 404, 503)
		op.Parameters = append(op.Parameters, &huma.Param{Name: "range", In: "query", Schema: &huma.Schema{Type: "string", Default: "1h", Enum: []any{"10m", "1h", "6h", "24h", "2d", "7d"}}})
		op.Description += "Display-ready historical charts, each at most 120 points. Panel computes means, peaks, latest values, missing buckets and per-chart periods. Seven days uses 5040-second buckets. No client aggregation or truncation is required. start and end delimit the closed query window; each chart period_seconds describes its buckets."
	}
	if strings.HasPrefix(path, "/api/v1/agents/") {
		errors = append(errors, 412)
		op.Description += " With Agent User-Agent enforcement, one exact allowed header is required in addition to normal authentication."
	}
	if method == http.MethodPost && strings.HasPrefix(path, "/api/v1/agents/") {
		errors = append(errors, 403)
		op.Description += " Origin, Cookie and query strings are rejected."
	}
	defaultSize, maxSize := 50, 0
	switch id {
	case "listNodes", "listUsers", "listTasks", "listNodeTasks", "listAuditLogs", "listBackups", "listCertificates", "listMembers", "listRegistrationTokens", "listRegistrationRecords", "listOutbounds", "listProtocolPresets":
		maxSize = 100
	case "listSessions", "getNodeMeterHealth":
		defaultSize, maxSize = 20, 100
	case "listPortAllocations", "listAvailablePorts":
		defaultSize, maxSize = 100, 100
	case "listProxyServices", "listRelays", "listRelayEngines", "getAlertRuleStatus", "checkAlertSampling", "listTemplateAffectedSubscriptions":
		maxSize = 50
	case "listNodeOptions", "listRelayLandings", "listMemberServiceCandidates", "listSubscriptionRecoveries":
		defaultSize, maxSize = 20, 20
	}
	if maxSize > 0 {
		op.Parameters = append(op.Parameters, &huma.Param{Name: "pageIndex", In: "query", Schema: &huma.Schema{Type: "integer", Minimum: ptrFloat(1), Default: 1}}, &huma.Param{Name: "pageSize", In: "query", Schema: &huma.Schema{Type: "integer", Minimum: ptrFloat(1), Maximum: ptrFloat(float64(maxSize)), Default: defaultSize}})
		op.Description += " The total counts all accessible records matching the request filters. Pages past the end return an empty items array."
	}
	if browserAccessRoute(path, id, role) {
		errors = append(errors, 403, 503)
	}
	for _, code := range errors {
		op.Responses[strconv.Itoa(code)] = &huma.Response{Description: http.StatusText(code), Content: map[string]*huma.MediaType{"application/json": {Schema: schema(ErrorResponse{})}}}
	}

	if id == "agentWebSocket" {
		op.Responses["429"].Headers = map[string]*huma.Param{"Retry-After": {Description: "Minimum delay in seconds before retrying the handshake.", Schema: &huma.Schema{Type: "integer"}}}
	}
	r.doc.AddOperation(op)
	r.mux.HandleFunc(pattern, handler)
}

func operationSummary(id string) string {
	return map[string]string{
		"checkAlertSampling":       "Preview alert window sampling risks",
		"revokeCertificateVersion": "Permanently revoke one certificate version for Panel distribution", "triggerCertificateScan": "Trigger a directory scan from a renewal hook", "renamePasskey": "Rename an owned passkey", "listCertificates": "List certificate metadata", "getCertificate": "Read certificate versions and scoped deployments", "createCertificate": "Import a certificate and private key", "previewCertificateVersion": "Validate a certificate version and its impact", "uploadCertificateVersion": "Save a confirmed certificate version", "deleteCertificate": "Delete an unused certificate", "setCertificateGrants": "Replace certificate node grants", "deployCertificate": "Select a certificate deployment target", "reconcileCertificateNode": "Request node certificate reconciliation", "getCertificateScanner": "Read certificate scanner settings and history", "updateCertificateScanner": "Set daily certificate scan schedule", "runCertificateScan": "Scan the certificate import directory",
		"getAgentRollout": "Read the current Agent rollout and eligible nodes", "startAgentRollout": "Schedule a staged Agent rollout", "controlAgentRollout": "Stop or resume an Agent rollout",
		"startAgentUpdate": "Submit a pinned Agent release update", "getAgentUpdate": "Read node Agent update status", "setAgentUpdatePolicy": "Set automatic Agent updates for this node",
		"checkRealityTarget":              "Check a REALITY TLS handshake target",
		"realityProbeOptions":             "List REALITY candidates and available probe nodes",
		"searchEntities":                  "Search nodes, services, relays, presets, outbounds, certificates, templates, rules and members",
		"listProxyServices":               "List proxy services and associated relay routes",
		"getMemberGrantLink":              "Export a member's service connection link",
		"getPortalGrantLink":              "Export a service connection link using the member's subscription token",
		"getMemberTraffic":                "Read a subscription member’s traffic history",
		"getPortalTraffic":                "Read personal traffic history using a subscription token",
		"listProxyServiceGrants":          "List members authorized on a proxy service",
		"listMembers":                     "List ordinary members and personal subscription summaries",
		"listMemberTags":                  "List member tags and bound member counts",
		"createMemberTag":                 "Create a member tag with semantic tone",
		"updateMemberTag":                 "Rename a member tag or change its semantic tone",
		"deleteMemberTag":                 "Delete a member tag and remove its bindings",
		"setMemberTags":                   "Replace the tags assigned to an ordinary member",
		"batchUpdateMemberTags":           "Batch add or remove tags across multiple ordinary members",
		"onboardMember":                   "Create an ordinary user and optionally activate personal subscription",
		"getMember":                       "Read unified member workspace details",
		"setMemberStatus":                 "Enable or disable an ordinary user account",
		"activateMemberSubscription":      "Activate a personal subscription for an ordinary user",
		"claimRestoredMemberSubscription": "Claim a revoked personal subscription whose owner was permanently deleted after backup",
		"lockdownMemberSubscription":      "Atomically rotate subscription link and all shared service credentials",
		"addMemberGrant":                  "Link a service to an ordinary user's personal subscription",
		"removeMemberGrant":               "Unlink a service from an ordinary user's personal subscription",
		"listSubscriptionRules":           "List client application rules", "testSubscriptionRules": "Test client application rules", "createSubscriptionRule": "Create client application rule", "updateSubscriptionRule": "Update client application rule", "swapSubscriptionRules": "Atomically swap adjacent client application rules in their current order", "deleteSubscriptionRule": "Delete client application rule",
		"listTemplateAffectedSubscriptions": "List subscriptions affected by a template", "compareSubscriptionTemplate": "Compare redacted template output", "listSubscriptionTemplateHistory": "List previous template versions", "getSubscriptionTemplateVersion": "Read a previous template version", "restoreSubscriptionTemplateVersion": "Restore a previous template version",
		"listMemberServiceCandidates": "List selectable published services and shared-service drafts", "getMemberSubscriptionLink": "Read the active subscription link", "updateMemberSubscription": "Update personal subscription", "rotateMemberSubscription": "Rotate subscription link", "revokeMemberSubscription": "Revoke subscription link", "deleteMemberSubscription": "Delete personal subscription", "listMemberSubscriptionAccess": "List recent subscription accesses", "clearMemberSubscriptionAccess": "Clear recent subscription accesses", "downloadSubscription": "Download client configuration",
		"rotateMemberGrant": "Rotate one member credential for a shared service", "revokeRecoveryOrphanUser": "Request revocation of one node-only identity", "listSubscriptionRecoveries": "List engines requiring restore verification", "getSubscriptionRecovery": "Get restore verification state", "checkSubscriptionRecovery": "Submit read-only restore verification", "adoptSubscriptionRecovery": "Adopt confirmed node configuration", "confirmSubscriptionEndpoint": "Confirm a restored public endpoint",
		"listNodeOptions": "List node names and IDs for selection",
		"listTasks":       "List instance tasks", "taskSummary": "Get task center summary",
		"getBackupPolicy": "Get backup schedule and storage policy", "saveBackupPolicy": "Save backup schedule and storage policy", "deleteBackup": "Delete managed backup copies", "downloadBackup": "Download encrypted backup",
		"accessOptions": "Get first-visit verification options", "verifyAccess": "Verify first visit", "getTurnstileSettings": "Get Turnstile settings", "saveTurnstileSettings": "Save Turnstile settings",
		"getSettings": "Get panel settings", "saveSettings": "Save panel settings and immediately apply the public Origin", "changePassword": "Change own password", "logoutAll": "Revoke all own sessions", "listUsers": "List users and active invitations",
		"updateMemberAllocation": "Update a member’s dual quotas and exclusive relay assignments", "getMemberPortal": "Read the member portal by subscription token", "inviteUser": "Create one-time invitation (24 hours)", "acceptInvitation": "Accept an invitation", "removeUser": "Disable user or revoke invitation", "changeUserRole": "Change user role and revoke sessions", "listBackups": "List encrypted backups", "createBackup": "Submit an encrypted backup job", "restoreBackup": "Validate and schedule restore on restart", "cancelRestore": "Cancel pending restore", "listNotifications": "List latest offline notifications",
		"getCleanupPolicy": "Read history cleanup policy and execution status", "saveCleanupPolicy": "Save history cleanup policy", "previewCleanupPolicy": "Preview history cleanup without deleting records",
		"listAuditLogs": "List audit logs (admin only)", "health": "Process liveness", "ready": "SQLite readiness", "version": "Product version",
		"loginOptions": "Get login options", "login": "Log in", "session": "Get current session", "logout": "Log out",
		"resetEnrollment": "Reset node identity while preserving history",
		"renewEnrollment": "Renew pending node enrollment token",
		"createNode":      "Create pending node and one-time enrollment token", "revokeEnrollment": "Revoke enrollment token",
		"enrollAgent": "Enroll Agent", "agentChallenge": "Create Agent challenge", "agentSession": "Create Agent session",
		"agentWebSocket": "Connect Agent WebSocket", "listNodes": "List nodes", "getNode": "Get node details", "deleteNode": "Delete node", "batchDeleteNodes": "Batch delete nodes", "revokeNode": "Revoke node identity",
		"checkSingboxMetering": "Recheck sing-box shared users capability",
		"createTask":           "Submit node task", "getTask": "Get task", "listNodeTasks": "List tasks for a node", "events": "Subscribe to server events",
	}[id]
}

func (a *api) serveDocumentation(mux *http.ServeMux, doc *huma.OpenAPI) {
	mux.HandleFunc("GET /openapi.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(doc)
	})
	mux.HandleFunc("GET /openapi.yaml", func(w http.ResponseWriter, r *http.Request) {
		b, err := doc.YAML()
		if err != nil {
			problem(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
		_, _ = w.Write(b)
	})
	mux.HandleFunc("GET /docs", a.documentationPage(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Viorka API</title></head><body><redoc spec-url="/openapi.json"></redoc><noscript>JavaScript is required. <a href="/openapi.yaml">Download OpenAPI</a></noscript><script src="https://cdn.redoc.ly/redoc/v2.5.0/bundles/redoc.standalone.js"></script></body></html>`))
	}))
}

func ptrFloat(v float64) *float64 { return &v }
