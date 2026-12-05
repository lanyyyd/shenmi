"""云存档模块：游戏存档（zip）的上传 / 下载 / 备注 / 共享。

内置游戏：植物大战僵尸(pvz) / 植物大战僵尸杂交版新版(pvzhybrid) / 我的世界(minecraft)；
用户可自行添加游戏名（存档目录由客户端本地保存，服务端只登记名字）。
- 只接受单个 .zip 文件（服务端强校验扩展名，客户端另有拖拽限制）；
- 存档按创建时间命名（Asia/Shanghai，如 2026年10月11日14:32），可自定义；
- 共享后所有用户可在该游戏的「共享存档」中看到上传者与时间，备注跟随上传者自己的备注。
"""
from __future__ import annotations

import hashlib
import hmac
import io
import json
import pathlib
import time
import uuid
import zipfile
import zlib
from datetime import datetime, timedelta, timezone
from typing import Optional

from fastapi import APIRouter, Body, Depends, File, Form, Header, HTTPException, Request, UploadFile
from fastapi.responses import FileResponse
from starlette.background import BackgroundTask

from .. import security
from ..config import DATA_DIR, SECRET_KEY
from ..db import execute, query_all, query_one
from ..deps import get_current_user, require_admin, resolve_user

router = APIRouter(prefix="/api/save", tags=["save"])

SAVE_DIR = DATA_DIR / "saves"
SAVE_DIR.mkdir(parents=True, exist_ok=True)
# 增量备份的数据块目录；临时 zip 放在 cas-tmp，下载完立即删除。
CAS_DIR = SAVE_DIR / "cas"
CAS_TMP = SAVE_DIR / "cas-tmp"

# 我的世界模组专用上传口令：只能上传 minecraft 存档，不能读/删别人的数据。
MOD_UPLOAD_TOKEN = "wdsjycd"
# 模组上传的存档保留：最新 3 份 + 昨天最新 1 份 + 三天前最新 1 份。
MOD_KEEP_LATEST = 3
# 签名下载地址有效期（秒）：多线程分片下载大存档可能需要较长时间。
DOWNLOAD_URL_TTL = 3600

BUILTIN_GAMES = {"pvz": "植物大战僵尸", "pvzhybrid": "植物大战僵尸杂交版新版", "minecraft": "我的世界"}
GAMES = BUILTIN_GAMES
_TZ = timezone(timedelta(hours=8))
_seeded = False


def _seed_games() -> None:
    """把内置游戏写进 save_games（幂等），这样列表与校验都只需查表。"""
    global _seeded
    if _seeded:
        return
    now = security.now_s()
    for key, name in BUILTIN_GAMES.items():
        execute(
            "INSERT INTO save_games (game_key, name, visible, created_at) VALUES (?,?,1,?) "
            "ON CONFLICT(game_key) DO UPDATE SET name=excluded.name, visible=1",
            (key, name, now),
        )
    _seeded = True


def game_name_map() -> dict:
    """game_key → 显示名：内置优先，其次用户自定义。"""
    mapping = dict(BUILTIN_GAMES)
    try:
        for row in query_all("SELECT game_key, name FROM save_games"):
            mapping.setdefault(row["game_key"], row["name"])
    except Exception:
        pass
    return mapping


def game_exists(game_key: str) -> bool:
    if not game_key:
        return False
    return game_key in game_name_map()


def _default_name(ms: int) -> str:
    dt = datetime.fromtimestamp(ms / 1000, _TZ)
    return f"{dt.year}年{dt.month}月{dt.day}日{dt.hour:02d}:{dt.minute:02d}"


def _item(row, owner_name: str = "") -> dict:
    return {
        "id": row["id"], "game": row["game"], "name": row["name"], "remark": row["remark"] or "",
        "size": row["file_size"], "fileName": row["file_name"], "shared": bool(row["shared"]),
        "sharedAt": row["shared_at"], "createdAt": row["created_at"],
        "ownerId": row["user_id"], "ownerName": owner_name,
        "source": row["source"] or "auto",
        "gameVersion": row["game_version"] or "",
        "versionName": row["version_name"] or "",
        "saveName": row["save_name"] or "",
        "saveFolder": row["save_folder"] or "",
        "savePath": row["save_path"] or "",
        # 老存档没有 saved_at，退回上传时间
        "savedAt": row["saved_at"] or row["created_at"],
    }


def _download_sig(save_id: int, exp: int) -> str:
    return hmac.new(
        SECRET_KEY.encode(), f"save-download:{save_id}:{exp}".encode(), hashlib.sha256
    ).hexdigest()


