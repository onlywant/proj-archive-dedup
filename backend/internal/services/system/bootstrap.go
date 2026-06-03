package system

import (
	"fmt"
	"os"
	"strings"

	"gov-research-archive-dedup/backend/internal/config"
	"gov-research-archive-dedup/backend/internal/db"
	"gov-research-archive-dedup/backend/internal/services/auth"
)

func EnsureRuntimeDirectories(settings config.Settings) error {
	if err := os.MkdirAll(settings.UploadDir, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(settings.ReportDir, 0o755); err != nil {
		return err
	}
	return nil
}

func InitSchema(database *db.Client) error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS roles (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			code TEXT NOT NULL UNIQUE,
			name TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS users (
			id TEXT PRIMARY KEY,
			username TEXT NOT NULL UNIQUE,
			display_name TEXT NOT NULL,
			password_hash TEXT NOT NULL DEFAULT '',
			force_password_reset BOOLEAN NOT NULL DEFAULT 0,
			is_active BOOLEAN NOT NULL DEFAULT 1,
			role_id INTEGER NOT NULL,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			FOREIGN KEY(role_id) REFERENCES roles(id)
		);`,
		`CREATE TABLE IF NOT EXISTS audit_logs (
			id TEXT PRIMARY KEY,
			actor_user_id TEXT NULL,
			action TEXT NOT NULL,
			target_type TEXT NOT NULL,
			target_id TEXT NOT NULL,
			detail TEXT NOT NULL DEFAULT '{}',
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);`,
		`CREATE TABLE IF NOT EXISTS projects (
			id TEXT PRIMARY KEY,
			project_name TEXT NOT NULL,
			project_code TEXT NOT NULL UNIQUE,
			project_type TEXT NOT NULL,
			division TEXT NOT NULL,
			department TEXT NOT NULL,
			owner_name TEXT NOT NULL,
			owner_user_id TEXT NULL,
			uploader_name TEXT NOT NULL,
			uploader_user_id TEXT NULL,
			uploader_contact TEXT NOT NULL,
			project_status TEXT NOT NULL DEFAULT 'ACTIVE',
			archive_status TEXT NOT NULL DEFAULT 'ARCHIVED',
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);`,
		`CREATE INDEX IF NOT EXISTS ix_projects_project_name ON projects(project_name);`,
		`CREATE UNIQUE INDEX IF NOT EXISTS ix_projects_project_code ON projects(project_code);`,
		`CREATE INDEX IF NOT EXISTS ix_projects_project_type ON projects(project_type);`,
		`CREATE TABLE IF NOT EXISTS project_files (
			id TEXT PRIMARY KEY,
			project_id TEXT NOT NULL,
			kind TEXT NOT NULL,
			filename TEXT NOT NULL,
			extension TEXT NOT NULL,
			mime_type TEXT NOT NULL,
			size_bytes INTEGER NOT NULL,
			sha256 TEXT NOT NULL,
			storage_path TEXT NOT NULL,
			page_count INTEGER NOT NULL DEFAULT 0,
			page_texts TEXT NOT NULL DEFAULT '[]',
			parsed_text TEXT NOT NULL DEFAULT '',
			parse_status TEXT NOT NULL DEFAULT 'pending',
			parse_message TEXT NULL,
			version INTEGER NOT NULL DEFAULT 1,
			is_current BOOLEAN NOT NULL DEFAULT 1,
			indexed_at DATETIME NULL,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			FOREIGN KEY(project_id) REFERENCES projects(id)
		);`,
		`CREATE INDEX IF NOT EXISTS ix_project_files_project_id ON project_files(project_id);`,
		`CREATE INDEX IF NOT EXISTS ix_project_files_kind ON project_files(kind);`,
		`CREATE INDEX IF NOT EXISTS ix_project_files_sha256 ON project_files(sha256);`,
		`CREATE TABLE IF NOT EXISTS project_archive_stages (
			id TEXT PRIMARY KEY,
			project_id TEXT NOT NULL,
			stage_code TEXT NOT NULL,
			status TEXT NOT NULL DEFAULT 'draft',
			archived_by_user_id TEXT NULL,
			archived_at DATETIME NULL,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			FOREIGN KEY(project_id) REFERENCES projects(id),
			UNIQUE(project_id, stage_code)
		);`,
		`CREATE INDEX IF NOT EXISTS ix_project_archive_stages_project_id ON project_archive_stages(project_id);`,
		`CREATE INDEX IF NOT EXISTS ix_project_archive_stages_stage_code ON project_archive_stages(stage_code);`,
		`CREATE TABLE IF NOT EXISTS stage_unlock_requests (
			id TEXT PRIMARY KEY,
			project_id TEXT NOT NULL,
			stage_code TEXT NOT NULL,
			requester_user_id TEXT NOT NULL,
			reason TEXT NOT NULL,
			status TEXT NOT NULL DEFAULT 'pending',
			reviewer_user_id TEXT NULL,
			reviewed_at DATETIME NULL,
			review_comment TEXT NULL,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			FOREIGN KEY(project_id) REFERENCES projects(id),
			FOREIGN KEY(requester_user_id) REFERENCES users(id),
			FOREIGN KEY(reviewer_user_id) REFERENCES users(id)
		);`,
		`CREATE INDEX IF NOT EXISTS ix_stage_unlock_requests_project_id ON stage_unlock_requests(project_id);`,
		`CREATE INDEX IF NOT EXISTS ix_stage_unlock_requests_stage_code ON stage_unlock_requests(stage_code);`,
		`CREATE INDEX IF NOT EXISTS ix_stage_unlock_requests_requester_user_id ON stage_unlock_requests(requester_user_id);`,
		`CREATE INDEX IF NOT EXISTS ix_stage_unlock_requests_reviewer_user_id ON stage_unlock_requests(reviewer_user_id);`,
		`CREATE TABLE IF NOT EXISTS stage_archive_histories (
			id TEXT PRIMARY KEY,
			project_id TEXT NOT NULL,
			stage_code TEXT NOT NULL,
			action TEXT NOT NULL,
			operator_user_id TEXT NULL,
			request_id TEXT NULL,
			note TEXT NULL,
			file_ids TEXT NOT NULL DEFAULT '[]',
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			FOREIGN KEY(project_id) REFERENCES projects(id),
			FOREIGN KEY(operator_user_id) REFERENCES users(id),
			FOREIGN KEY(request_id) REFERENCES stage_unlock_requests(id)
		);`,
		`CREATE INDEX IF NOT EXISTS ix_stage_archive_histories_project_id ON stage_archive_histories(project_id);`,
		`CREATE INDEX IF NOT EXISTS ix_stage_archive_histories_stage_code ON stage_archive_histories(stage_code);`,
		`CREATE INDEX IF NOT EXISTS ix_stage_archive_histories_operator_user_id ON stage_archive_histories(operator_user_id);`,
		`CREATE TABLE IF NOT EXISTS stage_archive_snapshots (
			id TEXT PRIMARY KEY,
			project_id TEXT NOT NULL,
			stage_code TEXT NOT NULL,
			version INTEGER NOT NULL DEFAULT 1,
			created_by_user_id TEXT NULL,
			zip_storage_path TEXT NOT NULL,
			file_manifest TEXT NOT NULL DEFAULT '[]',
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			FOREIGN KEY(project_id) REFERENCES projects(id),
			FOREIGN KEY(created_by_user_id) REFERENCES users(id),
			UNIQUE(project_id, stage_code, version)
		);`,
		`CREATE INDEX IF NOT EXISTS ix_stage_archive_snapshots_project_id ON stage_archive_snapshots(project_id);`,
		`CREATE INDEX IF NOT EXISTS ix_stage_archive_snapshots_stage_code ON stage_archive_snapshots(stage_code);`,
		`CREATE INDEX IF NOT EXISTS ix_stage_archive_snapshots_created_by_user_id ON stage_archive_snapshots(created_by_user_id);`,
		`CREATE TABLE IF NOT EXISTS duplicate_tasks (
			id TEXT PRIMARY KEY,
			created_by_user_id TEXT NOT NULL,
			source_filename TEXT NOT NULL,
			source_extension TEXT NOT NULL,
			source_mime_type TEXT NOT NULL,
			source_storage_path TEXT NOT NULL,
			source_sha256 TEXT NULL,
			source_page_count INTEGER NOT NULL DEFAULT 0,
			source_page_texts TEXT NOT NULL DEFAULT '[]',
			source_text TEXT NOT NULL DEFAULT '',
			source_parse_status TEXT NOT NULL DEFAULT 'pending',
			status TEXT NOT NULL DEFAULT '待处理',
			progress INTEGER NOT NULL DEFAULT 0,
			elapsed_ms INTEGER NULL,
			error_message TEXT NULL,
			report_html_path TEXT NULL,
			report_pdf_path TEXT NULL,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			FOREIGN KEY(created_by_user_id) REFERENCES users(id)
		);`,
		`CREATE INDEX IF NOT EXISTS ix_duplicate_tasks_status ON duplicate_tasks(status);`,
		`CREATE INDEX IF NOT EXISTS ix_duplicate_tasks_created_by_user_id ON duplicate_tasks(created_by_user_id);`,
		`CREATE INDEX IF NOT EXISTS ix_duplicate_tasks_source_sha256 ON duplicate_tasks(source_sha256);`,
		`CREATE TABLE IF NOT EXISTS duplicate_results (
			id TEXT PRIMARY KEY,
			duplicate_task_id TEXT NOT NULL,
			project_id TEXT NOT NULL,
			project_file_id TEXT NOT NULL,
			coarse_score REAL NOT NULL,
			duplicate_rate REAL NOT NULL,
			matched_segments TEXT NOT NULL DEFAULT '[]',
			summary_excerpt TEXT NOT NULL DEFAULT '',
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			FOREIGN KEY(duplicate_task_id) REFERENCES duplicate_tasks(id),
			FOREIGN KEY(project_id) REFERENCES projects(id),
			FOREIGN KEY(project_file_id) REFERENCES project_files(id)
		);`,
		`CREATE INDEX IF NOT EXISTS ix_duplicate_results_duplicate_task_id ON duplicate_results(duplicate_task_id);`,
		`CREATE INDEX IF NOT EXISTS ix_duplicate_results_project_id ON duplicate_results(project_id);`,
		`CREATE INDEX IF NOT EXISTS ix_duplicate_results_project_file_id ON duplicate_results(project_file_id);`,
	}
	for _, stmt := range stmts {
		if err := database.Exec(stmt); err != nil {
			return err
		}
	}
	return nil
}

func MigrateSchema(database *db.Client) error {
	// 幂等：ALTER TABLE 失败（列已存在）时直接忽略。
	for _, migration := range []string{
		// project_files：存解析后文本的 SHA256，用于查重快路径。
		`ALTER TABLE project_files ADD COLUMN parsed_text_sha256 TEXT NOT NULL DEFAULT ''`,
		// project_files：存离线指纹文件路径（Task 4 引入）。
		`ALTER TABLE project_files ADD COLUMN fingerprint_path TEXT NOT NULL DEFAULT ''`,
		// duplicate_tasks：同上。
		`ALTER TABLE duplicate_tasks ADD COLUMN fingerprint_path TEXT NOT NULL DEFAULT ''`,
	} {
		_ = database.Exec(migration)
	}
	return nil
}

func MigrateUserSchema(database *db.Client) error {
	for _, migration := range []string{
		`ALTER TABLE users ADD COLUMN password_hash TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE users ADD COLUMN force_password_reset BOOLEAN NOT NULL DEFAULT 0`,
		`ALTER TABLE users ADD COLUMN is_active BOOLEAN NOT NULL DEFAULT 1`,
	} {
		_ = database.Exec(migration)
	}

	type userRow struct {
		ID       string `json:"id"`
		Username string `json:"username"`
	}
	var users []userRow
	if err := database.QueryJSON(`SELECT id, username FROM users WHERE password_hash = '' OR password_hash IS NULL`, &users); err != nil {
		return err
	}
	for _, user := range users {
		hash, err := auth.HashPassword(user.Username)
		if err != nil {
			return err
		}
		query := fmt.Sprintf(`UPDATE users SET password_hash = %s, force_password_reset = 1 WHERE id = %s`, db.Quote(hash), db.Quote(user.ID))
		if err := database.Exec(query); err != nil {
			return err
		}
	}
	return nil
}

func SeedDefaults(database *db.Client, settings config.Settings) error {
	if err := database.Exec(`INSERT OR IGNORE INTO roles(code, name) VALUES ('admin', '管理员'), ('user', '普通用户')`); err != nil {
		return err
	}
	if err := seedDefaultUser(database, settings.DefaultAdminUsername, "系统管理员", "admin", true); err != nil {
		return err
	}
	if err := seedDefaultUser(database, settings.DefaultUserUsername, "普通用户", "user", false); err != nil {
		return err
	}
	return nil
}

func seedDefaultUser(database *db.Client, username, displayName, roleCode string, forcePasswordReset bool) error {
	type countRow struct {
		Count int `json:"count"`
	}
	var rows []countRow
	if err := database.QueryJSON(fmt.Sprintf(`SELECT COUNT(1) AS count FROM users WHERE username = %s`, db.Quote(username)), &rows); err != nil {
		return err
	}
	if len(rows) > 0 && rows[0].Count > 0 {
		return nil
	}

	type roleRow struct {
		ID int `json:"id"`
	}
	var roleRows []roleRow
	if err := database.QueryJSON(fmt.Sprintf(`SELECT id FROM roles WHERE code = %s LIMIT 1`, db.Quote(roleCode)), &roleRows); err != nil {
		return err
	}
	if len(roleRows) == 0 {
		return fmt.Errorf("role not found: %s", roleCode)
	}
	hash, err := auth.HashPassword(username)
	if err != nil {
		return err
	}
	query := fmt.Sprintf(`
		INSERT INTO users (id, username, display_name, password_hash, force_password_reset, is_active, role_id, created_at, updated_at)
		VALUES (
			lower(hex(randomblob(4))) || '-' || lower(hex(randomblob(2))) || '-4' || substr(lower(hex(randomblob(2))), 2) || '-' ||
			substr('89ab', abs(random()) %% 4 + 1, 1) || substr(lower(hex(randomblob(2))), 2) || '-' || lower(hex(randomblob(6))),
			%s, %s, %s, %s, 1, %d, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP
		)
	`, db.Quote(strings.TrimSpace(username)), db.Quote(displayName), db.Quote(hash), db.Bool(forcePasswordReset), roleRows[0].ID)
	return database.Exec(query)
}
