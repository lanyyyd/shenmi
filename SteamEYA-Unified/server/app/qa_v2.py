"""QuickAnswer V2：按课程隔离的识题、检索与共享答案。

和 qa_core（V1）的关系：
  - V1 的 qa_questions 只作为只读历史库，新贡献一律进 qa_legacy_quarantine；
  - V2 才承担「课程 → 题目 → 稳定选项 → 待核验答案 → 审核」这条链路；
  - 归一化、相似度、选项相似度仍复用 qa_core，避免两套口径。

三个判断在这里被刻意分开：
  1. 题目像不像（题干相似度）；
  2. 选项能不能一一对应（最大权重匹配，和顺序无关）；
  3. 题库答案有没有核验（verified / pending / conflict）。
任何一步不确信都不自动命中，宁可返回 needs_review 或让模型重答。
"""
from __future__ import annotations

import hashlib
import itertools
import json
import logging
import re
import threading
import time
import unicodedata
from contextlib import contextmanager
from typing import Any, Optional

from . import qa_core as Q
from .db import cursor, execute, query_all, query_one

log = logging.getLogger("gateway.qa.v2")

MAX_STEM_CHARS = 2000
MAX_OPTION_CHARS = 500
MAX_OPTIONS = 10
MAX_REQUEST_ID = 80
QUESTION_TYPES = ("choice", "multi", "judge", "fill", "short")

# 这些词出现在题干/选项的最后一行，基本可以断定把界面按钮一起框进来了。
_UI_WORDS = {
    "提交", "提交答案", "下一题", "下一頁", "上一题", "返回", "确认", "取消",
    "交卷", "开始答题", "保存", "退出", "关闭", "重新答题",
}
_UI_TAIL = re.compile(r"(提交|下一题|上一题|交卷|返回|确认|取消|保存|退出)$")

# 否定词必须参与「是不是同一道题」的判断：
# 「下列哪项属于输出设备」和「下列哪项不属于输出设备」只差一个字，
# 但答案相反，靠题干相似度是分不出来的。
_NEG_WORDS = (
    "不正确", "不属于", "不是", "不能", "不包括", "错误的是", "不对",
    "不合法", "无需", "无须", "禁止", "除外", "不正确",
)
# 数字必须带单位一起比：「10 米」和「10 厘米」数字相同、意思完全不同。
_NUM_UNIT = re.compile(
    r"([+-]?\d+(?:\.\d+)?)\s*"
    r"(%|℃|km|cm|mm|kg|mg|ml|kb|mb|gb|tb|"
    r"厘米|毫米|千米|公里|公斤|毫升|分钟|小时|米|克|升|秒)?",
    re.IGNORECASE,
)
_CMP = re.compile(r"[<>≤≥≠=]")

_FRAGILE = ("以上都", "都不对", "以上均", "全部正确", "全部错误", "以上答案", "全都对", "都不正确")

SCHEMA_SQL = """
CREATE TABLE IF NOT EXISTS qa_courses (
    id          TEXT PRIMARY KEY,
    name        TEXT NOT NULL,
    enabled     INTEGER NOT NULL DEFAULT 1,
    visibility  TEXT NOT NULL DEFAULT 'all',      -- all / restricted
    sort        INTEGER NOT NULL DEFAULT 0,
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS qa_course_grants (
    course_id  TEXT NOT NULL,
    user_id    INTEGER NOT NULL,
    created_at INTEGER NOT NULL,
    PRIMARY KEY (course_id, user_id)
);

CREATE TABLE IF NOT EXISTS qa_questions_v2 (
    id                  INTEGER PRIMARY KEY AUTOINCREMENT,
    course_id           TEXT NOT NULL,
    type                TEXT NOT NULL DEFAULT 'choice',
    stem                TEXT NOT NULL,
    stem_norm           TEXT NOT NULL,
    stem_head           TEXT NOT NULL DEFAULT '',
    fingerprint         TEXT NOT NULL,
    status              TEXT NOT NULL DEFAULT 'pending',   -- pending/verified/conflict/rejected
    current_revision_id INTEGER,
    hit_count           INTEGER NOT NULL DEFAULT 0,
    version             INTEGER NOT NULL DEFAULT 1,
    created_by          INTEGER,
    created_at          INTEGER NOT NULL,
    updated_at          INTEGER NOT NULL,
    UNIQUE(course_id, fingerprint)
);
CREATE INDEX IF NOT EXISTS idx_qv2_course ON qa_questions_v2(course_id, type, status, id);
CREATE INDEX IF NOT EXISTS idx_qv2_head   ON qa_questions_v2(course_id, stem_head);

CREATE TABLE IF NOT EXISTS qa_options_v2 (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    question_id  INTEGER NOT NULL,
    option_id    TEXT NOT NULL,        -- 稳定身份：由选项文本归一化后哈希，和屏幕字母无关
    label        TEXT NOT NULL,        -- 首次入库时的展示字母，只用于后台展示
    text         TEXT NOT NULL,
    norm         TEXT NOT NULL,
    sort         INTEGER NOT NULL DEFAULT 0,
    UNIQUE(question_id, option_id)
);
CREATE INDEX IF NOT EXISTS idx_qov2_q ON qa_options_v2(question_id, sort);

CREATE TABLE IF NOT EXISTS qa_answer_revisions (
    id                INTEGER PRIMARY KEY AUTOINCREMENT,
    question_id       INTEGER NOT NULL,
    version           INTEGER NOT NULL DEFAULT 1,
    answer_option_ids TEXT NOT NULL DEFAULT '[]',
    answer_texts      TEXT NOT NULL DEFAULT '[]',
    source            TEXT NOT NULL DEFAULT 'ai',      -- ai / manual / import
    model             TEXT DEFAULT '',
    confidence        REAL DEFAULT 0,
    reusable          INTEGER NOT NULL DEFAULT 1,      -- 低可信答案只给自己看，不参与复用
    review_status     TEXT NOT NULL DEFAULT 'pending', -- pending/verified/conflict/rejected
    reviewed_by       INTEGER,
    reviewed_at       INTEGER,
    created_at        INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_qar_q ON qa_answer_revisions(question_id, id);

CREATE TABLE IF NOT EXISTS qa_feedback (
    id                INTEGER PRIMARY KEY AUTOINCREMENT,
    question_id       INTEGER NOT NULL,
    revision_id       INTEGER,
    user_id           INTEGER,
    kind              TEXT NOT NULL DEFAULT 'wrong',   -- wrong / confirm
    answer_option_ids TEXT DEFAULT '[]',
    note              TEXT DEFAULT '',
    status            TEXT NOT NULL DEFAULT 'open',    -- open/resolved/dismissed
    created_at        INTEGER NOT NULL,
    handled_by        INTEGER,
    handled_at        INTEGER
);
CREATE INDEX IF NOT EXISTS idx_qfb_q ON qa_feedback(question_id, id);
CREATE INDEX IF NOT EXISTS idx_qfb_status ON qa_feedback(status, id);

CREATE TABLE IF NOT EXISTS qa_variants_v2 (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    question_id INTEGER NOT NULL,
    stem_norm   TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_qvar2_q ON qa_variants_v2(question_id, stem_norm);

-- 写失败后的持久重试队列。进程重启后下次 resolve 会继续补写。
CREATE TABLE IF NOT EXISTS qa_outbox (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    request_id    TEXT UNIQUE,
    payload       TEXT NOT NULL,
    attempts      INTEGER NOT NULL DEFAULT 0,
    last_error    TEXT DEFAULT '',
    next_attempt  INTEGER NOT NULL DEFAULT 0,
    created_at    INTEGER NOT NULL
);

-- 请求幂等：同一个 request_id 重复提交，返回第一次的结果。
CREATE TABLE IF NOT EXISTS qa_resolve_log (
    request_id  TEXT PRIMARY KEY,
    user_id     INTEGER,
    course_id   TEXT,
    capture_id  TEXT,
    state       TEXT,
    response    TEXT NOT NULL,
    created_at  INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_qrl_created ON qa_resolve_log(created_at);
"""

_schema_ready = False


def ensure_schema() -> None:
    """懒建表。沿用 V1 的做法，避免依赖 main.py 的 startup 钩子。"""
    global _schema_ready
    if _schema_ready:
        return

    # V2 复用 qa_models / qa_prompts，必须先把 V1 的表建出来；
    # 否则只访问 V2 接口的全新部署会在 _text_model() 上撞到 no such table。
    Q.ensure_schema()

    with cursor() as cur:
        cur.executescript(SCHEMA_SQL)

    if not query_one("SELECT id FROM qa_courses LIMIT 1"):
        execute(
            "INSERT OR IGNORE INTO qa_courses (id, name, enabled, visibility, sort, created_at, updated_at) "
            "VALUES (?,?,1,'all',?,?,?)",
            ("general", "通用", 0, now_ms(), now_ms()),
        )

    _schema_ready = True


