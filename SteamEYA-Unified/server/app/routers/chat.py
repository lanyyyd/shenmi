"""聊天室模块：面向现有 Web 前端（WebView2 内嵌）的接口。

保持与原 server.js 一致的返回结构（{ok:true,...} 或 {ok:false,error}）与 cookie 会话，
使前端 app.js / index.html 无需改动即可对接统一网关。
"""
from __future__ import annotations

import base64
import hashlib
import json
import logging
import os
import pathlib
import quopri
import re
import tempfile
import uuid
from typing import Optional

from fastapi import APIRouter, Body, Depends, File, Form, Header, Request, Response, UploadFile

from .. import chat_logic as CL
from .. import levelcore as LV
from .. import media
from .. import security
from ..config import (AVATAR_DIR, MAX_AVATAR, MAX_STICKER, MAX_UPLOAD, STICKER_DIR, UPLOAD_DIR)
from ..db import execute, execute_update, query_all, query_one
from ..deps import resolve_user, user_from_jwt, user_public
from ..hub import hub

router = APIRouter(prefix="/api", tags=["chat"])

log = logging.getLogger("gateway")

_USERNAME_RE = re.compile(r"^[\u4e00-\u9fa5\w-]{2,20}$")
_IMG_EXT = {".jpg", ".jpeg", ".png", ".gif", ".webp", ".bmp", ".svg", ".avif"}
# 头像只收桌面端 WIC 一定能解码的格式：svg/avif 在部分 Windows 上显示不出来。
_AVATAR_EXT = {".png", ".jpg", ".jpeg", ".gif", ".bmp", ".webp"}
_VID_EXT = {".mp4", ".webm", ".ogv", ".ogg", ".m4v", ".mov"}
_STICKER_EXT = {".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp"}


def _now() -> int:
    return security.now_ms()


def _grant_daily_login(user_id: int) -> None:
    """每日首登经验（每人每天只发一次；失败静默，绝不影响登录）。"""
    try:
        LV.grant(user_id, "daily_login", ref=LV.bj_day(), remark="每日首登")
    except Exception:
        pass


def _attach_redpackets(msgs: list, viewer_id: int) -> None:
    """给消息列表里的红包消息补一份简报，供前端卡片直接渲染（批量查询，避免逐条）。"""
    ids = [m.get("redpacketId") for m in msgs if m.get("redpacketId")]
    if not ids:
        return
    try:
        from .. import redpacket as RP
        mp = RP.briefs(ids, viewer_id)
    except Exception:
        return
    for m in msgs:
        rid = m.get("redpacketId")
        if rid and mp.get(rid):
            m["redpacket"] = mp[rid]


# MIME encoded-word（RFC2047）：=?charset?B/Q?text?=
_MIME_WORD_RE = re.compile(r"=\?([^?]+)\?([BbQq])\?([^?]*)\?=")


def _decode_upload_name(name: str) -> str:
    """还原被 MIME(RFC2047) 或 latin-1 误编码的上传文件名。

    .NET HttpClient 的 MultipartFormDataContent 上传非 ASCII（中文）文件名时，会把它编码成
    RFC2047 encoded-word（形如 =?utf-8?B?...?=）。服务端若原样使用，中文名会变成一长串乱码，
    且 Path.suffix 取不到扩展名，导致图片/视频被误判为普通文件（无法预览、下载名也不对）。
    """
    if not name:
        return name

    def _word(m: "re.Match[str]") -> str:
        charset, enc, text = m.group(1), m.group(2).upper(), m.group(3)
        try:
            if enc == "B":
                raw = base64.b64decode(text + "=" * (-len(text) % 4))
            else:
                raw = quopri.decodestring(text.replace("_", " ").encode("ascii"))
            return raw.decode(charset, "replace")
        except Exception:
            return m.group(0)

    name = _MIME_WORD_RE.sub(_word, name)
    try:
        return name.encode("latin-1").decode("utf-8")
    except (UnicodeEncodeError, UnicodeDecodeError):
        return name


def _sniff_media(data: bytes) -> tuple[str, str]:
    """按文件头判断媒体类型，返回 (kind, ext)；识别不出返回 ('', '')。"""
    if data.startswith(b"\x89PNG\r\n\x1a\n"):
        return "image", ".png"
    if data.startswith(b"\xff\xd8\xff"):
        return "image", ".jpg"
    if data.startswith((b"GIF87a", b"GIF89a")):
        return "image", ".gif"
    if data.startswith(b"BM"):
        return "image", ".bmp"
    if data.startswith(b"RIFF") and data[8:12] == b"WEBP":
        return "image", ".webp"
    if data[4:8] == b"ftyp":
        return "video", ".mp4"
    if data.startswith(b"\x1a\x45\xdf\xa3"):
        return "video", ".webm"
    return "", ""


def _err(msg: str, code: int = 400):
    from fastapi.responses import JSONResponse
    return JSONResponse({"ok": False, "error": msg}, status_code=code)


