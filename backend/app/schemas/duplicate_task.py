from datetime import datetime

from pydantic import BaseModel, ConfigDict


class DuplicateResultRead(BaseModel):
    id: str
    project_id: str
    project_file_id: str
    coarse_score: float
    duplicate_rate: float
    summary_excerpt: str
    matched_segments: list[dict[str, object]]
    created_at: datetime

    model_config = ConfigDict(from_attributes=True)


class DuplicateTaskListItem(BaseModel):
    id: str
    source_filename: str
    source_extension: str
    source_parse_status: str
    status: str
    progress: int
    elapsed_ms: int | None
    error_message: str | None
    created_at: datetime
    updated_at: datetime

    model_config = ConfigDict(from_attributes=True, use_enum_values=True)


class DuplicateTaskRead(DuplicateTaskListItem):
    source_page_count: int
    report_html_path: str | None
    report_pdf_path: str | None
    results: list[DuplicateResultRead]


class DuplicateTaskCreateResponse(BaseModel):
    task: DuplicateTaskRead


class DuplicateReportSummary(BaseModel):
    task_id: str
    total_duplicate_rate: float
    high_risk_projects: list[dict[str, object]]
    top_projects: list[dict[str, object]]

