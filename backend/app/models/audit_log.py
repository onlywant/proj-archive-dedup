from uuid import uuid4

from sqlalchemy import JSON, Enum, ForeignKey, String
from sqlalchemy.orm import Mapped, mapped_column, relationship

from app.models.base import Base, TimestampMixin
from app.models.enums import AuditTargetType


class AuditLog(TimestampMixin, Base):
    __tablename__ = "audit_logs"

    id: Mapped[str] = mapped_column(String(36), primary_key=True, default=lambda: str(uuid4()))
    actor_user_id: Mapped[str | None] = mapped_column(ForeignKey("users.id"), nullable=True, index=True)
    action: Mapped[str] = mapped_column(String(128), nullable=False, index=True)
    target_type: Mapped[AuditTargetType] = mapped_column(Enum(AuditTargetType), nullable=False)
    target_id: Mapped[str] = mapped_column(String(64), nullable=False, index=True)
    detail: Mapped[dict[str, object]] = mapped_column(JSON, default=dict, nullable=False)

    actor = relationship("User")
