"""V2 路由层测试：用最小 FastAPI app 挂载真实 router。

没有 fastapi 时自动跳过；核心逻辑的回归在 test_qa_v2.py 里，
这里只验证路径、鉴权依赖、请求/响应结构没接错。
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

try:
    from fastapi import FastAPI
    from fastapi.testclient import TestClient
    HAS_FASTAPI = True
except Exception:                                  # noqa: BLE001
    HAS_FASTAPI = False

APP_DIR = Path(__file__).resolve().parents[1]
PKG = "_qa_api_pkg"

_state = {
    "user": {"id": 1, "is_admin": False},
    "admin": {"id": 9, "is_admin": True},
}


@unittest.skipUnless(HAS_FASTAPI, "需要 fastapi")
class ApiTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        # ---- db 替身 ----
        db = types.ModuleType(PKG + ".db")
        db._conn = None

        def connect(path):
            if db._conn is not None:
                db._conn.close()
            db._conn = sqlite3.connect(path, check_same_thread=False)
            db._conn.row_factory = sqlite3.Row
            db._conn.executescript("PRAGMA journal_mode=WAL;PRAGMA busy_timeout=5000")
            db._conn.commit()

        @contextmanager
        def cursor(commit=True):
            cur = db._conn.cursor()
            try:
                yield cur
                if commit:
                    db._conn.commit()
            finally:
                cur.close()

        def query_one(sql, params=()):
            cur = db._conn.cursor()
            try:
                cur.execute(sql, tuple(params))
                return cur.fetchone()
            finally:
                cur.close()

        def query_all(sql, params=()):
            cur = db._conn.cursor()
            try:
                cur.execute(sql, tuple(params))
                return cur.fetchall()
            finally:
                cur.close()

        def execute(sql, params=()):
            cur = db._conn.cursor()
            try:
                cur.execute(sql, tuple(params))
                db._conn.commit()
                return cur.lastrowid or 0
            finally:
                cur.close()

        db.connect = connect
        db.cursor = cursor
        db.query_one = query_one
        db.query_all = query_all
        db.execute = execute

        pkg = types.ModuleType(PKG)
        pkg.__path__ = [str(APP_DIR)]
        sys.modules[PKG] = pkg
        sys.modules[PKG + ".db"] = db

        deps = types.ModuleType(PKG + ".deps")
        deps.get_current_user = lambda: _state["user"]
        deps.require_admin = lambda: _state["admin"]
        sys.modules[PKG + ".deps"] = deps

        def load(name, filename):
            spec = importlib.util.spec_from_file_location(name, APP_DIR / filename)
            module = importlib.util.module_from_spec(spec)
            sys.modules[name] = module
            spec.loader.exec_module(module)
            return module

        cls.Q = load(PKG + ".qa_core", "qa_core.py")
        cls.V2 = load(PKG + ".qa_v2", "qa_v2.py")

        routers = types.ModuleType(PKG + ".routers")
        routers.__path__ = [str(APP_DIR)]
        sys.modules[PKG + ".routers"] = routers
        cls.router_mod = load(PKG + ".routers.qa_v2_router", "qa_v2_router.py")

        app = FastAPI()
        app.include_router(cls.router_mod.router)
        cls.client = TestClient(app)
        cls.db = db

    @classmethod
    def tearDownClass(cls):
        if cls.db._conn is not None:
            cls.db._conn.close()
            cls.db._conn = None

    def setUp(self):
        self.tmp = tempfile.NamedTemporaryFile(suffix=".db", delete=False)
        self.tmp.close()
        self.db.connect(self.tmp.name)
        self.Q._schema_ready = False
        self.V2._schema_ready = False
        self.V2.ensure_schema()
        self.V2.save_course("cs", "计算机基础", True, "all", 0)
        _state["user"] = {"id": 1, "is_admin": False}
        _state["admin"] = {"id": 9, "is_admin": True}

    def test_courses_and_resolve_roundtrip(self):
        options = [
            {"label": "A", "text": "键盘"},
            {"label": "B", "text": "鼠标"},
            {"label": "C", "text": "打印机"},
            {"label": "D", "text": "扫描仪"},
        ]
        self.V2.import_verified("cs", "choice", "下列哪项属于输出设备？",
                                options, ["C"])

        courses = self.client.get("/api/v2/qa/courses")
        self.assertEqual(courses.status_code, 200)
        self.assertEqual(courses.json()["items"][0]["id"], "cs")

        screen = [
            {"label": "A", "text": "扫描仪"},
            {"label": "B", "text": "打印机"},
            {"label": "C", "text": "鼠标"},
            {"label": "D", "text": "键盘"},
        ]
        resp = self.client.post("/api/v2/qa/resolve", json={
            "course_id": "cs",
            "request_id": "api-1",
            "capture_id": "cap-1",
            "type": "choice",
            "stem": "下列哪项属于输出设备？",
            "options": screen,
        })
        self.assertEqual(resp.status_code, 200)
        body = resp.json()
        self.assertEqual(body["state"], "verified_hit")
        self.assertEqual(body["screen_labels"], ["B"])
        self.assertEqual(body["answer_texts"], ["打印机"])

    def test_validation_returns_needs_review_not_500(self):
        resp = self.client.post("/api/v2/qa/resolve", json={
            "course_id": "cs",
            "type": "choice",
            "stem": "题",
            "options": [],
        })
        self.assertEqual(resp.status_code, 200)
        self.assertEqual(resp.json()["state"], "needs_review")

    def test_admin_course_and_review_endpoints(self):
        resp = self.client.post("/api/v2/qa/admin/courses", json={
            "id": "math", "name": "高等数学", "visibility": "restricted",
        })
        self.assertEqual(resp.status_code, 200)

        self.V2.save_course("math", "高等数学", True, "restricted", 0)
        grant = self.client.post("/api/v2/qa/admin/courses/math/grants",
                                 json={"user_id": 2, "allowed": True})
        self.assertEqual(grant.status_code, 200)
        self.assertEqual(grant.json()["user_ids"], [2])

        stats = self.client.get("/api/v2/qa/admin/stats")
        self.assertEqual(stats.status_code, 200)
        self.assertTrue(stats.json()["ok"])

    def test_transcribe_without_vision_model_reports_unavailable(self):
        resp = self.client.post("/api/v2/qa/transcribe", json={
            "course_id": "cs",
            "image": "data:image/png;base64,AAAA",
        })
        self.assertEqual(resp.status_code, 200)
        self.assertEqual(resp.json()["state"], "unavailable")


if __name__ == "__main__":
    unittest.main()
