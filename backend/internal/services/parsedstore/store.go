package parsedstore

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"gov-research-archive-dedup/backend/internal/services/documentparser"
)

type Payload struct {
	Text      string   `json:"text"`
	PageTexts []string `json:"page_texts"`
	PageCount int      `json:"page_count"`
}

func Save(dataDir, namespace string, payload Payload) (string, error) {
	targetDir := filepath.Join(dataDir, "parsed", namespace)
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return "", err
	}
	filename := randomHex(16) + ".json"
	targetPath := filepath.Join(targetDir, filename)
	body, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(targetPath, body, 0o644); err != nil {
		return "", err
	}
	relativePath, err := filepath.Rel(dataDir, targetPath)
	if err != nil {
		return "", err
	}
	return filepath.ToSlash(relativePath), nil
}

func Load(dataDir, locator string) (Payload, error) {
	locator = strings.TrimSpace(locator)
	if locator == "" {
		return Payload{}, nil
	}
	filePath := locator
	if !filepath.IsAbs(filePath) {
		filePath = filepath.Join(dataDir, filepath.FromSlash(locator))
	}
	if info, err := os.Stat(filePath); err == nil && !info.IsDir() {
		body, err := os.ReadFile(filePath)
		if err != nil {
			return Payload{}, err
		}
		var payload Payload
		if err := json.Unmarshal(body, &payload); err != nil {
			return Payload{}, err
		}
		if payload.PageCount == 0 {
			payload.PageCount = max(1, len(payload.PageTexts))
		}
		return payload, nil
	}

	text := documentparser.NormalizePageText(locator)
	pageTexts := []string{}
	pageCount := 0
	if text != "" {
		pageCount = 1
		pageTexts = []string{text}
	}
	return Payload{
		Text:      text,
		PageTexts: pageTexts,
		PageCount: pageCount,
	}, nil
}

// SaveFingerprint 将 Fingerprint 写入 sidecar 文件，返回相对于 dataDir 的路径。
func SaveFingerprint(dataDir, namespace string, fp Fingerprint) (string, error) {
	targetDir := filepath.Join(dataDir, "fingerprints", namespace)
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return "", err
	}
	filename := randomHex(16) + ".fp.json"
	targetPath := filepath.Join(targetDir, filename)
	body, err := json.Marshal(fp)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(targetPath, body, 0o644); err != nil {
		return "", err
	}
	relativePath, err := filepath.Rel(dataDir, targetPath)
	if err != nil {
		return "", err
	}
	return filepath.ToSlash(relativePath), nil
}

// LoadFingerprint 从 sidecar 文件加载 Fingerprint。
func LoadFingerprint(dataDir, locator string) (Fingerprint, error) {
	locator = strings.TrimSpace(locator)
	if locator == "" {
		return Fingerprint{}, nil
	}
	filePath := locator
	if !filepath.IsAbs(filePath) {
		filePath = filepath.Join(dataDir, filepath.FromSlash(locator))
	}
	body, err := os.ReadFile(filePath)
	if err != nil {
		return Fingerprint{}, err
	}
	var fp Fingerprint
	if err := json.Unmarshal(body, &fp); err != nil {
		return Fingerprint{}, err
	}
	return fp, nil
}

func randomHex(size int) string {
	buf := make([]byte, size)
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
