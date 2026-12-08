package httpapi

import (
	"context"
	"errors"
	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/proxy"
	"net/http"
	"strconv"
)

type CopyPresetRequest struct {
	Name string `json:"name" minLength:"1" maxLength:"128"`
}
type presetRepository interface {
	CopyProtocolPreset(context.Context, string, string, string) (proxy.Preset, error)
	DeleteProtocolPreset(context.Context, string, string) error
	ProtocolPresets(context.Context, string, string, int) ([]proxy.Preset, error)
	CreateProtocolPreset(context.Context, string, proxy.PresetConfig) (proxy.Preset, error)
	ProtocolPreset(context.Context, string, string) (proxy.PresetDetail, error)
	PreviewProtocolPreset(context.Context, string, string, proxy.PresetEdit) (proxy.PresetPreview, error)
	UpdateProtocolPreset(context.Context, string, string, proxy.PresetEdit) (proxy.PresetDetail, error)
}
type ProtocolPresetsResponse struct {
	Items      []proxy.Preset `json:"items"`
	NextCursor string         `json:"next_cursor"`
}

func (a *api) registerProtocolPresets(routes routeRegistry) {
	routes.handle("POST /api/v1/protocol-presets/{id}/copy", "copyProtocolPreset", "operator", 201, CopyPresetRequest{}, proxy.Preset{}, a.user("operator", func(w http.ResponseWriter, r *http.Request, session auth.Session) {
		var input CopyPresetRequest
		if !decode(w, r, &input) {
			return
		}
		repo, ok := a.Nodes.(presetRepository)
		if !ok {
			presetProblem(w, proxy.ErrUnavailable)
			return
		}
		p, err := repo.CopyProtocolPreset(r.Context(), session.User.ID, r.PathValue("id"), input.Name)
		if err != nil {
			presetProblem(w, err)
			return
		}
		writeJSON(w, 201, p)
	}))
	routes.handle("DELETE /api/v1/protocol-presets/{id}", "deleteProtocolPreset", "operator", 204, nil, nil, a.user("operator", func(w http.ResponseWriter, r *http.Request, session auth.Session) {
		repo, ok := a.Nodes.(presetRepository)
		if !ok {
			presetProblem(w, proxy.ErrUnavailable)
			return
		}
		if err := repo.DeleteProtocolPreset(r.Context(), session.User.ID, r.PathValue("id")); err != nil {
			presetProblem(w, err)
			return
		}
		w.WriteHeader(204)
	}))
	routes.handle("GET /api/v1/protocol-presets/{id}", "getProtocolPreset", "viewer", 200, nil, proxy.PresetDetail{}, a.user("viewer", func(w http.ResponseWriter, r *http.Request, session auth.Session) {
		repo, ok := a.Nodes.(presetRepository)
		if !ok {
			presetProblem(w, proxy.ErrUnavailable)
			return
		}
		p, err := repo.ProtocolPreset(r.Context(), session.User.ID, r.PathValue("id"))
		if err != nil {
			presetProblem(w, err)
			return
		}
		writeJSON(w, 200, p)
	}))
	routes.handle("POST /api/v1/protocol-presets/{id}/preview", "previewProtocolPreset", "operator", 200, proxy.PresetEdit{}, proxy.PresetPreview{}, a.user("operator", func(w http.ResponseWriter, r *http.Request, session auth.Session) {
		var edit proxy.PresetEdit
		if !decode(w, r, &edit) {
			return
		}
		repo, ok := a.Nodes.(presetRepository)
		if !ok {
			presetProblem(w, proxy.ErrUnavailable)
			return
		}
		p, err := repo.PreviewProtocolPreset(r.Context(), session.User.ID, r.PathValue("id"), edit)
		if err != nil {
			presetProblem(w, err)
			return
		}
		writeJSON(w, 200, p)
	}))
	routes.handle("PUT /api/v1/protocol-presets/{id}", "updateProtocolPreset", "operator", 200, proxy.PresetEdit{}, proxy.PresetDetail{}, a.user("operator", func(w http.ResponseWriter, r *http.Request, session auth.Session) {
		var edit proxy.PresetEdit
		if !decode(w, r, &edit) {
			return
		}
		repo, ok := a.Nodes.(presetRepository)
		if !ok {
			presetProblem(w, proxy.ErrUnavailable)
			return
		}
		p, err := repo.UpdateProtocolPreset(r.Context(), session.User.ID, r.PathValue("id"), edit)
		if err != nil {
			presetProblem(w, err)
			return
		}
		writeJSON(w, 200, p)
	}))
	routes.handle("GET /api/v1/protocol-presets", "listProtocolPresets", "viewer", 200, nil, ProtocolPresetsResponse{}, a.user("viewer", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		limit := 50
		var err error
		for key, values := range r.URL.Query() {
			if (key != "limit" && key != "after") || len(values) != 1 {
				presetProblem(w, proxy.ErrInvalid)
				return
			}
		}
		if v := r.URL.Query().Get("limit"); v != "" {
			limit, err = strconv.Atoi(v)
		}
		after := r.URL.Query().Get("after")
		if err != nil || limit < 1 || limit > 100 || len(after) > 128 {
			presetProblem(w, proxy.ErrInvalid)
			return
		}
		repo, ok := a.Nodes.(presetRepository)
		if !ok {
			presetProblem(w, proxy.ErrUnavailable)
			return
		}
		items, err := repo.ProtocolPresets(r.Context(), s.User.ID, after, limit)
		if err != nil {
			presetProblem(w, err)
			return
		}
		response := ProtocolPresetsResponse{Items: items}
		if len(items) == limit {
			response.NextCursor = items[len(items)-1].ID
		}
		writeJSON(w, 200, response)
	}))
	routes.handle("POST /api/v1/protocol-presets", "createProtocolPreset", "operator", 201, proxy.PresetConfig{}, proxy.Preset{}, a.user("operator", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		var c proxy.PresetConfig
		if !decode(w, r, &c) {
			return
		}
		repo, ok := a.Nodes.(presetRepository)
		if !ok {
			presetProblem(w, proxy.ErrUnavailable)
			return
		}
		p, err := repo.CreateProtocolPreset(r.Context(), s.User.ID, c)
		if err != nil {
			presetProblem(w, err)
			return
		}
		writeJSON(w, 201, p)
	}))
}

