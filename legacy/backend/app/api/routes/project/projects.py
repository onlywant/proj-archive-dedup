from datetime import datetime, timezone
from pathlib import Path
from typing import Annotated
from uuid import uuid4
import zipfile

from fastapi import APIRouter, Depends, File, Form, HTTPException, UploadFile, status
from fastapi.responses import FileResponse
from sqlalchemy import or_, select
from sqlalchemy.orm import Session, selectinload

from app.api.deps import get_current_user
from app.core.database import get_db
from app.models.archive_snapshot import StageArchiveSnapshot
from app.models.enums import AuditTargetType, FileParseStatus
from app.models.archive_stage import ProjectArchiveStage, StageArchiveHistory, StageUnlockRequest
from app.models.project import Project, ProjectFile
from app.models.user import User
from app.schemas.archive_stage import (
    StageArchiveSnapshotRead,
    ProjectArchiveStageRead,
    StageUnlockRequestCreate,
    StageUnlockRequestRead,
    StageUnlockReview,
)
from app.schemas.project import ArchiveProjectResponse, ProjectCreate, ProjectListItem, ProjectRead
from app.services.archive.archive_rule_service import VALID_STAGE_CODES, ensure_rule_exists, get_stage_required_kinds, validate_archive_upload
from app.services.common.audit_service import append_audit_log
from app.services.common.document_parser import (
    DocumentParseError,
    DocumentRequiresOcrError,
    UnsupportedLegacyWordError,
    parse_document,
)
from app.services.common.file_storage import remove_data_path, resolve_data_path, save_upload
from app.services.auth.auth_service import is_admin
from app.core.config import get_settings


router = APIRouter(prefix="/projects", tags=["projects"])


def _is_related_project(project: Project, user: User) -> bool:
    if is_admin(user):
        return True
    if project.uploader_user_id == user.id or project.owner_user_id == user.id:
        return True
    keys = {user.username, user.display_name}
    return (project.uploader_name in keys) or (project.owner_name in keys)


def _get_or_create_stage(db: Session, project_id: str, stage_code: str) -> ProjectArchiveStage:
    stage = db.scalar(
        select(ProjectArchiveStage).where(
            ProjectArchiveStage.project_id == project_id,
            ProjectArchiveStage.stage_code == stage_code,
        )
    )
    if stage is None:
        stage = ProjectArchiveStage(project_id=project_id, stage_code=stage_code, status="draft")
        db.add(stage)
        db.flush()
    return stage


def _create_stage_snapshot(
    db: Session,
    *,
    project_id: str,
    stage_code: str,
    operator_user_id: str | None,
    files: list[ProjectFile],
) -> StageArchiveSnapshot:
    settings = get_settings()
    task_dir = settings.report_dir / f"archive-snapshots/{project_id}/{stage_code}"
    task_dir.mkdir(parents=True, exist_ok=True)
    latest = db.scalar(
        select(StageArchiveSnapshot)
        .where(StageArchiveSnapshot.project_id == project_id, StageArchiveSnapshot.stage_code == stage_code)
        .order_by(StageArchiveSnapshot.version.desc())
    )
    version = (latest.version + 1) if latest else 1
    zip_name = f"snapshot-v{version}-{uuid4()}.zip"
    zip_path = task_dir / zip_name
    manifest: list[dict[str, object]] = []
    with zipfile.ZipFile(zip_path, "w", compression=zipfile.ZIP_DEFLATED) as zf:
        for item in files:
            source_path = resolve_data_path(item.storage_path)
            if not source_path.exists():
                continue
            arcname = f"{item.kind}/v{item.version}_{Path(item.filename).name}"
            zf.write(source_path, arcname=arcname)
            manifest.append(
                {
                    "file_id": item.id,
                    "kind": item.kind,
                    "filename": item.filename,
                    "version": item.version,
                    "sha256": item.sha256,
                    "size_bytes": item.size_bytes,
                }
            )
    relative_path = str(zip_path.relative_to(settings.data_dir))
    snapshot = StageArchiveSnapshot(
        project_id=project_id,
        stage_code=stage_code,
        version=version,
        created_by_user_id=operator_user_id,
        zip_storage_path=relative_path,
        file_manifest=manifest,
    )
    db.add(snapshot)
    db.flush()
    return snapshot


