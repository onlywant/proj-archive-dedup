from typing import Annotated

from fastapi import Depends, Header, HTTPException, status
from sqlalchemy.orm import Session

from app.core.config import get_settings
from app.core.database import get_db
from app.models.user import User
from app.services.auth.auth_service import get_user_by_username, is_admin


def get_current_user(
    db: Annotated[Session, Depends(get_db)],
    x_user: Annotated[str | None, Header(alias="X-User")] = None,
) -> User:
    settings = get_settings()
    username = x_user or settings.default_admin_username
    user = get_user_by_username(db, username)
    if user is None:
        raise HTTPException(status_code=status.HTTP_401_UNAUTHORIZED, detail="无效用户。")
    return user


def require_admin(current_user: Annotated[User, Depends(get_current_user)]) -> User:
    if not is_admin(current_user):
        raise HTTPException(status_code=status.HTTP_403_FORBIDDEN, detail="仅管理员可执行该操作。")
    return current_user
