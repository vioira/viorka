package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/inventory"
	"github.com/vioira/viorka/internal/scheduler"
	v1 "github.com/vioira/viorka/protocol/v1"
)

type telemetrySettingsRepository interface {
	NodeTelemetrySettings(context.Context, string) (inventory.NodeTelemetrySettings, error)
	SaveTelemetrySettings(context.Context, string, string, v1.TelemetrySettings) (v1.TelemetrySettings, error)
	TelemetrySettingsResult(context.Context, string) (*v1.TelemetrySettingsResult, error)
}
type TelemetrySettingsRequest struct {
	TcpProbe          *v1.TelemetryTCPProbeSettings `json:"tcp_probe,omitempty"`
	Traffic           *v1.TelemetryTrafficSettings  `json:"traffic,omitempty"`
	LogLevel          string                        `json:"log_level,omitempty" enum:"debug,info,warn,error"`
	Revision          uint64                        `json:"revision" minimum:"1" maximum:"9223372036854775807"`
	CollectionSeconds uint64                        `json:"collection_seconds" minimum:"1" maximum:"60"`
	HTTPReportSeconds uint64                        `json:"http_report_seconds" minimum:"30" maximum:"180"`
	WSSReportSeconds  uint64                        `json:"wss_report_seconds" minimum:"1" maximum:"5"`
	ConnectionMode    string                        `json:"connection_mode" enum:"auto_http_wss"`
}
type TelemetrySettingsStatus struct {
	State  string                      `json:"state" enum:"pending,applied,failed"`
	Result *v1.TelemetrySettingsResult `json:"result,omitempty"`
}

type TelemetrySettingsResponse struct {
	inventory.NodeTelemetrySettings
	Status TelemetrySettingsStatus `json:"status"`
}

func (a *api) telemetrySettingsStore(w http.ResponseWriter) (telemetrySettingsRepository, bool) {
	repo, ok := a.Nodes.(telemetrySettingsRepository)
	if !ok {
		fail(w, 503, "unavailable", "新版监控设置暂不可用")
	}
	return repo, ok
}

type TrafficCalibrationRequest struct {
	IdempotencyKey string                `json:"idempotency_key" minLength:"1" maxLength:"128"`
	Calibration    v1.TrafficCalibration `json:"calibration"`
}

