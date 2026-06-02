from dataclasses import dataclass
from datetime import datetime, timezone
import math
import re
from collections import defaultdict
import time
import logging

from rank_bm25 import BM25Okapi
from sklearn.feature_extraction.text import HashingVectorizer, TfidfVectorizer
from sklearn.metrics.pairwise import cosine_similarity
from sqlalchemy import select
from sqlalchemy.exc import OperationalError
from sqlalchemy.orm import Session, joinedload
import difflib

from app.core.config import get_settings
from app.core.database import SessionLocal
from app.models.duplicate_task import DuplicateResult, DuplicateTask
from app.models.enums import AuditTargetType, DuplicateTaskStatus, FileParseStatus
from app.models.project import ProjectFile
from app.services.common.audit_service import append_audit_log
from app.services.common.document_parser import (
    DocumentParseError,
    DocumentRequiresOcrError,
    UnsupportedLegacyWordError,
    parse_document,
)
from app.services.duplicate.duplicate_report_service import save_reports
from app.services.common.file_storage import resolve_data_path

logger = logging.getLogger(__name__)

@dataclass(slots=True)
class ParagraphUnit:
    text: str
    page_number: int


def process_duplicate_task(task_id: str) -> None:
    db = SessionLocal()
    try:
        logger.info("duplicate task start task_id=%s", task_id)
        task = db.scalar(
            select(DuplicateTask)
            .where(DuplicateTask.id == task_id)
            .options(joinedload(DuplicateTask.creator))
        )
        if task is None:
            logger.warning("duplicate task missing task_id=%s", task_id)
            return

        started_at = datetime.now(timezone.utc)
        _update_task(db, task, status=DuplicateTaskStatus.PARSING, progress=10, error_message=None)
        logger.info("duplicate task parsing task_id=%s source=%s", task_id, task.source_storage_path)
        source_path = resolve_data_path(task.source_storage_path)
        parsed = parse_document(source_path, task.source_extension)
        task.source_page_count = parsed.page_count
        task.source_page_texts = parsed.page_texts
        task.source_text = parsed.text
        task.source_parse_status = FileParseStatus.SUCCESS
        task.progress = 35
        db.commit()
        logger.info("duplicate task parsed task_id=%s pages=%s text_len=%s", task_id, parsed.page_count, len(parsed.text or ""))

        _update_task(db, task, status=DuplicateTaskStatus.MATCHING, progress=45)
        logger.info("duplicate task matching task_id=%s", task_id)
        results = _match_against_archive(db, task)
        db.flush()
        logger.info("duplicate task matched task_id=%s result_count=%s", task_id, len(results))

        _update_task(db, task, status=DuplicateTaskStatus.REPORTING, progress=80)
        logger.info("duplicate task reporting task_id=%s", task_id)
        html_path, pdf_path = save_reports(task, results)
        task.report_html_path = html_path
        task.report_pdf_path = pdf_path
        task.status = DuplicateTaskStatus.COMPLETED
        task.progress = 100
        task.elapsed_ms = int((datetime.now(timezone.utc) - started_at).total_seconds() * 1000)
        db.flush()
        append_audit_log(
            db,
            actor=task.creator,
            action="duplicate_task.completed",
            target_type=AuditTargetType.DUPLICATE_TASK,
            target_id=task.id,
            detail={"result_count": len(results), "report_html_path": html_path, "report_pdf_path": pdf_path},
        )
        db.commit()
        logger.info("duplicate task completed task_id=%s elapsed_ms=%s", task_id, task.elapsed_ms)
    except DocumentRequiresOcrError as exc:
        logger.exception("duplicate task requires ocr task_id=%s", task_id)
        _mark_task_failed(task_id, FileParseStatus.REQUIRES_OCR, str(exc))
    except UnsupportedLegacyWordError as exc:
        logger.exception("duplicate task legacy word failed task_id=%s", task_id)
        _mark_task_failed(task_id, FileParseStatus.FAILED, str(exc))
    except DocumentParseError as exc:
        logger.exception("duplicate task parse failed task_id=%s", task_id)
        _mark_task_failed(task_id, FileParseStatus.FAILED, str(exc))
    except Exception as exc:  # noqa: BLE001
        logger.exception("duplicate task unexpected failed task_id=%s", task_id)
        _mark_task_failed(task_id, FileParseStatus.FAILED, f"查重任务执行失败: {exc}")
    finally:
        db.close()