@router.get("", response_model=list[ProjectListItem])
def list_projects(
    db: Annotated[Session, Depends(get_db)],
    current_user: Annotated[User, Depends(get_current_user)],
) -> list[Project]:
    statement = select(Project).order_by(Project.updated_at.desc())
    if not is_admin(current_user):
        statement = statement.where(
            or_(
                Project.uploader_name == current_user.username,
                Project.uploader_name == current_user.display_name,
                Project.owner_name == current_user.username,
                Project.owner_name == current_user.display_name,
            )
        )
    return list(db.scalars(statement))


@router.get("/{project_id}", response_model=ProjectRead)
def get_project(
    project_id: str,
    db: Annotated[Session, Depends(get_db)],
    current_user: Annotated[User, Depends(get_current_user)],
) -> Project:
    project = db.scalar(select(Project).where(Project.id == project_id).options(selectinload(Project.files)))
    if project is None:
        raise HTTPException(status_code=status.HTTP_404_NOT_FOUND, detail="项目不存在。")
    if not _is_related_project(project, current_user):
        raise HTTPException(status_code=status.HTTP_403_FORBIDDEN, detail="无权访问该项目。")
    return project


@router.get("/{project_id}/files/{file_id}/download")
def download_project_file(
    project_id: str,
    file_id: str,
    db: Annotated[Session, Depends(get_db)],
    current_user: Annotated[User, Depends(get_current_user)],
) -> FileResponse:
    project = db.get(Project, project_id)
    if project is None:
        raise HTTPException(status_code=status.HTTP_404_NOT_FOUND, detail="项目不存在。")
    if not _is_related_project(project, current_user):
        raise HTTPException(status_code=status.HTTP_403_FORBIDDEN, detail="无权下载该项目文件。")

    project_file = db.scalar(
        select(ProjectFile).where(
            ProjectFile.id == file_id,
            ProjectFile.project_id == project_id,
        )
    )
    if project_file is None:
        raise HTTPException(status_code=status.HTTP_404_NOT_FOUND, detail="项目文件不存在。")

    file_path = resolve_data_path(project_file.storage_path)
    if not file_path.exists():
        raise HTTPException(status_code=status.HTTP_404_NOT_FOUND, detail="文件不存在。")

    return FileResponse(path=file_path, filename=project_file.filename, media_type=project_file.mime_type)


@router.post("", response_model=ProjectRead, status_code=status.HTTP_201_CREATED)
def create_project(
    payload: ProjectCreate,
    db: Annotated[Session, Depends(get_db)],
    current_user: Annotated[User, Depends(get_current_user)],
) -> Project:
    ensure_rule_exists(payload.project_type)
    existing = db.scalar(select(Project).where(Project.project_code == payload.project_code))
    if existing is not None:
        raise HTTPException(status_code=status.HTTP_409_CONFLICT, detail="项目编号已存在。")

    project_payload = payload.model_dump()
    if not is_admin(current_user):
        project_payload["uploader_name"] = current_user.username
        project_payload["uploader_user_id"] = current_user.id
    if project_payload.get("owner_name") in {current_user.username, current_user.display_name}:
        project_payload["owner_user_id"] = current_user.id
    project = Project(**project_payload)
    db.add(project)
    db.flush()
    append_audit_log(
        db,
        actor=current_user,
        action="project.created",
        target_type=AuditTargetType.PROJECT,
        target_id=project.id,
        detail={"project_code": project.project_code, "project_type": project.project_type},
    )
    project_id = project.id
    db.commit()
    db.expunge_all()
    project = db.scalar(select(Project).where(Project.id == project_id).options(selectinload(Project.files)))
    assert project is not None
    return project


