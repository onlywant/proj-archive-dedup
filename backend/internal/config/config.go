package config

import (
	"os"
	"path/filepath"
	"strconv"
)

type Settings struct {
	AppName                     string
	APIV1Prefix                 string
	AppHost                     string
	AppPort                     string
	AppDebug                    bool
	DatabaseURL                 string
	ArchiveRuleSeedPath         string
	DefaultAdminUsername        string
	DefaultUserUsername         string
	DuplicateTopK               int
	DuplicateCandidateThreshold float64
	DuplicateParagraphThreshold float64
	DataDir                     string
	UploadDir                   string
	ReportDir                   string
}

func Load(root string) Settings {
	dataDir := getenv("DATA_DIR", filepath.Join(root, "data"))
	return Settings{
		AppName:                     getenv("APP_NAME", "政府科研项目查重与归档平台"),
		APIV1Prefix:                 getenv("API_V1_PREFIX", "/api/v1"),
		AppHost:                     getenv("APP_HOST", "127.0.0.1"),
		AppPort:                     getenv("APP_PORT", "8000"),
		AppDebug:                    getenvBool("APP_DEBUG", true),
		DatabaseURL:                 getenv("DATABASE_URL", "sqlite+pysqlite:///./data/dev.db"),
		ArchiveRuleSeedPath:         getenv("ARCHIVE_RULE_SEED_PATH", filepath.Join(root, "config", "archive_rules.json")),
		DefaultAdminUsername:        getenv("DEFAULT_ADMIN_USERNAME", "admin"),
		DefaultUserUsername:         getenv("DEFAULT_USER_USERNAME", "user"),
		DuplicateTopK:               getenvInt("DUPLICATE_TOP_K", 10),
		DuplicateCandidateThreshold: getenvFloat("DUPLICATE_CANDIDATE_THRESHOLD", 0.15),
		DuplicateParagraphThreshold: getenvFloat("DUPLICATE_PARAGRAPH_THRESHOLD", 0.55),
		DataDir:                     dataDir,
		UploadDir:                   getenv("UPLOAD_DIR", filepath.Join(dataDir, "uploads")),
		ReportDir:                   getenv("REPORT_DIR", filepath.Join(dataDir, "reports")),
	}
}

func getenv(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func getenvBool(key string, fallback bool) bool {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return fallback
	}
	return parsed
}

func getenvInt(key string, fallback int) int {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return fallback
	}
	return parsed
}

func getenvFloat(key string, fallback float64) float64 {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}
	parsed, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return fallback
	}
	return parsed
}
