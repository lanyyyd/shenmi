package main

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ============================================================ 「今天吃点啥」基础设施

const eatMaxImg = 8 * 1024 * 1024

var eatImgExts = map[string]bool{
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".bmp": true,
}

// ---------- 小工具 ----------

func eatFloatOr(v any, def float64) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case string:
		var f float64
		if _, err := fmt.Sscanf(strings.TrimSpace(x), "%g", &f); err == nil {
			return f
		}
	case nil:
		return def
	}
	return def
}

func eatToInt(v any) (int64, bool) {
	switch x := v.(type) {
	case float64:
		return int64(x), true
	case int:
		return int64(x), true
	case int64:
		return x, true
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		if err == nil {
			return n, true
		}
	}
	return 0, false
}

// eatOptInt 对应 Python 的 _to_int(v, None)。
func eatOptInt(v any) (int64, bool) {
	if v == nil {
		return 0, false
	}
	return eatToInt(v)
}

func eatJSONString(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}

// eatNum 返回可直接 JSON 序列化的数值（nil 保持 nil）。
func eatNum(v any) any {
	if v == nil {
		return nil
	}
	return eatFloatOr(v, 0)
}

// ---------- 店铺 / 菜品输出结构 ----------

func eatStoreRating(storeID int64) (any, int64) {
	row := queryMap("SELECT AVG(r.rating) AS a, COUNT(r.rating) AS c FROM eat_reviews r "+
		"JOIN eat_dishes d ON d.id = r.dish_id WHERE d.store_id = ? AND r.rating IS NOT NULL", storeID)
	if row == nil {
		return nil, 0
	}
	cnt := asInt(row["c"])
	if row["a"] == nil {
		return nil, cnt
	}
	avg := math.Round(eatFloatOr(row["a"], 0)*10) / 10
	return avg, cnt
}

func eatRecommended(storeID int64, limit int64) []map[string]any {
	rows := queryMaps("SELECT d.id, d.name, d.price, d.image, COUNT(r.id) AS cnt FROM eat_dishes d "+
		"LEFT JOIN eat_reviews r ON r.dish_id = d.id "+
		"WHERE d.store_id = ? GROUP BY d.id ORDER BY cnt DESC, d.id ASC LIMIT ?", storeID, limit)
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		out = append(out, map[string]any{
			"id":       asInt(r["id"]),
			"name":     asStr(r["name"]),
			"price":    eatNum(r["price"]),
			"image":    asStr(r["image"]),
			"eatCount": asInt(r["cnt"]),
		})
	}
	return out
}

func eatImgStatus(row map[string]any) string {
	if row == nil {
		return ""
	}
	return asStr(row["image_status"])
}

func eatImgError(row map[string]any) string {
	if row == nil {
		return ""
	}
	return asStr(row["image_error"])
}

func eatStoreOut(s map[string]any) map[string]any {
	if s == nil {
		return map[string]any{}
	}
	sid := asInt(s["id"])
	rating, cnt := eatStoreRating(sid)
	return map[string]any{
		"id":          sid,
		"name":        asStr(s["name"]),
		"image":       asStr(s["image"]),
		"location":    asStr(s["location"]),
		"rating":      rating,
		"ratingCount": cnt,
		"ownerId":     s["owner_id"],
		"createdAt":   asInt(s["created_at"]),
		"recommend":   eatRecommended(sid, 3),
		"imageStatus": eatImgStatus(s),
		"imageError":  eatImgError(s),
	}
}

func eatDishOut(d map[string]any, store map[string]any) map[string]any {
	if d == nil {
		return map[string]any{}
	}
	cnt := asInt(queryMap("SELECT COUNT(*) AS c FROM eat_reviews WHERE dish_id = ?", asInt(d["id"]))["c"])
	o := map[string]any{
		"id":          asInt(d["id"]),
		"storeId":     asInt(d["store_id"]),
		"name":        asStr(d["name"]),
		"image":       asStr(d["image"]),
		"price":       eatNum(d["price"]),
		"eatCount":    cnt,
		"ownerId":     d["owner_id"],
		"createdAt":   asInt(d["created_at"]),
		"imageStatus": eatImgStatus(d),
		"imageError":  eatImgError(d),
	}
	if store != nil {
		o["storeName"] = asStr(store["name"])
		o["location"] = asStr(store["location"])
	}
	return o
}

// ---------- AI 配图辅助 ----------

func eatCancelJobs(kind string, targetID int64, reason string) {
	execUpdate("UPDATE ai_image_jobs SET status = 'canceled', error = ?, updated_at = ?, finished_at = ? "+
		"WHERE kind = ? AND target_id = ? AND status IN ('queued','running')",
		truncateRunes(reason, 200), nowMs(), nowMs(), kind, targetID)
}

func eatMarkUserImage(kind string, targetID int64) {
	table := "eat_dishes"
	if kind == "store" {
		table = "eat_stores"
	}
	execUpdate("UPDATE "+table+" SET image_status = '', image_error = '', image_source = 'user' WHERE id = ?", targetID)
	eatCancelJobs(kind, targetID, "用户已上传图片")
}

func eatTryEnqueue(kind string, targetID int64) {
	aiEnqueue(kind, targetID, false, "", false)
}

func eatQueueRegen(w http.ResponseWriter, kind string, targetID int64, payload map[string]any) {
	if !aiImageReady() {
		fail(w, 400, "AI 生图未启用或未配置，请先在后台开启")
		return
	}
	extra := truncateRunes(strings.TrimSpace(asStr(payload["extraPrompt"])), 300)
	jid := aiEnqueue(kind, targetID, true, extra, true)
	if jid == 0 {
		fail(w, 500, "创建生图任务失败")
		return
	}
	okJSON(w, map[string]any{"ok": true, "jobId": jid, "status": "queued"})
}

// ---------- 任务 ----------

