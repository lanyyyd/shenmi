package main

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

var wsUpgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 1024,
	CheckOrigin:     func(r *http.Request) bool { return true },
}

var chatKeyRE = regexp.MustCompile(`^[A-Za-z0-9_-]{1,80}$`)

// wsResolve 鉴权：cookie token / query token 会话，或 query jwt（统一账号）。
func wsResolve(a *App, r *http.Request) (User, string) {
	token := ""
	if c, err := r.Cookie("token"); err == nil {
		token = c.Value
	}
	if token == "" {
		token = r.URL.Query().Get("token")
	}
	deviceID := r.URL.Query().Get("deviceId")
	if token != "" {
		sess := queryMap("SELECT * FROM sessions WHERE token = ?", token)
		if sess != nil {
			if u := a.loadUser(asInt(sess["user_id"])); u != nil && asBool(u["is_active"]) {
				return u, asStr(sess["device_id"])
			}
		}
	}
	if jwt := r.URL.Query().Get("jwt"); jwt != "" {
		if p := decodeAccessToken(jwt); p != nil {
			if uid := parseIntSafe(p.Sub); uid > 0 {
				if u := a.loadUser(uid); u != nil && asBool(u["is_active"]) &&
					asInt(u["token_version"]) == p.Ver {
					if deviceID == "" {
						deviceID = "client"
					}
					return u, deviceID
				}
			}
		}
	}
	return nil, ""
}

