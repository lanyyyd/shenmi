# 新消息悬浮按钮计数修复（2026-12-28）

## 问题

- `unreadViewStats()` 原来用 `x = max(未读数, DOM 未读数) - 当前视口可见未读数`。
  - 往下滑：可见条数变少，x 又涨回去。
  - 视口边界一条消息 1px 进出视口：26 / 27 疯狂跳。
  - `loadMore()` 插入上一批历史消息后 `total` 变多：又出现上一批消息的「N条新消息」。
  - 到该批第一条未读时只把 `visibleLastMessage()` 标已读，服务端未读只少一部分，下一条又变成第一条。

## 改法

`web/js/app.js` 的 `unreadViewStats / unreadPending / scroll / loadHistory / applyUnreadSnapshot` 一段：

- 进房时快照这一批未读数 `unreadBatchTotal`（取 `/api/unread` 的 `unread[room]`）和已读游标。
- 新增 `unreadBatchSeen`（Set）：只有**向上滚**时，把新进入视口且还没看过的未读消息 id 加入集合，数字减 1，同一条只加一次。
- 往下滑不动 `unreadBatchSeen`，数字不变，不涨回。
- 向上滑到这一批第一条未读时：`unreadBatchCleared = true`，按钮消失，用这批最后一条消息调 `/api/read` 一次性标已读。
- `unreadBatchNodes()` 用 `ownReadByRoom` 的已读游标 + `unreadBatchTotal` 封顶，`loadMore()` 载入的更早历史消息不参与。
- 不再使用 `Math.max(未读数, DOM 未读数)`（进入房间时 `loadReadState` 异步没回来，DOM 会把上一批算进来）。
- 新增 `unreadBatchVisible` 记录上一次视口可见 id，只有“新进入视口”的消息才扣数（避免一次滚动把已可见的一批全扣掉）。
- 新消息到达/未读快照变化：`unreadLoaded` 标记；未读快照未到前 `unreadPending()` 挂起自动已读。
- 已经贴在底部看着当前房间时，新消息直接算已看：不涨未读、不冒红点、不弹「1条新消息」，并直接 `markRead`；只有滚动到上面（不在底部）才累计未读。
- 这一批第一条未读已经在屏幕里（例如只有 1 条未读、刚进房就能看到）时自动整批清空并标已读，不会再一直挂「1条新消息」。

## 效果

- 底部 `27条新消息` → 往上滑 `26 → 25 → ...` 稳定递减，不再 26/27 跳。
- 往下滑：数字保持，不涨回。
- 滑到该批第一条未读：按钮滑出消失，不再出现上一批的按钮。
- 点击按钮：定位第一条未读并消失。
- `web/index.html` 的 `app.js?v=52` → `v=53` 刷缓存。

## 改动文件

- `web/js/app.js`
- `web/index.html`
