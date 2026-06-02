from sqlalchemy import inspect, select, text
from sqlalchemy.orm import Session

from app.models.project import Project
from app.models.user import User
from app.services.auth.auth_service import hash_password
from app.services.auth.auth_service import seed_default_users

def ensure_runtime_directories() -> None:
    from app.core.config import get_settings
    settings = get_settings()
    settings.upload_dir.mkdir(parents=True, exist_ok=True)
    settings.report_dir.mkdir(parents=True, exist_ok=True)


def bootstrap_defaults(db: Session) -> None:
    ensure_runtime_directories()
    from app.core.config import get_settings
    settings = get_settings()
    seed_default_users(db, settings.default_admin_username, settings.default_user_username)
    db.commit()


def migrate_user_schema(db: Session) -> None:
    inspector = inspect(db.bind)
    columns = {col["name"] for col in inspector.get_columns("users")}
    if "password_hash" not in columns:
        db.execute(text("ALTER TABLE users ADD COLUMN password_hash VARCHAR(256) DEFAULT '' NOT NULL"))
        db.commit()
    if "force_password_reset" not in columns:
        db.execute(text("ALTER TABLE users ADD COLUMN force_password_reset BOOLEAN DEFAULT 0 NOT NULL"))
        db.commit()

    # Backfill legacy users whose password hash is empty.
    users = list(db.scalars(select(User).where(User.password_hash == "")))
    if users:
        for user in users:
            user.password_hash = hash_password(user.username)
            user.force_password_reset = True
        db.commit()


def migrate_project_schema(db: Session) -> None:
    inspector = inspect(db.bind)
    columns = {col["name"] for col in inspector.get_columns("projects")}
    changed = False
    if "owner_user_id" not in columns:
        db.execute(text("ALTER TABLE projects ADD COLUMN owner_user_id VARCHAR(36)"))
        changed = True
    if "uploader_user_id" not in columns:
        db.execute(text("ALTER TABLE projects ADD COLUMN uploader_user_id VARCHAR(36)"))
        changed = True
    if changed:
        db.commit()

    users = {u.username: u.id for u in db.scalars(select(User))}
    projects = list(db.scalars(select(Project)))
    dirty = False
    for p in projects:
        if not p.uploader_user_id and p.uploader_name in users:
            p.uploader_user_id = users[p.uploader_name]
            dirty = True
        if not p.owner_user_id and p.owner_name in users:
            p.owner_user_id = users[p.owner_name]
            dirty = True
    if dirty:
        db.commit()


def migrate_archive_rule_schema(db: Session) -> None:
    return