@router.post("/archive", response_model=ArchiveProjectResponse, status_code=status.HTTP_201_CREATED)
def archive_project(
    db: Annotated[Session, Depends(get_db)],
    current_user: Annotated[User, Depends(get_current_user)],
    project_name: Annotated[str, Form()],
    project_code: Annotated[str, Form()],
    project_type: Annotated[str, Form()],
    division: Annotated[str, Form()],
    department: Annotated[str, Form()],
    owner_name: Annotated[str, Form()],
    uploader_name: Annotated[str, Form()],
    uploader_contact: Annotated[str, Form()],
    file_kinds: Annotated[list[str], Form()],
    files: Annotated[list[UploadFile], File()],
    stage_code: Annotated[str, Form()],
) -> ArchiveProjectResponse:
    if stage_code not in VALID_STAGE_CODES:
        raise HTTPException(status_code=status.HTTP_400_BAD_REQUEST, detail=f"非法阶段编码: {stage_code}")

    required_text_fields = {
        "project_name": project_name,
        "project_code": project_code,
        "project_type": project_type,
        "division": division,
        "department": department,
        "owner_name": owner_name,
        "uploader_name": uploader_name,
        "uploader_contact": uploader_contact,
    }
    for field_name, raw_value in required_text_fields.items():
        if not str(raw_value or "").strip():
            raise HTTPException(status_code=status.HTTP_422_UNPROCESSABLE_ENTITY, detail=f"{field_name} 不能为空。")

    project_name = project_name.strip()
    project_code = project_code.strip()
    project_type = project_type.strip()
    division = division.strip()
    department = department.strip()
    owner_name = owner_name.strip()
    uploader_name = uploader_name.strip()
    uploader_contact = uploader_contact.strip()

    rule = ensure_rule_exists(project_type)
    validate_archive_upload(rule=rule, file_kinds=file_kinds, files=files, stage_code=stage_code)

    effective_uploader_name = uploader_name
    if not is_admin(current_user):
        effective_uploader_name = current_user.username

    project = db.scalar(select(Project).where(Project.project_code == project_code).options(selectinload(Project.files)))
    created = False
    if project is None:
        project = Project(
            project_name=project_name,
            project_code=project_code,
            project_type=project_type,
            division=division,
            department=department,
            owner_name=owner_name,
            owner_user_id=current_user.id if owner_name in {current_user.username, current_user.display_name} else None,
            uploader_name=effective_uploader_name,
            uploader_user_id=current_user.id,
            uploader_contact=uploader_contact,
        )
        db.add(project)
        db.flush()
        created = True
    else:
        if not _is_related_project(project, current_user):
            raise HTTPException(status_code=status.HTTP_403_FORBIDDEN, detail="无权归档他人项目。")
        project.project_name = project_name
        project.project_type = project_type
        project.division = division
        project.department = department
        project.owner_name = owner_name
        if owner_name in {current_user.username, current_user.display_name}:
            project.owner_user_id = current_user.id
        project.uploader_name = effective_uploader_name
        project.uploader_user_id = current_user.id if not is_admin(current_user) else project.uploader_user_id
        project.uploader_contact = uploader_contact
        db.flush()

    stage = _get_or_create_stage(db, project.id, stage_code)
    if stage.status == "archived":
        raise HTTPException(status_code=status.HTTP_409_CONFLICT, detail="该阶段已归档，需申请解锁后修改。")

    required_set = set(get_stage_required_kinds(rule, stage_code))
    existing_required = {
        item.kind.split(":", 1)[1]
        for item in project.files
        if item.is_current and item.kind.startswith(f"{stage_code}:")
    }
    provided_set = set(file_kinds) | existing_required
    missing = sorted(required_set - provided_set)
    if missing:
        raise HTTPException(status_code=status.HTTP_400_BAD_REQUEST, detail=f"缺少当前阶段必传文件: {', '.join(missing)}")

    warnings: list[str] = []
    created_file_ids: list[str] = []
    existing_files = list(project.files)
    for file_kind, upload in zip(file_kinds, files, strict=True):
        stored_kind = f"{stage_code}:{file_kind}"
        stored = save_upload(upload, namespace=f"projects/{project.id}")
        current_file = max(
            [item for item in existing_files if item.kind == stored_kind and item.is_current],
            key=lambda item: item.version,
            default=None,
        )
        if current_file is not None and current_file.sha256 == stored.sha256:
            remove_data_path(stored.relative_path)
            warnings.append(f"{file_kind}: 检测为重复内容，已沿用当前版本。")
            continue

        version = (current_file.version + 1) if current_file is not None else 1
        if current_file is not None:
            current_file.is_current = False

        parse_status = FileParseStatus.PENDING
        parse_message = None
        parsed_text = ""
        page_count = 0
        page_texts: list[str] = []
        indexed_at = None
        try:
            parsed = parse_document(resolve_data_path(stored.relative_path), stored.extension)
            parse_status = FileParseStatus.SUCCESS
            parsed_text = parsed.text
            page_count = parsed.page_count
            page_texts = parsed.page_texts
            indexed_at = datetime.now(timezone.utc)
        except DocumentRequiresOcrError as exc:
            parse_status = FileParseStatus.REQUIRES_OCR
            parse_message = str(exc)
            warnings.append(f"{stored.filename}: {exc}")
        except (UnsupportedLegacyWordError, DocumentParseError) as exc:
            parse_status = FileParseStatus.FAILED
            parse_message = str(exc)
            warnings.append(f"{stored.filename}: {exc}")

        project_file = ProjectFile(
            kind=stored_kind,
            filename=stored.filename,
            extension=stored.extension,
            mime_type=stored.mime_type,
            size_bytes=stored.size_bytes,
            sha256=stored.sha256,
            storage_path=stored.relative_path,
            page_count=page_count,
            page_texts=page_texts,
            parsed_text=parsed_text,
            parse_status=parse_status,
            parse_message=parse_message,
            version=version,
            is_current=True,
            indexed_at=indexed_at,
        )
        project.files.append(project_file)
        db.flush()
        created_file_ids.append(project_file.id)
        existing_files.append(project_file)

    if not created_file_ids:
        raise HTTPException(status_code=status.HTTP_409_CONFLICT, detail="本次未检测到文件内容变更，无需重新归档。")

    append_audit_log(
        db,
        actor=current_user,
        action="project.archived" if created else "project.updated",
        target_type=AuditTargetType.PROJECT,
        target_id=project.id,
        detail={
            "project_code": project.project_code,
            "project_type": project.project_type,
            "file_ids": created_file_ids,
            "warnings": warnings,
        },
    )
    project_id = project.id
    stage = _get_or_create_stage(db, project_id, stage_code)
    stage.status = "archived"
    stage.archived_by_user_id = current_user.id
    stage.archived_at = datetime.now(timezone.utc)
    stage_files = [
        item
        for item in existing_files
        if item.is_current and item.kind.startswith(f"{stage_code}:")
    ]
    snapshot = _create_stage_snapshot(
        db,
        project_id=project_id,
        stage_code=stage_code,
        operator_user_id=current_user.id,
        files=stage_files,
    )
    db.add(
        StageArchiveHistory(
            project_id=project_id,
            stage_code=stage_code,
            action="archived",
            operator_user_id=current_user.id,
            note=f"snapshot={snapshot.version}",
            file_ids=created_file_ids,
        )
    )
    db.commit()
    db.expunge_all()
    project = db.scalar(select(Project).where(Project.id == project_id).options(selectinload(Project.files)))
    assert project is not None
    return ArchiveProjectResponse(project=project, warnings=warnings)