def _safe_zip_name(row) -> str:
    base = row["save_name"] or row["name"] or "save"
    if row["version_name"]:
        base += f"_{row['version_name']}"
    ts = row["saved_at"] or row["created_at"]
    base += "_" + datetime.fromtimestamp(ts / 1000, _TZ).strftime("%Y%m%d-%H%M%S")
    for ch in '\\/:*?"<>|\r\n':
        base = base.replace(ch, "_")
    return base[:120] + ".zip"


def _can_access_save(row, user: dict) -> bool:
    return row["user_id"] == user["id"] or bool(row["shared"]) or bool(user.get("is_admin"))


def _mod_user(username: str):
    name = (username or "").strip()[:64]
    if not name:
        return None
    return query_one("SELECT * FROM users WHERE username=? AND is_active=1", (name,))


# ---------------------------------------------------------------- 增量备份

def _rget(row, key: str, default=None):
    try:
        return row[key]
    except Exception:
        return default


def _world_key(version_name: str, save_folder: str, save_name: str = "") -> str:
    version = (version_name or "").strip()
    folder = (save_folder or "").strip() or (save_name or "").strip() or "world"
    return f"{version}::{folder}"[:200]


def _cas_dir(user_id: int, world_key: str) -> pathlib.Path:
    digest = hashlib.sha256(world_key.encode("utf-8")).hexdigest()[:24]
    return CAS_DIR / str(user_id) / digest


def _blob_raw(data: bytes) -> bytes:
    """客户端 blob 格式：1 字节标记（0 原样 / 1 zlib）+ 内容。"""
    if not data:
        return b""
    if data[0] == 1:
        return zlib.decompress(data[1:])
    return data[1:]


def _manifest_hashes(manifest: dict) -> set:
    out = set()
    for entry in manifest.get("files") or []:
        if not isinstance(entry, dict):
            continue
        if entry.get("t") == "region":
            ts = entry.get("ts")
            if ts:
                out.add(ts)
            for chunk in entry.get("chunks") or []:
                if chunk:
                    out.add(chunk)
        else:
            blob = entry.get("b")
            if blob:
                out.add(blob)
    return out


def _valid_manifest(manifest) -> bool:
    return (isinstance(manifest, dict)
            and int(manifest.get("v") or 0) == 2
            and isinstance(manifest.get("files"), list))


def _safe_rel(path: str) -> str:
    path = (path or "").replace("\\", "/").lstrip("/")
    parts = [p for p in path.split("/") if p not in ("", ".", "..")]
    return "/".join(parts)


def _read_blob(dest: pathlib.Path, sha: str):
    if not sha:
        return None
    p = dest / sha
    if not p.exists():
        return None
    try:
        return _blob_raw(p.read_bytes())
    except Exception:
        return None


SECTOR = 4096


def _rebuild_region(dest: pathlib.Path, entry: dict):
    """按 manifest 的区块清单重建 .mca，与客户端 RegionIndex.rebuild 保持一致。"""
    timestamps = _read_blob(dest, entry.get("ts") or "")
    if timestamps is None or len(timestamps) < SECTOR:
        return None
    chunks = entry.get("chunks") or []
    records = []
    total_sectors = 2
    for i in range(1024):
        sha = chunks[i] if i < len(chunks) else ""
        if not sha:
            records.append(None)
            continue
        record = _read_blob(dest, sha)
        if record is None or len(record) < 5:
            return None
        sectors = (len(record) + SECTOR - 1) // SECTOR
        if sectors > 255:
            return None
        total_sectors += sectors
        records.append(record)
    out = bytearray(total_sectors * SECTOR)
    out[SECTOR:SECTOR * 2] = timestamps[:SECTOR]
    sector = 2
    for i, record in enumerate(records):
        if record is None:
            continue
        sectors = (len(record) + SECTOR - 1) // SECTOR
        value = (sector << 8) | sectors
        out[i * 4:i * 4 + 4] = value.to_bytes(4, "big")
        start = sector * SECTOR
        out[start:start + len(record)] = record
        sector += sectors
    return bytes(out)


