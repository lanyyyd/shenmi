package main

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// ============================================================ 抽卡核心

var gachaRarityNames = map[string]string{
	"normal": "普通", "premium": "精品", "rare": "稀有", "limited": "限定五星",
}

var gachaKindNames = map[string]string{"points": "积分", "exp": "经验", "physical": "实物"}

type gachaFive struct {
	Base      float64 `json:"base"`
	SoftStart int64   `json:"softStart"`
	Step      float64 `json:"step"`
	Hard      int64   `json:"hard"`
}

type gachaFour struct {
	Base float64 `json:"base"`
	Hard int64   `json:"hard"`
}

type gachaRates struct {
	Enabled     bool      `json:"enabled"`
	FiveStar    gachaFive `json:"fiveStar"`
	FourStar    gachaFour `json:"fourStar"`
	LimitedRate float64   `json:"limitedRate"`
}

type gachaState struct {
	Pity5        int64
	Pity4        int64
	Guaranteed   int64
	TotalDraws   int64
	RareTotal    int64
	LimitedTotal int64
}

func gachaDefaultRates() gachaRates {
	return gachaRates{
		Enabled:     true,
		FiveStar:    gachaFive{Base: 0.006, SoftStart: 74, Step: 0.06, Hard: 90},
		FourStar:    gachaFour{Base: 0.051, Hard: 10},
		LimitedRate: 0.5,
	}
}

func gachaNum(v any, def, lo, hi float64) float64 {
	f, ok := levelToFloat(v)
	if !ok || math.IsNaN(f) {
		return def
	}
	if f < lo {
		f = lo
	}
	if f > hi {
		f = hi
	}
	return f
}

func gachaIntVal(v any, def, lo, hi int64) int64 {
	n, ok := levelToInt(v)
	if !ok {
		return def
	}
	if n < lo {
		n = lo
	}
	if n > hi {
		n = hi
	}
	return n
}

func gachaNormalizeRates(raw map[string]any) gachaRates {
	out := gachaDefaultRates()
	if raw == nil {
		return out
	}
	if v, ok := raw["enabled"]; ok {
		out.Enabled = levelTruthy(v)
	}
	fs, _ := raw["fiveStar"].(map[string]any)
	if fs == nil {
		fs = map[string]any{}
	}
	out.FiveStar = gachaFive{
		Base:      gachaNum(fs["base"], 0.006, 0, 1),
		SoftStart: gachaIntVal(fs["softStart"], 74, 1, 100000),
		Step:      gachaNum(fs["step"], 0.06, 0, 1),
		Hard:      gachaIntVal(fs["hard"], 90, 1, 100000),
	}
	if out.FiveStar.SoftStart > out.FiveStar.Hard {
		out.FiveStar.SoftStart = out.FiveStar.Hard
	}
	f4, _ := raw["fourStar"].(map[string]any)
	if f4 == nil {
		f4 = map[string]any{}
	}
	out.FourStar = gachaFour{
		Base: gachaNum(f4["base"], 0.051, 0, 1),
		Hard: gachaIntVal(f4["hard"], 10, 1, 100000),
	}
	out.LimitedRate = gachaNum(raw["limitedRate"], 0.5, 0, 1)
	return out
}

var (
	gachaCfgMu    sync.RWMutex
	gachaCfgCache *gachaRates
	gachaCfgAt    int64
)

func gachaLoadRates() gachaRates {
	gachaCfgMu.RLock()
	if gachaCfgCache != nil && nowMs()-gachaCfgAt < 5000 {
		c := *gachaCfgCache
		gachaCfgMu.RUnlock()
		return c
	}
	gachaCfgMu.RUnlock()
	gachaCfgMu.Lock()
	defer gachaCfgMu.Unlock()
	if gachaCfgCache != nil && nowMs()-gachaCfgAt < 5000 {
		return *gachaCfgCache
	}
	raw := map[string]any{}
	if s := getSetting("gacha_config"); strings.TrimSpace(s) != "" {
		_ = json.Unmarshal([]byte(s), &raw)
	}
	cfg := gachaNormalizeRates(raw)
	gachaCfgCache = &cfg
	gachaCfgAt = nowMs()
	return cfg
}