def _client_ip(request: Request) -> str:
    xf = (request.headers.get("x-forwarded-for") or "").split(",")[0].strip()
    return xf or (request.client.host if request.client else "")


def _issue_session(response: Response, user_id: int, device_id: str, request: Request) -> str:
    token = security.gen_token(32)
    did = (device_id or "")[:64] or str(uuid.uuid4())
    t = _now()
    ip = _client_ip(request)
    execute("INSERT INTO sessions (token, user_id, device_id, ua, ip, created_at, last_seen) VALUES (?,?,?,?,?,?,?)",
            (token, user_id, did, (request.headers.get("user-agent") or "")[:200], ip, t, t))
    # 会话在退出登录时会被删掉，单独存一份最近登录 IP，后台离线时也有得显示
    execute("UPDATE users SET last_ip = ? WHERE id = ?", (ip, user_id))
    response.set_cookie("token", token, max_age=30 * 86400, httponly=True, samesite="lax", path="/")
    return token


def _me(user: Optional[dict], request: Request, authorization: Optional[str] = None):
    if user:
        return user
    return resolve_user(request, authorization)


# ---------------- 邀请码配置 ----------------
def _get_invite_config() -> dict:
    row = query_one("SELECT value FROM settings WHERE key = 'invite_config'")
    try:
        return {"required": True, **json.loads(row["value"])} if row else {"required": True}
    except Exception:
        return {"required": True}


def _invite_available() -> int:
    return query_one(
        "SELECT COUNT(*) AS c FROM invite_codes WHERE active=1 AND (max_uses=0 OR used_count < max_uses)")["c"]


def _consume_invite(raw: str) -> dict:
    code = str(raw or "").strip().upper()
    if not code:
        return {"error": "请填写邀请码"}
    row = query_one("SELECT * FROM invite_codes WHERE code = ?", (code,))
    if not row:
        return {"error": "邀请码无效"}
    if not row["active"]:
        return {"error": "该邀请码已被停用"}
    if row["max_uses"] > 0 and row["used_count"] >= row["max_uses"]:
        return {"error": "该邀请码使用次数已达上限"}
    cur = execute("UPDATE invite_codes SET used_count = used_count + 1 "
                  "WHERE id=? AND active=1 AND (max_uses=0 OR used_count < max_uses)", (row["id"],))
    if not cur:
        return {"error": "该邀请码已失效"}
    return {"ok": True, "id": row["id"]}


@router.get("/invite-info")
def invite_info():
    return {"ok": True, "required": bool(_get_invite_config().get("required")), "available": _invite_available()}


# ---------------- 注册 / 登录 ----------------
@router.post("/register")
def register(request: Request, response: Response, payload: dict = Body(...)):
    username = str(payload.get("username", "")).strip()
    password = str(payload.get("password", ""))
    nickname = str(payload.get("nickname", "")).strip()[:20] or username
    email = str(payload.get("email", "")).strip()[:120]
    device_id = str(payload.get("deviceId", ""))
    invite = str(payload.get("inviteCode", ""))
    if not _USERNAME_RE.match(username):
        return _err("用户名需 2-20 位（中文/字母/数字/下划线）")
    if len(password) < 6:
        return _err("密码至少 6 位")
    if query_one("SELECT id FROM users WHERE username = ?", (username,)):
        return _err("用户名已被占用", 409)
    inv = None
    if _get_invite_config().get("required"):
        inv = _consume_invite(invite)
        if inv.get("error"):
            return _err(inv["error"])
    uid = execute(
        "INSERT INTO users (username, password_hash, nickname, email, created_at, reg_ip) VALUES (?,?,?,?,?,?)",
        (username, security.hash_password(password), nickname, email, _now(), _client_ip(request)))
    _issue_session(response, uid, device_id, request)
    _grant_daily_login(uid)
    u = query_one("SELECT * FROM users WHERE id = ?", (uid,))
    return {"ok": True, "user": user_public(u)}


@router.post("/login")
def login(request: Request, response: Response, payload: dict = Body(...)):
    username = str(payload.get("username", "")).strip()
    password = str(payload.get("password", ""))
    u = query_one("SELECT * FROM users WHERE username = ?", (username,))
    if not u or not security.verify_password(password, u["password_hash"]):
        return _err("用户名或密码错误", 401)
    if not u["is_active"]:
        return _err("账号已被封禁", 403)
    if security.needs_rehash(u["password_hash"]):
        execute("UPDATE users SET password_hash = ? WHERE id = ?", (security.hash_password(password), u["id"]))
    execute("UPDATE users SET last_login_at = ? WHERE id = ?", (_now(), u["id"]))
    _issue_session(response, u["id"], str(payload.get("deviceId", "")), request)
    _grant_daily_login(u["id"])
    u = query_one("SELECT * FROM users WHERE id = ?", (u["id"],))   # 重读：拿下最新经验
    return {"ok": True, "user": user_public(u)}


