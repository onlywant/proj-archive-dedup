from dataclasses import dataclass
from pathlib import Path

from docx import Document
from pypdf import PdfReader


class DocumentParseError(RuntimeError):
    pass


class DocumentRequiresOcrError(DocumentParseError):
    pass


class UnsupportedLegacyWordError(DocumentParseError):
    pass


@dataclass(slots=True)
class ParsedDocument:
    text: str
    page_count: int
    page_texts: list[str]
    engine: str
    ocr_used: bool = False


def normalize_text(text: str) -> str:
    return "\n".join(line.strip() for line in text.splitlines() if line.strip())


def parse_document(file_path: Path, extension: str) -> ParsedDocument:
    if extension == ".pdf":
        return _parse_pdf(file_path)
    if extension == ".docx":
        return _parse_docx(file_path)
    if extension == ".doc":
        raise UnsupportedLegacyWordError("传统 .doc 文件需要接入本地 LibreOffice 或 antiword 解析器。")
    raise DocumentParseError(f"不支持的文件类型: {extension}")


def _parse_pdf(file_path: Path) -> ParsedDocument:
    reader = PdfReader(str(file_path))
    page_texts = [normalize_text(page.extract_text() or "") for page in reader.pages]
    text = "\n\n".join(chunk for chunk in page_texts if chunk)
    if not text.strip():
        raise DocumentRequiresOcrError("PDF 未提取到可用文本，当前实例需要接入本地 OCR 适配器。")

    return ParsedDocument(
        text=text,
        page_count=len(reader.pages),
        page_texts=page_texts,
        engine="pypdf",
    )


def _parse_docx(file_path: Path) -> ParsedDocument:
    document = Document(str(file_path))
    lines = [paragraph.text.strip() for paragraph in document.paragraphs if paragraph.text.strip()]
    text = "\n".join(lines)
    if not text.strip():
        raise DocumentParseError("DOCX 未提取到可用文本。")

    return ParsedDocument(
        text=text,
        page_count=1,
        page_texts=[text],
        engine="python-docx",
    )