func gachaSaveRates(raw map[string]any) gachaRates {
	cfg := gachaNormalizeRates(raw)
	if data, err := json.Marshal(cfg); err == nil {
		setSetting("gacha_config", string(data))
	}
	gachaCfgMu.Lock()
	gachaCfgCache = nil
	gachaCfgMu.Unlock()
	return gachaLoadRates()
}

func gachaP5(n int64, rates gachaRates) float64 {
	r := rates.FiveStar
	if n >= r.Hard {
		return 1.0
	}
	if n >= r.SoftStart {
		v := r.Base + r.Step*float64(n-(r.SoftStart-1))
		if v > 1 {
			return 1
		}
		return v
	}
	return r.Base
}

func gachaP4(n int64, rates gachaRates) float64 {
	r := rates.FourStar
	if n >= r.Hard {
		return 1.0
	}
	return r.Base
}

func gachaListPools(activeOnly bool) []map[string]any {
	sql := "SELECT * FROM gacha_pools"
	if activeOnly {
		sql += " WHERE active = 1"
	}
	sql += " ORDER BY sort ASC, id ASC"
	return queryMaps(sql)
}

func gachaGetPool(poolID int64) map[string]any {
	return queryMap("SELECT * FROM gacha_pools WHERE id = ?", poolID)
}

func gachaPoolOut(row map[string]any) map[string]any {
	if row == nil {
		return map[string]any{}
	}
	return map[string]any{
		"id": asInt(row["id"]), "name": asStr(row["name"]),
		"cost1": asInt(row["cost1"]), "cost10": asInt(row["cost10"]),
		"sort": asInt(row["sort"]), "active": asBool(row["active"]),
	}
}

func gachaPrizeOut(row map[string]any) map[string]any {
	kind := asStr(row["kind"])
	rarity := asStr(row["rarity"])
	if rarity == "" {
		rarity = "normal"
	}
	stock := int64(-1)
	if row["stock"] != nil {
		stock = asInt(row["stock"])
	}
	weight := asInt(row["weight"])
	if weight < 1 {
		weight = 1
	}
	kindName := gachaKindNames[kind]
	if kindName == "" {
		kindName = kind
	}
	rarityName := gachaRarityNames[rarity]
	if rarityName == "" {
		rarityName = rarity
	}
	return map[string]any{
		"id": asInt(row["id"]), "poolId": asInt(row["pool_id"]), "kind": kind,
		"kindName": kindName, "rarity": rarity,
		"rarityName": rarityName, "name": asStr(row["name"]),
		"description": asStr(row["description"]), "image": asStr(row["image_path"]),
		"value": asInt(row["value"]), "stock": stock,
		"weight": weight, "active": asBool(row["active"]),
	}
}

func gachaPrizeLabel(p map[string]any) string {
	kind := asStr(p["kind"])
	value := asInt(p["value"])
	if kind == "points" {
		return strconv.FormatInt(value, 10) + " 积分"
	}
	if kind == "exp" {
		return strconv.FormatInt(value, 10) + " 经验"
	}
	name := asStr(p["name"])
	if name == "" {
		return "实物奖品"
	}
	return name
}

func gachaPoolPrizes(poolID int64, includeInactive bool) []map[string]any {
	sql := "SELECT * FROM gacha_prizes WHERE pool_id = ?"
	if !includeInactive {
		sql += " AND active = 1"
	}
	sql += " ORDER BY id ASC"
	out := []map[string]any{}
	for _, r := range queryMaps(sql, poolID) {
		out = append(out, gachaPrizeOut(r))
	}
	return out
}

func gachaPick(poolID int64, rarity string) map[string]any {
	rows := queryMaps("SELECT * FROM gacha_prizes WHERE pool_id=? AND rarity=? AND active=1 AND stock<>0", poolID, rarity)
	if len(rows) == 0 {
		return nil
	}
	total := 0.0
	weights := make([]float64, len(rows))
	for i, r := range rows {
		w := asInt(r["weight"])
		if w < 1 {
			w = 1
		}
		weights[i] = float64(w)
		total += weights[i]
	}
	x := rand.Float64() * total
	acc := 0.0
	for i, r := range rows {
		acc += weights[i]
		if x <= acc {
			return r
		}
	}
	return rows[len(rows)-1]
}