def now_ms() -> int:
    return int(time.time() * 1000)


# ============================================================ 文本与身份

_LEAD_Q1 = re.compile(r"^\s*第\s*\d{1,3}\s*题\s*[.．、,，:：)）]?\s*")
# 「1. 题干」是题号；「10.5 米」不是。小数点后接数字时不剥。
_LEAD_Q2 = re.compile(r"^\s*\d{1,3}\s*(?:[．、,，:：)）]|[.]\s*(?!\d))\s*")


def strict_norm(text: Optional[str]) -> str:
    """保真归一化：用于题目身份键，不用于模糊比较。

    只做「不改变语义」的整理：
      - NFKC（全角转半角、兼容字符统一）；
      - 换行/连续空白压成一个空格；
      - 去掉题干开头的题号装饰；
      - 小写。
    标点、否定词、数字、小数点、正负号、幂、比较符、单位全部保留 ——
    「10」和「100」、「≤」和「≥」、「属于」和「不属于」必须留下差别。
    """
    if not text:
        return ""

    s = unicodedata.normalize("NFKC", str(text)).replace("\u00a0", " ")
    lines = [re.sub(r"[ \t]+", " ", ln).strip() for ln in s.splitlines()]
    s = " ".join(ln for ln in lines if ln)
    s = _LEAD_Q1.sub("", s)
    s = _LEAD_Q2.sub("", s)
    return s.strip().lower()


def _norm_type(qtype: Any) -> str:
    t = str(qtype or "").strip().lower()
    if t in ("single", "单选"):
        return "choice"
    if t in ("多选",):
        return "multi"
    return t if t in QUESTION_TYPES else "choice"


def fingerprint(course_id: str, qtype: str, stem: str, options: list[dict]) -> str:
    """题目指纹 = 课程 + 题型 + 保真题干 + 排序后的选项文本多重集。

    选项必须排序：同一道题换序后应当得到同一个指纹；
    屏幕去重键恰好相反（客户端那个要带顺序），两者不能混用。
    """
    payload = [
        course_id,
        qtype,
        strict_norm(stem),
        sorted(strict_norm(o.get("text", "")) for o in options),
    ]
    raw = json.dumps(payload, ensure_ascii=False, separators=(",", ":"))
    return hashlib.sha256(raw.encode("utf-8")).hexdigest()


def _option_id(norm: str, used: set[str]) -> str:
    base = "o_" + hashlib.sha1(norm.encode("utf-8")).hexdigest()[:12]
    oid = base
    i = 2
    while oid in used:
        oid = f"{base}_{i}"
        i += 1
    used.add(oid)
    return oid


# ============================================================ 课程与权限

def list_courses(user: dict) -> list[dict]:
    ensure_schema()
    rows = query_all("SELECT * FROM qa_courses WHERE enabled = 1 ORDER BY sort ASC, id ASC")
    return [{"id": r["id"], "name": r["name"]} for r in rows if can_access(r, user)]


def get_course(course_id: str):
    ensure_schema()
    if not course_id:
        return None
    return query_one("SELECT * FROM qa_courses WHERE id = ?", (course_id,))


def can_access(course, user: dict) -> bool:
    if course is None or not int(course["enabled"] or 0):
        return False

    if user.get("is_admin"):
        return True

    if (course["visibility"] or "all") == "all":
        return True

    uid = int(user.get("id") or 0)
    if uid <= 0:
        return False

    return bool(query_one(
        "SELECT 1 FROM qa_course_grants WHERE course_id = ? AND user_id = ?",
        (course["id"], uid),
    ))


# ============================================================ 请求校验

def _ui_tail(text: str) -> str:
    lines = [ln.strip() for ln in (text or "").splitlines() if ln.strip()]
    if not lines:
        return ""
    last = lines[-1]
    if last in _UI_WORDS:
        return last

    # 同一行里「打印机   提交」这种把按钮拼到选项末尾的形态：
    # 只有按钮词前面有空白分隔才判，避免误伤「点击提交」这类合法选项文本。
    for word in _UI_WORDS:
        if last.endswith(word) and len(last) > len(word) and last[-len(word) - 1].isspace():
            return word

    # 多行时才做后缀判断：单行选项本身就叫「确认」的情况放行，
    # 只有「打印机\n提交」这种把按钮吞进选项的形态才拦。
    if len(lines) > 1 and len(last) <= 12 and _UI_TAIL.search(last):
        return last
    return ""


def validate_question(qtype: Any, stem: Any, options: Any) -> tuple[Optional[dict], str]:
    """结构白名单。客户端说「高质量」不算数，服务端再验一遍。"""
    t = _norm_type(qtype)
    text = str(stem or "").strip()

    if len(strict_norm(text)) < 4:
        return None, "题干过短"
    if len(text) > MAX_STEM_CHARS:
        return None, "题干过长"

    tail = _ui_tail(text)
    if tail:
        return None, f"题干末尾疑似界面按钮（{tail}）"

    if not isinstance(options, list):
        options = []
    if len(options) > MAX_OPTIONS:
        return None, "选项过多"

    clean: list[dict] = []
    seen: set[str] = set()

    for raw in options:
        if not isinstance(raw, dict):
            return None, "选项格式不正确"
        label = str(raw.get("label") or raw.get("key") or "").strip().upper()
        body = str(raw.get("text") or "").strip()

        if not label:
            return None, "选项缺少标签"
        if label in seen:
            return None, f"选项标签重复（{label}）"
        seen.add(label)
        if not body:
            return None, f"选项 {label} 内容为空"
        if len(body) > MAX_OPTION_CHARS:
            return None, f"选项 {label} 过长"

        tail = _ui_tail(body)
        if tail:
            return None, f"选项 {label} 末尾疑似界面按钮（{tail}）"

        clean.append({"label": label, "text": body})

    if t in ("choice", "multi", "judge") and len(clean) < 2:
        return None, "选项不足两项"
    if t == "judge" and len(clean) != 2:
        return None, "判断题需要完整的真假两项"

    for i, opt in enumerate(clean):
        expected = chr(ord("A") + i)
        if opt["label"] != expected:
            return None, f"选项标签不连续（缺少 {expected}）"

    return {"type": t, "stem": text, "options": clean}, ""


# ============================================================ 响应结构

def _response(
    state: str,
    *,
    source: str = "",
    question_id: int = 0,
    revision_id: int = 0,
    capture_id: str = "",
    request_id: str = "",
    answer_texts: Optional[list[str]] = None,
    screen_labels: Optional[list[str]] = None,
    review_status: str = "",
    save_status: str = "",
    detail: str = "",
    score: float = 0.0,
    confidence: float = 0.0,
    retryable: bool = False,
) -> dict:
    return {
        "state": state,
        "source": source,
        "question_id": question_id,
        "revision_id": revision_id,
        "capture_id": capture_id,
        "request_id": request_id,
        "answer_texts": answer_texts or [],
        "screen_labels": screen_labels or [],
        "review_status": review_status,
        "save_status": save_status,
        "detail": detail,
        "score": round(float(score or 0), 4),
        "confidence": round(float(confidence or 0), 3),
        "retryable": bool(retryable),
    }


def _remember(request_id: str, user: dict, course_id: str, capture_id: str,
              response: dict) -> None:
    if not request_id:
        return
    try:
        execute(
            "INSERT OR REPLACE INTO qa_resolve_log "
            "(request_id, user_id, course_id, capture_id, state, response, created_at) "
            "VALUES (?,?,?,?,?,?,?)",
            (request_id, int(user.get("id") or 0), course_id, capture_id,
             response.get("state") or "", json.dumps(response, ensure_ascii=False), now_ms()),
        )
    except Exception as exc:                       # noqa: BLE001
        log.warning("resolve 幂等记录失败：%s", exc)


def _load_options(question_id: int) -> list:
    return query_all(
        "SELECT * FROM qa_options_v2 WHERE question_id = ? ORDER BY sort ASC, id ASC",
        (question_id,),
    )


def _current_revision(row) -> Optional[Any]:
    rid = int(row["current_revision_id"] or 0)
    if not rid:
        return query_one(
            "SELECT * FROM qa_answer_revisions WHERE question_id = ? ORDER BY id DESC LIMIT 1",
            (row["id"],),
        )
    return query_one("SELECT * FROM qa_answer_revisions WHERE id = ?", (rid,))


def _json_list(raw: Any) -> list:
    try:
        value = json.loads(raw or "[]")
        return value if isinstance(value, list) else []
    except (ValueError, TypeError):
        return []


# ============================================================ 选项映射

