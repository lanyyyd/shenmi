package main

import (
	"encoding/json"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// ============================================================ 等级 / 经验核心

var levelSourceNames = map[string]string{
	"signin":      "每日签到",
	"daily_login": "每日首登",
	"group_msg":   "群聊发言",
	"pm_msg":      "私聊发言",
	"upload":      "发送文件",
	"redeem":      "兑换商品",
	"transfer":    "转账",
	"admin":       "系统调整",
	"init":        "老用户折算",
}

var levelSourceOrder = []string{
	"signin", "daily_login", "group_msg", "pm_msg", "upload", "redeem", "transfer",
}

type levelConfig struct {
	Enabled    bool                      `json:"enabled"`
	Thresholds []int64                   `json:"thresholds"`
	Sources    map[string]map[string]any `json:"sources"`
}

func levelDefaultSources() map[string]map[string]any {
	return map[string]map[string]any{
		"signin": {
			"enabled": true, "exp": int64(10), "dailyCap": int64(0), "dailyCountCap": int64(0),
			"streakDays": int64(7), "streakMultiplier": 1.5,
		},
		"daily_login": {"enabled": true, "exp": int64(5), "dailyCap": int64(0), "oncePerDay": true},
		"group_msg":   {"enabled": true, "exp": int64(2), "dailyCap": int64(20)},
		"pm_msg":      {"enabled": true, "exp": int64(1), "dailyCap": int64(10)},
		"upload":      {"enabled": true, "exp": int64(5), "dailyCap": int64(10)},
		"redeem":      {"enabled": true, "exp": int64(5), "dailyCap": int64(0), "dailyCountCap": int64(3)},
		"transfer":    {"enabled": true, "exp": int64(1), "dailyCap": int64(5)},
	}
}

func levelDefaultConfig() levelConfig {
	return levelConfig{
		Enabled:    true,
		Thresholds: []int64{0, 10, 20, 150, 450, 1080, 2880},
		Sources:    levelDefaultSources(),
	}
}

func levelTruthy(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case float64:
		return x != 0
	case int64:
		return x != 0
	case int:
		return x != 0
	case string:
		return x != ""
	}
	return false
}

func levelToInt(v any) (int64, bool) {
	switch x := v.(type) {
	case int64:
		return x, true
	case int:
		return int64(x), true
	case float64:
		return int64(x), true
	case json.Number:
		n, err := x.Int64()
		return n, err == nil
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		return n, err == nil
	}
	return 0, false
}

func levelToFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int64:
		return float64(x), true
	case int:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f, err == nil
	}
	return 0, false
}

func levelSpecInt(spec map[string]any, key string) int64 {
	if spec == nil {
		return 0
	}
	n, ok := levelToInt(spec[key])
	if !ok {
		return 0
	}
	if n < 0 {
		return 0
	}
	return n
}

func levelSpecFloat(spec map[string]any, key string, def float64) float64 {
	if spec == nil {
		return def
	}
	v, ok := spec[key]
	if !ok {
		return def
	}
	f, ok := levelToFloat(v)
	if !ok {
		return def
	}
	return f
}

func levelSanitizeThresholds(raw any) ([]int64, bool) {
	arr, ok := raw.([]any)
	if !ok || len(arr) < 2 {
		return nil, false
	}
	out := make([]int64, 0, len(arr))
	for _, v := range arr {
		n, ok := levelToInt(v)
		if !ok || n < 0 {
			return nil, false
		}
		out = append(out, n)
	}
	out[0] = 0
	for i := 1; i < len(out); i++ {
		if out[i] <= out[i-1] {
			return nil, false
		}
	}
	return out, true
}

