package main

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Steam 账号分发：用户取号 + 管理员账号/用户/日志/统计/设置。
// 对齐 server/app/routers/steam.py。

func registerSteamRoutes(a *App) {
	a.mux.HandleFunc("GET /api/steam/account/get", steamGetAccountHandler(a))

	a.mux.HandleFunc("POST /api/steam/admin/accounts/import", steamImportAccountsHandler(a))
	a.mux.HandleFunc("POST /api/steam/admin/accounts", steamCreateAccountHandler(a))
	a.mux.HandleFunc("GET /api/steam/admin/accounts", steamListAccountsHandler(a))
	a.mux.HandleFunc("PUT /api/steam/admin/accounts/{account_id}", steamUpdateAccountHandler(a))
	a.mux.HandleFunc("DELETE /api/steam/admin/accounts/{account_id}", steamDeleteAccountHandler(a))

	a.mux.HandleFunc("GET /api/steam/admin/users", steamListUsersHandler(a))
	a.mux.HandleFunc("PUT /api/steam/admin/users/{user_id}/toggle", steamToggleUserHandler(a))
	a.mux.HandleFunc("GET /api/steam/admin/logs", steamListLogsHandler(a))
	a.mux.HandleFunc("GET /api/steam/admin/stats", steamStatsHandler(a))
	a.mux.HandleFunc("GET /api/steam/admin/settings", steamReadSettingsHandler(a))
	a.mux.HandleFunc("PUT /api/steam/admin/settings", steamUpdateSettingsHandler(a))
}

// steamStr 贴近 Python 对 JSON 值的 str() 处理。
func steamStr(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case bool:
		if x {
			return "True"
		}
		return "False"
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case int64:
		return strconv.FormatInt(x, 10)
	case int:
		return strconv.Itoa(x)
	}
	return ""
}

func steamNowISO() string {
	return time.Now().Format("2006-01-02T15:04:05.000000")
}

func steamPathInt(r *http.Request, name string) (int64, bool) {
	v := r.PathValue(name)
	n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

// ---------- 用户：取号 ----------
func steamGetAccountHandler(a *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		username := asStr(user["username"])
		acc := queryMap("SELECT * FROM accounts WHERE assigned_to = ? AND status != 'expired' ORDER BY id LIMIT 1", username)
		alreadyLocked := acc != nil
		if acc == nil {
			// 仅“可用”账号可被领取：使用中与已过期的账号不会再被其他用户取到。
			acc = queryMap("SELECT * FROM accounts WHERE (assigned_to IS NULL OR assigned_to = '') " +
				"AND status = 'available' ORDER BY id LIMIT 1")
		}
		if acc == nil {
			a.logAction(user, "获取账号", "无空闲账号", r)
			fail(w, 404, "没有空闲账号")
			return
		}
		now := steamNowISO()
		if alreadyLocked {
			execUpdate("UPDATE accounts SET updated_at = ? WHERE id = ?", now, asInt(acc["id"]))
		} else {
			execUpdate("UPDATE accounts SET assigned_to = ?, status = 'in_use', updated_at = ? WHERE id = ?",
				username, now, asInt(acc["id"]))
		}
		detail := "获取账号: " + asStr(acc["account_name"])
		if !alreadyLocked {
			detail += "（首次获取，已锁定）"
		}
		a.logAction(user, "获取账号", detail, r)
		okJSON(w, map[string]any{
			"id":           asInt(acc["id"]),
			"account_name": asStr(acc["account_name"]),
			"eya_token":    asStr(acc["eya_token"]),
			"steam_id":     acc["steam_id"],
		})
	}
}

// ---------- 管理员：账号 ----------
func steamImportAccountsHandler(a *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		admin, ok := a.requireAdmin(w, r)
		if !ok {
			return
		}
		var payload struct {
			Accounts []any `json:"accounts"`
		}
		if err := readJSON(r, &payload); err != nil {
			fail(w, 400, "请求体格式错误")
			return
		}
		imported := 0
		for _, item := range payload.Accounts {
			m, _ := item.(map[string]any)
			if m == nil {
				continue
			}
			name := strings.TrimSpace(steamStr(m["account_name"]))
			token := strings.TrimSpace(steamStr(m["eya_token"]))
			sid := strings.TrimSpace(steamStr(m["steam_id"]))
			assigned := strings.TrimSpace(steamStr(m["assigned_user"]))
			if name == "" || token == "" {
				continue
			}
			if queryMap("SELECT id FROM accounts WHERE account_name = ?", name) != nil {
				continue
			}
			status := "available"
			var assignedVal any
			if assigned != "" {
				status = "in_use"
				assignedVal = assigned
			}
			execSQL("INSERT INTO accounts (account_name, eya_token, steam_id, status, assigned_to) VALUES (?,?,?,?,?)",
				name, token, sid, status, assignedVal)
			imported++
		}
		a.logAction(admin, "导入账号", "批量导入 "+strconv.Itoa(imported)+" 条账号", r)
		okJSON(w, map[string]any{
			"imported": imported,
			"message":  "成功导入 " + strconv.Itoa(imported) + " 条账号",
		})
	}
}

