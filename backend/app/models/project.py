from datetime import datetime
from uuid import uuid4

from sqlalchemy import JSON, DateTime, Enum, ForeignKey, Integer, String, Text
from sqlalchemy.orm import Mapped, mapped_column, relationship

from app.models.base import Base, TimestampMixin
from app.models.enums import ArchiveStatus, FileParseStatus, ProjectStatus


class Project(TimestampMixin, Base):
    __tablename__ = "projects"

    id: Mapped[str] = mapped_column(String(36), primary_key=True, default=lambda: str(uuid4()))
    project_name: Mapped[str] = mapped_column(String(255), nullable=False, index=True)
    project_code: Mapped[str] = mapped_column(String(128), unique=True, nullable=False, index=True)
    project_type: Mapped[str] = mapped_column(String(64), nullable=False, index=True)
    division: Mapped[str] = mapped_column(String(128), nullable=False)
    department: Mapped[str] = mapped_column(String(128), nullable=False)
    owner_name: Mapped[str] = mapped_column(String(128), nullable=False)
    owner_user_id: Mapped[str | None] = mapped_column(ForeignKey("users.id"), nullable=True, index=True)
    uploader_name: Mapped[str] = mapped_column(String(128), nullable=False)
    uploader_user_id: Mapped[str | None] = mapped_column(ForeignKey("users.id"), nullable=True, index=True)
    uploader_contact: Mapped[str] = mapped_column(String(128), nullable=False)
    project_status: Mapped[ProjectStatus] = mapped_column(
        Enum(ProjectStatus),
        default=ProjectStatus.ACTIVE,
        nullable=False,
    )
    archive_status: Mapped[ArchiveStatus] = mapped_column(
        Enum(ArchiveStatus),
        default=ArchiveStatus.ARCHIVED,
        nullable=False,
    )

    files = relationship("ProjectFile", back_populates="project", cascade="all, delete-orphan")
    owner_user = relationship("User", foreign_keys=[owner_user_id])
    uploader_user = relationship("User", foreign_keys=[uploader_user_id])


class ProjectFile(TimestampMixin, Base):
    __tablename__ = "project_files"

    id: Mapped[str] = mapped_column(String(36), primary_key=True, default=lambda: str(uuid4()))
    project_id: Mapped[str] = mapped_column(ForeignKey("projects.id"), nullable=False, index=True)
    kind: Mapped[str] = mapped_column(String(64), nullable=False, index=True)
    filename: Mapped[str] = mapped_column(String(255), nullable=False)
    extension: Mapped[str] = mapped_column(String(16), nullable=False)
    mime_type: Mapped[str] = mapped_column(String(128), nullable=False)
    size_bytes: Mapped[int] = mapped_column(Integer, nullable=False)
    sha256: Mapped[str] = mapped_column(String(64), nullable=False, index=True)
    storage_path: Mapped[str] = mapped_column(String(512), nullable=False)
    page_count: Mapped[int] = mapped_column(Integer, default=0, nullable=False)
    page_texts: Mapped[list[str]] = mapped_column(JSON, default=list, nullable=False)
    parsed_text: Mapped[str] = mapped_column(Text, default="", nullable=False)
    parse_status: Mapped[FileParseStatus] = mapped_column(
        Enum(FileParseStatus),
        default=FileParseStatus.PENDING,
        nullable=False,
    )
    parse_message: Mapped[str | None] = mapped_column(Text, nullable=True)
    version: Mapped[int] = mapped_column(Integer, default=1, nullable=False)
    is_current: Mapped[bool] = mapped_column(default=True, nullable=False)
    indexed_at: Mapped[datetime | None] = mapped_column(DateTime(timezone=True), nullable=True)

    project = relationship("Project", back_populates="files")
    duplicate_results = relationship("DuplicateResult", back_populates="project_file")
