"""群文件：群聊大厅的共享文件区。

与聊天消息完全独立：消息只负责「发没发」，这里负责文件列表、上传、下载、删除。
上传走分片（8MB/片），支持 2GB 大文件；服务端按 sha256 内容去重。
"""
from __future__ import annotations

import hashlib
import json
import logging
import os
import pathlib
import re
import shutil
import uuid
from typing import Optional

from fastapi import APIRouter, Body, Header, Request
from fastapi.responses import FileResponse, JSONResponse

from .. import levelcore as LV
from .. import security
from ..config import GROUP_FILE_DIR, GROUP_UPLOAD_DIR, MAX_GROUP_FILE
from ..db import execute, execute_update, query_all, query_one
from ..deps import resolve_user

router = APIRouter(prefix="/api/chat/group-files", tags=["group-files"])

log = logging.getLogger("gateway")

CHUNK_SIZE = 4 * 1024 * 1024
SESSION_TTL = 24 * 3600
MAX_NAME_LEN = 180

_BAD_NAME_RE = re.compile(r"[\\/:*?\"<>|\x00-\x1f]")


def _now() -> int:
    return security.now_ms()


def _err(msg: str, status: int = 400):
    return JSONResponse({"ok": False, "error": msg}, status_code=status)


def _me(request: Request, authorization: Optional[str]):
    return resolve_user(request, authorization)


def _safe_name(raw: str) -> str:
    name = pathlib.PurePath((raw or "").strip()).name
    name = _BAD_NAME_RE.sub("_", name).strip(" .")
    if not name:
        name = "未命名文件"
    return name[:MAX_NAME_LEN]


def _session_dir(upload_id: str) -> pathlib.Path:
    return GROUP_UPLOAD_DIR / upload_id


def _load_meta(upload_id: str) -> Optional[dict]:
    if not re.fullmatch(r"[0-9a-f]{32}", upload_id):
        return None
    meta_path = _session_dir(upload_id) / "meta.json"
    if not meta_path.exists():
        return None
    try:
        return json.loads(meta_path.read_text(encoding="utf-8"))
    except Exception:
        return None


def _cleanup_stale() -> None:
    """清掉超过 24 小时没完成的上传会话，避免临时分片一直占盘。"""
    deadline = _now() // 1000 - SESSION_TTL
    for entry in GROUP_UPLOAD_DIR.glob("*"):
        try:
            if entry.is_dir() and entry.stat().st_mtime < deadline:
                shutil.rmtree(entry, ignore_errors=True)
        except Exception:
            pass


def _shape(row, viewer: dict) -> dict:
    return {
        "id": row["id"],
        "name": row["name"],
        "size": row["size"],
        "downloads": row["downloads"],
        "createdAt": row["created_at"],
        "uploaderId": row["uploader_id"],
        "uploaderName": row["from_name"],
        "uploaderAvatar": row["from_avatar"],
        "canDelete": row["uploader_id"] == viewer["id"] or bool(viewer.get("is_admin")),
        "url": f"/api/chat/group-files/download/{row['share_key']}",
    }


@router.get("")
def list_files(request: Request, keyword: str = "", offset: int = 0, limit: int = 100,
               authorization: Optional[str] = Header(default=None)):
    u = _me(request, authorization)
    if not u:
        return _err("请先登录", 401)

    offset = max(0, offset)
    limit = max(1, min(limit, 200))
    where = ""
    params: list = []
    keyword = (keyword or "").strip()
    if keyword:
        where = " WHERE g.name LIKE ?"
        params.append(f"%{keyword}%")

    rows = query_all(
        "SELECT g.*, COALESCE(NULLIF(w.nickname,''), w.username, '已注销用户') AS from_name, "
        "COALESCE(w.avatar,'') AS from_avatar "
        "FROM group_files g LEFT JOIN users w ON w.id = g.uploader_id" + where +
        " ORDER BY g.id DESC LIMIT ? OFFSET ?",
        (*params, limit + 1, offset))
    has_more = len(rows) > limit
    rows = rows[:limit]
    return {"ok": True, "files": [_shape(r, u) for r in rows], "hasMore": has_more,
            "nextOffset": offset + len(rows)}


