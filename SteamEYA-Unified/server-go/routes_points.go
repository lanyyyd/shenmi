package main

import (
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	pointsMaxItemImage = 2 << 20
	pointsMaxOrderFile = 50 << 20
)

var (
	pointsItemImgExts = map[string]bool{
		".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".bmp": true,
	}
	pointsOrderImgExts = map[string]bool{
		".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".bmp": true,
	}
	pointsOrderVideoExts = map[string]bool{
		".mp4": true, ".webm": true, ".mov": true, ".m4v": true, ".mkv": true, ".avi": true,
	}
)

var pointsLogTypes = map[string]string{
	"signin": "每日签到", "redeem": "兑换商品", "transfer_in": "收到转账",
	"transfer_out": "转出积分", "admin": "系统调整",
	"gacha": "抽卡", "redpacket_send": "发红包",
	"redpacket_grab": "抢红包", "redpacket_refund": "红包退回",
}

var pointsOrderStatusNames = map[string]string{"redeemed": "待兑现", "issued": "已兑现"}

var pointsWeekdays = []rune("一二三四五六日")

// ---------- 小工具 ----------

func pointsSigninConfig() map[string]int64 {
	def := map[string]int64{"min": 1, "max": 10}
	raw := getSetting("signin_config")
	if strings.TrimSpace(raw) == "" {
		return def
	}
	var cfg struct {
		Min *int64 `json:"min"`
		Max *int64 `json:"max"`
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return def
	}
	lo, hi := int64(1), int64(10)
	if cfg.Min != nil {
		lo = *cfg.Min
	}
	if cfg.Max != nil {
		hi = *cfg.Max
	}
	if lo < 0 || hi < lo {
		return def
	}
	return map[string]int64{"min": lo, "max": hi}
}

func pointsBalance(userID int64) int64 {
	m := queryMap("SELECT balance FROM point_accounts WHERE user_id = ?", userID)
	if m == nil {
		return 0
	}
	return asInt(m["balance"])
}

func pointsAdd(userID, delta int64, typ, ref, remark string) int64 {
	now := nowMs()
	if queryMap("SELECT user_id FROM point_accounts WHERE user_id = ?", userID) != nil {
		execUpdate("UPDATE point_accounts SET balance = balance + ?, updated_at = ? WHERE user_id = ?", delta, now, userID)
	} else {
		execSQL("INSERT INTO point_accounts (user_id, balance, updated_at) VALUES (?, ?, ?)", userID, delta, now)
	}
	balance := pointsBalance(userID)
	execSQL("INSERT INTO point_logs (user_id, delta, balance_after, type, ref, remark, created_at) VALUES (?,?,?,?,?,?,?)",
		userID, delta, balance, typ, ref, remark, now)
	return balance
}

// pointsBodyInt 把 JSON 里的数值/字符串转成整数；缺失或类型不合法时返回 false。
func pointsBodyInt(v any) (int64, bool) {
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
		if err != nil {
			return 0, false
		}
		return n, true
	}
	return 0, false
}

func pointsQueryInt(r *http.Request, key string, def int64) int64 {
	if v := strings.TrimSpace(r.URL.Query().Get(key)); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			return n
		}
	}
	return def
}

func pointsSigninDays(userID int64, days int) []map[string]any {
	today := bjNow()
	start := today.AddDate(0, 0, -(days - 1)).Format("2006-01-02")
	got := map[string]int64{}
	for _, row := range queryMaps("SELECT day, points FROM daily_signin WHERE user_id = ? AND day >= ?", userID, start) {
		got[asStr(row["day"])] = asInt(row["points"])
	}
	todayStr := today.Format("2006-01-02")
	out := make([]map[string]any, 0, days)
	for i := days - 1; i >= 0; i-- {
		d := today.AddDate(0, 0, -i)
		ds := d.Format("2006-01-02")
		status := "missed"
		if _, ok := got[ds]; ok {
			status = "signed"
		} else if ds == todayStr {
			status = "pending"
		}
		wd := (int(d.Weekday()) + 6) % 7
		out = append(out, map[string]any{
			"day": ds, "label": fmt.Sprintf("%d/%d", int(d.Month()), d.Day()),
			"weekday": string(pointsWeekdays[wd]),
			"points":  got[ds], "status": status, "today": ds == todayStr,
		})
	}
	return out
}