func levelMergeSource(dst, src map[string]any) {
	if dst == nil || src == nil {
		return
	}
	if v, ok := src["enabled"]; ok {
		dst["enabled"] = levelTruthy(v)
	}
	for _, k := range []string{"exp", "dailyCap", "dailyCountCap", "streakDays"} {
		if v, ok := src[k]; ok {
			if n, ok := levelToInt(v); ok {
				if n < 0 {
					n = 0
				}
				dst[k] = n
			}
		}
	}
	if v, ok := src["streakMultiplier"]; ok {
		if f, ok := levelToFloat(v); ok {
			if f < 0 {
				f = 0
			}
			dst["streakMultiplier"] = f
		}
	}
	if v, ok := src["oncePerDay"]; ok {
		dst["oncePerDay"] = levelTruthy(v)
	}
}

func levelNormalize(raw map[string]any) levelConfig {
	cfg := levelDefaultConfig()
	if raw == nil {
		return cfg
	}
	if v, ok := raw["enabled"]; ok {
		cfg.Enabled = levelTruthy(v)
	}
	if th, ok := levelSanitizeThresholds(raw["thresholds"]); ok {
		cfg.Thresholds = th
	}
	if srcs, ok := raw["sources"].(map[string]any); ok {
		for name, specAny := range srcs {
			spec, ok := specAny.(map[string]any)
			if !ok {
				continue
			}
			base, exists := cfg.Sources[name]
			if !exists {
				base = map[string]any{"enabled": false, "exp": int64(0), "dailyCap": int64(0)}
				cfg.Sources[name] = base
			}
			levelMergeSource(base, spec)
		}
	}
	return cfg
}

var (
	levelCfgMu    sync.RWMutex
	levelCfgCache *levelConfig
	levelCfgAt    int64
)

func levelLoadConfig() levelConfig {
	levelCfgMu.RLock()
	if levelCfgCache != nil && nowMs()-levelCfgAt < 5000 {
		c := *levelCfgCache
		levelCfgMu.RUnlock()
		return c
	}
	levelCfgMu.RUnlock()
	levelCfgMu.Lock()
	defer levelCfgMu.Unlock()
	if levelCfgCache != nil && nowMs()-levelCfgAt < 5000 {
		return *levelCfgCache
	}
	var raw map[string]any
	if s := getSetting("level_config"); strings.TrimSpace(s) != "" {
		_ = json.Unmarshal([]byte(s), &raw)
	}
	cfg := levelNormalize(raw)
	levelCfgCache = &cfg
	levelCfgAt = nowMs()
	return cfg
}

func levelInvalidateCache() {
	levelCfgMu.Lock()
	levelCfgCache = nil
	levelCfgMu.Unlock()
}

func levelSaveConfig(payload map[string]any) levelConfig {
	cfg := levelNormalize(payload)
	if raw, err := json.Marshal(cfg); err == nil {
		setSetting("level_config", string(raw))
	}
	levelInvalidateCache()
	return levelLoadConfig()
}

func levelOfWith(exp int64, th []int64) int64 {
	lv := int64(0)
	for i, t := range th {
		if exp >= t {
			lv = int64(i)
		}
	}
	return lv
}

func levelInfo(exp int64, th []int64) map[string]any {
	if th == nil {
		th = levelThresholds()
	}
	if len(th) == 0 {
		th = []int64{0}
	}
	if exp < 0 {
		exp = 0
	}
	lv := levelOfWith(exp, th)
	cur := th[lv]
	isMax := lv >= int64(len(th)-1)
	var nxt any
	ratio := 1.0
	remain := int64(0)
	if isMax {
		nxt = nil
	} else {
		next := th[lv+1]
		nxt = next
		span := float64(next - cur)
		if span < 1 {
			span = 1
		}
		ratio = (float64(exp) - float64(cur)) / span
		if ratio < 0 {
			ratio = 0
		}
		if ratio > 1 {
			ratio = 1
		}
		if next-exp > 0 {
			remain = next - exp
		}
	}
	return map[string]any{
		"exp": exp, "level": lv, "maxLevel": int64(len(th) - 1),
		"curThreshold": cur, "nextThreshold": nxt, "remain": remain,
		"ratio": math.Round(ratio*10000) / 10000, "isMax": isMax,
	}
}