def _build_zip_from_snapshot(snapshot) -> pathlib.Path:
    """把一份快照合成为兼容旧客户端的 zip。"""
    manifest = json.loads(snapshot["manifest"])
    dest = _cas_dir(snapshot["user_id"], snapshot["world_key"])
    CAS_TMP.mkdir(parents=True, exist_ok=True)
    target = CAS_TMP / f"snap-{snapshot['id']}-{uuid.uuid4().hex[:8]}.zip"
    world = _safe_rel(manifest.get("world") or "world") or "world"
    with zipfile.ZipFile(target, "w") as zf:
        for entry in manifest.get("files") or []:
            if not isinstance(entry, dict):
                continue
            rel = _safe_rel(entry.get("p") or "")
            if not rel:
                continue
            arc = f"{world}/{rel}"
            if entry.get("t") == "region":
                data = _rebuild_region(dest, entry)
                if data is None:
                    continue
                # region 区块本身已压缩，直接存储避免二次压缩。
                zf.writestr(zipfile.ZipInfo(arc), data, compress_type=zipfile.ZIP_STORED)
            else:
                data = _read_blob(dest, entry.get("b") or "")
                if data is None:
                    continue
                zf.writestr(arc, data, compress_type=zipfile.ZIP_DEFLATED)
    return target


def _gc_blobs(user_id: int, world_key: str) -> None:
    """删除该用户该世界里已不被任何快照引用的数据块。"""
    live = set()
    for snap in query_all(
        "SELECT manifest FROM cloud_save_snapshots WHERE user_id=? AND world_key=?",
        (user_id, world_key),
    ):
        try:
            live |= _manifest_hashes(json.loads(snap["manifest"]))
        except Exception:
            pass
    for blob in query_all(
        "SELECT sha256, path FROM cloud_save_blobs WHERE user_id=? AND world_key=?",
        (user_id, world_key),
    ):
        if blob["sha256"] in live:
            continue
        try:
            pathlib.Path(blob["path"]).unlink(missing_ok=True)
        except Exception:
            pass
        execute(
            "DELETE FROM cloud_save_blobs WHERE user_id=? AND world_key=? AND sha256=?",
            (user_id, world_key, blob["sha256"]),
        )


def _delete_save_row(row) -> None:
    """删除一条 cloud_saves：zip 直接删文件，cas 删除快照并回收无引用的 blob。"""
    if not row:
        return
    if (_rget(row, "storage", "zip") or "zip") == "cas":
        snapshot_id = int(_rget(row, "snapshot_id", 0) or 0)
        if snapshot_id:
            snap = query_one("SELECT * FROM cloud_save_snapshots WHERE id=?", (snapshot_id,))
            execute("DELETE FROM cloud_save_snapshots WHERE id=?", (snapshot_id,))
            if snap:
                _gc_blobs(snap["user_id"], snap["world_key"])
    else:
        try:
            pathlib.Path(row["file_path"]).unlink(missing_ok=True)
        except Exception:
            pass
    execute("DELETE FROM cloud_saves WHERE id=?", (row["id"],))


def _prune_mod_saves(user_id: int, version_name: str, save_name: str) -> None:
    """模组存档保留：最新 3 份 + 昨天最新 1 份 + 三天前最新 1 份（去重）。"""
    rows = query_all(
        "SELECT id, COALESCE(saved_at, created_at) AS ts "
        "FROM cloud_saves WHERE user_id=? AND game='minecraft' AND source='mod' "
        "AND version_name=? AND save_name=? ORDER BY ts DESC, id DESC",
        (user_id, version_name, save_name),
    )
    if len(rows) <= MOD_KEEP_LATEST:
        return

    keep = {r["id"] for r in rows[:MOD_KEEP_LATEST]}
    today = datetime.now(_TZ).date()
    for days in (1, 3):
        target = today - timedelta(days=days)
        for r in rows:
            if r["id"] in keep:
                continue
            if datetime.fromtimestamp(r["ts"] / 1000, _TZ).date() == target:
                keep.add(r["id"])
                break

    for r in rows:
        if r["id"] in keep:
            continue
        full = query_one("SELECT * FROM cloud_saves WHERE id=?", (r["id"],))
        _delete_save_row(full)


def _mod_token_ok(authorization: Optional[str]) -> bool:
    raw = (authorization or "").strip()
    if raw.lower().startswith("bearer "):
        raw = raw[7:].strip()
    return bool(raw) and hmac.compare_digest(raw, MOD_UPLOAD_TOKEN)


