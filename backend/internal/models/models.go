package models

import "time"

type Role struct {
	ID   int
	Code string
	Name string
}

type User struct {
	ID                 string
	Username           string
	DisplayName        string
	PasswordHash       string
	ForcePasswordReset bool
	IsActive           bool
	RoleID             int
	Role               Role
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

type AuditLog struct {
	ID          string
	ActorUserID *string
	Action      string
	TargetType  string
	TargetID    string
	Detail      string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

type AuthUserRead struct {
	Username           string `json:"username"`
	DisplayName        string `json:"display_name"`
	RoleCode           string `json:"role_code"`
	RoleName           string `json:"role_name"`
	ForcePasswordReset bool   `json:"force_password_reset"`
}

type LoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type RegisterRequest struct {
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	Password    string `json:"password"`
}

type ChangePasswordRequest struct {
	OldPassword string `json:"old_password"`
	NewPassword string `json:"new_password"`
}

type BootstrapAdminRequest struct {
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	Password    string `json:"password"`
}

type BootstrapStatusRead struct {
	NeedsAdminInit bool   `json:"needs_admin_init"`
	AdminUsername  string `json:"admin_username"`
}

type LoginResponse struct {
	User AuthUserRead `json:"user"`
}

type ArchiveRuleRead struct {
	ID                int                            `json:"id"`
	ProjectType       string                         `json:"project_type"`
	RequiredFileKinds []string                       `json:"required_file_kinds"`
	OptionalFileKinds []string                       `json:"optional_file_kinds"`
	StageRules        map[string]map[string][]string `json:"stage_rules"`
	AllowedExtensions []string                       `json:"allowed_extensions"`
	MaxFileSizeMB     int                            `json:"max_file_size_mb"`
	IsEnabled         bool                           `json:"is_enabled"`
	CreatedAt         any                            `json:"created_at"`
	UpdatedAt         any                            `json:"updated_at"`
}

type AuditLogRead struct {
	ID          string         `json:"id"`
	ActorUserID *string        `json:"actor_user_id"`
	Action      string         `json:"action"`
	TargetType  string         `json:"target_type"`
	TargetID    string         `json:"target_id"`
	Detail      map[string]any `json:"detail"`
	CreatedAt   string         `json:"created_at"`
}

type ProjectFileRead struct {
	ID           string  `json:"id"`
	Kind         string  `json:"kind"`
	Filename     string  `json:"filename"`
	Extension    string  `json:"extension"`
	MimeType     string  `json:"mime_type"`
	SizeBytes    int64   `json:"size_bytes"`
	SHA256       string  `json:"sha256"`
	StoragePath  string  `json:"-"`
	PageCount    int     `json:"page_count"`
	ParseStatus  string  `json:"parse_status"`
	ParseMessage *string `json:"parse_message"`
	Version      int     `json:"version"`
	IsCurrent    bool    `json:"is_current"`
	CreatedAt    string  `json:"created_at"`
	UpdatedAt    string  `json:"updated_at"`
}

type ProjectListItem struct {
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

type ProjectRead struct {
	ProjectListItem
	Files []ProjectFileRead `json:"files"`
}

type ProjectCreate struct {
	ProjectName     string `json:"project_name"`
	ProjectCode     string `json:"project_code"`
	ProjectType     string `json:"project_type"`
	Division        string `json:"division"`
	Department      string `json:"department"`
	OwnerName       string `json:"owner_name"`
	UploaderName    string `json:"uploader_name"`
	UploaderContact string `json:"uploader_contact"`
}

type ProjectArchiveStageRead struct {
	StageCode        string  `json:"stage_code"`
	Status           string  `json:"status"`
	ArchivedByUserID *string `json:"archived_by_user_id"`
	ArchivedAt       *string `json:"archived_at"`
}

type StageUnlockRequestCreate struct {
	Reason string `json:"reason"`
}

type StageUnlockReview struct {
	Comment string `json:"comment"`
}

type StageUnlockRequestRead struct {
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

type StageArchiveSnapshotRead struct {
	ID              string           `json:"id"`
	ProjectID       string           `json:"project_id"`
	StageCode       string           `json:"stage_code"`
	Version         int              `json:"version"`
	CreatedByUserID *string          `json:"created_by_user_id"`
	ZipStoragePath  string           `json:"zip_storage_path"`
	FileManifest    []map[string]any `json:"file_manifest"`
	CreatedAt       string           `json:"created_at"`
}

type ArchiveProjectResponse struct {
	Project  ProjectRead `json:"project"`
	Warnings []string    `json:"warnings"`
}

type DuplicateResultRead struct {
	ID              string           `json:"id"`
	ProjectID       string           `json:"project_id"`
	ProjectFileID   string           `json:"project_file_id"`
	CoarseScore     float64          `json:"coarse_score"`
	DuplicateRate   float64          `json:"duplicate_rate"`
	SummaryExcerpt  string           `json:"summary_excerpt"`
	MatchedSegments []map[string]any `json:"matched_segments"`
	CreatedAt       string           `json:"created_at"`
}

type DuplicateTaskListItem struct {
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

type DuplicateTaskRead struct {
	DuplicateTaskListItem
	SourcePageCount   int                   `json:"source_page_count"`
	SourceStoragePath string                `json:"-"`
	SourceSHA256      *string               `json:"-"`
	ReportHTMLPath    *string               `json:"report_html_path"`
	ReportPDFPath     *string               `json:"report_pdf_path"`
	Results           []DuplicateResultRead `json:"results"`
}

type DuplicateTaskCreateResponse struct {
	Task DuplicateTaskRead `json:"task"`
}