func registerWSRoutes(a *App) {
	a.mux.HandleFunc("GET /ws", func(w http.ResponseWriter, r *http.Request) {
		conn, err := wsUpgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		user, deviceID := wsResolve(a, r)
		if user == nil {
			_ = conn.WriteControl(websocket.CloseMessage,
				websocket.FormatCloseMessage(4001, "unauthorized"), time.Now().Add(time.Second))
			_ = conn.Close()
			return
		}

		connID := randomHex(16)
		nickname := asStr(user["nickname"])
		if nickname == "" {
			nickname = asStr(user["username"])
		}
		if deviceID == "" {
			deviceID = "web"
		}
		client := &wsClient{
			conn: conn, connID: connID, userID: asInt(user["id"]),
			username: asStr(user["username"]), nickname: nickname, deviceID: deviceID,
		}
		// Queue new live broadcasts behind ready + authorized cumulative snapshots.
		// Only this client's writer is paused, not the hub or other connections.
		client.mu.Lock()
		a.hub.add(client)
		client.sendLocked(map[string]any{
			"type": "ready", "chatV2": true, "userId": asInt(user["id"]), "username": asStr(user["username"]),
			"nickname": asStr(user["nickname"]), "avatar": asStr(user["avatar"]),
			"displayName": displayNameOf(user), "connId": connID,
		})
		for _, m := range a.liveAI.snapshots(client.userID) {
			client.sendLocked(m)
		}
		client.mu.Unlock()
		a.hub.broadcastOnline()

		defer func() {
			a.hub.remove(connID)
			_ = conn.Close()
			a.hub.broadcastOnline()
		}()

		for {
			_, raw, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var m map[string]any
			if json.Unmarshal(raw, &m) != nil {
				continue
			}

			switch asStr(m["type"]) {
			case "ping":
				execUpdate("UPDATE online SET last_seen = ? WHERE conn_id = ?", nowMs(), connID)
				client.send(map[string]any{"type": "pong"})
				continue

			case "panic":
				// 「保队友」：广播给所有连接（含发起者），服务端不落库。
				a.hub.broadcastAll(map[string]any{
					"type": "panic", "userId": asInt(user["id"]), "username": asStr(user["username"]),
					"displayName": displayNameOf(user), "at": nowMs(),
				}, "")
				continue

			case "mode":
				mode := "offline"
				if strings.EqualFold(asStr(m["mode"]), "online") {
					mode = "online"
				}
				a.hub.broadcastAll(map[string]any{
					"type": "mode", "mode": mode, "userId": asInt(user["id"]),
					"username": asStr(user["username"]), "displayName": displayNameOf(user), "at": nowMs(),
				}, "")
				continue

			case "recall":
				rid := asInt(m["id"])
				var row map[string]any
				if rid > 0 {
					row = chatGetMsg(rid)
				}
				if row == nil || asInt(row["from_id"]) != asInt(user["id"]) || asBool(row["recalled"]) {
					continue
				}
				if nowMs()-asInt(row["created_at"]) > 120000 {
					client.send(map[string]any{"type": "recall_fail", "id": rid, "reason": "只能撤回 2 分钟内的消息"})
					continue
				}
				if execUpdate("UPDATE messages SET recalled = 1, recalled_at = ? WHERE id = ? AND recalled=0", nowMs(), rid) == 0 {
					continue
				}
				if asStr(row["type"]) == "eat_invite" {
					var to *int64
					if n := asInt(row["to_id"]); n > 0 {
						to = &n
					}
					inviteInvalidate(a, rid, asStr(row["room"]), asInt(row["from_id"]), to)
				}
				rc := map[string]any{
					"type": "recall", "id": rid, "room": asStr(row["room"]),
					"toId": chatNullableInt(row["to_id"]), "fromId": asInt(row["from_id"]),
				}
				if asStr(row["room"]) == "group" {
					a.hub.broadcastAll(rc, "")
				} else {
					a.hub.sendUser(asInt(row["from_id"]), rc)
					if row["to_id"] != nil {
						a.hub.sendUser(asInt(row["to_id"]), rc)
					}
				}
				continue

			case "chat":
				// 继续处理
			default:
				continue
			}

			// ---- chat ----
			me := queryMap("SELECT * FROM users WHERE id = ?", asInt(user["id"]))
			if me == nil {
				me = user
			}
			key := asStr(m["clientMessageId"])
			reject := func(reason string) {
				if key != "" {
					client.send(map[string]any{"type": "chat_error", "clientMessageId": key, "reason": reason})
				}
			}
			confirm := func(msg map[string]any) {
				client.send(map[string]any{"type": "chat_ack", "clientMessageId": key, "id": msg["id"], "createdAt": msg["createdAt"], "message": msg})
			}
			existing := func() bool {
				if key == "" {
					return false
				}
				saved := queryMap(chatSelect+"WHERE m.from_id=? AND m.send_key=?", me["id"], key)
				if saved == nil {
					return false
				}
				confirm(chatShapeMsg(a, saved, user))
				return true
			}
			if key != "" && !chatKeyRE.MatchString(key) {
				reject("无效的消息编号")
				continue
			}
			if existing() {
				continue
			}
			msgType := asStr(m["msgType"])
			switch msgType {
			case "text", "image", "file", "video":
			default:
				msgType = "text"
			}
			content := truncateRunes(asStr(m["content"]), 4000)
			var file map[string]any
			if f, ok := m["file"].(map[string]any); ok {
				file = f
			}

			if asStr(m["msgType"]) == "sticker" {
				s := queryMap("SELECT * FROM stickers WHERE id = ?", asInt(m["stickerId"]))
				if s == nil || !asBool(s["active"]) {
					reject("表情已下架")
					continue
				}
				msgType = "sticker"
				content = ""
				file = map[string]any{
					"url": asStr(s["file_path"]), "name": asStr(s["file_name"]), "size": asInt(s["file_size"]),
				}

			}

			if msgType == "text" && strings.TrimSpace(content) == "" {
				reject("不能发送空消息")
				continue
			}
			if msgType != "text" && file == nil {
				reject("缺少附件")
				continue
			}

			var toID *int64
			if toVal, ok := m["to"]; ok && toVal != nil {
				n := asInt(toVal)
				if n > 0 {
					if t := queryMap("SELECT * FROM users WHERE id = ?", n); t != nil {
						tid := asInt(t["id"])
						toID = &tid
					} else {
						reject("联系人不存在")
						continue
					}
				}
			}

			mentions := ""
			if toID == nil {
				mentions = chatNormMentions(m["mentions"])
			}
			payload := chatInsertWithKey(a, asInt(me["id"]), msgType, content, file, toID, mentions, 0, key)
			if payload == nil {
				if !existing() {
					reject("发送失败")
				}
				continue
			}
			if msgType == "sticker" {
				execUpdate("UPDATE stickers SET send_count = send_count + 1 WHERE id = ?", asInt(m["stickerId"]))
			}
			chatBroadcastChat(a, payload)
			if key != "" {
				confirm(payload)
			}
			// 私聊发给小火人 / 群里 @ 小火人 → 异步流式回复
			aiMaybeReply(a, asInt(me["id"]), toID, asStr(payload["room"]), mentions, payload)

			if toID == nil {
				grantExpQuiet(asInt(me["id"]), "group_msg", "", "群聊发言")
			} else {
				grantExpQuiet(asInt(me["id"]), "pm_msg", "", "私聊发言")
			}
		}
	})
}