@router.get("/games")
def games(request: Request = None, authorization: Optional[str] = Header(default=None)):
    """可见游戏：内置 + 已被别人上传过（visible=1）的自定义游戏 + 自己创建但还没公开的。

    自定义游戏会带上创建者填的 save_dir，客户端还原时直接用它做目标路径。
    """
    _seed_games()
    try:
        user = resolve_user(request, authorization)
    except Exception:
        # 未登录/请求对象缺失时不该让列表 500——按匿名处理，只返回已公开的游戏。
        user = None
    uid = user["id"] if user else 0

    rows = query_all(
        "SELECT game_key, name, save_dir, visible, created_by FROM save_games "
        "WHERE visible=1 OR created_by=? ORDER BY created_at",
        (uid,),
    )

    builtin = set(BUILTIN_GAMES)
    games_out = []
    seen = set()
    for key, name in BUILTIN_GAMES.items():
        games_out.append({"key": key, "name": name, "save_dir": "", "builtin": True,
                          "visible": True, "mine": False})
        seen.add(key)

    for r in rows:
        if r["game_key"] in seen or r["game_key"] in builtin:
            continue
        games_out.append({
            "key": r["game_key"], "name": r["name"], "save_dir": r["save_dir"] or "",
            "builtin": False, "visible": bool(r["visible"]), "mine": r["created_by"] == uid,
        })

    return {"ok": True, "games": games_out}


@router.post("/games")
def create_game(payload: dict = Body(...), request: Request = None,
                authorization: Optional[str] = Header(default=None)):
    """新增自定义游戏：只登记名字，存档目录是客户端本地的事。

    同名直接复用已有 key（包括内置游戏名），避免同一款游戏被建出多个条目、
    共享存档因此分散在几个 key 下互相看不见。
    """
    user = resolve_user(request, authorization)
    if not user:
        return {"ok": False, "msg": "未登录"}

    name = (payload.get("name") or "").strip()[:40]
    # 存档目录会随游戏下发给所有人，是「大家约定同一个路径」，所以原样保存不做路径改写。
    save_dir = (payload.get("save_dir") or "").strip()[:400]
    if not name:
        return {"ok": False, "msg": "游戏名不能为空"}

    _seed_games()

    for key, builtin_name in BUILTIN_GAMES.items():
        if builtin_name == name:
            return {"ok": True, "key": key, "name": builtin_name, "existing": True, "builtin": True}

    existing = query_one("SELECT game_key, name, save_dir FROM save_games WHERE name=?", (name,))
    if existing:
        # 之前没填过路径（或换了路径）就补上，方便首个人上传后别人也能还原到同一位置。
        if save_dir and save_dir != (existing["save_dir"] or ""):
            execute("UPDATE save_games SET save_dir=? WHERE game_key=?", (save_dir, existing["game_key"]))
        return {"ok": True, "key": existing["game_key"], "name": existing["name"], "existing": True,
                "save_dir": save_dir or existing["save_dir"] or ""}

    game_key = "save_" + uuid.uuid4().hex[:10]
    execute(
        "INSERT INTO save_games (game_key, name, save_dir, created_by, created_at) VALUES (?,?,?,?,?)",
        (game_key, name, save_dir, user["id"], security.now_s()),
    )
    return {"ok": True, "key": game_key, "name": name, "save_dir": save_dir, "existing": False}


@router.post("/upload")
async def upload(game: str = Form(...), file: UploadFile = File(...),
                 name: str = Form(""), remark: str = Form(""), source: str = Form("auto"),
                 save_dir: str = Form(""),
                 request: Request = None, authorization: Optional[str] = Header(default=None)):
    user = resolve_user(request, authorization)
    if not user:
        return {"ok": False, "msg": "未登录"}
    if not game_exists(game):
        return {"ok": False, "msg": "未知游戏"}
    fname = file.filename or ""
    if pathlib.Path(fname).suffix.lower() != ".zip":
        return {"ok": False, "msg": "仅支持单个 .zip 压缩包"}
    data = await file.read()
    if not data:
        return {"ok": False, "msg": "文件为空"}
    now = security.now_ms()
    item_name = (name or "").strip()[:60] or _default_name(now)
    safe_id = uuid.uuid4().hex
    rel = f"{user['id']}/{game}/{safe_id}.zip"
    abs_path = SAVE_DIR / rel
    abs_path.parent.mkdir(parents=True, exist_ok=True)
    abs_path.write_bytes(data)
    sid = execute(
        "INSERT INTO cloud_saves (user_id, game, name, remark, file_path, file_name, file_size, "
        "shared, source, created_at) VALUES (?,?,?,?,?,?,?,0,?,?)",
        (user["id"], game, item_name, remark[:200], str(abs_path), fname[:200], len(data),
         "drag" if source == "drag" else "auto", now),
    )
    # 首个成功上传的人让这款游戏对所有人可见，并把存档目录记下来（别人还原时用同一路径）。
    execute("UPDATE save_games SET visible=1 WHERE game_key=? AND visible=0", (game,))
    clean_dir = (save_dir or "").strip()[:400]
    if clean_dir:
        execute(
            "UPDATE save_games SET save_dir=? WHERE game_key=? AND (save_dir IS NULL OR save_dir='')",
            (clean_dir, game),
        )

    row = query_one("SELECT * FROM cloud_saves WHERE id = ?", (sid,))
    return {"ok": True, "save": _item(row, user["nickname"] or user["username"])}