func (a *api) registerTelemetrySettings(routes routeRegistry) {
	routes.handle("GET /api/v1/nodes/{id}/meter-health", "getNodeMeterHealth", "admin", 200, nil, inventory.MeterHealthPage{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, user auth.Session) {
		limit, offset, err := listPage(r, 20, 100)
		if err != nil {
			problem(w, err)
			return
		}
		repo, ok := a.Nodes.(interface {
			NodeMeterHealth(context.Context, string, string, int, int) (inventory.MeterHealthPage, error)
		})
		if !ok {
			fail(w, 503, "unavailable", "计量状态暂不可用")
			return
		}
		page, err := repo.NodeMeterHealth(r.Context(), user.User.ID, r.PathValue("id"), limit, offset)
		if err != nil {
			problem(w, err)
			return
		}
		writeJSON(w, 200, page)
	}))

	routes.handle("POST /api/v1/nodes/{id}/traffic-calibrations", "calibrateTraffic", "admin", 202, TrafficCalibrationRequest{}, TaskResponse{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, user auth.Session) {
		var v TrafficCalibrationRequest
		if !decode(w, r, &v) {
			return
		}
		if r.URL.RawQuery != "" || v.Calibration.Validate() != nil || len(v.IdempotencyKey) < 1 || len(v.IdempotencyKey) > 128 {
			fail(w, 400, "invalid_calibration", "请填写有效的当前周期和上下行字节数")
			return
		}
		repo, ok := a.Nodes.(interface {
			CreateTrafficCalibration(context.Context, string, string, string, v1.TrafficCalibration) (scheduler.Task, error)
		})
		if !ok {
			fail(w, 503, "unavailable", "流量校准暂不可用")
			return
		}
		task, err := repo.CreateTrafficCalibration(r.Context(), user.User.ID, r.PathValue("id"), v.IdempotencyKey, v.Calibration)
		if err != nil {
			problem(w, err)
			return
		}
		writeJSON(w, 202, taskResponse(task))
	}))

	routes.handle("GET /api/v1/nodes/{id}/telemetry-settings", "getTelemetrySettings", "viewer", 200, nil, TelemetrySettingsResponse{}, a.user("viewer", func(w http.ResponseWriter, r *http.Request, _ auth.Session) {
		if r.URL.RawQuery != "" {
			fail(w, 400, "invalid_query", "此接口不接受查询参数")
			return
		}
		repo, ok := a.telemetrySettingsStore(w)
		if !ok {
			return
		}
		settings, err := repo.NodeTelemetrySettings(r.Context(), r.PathValue("id"))
		if err != nil {
			problem(w, err)
			return
		}
		result, err := repo.TelemetrySettingsResult(r.Context(), r.PathValue("id"))
		if err != nil {
			problem(w, err)
			return
		}
		status := TelemetrySettingsStatus{State: "pending", Result: result}
		if result != nil {
			status.State = result.State
		}
		writeJSON(w, 200, TelemetrySettingsResponse{NodeTelemetrySettings: settings, Status: status})
	}))
	routes.handle("GET /api/v1/nodes/{id}/telemetry-settings/status", "getTelemetrySettingsStatus", "viewer", 200, nil, TelemetrySettingsStatus{}, a.user("viewer", func(w http.ResponseWriter, r *http.Request, _ auth.Session) {
		if r.URL.RawQuery != "" {
			fail(w, 400, "invalid_query", "此接口不接受查询参数")
			return
		}
		repo, ok := a.telemetrySettingsStore(w)
		if !ok {
			return
		}
		result, err := repo.TelemetrySettingsResult(r.Context(), r.PathValue("id"))
		if err != nil {
			problem(w, err)
			return
		}
		status := TelemetrySettingsStatus{State: "pending", Result: result}
		if result != nil {
			status.State = result.State
		}
		writeJSON(w, 200, status)
	}))
	routes.handle("PUT /api/v1/nodes/{id}/telemetry-settings", "saveTelemetrySettings", "admin", 200, TelemetrySettingsRequest{}, TelemetrySettingsRequest{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, user auth.Session) {
		if r.URL.RawQuery != "" {
			fail(w, 400, "invalid_query", "此接口不接受查询参数")
			return
		}
		repo, ok := a.telemetrySettingsStore(w)
		if !ok {
			return
		}
		var raw json.RawMessage
		if !decodeLimit(w, r, &raw, 64<<10) {
			return
		}
		var settings v1.TelemetrySettings
		if !decodeTelemetrySettings(w, raw, &settings) {
			return
		}
		saved, err := repo.SaveTelemetrySettings(r.Context(), user.User.ID, r.PathValue("id"), settings)
		if err != nil {
			problem(w, err)
			return
		}
		if a.Gateway != nil {
			a.Gateway.NotifyTelemetrySettings(r.PathValue("id"))
		}
		writeJSON(w, 200, saved)
	}))
}

func decodeTelemetrySettings(w http.ResponseWriter, raw json.RawMessage, settings *v1.TelemetrySettings) bool {
	if v1.ValidateTelemetryJSON(raw, "TelemetrySettings", true) != nil || v1.DecodeTelemetry(raw, settings, true) != nil || settings.Validate() != nil {
		if settings.TcpProbe != nil {
			if message := tcpProbePortMessage(settings.TcpProbe.Targets); message != "" {
				fail(w, 400, "invalid_settings", message)
				return false
			}
		}
		fail(w, 400, "invalid_settings", "请核对监控间隔、线路探测目标、网卡名称、计费日期、时区与流量额度")
		return false
	}
	return true
}

// Only called after validation fails. Identify the row without echoing user input.
func tcpProbePortMessage(targets []string) string {
	for i, target := range targets {
		if strings.HasPrefix(target, v1.ICMPPrefix) {
			if v1.ValidateTCPProbeTargets([]string{target}) != nil {
				return fmt.Sprintf("第 %d 个 ICMP 目标须为有效的 IP 或域名。", i+1)
			}
			continue
		}
		_, port, err := net.SplitHostPort(target)
		if err != nil || port == "" {
			return fmt.Sprintf("第 %d 个 TCP 探测目标需要同时填写地址和端口，例如 example.com:80。", i+1)
		}
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return fmt.Sprintf("第 %d 个 TCP 探测目标的端口须为 1 至 65535 的整数。", i+1)
		}
	}
	return ""
}
