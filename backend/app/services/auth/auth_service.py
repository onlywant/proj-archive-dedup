import hashlib
import hmac
import secrets

from sqlalchemy import select
from sqlalchemy.orm import Session, joinedload

from app.models.role import Role
from app.models.user import User


def hash_password(password: str) -> str:
    salt = secrets.token_hex(16)
    digest = hashlib.pbkdf2_hmac("sha256", password.encode("utf-8"), salt.encode("utf-8"), 120000).hex()
    return f"{salt}${digest}"


def verify_password(password: str, stored: str) -> bool:
    if not stored or "$" not in stored:
        return False
    salt, digest = stored.split("$", 1)
    check = hashlib.pbkdf2_hmac("sha256", password.encode("utf-8"), salt.encode("utf-8"), 120000).hex()
    return hmac.compare_digest(check, digest)


def get_user_by_username(db: Session, username: str) -> User | None:
    return db.scalar(
        select(User)
        .where(User.username == username, User.is_active.is_(True))
        .options(joinedload(User.role))
    )


def is_admin(user: User) -> bool:
    return user.role.code == "admin"


def seed_default_users(db: Session, admin_username: str, user_username: str) -> None:
    admin_role = db.scalar(select(Role).where(Role.code == "admin"))
    if admin_role is None:
        admin_role = Role(code="admin", name="管理员")
        db.add(admin_role)

    user_role = db.scalar(select(Role).where(Role.code == "user"))
    if user_role is None:
        user_role = Role(code="user", name="普通用户")
        db.add(user_role)

    db.flush()

    if db.scalar(select(User).where(User.username == admin_username)) is None:
        db.add(
            User(
                username=admin_username,
                display_name="系统管理员",
                password_hash=hash_password(admin_username),
                force_password_reset=True,
                role_id=admin_role.id,
            )
        )

    if db.scalar(select(User).where(User.username == user_username)) is None:
        db.add(
            User(
                username=user_username,
                display_name="普通用户",
                password_hash=hash_password(user_username),
                role_id=user_role.id,
            )
        )