def _map_exact(question_id: int, revision, screen_options: list[dict]) -> tuple[Optional[dict], str]:
    """精确指纹命中：选项文本多重集完全一致，直接按文本定位。"""
    answer_ids = _json_list(revision["answer_option_ids"])
    if not answer_ids:
        texts = [str(t) for t in _json_list(revision["answer_texts"])]
        if texts:
            return {"screen_labels": [], "answer_texts": texts}, ""
        return None, "题库答案为空"

    db_options = _load_options(question_id)
    by_norm: dict[str, list[str]] = {}
    by_id = {}
    for opt in db_options:
        by_norm.setdefault(opt["norm"], []).append(str(opt["option_id"]))
        by_id[str(opt["option_id"])] = opt

    screen_by_norm: dict[str, list[dict]] = {}
    for opt in screen_options:
        screen_by_norm.setdefault(strict_norm(opt["text"]), []).append(opt)

    labels: list[str] = []
    texts: list[str] = []

    for oid in answer_ids:
        oid = str(oid)
        db_opt = by_id.get(oid)
        if db_opt is None:
            return None, "题库答案引用了不存在的选项"
        candidates = screen_by_norm.get(db_opt["norm"]) or []
        if len(candidates) != 1:
            return None, f"选项「{db_opt['text']}」在屏幕上无法唯一确定"
        labels.append(candidates[0]["label"])
        texts.append(candidates[0]["text"])

    return {"screen_labels": labels, "answer_texts": texts}, ""


def _option_sim(a: str, b: str) -> float:
    """数字/带单位选项必须严格相等。

    短文本走编辑距离时，「10」和「100」能拿到 0.667，刚好越过 0.6 的匹配线；
    对这种选项宁可判失败，也不能把答案映射到另一个数字上。
    """
    if _NUM_UNIT.fullmatch(a) or _NUM_UNIT.fullmatch(b):
        return 1.0 if a == b else 0.0
    return Q.option_similarity(a, b)


def _assign_options(db_norms: list[str], screen_norms: list[str]):
    """最大权重一对一匹配，和选项顺序无关。

    返回 (db_index → screen_index, 平均分, 相似度矩阵, 候选排列)。
    选项 ≤6 个时穷举全排列，这样才能检查「次优映射会不会改变答案」；
    更多选项退回贪心，并要求平均分更高。
    """
    n = len(db_norms)
    if n == 0 or n != len(screen_norms):
        return None

    sim = [[_option_sim(d, s) for s in screen_norms] for d in db_norms]

    if n <= 6:
        scored = []
        for perm in itertools.permutations(range(n)):
            total = sum(sim[i][perm[i]] for i in range(n))
            scored.append((total, perm))
        scored.sort(key=lambda item: item[0], reverse=True)

        top_total, top = scored[0]
        weak = min(sim[i][top[i]] for i in range(n))
        avg = top_total / n
        if weak < 0.60 or avg < 0.72:
            return None

        if len(scored) > 1:
            second_total = scored[1][0]
            # 两套映射得分几乎一样，说明选项本身分不开（增大/增加/减少/减小）。
            if top_total - second_total < 0.04 * n:
                return None

        return {i: top[i] for i in range(n)}, avg, sim, scored[:8]

    pairs = sorted(
        ((sim[i][j], i, j) for i in range(n) for j in range(n)),
        reverse=True,
    )
    mapping: dict[int, int] = {}
    used: set[int] = set()
    for score, i, j in pairs:
        if score < 0.60:
            break
        if i in mapping or j in used:
            continue
        mapping[i] = j
        used.add(j)

    if len(mapping) != n:
        return None

    avg = sum(sim[i][mapping[i]] for i in range(n)) / n
    if avg < 0.78:
        return None

    return mapping, avg, sim, []


def _map_fuzzy(question_id: int, revision, screen_options: list[dict],
               assignment: dict[int, int], sim: list[list[float]],
               ranked: list) -> tuple[Optional[dict], str]:
    answer_ids = _json_list(revision["answer_option_ids"])
    if not answer_ids:
        texts = [str(t) for t in _json_list(revision["answer_texts"])]
        if texts:
            return {"screen_labels": [], "answer_texts": texts}, ""
        return None, "题库答案为空"

    db_options = _load_options(question_id)
    index_of = {str(opt["option_id"]): i for i, opt in enumerate(db_options)}

    labels: list[str] = []
    texts: list[str] = []

    for oid in answer_ids:
        idx = index_of.get(str(oid))
        if idx is None or idx not in assignment:
            return None, "题库答案无法映射到当前选项"
        screen_idx = assignment[idx]
        screen = screen_options[screen_idx]

        best = sim[idx][screen_idx]
        second = max((sim[idx][j] for j in range(len(screen_options)) if j != screen_idx), default=0.0)
        if best - second < 0.12 and best < 0.90:
            return None, f"选项「{screen['text']}」与另一个选项太接近，无法确认"

        # 次优排列如果给这个答案换了位置，也不许命中。
        if ranked:
            top_total = ranked[0][0]
            for total, perm in ranked[1:]:
                if top_total - total > 0.03 * len(db_options):
                    break
                if perm[idx] != screen_idx:
                    return None, "选项存在多种同样合理的对应关系"

        labels.append(screen["label"])
        texts.append(screen["text"])

    return {"screen_labels": labels, "answer_texts": texts}, ""


# ============================================================ 检索

def _critical_conflict(a: str, b: str) -> bool:
    """否定词、数字/单位或比较符不一致时，禁止模糊命中。"""
    if {w for w in _NEG_WORDS if w in a} != {w for w in _NEG_WORDS if w in b}:
        return True

    def numeric(text: str) -> list:
        return sorted(
            (num, (unit or "").lower())
            for num, unit in _NUM_UNIT.findall(text)
        )

    if numeric(a) != numeric(b):
        return True

    if set(_CMP.findall(a)) != set(_CMP.findall(b)):
        return True

    return False


def _fragile(options: list[dict]) -> bool:
    return any(p in (o.get("text") or "") for o in options for p in _FRAGILE)


def _remember_variant(question_id: int, stem_norm: str) -> None:
    if not stem_norm:
        return
    count = query_one(
        "SELECT COUNT(*) AS c FROM qa_variants_v2 WHERE question_id = ?", (question_id,),
    )["c"]
    if int(count or 0) >= 50:
        return
    if query_one(
        "SELECT id FROM qa_variants_v2 WHERE question_id = ? AND stem_norm = ? LIMIT 1",
        (question_id, stem_norm),
    ):
        return
    execute(
        "INSERT INTO qa_variants_v2 (question_id, stem_norm) VALUES (?,?)",
        (question_id, stem_norm),
    )


def _fuzzy_find(course_id: str, clean: dict, current_fp: str) -> Optional[dict]:
    """课程内模糊召回 + 逐候选校验。只从 verified 里找。"""
    stem_norm = Q.normalize(clean["stem"])
    strict = strict_norm(clean["stem"])

    rows = query_all(
        "SELECT * FROM qa_questions_v2 "
        "WHERE course_id = ? AND type = ? AND status = 'verified' AND stem_head = ? "
        "ORDER BY id DESC LIMIT 80",
        (course_id, clean["type"], strict[:8]),
    )

    if len(rows) < 5:
        total = query_one(
            "SELECT COUNT(*) AS c FROM qa_questions_v2 "
            "WHERE course_id = ? AND type = ? AND status = 'verified'",
            (course_id, clean["type"]),
        )["c"]
        if int(total or 0) <= 5000:
            rows = query_all(
                "SELECT * FROM qa_questions_v2 "
                "WHERE course_id = ? AND type = ? AND status = 'verified' "
                "ORDER BY id DESC LIMIT 5000",
                (course_id, clean["type"]),
            )

    if not rows:
        return None

    variants: dict[int, list[str]] = {}
    ids = [int(r["id"]) for r in rows]
    for start in range(0, len(ids), 400):
        chunk = ids[start:start + 400]
        marks = ",".join("?" * len(chunk))
        for row in query_all(
            f"SELECT question_id, stem_norm FROM qa_variants_v2 WHERE question_id IN ({marks})",
            chunk,
        ):
            variants.setdefault(int(row["question_id"]), []).append(row["stem_norm"] or "")

    scored: list[dict] = []

    for row in rows:
        if row["fingerprint"] == current_fp:
            continue

        db_stem_norm = row["stem_norm"] or ""
        stem_sim = Q.dice(stem_norm, db_stem_norm)
        for variant in variants.get(int(row["id"]), ()):
            stem_sim = max(stem_sim, Q.dice(stem_norm, variant))

        if stem_sim < 0.80:
            continue
        if _critical_conflict(strict, strict_norm(row["stem"])):
            continue

        revision = _current_revision(row)
        if revision is None or review_status_of(revision) != "verified":
            continue

        db_options = _load_options(row["id"])
        screen_options = clean["options"]

        if _fragile([{"text": o["text"]} for o in db_options]) or _fragile(screen_options):
            continue

        assignment = None
        opt_score = 1.0

        if db_options:
            if len(db_options) != len(screen_options):
                continue
            if any(not (o["norm"] or "") for o in db_options) or any(not strict_norm(o["text"]) for o in screen_options):
                continue
            assignment = _assign_options(
                [o["norm"] for o in db_options],
                [strict_norm(o["text"]) for o in screen_options],
            )
            if assignment is None:
                continue
            mapping, opt_score, sim, ranked = assignment
            mapped, reason = _map_fuzzy(row["id"], revision, screen_options, mapping, sim, ranked)
            if mapped is None:
                continue
        else:
            if len(screen_options) != 0:
                continue
            mapped, reason = _map_exact(row["id"], revision, screen_options)

        if mapped is None:
            continue

        score = 0.7 * stem_sim + 0.3 * opt_score
        if score < 0.92:
            continue

        scored.append({
            "row": row,
            "revision": revision,
            "mapped": mapped,
            "score": score,
            "stem_sim": stem_sim,
            "opt_score": opt_score,
        })

    if not scored:
        return None

    scored.sort(key=lambda item: item["score"], reverse=True)
    best = scored[0]
    if len(scored) > 1 and best["score"] - scored[1]["score"] < 0.06:
        return None

    return best


