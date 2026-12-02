"""统一后端网关入口。

单 FastAPI 应用合并三块业务：
  - 统一账号中心            /api/auth/*
  - Steam 账号分发           /api/steam/*
  - 云游戏 Cookie            /api/cloud/*
  - 聊天室（HTTP + WS）      /api/* 与 /ws
  - 离线同步                /api/sync/*
并托管聊天 Web 前端（WebView2 用）与上传文件。
"""
from __future__ import annotations

import asyncio
import logging
import os
import socket

from fastapi import FastAPI
from fastapi.middleware.cors import CORSMiddleware
from fastapi.staticfiles import StaticFiles

from . import ws as ws_module
from .config import UPLOAD_DIR, WEB_DIR
from .db import init_db
from .lan import LanDiscovery
from .routers import (admin, ai, ai_image, auth, chat, client_settings, cloud, eat, gacha, group_files, lan,
                      lan_transfer, level, mihoyo, points, qa, redpacket, save, steam, sync, tips, update,
                      wallpapers)

logging.basicConfig(level=logging.INFO, format="%(asctime)s [%(levelname)s] %(message)s")
log = logging.getLogger("gateway")

app = FastAPI(title="SteamEYA 统一网关", version="1.0.0")

app.add_middleware(
    CORSMiddleware,
    allow_origins=["*"],
    allow_credentials=False,
    allow_methods=["*"],
    allow_headers=["*"],
)


@app.middleware("http")
async def _cache_uploads(request, call_next):
    """给 /uploads/ 下的静态资源补缓存头。

    StaticFiles 直出不带 Cache-Control，WebView / Coil / 浏览器没有新鲜度依据，
    每次进页面都要重新把整批图拉一遍（「吃什么」一进就是几十 MB）。
    这里统一补 30 天，客户端就能真正命中本地缓存。

    上传文件名带时间戳 + 随机串，内容不会变，所以加 immutable；同时显式声明
    支持分段，播放器可以边下边播，40MB 的视频不必整包拉完才出第一帧。
    """
    response = await call_next(request)
    path = request.url.path
    if path.startswith("/uploads/"):
        response.headers["Cache-Control"] = "public, max-age=2592000, immutable"
        if response.status_code in (200, 206):
            response.headers.setdefault("Accept-Ranges", "bytes")
    elif path == "/" or path.endswith((".html", ".js", ".css")):
        # 网页聊天会被电脑客户端内嵌到 WebView2 里，WebView2 的磁盘缓存跨版本保留。
        # 入口 HTML / JS / CSS 必须每次回源校验，否则客户端可能一直跑旧的 app.js
        # （例如旧版没有「离线用户」分组），而普通浏览器看起来却是正常的。
        response.headers["Cache-Control"] = "no-cache, must-revalidate"
        response.headers["Pragma"] = "no-cache"
    return response


@app.on_event("startup")
async def _capture_event_loop():
    # presence 后台线程通过这个 loop 主动广播在线快照
    from .hub import hub
    hub.set_loop(asyncio.get_running_loop())


