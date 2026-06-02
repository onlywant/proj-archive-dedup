from contextlib import asynccontextmanager

from fastapi import FastAPI
from fastapi.middleware.cors import CORSMiddleware

from app.api.routes.archive.archive_rules import router as archive_rule_router
from app.api.routes.auth.auth import router as auth_router
from app.api.routes.audit.audit_logs import router as audit_log_router
from app.api.routes.duplicate.duplicate_tasks import router as duplicate_task_router
from app.api.routes.system.health import router as health_router
from app.api.routes.project.projects import router as project_router
from app.core.config import get_settings
from app.core.database import SessionLocal, init_db
from app.services.system.bootstrap import bootstrap_defaults, migrate_archive_rule_schema, migrate_project_schema, migrate_user_schema
from app.services.duplicate.duplicate_worker import ensure_worker_started


@asynccontextmanager
async def lifespan(_: FastAPI):
    init_db()
    db = SessionLocal()
    try:
        migrate_user_schema(db)
        migrate_project_schema(db)
        migrate_archive_rule_schema(db)
        bootstrap_defaults(db)
        ensure_worker_started()
    finally:
        db.close()
    yield


settings = get_settings()
app = FastAPI(title=settings.app_name, lifespan=lifespan)
app.add_middleware(
    CORSMiddleware,
    allow_origins=["http://127.0.0.1:5173", "http://localhost:5173", "null"],
    allow_credentials=True,
    allow_methods=["*"],
    allow_headers=["*"],
)
app.include_router(health_router)
app.include_router(auth_router, prefix=settings.api_v1_prefix)
app.include_router(project_router, prefix=settings.api_v1_prefix)
app.include_router(archive_rule_router, prefix=settings.api_v1_prefix)
app.include_router(duplicate_task_router, prefix=settings.api_v1_prefix)
app.include_router(audit_log_router, prefix=settings.api_v1_prefix)
