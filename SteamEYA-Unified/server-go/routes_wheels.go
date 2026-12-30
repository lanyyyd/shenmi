package main

// Shared wheel definitions are separate from the existing store, dish, task, and review tables.
import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"
)

type wheelItem struct {
	Name   string   `json:"name"`
	Group  string   `json:"group,omitempty"`
	Weight *float64 `json:"weight,omitempty"`
}
type wheelInput struct {
	Name       string      `json:"name"`
	Visibility string      `json:"visibility"`
	Revision   int64       `json:"revision"`
	Items      []wheelItem `json:"items"`
	Viewers    []int64     `json:"viewers"`
	AutoDishes bool        `json:"autoDishes"`
	Excluded   []int64     `json:"excludedDishIds"`
}
type wheelRecord struct {
	ID        int64  `json:"id"`
	Kind      string `json:"kind"`
	Owner     int64  `json:"-"`
	OwnerName string `json:"ownerName,omitempty"`
	Editable  bool   `json:"editable"`
	wheelInput
}

const wheelSchema = `
CREATE TABLE IF NOT EXISTS eat_wheels (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 kind TEXT NOT NULL CHECK(kind IN ('food','drink','custom')),
 owner_id INTEGER REFERENCES users(id) ON DELETE CASCADE,
 name TEXT NOT NULL, visibility TEXT NOT NULL CHECK(visibility IN ('public','private','selected')),
 revision INTEGER NOT NULL DEFAULT 1,
 items_json TEXT NOT NULL DEFAULT '[]',
 viewers_json TEXT NOT NULL DEFAULT '[]',
 auto_dishes INTEGER NOT NULL DEFAULT 0,
 excluded_json TEXT NOT NULL DEFAULT '[]',
 CHECK((kind='custom' AND owner_id IS NOT NULL) OR (kind IN ('food','drink') AND owner_id IS NULL AND visibility='public'))
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_eat_wheels_presets ON eat_wheels(kind) WHERE kind!='custom';
CREATE INDEX IF NOT EXISTS idx_eat_wheels_owner ON eat_wheels(owner_id);
`
const wheelDefaultDrinks = `[{"name":"白开水","group":"日常"},{"name":"气泡水","group":"日常"},{"name":"纯牛奶","group":"日常"},{"name":"豆浆","group":"日常"},{"name":"茉莉绿茶","group":"茶饮"},{"name":"乌龙茶","group":"茶饮"},{"name":"柠檬红茶","group":"茶饮"},{"name":"珍珠奶茶","group":"茶饮"},{"name":"美式咖啡","group":"咖啡"},{"name":"拿铁","group":"咖啡"},{"name":"卡布奇诺","group":"咖啡"},{"name":"燕麦拿铁","group":"咖啡"},{"name":"橙汁","group":"果味"},{"name":"苹果汁","group":"果味"},{"name":"椰子水","group":"果味"},{"name":"酸梅汤","group":"果味"}]`

func initEatWheels() error {
	if _, err := db.Exec(wheelSchema); err != nil {
		return err
	}
	// Do not reseed edited presets at restart.
	_, err := db.Exec(`INSERT OR IGNORE INTO eat_wheels(kind,name,visibility,auto_dishes) VALUES('food','今天吃点啥','public',1);
      INSERT OR IGNORE INTO eat_wheels(kind,name,visibility,items_json) VALUES('drink','今天喝点啥','public',?)`, wheelDefaultDrinks)
	return err
}

const wheelColumns = `w.id,w.kind,COALESCE(w.owner_id,0),COALESCE(u.username,''),w.name,w.visibility,w.revision,w.items_json,w.viewers_json,w.auto_dishes,w.excluded_json`
const wheelSelect = `SELECT ` + wheelColumns + ` FROM eat_wheels w LEFT JOIN users u ON u.id=w.owner_id`
const wheelVisibility = `(w.kind!='custom' OR w.owner_id=? OR w.visibility='public' OR
    (w.visibility='selected' AND EXISTS(SELECT 1 FROM json_each(w.viewers_json) j WHERE j.value=?)))`