def review_status_of(revision) -> str:
    try:
        return str(revision["review_status"] or "")
    except (IndexError, KeyError):
        return ""


# ============================================================ 主流程

def resolve(payload: dict, user: dict) -> dict:
    ensure_schema()
    started = time.time()

    course_id = str(payload.get("course_id") or "").strip()
    request_id = str(payload.get("request_id") or "").strip()[:MAX_REQUEST_ID]
    capture_id = str(payload.get("capture_id") or "").strip()[:MAX_REQUEST_ID]

    course = get_course(course_id)
    if course is None or not int(course["enabled"] or 0):
        return _response("unavailable", detail="课程不存在或已停用",
                         capture_id=capture_id, request_id=request_id)

    if not can_access(course, user):
        return _response("unavailable", detail="没有该课程的访问权限",
                         capture_id=capture_id, request_id=request_id)

    # 先把上次没写成功的答案补上，失败不影响本次作答。
    try:
        drain_outbox(3)
    except Exception as exc:                       # noqa: BLE001
        log.warning("outbox 重试失败：%s", exc)

    clean, reason = validate_question(
        payload.get("type"), payload.get("stem"), payload.get("options"),
    )
    if clean is None:
        resp = _response("needs_review", detail=reason,
                         capture_id=capture_id, request_id=request_id)
        _remember(request_id, user, course_id, capture_id, resp)
        return resp

    if request_id:
        row = query_one("SELECT * FROM qa_resolve_log WHERE request_id = ?", (request_id,))
        if row and int(row["user_id"] or 0) == int(user.get("id") or 0):
            try:
                return json.loads(row["response"])
            except (ValueError, TypeError):
                pass

    resp = _resolve_core(course, clean, request_id, capture_id, user, started)
    _remember(request_id, user, course_id, capture_id, resp)
    return resp


def _resolve_core(course, clean: dict, request_id: str, capture_id: str,
                  user: dict, started: float) -> dict:
    course_id = course["id"]
    fp = fingerprint(course_id, clean["type"], clean["stem"], clean["options"])

    def base(state: str, **kwargs) -> dict:
        kwargs.setdefault("capture_id", capture_id)
        kwargs.setdefault("request_id", request_id)
        return _response(state, **kwargs)

    # ---------- 1. 已核验：精确指纹 ----------
    row = query_one(
        "SELECT * FROM qa_questions_v2 WHERE course_id = ? AND fingerprint = ?",
        (course_id, fp),
    )
    if row is not None:
        revision = _current_revision(row)
        if row["status"] == "verified" and revision is not None and review_status_of(revision) == "verified":
            mapped, why = _map_exact(int(row["id"]), revision, clean["options"])
            if mapped is None:
                return base("needs_review", detail=why, question_id=int(row["id"]),
                            revision_id=int(revision["id"]), source="db")
            _count_hit(int(row["id"]))
            return base(
                "verified_hit", source="db_verified", question_id=int(row["id"]),
                revision_id=int(revision["id"]),
                answer_texts=mapped["answer_texts"], screen_labels=mapped["screen_labels"],
                review_status="verified", save_status="saved",
                detail=f"题库已核验 · {(time.time() - started) * 1000:.0f}ms",
                score=1.0, confidence=1.0,
            )

    # ---------- 2. 已核验：课程内模糊命中 ----------
    hit = _fuzzy_find(course_id, clean, fp)
    if hit is not None:
        row = hit["row"]
        _count_hit(int(row["id"]))
        _remember_variant(int(row["id"]), Q.normalize(clean["stem"]))
        return base(
            "verified_hit", source="db_verified", question_id=int(row["id"]),
            revision_id=int(hit["revision"]["id"]),
            answer_texts=hit["mapped"]["answer_texts"],
            screen_labels=hit["mapped"]["screen_labels"],
            review_status="verified", save_status="saved",
            detail=f"题库已核验 · 相似度 {hit['score']:.0%} · {(time.time() - started) * 1000:.0f}ms",
            score=hit["score"], confidence=hit["score"],
        )

    # ---------- 3. 待核验：只允许精确复用 ----------
    if row is not None:
        revision = _current_revision(row)
        if (row["status"] == "pending" and revision is not None
                and review_status_of(revision) == "pending"
                and _pending_usable(row, revision, user)):
            mapped, why = _map_exact(int(row["id"]), revision, clean["options"])
            if mapped is None:
                return base("needs_review", detail=why, question_id=int(row["id"]),
                            revision_id=int(revision["id"]), source="db")
            return base(
                "pending_hit", source="db_pending", question_id=int(row["id"]),
                revision_id=int(revision["id"]),
                answer_texts=mapped["answer_texts"], screen_labels=mapped["screen_labels"],
                review_status="pending", save_status="saved",
                detail="AI 参考 · 待核验",
                score=1.0, confidence=float(revision["confidence"] or 0),
            )

    # ---------- 4. AI ----------
    with _fingerprint_lock(f"{course_id}:{fp}"):
        # 等锁期间可能已经有别的请求写好了同一道题，再查一次。
        row = query_one(
            "SELECT * FROM qa_questions_v2 WHERE course_id = ? AND fingerprint = ?",
            (course_id, fp),
        )
        if row is not None:
            revision = _current_revision(row)
            if row["status"] == "verified" and revision is not None and review_status_of(revision) == "verified":
                mapped, why = _map_exact(int(row["id"]), revision, clean["options"])
                if mapped is not None:
                    _count_hit(int(row["id"]))
                    return base(
                        "verified_hit", source="db_verified", question_id=int(row["id"]),
                        revision_id=int(revision["id"]),
                        answer_texts=mapped["answer_texts"], screen_labels=mapped["screen_labels"],
                        review_status="verified", save_status="saved",
                        detail=f"题库已核验 · {(time.time() - started) * 1000:.0f}ms",
                        score=1.0, confidence=1.0,
                    )
            if (row["status"] == "pending" and revision is not None
                    and review_status_of(revision) == "pending"
                    and _pending_usable(row, revision, user)):
                mapped, why = _map_exact(int(row["id"]), revision, clean["options"])
                if mapped is not None:
                    return base(
                        "pending_hit", source="db_pending", question_id=int(row["id"]),
                        revision_id=int(revision["id"]),
                        answer_texts=mapped["answer_texts"], screen_labels=mapped["screen_labels"],
                        review_status="pending", save_status="saved",
                        detail="AI 参考 · 待核验", score=1.0,
                        confidence=float(revision["confidence"] or 0),
                    )

        model = _text_model()
        if not model:
            return base("unavailable", detail="后台还没有配置可用的 AI 模型",
                        retryable=False)

        parsed, error = _ask_ai(model, clean)
        if parsed is None:
            return base("unavailable", detail=error or "模型没有给出可用答案",
                        retryable=True)

        save_status = "saved"
        saved = None
        try:
            saved = _persist_ai(course_id, clean, parsed, str(model.get("model_name") or ""),
                                int(user.get("id") or 0))
        except Exception as exc:                   # noqa: BLE001
            log.warning("V2 入库失败：%s", exc)
            save_status = "not_saved"
            _enqueue_outbox(request_id, course_id, clean, parsed,
                            str(model.get("model_name") or ""),
                            int(user.get("id") or 0), str(exc))

        return base(
            "ai_answer", source="ai",
            question_id=int((saved or {}).get("question_id") or 0),
            revision_id=int((saved or {}).get("revision_id") or 0),
            answer_texts=parsed["answer_texts"],
            screen_labels=parsed.get("labels") or [],
            review_status=str((saved or {}).get("status") or "pending"),
            save_status=save_status,
            detail=("AI 作答 · 已写入待核验" if save_status == "saved"
                    else "AI 作答 · 本次未保存，稍后会自动补写"),
            confidence=float(parsed.get("confidence") or 0),
        )


