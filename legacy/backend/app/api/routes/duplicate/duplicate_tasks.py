from typing import Annotated, Literal

from fastapi import APIRouter, Depends, File, HTTPException, Query, UploadFile, status
from fastapi.responses import FileResponse
from sqlalchemy import select
from sqlalchemy.orm import Session, selectinload

from app.api.deps import get_current_user
from app.core.database import get_db
from app.models.duplicate_task import DuplicateTask
from app.models.enums import AuditTargetType
from app.models.user import User
from app.schemas.duplicate_task import DuplicateTaskCreateResponse, DuplicateTaskListItem, DuplicateTaskRead
from app.services.common.audit_service import append_audit_log
from app.services.auth.auth_service import is_admin
from app.services.duplicate.duplicate_worker import enqueue_duplicate_task
from app.services.common.file_storage import resolve_data_path, save_upload, sanitize_extension


router = APIRouter(prefix="/duplicate-tasks", tags=["duplicate-tasks"])


def _ensure_task_permission(task: DuplicateTask, current_user: User) -> None:
    if is_admin(current_user):
        return
    if task.created_by_user_id != current_user.id:
        raise HTTPException(status_code=status.HTTP_403_FORBIDDEN, detail="无权访问他人的查重任务。")


@router.get("", response_model=list[DuplicateTaskListItem])
def list_duplicate_tasks(
    db: Annotated[Session, Depends(get_db)],
    current_user: Annotated[User, Depends(get_current_user)],
) -> list[DuplicateTask]:
    statement = select(DuplicateTask).order_by(DuplicateTask.created_at.desc())
    if not is_admin(current_user):
        statement = statement.where(DuplicateTask.created_by_user_id == current_user.id)
    return list(db.scalars(statement.limit(200)))


@router.post("", response_model=DuplicateTaskCreateResponse, status_code=status.HTTP_202_ACCEPTED)
def create_duplicate_task(
    db: Annotated[Session, Depends(get_db)],
    current_user: Annotated[User, Depends(get_current_user)],
    file: Annotated[UploadFile, File()],
) -> DuplicateTaskCreateResponse:
    extension = sanitize_extension(file.filename or "")
    if extension not in {".pdf", ".doc", ".docx"}:
        raise HTTPException(status_code=status.HTTP_400_BAD_REQUEST, detail="查重仅支持 PDF/Word 文件。")

    stored = save_upload(file, namespace=f"duplicate-tasks/{current_user.id}")
    task = DuplicateTask(
        created_by_user_id=current_user.id,
        source_filename=stored.filename,
        source_extension=stored.extension,
        source_mime_type=stored.mime_type,
        source_storage_path=stored.relative_path,
        source_sha256=stored.sha256,
    )
    db.add(task)
    db.flush()
    append_audit_log(
        db,
        actor=current_user,
        action="duplicate_task.created",
        target_type=AuditTargetType.DUPLICATE_TASK,
        target_id=task.id,
        detail={"source_filename": task.source_filename, "source_sha256": task.source_sha256},
    )
    task_id = task.id
    db.commit()
    task = db.scalar(
        select(DuplicateTask)
        .where(DuplicateTask.id == task_id)
        .options(selectinload(DuplicateTask.results))
    )
    assert task is not None
    enqueue_duplicate_task(task.id)
    return DuplicateTaskCreateResponse(task=task)


@router.get("/{task_id}", response_model=DuplicateTaskRead)
def get_duplicate_task(
    task_id: str,
    db: Annotated[Session, Depends(get_db)],
    current_user: Annotated[User, Depends(get_current_user)],
) -> DuplicateTask:
    task = db.scalar(
        select(DuplicateTask)
        .where(DuplicateTask.id == task_id)
        .options(selectinload(DuplicateTask.results))
    )
    if task is None:
        raise HTTPException(status_code=status.HTTP_404_NOT_FOUND, detail="查重任务不存在。")
    _ensure_task_permission(task, current_user)
    return task


@router.get("/{task_id}/report")
def download_report(
    task_id: str,
    db: Annotated[Session, Depends(get_db)],
    current_user: Annotated[User, Depends(get_current_user)],
    format: Annotated[Literal["html", "pdf"], Query()] = "html",
) -> FileResponse:
    task = db.get(DuplicateTask, task_id)
    if task is None:
        raise HTTPException(status_code=status.HTTP_404_NOT_FOUND, detail="查重任务不存在。")
    _ensure_task_permission(task, current_user)

    if format == "pdf":
        raise HTTPException(
            status_code=status.HTTP_400_BAD_REQUEST,
            detail="PDF 导出请在桌面端使用“下载PDF”按钮（与查看报告同源）。",
        )

    relative_path = task.report_html_path if format == "html" else task.report_pdf_path
    if not relative_path:
        raise HTTPException(status_code=status.HTTP_404_NOT_FOUND, detail="报告尚未生成。")

    file_path = resolve_data_path(relative_path)
    if not file_path.exists():
        raise HTTPException(status_code=status.HTTP_404_NOT_FOUND, detail="报告文件不存在。")
    return FileResponse(path=file_path, filename=file_path.name)
