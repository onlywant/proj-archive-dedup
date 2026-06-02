from sqlalchemy import JSON, Boolean, Integer, String
from sqlalchemy.orm import Mapped, mapped_column

from app.models.base import Base, TimestampMixin


class ArchiveRule(TimestampMixin, Base):
    __tablename__ = "archive_rules"

    id: Mapped[int] = mapped_column(primary_key=True, autoincrement=True)
    project_type: Mapped[str] = mapped_column(String(64), unique=True, nullable=False, index=True)
    required_file_kinds: Mapped[list[str]] = mapped_column(JSON, default=list, nullable=False)
    optional_file_kinds: Mapped[list[str]] = mapped_column(JSON, default=list, nullable=False)
    stage_rules: Mapped[dict] = mapped_column(JSON, default=dict, nullable=False)
    allowed_extensions: Mapped[list[str]] = mapped_column(JSON, default=list, nullable=False)
    max_file_size_mb: Mapped[int] = mapped_column(Integer, default=50, nullable=False)
    is_enabled: Mapped[bool] = mapped_column(Boolean, default=True, nullable=False)