@router.post("/logout")
def logout(request: Request, response: Response):
    token = request.cookies.get("token")
    if token:
        execute("DELETE FROM sessions WHERE token = ?", (token,))
    response.delete_cookie("token", path="/")
    return {"ok": True}


@router.get("/me")
def me(request: Request, authorization: Optional[str] = Header(default=None)):
    u = _me(None, request, authorization)
    return {"ok": True, "user": user_public(u) if u else None}


@router.get("/autologin")
def autologin(request: Request, jwt: str = "", redirect: str = "/"):
    """用统一 JWT 换取聊天会话 cookie 并跳转前端。

    供客户端把 WebView2 直接指向 `.../api/autologin?jwt=<token>`，
    从而复用现有 Web 聊天界面而无需在浏览器侧再登录一次。
    """
    from fastapi.responses import RedirectResponse

    payload = security.decode_access_token(jwt) if jwt else None
    if not payload:
        return _err("无效的令牌", 401)
    u = user_from_jwt(payload)
    if not u:
        return _err("用户不存在或已禁用", 401)
    response = RedirectResponse(url=redirect or "/")
    _issue_session(response, u["id"], "webview", request)
    return response


# ---------------- 个人中心 ----------------
@router.post("/profile")
def profile(request: Request, payload: dict = Body(...), authorization: Optional[str] = Header(default=None)):
    u = _me(None, request, authorization)
    if not u:
        return _err("请先登录", 401)
    if payload.get("nickname") is not None:
        nick = str(payload["nickname"]).strip()[:20]
        if not nick:
            return _err("昵称不能为空")
        execute("UPDATE users SET nickname = ? WHERE id = ?", (nick, u["id"]))
        import asyncio
        try:
            asyncio.create_task(hub.broadcast_online())
        except Exception:
            pass
        return {"ok": True, "nickname": nick}
    if payload.get("oldPassword") is not None and payload.get("newPassword") is not None:
        if not security.verify_password(str(payload["oldPassword"]), u["password_hash"]):
            return _err("原密码错误")
        if len(str(payload["newPassword"])) < 6:
            return _err("新密码至少 6 位")
        # 改密码 → token_version +1：所有旧 JWT 立即失效；再清掉全部会话并踢下线
        execute("UPDATE users SET password_hash = ?, token_version = COALESCE(token_version, 0) + 1 "
                "WHERE id = ?", (security.hash_password(str(payload["newPassword"])), u["id"]))
        execute("DELETE FROM sessions WHERE user_id = ?", (u["id"],))
        hub.kick_user_threadsafe(u["id"])
        return {"ok": True, "msg": "密码已修改，所有设备需重新登录"}
    return _err("缺少参数")


@router.post("/profile/avatar")
async def profile_avatar(request: Request, file: UploadFile = File(...),
                         authorization: Optional[str] = Header(default=None)):
    u = _me(None, request, authorization)
    if not u:
        return _err("请先登录", 401)
    ext = pathlib.Path(file.filename or "").suffix.lower()
    if not (file.content_type or "").startswith("image/") or ext not in _AVATAR_EXT:
        return _err("头像仅支持 png/jpg/gif/webp/bmp，且不超过 2MB")
    data = await file.read()
    if len(data) > MAX_AVATAR:
        return _err("头像需 2MB 以内")

    # 部分 Windows 10 的 WIC 没有 WebP 解码器（桌面端/灵动岛都靠它），
    # 上传时就转成 PNG 存盘，保证任何客户端都能显示。
    if ext == ".webp":
        try:
            from io import BytesIO
            from PIL import Image
            with Image.open(BytesIO(data)) as img:
                img.load()
                frame = img.convert("RGBA") if img.mode not in ("RGB", "RGBA") else img.copy()
                out = BytesIO()
                frame.save(out, format="PNG")
            data = out.getvalue()
            ext = ".png"
        except Exception:
            return _err("头像图片无法解析，请换一张 png/jpg 再试")

    name = f"{_now()}-{security.gen_token(6)}{ext}"
    (AVATAR_DIR / name).write_bytes(data)
    url = f"/uploads/avatars/{name}"
    prev = u.get("avatar") or ""
    execute("UPDATE users SET avatar = ? WHERE id = ?", (url, u["id"]))
    if prev.startswith("/uploads/avatars/"):
        try:
            (UPLOAD_DIR / prev[len("/uploads/"):]).unlink()
        except Exception:
            pass
    return {"ok": True, "avatar": url}


