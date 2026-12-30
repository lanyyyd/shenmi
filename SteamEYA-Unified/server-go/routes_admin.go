package main

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var adminPMRe = regexp.MustCompile(`^pm:(\d+):(\d+)$`)

// New web requests always specify a cap. Retain the legacy omitted-field default
// on creation; an omitted field on edit must not silently widen an existing cap.
func adminInviteCap(body map[string]any, fallback int64) (int64, bool) {
	v, present := body["maxUses"]
	if !present {
		return fallback, true
	}
	switch n := v.(type) {
	case float64:
		if n >= 0 && n <= 100000 && n == float64(int64(n)) {
			return int64(n), true
		}
	case string:
		i, err := strconv.ParseInt(strings.TrimSpace(n), 10, 64)
		if err == nil && i >= 0 && i <= 100000 {
			return i, true
		}
	}
	return 0, false
}

const adminInviteAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

// ---------- 小工具 ----------

func adminBool(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		s := strings.ToLower(strings.TrimSpace(x))
		return s == "1" || s == "true" || s == "yes" || s == "on"
	}
	return asInt(v) != 0
}

func adminStrSlice(v any) []string {
	out := []string{}
	switch x := v.(type) {
	case []any:
		for _, it := range x {
			out = append(out, asStr(it))
		}
	case []string:
		out = append(out, x...)
	case string:
		if x != "" {
			out = append(out, x)
		}
	}
	return out
}

func adminJSONMap(raw string) map[string]any {
	if strings.TrimSpace(raw) == "" {
		return map[string]any{}
	}
	var v any
	if json.Unmarshal([]byte(raw), &v) != nil {
		return map[string]any{}
	}
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{}
}

func adminJSONString(v any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return ""
	}
	return strings.TrimRight(buf.String(), "\n")
}

func adminRandomCode(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return strings.ToUpper(randomHex(n))[:n]
	}
	out := make([]byte, n)
	for i := range b {
		out[i] = adminInviteAlphabet[int(b[i])%len(adminInviteAlphabet)]
	}
	return string(out)
}

func adminAudit(admin User, action, detail string) {
	execSQL("INSERT INTO logs (user_id, username, action, detail, ip_address) VALUES (?,?,?,?,?)",
		asInt(admin["id"]), asStr(admin["username"]), action, detail, "")
}

func adminTargetUser(userID int64) User {
	return queryMap("SELECT * FROM users WHERE id = ?", userID)
}

// ---------- 用户管理 ----------

