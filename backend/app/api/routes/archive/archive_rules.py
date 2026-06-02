from fastapi import APIRouter, HTTPException, status

from app.schemas.archive_rule import ArchiveRuleRead
from app.services.archive.archive_rule_service import list_rules


router = APIRouter(prefix="/archive-rules", tags=["archive-rules"])


@router.get("", response_model=list[ArchiveRuleRead])
def list_archive_rules() -> list[ArchiveRuleRead]:
    return [ArchiveRuleRead(**item, id=index + 1) for index, item in enumerate(list_rules())]


@router.post("")
def create_archive_rule_disabled() -> None:
    raise HTTPException(status_code=status.HTTP_405_METHOD_NOT_ALLOWED, detail="规则改为文件驱动，请修改 config/archive_rules.json。")


@router.put("/{rule_id}")
def update_archive_rule_disabled(rule_id: int) -> None:  # noqa: ARG001
    raise HTTPException(status_code=status.HTTP_405_METHOD_NOT_ALLOWED, detail="规则改为文件驱动，请修改 config/archive_rules.json。")