def _mark_task_failed(task_id: str, parse_status: FileParseStatus, message: str) -> None:
    for attempt in range(3):
        db = SessionLocal()
        try:
            task = db.scalar(
                select(DuplicateTask)
                .where(DuplicateTask.id == task_id)
                .options(joinedload(DuplicateTask.creator))
            )
            if task is None:
                return
            task.source_parse_status = parse_status
            task.status = DuplicateTaskStatus.FAILED
            task.error_message = message
            task.progress = 100
            db.flush()
            append_audit_log(
                db,
                actor=task.creator,
                action="duplicate_task.failed",
                target_type=AuditTargetType.DUPLICATE_TASK,
                target_id=task.id,
                detail={"error_message": message},
            )
            db.commit()
            return
        except OperationalError:
            db.rollback()
            logger.warning("duplicate task mark failed retry task_id=%s attempt=%s", task_id, attempt + 1)
            if attempt >= 2:
                logger.error("duplicate task mark failed exhausted task_id=%s", task_id)
                return
            time.sleep(0.3 * (attempt + 1))
        finally:
            db.close()


def _update_task(
    db: Session,
    task: DuplicateTask,
    *,
    status: DuplicateTaskStatus,
    progress: int,
    error_message: str | None = None,
) -> None:
    task.status = status
    task.progress = progress
    task.error_message = error_message
    db.flush()


def _match_against_archive(db: Session, task: DuplicateTask) -> list[DuplicateResult]:
    settings = get_settings()
    archived_files = list(
        db.scalars(
            select(ProjectFile)
            .where(ProjectFile.is_current.is_(True), ProjectFile.parse_status == FileParseStatus.SUCCESS)
            .options(joinedload(ProjectFile.project))
        )
    )
    total_files = len(archived_files)
    archived_files = [item for item in archived_files if _is_dedup_target_kind(item.kind)]
    logger.info("duplicate task corpus task_id=%s total_files=%s filtered_files=%s", task.id, total_files, len(archived_files))
    if not archived_files:
        return []
    corpus = [item.parsed_text for item in archived_files]
    query_text = task.source_text
    combined_scores = _compute_combined_scores(query_text, corpus)
    ranked_indexes = sorted(
        range(len(archived_files)),
        key=lambda idx: combined_scores[idx],
        reverse=True,
    )

    selected_by_project: dict[str, DuplicateResult] = {}
    for idx in ranked_indexes:
        coarse_score = combined_scores[idx]
        if coarse_score < settings.duplicate_candidate_threshold:
            continue

        project_file = archived_files[idx]
        fine = _fine_compare(task.source_page_texts, project_file.page_texts)
        if fine["duplicate_rate"] <= 0:
            continue

        result = DuplicateResult(
            duplicate_task_id=task.id,
            project_id=project_file.project_id,
            project_file_id=project_file.id,
            coarse_score=round(float(coarse_score), 6),
            duplicate_rate=round(float(fine["duplicate_rate"]), 6),
            matched_segments=fine["matched_segments"],
            summary_excerpt=fine["summary_excerpt"],
        )
        current = selected_by_project.get(project_file.project_id)
        if current is None or result.duplicate_rate > current.duplicate_rate:
            selected_by_project[project_file.project_id] = result

    selected = sorted(selected_by_project.values(), key=lambda item: item.duplicate_rate, reverse=True)[: settings.duplicate_top_k]
    for result in selected:
        db.add(result)

    db.flush()
    return selected


def _is_dedup_target_kind(kind: str) -> bool:
    # kind 存储格式为 stage_code:file_kind，仅按归档类别筛选，不依赖文件名
    text = str(kind or "")
    pure_kind = text.split(":", 1)[1] if ":" in text else text
    normalized = pure_kind.lower().strip()
    # 仅使用“任务书”类作为原始库
    return "任务书" in normalized


def _compute_combined_scores(query_text: str, corpus: list[str]) -> list[float]:
    tfidf_vectorizer = TfidfVectorizer(analyzer="char_wb", ngram_range=(2, 4))
    tfidf_matrix = tfidf_vectorizer.fit_transform(corpus + [query_text])
    query_tfidf = tfidf_matrix[-1]
    corpus_tfidf = tfidf_matrix[:-1]
    tfidf_scores = cosine_similarity(query_tfidf, corpus_tfidf).flatten()

    tokenized_corpus = [_tokenize(text) for text in corpus]
    bm25 = BM25Okapi(tokenized_corpus)
    bm25_scores = bm25.get_scores(_tokenize(query_text))
    bm25_scores = _normalize_scores(bm25_scores)

    vectorizer = HashingVectorizer(analyzer="char_wb", ngram_range=(3, 5), n_features=2**16, alternate_sign=False)
    query_vector = vectorizer.transform([query_text])
    corpus_vector = vectorizer.transform(corpus)
    vector_scores = cosine_similarity(query_vector, corpus_vector).flatten()

    return [
        float((0.4 * tfidf_scores[idx]) + (0.3 * bm25_scores[idx]) + (0.3 * vector_scores[idx]))
        for idx in range(len(corpus))
    ]