@router.get("/{project_id}/stages", response_model=list[ProjectArchiveStageRead])
def list_project_stages(
    project_id: str,
    db: Annotated[Session, Depends(get_db)],
    current_user: Annotated[User, Depends(get_current_user)],
) -> list[ProjectArchiveStage]:
    project = db.get(Project, project_id)
    if project is None:
        raise HTTPException(status_code=status.HTTP_404_NOT_FOUND, detail="项目不存在。")
    if not _is_related_project(project, current_user):
        raise HTTPException(status_code=status.HTTP_403_FORBIDDEN, detail="无权访问该项目。")
    return list(
        db.scalars(
            select(ProjectArchiveStage)
            .where(ProjectArchiveStage.project_id == project_id)
            .order_by(ProjectArchiveStage.stage_code.asc())
        )
    )


@router.post("/{project_id}/stages/{stage_code}/unlock-requests", response_model=StageUnlockRequestRead, status_code=status.HTTP_201_CREATED)
def create_stage_unlock_request(
    project_id: str,
    stage_code: str,
    payload: StageUnlockRequestCreate,
    db: Annotated[Session, Depends(get_db)],
    current_user: Annotated[User, Depends(get_current_user)],
) -> StageUnlockRequest:
    if is_admin(current_user):
        raise HTTPException(status_code=status.HTTP_400_BAD_REQUEST, detail="管理员无需提交解锁申请。")
    project = db.get(Project, project_id)
    if project is None:
        raise HTTPException(status_code=status.HTTP_404_NOT_FOUND, detail="项目不存在。")
    if not _is_related_project(project, current_user):
        raise HTTPException(status_code=status.HTTP_403_FORBIDDEN, detail="无权申请该项目阶段解锁。")
    stage = _get_or_create_stage(db, project_id, stage_code)
    if stage.status != "archived":
        raise HTTPException(status_code=status.HTTP_400_BAD_REQUEST, detail="该阶段未归档，无需申请解锁。")
    pending = db.scalar(
        select(StageUnlockRequest).where(
            StageUnlockRequest.project_id == project_id,
            StageUnlockRequest.stage_code == stage_code,
            StageUnlockRequest.status == "pending",
        )
    )
    if pending is not None:
        raise HTTPException(status_code=status.HTTP_409_CONFLICT, detail="已存在待审批申请。")
    req = StageUnlockRequest(
        project_id=project_id,
        stage_code=stage_code,
        requester_user_id=current_user.id,
        reason=payload.reason.strip(),
        status="pending",
    )
    db.add(req)
    db.flush()
    append_audit_log(
        db,
        actor=current_user,
        action="stage_unlock.requested",
        target_type=AuditTargetType.PROJECT,
        target_id=project_id,
        detail={"stage_code": stage_code, "request_id": req.id},
    )
    db.commit()
    db.refresh(req)
    return req


