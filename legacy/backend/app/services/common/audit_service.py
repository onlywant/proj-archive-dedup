from sqlalchemy.orm import Session

from app.models.audit_log import AuditLog
from app.models.enums import AuditTargetType
from app.models.user import User


def append_audit_log(
    db: Session,
    *,
    actor: User | None,
    action: str,
    target_type: AuditTargetType,
    target_id: str,
    detail: dict[str, object],
) -> AuditLog:
    log = AuditLog(
        actor_user_id=actor.id if actor else None,
        action=action,
        target_type=target_type,
        target_id=target_id,
        detail=detail,
    )
    db.add(log)
    db.flush()
    return log

