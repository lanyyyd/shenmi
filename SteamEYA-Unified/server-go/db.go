package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

var db *sql.DB

func openDB(cfg *Config) (*sql.DB, error) {
	dsn := cfg.DBPath + "?_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)&_pragma=busy_timeout(5000)"
	conn, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	conn.SetMaxOpenConns(16)
	conn.SetMaxIdleConns(8)
	if err := conn.Ping(); err != nil {
		return nil, err
	}
	return conn, nil
}

func initDB(cfg *Config) error {
	var err error
	db, err = openDB(cfg)
	if err != nil {
		return err
	}
	if _, err := db.Exec(schemaSQL); err != nil {
		return fmt.Errorf("建表失败: %w", err)
	}
	ensureColumn("save_games", "save_dir", "TEXT NOT NULL DEFAULT ''")
	ensureColumn("save_games", "visible", "INTEGER NOT NULL DEFAULT 0")
	for col, ddl := range map[string]string{
		"game_version": "TEXT DEFAULT ''", "version_name": "TEXT DEFAULT ''", "save_name": "TEXT DEFAULT ''",
		"save_folder": "TEXT DEFAULT ''", "save_path": "TEXT DEFAULT ''", "saved_at": "INTEGER",
		"storage": "TEXT DEFAULT 'zip'", "snapshot_id": "INTEGER DEFAULT 0",
	} {
		ensureColumn("cloud_saves", col, ddl)
	}
	ensureColumn("cloud_cookies", "expiry_notified", "INTEGER DEFAULT 0")
	ensureColumn("cloud_cookies", "paid_duration", "INTEGER")
	for col, ddl := range map[string]string{
		"install_id": "TEXT DEFAULT ''", "client_msg_id": "TEXT DEFAULT ''", "synced": "INTEGER DEFAULT 1",
		"send_key": "TEXT DEFAULT ''", "ai_stream_id": "TEXT NOT NULL DEFAULT ''", "ai_thinking": "TEXT NOT NULL DEFAULT ''",
	} {
		ensureColumn("messages", col, ddl)
	}
	// 先补齐旧库列，再为离线同步和在线发送分别建唯一索引。
	if _, err := db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS uq_msg_client ON messages(install_id, client_msg_id)
        WHERE install_id <> '' AND client_msg_id <> '';
        CREATE UNIQUE INDEX IF NOT EXISTS uq_chat_send ON messages(from_id, send_key) WHERE send_key <> '';
        CREATE UNIQUE INDEX IF NOT EXISTS uq_ai_chat_stream ON messages(ai_stream_id) WHERE ai_stream_id <> '';
        CREATE TRIGGER IF NOT EXISTS clear_recalled_ai_summary AFTER UPDATE OF recalled ON messages WHEN NEW.recalled=1 AND NEW.ai_thinking<>'' BEGIN UPDATE messages SET ai_thinking='' WHERE id=NEW.id; END;`); err != nil {
		return fmt.Errorf("创建聊天索引失败: %w", err)
	}
	ensureColumn("point_redemptions", "source", "TEXT DEFAULT 'mall'")
	ensureColumn("users", "is_ai", "INTEGER DEFAULT 0")
	ensureColumn("users", "last_ip", "TEXT DEFAULT ''")
	ensureColumn("users", "token_version", "INTEGER DEFAULT 0")
	ensureColumn("users", "title", "TEXT DEFAULT ''")
	ensureColumn("users", "title_color", "TEXT DEFAULT ''")
	ensureColumn("ai_user_settings", "quiz_mode", "INTEGER NOT NULL DEFAULT 0")
	// read_state.last_read_at：已读游标改按发送时间比较，老数据用 last_read_id 对应消息回填
	if ensureColumn("read_state", "last_read_at", "INTEGER DEFAULT 0") {
		execUpdate(`UPDATE read_state SET last_read_at = COALESCE(
			(SELECT created_at FROM messages WHERE messages.id = read_state.last_read_id), 0)`)
	}
	ensureColumn("eat_reviews", "images", "TEXT DEFAULT ''")
	ensureColumn("app_releases", "platform", "TEXT DEFAULT 'windows'")
	ensureColumn("app_releases", "edition", "TEXT DEFAULT 'standard'")
	for _, tbl := range []string{"eat_stores", "eat_dishes"} {
		ensureColumn(tbl, "image_status", "TEXT DEFAULT ''")
		ensureColumn(tbl, "image_source", "TEXT DEFAULT ''")
		ensureColumn(tbl, "image_error", "TEXT DEFAULT ''")
		ensureColumn(tbl, "image_attempts", "INTEGER DEFAULT 0")
		ensureColumn(tbl, "image_generated_at", "INTEGER")
	}
	ensureColumn("ai_image_jobs", "extra_prompt", "TEXT DEFAULT ''")
	ensureColumn("ai_image_jobs", "mode", "TEXT DEFAULT 'auto'")

	if _, err := db.Exec(eatInviteSchema); err != nil {
		return fmt.Errorf("同行邀请初始化失败: %w", err)
	}
	if err := initEatWheels(); err != nil {
		return fmt.Errorf("转盘初始化失败: %w", err)
	}

	// 默认管理员
	var n int
	_ = db.QueryRow("SELECT COUNT(1) FROM users WHERE username = ?", cfg.AdminUser).Scan(&n)
	if n == 0 {
		_, err = db.Exec("INSERT INTO users (username, password_hash, nickname, is_admin, created_at) VALUES (?,?,?,1,?)",
			cfg.AdminUser, hashPassword(cfg.AdminPass), cfg.AdminUser, nowMs())
		if err != nil {
			return err
		}
	}
	if err := ensureConfiguredAIUser(aiGetConfig()); err != nil {
		return fmt.Errorf("AI 助手初始化失败: %w", err)
	}
	if getSetting("invite_config") == "" {
		setSetting("invite_config", fmt.Sprintf(`{"required":%v}`, cfg.InviteNeeded))
	}
	var pools int
	_ = db.QueryRow("SELECT COUNT(1) FROM gacha_pools").Scan(&pools)
	if pools == 0 {
		for i, p := range [][3]any{{"新手池", 3, 30}, {"精品池", 18, 180}, {"老登池", 52, 520}} {
			_, _ = db.Exec("INSERT INTO gacha_pools (name, cost1, cost10, sort, active, created_at) VALUES (?,?,?,?,1,?)",
				p[0], p[1], p[2], i, nowMs())
		}
	}
	if getSetting("gacha_config") == "" {
		setSetting("gacha_config", `{"rates":{"normal":{"premium":0.05,"rare":0.006,"limited":0.0},"premium":{"rare":0.06,"limited":0.0}}}`)
	}
	if getSetting("ai_config") == "" {
		setSetting("ai_config", `{"name":"小火人","userId":"","avatar":"","enabled":false,"activeSpeak":false,"baseUrl":"","apiKey":"","model":""}`)
	}
	// 旧版 ai_config 升级：旧默认 max_tokens=700 改为 0（跟随模型最大输出，兜底 60000）。
	// 只在配置里还没有新字段 auto_compress 时执行一次；管理员保存过新配置后不再改动。
	if raw := getSetting("ai_config"); raw != "" {
		var oldCfg map[string]any
		if json.Unmarshal([]byte(raw), &oldCfg) == nil {
			if _, hasNew := oldCfg["auto_compress"]; !hasNew {
				if asInt(oldCfg["max_tokens"]) == 700 {
					oldCfg["max_tokens"] = 0
					setSetting("ai_config", aiJSONString(oldCfg))
				}
			}
		}
	}
	if getSetting("ai_image_config") == "" {
		setSetting("ai_image_config", `{"enabled":false,"baseUrl":"","apiKey":"","model":"","size":"1024x1024"}`)
	}
	return nil
}

// ensureColumn 确保表存在指定列；返回是否本次新增。
func ensureColumn(table, column, ddl string) bool {
	rows, err := db.Query("PRAGMA table_info(" + table + ")")
	if err != nil {
		return false
	}
	defer rows.Close()
	found := false
	cols, _ := rows.Columns()
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if rows.Scan(ptrs...) == nil {
			for i, c := range cols {
				if strings.EqualFold(c, "name") {
					if b, ok := vals[i].([]byte); ok && string(b) == column {
						found = true
					} else if s, ok := vals[i].(string); ok && s == column {
						found = true
					}
				}
			}
		}
	}
	if !found {
		if _, err := db.Exec(fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s", table, column, ddl)); err != nil {
			log.Printf("补列 %s.%s 失败: %v", table, column, err)
			return false
		}
		return true
	}
	return false
}

// ---------- 时间 ----------
func nowMs() int64 { return time.Now().UnixMilli() }
func nowS() int64  { return time.Now().Unix() }

var bjLoc = func() *time.Location {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return time.FixedZone("CST", 8*3600)
	}
	return loc
}()

func bjNow() time.Time { return time.Now().In(bjLoc) }
func bjDay() string    { return bjNow().Format("2006-01-02") }

// bjDayStartMs 返回北京时间今天 00:00 的毫秒时间戳。
func bjDayStartMs() int64 {
	n := bjNow()
	return time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, bjLoc).UnixMilli()
}

// ---------- 通用查询（返回 map，贴近 Python sqlite3.Row 的用法）----------
func scanRows(rows *sql.Rows) []map[string]any {
	defer rows.Close()
	cols, _ := rows.Columns()
	out := []map[string]any{}
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			continue
		}
		m := make(map[string]any, len(cols))
		for i, c := range cols {
			v := vals[i]
			if b, ok := v.([]byte); ok {
				m[c] = string(b)
			} else {
				m[c] = v
			}
		}
		out = append(out, m)
	}
	return out
}

func queryMaps(q string, args ...any) []map[string]any {
	rows, err := db.Query(q, args...)
	if err != nil {
		log.Printf("SQL 失败: %s | %v", q, err)
		return []map[string]any{}
	}
	return scanRows(rows)
}

func queryMap(q string, args ...any) map[string]any {
	list := queryMaps(q, args...)
	if len(list) == 0 {
		return nil
	}
	return list[0]
}

func execSQL(q string, args ...any) int64 {
	res, err := db.Exec(q, args...)
	if err != nil {
		log.Printf("SQL 写入失败: %s | %v", q, err)
		return 0
	}
	id, _ := res.LastInsertId()
	return id
}

func execUpdate(q string, args ...any) int64 {
	res, err := db.Exec(q, args...)
	if err != nil {
		log.Printf("SQL 更新失败: %s | %v", q, err)
		return 0
	}
	n, _ := res.RowsAffected()
	return n
}

func asInt(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case int:
		return int64(x)
	case float64:
		return int64(x)
	case bool:
		// 接口 JSON 里的布尔值（如 B 站 nav 的 isLogin）直接转 0/1
		if x {
			return 1
		}
		return 0
	case []byte:
		var n int64
		fmt.Sscanf(string(x), "%d", &n)
		return n
	case string:
		var n int64
		fmt.Sscanf(x, "%d", &n)
		return n
	case nil:
		return 0
	}
	return 0
}

func asStr(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []byte:
		return string(x)
	case float64:
		// JSON 数字默认是 float64，UID 这类整数不能输出成 1.23e+09
		if x == math.Trunc(x) && math.Abs(x) < 1e15 {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case nil:
		return ""
	}
	return fmt.Sprint(v)
}

func asBool(v any) bool { return asInt(v) != 0 }

// ---------- settings ----------
func getSetting(key string) string {
	m := queryMap("SELECT value FROM settings WHERE key = ?", key)
	if m == nil {
		return ""
	}
	return asStr(m["value"])
}

func setSetting(key, value string) {
	_, err := db.Exec(`INSERT INTO settings (key, value, updated_at) VALUES (?,?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`,
		key, value, nowMs())
	if err != nil {
		log.Printf("保存配置 %s 失败: %v", key, err)
	}
}

func getSettingJSON(key string, def any) any {
	raw := getSetting(key)
	if raw == "" {
		return def
	}
	var v any
	if json.Unmarshal([]byte(raw), &v) != nil {
		return def
	}
	return v
}
