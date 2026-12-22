# 安卓原生聊天

## 安装与升级

从本次 Android Release 下载 APK。使用与原安装包相同的签名时，可以直接覆盖升级。聊天标签只有原生 Compose 界面。浏览器和 Windows 的聊天入口仍使用各自原有实现。

- 「聊天」在消息与联系人之间切换。长按会话置顶或免打扰。点右上角铃铛开启系统通知，分开设置私聊、大厅和 @ 提醒。
- 在大厅长按头像或输入 @ 可提醒成员。长按消息可复制、撤回或查看发送失败原因。撤回以服务器的两分钟时限为准。
- 「＋」提供相册、拍照、视频、文件和大厅红包。普通附件不超过 50 MiB，表情包不超过 2 MiB。系统文件选择器负责保存附件。
- 「我的 → 福利中心」提供签到、积分和经验明细、商城、订单、转赠、抽卡和等级榜。只有管理员可发经验红包、打开独立管理后台。管理后台在浏览器中单独登录。

## 服务端部署

沿用线上已有的网关类型，选择相应服务包。升级前停止网关并备份数据库、上传目录、启动配置和现有密钥。保留原数据目录、账号配置和域名，反向代理继续转发 `/api/`、`/uploads/` 和支持 WebSocket 升级的 `/ws`。不要将两个网关同时接入同一数据库。

- **Go 网关**。Linux amd64 包含可执行文件 `shenmi-gateway`、`web/` 和 `server-go/` 源码。使用原服务启动方式并明确设置原 `EYA_DATA_DIR`，必要时保留 `EYA_DB_PATH` 和 `EYA_WEB_DIR`。新目录启动示例为 `./shenmi-gateway -addr 127.0.0.1:8897`。其他平台可用 Go 1.26 在 `server-go/` 运行 `go build -o ../shenmi-gateway .`。
- **Python 网关**。将 `server/` 和 `web/` 放在同一部署目录，保留原环境变量。在虚拟环境中执行 `python -m pip install -r server/requirements.txt` 和 `python server/run_server.py --host 127.0.0.1 --port 8897`，监听地址和端口以原部署为准。

启动自动补齐 SQLite 字段、索引和撤回事件表，历史消息不清库。检查 `/api/health`、历史、私聊与附件，再用两个普通测试账号互发消息。升级期间旧安卓、Windows 与独立网页仍可用。如果需回滚，停止新进程，恢复原服务文件和启动配置，保留新增聊天数据。仅在确认必须恢复数据库时才使用备份并核对备份后的写入。

**只安装 APK** 也可以连接旧网关。此时会话入口由最近搜索记录、未读、置顶、草稿和联系人组成。较早记录可以经联系人打开。旧网关缺少精确已读、可靠发送确认与离线撤回日志，超时请先核对记录再重发。升级网关即可自动启用完整协议，无需切换界面。

## 协议与本地数据

- WS 的 `ready.chatV2=true` 表示支持新协议。普通消息附带 `clientMessageId`，按发送者与该编号去重，重复请求返回原 `chat_ack`。局域网同步继续使用原有的 `install_id` 与 `client_msg_id`。
- `GET /api/chat/conversations` 返回每个有记录房间的末条消息、未读数、群提及、`maxId`、`recallCursor` 和 `nextCursor`。下一页传 `snapshot=maxId` 和 `cursor=nextCursor`。连续补拉 `/api/sync/pull` 和 `/api/chat/recalls` 时，各自的进度与整页数据一起提交。
- `GET /api/history` 支持 `before_ts + before`、`after_ts + after`、`around=消息号`，以及 `around=-1` 定位首条未读。`POST /api/read` 可选传 `lastVisibleMessageId`，按发送时间与编号单调更新。旧客户端可继续只传房间名。
- Android 使用每个账号独立的私有 SQLite 数据库。启动时将各会话缓存整理到最近 600 条，较早记录可在线翻页。草稿、免打扰和待发任务留在本机。退出登录关闭连接，清理该账号通知。清除应用数据会删除本机未发送内容。
- 应用进程和连接仍在运行时可以显示系统通知。进程被终止后，重新打开应用时补拉。当前未接入厂商推送或 FCM。红包、转赠、兑换、抽卡均不进入自动重发队列，超时应核对相应记录。

## 验证

在 `SteamEYA-Unified/` 下分别运行下列命令。Android 使用 JDK 21、Gradle 9.9.4 与 Android SDK 37。服务端测试都在隔离的临时目录中运行。

```sh
(cd client/SteamEyaAndroid && gradle :app:testDebugUnitTest :app:assembleDebug)
(cd server && python -m pip install -r requirements.txt httpx && python -m unittest discover -s tests -v)
(cd server-go && go test ./... && go vet ./...)
```

发版复核包括两端同时发送相同内容、确认丢失后的重试、跨设备撤回和已读、161 条混合时间戳记录翻页、后台与遮挡时的已读行为、切换账号及小屏布局。上线前建议在实际设备上再核对系统相机、系统相册、通知权限、锁屏、电池优化与视频解码。