func eatGlobalTask() map[string]any {
	return queryMap("SELECT * FROM eat_tasks WHERE owner_id IS NULL AND created_at >= ? ORDER BY id DESC LIMIT 1",
		bjDayStartMs())
}

func eatPersonalTask(uid int64) map[string]any {
	return queryMap("SELECT * FROM eat_tasks WHERE owner_id = ? AND created_at >= ? ORDER BY id DESC LIMIT 1",
		uid, bjDayStartMs())
}

func eatOverride(uid int64) bool {
	row := queryMap("SELECT override FROM eat_optout WHERE user_id = ?", uid)
	return row != nil && asBool(row["override"])
}

func eatSetOverride(uid int64, val bool) {
	n := int64(0)
	if val {
		n = 1
	}
	execSQL("INSERT INTO eat_optout (user_id, override, updated_at) VALUES (?,?,?) "+
		"ON CONFLICT(user_id) DO UPDATE SET override = excluded.override, updated_at = excluded.updated_at",
		uid, n, nowMs())
}

func eatMayEdit(row map[string]any, user User) bool {
	if asBool(user["is_admin"]) {
		return true
	}
	if row == nil {
		return false
	}
	return asInt(row["owner_id"]) == asInt(user["id"])
}

func eatTaskOut(t map[string]any) any {
	if t == nil {
		return nil
	}
	dish := queryMap("SELECT * FROM eat_dishes WHERE id = ?", asInt(t["dish_id"]))
	store := queryMap("SELECT * FROM eat_stores WHERE id = ?", asInt(t["store_id"]))
	var rating any
	if store != nil {
		rating, _ = eatStoreRating(asInt(t["store_id"]))
	}
	out := map[string]any{
		"id":        asInt(t["id"]),
		"ownerId":   t["owner_id"],
		"global":    t["owner_id"] == nil,
		"dishId":    asInt(t["dish_id"]),
		"storeId":   asInt(t["store_id"]),
		"dishName":  "",
		"dishImage": "",
		"price":     0,
		"storeName": "",
		"location":  "",
		"rating":    rating,
		"createdAt": asInt(t["created_at"]),
	}
	if dish != nil {
		out["dishName"] = asStr(dish["name"])
		out["dishImage"] = asStr(dish["image"])
		out["price"] = eatNum(dish["price"])
	}
	if store != nil {
		out["storeName"] = asStr(store["name"])
		out["location"] = asStr(store["location"])
	}
	return out
}

func eatSetTask(uid int64, dishRow map[string]any) map[string]any {
	ov := eatOverride(uid)
	var tid int64
	if ov {
		execUpdate("DELETE FROM eat_tasks WHERE owner_id = ?", uid)
		tid = execSQL("INSERT INTO eat_tasks (owner_id, dish_id, store_id, created_at) VALUES (?,?,?,?)",
			uid, asInt(dishRow["id"]), asInt(dishRow["store_id"]), nowMs())
	} else {
		execUpdate("DELETE FROM eat_tasks WHERE owner_id IS NULL")
		tid = execSQL("INSERT INTO eat_tasks (owner_id, dish_id, store_id, created_at) VALUES (?,?,?,?)",
			nil, asInt(dishRow["id"]), asInt(dishRow["store_id"]), nowMs())
	}
	return map[string]any{
		"ok":     true,
		"global": !ov,
		"task":   eatTaskOut(queryMap("SELECT * FROM eat_tasks WHERE id = ?", tid)),
	}
}

func eatCreateTask(uid int64, storeID int64) (map[string]any, bool) {
	var row map[string]any
	if storeID != 0 {
		row = queryMap("SELECT * FROM eat_dishes WHERE store_id = ? ORDER BY RANDOM() LIMIT 1", storeID)
	} else {
		row = queryMap("SELECT * FROM eat_dishes ORDER BY RANDOM() LIMIT 1")
	}
	if row == nil {
		return nil, false
	}
	return eatSetTask(uid, row), true
}

// ---------- 图片数组 ----------