func steamCreateAccountHandler(a *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		admin, ok := a.requireAdmin(w, r)
		if !ok {
			return
		}
		var payload map[string]any
		if err := readJSON(r, &payload); err != nil {
			fail(w, 400, "请求体格式错误")
			return
		}
		name := strings.TrimSpace(steamStr(payload["account_name"]))
		token := strings.TrimSpace(steamStr(payload["eya_token"]))
		sid := strings.TrimSpace(steamStr(payload["steam_id"]))
		assigned := strings.TrimSpace(steamStr(payload["assigned_user"]))
		if name == "" {
			fail(w, 400, "账号名不能为空")
			return
		}
		if token == "" {
			fail(w, 400, "EYA 令牌不能为空")
			return
		}
		if queryMap("SELECT id FROM accounts WHERE account_name = ?", name) != nil {
			fail(w, 409, "账号名已存在")
			return
		}
		if assigned != "" && queryMap("SELECT id FROM users WHERE username = ?", assigned) == nil {
			fail(w, 400, "指定的用户不存在")
			return
		}
		status := "available"
		var assignedVal any
		if assigned != "" {
			status = "in_use"
			assignedVal = assigned
		}
		aid := execSQL("INSERT INTO accounts (account_name, eya_token, steam_id, status, assigned_to) VALUES (?,?,?,?,?)",
			name, token, sid, status, assignedVal)
		if aid == 0 {
			fail(w, 500, "添加账号失败")
			return
		}
		detail := "添加账号: " + name
		if assigned != "" {
			detail += "（指定给 " + assigned + "）"
		}
		a.logAction(admin, "添加账号", detail, r)
		okJSON(w, queryMap("SELECT * FROM accounts WHERE id = ?", aid))
	}
}

func steamListAccountsHandler(a *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		okJSON(w, queryMaps("SELECT * FROM accounts ORDER BY created_at DESC"))
	}
}

func steamUpdateAccountHandler(a *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		admin, ok := a.requireAdmin(w, r)
		if !ok {
			return
		}
		accountID, ok := steamPathInt(r, "account_id")
		if !ok {
			fail(w, 400, "账号 ID 不合法")
			return
		}
		if queryMap("SELECT * FROM accounts WHERE id = ?", accountID) == nil {
			fail(w, 404, "账号不存在")
			return
		}
		var data map[string]any
		if err := readJSON(r, &data); err != nil {
			fail(w, 400, "请求体格式错误")
			return
		}
		if data == nil {
			data = map[string]any{}
		}

		cols := []string{}
		args := []any{}

		if v, has := data["account_name"]; has && v != nil {
			name := strings.TrimSpace(steamStr(v))
			if name == "" {
				fail(w, 400, "账号名不能为空")
				return
			}
			if queryMap("SELECT id FROM accounts WHERE account_name = ? AND id != ?", name, accountID) != nil {
				fail(w, 400, "账号名已存在")
				return
			}
			cols = append(cols, "account_name")
			args = append(args, name)
		}
		if v, has := data["eya_token"]; has && v != nil {
			token := strings.TrimSpace(steamStr(v))
			if token == "" {
				fail(w, 400, "EYA Token 不能为空")
				return
			}
			cols = append(cols, "eya_token")
			args = append(args, token)
		}
		if v, has := data["steam_id"]; has && v != nil {
			cols = append(cols, "steam_id")
			args = append(args, strings.TrimSpace(steamStr(v)))
		}
		if v, has := data["assigned_to"]; has && v != nil {
			assigned := strings.TrimSpace(steamStr(v))
			if assigned != "" {
				if queryMap("SELECT id FROM users WHERE username = ?", assigned) == nil {
					fail(w, 400, "指定的用户不存在")
					return
				}
				cols = append(cols, "assigned_to")
				args = append(args, assigned)
			} else {
				cols = append(cols, "assigned_to")
				args = append(args, nil)
			}
			if st, hasStatus := data["status"]; !hasStatus || st == nil {
				if assigned != "" {
					cols = append(cols, "status")
					args = append(args, "in_use")
				} else {
					cols = append(cols, "status")
					args = append(args, "available")
				}
			}
		}
		if v, has := data["status"]; has && v != nil {
			st := strings.TrimSpace(steamStr(v))
			if st != "available" && st != "in_use" && st != "expired" {
				fail(w, 400, "账号状态不合法")
				return
			}
			cols = append(cols, "status")
			args = append(args, st)
		}
		if len(cols) == 0 {
			fail(w, 400, "没有需要更新的字段")
			return
		}
		cols = append(cols, "updated_at")
		args = append(args, steamNowISO())

		sets := make([]string, len(cols))
		for i, c := range cols {
			sets[i] = c + " = ?"
		}
		allArgs := make([]any, 0, len(args)+1)
		allArgs = append(allArgs, args...)
		allArgs = append(allArgs, accountID)
		execUpdate("UPDATE accounts SET "+strings.Join(sets, ", ")+" WHERE id = ?", allArgs...)

		updated := queryMap("SELECT * FROM accounts WHERE id = ?", accountID)
		a.logAction(admin, "编辑账号", "编辑账号: "+asStr(updated["account_name"]), r)
		okJSON(w, updated)
	}
}