def _count_hit(question_id: int) -> None:
    try:
        execute(
            "UPDATE qa_questions_v2 SET hit_count = hit_count + 1 WHERE id = ?",
            (question_id,),
        )
    except Exception as exc:                       # noqa: BLE001
        log.warning("命中计数失败：%s", exc)


def _pending_usable(row, revision, user: dict) -> bool:
    """待核验答案能不能复用。

    默认只复用「可复用」的答案；低可信答案只给当初问出它的人看，
    不扩散给其他用户。
    """
    if int(revision["reusable"] or 0) == 1:
        return True

    author = int(row["created_by"] or 0)
    return author > 0 and author == int(user.get("id") or 0)


def _text_model() -> Optional[dict]:
    """文本作答优先用非多模态模型，避免把纯文本题发给只会看图的模型。"""
    rows = query_all(
        "SELECT * FROM qa_models WHERE enabled = 1 ORDER BY sort ASC, id ASC",
    )
    if not rows:
        return None

    for row in rows:
        if str(row["role"] or "").lower() != "vision":
            return dict(row)

    return dict(rows[0])


# ============================================================ 并发合并

_locks_guard = threading.Lock()
_locks: dict[str, threading.Lock] = {}


@contextmanager
def _fingerprint_lock(key: str):
    with _locks_guard:
        lock = _locks.setdefault(key, threading.Lock())
    lock.acquire()
    try:
        yield
    finally:
        lock.release()
        with _locks_guard:
            if not lock.locked() and key in _locks and _locks[key] is lock:
                # 只在线程数很小的时候做清理，避免无界增长。
                if len(_locks) > 2048:
                    _locks.pop(key, None)


# ============================================================ AI

_AI_JSON_HINT = (
    "只输出 JSON，不要 markdown 代码块，不要任何前后缀解释。"
    '格式：{"type":"choice|multi|judge|fill|short","answer_letter":"A",'
    '"answer_text":"...","explain":"不超过40字","confidence":0.0-1.0}'
)


def _ask_ai(model: dict, clean: dict) -> tuple[Optional[dict], str]:
    try:
        prompt = Q.build_prompt(clean["type"], clean["stem"], clean["options"])
    except Exception:                              # noqa: BLE001
        prompt = (
            f"题目类型：{clean['type']}\n题干：{clean['stem']}\n选项：\n"
            + "\n".join(f"{o['label']}. {o['text']}" for o in clean["options"])
            + "\n\n" + _AI_JSON_HINT
        )

    content, error = _call_model_once(model, [{"role": "user", "content": prompt}])
    if content is None:
        return None, error

    parsed = Q.parse_ai_json(content)
    if parsed is None:
        return None, "模型没有返回可解析的 JSON"

    return _sanitize_ai(parsed, clean)


def _sanitize_ai(parsed: dict, clean: dict) -> tuple[Optional[dict], str]:
    """把模型输出钉死在给定的临时选项标签上。"""
    qtype = _norm_type(parsed.get("type") or clean["type"])
    labels = [o["label"] for o in clean["options"]]
    by_label = {o["label"]: o for o in clean["options"]}

    raw_letter = str(parsed.get("answer_letter") or "").strip().upper()
    text = str(parsed.get("answer_text") or "").strip()

    try:
        confidence = float(parsed.get("confidence") or 0)
    except (TypeError, ValueError):
        confidence = 0.0
    confidence = max(0.0, min(1.0, confidence))

    # 「AC」这种没分隔符的多选
    if len(raw_letter) > 1 and raw_letter.isalpha() and "," not in raw_letter and len(labels) > 2:
        raw_letter = ",".join(raw_letter)

    chosen = [k for k in Q.split_keys(raw_letter) if k in by_label]

    # 判断题：模型可能给 T/F，映射到「正确/错误」那一项
    if qtype == "judge" and len(labels) == 2 and not chosen:
        want = None
        if raw_letter in ("T", "TRUE", "对", "正确"):
            want = "对"
        elif raw_letter in ("F", "FALSE", "错", "错误"):
            want = "错"
        if want:
            for opt in clean["options"]:
                if Q._norm_option(opt["text"], opt["label"]) == want:  # noqa: SLF001
                    chosen = [opt["label"]]
                    break

    # 字母缺失/不合法时，用答案文本反定位（要求最佳明显高于次佳）
    if labels and not chosen and text:
        scored = sorted(
            ((Q.option_similarity(Q.normalize(text), Q.normalize(o["text"])), o["label"])
             for o in clean["options"]),
            reverse=True,
        )
        if scored and scored[0][0] >= 0.75:
            second = scored[1][0] if len(scored) > 1 else 0.0
            if scored[0][0] >= 0.92 or scored[0][0] - second >= 0.12:
                chosen = [scored[0][1]]

    chosen = list(dict.fromkeys(chosen))

    if labels:
        if not chosen:
            return None, "模型答案不在给定选项内"
        if qtype == "multi" and len(chosen) < 2:
            # 多选只给一个也算合法，但降置信，并且不让它进入他人复用池。
            confidence = min(confidence, 0.49)
        answer_texts = [by_label[k]["text"] for k in chosen]
        return {
            "labels": chosen,
            "answer_texts": answer_texts,
            "confidence": confidence,
            "explain": str(parsed.get("explain") or "")[:200],
            "type": qtype,
        }, ""

    # 无选项题（填空/简答）
    if not text:
        text = str(parsed.get("answer_text") or "").strip()
    if not text:
        return None, "模型没有给出答案正文"
    return {
        "labels": [],
        "answer_texts": [text],
        "confidence": confidence,
        "explain": str(parsed.get("explain") or "")[:200],
        "type": qtype,
    }, ""


def _call_model_once(model: dict, messages: list[dict]) -> tuple[Optional[str], str]:
    try:
        import requests
    except ImportError:
        return None, "服务端缺少 requests 库"

    base = str(model.get("base_url") or "").rstrip("/")
    key = str(model.get("api_key") or "").strip()
    name = str(model.get("model_name") or "")

    if not base or not key:
        return None, "模型未配置 base_url 或 api_key"

    body = {
        "model": name,
        "messages": messages,
        "stream": False,
        # 带思考过程的模型会先消耗一段 reasoning；额度太小会出现「有响应但正文为空」。
        "max_tokens": 2000,
        "temperature": 0.1,
    }

    try:
        resp = requests.post(
            base + "/chat/completions",
            json=body,
            timeout=(4, 40),
            headers={"Authorization": f"Bearer {key}", "Content-Type": "application/json"},
        )
    except requests.Timeout:
        return None, "AI 接口超时"
    except Exception as exc:                       # noqa: BLE001
        return None, f"AI 调用异常：{exc}"

    if resp.status_code != 200:
        return None, f"AI 接口返回 HTTP {resp.status_code}"

    try:
        data = resp.json()
    except (ValueError, TypeError):
        return None, "AI 返回内容无法解析"

    content = ""
    try:
        content = str(((data.get("choices") or [{}])[0].get("message") or {}).get("content") or "")
    except (AttributeError, IndexError, TypeError):
        content = ""

    if not content.strip():
        return None, "模型没有返回内容"
    return content, ""


# ============================================================ 写入