@app.on_event("startup")
def _startup():
    init_db()
    log.info("统一后端网关已启动，数据目录: %s", UPLOAD_DIR.parent)
    # 清掉上次进程遗留的在线记录：进程退出/被重启时 WebSocket 已经全部断开，
    # hub.remove 不会执行，这些行会永久留在 online 表里，被前台当成「在线设备」。
    # 客户端连上后会重新写入，所以这里清空不影响真实在线的连接。
    try:
        from .db import execute_update
        removed = execute_update("DELETE FROM online")
        if removed:
            log.info("已清理上次遗留的在线记录 %d 条", removed)
    except Exception as e:
        log.warning("清理遗留在线记录失败：%s", e)
    # 局域网发现（UDP 广播）：
    #   - 离线模式（EYA_LAN_MODE=1）默认开启；
    #   - 在线模式可显式设 EYA_LAN_DISCOVERY=1 开启，以支持“在线状态下也能做局域网互传”。
    lan_mode = os.getenv("EYA_LAN_MODE") == "1"
    if lan_mode and not os.getenv("EYA_INSTALL_ID"):
        # 客户端会用自己持久化的 install_id 读取本机待同步消息；这里缺失会导致两边对不上，
        # 现在 pending 已按本机库直接取（见 routers/sync.py），但仍把异常暴露到日志便于排查。
        log.warning("离线网关未收到 EYA_INSTALL_ID，将使用本机默认值；如离线消息同步异常请检查客户端启动参数")
    lan_discovery = os.getenv("EYA_LAN_DISCOVERY", "1" if lan_mode else "0") == "1"
    if lan_discovery:
        port = int(os.getenv("EYA_LAN_PORT", "8898"))
        name = os.getenv("EYA_DEVICE_NAME") or socket.gethostname()
        discovery = LanDiscovery(port=port, name=name)
        discovery.start()
        lan.set_discovery(discovery)
        log.info("局域网发现已启用：name=%s port=%d mode=%s", name, port, "lan" if lan_mode else "online")

    # GitHub Release 自动更新：仅在线服务端启用（本机网关不该自己下载安装包）。
    # 开关与间隔由后台「更新管理」页配置，默认关闭。
    if not lan_mode:
        try:
            from . import gh_update
            gh_update.start_loop()
            log.info("GitHub Release 自动更新检查已启动（默认关闭，可在后台更新管理页开启）")
        except Exception as e:
            log.warning("GitHub 自动更新初始化失败：%s", e)

    # 红包到期结算：后台线程每分钟检查一次，把过期未领完的剩余退回发包者
    import threading
    import time as _time

    def _redpacket_sweeper():
        from . import redpacket as RP
        while True:
            try:
                RP.expire_due()
            except Exception:
                pass
            _time.sleep(60)

    threading.Thread(target=_redpacket_sweeper, name="redpacket-sweeper", daemon=True).start()

    # 「小火人」主动发言：后台线程每 30s 检查一次，仅在后台开关打开且群聊冷场时触发
    from . import aicore
    aicore.start_active_speak()

    # AI 自动配图：新建无图店铺/菜品入队后，由这个后台线程逐条生成
    from . import aigen
    aigen.start_worker()

    # 导航 tips：后台预热一言缓冲池（上游较慢，避免首批请求只拿到兜底句）
    tips.start_prefetch()

    # 在线状态：云游戏剩余时长探测 + Steam 在线状态；聊天室「在玩 xxx」用
    from . import presence
    presence.start_background()

    # 云游戏账号每日定时有效性检测（时间在后台云游戏管理页设置，默认关闭）
    from . import cloud_schedule
    cloud_schedule.start_background()

    # 历史头像兼容：后台把 WebP/AVIF 转成 PNG（部分 Windows 10 的 WIC 解码不了）。
    threading.Thread(target=chat.normalize_stored_avatars,
                     name="avatar-normalizer", daemon=True).start()


@app.get("/health")
@app.get("/api/health")
def health():
    return {"ok": True, "status": "ok", "service": "steameya-gateway"}


# 业务路由
app.include_router(auth.router)
app.include_router(steam.router)
app.include_router(cloud.router)
app.include_router(sync.router)
app.include_router(save.router)
app.include_router(lan.router)
app.include_router(lan_transfer.router)
app.include_router(chat.router)
app.include_router(group_files.router)
app.include_router(admin.router)
app.include_router(update.router)
app.include_router(tips.router)
app.include_router(points.router)
app.include_router(eat.router)
app.include_router(ai.router)
app.include_router(ai_image.router)
app.include_router(level.router)
app.include_router(gacha.router)
app.include_router(mihoyo.router)
app.include_router(redpacket.router)
app.include_router(ws_module.router)

# QuickAnswer 题库（搜题客户端用）
app.include_router(qa.router)
app.include_router(wallpapers.router)
app.include_router(client_settings.router)

# 上传文件（聊天图片/文件/头像/表情）
app.mount("/uploads", StaticFiles(directory=str(UPLOAD_DIR)), name="uploads")

# 聊天 Web 前端（放最后，避免遮蔽上面的 API/WS 路由）
if WEB_DIR.exists():
    app.mount("/", StaticFiles(directory=str(WEB_DIR), html=True), name="web")


if __name__ == "__main__":
    import uvicorn

    uvicorn.run(app, host="0.0.0.0", port=8897)