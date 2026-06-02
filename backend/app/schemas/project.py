from datetime import datetime

from pydantic import BaseModel, ConfigDict, Field, model_validator


class ProjectFileRead(BaseModel):
    id: str
    kind: str
    filename: str
    extension: str
    mime_type: str
    size_bytes: int
    sha256: str
    page_count: int
    parse_status: str
    parse_message: str | None
    version: int
    is_current: bool
    created_at: datetime
    updated_at: datetime

    model_config = ConfigDict(from_attributes=True, use_enum_values=True)


class ProjectListItem(BaseModel):
    id: str
    project_name: str
    project_code: str
    project_type: str
    division: str
    department: str
    owner_name: str
    uploader_name: str
    uploader_contact: str
    project_status: str
    archive_status: str
    created_at: datetime
    updated_at: datetime

    model_config = ConfigDict(from_attributes=True, use_enum_values=True)


class ProjectRead(ProjectListItem):
    files: list[ProjectFileRead]


class ProjectCreate(BaseModel):
    project_name: str = Field(min_length=1, max_length=128)
    project_code: str = Field(min_length=1, max_length=128)
    project_type: str = Field(min_length=1, max_length=64)
    division: str = Field(min_length=1, max_length=128)
    department: str = Field(min_length=1, max_length=128)
    owner_name: str = Field(min_length=1, max_length=128)
    uploader_name: str = Field(min_length=1, max_length=128)
    uploader_contact: str = Field(min_length=1, max_length=128)

    @model_validator(mode="after")
    def validate_non_blank(self) -> "ProjectCreate":
        fields = [
            "project_name",
            "project_code",
            "project_type",
            "division",
            "department",
            "owner_name",
            "uploader_name",
            "uploader_contact",
        ]
        for name in fields:
            value = getattr(self, name)
            if not value or not str(value).strip():
                raise ValueError(f"{name} 不能为空")
            setattr(self, name, str(value).strip())
        return self


class ArchiveProjectResponse(BaseModel):
    project: ProjectRead
    warnings: list[str] = Field(default_factory=list)
