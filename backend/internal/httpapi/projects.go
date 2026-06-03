package httpapi

import (
	"archive/zip"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"gov-research-archive-dedup/backend/internal/config"
	"gov-research-archive-dedup/backend/internal/db"
	"gov-research-archive-dedup/backend/internal/middleware"
	"gov-research-archive-dedup/backend/internal/models"
	"gov-research-archive-dedup/backend/internal/services/audit"
	"gov-research-archive-dedup/backend/internal/services/auth"
	"gov-research-archive-dedup/backend/internal/services/documentparser"
	"gov-research-archive-dedup/backend/internal/services/fingerprint"
	"gov-research-archive-dedup/backend/internal/services/parsedstore"
)

type ProjectHandler struct {
	DB           *db.Client
	Settings     config.Settings
	AuthService  *auth.Service
	AuditService *audit.Service
}

func RegisterProjects(mux *http.ServeMux, handler ProjectHandler, apiPrefix string) {
	mux.HandleFunc(apiPrefix+"/projects", handler.handleProjects)
	mux.HandleFunc(apiPrefix+"/projects/", handler.handleProjectSubroutes)
}

func (h ProjectHandler) handleProjects(w http.ResponseWriter, r *http.Request) {
	currentUser := middleware.CurrentUser(r.Context())
	if currentUser == nil {
		Error(w, http.StatusUnauthorized, "无效用户。")
		return
	}
	switch r.Method {
	case http.MethodGet:
		h.listProjects(w, currentUser)
	case http.MethodPost:
		h.createProject(w, r, currentUser)
	default:
		Error(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (h ProjectHandler) handleProjectSubroutes(w http.ResponseWriter, r *http.Request) {
	currentUser := middleware.CurrentUser(r.Context())
	if currentUser == nil {
		Error(w, http.StatusUnauthorized, "无效用户。")
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/")
	api := strings.TrimPrefix(h.Settings.APIV1Prefix, "/")
	prefix := api + "/projects/"
	if !strings.HasPrefix(path, prefix) {
		http.NotFound(w, r)
		return
	}
	rest := strings.TrimPrefix(path, prefix)
	parts := strings.Split(rest, "/")
	if len(parts) == 1 && parts[0] == "archive" && r.Method == http.MethodPost {
		h.archiveProject(w, r, currentUser)
		return
	}
	if len(parts) >= 2 && parts[0] == "admin" {
		h.handleProjectAdminRoutes(w, r, currentUser, parts[1:])
		return
	}
	if len(parts) == 1 && parts[0] != "" && r.Method == http.MethodGet {
		h.getProject(w, currentUser, parts[0])
		return
	}
	if len(parts) == 4 && parts[1] == "files" && parts[3] == "download" && r.Method == http.MethodGet {
		h.downloadProjectFile(w, r, currentUser, parts[0], parts[2])
		return
	}
	if len(parts) == 2 && parts[1] == "stages" && r.Method == http.MethodGet {
		h.listProjectStages(w, currentUser, parts[0])
		return
	}
	if len(parts) == 4 && parts[1] == "stages" && parts[3] == "unlock-requests" && r.Method == http.MethodPost {
		h.createStageUnlockRequest(w, r, currentUser, parts[0], parts[2])
		return
	}
	if len(parts) == 4 && parts[1] == "stages" && parts[3] == "unlock" && r.Method == http.MethodPost {
		h.adminUnlockStageDirect(w, currentUser, parts[0], parts[2])
		return
	}
	if len(parts) == 4 && parts[1] == "stages" && parts[3] == "snapshots" && r.Method == http.MethodGet {
		h.listStageSnapshots(w, currentUser, parts[0], parts[2])
		return
	}
	if len(parts) == 6 && parts[1] == "stages" && parts[3] == "snapshots" && parts[5] == "download" && r.Method == http.MethodGet {
		h.downloadStageSnapshot(w, r, currentUser, parts[0], parts[2], parts[4])
		return
	}
	http.NotFound(w, r)
}

func (h ProjectHandler) handleProjectAdminRoutes(w http.ResponseWriter, r *http.Request, currentUser *models.User, parts []string) {
	if len(parts) == 1 && parts[0] == "stage-unlock-requests" && r.Method == http.MethodGet {
		h.listAdminStageUnlockRequests(w, currentUser)
		return
	}
	if len(parts) == 3 && parts[0] == "stage-unlock-requests" && parts[2] == "approve" && r.Method == http.MethodPost {
		h.reviewStageUnlockRequest(w, r, currentUser, parts[1], true)
		return
	}
	if len(parts) == 3 && parts[0] == "stage-unlock-requests" && parts[2] == "reject" && r.Method == http.MethodPost {
		h.reviewStageUnlockRequest(w, r, currentUser, parts[1], false)
		return
	}
	http.NotFound(w, r)
}

func (h ProjectHandler) listProjects(w http.ResponseWriter, currentUser *models.User) {
	type row struct {
		ID              string `json:"id"`
		ProjectName     string `json:"project_name"`
		ProjectCode     string `json:"project_code"`
		ProjectType     string `json:"project_type"`
		Division        string `json:"division"`
		Department      string `json:"department"`
		OwnerName       string `json:"owner_name"`
		UploaderName    string `json:"uploader_name"`
		UploaderContact string `json:"uploader_contact"`
		ProjectStatus   string `json:"project_status"`
		ArchiveStatus   string `json:"archive_status"`
		CreatedAt       string `json:"created_at"`
		UpdatedAt       string `json:"updated_at"`
	}
	query := `
		SELECT id, project_name, project_code, project_type, division, department, owner_name, uploader_name,
		       uploader_contact, lower(project_status) AS project_status, lower(archive_status) AS archive_status,
		       created_at, updated_at
		FROM projects
	`
	if !auth.IsAdmin(currentUser) {
		keys := relationKeys(currentUser)
		query += fmt.Sprintf(`
			WHERE uploader_name IN (%s) OR owner_name IN (%s)
		`, keys, keys)
	}
	query += ` ORDER BY updated_at DESC`
	var rows []row
	if err := h.DB.QueryJSON(query, &rows); err != nil {
		Error(w, http.StatusInternalServerError, "查询项目列表失败。")
		return
	}
	items := make([]models.ProjectListItem, 0, len(rows))
	for _, item := range rows {
		items = append(items, models.ProjectListItem(item))
	}
	JSON(w, http.StatusOK, items)
}

func (h ProjectHandler) getProject(w http.ResponseWriter, currentUser *models.User, projectID string) {
	project, found, err := h.fetchProject(projectID)
	if err != nil {
		Error(w, http.StatusInternalServerError, "查询项目失败。")
		return
	}
	if !found {
		Error(w, http.StatusNotFound, "项目不存在。")
		return
	}
	if !canAccessProject(project.ProjectListItem, currentUser) {
		Error(w, http.StatusForbidden, "无权访问该项目。")
		return
	}
	JSON(w, http.StatusOK, project)
}

func (h ProjectHandler) downloadProjectFile(w http.ResponseWriter, r *http.Request, currentUser *models.User, projectID, fileID string) {
	project, found, err := h.fetchProject(projectID)
	if err != nil {
		Error(w, http.StatusInternalServerError, "查询项目失败。")
		return
	}
	if !found {
		Error(w, http.StatusNotFound, "项目不存在。")
		return
	}
	if !canAccessProject(project.ProjectListItem, currentUser) {
		Error(w, http.StatusForbidden, "无权下载该项目文件。")
		return
	}
	var selected *models.ProjectFileRead
	for i := range project.Files {
		if project.Files[i].ID == fileID {
			selected = &project.Files[i]
			break
		}
	}
	if selected == nil {
		Error(w, http.StatusNotFound, "项目文件不存在。")
		return
	}

	type storageRow struct {
		StoragePath string `json:"storage_path"`
		MimeType    string `json:"mime_type"`
		Filename    string `json:"filename"`
	}
	var rows []storageRow
	query := fmt.Sprintf(`
		SELECT storage_path, mime_type, filename
		FROM project_files
		WHERE id = %s AND project_id = %s
		LIMIT 1
	`, db.Quote(fileID), db.Quote(projectID))
	if err := h.DB.QueryJSON(query, &rows); err != nil {
		Error(w, http.StatusInternalServerError, "查询文件失败。")
		return
	}
	if len(rows) == 0 {
		Error(w, http.StatusNotFound, "项目文件不存在。")
		return
	}
	filePath := rows[0].StoragePath
	if !filepath.IsAbs(filePath) {
		filePath = filepath.Join(h.Settings.DataDir, filePath)
	}
	if _, err := os.Stat(filePath); err != nil {
		Error(w, http.StatusNotFound, "文件不存在。")
		return
	}
	if rows[0].MimeType != "" {
		w.Header().Set("Content-Type", rows[0].MimeType)
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s\"", rows[0].Filename))
	http.ServeFile(w, r, filePath)
}

func (h ProjectHandler) listProjectStages(w http.ResponseWriter, currentUser *models.User, projectID string) {
	project, found, err := h.fetchProject(projectID)
	if err != nil {
		Error(w, http.StatusInternalServerError, "查询项目失败。")
		return
	}
	if !found {
		Error(w, http.StatusNotFound, "项目不存在。")
		return
	}
	if !canAccessProject(project.ProjectListItem, currentUser) {
		Error(w, http.StatusForbidden, "无权访问该项目。")
		return
	}
	type row struct {
		StageCode        string  `json:"stage_code"`
		Status           string  `json:"status"`
		ArchivedByUserID *string `json:"archived_by_user_id"`
		ArchivedAt       *string `json:"archived_at"`
	}
	var rows []row
	query := fmt.Sprintf(`
		SELECT stage_code, status, archived_by_user_id, archived_at
		FROM project_archive_stages
		WHERE project_id = %s
		ORDER BY stage_code ASC
	`, db.Quote(projectID))
	if err := h.DB.QueryJSON(query, &rows); err != nil {
		Error(w, http.StatusInternalServerError, "查询项目阶段失败。")
		return
	}
	stages := make([]models.ProjectArchiveStageRead, 0, len(rows))
	for _, item := range rows {
		stages = append(stages, models.ProjectArchiveStageRead{
			StageCode:        item.StageCode,
			Status:           item.Status,
			ArchivedByUserID: item.ArchivedByUserID,
			ArchivedAt:       item.ArchivedAt,
		})
	}
	JSON(w, http.StatusOK, stages)
}

func (h ProjectHandler) createStageUnlockRequest(w http.ResponseWriter, r *http.Request, currentUser *models.User, projectID, stageCode string) {
	if auth.IsAdmin(currentUser) {
		Error(w, http.StatusBadRequest, "管理员无需提交解锁申请。")
		return
	}
	project, found, err := h.fetchProject(projectID)
	if err != nil {
		Error(w, http.StatusInternalServerError, "查询项目失败。")
		return
	}
	if !found {
		Error(w, http.StatusNotFound, "项目不存在。")
		return
	}
	if !canAccessProject(project.ProjectListItem, currentUser) {
		Error(w, http.StatusForbidden, "无权申请该项目阶段解锁。")
		return
	}
	stage, err := h.getOrCreateStage(projectID, stageCode)
	if err != nil {
		Error(w, http.StatusInternalServerError, "查询项目阶段失败。")
		return
	}
	if stage.Status != "archived" {
		Error(w, http.StatusBadRequest, "该阶段未归档，无需申请解锁。")
		return
	}

	var payload models.StageUnlockRequestCreate
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		Error(w, http.StatusBadRequest, "请求体格式错误。")
		return
	}
	payload.Reason = strings.TrimSpace(payload.Reason)
	if payload.Reason == "" {
		Error(w, http.StatusBadRequest, "reason 不能为空。")
		return
	}

	var counts []struct {
		Count int `json:"count"`
	}
	pendingQuery := fmt.Sprintf(`
		SELECT COUNT(1) AS count
		FROM stage_unlock_requests
		WHERE project_id = %s AND stage_code = %s AND status = 'pending'
	`, db.Quote(projectID), db.Quote(stageCode))
	if err := h.DB.QueryJSON(pendingQuery, &counts); err != nil {
		Error(w, http.StatusInternalServerError, "查询解锁申请失败。")
		return
	}
	if len(counts) > 0 && counts[0].Count > 0 {
		Error(w, http.StatusConflict, "已存在待审批申请。")
		return
	}

	insertQuery := fmt.Sprintf(`
		INSERT INTO stage_unlock_requests (
			id, project_id, stage_code, requester_user_id, reason, status, created_at, updated_at
		) VALUES (
			%s, %s, %s, %s, %s, 'pending', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP
		)
	`, newUUIDSQL(), db.Quote(projectID), db.Quote(stageCode), db.Quote(currentUser.ID), db.Quote(payload.Reason))
	if err := h.DB.Exec(insertQuery); err != nil {
		Error(w, http.StatusInternalServerError, "创建解锁申请失败。")
		return
	}

	requestItem, found, err := h.getStageUnlockRequestByProjectStage(projectID, stageCode, "pending")
	if err != nil || !found {
		Error(w, http.StatusInternalServerError, "创建解锁申请失败。")
		return
	}
	_ = h.AuditService.Append(currentUser, "stage_unlock.requested", "project", projectID, map[string]any{
		"stage_code": stageCode,
		"request_id": requestItem.ID,
	})
	JSON(w, http.StatusCreated, requestItem)
}

func (h ProjectHandler) listAdminStageUnlockRequests(w http.ResponseWriter, currentUser *models.User) {
	if !auth.IsAdmin(currentUser) {
		Error(w, http.StatusForbidden, "仅管理员可查看审批列表。")
		return
	}
	rows, err := h.listStageUnlockRequests()
	if err != nil {
		Error(w, http.StatusInternalServerError, "查询解锁申请失败。")
		return
	}
	JSON(w, http.StatusOK, rows)
}

func (h ProjectHandler) reviewStageUnlockRequest(w http.ResponseWriter, r *http.Request, currentUser *models.User, requestID string, approve bool) {
	if !auth.IsAdmin(currentUser) {
		Error(w, http.StatusForbidden, "仅管理员可审批。")
		return
	}
	requestItem, found, err := h.getStageUnlockRequest(requestID)
	if err != nil {
		Error(w, http.StatusInternalServerError, "查询解锁申请失败。")
		return
	}
	if !found {
		Error(w, http.StatusNotFound, "申请不存在。")
		return
	}
	if requestItem.Status != "pending" {
		Error(w, http.StatusBadRequest, "该申请已处理。")
		return
	}

	var payload models.StageUnlockReview
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil && err.Error() != "EOF" {
		Error(w, http.StatusBadRequest, "请求体格式错误。")
		return
	}
	payload.Comment = strings.TrimSpace(payload.Comment)

	if approve {
		stage, err := h.getOrCreateStage(requestItem.ProjectID, requestItem.StageCode)
		if err != nil {
			Error(w, http.StatusInternalServerError, "更新项目阶段失败。")
			return
		}
		_ = stage
		stageUpdate := fmt.Sprintf(`
			UPDATE project_archive_stages
			SET status = 'draft', archived_by_user_id = NULL, archived_at = NULL, updated_at = CURRENT_TIMESTAMP
			WHERE project_id = %s AND stage_code = %s
		`, db.Quote(requestItem.ProjectID), db.Quote(requestItem.StageCode))
		if err := h.DB.Exec(stageUpdate); err != nil {
			Error(w, http.StatusInternalServerError, "更新项目阶段失败。")
			return
		}
		if err := h.insertStageArchiveHistory(requestItem.ProjectID, requestItem.StageCode, "unlocked", &currentUser.ID, &requestItem.ID, nullableTrimmedString(payload.Comment), "[]"); err != nil {
			Error(w, http.StatusInternalServerError, "写入归档历史失败。")
			return
		}
	}

	statusValue := "rejected"
	action := "stage_unlock.rejected"
	if approve {
		statusValue = "approved"
		action = "stage_unlock.approved"
	}
	updateQuery := fmt.Sprintf(`
		UPDATE stage_unlock_requests
		SET status = %s, reviewer_user_id = %s, reviewed_at = CURRENT_TIMESTAMP, review_comment = %s, updated_at = CURRENT_TIMESTAMP
		WHERE id = %s
	`, db.Quote(statusValue), db.Quote(currentUser.ID), db.QuoteNullable(nullableTrimmedString(payload.Comment)), db.Quote(requestID))
	if err := h.DB.Exec(updateQuery); err != nil {
		Error(w, http.StatusInternalServerError, "更新解锁申请失败。")
		return
	}

	requestItem, found, err = h.getStageUnlockRequest(requestID)
	if err != nil || !found {
		Error(w, http.StatusInternalServerError, "更新解锁申请失败。")
		return
	}
	_ = h.AuditService.Append(currentUser, action, "project", requestItem.ProjectID, map[string]any{
		"stage_code": requestItem.StageCode,
		"request_id": requestItem.ID,
	})
	JSON(w, http.StatusOK, requestItem)
}

func (h ProjectHandler) adminUnlockStageDirect(w http.ResponseWriter, currentUser *models.User, projectID, stageCode string) {
	if !auth.IsAdmin(currentUser) {
		Error(w, http.StatusForbidden, "仅管理员可直接解锁阶段。")
		return
	}
	_, found, err := h.fetchProject(projectID)
	if err != nil {
		Error(w, http.StatusInternalServerError, "查询项目失败。")
		return
	}
	if !found {
		Error(w, http.StatusNotFound, "项目不存在。")
		return
	}
	if _, err := h.getOrCreateStage(projectID, stageCode); err != nil {
		Error(w, http.StatusInternalServerError, "更新项目阶段失败。")
		return
	}
	updateQuery := fmt.Sprintf(`
		UPDATE project_archive_stages
		SET status = 'draft', archived_by_user_id = NULL, archived_at = NULL, updated_at = CURRENT_TIMESTAMP
		WHERE project_id = %s AND stage_code = %s
	`, db.Quote(projectID), db.Quote(stageCode))
	if err := h.DB.Exec(updateQuery); err != nil {
		Error(w, http.StatusInternalServerError, "更新项目阶段失败。")
		return
	}
	note := "管理员直接解锁已归档阶段"
	if err := h.insertStageArchiveHistory(projectID, stageCode, "admin_unlocked", &currentUser.ID, nil, &note, "[]"); err != nil {
		Error(w, http.StatusInternalServerError, "写入归档历史失败。")
		return
	}
	stage, err := h.getStage(projectID, stageCode)
	if err != nil {
		Error(w, http.StatusInternalServerError, "查询项目阶段失败。")
		return
	}
	_ = h.AuditService.Append(currentUser, "stage_unlock.admin_direct", "project", projectID, map[string]any{
		"stage_code": stageCode,
	})
	JSON(w, http.StatusOK, stage)
}

func (h ProjectHandler) listStageSnapshots(w http.ResponseWriter, currentUser *models.User, projectID, stageCode string) {
	project, found, err := h.fetchProject(projectID)
	if err != nil {
		Error(w, http.StatusInternalServerError, "查询项目失败。")
		return
	}
	if !found {
		Error(w, http.StatusNotFound, "项目不存在。")
		return
	}
	if !canAccessProject(project.ProjectListItem, currentUser) {
		Error(w, http.StatusForbidden, "无权访问该项目。")
		return
	}
	rows, err := h.fetchStageSnapshots(projectID, stageCode)
	if err != nil {
		Error(w, http.StatusInternalServerError, "查询阶段快照失败。")
		return
	}
	JSON(w, http.StatusOK, rows)
}

func (h ProjectHandler) downloadStageSnapshot(w http.ResponseWriter, r *http.Request, currentUser *models.User, projectID, stageCode, snapshotID string) {
	project, found, err := h.fetchProject(projectID)
	if err != nil {
		Error(w, http.StatusInternalServerError, "查询项目失败。")
		return
	}
	if !found {
		Error(w, http.StatusNotFound, "项目不存在。")
		return
	}
	if !canAccessProject(project.ProjectListItem, currentUser) {
		Error(w, http.StatusForbidden, "无权下载该项目快照。")
		return
	}
	snapshot, found, err := h.getStageSnapshot(projectID, stageCode, snapshotID)
	if err != nil {
		Error(w, http.StatusInternalServerError, "查询阶段快照失败。")
		return
	}
	if !found {
		Error(w, http.StatusNotFound, "快照不存在。")
		return
	}
	filePath := snapshot.ZipStoragePath
	if !filepath.IsAbs(filePath) {
		filePath = filepath.Join(h.Settings.DataDir, filePath)
	}
	if _, err := os.Stat(filePath); err != nil {
		Error(w, http.StatusNotFound, "快照文件不存在。")
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s\"", filepath.Base(filePath)))
	http.ServeFile(w, r, filePath)
}

func (h ProjectHandler) createProject(w http.ResponseWriter, r *http.Request, currentUser *models.User) {
	var payload models.ProjectCreate
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		Error(w, http.StatusBadRequest, "请求体格式错误。")
		return
	}
	payload.ProjectName = strings.TrimSpace(payload.ProjectName)
	payload.ProjectCode = strings.TrimSpace(payload.ProjectCode)
	payload.ProjectType = strings.TrimSpace(payload.ProjectType)
	payload.Division = strings.TrimSpace(payload.Division)
	payload.Department = strings.TrimSpace(payload.Department)
	payload.OwnerName = strings.TrimSpace(payload.OwnerName)
	payload.UploaderName = strings.TrimSpace(payload.UploaderName)
	payload.UploaderContact = strings.TrimSpace(payload.UploaderContact)

	required := map[string]string{
		"project_name":     payload.ProjectName,
		"project_code":     payload.ProjectCode,
		"project_type":     payload.ProjectType,
		"division":         payload.Division,
		"department":       payload.Department,
		"owner_name":       payload.OwnerName,
		"uploader_name":    payload.UploaderName,
		"uploader_contact": payload.UploaderContact,
	}
	for field, value := range required {
		if value == "" {
			Error(w, http.StatusBadRequest, field+" 不能为空。")
			return
		}
	}
	if !archiveRuleExists(h.Settings, payload.ProjectType) {
		Error(w, http.StatusNotFound, "未找到已启用的归档规则: "+payload.ProjectType)
		return
	}
	type countRow struct {
		Count int `json:"count"`
	}
	var counts []countRow
	if err := h.DB.QueryJSON(fmt.Sprintf(`SELECT COUNT(1) AS count FROM projects WHERE project_code = %s`, db.Quote(payload.ProjectCode)), &counts); err != nil {
		Error(w, http.StatusInternalServerError, "查询项目失败。")
		return
	}
	if len(counts) > 0 && counts[0].Count > 0 {
		Error(w, http.StatusConflict, "项目编号已存在。")
		return
	}

	uploaderName := payload.UploaderName
	uploaderUserID := (*string)(nil)
	if !auth.IsAdmin(currentUser) {
		uploaderName = currentUser.Username
		uploaderUserID = &currentUser.ID
	}
	var ownerUserID *string
	if payload.OwnerName == currentUser.Username || payload.OwnerName == currentUser.DisplayName {
		ownerUserID = &currentUser.ID
	}

	insertQuery := fmt.Sprintf(`
		INSERT INTO projects (
			id, project_name, project_code, project_type, division, department, owner_name, owner_user_id,
			uploader_name, uploader_user_id, uploader_contact, project_status, archive_status, created_at, updated_at
		) VALUES (
			lower(hex(randomblob(4))) || '-' || lower(hex(randomblob(2))) || '-4' || substr(lower(hex(randomblob(2))), 2) || '-' ||
			substr('89ab', abs(random()) %% 4 + 1, 1) || substr(lower(hex(randomblob(2))), 2) || '-' || lower(hex(randomblob(6))),
			%s, %s, %s, %s, %s, %s, %s, %s, %s, %s, 'ACTIVE', 'ARCHIVED', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP
		)
	`,
		db.Quote(payload.ProjectName),
		db.Quote(payload.ProjectCode),
		db.Quote(payload.ProjectType),
		db.Quote(payload.Division),
		db.Quote(payload.Department),
		db.Quote(payload.OwnerName),
		db.QuoteNullable(ownerUserID),
		db.Quote(uploaderName),
		db.QuoteNullable(uploaderUserID),
		db.Quote(payload.UploaderContact),
	)
	if err := h.DB.Exec(insertQuery); err != nil {
		Error(w, http.StatusInternalServerError, "创建项目失败。")
		return
	}

	var ids []struct {
		ID string `json:"id"`
	}
	if err := h.DB.QueryJSON(fmt.Sprintf(`SELECT id FROM projects WHERE project_code = %s LIMIT 1`, db.Quote(payload.ProjectCode)), &ids); err != nil || len(ids) == 0 {
		Error(w, http.StatusInternalServerError, "创建项目失败。")
		return
	}
	projectID := ids[0].ID
	_ = h.AuditService.Append(currentUser, "project.created", "project", projectID, map[string]any{
		"project_code": payload.ProjectCode,
		"project_type": payload.ProjectType,
	})

	project, found, err := h.fetchProject(projectID)
	if err != nil || !found {
		Error(w, http.StatusInternalServerError, "创建项目失败。")
		return
	}
	JSON(w, http.StatusCreated, project)
}

