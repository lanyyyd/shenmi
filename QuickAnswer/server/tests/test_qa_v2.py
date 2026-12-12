"""QuickAnswer V2 服务端回归测试。

不依赖 FastAPI / 线上数据库：用一个最小的 sqlite3 替身挂到 qa_core / qa_v2
所要求的 `.db` 模块上，覆盖方案里点名的几类回归：
  - 选项换序（单选 / 多选）；
  - 否定词翻转；
  - 末项吞掉「下一题/提交」；
  - 跨课程隔离；
  - 重复选项文本无法唯一映射；
  - AI 待核验复用、写失败进 outbox、审核后转 verified；
  - 答案有误反馈立即停止复用。

运行：
    python -m unittest discover -s QuickAnswer/server/tests -v
"""
from __future__ import annotations

import importlib.util
import sqlite3
import sys
import tempfile
import threading
import types
import unittest
from contextlib import contextmanager
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
PKG = "_qa_test_pkg"

# ---------------------------------------------------------------- db 替身

_db = types.ModuleType(PKG + ".db")
_db._conn = None
_db._lock = threading.RLock()


def _connect(path: str) -> None:
    global _conn
    if _db._conn is not None:
        _db._conn.close()
    _db._conn = sqlite3.connect(path, check_same_thread=False)
    _db._conn.row_factory = sqlite3.Row
    _db._conn.executescript(
        "PRAGMA journal_mode=WAL;"
        "PRAGMA synchronous=NORMAL;"
        "PRAGMA foreign_keys=ON;"
        "PRAGMA busy_timeout=5000;"
    )
    _db._conn.commit()


@contextmanager
def _cursor(commit: bool = True):
    with _db._lock:
        conn = _db._conn
        cur = conn.cursor()
        try:
            yield cur
            if commit:
                conn.commit()
        finally:
            cur.close()


def _query_one(sql, params=()):
    with _cursor(commit=False) as cur:
        cur.execute(sql, tuple(params))
        return cur.fetchone()


def _query_all(sql, params=()):
    with _cursor(commit=False) as cur:
        cur.execute(sql, tuple(params))
        return cur.fetchall()


def _execute(sql, params=()):
    with _cursor() as cur:
        cur.execute(sql, tuple(params))
        return cur.lastrowid or 0


_db.connect = _connect
_db.cursor = _cursor
_db.query_one = _query_one
_db.query_all = _query_all
_db.execute = _execute

_pkg = types.ModuleType(PKG)
_pkg.__path__ = [str(ROOT)]
sys.modules[PKG] = _pkg
sys.modules[PKG + ".db"] = _db


def _load(name: str, filename: str):
    spec = importlib.util.spec_from_file_location(name, ROOT / filename)
    module = importlib.util.module_from_spec(spec)
    sys.modules[name] = module
    spec.loader.exec_module(module)
    return module


Q = _load(PKG + ".qa_core", "qa_core.py")
V2 = _load(PKG + ".qa_v2", "qa_v2.py")


# ---------------------------------------------------------------- 基类

class BaseCase(unittest.TestCase):
    def setUp(self) -> None:
        self.tmp = tempfile.NamedTemporaryFile(suffix=".db", delete=False)
        self.tmp.close()
        _db.connect(self.tmp.name)

        Q._schema_ready = False
        V2._schema_ready = False
        # 刻意只调 V2：全新部署可能从没访问过 V1 接口，
        # ensure_schema 必须自己把 qa_models/qa_prompts 等 V1 表补出来。
        V2.ensure_schema()
        V2.save_course("cs", "计算机基础", True, "all", 0)

        self.user = {"id": 1, "is_admin": False}
        self.admin = {"id": 9, "is_admin": True}
        self._ask = V2._ask_ai
        self._persist = V2._persist_ai
        self.calls = 0

    def tearDown(self) -> None:
        V2._ask_ai = self._ask
        V2._persist_ai = self._persist
        _db._conn.close()
        _db._conn = None

    # ------------------------------------------------------------ helpers

    def seed(self, stem, options, answers, course="cs", qtype="choice"):
        return V2.import_verified(course, qtype, stem, options, answers, source="manual")

    def ask(self, course_id, stem, options, qtype="choice", user=None, request_id="req",
            capture_id="cap"):
        return V2.resolve({
            "course_id": course_id,
            "request_id": request_id,
            "capture_id": capture_id,
            "type": qtype,
            "stem": stem,
            "options": options,
        }, user or self.user)

    def fake_ai(self, labels, texts, confidence=0.9):
        def _fake(model, clean):
            self.calls += 1
            return {
                "labels": labels,
                "answer_texts": texts,
                "confidence": confidence,
                "explain": "",
                "type": clean["type"],
            }, ""
        V2._ask_ai = _fake

    def add_model(self):
        Q.save_model("m1", "测试模型", "https://example.invalid", "sk-test",
                     "test-model", "fast", True, 0)


