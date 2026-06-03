package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"gov-research-archive-dedup/backend/internal/db"
	"gov-research-archive-dedup/backend/internal/middleware"
	"gov-research-archive-dedup/backend/internal/models"
	"gov-research-archive-dedup/backend/internal/services/audit"
	"gov-research-archive-dedup/backend/internal/services/auth"
)

type AuthHandler struct {
	DB           *db.Client
	AuthService  *auth.Service
	AuditService *audit.Service
}

func RegisterAuth(mux *http.ServeMux, handler AuthHandler, apiPrefix string) {
	mux.HandleFunc(apiPrefix+"/auth/bootstrap-status", handler.bootstrapStatus)
	mux.HandleFunc(apiPrefix+"/auth/bootstrap-admin", handler.bootstrapAdmin)
	mux.HandleFunc(apiPrefix+"/auth/login", handler.login)
	mux.HandleFunc(apiPrefix+"/auth/register", handler.register)
	mux.HandleFunc(apiPrefix+"/auth/change-password", handler.changePassword)
}

func (h AuthHandler) bootstrapStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		Error(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	admin, err := h.AuthService.GetAdminUser()
	if err != nil {
		Error(w, http.StatusInternalServerError, "管理员账户不存在。")
		return
	}
	JSON(w, http.StatusOK, models.BootstrapStatusRead{
		NeedsAdminInit: admin.ForcePasswordReset,
		AdminUsername:  admin.Username,
	})
}

func (h AuthHandler) bootstrapAdmin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		Error(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var payload models.BootstrapAdminRequest
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		Error(w, http.StatusBadRequest, "请求体格式错误。")
		return
	}
	payload.Username = strings.TrimSpace(payload.Username)
	payload.DisplayName = strings.TrimSpace(payload.DisplayName)
	if len(payload.Username) < 3 || len(payload.Password) < 6 || payload.DisplayName == "" {
		Error(w, http.StatusBadRequest, "管理员初始化参数不合法。")
		return
	}
	admin, err := h.AuthService.GetAdminUser()
	if err != nil || admin == nil {
		Error(w, http.StatusInternalServerError, "管理员账户不存在。")
		return
	}
	if !admin.ForcePasswordReset {
		Error(w, http.StatusConflict, "系统已初始化，无需重复设置。")
		return
	}
	if payload.Username != admin.Username {
		existing, err := h.AuthService.GetUserByUsername(payload.Username)
		if err != nil {
			Error(w, http.StatusInternalServerError, "查询用户失败。")
			return
		}
		if existing != nil {
			Error(w, http.StatusConflict, "管理员用户名已被占用。")
			return
		}
	}
	hash, err := auth.HashPassword(payload.Password)
	if err != nil {
		Error(w, http.StatusInternalServerError, "密码处理失败。")
		return
	}
	updateQuery := fmt.Sprintf(`UPDATE users SET username = %s, display_name = %s, password_hash = %s, force_password_reset = 0, updated_at = CURRENT_TIMESTAMP WHERE id = %s`,
		db.Quote(payload.Username), db.Quote(payload.DisplayName), db.Quote(hash), db.Quote(admin.ID))
	if err := h.DB.Exec(updateQuery); err != nil {
		Error(w, http.StatusInternalServerError, "管理员初始化失败。")
		return
	}
	admin, err = h.AuthService.GetUserByUsername(payload.Username)
	if err == nil && admin != nil {
		_ = h.AuditService.Append(admin, "admin.bootstrap_initialized", "project", admin.ID, map[string]any{"username": admin.Username})
		JSON(w, http.StatusOK, auth.AsUserRead(admin))
		return
	}
	Error(w, http.StatusInternalServerError, "管理员初始化失败。")
}

func (h AuthHandler) login(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		Error(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var payload models.LoginRequest
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		Error(w, http.StatusBadRequest, "请求体格式错误。")
		return
	}
	user, err := h.AuthService.GetUserByUsername(strings.TrimSpace(payload.Username))
	if err != nil || user == nil || !auth.VerifyPassword(payload.Password, user.PasswordHash) {
		Error(w, http.StatusUnauthorized, "用户名或密码错误。")
		return
	}
	if user.ForcePasswordReset && user.Role.Code == "admin" {
		Error(w, http.StatusForbidden, "管理员尚未完成首次初始化，请先在登录页完成初始化设置。")
		return
	}
	JSON(w, http.StatusOK, models.LoginResponse{User: auth.AsUserRead(user)})
}