func (h ProjectHandler) archiveProject(w http.ResponseWriter, r *http.Request, currentUser *models.User) {
	if err := r.ParseMultipartForm(512 << 20); err != nil {
		Error(w, http.StatusBadRequest, "归档表单解析失败。")
		return
	}
	requiredFields := map[string]string{
		"project_name":     strings.TrimSpace(r.FormValue("project_name")),
		"project_code":     strings.TrimSpace(r.FormValue("project_code")),
		"project_type":     strings.TrimSpace(r.FormValue("project_type")),
		"division":         strings.TrimSpace(r.FormValue("division")),
		"department":       strings.TrimSpace(r.FormValue("department")),
		"owner_name":       strings.TrimSpace(r.FormValue("owner_name")),
		"uploader_name":    strings.TrimSpace(r.FormValue("uploader_name")),
		"uploader_contact": strings.TrimSpace(r.FormValue("uploader_contact")),
		"stage_code":       strings.TrimSpace(r.FormValue("stage_code")),
	}
	for field, value := range requiredFields {
		if value == "" {
			Error(w, http.StatusBadRequest, field+" 不能为空。")
			return
		}
	}
	stageCode := requiredFields["stage_code"]
	if !isValidStageCode(stageCode) {
		Error(w, http.StatusBadRequest, "非法阶段编码: "+stageCode)
		return
	}

	rule, found := loadArchiveRule(h.Settings, requiredFields["project_type"])
	if !found {
		Error(w, http.StatusNotFound, "未找到已启用的归档规则: "+requiredFields["project_type"])
		return
	}

	fileKinds := r.MultipartForm.Value["file_kinds"]
	fileHeaders := r.MultipartForm.File["files"]
	if len(fileKinds) != len(fileHeaders) {
		Error(w, http.StatusBadRequest, "file_kinds 数量必须与 files 数量一致。")
		return
	}
	if len(fileHeaders) > 0 {
		if err := validateArchiveUpload(rule, stageCode, fileKinds, fileHeaders); err != nil {
			Error(w, http.StatusBadRequest, err.Error())
			return
		}
	}

	project, found, err := h.findProjectByCode(requiredFields["project_code"])
	if err != nil {
		Error(w, http.StatusInternalServerError, "查询项目失败。")
		return
	}
	created := false
	effectiveUploaderName := requiredFields["uploader_name"]
	if !auth.IsAdmin(currentUser) {
		effectiveUploaderName = currentUser.Username
	}
	ownerUserID := (*string)(nil)
	if requiredFields["owner_name"] == currentUser.Username || requiredFields["owner_name"] == currentUser.DisplayName {
		ownerUserID = &currentUser.ID
	}

	if !found {
		if len(fileHeaders) == 0 {
			Error(w, http.StatusBadRequest, "新建项目首次归档必须上传至少一个文件。")
			return
		}
		uploaderUserID := &currentUser.ID
		if auth.IsAdmin(currentUser) {
			uploaderUserID = nil
		}
		insertQuery := fmt.Sprintf(`
			INSERT INTO projects (
				id, project_name, project_code, project_type, division, department, owner_name, owner_user_id,
				uploader_name, uploader_user_id, uploader_contact, project_status, archive_status, created_at, updated_at
			) VALUES (
				%s, %s, %s, %s, %s, %s, %s, %s, %s, %s, %s, 'ACTIVE', 'ARCHIVED', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP
			)
		`,
			newUUIDSQL(),
			db.Quote(requiredFields["project_name"]),
			db.Quote(requiredFields["project_code"]),
			db.Quote(requiredFields["project_type"]),
			db.Quote(requiredFields["division"]),
			db.Quote(requiredFields["department"]),
			db.Quote(requiredFields["owner_name"]),
			db.QuoteNullable(ownerUserID),
			db.Quote(effectiveUploaderName),
			db.QuoteNullable(uploaderUserID),
			db.Quote(requiredFields["uploader_contact"]),
		)
		if err := h.DB.Exec(insertQuery); err != nil {
			Error(w, http.StatusInternalServerError, "创建项目失败。")
			return
		}
		project, found, err = h.findProjectByCode(requiredFields["project_code"])
		if err != nil || !found {
			Error(w, http.StatusInternalServerError, "创建项目失败。")
			return
		}
		created = true
	} else {
		if !canAccessProject(project.ProjectListItem, currentUser) {
			Error(w, http.StatusForbidden, "无权归档他人项目。")
			return
		}
		uploaderUserIDExpr := "uploader_user_id"
		if !auth.IsAdmin(currentUser) {
			uploaderUserIDExpr = db.Quote(currentUser.ID)
		}
		updateQuery := fmt.Sprintf(`
			UPDATE projects
			SET project_name = %s, project_type = %s, division = %s, department = %s,
			    owner_name = %s, owner_user_id = %s, uploader_name = %s, uploader_user_id = %s,
			    uploader_contact = %s, updated_at = CURRENT_TIMESTAMP
			WHERE id = %s
		`,
			db.Quote(requiredFields["project_name"]),
			db.Quote(requiredFields["project_type"]),
			db.Quote(requiredFields["division"]),
			db.Quote(requiredFields["department"]),
			db.Quote(requiredFields["owner_name"]),
			db.QuoteNullable(ownerUserID),
			db.Quote(effectiveUploaderName),
			uploaderUserIDExpr,
			db.Quote(requiredFields["uploader_contact"]),
			db.Quote(project.ID),
		)
		if err := h.DB.Exec(updateQuery); err != nil {
			Error(w, http.StatusInternalServerError, "更新项目失败。")
			return
		}
		project, found, err = h.fetchProject(project.ID)
		if err != nil || !found {
			Error(w, http.StatusInternalServerError, "更新项目失败。")
			return
		}
	}

	stage, err := h.getOrCreateStage(project.ID, stageCode)
	if err != nil {
		Error(w, http.StatusInternalServerError, "查询项目阶段失败。")
		return
	}
	if stage.Status == "archived" {
		Error(w, http.StatusConflict, "该阶段已归档，需申请解锁后修改。")
		return
	}

	requiredKinds := getStageRequiredKinds(rule, stageCode)
	existingCurrent := h.currentStageFiles(project.Files, stageCode)
	providedKinds := map[string]struct{}{}
	for _, kind := range fileKinds {
		providedKinds[kind] = struct{}{}
	}
	for kind := range existingCurrent {
		providedKinds[kind] = struct{}{}
	}
	missingKinds := make([]string, 0)
	for _, kind := range requiredKinds {
		if _, ok := providedKinds[kind]; !ok {
			missingKinds = append(missingKinds, kind)
		}
	}
	if len(missingKinds) > 0 {
		Error(w, http.StatusBadRequest, "缺少当前阶段必传文件: "+strings.Join(missingKinds, ", "))
		return
	}

	if len(fileHeaders) == 0 && len(existingCurrent) == 0 {
		Error(w, http.StatusBadRequest, "当前阶段没有可归档文件。")
		return
	}

	warnings := make([]string, 0)
	createdFileIDs := make([]string, 0)
	for index, header := range fileHeaders {
		kind := fileKinds[index]
		saved, err := h.saveMultipartUpload(project.ID, header)
		if err != nil {
			Error(w, http.StatusInternalServerError, "保存上传文件失败: "+err.Error())
			return
		}
		storedKind := stageCode + ":" + kind
		currentFile, hasCurrent := existingCurrent[kind]
		if hasCurrent && strings.EqualFold(currentFile.SHA256, saved.SHA256) {
			_ = os.Remove(saved.AbsolutePath)
			warnings = append(warnings, kind+": 检测为重复内容，已沿用当前版本。")
			continue
		}
		nextVersion := 1
		if hasCurrent {
			nextVersion = currentFile.Version + 1
			if err := h.DB.Exec(fmt.Sprintf(`
				UPDATE project_files
				SET is_current = 0, updated_at = CURRENT_TIMESTAMP
				WHERE id = %s
			`, db.Quote(currentFile.ID))); err != nil {
				Error(w, http.StatusInternalServerError, "更新文件版本失败: "+err.Error())
				return
			}
		}
		parseStatus := "pending"
		parseMessageSQL := "NULL"
		pageCount := 0
		parsedResultPath := ""
		parsedTextSHA256 := ""
		indexedAtSQL := "NULL"
		parsed, parseErr := documentparser.ParseDocument(saved.AbsolutePath, saved.Extension)
		if parseErr != nil {
			if strings.EqualFold(saved.Extension, ".pdf") && strings.Contains(parseErr.Error(), "OCR") {
				parseStatus = "requires_ocr"
			} else {
				parseStatus = "failed"
			}
			parseMessageSQL = db.Quote(parseErr.Error())
			warnings = append(warnings, saved.Filename+": "+parseErr.Error())
		} else {
			parseStatus = "success"
			pageCount = parsed.PageCount
			parsedTextSHA256 = documentparser.NormalizedTextSHA256(parsed.Text)
			parsedResultPath, err = parsedstore.Save(h.Settings.DataDir, filepath.ToSlash(filepath.Join("projects", project.ID)), parsedstore.Payload{
				Text:      parsed.Text,
				PageTexts: parsed.PageTexts,
				PageCount: parsed.PageCount,
			})
			if err != nil {
				Error(w, http.StatusInternalServerError, "保存解析结果失败: "+err.Error())
				return
			}
			indexedAtSQL = "CURRENT_TIMESTAMP"
		}
		// 生成离线指纹（异步写失败不阻断主流程）。
		fingerprintPath := ""
		if parseStatus == "success" {
			fp := fingerprint.ComputeDocument(parsed.PageTexts)
			if fpPath, fpErr := parsedstore.SaveFingerprint(
				h.Settings.DataDir,
				filepath.ToSlash(filepath.Join("projects", project.ID)),
				fp,
			); fpErr == nil {
				fingerprintPath = fpPath
			}
		}

		insertFileQuery := fmt.Sprintf(`
			INSERT INTO project_files (
				id, project_id, kind, filename, extension, mime_type, size_bytes, sha256, storage_path,
				page_count, page_texts, parsed_text, parsed_text_sha256, parse_status, parse_message,
				fingerprint_path, version, is_current, indexed_at, created_at, updated_at
			) VALUES (
				%s, %s, %s, %s, %s, %s, %d, %s, %s,
				%d, %s, %s, %s, %s, %s,
				%s, %d, 1, %s, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP
			)
		`,
			newUUIDSQL(),
			db.Quote(project.ID),
			db.Quote(storedKind),
			db.Quote(saved.Filename),
			db.Quote(saved.Extension),
			db.Quote(saved.MimeType),
			saved.SizeBytes,
			db.Quote(saved.SHA256),
			db.Quote(saved.RelativePath),
			pageCount,
			db.Quote(parsedResultPath),
			db.Quote(parsedResultPath),
			db.Quote(parsedTextSHA256),
			db.Quote(parseStatus),
			parseMessageSQL,
			db.Quote(fingerprintPath),
			nextVersion,
			indexedAtSQL,
		)
		if err := h.DB.Exec(insertFileQuery); err != nil {
			Error(w, http.StatusInternalServerError, "保存项目文件失败: "+err.Error())
			return
		}
		inserted, found, err := h.findProjectFileByProjectKindVersion(project.ID, storedKind, nextVersion)
		if err != nil || !found {
			if err != nil {
				Error(w, http.StatusInternalServerError, "保存项目文件失败: "+err.Error())
				return
			}
			Error(w, http.StatusInternalServerError, "保存项目文件失败: 插入后未查到新文件记录。")
			return
		}
		createdFileIDs = append(createdFileIDs, inserted.ID)
		existingCurrent[kind] = inserted
	}
	if len(createdFileIDs) == 0 && len(fileHeaders) > 0 {
		warnings = append(warnings, "本次上传文件与当前版本一致，已沿用现有归档文件。")
	}

	stageUpdate := fmt.Sprintf(`
		UPDATE project_archive_stages
		SET status = 'archived', archived_by_user_id = %s, archived_at = CURRENT_TIMESTAMP, updated_at = CURRENT_TIMESTAMP
		WHERE project_id = %s AND stage_code = %s
	`, db.Quote(currentUser.ID), db.Quote(project.ID), db.Quote(stageCode))
	if err := h.DB.Exec(stageUpdate); err != nil {
		Error(w, http.StatusInternalServerError, "更新项目阶段失败。")
		return
	}

	stageFiles, err := h.loadCurrentStageFiles(project.ID, stageCode)
	if err != nil {
		Error(w, http.StatusInternalServerError, "查询阶段文件失败。")
		return
	}
	snapshotVersion, snapshotPath, manifestJSON, err := h.createStageSnapshot(project.ID, stageCode, &currentUser.ID, stageFiles)
	if err != nil {
		Error(w, http.StatusInternalServerError, "生成阶段快照失败。")
		return
	}
	if err := h.insertStageArchiveHistory(project.ID, stageCode, "archived", &currentUser.ID, nil, nullableTrimmedString("snapshot="+strconv.Itoa(snapshotVersion)), mustJSONString(createdFileIDs)); err != nil {
		Error(w, http.StatusInternalServerError, "写入归档历史失败。")
		return
	}
	if err := h.insertStageSnapshot(project.ID, stageCode, snapshotVersion, &currentUser.ID, snapshotPath, manifestJSON); err != nil {
		Error(w, http.StatusInternalServerError, "保存阶段快照失败。")
		return
	}

	action := "project.updated"
	if created {
		action = "project.archived"
	}
	_ = h.AuditService.Append(currentUser, action, "project", project.ID, map[string]any{
		"project_code": requiredFields["project_code"],
		"project_type": requiredFields["project_type"],
		"file_ids":     createdFileIDs,
		"warnings":     warnings,
	})

	project, found, err = h.fetchProject(project.ID)
	if err != nil || !found {
		Error(w, http.StatusInternalServerError, "归档完成后查询项目失败。")
		return
	}
	JSON(w, http.StatusCreated, models.ArchiveProjectResponse{
		Project:  project,
		Warnings: warnings,
	})
}