OPTIONS = [
    {"label": "A", "text": "键盘"},
    {"label": "B", "text": "鼠标"},
    {"label": "C", "text": "打印机"},
    {"label": "D", "text": "扫描仪"},
]
STEM = "下列哪项属于输出设备？"


# ---------------------------------------------------------------- 用例

class ReorderTests(BaseCase):
    def test_single_choice_reordered_maps_to_screen_label(self):
        self.seed(STEM, OPTIONS, ["C"])

        screen = [
            {"label": "A", "text": "扫描仪"},
            {"label": "B", "text": "打印机"},
            {"label": "C", "text": "鼠标"},
            {"label": "D", "text": "键盘"},
        ]
        result = self.ask("cs", STEM, screen)

        self.assertEqual(result["state"], "verified_hit")
        self.assertEqual(result["screen_labels"], ["B"])
        self.assertEqual(result["answer_texts"], ["打印机"])

    def test_multi_choice_reordered_returns_all_labels(self):
        self.seed(STEM, OPTIONS, ["A", "C"], qtype="multi")

        screen = [
            {"label": "A", "text": "打印机"},
            {"label": "B", "text": "扫描仪"},
            {"label": "C", "text": "键盘"},
            {"label": "D", "text": "鼠标"},
        ]
        result = self.ask("cs", STEM, screen, qtype="multi")

        self.assertEqual(result["state"], "verified_hit")
        self.assertEqual(set(result["screen_labels"]), {"A", "C"})
        self.assertEqual(set(result["answer_texts"]), {"打印机", "键盘"})


class NegationTests(BaseCase):
    def test_negation_flip_does_not_reuse(self):
        self.seed(STEM, OPTIONS, ["C"])

        result = self.ask("cs", "下列哪项不属于输出设备？", OPTIONS)

        self.assertNotEqual(result["state"], "verified_hit")
        self.assertNotEqual(result["state"], "pending_hit")

    def test_comparison_symbol_flip_does_not_reuse(self):
        stem = "已知 10 ≤ x ≤ 20，x 的最小值是多少？"
        options = [{"label": "A", "text": "10"}, {"label": "B", "text": "20"}]
        self.seed(stem, options, ["A"])

        result = self.ask("cs", "已知 10 ≥ x ≥ 20，x 的最小值是多少？", options)

        self.assertNotEqual(result["state"], "verified_hit")

    def test_unit_flip_does_not_reuse(self):
        stem = "一根绳子长 10 米，剪去 2 米，还剩多少？"
        options = [{"label": "A", "text": "8 米"}, {"label": "B", "text": "12 米"}]
        self.seed(stem, options, ["A"])

        result = self.ask("cs", "一根绳子长 10 厘米，剪去 2 厘米，还剩多少？", options)

        self.assertNotEqual(result["state"], "verified_hit")


class TailPollutionTests(BaseCase):
    def test_option_swallowing_next_button_is_rejected(self):
        options = [dict(o) for o in OPTIONS]
        options[-1]["text"] = "扫描仪\n提交"

        result = self.ask("cs", STEM, options)

        self.assertEqual(result["state"], "needs_review")
        self.assertIn("界面按钮", result["detail"])

    def test_same_row_button_suffix_is_rejected(self):
        options = [dict(o) for o in OPTIONS]
        options[-1]["text"] = "扫描仪 提交"

        result = self.ask("cs", STEM, options)

        self.assertEqual(result["state"], "needs_review")
        self.assertIn("界面按钮", result["detail"])