func gachaPickAny(poolID int64, order []string) map[string]any {
	for _, rarity := range order {
		if p := gachaPick(poolID, rarity); p != nil {
			return p
		}
	}
	return nil
}

func gachaGetState(userID, poolID int64) *gachaState {
	st := &gachaState{}
	if r := queryMap("SELECT * FROM gacha_state WHERE user_id=? AND pool_id=?", userID, poolID); r != nil {
		st.Pity5 = asInt(r["pity5"])
		st.Pity4 = asInt(r["pity4"])
		st.Guaranteed = asInt(r["guaranteed"])
		st.TotalDraws = asInt(r["total_draws"])
		st.RareTotal = asInt(r["rare_total"])
		st.LimitedTotal = asInt(r["limited_total"])
	}
	return st
}

func gachaSaveState(userID, poolID int64, s *gachaState) {
	execSQL(`INSERT INTO gacha_state (user_id,pool_id,pity5,pity4,guaranteed,total_draws,rare_total,limited_total,updated_at)
		VALUES (?,?,?,?,?,?,?,?,?)
		ON CONFLICT(user_id,pool_id) DO UPDATE SET pity5=excluded.pity5, pity4=excluded.pity4,
		guaranteed=excluded.guaranteed, total_draws=excluded.total_draws, rare_total=excluded.rare_total,
		limited_total=excluded.limited_total, updated_at=excluded.updated_at`,
		userID, poolID, s.Pity5, s.Pity4, s.Guaranteed, s.TotalDraws, s.RareTotal, s.LimitedTotal, nowMs())
}

func gachaStateOut(s *gachaState, rates gachaRates) map[string]any {
	hard := rates.FiveStar.Hard
	toPity := hard - s.Pity5
	if toPity < 0 {
		toPity = 0
	}
	return map[string]any{
		"pity5": s.Pity5, "pity4": s.Pity4, "guaranteed": s.Guaranteed != 0,
		"totalDraws": s.TotalDraws, "rareTotal": s.RareTotal, "limitedTotal": s.LimitedTotal,
		"hard": hard, "softStart": rates.FiveStar.SoftStart, "toPity": toPity,
	}
}

func gachaCreatePhysicalOrder(userID int64, prize map[string]any) int64 {
	name := asStr(prize["name"])
	if name == "" {
		name = "实物奖品"
	}
	return execSQL(`INSERT INTO point_redemptions (user_id, item_id, item_name, price, status, created_at, source)
		VALUES (?,?,?,0,'redeemed',?,'gacha')`, userID, asInt(prize["id"]), name, nowMs())
}

func gachaGrantPrize(userID int64, prize map[string]any) {
	kind := asStr(prize["kind"])
	value := asInt(prize["value"])
	name := asStr(prize["name"])
	if name == "" {
		name = gachaKindNames[kind]
		if name == "" {
			name = "奖品"
		}
	}
	switch kind {
	case "points":
		if value > 0 {
			pointsAdd(userID, value, "gacha", truncateRunes(name, 60), "抽卡奖励")
		}
	case "exp":
		if value > 0 {
			levelAdjust(userID, value, "gacha", truncateRunes(name, 60), "抽卡奖励")
		}
	case "physical":
		stock := int64(-1)
		if prize["stock"] != nil {
			stock = asInt(prize["stock"])
		}
		if stock > 0 {
			execUpdate("UPDATE gacha_prizes SET stock = stock - 1 WHERE id = ? AND stock > 0", asInt(prize["id"]))
		}
		gachaCreatePhysicalOrder(userID, prize)
	}
}