func (h ProjectHandler) fetchProject(projectID string) (models.ProjectRead, bool, error) {
	type row struct {
		ID              string `json:"id"`
		ProjectName     string `json:"project_name"`
		ProjectCode     string `json:"project_code"`
		ProjectType     string `json:"project_type"`
		Division        string `json:"division"`
		Department      string `json:"department"`
		OwnerName       string `json:"owner_name"`
		UploaderName    string `json:"uploader_name"`
		UploaderContact string `json:"uploader_contact"`
		ProjectStatus   string `json:"project_status"`
		ArchiveStatus   string `json:"archive_status"`
		CreatedAt       string `json:"created_at"`
		UpdatedAt       string `json:"updated_at"`
	}
	var rows []row
	query := fmt.Sprintf(`
		SELECT id, project_name, project_code, project_type, division, department, owner_name, uploader_name,
		       uploader_contact, lower(project_status) AS project_status, lower(archive_status) AS archive_status,
		       created_at, updated_at
		FROM projects
		WHERE id = %s
		LIMIT 1
	`, db.Quote(projectID))
	if err := h.DB.QueryJSON(query, &rows); err != nil {
		return models.ProjectRead{}, false, err
	}
	if len(rows) == 0 {
		return models.ProjectRead{}, false, nil
	}

	type fileRow struct {
		ID           string  `json:"id"`
		Kind         string  `json:"kind"`
		Filename     string  `json:"filename"`
		Extension    string  `json:"extension"`
		MimeType     string  `json:"mime_type"`
		SizeBytes    int64   `json:"size_bytes"`
		SHA256       string  `json:"sha256"`
		StoragePath  string  `json:"storage_path"`
		PageCount    int     `json:"page_count"`
		ParseStatus  string  `json:"parse_status"`
		ParseMessage *string `json:"parse_message"`
		Version      int     `json:"version"`
		IsCurrent    int     `json:"is_current"`
		CreatedAt    string  `json:"created_at"`
		UpdatedAt    string  `json:"updated_at"`
	}
	var fileRows []fileRow
	fileQuery := fmt.Sprintf(`
		SELECT id, kind, filename, extension, mime_type, size_bytes, sha256, storage_path, page_count,
		       parse_status, parse_message, version, is_current, created_at, updated_at
		FROM project_files
		WHERE project_id = %s
		ORDER BY kind ASC, version DESC, created_at DESC
	`, db.Quote(projectID))
	if err := h.DB.QueryJSON(fileQuery, &fileRows); err != nil {
		return models.ProjectRead{}, false, err
	}
	files := make([]models.ProjectFileRead, 0, len(fileRows))
	for _, item := range fileRows {
		files = append(files, models.ProjectFileRead{
			ID:           item.ID,
			Kind:         item.Kind,
			Filename:     item.Filename,
			Extension:    item.Extension,
			MimeType:     item.MimeType,
			SizeBytes:    item.SizeBytes,
			SHA256:       item.SHA256,
			StoragePath:  item.StoragePath,
			PageCount:    item.PageCount,
			ParseStatus:  item.ParseStatus,
			ParseMessage: item.ParseMessage,
			Version:      item.Version,
			IsCurrent:    item.IsCurrent == 1,
			CreatedAt:    item.CreatedAt,
			UpdatedAt:    item.UpdatedAt,
		})
	}

	return models.ProjectRead{
		ProjectListItem: models.ProjectListItem(rows[0]),
		Files:           files,
	}, true, nil
}