class CourseIsolationTests(BaseCase):
    def test_same_question_other_course_is_not_reused(self):
        V2.save_course("math", "高等数学", True, "all", 0)
        self.seed(STEM, OPTIONS, ["C"], course="cs")

        result = self.ask("math", STEM, OPTIONS)

        self.assertNotIn(result["state"], ("verified_hit", "pending_hit"))

    def test_same_question_different_answers_per_course(self):
        V2.save_course("math", "高等数学", True, "all", 0)
        self.seed(STEM, OPTIONS, ["C"], course="cs")
        self.seed(STEM, OPTIONS, ["B"], course="math")

        screen = [
            {"label": "A", "text": "鼠标"},
            {"label": "B", "text": "打印机"},
            {"label": "C", "text": "扫描仪"},
            {"label": "D", "text": "键盘"},
        ]

        cs = self.ask("cs", STEM, screen, request_id="cs-1")
        math = self.ask("math", STEM, screen, request_id="math-1")

        self.assertEqual(cs["answer_texts"], ["打印机"])
        self.assertEqual(math["answer_texts"], ["鼠标"])

    def test_restricted_course_hidden_and_blocked(self):
        V2.save_course("private", "内部课", True, "restricted", 0)

        visible = [c["id"] for c in V2.list_courses({"id": 2, "is_admin": False})]
        self.assertNotIn("private", visible)
        self.assertIn("private", [c["id"] for c in V2.list_courses(self.admin)])

        result = self.ask("private", STEM, OPTIONS, user={"id": 2, "is_admin": False})
        self.assertEqual(result["state"], "unavailable")
        self.assertIn("权限", result["detail"])


class OptionAmbiguityTests(BaseCase):
    def test_duplicate_option_text_requires_review(self):
        options = [
            {"label": "A", "text": "打印机"},
            {"label": "B", "text": "鼠标"},
            {"label": "C", "text": "打印机"},
            {"label": "D", "text": "扫描仪"},
        ]
        self.seed(STEM, options, ["A"])

        result = self.ask("cs", STEM, options)

        self.assertEqual(result["state"], "needs_review")
        self.assertIn("唯一", result["detail"])

    def test_same_stem_different_options_is_not_hit(self):
        self.seed(STEM, OPTIONS, ["C"])

        screen = [
            {"label": "A", "text": "显示器"},
            {"label": "B", "text": "键盘"},
            {"label": "C", "text": "鼠标"},
            {"label": "D", "text": "打印机"},
        ]
        result = self.ask("cs", STEM, screen)

        self.assertNotEqual(result["state"], "verified_hit")


class AiFlowTests(BaseCase):
    def test_ai_answer_saved_then_pending_reused_only_once(self):
        self.add_model()
        self.fake_ai(["C"], ["打印机"], 0.9)

        first = self.ask("cs", STEM, OPTIONS, request_id="a1")
        self.assertEqual(first["state"], "ai_answer")
        self.assertEqual(first["save_status"], "saved")
        self.assertEqual(self.calls, 1)

        # 换序后精确指纹相同 → 待核验复用，不再调模型
        screen = [
            {"label": "A", "text": "打印机"},
            {"label": "B", "text": "键盘"},
            {"label": "C", "text": "鼠标"},
            {"label": "D", "text": "扫描仪"},
        ]
        second = self.ask("cs", STEM, screen, request_id="a2")
        self.assertEqual(second["state"], "pending_hit")
        self.assertEqual(second["screen_labels"], ["A"])
        self.assertEqual(self.calls, 1)

        # 管理员按稳定 option_id 通过 → 之后是 verified_hit
        qid = first["question_id"]
        options = V2._load_options(qid)
        answer_id = next(o["option_id"] for o in options if o["text"] == "打印机")
        V2.review_question(qid, "verified", self.admin["id"],
                           answer_option_ids=[answer_id])

        third = self.ask("cs", STEM, OPTIONS, request_id="a3")
        self.assertEqual(third["state"], "verified_hit")
        self.assertEqual(third["answer_texts"], ["打印机"])

    def test_low_confidence_pending_only_reused_by_author(self):
        self.add_model()
        self.fake_ai(["C"], ["打印机"], 0.3)

        first = self.ask("cs", STEM, OPTIONS, request_id="low-1")
        self.assertEqual(first["state"], "ai_answer")
        self.assertEqual(self.calls, 1)

        other = self.ask("cs", STEM, OPTIONS, request_id="low-2",
                         user={"id": 2, "is_admin": False})
        self.assertEqual(other["state"], "ai_answer")
        self.assertEqual(self.calls, 2)

        again = self.ask("cs", STEM, OPTIONS, request_id="low-3")
        self.assertEqual(again["state"], "pending_hit")
        self.assertEqual(self.calls, 2)

    def test_ai_write_failure_goes_to_outbox(self):
        self.add_model()
        self.fake_ai(["C"], ["打印机"], 0.9)

        def boom(*args, **kwargs):
            raise RuntimeError("disk full")

        V2._persist_ai = boom

        result = self.ask("cs", STEM, OPTIONS, request_id="fail-1")
        self.assertEqual(result["state"], "ai_answer")
        self.assertEqual(result["save_status"], "not_saved")

        row = Q.query_one("SELECT COUNT(*) AS c FROM qa_outbox")
        self.assertEqual(int(row["c"]), 1)

    def test_unparseable_model_output_is_unavailable(self):
        self.add_model()
        V2._ask_ai = lambda model, clean: (None, "模型没有返回可解析的 JSON")

        result = self.ask("cs", STEM, OPTIONS)

        self.assertEqual(result["state"], "unavailable")
        self.assertTrue(result["retryable"])
        self.assertEqual(Q.query_one("SELECT COUNT(*) AS c FROM qa_questions_v2")["c"], 0)