def _persist_ai(course_id: str, clean: dict, parsed: dict, model_name: str,
                user_id: int) -> Optional[dict]:
    """幂等写入待核验题与答案。

    - 同课程同指纹只保留一道题；
    - 同一答案重复写入不再新增 revision；
    - 不同答案 → conflict，退出自动复用；
    - 已 verified 的题不被后来的 AI 覆盖。
    """
    fp = fingerprint(course_id, clean["type"], clean["stem"], clean["options"])
    now = now_ms()

    with cursor() as cur:
        row = cur.execute(
            "SELECT * FROM qa_questions_v2 WHERE course_id = ? AND fingerprint = ?",
            (course_id, fp),
        ).fetchone()

        if row is None:
            qid = cur.execute(
                "INSERT INTO qa_questions_v2 "
                "(course_id, type, stem, stem_norm, stem_head, fingerprint, status, "
                " hit_count, version, created_by, created_at, updated_at) "
                "VALUES (?,?,?,?,?,?, 'pending', 0, 1, ?, ?, ?)",
                (course_id, clean["type"], clean["stem"], Q.normalize(clean["stem"]),
                 strict_norm(clean["stem"])[:8], fp, user_id or None, now, now),
            ).lastrowid

            used: set[str] = set()
            option_ids: list[str] = []
            for i, opt in enumerate(clean["options"]):
                norm = strict_norm(opt["text"])
                oid = _option_id(norm, used)
                option_ids.append(oid)
                cur.execute(
                    "INSERT INTO qa_options_v2 "
                    "(question_id, option_id, label, text, norm, sort) VALUES (?,?,?,?,?,?)",
                    (qid, oid, opt["label"], opt["text"], norm, i),
                )

            answer_ids = _labels_to_option_ids(clean["options"], option_ids, parsed["labels"])
            if answer_ids is None:
                raise ValueError("模型答案无法映射到选项")

            rev = cur.execute(
                "INSERT INTO qa_answer_revisions "
                "(question_id, version, answer_option_ids, answer_texts, source, model, "
                " confidence, reusable, review_status, created_at) "
                "VALUES (?,?,?,?,?,?,?,?,?,?)",
                (qid, 1, json.dumps(answer_ids, ensure_ascii=False),
                 json.dumps(parsed["answer_texts"], ensure_ascii=False),
                 "ai", model_name, float(parsed.get("confidence") or 0),
                 1 if float(parsed.get("confidence") or 0) >= 0.5 else 0,
                 "pending", now),
            ).lastrowid

            cur.execute(
                "UPDATE qa_questions_v2 SET current_revision_id = ?, updated_at = ? WHERE id = ?",
                (rev, now, qid),
            )

            return {"question_id": qid, "revision_id": rev, "status": "pending"}

        qid = int(row["id"])
        status = str(row["status"] or "pending")

        if status == "verified":
            # 已核验的题不能被 AI 结果覆盖；调用方会继续用 AI 的答案回给本人，
            # 但题库里那条不动。
            return {"question_id": qid, "revision_id": int(row["current_revision_id"] or 0),
                    "status": "verified"}

        db_options = cur.execute(
            "SELECT * FROM qa_options_v2 WHERE question_id = ? ORDER BY sort ASC, id ASC",
            (qid,),
        ).fetchall()

        by_norm: dict[str, list] = {}
        for opt in db_options:
            by_norm.setdefault(str(opt["norm"]), []).append(opt)

        answer_ids: list[str] = []
        for label in parsed["labels"]:
            opt = next((o for o in clean["options"] if o["label"] == label), None)
            if opt is None:
                raise ValueError("模型答案标签不存在")
            matches = by_norm.get(strict_norm(opt["text"])) or []
            if len(matches) != 1:
                raise ValueError(f"选项「{opt['text']}」在题库中无法唯一确定")
            answer_ids.append(str(matches[0]["option_id"]))

        current = cur.execute(
            "SELECT * FROM qa_answer_revisions WHERE question_id = ? ORDER BY id DESC LIMIT 1",
            (qid,),
        ).fetchone()

        same = False
        if current is not None:
            same = sorted(_json_list(current["answer_option_ids"])) == sorted(answer_ids)

        if same:
            cur.execute("UPDATE qa_questions_v2 SET updated_at = ? WHERE id = ?", (now, qid))
            return {"question_id": qid, "revision_id": int(current["id"]),
                    "status": status}

        version = int(row["version"] or 1) + 1
        new_status = "conflict" if (current is not None and not same) else "pending"
        rev = cur.execute(
            "INSERT INTO qa_answer_revisions "
            "(question_id, version, answer_option_ids, answer_texts, source, model, "
            " confidence, reusable, review_status, created_at) "
            "VALUES (?,?,?,?,?,?,?,?,?,?)",
            (qid, version, json.dumps(answer_ids, ensure_ascii=False),
             json.dumps(parsed["answer_texts"], ensure_ascii=False),
             "ai", model_name, float(parsed.get("confidence") or 0),
             1 if float(parsed.get("confidence") or 0) >= 0.5 else 0,
             "conflict" if new_status == "conflict" else "pending", now),
        ).lastrowid

        cur.execute(
            "UPDATE qa_questions_v2 SET status = ?, current_revision_id = ?, version = ?, "
            "updated_at = ? WHERE id = ?",
            (new_status, rev, version, now, qid),
        )

        return {"question_id": qid, "revision_id": rev, "status": new_status}


def _labels_to_option_ids(options: list[dict], option_ids: list[str],
                          labels: list[str]) -> Optional[list[str]]:
    by_label = {
        o["label"]: oid
        for o, oid in zip(options, option_ids)
    }
    out = []
    for label in labels:
        oid = by_label.get(label)
        if oid is None:
            return None
        out.append(oid)
    return out


def import_verified(course_id: str, qtype: str, stem: str, options: list[dict],
                    answer_labels: list[str], source: str = "import") -> dict:
    """迁移/人工录入用：直接写入一条 verified 答案。

    只接受已经通过结构校验、且答案能落到选项上的数据；
    调用方（migrate_v2）负责排除只有字母、没有答案文本的历史记录。
    """
    ensure_schema()

    clean, reason = validate_question(qtype, stem, options)
    if clean is None:
        raise ValueError(reason)

    labels = [str(x).upper() for x in answer_labels]
    by_label = {o["label"]: o for o in clean["options"]}
    if any(k not in by_label for k in labels):
        raise ValueError("答案不在选项内")

    fp = fingerprint(course_id, clean["type"], clean["stem"], clean["options"])
    now = now_ms()

    with cursor() as cur:
        row = cur.execute(
            "SELECT * FROM qa_questions_v2 WHERE course_id = ? AND fingerprint = ?",
            (course_id, fp),
        ).fetchone()

        if row is not None and str(row["status"]) == "verified":
            return {"question_id": int(row["id"]), "revision_id": int(row["current_revision_id"] or 0),
                    "skipped": True}

        if row is None:
            qid = cur.execute(
                "INSERT INTO qa_questions_v2 "
                "(course_id, type, stem, stem_norm, stem_head, fingerprint, status, "
                " hit_count, version, created_by, created_at, updated_at) "
                "VALUES (?,?,?,?,?,?, 'verified', 0, 1, NULL, ?, ?)",
                (course_id, clean["type"], clean["stem"], Q.normalize(clean["stem"]),
                 strict_norm(clean["stem"])[:8], fp, now, now),
            ).lastrowid
            used: set[str] = set()
            all_ids = []
            for i, opt in enumerate(clean["options"]):
                norm = strict_norm(opt["text"])
                oid = _option_id(norm, used)
                all_ids.append(oid)
                cur.execute(
                    "INSERT INTO qa_options_v2 "
                    "(question_id, option_id, label, text, norm, sort) VALUES (?,?,?,?,?,?)",
                    (qid, oid, opt["label"], opt["text"], norm, i),
                )
            chosen_ids = _labels_to_option_ids(clean["options"], all_ids, labels)
            if chosen_ids is None:
                raise ValueError("答案不在选项内")
        else:
            qid = int(row["id"])
            db_options = cur.execute(
                "SELECT * FROM qa_options_v2 WHERE question_id = ? ORDER BY sort ASC, id ASC",
                (qid,),
            ).fetchall()
            by_norm: dict[str, list] = {}
            for opt in db_options:
                by_norm.setdefault(str(opt["norm"]), []).append(opt)
            chosen_ids = []
            for label in labels:
                norm = strict_norm(by_label[label]["text"])
                matches = by_norm.get(norm) or []
                if len(matches) != 1:
                    raise ValueError(f"选项「{by_label[label]['text']}」在题库中无法唯一确定")
                chosen_ids.append(str(matches[0]["option_id"]))
            chosen_ids = list(dict.fromkeys(chosen_ids))

        chosen = [by_label[k]["text"] for k in labels]
        version = int(row["version"] or 1) + 1 if row is not None else 1

        rev = cur.execute(
            "INSERT INTO qa_answer_revisions "
            "(question_id, version, answer_option_ids, answer_texts, source, model, "
            " confidence, reusable, review_status, created_at) "
            "VALUES (?,?,?,?,?, '', 1, 1, 'verified', ?)",
            (qid, version, json.dumps(chosen_ids, ensure_ascii=False),
             json.dumps(chosen, ensure_ascii=False), source, now),
        ).lastrowid

        cur.execute(
            "UPDATE qa_questions_v2 SET status = 'verified', current_revision_id = ?, "
            "version = ?, updated_at = ? WHERE id = ?",
            (rev, version, now, qid),
        )

    return {"question_id": qid, "revision_id": rev, "skipped": False}


# ============================================================ outbox

