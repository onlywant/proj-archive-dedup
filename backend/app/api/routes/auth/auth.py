from typing import Annotated

from fastapi import APIRouter, Depends, HTTPException, status
from sqlalchemy import select
from sqlalchemy.orm import Session, joinedload

from app.api.deps import get_current_user
from app.core.database import get_db
from app.models.enums import AuditTargetType
from app.models.role import Role
from app.models.user import User
from app.schemas.auth import AuthUserRead, ChangePasswordRequest, LoginRequest, LoginResponse, RegisterRequest
from app.schemas.auth import BootstrapAdminRequest, BootstrapStatusRead
from app.services.common.audit_service import append_audit_log
from app.services.auth.auth_service import get_user_by_username, hash_password, verify_password


router = APIRouter(prefix="/auth", tags=["auth"])


def _as_user_read(user: User) -> AuthUserRead:
    return AuthUserRead(
        username=user.username,
        display_name=user.display_name,
        role_code=user.role.code,
        role_name=user.role.name,
        force_password_reset=user.force_password_reset,
    )


@router.get("/bootstrap-status", response_model=BootstrapStatusRead)
def bootstrap_status(db: Annotated[Session, Depends(get_db)]) -> BootstrapStatusRead:
    admin = db.scalar(select(User).join(Role).where(Role.code == "admin").options(joinedload(User.role)))
    if admin is None:
        raise HTTPException(status_code=status.HTTP_500_INTERNAL_SERVER_ERROR, detail="管理员账户不存在。")
    return BootstrapStatusRead(
        needs_admin_init=bool(admin.force_password_reset),
        admin_username=admin.username,
    )


@router.post("/bootstrap-admin", response_model=AuthUserRead)
def bootstrap_admin(payload: BootstrapAdminRequest, db: Annotated[Session, Depends(get_db)]) -> AuthUserRead:
    admin = db.scalar(select(User).join(Role).where(Role.code == "admin").options(joinedload(User.role)))
    if admin is None:
        raise HTTPException(status_code=status.HTTP_500_INTERNAL_SERVER_ERROR, detail="管理员账户不存在。")
    if not admin.force_password_reset:
        raise HTTPException(status_code=status.HTTP_409_CONFLICT, detail="系统已初始化，无需重复设置。")
    if payload.username.strip() != admin.username and db.scalar(select(User).where(User.username == payload.username.strip())) is not None:
        raise HTTPException(status_code=status.HTTP_409_CONFLICT, detail="管理员用户名已被占用。")

    admin.username = payload.username.strip()
    admin.display_name = payload.display_name.strip()
    admin.password_hash = hash_password(payload.password)
    admin.force_password_reset = False
    db.flush()
    append_audit_log(
        db,
        actor=admin,
        action="admin.bootstrap_initialized",
        target_type=AuditTargetType.PROJECT,
        target_id=admin.id,
        detail={"username": admin.username},
    )
    db.commit()
    db.refresh(admin)
    return _as_user_read(admin)


@router.post("/login", response_model=LoginResponse)
def login(payload: LoginRequest, db: Annotated[Session, Depends(get_db)]) -> LoginResponse:
    user = get_user_by_username(db, payload.username.strip())
    if user is None or not verify_password(payload.password, user.password_hash):
        raise HTTPException(status_code=status.HTTP_401_UNAUTHORIZED, detail="用户名或密码错误。")
    if user.force_password_reset and user.role.code == "admin":
        raise HTTPException(
            status_code=status.HTTP_403_FORBIDDEN,
            detail="管理员尚未完成首次初始化，请先在登录页完成初始化设置。",
        )
    return LoginResponse(user=_as_user_read(user))


@router.post("/register", response_model=AuthUserRead, status_code=status.HTTP_201_CREATED)
def register(payload: RegisterRequest, db: Annotated[Session, Depends(get_db)]) -> AuthUserRead:
    username = payload.username.strip()
    if db.scalar(select(User).where(User.username == username)) is not None:
        raise HTTPException(status_code=status.HTTP_409_CONFLICT, detail="用户名已存在。")

    user_role = db.scalar(select(Role).where(Role.code == "user"))
    if user_role is None:
        user_role = Role(code="user", name="普通用户")
        db.add(user_role)
        db.flush()

    user = User(
        username=username,
        display_name=payload.display_name.strip(),
        password_hash=hash_password(payload.password),
        force_password_reset=False,
        role_id=user_role.id,
    )
    db.add(user)
    db.flush()
    append_audit_log(
        db,
        actor=user,
        action="user.registered",
        target_type=AuditTargetType.PROJECT,
        target_id=user.id,
        detail={"username": user.username, "role": "user"},
    )
    db.commit()
    user = db.scalar(select(User).where(User.id == user.id).options(joinedload(User.role)))
    assert user is not None
    return _as_user_read(user)


@router.post("/change-password", status_code=status.HTTP_204_NO_CONTENT)
def change_password(
    payload: ChangePasswordRequest,
    db: Annotated[Session, Depends(get_db)],
    current_user: Annotated[User, Depends(get_current_user)],
) -> None:
    user = db.scalar(select(User).where(User.id == current_user.id).options(joinedload(User.role)))
    assert user is not None
    if not verify_password(payload.old_password, user.password_hash):
        raise HTTPException(status_code=status.HTTP_400_BAD_REQUEST, detail="原密码错误。")
    user.password_hash = hash_password(payload.new_password)
    user.force_password_reset = False
    db.flush()
    append_audit_log(
        db,
        actor=user,
        action="user.password_changed",
        target_type=AuditTargetType.PROJECT,
        target_id=user.id,
        detail={"username": user.username},
    )
    db.commit()
