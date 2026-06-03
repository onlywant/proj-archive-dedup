from enum import Enum


class ProjectStatus(str, Enum):
    ACTIVE = "active"
    INACTIVE = "inactive"


class ArchiveStatus(str, Enum):
    PENDING = "pending"
    ARCHIVED = "archived"


class FileParseStatus(str, Enum):
    PENDING = "pending"
    SUCCESS = "success"
    REQUIRES_OCR = "requires_ocr"
    FAILED = "failed"


class DuplicateTaskStatus(str, Enum):
    PENDING = "待处理"
    PARSING = "解析中"
    MATCHING = "查重中"
    REPORTING = "生成报告中"
    COMPLETED = "完成"
    FAILED = "失败"


class AuditTargetType(str, Enum):
    PROJECT = "project"
    PROJECT_FILE = "project_file"
    DUPLICATE_TASK = "duplicate_task"
    ARCHIVE_RULE = "archive_rule"