def _enqueue_outbox(request_id: str, course_id: str, clean: dict, parsed: dict,
                    model_name: str, user_id: int, error: str) -> None:
    payload = {
        "course_id": course_id,
        "clean": clean,
        "parsed": parsed,
        "model_name": model_name,
        "user_id": user_id,
        "request_id": request_id,
    }
    try:
        execute(
            "INSERT OR REPLACE INTO qa_outbox "
            "(request_id, payload, attempts, last_error, next_attempt, created_at) "
            "VALUES (?,?,0,?,?,?)",
            (request_id or f"auto-{now_ms()}", json.dumps(payload, ensure_ascii=False),
             error[:300], now_ms() + 30_000, now_ms()),
        )
    except Exception as exc:                       # noqa: BLE001
        log.warning("outbox 入队失败：%s", exc)


def drain_outbox(limit: int = 5) -> dict:
    """补写之前失败的答案。最多 5 次，之后留在表里供人工排查。"""
    ensure_schema()
    rows = query_all(
        "SELECT * FROM qa_outbox WHERE attempts < 5 AND next_attempt <= ? ORDER BY id ASC LIMIT ?",
        (now_ms(), max(1, min(limit, 20))),
    )

    done = 0
    failed = 0

    for row in rows:
        try:
            payload = json.loads(row["payload"])
            _persist_ai(
                str(payload["course_id"]), payload["clean"], payload["parsed"],
                str(payload.get("model_name") or ""), int(payload.get("user_id") or 0),
            )
            execute("DELETE FROM qa_outbox WHERE id = ?", (row["id"],))
            done += 1
        except Exception as exc:                   # noqa: BLE001
            failed += 1
            attempts = int(row["attempts"] or 0) + 1
            execute(
                "UPDATE qa_outbox SET attempts = ?, last_error = ?, next_attempt = ? WHERE id = ?",
                (attempts, str(exc)[:300], now_ms() + 60_000 * attempts, row["id"]),
            )

    return {"done": done, "failed": failed}


# ============================================================ 视觉转录

_TRANSCRIBE_PROMPT = (
    "你是 OCR 转录器，只负责把图片里的题目抄成结构化文本，不要作答。\n"
    "图片是一道题的截图，可能混着导航栏、按钮、广告、页码、水印，全部忽略。\n\n"
    "要求：\n"
    "1. 只输出 JSON，不要 markdown 代码块，不要前后缀解释。\n"
    '2. 格式：{"type":"choice|multi|judge|fill|short","stem":"题干全文",'
    '"options":[{"label":"A","text":"..."}],"confidence":0.0-1.0}\n'
    "3. stem 与 options 必须逐字抄图里的内容；换行合并成空格，不要改写、不要补全、不要编选项。\n"
    "4. 选项标签用图里的字母（A/B/C/D）；看不清就按出现顺序补 A、B、C，不要跳号。\n"
    "5. 判断题没有字母选项时，options 输出两项：A=正确、B=错误。\n"
    '6. 图里没有题目时，confidence 给 0，stem 留空。'
)


def transcribe(course_id: str, image: str, user: dict,
               model_id: Optional[str] = None) -> dict:
    ensure_schema()

    course = get_course(course_id)
    if course is None or not int(course["enabled"] or 0):
        return {"state": "unavailable", "detail": "课程不存在或已停用"}
    if not can_access(course, user):
        return {"state": "unavailable", "detail": "没有该课程的访问权限"}
    if not image:
        return {"state": "unavailable", "detail": "缺少图片"}

    model = Q.get_vision_model(model_id) if hasattr(Q, "get_vision_model") else Q.get_model(model_id)
    if not model:
        return {"state": "unavailable", "detail": "后台还没有配置可用的视觉模型"}

    messages = [{
        "role": "user",
        "content": [
            {"type": "text", "text": _TRANSCRIBE_PROMPT},
            {"type": "image_url", "image_url": {"url": image}},
        ],
    }]

    content, error = _call_model_once(model, messages)
    if content is None:
        return {"state": "unavailable", "detail": error or "视觉模型没有返回内容"}

    parsed = Q.parse_ai_json(content)
    if parsed is None:
        return {"state": "needs_review", "detail": "视觉模型没有返回可解析的 JSON"}

    qtype = _norm_type(parsed.get("type") or "choice")
    stem = str(parsed.get("stem") or "")
    raw_options = parsed.get("options")
    options = []
    if isinstance(raw_options, list):
        for i, opt in enumerate(raw_options):
            if not isinstance(opt, dict):
                continue
            label = str(opt.get("label") or opt.get("key") or chr(ord("A") + i)).strip().upper()
            text = str(opt.get("text") or "").strip()
            if text:
                options.append({"label": label, "text": text})

    clean, reason = validate_question(qtype, stem, options)
    if clean is None:
        return {"state": "needs_review", "detail": reason}

    try:
        confidence = float(parsed.get("confidence") or 0)
    except (TypeError, ValueError):
        confidence = 0.0

    return {
        "state": "transcribed",
        "type": clean["type"],
        "stem": clean["stem"],
        "options": clean["options"],
        "confidence": max(0.0, min(1.0, confidence)),
        "model": str(model.get("model_name") or ""),
        "detail": "",
    }


# ============================================================ 反馈

def feedback(payload: dict, user: dict) -> dict:
    ensure_schema()

    course_id = str(payload.get("course_id") or "").strip()
    course = get_course(course_id)
    if course is None or not int(course["enabled"] or 0):
        return {"ok": False, "detail": "课程不存在或已停用"}
    if not can_access(course, user):
        return {"ok": False, "detail": "没有该课程的访问权限"}

    try:
        qid = int(payload.get("question_id") or 0)
    except (TypeError, ValueError):
        qid = 0

    row = query_one(
        "SELECT * FROM qa_questions_v2 WHERE id = ? AND course_id = ?",
        (qid, course_id),
    )
    if row is None:
        return {"ok": False, "detail": "题目不存在"}

    kind = str(payload.get("kind") or "wrong").strip().lower()
    if kind not in ("wrong", "confirm"):
        return {"ok": False, "detail": "反馈类型不合法"}

    revision_id = int(payload.get("revision_id") or row["current_revision_id"] or 0)
    answer_ids = payload.get("answer_option_ids")
    if not isinstance(answer_ids, list):
        answer_ids = []

    valid_ids = {str(o["option_id"]) for o in _load_options(qid)}
    answer_ids = [str(x) for x in answer_ids if str(x) in valid_ids]

    fid = execute(
        "INSERT INTO qa_feedback "
        "(question_id, revision_id, user_id, kind, answer_option_ids, note, status, created_at) "
        "VALUES (?,?,?,?,?,?, 'open', ?)",
        (qid, revision_id, int(user.get("id") or 0), kind,
         json.dumps(answer_ids, ensure_ascii=False), str(payload.get("note") or "")[:500],
         now_ms()),
    )

    # 报错立即把题从「已核验」拉回冲突，停止继续扩散错误答案。
    # 管理员在后台核对后可以再改回 verified。
    if kind == "wrong" and str(row["status"]) == "verified":
        execute("UPDATE qa_questions_v2 SET status = 'conflict', updated_at = ? WHERE id = ?",
                (now_ms(), qid))
        execute(
            "UPDATE qa_answer_revisions SET review_status = 'conflict' "
            "WHERE question_id = ? AND review_status = 'verified'",
            (qid,),
        )

    return {"ok": True, "feedback_id": fid}


# ============================================================ 管理端

def admin_list_courses() -> list[dict]:
    ensure_schema()
    rows = query_all("SELECT * FROM qa_courses ORDER BY sort ASC, id ASC")
    out = []
    for row in rows:
        out.append({
            "id": row["id"],
            "name": row["name"],
            "enabled": bool(row["enabled"]),
            "visibility": row["visibility"],
            "sort": row["sort"],
        })
    return out


def save_course(course_id: str, name: str, enabled: bool = True,
                visibility: str = "all", sort: int = 0) -> None:
    ensure_schema()
    cid = str(course_id or "").strip()
    if not cid:
        raise ValueError("课程 ID 不能为空")
    if not re.fullmatch(r"[a-z0-9][a-z0-9_-]{0,63}", cid):
        raise ValueError("课程 ID 只能用小写字母、数字、下划线和短横线")
    if visibility not in ("all", "restricted"):
        visibility = "all"

    execute(
        "INSERT INTO qa_courses (id, name, enabled, visibility, sort, created_at, updated_at) "
        "VALUES (?,?,?,?,?,?,?) "
        "ON CONFLICT(id) DO UPDATE SET name=excluded.name, enabled=excluded.enabled, "
        "visibility=excluded.visibility, sort=excluded.sort, updated_at=excluded.updated_at",
        (cid, str(name or cid).strip(), 1 if enabled else 0, visibility,
         int(sort or 0), now_ms(), now_ms()),
    )


