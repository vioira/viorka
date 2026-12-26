package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/vioira/viorka/internal/auth"
	"github.com/vioira/viorka/internal/settings"
)

type SettingsRequest settings.Config
type SettingsResponse struct {
	Settings               SettingsRequest `json:"settings"`
	ActiveOrigin           string          `json:"active_origin"`
	AgentUserAgentRequired bool            `json:"agent_user_agent_required,omitempty"`
}
type PasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}
type AccountsResponse struct {
	Total int            `json:"total"`
	Items []auth.Account `json:"items"`
}
type InviteRequest struct {
	Username string `json:"username"`
	Email    string `json:"email"`
	Role     string `json:"role" enum:"admin,operator,viewer"`
}
type AcceptInvitationRequest struct {
	Token    string `json:"token"`
	Password string `json:"password"`
}
type RoleRequest struct {
	Role string `json:"role" enum:"admin,operator,viewer"`
}
type BackupResponse struct {
	Items          []settings.Backup `json:"items"`
	ActiveID       string            `json:"active_id"`
	PendingRestore string            `json:"pending_restore"`
	RetentionDays  int               `json:"retention_days"`
	Total          int               `json:"total"`
}
type RestoreRequest struct {
	ID              string `json:"id"`
	CurrentPassword string `json:"current_password"`
}
type RestoreResponse struct {
	State string `json:"state"`
	ID    string `json:"id"`
}
type NotificationReadRequest struct {
	Read *bool `json:"read"`
}

type NotificationsReadRequest struct {
	IDs []string `json:"ids"`
}

type NotificationsResponse struct {
	Items []settings.Notification `json:"items"`
}

func (a *api) writeSettings(w http.ResponseWriter, r *http.Request, v settings.Config, origin string) {
	p, err := a.Settings.AgentUserAgentPolicy(r.Context())
	if err != nil {
		problem(w, err)
		return
	}
	writeJSON(w, http.StatusOK, SettingsResponse{Settings: SettingsRequest(v), ActiveOrigin: origin, AgentUserAgentRequired: p.Mode == settings.UserAgentEnforce})
}

