from datetime import datetime

from pydantic import BaseModel, ConfigDict


class ProjectArchiveStageRead(BaseModel):
    stage_code: str
    status: str
    archived_by_user_id: str | None
    archived_at: datetime | None

    model_config = ConfigDict(from_attributes=True)


class StageUnlockRequestCreate(BaseModel):
    reason: str


class StageUnlockRequestRead(BaseModel):
    id: str
    project_id: str
    stage_code: str
    requester_user_id: str
    reason: str
    status: str
    reviewer_user_id: str | None
    reviewed_at: datetime | None
    review_comment: str | None
    created_at: datetime
    updated_at: datetime

    model_config = ConfigDict(from_attributes=True)


class StageUnlockReview(BaseModel):
    comment: str | None = None


class StageArchiveSnapshotRead(BaseModel):
    id: str
    project_id: str
    stage_code: str
    version: int
    created_by_user_id: str | None
    zip_storage_path: str
    file_manifest: list[dict[str, object]]
    created_at: datetime

    model_config = ConfigDict(from_attributes=True)