func gachaDrawOne(userID, poolID int64, st *gachaState, rates gachaRates) map[string]any {
	st.Pity5++
	st.Pity4++
	st.TotalDraws++
	guaranteedBefore := int64(0)
	if st.Guaranteed != 0 {
		guaranteedBefore = 1
	}

	tier := "normal"
	if rand.Float64() < gachaP5(st.Pity5, rates) {
		tier = "rare"
	} else if rand.Float64() < gachaP4(st.Pity4, rates) {
		tier = "premium"
	}

	pullNo := int64(0)
	var prize map[string]any
	switch tier {
	case "rare":
		pullNo = st.Pity5
		wantLimited := st.Guaranteed != 0 || rand.Float64() < rates.LimitedRate
		if wantLimited {
			prize = gachaPickAny(poolID, []string{"limited", "rare", "premium", "normal"})
		} else {
			prize = gachaPickAny(poolID, []string{"rare", "limited", "premium", "normal"})
		}
		st.Pity5 = 0
		st.Pity4 = 0
		st.RareTotal++
		if prize != nil {
			if asStr(prize["rarity"]) == "limited" {
				st.LimitedTotal++
				st.Guaranteed = 0
			} else {
				st.Guaranteed = 1
			}
		}
	case "premium":
		prize = gachaPickAny(poolID, []string{"premium", "normal"})
		st.Pity4 = 0
	default:
		prize = gachaPickAny(poolID, []string{"normal", "premium"})
	}

	if prize == nil {
		return map[string]any{
			"prizeId": nil, "kind": "", "kindName": "", "rarity": "normal",
			"rarityName": "普通", "name": "卡池暂无奖品", "label": "卡池暂无奖品",
			"value": int64(0), "image": "", "isLimited": false, "pullNo": pullNo,
			"guaranteedBefore": guaranteedBefore != 0, "tier": tier,
		}
	}

	gachaGrantPrize(userID, prize)
	rarity := asStr(prize["rarity"])
	isLimited := rarity == "limited"
	out := map[string]any{
		"prizeId": asInt(prize["id"]), "kind": asStr(prize["kind"]),
		"kindName": gachaKindNames[asStr(prize["kind"])],
		"rarity":   rarity, "rarityName": gachaRarityNames[rarity],
		"name": asStr(prize["name"]), "label": gachaPrizeLabel(prize), "value": asInt(prize["value"]),
		"image": asStr(prize["image_path"]), "isLimited": isLimited, "pullNo": pullNo,
		"guaranteedBefore": guaranteedBefore != 0, "tier": tier,
	}
	limited := int64(0)
	if isLimited {
		limited = 1
	}
	logID := execSQL(`INSERT INTO gacha_logs (user_id,pool_id,prize_id,kind,rarity,name,value,image_path,is_limited,
		pity5,pull_no,guaranteed_before,created_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		userID, poolID, asInt(prize["id"]), asStr(prize["kind"]), rarity, asStr(prize["name"]),
		asInt(prize["value"]), asStr(prize["image_path"]), limited,
		st.Pity5, pullNo, guaranteedBefore, nowMs())
	out["logId"] = logID
	return out
}

func gachaDraw(userID, poolID int64, times int) map[string]any {
	pool := gachaGetPool(poolID)
	if pool == nil || !asBool(pool["active"]) {
		return map[string]any{"error": "卡池不存在或已停用"}
	}
	rates := gachaLoadRates()
	if !rates.Enabled {
		return map[string]any{"error": "抽卡功能暂未开启"}
	}
	if times != 10 {
		times = 1
	}
	avail := int64(0)
	if m := queryMap("SELECT COUNT(*) AS c FROM gacha_prizes WHERE pool_id=? AND active=1 AND stock<>0", poolID); m != nil {
		avail = asInt(m["c"])
	}
	if avail == 0 {
		return map[string]any{"error": "该卡池尚未配置奖品，请先在后台添加"}
	}
	var cost int64
	if times == 10 {
		cost = asInt(pool["cost10"])
	} else {
		cost = asInt(pool["cost1"])
	}
	bal := pointsBalance(userID)
	if cost > 0 && bal < cost {
		return map[string]any{"error": "积分不足", "balance": bal, "need": cost}
	}
	if cost > 0 {
		pointsAdd(userID, -cost, "gacha", asStr(pool["name"]), "抽卡消耗")
	}
	st := gachaGetState(userID, poolID)
	results := make([]map[string]any, 0, times)
	for i := 0; i < times; i++ {
		results = append(results, gachaDrawOne(userID, poolID, st, rates))
	}
	gachaSaveState(userID, poolID, st)
	return map[string]any{
		"ok": true, "results": results, "balance": pointsBalance(userID),
		"state": gachaStateOut(st, rates), "pool": gachaPoolOut(pool), "cost": cost, "times": times,
	}
}

// ============================================================ 路由

func registerGachaRoutes(a *App) {
	// ---------------- 用户侧 ----------------
	a.mux.HandleFunc("GET /api/gacha/info", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		uid := asInt(u["id"])
		rates := gachaLoadRates()
		pools := []map[string]any{}
		for _, p := range gachaListPools(true) {
			out := gachaPoolOut(p)
			out["prizes"] = gachaPoolPrizes(asInt(p["id"]), false)
			out["state"] = gachaStateOut(gachaGetState(uid, asInt(p["id"])), rates)
			pools = append(pools, out)
		}
		okJSON(w, map[string]any{
			"ok": true, "enabled": rates.Enabled,
			"rates":   map[string]any{"enabled": rates.Enabled, "fiveStar": rates.FiveStar, "fourStar": rates.FourStar, "limitedRate": rates.LimitedRate},
			"balance": pointsBalance(uid), "pools": pools,
		})
	})

	a.mux.HandleFunc("POST /api/gacha/draw", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		poolID := asInt(body["poolId"])
		times := 1
		if asInt(body["times"]) == 10 {
			times = 10
		}
		if poolID == 0 {
			fail(w, 400, "缺少卡池")
			return
		}
		res := gachaDraw(asInt(u["id"]), poolID, times)
		if msg, ok := res["error"].(string); ok && msg != "" {
			fail(w, 400, msg)
			return
		}
		out := map[string]any{"ok": true}
		for k, v := range res {
			out[k] = v
		}
		okJSON(w, out)
	})

	a.mux.HandleFunc("GET /api/gacha/logs", func(w http.ResponseWriter, r *http.Request) {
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
		where := []string{"user_id = ?"}
		params := []any{uid}
		if pid := pointsQueryInt(r, "poolId", 0); pid != 0 {
			where = append(where, "pool_id = ?")
			params = append(params, pid)
		}
		rarity := r.URL.Query().Get("rarity")
		if gachaRarityNames[rarity] != "" {
			where = append(where, "rarity = ?")
			params = append(params, rarity)
		}
		sqlWhere := " WHERE " + strings.Join(where, " AND ")
		args := append(append([]any{}, params...), limit, offset)
		pools := map[int64]string{}
		for _, p := range gachaListPools(false) {
			pools[asInt(p["id"])] = asStr(p["name"])
		}
		logs := []map[string]any{}
		for _, row := range queryMaps("SELECT * FROM gacha_logs"+sqlWhere+" ORDER BY id DESC LIMIT ? OFFSET ?", args...) {
			kind := asStr(row["kind"])
			rarityName := asStr(row["rarity"])
			if n := gachaRarityNames[rarityName]; n != "" {
				rarityName = n
			}
			kindName := gachaKindNames[kind]
			if kindName == "" {
				kindName = kind
			}
			logs = append(logs, map[string]any{
				"id": asInt(row["id"]), "poolId": asInt(row["pool_id"]), "poolName": pools[asInt(row["pool_id"])],
				"kind": kind, "kindName": kindName,
				"rarity": asStr(row["rarity"]), "rarityName": rarityName,
				"name": asStr(row["name"]), "value": asInt(row["value"]), "image": asStr(row["image_path"]),
				"isLimited": asBool(row["is_limited"]), "pullNo": asInt(row["pull_no"]),
				"createdAt": asInt(row["created_at"]),
			})
		}
		var total int64
		if m := queryMap("SELECT COUNT(*) AS c FROM gacha_logs"+sqlWhere, params...); m != nil {
			total = asInt(m["c"])
		}
		okJSON(w, map[string]any{"ok": true, "total": total, "logs": logs})
	})

	// ---------------- 管理侧 ----------------
	a.mux.HandleFunc("GET /api/admin/gacha", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		pools := []map[string]any{}
		for _, p := range gachaListPools(false) {
			pools = append(pools, gachaPoolOut(p))
		}
		okJSON(w, map[string]any{"ok": true, "config": gachaLoadRates(), "pools": pools})
	})

	a.mux.HandleFunc("GET /api/admin/gacha-pools", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		pools := []map[string]any{}
		for _, p := range gachaListPools(false) {
			d := gachaPoolOut(p)
			var c int64
			if m := queryMap("SELECT COUNT(*) AS c FROM gacha_prizes WHERE pool_id=? AND active=1", asInt(p["id"])); m != nil {
				c = asInt(m["c"])
			}
			d["prizeCount"] = c
			pools = append(pools, d)
		}
		okJSON(w, map[string]any{"ok": true, "pools": pools})
	})

	a.mux.HandleFunc("POST /api/admin/gacha-pools", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		name := truncateRunes(strings.TrimSpace(asStr(body["name"])), 30)
		if name == "" {
			fail(w, 400, "请填写卡池名称")
			return
		}
		c1 := asInt(body["cost1"])
		if c1 < 0 {
			c1 = 0
		}
		c10 := asInt(body["cost10"])
		if c10 < 0 {
			c10 = 0
		}
		sortVal := asInt(body["sort"])
		if sortVal == 0 {
			if m := queryMap("SELECT COALESCE(MAX(sort),0)+1 AS s FROM gacha_pools"); m != nil {
				sortVal = asInt(m["s"])
			}
		}
		pid := execSQL("INSERT INTO gacha_pools (name, cost1, cost10, sort, active, created_at) VALUES (?,?,?,?,1,?)",
			name, c1, c10, sortVal, nowMs())
		okJSON(w, map[string]any{"ok": true, "id": pid})
	})

	a.mux.HandleFunc("POST /api/admin/gacha-pools/update", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		pid := asInt(body["id"])
		p := gachaGetPool(pid)
		if p == nil {
			fail(w, 404, "卡池不存在")
			return
		}
		name := asStr(p["name"])
		if v, exists := body["name"]; exists && v != nil {
			name = truncateRunes(strings.TrimSpace(asStr(v)), 30)
			if name == "" {
				name = asStr(p["name"])
			}
		}
		c1 := asInt(p["cost1"])
		if v, exists := body["cost1"]; exists && v != nil {
			c1 = asInt(v)
			if c1 < 0 {
				c1 = 0
			}
		}
		c10 := asInt(p["cost10"])
		if v, exists := body["cost10"]; exists && v != nil {
			c10 = asInt(v)
			if c10 < 0 {
				c10 = 0
			}
		}
		active := int64(0)
		if asBool(p["active"]) {
			active = 1
		}
		if v, exists := body["active"]; exists && v != nil {
			active = 0
			if levelTruthy(v) {
				active = 1
			}
		}
		sortVal := asInt(p["sort"])
		if v, exists := body["sort"]; exists && v != nil {
			sortVal = asInt(v)
		}
		execUpdate("UPDATE gacha_pools SET name=?, cost1=?, cost10=?, active=?, sort=? WHERE id=?",
			name, c1, c10, active, sortVal, pid)
		okJSON(w, map[string]any{"ok": true, "pool": gachaPoolOut(gachaGetPool(pid))})
	})

	a.mux.HandleFunc("GET /api/admin/gacha-prizes", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		pools := []map[string]any{}
		for _, p := range gachaListPools(false) {
			pools = append(pools, gachaPoolOut(p))
		}
		poolID := pointsQueryInt(r, "poolId", 0)
		if poolID == 0 && len(pools) > 0 {
			poolID = asInt(pools[0]["id"])
		}
		prizes := []map[string]any{}
		if poolID != 0 {
			prizes = gachaPoolPrizes(poolID, true)
		}
		okJSON(w, map[string]any{"ok": true, "pools": pools, "poolId": poolID, "prizes": prizes})
	})

	a.mux.HandleFunc("POST /api/admin/gacha-prizes", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		if err := r.ParseMultipartForm(4 << 20); err != nil {
			fail(w, 400, "上传失败：无法解析表单")
			return
		}
		poolID := asInt(r.FormValue("poolId"))
		if gachaGetPool(poolID) == nil {
			fail(w, 404, "卡池不存在")
			return
		}
		kind := r.FormValue("kind")
		rarity := r.FormValue("rarity")
		name := truncateRunes(strings.TrimSpace(r.FormValue("name")), 60)
		value := asInt(r.FormValue("value"))
		stock := asInt(r.FormValue("stock"))
		if r.FormValue("stock") == "" {
			stock = -1
		}
		weight := asInt(r.FormValue("weight"))
		if weight < 1 {
			weight = 1
		}
		if status, msg := gachaValidatePrize(kind, rarity, name, value); status != 0 {
			fail(w, status, msg)
			return
		}
		image := ""
		if kind == "physical" {
			path, status, msg := gachaSavePrizeImage(a, r)
			if status != 0 {
				fail(w, status, msg)
				return
			}
			image = path
		}
		if value < 0 {
			value = 0
		}
		pid := execSQL(`INSERT INTO gacha_prizes (pool_id, kind, rarity, name, description, image_path, value, stock, weight, active, created_at)
			VALUES (?,?,?,?,?,?,?,?,?,1,?)`,
			poolID, kind, rarity, name, truncateRunes(strings.TrimSpace(r.FormValue("description")), 500),
			image, value, stock, weight, nowMs())
		okJSON(w, map[string]any{"ok": true, "id": pid})
	})

	a.mux.HandleFunc("POST /api/admin/gacha-prizes/update", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		if err := r.ParseMultipartForm(4 << 20); err != nil {
			fail(w, 400, "上传失败：无法解析表单")
			return
		}
		pid := asInt(r.FormValue("id"))
		row := queryMap("SELECT * FROM gacha_prizes WHERE id = ?", pid)
		if row == nil {
			fail(w, 404, "奖品不存在")
			return
		}
		kind := r.FormValue("kind")
		rarity := r.FormValue("rarity")
		name := truncateRunes(strings.TrimSpace(r.FormValue("name")), 60)
		value := asInt(r.FormValue("value"))
		stock := asInt(r.FormValue("stock"))
		if r.FormValue("stock") == "" {
			stock = -1
		}
		weight := asInt(r.FormValue("weight"))
		if weight < 1 {
			weight = 1
		}
		activeRaw := r.FormValue("active")
		if activeRaw == "" {
			activeRaw = "1"
		}
		if status, msg := gachaValidatePrize(kind, rarity, name, value); status != 0 {
			fail(w, status, msg)
			return
		}
		image := asStr(row["image_path"])
		if path, status, msg := gachaSavePrizeImage(a, r); status != 0 {
			fail(w, status, msg)
			return
		} else if path != "" {
			image = path
		}
		if kind != "physical" {
			image = ""
		}
		if value < 0 {
			value = 0
		}
		active := int64(0)
		if activeRaw == "1" || activeRaw == "true" || activeRaw == "True" {
			active = 1
		}
		execUpdate(`UPDATE gacha_prizes SET kind=?, rarity=?, name=?, description=?, image_path=?, value=?, stock=?, weight=?, active=? WHERE id=?`,
			kind, rarity, name, truncateRunes(strings.TrimSpace(r.FormValue("description")), 500),
			image, value, stock, weight, active, pid)
		okJSON(w, map[string]any{"ok": true})
	})

	a.mux.HandleFunc("DELETE /api/admin/gacha-prizes/{pid}", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		pid := parseIntSafe(r.PathValue("pid"))
		if queryMap("SELECT id FROM gacha_prizes WHERE id = ?", pid) == nil {
			fail(w, 404, "奖品不存在")
			return
		}
		execUpdate("UPDATE gacha_prizes SET active = 0 WHERE id = ?", pid)
		okJSON(w, map[string]any{"ok": true})
	})

	a.mux.HandleFunc("GET /api/admin/gacha-config", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		okJSON(w, map[string]any{"ok": true, "config": gachaLoadRates()})
	})

	a.mux.HandleFunc("POST /api/admin/gacha-config", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		okJSON(w, map[string]any{"ok": true, "config": gachaSaveRates(body)})
	})

	a.mux.HandleFunc("GET /api/admin/gacha-logs", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		limit := pointsQueryInt(r, "limit", 100)
		if limit < 1 {
			limit = 1
		}
		if limit > 300 {
			limit = 300
		}
		offset := pointsQueryInt(r, "offset", 0)
		if offset < 0 {
			offset = 0
		}
		where := []string{}
		params := []any{}
		if pid := pointsQueryInt(r, "poolId", 0); pid != 0 {
			where = append(where, "l.pool_id = ?")
			params = append(params, pid)
		}
		if rarity := r.URL.Query().Get("rarity"); gachaRarityNames[rarity] != "" {
			where = append(where, "l.rarity = ?")
			params = append(params, rarity)
		}
		if kind := r.URL.Query().Get("kind"); gachaKindNames[kind] != "" {
			where = append(where, "l.kind = ?")
			params = append(params, kind)
		}
		if kw := strings.TrimSpace(r.URL.Query().Get("keyword")); kw != "" {
			where = append(where, "(u.username LIKE ? OR u.nickname LIKE ? OR l.name LIKE ?)")
			like := "%" + kw + "%"
			params = append(params, like, like, like)
		}
		sqlWhere := ""
		if len(where) > 0 {
			sqlWhere = " WHERE " + strings.Join(where, " AND ")
		}
		base := "FROM gacha_logs l LEFT JOIN users u ON u.id = l.user_id LEFT JOIN gacha_pools p ON p.id = l.pool_id" + sqlWhere
		args := append(append([]any{}, params...), limit, offset)
		logs := []map[string]any{}
		rows := queryMaps("SELECT l.*, u.username AS username, u.nickname AS nickname, p.name AS pool_name "+base+
			" ORDER BY l.id DESC LIMIT ? OFFSET ?", args...)
		for _, row := range rows {
			kind := asStr(row["kind"])
			rarity := asStr(row["rarity"])
			kindName := gachaKindNames[kind]
			if kindName == "" {
				kindName = kind
			}
			rarityName := gachaRarityNames[rarity]
			if rarityName == "" {
				rarityName = rarity
			}
			username := asStr(row["username"])
			if username == "" {
				username = "（已注销用户）"
			}
			logs = append(logs, map[string]any{
				"id": asInt(row["id"]), "userId": asInt(row["user_id"]),
				"username": username, "nickname": asStr(row["nickname"]),
				"poolId": asInt(row["pool_id"]), "poolName": asStr(row["pool_name"]),
				"kind": kind, "kindName": kindName,
				"rarity": rarity, "rarityName": rarityName,
				"name": asStr(row["name"]), "value": asInt(row["value"]), "image": asStr(row["image_path"]),
				"isLimited": asBool(row["is_limited"]), "pullNo": asInt(row["pull_no"]),
				"guaranteedBefore": asBool(row["guaranteed_before"]), "createdAt": asInt(row["created_at"]),
			})
		}
		var total, rareTotal, limitedTotal int64
		if m := queryMap("SELECT COUNT(*) AS c "+base, params...); m != nil {
			total = asInt(m["c"])
		}
		if m := queryMap("SELECT COUNT(*) AS c FROM gacha_logs WHERE rarity IN ('rare','limited')"); m != nil {
			rareTotal = asInt(m["c"])
		}
		if m := queryMap("SELECT COUNT(*) AS c FROM gacha_logs WHERE rarity = 'limited'"); m != nil {
			limitedTotal = asInt(m["c"])
		}
		okJSON(w, map[string]any{
			"ok": true, "total": total, "rareTotal": rareTotal, "limitedTotal": limitedTotal, "logs": logs,
		})
	})
}

func gachaValidatePrize(kind, rarity, name string, value int64) (int, string) {
	if gachaKindNames[kind] == "" {
		return 400, "奖品类型不合法"
	}
	if gachaRarityNames[rarity] == "" {
		return 400, "稀有度不合法"
	}
	if (kind == "points" || kind == "exp") && value <= 0 {
		return 400, "请填写大于 0 的数量"
	}
	if kind == "physical" && strings.TrimSpace(name) == "" {
		return 400, "实物奖品需填写奖品名"
	}
	return 0, ""
}

func gachaSavePrizeImage(a *App, r *http.Request) (string, int, string) {
	file, hdr, err := r.FormFile("file")
	if err != nil || hdr == nil || hdr.Filename == "" {
		return "", 0, ""
	}
	defer file.Close()
	ext := strings.ToLower(filepath.Ext(hdr.Filename))
	if !pointsItemImgExts[ext] {
		return "", 400, "奖品图片仅支持 png/jpg/gif/webp/bmp"
	}
	data, err := io.ReadAll(io.LimitReader(file, pointsMaxItemImage+1))
	if err != nil {
		return "", 400, "读取图片失败"
	}
	if len(data) > pointsMaxItemImage {
		return "", 413, "奖品图片需 2MB 以内"
	}
	name := fmt.Sprintf("%d-%s%s", nowMs(), randomHex(6), ext)
	if err := os.WriteFile(filepath.Join(a.cfg.UploadDir, "gacha", name), data, 0o644); err != nil {
		return "", 500, "保存图片失败"
	}
	return "/uploads/gacha/" + name, 0, ""
}