@router.get("/admin/stage-unlock-requests", response_model=list[StageUnlockRequestRead])
def list_stage_unlock_requests(
    db: Annotated[Session, Depends(get_db)],
    current_user: Annotated[User, Depends(get_current_user)],
) -> list[StageUnlockRequest]:
    if not is_admin(current_user):
        raise HTTPException(status_code=status.HTTP_403_FORBIDDEN, detail="仅管理员可查看审批列表。")
    return list(db.scalars(select(StageUnlockRequest).order_by(StageUnlockRequest.created_at.desc())))


@router.post("/admin/stage-unlock-requests/{request_id}/approve", response_model=StageUnlockRequestRead)
def approve_stage_unlock_request(
    request_id: str,
    payload: StageUnlockReview,
    db: Annotated[Session, Depends(get_db)],
    current_user: Annotated[User, Depends(get_current_user)],
) -> StageUnlockRequest:
    if not is_admin(current_user):
        raise HTTPException(status_code=status.HTTP_403_FORBIDDEN, detail="仅管理员可审批。")
    req = db.get(StageUnlockRequest, request_id)
    if req is None:
        raise HTTPException(status_code=status.HTTP_404_NOT_FOUND, detail="申请不存在。")
    if req.status != "pending":
        raise HTTPException(status_code=status.HTTP_400_BAD_REQUEST, detail="该申请已处理。")
    stage = _get_or_create_stage(db, req.project_id, req.stage_code)
    stage.status = "draft"
    stage.archived_by_user_id = None
    stage.archived_at = None
    req.status = "approved"
    req.reviewer_user_id = current_user.id
    req.reviewed_at = datetime.now(timezone.utc)
    req.review_comment = payload.comment
    db.add(
        StageArchiveHistory(
            project_id=req.project_id,
            stage_code=req.stage_code,
            action="unlocked",
            operator_user_id=current_user.id,
            request_id=req.id,
            note=payload.comment,
            file_ids=[],
        )
    )
    append_audit_log(
        db,
        actor=current_user,
        action="stage_unlock.approved",
        target_type=AuditTargetType.PROJECT,
        target_id=req.project_id,
        detail={"stage_code": req.stage_code, "request_id": req.id},
    )
    db.commit()
    db.refresh(req)
    return req


@router.post("/admin/stage-unlock-requests/{request_id}/reject", response_model=StageUnlockRequestRead)
def reject_stage_unlock_request(
    request_id: str,
    payload: StageUnlockReview,
    db: Annotated[Session, Depends(get_db)],
    current_user: Annotated[User, Depends(get_current_user)],
) -> StageUnlockRequest:
    if not is_admin(current_user):
        raise HTTPException(status_code=status.HTTP_403_FORBIDDEN, detail="仅管理员可审批。")
    req = db.get(StageUnlockRequest, request_id)
    if req is None:
        raise HTTPException(status_code=status.HTTP_404_NOT_FOUND, detail="申请不存在。")
    if req.status != "pending":
        raise HTTPException(status_code=status.HTTP_400_BAD_REQUEST, detail="该申请已处理。")
    req.status = "rejected"
    req.reviewer_user_id = current_user.id
    req.reviewed_at = datetime.now(timezone.utc)
    req.review_comment = payload.comment
    append_audit_log(
        db,
        actor=current_user,
        action="stage_unlock.rejected",
        target_type=AuditTargetType.PROJECT,
        target_id=req.project_id,
        detail={"stage_code": req.stage_code, "request_id": req.id},
    )
    db.commit()
    db.refresh(req)
    return req


