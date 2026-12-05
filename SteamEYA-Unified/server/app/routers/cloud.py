"""云游戏模块：Cookie 上传/下载/检测/上报（原端口 6966 的客户端接口）。

Cookie 在服务端以主密钥加密存储；检测逻辑（米哈游/完美世界/哔哩哔哩）从原实现移植。
"""
from __future__ import annotations

import json
import logging
import os
import random
import time
import uuid
from datetime import datetime
from email.utils import parsedate_to_datetime

import requests
from fastapi import APIRouter, Body, Depends, HTTPException, Request

from .. import security
from .. import presence
from .. import pushplus
from ..config import DATA_DIR
from ..db import execute, execute_update, query_all, query_one
from ..deps import get_current_user, require_admin
from ..hub import hub

router = APIRouter(prefix="/api/cloud", tags=["cloud"])
log = logging.getLogger("cloud")

GAMES = {
    "genshin": {"name": "原神", "biz": "hk4e_cn", "vendor": "mihoyo", "url": "https://ys.mihoyo.com/cloud/#/"},
    "starrail": {"name": "星穹铁道", "biz": "hkrpg_cn", "vendor": "mihoyo", "url": "https://sr.mihoyo.com/cloud/#/"},
    "yihuan": {"name": "异环", "biz": "yh", "vendor": "wanmei", "url": "https://yh.wanmei.com/cloud/index.html"},
    "bilibili": {"name": "哔哩哔哩", "biz": "", "vendor": "bilibili", "url": "https://www.bilibili.com/"},
}

BILI_NAV_API = "https://api.bilibili.com/x/web-interface/nav"
# 抖音网页登录态探测。大部分 aweme 接口需要 a_bogus/msToken 浏览器签名，
# 服务端算不出来；webcast/user/me 是少数只认 Cookie 的接口，未登录固定 20003。
DOUYIN_WEBCAST_ME_API = "https://www.douyin.com/webcast/user/me/"
DOUYIN_PROFILE_SELF_API = "https://www.douyin.com/aweme/v1/web/user/profile/self/"
DOUYIN_PROBE_PARAMS = {
    "device_platform": "webapp", "aid": "6383", "channel": "channel_pc_web",
    "pc_client_type": "1", "version_code": "170400", "version_name": "17.4.0",
    "cookie_enabled": "true", "platform": "PC",
}
# webcast/user/me 返回 20003 时是否直接判定失效。
# 若实测发现有效账号也被判失效（接口开始强制校验浏览器签名），改成 False 即降级为「无法判定」。
DOUYIN_TRUST_WEBCAST_NEGATIVE = True
WANMEI_LOGIN_API = "https://id.wanmei.com/cloud/game/login"
WANMEI_INITCONFIG_API = "https://id.wanmei.com/cloud/game/initConfig"
WANMEI_USERINFO_API = "https://id.wanmei.com/cloud/game/getUserInfo"

MIHOYO_CLOUD_WALLET = {
    "genshin": {"url": "https://api-cloudgame.mihoyo.com/hk4e_cg_cn/wallet/wallet/get",
                "host": "api-cloudgame.mihoyo.com", "referer": "https://app.mihoyo.com/", "origin": "https://ys.mihoyo.com"},
    "starrail": {"url": "https://cg-hkrpg-api.mihoyo.com/hkrpg_cn/cg/wallet/wallet/get?cost_method=0",
                 "host": "cg-hkrpg-api.mihoyo.com", "referer": "https://sr.mihoyo.com/", "origin": "https://sr.mihoyo.com"},
}

# 云游戏网页真实登录态校验。角色接口（getUserGameRolesByCookie）只校验 ltoken_v2，
# 经常出现「接口说有效、云游戏页面却要求重新登录」；这个 passport 接口才是准绳。
MIHOYO_WEB_VERIFY_API = "https://passport-api.mihoyo.com/account/ma-cn-session/web/webVerifyForGame"
MIHOYO_WEB_VERIFY = {
    "genshin": {"app_id": "c76ync6mutq8", "biz": "hk4e_cn",
                "origin": "https://ys.mihoyo.com", "referer": "https://ys.mihoyo.com/cloud/"},
    "starrail": {"app_id": "c90mr1bwo2rk", "biz": "hkrpg_cn",
                 "origin": "https://sr.mihoyo.com", "referer": "https://sr.mihoyo.com/cloud/"},
}

DEFAULT_GAME_KEY = "genshin"


def _normalize_url(raw: str) -> str:
    """补全协议：用户填 douyin.com 就补成 https://douyin.com。"""
    url = (raw or "").strip()
    if not url:
        return ""
    if not url.lower().startswith(("http://", "https://")):
        url = "https://" + url.lstrip("/")
    return url[:500]


def seed_builtin_games() -> None:
    """把内置 4 个游戏同步进表（幂等），这样列表接口只需要查表。"""
    now = security.now_s()
    for key, cfg in GAMES.items():
        execute(
            "INSERT INTO cloud_games (game_key, name, url, vendor, biz, builtin, visible, created_at) "
            "VALUES (?,?,?,?,?,1,1,?) "
            "ON CONFLICT(game_key) DO UPDATE SET name=excluded.name, url=excluded.url, "
            "vendor=excluded.vendor, biz=excluded.biz, builtin=1, visible=1",
            (key, cfg["name"], cfg["url"], cfg["vendor"], cfg["biz"], now),
        )


def game_name_map() -> dict:
    """game_key → 显示名。内置表优先，其次用户自定义游戏（cloud_games 表），都没有才回退 key。

    之前 admin/账号列表直接 `GAMES.get(...) or key`，自定义游戏不在 GAMES 里，
    于是后台和客户端的「我的账号」都显示成 custom_xxxxxxxx。
    """
    mapping = {k: v["name"] for k, v in GAMES.items()}
    try:
        for row in query_all("SELECT game_key, name FROM cloud_games"):
            mapping.setdefault(row["game_key"], row["name"])
    except Exception:
        # 老库还没建表时不阻断列表接口，回退到内置表。
        pass
    return mapping


def resolve_game_name(game_key: str) -> str:
    if not game_key:
        return ""
    return game_name_map().get(game_key) or game_key


def game_exists(game_key: str) -> bool:
    if game_key in GAMES:
        return True
    return query_one("SELECT 1 FROM cloud_games WHERE game_key=?", (game_key,)) is not None


@router.get("/games")
def list_games(user: dict = Depends(get_current_user)):
    """可见游戏 = 内置 + 已公开的自定义游戏 + 自己创建但还没公开的。"""
    seed_builtin_games()
    rows = query_all(
        "SELECT game_key, name, url, vendor, builtin, visible, created_by FROM cloud_games "
        "WHERE visible=1 OR created_by=? ORDER BY builtin DESC, id",
        (user["id"],),
    )
    return {
        "ok": True,
        "games": [
            {
                "key": r["game_key"],
                "name": r["name"],
                "url": r["url"] or "",
                "vendor": r["vendor"] or "custom",
                "builtin": bool(r["builtin"]),
                "visible": bool(r["visible"]),
                "mine": r["created_by"] == user["id"],
            }
            for r in rows
        ],
    }


@router.post("/games")
def create_game(payload: dict = Body(...), user: dict = Depends(get_current_user)):
    """新增自定义游戏。创建后仅创建者可见，等他成功上传一次 Cookie 再对所有人公开。"""
    name = (payload.get("name") or "").strip()[:40]
    url = _normalize_url(str(payload.get("url") or ""))
    if not name:
        raise HTTPException(400, "游戏名不能为空")
    if not url:
        raise HTTPException(400, "请填写游戏地址")
    if "://" not in url:
        raise HTTPException(400, "地址格式不正确")

    seed_builtin_games()

    # 同名直接复用，避免同一个人或不同人把「抖音」建出十条。
    existing = query_one("SELECT game_key, visible, created_by FROM cloud_games WHERE name=?", (name,))
    if existing:
        return {"ok": True, "key": existing["game_key"], "existing": True,
                "visible": bool(existing["visible"])}

    game_key = "custom_" + uuid.uuid4().hex[:12]
    execute(
        "INSERT INTO cloud_games (game_key, name, url, vendor, biz, builtin, visible, created_by, created_at) "
        "VALUES (?,?,?,?,?,0,0,?,?)",
        (game_key, name, url, "custom", "", user["id"], security.now_s()),
    )
    return {"ok": True, "key": game_key, "existing": False, "visible": False}