def normalize_stored_avatars() -> None:
    """把历史 WebP/AVIF 头像转成 PNG。

    旧版本允许直接上传 WebP/AVIF，而桌面端（含灵动岛）用 WIC 解码，
    部分 Windows 10 机器没有对应解码器，头像就显示不出来。启动时转一次
    并回写 users.avatar，失败不影响服务。
    """
    try:
        from io import BytesIO
        from PIL import Image
    except Exception:
        return

    try:
        rows = query_all("SELECT id, avatar FROM users WHERE avatar LIKE '/uploads/avatars/%'")
    except Exception:
        return

    converted = 0
    for row in rows:
        rel = (row["avatar"] or "")[len("/uploads/"):]
        src = UPLOAD_DIR / rel
        if src.suffix.lower() not in {".webp", ".avif"} or not src.is_file():
            continue
        try:
            with Image.open(src) as img:
                img.load()
                frame = img.convert("RGBA") if img.mode not in ("RGB", "RGBA") else img.copy()
                out = BytesIO()
                frame.save(out, format="PNG")
            dst = src.with_suffix(".png")
            dst.write_bytes(out.getvalue())
            execute_update("UPDATE users SET avatar = ? WHERE id = ?",
                           (f"/uploads/avatars/{dst.name}", row["id"]))
            try:
                src.unlink()
            except Exception:
                pass
            converted += 1
        except Exception as e:
            log.warning("头像格式转换失败 %s：%s", src.name, e)

    if converted:
        log.info("已把 %d 个 WebP/AVIF 头像转换为 PNG", converted)


# ---------------- 在线 / 用户 / 历史 ----------------
@router.get("/online")
def online():
    return {"ok": True, **hub.online_snapshot()}


@router.get("/users")
def users(request: Request, authorization: Optional[str] = Header(default=None)):
    u = _me(None, request, authorization)
    if not u:
        return _err("请先登录", 401)
    # 在线快照同时给出「在玩什么」与设备数/IP：原生聊天室要和网页版一样能看到这些。
    snap = hub.online_snapshot()
    online_map = {x["id"]: x for x in snap["users"]}
    # lastSeen = 最后登录 / 最后在线 / 会话活跃 / 最后发言 取最大（毫秒），
    # 与后台「最后活跃」口径保持一致（会话活跃来自 sessions.last_seen，浏览器打开页面即会刷新）。
    rows = query_all(
        "SELECT u.id, u.username, u.nickname, u.avatar, u.last_login_at, u.is_ai, "
        "(SELECT MAX(o.last_seen) FROM online o WHERE o.user_id = u.id) AS online_seen, "
        "(SELECT MAX(s.last_seen) FROM sessions s WHERE s.user_id = u.id) AS session_seen, "
        "(SELECT MAX(m.created_at) FROM messages m WHERE m.from_id = u.id) AS msg_seen, "
        "COALESCE(e.exp, 0) AS exp "
        "FROM users u LEFT JOIN user_exp e ON e.user_id = u.id "
        "WHERE u.is_active=1 AND u.is_admin=0 ORDER BY u.id DESC")
    # 离线（局域网）模式只显示真正在线的人，隐藏历史注册账号和消息影子用户。
    if os.getenv("EYA_LAN_MODE") == "1":
        rows = [r for r in rows if r["id"] in online_map and not r["is_ai"]]
    out = []
    for r in rows:
        login_seen = r["last_login_at"] or 0
        if 0 < login_seen < 1_000_000_000_000:
            login_seen *= 1000    # 兼容旧数据：云游戏登录曾把「秒」写进毫秒字段
        last_seen = max(login_seen, r["online_seen"] or 0,
                        r["session_seen"] or 0, r["msg_seen"] or 0)
        info = online_map.get(r["id"]) or {}
        out.append({"id": r["id"], "username": r["username"], "nickname": r["nickname"],
                    "avatar": r["avatar"] or "", "displayName": CL.display_name(r),
                    "level": LV.level_of(r["exp"]), "exp": int(r["exp"] or 0),
                    "online": r["id"] in online_map, "lastSeen": last_seen,
                    "activity": info.get("activity", "") or "",
                    "devices": info.get("devices", []) or [],
                    "isAi": bool(r["is_ai"])})
    return {"ok": True, "users": out}


def _in_room(uid: int, room: str) -> bool:
    match = re.fullmatch(r"pm:([0-9]{1,19}):([0-9]{1,19})", room)
    return room == "group" or bool(match and uid in map(int, match.groups()))


@router.get("/chat/conversations")
def conversations(request: Request, cursor: int = 0, snapshot: int = 0, limit: int = 50,
                  authorization: Optional[str] = Header(default=None)):
    u = _me(None, request, authorization)
    if not u:
        return _err("请先登录", 401)
    uid = u["id"]
    cursor, limit = max(0, cursor), max(1, min(limit, 200))
    # 用快照时的最大消息号固定跨页结果。新消息从该位置增量补拉。
    bounds = query_one("SELECT COALESCE(MAX(id),0) AS mid, "
                       "(SELECT COALESCE(MAX(seq),0) FROM chat_recalls) AS seq FROM messages")
    high = min(snapshot, bounds["mid"]) if snapshot > 0 else bounds["mid"]
    rows = query_all(
        "WITH rooms(room) AS (SELECT 'group' UNION SELECT room FROM messages WHERE from_id=? AND id<=? "
        "UNION SELECT room FROM messages WHERE to_id=? AND id<=?) " + CL._MSG_SELECT +
        "JOIN rooms ON m.id=(SELECT z.id FROM messages z WHERE z.room=rooms.room AND z.id<=? "
        "ORDER BY z.created_at DESC,z.id DESC LIMIT 1) "
        "ORDER BY m.created_at DESC, m.id DESC LIMIT ? OFFSET ?",
        (uid, high, uid, high, high, limit + 1, cursor))
    items = [CL.shape_msg(r, u) for r in rows[:limit] if _in_room(uid, r["room"])]
    _attach_redpackets(items, uid)
    return {"ok": True, "messages": items, "maxId": high, "recallCursor": bounds["seq"],
            "nextCursor": cursor + limit if len(rows) > limit else 0,
            "unread": CL.unread_for(uid), "mentionGroup": CL.mention_for(uid)}