def _normalize_scores(values: list[float] | object) -> list[float]:
    numeric = [float(item) for item in values]
    if not numeric:
        return []
    minimum = min(numeric)
    maximum = max(numeric)
    if math.isclose(minimum, maximum):
        return [1.0 if maximum > 0 else 0.0 for _ in numeric]
    return [(item - minimum) / (maximum - minimum) for item in numeric]


def _tokenize(text: str) -> list[str]:
    normalized = re.sub(r"\s+", "", text.lower())
    if len(normalized) < 2:
        return [normalized] if normalized else []
    return [normalized[index : index + 2] for index in range(len(normalized) - 1)]


def _split_paragraphs(page_texts: list[str]) -> list[ParagraphUnit]:
    paragraphs: list[ParagraphUnit] = []
    for page_index, page_text in enumerate(page_texts, start=1):
        parts = _split_sentences(page_text)
        for part in parts:
            cleaned = re.sub(r"\s+", "", part)
            if len(cleaned) < 30:
                continue
            if _is_template_noise(cleaned):
                continue
            paragraphs.append(ParagraphUnit(text=cleaned, page_number=page_index))
    return paragraphs


def _split_sentences(text: str) -> list[str]:
    chunks = [c.strip() for c in re.split(r"[\n\r]+", text) if c.strip()]
    result: list[str] = []
    for chunk in chunks:
        result.extend([s.strip() for s in re.split(r"[。！？；;!?\u3002]+", chunk) if s.strip()])
    return result


def _is_template_noise(text: str) -> bool:
    low_signal_patterns = (
        "目录",
        "附件",
        "联系人",
        "联系电话",
        "单位盖章",
        "年月日",
        "页眉",
        "页脚",
    )
    if any(p in text for p in low_signal_patterns):
        return True
    # 大量数字/符号通常是表格编号项，语义噪声高
    digits_ratio = sum(ch.isdigit() for ch in text) / max(len(text), 1)
    return digits_ratio > 0.35


def _fine_compare(query_pages: list[str], source_pages: list[str]) -> dict[str, object]:
    settings = get_settings()
    query_paragraphs = _split_paragraphs(query_pages)
    source_paragraphs = _split_paragraphs(source_pages)
    if not query_paragraphs or not source_paragraphs:
        return {"duplicate_rate": 0.0, "matched_segments": [], "summary_excerpt": "未找到可比较段落。"}

    matched_segments: list[dict[str, object]] = []
    seen_keys: set[str] = set()
    repeated_chars = 0.0
    total_chars = sum(len(item.text) for item in query_paragraphs)

    for query in query_paragraphs:
        best_source: ParagraphUnit | None = None
        best_ratio = 0.0
        for source in source_paragraphs:
            ratio = difflib.SequenceMatcher(None, query.text, source.text).ratio()
            if ratio > best_ratio:
                best_ratio = ratio
                best_source = source
        if best_source is None or best_ratio < settings.duplicate_paragraph_threshold:
            continue

        repeated_chars += len(query.text) * best_ratio
        match = difflib.SequenceMatcher(None, query.text, best_source.text).find_longest_match()
        if match.size < 20:
            continue
        excerpt = query.text[match.a : match.a + match.size]
        dedup_key = f"{query.page_number}:{excerpt[:40]}"
        if dedup_key in seen_keys:
            continue
        seen_keys.add(dedup_key)
        matched_segments.append(
            {
                "query_text": query.text,
                "source_text": best_source.text,
                "similarity": round(best_ratio, 4),
                "source_page": best_source.page_number,
                "highlight_excerpt": excerpt,
                "match_length": match.size,
            }
        )

    duplicate_rate = min(repeated_chars / max(total_chars, 1), 1.0)
    summary = matched_segments[0]["highlight_excerpt"] if matched_segments else "未发现高风险重复段落。"
    return {
        "duplicate_rate": duplicate_rate,
        "matched_segments": sorted(matched_segments, key=lambda item: float(item["similarity"]), reverse=True),
        "summary_excerpt": str(summary),
    }