func readWheel(row interface{ Scan(...any) error }, uid int64) (wheelRecord, error) {
	var w wheelRecord
	var items, viewers, excluded string
	err := row.Scan(&w.ID, &w.Kind, &w.Owner, &w.OwnerName, &w.Name, &w.Visibility, &w.Revision, &items, &viewers, &w.AutoDishes, &excluded)
	if err != nil {
		return w, err
	}
	if err = json.Unmarshal([]byte(items), &w.Items); err != nil {
		return w, err
	}
	// Legacy definitions have no weight. Equal weighting remains the default.
	// Explicit zero must survive both JSON serialization and reload.
	for i := range w.Items {
		if w.Kind == "custom" && w.Items[i].Weight == nil {
			v := float64(1)
			w.Items[i].Weight = &v
		}
		if w.Kind != "custom" {
			w.Items[i].Weight = nil
		}
	}
	w.Editable = w.Kind != "custom" || w.Owner == uid
	w.Viewers = []int64{}
	if w.Kind == "custom" && w.Owner == uid {
		if err = json.Unmarshal([]byte(viewers), &w.Viewers); err != nil {
			return w, err
		}
	}
	if err = json.Unmarshal([]byte(excluded), &w.Excluded); err != nil {
		return w, err
	}
	return w, nil
}
func getWheel(uid, id int64) (wheelRecord, error) {
	return readWheel(db.QueryRow(wheelSelect+" WHERE w.id=? AND "+wheelVisibility, id, uid, uid), uid)
}
func outputWheel(w http.ResponseWriter, uid, id int64) {
	rec, err := getWheel(uid, id)
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 404, "转盘不存在或不可见")
		return
	}
	if err != nil {
		fail(w, 500, "读取转盘失败")
		return
	}
	okJSON(w, map[string]any{"ok": true, "wheel": rec})
}
func decodeWheel(w http.ResponseWriter, r *http.Request) (wheelInput, bool) {
	var p wheelInput
	defer r.Body.Close()
	r.Body = http.MaxBytesReader(w, r.Body, 128<<10)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if d.Decode(&p) != nil || d.Decode(new(any)) != io.EOF {
		fail(w, 400, "无效转盘数据")
		return p, false
	}
	return p, true
}
func validWheelText(s string, max int) bool {
	n := utf8.RuneCountInString(s)
	return n > 0 && n <= max && strings.IndexFunc(s, unicode.IsControl) < 0
}
func normalizeWheel(p *wheelInput, kind string, owner int64) string {
	if kind == "food" {
		p.Name = "今天吃点啥"
		p.Visibility = "public"
	}
	if kind == "drink" {
		p.Name = "今天喝点啥"
		p.Visibility = "public"
	}
	p.Name = strings.TrimSpace(p.Name)
	if !validWheelText(p.Name, 40) {
		return "转盘名称须为 1–40 字"
	}
	if len(p.Items) > 120 {
		return "最多支持 120 个手动候选"
	}
	if p.Items == nil {
		p.Items = []wheelItem{}
	}
	names := map[string]bool{}
	positiveWeight := false
	for i := range p.Items {
		item := &p.Items[i]
		item.Name = strings.TrimSpace(item.Name)
		if !validWheelText(item.Name, 60) {
			return "每个候选须为 1–60 字"
		}
		k := strings.ToLower(item.Name)
		if names[k] {
			return "候选名称不能重复"
		}
		names[k] = true
		if kind == "custom" {
			v := float64(1)
			if item.Weight != nil {
				v = *item.Weight
			}
			if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 10000 {
				return "占比权重须在 0–10000 之间"
			}
			units := math.Round(v * 100)
			if math.Abs(v*100-units) > 1e-7 {
				return "占比权重最多保留两位小数"
			}
			v = units / 100
			if units > 0 {
				positiveWeight = true
			}
			item.Weight = &v
		} else {
			item.Weight = nil
		}
		if kind == "drink" {
			item.Group = strings.TrimSpace(item.Group)
			if item.Group == "" {
				item.Group = "其他"
			}
			if !validWheelText(item.Group, 16) || (item.Group == "全部" || strings.Contains(item.Group, "|")) {
				return "饮料分类须为 1–16 字，不能叫「全部」"
			}
		} else {
			item.Group = ""
		}
	}
	if kind != "food" {
		p.AutoDishes = false
		p.Excluded = []int64{}
	} else {
		if len(p.Excluded) > 5000 {
			return "排除菜品数量过多"
		}
		unique := map[int64]bool{}
		ids := []int64{}
		for _, id := range p.Excluded {
			if id <= 0 {
				return "无效菜品编号"
			}
			if !unique[id] {
				ids = append(ids, id)
				unique[id] = true
			}
		}
		p.Excluded = ids
	}
	if kind != "custom" {
		p.Viewers = []int64{}
		return ""
	}
	if len(p.Items) == 0 {
		return "请至少添加一个候选"
	}
	if !positiveWeight {
		return "至少一个候选的权重必须大于 0"
	}

	switch p.Visibility {
	case "private", "public":
		p.Viewers = []int64{}
	case "selected":
		if len(p.Viewers) > 200 {
			return "最多可指定 200 位成员"
		}
		seen := map[int64]bool{}
		ids := []int64{}
		for _, id := range p.Viewers {
			if id == owner || seen[id] {
				continue
			}
			if id <= 0 || queryMap("SELECT id FROM users WHERE id=? AND is_active=1 AND COALESCE(is_ai,0)=0", id) == nil {
				return "指定成员已不可用，请重新选择"
			}
			ids = append(ids, id)
			seen[id] = true
		}
		if len(ids) == 0 {
			return "请至少选择一位可见成员，或设为私密"
		}
		p.Viewers = ids
	default:
		return "请选择公开、私密或指定成员"
	}
	return ""
}
func wheelJSON(v any) string { b, _ := json.Marshal(v); return string(b) }
func registerWheelRoutes(a *App) {
	auth := func(w http.ResponseWriter, r *http.Request) (int64, bool) {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("Vary", "Cookie, Authorization, X-Token")
		u, ok := a.requireUser(w, r)
		return asInt(u["id"]), ok
	}
	a.mux.HandleFunc("GET /api/eat/wheels", func(w http.ResponseWriter, r *http.Request) {
		uid, ok := auth(w, r)
		if !ok {
			return
		}
		rows, err := db.Query(wheelSelect+" WHERE "+wheelVisibility+" ORDER BY CASE w.kind WHEN 'food' THEN 0 WHEN 'drink' THEN 1 ELSE 2 END,w.id DESC", uid, uid)
		if err != nil {
			fail(w, 500, "读取转盘失败")
			return
		}
		list := []wheelRecord{}
		for rows.Next() {
			rec, e := readWheel(rows, uid)
			if e != nil {
				rows.Close()
				fail(w, 500, "读取转盘失败")
				return
			}
			list = append(list, rec)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			fail(w, 500, "读取转盘失败")
			return
		}
		dishes := queryMaps(`SELECT d.id,d.name,d.price,d.store_id AS storeId,s.name AS storeName,s.location FROM eat_dishes d JOIN eat_stores s ON d.store_id=s.id ORDER BY d.store_id,d.id`)
		if dishes == nil {
			dishes = []map[string]any{}
		}
		okJSON(w, map[string]any{"ok": true, "wheels": list, "dishes": dishes})
	})
	a.mux.HandleFunc("GET /api/eat/wheels/{wheel_id}", func(w http.ResponseWriter, r *http.Request) {
		uid, ok := auth(w, r)
		if !ok {
			return
		}
		outputWheel(w, uid, parseIntSafe(r.PathValue("wheel_id")))
	})
	a.mux.HandleFunc("GET /api/eat/wheel-members", func(w http.ResponseWriter, r *http.Request) {
		uid, ok := auth(w, r)
		if !ok {
			return
		}
		users := queryMaps("SELECT id,username,nickname FROM users WHERE is_active=1 AND COALESCE(is_ai,0)=0 AND id!=? ORDER BY username", uid)
		if users == nil {
			users = []map[string]any{}
		}
		okJSON(w, map[string]any{"ok": true, "members": users})
	})
	a.mux.HandleFunc("POST /api/eat/wheels", func(w http.ResponseWriter, r *http.Request) {
		uid, ok := auth(w, r)
		if !ok {
			return
		}
		p, ok := decodeWheel(w, r)
		if !ok {
			return
		}
		if msg := normalizeWheel(&p, "custom", uid); msg != "" {
			fail(w, 400, msg)
			return
		}
		res, err := db.Exec(`INSERT INTO eat_wheels(kind,owner_id,name,visibility,items_json,viewers_json)
          SELECT 'custom',?,?,?,?,? WHERE (SELECT COUNT(*) FROM eat_wheels WHERE owner_id=?)<50`, uid, p.Name, p.Visibility, wheelJSON(p.Items), wheelJSON(p.Viewers), uid)
		if err != nil {
			fail(w, 500, "创建失败，请重试")
			return
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			fail(w, 400, "每人最多创建 50 个自定义转盘")
			return
		}
		id, _ := res.LastInsertId()
		outputWheel(w, uid, id)
	})
	a.mux.HandleFunc("PUT /api/eat/wheels/{wheel_id}", func(w http.ResponseWriter, r *http.Request) {
		uid, ok := auth(w, r)
		if !ok {
			return
		}
		id := parseIntSafe(r.PathValue("wheel_id"))
		rec, e := getWheel(uid, id)
		if errors.Is(e, sql.ErrNoRows) {
			fail(w, 404, "转盘不存在或不可见")
			return
		}
		if e != nil {
			fail(w, 500, "读取转盘失败")
			return
		}
		if !rec.Editable {
			fail(w, 403, "只有创建者可以编辑自定义转盘")
			return
		}
		p, ok := decodeWheel(w, r)
		if !ok {
			return
		}
		if p.Revision != rec.Revision {
			fail(w, 409, "转盘已被更新，请加载最新版后合并")
			return
		}
		if msg := normalizeWheel(&p, rec.Kind, uid); msg != "" {
			fail(w, 400, msg)
			return
		}
		result, err := db.Exec(`UPDATE eat_wheels SET name=?,visibility=?,items_json=?,viewers_json=?,auto_dishes=?,excluded_json=?,revision=revision+1
          WHERE id=? AND revision=? AND (kind!='custom' OR owner_id=?)`, p.Name, p.Visibility, wheelJSON(p.Items), wheelJSON(p.Viewers), p.AutoDishes, wheelJSON(p.Excluded), id, p.Revision, uid)
		if err != nil {
			fail(w, 500, "保存失败，请重试")
			return
		}
		n, _ := result.RowsAffected()
		if n != 1 {
			fail(w, 409, "转盘已被更新，请加载最新版后合并")
			return
		}
		outputWheel(w, uid, id)
	})
	a.mux.HandleFunc("DELETE /api/eat/wheels/{wheel_id}", func(w http.ResponseWriter, r *http.Request) {
		uid, ok := auth(w, r)
		if !ok {
			return
		}
		id := parseIntSafe(r.PathValue("wheel_id"))
		rec, e := getWheel(uid, id)
		if errors.Is(e, sql.ErrNoRows) {
			fail(w, 404, "转盘不存在或不可见")
			return
		}
		if e != nil {
			fail(w, 500, "读取转盘失败")
			return
		}
		if rec.Kind != "custom" {
			fail(w, 403, "预设转盘不允许删除")
			return
		}
		if !rec.Editable {
			fail(w, 403, "只有创建者可以删除自定义转盘")
			return
		}
		rev := parseIntSafe(r.URL.Query().Get("revision"))
		res, err := db.Exec("DELETE FROM eat_wheels WHERE id=? AND kind='custom' AND owner_id=? AND revision=?", id, uid, rev)
		if err != nil {
			fail(w, 500, "删除失败，请重试")
			return
		}
		n, _ := res.RowsAffected()
		if n != 1 {
			fail(w, 409, "转盘已被更新，请刷新后再操作")
			return
		}
		okJSON(w, map[string]any{"ok": true})
	})
}