@router.get("/chat/recalls")
def recalls(request: Request, since: int = 0, limit: int = 200,
            authorization: Optional[str] = Header(default=None)):
    u = _me(None, request, authorization)
    if not u:
        return _err("请先登录", 401)
    limit = max(1, min(limit, 500))
    rows = query_all(
        "SELECT c.seq, m.id FROM chat_recalls c JOIN messages m ON m.id=c.message_id "
        "WHERE c.seq>? AND (m.room='group' OR m.from_id=? OR m.to_id=?) ORDER BY c.seq LIMIT ?",
        (since, u["id"], u["id"], limit))
    return {"ok": True, "ids": [r["id"] for r in rows], "hasMore": len(rows) == limit,
            "cursor": rows[-1]["seq"] if rows else since}


@router.get("/history")
def history(request: Request, room: str = "group", limit: int = 500, before: int = 0,
            before_ts: int = 0, after: int = 0, after_ts: int = 0, around: int = 0,
            authorization: Optional[str] = Header(default=None)):
    u = _me(None, request, authorization)
    if not u:
        return _err("请先登录", 401)
    if not _in_room(u["id"], room):
        return _err("无权查看该会话", 403)
    limit = max(1, min(limit, 500))
    base = CL._MSG_SELECT
    order = "ORDER BY m.created_at DESC, m.id DESC"
    cond, args = "WHERE m.room=?", (room,)
    if around:
        # around=-1 表示第一条未读，正数表示搜索/通知定位的消息。
        if around == -1:
            anchor = query_one(
                "SELECT m.created_at,m.id FROM messages m "
                "LEFT JOIN read_state r ON r.user_id=? AND r.room=m.room "
                "WHERE m.room=? AND m.recalled=0 AND m.from_id<>? "
                "AND (m.created_at,m.id)>(COALESCE(r.last_read_at,0),COALESCE(r.last_read_id,0)) "
                "ORDER BY m.created_at,m.id LIMIT 1", (u["id"], room, u["id"]))
        else:
            anchor = query_one("SELECT created_at,id FROM messages WHERE room=? AND id=?", (room, around))
        if not anchor:
            return _err("未找到该消息", 404)
        args += (anchor["created_at"], anchor["id"])
        left = query_all(base + cond + " AND (m.created_at,m.id)<(?,?) " + order + " LIMIT ?",
                         args + (limit // 2,))
        right = query_all(base + cond + " AND (m.created_at,m.id)>=(?,?) ORDER BY m.created_at,m.id LIMIT ?",
                          args + (limit - len(left),))
        lst = [CL.shape_msg(r, u) for r in left[::-1] + right]
        _attach_redpackets(lst, u["id"])
        return {"ok": True, "messages": lst, "anchorId": anchor["id"],
                "hasMore": len(left) == limit // 2, "hasNewer": len(lst) == limit}
    if after_ts:
        rows = query_all(base + cond + " AND (m.created_at,m.id)>(?,?) ORDER BY m.created_at,m.id LIMIT ?",
                         args + (after_ts, after, limit))
        lst = [CL.shape_msg(r, u) for r in rows]
        _attach_redpackets(lst, u["id"])
        return {"ok": True, "messages": lst, "hasNewer": len(rows) == limit}
    if before_ts:
        cond += " AND (m.created_at < ? OR (m.created_at = ? AND m.id < ?))"
        args = args + (before_ts, before_ts, before or 9223372036854775807)
    elif before:
        cond += " AND m.id < ?"
        args = args + (before,)
    rows = query_all(base + cond + " " + order + " LIMIT ?", args + (limit,))
    lst = [CL.shape_msg(r, u) for r in reversed(rows)]
    _attach_redpackets(lst, u["id"])
    return {"ok": True, "messages": lst, "hasMore": len(rows) == limit}


# ---------------- 已读 / 未读 ----------------
@router.get("/unread")
def unread(request: Request, authorization: Optional[str] = Header(default=None)):
    u = _me(None, request, authorization)
    if not u:
        return _err("请先登录", 401)
    return {"ok": True, "unread": CL.unread_for(u["id"]), "mentionGroup": CL.mention_for(u["id"])}


@router.post("/read")
async def read(request: Request, payload: dict = Body(...), authorization: Optional[str] = Header(default=None)):
    u = _me(None, request, authorization)
    if not u:
        return _err("请先登录", 401)
    room = str(payload.get("room") or "")
    if not _in_room(u["id"], room):
        return _err("无权查看该会话", 403)
    if "lastVisibleMessageId" in payload:
        target = query_one("SELECT id,created_at FROM messages WHERE room=? AND id=?",
                           (room, str(payload["lastVisibleMessageId"])))
        if not target:
            return _err("消息不属于该会话")
    else:
        target = query_one("SELECT id,created_at FROM messages WHERE room=? "
                           "ORDER BY created_at DESC,id DESC LIMIT 1", (room,))
    execute("INSERT INTO read_state (user_id, room, last_read_id, last_read_at, updated_at) VALUES (?,?,?,?,?) "
            "ON CONFLICT(user_id, room) DO UPDATE SET last_read_id=excluded.last_read_id, "
            "last_read_at=excluded.last_read_at, updated_at=excluded.updated_at "
            "WHERE (excluded.last_read_at,excluded.last_read_id)>(read_state.last_read_at,read_state.last_read_id)",
            (u["id"], room, target["id"] if target else 0, target["created_at"] if target else 0, _now()))
    stored = query_one("SELECT last_read_id,last_read_at FROM read_state WHERE user_id=? AND room=?",
                       (u["id"], room))
    max_id, max_ts = stored["last_read_id"], stored["last_read_at"]
    await hub.broadcast_read(u, room, max_id, max_ts)
    return {"ok": True, "lastReadId": max_id, "lastReadAt": max_ts,
            "unread": CL.unread_for(u["id"]), "mentionGroup": CL.mention_for(u["id"])}


@router.get("/read-state")
def read_state(request: Request, room: str = "", authorization: Optional[str] = Header(default=None)):
    u = _me(None, request, authorization)
    if not u:
        return _err("请先登录", 401)
    if not _in_room(u["id"], room):
        return _err("无权查看该会话", 403)
    rows = query_all(
        "SELECT r.user_id, r.last_read_id, r.last_read_at, r.updated_at, "
        "COALESCE(NULLIF(w.nickname,''), w.username) AS username "
        "FROM read_state r JOIN users w ON w.id = r.user_id WHERE r.room = ?", (room,))
    return {"ok": True, "states": [{"userId": r["user_id"], "username": r["username"],
                                    "lastReadId": r["last_read_id"], "lastReadAt": r["last_read_at"],
                                    "updatedAt": r["updated_at"]} for r in rows]}


# ---------------- 搜索 ----------------
@router.get("/search")
def search(request: Request, q: str = "", type: str = "", sender: str = "", room: str = "",
           frm: int = 0, to: int = 0, limit: int = 50, offset: int = 0,
           authorization: Optional[str] = Header(default=None)):
    u = _me(None, request, authorization)
    if not u:
        return _err("请先登录", 401)
    if room and not _in_room(u["id"], room):
        return _err("无权查看该会话", 403)
    limit = max(1, min(limit, 200))
    where, params = ["m.recalled=0"], []
    if room == "group":
        where.append("m.room='group'")
    elif re.match(r"^pm:\d+:\d+$", room):
        where.append("m.room=?")
        params.append(room)
    else:
        where.append("(m.room='group' OR m.from_id=? OR m.to_id=?)")
        params += [u["id"], u["id"]]
    if type in ("text", "file", "image", "video", "sticker", "redpacket"):
        where.append("m.type=?")
        params.append(type)
    elif type in ("image", "video", "media"):
        where.append("m.type IN ('image','video')")
    if q:
        if type == "file":
            where.append("m.file_name LIKE ?")
            params.append(f"%{q}%")
        elif type in ("image", "video", "media"):
            pass
        elif type == "text":
            where.append("m.content LIKE ?")
            params.append(f"%{q}%")
        else:
            where.append("(m.content LIKE ? OR m.file_name LIKE ?)")
            params += [f"%{q}%", f"%{q}%"]
    if sender:
        where.append("(w.nickname LIKE ? OR w.username LIKE ?)")
        params += [f"%{sender}%", f"%{sender}%"]
    if frm:
        where.append("m.created_at >= ?")
        params.append(frm)
    if to:
        where.append("m.created_at <= ?")
        params.append(to)
    sql = ("SELECT m.*, COALESCE(NULLIF(w.nickname,''), w.username, '已注销用户') AS from_name, "
           "COALESCE(w.avatar,'') AS from_avatar, COALESCE(e.exp, 0) AS from_exp "
           "FROM messages m LEFT JOIN users w ON w.id = m.from_id "
           "LEFT JOIN user_exp e ON e.user_id = m.from_id WHERE " + " AND ".join(where) +
           " ORDER BY m.id DESC LIMIT ? OFFSET ?")
    rows = query_all(sql, (*params, limit, offset))
    msgs = [CL.shape_msg(r, u) for r in rows]
    _attach_redpackets(msgs, u["id"])
    return {"ok": True, "messages": msgs, "count": len(rows),
            "hasMore": len(rows) == limit, "nextOffset": offset + len(rows)}


# ---------------- 文件上传 ----------------
@router.post("/upload")
async def upload_file(request: Request, file: UploadFile = File(...),
                      authorization: Optional[str] = Header(default=None)):
    u = _me(None, request, authorization)
    if not u:
        return _err("请先登录", 401)
    raw_name = _decode_upload_name(file.filename or "")
    ext = pathlib.Path(raw_name).suffix.lower()
    mt = (file.content_type or "").lower()
    is_img = mt.startswith("image/") or ext in _IMG_EXT
    is_vid = (not is_img) and (mt.startswith("video/") or ext in _VID_EXT)

    # 流式落盘：边读边写边算 sha256，不再把整个文件读进内存。
    # 原来是 await file.read() + write_bytes，50MB 的视频峰值要占 100MB。
    fd, tmp_path = tempfile.mkstemp(dir=str(UPLOAD_DIR), prefix=".upload-")
    sha = hashlib.sha256()
    head = b""
    size = 0
    try:
        with os.fdopen(fd, "wb") as out:
            while True:
                chunk = await file.read(1024 * 1024)
                if not chunk:
                    break
                size += len(chunk)
                if size > MAX_UPLOAD:
                    return _err("文件超过 50MB 限制", 413)
                if len(head) < 32:
                    head += chunk[:32 - len(head)]
                sha.update(chunk)
                out.write(chunk)

        if not is_img and not is_vid:
            # 文件名没有可用扩展名（被 MIME 编码截断、或本就无扩展名）时按文件头兜底，
            # 否则图片/视频会被误判成普通文件，既不能预览、下载名也不对。
            kind, sniff_ext = _sniff_media(head)
            if kind == "image":
                is_img, ext = True, (ext or sniff_ext)
            elif kind == "video":
                is_vid, ext = True, (ext or sniff_ext)
        sub = "images" if is_img else ("videos" if is_vid else "files")
        # 内容寻址 + 去重：同一份内容（比如反复转发的 40MB 视频）只存一份，
        # 文件名带 30 天 immutable 缓存，重复上传直接复用。
        name = f"{sha.hexdigest()[:32]}{ext[:12]}"
        dst = UPLOAD_DIR / sub / name
        dedup = dst.exists()
        if not dedup:
            os.replace(tmp_path, dst)
    finally:
        if os.path.exists(tmp_path):
            os.unlink(tmp_path)

    # 发送文件经验（图片/视频/文件都算；每天有上限）
    try:
        LV.grant(u["id"], "upload", ref=(raw_name or name)[:80], remark="发送文件")
    except Exception:
        pass
    # 只给图片生成气泡预览用的小图；原图保持原样，点开看的还是原文件。
    thumb_url = media.make_thumbnail(dst) if is_img else None
    return {"ok": True, "url": f"/uploads/{sub}/{name}", "thumbUrl": thumb_url,
            "name": raw_name or name,
            "size": size, "isImage": is_img, "isVideo": is_vid, "dedup": dedup}


# ---------------- 表情包 ----------------
def _sticker_out(s) -> dict:
    return {"id": s["id"], "url": s["file_path"], "name": s["file_name"], "size": s["file_size"],
            "sendCount": s["send_count"], "uploaderId": s["uploader_id"], "createdAt": s["created_at"]}


@router.get("/stickers")
def list_stickers(request: Request, sort: str = "hot", limit: int = 120, offset: int = 0,
                  authorization: Optional[str] = Header(default=None)):
    u = _me(None, request, authorization)
    if not u:
        return _err("请先登录", 401)
    order = "id DESC" if sort == "time" else "send_count DESC, id DESC"
    rows = query_all(f"SELECT * FROM stickers WHERE active=1 ORDER BY {order} LIMIT ? OFFSET ?",
                     (min(limit, 300), max(offset, 0)))
    total = query_one("SELECT COUNT(*) AS c FROM stickers WHERE active=1")["c"]
    return {"ok": True, "sort": sort, "stickers": [_sticker_out(r) for r in rows],
            "total": total, "isAdmin": bool(u.get("is_admin"))}


@router.post("/stickers")
async def upload_sticker(request: Request, file: UploadFile = File(...),
                         authorization: Optional[str] = Header(default=None)):
    import hashlib
    u = _me(None, request, authorization)
    if not u:
        return _err("请先登录", 401)
    ext = pathlib.Path(file.filename or "").suffix.lower()
    if not (file.content_type or "").startswith("image/") or ext not in _STICKER_EXT:
        return _err("仅支持 png/jpg/gif/webp/bmp，且不超过 2MB")
    data = await file.read()
    if len(data) > MAX_STICKER:
        return _err("表情包需 2MB 以内", 413)
    h = hashlib.sha256(data).hexdigest()
    exist = query_one("SELECT * FROM stickers WHERE hash = ?", (h,))
    if exist:
        if not exist["active"]:
            execute("UPDATE stickers SET active=1 WHERE id=?", (exist["id"],))
        return {"ok": True, "sticker": _sticker_out(query_one("SELECT * FROM stickers WHERE id=?", (exist["id"],))), "dedup": True}
    name = f"{_now()}-{h[:12]}{ext}"
    (STICKER_DIR / name).write_bytes(data)
    sid = execute("INSERT INTO stickers (file_path, file_name, file_size, hash, uploader_id, send_count, active, created_at) "
                  "VALUES (?,?,?,?,?,0,1,?)",
                  (f"/uploads/stickers/{name}", (file.filename or name)[:200], len(data), h, u["id"], _now()))
    return {"ok": True, "sticker": _sticker_out(query_one("SELECT * FROM stickers WHERE id=?", (sid,)))}


@router.delete("/stickers/{sticker_id}")
def delete_sticker(sticker_id: int, request: Request, authorization: Optional[str] = Header(default=None)):
    u = _me(None, request, authorization)
    if not u:
        return _err("请先登录", 401)
    if not u.get("is_admin"):
        return _err("需要管理员权限", 403)
    s = query_one("SELECT * FROM stickers WHERE id = ?", (sticker_id,))
    if not s:
        return _err("表情不存在", 404)
    execute("UPDATE stickers SET active=0 WHERE id=?", (sticker_id,))
    return {"ok": True}


# ---------------- 联系人备注 / 置顶 ----------------
# 每个用户只影响自己看到的联系人：给别人备注、把某人（含小火人）置顶/取消置顶。
@router.get("/contacts")
def contacts(request: Request, authorization: Optional[str] = Header(default=None)):
    u = _me(None, request, authorization)
    if not u:
        return _err("请先登录", 401)
    uid = u["id"]
    rows = query_all("SELECT peer_id, note, pinned FROM contact_notes WHERE owner_id = ?", (uid,))
    notes: dict = {}
    pinned: set = set()
    for r in rows:
        if r["note"]:
            notes[str(r["peer_id"])] = r["note"]
        if r["pinned"]:
            pinned.add(int(r["peer_id"]))
    # 小火人默认置顶：没有记录（或仍为置顶）就算置顶；用户取消后不再自动置顶
    ai = query_one("SELECT id FROM users WHERE is_ai = 1 LIMIT 1")
    ai_id = int(ai["id"]) if ai else 0
    if ai_id:
        has = query_one("SELECT pinned FROM contact_notes WHERE owner_id = ? AND peer_id = ?", (uid, ai_id))
        if has is None or int(has["pinned"] or 0) == 1:
            pinned.add(ai_id)
    return {"ok": True, "notes": notes, "pinned": sorted(pinned), "aiId": ai_id}


@router.post("/contacts/note")
def set_contact_note(request: Request, payload: dict = Body(...),
                     authorization: Optional[str] = Header(default=None)):
    u = _me(None, request, authorization)
    if not u:
        return _err("请先登录", 401)
    peer = int(payload.get("peerId") or 0)
    note = str(payload.get("note") or "").strip()[:30]
    if peer <= 0 or peer == u["id"]:
        return _err("联系人无效")
    person = query_one("SELECT is_ai FROM users WHERE id = ?", (peer,))
    if not person:
        return _err("用户不存在", 404)
    # 初次修改小火人备注时沿用默认置顶，已有记录则不动置顶状态。
    execute(
        "INSERT INTO contact_notes (owner_id, peer_id, note, pinned, updated_at) VALUES (?, ?, ?, ?, ?) "
        "ON CONFLICT(owner_id, peer_id) DO UPDATE SET note = excluded.note, updated_at = excluded.updated_at",
        (u["id"], peer, note, int(person["is_ai"] or 0), security.now_ms()))
    return {"ok": True, "note": note}


@router.post("/contacts/pin")
def set_contact_pin(request: Request, payload: dict = Body(...),
                    authorization: Optional[str] = Header(default=None)):
    u = _me(None, request, authorization)
    if not u:
        return _err("请先登录", 401)
    peer = int(payload.get("peerId") or 0)
    pinned = 1 if payload.get("pinned") else 0
    if peer <= 0 or peer == u["id"]:
        return _err("联系人无效")
    if not query_one("SELECT id FROM users WHERE id = ?", (peer,)):
        return _err("用户不存在", 404)
    execute(
        "INSERT INTO contact_notes (owner_id, peer_id, note, pinned, updated_at) VALUES (?, ?, '', ?, ?) "
        "ON CONFLICT(owner_id, peer_id) DO UPDATE SET pinned = excluded.pinned, updated_at = excluded.updated_at",
        (u["id"], peer, pinned, security.now_ms()))
    return {"ok": True, "pinned": bool(pinned)}