@router.post("/mod/upload")
async def mod_upload(
    file: UploadFile = File(...),
    username: str = Form(""),
    version_name: str = Form(""),
    game_version: str = Form(""),
    save_name: str = Form(""),
    save_folder: str = Form(""),
    save_path: str = Form(""),
    saved_at: int = Form(0),
    authorization: Optional[str] = Header(default=None),
):
    """我的世界 Autobackup 模组专用上传：固定口令鉴权，只能写 minecraft 存档。"""
    if not _mod_token_ok(authorization):
        return {"ok": False, "msg": "上传口令无效"}
    user = _mod_user(username)
    if not user:
        return {"ok": False, "msg": f"用户不存在：{username}"}

    fname = file.filename or ""
    if pathlib.Path(fname).suffix.lower() != ".zip":
        return {"ok": False, "msg": "仅支持 .zip 存档"}
    data = await file.read()
    if not data:
        return {"ok": False, "msg": "文件为空"}

    _seed_games()
    now = security.now_ms()
    saved_ms = int(saved_at) if int(saved_at) > 0 else now
    version = version_name.strip()[:120]
    world = save_name.strip()[:120]
    folder = save_folder.strip()[:120]
    item_name = world or folder or _default_name(saved_ms)

    safe_id = uuid.uuid4().hex
    rel = f"{user['id']}/minecraft/{safe_id}.zip"
    abs_path = SAVE_DIR / rel
    abs_path.parent.mkdir(parents=True, exist_ok=True)
    abs_path.write_bytes(data)

    sid = execute(
        "INSERT INTO cloud_saves (user_id, game, name, remark, file_path, file_name, file_size, "
        "shared, source, game_version, version_name, save_name, save_folder, save_path, saved_at, "
        "created_at) VALUES (?,?,?,?,?,?,?,0,'mod',?,?,?,?,?,?,?)",
        (user["id"], "minecraft", item_name, "", str(abs_path), fname[:200], len(data),
         game_version.strip()[:40], version, world, folder, save_path.strip()[:400], saved_ms, now),
    )
    execute("UPDATE save_games SET visible=1 WHERE game_key='minecraft' AND visible=0")
    _prune_mod_saves(user["id"], version, world)

    row = query_one("SELECT * FROM cloud_saves WHERE id = ?", (sid,))
    return {"ok": True, "save": _item(row, user["nickname"] or user["username"])}


@router.post("/mod/v2/prepare")
def mod_prepare(payload: dict = Body(...), authorization: Optional[str] = Header(default=None)):
    """增量上传预检：返回服务端缺少的数据块，客户端只上传这些块。"""
    if not _mod_token_ok(authorization):
        return {"ok": False, "msg": "上传口令无效"}
    user = _mod_user(payload.get("username") or "")
    if not user:
        return {"ok": False, "msg": f"用户不存在：{payload.get('username') or ''}"}
    manifest = payload.get("manifest")
    if not _valid_manifest(manifest):
        return {"ok": False, "msg": "manifest 格式不支持"}

    version = (payload.get("version_name") or "").strip()[:120]
    world = (payload.get("save_name") or "").strip()[:120]
    folder = (payload.get("save_folder") or "").strip()[:120]
    world_key = _world_key(version, folder, world)
    hashes = _manifest_hashes(manifest)
    dest = _cas_dir(user["id"], world_key)
    rows = query_all(
        "SELECT sha256 FROM cloud_save_blobs WHERE user_id=? AND world_key=?",
        (user["id"], world_key),
    )
    # 数据库有记录但磁盘文件被清掉时也要算缺失，避免生成不完整快照。
    present = {r["sha256"] for r in rows if (dest / r["sha256"]).exists()}
    missing = sorted(h for h in hashes if h not in present)
    return {"ok": True, "world_key": world_key, "missing": missing,
            "present": len(hashes) - len(missing), "total": len(hashes)}