func pointsSigninStreak(userID int64) int64 {
	today := bjNow()
	got := map[string]bool{}
	for _, row := range queryMaps("SELECT day FROM daily_signin WHERE user_id = ?", userID) {
		got[asStr(row["day"])] = true
	}
	start := 0
	if !got[today.Format("2006-01-02")] {
		start = 1
	}
	streak := int64(0)
	for i := start; i < 400; i++ {
		if got[today.AddDate(0, 0, -i).Format("2006-01-02")] {
			streak++
		} else {
			break
		}
	}
	return streak
}

func pointsGrantSigninExp(userID int64, day string, streak int64) {
	cfg := levelLoadConfig()
	spec := cfg.Sources["signin"]
	need := int64(0)
	mult := 1.0
	if spec != nil {
		need = levelSpecInt(spec, "streakDays")
		mult = levelSpecFloat(spec, "streakMultiplier", 1.0)
	}
	if need <= 0 || streak < need {
		mult = 1.0
	}
	_ = levelGrant(userID, "signin", day, "每日签到", mult)
}

func pointsItemOut(row map[string]any, withAdmin bool) map[string]any {
	stock := int64(-1)
	if row["stock"] != nil {
		stock = asInt(row["stock"])
	}
	out := map[string]any{
		"id":          asInt(row["id"]),
		"name":        asStr(row["name"]),
		"description": asStr(row["description"]),
		"image":       asStr(row["image_path"]),
		"price":       asInt(row["price"]),
		"stock":       stock,
		"createdAt":   asInt(row["created_at"]),
	}
	if withAdmin {
		out["active"] = asBool(row["active"])
	}
	return out
}

func pointsSaveItemImage(a *App, r *http.Request) (string, int, string) {
	file, hdr, err := r.FormFile("file")
	if err != nil || hdr == nil || hdr.Filename == "" {
		return "", 0, ""
	}
	defer file.Close()
	ext := strings.ToLower(filepath.Ext(hdr.Filename))
	if !pointsItemImgExts[ext] {
		return "", 400, "商品图片仅支持 png/jpg/gif/webp/bmp"
	}
	data, err := io.ReadAll(io.LimitReader(file, pointsMaxItemImage+1))
	if err != nil {
		return "", 400, "读取图片失败"
	}
	if len(data) > pointsMaxItemImage {
		return "", 413, "商品图片需 2MB 以内"
	}
	name := fmt.Sprintf("%d-%s%s", nowMs(), randomHex(6), ext)
	if err := os.WriteFile(filepath.Join(a.cfg.UploadDir, "points", name), data, 0o644); err != nil {
		return "", 500, "保存图片失败"
	}
	return "/uploads/points/" + name, 0, ""
}

func pointsOrderReply(rid int64) map[string]any {
	row := queryMap("SELECT * FROM point_order_replies WHERE redemption_id = ?", rid)
	files := []map[string]any{}
	for _, f := range queryMaps("SELECT * FROM point_order_files WHERE redemption_id = ? ORDER BY id", rid) {
		files = append(files, map[string]any{
			"id":        asInt(f["id"]),
			"kind":      asStr(f["kind"]),
			"url":       asStr(f["file_path"]),
			"name":      asStr(f["file_name"]),
			"size":      asInt(f["file_size"]),
			"createdAt": asInt(f["created_at"]),
		})
	}
	text := ""
	var updatedAt int64
	if row != nil {
		text = asStr(row["content"])
		updatedAt = asInt(row["updated_at"])
	}
	return map[string]any{"text": text, "updatedAt": updatedAt, "files": files}
}

