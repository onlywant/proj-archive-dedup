from fastapi import APIRouter

from app.services.duplicate.duplicate_report_service import pdf_renderer_status

router = APIRouter(tags=["health"])


@router.get("/health")
def health() -> dict[str, str]:
    return {"status": "ok", "pdf_renderer": pdf_renderer_status()}