func presetProblem(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, proxy.ErrPresetBlocked):
		fail(w, 409, "protocol_preset_blocked", "引用服务校验失败，请按预览中的提示修正后重试")
	case errors.Is(err, proxy.ErrPresetInUse):
		fail(w, 409, "protocol_preset_in_use", "预设仍被服务草稿、已发布目标或执行中的任务引用，请先解除引用")
	case errors.Is(err, proxy.ErrPresetStale):
		fail(w, 409, "protocol_preset_stale", "配置或影响范围已变化，请重新读取配置并预览后保存")
	case errors.Is(err, proxy.ErrPresetLimit):
		fail(w, 409, "protocol_preset_scope_limit", "引用引擎超过单次保存上限 500，请先拆分协议配置")
	case errors.Is(err, proxy.ErrInvalid):
		fail(w, 400, "protocol_preset_invalid", "协议预设参数无效，请检查协议、端口、加密方式及协议专属参数")
	case errors.Is(err, proxy.ErrConflict):
		fail(w, 409, "protocol_preset_conflict", "协议配置名称已存在，请使用其他名称")
	case errors.Is(err, proxy.ErrForbidden):
		fail(w, 403, "protocol_preset_forbidden", "没有协议预设操作权限，请联系管理员")
	case errors.Is(err, proxy.ErrUnavailable):
		fail(w, 503, "protocol_presets_unavailable", "协议预设服务暂不可用，请稍后重试")
	default:
		problem(w, err)
	}
}