func levelPublicSources(cfg levelConfig) []map[string]any {
	names := append([]string{}, levelSourceOrder...)
	seen := map[string]bool{}
	for _, n := range names {
		seen[n] = true
	}
	extras := []string{}
	for k := range cfg.Sources {
		if !seen[k] {
			extras = append(extras, k)
		}
	}
	sort.Strings(extras)
	names = append(names, extras...)

	out := []map[string]any{}
	for _, key := range names {
		spec := cfg.Sources[key]
		if spec == nil {
			continue
		}
		name := levelSourceNames[key]
		if name == "" {
			name = key
		}
		out = append(out, map[string]any{
			"key": key, "name": name,
			"enabled":          levelTruthy(spec["enabled"]),
			"exp":              levelSpecInt(spec, "exp"),
			"dailyCap":         levelSpecInt(spec, "dailyCap"),
			"dailyCountCap":    levelSpecInt(spec, "dailyCountCap"),
			"oncePerDay":       levelTruthy(spec["oncePerDay"]),
			"streakDays":       levelSpecInt(spec, "streakDays"),
			"streakMultiplier": levelSpecFloat(spec, "streakMultiplier", 1),
		})
	}
	return out
}

// levelApplyDelta 落库一笔经验变动（负数夹到 0），返回 (新经验, 实际变动)。
func levelApplyDelta(userID, delta int64, source, ref, remark string) (int64, int64) {
	now := nowMs()
	old := expOf(userID)
	newExp := old + delta
	if newExp < 0 {
		newExp = 0
	}
	real := newExp - old
	if queryMap("SELECT user_id FROM user_exp WHERE user_id = ?", userID) != nil {
		execUpdate("UPDATE user_exp SET exp = ?, updated_at = ? WHERE user_id = ?", newExp, now, userID)
	} else {
		execSQL("INSERT INTO user_exp (user_id, exp, updated_at) VALUES (?, ?, ?)", userID, newExp, now)
	}
	execSQL(`INSERT INTO exp_logs (user_id, delta, exp_after, source, ref, remark, created_at)
		VALUES (?,?,?,?,?,?,?)`, userID, real, newExp, source, ref, remark, now)
	return newExp, real
}

func levelBumpDaily(userID int64, day, source string, gained int64) {
	execSQL(`INSERT INTO daily_exp_gain (user_id, day, source, gained, cnt) VALUES (?,?,?,?,1)
		ON CONFLICT(user_id, day, source) DO UPDATE SET
		gained = gained + excluded.gained, cnt = cnt + 1`, userID, day, source, gained)
}

// levelGrant 按来源自动发放经验，遵循总开关 / 来源开关 / 每日上限 / 每日一次。
func levelGrant(userID int64, source, ref, remark string, multiplier float64) (res map[string]any) {
	defer func() {
		if recover() != nil {
			res = nil
		}
	}()
	if userID == 0 {
		return nil
	}
	cfg := levelLoadConfig()
	if !cfg.Enabled {
		return nil
	}
	spec := cfg.Sources[source]
	if spec == nil || !levelTruthy(spec["enabled"]) {
		return nil
	}
	base := levelSpecInt(spec, "exp")
	if base <= 0 {
		return nil
	}
	mult := multiplier
	if mult <= 0 {
		mult = 1.0
	}
	amount := int64(math.Round(float64(base) * mult))
	if amount <= 0 {
		return nil
	}
	day := bjDay()
	var gained, cnt int64
	if row := queryMap("SELECT gained, cnt FROM daily_exp_gain WHERE user_id = ? AND day = ? AND source = ?", userID, day, source); row != nil {
		gained = asInt(row["gained"])
		cnt = asInt(row["cnt"])
	}
	if levelTruthy(spec["oncePerDay"]) && cnt > 0 {
		return nil
	}
	if dcc := levelSpecInt(spec, "dailyCountCap"); dcc > 0 && cnt >= dcc {
		return nil
	}
	if cap := levelSpecInt(spec, "dailyCap"); cap > 0 {
		remain := cap - gained
		if remain <= 0 {
			return nil
		}
		if amount > remain {
			amount = remain
		}
	}
	if amount <= 0 {
		return nil
	}
	rm := remark
	if rm == "" {
		rm = levelSourceNames[source]
	}
	newExp, real := levelApplyDelta(userID, amount, source, ref, rm)
	if real <= 0 {
		return nil
	}
	levelBumpDaily(userID, day, source, real)
	info := levelInfo(newExp, cfg.Thresholds)
	info["delta"] = real
	info["source"] = source
	return info
}