func adminListUsers(a *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		devices := map[int64]map[string]bool{}
		lastSeen := map[int64]int64{}
		onlineIPs := map[int64][]string{}

		for _, row := range queryMaps("SELECT user_id, device_id, ip, last_seen FROM online ORDER BY last_seen DESC") {
			uid := asInt(row["user_id"])
			if devices[uid] == nil {
				devices[uid] = map[string]bool{}
			}
			devices[uid][asStr(row["device_id"])] = true
			if ls := asInt(row["last_seen"]); ls > lastSeen[uid] {
				lastSeen[uid] = ls
			}
			if ip := asStr(row["ip"]); ip != "" {
				found := false
				for _, old := range onlineIPs[uid] {
					if old == ip {
						found = true
						break
					}
				}
				if !found {
					onlineIPs[uid] = append(onlineIPs[uid], ip)
				}
			}
		}

		lastIP := map[int64]struct {
			ts int64
			ip string
		}{}
		for _, row := range queryMaps("SELECT user_id, ip, last_seen FROM sessions") {
			uid := asInt(row["user_id"])
			ip := asStr(row["ip"])
			ts := asInt(row["last_seen"])
			if ip != "" {
				if cur, ok := lastIP[uid]; !ok || ts >= cur.ts {
					lastIP[uid] = struct {
						ts int64
						ip string
					}{ts, ip}
				}
			}
			if ts > lastSeen[uid] {
				lastSeen[uid] = ts
			}
		}

		pointsMap := map[int64]int64{}
		for _, row := range queryMaps("SELECT user_id, balance FROM point_accounts") {
			pointsMap[asInt(row["user_id"])] = asInt(row["balance"])
		}
		expMap := map[int64]int64{}
		for _, row := range queryMaps("SELECT user_id, exp FROM user_exp") {
			expMap[asInt(row["user_id"])] = asInt(row["exp"])
		}

		users := []map[string]any{}
		for _, u := range queryMaps("SELECT * FROM users ORDER BY created_at ASC") {
			uid := asInt(u["id"])
			exp := expMap[uid]
			ips := onlineIPs[uid]
			loginIP := strings.Join(ips, ", ")
			if loginIP == "" {
				loginIP = asStr(u["last_ip"])
			}
			if loginIP == "" {
				loginIP = lastIP[uid].ip
			}
			seen := lastSeen[uid]
			ll := asInt(u["last_login_at"])
			if ll > 0 && ll < 1_000_000_000_000 {
				ll *= 1000
			}
			if ll > seen {
				seen = ll
			}
			users = append(users, map[string]any{
				"id":            uid,
				"username":      asStr(u["username"]),
				"nickname":      asStr(u["nickname"]),
				"title":         asStr(u["title"]),
				"titleColor":    asStr(u["title_color"]),
				"online":        devices[uid] != nil,
				"deviceCount":   len(devices[uid]),
				"isAdmin":       asBool(u["is_admin"]),
				"banned":        !asBool(u["is_active"]),
				"createdAt":     asInt(u["created_at"]),
				"regIp":         asStr(u["reg_ip"]),
				"loginIp":       loginIP,
				"loginIpOnline": len(ips) > 0,
				"lastSeen":      seen,
				"points":        pointsMap[uid],
				"exp":           exp,
				"level":         levelOf(exp),
			})
		}

		msgTotal := int64(0)
		if m := queryMap("SELECT COUNT(*) AS c FROM messages"); m != nil {
			msgTotal = asInt(m["c"])
		}
		okJSON(w, map[string]any{"ok": true, "users": users, "total": len(users), "msgTotal": msgTotal})
	}
}

