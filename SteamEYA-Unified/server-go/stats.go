package main

import (
	"net/http"
	"time"
)

// registerStatsRoutes 提供后台首页「今日运行状态」所需的聚合数据。
func registerStatsRoutes(a *App) {
	a.mux.HandleFunc("GET /api/admin/dashboard", func(w http.ResponseWriter, r *http.Request) {
		admin, ok := a.requireAdmin(w, r)
		if !ok {
			return
		}
		dayStart := bjDayStartMs()
		count := func(q string, args ...any) int64 {
			m := queryMap(q, args...)
			if m == nil {
				return 0
			}
			for _, v := range m {
				return asInt(v)
			}
			return 0
		}

		online := a.hub.onlineSnapshot()

		today := map[string]any{
			"messages":        count("SELECT COUNT(1) FROM messages WHERE created_at >= ?", dayStart),
			"groupMessages":   count("SELECT COUNT(1) FROM messages WHERE created_at >= ? AND room = 'group'", dayStart),
			"privateMessages": count("SELECT COUNT(1) FROM messages WHERE created_at >= ? AND room <> 'group'", dayStart),
			// cloud_login_logs.login_at 存的是秒，其余表是毫秒
			"cloudLogins":  count("SELECT COUNT(1) FROM cloud_login_logs WHERE login_at >= ?", dayStart/1000),
			"newUsers":     count("SELECT COUNT(1) FROM users WHERE created_at >= ?", dayStart),
			"activeUsers":  count("SELECT COUNT(DISTINCT from_id) FROM messages WHERE created_at >= ?", dayStart),
			"saveUploads":  count("SELECT COUNT(1) FROM cloud_saves WHERE created_at >= ?", dayStart),
			"redPackets":   count("SELECT COUNT(1) FROM red_packets WHERE created_at >= ?", dayStart),
			"pointsIssued": count("SELECT COALESCE(SUM(delta),0) FROM point_logs WHERE created_at >= ? AND delta > 0", dayStart),
			"pointsSpent":  count("SELECT COALESCE(SUM(-delta),0) FROM point_logs WHERE created_at >= ? AND delta < 0", dayStart),
		}

		total := map[string]any{
			"users":         count("SELECT COUNT(1) FROM users WHERE is_ai = 0"),
			"messages":      count("SELECT COUNT(1) FROM messages"),
			"onlineUsers":   online["onlineUsers"],
			"onlineDevices": online["onlineDevices"],
			"cloudCookies":  count("SELECT COUNT(1) FROM cloud_cookies"),
			"cloudFiles":    count("SELECT COUNT(1) FROM group_files"),
			"saves":         count("SELECT COUNT(1) FROM cloud_saves"),
			"pointsBalance": count("SELECT COALESCE(SUM(balance),0) FROM point_accounts"),
		}

		// 最近 7 天趋势（北京时间自然日）
		labels := make([]string, 0, 7)
		msgSeries := make([]int64, 0, 7)
		loginSeries := make([]int64, 0, 7)
		userSeries := make([]int64, 0, 7)
		saveSeries := make([]int64, 0, 7)
		now := bjNow()
		for i := 6; i >= 0; i-- {
			start := time.Date(now.Year(), now.Month(), now.Day()-i, 0, 0, 0, 0, bjLoc)
			end := start.Add(24 * time.Hour)
			s, e := start.UnixMilli(), end.UnixMilli()
			labels = append(labels, start.Format("01-02"))
			msgSeries = append(msgSeries, count("SELECT COUNT(1) FROM messages WHERE created_at >= ? AND created_at < ?", s, e))
			loginSeries = append(loginSeries, count("SELECT COUNT(1) FROM cloud_login_logs WHERE login_at >= ? AND login_at < ?", s/1000, e/1000))
			userSeries = append(userSeries, count("SELECT COUNT(1) FROM users WHERE created_at >= ? AND created_at < ?", s, e))
			saveSeries = append(saveSeries, count("SELECT COUNT(1) FROM cloud_saves WHERE created_at >= ? AND created_at < ?", s, e))
		}

		typeDist := []map[string]any{}
		for _, row := range queryMaps("SELECT type, COUNT(1) AS c FROM messages WHERE created_at >= ? GROUP BY type ORDER BY c DESC", dayStart) {
			name := asStr(row["type"])
			switch name {
			case "text":
				name = "文字"
			case "image":
				name = "图片"
			case "file":
				name = "文件"
			case "video":
				name = "视频"
			case "sticker":
				name = "表情"
			case "eat_invite":
				name = "同行邀请"
			}
			typeDist = append(typeDist, map[string]any{"name": name, "value": asInt(row["c"])})
		}

		recent := []map[string]any{}
		for _, row := range queryMaps(`SELECT m.id, m.room, m.type, m.content, m.created_at,
				u.username, u.nickname, u.avatar
			FROM messages m LEFT JOIN users u ON u.id = m.from_id
			WHERE m.type <> 'eat_invite' OR (m.recalled=0 AND (m.room='group' OR m.from_id=? OR m.to_id=?))
                ORDER BY m.id DESC LIMIT 8`, admin["id"], admin["id"]) {
			recent = append(recent, map[string]any{
				"id":        asInt(row["id"]),
				"room":      asStr(row["room"]),
				"type":      asStr(row["type"]),
				"content":   truncateRunes(asStr(row["content"]), 80),
				"createdAt": asInt(row["created_at"]),
				"username":  asStr(row["username"]),
				"nickname":  asStr(row["nickname"]),
				"avatar":    asStr(row["avatar"]),
			})
		}

		recentLogins := []map[string]any{}
		for _, row := range queryMaps(`SELECT l.id, l.game, l.login_at, l.client_ip, u.username, u.nickname
			FROM cloud_login_logs l LEFT JOIN users u ON u.id = l.user_id
			ORDER BY l.id DESC LIMIT 6`) {
			recentLogins = append(recentLogins, map[string]any{
				"id":       asInt(row["id"]),
				"game":     asStr(row["game"]),
				"at":       asInt(row["login_at"]) * 1000,
				"ip":       asStr(row["client_ip"]),
				"username": asStr(row["username"]),
				"nickname": asStr(row["nickname"]),
			})
		}

		topUsers := []map[string]any{}
		for _, row := range queryMaps(`SELECT m.from_id AS uid, COUNT(1) AS c, u.username, u.nickname, u.avatar
			FROM messages m LEFT JOIN users u ON u.id = m.from_id
			WHERE m.created_at >= ?
			GROUP BY m.from_id ORDER BY c DESC LIMIT 5`, dayStart) {
			topUsers = append(topUsers, map[string]any{
				"id":       asInt(row["uid"]),
				"username": asStr(row["username"]),
				"nickname": asStr(row["nickname"]),
				"avatar":   asStr(row["avatar"]),
				"messages": asInt(row["c"]),
			})
		}

		okJSON(w, map[string]any{
			"ok":          true,
			"generatedAt": nowMs(),
			"uptimeSec":   int64(time.Since(a.start).Seconds()),
			"today":       today,
			"total":       total,
			"trend": map[string]any{
				"labels":      labels,
				"messages":    msgSeries,
				"cloudLogins": loginSeries,
				"newUsers":    userSeries,
				"saveUploads": saveSeries,
			},
			"messageTypes":   typeDist,
			"recentMessages": recent,
			"recentLogins":   recentLogins,
			"topUsers":       topUsers,
			"onlineUsers":    online["users"],
		})
	})
}
