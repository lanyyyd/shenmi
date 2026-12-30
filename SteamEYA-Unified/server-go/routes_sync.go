package main

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
)

// An offline draft keeps its original audience. An unresolved private addressee
// is a pending delivery, never an instruction to send to the group.
func syncRecipient(room, name string) (any, string) {
	room, name = strings.TrimSpace(room), strings.TrimSpace(name)
	if name == "" && (room == "" || room == "group") {
		return nil, ""
	}
	if name == "" {
		return nil, "私聊缺少收件人，请确认用户名"
	}
	if room == "group" {
		return nil, "群聊标记与私聊收件人不一致，请确认会话"
	}
	var id int64
	err := db.QueryRow("SELECT id FROM users WHERE username=?", name).Scan(&id)
	if err == nil {
		return id, ""
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, "暂时无法查询收件人"
	}
	// One statement verifies uniqueness without a lookup/count race.
	var matches int
	err = db.QueryRow("SELECT COUNT(*), COALESCE(MIN(id),0) FROM (SELECT id FROM users WHERE nickname=? LIMIT 2)", name).Scan(&matches, &id)
	if err != nil {
		return nil, "暂时无法查询收件人"
	}
	if matches == 0 {
		return nil, "找不到私聊收件人，请确认用户名"
	}
	if matches != 1 {
		return nil, "私聊收件人昵称重名，请使用唯一用户名"
	}
	return id, ""
}