func registerAdminRoutes(a *App) {
	a.mux.HandleFunc("GET /api/admin/users", adminListUsers(a))

	a.mux.HandleFunc("POST /api/admin/ban", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		userID := asInt(body["userId"])
		banned := adminBool(body["banned"])
		u := adminTargetUser(userID)
		if u == nil {
			fail(w, 404, "用户不存在")
			return
		}
		if asBool(u["is_admin"]) {
			fail(w, 400, "不能封禁管理员账号")
			return
		}
		if banned {
			execUpdate("UPDATE users SET is_active = 0 WHERE id = ?", userID)
			execUpdate("DELETE FROM sessions WHERE user_id = ?", userID)
			a.hub.kickUser(userID)
		} else {
			execUpdate("UPDATE users SET is_active = 1 WHERE id = ?", userID)
		}
		okJSON(w, map[string]any{"ok": true, "banned": banned})
	})

	a.mux.HandleFunc("POST /api/admin/create-user", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		username := strings.TrimSpace(asStr(body["username"]))
		password := asStr(body["password"])
		email := truncateRunes(strings.TrimSpace(asStr(body["email"])), 120)
		isAdmin := int64(0)
		if adminBool(body["isAdmin"]) {
			isAdmin = 1
		}
		if !usernameRe.MatchString(username) {
			fail(w, 400, "用户名需 2-20 位（中文/字母/数字/下划线）")
			return
		}
		if len([]rune(password)) < 6 {
			fail(w, 400, "密码至少 6 位")
			return
		}
		if queryMap("SELECT id FROM users WHERE username = ?", username) != nil {
			fail(w, 409, "用户名已被占用")
			return
		}
		execSQL(`INSERT INTO users (username, password_hash, nickname, email, is_admin, is_active, created_at, reg_ip)
			VALUES (?,?,?,?,?,1,?,'admin')`,
			username, hashPassword(password), username, email, isAdmin, nowMs())
		okJSON(w, map[string]any{"ok": true})
	})

	a.mux.HandleFunc("POST /api/admin/reset-password", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		userID := asInt(body["userId"])
		password := asStr(body["password"])
		if len([]rune(password)) < 6 {
			fail(w, 400, "密码至少 6 位")
			return
		}
		if adminTargetUser(userID) == nil {
			fail(w, 404, "用户不存在")
			return
		}
		// 重置密码同样让 token_version +1，旧 JWT 立即作废
		execUpdate("UPDATE users SET password_hash = ?, token_version = COALESCE(token_version, 0) + 1 WHERE id = ?",
			hashPassword(password), userID)
		execUpdate("DELETE FROM sessions WHERE user_id = ?", userID)
		okJSON(w, map[string]any{"ok": true})
	})

	a.mux.HandleFunc("POST /api/admin/set-nickname", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		userID := asInt(body["userId"])
		nickname := truncateRunes(strings.TrimSpace(asStr(body["nickname"])), 20)
		if nickname == "" {
			fail(w, 400, "昵称不能为空")
			return
		}
		if adminTargetUser(userID) == nil {
			fail(w, 404, "用户不存在")
			return
		}
		execUpdate("UPDATE users SET nickname = ? WHERE id = ?", nickname, userID)
		okJSON(w, map[string]any{"ok": true, "nickname": nickname})
	})

	a.mux.HandleFunc("POST /api/admin/set-title", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		userID := asInt(body["userId"])
		title := truncateRunes(strings.TrimSpace(asStr(body["title"])), 8)
		color := strings.TrimSpace(asStr(body["titleColor"]))
		if color == "" {
			color = "purple"
		}
		switch color {
		case "purple", "blue", "pink", "green", "amber", "red":
		default:
			fail(w, 400, "头衔颜色不合法")
			return
		}
		if adminTargetUser(userID) == nil {
			fail(w, 404, "用户不存在")
			return
		}
		execUpdate("UPDATE users SET title = ?, title_color = ? WHERE id = ?", title, color, userID)
		okJSON(w, map[string]any{"ok": true, "title": title, "titleColor": color})
	})

	a.mux.HandleFunc("POST /api/admin/set-username", func(w http.ResponseWriter, r *http.Request) {
		admin, ok := a.requireAdmin(w, r)
		if !ok {
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		userID := asInt(body["userId"])
		username := strings.TrimSpace(asStr(body["username"]))
		u := adminTargetUser(userID)
		if u == nil {
			fail(w, 404, "用户不存在")
			return
		}
		if !usernameRe.MatchString(username) {
			fail(w, 400, "用户名需 2-20 位（中文/字母/数字/下划线）")
			return
		}
		old := asStr(u["username"])
		if username == old {
			okJSON(w, map[string]any{"ok": true, "username": username})
			return
		}
		if queryMap("SELECT id FROM users WHERE username = ?", username) != nil {
			fail(w, 409, "用户名已被占用")
			return
		}
		execUpdate("UPDATE users SET username = ? WHERE id = ?", username, userID)
		execUpdate("UPDATE accounts SET assigned_to = ? WHERE assigned_to = ?", username, old)

		cfg := adminJSONMap(getSetting("push_config"))
		hit := false
		for _, key := range []string{"watchUsers", "excludeUsers"} {
			arr, ok := cfg[key].([]any)
			if !ok {
				continue
			}
			changed := false
			for i, v := range arr {
				if asStr(v) == old {
					arr[i] = username
					changed = true
				}
			}
			if changed {
				cfg[key] = arr
				hit = true
			}
		}
		if hit {
			setSetting("push_config", adminJSONString(cfg))
		}
		adminAudit(admin, "修改用户名", old+" → "+username)
		okJSON(w, map[string]any{"ok": true, "username": username})
	})

	a.mux.HandleFunc("POST /api/admin/delete-user", func(w http.ResponseWriter, r *http.Request) {
		admin, ok := a.requireAdmin(w, r)
		if !ok {
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		userID := asInt(body["userId"])
		u := adminTargetUser(userID)
		if u == nil {
			fail(w, 404, "用户不存在")
			return
		}
		if asBool(u["is_admin"]) {
			fail(w, 400, "不能删除管理员账号")
			return
		}
		if userID == asInt(admin["id"]) {
			fail(w, 400, "不能删除当前登录的账号")
			return
		}
		username := asStr(u["username"])
		execUpdate("DELETE FROM sessions WHERE user_id = ?", userID)
		a.hub.kickUser(userID)
		released := execUpdate("UPDATE accounts SET assigned_to = NULL, status = 'available' WHERE assigned_to = ?", username)
		execUpdate("DELETE FROM users WHERE id = ?", userID)
		adminAudit(admin, "删除用户", "删除用户: "+username)
		okJSON(w, map[string]any{"ok": true, "releasedAccounts": released})
	})

	// ---------- 私聊记录 ----------
	a.mux.HandleFunc("GET /api/admin/conversations", func(w http.ResponseWriter, r *http.Request) {
		admin, ok := a.requireAdmin(w, r)
		if !ok {
			return
		}
		out := []map[string]any{}
		for _, row := range queryMaps(`SELECT room, COUNT(*) AS c, MAX(created_at) AS last FROM messages
			WHERE room LIKE 'pm:%' AND (type <> 'eat_invite' OR (recalled=0 AND (from_id=? OR to_id=?))) GROUP BY room ORDER BY last DESC`, admin["id"], admin["id"]) {
			room := asStr(row["room"])
			m := adminPMRe.FindStringSubmatch(room)
			if m == nil {
				continue
			}
			aID := parseIntSafe(m[1])
			bID := parseIntSafe(m[2])
			nameOf := func(uid int64) string {
				u := queryMap("SELECT COALESCE(NULLIF(nickname,''), username) AS n FROM users WHERE id = ?", uid)
				if u == nil {
					return strconv.FormatInt(uid, 10)
				}
				return asStr(u["n"])
			}
			out = append(out, map[string]any{
				"room":  room,
				"users": []string{nameOf(aID), nameOf(bID)},
				"count": asInt(row["c"]),
			})
		}
		okJSON(w, map[string]any{"ok": true, "conversations": out})
	})

	a.mux.HandleFunc("GET /api/admin/room-messages", func(w http.ResponseWriter, r *http.Request) {
		admin, ok := a.requireAdmin(w, r)
		if !ok {
			return
		}
		room := r.URL.Query().Get("room")
		if room == "" {
			fail(w, 400, "缺少房间参数")
			return
		}
		msgs := []map[string]any{}
		for _, row := range queryMaps(`SELECT m.*, COALESCE(NULLIF(w.nickname,''), w.username, '已注销用户') AS from_name
			FROM messages m LEFT JOIN users w ON w.id = m.from_id WHERE m.room = ?
            AND (m.type <> 'eat_invite' OR (m.recalled=0 AND (m.room='group' OR m.from_id=? OR m.to_id=?)))
            ORDER BY m.id ASC LIMIT 300`, room, admin["id"], admin["id"]) {
			msgs = append(msgs, map[string]any{
				"id":        asInt(row["id"]),
				"createdAt": asInt(row["created_at"]),
				"fromName":  asStr(row["from_name"]),
				"type":      asStr(row["type"]),
				"content":   asStr(row["content"]),
				"filePath":  asStr(row["file_path"]),
				"fileName":  asStr(row["file_name"]),
			})
		}
		okJSON(w, map[string]any{"ok": true, "messages": msgs})
	})

	// ---------- PushPlus 推送配置 ----------
	a.mux.HandleFunc("GET /api/admin/push-config", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		cfg := adminJSONMap(getSetting("push_config"))
		if asStr(cfg["secretKey"]) != "" {
			cfg["secretKey"] = "******"
		}
		users := []string{}
		for _, row := range queryMaps("SELECT username FROM users ORDER BY id ASC") {
			users = append(users, asStr(row["username"]))
		}
		okJSON(w, map[string]any{"ok": true, "users": users, "config": cfg})
	})

	a.mux.HandleFunc("POST /api/admin/push-config", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		old := adminJSONMap(getSetting("push_config"))
		secret := strings.TrimSpace(asStr(body["secretKey"]))
		if secret == "" || secret == "******" {
			secret = asStr(old["secretKey"])
		}
		template := strings.TrimSpace(asStr(body["template"]))
		if template == "" {
			template = "markdown"
		}
		cfg := map[string]any{
			"enabled":         adminBool(body["enabled"]),
			"token":           strings.TrimSpace(asStr(body["token"])),
			"secretKey":       secret,
			"topic":           strings.TrimSpace(asStr(body["topic"])),
			"throttleSeconds": asInt(body["throttleSeconds"]),
			"watchGroup":      adminBool(body["watchGroup"]),
			"watchUsers":      adminStrSlice(body["watchUsers"]),
			"excludeUsers":    adminStrSlice(body["excludeUsers"]),
			"template":        template,
		}
		setSetting("push_config", adminJSONString(cfg))
		okJSON(w, map[string]any{"ok": true})
	})

	a.mux.HandleFunc("POST /api/admin/push-test", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		cfg := adminJSONMap(getSetting("push_config"))
		token := strings.TrimSpace(asStr(cfg["token"]))
		if token == "" {
			okJSON(w, map[string]any{"ok": false, "error": "请先填写 PushPlus Token 并保存"})
			return
		}
		template := asStr(cfg["template"])
		if template == "" {
			template = "markdown"
		}
		body := map[string]any{
			"token":    token,
			"title":    "测试推送",
			"content":  "这是一条来自管理后台的测试消息（" + strconv.FormatInt(nowMs(), 10) + "）。",
			"template": template,
		}
		if topic := asStr(cfg["topic"]); topic != "" {
			body["topic"] = topic
		}
		raw, _ := json.Marshal(body)
		req, err := http.NewRequest("POST", "https://www.pushplus.plus/send", bytes.NewReader(raw))
		if err != nil {
			okJSON(w, map[string]any{"ok": false, "error": "推送失败：" + err.Error()})
			return
		}
		req.Header.Set("Content-Type", "application/json")
		client := &http.Client{Timeout: 12 * time.Second}
		resp, err := client.Do(req)
		if err != nil {
			okJSON(w, map[string]any{"ok": false, "error": "推送失败：" + err.Error()})
			return
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		if asInt(out["code"]) == 200 {
			okJSON(w, map[string]any{"ok": true, "msg": "测试推送已发送"})
			return
		}
		msg := asStr(out["msg"])
		if msg == "" {
			msg = "推送失败"
		}
		okJSON(w, map[string]any{"ok": false, "error": msg})
	})

	// ---------- 公开面板预设内容 ----------
	a.mux.HandleFunc("GET /api/admin/panel-preset", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		var arr []any
		raw := getSetting("panel_preset")
		if strings.TrimSpace(raw) != "" {
			_ = json.Unmarshal([]byte(raw), &arr)
		}
		if arr == nil {
			arr = []any{}
		}
		okJSON(w, map[string]any{"ok": true, "items": arr})
	})

	a.mux.HandleFunc("POST /api/admin/panel-preset", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		items := []map[string]any{}
		arr, _ := body["items"].([]any)
		for _, it := range arr {
			m, ok := it.(map[string]any)
			if !ok {
				continue
			}
			name := truncateRunes(strings.TrimSpace(asStr(m["name"])), 40)
			content := truncateRunes(strings.TrimSpace(asStr(m["content"])), 300)
			if content != "" {
				items = append(items, map[string]any{"name": name, "content": content})
			}
		}
		setSetting("panel_preset", adminJSONString(items))
		okJSON(w, map[string]any{"ok": true, "items": items})
	})

	// ---------- 注册邀请码 ----------
	invitePayload := func() map[string]any {
		cfg := adminJSONMap(getSetting("invite_config"))
		required := true
		if v, ok := cfg["required"]; ok {
			required = adminBool(v)
		}
		codes := []map[string]any{}
		for _, row := range queryMaps("SELECT * FROM invite_codes ORDER BY id DESC") {
			createdBy := ""
			if cb := asInt(row["created_by"]); cb != 0 {
				if u := queryMap("SELECT username FROM users WHERE id = ?", cb); u != nil {
					createdBy = asStr(u["username"])
				}
			}
			codes = append(codes, map[string]any{
				"id":        asInt(row["id"]),
				"code":      asStr(row["code"]),
				"maxUses":   asInt(row["max_uses"]),
				"usedCount": asInt(row["used_count"]),
				"note":      asStr(row["note"]),
				"active":    asBool(row["active"]),
				"createdBy": createdBy,
			})
		}
		available := int64(0)
		if m := queryMap("SELECT COUNT(*) AS c FROM invite_codes WHERE active=1 AND (max_uses=0 OR used_count < max_uses)"); m != nil {
			available = asInt(m["c"])
		}
		return map[string]any{"ok": true, "required": required, "available": available, "codes": codes}
	}

	a.mux.HandleFunc("GET /api/admin/invite-codes", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		okJSON(w, invitePayload())
	})

	a.mux.HandleFunc("POST /api/admin/invite-config", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		setSetting("invite_config", adminJSONString(map[string]any{"required": adminBool(body["required"])}))
		okJSON(w, invitePayload())
	})

	a.mux.HandleFunc("POST /api/admin/invite-codes", func(w http.ResponseWriter, r *http.Request) {
		admin, ok := a.requireAdmin(w, r)
		if !ok {
			return
		}
		var body map[string]any
		if err := readJSON(r, &body); err != nil || body == nil {
			fail(w, 400, "请提供有效的邀请码信息")
			return
		}
		code := strings.ToUpper(strings.TrimSpace(asStr(body["code"])))
		if code == "" {
			code = adminRandomCode(8)
		}
		if queryMap("SELECT id FROM invite_codes WHERE code = ?", code) != nil {
			fail(w, 409, "邀请码已存在")
			return
		}
		maxUses, valid := adminInviteCap(body, 0)
		if !valid {
			fail(w, 400, "使用次数必须是 0 至 100000 的整数（0 表示不限）")
			return
		}
		note := truncateRunes(strings.TrimSpace(asStr(body["note"])), 100)
		n := execSQL(`INSERT INTO invite_codes (code, max_uses, used_count, note, active, created_by, created_at)
			VALUES (?,?,0,?,1,?,?)`, code, maxUses, note, asInt(admin["id"]), nowMs())
		if n == 0 {
			if queryMap("SELECT id FROM invite_codes WHERE code = ?", code) != nil {
				fail(w, 409, "邀请码已存在")
			} else {
				fail(w, 500, "创建邀请码失败，请重试")
			}
			return
		}
		res := invitePayload()
		res["created"] = code
		okJSON(w, res)
	})

	a.mux.HandleFunc("POST /api/admin/invite-codes/update", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		codeID := asInt(body["id"])
		cur := queryMap("SELECT max_uses, active FROM invite_codes WHERE id = ?", codeID)
		if cur == nil {
			fail(w, 404, "邀请码不存在")
			return
		}
		maxUses, valid := adminInviteCap(body, asInt(cur["max_uses"]))
		if !valid {
			fail(w, 400, "使用次数必须是 0 至 100000 的整数（0 表示不限）")
			return
		}
		active := asInt(cur["active"])
		if val, present := body["active"]; present {
			if adminBool(val) {
				active = 1
			} else {
				active = 0
			}
		}
		if execUpdate("UPDATE invite_codes SET max_uses = ?, active = ? WHERE id = ?", maxUses, active, codeID) == 0 {
			fail(w, 409, "邀请码未更新，请重新加载后重试")
			return
		}
		okJSON(w, invitePayload())
	})

	a.mux.HandleFunc("POST /api/admin/invite-codes/delete", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		execUpdate("DELETE FROM invite_codes WHERE id = ?", asInt(body["id"]))
		okJSON(w, invitePayload())
	})
}