func steamDeleteAccountHandler(a *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		admin, ok := a.requireAdmin(w, r)
		if !ok {
			return
		}
		accountID, ok := steamPathInt(r, "account_id")
		if !ok {
			fail(w, 400, "账号 ID 不合法")
			return
		}
		account := queryMap("SELECT * FROM accounts WHERE id = ?", accountID)
		if account == nil {
			fail(w, 404, "账号不存在")
			return
		}
		execUpdate("DELETE FROM accounts WHERE id = ?", accountID)
		a.logAction(admin, "删除账号", "删除账号: "+asStr(account["account_name"]), r)
		okJSON(w, map[string]any{"message": "删除成功"})
	}
}

// ---------- 管理员：用户 / 日志 / 统计 / 设置 ----------
func steamListUsersHandler(a *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		rows := queryMaps("SELECT u.id, u.username, u.nickname, u.created_at, u.is_active, " +
			"COUNT(l.id) AS login_count FROM users u " +
			"LEFT JOIN logs l ON u.id = l.user_id AND l.action = '登录' GROUP BY u.id ORDER BY u.created_at DESC")
		okJSON(w, rows)
	}
}

func steamToggleUserHandler(a *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		admin, ok := a.requireAdmin(w, r)
		if !ok {
			return
		}
		userID, ok := steamPathInt(r, "user_id")
		if !ok {
			fail(w, 400, "用户 ID 不合法")
			return
		}
		u := queryMap("SELECT * FROM users WHERE id = ?", userID)
		if u == nil {
			fail(w, 404, "用户不存在")
			return
		}
		if asStr(u["username"]) == asStr(admin["username"]) {
			fail(w, 400, "不能禁用管理员自己")
			return
		}
		newState := int64(1)
		if asBool(u["is_active"]) {
			newState = 0
		}
		execUpdate("UPDATE users SET is_active = ? WHERE id = ?", newState, userID)
		action := "禁用用户"
		detail := "禁用用户: " + asStr(u["username"])
		if newState != 0 {
			action = "启用用户"
			detail = "启用用户: " + asStr(u["username"])
		}
		a.logAction(admin, action, detail, r)
		okJSON(w, map[string]any{"is_active": newState != 0})
	}
}

func steamListLogsHandler(a *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		okJSON(w, queryMaps("SELECT * FROM logs ORDER BY created_at DESC LIMIT 100"))
	}
}

func steamStatsHandler(a *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		total := asInt(queryMap("SELECT COUNT(*) AS c FROM accounts")["c"])
		available := asInt(queryMap("SELECT COUNT(*) AS c FROM accounts WHERE status='available'")["c"])
		inUse := asInt(queryMap("SELECT COUNT(*) AS c FROM accounts WHERE status='in_use'")["c"])
		users := asInt(queryMap("SELECT COUNT(*) AS c FROM users")["c"])
		okJSON(w, map[string]any{
			"total_accounts":     total,
			"available_accounts": available,
			"in_use_accounts":    inUse,
			"total_users":        users,
		})
	}
}

func steamReadSettingsHandler(a *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		apiKey := getSetting("steam_api_key")
		masked := ""
		if apiKey != "" {
			runes := []rune(apiKey)
			if len(runes) > 8 {
				masked = string(runes[:4]) + "****" + string(runes[len(runes)-4:])
			} else {
				masked = "****"
			}
		}
		okJSON(w, map[string]any{
			"steam_api_key_set":    apiKey != "",
			"steam_api_key_masked": masked,
		})
	}
}

func steamUpdateSettingsHandler(a *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		admin, ok := a.requireAdmin(w, r)
		if !ok {
			return
		}
		var data map[string]any
		if err := readJSON(r, &data); err != nil {
			fail(w, 400, "请求体格式错误")
			return
		}
		v, has := data["steam_api_key"]
		if !has || v == nil {
			fail(w, 400, "没有需要更新的设置")
			return
		}
		setSetting("steam_api_key", strings.TrimSpace(steamStr(v)))
		a.logAction(admin, "修改设置", "更新 Steam Web API Key", r)
		okJSON(w, map[string]any{"message": "保存成功"})
	}
}