@router.post("/mod/v2/upload")
async def mod_upload_v2(
    file: UploadFile = File(...),
    username: str = Form(""),
    version_name: str = Form(""),
    game_version: str = Form(""),
    save_name: str = Form(""),
    save_folder: str = Form(""),
    save_path: str = Form(""),
    saved_at: int = Form(0),
    authorization: Optional[str] = Header(default=None),
):
    """我的世界增量上传：接收 manifest + 缺失数据块，落库为 cas 快照。"""
    if not _mod_token_ok(authorization):
        return {"ok": False, "msg": "上传口令无效"}
    user = _mod_user(username)
    if not user:
        return {"ok": False, "msg": f"用户不存在：{username}"}
    fname = file.filename or ""
    if pathlib.Path(fname).suffix.lower() != ".zip":
        return {"ok": False, "msg": "仅支持 .zip 增量包"}
    data = await file.read()
    if not data:
        return {"ok": False, "msg": "文件为空"}
    return _store_incremental(user, data, fname, version_name, game_version,
                              save_name, save_folder, save_path, saved_at)


def _store_incremental(user, pack: bytes, fname: str, version_name: str, game_version: str,
                       save_name: str, save_folder: str, save_path: str, saved_at: int):
    try:
        zf = zipfile.ZipFile(io.BytesIO(pack))
    except zipfile.BadZipFile:
        return {"ok": False, "msg": "增量包不是有效 zip"}

    with zf:
        try:
            manifest = json.loads(zf.read("manifest.json").decode("utf-8"))
        except Exception:
            return {"ok": False, "msg": "增量包缺少 manifest.json"}
        if not _valid_manifest(manifest):
            return {"ok": False, "msg": "manifest 版本不支持"}

        version = (version_name or "").strip()[:120]
        world = (save_name or "").strip()[:120]
        folder = (save_folder or "").strip()[:120]
        world_key = _world_key(version, folder, world)
        dest = _cas_dir(user["id"], world_key)
        dest.mkdir(parents=True, exist_ok=True)
        now = security.now_s()
        stored = {}

        for name in zf.namelist():
            if not name.startswith("blobs/"):
                continue
            sha = name[len("blobs/"):].strip()
            if not sha or "/" in sha:
                continue
            data = zf.read(name)
            try:
                raw = _blob_raw(data)
            except Exception:
                return {"ok": False, "msg": f"数据块解压失败：{sha[:12]}"}
            if hashlib.sha256(raw).hexdigest() != sha:
                return {"ok": False, "msg": f"数据块校验失败：{sha[:12]}"}
            target = dest / sha
            if not target.exists():
                target.write_bytes(data)
            stored[sha] = (len(data), len(raw))

        # manifest 引用的数据块必须全部就位，否则快照不完整。
        hashes = _manifest_hashes(manifest)
        rows = query_all(
            "SELECT sha256 FROM cloud_save_blobs WHERE user_id=? AND world_key=?",
            (user["id"], world_key),
        )
        present = {r["sha256"] for r in rows} | set(stored.keys())
        missing = [h for h in hashes if h not in present or not (dest / h).exists()]
        if missing:
            return {"ok": False, "msg": f"缺少 {len(missing)} 个数据块，请重试备份"}

        for sha, (size, ref_size) in stored.items():
            execute(
                "INSERT INTO cloud_save_blobs (user_id, world_key, sha256, size, ref_size, path, created_at) "
                "VALUES (?,?,?,?,?,?,?) ON CONFLICT(user_id, world_key, sha256) DO UPDATE SET "
                "size=excluded.size, ref_size=excluded.ref_size, path=excluded.path",
                (user["id"], world_key, sha, size, ref_size, str(dest / sha), now),
            )

        total_size = sum(int(f.get("s") or 0) for f in manifest.get("files") or []
                         if isinstance(f, dict))
        saved_ms = int(saved_at) if int(saved_at) > 0 else security.now_ms()
        item_name = world or folder or _default_name(saved_ms)
        manifest_json = json.dumps(manifest, ensure_ascii=False, separators=(",", ":"))
        snap_id = execute(
            "INSERT INTO cloud_save_snapshots (user_id, game, world_key, version_name, save_name, "
            "save_folder, save_path, game_version, manifest, total_size, upload_size, status, "
            "saved_at, created_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,'ready',?,?)",
            (user["id"], "minecraft", world_key, version, world, folder,
             (save_path or "").strip()[:400], (game_version or "").strip()[:40], manifest_json,
             total_size, len(pack), saved_ms, security.now_ms()),
        )
        sid = execute(
            "INSERT INTO cloud_saves (user_id, game, name, remark, file_path, file_name, file_size, "
            "shared, source, game_version, version_name, save_name, save_folder, save_path, saved_at, "
            "storage, snapshot_id, created_at) VALUES (?,?,?,?,?,?,?,0,'mod',?,?,?,?,?,?,'cas',?,?)",
            (user["id"], "minecraft", item_name, "", "", fname[:200], total_size,
             (game_version or "").strip()[:40], version, world, folder,
             (save_path or "").strip()[:400], saved_ms, snap_id, security.now_ms()),
        )
        execute("UPDATE cloud_save_snapshots SET cloud_save_id=? WHERE id=?", (sid, snap_id))
        execute("UPDATE save_games SET visible=1 WHERE game_key='minecraft' AND visible=0")
        _prune_mod_saves(user["id"], version, world)

    row = query_one("SELECT * FROM cloud_saves WHERE id = ?", (sid,))
    return {"ok": True, "save": _item(row, user["nickname"] or user["username"]),
            "snapshotId": snap_id}