// grantExpQuiet 供登录 / 聊天 / 上传等复用：任何异常静默忽略，不影响调用方。
func grantExpQuiet(userID int64, source, ref, remark string) {
	_ = levelGrant(userID, source, ref, remark, 1.0)
}

// levelAdjust 后台手工调整（可为负），不受来源开关与上限限制。
func levelAdjust(userID, delta int64, source, ref, remark string) map[string]any {
	cfg := levelLoadConfig()
	rm := remark
	if rm == "" {
		rm = levelSourceNames[source]
	}
	newExp, real := levelApplyDelta(userID, delta, source, ref, rm)
	info := levelInfo(newExp, cfg.Thresholds)
	info["delta"] = real
	info["source"] = source
	return info
}

// ---------------- 老用户折算初始化 ----------------

func levelInitAt() int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(getSetting("level_init_at")), 10, 64)
	if err != nil {
		return 0
	}
	return n
}

func levelInitPreview(onlyUninitialized bool) []map[string]any {
	now := nowMs()
	th := levelThresholds()
	inited := map[int64]bool{}
	for _, r := range queryMaps("SELECT user_id FROM user_exp") {
		inited[asInt(r["user_id"])] = true
	}
	msgMap := map[int64]int64{}
	for _, r := range queryMaps("SELECT from_id, COUNT(*) AS c FROM messages GROUP BY from_id") {
		msgMap[asInt(r["from_id"])] = asInt(r["c"])
	}
	signMap := map[int64]int64{}
	for _, r := range queryMaps("SELECT user_id, COUNT(*) AS c FROM daily_signin GROUP BY user_id") {
		signMap[asInt(r["user_id"])] = asInt(r["c"])
	}
	pointMap := map[int64]int64{}
	for _, r := range queryMaps("SELECT user_id, balance FROM point_accounts") {
		pointMap[asInt(r["user_id"])] = asInt(r["balance"])
	}
	users := queryMaps("SELECT id, username, nickname, created_at FROM users")
	out := []map[string]any{}
	for _, u := range users {
		uid := asInt(u["id"])
		if onlyUninitialized && inited[uid] {
			continue
		}
		created := asInt(u["created_at"])
		if created == 0 {
			created = now
		}
		days := (now - created) / 86400000
		if days < 0 {
			days = 0
		}
		regExp := days * 2
		if regExp > 300 {
			regExp = 300
		}
		msgCount := msgMap[uid]
		msgExp := msgCount
		if msgExp > 800 {
			msgExp = 800
		}
		signinCount := signMap[uid]
		signinExp := signinCount * 10
		points := pointMap[uid]
		if points < 0 {
			points = 0
		}
		exp := regExp + msgExp + signinExp + points
		out = append(out, map[string]any{
			"userId": uid, "username": asStr(u["username"]), "nickname": asStr(u["nickname"]),
			"regDays": days, "regExp": regExp,
			"msgCount": msgCount, "msgExp": msgExp,
			"signinCount": signinCount, "signinExp": signinExp,
			"points": points, "pointsExp": points, "exp": exp,
			"level": levelOfWith(exp, th),
		})
	}
	return out
}

func levelInitApply() map[string]any {
	rows := levelInitPreview(true)
	applied := int64(0)
	now := nowMs()
	for _, r := range rows {
		uid := asInt(r["userId"])
		exp := asInt(r["exp"])
		if exp > 0 {
			levelApplyDelta(uid, exp, "init", "", "老用户折算初始化")
		} else {
			execSQL("INSERT OR IGNORE INTO user_exp (user_id, exp, updated_at) VALUES (?, 0, ?)", uid, now)
		}
		applied++
	}
	if applied > 0 {
		setSetting("level_init_at", strconv.FormatInt(nowMs(), 10))
	}
	return map[string]any{"applied": applied, "users": rows}
}

