"""Run from server/ with python -m unittest discover -s tests (requires httpx)."""
import os
import tempfile
import unittest
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
from unittest.mock import patch

from fastapi import FastAPI
from fastapi.testclient import TestClient


class NativeChatTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        tmp = tempfile.TemporaryDirectory()
        cls.addClassCleanup(tmp.cleanup)
        with patch.dict(os.environ, {"EYA_DATA_DIR": tmp.name, "EYA_LAN_MODE": "0"}):
            from app import db, chat_logic, ws
            from app.routers import chat, sync
        cls.db, cls.chat, cls.root = db, chat_logic, Path(tmp.name)
        app = FastAPI()
        for module in (chat, sync, ws):
            app.include_router(module.router)
        cls.app = app

    def setUp(self):
        db = self.db
        changes = patch.multiple(db, _conn=None, DB_PATH=self.root / (self._testMethodName + ".db"))
        changes.start()
        self.addCleanup(changes.stop)
        self.addCleanup(db.get_conn().close)
        # 模拟没有同步字段的旧消息表，重复启动不得丢消息。
        db.execute("""CREATE TABLE messages (id INTEGER PRIMARY KEY AUTOINCREMENT, room TEXT,
            from_id INTEGER, to_id INTEGER, type TEXT, content TEXT, file_path TEXT, file_name TEXT,
            file_size INTEGER, mentions TEXT, recalled INTEGER DEFAULT 0, recalled_at INTEGER, created_at INTEGER)""")
        db.init_db()
        for uid in (11, 12, 13):
            db.execute("INSERT INTO users(id,username,password_hash,created_at) VALUES(?,?,'',1)", (uid, f"user{uid}"))
        db.execute("INSERT INTO sessions(token,user_id,device_id,created_at,last_seen) VALUES('test',11,'local',1,1)")
        self.client = TestClient(self.app, cookies={"token": "test"})
        self.addCleanup(self.client.close)

    def add(self, sender=12, peer=None, ts=1000, mentions="", key=""):
        return self.chat.insert_chat(sender, "text", "hi", None, peer, mentions, created_at=ts, send_key=key)

    def test_read_position_history_and_recall(self):
        a, b, c = self.add(), self.add(mentions=",11,"), self.add(ts=900)
        self.db.init_db()
        read = lambda mid: self.client.post("/api/read", json={"room": "group", "lastVisibleMessageId": mid}).json()
        self.assertEqual(read(a["id"])["unread"], {"group": 1})
        self.assertTrue(read(c["id"])["mentionGroup"])
        self.assertEqual(read(c["id"])["lastReadId"], a["id"])
        window = self.client.get("/api/history?around=-1").json()
        self.assertEqual(window["anchorId"], b["id"])
        self.assertEqual([m["id"] for m in window["messages"]], [c["id"], a["id"], b["id"]])
        for direction, expected in (("before", c), ("after", b)):
            response = self.client.get("/api/history", params={direction: a["id"], direction+"_ts": 1000})
            self.assertEqual([m["id"] for m in response.json()["messages"]], [expected["id"]])
        self.db.execute("UPDATE messages SET recalled=1 WHERE id=?", (b["id"],))
        self.assertFalse(self.client.get("/api/unread").json()["mentionGroup"])
        self.assertEqual(self.client.get("/api/chat/recalls").json()["ids"], [b["id"]])
        self.assertEqual(self.client.get("/api/search?q=hi").json()["count"], 2)
        self.assertEqual(self.client.post("/api/read", json={"room":"group"}).json()["lastReadId"], b["id"])

    def test_whole_history_with_161_reordered_messages(self):
        expected = [self.add(ts=1000 + i % 9, key=f"id_{i}") for i in range(161)]
        page = self.client.get("/api/history?limit=30").json()
        items = page["messages"]
        while page["hasMore"]:
            first = items[0]
            page = self.client.get("/api/history", params={
                "limit": 30, "before_ts": first["createdAt"], "before": first["id"]
            }).json()
            items = page["messages"] + items
        ordered = sorted(expected, key=lambda x: (x["createdAt"], x["id"]))
        self.assertEqual([item["id"] for item in items], [item["id"] for item in ordered])
        self.assertEqual(len(set(item["id"] for item in items)), 161)
        mid = ordered[75]["id"]
        result = self.client.get("/api/history", params={"around": mid, "limit": 30}).json()
        self.assertEqual(result["messages"][15]["id"], mid)
        self.assertTrue(result["hasMore"] and result["hasNewer"])

    def test_summary_snapshot(self):
        self.add(12, 13)
        a, b = self.add(), self.add(11, 12)
        resp = self.client.get("/api/chat/conversations?limit=1").json()
        self.assertEqual(resp["unread"], {"group": 1})
        self.assertEqual(resp["messages"][0]["id"], b["id"])
        recent = self.add(ts=2000)
        more = self.client.get("/api/chat/conversations", params={"cursor": resp["nextCursor"], "snapshot": resp["maxId"]}).json()
        self.assertEqual([m["id"] for m in more["messages"]], [a["id"]])
        self.assertEqual(self.client.get("/api/sync/pull", params={"since": resp["maxId"]}).json()["maxId"], recent["id"])
        self.assertEqual(self.client.post("/api/read", json={"room": "group", "lastVisibleMessageId": b["id"]}).status_code, 400)

    def test_ai_note_preserves_default_and_explicit_unpin(self):
        self.db.execute("UPDATE users SET is_ai=1 WHERE id=12")
        for pinned in (True, False):
            if not pinned:
                self.client.post("/api/contacts/pin", json={"peerId": 12, "pinned": False}).raise_for_status()
            self.client.post("/api/contacts/note", json={"peerId": 12, "note": "助手"}).raise_for_status()
            contacts = self.client.get("/api/contacts").json()
            self.assertEqual(12 in contacts["pinned"], pinned)
            self.assertEqual(contacts["notes"]["12"], "助手")

    def test_simultaneous_retry(self):
        with ThreadPoolExecutor(max_workers=5) as pool:
            results = list(pool.map(lambda _: self.add(key="one"), range(10)))
        self.assertEqual(sum(bool(item) for item in results), 1)
        self.assertTrue(self.add(sender=13, key="one"))

    def test_handset_and_desktop_exchange_private_read_and_recall(self):
        self.db.execute("INSERT INTO sessions(token,user_id,device_id,created_at,last_seen) VALUES('peer',12,'desktop',1,1)")
        with patch("app.ws.push.maybe_push"), patch("app.ws.LV.grant"), self.client as client:
            with client.websocket_connect("/ws") as phone:
                self.assertEqual(phone.receive_json()["userId"], 11)
                self.assertEqual(phone.receive_json()["type"], "online")
                client.cookies.set("token", "peer")
                with client.websocket_connect("/ws") as desktop:
                    self.assertEqual(desktop.receive_json()["userId"], 12)
                    self.assertEqual(desktop.receive_json()["type"], "online")
                    self.assertEqual(phone.receive_json()["type"], "online")
                    phone.send_json({"type": "chat", "msgType": "text", "content": "在吗",
                                     "to": 12, "clientMessageId": "chat_001"})
                    a = phone.receive_json()
                    b = desktop.receive_json()
                    self.assertEqual(a["room"], "pm:11:12")
                    self.assertEqual(a["id"], b["id"])
                    self.assertEqual(phone.receive_json()["type"], "chat_ack")
                    self.assertEqual(client.get("/api/unread").json()["unread"], {a["room"]: 1})
                    client.post("/api/read", json={"room": a["room"]}).raise_for_status()
                    receipt = phone.receive_json()
                    self.assertEqual((receipt["type"], receipt["userId"], receipt["lastReadId"]),
                                     ("read", 12, a["id"]))
                    self.assertEqual(desktop.receive_json()["type"], "read")
                    desktop.send_json({"type": "chat", "content": "在", "to": 11})
                    self.assertEqual(phone.receive_json()["content"], "在")
                    desktop.receive_json()
                    phone.send_json({"type": "recall", "id": a["id"]})
                    self.assertEqual(desktop.receive_json()["type"], "recall")
                    self.assertEqual(phone.receive_json()["type"], "recall")
                    history = client.get("/api/history", params={"room": a["room"]}).json()["messages"]
                    self.assertTrue(history[0]["recalled"])
                    self.assertEqual(history[0]["content"], "")
                    self.assertEqual(history[1]["content"], "在")

    def test_websocket_retry_and_legacy_send(self):
        with patch("app.ws.push.maybe_push"), patch("app.ws.LV.grant") as grant, \
                self.client.websocket_connect("/ws") as ws:
            self.assertTrue(ws.receive_json()["chatV2"])
            self.assertEqual(ws.receive_json()["type"], "online")
            message = {"type": "chat", "content": "test", "clientMessageId": "phone_01"}
            ws.send_json(message)
            broadcast, ack = ws.receive_json(), ws.receive_json()
            self.assertEqual(broadcast["type"], "chat")
            self.assertEqual(ack["type"], "chat_ack")
            self.assertEqual(broadcast["id"], ack["id"])
            ws.send_json(message)
            retry = ws.receive_json()
            self.assertEqual(retry["type"], "chat_ack")
            self.assertEqual(retry["message"]["id"], ack["id"])
            grant.assert_called_once()
            ws.send_json({"type":"chat", "content":"legacy"})
            self.assertEqual(ws.receive_json()["content"], "legacy")
            ws.send_json({"type":"chat", "content":"", "clientMessageId":"invalid"})
            self.assertEqual(ws.receive_json()["type"], "chat_error")
        self.assertEqual(self.db.query_one("SELECT COUNT(*) n FROM messages")["n"], 2)
