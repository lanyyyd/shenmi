package main

import (
	"net/http"
	"regexp"
	"strings"
)

var usernameRe = regexp.MustCompile(`^[\p{Han}A-Za-z0-9_\-]{2,20}$`)

func registerAuthRoutes(a *App) {
	a.mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		okJSON(w, map[string]any{"ok": true, "status": "ok", "service": "steameya-gateway"})
	})
	a.mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		okJSON(w, map[string]any{"ok": true, "status": "ok", "service": "steameya-gateway"})
	})
	a.mux.HandleFunc("POST /api/auth/register", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = readJSON(r, &body)
		username := strings.TrimSpace(asStr(body["username"]))
		password := asStr(body["password"])
		nickname := truncateRunes(strings.TrimSpace(asStr(body["nickname"])), 20)
		email := truncateRunes(strings.TrimSpace(asStr(body["email"])), 120)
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
		if nickname == "" {
			nickname = username
		}
		ip := clientIP(r)
		uid := execSQL(`INSERT INTO users (username, password_hash, nickname, email, created_at, reg_ip, last_ip)
			VALUES (?,?,?,?,?,?,?)`, username, hashPassword(password), nickname, email, nowMs(), ip, ip)
		if uid == 0 {
			fail(w, 500, "注册失败")
			return
		}
		grantExpQuiet(uid, "daily_login", bjDay(), "每日首登")
		okJSON(w, a.loginResult(a.loadUser(uid)))
	})

	a.mux.HandleFunc("POST /api/auth/login", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = readJSON(r, &body)
		username := strings.TrimSpace(asStr(body["username"]))
		password := asStr(body["password"])
		u := queryMap("SELECT * FROM users WHERE username = ?", username)
		if u == nil || !verifyPassword(password, asStr(u["password_hash"])) {
			fail(w, 401, "用户名或密码错误")
			return
		}
		if !asBool(u["is_active"]) {
			fail(w, 403, "账号已被禁用")
			return
		}
		if needsRehash(asStr(u["password_hash"])) {
			execUpdate("UPDATE users SET password_hash = ? WHERE id = ?", hashPassword(password), asInt(u["id"]))
		}
		execUpdate("UPDATE users SET last_login_at = ?, last_ip = ? WHERE id = ?", nowMs(), clientIP(r), asInt(u["id"]))
		grantExpQuiet(asInt(u["id"]), "daily_login", bjDay(), "每日首登")
		okJSON(w, a.loginResult(u))
	})

	a.mux.HandleFunc("GET /api/auth/me", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		okJSON(w, map[string]any{"user": userPublic(u)})
	})

	a.mux.HandleFunc("POST /api/auth/local", func(w http.ResponseWriter, r *http.Request) {
		if !a.cfg.AllowLocal {
			fail(w, 403, "当前不允许离线登录")
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		username := strings.TrimSpace(asStr(body["nickname"]))
		if username == "" {
			username = strings.TrimSpace(asStr(body["username"]))
		}
		if !usernameRe.MatchString(username) {
			fail(w, 400, "昵称需 2-20 位（中文/字母/数字/下划线）")
			return
		}
		u := queryMap("SELECT * FROM users WHERE username = ?", username)
		if u == nil {
			uid := execSQL(`INSERT INTO users (username, password_hash, nickname, created_at, last_ip)
				VALUES (?,?,?,?,?)`, username, hashPassword(randomHex(16)), username, nowMs(), "local")
			u = a.loadUser(uid)
		}
		okJSON(w, a.loginResult(u))
	})
}

func truncateRunes(s string, n int) string {
	rs := []rune(s)
	if len(rs) > n {
		return string(rs[:n])
	}
	return s
}
