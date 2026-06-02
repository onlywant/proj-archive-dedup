from uuid import uuid4

from sqlalchemy import JSON, ForeignKey, Integer, String, UniqueConstraint
from sqlalchemy.orm import Mapped, mapped_column, relationship

from app.models.base import Base, TimestampMixin


class StageArchiveSnapshot(TimestampMixin, Base):
    __tablename__ = "stage_archive_snapshots"
    __table_args__ = (UniqueConstraint("project_id", "stage_code", "version", name="uq_stage_snapshot_version"),)

    id: Mapped[str] = mapped_column(String(36), primary_key=True, default=lambda: str(uuid4()))
    project_id: Mapped[str] = mapped_column(ForeignKey("projects.id"), nullable=False, index=True)
    stage_code: Mapped[str] = mapped_column(String(8), nullable=False, index=True)
    version: Mapped[int] = mapped_column(Integer, nullable=False, default=1)
    created_by_user_id: Mapped[str | None] = mapped_column(ForeignKey("users.id"), nullable=True, index=True)
    zip_storage_path: Mapped[str] = mapped_column(String(512), nullable=False)
    file_manifest: Mapped[list[dict[str, object]]] = mapped_column(JSON, default=list, nullable=False)

    project = relationship("Project")
    created_by = relationship("User")
