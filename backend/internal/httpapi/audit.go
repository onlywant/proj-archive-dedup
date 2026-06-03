package httpapi

import (
	"encoding/json"
	"net/http"

	"gov-research-archive-dedup/backend/internal/db"
	"gov-research-archive-dedup/backend/internal/middleware"
	"gov-research-archive-dedup/backend/internal/models"
	"gov-research-archive-dedup/backend/internal/services/auth"
)

type AuditHandler struct {
	DB *db.Client
}

func RegisterAuditLogs(mux *http.ServeMux, handler AuditHandler, apiPrefix string) {
	mux.HandleFunc(apiPrefix+"/audit-logs", handler.listAuditLogs)
}

func (h AuditHandler) listAuditLogs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		Error(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	currentUser := middleware.CurrentUser(r.Context())
	if !auth.IsAdmin(currentUser) {
		Error(w, http.StatusForbidden, "仅管理员可执行该操作。")
		return
	}

	type row struct {
		ID          string  `json:"id"`
		ActorUserID *string `json:"actor_user_id"`
		Action      string  `json:"action"`
		TargetType  string  `json:"target_type"`
		TargetID    string  `json:"target_id"`
		DetailRaw   string  `json:"detail"`
		CreatedAt   string  `json:"created_at"`
	}
	var rows []row
	if err := h.DB.QueryJSON(`SELECT id, actor_user_id, action, target_type, target_id, detail, created_at FROM audit_logs ORDER BY created_at DESC LIMIT 200`, &rows); err != nil {
		Error(w, http.StatusInternalServerError, "查询审计日志失败。")
		return
	}
	result := make([]models.AuditLogRead, 0, len(rows))
	for _, row := range rows {
		detail := map[string]any{}
		if row.DetailRaw != "" {
			_ = json.Unmarshal([]byte(row.DetailRaw), &detail)
		}
		result = append(result, models.AuditLogRead{
			ID:          row.ID,
			ActorUserID: row.ActorUserID,
			Action:      row.Action,
			TargetType:  row.TargetType,
			TargetID:    row.TargetID,
			Detail:      detail,
			CreatedAt:   row.CreatedAt,
		})
	}
	JSON(w, http.StatusOK, result)
}