func (h ProjectHandler) findProjectByCode(projectCode string) (models.ProjectRead, bool, error) {
	type row struct {
		ID string `json:"id"`
	}
	var rows []row
	query := fmt.Sprintf(`SELECT id FROM projects WHERE project_code = %s LIMIT 1`, db.Quote(projectCode))
	if err := h.DB.QueryJSON(query, &rows); err != nil {
		return models.ProjectRead{}, false, err
	}
	if len(rows) == 0 {
		return models.ProjectRead{}, false, nil
	}
	return h.fetchProject(rows[0].ID)
}

func (h ProjectHandler) findProjectFileByProjectKindVersion(projectID, kind string, version int) (models.ProjectFileRead, bool, error) {
	type row struct {
		ID           string  `json:"id"`
		Kind         string  `json:"kind"`
		Filename     string  `json:"filename"`
		Extension    string  `json:"extension"`
		MimeType     string  `json:"mime_type"`
		SizeBytes    int64   `json:"size_bytes"`
		SHA256       string  `json:"sha256"`
		StoragePath  string  `json:"storage_path"`
		PageCount    int     `json:"page_count"`
		ParseStatus  string  `json:"parse_status"`
		ParseMessage *string `json:"parse_message"`
		Version      int     `json:"version"`
		IsCurrent    int     `json:"is_current"`
		CreatedAt    string  `json:"created_at"`
		UpdatedAt    string  `json:"updated_at"`
	}
	var rows []row
	query := fmt.Sprintf(`
		SELECT id, kind, filename, extension, mime_type, size_bytes, sha256, storage_path, page_count,
		       parse_status, parse_message, version, is_current, created_at, updated_at
		FROM project_files
		WHERE project_id = %s AND kind = %s AND version = %d
		LIMIT 1
	`, db.Quote(projectID), db.Quote(kind), version)
	if err := h.DB.QueryJSON(query, &rows); err != nil {
		return models.ProjectFileRead{}, false, err
	}
	if len(rows) == 0 {
		return models.ProjectFileRead{}, false, nil
	}
	item := rows[0]
	return models.ProjectFileRead{
		ID:           item.ID,
		Kind:         item.Kind,
		Filename:     item.Filename,
		Extension:    item.Extension,
		MimeType:     item.MimeType,
		SizeBytes:    item.SizeBytes,
		SHA256:       item.SHA256,
		StoragePath:  item.StoragePath,
		PageCount:    item.PageCount,
		ParseStatus:  item.ParseStatus,
		ParseMessage: item.ParseMessage,
		Version:      item.Version,
		IsCurrent:    item.IsCurrent == 1,
		CreatedAt:    item.CreatedAt,
		UpdatedAt:    item.UpdatedAt,
	}, true, nil
}

