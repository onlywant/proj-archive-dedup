from uuid import uuid4

from sqlalchemy import JSON, Enum, ForeignKey, Integer, String, Text
from sqlalchemy.orm import Mapped, mapped_column, relationship

from app.models.base import Base, TimestampMixin
from app.models.enums import DuplicateTaskStatus, FileParseStatus


class DuplicateTask(TimestampMixin, Base):
    __tablename__ = "duplicate_tasks"

    id: Mapped[str] = mapped_column(String(36), primary_key=True, default=lambda: str(uuid4()))
    created_by_user_id: Mapped[str] = mapped_column(ForeignKey("users.id"), nullable=False, index=True)
    source_filename: Mapped[str] = mapped_column(String(255), nullable=False)
    source_extension: Mapped[str] = mapped_column(String(16), nullable=False)
    source_mime_type: Mapped[str] = mapped_column(String(128), nullable=False)
    source_storage_path: Mapped[str] = mapped_column(String(512), nullable=False)
    source_sha256: Mapped[str | None] = mapped_column(String(64), nullable=True, index=True)
    source_page_count: Mapped[int] = mapped_column(Integer, default=0, nullable=False)
    source_page_texts: Mapped[list[str]] = mapped_column(JSON, default=list, nullable=False)
    source_text: Mapped[str] = mapped_column(Text, default="", nullable=False)
    source_parse_status: Mapped[FileParseStatus] = mapped_column(
        Enum(FileParseStatus),
        default=FileParseStatus.PENDING,
        nullable=False,
    )
    status: Mapped[DuplicateTaskStatus] = mapped_column(
        Enum(DuplicateTaskStatus),
        default=DuplicateTaskStatus.PENDING,
        nullable=False,
        index=True,
    )
    progress: Mapped[int] = mapped_column(Integer, default=0, nullable=False)
    elapsed_ms: Mapped[int | None] = mapped_column(Integer, nullable=True)
    error_message: Mapped[str | None] = mapped_column(Text, nullable=True)
    report_html_path: Mapped[str | None] = mapped_column(String(512), nullable=True)
    report_pdf_path: Mapped[str | None] = mapped_column(String(512), nullable=True)

    results = relationship("DuplicateResult", back_populates="duplicate_task", cascade="all, delete-orphan")
    creator = relationship("User")


class DuplicateResult(TimestampMixin, Base):
    __tablename__ = "duplicate_results"

    id: Mapped[str] = mapped_column(String(36), primary_key=True, default=lambda: str(uuid4()))
    duplicate_task_id: Mapped[str] = mapped_column(ForeignKey("duplicate_tasks.id"), nullable=False, index=True)
    project_id: Mapped[str] = mapped_column(ForeignKey("projects.id"), nullable=False, index=True)
    project_file_id: Mapped[str] = mapped_column(ForeignKey("project_files.id"), nullable=False, index=True)
    coarse_score: Mapped[float] = mapped_column(nullable=False)
    duplicate_rate: Mapped[float] = mapped_column(nullable=False)
    matched_segments: Mapped[list[dict[str, object]]] = mapped_column(JSON, default=list, nullable=False)
    summary_excerpt: Mapped[str] = mapped_column(Text, default="", nullable=False)

    duplicate_task = relationship("DuplicateTask", back_populates="results")
    project = relationship("Project")
    project_file = relationship("ProjectFile", back_populates="duplicate_results")