func eatCleanImages(raw any) []string {
	out := []string{}
	var items []any
	switch x := raw.(type) {
	case []any:
		items = x
	case []string:
		for _, s := range x {
			items = append(items, s)
		}
	default:
		return out
	}
	if len(items) > 9 {
		items = items[:9]
	}
	for _, it := range items {
		s := truncateRunes(strings.TrimSpace(asStr(it)), 400)
		if strings.HasPrefix(s, "/uploads/") && !eatContains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

func eatContains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func eatReviewImages(r map[string]any) []string {
	raw := asStr(r["images"])
	imgs := []string{}
	if raw != "" {
		var parsed []any
		if json.Unmarshal([]byte(raw), &parsed) == nil {
			if len(parsed) > 9 {
				parsed = parsed[:9]
			}
			for _, x := range parsed {
				s := truncateRunes(strings.TrimSpace(asStr(x)), 400)
				if s != "" {
					imgs = append(imgs, s)
				}
			}
		}
	}
	if len(imgs) == 0 {
		single := truncateRunes(strings.TrimSpace(asStr(r["image"])), 400)
		if single != "" {
			imgs = []string{single}
		}
	}
	return imgs
}

// ---------- 评价输出 ----------

func eatReviewOut(r map[string]any, uid int64) map[string]any {
	author := queryMap("SELECT * FROM users WHERE id = ?", asInt(r["user_id"]))
	var dish, store map[string]any
	if asInt(r["dish_id"]) != 0 {
		dish = queryMap("SELECT * FROM eat_dishes WHERE id = ?", asInt(r["dish_id"]))
	}
	if asInt(r["store_id"]) != 0 {
		store = queryMap("SELECT * FROM eat_stores WHERE id = ?", asInt(r["store_id"]))
	}
	likeCount := asInt(queryMap("SELECT COUNT(*) AS c FROM eat_review_likes WHERE review_id = ?", asInt(r["id"]))["c"])
	liked := false
	if uid != 0 {
		liked = queryMap("SELECT 1 FROM eat_review_likes WHERE review_id = ? AND user_id = ?", asInt(r["id"]), uid) != nil
	}
	sameCount := asInt(queryMap("SELECT COUNT(*) AS c FROM eat_reviews WHERE parent_id = ?", asInt(r["id"]))["c"])
	guests := []any{}
	for _, g := range queryMaps("SELECT user_id FROM eat_review_guests WHERE review_id = ? ORDER BY user_id ASC", asInt(r["id"])) {
		gu := queryMap("SELECT * FROM users WHERE id = ?", asInt(g["user_id"]))
		if gu != nil {
			guests = append(guests, userPublic(gu))
		}
	}
	imgs := eatReviewImages(r)
	firstImg := ""
	if len(imgs) > 0 {
		firstImg = imgs[0]
	}
	var price any = 0
	var dishName, dishImage, storeName = "", "", ""
	if dish != nil {
		price = eatNum(dish["price"])
		dishName = asStr(dish["name"])
		dishImage = asStr(dish["image"])
	}
	if store != nil {
		storeName = asStr(store["name"])
	}
	authorOut := map[string]any{}
	if author != nil {
		authorOut = userPublic(author)
	}
	return map[string]any{
		"id":        asInt(r["id"]),
		"user":      authorOut,
		"storeId":   r["store_id"],
		"storeName": storeName,
		"dishId":    r["dish_id"],
		"dishName":  dishName,
		"price":     price,
		"dishImage": dishImage,
		"parentId":  r["parent_id"],
		"rating":    r["rating"],
		"comment":   asStr(r["comment"]),
		"image":     firstImg,
		"images":    imgs,
		"createdAt": asInt(r["created_at"]),
		"guests":    guests,
		"likeCount": likeCount,
		"liked":     liked,
		"sameCount": sameCount,
	}
}

// ============================================================ 注册

func registerEatRoutes(a *App) {
	// ---------------- 店铺 / 菜品 ----------------

	a.mux.HandleFunc("GET /api/eat/stores", func(w http.ResponseWriter, r *http.Request) {
		rows := queryMaps("SELECT * FROM eat_stores ORDER BY id DESC")
		stores := make([]map[string]any, 0, len(rows))
		for _, s := range rows {
			stores = append(stores, eatStoreOut(s))
		}
		okJSON(w, map[string]any{"ok": true, "stores": stores})
	})

	a.mux.HandleFunc("GET /api/eat/stores/{store_id}", func(w http.ResponseWriter, r *http.Request) {
		s := queryMap("SELECT * FROM eat_stores WHERE id = ?", parseIntSafe(r.PathValue("store_id")))
		if s == nil {
			fail(w, 404, "店铺不存在")
			return
		}
		okJSON(w, map[string]any{"ok": true, "store": eatStoreOut(s)})
	})

	a.mux.HandleFunc("GET /api/eat/stores/{store_id}/dishes", func(w http.ResponseWriter, r *http.Request) {
		sid := parseIntSafe(r.PathValue("store_id"))
		s := queryMap("SELECT * FROM eat_stores WHERE id = ?", sid)
		if s == nil {
			fail(w, 404, "店铺不存在")
			return
		}
		rows := queryMaps("SELECT * FROM eat_dishes WHERE store_id = ? ORDER BY id ASC", sid)
		dishes := make([]map[string]any, 0, len(rows))
		for _, d := range rows {
			dishes = append(dishes, eatDishOut(d, s))
		}
		okJSON(w, map[string]any{"ok": true, "store": eatStoreOut(s), "dishes": dishes})
	})

	a.mux.HandleFunc("GET /api/eat/dishes", func(w http.ResponseWriter, r *http.Request) {
		rows := queryMaps("SELECT d.*, s.name AS sname, s.location AS sloc FROM eat_dishes d " +
			"LEFT JOIN eat_stores s ON s.id = d.store_id ORDER BY d.store_id ASC, d.id ASC")
		dishes := make([]map[string]any, 0, len(rows))
		for _, d := range rows {
			o := eatDishOut(d, nil)
			o["storeName"] = asStr(d["sname"])
			o["location"] = asStr(d["sloc"])
			dishes = append(dishes, o)
		}
		okJSON(w, map[string]any{"ok": true, "dishes": dishes})
	})

	a.mux.HandleFunc("POST /api/eat/stores", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		var payload map[string]any
		_ = readJSON(r, &payload)
		if payload == nil {
			payload = map[string]any{}
		}
		name := truncateRunes(strings.TrimSpace(asStr(payload["name"])), 60)
		if name == "" {
			fail(w, 400, "请填写店铺名")
			return
		}
		sid := execSQL("INSERT INTO eat_stores (name, image, location, owner_id, created_at) VALUES (?,?,?,?,?)",
			name, truncateRunes(asStr(payload["image"]), 400),
			truncateRunes(strings.TrimSpace(asStr(payload["location"])), 60), asInt(u["id"]), nowMs())
		eatTryEnqueue("store", sid)
		s := queryMap("SELECT * FROM eat_stores WHERE id = ?", sid)
		okJSON(w, map[string]any{"ok": true, "store": eatStoreOut(s)})
	})

	a.mux.HandleFunc("PUT /api/eat/stores/{store_id}", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		sid := parseIntSafe(r.PathValue("store_id"))
		s := queryMap("SELECT * FROM eat_stores WHERE id = ?", sid)
		if s == nil {
			fail(w, 404, "店铺不存在")
			return
		}
		if !eatMayEdit(s, u) {
			fail(w, 403, "无权修改该店铺")
			return
		}
		var payload map[string]any
		_ = readJSON(r, &payload)
		if payload == nil {
			payload = map[string]any{}
		}
		sets := []string{}
		vals := []any{}
		if _, has := payload["name"]; has {
			sets = append(sets, "name = ?")
			vals = append(vals, truncateRunes(strings.TrimSpace(asStr(payload["name"])), 60))
		}
		if _, has := payload["image"]; has {
			sets = append(sets, "image = ?")
			vals = append(vals, truncateRunes(asStr(payload["image"]), 400))
		}
		if _, has := payload["location"]; has {
			sets = append(sets, "location = ?")
			vals = append(vals, truncateRunes(strings.TrimSpace(asStr(payload["location"])), 60))
		}
		if len(sets) > 0 {
			execUpdate("UPDATE eat_stores SET "+strings.Join(sets, ", ")+" WHERE id = ?", append(vals, sid)...)
		}
		if _, has := payload["image"]; has && strings.TrimSpace(asStr(payload["image"])) != "" {
			eatMarkUserImage("store", sid)
		}
		s = queryMap("SELECT * FROM eat_stores WHERE id = ?", sid)
		okJSON(w, map[string]any{"ok": true, "store": eatStoreOut(s)})
	})

	a.mux.HandleFunc("POST /api/eat/stores/{store_id}/regen-image", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		sid := parseIntSafe(r.PathValue("store_id"))
		s := queryMap("SELECT * FROM eat_stores WHERE id = ?", sid)
		if s == nil {
			fail(w, 404, "店铺不存在")
			return
		}
		if !eatMayEdit(s, u) {
			fail(w, 403, "无权修改该店铺")
			return
		}
		var payload map[string]any
		_ = readJSON(r, &payload)
		if payload == nil {
			payload = map[string]any{}
		}
		eatQueueRegen(w, "store", sid, payload)
	})

	a.mux.HandleFunc("POST /api/eat/dishes/{dish_id}/regen-image", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		did := parseIntSafe(r.PathValue("dish_id"))
		d := queryMap("SELECT * FROM eat_dishes WHERE id = ?", did)
		if d == nil {
			fail(w, 404, "菜品不存在")
			return
		}
		if !eatMayEdit(d, u) {
			fail(w, 403, "无权修改该菜品")
			return
		}
		var payload map[string]any
		_ = readJSON(r, &payload)
		if payload == nil {
			payload = map[string]any{}
		}
		eatQueueRegen(w, "dish", did, payload)
	})

	a.mux.HandleFunc("GET /api/eat/image-status", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireUser(w, r); !ok {
			return
		}
		q := r.URL.Query()
		kind := q.Get("kind")
		table := ""
		if kind == "store" {
			table = "eat_stores"
		} else if kind == "dish" {
			table = "eat_dishes"
		}
		if table == "" {
			fail(w, 400, "参数错误")
			return
		}
		row := queryMap("SELECT image, image_status, image_error FROM "+table+" WHERE id = ?", parseIntSafe(q.Get("id")))
		if row == nil {
			fail(w, 404, "对象不存在")
			return
		}
		okJSON(w, map[string]any{
			"ok":     true,
			"image":  asStr(row["image"]),
			"status": asStr(row["image_status"]),
			"error":  asStr(row["image_error"]),
		})
	})

	a.mux.HandleFunc("DELETE /api/eat/stores/{store_id}", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		sid := parseIntSafe(r.PathValue("store_id"))
		s := queryMap("SELECT * FROM eat_stores WHERE id = ?", sid)
		if s == nil {
			fail(w, 404, "店铺不存在")
			return
		}
		if !eatMayEdit(s, u) {
			fail(w, 403, "无权删除该店铺")
			return
		}
		execUpdate("DELETE FROM eat_review_likes WHERE review_id IN (SELECT id FROM eat_reviews WHERE store_id = ?)", sid)
		execUpdate("DELETE FROM eat_review_guests WHERE review_id IN (SELECT id FROM eat_reviews WHERE store_id = ?)", sid)
		execUpdate("DELETE FROM eat_reviews WHERE store_id = ?", sid)
		execUpdate("DELETE FROM eat_dishes WHERE store_id = ?", sid)
		execUpdate("DELETE FROM eat_stores WHERE id = ?", sid)
		eatCancelJobs("store", sid, "店铺已删除")
		execUpdate("UPDATE ai_image_jobs SET status = 'canceled', error = '店铺已删除', updated_at = ?, "+
			"finished_at = ? WHERE kind = 'dish' AND status IN ('queued','running') "+
			"AND target_id NOT IN (SELECT id FROM eat_dishes)", nowMs(), nowMs())
		okJSON(w, map[string]any{"ok": true})
	})

	a.mux.HandleFunc("POST /api/eat/dishes", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		var payload map[string]any
		_ = readJSON(r, &payload)
		if payload == nil {
			payload = map[string]any{}
		}
		storeID, _ := eatOptInt(payload["storeId"])
		name := truncateRunes(strings.TrimSpace(asStr(payload["name"])), 60)
		if storeID == 0 || queryMap("SELECT id FROM eat_stores WHERE id = ?", storeID) == nil {
			fail(w, 400, "请选择所属店铺")
			return
		}
		if name == "" {
			fail(w, 400, "请填写菜品名")
			return
		}
		price := eatFloatOr(payload["price"], 0)
		did := execSQL("INSERT INTO eat_dishes (store_id, name, image, price, owner_id, created_at) VALUES (?,?,?,?,?,?)",
			storeID, name, truncateRunes(asStr(payload["image"]), 400), price, asInt(u["id"]), nowMs())
		eatTryEnqueue("dish", did)
		d := queryMap("SELECT * FROM eat_dishes WHERE id = ?", did)
		okJSON(w, map[string]any{"ok": true, "dish": eatDishOut(d, nil)})
	})

	a.mux.HandleFunc("PUT /api/eat/dishes/{dish_id}", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		did := parseIntSafe(r.PathValue("dish_id"))
		d := queryMap("SELECT * FROM eat_dishes WHERE id = ?", did)
		if d == nil {
			fail(w, 404, "菜品不存在")
			return
		}
		if !eatMayEdit(d, u) {
			fail(w, 403, "无权修改该菜品")
			return
		}
		var payload map[string]any
		_ = readJSON(r, &payload)
		if payload == nil {
			payload = map[string]any{}
		}
		sets := []string{}
		vals := []any{}
		if _, has := payload["name"]; has {
			sets = append(sets, "name = ?")
			vals = append(vals, truncateRunes(strings.TrimSpace(asStr(payload["name"])), 60))
		}
		if _, has := payload["image"]; has {
			sets = append(sets, "image = ?")
			vals = append(vals, truncateRunes(asStr(payload["image"]), 400))
		}
		if _, has := payload["price"]; has {
			sets = append(sets, "price = ?")
			vals = append(vals, eatFloatOr(payload["price"], 0))
		}
		if _, has := payload["storeId"]; has {
			if sid, ok := eatOptInt(payload["storeId"]); ok && sid != 0 && queryMap("SELECT id FROM eat_stores WHERE id = ?", sid) != nil {
				sets = append(sets, "store_id = ?")
				vals = append(vals, sid)
			}
		}
		if len(sets) > 0 {
			execUpdate("UPDATE eat_dishes SET "+strings.Join(sets, ", ")+" WHERE id = ?", append(vals, did)...)
		}
		if _, has := payload["image"]; has && strings.TrimSpace(asStr(payload["image"])) != "" {
			eatMarkUserImage("dish", did)
		}
		d = queryMap("SELECT * FROM eat_dishes WHERE id = ?", did)
		okJSON(w, map[string]any{"ok": true, "dish": eatDishOut(d, nil)})
	})

	a.mux.HandleFunc("DELETE /api/eat/dishes/{dish_id}", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		did := parseIntSafe(r.PathValue("dish_id"))
		d := queryMap("SELECT * FROM eat_dishes WHERE id = ?", did)
		if d == nil {
			fail(w, 404, "菜品不存在")
			return
		}
		if !eatMayEdit(d, u) {
			fail(w, 403, "无权删除该菜品")
			return
		}
		execUpdate("DELETE FROM eat_review_likes WHERE review_id IN (SELECT id FROM eat_reviews WHERE dish_id = ?)", did)
		execUpdate("DELETE FROM eat_review_guests WHERE review_id IN (SELECT id FROM eat_reviews WHERE dish_id = ?)", did)
		execUpdate("DELETE FROM eat_reviews WHERE dish_id = ?", did)
		execUpdate("DELETE FROM eat_dishes WHERE id = ?", did)
		eatCancelJobs("dish", did, "菜品已删除")
		okJSON(w, map[string]any{"ok": true})
	})

	a.mux.HandleFunc("POST /api/eat/upload", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireUser(w, r); !ok {
			return
		}
		if err := r.ParseMultipartForm(8 << 20); err != nil {
			fail(w, 400, "上传失败：无法解析文件")
			return
		}
		file, hdr, err := r.FormFile("file")
		if err != nil {
			fail(w, 400, "缺少文件")
			return
		}
		defer file.Close()
		data, err := io.ReadAll(io.LimitReader(file, eatMaxImg+1))
		if err != nil {
			fail(w, 400, "读取文件失败")
			return
		}
		if len(data) > eatMaxImg {
			fail(w, 413, "图片超过 8MB")
			return
		}
		ext := strings.ToLower(filepath.Ext(hdr.Filename))
		if !eatImgExts[ext] {
			ext = ".jpg"
		}
		name := fmt.Sprintf("%d-%s%s", nowMs(), randomHex(6), ext)
		dir := filepath.Join(a.cfg.UploadDir, "eat")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			fail(w, 500, "保存文件失败")
			return
		}
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			fail(w, 500, "保存文件失败")
			return
		}
		okJSON(w, map[string]any{"ok": true, "url": "/uploads/eat/" + name})
	})

	// ---------------- 转盘 / 任务 ----------------

	a.mux.HandleFunc("GET /api/eat/task", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		uid := asInt(u["id"])
		var t map[string]any
		personal := eatPersonalTask(uid)
		if personal != nil {
			t = personal
		} else if eatOverride(uid) {
			t = nil
		} else {
			t = eatGlobalTask()
		}
		okJSON(w, map[string]any{"ok": true, "overridden": eatOverride(uid), "task": eatTaskOut(t)})
	})

	a.mux.HandleFunc("POST /api/eat/spin", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		res, found := eatCreateTask(asInt(u["id"]), 0)
		if !found {
			fail(w, 400, "还没有菜品，先去添加吧")
			return
		}
		okJSON(w, res)
	})

	a.mux.HandleFunc("POST /api/eat/pick", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		var payload map[string]any
		_ = readJSON(r, &payload)
		storeID, _ := eatOptInt(payload["storeId"])
		res, found := eatCreateTask(asInt(u["id"]), storeID)
		if !found {
			fail(w, 400, "还没有菜品，先去添加吧")
			return
		}
		okJSON(w, res)
	})

	a.mux.HandleFunc("POST /api/eat/choose", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		var payload map[string]any
		_ = readJSON(r, &payload)
		dishID, _ := eatOptInt(payload["dishId"])
		if dishID == 0 {
			fail(w, 400, "缺少菜品")
			return
		}
		d := queryMap("SELECT * FROM eat_dishes WHERE id = ?", dishID)
		if d == nil {
			fail(w, 404, "菜品不存在")
			return
		}
		okJSON(w, eatSetTask(asInt(u["id"]), d))
	})

	a.mux.HandleFunc("POST /api/eat/task/other", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		uid := asInt(u["id"])
		eatSetOverride(uid, true)
		execUpdate("DELETE FROM eat_tasks WHERE owner_id = ?", uid)
		okJSON(w, map[string]any{"ok": true, "overridden": true})
	})

	// ---------------- 参与者 ----------------

	a.mux.HandleFunc("GET /api/eat/users", func(w http.ResponseWriter, r *http.Request) {
		if a.resolveUser(r) == nil {
			fail(w, 401, "请先登录")
			return
		}
		rows := queryMaps("SELECT * FROM users WHERE is_active = 1 ORDER BY id ASC")
		users := make([]map[string]any, 0, len(rows))
		for _, u := range rows {
			users = append(users, userPublic(u))
		}
		okJSON(w, map[string]any{"ok": true, "users": users})
	})

	// ---------------- 评价 ----------------

	a.mux.HandleFunc("GET /api/eat/reviews", func(w http.ResponseWriter, r *http.Request) {
		var uid int64
		if u := a.resolveUser(r); u != nil {
			uid = asInt(u["id"])
		}
		q := r.URL.Query()
		limit := parseIntSafe(q.Get("limit"))
		if limit == 0 {
			limit = 50
		}
		if limit < 1 {
			limit = 1
		}
		if limit > 100 {
			limit = 100
		}
		offset := parseIntSafe(q.Get("offset"))
		if offset < 0 {
			offset = 0
		}
		rows := queryMaps("SELECT * FROM eat_reviews WHERE parent_id IS NULL ORDER BY id DESC LIMIT ? OFFSET ?",
			limit, offset)
		total := asInt(queryMap("SELECT COUNT(*) AS c FROM eat_reviews WHERE parent_id IS NULL")["c"])
		out := make([]map[string]any, 0, len(rows))
		for _, rv := range rows {
			o := eatReviewOut(rv, uid)
			kids := queryMaps("SELECT * FROM eat_reviews WHERE parent_id = ? ORDER BY id ASC", asInt(rv["id"]))
			sames := make([]map[string]any, 0, len(kids))
			for _, k := range kids {
				sames = append(sames, eatReviewOut(k, uid))
			}
			o["sames"] = sames
			out = append(out, o)
		}
		okJSON(w, map[string]any{
			"ok":      true,
			"reviews": out,
			"total":   total,
			"hasMore": offset+int64(len(rows)) < total,
		})
	})

	a.mux.HandleFunc("POST /api/eat/reviews", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		uid := asInt(u["id"])
		var payload map[string]any
		_ = readJSON(r, &payload)
		if payload == nil {
			payload = map[string]any{}
		}
		parentID, hasParent := eatOptInt(payload["parentId"])
		var parent map[string]any
		if hasParent && parentID != 0 {
			parent = queryMap("SELECT * FROM eat_reviews WHERE id = ?", parentID)
			if parent == nil {
				fail(w, 404, "原评价不存在")
				return
			}
			if asInt(parent["parent_id"]) != 0 {
				root := queryMap("SELECT * FROM eat_reviews WHERE id = ?", asInt(parent["parent_id"]))
				if root != nil {
					parent = root
					parentID = asInt(root["id"])
				}
			}
		} else {
			parentID = 0
			hasParent = false
		}
		storeID, hasStore := eatOptInt(payload["storeId"])
		if !hasStore || storeID == 0 {
			if parent != nil {
				storeID = asInt(parent["store_id"])
			} else {
				storeID = 0
			}
		}
		dishID, hasDish := eatOptInt(payload["dishId"])
		if !hasDish || dishID == 0 {
			if parent != nil {
				dishID = asInt(parent["dish_id"])
			} else {
				dishID = 0
			}
		}
		if dishID == 0 {
			fail(w, 400, "请选择要评价的菜品")
			return
		}
		if storeID == 0 {
			drow := queryMap("SELECT store_id FROM eat_dishes WHERE id = ?", dishID)
			if drow != nil {
				storeID = asInt(drow["store_id"])
			}
		}
		var rating any
		if n, ok := eatOptInt(payload["rating"]); ok {
			if n < 1 {
				n = 1
			}
			if n > 5 {
				n = 5
			}
			rating = n
		}
		comment := truncateRunes(asStr(payload["comment"]), 500)
		var images []string
		if _, has := payload["images"]; has {
			images = eatCleanImages(payload["images"])
		} else {
			images = eatCleanImages([]any{payload["image"]})
		}
		image := ""
		if len(images) > 0 {
			image = images[0]
		}
		var parentArg any
		if hasParent && parentID != 0 {
			parentArg = parentID
		}
		var storeArg any
		if storeID != 0 {
			storeArg = storeID
		}
		rid := execSQL("INSERT INTO eat_reviews (user_id, store_id, dish_id, parent_id, rating, comment, image, images, created_at) "+
			"VALUES (?,?,?,?,?,?,?,?,?)",
			uid, storeArg, dishID, parentArg, rating, comment, image, eatJSONString(images), nowMs())

		guests := []int64{}
		if parent == nil {
			if raw, ok := payload["guestIds"].([]any); ok {
				if len(raw) > 30 {
					raw = raw[:30]
				}
				for _, g := range raw {
					gid, ok := eatOptInt(g)
					if !ok || gid == 0 || gid == uid {
						continue
					}
					dup := false
					for _, e := range guests {
						if e == gid {
							dup = true
							break
						}
					}
					if dup {
						continue
					}
					if queryMap("SELECT id FROM users WHERE id = ? AND is_active = 1", gid) == nil {
						continue
					}
					execSQL("INSERT OR IGNORE INTO eat_review_guests (review_id, user_id, created_at) VALUES (?,?,?)",
						rid, gid, nowMs())
					guests = append(guests, gid)
				}
			}
		}

		cur := eatPersonalTask(uid)
		if cur == nil && !eatOverride(uid) {
			cur = eatGlobalTask()
		}
		matched := cur != nil && asInt(cur["dish_id"]) == dishID
		if parent == nil {
			execUpdate("DELETE FROM eat_tasks WHERE owner_id = ?", uid)
			if eatGlobalTask() != nil {
				eatSetOverride(uid, true)
			}
		} else if matched {
			execUpdate("DELETE FROM eat_tasks WHERE owner_id = ?", uid)
			if cur["owner_id"] == nil {
				eatSetOverride(uid, true)
			}
		}
		rv := queryMap("SELECT * FROM eat_reviews WHERE id = ?", rid)
		okJSON(w, map[string]any{
			"ok":            true,
			"review":        eatReviewOut(rv, uid),
			"taskCompleted": matched || parent == nil,
			"guests":        guests,
		})
	})

	a.mux.HandleFunc("POST /api/eat/reviews/{review_id}/like", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		rid := parseIntSafe(r.PathValue("review_id"))
		if queryMap("SELECT id FROM eat_reviews WHERE id = ?", rid) == nil {
			fail(w, 404, "评价不存在")
			return
		}
		uid := asInt(u["id"])
		liked := false
		if queryMap("SELECT 1 FROM eat_review_likes WHERE review_id = ? AND user_id = ?", rid, uid) != nil {
			execUpdate("DELETE FROM eat_review_likes WHERE review_id = ? AND user_id = ?", rid, uid)
		} else {
			execSQL("INSERT INTO eat_review_likes (review_id, user_id, created_at) VALUES (?,?,?)", rid, uid, nowMs())
			liked = true
		}
		count := asInt(queryMap("SELECT COUNT(*) AS c FROM eat_review_likes WHERE review_id = ?", rid)["c"])
		okJSON(w, map[string]any{"ok": true, "liked": liked, "likeCount": count})
	})

	a.mux.HandleFunc("PUT /api/eat/reviews/{review_id}", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		rid := parseIntSafe(r.PathValue("review_id"))
		rv := queryMap("SELECT * FROM eat_reviews WHERE id = ?", rid)
		if rv == nil {
			fail(w, 404, "评价不存在")
			return
		}
		if asInt(rv["user_id"]) != asInt(u["id"]) {
			fail(w, 403, "只能编辑自己的评价")
			return
		}
		var payload map[string]any
		_ = readJSON(r, &payload)
		if payload == nil {
			payload = map[string]any{}
		}
		var rating any = rv["rating"]
		if _, has := payload["rating"]; has {
			if n, ok := eatOptInt(payload["rating"]); ok {
				if n < 1 {
					n = 1
				}
				if n > 5 {
					n = 5
				}
				rating = n
			} else {
				rating = nil
			}
		}
		comment := asStr(rv["comment"])
		if _, has := payload["comment"]; has {
			comment = truncateRunes(asStr(payload["comment"]), 500)
		}
		var image, imagesJSON string
		if _, has := payload["images"]; has {
			images := eatCleanImages(payload["images"])
			if len(images) > 0 {
				image = images[0]
			}
			imagesJSON = eatJSONString(images)
		} else {
			imagesJSON = asStr(rv["images"])
			if _, has := payload["image"]; has {
				image = truncateRunes(asStr(payload["image"]), 400)
			} else {
				image = asStr(rv["image"])
			}
		}
		execUpdate("UPDATE eat_reviews SET rating = ?, comment = ?, image = ?, images = ? WHERE id = ?",
			rating, comment, image, imagesJSON, rid)
		if rv["parent_id"] == nil {
			if gv, has := payload["guestIds"]; has && gv != nil {
				execUpdate("DELETE FROM eat_review_guests WHERE review_id = ?", rid)
				seen := []int64{}
				if raw, ok := payload["guestIds"].([]any); ok {
					if len(raw) > 30 {
						raw = raw[:30]
					}
					for _, g := range raw {
						gid, ok := eatOptInt(g)
						if !ok || gid == 0 || gid == asInt(u["id"]) {
							continue
						}
						dup := false
						for _, e := range seen {
							if e == gid {
								dup = true
								break
							}
						}
						if dup {
							continue
						}
						if queryMap("SELECT id FROM users WHERE id = ? AND is_active = 1", gid) == nil {
							continue
						}
						execSQL("INSERT OR IGNORE INTO eat_review_guests (review_id, user_id, created_at) VALUES (?,?,?)",
							rid, gid, nowMs())
						seen = append(seen, gid)
					}
				}
			}
		}
		rv = queryMap("SELECT * FROM eat_reviews WHERE id = ?", rid)
		okJSON(w, map[string]any{"ok": true, "review": eatReviewOut(rv, asInt(u["id"]))})
	})

	a.mux.HandleFunc("DELETE /api/eat/reviews/{review_id}", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		rid := parseIntSafe(r.PathValue("review_id"))
		rv := queryMap("SELECT * FROM eat_reviews WHERE id = ?", rid)
		if rv == nil {
			fail(w, 404, "评价不存在")
			return
		}
		if !asBool(u["is_admin"]) && asInt(rv["user_id"]) != asInt(u["id"]) {
			fail(w, 403, "只能删除自己发布的评价")
			return
		}
		kids := queryMaps("SELECT id FROM eat_reviews WHERE parent_id = ? ORDER BY id ASC", rid)
		var promotedID any
		if len(kids) > 0 {
			first := asInt(kids[0]["id"])
			promotedID = first
			execUpdate("UPDATE eat_reviews SET parent_id = NULL WHERE id = ?", first)
			for _, k := range kids[1:] {
				execUpdate("UPDATE eat_reviews SET parent_id = ? WHERE id = ?", first, asInt(k["id"]))
			}
		}
		execUpdate("DELETE FROM eat_review_likes WHERE review_id = ?", rid)
		execUpdate("DELETE FROM eat_review_guests WHERE review_id = ?", rid)
		execUpdate("DELETE FROM eat_reviews WHERE id = ?", rid)
		okJSON(w, map[string]any{"ok": true, "deleted": rid, "promotedId": promotedID})
	})

	// ---------------- 图片墙 / 总结 ----------------

	a.mux.HandleFunc("GET /api/eat/wall", func(w http.ResponseWriter, r *http.Request) {
		limit := parseIntSafe(r.URL.Query().Get("limit"))
		if limit == 0 {
			limit = 300
		}
		if limit < 1 {
			limit = 1
		}
		if limit > 500 {
			limit = 500
		}
		rows := queryMaps("SELECT * FROM eat_reviews "+
			"WHERE (image IS NOT NULL AND image <> '') "+
			"OR (images IS NOT NULL AND images <> '' AND images <> '[]') "+
			"ORDER BY id DESC LIMIT ?", limit)
		images := []map[string]any{}
		for _, rv := range rows {
			imgs := eatReviewImages(rv)
			if len(imgs) == 0 {
				continue
			}
			author := queryMap("SELECT * FROM users WHERE id = ?", asInt(rv["user_id"]))
			var dish, store map[string]any
			if asInt(rv["dish_id"]) != 0 {
				dish = queryMap("SELECT name FROM eat_dishes WHERE id = ?", asInt(rv["dish_id"]))
			}
			if asInt(rv["store_id"]) != 0 {
				store = queryMap("SELECT name FROM eat_stores WHERE id = ?", asInt(rv["store_id"]))
			}
			dishName, storeName := "", ""
			if dish != nil {
				dishName = asStr(dish["name"])
			}
			if store != nil {
				storeName = asStr(store["name"])
			}
			authorOut := map[string]any{}
			if author != nil {
				authorOut = userPublic(author)
			}
			for _, url := range imgs {
				images = append(images, map[string]any{
					"id":        asInt(rv["id"]),
					"image":     url,
					"comment":   asStr(rv["comment"]),
					"dishName":  dishName,
					"storeName": storeName,
					"user":      authorOut,
					"createdAt": asInt(rv["created_at"]),
				})
			}
		}
		okJSON(w, map[string]any{"ok": true, "images": images})
	})

	a.mux.HandleFunc("GET /api/eat/summary", func(w http.ResponseWriter, r *http.Request) {
		u := a.resolveUser(r)
		if u == nil {
			fail(w, 401, "请先登录")
			return
		}
		uid := asInt(u["id"])
		period := r.URL.Query().Get("period")
		if period == "" {
			period = "month"
		}
		n := bjNow()
		var start time.Time
		if period == "year" {
			start = time.Date(n.Year(), 1, 1, 0, 0, 0, 0, bjLoc)
		} else {
			start = time.Date(n.Year(), n.Month(), 1, 0, 0, 0, 0, bjLoc)
		}
		since := start.UnixMilli()
		rows := queryMaps("SELECT r.* FROM eat_reviews r WHERE r.created_at >= ? AND r.parent_id IS NULL "+
			"AND (r.user_id = ? OR EXISTS (SELECT 1 FROM eat_review_guests g "+
			"     WHERE g.review_id = r.id AND g.user_id = ?)) "+
			"ORDER BY r.id DESC", since, uid, uid)
		count := len(rows)
		spend := 0.0
		storeHits := map[string]int64{}
		storeOrder := []string{}
		dishHits := map[string]int64{}
		dishOrder := []string{}
		images := []map[string]any{}
		for _, rv := range rows {
			var dish, store map[string]any
			if asInt(rv["dish_id"]) != 0 {
				dish = queryMap("SELECT * FROM eat_dishes WHERE id = ?", asInt(rv["dish_id"]))
			}
			if asInt(rv["store_id"]) != 0 {
				store = queryMap("SELECT * FROM eat_stores WHERE id = ?", asInt(rv["store_id"]))
			}
			if dish != nil {
				spend += eatFloatOr(dish["price"], 0)
				name := asStr(dish["name"])
				if _, ok := dishHits[name]; !ok {
					dishOrder = append(dishOrder, name)
				}
				dishHits[name]++
			}
			if store != nil {
				name := asStr(store["name"])
				if _, ok := storeHits[name]; !ok {
					storeOrder = append(storeOrder, name)
				}
				storeHits[name]++
			}
			if asStr(rv["image"]) != "" {
				dishName, storeName := "", ""
				if dish != nil {
					dishName = asStr(dish["name"])
				}
				if store != nil {
					storeName = asStr(store["name"])
				}
				images = append(images, map[string]any{
					"image":     asStr(rv["image"]),
					"storeName": storeName,
					"dishName":  dishName,
				})
			}
		}
		topStore, topDish := "", ""
		var topStoreCount, topDishCount int64 = -1, -1
		for _, name := range storeOrder {
			if c := storeHits[name]; c > topStoreCount {
				topStoreCount = c
				topStore = name
			}
		}
		for _, name := range dishOrder {
			if c := dishHits[name]; c > topDishCount {
				topDishCount = c
				topDish = name
			}
		}
		storeList := make([]map[string]any, 0, len(storeOrder))
		for _, name := range storeOrder {
			storeList = append(storeList, map[string]any{"name": name, "count": storeHits[name]})
		}
		sort.SliceStable(storeList, func(i, j int) bool {
			return asInt(storeList[i]["count"]) > asInt(storeList[j]["count"])
		})
		dishList := make([]map[string]any, 0, len(dishOrder))
		for _, name := range dishOrder {
			dishList = append(dishList, map[string]any{"name": name, "count": dishHits[name]})
		}
		sort.SliceStable(dishList, func(i, j int) bool {
			return asInt(dishList[i]["count"]) > asInt(dishList[j]["count"])
		})
		okJSON(w, map[string]any{
			"ok":       true,
			"period":   period,
			"count":    count,
			"spend":    math.Round(spend*100) / 100,
			"topStore": topStore,
			"topDish":  topDish,
			"stores":   storeList,
			"dishes":   dishList,
			"images":   images,
		})
	})
}
