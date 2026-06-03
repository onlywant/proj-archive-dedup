package audit

import (
	"encoding/json"
	"fmt"

	"gov-research-archive-dedup/backend/internal/db"
	"gov-research-archive-dedup/backend/internal/models"
)

type Service struct {
	DB *db.Client
}

func New(database *db.Client) *Service {
	return &Service{DB: database}
}

func (s *Service) Append(actor *models.User, action, targetType, targetID string, detail map[string]any) error {
	payload, err := json.Marshal(detail)
	if err != nil {
		return err
	}
	var actorID *string
	if actor != nil {
		actorID = &actor.ID
	}
	query := fmt.Sprintf(`
		INSERT INTO audit_logs (id, actor_user_id, action, target_type, target_id, detail, created_at, updated_at)
		VALUES (
			lower(hex(randomblob(4))) || '-' || lower(hex(randomblob(2))) || '-4' || substr(lower(hex(randomblob(2))), 2) || '-' ||
			substr('89ab', abs(random()) %% 4 + 1, 1) || substr(lower(hex(randomblob(2))), 2) || '-' || lower(hex(randomblob(6))),
			%s, %s, %s, %s, %s, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP
		)
	`, db.QuoteNullable(actorID), db.Quote(action), db.Quote(targetType), db.Quote(targetID), db.Quote(string(payload)))
	return s.DB.Exec(query)
}
