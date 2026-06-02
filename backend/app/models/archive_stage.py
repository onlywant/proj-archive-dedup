from datetime import datetime
from uuid import uuid4

from sqlalchemy import JSON, DateTime, ForeignKey, String, UniqueConstraint
from sqlalchemy.orm import Mapped, mapped_column, relationship

from app.models.base import Base, TimestampMixin


class ProjectArchiveStage(TimestampMixin, Base):
    __tablename__ = "project_archive_stages"
    __table_args__ = (UniqueConstraint("project_id", "stage_code", name="uq_project_stage"),)

    id: Mapped[str] = mapped_column(String(36), primary_key=True, default=lambda: str(uuid4()))
    project_id: Mapped[str] = mapped_column(ForeignKey("projects.id"), nullable=False, index=True)
    stage_code: Mapped[str] = mapped_column(String(8), nullable=False, index=True)
    status: Mapped[str] = mapped_column(String(32), nullable=False, default="draft")
    archived_by_user_id: Mapped[str | None] = mapped_column(ForeignKey("users.id"), nullable=True)
    archived_at: Mapped[datetime | None] = mapped_column(DateTime(timezone=True), nullable=True)

    project = relationship("Project")
    archived_by = relationship("User")


class StageUnlockRequest(TimestampMixin, Base):
    __tablename__ = "stage_unlock_requests"

    id: Mapped[str] = mapped_column(String(36), primary_key=True, default=lambda: str(uuid4()))
    project_id: Mapped[str] = mapped_column(ForeignKey("projects.id"), nullable=False, index=True)
    stage_code: Mapped[str] = mapped_column(String(8), nullable=False, index=True)
    requester_user_id: Mapped[str] = mapped_column(ForeignKey("users.id"), nullable=False, index=True)
    reason: Mapped[str] = mapped_column(String(500), nullable=False)
    status: Mapped[str] = mapped_column(String(32), nullable=False, default="pending")
    reviewer_user_id: Mapped[str | None] = mapped_column(ForeignKey("users.id"), nullable=True, index=True)
    reviewed_at: Mapped[datetime | None] = mapped_column(DateTime(timezone=True), nullable=True)
    review_comment: Mapped[str | None] = mapped_column(String(500), nullable=True)

    project = relationship("Project")
    requester = relationship("User", foreign_keys=[requester_user_id])
    reviewer = relationship("User", foreign_keys=[reviewer_user_id])


class StageArchiveHistory(TimestampMixin, Base):
    __tablename__ = "stage_archive_histories"

    id: Mapped[str] = mapped_column(String(36), primary_key=True, default=lambda: str(uuid4()))
    project_id: Mapped[str] = mapped_column(ForeignKey("projects.id"), nullable=False, index=True)
    stage_code: Mapped[str] = mapped_column(String(8), nullable=False, index=True)
    action: Mapped[str] = mapped_column(String(32), nullable=False)
    operator_user_id: Mapped[str | None] = mapped_column(ForeignKey("users.id"), nullable=True, index=True)
    request_id: Mapped[str | None] = mapped_column(ForeignKey("stage_unlock_requests.id"), nullable=True)
    note: Mapped[str | None] = mapped_column(String(500), nullable=True)
    file_ids: Mapped[list[str]] = mapped_column(JSON, default=list, nullable=False)

    project = relationship("Project")
    operator = relationship("User")
    request = relationship("StageUnlockRequest")
