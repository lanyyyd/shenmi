#!/usr/bin/env python3
"""QuickAnswer V1 → V2 数据迁移。

默认只做两件事（幂等）：
  1. 建 V2 表与课程；
  2. 把 V1 的 qa_questions 复制进 qa_legacy_quarantine（「待归课」隔离区）。
旧表不删除、不修改，V1 检索仍可继续只读使用。

只有在显式给 `--import-legacy` 时，才会把「课程来源明确、选项完整、
答案文本能落到选项上」的旧题导入 V2 并标为 verified；只有字母、
没有答案文本的历史记录一律跳过。

用法（在 server 目录下）：
    python -m app.migrate_v2 --course-id cs --course-name "计算机基础"
    python -m app.migrate_v2 --course-id cs --course-name "计算机基础" --import-legacy
    python -m app.migrate_v2 --course-id cs --dry-run
"""
from __future__ import annotations

import argparse
import json
import re

from . import qa_core as Q
from . import qa_v2 as V2
from .db import execute, query_all, query_one

QUARANTINE_SQL = """
CREATE TABLE IF NOT EXISTS qa_legacy_quarantine (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    legacy_id     INTEGER NOT NULL DEFAULT 0,
    course_id     TEXT DEFAULT '',
    type          TEXT DEFAULT '',
    stem          TEXT DEFAULT '',
    options       TEXT DEFAULT '[]',
    answer_letter TEXT DEFAULT '',
    answer_text   TEXT DEFAULT '',
    raw_ocr       TEXT DEFAULT '',
    reason        TEXT DEFAULT '',
    created_at    INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_qlq_course ON qa_legacy_quarantine(course_id, id);
CREATE INDEX IF NOT EXISTS idx_qlq_legacy ON qa_legacy_quarantine(legacy_id);
"""

_SPLIT = re.compile(r"[,，;；/、]+")


def _ensure_quarantine() -> None:
    from .db import cursor
    with cursor() as cur:
        cur.executescript(QUARANTINE_SQL)


def _option_label(option: dict, index: int) -> str:
    key = str(option.get("key") or option.get("label") or "").strip().upper()
    if key:
        return key
    return chr(ord("A") + index)


def _norm_options(options: list[dict]) -> list[dict]:
    out: list[dict] = []
    for i, opt in enumerate(options):
        if not isinstance(opt, dict):
            return []
        text = str(opt.get("text") or "").strip()
        if not text:
            return []
        out.append({"label": _option_label(opt, i), "text": text})
    for i, opt in enumerate(out):
        if opt["label"] != chr(ord("A") + i):
            return []
    return out


def _answer_labels(answer_text: str, options: list[dict]) -> list[str]:
    """把旧库里的答案文本映射成选项标签；多选按分隔符逐段映射。"""
    parts = [p.strip() for p in _SPLIT.split(answer_text or "") if p.strip()]
    if not parts:
        return []

    labels: list[str] = []
    for part in parts:
        scored = sorted(
            ((Q.option_similarity(Q.normalize(part), Q.normalize(o["text"])), o["label"])
             for o in options),
            reverse=True,
        )
        if not scored:
            return []
        best, label = scored[0]
        second = scored[1][0] if len(scored) > 1 else 0.0
        if best < 0.85 or (best < 1.0 and best - second < 0.10):
            return []
        labels.append(label)

    return list(dict.fromkeys(labels))


def migrate(course_id: str, course_name: str, import_legacy: bool, dry_run: bool) -> dict:
    Q.ensure_schema()
    V2.ensure_schema()
    _ensure_quarantine()

    if course_id:
        existing = V2.get_course(course_id)
        if existing is None:
            if not dry_run:
                V2.save_course(course_id, course_name or course_id, True, "all", 0)
        elif course_name and not dry_run:
            V2.save_course(course_id, course_name, bool(existing["enabled"]),
                           str(existing["visibility"] or "all"), int(existing["sort"] or 0))

    rows = query_all("SELECT * FROM qa_questions ORDER BY id ASC")

    summary = {
        "legacy_total": len(rows),
        "quarantined": 0,
        "imported": 0,
        "skipped": 0,
        "dry_run": dry_run,
        "skip_reasons": {},
    }

    def skip(reason: str) -> None:
        summary["skipped"] += 1
        summary["skip_reasons"][reason] = summary["skip_reasons"].get(reason, 0) + 1

    for row in rows:
        if not dry_run:
            exists = query_one(
                "SELECT id FROM qa_legacy_quarantine WHERE legacy_id = ? AND reason = '待归课' LIMIT 1",
                (int(row["id"]),),
            )
            if not exists:
                execute(
                    "INSERT INTO qa_legacy_quarantine "
                    "(legacy_id, course_id, type, stem, options, answer_letter, answer_text, "
                    " raw_ocr, reason, created_at) VALUES (?,?,?,?,?,?,?,?,?,?)",
                    (int(row["id"]), course_id or "", row["type"] or "", row["stem"] or "",
                     row["options"] or "[]", row["answer_letter"] or "", row["answer_text"] or "",
                     "", "待归课", V2.now_ms()),
                )
        summary["quarantined"] += 1

        if not import_legacy:
            continue

        if not course_id:
            skip("未指定课程")
            continue

        try:
            options = json.loads(row["options"] or "[]")
        except (ValueError, TypeError):
            options = []

        opts = _norm_options(options if isinstance(options, list) else [])
        if len(opts) < 2:
            skip("选项不完整")
            continue

        answer_text = str(row["answer_text"] or "").strip()
        if not answer_text:
            skip("只有字母/没有答案文本")
            continue

        labels = _answer_labels(answer_text, opts)
        if not labels:
            skip("答案无法落到选项")
            continue

        if dry_run:
            summary["imported"] += 1
            continue

        try:
            result = V2.import_verified(course_id, str(row["type"] or "choice"),
                                        str(row["stem"] or ""), opts, labels, source="import")
            if result.get("skipped"):
                summary["skipped"] += 1
            else:
                summary["imported"] += 1
        except Exception as exc:                   # noqa: BLE001
            skip(f"写入失败：{exc}")

    return summary


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="QuickAnswer V1 → V2 迁移")
    parser.add_argument("--course-id", default="general", help="旧题归属的课程 ID")
    parser.add_argument("--course-name", default="通用", help="课程显示名（不存在时创建）")
    parser.add_argument("--import-legacy", action="store_true",
                        help="导入选项完整、答案文本可定位的旧题（默认只进隔离区）")
    parser.add_argument("--dry-run", action="store_true", help="只统计，不写库")
    args = parser.parse_args(argv)

    summary = migrate(args.course_id.strip(), args.course_name.strip(),
                      args.import_legacy, args.dry_run)

    print(json.dumps(summary, ensure_ascii=False, indent=2))

    if not args.import_legacy:
        print()
        print("旧题已进入 qa_legacy_quarantine（待归课），未参与 V2 检索。")
        print("确认课程归属后，加 --import-legacy 重跑即可导入能自动定位答案的那部分。")

    return 0


if __name__ == "__main__":
    raise SystemExit(main())
