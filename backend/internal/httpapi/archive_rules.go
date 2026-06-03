package httpapi

import (
	"encoding/json"
	"net/http"
	"os"

	"gov-research-archive-dedup/backend/internal/config"
	"gov-research-archive-dedup/backend/internal/models"
)

func RegisterArchiveRules(mux *http.ServeMux, settings config.Settings, apiPrefix string) {
	handler := func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			listArchiveRules(w, settings)
		case http.MethodPost, http.MethodPut:
			Error(w, http.StatusMethodNotAllowed, "规则改为文件驱动，请修改 config/archive_rules.json。")
		default:
			Error(w, http.StatusMethodNotAllowed, "method not allowed")
		}
	}
	mux.HandleFunc(apiPrefix+"/archive-rules", handler)
}

func listArchiveRules(w http.ResponseWriter, settings config.Settings) {
	payload, err := os.ReadFile(settings.ArchiveRuleSeedPath)
	if err != nil {
		Error(w, http.StatusInternalServerError, "归档规则文件不存在。")
		return
	}
	var rows []models.ArchiveRuleRead
	if err := json.Unmarshal(payload, &rows); err != nil {
		Error(w, http.StatusInternalServerError, "归档规则文件解析失败。")
		return
	}
	for i := range rows {
		rows[i].ID = i + 1
		rows[i].CreatedAt = nil
		rows[i].UpdatedAt = nil
		if rows[i].RequiredFileKinds == nil {
			rows[i].RequiredFileKinds = []string{}
		}
		if rows[i].OptionalFileKinds == nil {
			rows[i].OptionalFileKinds = []string{}
		}
		if rows[i].StageRules == nil {
			rows[i].StageRules = map[string]map[string][]string{}
		}
		if rows[i].AllowedExtensions == nil {
			rows[i].AllowedExtensions = []string{}
		}
	}
	JSON(w, http.StatusOK, rows)
}
