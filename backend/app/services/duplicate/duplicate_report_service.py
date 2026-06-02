from datetime import datetime
from html import escape
import hashlib

from app.core.config import get_settings
from app.models.duplicate_task import DuplicateResult, DuplicateTask

ALGO_VERSION = "dedup-v2.2"


def save_reports(task: DuplicateTask, results: list[DuplicateResult]) -> tuple[str, str]:
    settings = get_settings()
    task_dir = settings.report_dir / task.id
    task_dir.mkdir(parents=True, exist_ok=True)

    html_path = task_dir / "report.html"

    html_content = _build_html(task, results)
    html_path.write_text(html_content, encoding="utf-8")

    return (
        str(html_path.relative_to(settings.data_dir)),
        "",
    )


def pdf_renderer_status() -> str:
    return "electron-print"


def _risk_level(rate: float, hit_segments: int, max_match_length: int) -> str:
    if rate >= 0.6 or (rate >= 0.45 and hit_segments >= 8) or max_match_length >= 220:
        return "高"
    if rate >= 0.3 or (rate >= 0.2 and hit_segments >= 5) or max_match_length >= 120:
        return "中"
    return "低"


def _format_dt(value: datetime | None) -> str:
    if value is None:
        return "-"
    return value.strftime("%Y-%m-%d %H:%M:%S")


def _highlight_html(text: str, excerpt: str) -> str:
    if not excerpt:
        return escape(text)
    safe_text = escape(text)
    safe_excerpt = escape(excerpt)
    return safe_text.replace(safe_excerpt, f"<mark>{safe_excerpt}</mark>", 1)


def _rule_digest() -> str:
    settings = get_settings()
    path = settings.archive_rule_seed_path
    if not path.exists():
        return "missing"
    payload = path.read_bytes()
    return hashlib.sha256(payload).hexdigest()[:16]


def _build_query_centric_entries(results: list[DuplicateResult]) -> list[dict[str, object]]:
    grouped: dict[str, dict[str, object]] = {}
    for item in results:
        source_label = f"[{item.project.project_code}] {item.project.project_name} / {item.project_file.filename}"
        for segment in item.matched_segments:
            query_text = str(segment.get("query_text") or "").strip()
            if not query_text:
                continue
            key = hashlib.sha1(query_text.encode("utf-8")).hexdigest()
            entry = grouped.get(key)
            if entry is None:
                entry = {
                    "query_text": query_text,
                    "highlight_excerpt": str(segment.get("highlight_excerpt") or ""),
                    "max_similarity": float(segment.get("similarity", 0.0)),
                    "max_match_length": int(segment.get("match_length", 0)),
                    "sources": [],
                }
                grouped[key] = entry
            entry["max_similarity"] = max(float(entry["max_similarity"]), float(segment.get("similarity", 0.0)))
            entry["max_match_length"] = max(int(entry["max_match_length"]), int(segment.get("match_length", 0)))
            entry["sources"].append(
                {
                    "source_label": source_label,
                    "source_page": int(segment.get("source_page", 0)),
                    "similarity": float(segment.get("similarity", 0.0)),
                    "source_text": str(segment.get("source_text") or ""),
                }
            )
    rows = list(grouped.values())
    for row in rows:
        row["sources"] = sorted(row["sources"], key=lambda s: float(s["similarity"]), reverse=True)
    return sorted(rows, key=lambda r: (float(r["max_similarity"]), int(r["max_match_length"])), reverse=True)