func (h ProjectHandler) currentStageFiles(files []models.ProjectFileRead, stageCode string) map[string]models.ProjectFileRead {
	items := map[string]models.ProjectFileRead{}
	prefix := stageCode + ":"
	for _, file := range files {
		if !file.IsCurrent || !strings.HasPrefix(file.Kind, prefix) {
			continue
		}
		pureKind := strings.TrimPrefix(file.Kind, prefix)
		items[pureKind] = file
	}
	return items
}

func (h ProjectHandler) loadCurrentStageFiles(projectID, stageCode string) ([]models.ProjectFileRead, error) {
	project, found, err := h.fetchProject(projectID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("project not found")
	}
	files := make([]models.ProjectFileRead, 0)
	prefix := stageCode + ":"
	for _, file := range project.Files {
		if file.IsCurrent && strings.HasPrefix(file.Kind, prefix) {
			files = append(files, file)
		}
	}
	return files, nil
}

func (h ProjectHandler) getOrCreateStage(projectID, stageCode string) (models.ProjectArchiveStageRead, error) {
	stage, err := h.getStage(projectID, stageCode)
	if err == nil {
		return stage, nil
	}
	if err := h.DB.Exec(fmt.Sprintf(`
		INSERT INTO project_archive_stages (id, project_id, stage_code, status, created_at, updated_at)
		VALUES (%s, %s, %s, 'draft', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)
	`, newUUIDSQL(), db.Quote(projectID), db.Quote(stageCode))); err != nil {
		if !strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return models.ProjectArchiveStageRead{}, err
		}
	}
	return h.getStage(projectID, stageCode)
}