func (a *api) registerSettings(routes routeRegistry) {
	a.registerTurnstileSettings(routes)
	a.registerAgentUserAgent(routes)
	a.registerBackupManagement(routes)
	a.registerAlertSettings(routes)
	routes.handle("PUT /api/v1/notifications/read", "markNotificationsRead", "viewer", 204, NotificationsReadRequest{}, nil, a.user("viewer", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		if a.Settings == nil {
			problem(w, auth.ErrNotFound)
			return
		}
		var v NotificationsReadRequest
		if !decode(w, r, &v) {
			return
		}
		if err := a.Settings.MarkNotificationsRead(r.Context(), s.User.ID, v.IDs); err != nil {
			problem(w, err)
			return
		}
		w.WriteHeader(204)
	}))

	routes.handle("PUT /api/v1/notifications/{id}/read", "setNotificationRead", "viewer", 204, NotificationReadRequest{}, nil, a.user("viewer", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		if a.Settings == nil {
			problem(w, auth.ErrNotFound)
			return
		}
		var v NotificationReadRequest
		if !decode(w, r, &v) {
			return
		}
		if v.Read == nil {
			problem(w, auth.ErrInvalid)
			return
		}
		if err := a.Settings.SetNotificationRead(r.Context(), s.User.ID, r.PathValue("id"), *v.Read); err != nil {
			problem(w, err)
			return
		}
		w.WriteHeader(204)
	}))

	routes.handle("GET /api/v1/settings", "getSettings", "viewer", 200, nil, SettingsResponse{}, a.user("viewer", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		if a.Settings == nil {
			problem(w, auth.ErrNotFound)
			return
		}
		a.originMu.RLock()
		v, e := a.Settings.Get(r.Context())
		origin := a.Origin
		a.originMu.RUnlock()
		if e != nil {
			problem(w, e)
			return
		}
		a.writeSettings(w, r, v, origin)
	}))
	routes.handle("PUT /api/v1/settings", "saveSettings", "admin", 200, SettingsRequest{}, SettingsResponse{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		// Older clients omit both limits. Distinguish omission from an
		// explicit null or zero so a normal settings save cannot reset them.
		var body struct {
			SettingsRequest
			Concurrency json.RawMessage `json:"tcp_probe_concurrency"`
			LowResource json.RawMessage `json:"tcp_probe_low_resource_concurrency"`
		}
		if !decodeLimit(w, r, &body, 64<<10) {
			return
		}
		if a.Settings == nil {
			problem(w, auth.ErrNotFound)
			return
		}
		v := body.SettingsRequest
		if body.Concurrency != nil && json.Unmarshal(body.Concurrency, &v.TCPProbeConcurrency) != nil ||
			body.LowResource != nil && json.Unmarshal(body.LowResource, &v.TCPProbeLowResourceConcurrency) != nil {
			problem(w, auth.ErrInvalid)
			return
		}
		if body.Concurrency == nil || body.LowResource == nil {
			current, err := a.Settings.Get(r.Context())
			if err != nil {
				problem(w, err)
				return
			}
			if body.Concurrency == nil {
				v.TCPProbeConcurrency = current.TCPProbeConcurrency
			}
			if body.LowResource == nil {
				v.TCPProbeLowResourceConcurrency = current.TCPProbeLowResourceConcurrency
			}
		}
		// Serialize the HTTPS check, revisioned commit and activation so concurrent
		// saves cannot publish an older revision over a newer one.
		a.originMu.Lock()
		if strings.HasPrefix(a.Origin, "https://") && !strings.HasPrefix(v.PublicOrigin, "https://") {
			a.originMu.Unlock()
			fail(w, 400, "origin_insecure", "公开 Origin 必须使用 HTTPS")
			return
		}
		result, e := a.Settings.Save(r.Context(), s.User.ID, settings.Config(v))
		if e == nil {
			a.Origin = result.PublicOrigin
		}
		a.originMu.Unlock()
		if e != nil {
			if errors.Is(e, auth.ErrInvalid) {
				if !settings.ValidOrigin(v.PublicOrigin) {
					fail(w, 400, "invalid_origin", "公开地址需要有效的 HTTPS 主机和 1 至 65535 的端口，请移除路径、认证信息、查询和片段。")
					return
				}
				if message := tcpProbePortMessage(v.TCPProbeTargets); message != "" {
					fail(w, 400, "invalid_request", message)
					return
				}
			}
			problem(w, e)
			return
		}
		if a.Gateway != nil {
			a.Gateway.NotifyAllSettings()
		}
		a.writeSettings(w, r, result, result.PublicOrigin)
	}))
	routes.handle("POST /api/v1/auth/password", "changePassword", "viewer", 204, PasswordRequest{}, nil, a.user("viewer", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		if !a.allow(w, r) {
			return
		}
		var v PasswordRequest
		if !decode(w, r, &v) {
			return
		}
		cookie, _ := r.Cookie("viorka_session")
		if e := a.Auth.ChangePassword(r.Context(), s, v.CurrentPassword, v.NewPassword, cookie.Value); e != nil {
			if e == auth.ErrUnauthorized {
				fail(w, 400, "password_incorrect", "当前密码不正确，请重新输入")
			} else {
				problem(w, e)
			}
			return
		}
		w.WriteHeader(204)
	}))
	routes.handle("POST /api/v1/auth/logout-all", "logoutAll", "viewer", 204, nil, nil, a.user("viewer", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		if e := a.Auth.LogoutAll(r.Context(), s.User.ID); e != nil {
			problem(w, e)
			return
		}
		a.cookie(w, "", -1)
		w.WriteHeader(204)
	}))
	routes.handle("GET /api/v1/users", "listUsers", "admin", 200, nil, AccountsResponse{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		limit, offset, err := listPage(r, 50, 100)
		if err != nil {
			problem(w, err)
			return
		}
		items, total, e := a.Auth.Accounts(r.Context(), limit, offset)
		if e != nil {
			problem(w, e)
			return
		}
		writeJSON(w, 200, AccountsResponse{Items: items, Total: total})
	}))
	routes.handle("POST /api/v1/users/invitations", "inviteUser", "admin", 201, InviteRequest{}, auth.Invitation{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		var v InviteRequest
		if !decode(w, r, &v) {
			return
		}
		invite, e := a.Auth.Invite(r.Context(), s.User.ID, v.Username, v.Email, v.Role)
		if e != nil {
			problem(w, e)
			return
		}
		writeJSON(w, 201, invite)
	}))
	routes.handle("POST /api/v1/auth/accept-invitation", "acceptInvitation", "", 204, AcceptInvitationRequest{}, nil, func(w http.ResponseWriter, r *http.Request) {
		if !a.allowedOrigin(r) {
			fail(w, 403, "origin_rejected", "请求来源不受信任")
			return
		}
		if !a.allow(w, r) {
			return
		}
		var v AcceptInvitationRequest
		if !decode(w, r, &v) {
			return
		}
		if e := a.Auth.AcceptInvitation(r.Context(), v.Token, v.Password); e != nil {
			problem(w, e)
			return
		}
		w.WriteHeader(204)
	})
	routes.handle("DELETE /api/v1/users/{id}", "removeUser", "admin", 204, nil, nil, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		if e := a.Auth.RemoveAccount(r.Context(), s.User.ID, r.PathValue("id")); e != nil {
			problem(w, e)
			return
		}
		w.WriteHeader(204)
	}))
	routes.handle("POST /api/v1/users/{id}/restore", "restoreUser", "admin", 204, nil, nil, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		if err := a.Auth.RestoreAccount(r.Context(), s.User.ID, r.PathValue("id")); err != nil {
			problem(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	routes.handle("DELETE /api/v1/users/{id}/disabled", "deleteDisabledUser", "admin", 204, nil, nil, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		if err := a.Auth.DeleteDisabledAccount(r.Context(), s.User.ID, r.PathValue("id")); err != nil {
			problem(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	routes.handle("PUT /api/v1/users/{id}/role", "changeUserRole", "admin", 204, RoleRequest{}, nil, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		var v RoleRequest
		if !decode(w, r, &v) {
			return
		}
		if e := a.Auth.ChangeRole(r.Context(), s.User.ID, r.PathValue("id"), v.Role); e != nil {
			problem(w, e)
			return
		}
		w.WriteHeader(204)
	}))
	routes.handle("GET /api/v1/backups", "listBackups", "admin", 200, nil, BackupResponse{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		if a.Backups == nil {
			problem(w, auth.ErrNotFound)
			return
		}
		limit, offset, err := listPage(r, 50, 100)
		if err != nil {
			problem(w, err)
			return
		}
		activeID := a.Backups.ActiveID()
		items, e := a.Backups.ListContext(r.Context())
		if e != nil {
			problem(w, e)
			return
		}
		pending, e := a.Backups.Pending()
		if e != nil {
			problem(w, e)
			return
		}
		policy, e := a.Backups.Policy(r.Context())
		if e != nil {
			problem(w, e)
			return
		}
		total := len(items)
		start := min(offset, total)
		items = items[start : start+min(limit, total-start)]
		for i := range items {
			items[i].ExpiresAt = nil
			if policy.RetentionDays > 0 {
				expiry := items[i].CreatedAt.Add(time.Duration(policy.RetentionDays) * 24 * time.Hour)
				items[i].ExpiresAt = &expiry
			}
		}
		writeJSON(w, 200, BackupResponse{Items: items, ActiveID: activeID, PendingRestore: pending, RetentionDays: policy.RetentionDays, Total: total})
	}))
	routes.handle("POST /api/v1/backups", "createBackup", "admin", 202, nil, settings.Backup{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		if a.Backups == nil {
			problem(w, auth.ErrNotFound)
			return
		}
		keys := r.Header.Values("Idempotency-Key")
		if len(keys) > 1 || (len(keys) == 1 && keys[0] == "") {
			problem(w, auth.ErrInvalid)
			return
		}
		v, e := a.Backups.Submit(r.Context(), s.User.ID, r.Header.Get("Idempotency-Key"))
		if e != nil {
			if errors.Is(e, auth.ErrConflict) {
				fail(w, http.StatusConflict, "backup_busy", "其他备份操作正在执行，请稍后重试。")
				return
			}
			problem(w, e)
			return
		}
		writeJSON(w, http.StatusAccepted, v)
	}))
	routes.handle("POST /api/v1/backups/restore", "restoreBackup", "admin", 202, RestoreRequest{}, RestoreResponse{}, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		if !a.allow(w, r) {
			return
		}
		var v RestoreRequest
		if !decode(w, r, &v) {
			return
		}
		if a.Backups == nil {
			problem(w, auth.ErrNotFound)
			return
		}
		if _, e := a.Auth.VerifyPassword(r.Context(), s.User.Username, v.CurrentPassword); e != nil {
			fail(w, 400, "password_incorrect", "当前密码不正确，请重新输入")
			return
		}
		if e := a.Backups.PrepareRestore(r.Context(), s.User.ID, v.ID); e != nil {
			problem(w, e)
			return
		}
		writeJSON(w, 202, RestoreResponse{"pending_restart", v.ID})
	}))
	routes.handle("DELETE /api/v1/backups/restore", "cancelRestore", "admin", 204, nil, nil, a.user("admin", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		if a.Backups == nil {
			problem(w, auth.ErrNotFound)
			return
		}
		if e := a.Backups.CancelRestore(r.Context(), s.User.ID); e != nil {
			if errors.Is(e, auth.ErrConflict) {
				fail(w, http.StatusConflict, "backup_busy", "备份任务正在执行，未取消恢复计划。请稍后重试。")
				return
			}
			problem(w, e)
			return
		}
		w.WriteHeader(204)
	}))
	routes.handle("GET /api/v1/notifications", "listNotifications", "viewer", 200, nil, NotificationsResponse{}, a.user("viewer", func(w http.ResponseWriter, r *http.Request, s auth.Session) {
		if a.Settings == nil {
			problem(w, auth.ErrNotFound)
			return
		}
		items, e := a.Settings.Notifications(r.Context(), s.User.ID)
		if e != nil {
			problem(w, e)
			return
		}
		writeJSON(w, 200, NotificationsResponse{items})
	}))
}
