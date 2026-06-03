package middleware

import (
	"context"
	"net/http"

	"gov-research-archive-dedup/backend/internal/config"
	"gov-research-archive-dedup/backend/internal/models"
	"gov-research-archive-dedup/backend/internal/services/auth"
)

type contextKey string

const currentUserKey contextKey = "current_user"

func WithCurrentUser(settings config.Settings, authService *auth.Service) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			username := r.Header.Get("X-User")
			if username == "" {
				username = settings.DefaultAdminUsername
			}
			user, err := authService.GetUserByUsername(username)
			if err != nil || user == nil {
				http.Error(w, `{"detail":"无效用户。"}`, http.StatusUnauthorized)
				return
			}
			ctx := context.WithValue(r.Context(), currentUserKey, user)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func CurrentUser(ctx context.Context) *models.User {
	user, _ := ctx.Value(currentUserKey).(*models.User)
	return user
}