func (h ProjectHandler) getStage(projectID, stageCode string) (models.ProjectArchiveStageRead, error) {
	type row struct {
		StageCode        string  `json:"stage_code"`
		Status           string  `json:"status"`
		ArchivedByUserID *string `json:"archived_by_user_id"`
		ArchivedAt       *string `json:"archived_at"`
	}
	var rows []row
	query := fmt.Sprintf(`
		SELECT stage_code, status, archived_by_user_id, archived_at
		FROM project_archive_stages
		WHERE project_id = %s AND stage_code = %s
		LIMIT 1
	`, db.Quote(projectID), db.Quote(stageCode))
	if err := h.DB.QueryJSON(query, &rows); err != nil {
		return models.ProjectArchiveStageRead{}, err
	}
	if len(rows) == 0 {
		return models.ProjectArchiveStageRead{}, fmt.Errorf("stage not found")
	}
	return models.ProjectArchiveStageRead{
		StageCode:        rows[0].StageCode,
		Status:           rows[0].Status,
		ArchivedByUserID: rows[0].ArchivedByUserID,
		ArchivedAt:       rows[0].ArchivedAt,
	}, nil
}

func (h ProjectHandler) saveMultipartUpload(projectID string, header *multipart.FileHeader) (savedUpload, error) {
	source, err := header.Open()
	if err != nil {
		return savedUpload{}, err
	}
	defer source.Close()

	extension := strings.ToLower(filepath.Ext(header.Filename))
	targetDir := filepath.Join(h.Settings.UploadDir, "projects", projectID)
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return savedUpload{}, err
	}
	filename := header.Filename
	if filename == "" {
		filename = "upload" + extension
	}
	targetName := mustRandomFileName(extension)
	targetPath := filepath.Join(targetDir, targetName)
	output, err := os.Create(targetPath)
	if err != nil {
		return savedUpload{}, err
	}
	defer output.Close()

	hasher := sha256.New()
	writer := io.MultiWriter(output, hasher)
	size, err := io.Copy(writer, source)
	if err != nil {
		return savedUpload{}, err
	}
	relativePath, err := filepath.Rel(h.Settings.DataDir, targetPath)
	if err != nil {
		return savedUpload{}, err
	}
	return savedUpload{
		Filename:     filename,
		Extension:    extension,
		MimeType:     detectMimeType(header),
		SizeBytes:    size,
		SHA256:       hex.EncodeToString(hasher.Sum(nil)),
		RelativePath: filepath.ToSlash(relativePath),
		AbsolutePath: targetPath,
	}, nil
}