@router.post("/upload/init")
def upload_init(request: Request, payload: dict = Body(...),
                authorization: Optional[str] = Header(default=None)):
    u = _me(request, authorization)
    if not u:
        return _err("请先登录", 401)

    name = _safe_name(str(payload.get("name") or ""))
    try:
        size = int(payload.get("size") or 0)
    except Exception:
        return _err("文件大小不合法")

    if size <= 0:
        return _err("文件为空")
    if size > MAX_GROUP_FILE:
        return _err(f"单个文件不能超过 {MAX_GROUP_FILE // (1024 ** 3)}GB", 413)

    _cleanup_stale()

    upload_id = uuid.uuid4().hex
    directory = _session_dir(upload_id)
    directory.mkdir(parents=True, exist_ok=True)
    meta = {"name": name, "size": size, "user_id": u["id"], "created_at": _now()}
    (directory / "meta.json").write_text(json.dumps(meta, ensure_ascii=False), encoding="utf-8")
    return {"ok": True, "uploadId": upload_id, "chunkSize": CHUNK_SIZE,
            "chunks": (size + CHUNK_SIZE - 1) // CHUNK_SIZE}


@router.put("/upload/{upload_id}/{index}")
async def upload_chunk(upload_id: str, index: int, request: Request,
                       authorization: Optional[str] = Header(default=None)):
    u = _me(request, authorization)
    if not u:
        return _err("请先登录", 401)

    meta = _load_meta(upload_id)
    if not meta:
        return _err("上传会话不存在或已过期", 404)
    if meta.get("user_id") != u["id"]:
        return _err("无权上传到该会话", 403)

    chunks = (int(meta["size"]) + CHUNK_SIZE - 1) // CHUNK_SIZE
    if index < 0 or index >= chunks:
        return _err("分片序号越界")

    target = _session_dir(upload_id) / f"{index}.part"
    received = 0
    try:
        with open(target, "wb") as out:
            async for piece in request.stream():
                if not piece:
                    continue
                received += len(piece)
                if received > CHUNK_SIZE:
                    out.close()
                    target.unlink(missing_ok=True)
                    return _err("分片超过大小限制", 413)
                out.write(piece)
    except Exception as ex:
        target.unlink(missing_ok=True)
        log.warning("群文件分片写入失败：%s", ex)
        return _err("分片写入失败")

    return {"ok": True, "index": index, "size": received}


@router.post("/upload/{upload_id}/complete")
def upload_complete(upload_id: str, request: Request,
                    authorization: Optional[str] = Header(default=None)):
    u = _me(request, authorization)
    if not u:
        return _err("请先登录", 401)

    meta = _load_meta(upload_id)
    if not meta:
        return _err("上传会话不存在或已过期", 404)
    if meta.get("user_id") != u["id"]:
        return _err("无权完成该上传", 403)

    directory = _session_dir(upload_id)
    parts = sorted(directory.glob("*.part"), key=lambda p: int(p.stem))
    expected = (int(meta["size"]) + CHUNK_SIZE - 1) // CHUNK_SIZE
    if len(parts) != expected:
        return _err(f"分片不完整：{len(parts)}/{expected}")

    merged = directory / "merged"
    sha = hashlib.sha256()
    total = 0
    with open(merged, "wb") as out:
        for part in parts:
            with open(part, "rb") as src:
                while True:
                    buf = src.read(1024 * 1024)
                    if not buf:
                        break
                    total += len(buf)
                    sha.update(buf)
                    out.write(buf)

    if total != int(meta["size"]):
        merged.unlink(missing_ok=True)
        return _err("文件大小与声明不一致")

    digest = sha.hexdigest()
    ext = pathlib.Path(meta["name"]).suffix.lower()[:12]
    disk_name = digest[:32] + ext
    dst = GROUP_FILE_DIR / disk_name
    if dst.exists():
        merged.unlink(missing_ok=True)
    else:
        os.replace(merged, dst)

    share_key = uuid.uuid4().hex
    file_id = execute(
        "INSERT INTO group_files (name, disk_name, size, sha256, uploader_id, downloads, share_key, created_at) "
        "VALUES (?,?,?,?,?,0,?,?)",
        (meta["name"], disk_name, total, digest, u["id"], share_key, _now()))

    shutil.rmtree(directory, ignore_errors=True)

    try:
        LV.grant(u["id"], "upload", ref=meta["name"][:80], remark="上传群文件")
    except Exception:
        pass

    row = query_one(
        "SELECT g.*, COALESCE(NULLIF(w.nickname,''), w.username, '已注销用户') AS from_name, "
        "COALESCE(w.avatar,'') AS from_avatar "
        "FROM group_files g LEFT JOIN users w ON w.id = g.uploader_id WHERE g.id = ?", (file_id,))
    return {"ok": True, "file": _shape(row, u)}


@router.delete("/{file_id}")
def delete_file(file_id: int, request: Request,
                authorization: Optional[str] = Header(default=None)):
    u = _me(request, authorization)
    if not u:
        return _err("请先登录", 401)

    row = query_one("SELECT * FROM group_files WHERE id = ?", (file_id,))
    if not row:
        return _err("文件不存在", 404)
    if row["uploader_id"] != u["id"] and not u.get("is_admin"):
        return _err("只能删除自己上传的文件", 403)

    execute_update("DELETE FROM group_files WHERE id = ?", (file_id,))
    remain = query_one("SELECT COUNT(*) AS c FROM group_files WHERE disk_name = ?", (row["disk_name"],))
    if remain and remain["c"] == 0:
        (GROUP_FILE_DIR / row["disk_name"]).unlink(missing_ok=True)
    return {"ok": True}


@router.get("/download/{share_key}")
def download_file(share_key: str):
    """公开下载（share_key 是随机串）；FileResponse 自带 Range，支持多线程续传。"""
    row = query_one("SELECT * FROM group_files WHERE share_key = ?", (share_key,))
    if not row:
        return _err("文件不存在", 404)
    path = GROUP_FILE_DIR / row["disk_name"]
    if not path.exists():
        return _err("文件已被清理", 404)
    execute_update("UPDATE group_files SET downloads = downloads + 1 WHERE id = ?", (row["id"],))
    return FileResponse(path, filename=row["name"], media_type="application/octet-stream")