func pointsOrderOut(row map[string]any) map[string]any {
	status := asStr(row["status"])
	if status == "" {
		status = "redeemed"
	}
	statusText := pointsOrderStatusNames[status]
	if statusText == "" {
		statusText = "待兑现"
	}
	return map[string]any{
		"id":         asInt(row["id"]),
		"itemId":     asInt(row["item_id"]),
		"itemName":   asStr(row["item_name"]),
		"price":      asInt(row["price"]),
		"status":     status,
		"statusText": statusText,
		"createdAt":  asInt(row["created_at"]),
		"reply":      pointsOrderReply(asInt(row["id"])),
	}
}

func pointsOrderWithUser(row map[string]any) map[string]any {
	d := pointsOrderOut(row)
	username := asStr(row["username"])
	if username == "" {
		username = "（已注销用户）"
	}
	d["userId"] = asInt(row["user_id"])
	d["username"] = username
	d["nickname"] = asStr(row["nickname"])
	return d
}

func pointsSaveOrderFiles(a *App, r *http.Request, rid int64, now int64) (int, int, string) {
	if r.MultipartForm == nil {
		return 0, 0, ""
	}
	saved := 0
	for _, hdr := range r.MultipartForm.File["files"] {
		if hdr == nil || hdr.Filename == "" {
			continue
		}
		ext := strings.ToLower(filepath.Ext(hdr.Filename))
		if len(ext) > 12 {
			ext = ext[:12]
		}
		ctype := strings.ToLower(hdr.Header.Get("Content-Type"))
		var kind string
		if pointsOrderImgExts[ext] || strings.HasPrefix(ctype, "image/") {
			kind = "image"
		} else if pointsOrderVideoExts[ext] || strings.HasPrefix(ctype, "video/") {
			kind = "video"
		} else {
			return saved, 400, "只支持图片或视频：" + hdr.Filename
		}
		f, err := hdr.Open()
		if err != nil {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(f, pointsMaxOrderFile+1))
		_ = f.Close()
		if err != nil {
			continue
		}
		if len(data) == 0 {
			continue
		}
		if len(data) > pointsMaxOrderFile {
			return saved, 413, "文件超过 50MB：" + hdr.Filename
		}
		name := fmt.Sprintf("%d-%s%s", nowMs(), randomHex(6), ext)
		if err := os.WriteFile(filepath.Join(a.cfg.UploadDir, "orders", name), data, 0o644); err != nil {
			return saved, 500, "保存文件失败"
		}
		execSQL(`INSERT INTO point_order_files (redemption_id, kind, file_path, file_name, file_size, created_at)
			VALUES (?,?,?,?,?,?)`, rid, kind, "/uploads/orders/"+name, hdr.Filename, len(data), now)
		saved++
	}
	return saved, 0, ""
}

// 订单列表公共 SQL 拼装（管理端筛选）
func pointsOrderWhere(status, keyword string) (string, []any) {
	where := []string{}
	params := []any{}
	if status == "redeemed" || status == "issued" {
		where = append(where, "r.status = ?")
		params = append(params, status)
	}
	kw := strings.TrimSpace(keyword)
	if kw != "" {
		where = append(where, "(u.username LIKE ? OR u.nickname LIKE ? OR r.item_name LIKE ?)")
		like := "%" + kw + "%"
		params = append(params, like, like, like)
	}
	if len(where) == 0 {
		return "", params
	}
	return " WHERE " + strings.Join(where, " AND "), params
}

