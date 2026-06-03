package httpapi

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"gov-research-archive-dedup/backend/internal/config"
	"gov-research-archive-dedup/backend/internal/db"
	"gov-research-archive-dedup/backend/internal/middleware"
	"gov-research-archive-dedup/backend/internal/models"
	"gov-research-archive-dedup/backend/internal/services/audit"
	"gov-research-archive-dedup/backend/internal/services/auth"
	duplicatesvc "gov-research-archive-dedup/backend/internal/services/duplicate"
)

type DuplicateHandler struct {
	DB               *db.Client
	Settings         config.Settings
	AuthService      *auth.Service
	AuditService     *audit.Service
	DuplicateService *duplicatesvc.Service
}

func RegisterDuplicateTasks(mux *http.ServeMux, handler DuplicateHandler, apiPrefix string) {
	mux.HandleFunc(apiPrefix+"/duplicate-tasks", handler.handleDuplicateTasks)
	mux.HandleFunc(apiPrefix+"/duplicate-tasks/", handler.handleDuplicateTaskSubroutes)
}

func (h DuplicateHandler) handleDuplicateTasks(w http.ResponseWriter, r *http.Request) {
	currentUser := middleware.CurrentUser(r.Context())
	if currentUser == nil {
		Error(w, http.StatusUnauthorized, "无效用户。")
		return
	}
	switch r.Method {
	case http.MethodGet:
		h.listTasks(w, currentUser)
	case http.MethodPost:
		h.createTask(w, r, currentUser)
	default:
		Error(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (h DuplicateHandler) handleDuplicateTaskSubroutes(w http.ResponseWriter, r *http.Request) {
	currentUser := middleware.CurrentUser(r.Context())
	if currentUser == nil {
		Error(w, http.StatusUnauthorized, "无效用户。")
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/")
	api := strings.TrimPrefix(h.Settings.APIV1Prefix, "/")
	prefix := api + "/duplicate-tasks/"
	if !strings.HasPrefix(path, prefix) {
		http.NotFound(w, r)
		return
	}
	rest := strings.TrimPrefix(path, prefix)
	parts := strings.Split(rest, "/")
	if len(parts) == 1 && parts[0] != "" && r.Method == http.MethodGet {
		h.getTask(w, currentUser, parts[0])
		return
	}
	if len(parts) == 2 && parts[1] == "report" && r.Method == http.MethodGet {
		h.downloadReport(w, r, currentUser, parts[0])
		return
	}
	http.NotFound(w, r)
}

func (h DuplicateHandler) listTasks(w http.ResponseWriter, currentUser *models.User) {
	type row struct {
		ID                string  `json:"id"`
		SourceFilename    string  `json:"source_filename"`
		SourceExtension   string  `json:"source_extension"`
		SourceParseStatus string  `json:"source_parse_status"`
		Status            string  `json:"status"`
		Progress          int     `json:"progress"`
		ElapsedMs         *int    `json:"elapsed_ms"`
		ErrorMessage      *string `json:"error_message"`
		CreatedAt         string  `json:"created_at"`
		UpdatedAt         string  `json:"updated_at"`
	}
	query := `
		SELECT id, source_filename, source_extension, source_parse_status, status, progress, elapsed_ms, error_message, created_at, updated_at
		FROM duplicate_tasks
	`
	if !auth.IsAdmin(currentUser) {
		query += fmt.Sprintf(" WHERE created_by_user_id = %s", db.Quote(currentUser.ID))
	}
	query += " ORDER BY created_at DESC LIMIT 200"
	var rows []row
	if err := h.DB.QueryJSON(query, &rows); err != nil {
		Error(w, http.StatusInternalServerError, "查询查重任务失败。")
		return
	}
	items := make([]models.DuplicateTaskListItem, 0, len(rows))
	for _, item := range rows {
		items = append(items, models.DuplicateTaskListItem(item))
	}
	JSON(w, http.StatusOK, items)
}

func (h DuplicateHandler) createTask(w http.ResponseWriter, r *http.Request, currentUser *models.User) {
	if err := r.ParseMultipartForm(256 << 20); err != nil {
		Error(w, http.StatusBadRequest, "上传表单解析失败。")
		return
	}
	fileHeaders := r.MultipartForm.File["file"]
	if len(fileHeaders) == 0 {
		Error(w, http.StatusBadRequest, "请上传任务书文件。")
		return
	}
	header := fileHeaders[0]
	ext := strings.ToLower(filepath.Ext(header.Filename))
	if ext != ".pdf" && ext != ".doc" && ext != ".docx" {
		Error(w, http.StatusBadRequest, "查重仅支持 PDF/Word 文件。")
		return
	}
	saved, err := saveDuplicateUpload(h.Settings, currentUser.ID, header)
	if err != nil {
		Error(w, http.StatusInternalServerError, "保存查重文件失败。")
		return
	}
	insert := fmt.Sprintf(`
		INSERT INTO duplicate_tasks (
			id, created_by_user_id, source_filename, source_extension, source_mime_type, source_storage_path, source_sha256,
			source_page_count, source_page_texts, source_text, source_parse_status, status, progress, created_at, updated_at
		) VALUES (
			%s, %s, %s, %s, %s, %s, %s, 0, '[]', '', 'pending', '待处理', 0, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP
		)
	`, duplicateUUIDSQL(), db.Quote(currentUser.ID), db.Quote(saved.Filename), db.Quote(saved.Extension), db.Quote(saved.MimeType), db.Quote(saved.RelativePath), db.Quote(saved.SHA256))
	if err := h.DB.Exec(insert); err != nil {
		Error(w, http.StatusInternalServerError, "创建查重任务失败。")
		return
	}
	type row struct {
		ID string `json:"id"`
	}
	var rows []row
	if err := h.DB.QueryJSON(fmt.Sprintf(`SELECT id FROM duplicate_tasks WHERE created_by_user_id = %s ORDER BY created_at DESC LIMIT 1`, db.Quote(currentUser.ID)), &rows); err != nil || len(rows) == 0 {
		Error(w, http.StatusInternalServerError, "创建查重任务失败。")
		return
	}
	taskID := rows[0].ID
	_ = h.AuditService.Append(currentUser, "duplicate_task.created", "duplicate_task", taskID, map[string]any{
		"source_filename": saved.Filename,
		"source_sha256":   saved.SHA256,
	})
	h.DuplicateService.Enqueue(taskID)
	task, found, err := h.DuplicateService.GetTask(taskID)
	if err != nil || !found {
		Error(w, http.StatusInternalServerError, "创建查重任务失败。")
		return
	}
	JSON(w, http.StatusAccepted, models.DuplicateTaskCreateResponse{Task: task})
}

func (h DuplicateHandler) getTask(w http.ResponseWriter, currentUser *models.User, taskID string) {
	task, found, err := h.DuplicateService.GetTask(taskID)
	if err != nil {
		Error(w, http.StatusInternalServerError, "查询查重任务失败。")
		return
	}
	if !found {
		Error(w, http.StatusNotFound, "查重任务不存在。")
		return
	}
	if !auth.IsAdmin(currentUser) {
		var rows []struct {
			CreatedByUserID string `json:"created_by_user_id"`
		}
		if err := h.DB.QueryJSON(fmt.Sprintf(`SELECT created_by_user_id FROM duplicate_tasks WHERE id = %s LIMIT 1`, db.Quote(taskID)), &rows); err != nil || len(rows) == 0 {
			Error(w, http.StatusNotFound, "查重任务不存在。")
			return
		}
		if rows[0].CreatedByUserID != currentUser.ID {
			Error(w, http.StatusForbidden, "无权访问他人的查重任务。")
			return
		}
	}
	JSON(w, http.StatusOK, task)
}

func (h DuplicateHandler) downloadReport(w http.ResponseWriter, r *http.Request, currentUser *models.User, taskID string) {
	task, found, err := h.DuplicateService.GetTask(taskID)
	if err != nil {
		Error(w, http.StatusInternalServerError, "查询查重任务失败。")
		return
	}
	if !found {
		Error(w, http.StatusNotFound, "查重任务不存在。")
		return
	}
	if !auth.IsAdmin(currentUser) {
		var rows []struct {
			CreatedByUserID string `json:"created_by_user_id"`
		}
		if err := h.DB.QueryJSON(fmt.Sprintf(`SELECT created_by_user_id FROM duplicate_tasks WHERE id = %s LIMIT 1`, db.Quote(taskID)), &rows); err != nil || len(rows) == 0 {
			Error(w, http.StatusNotFound, "查重任务不存在。")
			return
		}
		if rows[0].CreatedByUserID != currentUser.ID {
			Error(w, http.StatusForbidden, "无权访问他人的查重任务。")
			return
		}
	}
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "" {
		format = "html"
	}
	if format == "pdf" {
		Error(w, http.StatusBadRequest, "PDF 导出请在桌面端使用“下载PDF”按钮（与查看报告同源）。")
		return
	}
	if task.ReportHTMLPath == nil || *task.ReportHTMLPath == "" {
		Error(w, http.StatusNotFound, "报告尚未生成。")
		return
	}
	filePath := *task.ReportHTMLPath
	if !filepath.IsAbs(filePath) {
		filePath = filepath.Join(h.Settings.DataDir, filePath)
	}
	if _, err := os.Stat(filePath); err != nil {
		Error(w, http.StatusNotFound, "报告文件不存在。")
		return
	}
	http.ServeFile(w, r, filePath)
}

func saveDuplicateUpload(settings config.Settings, userID string, header *multipart.FileHeader) (duplicateUpload, error) {
	return saveUploadedFile(filepath.Join(settings.UploadDir, "duplicate-tasks", userID), settings.DataDir, header)
}

type duplicateUpload struct {
	Filename     string
	Extension    string
	MimeType     string
	SHA256       string
	RelativePath string
}

func saveUploadedFile(targetDir, dataDir string, header *multipart.FileHeader) (duplicateUpload, error) {
	source, err := header.Open()
	if err != nil {
		return duplicateUpload{}, err
	}
	defer source.Close()
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return duplicateUpload{}, err
	}
	targetPath := filepath.Join(targetDir, randomHex(16)+strings.ToLower(filepath.Ext(header.Filename)))
	file, err := os.Create(targetPath)
	if err != nil {
		return duplicateUpload{}, err
	}
	defer file.Close()
	hasher := sha256.New()
	if _, err := io.Copy(io.MultiWriter(file, hasher), source); err != nil {
		return duplicateUpload{}, err
	}
	relative, err := filepath.Rel(dataDir, targetPath)
	if err != nil {
		return duplicateUpload{}, err
	}
	return duplicateUpload{
		Filename:     header.Filename,
		Extension:    strings.ToLower(filepath.Ext(header.Filename)),
		MimeType:     contentTypeOrDefault(header.Header.Get("Content-Type")),
		SHA256:       hex.EncodeToString(hasher.Sum(nil)),
		RelativePath: filepath.ToSlash(relative),
	}, nil
}

func contentTypeOrDefault(value string) string {
	if strings.TrimSpace(value) == "" {
		return "application/octet-stream"
	}
	return value
}

func duplicateUUIDSQL() string {
	return "lower(hex(randomblob(4))) || '-' || lower(hex(randomblob(2))) || '-4' || substr(lower(hex(randomblob(2))), 2) || '-' || " +
		"substr('89ab', abs(random()) % 4 + 1, 1) || substr(lower(hex(randomblob(2))), 2) || '-' || lower(hex(randomblob(6)))"
}

func randomHex(size int) string {
	buf := make([]byte, size)
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}
