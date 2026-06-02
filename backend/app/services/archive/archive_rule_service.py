import json
from typing import Any

from fastapi import HTTPException, UploadFile, status

from app.core.config import get_settings
from app.services.common.file_storage import get_upload_size, sanitize_extension

VALID_STAGE_CODES = {"01", "02", "03", "04", "05"}


def _load_rules_from_file() -> list[dict[str, Any]]:
    settings = get_settings()
    path = settings.archive_rule_seed_path
    if not path.exists():
        raise HTTPException(status_code=status.HTTP_500_INTERNAL_SERVER_ERROR, detail="归档规则文件不存在。")
    try:
        payload = json.loads(path.read_text(encoding="utf-8"))
    except Exception as exc:  # noqa: BLE001
        raise HTTPException(status_code=status.HTTP_500_INTERNAL_SERVER_ERROR, detail=f"归档规则文件解析失败: {exc}") from exc
    if not isinstance(payload, list):
        raise HTTPException(status_code=status.HTTP_500_INTERNAL_SERVER_ERROR, detail="归档规则文件格式错误。")
    return payload


def list_rules() -> list[dict[str, Any]]:
    return _load_rules_from_file()


def get_rule_by_project_type(project_type: str) -> dict[str, Any] | None:
    for item in _load_rules_from_file():
        if item.get("project_type") == project_type and item.get("is_enabled", True):
            return item
    return None


def ensure_rule_exists(project_type: str) -> dict[str, Any]:
    rule = get_rule_by_project_type(project_type)
    if rule is None:
        raise HTTPException(
            status_code=status.HTTP_404_NOT_FOUND,
            detail=f"未找到已启用的归档规则: {project_type}",
        )
    return rule


def get_stage_required_kinds(rule: dict[str, Any], stage_code: str) -> list[str]:
    stage_rules = rule.get("stage_rules") or {}
    if isinstance(stage_rules, dict):
        current_stage = stage_rules.get(stage_code) or {}
        kinds = current_stage.get("required_file_kinds")
        if isinstance(kinds, list):
            return [str(x) for x in kinds]
    fallback = rule.get("required_file_kinds") or []
    return [str(x) for x in fallback]


def validate_archive_upload(
    *,
    rule: dict[str, Any],
    file_kinds: list[str],
    files: list[UploadFile],
    stage_code: str | None = None,
) -> None:
    if not file_kinds or not files:
        raise HTTPException(status_code=status.HTTP_400_BAD_REQUEST, detail="至少上传一个文件。")

    if len(file_kinds) != len(files):
        raise HTTPException(
            status_code=status.HTTP_400_BAD_REQUEST,
            detail="file_kinds 数量必须与 files 数量一致。",
        )

    stage_rules = rule.get("stage_rules") or {}
    current_stage = stage_rules.get(stage_code or "", {}) if isinstance(stage_rules, dict) else {}
    required_kinds = current_stage.get("required_file_kinds") or rule.get("required_file_kinds") or []
    optional_kinds = current_stage.get("optional_file_kinds") or rule.get("optional_file_kinds") or []
    allowed_kinds = set(required_kinds) | set(optional_kinds)
    disallowed_kinds = [kind for kind in file_kinds if kind not in allowed_kinds]
    if disallowed_kinds:
        raise HTTPException(
            status_code=status.HTTP_400_BAD_REQUEST,
            detail=f"存在未配置文件类别: {', '.join(sorted(set(disallowed_kinds)))}",
        )

    allowed_extensions = {str(item).lower() for item in (rule.get("allowed_extensions") or [])}
    max_size_mb = int(rule.get("max_file_size_mb", 50))
    max_size = max_size_mb * 1024 * 1024
    for upload in files:
        extension = sanitize_extension(upload.filename or "")
        if extension not in allowed_extensions:
            raise HTTPException(
                status_code=status.HTTP_400_BAD_REQUEST,
                detail=f"{upload.filename} 文件类型不在允许范围内。",
            )
        if get_upload_size(upload) > max_size:
            raise HTTPException(
                status_code=status.HTTP_400_BAD_REQUEST,
                detail=f"{upload.filename} 超过大小限制 {max_size_mb}MB。",
            )
