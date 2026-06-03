package app

import (
	"net/http"
	"path/filepath"

	"gov-research-archive-dedup/backend/internal/config"
	dbpkg "gov-research-archive-dedup/backend/internal/db"
	"gov-research-archive-dedup/backend/internal/httpapi"
	"gov-research-archive-dedup/backend/internal/middleware"
	"gov-research-archive-dedup/backend/internal/services/audit"
	"gov-research-archive-dedup/backend/internal/services/auth"
	duplicatesvc "gov-research-archive-dedup/backend/internal/services/duplicate"
	"gov-research-archive-dedup/backend/internal/services/system"
)

type Application struct {
	Settings config.Settings
	DB       *dbpkg.Client
	Handler  http.Handler
}

func New(root string) (*Application, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	settings := config.Load(absRoot)
	if err := system.EnsureRuntimeDirectories(settings); err != nil {
		return nil, err
	}
	database, err := dbpkg.Open(settings.DatabaseURL)
	if err != nil {
		return nil, err
	}
	if err := system.InitSchema(database); err != nil {
		return nil, err
	}
	if err := system.MigrateUserSchema(database); err != nil {
		return nil, err
	}
	if err := system.MigrateSchema(database); err != nil {
		return nil, err
	}
	if err := system.SeedDefaults(database, settings); err != nil {
		return nil, err
	}

	authService := auth.New(database)
	auditService := audit.New(database)
	duplicateService := duplicatesvc.New(database, settings, auditService)
	if err := duplicateService.ResumeIncompleteTasks(); err != nil {
		return nil, err
	}

	api := http.NewServeMux()
	httpapi.RegisterHealth(api)
	httpapi.RegisterAuth(api, httpapi.AuthHandler{
		DB:           database,
		AuthService:  authService,
		AuditService: auditService,
	}, settings.APIV1Prefix)
	httpapi.RegisterArchiveRules(api, settings, settings.APIV1Prefix)
	httpapi.RegisterAuditLogs(api, httpapi.AuditHandler{DB: database}, settings.APIV1Prefix)
	httpapi.RegisterProjects(api, httpapi.ProjectHandler{
		DB:           database,
		Settings:     settings,
		AuthService:  authService,
		AuditService: auditService,
	}, settings.APIV1Prefix)
	httpapi.RegisterDuplicateTasks(api, httpapi.DuplicateHandler{
		DB:               database,
		Settings:         settings,
		AuthService:      authService,
		AuditService:     auditService,
		DuplicateService: duplicateService,
	}, settings.APIV1Prefix)

	protected := http.NewServeMux()
	protected.Handle(settings.APIV1Prefix+"/auth/change-password", api)
	protected.Handle(settings.APIV1Prefix+"/audit-logs", api)
	protected.Handle(settings.APIV1Prefix+"/projects", api)
	protected.Handle(settings.APIV1Prefix+"/projects/", api)
	protected.Handle(settings.APIV1Prefix+"/duplicate-tasks", api)
	protected.Handle(settings.APIV1Prefix+"/duplicate-tasks/", api)

	rootMux := http.NewServeMux()
	rootMux.Handle("/", api)
	rootMux.Handle(settings.APIV1Prefix+"/auth/change-password", middleware.WithCurrentUser(settings, authService)(protected))
	rootMux.Handle(settings.APIV1Prefix+"/audit-logs", middleware.WithCurrentUser(settings, authService)(protected))
	rootMux.Handle(settings.APIV1Prefix+"/projects", middleware.WithCurrentUser(settings, authService)(protected))
	rootMux.Handle(settings.APIV1Prefix+"/projects/", middleware.WithCurrentUser(settings, authService)(protected))
	rootMux.Handle(settings.APIV1Prefix+"/duplicate-tasks", middleware.WithCurrentUser(settings, authService)(protected))
	rootMux.Handle(settings.APIV1Prefix+"/duplicate-tasks/", middleware.WithCurrentUser(settings, authService)(protected))

	return &Application{
		Settings: settings,
		DB:       database,
		Handler:  withCORS(rootMux),
	}, nil
}

func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" {
			w.Header().Set("Access-Control-Allow-Origin", origin)
		}
		w.Header().Set("Access-Control-Allow-Credentials", "true")
		w.Header().Set("Access-Control-Allow-Methods", "*")
		w.Header().Set("Access-Control-Allow-Headers", "*")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