func registerSyncRoutes(a *App) {
	// 推送离线消息（幂等）
	a.mux.HandleFunc("POST /api/sync/push", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		installID := strings.TrimSpace(asStr(body["install_id"]))
		msgList, _ := body["messages"].([]any)
		if installID == "" {
			okJSON(w, map[string]any{"ok": false, "msg": "缺少 install_id"})
			return
		}
		accepted, skipped := int64(0), int64(0)
		pending := []map[string]string{}
		status := http.StatusConflict
		for _, mv := range msgList {
			m, ok := mv.(map[string]any)
			if !ok {
				skipped++
				continue
			}
			cid := strings.TrimSpace(asStr(m["client_msg_id"]))
			if cid == "" {
				skipped++
				continue
			}
			if queryMap("SELECT id FROM messages WHERE install_id=? AND client_msg_id=?", installID, cid) != nil {
				skipped++
				continue
			}
			// 归属账号：优先 from_username，再按昵称匹配，否则用当前登录账号。
			sender := u
			if frm := strings.TrimSpace(asStr(m["from_username"])); frm != "" {
				row := queryMap("SELECT * FROM users WHERE username = ?", frm)
				if row == nil {
					row = queryMap("SELECT * FROM users WHERE COALESCE(NULLIF(nickname, ''), username) = ? ORDER BY id LIMIT 1", frm)
				}
				if row != nil && asInt(row["id"]) != asInt(u["id"]) {
					sender = row
				}
			}
			toID, why := syncRecipient(asStr(m["room"]), asStr(m["to_username"]))
			if why != "" {
				pending = append(pending, map[string]string{"client_msg_id": cid, "reason": why})
				continue
			}
			msgType := asStr(m["type"])
			switch msgType {
			case "text", "image", "file", "video", "sticker":
			default:
				msgType = "text"
			}
			file, _ := m["file"].(map[string]any)
			content := truncateRunes(asStr(m["content"]), 4000)
			mentions := ""
			if toID == nil {
				mentions = chatNormMentions(m["mentions"])
			}
			createdAt := asInt(m["created_at"])
			if createdAt == 0 {
				createdAt = nowMs()
			}
			var fileURL, fileName, fileSize any
			if file != nil {
				if v := chatFileGet(file, "url"); v != nil {
					fileURL = asStr(v)
				}
				if v := chatFileGet(file, "name"); v != nil {
					fileName = asStr(v)
				}
				if v := chatFileGet(file, "size"); v != nil {
					fileSize = asInt(v)
				}
			}
			roomFinal := "group"
			if toID != nil {
				roomFinal = chatPMRoom(asInt(sender["id"]), asInt(toID))
			}
			_, insertErr := db.Exec(`INSERT INTO messages (room, from_id, to_id, type, content, file_path, file_name, file_size,
				mentions, created_at, install_id, client_msg_id, synced) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,1)`,
				roomFinal, asInt(sender["id"]), toID, msgType, content, fileURL, fileName, fileSize,
				mentions, createdAt, installID, cid)
			if insertErr != nil {
				// A concurrent retry may already have committed this local id.
				if queryMap("SELECT id FROM messages WHERE install_id=? AND client_msg_id=?", installID, cid) != nil {
					skipped++
					continue
				}
				status = http.StatusServiceUnavailable
				pending = append(pending, map[string]string{"client_msg_id": cid, "reason": "消息未写入，请稍后重试"})
				continue
			}
			accepted++
		}
		if len(pending) > 0 {
			writeJSON(w, status, map[string]any{"ok": false, "accepted": accepted, "skipped": skipped, "pending": pending, "msg": "部分离线消息未同步，请保留待发送记录并按提示重试"})
			return
		}
		okJSON(w, map[string]any{"ok": true, "accepted": accepted, "skipped": skipped})
	})

	// 拉取增量消息
	a.mux.HandleFunc("GET /api/sync/pull", func(w http.ResponseWriter, r *http.Request) {
		u := a.resolveUser(r)
		if u == nil {
			okJSON(w, map[string]any{"ok": false, "msg": "未登录"})
			return
		}
		since := parseIntSafe(r.URL.Query().Get("since"))
		limit := parseIntSafe(r.URL.Query().Get("limit"))
		if r.URL.Query().Get("limit") == "" {
			limit = 200
		}
		if limit > 500 {
			limit = 500
		}
		uid := asInt(u["id"])
		rows := queryMaps(chatSelect+`WHERE m.id > ? AND (m.room='group' OR m.from_id=? OR m.to_id=?)
			ORDER BY m.id ASC LIMIT ?`, since, uid, uid, limit)
		msgs := make([]map[string]any, 0, len(rows))
		maxID := since
		for _, row := range rows {
			msgs = append(msgs, chatShapeMsg(a, row, u))
		}
		if len(rows) > 0 {
			maxID = asInt(rows[len(rows)-1]["id"])
		}
		okJSON(w, map[string]any{"ok": true, "messages": msgs, "maxId": maxID})
	})

	// 本机待同步消息
	a.mux.HandleFunc("GET /api/sync/pending", func(w http.ResponseWriter, r *http.Request) {
		installID := r.URL.Query().Get("install_id")
		var rows []map[string]any
		var syncedCount int64
		if a.cfg.LANMode {
			rows = queryMaps(`SELECT m.*, COALESCE(NULLIF(w.nickname,''), w.username) AS from_name,
				COALESCE(w.avatar,'') AS from_avatar
				FROM messages m JOIN users w ON w.id = m.from_id
				WHERE m.synced = 0 ORDER BY m.created_at ASC`)
			if c := queryMap("SELECT COUNT(*) AS c FROM messages WHERE synced = 1"); c != nil {
				syncedCount = asInt(c["c"])
			}
		} else {
			if installID == "" {
				okJSON(w, map[string]any{"ok": false, "msg": "缺少 install_id"})
				return
			}
			rows = queryMaps(`SELECT m.*, COALESCE(NULLIF(w.nickname,''), w.username) AS from_name,
				COALESCE(w.avatar,'') AS from_avatar
				FROM messages m JOIN users w ON w.id = m.from_id
				WHERE m.install_id = ? AND m.synced = 0 ORDER BY m.created_at ASC`, installID)
			if c := queryMap("SELECT COUNT(*) AS c FROM messages WHERE install_id = ? AND synced = 1", installID); c != nil {
				syncedCount = asInt(c["c"])
			}
		}
		out := []map[string]any{}
		for _, row := range rows {
			toUsername := ""
			if asInt(row["to_id"]) != 0 {
				if tu := queryMap("SELECT COALESCE(NULLIF(nickname, ''), username) AS name FROM users WHERE id = ?", asInt(row["to_id"])); tu != nil {
					toUsername = asStr(tu["name"])
				}
			}
			var file any
			if asStr(row["file_path"]) != "" {
				file = map[string]any{
					"url": row["file_path"], "name": row["file_name"], "size": row["file_size"],
				}
			}
			out = append(out, map[string]any{
				"client_msg_id": asStr(row["client_msg_id"]),
				"room":          asStr(row["room"]),
				"to_username":   toUsername,
				"from_username": asStr(row["from_name"]),
				"type":          asStr(row["type"]),
				"content":       asStr(row["content"]),
				"mentions":      chatParseMentions(asStr(row["mentions"])),
				"file":          file,
				"created_at":    asInt(row["created_at"]),
			})
		}
		okJSON(w, map[string]any{"ok": true, "messages": out, "count": len(out), "synced_count": syncedCount})
	})

	// 标记本机消息已同步
	a.mux.HandleFunc("POST /api/sync/mark_synced", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = readJSON(r, &body)
		installID := asStr(body["install_id"])
		ids, _ := body["client_msg_ids"].([]any)
		if len(ids) == 0 || (installID == "" && !a.cfg.LANMode) {
			okJSON(w, map[string]any{"ok": false, "msg": "缺少参数"})
			return
		}
		marked := int64(0)
		for _, v := range ids {
			cid := asStr(v)
			if a.cfg.LANMode {
				marked += execUpdate("UPDATE messages SET synced = 1 WHERE client_msg_id = ?", cid)
			} else {
				marked += execUpdate("UPDATE messages SET synced = 1 WHERE install_id = ? AND client_msg_id = ?", installID, cid)
			}
		}
		okJSON(w, map[string]any{"ok": true, "marked": marked})
	})
}