@router.post("/{project_id}/stages/{stage_code}/unlock", response_model=ProjectArchiveStageRead)
def admin_unlock_stage_direct(
    project_id: str,
    stage_code: str,
    db: Annotated[Session, Depends(get_db)],
    current_user: Annotated[User, Depends(get_current_user)],
) -> ProjectArchiveStage:
    if not is_admin(current_user):
        raise HTTPException(status_code=status.HTTP_403_FORBIDDEN, detail="仅管理员可直接解锁阶段。")
    project = db.get(Project, project_id)
    if project is None:
        raise HTTPException(status_code=status.HTTP_404_NOT_FOUND, detail="项目不存在。")
    stage = _get_or_create_stage(db, project_id, stage_code)
    stage.status = "draft"
    stage.archived_by_user_id = None
    stage.archived_at = None
    db.add(
        StageArchiveHistory(
            project_id=project_id,
            stage_code=stage_code,
            action="admin_unlocked",
            operator_user_id=current_user.id,
            note="管理员直接解锁已归档阶段",
            file_ids=[],
        )
    )
    append_audit_log(
        db,
        actor=current_user,
        action="stage_unlock.admin_direct",
        target_type=AuditTargetType.PROJECT,
        target_id=project_id,
        detail={"stage_code": stage_code},
    )
    db.commit()
    db.refresh(stage)
    return stage


@router.get("/{project_id}/stages/{stage_code}/snapshots", response_model=list[StageArchiveSnapshotRead])
def list_stage_snapshots(
    project_id: str,
    stage_code: str,
    db: Annotated[Session, Depends(get_db)],
    current_user: Annotated[User, Depends(get_current_user)],
) -> list[StageArchiveSnapshot]:
    project = db.get(Project, project_id)
    if project is None:
        raise HTTPException(status_code=status.HTTP_404_NOT_FOUND, detail="项目不存在。")
    if not _is_related_project(project, current_user):
        raise HTTPException(status_code=status.HTTP_403_FORBIDDEN, detail="无权访问该项目。")
    return list(
        db.scalars(
            select(StageArchiveSnapshot)
            .where(StageArchiveSnapshot.project_id == project_id, StageArchiveSnapshot.stage_code == stage_code)
            .order_by(StageArchiveSnapshot.version.desc())
        )
    )


@router.get("/{project_id}/stages/{stage_code}/snapshots/{snapshot_id}/download")
def download_stage_snapshot(
    project_id: str,
    stage_code: str,
    snapshot_id: str,
    db: Annotated[Session, Depends(get_db)],
    current_user: Annotated[User, Depends(get_current_user)],
) -> FileResponse:
    project = db.get(Project, project_id)
    if project is None:
        raise HTTPException(status_code=status.HTTP_404_NOT_FOUND, detail="项目不存在。")
    if not _is_related_project(project, current_user):
        raise HTTPException(status_code=status.HTTP_403_FORBIDDEN, detail="无权下载该项目快照。")
    snapshot = db.scalar(
        select(StageArchiveSnapshot).where(
            StageArchiveSnapshot.id == snapshot_id,
            StageArchiveSnapshot.project_id == project_id,
            StageArchiveSnapshot.stage_code == stage_code,
        )
    )
    if snapshot is None:
        raise HTTPException(status_code=status.HTTP_404_NOT_FOUND, detail="快照不存在。")
    file_path = resolve_data_path(snapshot.zip_storage_path)
    if not file_path.exists():
        raise HTTPException(status_code=status.HTTP_404_NOT_FOUND, detail="快照文件不存在。")
    return FileResponse(path=file_path, filename=file_path.name, media_type="application/zip")