func levelResolveUser(payload map[string]any) (int64, bool) {
	uid := asInt(payload["userId"])
	if uid == 0 {
		name := strings.TrimSpace(asStr(payload["username"]))
		var row map[string]any
		if name != "" {
			row = queryMap("SELECT id FROM users WHERE username = ?", name)
		}
		if row == nil {
			return 0, false
		}
		uid = asInt(row["id"])
	}
	if queryMap("SELECT id FROM users WHERE id = ?", uid) == nil {
		return 0, false
	}
	return uid, true
}

// ============================================================ 路由

func registerLevelRoutes(a *App) {
	// ---------------- 用户侧 ----------------
	a.mux.HandleFunc("GET /api/level/me", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		cfg := levelLoadConfig()
		info := levelInfo(expOf(asInt(u["id"])), cfg.Thresholds)
		out := map[string]any{
			"ok": true, "enabled": cfg.Enabled, "thresholds": cfg.Thresholds,
			"sources": levelPublicSources(cfg),
		}
		for k, v := range info {
			out[k] = v
		}
		okJSON(w, out)
	})

	a.mux.HandleFunc("GET /api/level/logs", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		uid := asInt(u["id"])
		limit := pointsQueryInt(r, "limit", 30)
		if limit < 1 {
			limit = 1
		}
		if limit > 100 {
			limit = 100
		}
		offset := pointsQueryInt(r, "offset", 0)
		if offset < 0 {
			offset = 0
		}
		logs := []map[string]any{}
		for _, row := range queryMaps("SELECT * FROM exp_logs WHERE user_id = ? ORDER BY id DESC LIMIT ? OFFSET ?", uid, limit, offset) {
			source := asStr(row["source"])
			title := levelSourceNames[source]
			if title == "" {
				title = "经验变动"
			}
			logs = append(logs, map[string]any{
				"id": asInt(row["id"]), "delta": asInt(row["delta"]), "expAfter": asInt(row["exp_after"]),
				"source": source, "title": title, "ref": asStr(row["ref"]), "remark": asStr(row["remark"]),
				"createdAt": asInt(row["created_at"]),
			})
		}
		var total int64
		if m := queryMap("SELECT COUNT(*) AS c FROM exp_logs WHERE user_id = ?", uid); m != nil {
			total = asInt(m["c"])
		}
		okJSON(w, map[string]any{"ok": true, "total": total, "logs": logs})
	})

	a.mux.HandleFunc("GET /api/level/board", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		limit := pointsQueryInt(r, "limit", 20)
		if limit < 1 {
			limit = 1
		}
		if limit > 100 {
			limit = 100
		}
		cfg := levelLoadConfig()
		board := []map[string]any{}
		rows := queryMaps(`SELECT u.id, u.username, u.nickname, u.avatar, COALESCE(e.exp, 0) AS exp
			FROM users u LEFT JOIN user_exp e ON e.user_id = u.id
			WHERE u.is_active = 1 AND u.is_admin = 0
			ORDER BY exp DESC, u.id ASC LIMIT ?`, limit)
		for i, row := range rows {
			uid := asInt(row["id"])
			nickname := asStr(row["nickname"])
			if nickname == "" {
				nickname = asStr(row["username"])
			}
			board = append(board, map[string]any{
				"rank": i + 1, "userId": uid, "username": asStr(row["username"]),
				"nickname": nickname, "avatar": asStr(row["avatar"]),
				"exp": asInt(row["exp"]), "level": levelOfWith(asInt(row["exp"]), cfg.Thresholds),
				"isMe": uid == asInt(u["id"]),
			})
		}
		okJSON(w, map[string]any{"ok": true, "thresholds": cfg.Thresholds, "board": board})
	})

	// ---------------- 管理侧 ----------------
	a.mux.HandleFunc("GET /api/admin/level-config", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		cfg := levelLoadConfig()
		okJSON(w, map[string]any{
			"ok": true, "config": cfg, "sources": levelPublicSources(cfg), "initAt": levelInitAt(),
		})
	})

	a.mux.HandleFunc("POST /api/admin/level-config", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		cfg := levelSaveConfig(body)
		okJSON(w, map[string]any{"ok": true, "config": cfg, "sources": levelPublicSources(cfg)})
	})

	a.mux.HandleFunc("GET /api/admin/level-users", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		cfg := levelLoadConfig()
		limit := pointsQueryInt(r, "limit", 200)
		if limit < 1 {
			limit = 1
		}
		if limit > 500 {
			limit = 500
		}
		offset := pointsQueryInt(r, "offset", 0)
		if offset < 0 {
			offset = 0
		}
		where := ""
		params := []any{}
		if kw := strings.TrimSpace(r.URL.Query().Get("keyword")); kw != "" {
			where = "WHERE (u.username LIKE ? OR u.nickname LIKE ?)"
			like := "%" + kw + "%"
			params = append(params, like, like)
		}
		base := "FROM users u LEFT JOIN user_exp e ON e.user_id = u.id " + where
		args := append(append([]any{}, params...), limit, offset)
		users := []map[string]any{}
		rows := queryMaps(`SELECT u.id, u.username, u.nickname, u.avatar, u.is_admin, u.is_active, u.created_at,
			COALESCE(e.exp, 0) AS exp, e.updated_at AS exp_updated `+base+
			" ORDER BY exp DESC, u.id ASC LIMIT ? OFFSET ?", args...)
		for _, row := range rows {
			users = append(users, map[string]any{
				"id": asInt(row["id"]), "username": asStr(row["username"]), "nickname": asStr(row["nickname"]),
				"avatar": asStr(row["avatar"]), "isAdmin": asBool(row["is_admin"]),
				"active": asBool(row["is_active"]), "createdAt": asInt(row["created_at"]),
				"exp": asInt(row["exp"]), "level": levelOfWith(asInt(row["exp"]), cfg.Thresholds),
				"expUpdated": asInt(row["exp_updated"]),
			})
		}
		var total int64
		if m := queryMap("SELECT COUNT(*) AS c "+base, params...); m != nil {
			total = asInt(m["c"])
		}
		okJSON(w, map[string]any{"ok": true, "total": total, "thresholds": cfg.Thresholds, "users": users})
	})

	a.mux.HandleFunc("POST /api/admin/level-exp", func(w http.ResponseWriter, r *http.Request) {
		admin, ok := a.requireAdmin(w, r)
		if !ok {
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		uid, ok := levelResolveUser(body)
		if !ok {
			fail(w, 404, "用户不存在")
			return
		}
		delta, okDelta := pointsBodyInt(body["delta"])
		if !okDelta {
			fail(w, 400, "请填写经验变动数量")
			return
		}
		if delta == 0 {
			fail(w, 400, "经验变动不能为 0")
			return
		}
		if delta > 100_000_000 || delta < -100_000_000 {
			fail(w, 400, "单次调整幅度过大")
			return
		}
		remark := truncateRunes(strings.TrimSpace(asStr(body["remark"])), 100)
		if remark == "" {
			remark = "管理员调整"
		}
		adminName := asStr(admin["username"])
		if adminName == "" {
			adminName = "admin"
		}
		info := levelAdjust(uid, delta, "admin", adminName, remark)
		out := map[string]any{"ok": true, "userId": uid}
		for k, v := range info {
			out[k] = v
		}
		okJSON(w, out)
	})

	a.mux.HandleFunc("POST /api/admin/level-init", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		if levelTruthy(body["preview"]) {
			rows := levelInitPreview(true)
			okJSON(w, map[string]any{
				"ok": true, "count": len(rows), "users": rows, "initAt": levelInitAt(),
			})
			return
		}
		res := levelInitApply()
		out := map[string]any{"ok": true}
		for k, v := range res {
			out[k] = v
		}
		out["initAt"] = levelInitAt()
		okJSON(w, out)
	})
}