@router.get("/list")
def list_saves(game: str = "pvz", request: Request = None,
               authorization: Optional[str] = Header(default=None)):
    user = resolve_user(request, authorization)
    if not user:
        return {"ok": False, "msg": "未登录"}
    rows = query_all(
        "SELECT * FROM cloud_saves WHERE user_id=? AND game=? "
        "ORDER BY COALESCE(saved_at, created_at) DESC, id DESC",
        (user["id"], game))
    return {"ok": True, "saves": [_item(r) for r in rows]}


@router.get("/shared")
def list_shared(game: str = "pvz", request: Request = None,
                authorization: Optional[str] = Header(default=None)):
    user = resolve_user(request, authorization)
    if not user:
        return {"ok": False, "msg": "未登录"}
    rows = query_all(
        "SELECT s.*, COALESCE(NULLIF(u.nickname,''), u.username) AS owner_name "
        "FROM cloud_saves s JOIN users u ON u.id = s.user_id "
        "WHERE s.game=? AND s.shared=1 "
        "ORDER BY COALESCE(s.saved_at, s.created_at) DESC, s.id DESC", (game,))
    return {"ok": True, "saves": [_item(r, r["owner_name"]) for r in rows]}


@router.get("/download-url")
def download_url(id: int, request: Request = None,
                 authorization: Optional[str] = Header(default=None)):
    """给多线程下载器用的临时签名地址（1 小时有效）。"""
    user = resolve_user(request, authorization)
    if not user:
        return {"ok": False, "msg": "未登录"}
    row = query_one("SELECT * FROM cloud_saves WHERE id = ?", (id,))
    if not row:
        return {"ok": False, "msg": "存档不存在"}
    if not _can_access_save(row, user):
        return {"ok": False, "msg": "无权下载该存档"}

    exp = int(time.time()) + DOWNLOAD_URL_TTL
    return {
        "ok": True,
        "url": f"/api/save/download?id={id}&exp={exp}&sig={_download_sig(id, exp)}",
        "expires": exp,
    }


@router.get("/download")
def download(id: int, exp: int = 0, sig: str = "", request: Request = None,
             authorization: Optional[str] = Header(default=None)):
    row = query_one("SELECT * FROM cloud_saves WHERE id = ?", (id,))
    if not row:
        raise HTTPException(status_code=404, detail="存档不存在")

    signed = exp > int(time.time()) and bool(sig) and hmac.compare_digest(sig, _download_sig(id, exp))
    if not signed:
        user = resolve_user(request, authorization)
        if not user:
            raise HTTPException(status_code=401, detail="未登录")
        if not _can_access_save(row, user):
            raise HTTPException(status_code=403, detail="无权下载该存档")

    if (_rget(row, "storage", "zip") or "zip") == "cas":
        snapshot_id = int(_rget(row, "snapshot_id", 0) or 0)
        snapshot = query_one("SELECT * FROM cloud_save_snapshots WHERE id=?", (snapshot_id,))
        if not snapshot:
            raise HTTPException(status_code=404, detail="存档快照已丢失")
        try:
            temp = _build_zip_from_snapshot(snapshot)
        except Exception:
            raise HTTPException(status_code=500, detail="合成存档失败")
        return FileResponse(
            str(temp), media_type="application/zip", filename=_safe_zip_name(row),
            background=BackgroundTask(lambda path=temp: pathlib.Path(path).unlink(missing_ok=True)),
        )

    p = pathlib.Path(row["file_path"])
    if not p.exists():
        raise HTTPException(status_code=404, detail="存档文件已丢失")
    return FileResponse(str(p), media_type="application/zip", filename=_safe_zip_name(row))


