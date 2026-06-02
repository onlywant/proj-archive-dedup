import hashlib
from dataclasses import dataclass
from pathlib import Path
from uuid import uuid4

from fastapi import UploadFile

from app.core.config import get_settings


@dataclass(slots=True)
class StoredFile:
    filename: str
    extension: str
    mime_type: str
    relative_path: str
    sha256: str
    size_bytes: int


def sanitize_extension(filename: str) -> str:
    return Path(filename).suffix.lower()


def get_upload_size(upload: UploadFile) -> int:
    current = upload.file.tell()
    upload.file.seek(0, 2)
    size = upload.file.tell()
    upload.file.seek(current)
    return size


def save_upload(upload: UploadFile, *, namespace: str) -> StoredFile:
    settings = get_settings()
    extension = sanitize_extension(upload.filename or "")
    target_dir = settings.upload_dir / namespace
    target_dir.mkdir(parents=True, exist_ok=True)
    target_path = target_dir / f"{uuid4()}{extension}"

    sha256 = hashlib.sha256()
    size_bytes = 0
    upload.file.seek(0)
    with target_path.open("wb") as output:
        while chunk := upload.file.read(1024 * 1024):
            output.write(chunk)
            size_bytes += len(chunk)
            sha256.update(chunk)
    upload.file.seek(0)

    return StoredFile(
        filename=upload.filename or target_path.name,
        extension=extension,
        mime_type=upload.content_type or "application/octet-stream",
        relative_path=str(target_path.relative_to(settings.data_dir)),
        sha256=sha256.hexdigest(),
        size_bytes=size_bytes,
    )


def resolve_data_path(relative_path: str) -> Path:
    settings = get_settings()
    return settings.data_dir / relative_path


def remove_data_path(relative_path: str) -> None:
    file_path = resolve_data_path(relative_path)
    if file_path.exists():
        file_path.unlink()

