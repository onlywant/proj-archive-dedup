from datetime import datetime

from pydantic import BaseModel, ConfigDict


class AuditLogRead(BaseModel):
    id: str
    actor_user_id: str | None
    action: str
    target_type: str
    target_id: str
    detail: dict[str, object]
    created_at: datetime

    model_config = ConfigDict(from_attributes=True, use_enum_values=True)