@router.post("/remark")
def set_remark(payload: dict = Body(...), user: dict = Depends(get_current_user)):
    sid = int(payload.get("id") or 0)
    row = query_one("SELECT * FROM cloud_saves WHERE id = ?", (sid,))
    if not row or row["user_id"] != user["id"]:
        return {"ok": False, "msg": "存档不存在或无权操作"}
    execute("UPDATE cloud_saves SET remark = ? WHERE id = ?", (str(payload.get("remark") or "")[:200], sid))
    return {"ok": True}


@router.post("/share")
def share(payload: dict = Body(...), user: dict = Depends(get_current_user)):
    ids = [int(i) for i in (payload.get("ids") or [])]
    shared = bool(payload.get("shared", True))
    if not ids:
        return {"ok": False, "msg": "未选择存档"}
    now = security.now_ms()
    changed = 0
    for sid in ids:
        row = query_one("SELECT * FROM cloud_saves WHERE id = ?", (sid,))
        if not row or row["user_id"] != user["id"]:
            continue
        execute("UPDATE cloud_saves SET shared = ?, shared_at = ? WHERE id = ?",
                (1 if shared else 0, now if shared else None, sid))
        changed += 1
    return {"ok": True, "changed": changed}


# ---------------------------------------------------------------- 管理后台
@router.get("/admin/list")
def admin_list(q: str = "", game: str = "", source: str = "", limit: int = 200,
               admin: dict = Depends(require_admin)):
    """管理后台：查看全部用户的云存档（可按用户名/存档名、游戏、来源筛选）。"""
    where, args = [], []
    if q.strip():
        like = f"%{q.strip()[:60]}%"
        where.append("(u.username LIKE ? OR COALESCE(NULLIF(u.nickname,''), u.username) LIKE ? "
                     "OR s.name LIKE ? OR s.save_name LIKE ?)")
        args.extend([like] * 4)
    if game:
        where.append("s.game = ?")
        args.append(game)
    if source:
        where.append("s.source = ?")
        args.append(source)
    clause = (" WHERE " + " AND ".join(where)) if where else ""

    total = query_one(
        f"SELECT COUNT(*) AS c FROM cloud_saves s JOIN users u ON u.id = s.user_id{clause}",
        tuple(args))["c"]
    rows = query_all(
        f"SELECT s.*, u.username AS owner_username, "
        f"COALESCE(NULLIF(u.nickname,''), u.username) AS owner_name "
        f"FROM cloud_saves s JOIN users u ON u.id = s.user_id{clause} "
        "ORDER BY COALESCE(s.saved_at, s.created_at) DESC, s.id DESC LIMIT ?",
        tuple(args + [max(1, min(limit, 500))]))

    names = game_name_map()
    saves = []
    for r in rows:
        item = _item(r, r["owner_name"])
        ts = r["saved_at"] or r["created_at"]
        item.update({
            "owner": r["owner_username"],
            "gameName": names.get(r["game"], r["game"]),
            "savedAtText": datetime.fromtimestamp(ts / 1000, _TZ).strftime("%Y-%m-%d %H:%M"),
        })
        saves.append(item)
    return {"ok": True, "total": total, "saves": saves}


@router.post("/admin/delete")
def admin_delete(payload: dict = Body(...), admin: dict = Depends(require_admin)):
    """管理后台删除云存档：不限制归属，数据库记录与磁盘文件一起删。"""
    ids = [int(i) for i in (payload.get("ids") or [])]
    removed = 0
    for sid in ids:
        row = query_one("SELECT * FROM cloud_saves WHERE id = ?", (sid,))
        if not row:
            continue
        _delete_save_row(row)
        removed += 1
    if removed:
        execute("INSERT INTO logs (user_id, username, action, detail, ip_address, created_at) "
                "VALUES (?,?,?,?,?,?)",
                (admin["id"], admin["username"], "删除云存档",
                 f"删除 {removed} 个云存档（id={','.join(str(i) for i in ids)}）", "",
                 datetime.now().isoformat()))
    return {"ok": True, "removed": removed}


@router.post("/delete")
def delete(payload: dict = Body(...), user: dict = Depends(get_current_user)):
    ids = [int(i) for i in (payload.get("ids") or [])]
    removed = 0
    for sid in ids:
        row = query_one("SELECT * FROM cloud_saves WHERE id = ?", (sid,))
        if not row or row["user_id"] != user["id"]:
            continue
        _delete_save_row(row)
        removed += 1
    return {"ok": True, "removed": removed}