class LegacyIsolationTests(BaseCase):
    def test_v1_contribute_is_quarantined_without_raw_ocr(self):
        before = int(Q.query_one("SELECT COUNT(*) AS c FROM qa_questions")["c"])

        result = Q.contribute(
            stem=STEM, options=OPTIONS, qtype="choice",
            answer_letter="C", answer_text="打印机",
            source="ai", raw_ocr="原始 OCR：包含导航栏和聊天内容",
        )

        self.assertTrue(result.get("quarantined"))
        after = int(Q.query_one("SELECT COUNT(*) AS c FROM qa_questions")["c"])
        self.assertEqual(before, after)

        row = Q.query_one(
            "SELECT raw_ocr, reason FROM qa_legacy_quarantine ORDER BY id DESC LIMIT 1"
        )
        self.assertIsNotNone(row)
        self.assertEqual(row["raw_ocr"], "")
        self.assertIn("旧版上报", row["reason"])


class FeedbackTests(BaseCase):
    def test_wrong_feedback_demotes_verified_question(self):
        self.seed(STEM, OPTIONS, ["C"])

        result = V2.feedback({
            "course_id": "cs",
            "question_id": int(Q.query_one(
                "SELECT id FROM qa_questions_v2 LIMIT 1")["id"]),
            "kind": "wrong",
            "note": "答案不对",
        }, self.user)

        self.assertTrue(result["ok"])
        status = Q.query_one("SELECT status FROM qa_questions_v2 LIMIT 1")["status"]
        self.assertEqual(status, "conflict")

        # 冲突题不再参与自动命中
        again = self.ask("cs", STEM, OPTIONS)
        self.assertNotEqual(again["state"], "verified_hit")


class ValidationTests(BaseCase):
    def test_incomplete_options_rejected(self):
        options = [{"label": "A", "text": "键盘"}]
        result = self.ask("cs", STEM, options)
        self.assertEqual(result["state"], "needs_review")
        self.assertIn("选项不足", result["detail"])

    def test_missing_option_letter_rejected(self):
        options = [
            {"label": "A", "text": "键盘"},
            {"label": "C", "text": "打印机"},
        ]
        result = self.ask("cs", STEM, options)
        self.assertEqual(result["state"], "needs_review")
        self.assertIn("不连续", result["detail"])

    def test_idempotent_request_id(self):
        self.seed(STEM, OPTIONS, ["C"])
        first = self.ask("cs", STEM, OPTIONS, request_id="same")
        second = self.ask("cs", STEM, OPTIONS, request_id="same")

        self.assertEqual(first, second)


if __name__ == "__main__":
    unittest.main()