UA = ("Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 "
      "(KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36")


def _get_mihoyo_free_duration(combo_token: str, game: str) -> dict:
    cfg = MIHOYO_CLOUD_WALLET.get(game)
    if not cfg:
        return {"ok": False, "msg": f"{game} 暂不支持云游戏钱包查询"}
    if not combo_token:
        return {"ok": False, "msg": "缺少 combo_token，无法查询免费时长"}
    headers = {
        "Host": cfg["host"], "Accept": "*/*", "Referer": cfg["referer"], "Origin": cfg["origin"],
        "x-rpc-combo_token": combo_token, "Accept-Encoding": "gzip, deflate", "User-Agent": UA,
    }
    if game == "starrail":
        headers.update({
            "x-rpc-client_type": "3", "x-rpc-cg_game_biz": "hkrpg_cn", "x-rpc-cg_game_id": "9000096",
            "x-rpc-vendor_id": "2", "x-rpc-op_biz": "clgm_hkrpg-cn", "x-rpc-language": "zh-cn",
            "Connection": "Keep-Alive",
        })
    try:
        data = requests.get(cfg["url"], headers=headers, timeout=12).json()
    except Exception as e:
        return {"ok": False, "msg": f"请求失败：{e}"}
    if data.get("retcode") == -100:
        return {"ok": False, "expired": True, "msg": "combo_token 已失效，请重新抓取"}
    if data.get("retcode") != 0:
        return {"ok": False, "msg": f"{data.get('message', '查询失败')}（retcode={data.get('retcode')}）"}
    d = data.get("data") or {}
    ft = d.get("free_time") or {}
    try:
        free_duration = int(ft.get("free_time"))
    except (TypeError, ValueError):
        free_duration = None
    # 畅玩卡（付费时长）：接口给的是剩余秒数；play_card.short_msg 是「已过期」之类的人类可读状态。
    card = d.get("play_card") or {}
    try:
        card_minutes = max(int(float(card.get("remaining_sec")) // 60), 0)
    except (TypeError, ValueError):
        card_minutes = None
    coin = (d.get("coin") or {}).get("coin_num")
    # 游玩币按 10 币 = 1 分钟折算成付费时长，不再单独展示游玩币。
    try:
        coin_minutes = max(int(float(coin) // 10), 0)
    except (TypeError, ValueError):
        coin_minutes = None
    if card_minutes is None:
        paid_duration = coin_minutes
    elif coin_minutes is None:
        paid_duration = card_minutes
    else:
        paid_duration = card_minutes + coin_minutes
    # total_time 是账号当前可用的总分钟数（免费 + 付费），没有单独的付费余额接口。
    try:
        total_duration = int(d.get("total_time"))
    except (TypeError, ValueError):
        total_duration = None
    return {"ok": True, "free_duration": free_duration, "paid_duration": paid_duration,
            "total_duration": total_duration,
            "play_card": card.get("short_msg", "") or "",
            "coin": coin, "msg": "查询成功"}


WALLET_FIELDS = ("free_duration", "paid_duration", "total_duration", "play_card", "coin")


def _wallet_fields(wr: dict) -> dict:
    return {key: wr.get(key) for key in WALLET_FIELDS}


def _wallet_text(wr: dict) -> str:
    """「剩余付费x分钟 剩余免费x分钟」；钱包没查到就返回空串。

    即使 Cookie 已经失效，combo_token 还能查钱包，剩余时长也照样显示出来。
    游玩币已按 10 币 = 1 分钟折算进付费时长，不再单独显示。
    """
    if not wr.get("ok"):
        return ""
    parts = []
    if wr.get("paid_duration") is not None:
        parts.append(f"剩余付费{wr['paid_duration']}分钟")
    if wr.get("free_duration") is not None:
        parts.append(f"剩余免费{wr['free_duration']}分钟")
    return " ".join(parts)


def _mihoyo_web_verify(cookie_str: str, cmap: dict, game: str) -> dict:
    """云游戏网页登录态：passport-api webVerifyForGame。

    返回 state：True 已登录 / False 登录态失效 / None 无法判定（网络或接口变动）。
    """
    cfg = MIHOYO_WEB_VERIFY.get(game)
    if not cfg:
        return {"state": None, "msg": ""}
    headers = {
        "Cookie": cookie_str,
        "User-Agent": UA,
        "x-rpc-app_id": cfg["app_id"],
        "x-rpc-client_type": "25",
        "x-rpc-game_biz": cfg["biz"],
        "x-rpc-device_id": cmap.get("_MHYUUID") or uuid.uuid4().hex,
        "x-rpc-device_fp": cmap.get("DEVICEFP") or uuid.uuid4().hex[:13],
        "x-rpc-lifecycle_id": (cmap.get("MIHOYO_LOGIN_PLATFORM_LIFECYCLE_ID")
                               or str(random.randint(10 ** 9, 10 ** 10 - 1))),
        "x-rpc-sdk_version": "2.50.1",
        "Origin": cfg["origin"],
        "Referer": cfg["referer"],
        "Content-Type": "application/json",
        "Accept": "application/json, text/plain, */*",
    }
    try:
        data = requests.post(MIHOYO_WEB_VERIFY_API, headers=headers, timeout=12).json()
    except Exception as e:
        return {"state": None, "msg": f"云游戏登录态接口请求失败：{e}"}
    retcode = data.get("retcode")
    if retcode == 0:
        return {"state": True, "msg": "云游戏登录态有效"}
    if retcode == -100:
        return {"state": False, "msg": data.get("message") or "登录状态失效，请重新登录"}
    return {"state": None, "msg": f"云游戏登录态接口无法判定（retcode={retcode}）"}


# B 站风控/限流类返回码：这些不是「Cookie 失效」，而是这次请求被拦了，不能覆盖成失效。
BILI_RISK_CODES = {-352: "风控校验失败", -412: "请求被拦截", -400: "请求参数错误",
                   -799: "请求过于频繁", -509: "请求过于频繁", -504: "服务调用超时"}


def _check_bilibili_valid(cookie_str: str, cmap: dict) -> dict:
    if not cmap.get("SESSDATA"):
        return {"valid": False, "msg": "Cookie 中缺少 SESSDATA，未登录"}
    headers = {"Cookie": cookie_str, "User-Agent": UA, "Referer": "https://www.bilibili.com/",
               "Accept": "application/json, text/plain, */*"}
    try:
        data = requests.get(BILI_NAV_API, headers=headers, timeout=12).json()
    except Exception as e:
        return {"valid": None, "msg": f"请求失败：{e}"}
    code = data.get("code")
    d = data.get("data") or {}
    if code == 0 and d.get("isLogin"):
        vip = d.get("vipStatus") == 1
        return {"valid": True, "msg": "有效" + ("（大会员）" if vip else ""),
                "nickname": d.get("uname", ""),
                "game_uid": str(d.get("mid", "") or ""),
                "level": (d.get("level_info") or {}).get("current_level"),
                "coin": d.get("money"), "vip": vip, "free_duration": None}
    if code == -101:
        return {"valid": False, "msg": "账号未登录，Cookie 已失效"}
    if code == 0 and not d.get("isLogin"):
        return {"valid": False, "msg": "账号未登录，Cookie 已失效"}
    if code in BILI_RISK_CODES:
        # 风控拦截时无法判断真实登录态，保留上一次的检测结果，不要误判成失效。
        return {"valid": None, "msg": f"B 站风控拦截（{BILI_RISK_CODES[code]}，code={code}），请稍后再试"}
    return {"valid": False, "msg": f"{data.get('message', '验证失败')}（code={code}）"}


def _wanmei_params() -> dict:
    return {
        "appId": "10607", "deviceId": "yhweb_5f3a9c21", "bid": "com.pwrd.cloud.yh.laohuweb",
        "provider": "0", "channelId": "6800", "version": "1.1.5",
        "sdkVersion": "5.15.3.260622023945-wlweb-release", "env": "0",
        "deviceModel": "Chrome/120.0.0.0 Safari/537.36", "deviceSys": "6", "deviceType": "Windows",
        "deviceName": "Chrome/120.0.0.0", "oneAppId": "1289", "onePlatformId": "22",
        "t": str(int(time.time() * 1000)),
    }


def _wanmei_headers(cookie_str: str) -> dict:
    return {"Cookie": cookie_str, "User-Agent": UA, "Referer": "https://yh.wanmei.com/",
            "Origin": "https://yh.wanmei.com", "Accept": "application/json, text/javascript, */*; q=0.01",
            "X-Requested-With": "XMLHttpRequest"}


def _find_user_id(obj, depth: int = 0) -> int:
    if depth > 4 or obj is None:
        return 0
    if isinstance(obj, dict):
        for k, v in obj.items():
            if k.lower() in ("userid", "uid", "user_id") and isinstance(v, int) and v > 0:
                return v
            if isinstance(v, (dict, list)):
                got = _find_user_id(v, depth + 1)
                if got:
                    return got
    elif isinstance(obj, list):
        for it in obj:
            got = _find_user_id(it, depth + 1)
            if got:
                return got
    return 0


def _check_wanmei_valid(cookie_str: str) -> dict:
    headers = _wanmei_headers(cookie_str)
    valid, uid, fail_msg = None, 0, ""
    try:
        data = requests.post(WANMEI_LOGIN_API, data=_wanmei_params(), headers=headers, timeout=12).json()
        code = data.get("code")
        if code == 0:
            valid = True
            uid = _find_user_id(data.get("result"))
        elif code == 10004:
            return {"valid": False, "msg": data.get("message", "登录态失效")}
        else:
            fail_msg = f"{data.get('message', '验证失败')}（code={code}）"
    except Exception as e:
        fail_msg = f"请求失败：{e}"
    if valid and not uid:
        try:
            d2 = requests.get(WANMEI_INITCONFIG_API, params=_wanmei_params(), headers=headers, timeout=12).json()
            if d2.get("code") == 0:
                uid = _find_user_id(d2.get("result"))
        except Exception:
            pass
    free_duration = total_duration = None
    if uid:
        try:
            u = requests.get(WANMEI_USERINFO_API, params={**_wanmei_params(), "userId": str(uid)},
                             headers=headers, timeout=12).json()
            if u.get("code") == 0:
                res = u.get("result") or {}
                valid = True
                uid = res.get("userId") or uid
                free_duration = res.get("remainedFreeDuration")
                total_duration = res.get("remainedDuration")
            elif u.get("code") == 10004:
                return {"valid": False, "msg": u.get("message", "登录态失效")}
        except Exception:
            pass
    if valid:
        return {"valid": True, "msg": "有效", "game_uid": str(uid or ""), "nickname": "",
                "free_duration": free_duration, "total_duration": total_duration}
    return {"valid": None, "msg": fail_msg or "无法确定登录态"}


def _is_douyin_game(game: str) -> bool:
    """按 cloud_games 里的名称/地址识别抖音，避免把所有自定义游戏都套上抖音逻辑。"""
    row = query_one("SELECT name, url FROM cloud_games WHERE game_key=?", (game,))
    if not row:
        return False
    text = f"{row['name'] or ''} {row['url'] or ''}".lower()
    return "douyin" in text or "抖音" in text


def _douyin_expiry(cmap: dict) -> tuple[int, str]:
    """从 sid_guard 解析登录凭证到期时间（秒级时间戳, 文本）。

    sid_guard 形如 `hash|创建时间戳|有效秒数|到期字符串`。第 4 段能解析时以它为准，
    否则用「创建时间 + 有效秒数」兜底；解析不了就返回 0，表示不做过期判断。
    """
    parts = str(cmap.get("sid_guard") or "").split("|")
    if len(parts) < 3:
        return 0, ""
    try:
        expires_at = int(parts[1]) + int(float(parts[2]))
    except (TypeError, ValueError, OverflowError):
        return 0, ""
    if len(parts) >= 4:
        try:
            dt = parsedate_to_datetime(parts[3].replace("+", " "))
            if dt is not None:
                expires_at = int(dt.timestamp())
        except (TypeError, ValueError, OverflowError):
            pass
    if expires_at <= 0:
        return 0, ""
    try:
        text = datetime.fromtimestamp(expires_at).strftime("%Y-%m-%d %H:%M")
    except (OverflowError, OSError, ValueError):
        return 0, ""
    return expires_at, text


def _douyin_probe(cookie_str: str) -> dict:
    """在线探测抖音登录态。

    返回 state=True 明确有效 / False 明确未登录 / None 无法判断。
    只把 webcast/user/me 的 20003「User doesn't login」当作未登录证据；
    profile/self 返回 status_code=8 时可能是缺签名，不当作失效。
    """
    headers = {
        "Cookie": cookie_str, "User-Agent": UA, "Referer": "https://www.douyin.com/",
        "Accept": "application/json, text/plain, */*",
    }
    for url, kind in ((DOUYIN_WEBCAST_ME_API, "webcast"), (DOUYIN_PROFILE_SELF_API, "profile")):
        try:
            data = requests.get(url, params=DOUYIN_PROBE_PARAMS, headers=headers, timeout=8).json()
        except Exception as e:
            log.debug("抖音登录态探测失败（%s）：%s", kind, e)
            continue
        code = data.get("status_code")
        if code == 0:
            user = data.get("user") or (data.get("data") or {}).get("user") or {}
            return {"state": True, "endpoint": kind, "nickname": str(user.get("nickname") or "")}
        if kind == "webcast" and code == 20003:
            return {"state": False, "endpoint": kind, "msg": "抖音返回未登录"}
    return {"state": None}


def _check_douyin_valid(cmap: dict) -> dict:
    """抖音（自定义游戏）登录态检测：本地过期时间 + 在线 Cookie 探测。"""
    if not (cmap.get("sessionid") or cmap.get("sessionid_ss")):
        return {"valid": False, "msg": "Cookie 中缺少 sessionid，未登录"}
    expires_at, expires_text = _douyin_expiry(cmap)
    if expires_at and int(time.time()) >= expires_at:
        return {"valid": False, "msg": f"登录凭证已于 {expires_text} 过期，请重新抓取",
                "expires_at": expires_at, "expires_text": expires_text}

    cookie_str = "; ".join(f"{k}={v}" for k, v in cmap.items())
    probe = _douyin_probe(cookie_str)
    extra = f"（凭证有效期至 {expires_text}）" if expires_text else ""
    if probe.get("state") is True:
        return {"valid": True, "msg": f"Cookie 有效{extra}", "nickname": probe.get("nickname", ""),
                "game_uid": "", "expires_at": expires_at, "expires_text": expires_text}
    if probe.get("state") is False:
        if not DOUYIN_TRUST_WEBCAST_NEGATIVE:
            return {"valid": None, "expires_at": expires_at, "expires_text": expires_text,
                    "msg": "抖音返回未登录，但服务端无法确认是否由缺少浏览器签名导致，请重新抓取后再检测"}
        if not cmap.get("ttwid"):
            return {"valid": None, "expires_at": expires_at, "expires_text": expires_text,
                    "msg": "抖音返回未登录，但 Cookie 缺少 ttwid，服务端无法确认，请重新抓取后再检测"}
        return {"valid": False, "expires_at": expires_at, "expires_text": expires_text,
                "msg": f"抖音返回未登录，登录凭证已失效或被吊销，请重新抓取{extra}"}
    return {"valid": None, "expires_at": expires_at, "expires_text": expires_text,
            "msg": f"抖音接口需要浏览器签名，服务端无法在线确认登录态{extra}；上号若仍无登录态请重新抓取"}


def check_cookie_valid(cookies: list, game: str, combo_token: str = "") -> dict:
    cfg = GAMES.get(game)
    cmap = {c.get("name"): c.get("value") for c in cookies if c.get("name")}
    if not cmap:
        return {"valid": None, "msg": "Cookie 为空"}
    if cfg is None:
        # 用户自定义游戏：抖音有专用探测接口；其余没有官方接口可查，只要 cookie 抓到了就当作可用。
        if _is_douyin_game(game):
            return _check_douyin_valid(cmap)
        return {"valid": True, "msg": "自定义游戏不做有效性校验", "nickname": "", "game_uid": ""}
    cookie_str = "; ".join(f"{k}={v}" for k, v in cmap.items())
    # 兼容只在 Cookie 里带了云游戏凭证的情况（部分 WebView / 粘贴来源会这样）
    combo_token = combo_token or cmap.get("combo_token", "") or cmap.get("x-rpc-combo_token", "")
    if cfg.get("vendor") == "wanmei":
        return _check_wanmei_valid(cookie_str)
    if cfg.get("vendor") == "bilibili":
        return _check_bilibili_valid(cookie_str, cmap)
    # ---------- 旧方法第一步：角色接口（拿昵称 / UID；只校验 ltoken_v2） ----------
    url = f"https://api-takumi.mihoyo.com/binding/api/getUserGameRolesByCookie?game_biz={cfg['biz']}"
    headers = {"Cookie": cookie_str, "User-Agent": UA, "Referer": "https://webstatic.mihoyo.com/",
               "Accept": "application/json, text/plain, */*"}
    legacy = {"valid": None, "msg": "无法确定登录态"}
    try:
        data = requests.get(url, headers=headers, timeout=12).json()
    except Exception as e:
        legacy = {"valid": None, "msg": f"请求失败：{e}"}
    else:
        retcode = data.get("retcode")
        if retcode == 0:
            roles = (data.get("data") or {}).get("list") or []
            legacy = {"valid": True, "msg": "Cookie 有效",
                      "nickname": roles[0].get("nickname", "") if roles else "",
                      "game_uid": str(roles[0].get("game_uid", "")) if roles else "",
                      "level": roles[0].get("level") if roles else None,
                      "region": roles[0].get("region_name", "") if roles else "",
                      "role_count": len(roles)}
            if not roles:
                legacy["msg"] = "Cookie 有效（未查询到角色）"
        elif retcode in (-100, -101, 10001, -110):
            legacy = {"valid": False, "msg": data.get("message", "Cookie 已失效")}
        else:
            legacy = {"valid": False, "msg": f"{data.get('message', '验证失败')}（retcode={retcode}）"}

    # ---------- 旧方法第二步：钱包时长（剩余免费 / 付费 / 游玩币） ----------
    # Cookie 失效也照常查：combo_token 还能用时，照样把剩余分钟数显示出来，
    # 「每日签到」领云原神免费时长也依赖这里返回的数值。
    wallet = _get_mihoyo_free_duration(combo_token, game) if combo_token else {"ok": False}
    dur_text = _wallet_text(wallet)

    # ---------- 新方法：云游戏网页登录态（最终判定） ----------
    verify = _mihoyo_web_verify(cookie_str, cmap, game)

    result = {
        "nickname": legacy.get("nickname", ""),
        "game_uid": legacy.get("game_uid", ""),
        "level": legacy.get("level"),
        "region": legacy.get("region", ""),
        "role_count": legacy.get("role_count", 0),
        "verify_msg": verify.get("msg", ""),
        **_wallet_fields(wallet),
    }

    def finish(valid, head: str) -> dict:
        result["valid"] = valid
        result["msg"] = f"{head} {dur_text}".strip()
        return result

    if verify.get("state") is True:
        return finish(True, "Cookie有效")
    if verify.get("state") is False:
        # 角色接口可能还报有效，但云游戏网页已经要求重新登录了 —— 以这里为准。
        return finish(False, "Cookie无效")

    # 新接口无法判定（网络 / 风控 / 接口变动）时回退到旧结论。
    if legacy.get("valid") is True:
        # 原神 / 星穹铁道云游戏上号必须带 combo_token，拿不到就不算抓取成功
        if not combo_token:
            return finish(False, "未抓取到游戏凭证 combo_token，请先进入云游戏再抓取")
        if not wallet.get("ok") or wallet.get("free_duration") is None:
            if wallet.get("expired"):
                msg = "云游戏凭证已失效，请重新抓取"
            else:
                msg = f"未获取到剩余免费时长：{wallet.get('msg') or '接口未返回时长'}"
            return finish(False, msg)
        return finish(True, "Cookie有效")
    if legacy.get("valid") is False:
        reason = legacy.get("msg") or ""
        return finish(False, f"Cookie无效（{reason}）" if reason else "Cookie无效")
    return finish(legacy.get("valid"), legacy.get("msg") or "无法确定登录态")


def _client_ip(request: Request) -> str:
    xf = (request.headers.get("x-forwarded-for") or "").split(",")[0].strip()
    return xf or (request.client.host if request.client else "")


# 同一用户同一游戏在这个时间窗内只记一条上号日志。
# 电脑端上号会先 download 再 report_login，两处都记录会变成两条。
CLOUD_LOGIN_DEDUPE_S = 60


def _record_cloud_login(user_id: int, game: str, ip: str, uid: str = "") -> None:
    """记一条上号日志（含更新最近登录时间）；时间窗内重复调用只记一次。"""
    # 不管是否命中日志去重，都要刷新「在玩云游戏」会话（换账号 / 重复上号都要生效）
    presence.note_cloud_login(user_id, game, uid)
    now = security.now_s()
    # users.last_login_at 全站统一用毫秒；cloud_login_logs.login_at 仍用秒（后台按秒展示）
    execute("UPDATE users SET last_login_at=? WHERE id=?", (security.now_ms(), user_id))
    last = query_one("SELECT login_at FROM cloud_login_logs WHERE user_id=? AND game=? "
                     "ORDER BY login_at DESC, id DESC LIMIT 1", (user_id, game))
    if last and last["login_at"] and now - last["login_at"] < CLOUD_LOGIN_DEDUPE_S:
        return
    execute("INSERT INTO cloud_login_logs (user_id, game, login_at, client_ip) VALUES (?,?,?,?)",
            (user_id, game, now, ip))


@router.post("/upload")
def upload(payload: dict = Body(...), user: dict = Depends(get_current_user)):
    game = payload.get("game") or DEFAULT_GAME_KEY
    cookies = payload.get("cookies")
    combo_token = payload.get("combo_token") or ""
    # 有些来源把云游戏凭证放在 Cookie 里，这里补到 combo_token，后续检测才用得上
    if not combo_token:
        for c in cookies or []:
            if str(c.get("name") or "").lower() in ("combo_token", "x-rpc-combo_token"):
                combo_token = str(c.get("value") or "")
                break
    if not game_exists(game):
        raise HTTPException(400, "未知游戏")
    if not cookies:
        raise HTTPException(400, "Cookie 数据为空")
    # 先检测：用 game_uid 区分同一用户下的多个游戏账号（同游戏可存多条）
    result = check_cookie_valid(cookies, game, combo_token)
    # 自定义游戏（抖音等）由客户端本地浏览器确认登录后回传时，采信其结果：
    # 服务端 HTTP 探测会被浏览器签名挡住，不能因此把刚续期成功的账号标成失效。
    if payload.get("valid") is True and game not in GAMES:
        result = dict(result)
        result["valid"] = True
        result["msg"] = "本地浏览器确认已登录"
    game_uid = str(result.get("game_uid") or "").strip()[:64]
    blob = security.encrypt_blob(cookies)
    now = security.now_s()
    # 有效 / 失效 / 未判定（如抖音缺签名、网络失败）三态入库，未判定存 NULL 而不是 0。
    valid_val = 1 if result.get("valid") is True else (0 if result.get("valid") is False else None)
    execute(
        "INSERT INTO cloud_cookies (user_id, game, game_uid, data, combo_token, updated_at, "
        "valid, checked_at, nickname, free_duration, paid_duration, total_duration) "
        "VALUES (?,?,?,?,?,?,?,?,?,?,?,?) "
        "ON CONFLICT(user_id, game, game_uid) DO UPDATE SET data=excluded.data, "
        # 新数据没带 combo_token 时保留旧的，别把之前能用的凭证清掉
        "combo_token=COALESCE(NULLIF(excluded.combo_token,''), cloud_cookies.combo_token), "
        "updated_at=excluded.updated_at, valid=excluded.valid, "
        "checked_at=excluded.checked_at, nickname=excluded.nickname, "
        "free_duration=excluded.free_duration, paid_duration=excluded.paid_duration, "
        "total_duration=excluded.total_duration",
        (user["id"], game, game_uid, blob, combo_token, now,
         valid_val, now, result.get("nickname", ""),
         result.get("free_duration"), result.get("paid_duration"), result.get("total_duration")),
    )
    # 自定义游戏：首个成功上传的人让它对所有人可见，其他人就不用再自己建一遍。
    execute_update("UPDATE cloud_games SET visible=1 WHERE game_key=? AND visible=0", (game,))

    return {"ok": True, "msg": "上传成功", "valid": result.get("valid"),
            "nickname": result.get("nickname", ""), "uid": game_uid,
            "detail": result.get("msg")}


# ---------------- 内部转发：让旧 6966 上号器服务跨库同步 ----------------
# 仅允许本机调用，且必须携带共享密钥（文件 / 环境变量），不对外暴露。
RELAY_KEY_FILE = DATA_DIR / "cloud_relay.key"
CLOUD_USER_MAP_FILE = DATA_DIR / "cloud_user_map.json"


def _relay_key() -> str:
    key = (os.getenv("CLOUD_RELAY_KEY") or "").strip()
    if key:
        return key
    try:
        return RELAY_KEY_FILE.read_text(encoding="utf-8").strip()
    except Exception:
        return ""


def _load_user_map() -> dict:
    try:
        data = json.loads(CLOUD_USER_MAP_FILE.read_text(encoding="utf-8"))
        return data if isinstance(data, dict) else {}
    except Exception:
        return {}


def _ensure_user(username: str, nickname: str = ""):
    username = (username or "").strip()[:32]
    if not username:
        return None
    row = query_one("SELECT * FROM users WHERE username = ?", (username,))
    if row:
        return dict(row)
    uid = execute(
        "INSERT INTO users (username, password_hash, nickname, created_at) VALUES (?,?,?,?)",
        (username, security.gen_token(24), (nickname or username)[:20], security.now_ms()))
    return dict(query_one("SELECT * FROM users WHERE id = ?", (uid,)))


@router.post("/internal/relay")
def internal_relay(request: Request, payload: dict = Body(...)):
    """接收旧版 6966 服务转发来的 Cookie（仅本机 + 共享密钥）。"""
    key = _relay_key()
    if not key or request.headers.get("x-relay-key") != key:
        raise HTTPException(403, "forbidden")
    ip = request.client.host if request.client else ""
    if ip not in ("127.0.0.1", "::1"):
        raise HTTPException(403, "forbidden")
    game = str(payload.get("game") or "")
    if game not in GAMES:
        raise HTTPException(400, "未知游戏")
    cookies = payload.get("cookies")
    if not isinstance(cookies, list) or not cookies:
        raise HTTPException(400, "Cookie 数据为空")
    src_user = str(payload.get("username") or "").strip()
    target = str(_load_user_map().get(src_user) or src_user).strip()
    user = _ensure_user(target, src_user)
    if not user:
        raise HTTPException(400, "无法确定目标用户")
    valid = payload.get("valid")
    valid_val = 1 if valid is True else (0 if valid is False else None)
    game_uid = str(payload.get("game_uid") or "").strip()[:64]
    now = security.now_s()
    execute(
        "INSERT INTO cloud_cookies (user_id, game, game_uid, data, combo_token, updated_at, valid, "
        "checked_at, nickname, free_duration, paid_duration, total_duration) "
        "VALUES (?,?,?,?,?,?,?,?,?,?,?,?) "
        "ON CONFLICT(user_id, game, game_uid) DO UPDATE SET data=excluded.data, "
        # 新数据没带 combo_token 时保留旧的，别把之前能用的凭证清掉
        "combo_token=COALESCE(NULLIF(excluded.combo_token,''), cloud_cookies.combo_token), "
        "updated_at=excluded.updated_at, valid=excluded.valid, "
        "checked_at=excluded.checked_at, nickname=excluded.nickname, "
        "free_duration=excluded.free_duration, paid_duration=excluded.paid_duration, "
        "total_duration=excluded.total_duration",
        (user["id"], game, game_uid, security.encrypt_blob(cookies),
         str(payload.get("combo_token") or ""), now, valid_val, now,
         str(payload.get("nickname") or ""), payload.get("free_duration"),
         payload.get("paid_duration"), payload.get("total_duration")))
    return {"ok": True, "userId": user["id"], "username": user["username"], "uid": game_uid}


def _normalize_cookie_domains(cookies: list) -> list:
    """把「顶级域名」形式的 Cookie 补成 .domain 的域名 Cookie。

    自定义游戏（抖音等）常常是直接抓 https://douyin.com 的 apex 域名，而站点实际在
    www.douyin.com；客户端按域注入时这类主机级 Cookie 带不到 www 上，表现就是
    「Cookie 都在，但没有登录态」。补成 .douyin.com 后 apex 与 www 都能命中。
    """
    out = []
    for c in cookies or []:
        if not isinstance(c, dict):
            continue
        item = dict(c)
        domain = str(item.get("domain") or "").strip()
        if domain and not domain.startswith(".") and len(domain.split(".")) == 2:
            item["domain"] = "." + domain
        if not item.get("path"):
            item["path"] = "/"
        out.append(item)
    return out


@router.get("/download")
def download(request: Request, game: str = "genshin", uid: str = "", owner: int = 0,
             user: dict = Depends(get_current_user)):
    """下载 Cookie；传 uid 指定账号，缺省取最近上传的那个。

    owner 非 0 表示上号用的是别人分享给我的账号（必须先有分享关系）。

    Cookie 原样返回，不做自动换票；过期后需要重新抓取，安卓端可用静默续期。

    这里同时记一条上号日志：安卓端上号只调这个接口（不调 report_login），
    在服务端补记才能让各端上号记录统一。
    """
    owner_id = int(owner or user["id"])
    if owner_id != user["id"]:
        # 分享账号只能取「确实分享给我」的那一条。自定义游戏（抖音/taptap…）没有 UID，
        # 客户端传空 uid，这里按 cloud_shares 关联取，别再用「必须指定 UID」挡掉。
        sql = ("SELECT c.data, c.combo_token, c.updated_at, c.game_uid FROM cloud_cookies c "
               "JOIN cloud_shares s ON s.owner_id=c.user_id AND s.game=c.game "
               "AND s.game_uid=c.game_uid "
               "WHERE c.user_id=? AND c.game=? AND s.target_id=?")
        args = [owner_id, game, user["id"]]
        if uid:
            sql += " AND c.game_uid=?"
            args.append(uid)
        row = query_one(sql + " ORDER BY c.updated_at DESC, c.id DESC LIMIT 1", tuple(args))
        if not row:
            raise HTTPException(403, "该账号未分享给你")
    elif uid:
        row = query_one("SELECT data, combo_token, updated_at, game_uid "
                        "FROM cloud_cookies WHERE user_id=? AND game=? AND game_uid=?",
                        (owner_id, game, uid))
    else:
        row = query_one("SELECT data, combo_token, updated_at, game_uid "
                        "FROM cloud_cookies WHERE user_id=? AND game=? "
                        "ORDER BY updated_at DESC, id DESC LIMIT 1", (owner_id, game))
    if not row:
        raise HTTPException(404, "该账号尚未上传该游戏的 Cookie")
    try:
        cookies = _normalize_cookie_domains(security.decrypt_blob(row["data"]))
    except Exception:
        raise HTTPException(500, "数据解密失败")
    _record_cloud_login(user["id"], game, _client_ip(request), row["game_uid"] or uid)
    return {"ok": True, "cookies": cookies, "combo_token": row["combo_token"] or "",
            "game_uid": row["game_uid"] or "", "owner_id": owner_id,
            "updated_at": row["updated_at"]}


@router.delete("/my")
def delete_my(game: str = "genshin", uid: str = "", user: dict = Depends(get_current_user)):
    """删除自己的某个云账号；uid 为空时删该游戏下最新一条。

    客户端（安卓/PC）的「删除」按钮走这里；之前没有这个接口，按钮点了只会报 405。
    """
    if uid:
        deleted = execute_update(
            "DELETE FROM cloud_cookies WHERE user_id=? AND game=? AND game_uid=?",
            (user["id"], game, uid))
    else:
        row = query_one("SELECT id, game_uid FROM cloud_cookies WHERE user_id=? AND game=? "
                        "ORDER BY updated_at DESC, id DESC LIMIT 1", (user["id"], game))
        deleted = execute_update("DELETE FROM cloud_cookies WHERE id=? AND user_id=?",
                                 (row["id"], user["id"])) if row else 0
        uid = (row["game_uid"] or "") if row else ""
    if not deleted:
        raise HTTPException(404, "没有找到要删除的云账号")
    # 账号删掉后对应的分享关系一并清理，避免被分享的人看到幽灵账号。
    execute_update("DELETE FROM cloud_shares WHERE owner_id=? AND game=? AND game_uid=?",
                   (user["id"], game, uid))
    return {"ok": True, "deleted": deleted}


# ---------------- 云账号分享 ----------------
def _owned_account(user_id: int, game: str, uid: str):
    """确认该账号属于本人。自定义游戏（抖音/taptap…）没有 UID，用 game_uid='' 那条。"""
    if not uid:
        row = query_one(
            "SELECT id FROM cloud_cookies WHERE user_id=? AND game=? "
            "AND (game_uid='' OR game_uid IS NULL)", (user_id, game))
        if row:
            return row
        raise HTTPException(400, "缺少 UID")
    return query_one("SELECT id FROM cloud_cookies WHERE user_id=? AND game=? AND game_uid=?",
                     (user_id, game, uid))


@router.get("/share/users")
def share_users(user: dict = Depends(get_current_user)):
    """分享弹窗的用户列表（不含自己、停用账号和 AI 助手）。"""
    rows = query_all(
        "SELECT id, username, nickname, avatar FROM users "
        "WHERE id<>? AND is_active=1 AND is_ai=0 ORDER BY id ASC", (user["id"],),
    )
    return {"ok": True, "users": [dict(r) for r in rows]}


@router.get("/share")
def share_targets(game: str = "", uid: str = "", user: dict = Depends(get_current_user)):
    """某个账号当前分享给了谁，用于弹窗回显。"""
    if not _owned_account(user["id"], game, uid):
        raise HTTPException(404, "账号不存在")
    rows = query_all(
        "SELECT u.id, u.username, u.nickname, u.avatar FROM cloud_shares s "
        "JOIN users u ON u.id=s.target_id "
        "WHERE s.owner_id=? AND s.game=? AND s.game_uid=? ORDER BY u.id ASC",
        (user["id"], game, uid),
    )
    return {"ok": True, "users": [dict(r) for r in rows]}


@router.post("/share")
def save_share(payload: dict = Body(...), user: dict = Depends(get_current_user)):
    """整组保存分享对象：传空数组表示取消该账号的全部分享。"""
    game = str(payload.get("game") or "")
    uid = str(payload.get("uid") or "")
    raw_ids = payload.get("user_ids") or []
    if not _owned_account(user["id"], game, uid):
        raise HTTPException(404, "账号不存在")
    ids = []
    for value in raw_ids if isinstance(raw_ids, list) else []:
        try:
            target_id = int(value)
        except (TypeError, ValueError):
            continue
        if target_id and target_id != user["id"] and target_id not in ids:
            ids.append(target_id)
    # 只允许分享给真实存在且启用的普通用户。
    valid_ids = []
    if ids:
        placeholders = ",".join("?" for _ in ids)
        rows = query_all(
            f"SELECT id FROM users WHERE id IN ({placeholders}) "
            "AND is_active=1 AND is_ai=0", ids,
        )
        valid_ids = [int(r["id"]) for r in rows]
    execute_update("DELETE FROM cloud_shares WHERE owner_id=? AND game=? AND game_uid=?",
                   (user["id"], game, uid))
    now = security.now_s()
    for target_id in valid_ids:
        execute(
            "INSERT OR IGNORE INTO cloud_shares (owner_id, game, game_uid, target_id, created_at) "
            "VALUES (?,?,?,?,?)", (user["id"], game, uid, target_id, now),
        )
    users = []
    if valid_ids:
        placeholders = ",".join("?" for _ in valid_ids)
        users = [dict(r) for r in query_all(
            f"SELECT id, username, nickname, avatar FROM users WHERE id IN ({placeholders}) "
            "ORDER BY id ASC", valid_ids)]
    return {"ok": True, "count": len(valid_ids), "users": users}


@router.post("/report_login")
def report_login(request: Request, payload: dict = Body(...), user: dict = Depends(get_current_user)):
    game = payload.get("game") or "genshin"
    uid = str(payload.get("uid") or "").strip()
    _record_cloud_login(user["id"], game, _client_ip(request), uid)
    hub.broadcast_online_threadsafe()
    return {"ok": True}


@router.post("/report_play")
def report_play(payload: dict = Body(...), user: dict = Depends(get_current_user)):
    """客户端开始游戏 / 心跳：每 60 秒调一次，服务端 90 秒没续上就自动结束。"""
    game = payload.get("game") or "genshin"
    uid = str(payload.get("uid") or "").strip()
    presence.note_playing(user["id"], game, uid)
    hub.broadcast_online_threadsafe()
    return {"ok": True}


@router.post("/report_stop")
def report_stop(payload: dict = Body(...), user: dict = Depends(get_current_user)):
    """客户端退出游戏：立刻清掉「在玩」，聊天室马上刷新。"""
    game = str(payload.get("game") or "").strip()
    presence.note_stopped(user["id"], game)
    hub.broadcast_online_threadsafe()
    return {"ok": True}


@router.post("/report_steam")
def report_steam(payload: dict = Body(...), user: dict = Depends(get_current_user)):
    """客户端 Steam 进程心跳：运行中每 60 秒一次，退出时 running=false。"""
    presence.note_steam(user["id"], bool(payload.get("running")))
    hub.broadcast_online_threadsafe()
    return {"ok": True}


@router.get("/playing")
def playing(game: str = "", uid: str = "", user: dict = Depends(get_current_user)):
    """上号前查冲突：这个游戏账号现在是不是已经有别人在玩。"""
    if not game:
        raise HTTPException(400, "缺少游戏")
    player = presence.player_of(game, uid, exclude_user=user["id"])
    return {"ok": True, "playing": player}


@router.post("/check")
def check(payload: dict = Body(...), user: dict = Depends(get_current_user)):
    game = payload.get("game") or "genshin"
    uid = str(payload.get("uid") or "").strip()
    if uid:
        row = query_one("SELECT id, data, combo_token, game_uid, nickname FROM cloud_cookies "
                        "WHERE user_id=? AND game=? AND game_uid=?", (user["id"], game, uid))
    else:
        row = query_one("SELECT id, data, combo_token, game_uid, nickname FROM cloud_cookies "
                        "WHERE user_id=? AND game=? ORDER BY updated_at DESC, id DESC LIMIT 1", (user["id"], game))
    if not row:
        raise HTTPException(404, "尚未上传该游戏 Cookie")
    row_id = row["id"]
    cookies = security.decrypt_blob(row["data"])
    result = check_cookie_valid(cookies, game, row["combo_token"] or "")
    execute(
        "UPDATE cloud_cookies SET valid=?, checked_at=?, game_uid=?, nickname=?, free_duration=?, "
        "paid_duration=?, total_duration=? WHERE id=?",
        (1 if result.get("valid") else (0 if result.get("valid") is False else None),
         security.now_s(), result.get("game_uid") or row["game_uid"] or "",
         result.get("nickname") or row["nickname"] or "",
         result.get("free_duration"), result.get("paid_duration"),
         result.get("total_duration"), row_id),
    )
    return {"ok": True, **result}


@router.get("/my")
def my(include_shared: int = 0, user: dict = Depends(get_current_user)):
    """我的云账号；include_shared=1 时附带别人分享给我的账号（可直接上号）。"""
    rows = query_all(
        "SELECT game, updated_at, valid, checked_at, nickname, game_uid, free_duration, paid_duration, "
        "total_duration, data FROM cloud_cookies WHERE user_id=? "
        "ORDER BY game, updated_at DESC, id DESC", (user["id"],),
    )
    names = game_name_map()

    def build(row, owner_id: int = 0, owner_name: str = "", owner_username: str = "",
              shared: bool = False) -> dict:
        item = dict(row)
        item.pop("data", None)
        item["game_name"] = names.get(item["game"]) or item["game"]
        item["shared"] = shared
        item["owner_id"] = owner_id
        item["owner_name"] = owner_name
        item["owner_username"] = owner_username
        # 付费时长：优先用检测时写入的值（游玩币已折算）；老数据按「总时长 - 免费时长」兜底。
        if item.get("paid_duration") is None:
            free, total = item.get("free_duration"), item.get("total_duration")
            item["paid_duration"] = (max(int(total) - int(free), 0)
                                    if free is not None and total is not None else None)
        return item

    out = [build(row) for row in rows]
    if include_shared:
        shared_rows = query_all(
            "SELECT c.game, c.updated_at, c.valid, c.checked_at, c.nickname, c.game_uid, "
            "c.free_duration, c.paid_duration, c.total_duration, c.data, "
            "c.user_id AS owner_id, u.username AS owner_username, u.nickname AS owner_nickname "
            "FROM cloud_shares s "
            "JOIN cloud_cookies c ON c.user_id=s.owner_id AND c.game=s.game "
            "AND c.game_uid=s.game_uid "
            "JOIN users u ON u.id=s.owner_id "
            "WHERE s.target_id=? ORDER BY c.game, c.updated_at DESC, c.id DESC",
            (user["id"],),
        )
        for row in shared_rows:
            item = dict(row)
            owner_id = int(item.pop("owner_id") or 0)
            owner_nickname = item.pop("owner_nickname", "") or ""
            owner_username = item.pop("owner_username", "") or ""
            out.append(build(item, owner_id=owner_id,
                             owner_name=owner_nickname or owner_username or f"用户{owner_id}",
                             owner_username=owner_username,
                             shared=True))
    return {"ok": True, "games": out}


# ---------------- 云游戏 Cookie 过期提醒（PushPlus 扫码绑定） ----------------
@router.get("/expiry-push")
def expiry_push_status(user: dict = Depends(get_current_user)):
    return {"ok": True, **pushplus.status(user["id"])}


@router.post("/expiry-push/qr")
def expiry_push_qr(user: dict = Depends(get_current_user)):
    """生成一次性个人二维码；客户端展示后由用户微信扫码绑定。"""
    try:
        data = pushplus.create_bind_qr(user["id"])
    except RuntimeError as e:
        raise HTTPException(400, str(e))
    return {"ok": True, **data}


@router.post("/expiry-push/enabled")
def expiry_push_enabled(payload: dict = Body(...), user: dict = Depends(get_current_user)):
    if not pushplus.set_enabled(user["id"], bool(payload.get("enabled"))):
        raise HTTPException(404, "尚未绑定推送")
    return {"ok": True, **pushplus.status(user["id"])}


@router.post("/expiry-push/unbind")
def expiry_push_unbind(user: dict = Depends(get_current_user)):
    pushplus.unbind(user["id"])
    return {"ok": True, **pushplus.status(user["id"])}


@router.post("/expiry-push/test")
def expiry_push_test(user: dict = Depends(get_current_user)):
    if not pushplus.send_test(user["id"]):
        raise HTTPException(400, "推送失败：请确认已扫码绑定，且管理员已配置 PushPlus")
    return {"ok": True}


@router.post("/pushplus/callback")
def pushplus_callback(payload: dict = Body(...)):
    """PushPlus 回调（公开地址，无鉴权）：add_friend 用一次性 nonce 识别账号。"""
    try:
        pushplus.handle_callback(payload)
    except Exception as e:
        log.warning("PushPlus 回调处理失败：%s", e)
    return {"code": 200, "msg": "success"}


# ---------------- 管理员：云游戏账号管理 ----------------
@router.get("/admin/games")
def admin_games(admin: dict = Depends(require_admin)):
    """后台：全部游戏（内置 + 用户自定义），供管理页面做「删除自定义游戏名」。"""
    seed_builtin_games()
    rows = query_all(
        "SELECT g.game_key, g.name, g.url, g.vendor, g.builtin, g.visible, g.created_by, g.created_at, "
        "COALESCE(NULLIF(u.nickname,''), u.username, '') AS creator "
        "FROM cloud_games g LEFT JOIN users u ON u.id = g.created_by "
        "ORDER BY g.builtin DESC, g.id"
    )
    out = []
    for r in rows:
        d = dict(r)
        # 该游戏下还留着的云端 Cookie 数，删之前先告诉管理员会连带删掉多少
        d["cookie_count"] = query_one(
            "SELECT COUNT(*) AS c FROM cloud_cookies WHERE game=?", (r["game_key"],)
        )["c"]
        d["builtin"] = bool(r["builtin"])
        d["visible"] = bool(r["visible"])
        d["mine"] = r["created_by"] == admin["id"]
        out.append(d)
    return {"ok": True, "games": out}


@router.delete("/admin/games/{game_key}")
def admin_delete_game(game_key: str, admin: dict = Depends(require_admin)):
    """后台：删除一个用户自定义的游戏名。

    删掉后客户端的游戏列表里就不会再有它（/api/cloud/games 是查 cloud_games 表的）。
    内置游戏不允许删（否则会破坏原神/星铁这些核心功能）。

    连带删除该游戏下所有云端 Cookie —— 留着的话账号列表会出现「游戏名不存在」的孤儿记录。
    """
    row = query_one("SELECT game_key, name, builtin FROM cloud_games WHERE game_key=?", (game_key,))
    if not row:
        raise HTTPException(404, "游戏不存在")
    if row["builtin"]:
        raise HTTPException(400, "内置游戏不能删除")

    cookies = query_one(
        "SELECT COUNT(*) AS c FROM cloud_cookies WHERE game=?", (game_key,)
    )["c"]
    execute("DELETE FROM cloud_cookies WHERE game=?", (game_key,))
    execute("DELETE FROM cloud_games WHERE game_key=?", (game_key,))
    # 留痕（与 admin.py 的 _audit 写同一张 logs 表；_audit 是那个模块私有的，这里自己写）
    execute(
        "INSERT INTO logs (user_id, username, action, detail, ip_address, created_at) VALUES (?,?,?,?,?,?)",
        (admin["id"], admin["username"], "delete_cloud_game",
         f"{row['name']}（{game_key}），连带删除 {cookies} 条云端 Cookie", "",
         datetime.now().isoformat()),
    )
    return {"ok": True, "deleted_cookies": cookies}


@router.get("/admin/stats")
def admin_stats(admin: dict = Depends(require_admin)):
    total = query_one("SELECT COUNT(*) AS c FROM cloud_cookies")["c"]
    valid = query_one("SELECT COUNT(*) AS c FROM cloud_cookies WHERE valid = 1")["c"]
    users = query_one("SELECT COUNT(DISTINCT user_id) AS c FROM cloud_cookies")["c"]
    logs = query_one("SELECT COUNT(*) AS c FROM cloud_login_logs")["c"]
    return {"total": total, "valid": valid, "users": users, "logs": logs}


@router.get("/admin/accounts")
def admin_accounts(admin: dict = Depends(require_admin)):
    rows = query_all(
        "SELECT c.id, c.user_id, c.game, c.combo_token, c.updated_at, c.valid, c.checked_at, "
        "c.game_uid, c.nickname, c.free_duration, c.paid_duration, c.total_duration, c.data, "
        "COALESCE(NULLIF(u.nickname,''), u.username, '（已注销用户）') AS user_name, u.username "
        "FROM cloud_cookies c LEFT JOIN users u ON u.id = c.user_id ORDER BY c.updated_at DESC")
    out = []
    names = game_name_map()
    for r in rows:
        d = dict(r)
        d.pop("data", None)
        d["game_name"] = names.get(r["game"]) or r["game"]
        d["has_combo_token"] = bool(r["combo_token"])
        d.pop("combo_token", None)
        out.append(d)
    return {"ok": True, "accounts": out}


def check_account_row(row: dict) -> dict:
    """检测一条 cloud_cookies 并回写状态。

    返回原始检测结果，额外带 valid_state：1 有效 / 0 失效 / None 无法判定。
    后台「检测有效性」和每日定时检测共用，避免两处逻辑跑偏。
    由有效变为失效时按用户绑定的 PushPlus 好友推送一次提醒。
    """
    row_id = row["id"]
    prev_valid = row["valid"] if "valid" in row.keys() else None
    notified = (row["expiry_notified"] if "expiry_notified" in row.keys() else 0) or 0
    cookies = security.decrypt_blob(row["data"])
    result = check_cookie_valid(cookies, row["game"], row["combo_token"] or "")
    valid_val = 1 if result.get("valid") is True else (0 if result.get("valid") is False else None)
    if valid_val is None:
        # 无法判定（网络异常 / 风控拦截）时只更新资料与时长，不覆盖原来的有效性结论。
        execute(
            "UPDATE cloud_cookies SET checked_at=?, game_uid=?, nickname=?, free_duration=?, "
            "paid_duration=?, total_duration=? WHERE id=?",
            (security.now_s(), result.get("game_uid") or row["game_uid"] or "",
             result.get("nickname") or row["nickname"] or "",
             result.get("free_duration"), result.get("paid_duration"),
             result.get("total_duration"), row_id),
        )
    else:
        execute(
            "UPDATE cloud_cookies SET valid=?, checked_at=?, game_uid=?, nickname=?, free_duration=?, "
            "paid_duration=?, total_duration=? WHERE id=?",
            (valid_val, security.now_s(), result.get("game_uid") or row["game_uid"] or "",
             result.get("nickname") or row["nickname"] or "",
             result.get("free_duration"), result.get("paid_duration"),
             result.get("total_duration"), row_id),
        )

    # 失效提醒：只在「有效/未判定 → 失效」的转折点推一次；恢复有效后清零，
    # 下次再失效才会重新提醒，避免每天定时检测重复轰炸。
    try:
        if valid_val == 1:
            if notified:
                execute_update("UPDATE cloud_cookies SET expiry_notified=0 WHERE id=?", (row_id,))
        elif valid_val == 0 and prev_valid != 0 and not notified:
            execute_update("UPDATE cloud_cookies SET expiry_notified=1 WHERE id=?", (row_id,))
            user_id = row["user_id"] if "user_id" in row.keys() else 0
            if user_id:
                game = row["game"]
                game_name = game_name_map().get(game) or game
                nick = result.get("nickname") or row["nickname"] or ""
                uid = result.get("game_uid") or row["game_uid"] or ""
                account = f"{nick}（UID {uid}）" if nick and uid else (nick or uid or "未命名账号")
                pushplus.notify_expired_async(user_id, game_name, account)
    except Exception as e:
        log.warning("失效提醒处理失败：%s", e)

    result["valid_state"] = valid_val
    return result


@router.post("/admin/check")
def admin_check(payload: dict = Body(...), admin: dict = Depends(require_admin)):
    row_id = int(payload.get("id") or 0)
    row = query_one("SELECT * FROM cloud_cookies WHERE id = ?", (row_id,))
    if not row:
        raise HTTPException(404, "记录不存在")
    result = check_account_row(row)
    return {"ok": True, "id": row_id, **result}


# ---------------- 定时检测设置 ----------------
CLOUD_SETTING_DEFAULT_AT = "04:30"


def _setting(key: str, default: str = "") -> str:
    row = query_one("SELECT value FROM settings WHERE key=?", (key,))
    return row["value"] if row else default


def _set_setting(key: str, value: str) -> None:
    execute(
        "INSERT INTO settings (key, value, updated_at) VALUES (?,?,?) "
        "ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at",
        (key, value, security.now_ms()),
    )


def daily_check_settings() -> dict:
    return {
        "daily_check_enabled": _setting("cloud_daily_check_enabled", "0") == "1",
        "daily_check_at": _setting("cloud_daily_check_at", CLOUD_SETTING_DEFAULT_AT),
        "last_run": _setting("cloud_daily_check_last", ""),
    }


@router.get("/admin/settings")
def admin_settings(admin: dict = Depends(require_admin)):
    return {"ok": True, **daily_check_settings()}


@router.put("/admin/settings")
def save_admin_settings(payload: dict = Body(...), admin: dict = Depends(require_admin)):
    if "daily_check_enabled" in payload:
        _set_setting("cloud_daily_check_enabled", "1" if payload.get("daily_check_enabled") else "0")
    at = str(payload.get("daily_check_at") or "").strip()
    if at:
        try:
            hh, mm = [int(x) for x in at.split(":")]
            assert 0 <= hh < 24 and 0 <= mm < 60
        except Exception:
            raise HTTPException(400, "时间格式应为 HH:MM")
        _set_setting("cloud_daily_check_at", f"{hh:02d}:{mm:02d}")
    return {"ok": True, **daily_check_settings()}


@router.delete("/admin/accounts/{row_id}")
def admin_delete(row_id: int, admin: dict = Depends(require_admin)):
    row = query_one("SELECT user_id, game, game_uid FROM cloud_cookies WHERE id = ?", (row_id,))
    if not row:
        raise HTTPException(404, "记录不存在")
    execute("DELETE FROM cloud_cookies WHERE id = ?", (row_id,))
    execute_update("DELETE FROM cloud_shares WHERE owner_id=? AND game=? AND game_uid=?",
                   (row["user_id"], row["game"], row["game_uid"] or ""))
    return {"ok": True}


@router.put("/admin/accounts/{row_id}")
def admin_assign(row_id: int, payload: dict = Body(...), admin: dict = Depends(require_admin)):
    """编辑：把该云游戏账号（Cookie 记录）分配给指定用户（可传 user_id 或 username）。"""
    row = query_one("SELECT * FROM cloud_cookies WHERE id = ?", (row_id,))
    if not row:
        raise HTTPException(404, "记录不存在")
    user_id = int(payload.get("user_id") or 0)
    username = str(payload.get("username") or "").strip()
    target = None
    if user_id:
        target = query_one("SELECT * FROM users WHERE id = ?", (user_id,))
    elif username:
        target = query_one("SELECT * FROM users WHERE username = ?", (username,))
    if not target:
        raise HTTPException(400, "指定的用户不存在")
    if target["id"] == row["user_id"]:
        return {"ok": True, "user_id": target["id"], "username": target["username"]}
    # cloud_cookies 对 (user_id, game, game_uid) 唯一：目标用户已有同 UID 记录时不允许直接改归属
    if query_one("SELECT id FROM cloud_cookies WHERE user_id = ? AND game = ? AND game_uid = ?",
                 (target["id"], row["game"], row["game_uid"] or "")):
        raise HTTPException(409, "该用户已有同一游戏、同一 UID 的云端账号，请先删除或合并后再分配")
    execute("UPDATE cloud_cookies SET user_id = ? WHERE id = ?", (target["id"], row_id))
    return {"ok": True, "user_id": target["id"], "username": target["username"]}


@router.get("/admin/users")
def admin_users(admin: dict = Depends(require_admin)):
    """分配云账号时前端用户下拉的数据源。"""
    rows = query_all("SELECT id, username, nickname, is_active FROM users ORDER BY id ASC")
    return {"ok": True, "users": [dict(r) for r in rows]}


@router.get("/admin/logs")
def admin_logs(admin: dict = Depends(require_admin)):
    rows = query_all(
        "SELECT l.id, l.game, l.login_at, l.client_ip, "
        "COALESCE(NULLIF(u.nickname,''), u.username, '（已注销用户）') AS user_name, u.username "
        "FROM cloud_login_logs l LEFT JOIN users u ON u.id = l.user_id "
        "ORDER BY l.login_at DESC LIMIT 100")
    return {"ok": True, "logs": [dict(r) for r in rows]}