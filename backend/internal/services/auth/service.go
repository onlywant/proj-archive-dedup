package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"gov-research-archive-dedup/backend/internal/db"
	"gov-research-archive-dedup/backend/internal/models"
)

type Service struct {
	DB *db.Client
}

func New(database *db.Client) *Service {
	return &Service{DB: database}
}

func HashPassword(password string) (string, error) {
	saltBytes := make([]byte, 16)
	if _, err := rand.Read(saltBytes); err != nil {
		return "", err
	}
	salt := hex.EncodeToString(saltBytes)
	digest := pbkdf2SHA256([]byte(password), []byte(salt), 120000, 32)
	return salt + "$" + hex.EncodeToString(digest), nil
}

func VerifyPassword(password, stored string) bool {
	parts := strings.SplitN(stored, "$", 2)
	if len(parts) != 2 {
		return false
	}
	check := pbkdf2SHA256([]byte(password), []byte(parts[0]), 120000, 32)
	return hmac.Equal([]byte(hex.EncodeToString(check)), []byte(parts[1]))
}

func (s *Service) GetUserByUsername(username string) (*models.User, error) {
	type row struct {
		ID                 string `json:"id"`
		Username           string `json:"username"`
		DisplayName        string `json:"display_name"`
		PasswordHash       string `json:"password_hash"`
		ForcePasswordReset int    `json:"force_password_reset"`
		IsActive           int    `json:"is_active"`
		RoleID             int    `json:"role_id"`
		RoleCode           string `json:"role_code"`
		RoleName           string `json:"role_name"`
		CreatedAt          string `json:"created_at"`
		UpdatedAt          string `json:"updated_at"`
	}
	var rows []row
	query := fmt.Sprintf(`
		SELECT u.id, u.username, u.display_name, u.password_hash, u.force_password_reset, u.is_active, u.role_id,
		       r.code AS role_code, r.name AS role_name, u.created_at, u.updated_at
		FROM users u
		JOIN roles r ON r.id = u.role_id
		WHERE u.username = %s AND u.is_active = 1
		LIMIT 1
	`, db.Quote(strings.TrimSpace(username)))
	if err := s.DB.QueryJSON(query, &rows); err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	first := rows[0]
	return &models.User{
		ID:                 first.ID,
		Username:           first.Username,
		DisplayName:        first.DisplayName,
		PasswordHash:       first.PasswordHash,
		ForcePasswordReset: first.ForcePasswordReset == 1,
		IsActive:           first.IsActive == 1,
		RoleID:             first.RoleID,
		Role: models.Role{
			Code: first.RoleCode,
			Name: first.RoleName,
		},
	}, nil
}

func (s *Service) GetAdminUser() (*models.User, error) {
	type row struct {
		ID                 string `json:"id"`
		Username           string `json:"username"`
		DisplayName        string `json:"display_name"`
		PasswordHash       string `json:"password_hash"`
		ForcePasswordReset int    `json:"force_password_reset"`
		IsActive           int    `json:"is_active"`
		RoleID             int    `json:"role_id"`
		RoleCode           string `json:"role_code"`
		RoleName           string `json:"role_name"`
	}
	var rows []row
	query := `
		SELECT u.id, u.username, u.display_name, u.password_hash, u.force_password_reset, u.is_active, u.role_id,
		       r.code AS role_code, r.name AS role_name
		FROM users u
		JOIN roles r ON r.id = u.role_id
		WHERE r.code = 'admin'
		LIMIT 1
	`
	if err := s.DB.QueryJSON(query, &rows); err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	first := rows[0]
	return &models.User{
		ID:                 first.ID,
		Username:           first.Username,
		DisplayName:        first.DisplayName,
		PasswordHash:       first.PasswordHash,
		ForcePasswordReset: first.ForcePasswordReset == 1,
		IsActive:           first.IsActive == 1,
		RoleID:             first.RoleID,
		Role:               models.Role{Code: first.RoleCode, Name: first.RoleName},
	}, nil
}

func IsAdmin(user *models.User) bool {
	return user != nil && user.Role.Code == "admin"
}

func AsUserRead(user *models.User) models.AuthUserRead {
	return models.AuthUserRead{
		Username:           user.Username,
		DisplayName:        user.DisplayName,
		RoleCode:           user.Role.Code,
		RoleName:           user.Role.Name,
		ForcePasswordReset: user.ForcePasswordReset,
	}
}

func pbkdf2SHA256(password, salt []byte, iter, keyLen int) []byte {
	hashLen := 32
	numBlocks := (keyLen + hashLen - 1) / hashLen
	out := make([]byte, 0, numBlocks*hashLen)
	for block := 1; block <= numBlocks; block++ {
		u := hmacSHA256(password, append(salt, byte(block>>24), byte(block>>16), byte(block>>8), byte(block)))
		t := make([]byte, len(u))
		copy(t, u)
		for i := 1; i < iter; i++ {
			u = hmacSHA256(password, u)
			for j := range t {
				t[j] ^= u[j]
			}
		}
		out = append(out, t...)
	}
	return out[:keyLen]
}

func hmacSHA256(key, data []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write(data)
	return mac.Sum(nil)
}