func (h AuthHandler) register(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		Error(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var payload models.RegisterRequest
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		Error(w, http.StatusBadRequest, "请求体格式错误。")
		return
	}
	payload.Username = strings.TrimSpace(payload.Username)
	payload.DisplayName = strings.TrimSpace(payload.DisplayName)
	if len(payload.Username) < 3 || payload.DisplayName == "" || len(payload.Password) < 6 {
		Error(w, http.StatusBadRequest, "注册参数不合法。")
		return
	}
	existing, err := h.AuthService.GetUserByUsername(payload.Username)
	if err != nil {
		Error(w, http.StatusInternalServerError, "查询用户失败。")
		return
	}
	if existing != nil {
		Error(w, http.StatusConflict, "用户名已存在。")
		return
	}
	type roleRow struct {
		ID int `json:"id"`
	}
	var roleRows []roleRow
	if err := h.DB.QueryJSON(`SELECT id FROM roles WHERE code = 'user' LIMIT 1`, &roleRows); err != nil || len(roleRows) == 0 {
		Error(w, http.StatusInternalServerError, "普通用户角色不存在。")
		return
	}
	hash, err := auth.HashPassword(payload.Password)
	if err != nil {
		Error(w, http.StatusInternalServerError, "密码处理失败。")
		return
	}
	insertQuery := fmt.Sprintf(`
		INSERT INTO users (id, username, display_name, password_hash, force_password_reset, is_active, role_id, created_at, updated_at)
		VALUES (
			lower(hex(randomblob(4))) || '-' || lower(hex(randomblob(2))) || '-4' || substr(lower(hex(randomblob(2))), 2) || '-' ||
			substr('89ab', abs(random()) %% 4 + 1, 1) || substr(lower(hex(randomblob(2))), 2) || '-' || lower(hex(randomblob(6))),
			%s, %s, %s, 0, 1, %d, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP
		)
	`, db.Quote(payload.Username), db.Quote(payload.DisplayName), db.Quote(hash), roleRows[0].ID)
	if err := h.DB.Exec(insertQuery); err != nil {
		Error(w, http.StatusInternalServerError, "注册失败。")
		return
	}
	user, err := h.AuthService.GetUserByUsername(payload.Username)
	if err != nil || user == nil {
		Error(w, http.StatusInternalServerError, "注册失败。")
		return
	}
	_ = h.AuditService.Append(user, "user.registered", "project", user.ID, map[string]any{"username": user.Username, "role": "user"})
	JSON(w, http.StatusCreated, auth.AsUserRead(user))
}

func (h AuthHandler) changePassword(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		Error(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	currentUser := middleware.CurrentUser(r.Context())
	if currentUser == nil {
		Error(w, http.StatusUnauthorized, "无效用户。")
		return
	}
	var payload models.ChangePasswordRequest
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		Error(w, http.StatusBadRequest, "请求体格式错误。")
		return
	}
	if len(payload.NewPassword) < 6 {
		Error(w, http.StatusBadRequest, "新密码长度不足。")
		return
	}
	user, err := h.AuthService.GetUserByUsername(currentUser.Username)
	if err != nil || user == nil {
		Error(w, http.StatusUnauthorized, "无效用户。")
		return
	}
	if !auth.VerifyPassword(payload.OldPassword, user.PasswordHash) {
		Error(w, http.StatusBadRequest, "原密码错误。")
		return
	}
	hash, err := auth.HashPassword(payload.NewPassword)
	if err != nil {
		Error(w, http.StatusInternalServerError, "密码处理失败。")
		return
	}
	updateQuery := fmt.Sprintf(`UPDATE users SET password_hash = %s, force_password_reset = 0, updated_at = CURRENT_TIMESTAMP WHERE id = %s`, db.Quote(hash), db.Quote(user.ID))
	if err := h.DB.Exec(updateQuery); err != nil {
		Error(w, http.StatusInternalServerError, "修改密码失败。")
		return
	}
	_ = h.AuditService.Append(user, "user.password_changed", "project", user.ID, map[string]any{"username": user.Username})
	w.WriteHeader(http.StatusNoContent)
}
