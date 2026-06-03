from datetime import datetime

from pydantic import BaseModel, ConfigDict


class ArchiveRuleBase(BaseModel):
    project_type: str
    required_file_kinds: list[str]
    optional_file_kinds: list[str] = []
    stage_rules: dict[str, dict[str, list[str]]] = {}
    allowed_extensions: list[str]
    max_file_size_mb: int = 50
    is_enabled: bool = True


class ArchiveRuleCreate(ArchiveRuleBase):
    pass


class ArchiveRuleUpdate(BaseModel):
    required_file_kinds: list[str] | None = None
    optional_file_kinds: list[str] | None = None
    stage_rules: dict[str, dict[str, list[str]]] | None = None
    allowed_extensions: list[str] | None = None
    max_file_size_mb: int | None = None
    is_enabled: bool | None = None


class ArchiveRuleRead(ArchiveRuleBase):
    id: int
    created_at: datetime | None = None
    updated_at: datetime | None = None

    model_config = ConfigDict(from_attributes=True)