def _build_html(task: DuplicateTask, results: list[DuplicateResult]) -> str:
    settings = get_settings()
    total_rate = max((item.duplicate_rate for item in results), default=0.0)
    hit_segments = sum(len(item.matched_segments) for item in results)
    max_match_length = max(
        (int(seg.get("match_length", 0)) for item in results for seg in item.matched_segments),
        default=0,
    )
    risk = _risk_level(total_rate, hit_segments, max_match_length)
    top_projects_rows = []
    query_entries = _build_query_centric_entries(results)
    total_chars = len((task.source_text or "").replace(" ", "").replace("\n", ""))
    repeated_chars_est = 0

    for idx, item in enumerate(results, start=1):
        top_projects_rows.append(
            "<tr>"
            f"<td>{idx}</td>"
            f"<td>{escape(item.project.project_code)}</td>"
            f"<td>{escape(item.project.project_name)}</td>"
            f"<td>{escape(item.project_file.filename)} (v{item.project_file.version})</td>"
            f"<td>{item.duplicate_rate:.2%}</td>"
            f"<td>{int(item.duplicate_rate * max(total_chars, 1))}</td>"
            f"<td>{len(item.matched_segments)}</td>"
            "</tr>"
        )

    repeated_chars_est = min(sum(int(r["max_match_length"]) for r in query_entries), total_chars)
    quote_rate = 0.0
    self_rate = 0.0
    pure_rate = max(total_rate - quote_rate - self_rate, 0.0)

    return f"""<!doctype html>
<html lang="zh-CN">
<head>
  <meta charset="utf-8" />
  <title>查重报告 {escape(task.id)}</title>
  <style>
    :root {{
      --primary:#1f5fbf; --line:#d9e4f3; --bg:#f6f9ff; --text:#1f2d3d; --muted:#5f738f;
      --ok:#1a8f52; --warn:#b76f00; --danger:#b3261e;
    }}
    * {{ box-sizing:border-box; }}
    body {{ font-family:'PingFang SC','Microsoft YaHei',sans-serif; margin:0; color:var(--text); background:#fff; }}
    .page {{ width:1100px; margin:0 auto; padding:24px 28px 36px; }}
    .cover {{ border:1px solid var(--line); border-radius:12px; background:linear-gradient(145deg,#f8fbff,#eef4ff); padding:20px; }}
    h1 {{ margin:0; color:#1849a9; font-size:28px; }}
    h2 {{ color:#1f4ea2; margin:24px 0 12px; }}
    h3 {{ margin:0 0 8px; color:#233b5e; }}
    .meta {{ margin-top:10px; display:grid; grid-template-columns:repeat(2,minmax(0,1fr)); gap:8px 20px; font-size:13px; }}
    .cards {{ margin-top:16px; display:grid; grid-template-columns:repeat(4,minmax(0,1fr)); gap:10px; }}
    .card {{ border:1px solid var(--line); border-left:4px solid var(--primary); border-radius:8px; background:#fff; padding:10px; }}
    .card .k {{ font-size:12px; color:var(--muted); }}
    .card .v {{ margin-top:6px; font-size:24px; font-weight:700; }}
    .block {{ border:1px solid var(--line); border-radius:10px; background:var(--bg); padding:14px; margin-bottom:14px; }}
    .muted {{ color:var(--muted); font-size:13px; }}
    mark {{ background:#ffe8a3; color:#7a4e00; padding:0 2px; border-radius:3px; }}
    table {{ width:100%; border-collapse:collapse; background:#fff; }}
    th,td {{ border:1px solid var(--line); padding:8px; text-align:left; vertical-align:top; font-size:12px; }}
    th {{ background:#f2f7ff; color:#23457c; }}
    .risk-low {{ color:var(--ok); }} .risk-mid {{ color:var(--warn); }} .risk-high {{ color:var(--danger); }}
    .cnki-summary {{ margin-top:12px; border:1px dashed var(--line); border-radius:8px; background:#fff; padding:10px 12px; font-size:13px; color:#38557f; }}
    .legend {{ display:flex; flex-wrap:wrap; gap:8px; margin-top:8px; }}
    .legend span {{ font-size:12px; background:#f2f7ff; border:1px solid var(--line); padding:2px 6px; border-radius:10px; color:#3a5a86; }}
    .q-block {{ border:1px solid var(--line); border-radius:10px; background:#fff; margin-bottom:12px; overflow:hidden; }}
    .q-head {{ background:#f4f8ff; padding:10px 12px; display:flex; justify-content:space-between; gap:12px; font-size:12px; color:#32527f; }}
    .q-main {{ padding:12px; font-size:13px; line-height:1.75; }}
    .q-sources {{ border-top:1px dashed var(--line); padding:10px 12px; background:#fbfdff; }}
    .q-sources table th, .q-sources table td {{ font-size:12px; }}
    .foot {{ border-top:1px dashed var(--line); padding-top:12px; margin-top:20px; color:var(--muted); font-size:12px; }}
  </style>
</head>
<body>
  <div class="page">
    <section class="cover">
      <h1>政府科研项目查重报告</h1>
      <div class="meta">
        <div><strong>报告编号：</strong>{escape(task.id)}</div>
        <div><strong>任务编号：</strong>{escape(task.id)}</div>
        <div><strong>生成时间：</strong>{_format_dt(datetime.now())}</div>
        <div><strong>操作人：</strong>{escape(task.creator.username if task.creator else "-")}</div>
        <div><strong>文件名：</strong>{escape(task.source_filename)}</div>
        <div><strong>文件 SHA256：</strong>{escape(task.source_sha256 or "-")}</div>
      </div>
      <div class="cards">
        <div class="card"><div class="k">总文字复制比</div><div class="v">{total_rate:.2%}</div></div>
        <div class="card"><div class="k">去除引用复制比</div><div class="v">{pure_rate:.2%}</div></div>
        <div class="card"><div class="k">风险等级</div><div class="v {'risk-high' if risk=='高' else 'risk-mid' if risk=='中' else 'risk-low'}">{risk}</div></div>
        <div class="card"><div class="k">命中项目数</div><div class="v">{len(results)}</div></div>
      </div>
      <div class="cnki-summary">
        总字数 {total_chars} ｜ 重复字数(估算) {repeated_chars_est} ｜ 命中段落 {hit_segments} ｜ 最大连续命中 {max_match_length} 字
      </div>
    </section>

    <h2>方法说明（可审计）</h2>
    <section class="block">
      <p class="muted">粗粒度召回：TF-IDF + BM25 + 稀疏向量余弦融合；细粒度比对：句级 SequenceMatcher。</p>
      <p class="muted">阈值配置：候选阈值 {settings.duplicate_candidate_threshold}，段落阈值 {settings.duplicate_paragraph_threshold}，TopK {settings.duplicate_top_k}。</p>
      <div class="legend">
        <span>对照模式：左送检文本 / 右来源文本</span>
        <span>高亮：首次命中重复片段</span>
        <span>仅统计任务书类别语料</span>
      </div>
    </section>

    <h2>命中项目总览</h2>
    <section class="block">
      <table>
        <thead>
          <tr><th>#</th><th>项目编号</th><th>项目名称</th><th>来源文件</th><th>重复率</th><th>重复字数(估)</th><th>命中段落</th></tr>
        </thead>
        <tbody>
          {''.join(top_projects_rows) or '<tr><td colspan="7">未发现疑似重复项目。</td></tr>'}
        </tbody>
      </table>
    </section>

    <h2>正文对照明细（段落唯一，来源多引文）</h2>
    {''.join(
        (
            "<section class='q-block'>"
            "<div class='q-head'>"
            f"<span>段落相似度 {float(entry['max_similarity']):.2%}</span>"
            f"<span>连续命中 {int(entry['max_match_length'])} 字</span>"
            f"<span>来源数量 {len(entry['sources'])}</span>"
            "</div>"
            f"<div class='q-main'>{_highlight_html(str(entry['query_text']), str(entry.get('highlight_excerpt') or ''))}</div>"
            "<div class='q-sources'><table><thead><tr><th>#</th><th>来源</th><th>页码</th><th>相似度</th><th>来源文本</th></tr></thead><tbody>"
            + "".join(
                (
                    "<tr>"
                    f"<td>{idx2}</td>"
                    f"<td>{escape(str(src['source_label']))}</td>"
                    f"<td>{int(src['source_page'])}</td>"
                    f"<td>{float(src['similarity']):.2%}</td>"
                    f"<td>{_highlight_html(str(src['source_text']), str(entry.get('highlight_excerpt') or ''))}</td>"
                    "</tr>"
                )
                for idx2, src in enumerate(entry["sources"], start=1)
            )
            + "</tbody></table></div></section>"
        )
        for entry in query_entries
    ) or '<section class="block">未发现高风险重复段落。</section>'}

    <div class="foot">
      <div><strong>审计尾注：</strong>处理耗时 {task.elapsed_ms or 0}ms，解析状态 {task.source_parse_status}，任务状态 {task.status}。</div>
      <div>系统：{escape(settings.app_name)} ｜ 生成链路：duplicate_task/{escape(task.id)}</div>
      <div>算法版本：{ALGO_VERSION} ｜ 规则文件摘要：{_rule_digest()} ｜ 候选阈值 {settings.duplicate_candidate_threshold} ｜ 段落阈值 {settings.duplicate_paragraph_threshold} ｜ TopK {settings.duplicate_top_k}</div>
    </div>
  </div>
</body>
</html>
"""