func registerPointsRoutes(a *App) {
	// ---------------- 用户侧 ----------------
	a.mux.HandleFunc("POST /api/points/signin", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		uid := asInt(u["id"])
		day := bjDay()
		result := func(points int64, already bool, streak int64) map[string]any {
			return map[string]any{
				"ok": true, "already": already, "points": points,
				"balance": pointsBalance(uid), "streak": streak,
				"days": pointsSigninDays(uid, 7),
			}
		}
		if queryMap("SELECT user_id FROM daily_signin WHERE user_id = ? AND day = ?", uid, day) != nil {
			okJSON(w, result(0, true, pointsSigninStreak(uid)))
			return
		}
		cfg := pointsSigninConfig()
		points := cfg["min"]
		if span := cfg["max"] - cfg["min"]; span > 0 {
			points += rand.Int64N(span + 1)
		}
		if _, err := db.Exec("INSERT INTO daily_signin (user_id, day, points, created_at) VALUES (?,?,?,?)",
			uid, day, points, nowMs()); err != nil {
			okJSON(w, result(0, true, pointsSigninStreak(uid)))
			return
		}
		pointsAdd(uid, points, "signin", day, "每日签到")
		streak := pointsSigninStreak(uid)
		pointsGrantSigninExp(uid, day, streak)
		okJSON(w, result(points, false, streak))
	})

	a.mux.HandleFunc("GET /api/points/signin-week", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		uid := asInt(u["id"])
		signedToday := queryMap("SELECT user_id FROM daily_signin WHERE user_id = ? AND day = ?", uid, bjDay()) != nil
		okJSON(w, map[string]any{
			"ok": true, "days": pointsSigninDays(uid, 7), "streak": pointsSigninStreak(uid),
			"balance": pointsBalance(uid), "signedToday": signedToday,
		})
	})

	a.mux.HandleFunc("GET /api/points/me", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		uid := asInt(u["id"])
		day := bjDay()
		signed := queryMap("SELECT points FROM daily_signin WHERE user_id = ? AND day = ?", uid, day)
		okJSON(w, map[string]any{
			"ok": true, "balance": pointsBalance(uid), "signedToday": signed != nil, "day": day,
			"streak": pointsSigninStreak(uid), "days": pointsSigninDays(uid, 7),
		})
	})

	a.mux.HandleFunc("GET /api/points/logs", func(w http.ResponseWriter, r *http.Request) {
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
		for _, row := range queryMaps("SELECT * FROM point_logs WHERE user_id = ? ORDER BY id DESC LIMIT ? OFFSET ?", uid, limit, offset) {
			typ := asStr(row["type"])
			title := pointsLogTypes[typ]
			if title == "" {
				title = "积分变动"
			}
			logs = append(logs, map[string]any{
				"id": asInt(row["id"]), "delta": asInt(row["delta"]), "balanceAfter": asInt(row["balance_after"]),
				"type": typ, "title": title, "ref": asStr(row["ref"]), "remark": asStr(row["remark"]),
				"createdAt": asInt(row["created_at"]),
			})
		}
		var total int64
		if m := queryMap("SELECT COUNT(*) AS c FROM point_logs WHERE user_id = ?", uid); m != nil {
			total = asInt(m["c"])
		}
		okJSON(w, map[string]any{"ok": true, "total": total, "logs": logs})
	})

	a.mux.HandleFunc("GET /api/points/items", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		items := []map[string]any{}
		for _, row := range queryMaps("SELECT * FROM point_items WHERE active = 1 ORDER BY id DESC") {
			items = append(items, pointsItemOut(row, false))
		}
		okJSON(w, map[string]any{"ok": true, "balance": pointsBalance(asInt(u["id"])), "items": items})
	})

	a.mux.HandleFunc("POST /api/points/redeem", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		uid := asInt(u["id"])
		iid := asInt(body["itemId"])
		item := queryMap("SELECT * FROM point_items WHERE id = ? AND active = 1", iid)
		if item == nil {
			fail(w, 404, "商品不存在或已下架")
			return
		}
		if asInt(item["stock"]) == 0 {
			fail(w, 400, "库存不足")
			return
		}
		price := asInt(item["price"])
		if pointsBalance(uid) < price {
			fail(w, 400, "积分不足")
			return
		}
		balance := pointsAdd(uid, -price, "redeem", asStr(item["name"]), "兑换商品")
		if asInt(item["stock"]) > 0 {
			execUpdate("UPDATE point_items SET stock = stock - 1 WHERE id = ? AND stock > 0", iid)
		}
		rid := execSQL(`INSERT INTO point_redemptions (user_id, item_id, item_name, price, status, created_at)
			VALUES (?,?,?,?, 'redeemed', ?)`, uid, iid, asStr(item["name"]), price, nowMs())
		_ = levelGrant(uid, "redeem", asStr(item["name"]), "兑换商品", 1.0)
		okJSON(w, map[string]any{"ok": true, "balance": balance, "redemptionId": rid})
	})

	a.mux.HandleFunc("POST /api/points/transfer", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		uid := asInt(u["id"])
		amount := asInt(body["amount"])
		to := strings.TrimSpace(asStr(body["to"]))
		remark := truncateRunes(asStr(body["remark"]), 200)
		if amount <= 0 {
			fail(w, 400, "转账积分需大于 0")
			return
		}
		if to == "" {
			fail(w, 400, "请填写对方用户名或昵称")
			return
		}
		target := queryMap("SELECT * FROM users WHERE username = ?", to)
		if target == nil {
			target = queryMap("SELECT * FROM users WHERE nickname = ?", to)
		}
		if target == nil {
			fail(w, 404, "对方用户不存在")
			return
		}
		if asInt(target["id"]) == uid {
			fail(w, 400, "不能给自己转账")
			return
		}
		if target["is_active"] != nil && !asBool(target["is_active"]) {
			fail(w, 400, "对方账号不可用")
			return
		}
		if pointsBalance(uid) < amount {
			fail(w, 400, "积分不足")
			return
		}
		rm := remark
		if rm == "" {
			rm = "转账"
		}
		balance := pointsAdd(uid, -amount, "transfer_out", asStr(target["username"]), rm)
		pointsAdd(asInt(target["id"]), amount, "transfer_in", asStr(u["username"]), rm)
		_ = levelGrant(uid, "transfer", asStr(target["username"]), "转账", 1.0)
		okJSON(w, map[string]any{"ok": true, "balance": balance})
	})

	a.mux.HandleFunc("GET /api/points/orders", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		uid := asInt(u["id"])
		limit := pointsQueryInt(r, "limit", 50)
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
		orders := []map[string]any{}
		for _, row := range queryMaps("SELECT * FROM point_redemptions WHERE user_id = ? ORDER BY id DESC LIMIT ? OFFSET ?", uid, limit, offset) {
			orders = append(orders, pointsOrderOut(row))
		}
		var total int64
		if m := queryMap("SELECT COUNT(*) AS c FROM point_redemptions WHERE user_id = ?", uid); m != nil {
			total = asInt(m["c"])
		}
		okJSON(w, map[string]any{"ok": true, "total": total, "balance": pointsBalance(uid), "orders": orders})
	})

	// ---------------- 管理侧 ----------------
	a.mux.HandleFunc("GET /api/admin/signin-config", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		cfg := pointsSigninConfig()
		okJSON(w, map[string]any{"ok": true, "min": cfg["min"], "max": cfg["max"]})
	})

	a.mux.HandleFunc("POST /api/admin/signin-config", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		lo := asInt(body["min"])
		hi := asInt(body["max"])
		if lo < 0 || hi < 0 || lo > hi {
			fail(w, 400, "随机积分区间不合法")
			return
		}
		setSetting("signin_config", adminJSONString(map[string]any{"min": lo, "max": hi}))
		cfg := pointsSigninConfig()
		okJSON(w, map[string]any{"ok": true, "min": cfg["min"], "max": cfg["max"]})
	})

	a.mux.HandleFunc("GET /api/admin/point-items", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		items := []map[string]any{}
		for _, row := range queryMaps("SELECT * FROM point_items ORDER BY id DESC") {
			items = append(items, pointsItemOut(row, true))
		}
		okJSON(w, map[string]any{"ok": true, "items": items})
	})

	a.mux.HandleFunc("POST /api/admin/point-items", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		if err := r.ParseMultipartForm(4 << 20); err != nil {
			fail(w, 400, "上传失败：无法解析表单")
			return
		}
		name := strings.TrimSpace(r.FormValue("name"))
		if name == "" {
			fail(w, 400, "请填写商品名")
			return
		}
		description := r.FormValue("description")
		price := asInt(r.FormValue("price"))
		stock := asInt(r.FormValue("stock"))
		if stock == 0 && r.FormValue("stock") == "" {
			stock = -1
		}
		image, status, msg := pointsSaveItemImage(a, r)
		if status != 0 {
			fail(w, status, msg)
			return
		}
		if price < 0 {
			price = 0
		}
		iid := execSQL(`INSERT INTO point_items (name, description, image_path, price, stock, active, created_at)
			VALUES (?,?,?,?,?,1,?)`, name, description, image, price, stock, nowMs())
		okJSON(w, map[string]any{"ok": true, "id": iid})
	})

	a.mux.HandleFunc("POST /api/admin/point-items/update", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		if err := r.ParseMultipartForm(4 << 20); err != nil {
			fail(w, 400, "上传失败：无法解析表单")
			return
		}
		iid := asInt(r.FormValue("id"))
		item := queryMap("SELECT * FROM point_items WHERE id = ?", iid)
		if item == nil {
			fail(w, 404, "商品不存在")
			return
		}
		name := strings.TrimSpace(r.FormValue("name"))
		description := r.FormValue("description")
		price := asInt(r.FormValue("price"))
		stock := asInt(r.FormValue("stock"))
		if r.FormValue("stock") == "" {
			stock = -1
		}
		activeRaw := r.FormValue("active")
		if activeRaw == "" {
			activeRaw = "1"
		}
		image := asStr(item["image_path"])
		newImage, status, msg := pointsSaveItemImage(a, r)
		if status != 0 {
			fail(w, status, msg)
			return
		}
		if newImage != "" {
			image = newImage
		}
		if price < 0 {
			price = 0
		}
		active := int64(0)
		if activeRaw == "1" || activeRaw == "true" || activeRaw == "True" {
			active = 1
		}
		execUpdate("UPDATE point_items SET name=?, description=?, image_path=?, price=?, stock=?, active=? WHERE id=?",
			name, description, image, price, stock, active, iid)
		okJSON(w, map[string]any{"ok": true})
	})

	a.mux.HandleFunc("DELETE /api/admin/point-items/{iid}", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		iid := parseIntSafe(r.PathValue("iid"))
		if queryMap("SELECT id FROM point_items WHERE id = ?", iid) == nil {
			fail(w, 404, "商品不存在")
			return
		}
		execUpdate("UPDATE point_items SET active = 0 WHERE id = ?", iid)
		okJSON(w, map[string]any{"ok": true})
	})

	a.mux.HandleFunc("GET /api/admin/orders", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		limit := pointsQueryInt(r, "limit", 100)
		if limit < 1 {
			limit = 1
		}
		if limit > 200 {
			limit = 200
		}
		offset := pointsQueryInt(r, "offset", 0)
		if offset < 0 {
			offset = 0
		}
		sqlWhere, params := pointsOrderWhere(r.URL.Query().Get("status"), r.URL.Query().Get("keyword"))
		base := "FROM point_redemptions r LEFT JOIN users u ON u.id = r.user_id " + sqlWhere
		args := append(append([]any{}, params...), limit, offset)
		orders := []map[string]any{}
		for _, row := range queryMaps("SELECT r.*, u.username AS username, u.nickname AS nickname "+base+
			" ORDER BY r.id DESC LIMIT ? OFFSET ?", args...) {
			orders = append(orders, pointsOrderWithUser(row))
		}
		var total, pending int64
		if m := queryMap("SELECT COUNT(*) AS c "+base, params...); m != nil {
			total = asInt(m["c"])
		}
		if m := queryMap("SELECT COUNT(*) AS c FROM point_redemptions WHERE status <> 'issued'"); m != nil {
			pending = asInt(m["c"])
		}
		okJSON(w, map[string]any{"ok": true, "total": total, "pending": pending, "orders": orders})
	})

	a.mux.HandleFunc("POST /api/admin/orders/fulfill", func(w http.ResponseWriter, r *http.Request) {
		admin, ok := a.requireAdmin(w, r)
		if !ok {
			return
		}
		if err := r.ParseMultipartForm(64 << 20); err != nil {
			fail(w, 400, "上传失败：无法解析表单")
			return
		}
		rid := asInt(r.FormValue("redemptionId"))
		row := queryMap(`SELECT r.*, u.username AS username, u.nickname AS nickname
			FROM point_redemptions r LEFT JOIN users u ON u.id = r.user_id WHERE r.id = ?`, rid)
		if row == nil {
			fail(w, 404, "订单不存在")
			return
		}
		now := nowMs()
		saved, status, msg := pointsSaveOrderFiles(a, r, rid, now)
		if status != 0 {
			fail(w, status, msg)
			return
		}
		content := truncateRunes(strings.TrimSpace(r.FormValue("text")), 4000)
		if queryMap("SELECT redemption_id FROM point_order_replies WHERE redemption_id = ?", rid) != nil {
			execUpdate("UPDATE point_order_replies SET content = ?, admin_id = ?, updated_at = ? WHERE redemption_id = ?",
				content, asInt(admin["id"]), now, rid)
		} else {
			execSQL(`INSERT INTO point_order_replies (redemption_id, content, admin_id, created_at, updated_at)
				VALUES (?,?,?,?,?)`, rid, content, asInt(admin["id"]), now, now)
		}
		execUpdate("UPDATE point_redemptions SET status = 'issued' WHERE id = ?", rid)
		fresh := queryMap(`SELECT r.*, u.username AS username, u.nickname AS nickname
			FROM point_redemptions r LEFT JOIN users u ON u.id = r.user_id WHERE r.id = ?`, rid)
		okJSON(w, map[string]any{"ok": true, "savedFiles": saved, "order": pointsOrderWithUser(fresh)})
	})

	a.mux.HandleFunc("DELETE /api/admin/orders/files/{fid}", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		fid := parseIntSafe(r.PathValue("fid"))
		row := queryMap("SELECT * FROM point_order_files WHERE id = ?", fid)
		if row == nil {
			fail(w, 404, "文件不存在")
			return
		}
		name := filepath.Base(asStr(row["file_path"]))
		if name != "" && name != "." && name != "/" {
			_ = os.Remove(filepath.Join(a.cfg.UploadDir, "orders", name))
		}
		execUpdate("DELETE FROM point_order_files WHERE id = ?", fid)
		okJSON(w, map[string]any{"ok": true})
	})

	a.mux.HandleFunc("POST /api/admin/points/adjust", func(w http.ResponseWriter, r *http.Request) {
		admin, ok := a.requireAdmin(w, r)
		if !ok {
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		uid := asInt(body["userId"])
		if uid == 0 {
			name := strings.TrimSpace(asStr(body["username"]))
			var row map[string]any
			if name != "" {
				row = queryMap("SELECT id FROM users WHERE username = ?", name)
			}
			if row == nil {
				fail(w, 404, "用户不存在")
				return
			}
			uid = asInt(row["id"])
		}
		if queryMap("SELECT id FROM users WHERE id = ?", uid) == nil {
			fail(w, 404, "用户不存在")
			return
		}
		delta, okDelta := pointsBodyInt(body["delta"])
		if !okDelta {
			fail(w, 400, "请填写积分变动数量")
			return
		}
		if delta == 0 {
			fail(w, 400, "积分变动不能为 0")
			return
		}
		if delta > 10_000_000 || delta < -10_000_000 {
			fail(w, 400, "单次调整幅度过大")
			return
		}
		if pointsBalance(uid)+delta < 0 {
			fail(w, 400, "调整后余额不能为负数")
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
		balance := pointsAdd(uid, delta, "admin", adminName, remark)
		okJSON(w, map[string]any{"ok": true, "userId": uid, "delta": delta, "balance": balance})
	})
}