func (h ProjectHandler) listStageUnlockRequests() ([]models.StageUnlockRequestRead, error) {
	type row struct {
		ID              string  `json:"id"`
		ProjectID       string  `json:"project_id"`
		StageCode       string  `json:"stage_code"`
		RequesterUserID string  `json:"requester_user_id"`
		Reason          string  `json:"reason"`
		Status          string  `json:"status"`
		ReviewerUserID  *string `json:"reviewer_user_id"`
		ReviewedAt      *string `json:"reviewed_at"`
		ReviewComment   *string `json:"review_comment"`
		CreatedAt       string  `json:"created_at"`
		UpdatedAt       string  `json:"updated_at"`
	}
	var rows []row
	query := `
		SELECT id, project_id, stage_code, requester_user_id, reason, status, reviewer_user_id,
		       reviewed_at, review_comment, created_at, updated_at
		FROM stage_unlock_requests
		ORDER BY created_at DESC
	`
	if err := h.DB.QueryJSON(query, &rows); err != nil {
		return nil, err
	}
	items := make([]models.StageUnlockRequestRead, 0, len(rows))
	for _, item := range rows {
		items = append(items, models.StageUnlockRequestRead(item))
	}
	return items, nil
}

func (h ProjectHandler) getStageUnlockRequest(requestID string) (models.StageUnlockRequestRead, bool, error) {
	return h.getStageUnlockRequestWhere(fmt.Sprintf("id = %s", db.Quote(requestID)))
}

func (h ProjectHandler) getStageUnlockRequestByProjectStage(projectID, stageCode, status string) (models.StageUnlockRequestRead, bool, error) {
	filter := fmt.Sprintf("project_id = %s AND stage_code = %s", db.Quote(projectID), db.Quote(stageCode))
	if status != "" {
		filter += " AND status = " + db.Quote(status)
	}
	filter += " ORDER BY created_at DESC"
	return h.getStageUnlockRequestWhere(filter)
}

func (h ProjectHandler) getStageUnlockRequestWhere(whereClause string) (models.StageUnlockRequestRead, bool, error) {
	type row struct {
		ID              string  `json:"id"`
		ProjectID       string  `json:"project_id"`
		StageCode       string  `json:"stage_code"`
		RequesterUserID string  `json:"requester_user_id"`
		Reason          string  `json:"reason"`
		Status          string  `json:"status"`
		ReviewerUserID  *string `json:"reviewer_user_id"`
		ReviewedAt      *string `json:"reviewed_at"`
		ReviewComment   *string `json:"review_comment"`
		CreatedAt       string  `json:"created_at"`
		UpdatedAt       string  `json:"updated_at"`
	}
	var rows []row
	query := fmt.Sprintf(`
		SELECT id, project_id, stage_code, requester_user_id, reason, status, reviewer_user_id,
		       reviewed_at, review_comment, created_at, updated_at
		FROM stage_unlock_requests
		WHERE %s
		LIMIT 1
	`, whereClause)
	if err := h.DB.QueryJSON(query, &rows); err != nil {
		return models.StageUnlockRequestRead{}, false, err
	}
	if len(rows) == 0 {
		return models.StageUnlockRequestRead{}, false, nil
	}
	return models.StageUnlockRequestRead(rows[0]), true, nil
}

func (h ProjectHandler) insertStageArchiveHistory(projectID, stageCode, action string, operatorUserID, requestID, note *string, fileIDsJSON string) error {
	return h.DB.Exec(fmt.Sprintf(`
		INSERT INTO stage_archive_histories (
			id, project_id, stage_code, action, operator_user_id, request_id, note, file_ids, created_at, updated_at
		) VALUES (
			%s, %s, %s, %s, %s, %s, %s, %s, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP
		)
	`, newUUIDSQL(), db.Quote(projectID), db.Quote(stageCode), db.Quote(action), db.QuoteNullable(operatorUserID), db.QuoteNullable(requestID), db.QuoteNullable(note), db.Quote(fileIDsJSON)))
}

func (h ProjectHandler) fetchStageSnapshots(projectID, stageCode string) ([]models.StageArchiveSnapshotRead, error) {
	type row struct {
		ID              string  `json:"id"`
		ProjectID       string  `json:"project_id"`
		StageCode       string  `json:"stage_code"`
		Version         int     `json:"version"`
		CreatedByUserID *string `json:"created_by_user_id"`
		ZipStoragePath  string  `json:"zip_storage_path"`
		FileManifest    string  `json:"file_manifest"`
		CreatedAt       string  `json:"created_at"`
	}
	var rows []row
	query := fmt.Sprintf(`
		SELECT id, project_id, stage_code, version, created_by_user_id, zip_storage_path, file_manifest, created_at
		FROM stage_archive_snapshots
		WHERE project_id = %s AND stage_code = %s
		ORDER BY version DESC
	`, db.Quote(projectID), db.Quote(stageCode))
	if err := h.DB.QueryJSON(query, &rows); err != nil {
		return nil, err
	}
	items := make([]models.StageArchiveSnapshotRead, 0, len(rows))
	for _, item := range rows {
		manifest, err := decodeManifest(item.FileManifest)
		if err != nil {
			return nil, err
		}
		items = append(items, models.StageArchiveSnapshotRead{
			ID:              item.ID,
			ProjectID:       item.ProjectID,
			StageCode:       item.StageCode,
			Version:         item.Version,
			CreatedByUserID: item.CreatedByUserID,
			ZipStoragePath:  item.ZipStoragePath,
			FileManifest:    manifest,
			CreatedAt:       item.CreatedAt,
		})
	}
	return items, nil
}

func (h ProjectHandler) getStageSnapshot(projectID, stageCode, snapshotID string) (models.StageArchiveSnapshotRead, bool, error) {
	type row struct {
		ID              string  `json:"id"`
		ProjectID       string  `json:"project_id"`
		StageCode       string  `json:"stage_code"`
		Version         int     `json:"version"`
		CreatedByUserID *string `json:"created_by_user_id"`
		ZipStoragePath  string  `json:"zip_storage_path"`
		FileManifest    string  `json:"file_manifest"`
		CreatedAt       string  `json:"created_at"`
	}
	var rows []row
	query := fmt.Sprintf(`
		SELECT id, project_id, stage_code, version, created_by_user_id, zip_storage_path, file_manifest, created_at
		FROM stage_archive_snapshots
		WHERE id = %s AND project_id = %s AND stage_code = %s
		LIMIT 1
	`, db.Quote(snapshotID), db.Quote(projectID), db.Quote(stageCode))
	if err := h.DB.QueryJSON(query, &rows); err != nil {
		return models.StageArchiveSnapshotRead{}, false, err
	}
	if len(rows) == 0 {
		return models.StageArchiveSnapshotRead{}, false, nil
	}
	manifest, err := decodeManifest(rows[0].FileManifest)
	if err != nil {
		return models.StageArchiveSnapshotRead{}, false, err
	}
	return models.StageArchiveSnapshotRead{
		ID:              rows[0].ID,
		ProjectID:       rows[0].ProjectID,
		StageCode:       rows[0].StageCode,
		Version:         rows[0].Version,
		CreatedByUserID: rows[0].CreatedByUserID,
		ZipStoragePath:  rows[0].ZipStoragePath,
		FileManifest:    manifest,
		CreatedAt:       rows[0].CreatedAt,
	}, true, nil
}