def delete_course(course_id: str) -> dict:
    ensure_schema()
    count = query_one(
        "SELECT COUNT(*) AS c FROM qa_questions_v2 WHERE course_id = ?", (course_id,),
    )["c"]
    if int(count or 0) > 0:
        execute("UPDATE qa_courses SET enabled = 0, updated_at = ? WHERE id = ?",
                (now_ms(), course_id))
        return {"ok": True, "disabled": True, "questions": int(count)}
    execute("DELETE FROM qa_course_grants WHERE course_id = ?", (course_id,))
    execute("DELETE FROM qa_courses WHERE id = ?", (course_id,))
    return {"ok": True, "disabled": False, "questions": 0}


def list_grants(course_id: str) -> list[int]:
    ensure_schema()
    rows = query_all(
        "SELECT user_id FROM qa_course_grants WHERE course_id = ? ORDER BY user_id",
        (course_id,),
    )
    return [int(r["user_id"]) for r in rows]


def set_grant(course_id: str, user_id: int, allowed: bool) -> None:
    ensure_schema()
    if allowed:
        execute(
            "INSERT OR IGNORE INTO qa_course_grants (course_id, user_id, created_at) VALUES (?,?,?)",
            (course_id, user_id, now_ms()),
        )
    else:
        execute(
            "DELETE FROM qa_course_grants WHERE course_id = ? AND user_id = ?",
            (course_id, user_id),
        )


def admin_list_questions(course_id: Optional[str] = None, status: Optional[str] = None,
                         limit: int = 100) -> list[dict]:
    ensure_schema()

    sql = "SELECT * FROM qa_questions_v2 WHERE 1=1"
    params: list[Any] = []
    if course_id:
        sql += " AND course_id = ?"
        params.append(course_id)
    if status:
        sql += " AND status = ?"
        params.append(status)
    sql += " ORDER BY id DESC LIMIT ?"
    params.append(max(1, min(limit, 500)))

    rows = query_all(sql, params)
    out = []
    for row in rows:
        revision = _current_revision(row)
        options = _load_options(int(row["id"]))
        out.append({
            "id": row["id"],
            "course_id": row["course_id"],
            "type": row["type"],
            "stem": row["stem"],
            "status": row["status"],
            "hit_count": row["hit_count"],
            "version": row["version"],
            "created_at": row["created_at"],
            "options": [
                {"option_id": o["option_id"], "label": o["label"], "text": o["text"]}
                for o in options
            ],
            "revision": ({
                "id": revision["id"],
                "version": revision["version"],
                "answer_option_ids": _json_list(revision["answer_option_ids"]),
                "answer_texts": _json_list(revision["answer_texts"]),
                "source": revision["source"],
                "model": revision["model"],
                "confidence": revision["confidence"],
                "reusable": bool(revision["reusable"]),
                "review_status": revision["review_status"],
                "created_at": revision["created_at"],
            } if revision is not None else None),
        })
    return out


def review_question(question_id: int, status: str, admin_id: int,
                    revision_id: Optional[int] = None,
                    answer_option_ids: Optional[list] = None) -> dict:
    ensure_schema()

    if status not in ("verified", "conflict", "rejected"):
        raise ValueError("非法状态")

    row = query_one("SELECT * FROM qa_questions_v2 WHERE id = ?", (question_id,))
    if row is None:
        raise ValueError("题目不存在")

    revision = None
    if revision_id:
        revision = query_one(
            "SELECT * FROM qa_answer_revisions WHERE id = ? AND question_id = ?",
            (revision_id, question_id),
        )
    if revision is None:
        revision = _current_revision(row)

    now = now_ms()

    # 管理员可以顺手改标准答案：按稳定 option_id 重建一条人工 revision。
    if status == "verified" and isinstance(answer_option_ids, list) and answer_option_ids:
        valid = {str(o["option_id"]) for o in _load_options(question_id)}
        ids = [str(x) for x in answer_option_ids if str(x) in valid]
        if not ids:
            raise ValueError("答案不在选项内")

        texts = []
        for opt in _load_options(question_id):
            if str(opt["option_id"]) in ids:
                texts.append(opt["text"])

        version = int(row["version"] or 1) + 1
        revision_id = execute(
            "INSERT INTO qa_answer_revisions "
            "(question_id, version, answer_option_ids, answer_texts, source, model, "
            " confidence, reusable, review_status, reviewed_by, reviewed_at, created_at) "
            "VALUES (?,?,?,?, 'manual', '', 1, 1, 'verified', ?, ?, ?)",
            (question_id, version, json.dumps(ids, ensure_ascii=False),
             json.dumps(texts, ensure_ascii=False), admin_id, now, now),
        )
        execute(
            "UPDATE qa_questions_v2 SET status = 'verified', current_revision_id = ?, "
            "version = ?, updated_at = ? WHERE id = ?",
            (revision_id, version, now, question_id),
        )
        return {"ok": True, "status": "verified", "revision_id": revision_id}

    if revision is not None:
        execute(
            "UPDATE qa_answer_revisions SET review_status = ?, reviewed_by = ?, reviewed_at = ? "
            "WHERE id = ?",
            (status, admin_id, now, revision["id"]),
        )

    execute(
        "UPDATE qa_questions_v2 SET status = ?, updated_at = ? WHERE id = ?",
        (status, now, question_id),
    )

    return {"ok": True, "status": status,
            "revision_id": int(revision["id"]) if revision is not None else 0}


def admin_list_feedback(status: Optional[str] = None, limit: int = 100) -> list[dict]:
    ensure_schema()
    sql = ("SELECT f.*, q.course_id, q.stem, q.status AS question_status "
           "FROM qa_feedback f LEFT JOIN qa_questions_v2 q ON q.id = f.question_id")
    params: list[Any] = []
    if status:
        sql += " WHERE f.status = ?"
        params.append(status)
    sql += " ORDER BY f.id DESC LIMIT ?"
    params.append(max(1, min(limit, 500)))

    out = []
    for row in query_all(sql, params):
        out.append({
            "id": row["id"],
            "question_id": row["question_id"],
            "revision_id": row["revision_id"],
            "course_id": row["course_id"],
            "stem": row["stem"],
            "question_status": row["question_status"],
            "user_id": row["user_id"],
            "kind": row["kind"],
            "note": row["note"],
            "status": row["status"],
            "created_at": row["created_at"],
        })
    return out


def handle_feedback(feedback_id: int, action: str, admin_id: int) -> dict:
    ensure_schema()
    if action not in ("resolved", "dismissed"):
        raise ValueError("非法操作")
    execute(
        "UPDATE qa_feedback SET status = ?, handled_by = ?, handled_at = ? WHERE id = ?",
        (action, admin_id, now_ms(), feedback_id),
    )
    return {"ok": True}


def stats(course_id: Optional[str] = None) -> dict:
    ensure_schema()

    where = " WHERE course_id = ?" if course_id else ""
    params: tuple = (course_id,) if course_id else ()

    total = query_one(f"SELECT COUNT(*) AS c FROM qa_questions_v2{where}", params)["c"]
    verified = query_one(
        f"SELECT COUNT(*) AS c FROM qa_questions_v2{where}{' AND' if where else ' WHERE'} status='verified'",
        params,
    )["c"]
    pending = query_one(
        f"SELECT COUNT(*) AS c FROM qa_questions_v2{where}{' AND' if where else ' WHERE'} status='pending'",
        params,
    )["c"]
    conflict = query_one(
        f"SELECT COUNT(*) AS c FROM qa_questions_v2{where}{' AND' if where else ' WHERE'} status='conflict'",
        params,
    )["c"]
    hits = query_one(
        f"SELECT IFNULL(SUM(hit_count),0) AS c FROM qa_questions_v2{where}", params,
    )["c"]

    open_feedback = query_one(
        "SELECT COUNT(*) AS c FROM qa_feedback WHERE status = 'open'",
    )["c"]

    states = {}
    for row in query_all(
        "SELECT state, COUNT(*) AS c FROM qa_resolve_log "
        "WHERE created_at >= ? GROUP BY state",
        (now_ms() - 7 * 24 * 3600 * 1000,),
    ):
        states[str(row["state"] or "")] = int(row["c"])

    return {
        "ok": True,
        "total": int(total or 0),
        "verified": int(verified or 0),
        "pending": int(pending or 0),
        "conflict": int(conflict or 0),
        "hits": int(hits or 0),
        "open_feedback": int(open_feedback or 0),
        "resolve_states_7d": states,
        "outbox": int(query_one("SELECT COUNT(*) AS c FROM qa_outbox")["c"] or 0),
    }
