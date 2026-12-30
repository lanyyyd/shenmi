package main

import "net/http"

const chatSelect = `SELECT m.*,COALESCE(NULLIF(u.nickname,''),u.username,'已注销用户') AS from_name,
 COALESCE(u.avatar,'') AS from_avatar, COALESCE(e.exp,0) AS from_exp FROM messages m
 LEFT JOIN users u ON u.id=m.from_id LEFT JOIN user_exp e ON e.user_id=m.from_id `

func chatInRoom(uid int64, room string) bool {
	if room == "group" {
		return true
	}
	m := chatPMRe.FindStringSubmatch(room)
	return m != nil && (parseIntSafe(m[1]) == uid || parseIntSafe(m[2]) == uid)
}

func registerConversationRoutes(a *App) {
	a.mux.HandleFunc("GET /api/chat/conversations", func(w http.ResponseWriter, r *http.Request) {
		u := a.resolveUser(r)
		if u == nil {
			chatErr(w, "请先登录", 401)
			return
		}
		uid := asInt(u["id"])
		q := r.URL.Query()
		cursor := max(int64(0), parseIntSafe(q.Get("cursor")))
		limit := parseIntSafe(q.Get("limit"))
		if limit == 0 {
			limit = 50
		}
		limit = max(int64(1), min(int64(200), limit))
		bounds := queryMap(`SELECT COALESCE(MAX(id),0) AS mid,
            (SELECT COALESCE(MAX(seq),0) FROM chat_recalls) AS seq FROM messages`)
		high := asInt(bounds["mid"])
		if n := parseIntSafe(q.Get("snapshot")); n > 0 {
			high = min(high, n)
		}
		rows := queryMaps(`WITH rooms(room) AS (SELECT 'group' UNION SELECT room FROM messages WHERE from_id=? AND id<=?
            UNION SELECT room FROM messages WHERE to_id=? AND id<=?) `+chatSelect+
			`JOIN rooms ON m.id=(SELECT z.id FROM messages z WHERE z.room=rooms.room AND z.id<=?
             ORDER BY z.created_at DESC,z.id DESC LIMIT 1)
             ORDER BY m.created_at DESC,m.id DESC LIMIT ? OFFSET ?`, uid, high, uid, high, high, limit+1, cursor)
		var next int64
		if int64(len(rows)) > limit {
			next = cursor + limit
			rows = rows[:limit]
		}
		msgs := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			if chatInRoom(uid, asStr(row["room"])) {
				msgs = append(msgs, chatShapeMsgView(a, row, u, false))
			}
		}
		chatOKJSON(w, map[string]any{"messages": msgs, "maxId": high, "recallCursor": asInt(bounds["seq"]),
			"nextCursor": next, "unread": chatUnreadFor(uid), "mentionGroup": chatMentionFor(uid)})
	})
	a.mux.HandleFunc("GET /api/chat/recalls", func(w http.ResponseWriter, r *http.Request) {
		u := a.resolveUser(r)
		if u == nil {
			chatErr(w, "请先登录", 401)
			return
		}
		q := r.URL.Query()
		since := parseIntSafe(q.Get("since"))
		limit := parseIntSafe(q.Get("limit"))
		if limit == 0 {
			limit = 200
		}
		limit = max(int64(1), min(int64(500), limit))
		rows := queryMaps(`SELECT c.seq,m.id FROM chat_recalls c JOIN messages m ON m.id=c.message_id
          WHERE c.seq>? AND (m.room='group' OR m.from_id=? OR m.to_id=?) ORDER BY c.seq LIMIT ?`, since, u["id"], u["id"], limit)
		ids := make([]int64, 0, len(rows))
		for _, row := range rows {
			ids = append(ids, asInt(row["id"]))
			since = asInt(row["seq"])
		}
		chatOKJSON(w, map[string]any{"ids": ids, "cursor": since, "hasMore": int64(len(rows)) == limit})
	})
}

// around=-1 定位第一条未读。向两边翻页都使用 (created_at,id)，支持离线补传。
func chatHistoryWindow(a *App, w http.ResponseWriter, r *http.Request, u User, room string, limit int64) bool {
	q := r.URL.Query()
	// 重连补收使用落库 ID 而非发送时间：离线补传的旧时间消息也不会遗漏。
	if q.Has("after_id") {
		if !chatInRoom(asInt(u["id"]), room) {
			chatErr(w, "无权查看该会话", 403)
			return true
		}
		cursor := max(int64(0), parseIntSafe(q.Get("after_id")))
		rows := queryMaps(chatSelect+"WHERE m.room=? AND m.id>? ORDER BY m.id LIMIT ?", room, cursor, limit+1)
		more := int64(len(rows)) > limit
		if more {
			rows = rows[:limit]
		}
		msgs := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			msgs = append(msgs, chatShapeMsg(a, row, u))
			cursor = asInt(row["id"])
		}
		chatOKJSON(w, map[string]any{"messages": msgs, "nextAfterId": cursor, "hasNewer": more})
		return true
	}
	around, afterTS := parseIntSafe(q.Get("around")), parseIntSafe(q.Get("after_ts"))
	if around == 0 && afterTS == 0 {
		return false
	}
	if !chatInRoom(asInt(u["id"]), room) {
		chatErr(w, "无权查看该会话", 403)
		return true
	}
	msgs := make([]map[string]any, 0, limit)
	var anchor int64
	var more bool
	if around != 0 {
		var target map[string]any
		if around == -1 {
			target = queryMap(`SELECT m.created_at,m.id FROM messages m LEFT JOIN read_state r ON r.user_id=? AND r.room=m.room
             WHERE m.room=? AND m.recalled=0 AND m.from_id<>? AND (m.created_at,m.id)>(COALESCE(r.last_read_at,0),COALESCE(r.last_read_id,0))
             ORDER BY m.created_at,m.id LIMIT 1`, u["id"], room, u["id"])
		} else {
			target = queryMap("SELECT created_at,id FROM messages WHERE room=? AND id=?", room, around)
		}
		if target == nil {
			chatErr(w, "未找到该消息", 404)
			return true
		}
		anchor = asInt(target["id"])
		left := queryMaps(chatSelect+`WHERE m.room=? AND (m.created_at,m.id)<(?,?) ORDER BY m.created_at DESC,m.id DESC LIMIT ?`, room, target["created_at"], anchor, limit/2)
		for i := len(left) - 1; i >= 0; i-- {
			msgs = append(msgs, chatShapeMsg(a, left[i], u))
		}
		more = int64(len(left)) == limit/2
		afterTS = asInt(target["created_at"])
	}
	after := parseIntSafe(q.Get("after"))
	if anchor > 0 {
		after = anchor - 1
	}
	right := queryMaps(chatSelect+`WHERE m.room=? AND (m.created_at,m.id)>(?,?) ORDER BY m.created_at,m.id LIMIT ?`, room, afterTS, after, limit-int64(len(msgs)))
	for _, row := range right {
		msgs = append(msgs, chatShapeMsg(a, row, u))
	}
	chatOKJSON(w, map[string]any{"messages": msgs, "anchorId": anchor, "hasMore": more, "hasNewer": int64(len(msgs)) == limit})
	return true
}