func (h ProjectHandler) insertStageSnapshot(projectID, stageCode string, version int, createdByUserID *string, zipStoragePath, fileManifestJSON string) error {
	return h.DB.Exec(fmt.Sprintf(`
		INSERT INTO stage_archive_snapshots (
			id, project_id, stage_code, version, created_by_user_id, zip_storage_path, file_manifest, created_at, updated_at
		) VALUES (
			%s, %s, %s, %d, %s, %s, %s, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP
		)
	`, newUUIDSQL(), db.Quote(projectID), db.Quote(stageCode), version, db.QuoteNullable(createdByUserID), db.Quote(zipStoragePath), db.Quote(fileManifestJSON)))
}

func (h ProjectHandler) createStageSnapshot(projectID, stageCode string, operatorUserID *string, files []models.ProjectFileRead) (int, string, string, error) {
	type versionRow struct {
		Version int `json:"version"`
	}
	var rows []versionRow
	query := fmt.Sprintf(`
		SELECT COALESCE(MAX(version), 0) AS version
		FROM stage_archive_snapshots
		WHERE project_id = %s AND stage_code = %s
	`, db.Quote(projectID), db.Quote(stageCode))
	if err := h.DB.QueryJSON(query, &rows); err != nil {
		return 0, "", "", err
	}
	version := 1
	if len(rows) > 0 {
		version = rows[0].Version + 1
	}

	snapshotDir := filepath.Join(h.Settings.ReportDir, "archive-snapshots", projectID, stageCode)
	if err := os.MkdirAll(snapshotDir, 0o755); err != nil {
		return 0, "", "", err
	}
	zipName := fmt.Sprintf("snapshot-v%d-%s.zip", version, mustRandomToken(8))
	zipPath := filepath.Join(snapshotDir, zipName)
	out, err := os.Create(zipPath)
	if err != nil {
		return 0, "", "", err
	}
	defer out.Close()

	zw := zip.NewWriter(out)
	manifest := make([]map[string]any, 0, len(files))
	for _, file := range files {
		sourcePath := file.StoragePath
		if !filepath.IsAbs(sourcePath) {
			sourcePath = filepath.Join(h.Settings.DataDir, sourcePath)
		}
		if _, err := os.Stat(sourcePath); err != nil {
			continue
		}
		arcname := path.Join(file.Kind, fmt.Sprintf("v%d_%s", file.Version, filepath.Base(file.Filename)))
		if err := addFileToZip(zw, sourcePath, arcname); err != nil {
			_ = zw.Close()
			return 0, "", "", err
		}
		manifest = append(manifest, map[string]any{
			"file_id":    file.ID,
			"kind":       file.Kind,
			"filename":   file.Filename,
			"version":    file.Version,
			"sha256":     file.SHA256,
			"size_bytes": file.SizeBytes,
		})
	}
	if err := zw.Close(); err != nil {
		return 0, "", "", err
	}
	relativePath, err := filepath.Rel(h.Settings.DataDir, zipPath)
	if err != nil {
		return 0, "", "", err
	}
	manifestJSON := mustJSONString(manifest)
	_ = operatorUserID
	return version, filepath.ToSlash(relativePath), manifestJSON, nil
}

func decodeManifest(raw string) ([]map[string]any, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		raw = "[]"
	}
	var manifest []map[string]any
	if err := json.Unmarshal([]byte(raw), &manifest); err != nil {
		return nil, err
	}
	return manifest, nil
}

func loadArchiveRule(settings config.Settings, projectType string) (models.ArchiveRuleRead, bool) {
	payload, err := os.ReadFile(settings.ArchiveRuleSeedPath)
	if err != nil {
		return models.ArchiveRuleRead{}, false
	}
	var rows []models.ArchiveRuleRead
	if err := json.Unmarshal(payload, &rows); err != nil {
		return models.ArchiveRuleRead{}, false
	}
	for _, item := range rows {
		if item.ProjectType == projectType && item.IsEnabled {
			return item, true
		}
	}
	return models.ArchiveRuleRead{}, false
}

func getStageRequiredKinds(rule models.ArchiveRuleRead, stageCode string) []string {
	if item, ok := rule.StageRules[stageCode]; ok && len(item["required_file_kinds"]) > 0 {
		return item["required_file_kinds"]
	}
	return rule.RequiredFileKinds
}

func getStageOptionalKinds(rule models.ArchiveRuleRead, stageCode string) []string {
	if item, ok := rule.StageRules[stageCode]; ok && len(item["optional_file_kinds"]) > 0 {
		return item["optional_file_kinds"]
	}
	return rule.OptionalFileKinds
}

func validateArchiveUpload(rule models.ArchiveRuleRead, stageCode string, fileKinds []string, files []*multipart.FileHeader) error {
	requiredKinds := getStageRequiredKinds(rule, stageCode)
	optionalKinds := getStageOptionalKinds(rule, stageCode)
	allowedKinds := map[string]struct{}{}
	for _, kind := range requiredKinds {
		allowedKinds[kind] = struct{}{}
	}
	for _, kind := range optionalKinds {
		allowedKinds[kind] = struct{}{}
	}
	for index, kind := range fileKinds {
		if _, ok := allowedKinds[kind]; !ok {
			return fmt.Errorf("存在未配置文件类别: %s", kind)
		}
		ext := strings.ToLower(filepath.Ext(files[index].Filename))
		if !stringInSlice(ext, rule.AllowedExtensions) {
			return fmt.Errorf("%s 文件类型不在允许范围内。", files[index].Filename)
		}
		if rule.MaxFileSizeMB > 0 && files[index].Size > int64(rule.MaxFileSizeMB)*1024*1024 {
			return fmt.Errorf("%s 超过大小限制 %dMB。", files[index].Filename, rule.MaxFileSizeMB)
		}
	}
	return nil
}

func isValidStageCode(stageCode string) bool {
	switch stageCode {
	case "01", "02", "03", "04", "05":
		return true
	default:
		return false
	}
}

func canAccessProject(project models.ProjectListItem, currentUser *models.User) bool {
	if auth.IsAdmin(currentUser) {
		return true
	}
	if project.UploaderName == currentUser.Username || project.UploaderName == currentUser.DisplayName {
		return true
	}
	if project.OwnerName == currentUser.Username || project.OwnerName == currentUser.DisplayName {
		return true
	}
	return false
}

func relationKeys(currentUser *models.User) string {
	values := []string{db.Quote(currentUser.Username)}
	if currentUser.DisplayName != "" && currentUser.DisplayName != currentUser.Username {
		values = append(values, db.Quote(currentUser.DisplayName))
	}
	return strings.Join(values, ", ")
}

func archiveRuleExists(settings config.Settings, projectType string) bool {
	_, found := loadArchiveRule(settings, projectType)
	return found
}

func nullableTrimmedString(value string) *string {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	return &value
}

func newUUIDSQL() string {
	return "lower(hex(randomblob(4))) || '-' || lower(hex(randomblob(2))) || '-4' || substr(lower(hex(randomblob(2))), 2) || '-' || " +
		"substr('89ab', abs(random()) % 4 + 1, 1) || substr(lower(hex(randomblob(2))), 2) || '-' || lower(hex(randomblob(6)))"
}

type savedUpload struct {
	Filename     string
	Extension    string
	MimeType     string
	SizeBytes    int64
	SHA256       string
	RelativePath string
	AbsolutePath string
}

func detectMimeType(header *multipart.FileHeader) string {
	if header.Header.Get("Content-Type") != "" {
		return header.Header.Get("Content-Type")
	}
	return "application/octet-stream"
}

func mustRandomFileName(extension string) string {
	return mustRandomToken(16) + extension
}

func mustRandomToken(byteLen int) string {
	raw := make([]byte, byteLen)
	if _, err := rand.Read(raw); err == nil {
		return hex.EncodeToString(raw)
	}
	return hex.EncodeToString([]byte(fmt.Sprintf("%d", os.Getpid())))
}

func mustJSONString(value any) string {
	payload, _ := json.Marshal(value)
	return string(payload)
}

func addFileToZip(zw *zip.Writer, sourcePath, arcname string) error {
	file, err := os.Open(sourcePath)
	if err != nil {
		return err
	}
	defer file.Close()
	writer, err := zw.Create(arcname)
	if err != nil {
		return err
	}
	_, err = io.Copy(writer, file)
	return err
}

func stringInSlice(value string, items []string) bool {
	for _, item := range items {
		if strings.EqualFold(value, item) {
			return true
		}
	}
	return false
}
