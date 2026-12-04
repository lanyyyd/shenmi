package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

// ============================================================ 通用小工具

func miscBool(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		s := strings.ToLower(strings.TrimSpace(x))
		return s == "1" || s == "true" || s == "yes" || s == "on"
	}
	return asInt(v) != 0
}

func miscJSONString(v any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return ""
	}
	return strings.TrimRight(buf.String(), "\n")
}

func miscMap(raw string) map[string]any {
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

func miscIntSetting(key string, def int64) int64 {
	raw := strings.TrimSpace(getSetting(key))
	if raw == "" {
		return def
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return def
	}
	return n
}

// ============================================================ tips

const (
	miscDefaultHitokotoAPI = "https://v1.hitokoto.cn/?encode=text"
	miscFallbackTip        = "今天也要顺顺利利。"
	miscMaxTipContent      = 200
	miscDefaultManualW     = 10
	miscDefaultHKWeight    = 1
)

var miscSpaceRe = regexp.MustCompile(`[\r\n]+`)

func miscCleanContent(v any) string {
	text := miscSpaceRe.ReplaceAllString(asStr(v), " ")
	return truncateRunes(strings.TrimSpace(text), miscMaxTipContent)
}

func miscClampWeight(v any, def int64) int64 {
	n, ok := miscNumber(v)
	if !ok {
		return def
	}
	if n < 0 {
		n = 0
	}
	if n > 1000 {
		n = 1000
	}
	return n
}

func miscNumber(v any) (int64, bool) {
	switch x := v.(type) {
	case float64:
		return int64(x), true
	case int64:
		return x, true
	case int:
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
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	}
	return 0, false
}

func miscHitokotoURL() string {
	raw := strings.TrimSpace(getSetting("tips.hitokoto_api"))
	if raw == "" {
		raw = miscDefaultHitokotoAPI
	}
	low := strings.ToLower(raw)
	if !strings.HasPrefix(low, "http://") && !strings.HasPrefix(low, "https://") {
		return ""
	}
	return raw
}

func miscFetchHitokoto(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	q := u.Query()
	q.Set("_t", strconv.FormatInt(nowMs(), 10))
	u.RawQuery = q.Encode()
	req, err := http.NewRequest("GET", u.String(), nil)
	if err != nil {
		return ""
	}
	req.Header.Set("User-Agent", "TeaTT-Pocket/1.0")
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return ""
	}
	rawBytes, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return ""
	}
	text := strings.TrimSpace(string(rawBytes))
	if strings.HasPrefix(text, "{") {
		var data map[string]any
		if json.Unmarshal(rawBytes, &data) == nil {
			text = strings.TrimSpace(asStr(data["hitokoto"]))
			if text == "" {
				text = strings.TrimSpace(asStr(data["text"]))
			}
		}
	}
	return miscCleanContent(text)
}

func registerTipsRoutes(a *App) {
	a.mux.HandleFunc("GET /api/tips/next", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store, max-age=0")
		type tipItem struct {
			text   string
			weight int64
		}
		manual := []tipItem{}
		for _, row := range queryMaps("SELECT content, weight FROM tips WHERE active = 1 ORDER BY id") {
			text := miscCleanContent(row["content"])
			if text == "" {
				continue
			}
			weight := miscClampWeight(row["weight"], 0)
			if weight <= 0 {
				weight = miscDefaultManualW
			}
			manual = append(manual, tipItem{text, weight})
		}

		hkWeight := int64(0)
		if getSetting("tips.hitokoto_enabled") != "0" {
			hkWeight = miscIntSetting("tips.hitokoto_weight", miscDefaultHKWeight)
			if hkWeight < 0 {
				hkWeight = 0
			}
		}
		total := hkWeight
		for _, it := range manual {
			total += it.weight
		}
		if total <= 0 {
			okJSON(w, map[string]any{"ok": true, "content": miscFallbackTip, "source": "fallback"})
			return
		}
		roll := rand.Float64() * float64(total)
		acc := 0.0
		for _, it := range manual {
			acc += float64(it.weight)
			if roll < acc {
				okJSON(w, map[string]any{"ok": true, "content": it.text, "source": "manual"})
				return
			}
		}
		if hkWeight > 0 {
			if text := miscFetchHitokoto(miscHitokotoURL()); text != "" {
				okJSON(w, map[string]any{"ok": true, "content": text, "source": "hitokoto"})
				return
			}
		}
		if len(manual) > 0 {
			best := manual[0]
			for _, it := range manual[1:] {
				if it.weight > best.weight {
					best = it
				}
			}
			okJSON(w, map[string]any{"ok": true, "content": best.text, "source": "manual"})
			return
		}
		okJSON(w, map[string]any{"ok": true, "content": miscFallbackTip, "source": "fallback"})
	})

	a.mux.HandleFunc("GET /api/admin/tips", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		tips := []map[string]any{}
		for _, row := range queryMaps("SELECT id, content, weight, active, created_at FROM tips ORDER BY weight DESC, id DESC") {
			weight := miscDefaultManualW
			if row["weight"] != nil {
				weight = int(asInt(row["weight"]))
			}
			tips = append(tips, map[string]any{
				"id":        asInt(row["id"]),
				"content":   asStr(row["content"]),
				"weight":    weight,
				"active":    asBool(row["active"]),
				"createdAt": asInt(row["created_at"]),
			})
		}
		api := getSetting("tips.hitokoto_api")
		if api == "" {
			api = miscDefaultHitokotoAPI
		}
		hw := miscIntSetting("tips.hitokoto_weight", miscDefaultHKWeight)
		if hw < 0 {
			hw = 0
		}
		okJSON(w, map[string]any{
			"ok":   true,
			"tips": tips,
			"config": map[string]any{
				"api":             api,
				"hitokotoWeight":  hw,
				"hitokotoEnabled": getSetting("tips.hitokoto_enabled") != "0",
			},
			"defaults": map[string]any{
				"api":            miscDefaultHitokotoAPI,
				"hitokotoWeight": miscDefaultHKWeight,
				"manualWeight":   miscDefaultManualW,
			},
		})
	})

	a.mux.HandleFunc("POST /api/admin/tips", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		content := miscCleanContent(body["content"])
		if content == "" {
			fail(w, 400, "内容不能为空")
			return
		}
		weight := miscDefaultManualW
		if v, ok := body["weight"]; ok {
			weight = int(miscClampWeight(v, miscDefaultManualW))
		}
		active := int64(1)
		if v, ok := body["active"]; ok && !miscBool(v) {
			active = 0
		}
		tid := execSQL("INSERT INTO tips (content, weight, active, created_at) VALUES (?,?,?,?)",
			content, weight, active, nowMs())
		okJSON(w, map[string]any{"ok": true, "id": tid})
	})

	a.mux.HandleFunc("PUT /api/admin/tips/{tip_id}", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		tipID := parseIntSafe(r.PathValue("tip_id"))
		if queryMap("SELECT id FROM tips WHERE id = ?", tipID) == nil {
			fail(w, 404, "条目不存在")
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		fields := []string{}
		args := []any{}
		if v, ok := body["content"]; ok {
			content := miscCleanContent(v)
			if content == "" {
				fail(w, 400, "内容不能为空")
				return
			}
			fields = append(fields, "content = ?")
			args = append(args, content)
		}
		if v, ok := body["weight"]; ok {
			fields = append(fields, "weight = ?")
			args = append(args, miscClampWeight(v, miscDefaultManualW))
		}
		if v, ok := body["active"]; ok {
			active := int64(0)
			if miscBool(v) {
				active = 1
			}
			fields = append(fields, "active = ?")
			args = append(args, active)
		}
		if len(fields) == 0 {
			okJSON(w, map[string]any{"ok": true})
			return
		}
		args = append(args, tipID)
		execUpdate("UPDATE tips SET "+strings.Join(fields, ", ")+" WHERE id = ?", args...)
		okJSON(w, map[string]any{"ok": true})
	})

	a.mux.HandleFunc("DELETE /api/admin/tips/{tip_id}", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		tipID := parseIntSafe(r.PathValue("tip_id"))
		if execUpdate("DELETE FROM tips WHERE id = ?", tipID) == 0 {
			fail(w, 404, "条目不存在")
			return
		}
		okJSON(w, map[string]any{"ok": true})
	})

	a.mux.HandleFunc("POST /api/admin/tips/config", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		if v, ok := body["api"]; ok {
			api := strings.TrimSpace(asStr(v))
			if api == "" {
				api = miscDefaultHitokotoAPI
			}
			low := strings.ToLower(api)
			if !strings.HasPrefix(low, "http://") && !strings.HasPrefix(low, "https://") {
				fail(w, 400, "API 地址必须以 http:// 或 https:// 开头")
				return
			}
			setSetting("tips.hitokoto_api", truncateRunes(api, 500))
		}
		if v, ok := body["hitokotoWeight"]; ok {
			n := miscClampWeight(v, miscDefaultHKWeight)
			setSetting("tips.hitokoto_weight", strconv.FormatInt(n, 10))
		}
		if v, ok := body["hitokotoEnabled"]; ok {
			val := "0"
			if miscBool(v) {
				val = "1"
			}
			setSetting("tips.hitokoto_enabled", val)
		}
		okJSON(w, map[string]any{"ok": true})
	})
}

// ============================================================ 云壁纸库

var miscImageExts = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".bmp": true}

const miscWallMax = 20 * 1024 * 1024

func miscWallDir(a *App) string {
	dir := filepath.Join(a.cfg.UploadDir, "wallpapers")
	_ = os.MkdirAll(dir, 0o755)
	return dir
}

func registerWallpaperRoutes(a *App) {
	_ = miscWallDir(a)

	a.mux.HandleFunc("GET /api/wallpapers", func(w http.ResponseWriter, r *http.Request) {
		items := []map[string]any{}
		for _, row := range queryMaps("SELECT * FROM wallpapers ORDER BY id DESC") {
			items = append(items, map[string]any{
				"id":         asInt(row["id"]),
				"title":      asStr(row["title"]),
				"url":        "/uploads/wallpapers/" + asStr(row["file_name"]),
				"size":       asInt(row["size"]),
				"created_at": asInt(row["created_at"]),
			})
		}
		okJSON(w, map[string]any{"ok": true, "wallpapers": items})
	})

	a.mux.HandleFunc("POST /api/wallpapers/admin/upload", func(w http.ResponseWriter, r *http.Request) {
		admin, ok := a.requireAdmin(w, r)
		if !ok {
			return
		}
		if err := r.ParseMultipartForm(8 << 20); err != nil {
			fail(w, 400, "上传失败：无法解析文件")
			return
		}
		dir := miscWallDir(a)
		items := []map[string]any{}
		errors := []string{}
		var headers []*multipart.FileHeader
		if r.MultipartForm != nil {
			headers = r.MultipartForm.File["files"]
		}
		for _, hdr := range headers {
			rawName := hdr.Filename
			ext := strings.ToLower(filepath.Ext(rawName))
			if !miscImageExts[ext] {
				name := rawName
				if name == "" {
					name = "未命名"
				}
				errors = append(errors, name+"：只支持 png / jpg / jpeg / gif / webp / bmp")
				continue
			}
			f, err := hdr.Open()
			if err != nil {
				errors = append(errors, rawName+"：读取失败")
				continue
			}
			data, err := io.ReadAll(io.LimitReader(f, miscWallMax+1))
			_ = f.Close()
			if err != nil {
				errors = append(errors, rawName+"：读取失败")
				continue
			}
			name := rawName
			if name == "" {
				name = "未命名"
			}
			if len(data) == 0 {
				errors = append(errors, name+"：文件为空")
				continue
			}
			if len(data) > miscWallMax {
				errors = append(errors, name+"：超过 20MB")
				continue
			}
			stored := fmt.Sprintf("%d-%s%s", nowMs(), randomHex(3), ext)
			if err := os.WriteFile(filepath.Join(dir, stored), data, 0o644); err != nil {
				errors = append(errors, name+"：保存失败")
				continue
			}
			title := truncateRunes(strings.TrimSuffix(filepath.Base(rawName), filepath.Ext(rawName)), 60)
			wid := execSQL("INSERT INTO wallpapers (title, file_name, size, created_by, created_at) VALUES (?,?,?,?,?)",
				title, stored, len(data), asInt(admin["id"]), nowS())
			items = append(items, map[string]any{
				"id":    wid,
				"title": title,
				"url":   "/uploads/wallpapers/" + stored,
				"size":  len(data),
			})
		}
		okJSON(w, map[string]any{"ok": len(items) > 0, "count": len(items), "items": items, "errors": errors})
	})

	a.mux.HandleFunc("PUT /api/wallpapers/admin/{wid}", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		wid := parseIntSafe(r.PathValue("wid"))
		if queryMap("SELECT id FROM wallpapers WHERE id=?", wid) == nil {
			fail(w, 404, "壁纸不存在")
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		title := truncateRunes(strings.TrimSpace(asStr(body["title"])), 60)
		execUpdate("UPDATE wallpapers SET title=? WHERE id=?", title, wid)
		okJSON(w, map[string]any{"ok": true})
	})

	a.mux.HandleFunc("DELETE /api/wallpapers/admin/{wid}", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		wid := parseIntSafe(r.PathValue("wid"))
		row := queryMap("SELECT file_name FROM wallpapers WHERE id=?", wid)
		if row == nil {
			fail(w, 404, "壁纸不存在")
			return
		}
		execUpdate("DELETE FROM wallpapers WHERE id=?", wid)
		_ = os.Remove(filepath.Join(miscWallDir(a), filepath.Base(asStr(row["file_name"]))))
		okJSON(w, map[string]any{"ok": true})
	})
}

// ============================================================ 客户端个性化设置

const miscMaxBackground = 60 * 1024 * 1024

var miscBackgroundExts = map[string]bool{
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".bmp": true, ".webp": true,
	".mp4": true, ".m4v": true, ".mov": true, ".wmv": true, ".avi": true, ".mkv": true,
}

func miscBackgroundDir(a *App) string {
	dir := filepath.Join(a.cfg.UploadDir, "backgrounds")
	_ = os.MkdirAll(dir, 0o755)
	return dir
}

func miscReadClientSettings(userID int64) (map[string]any, int64) {
	row := queryMap("SELECT value, updated_at FROM user_client_settings WHERE user_id = ?", userID)
	if row == nil {
		return map[string]any{}, 0
	}
	data := map[string]any{}
	raw := strings.TrimSpace(asStr(row["value"]))
	if raw == "" {
		raw = "{}"
	}
	var v any
	if json.Unmarshal([]byte(raw), &v) == nil {
		if m, ok := v.(map[string]any); ok {
			data = m
		}
	}
	return data, asInt(row["updated_at"])
}

func miscWriteClientSettings(userID int64, data map[string]any) int64 {
	now := nowMs()
	execSQL(`INSERT INTO user_client_settings (user_id, value, updated_at) VALUES (?,?,?)
		ON CONFLICT(user_id) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`,
		userID, miscJSONString(data), now)
	return now
}

func miscBackgroundFiles(a *App, userID int64) []string {
	dir := miscBackgroundDir(a)
	matches, _ := filepath.Glob(filepath.Join(dir, fmt.Sprintf("user-%d-*", userID)))
	return matches
}

func registerClientSettingsRoutes(a *App) {
	_ = miscBackgroundDir(a)

	a.mux.HandleFunc("GET /api/client-settings", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		userID := asInt(u["id"])
		data, updatedAt := miscReadClientSettings(userID)
		files := miscBackgroundFiles(a, userID)
		if len(files) > 0 {
			path := files[0]
			size := int64(0)
			if st, err := os.Stat(path); err == nil {
				size = st.Size()
			}
			bg := map[string]any{
				"name": filepath.Base(path),
				"url":  "/uploads/backgrounds/" + filepath.Base(path),
				"size": size,
			}
			stored, _ := data["background"].(map[string]any)
			if stored != nil && asStr(stored["name"]) == asStr(bg["name"]) && asStr(stored["sha256"]) != "" {
				bg["sha256"] = asStr(stored["sha256"])
			} else if raw, err := os.ReadFile(path); err == nil {
				sum := sha256.Sum256(raw)
				bg["sha256"] = hex.EncodeToString(sum[:])
			}
			data["background"] = bg
		} else {
			delete(data, "background")
		}
		var settings any
		if len(data) > 0 {
			settings = data
		}
		okJSON(w, map[string]any{"ok": true, "settings": settings, "updatedAt": updatedAt})
	})

	a.mux.HandleFunc("PUT /api/client-settings", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		incoming, ok := body["settings"].(map[string]any)
		if !ok {
			okJSON(w, map[string]any{"ok": false, "error": "缺少 settings"})
			return
		}
		delete(incoming, "background")
		userID := asInt(u["id"])
		old, _ := miscReadClientSettings(userID)
		if bg, exists := old["background"]; exists {
			incoming["background"] = bg
		}
		now := miscWriteClientSettings(userID, incoming)
		okJSON(w, map[string]any{"ok": true, "updatedAt": now})
	})

	a.mux.HandleFunc("POST /api/client-settings/background", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		if err := r.ParseMultipartForm(8 << 20); err != nil {
			okJSON(w, map[string]any{"ok": false, "error": "上传失败：无法解析文件"})
			return
		}
		file, hdr, err := r.FormFile("file")
		if err != nil {
			okJSON(w, map[string]any{"ok": false, "error": "缺少文件"})
			return
		}
		defer file.Close()
		ext := strings.ToLower(filepath.Ext(hdr.Filename))
		if !miscBackgroundExts[ext] {
			okJSON(w, map[string]any{"ok": false, "error": "只支持图片或视频格式"})
			return
		}
		data, err := io.ReadAll(io.LimitReader(file, miscMaxBackground+1))
		if err != nil {
			okJSON(w, map[string]any{"ok": false, "error": "读取文件失败"})
			return
		}
		if len(data) == 0 {
			okJSON(w, map[string]any{"ok": false, "error": "文件为空"})
			return
		}
		if len(data) > miscMaxBackground {
			okJSON(w, map[string]any{"ok": false, "error": "背景文件不能超过 60MB"})
			return
		}
		userID := asInt(u["id"])
		for _, old := range miscBackgroundFiles(a, userID) {
			_ = os.Remove(old)
		}
		name := fmt.Sprintf("user-%d-%s%s", userID, randomHex(4), ext)
		if err := os.WriteFile(filepath.Join(miscBackgroundDir(a), name), data, 0o644); err != nil {
			okJSON(w, map[string]any{"ok": false, "error": "保存文件失败"})
			return
		}
		sum := sha256.Sum256(data)
		info := map[string]any{
			"name":   name,
			"url":    "/uploads/backgrounds/" + name,
			"size":   len(data),
			"sha256": hex.EncodeToString(sum[:]),
		}
		stored, _ := miscReadClientSettings(userID)
		stored["background"] = info
		miscWriteClientSettings(userID, stored)
		okJSON(w, map[string]any{"ok": true, "background": info})
	})

	a.mux.HandleFunc("DELETE /api/client-settings/background", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		userID := asInt(u["id"])
		for _, old := range miscBackgroundFiles(a, userID) {
			_ = os.Remove(old)
		}
		stored, _ := miscReadClientSettings(userID)
		delete(stored, "background")
		miscWriteClientSettings(userID, stored)
		okJSON(w, map[string]any{"ok": true})
	})
}

// ============================================================ QA 题库核心（qa_core 移植）

const miscQASchema = `
CREATE TABLE IF NOT EXISTS qa_questions (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    type          TEXT NOT NULL DEFAULT 'choice',
    stem          TEXT NOT NULL,
    stem_norm     TEXT NOT NULL,
    stem_head     TEXT NOT NULL DEFAULT '',
    options       TEXT NOT NULL DEFAULT '[]',
    answer_letter TEXT,
    answer_text   TEXT NOT NULL DEFAULT '',
    subject       TEXT DEFAULT '',
    status        TEXT NOT NULL DEFAULT 'pending',
    quality       REAL NOT NULL DEFAULT 0.5,
    hit_count     INTEGER NOT NULL DEFAULT 0,
    created_by    INTEGER,
    created_at    INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_qa_head   ON qa_questions(stem_head, status);
CREATE INDEX IF NOT EXISTS idx_qa_status ON qa_questions(status, id);
CREATE TABLE IF NOT EXISTS qa_variants (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    question_id INTEGER NOT NULL,
    stem_norm   TEXT NOT NULL,
    raw_ocr     TEXT DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_qav_qid ON qa_variants(question_id);
CREATE TABLE IF NOT EXISTS qa_votes (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    question_id   INTEGER NOT NULL,
    answer_letter TEXT,
    answer_text   TEXT NOT NULL DEFAULT '',
    source        TEXT NOT NULL DEFAULT 'ai',
    model         TEXT DEFAULT '',
    confidence    REAL DEFAULT 0,
    weight        REAL NOT NULL DEFAULT 1,
    user_id       INTEGER,
    created_at    INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_qav_q ON qa_votes(question_id, id);
CREATE TABLE IF NOT EXISTS qa_models (
    id         TEXT PRIMARY KEY,
    name       TEXT NOT NULL,
    base_url   TEXT NOT NULL,
    api_key    TEXT NOT NULL DEFAULT '',
    model_name TEXT NOT NULL,
    role       TEXT DEFAULT 'fast',
    enabled    INTEGER NOT NULL DEFAULT 1,
    sort       INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS qa_prompts (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    type       TEXT NOT NULL,
    version    INTEGER NOT NULL DEFAULT 1,
    template   TEXT NOT NULL,
    enabled    INTEGER NOT NULL DEFAULT 1,
    created_at INTEGER NOT NULL
);
`

const miscQADefaultPrompt = "你是答题助手。根据题目给出最可能的正确答案。\n\n" +
	"题目类型：{{type}}\n题干：{{stem}}\n选项：{{options}}\n\n" +
	"要求：\n" +
	"1. 只输出 JSON，不要 markdown 代码块，不要任何前后缀解释。\n" +
	"2. 格式：{\"type\":\"choice|multi|judge|fill|short\",\"answer_letter\":\"A\",\"answer_text\":\"...\",\"explain\":\"不超过40字\",\"confidence\":0.0-1.0}\n" +
	"3. 选择题：answer_letter 必须是给定选项中的一个字母；answer_text 原样复制该选项文本。\n" +
	"4. 多选题：answer_letter 用英文逗号分隔，如 \"A,C\"，按字母升序。\n" +
	"5. 判断题：answer_letter 固定为 \"T\" 或 \"F\"，answer_text 为 \"正确\" 或 \"错误\"。\n" +
	"6. 填空题：answer_letter 留空，answer_text 只给答案本身，多个空用「；」分隔。\n" +
	"7. 简答题：answer_letter 留空，answer_text 分点作答，每点不超过 40 字，总长不超过 200 字。\n" +
	"8. 信息不足以确定时 confidence 给 0.4 以下，不要编造。"

const miscQADefaultVisionPrompt = "你是答题助手。图片是一道题的截图，画面里可能混着与题目无关的内容" +
	"（导航栏、按钮、广告、温馨提示、版权声明、聊天消息、水印、页码）。\n\n" +
	"先从图里找出真正的「题干」和它的「全部选项」，再作答。\n\n" +
	"要求：\n" +
	"1. 只输出 JSON，不要 markdown 代码块，不要任何前后缀解释。\n" +
	"2. 格式：{\"type\":\"choice|multi|judge|fill|short\",\"stem\":\"题干全文\"," +
	"\"options\":[{\"key\":\"A\",\"text\":\"...\"}],\"answer_letter\":\"A\",\"answer_text\":\"...\"," +
	"\"explain\":\"不超过40字\",\"confidence\":0.0-1.0}\n" +
	"3. type 判断：有 A/B/C/D 选项的是 choice；问「以下正确的有」「多选」的是 multi；" +
	"只有对错或 √/× 的是 judge；没有选项的是 fill 或 short。\n" +
	"4. 选择题：answer_letter 用图里选项的字母；answer_text 原样复制该选项文本。\n" +
	"5. 多选题：answer_letter 用英文逗号分隔，如 \"A,C\"，按字母升序。\n" +
	"6. 判断题：answer_letter 固定为 \"T\" 或 \"F\"，answer_text 为 \"正确\" 或 \"错误\"。\n" +
	"7. 填空题 / 简答题：answer_letter 留空，answer_text 只给答案本身。\n" +
	"8. stem 和 options 必须逐字抄图里的内容，不要改写、不要补全、不要自己编选项；" +
	"看不清就用最接近的字。\n" +
	"9. 只回答图里真正的那道题。「请仔细阅读」「本卷满分 100 分」这类提示语、" +
	"广告、页码、按钮文字都不是题目，不要拿来作答。\n" +
	"10. 图里确实没有题目时，confidence 给 0，answer_text 写「未识别到题目」。"

var miscQASchemaOnce sync.Once

func miscEnsureQASchema() {
	miscQASchemaOnce.Do(func() {
		if _, err := db.Exec(miscQASchema); err != nil {
			return
		}
		if queryMap("SELECT id FROM qa_prompts LIMIT 1") == nil {
			execSQL("INSERT INTO qa_prompts (type, version, template, enabled, created_at) VALUES (?,?,?,1,?)",
				"vision", 1, miscQADefaultVisionPrompt, nowMs())
			execSQL("INSERT INTO qa_prompts (type, version, template, enabled, created_at) VALUES (?,?,?,1,?)",
				"default", 1, miscQADefaultPrompt, nowMs())
		}
	})
}

func miscQANormalize(text string) string {
	if text == "" {
		return ""
	}
	var b strings.Builder
	for _, ch := range text {
		if unicode.IsSpace(ch) || unicode.IsPunct(ch) || unicode.IsSymbol(ch) || unicode.IsControl(ch) {
			continue
		}
		b.WriteRune(unicode.ToLower(ch))
	}
	return b.String()
}

func miscQAGrams(s string, n int) map[string]int {
	rs := []rune(s)
	if len(rs) < n {
		n = len(rs)
		if n < 1 {
			n = 1
		}
	}
	out := map[string]int{}
	for i := 0; i+n <= len(rs); i++ {
		out[string(rs[i:i+n])]++
	}
	return out
}

func miscQADice(a, b string) float64 {
	if a == "" || b == "" {
		return 0
	}
	if a == b {
		return 1
	}
	minLen := len([]rune(a))
	if len([]rune(b)) < minLen {
		minLen = len([]rune(b))
	}
	n := 3
	if minLen < 3 {
		n = 2
	}
	ca := miscQAGrams(a, n)
	cb := miscQAGrams(b, n)
	inter := 0
	for k, v := range ca {
		if w, ok := cb[k]; ok {
			if w < v {
				inter += w
			} else {
				inter += v
			}
		}
	}
	total := 0
	for _, v := range ca {
		total += v
	}
	for _, v := range cb {
		total += v
	}
	if total == 0 {
		return 0
	}
	return 2.0 * float64(inter) / float64(total)
}

func miscQALev(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	if a == b {
		return 0
	}
	if len(ra) == 0 {
		return len(rb)
	}
	if len(rb) == 0 {
		return len(ra)
	}
	prev := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i, ca := range ra {
		cur := make([]int, len(rb)+1)
		cur[0] = i + 1
		for j, cb := range rb {
			best := prev[j] + 1
			if cur[j]+1 < best {
				best = cur[j] + 1
			}
			cost := 1
			if ca == cb {
				cost = 0
			}
			if prev[j]+cost < best {
				best = prev[j] + cost
			}
			cur[j+1] = best
		}
		prev = cur
	}
	return prev[len(rb)]
}

func miscQAOptionSimilarity(a, b string) float64 {
	if a == "" || b == "" {
		return 0
	}
	if a == b {
		return 1
	}
	la, lb := len([]rune(a)), len([]rune(b))
	if la <= 5 || lb <= 5 {
		maxLen := la
		if lb > maxLen {
			maxLen = lb
		}
		return 1.0 - float64(miscQALev(a, b))/float64(maxLen)
	}
	return miscQADice(a, b)
}

var (
	miscQASplitKeysRe = regexp.MustCompile(`[,，;；/、]`)
	miscQAFragile     = []string{"以上都", "都不对", "以上均", "全部正确", "全部错误", "以上答案", "全都对", "都不正确"}
)

func miscQASplitKeys(letter string) []string {
	if letter == "" {
		return nil
	}
	out := []string{}
	for _, k := range miscQASplitKeysRe.Split(letter, -1) {
		k = strings.ToUpper(strings.TrimSpace(k))
		if k != "" {
			out = append(out, k)
		}
	}
	return out
}

func miscQANormOption(text, key string) string {
	n := miscQANormalize(text)
	if n == "" {
		n = miscQANormalize(key)
	}
	switch n {
	case "正确", "对", "是", "t", "true", "yes":
		return "对"
	case "错误", "错", "否", "f", "false", "no":
		return "错"
	}
	return n
}

// miscQAMapOptions 把题库答案字母翻译成本地选项字母。
func miscQAMapOptions(local, dbOpts []map[string]any, dbAnswer string) (bool, string, string, bool) {
	if len(local) == 0 || len(dbOpts) == 0 {
		return false, "", "选项为空", false
	}
	if len(local) != len(dbOpts) {
		return false, "", fmt.Sprintf("选项数量不一致（本地 %d / 题库 %d）", len(local), len(dbOpts)), false
	}
	ln := make([]string, len(local))
	for i, o := range local {
		ln[i] = miscQANormOption(asStr(o["text"]), asStr(o["key"]))
	}
	dn := make([]string, len(dbOpts))
	for i, o := range dbOpts {
		dn[i] = miscQANormOption(asStr(o["text"]), asStr(o["key"]))
	}
	fragile := false
	for _, o := range append(append([]map[string]any{}, dbOpts...), local...) {
		t := asStr(o["text"])
		for _, p := range miscQAFragile {
			if strings.Contains(t, p) {
				fragile = true
				break
			}
		}
	}
	threshold := 0.60
outer:
	for i := 0; i < len(dn); i++ {
		for j := i + 1; j < len(dn); j++ {
			if miscQAOptionSimilarity(dn[i], dn[j]) >= 0.85 {
				threshold = 0.92
				break outer
			}
		}
	}
	type pair struct {
		sim  float64
		i, j int
	}
	pairs := []pair{}
	for i := range dbOpts {
		for j := range local {
			pairs = append(pairs, pair{miscQAOptionSimilarity(dn[i], ln[j]), i, j})
		}
	}
	sort.Slice(pairs, func(x, y int) bool { return pairs[x].sim > pairs[y].sim })

	mapping := map[string]string{}
	usedLocal := map[int]bool{}
	for _, p := range pairs {
		if p.sim < threshold {
			break
		}
		dk := strings.ToUpper(asStr(dbOpts[p.i]["key"]))
		if _, exists := mapping[dk]; exists || usedLocal[p.j] {
			continue
		}
		mapping[dk] = strings.ToUpper(asStr(local[p.j]["key"]))
		usedLocal[p.j] = true
	}
	if len(mapping) != len(dbOpts) {
		missing := []string{}
		for _, o := range dbOpts {
			if _, ok := mapping[strings.ToUpper(asStr(o["key"]))]; !ok {
				missing = append(missing, asStr(o["text"]))
			}
		}
		return false, "", "仅匹配 " + strconv.Itoa(len(mapping)) + "/" + strconv.Itoa(len(dbOpts)) +
			" 个选项（缺：" + strings.Join(missing, "/") + "）", fragile
	}
	out := []string{}
	seen := map[string]bool{}
	for _, k := range miscQASplitKeys(dbAnswer) {
		mapped, ok := mapping[k]
		if !ok {
			return false, "", "题库答案 " + k + " 不在选项内", fragile
		}
		if !seen[mapped] {
			seen[mapped] = true
			out = append(out, mapped)
		}
	}
	if len(out) == 0 {
		return false, "", "题库答案为空的映射结果", fragile
	}
	return true, strings.Join(out, ","), "", fragile
}

func miscQALoadOptions(v any) []map[string]any {
	out := []map[string]any{}
	switch x := v.(type) {
	case string:
		var arr any
		if json.Unmarshal([]byte(x), &arr) != nil {
			return out
		}
		return miscQALoadOptions(arr)
	case []any:
		for _, it := range x {
			if m, ok := it.(map[string]any); ok {
				out = append(out, m)
			}
		}
	case []map[string]any:
		out = x
	}
	return out
}

func miscQAVariantsFor(ids []int64) map[int64][]string {
	out := map[int64][]string{}
	if len(ids) == 0 {
		return out
	}
	for _, id := range ids {
		for _, row := range queryMaps("SELECT question_id, stem_norm FROM qa_variants WHERE question_id = ?", id) {
			norm := asStr(row["stem_norm"])
			if norm != "" {
				out[asInt(row["question_id"])] = append(out[asInt(row["question_id"])], norm)
			}
		}
	}
	return out
}

func miscQAAnswerByText(local, dbOpts []map[string]any, dbText, dbLetter string) string {
	answer := miscQANormalize(dbText)
	if answer == "" {
		target := strings.ToUpper(strings.TrimSpace(dbLetter))
		for _, o := range dbOpts {
			if strings.ToUpper(strings.TrimSpace(asStr(o["key"]))) == target {
				answer = miscQANormOption(asStr(o["text"]), asStr(o["key"]))
				break
			}
		}
	}
	if answer == "" {
		return ""
	}
	type scored struct {
		sim float64
		key string
	}
	list := []scored{}
	for _, o := range local {
		key := strings.ToUpper(strings.TrimSpace(asStr(o["key"])))
		norm := miscQANormOption(asStr(o["text"]), key)
		list = append(list, scored{miscQAOptionSimilarity(answer, norm), key})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].sim > list[j].sim })
	if len(list) == 0 {
		return ""
	}
	second := 0.0
	if len(list) > 1 {
		second = list[1].sim
	}
	if list[0].sim >= 0.62 && (list[0].sim >= 0.85 || list[0].sim-second >= 0.12) {
		return list[0].key
	}
	return ""
}

func miscQARememberVariant(qid int64, stemNorm string) {
	if stemNorm == "" {
		return
	}
	if m := queryMap("SELECT COUNT(*) AS c FROM qa_variants WHERE question_id = ?", qid); m != nil && asInt(m["c"]) >= 50 {
		return
	}
	if queryMap("SELECT id FROM qa_variants WHERE question_id = ? AND stem_norm = ? LIMIT 1", qid, stemNorm) != nil {
		return
	}
	execSQL("INSERT INTO qa_variants (question_id, stem_norm, raw_ocr) VALUES (?,?,?)", qid, stemNorm, "")
}

func miscQACandidates(stemNorm string) []map[string]any {
	rs := []rune(stemNorm)
	head8, head6 := stemNorm, stemNorm
	if len(rs) >= 8 {
		head8 = string(rs[:8])
	}
	if len(rs) >= 6 {
		head6 = string(rs[:6])
	}
	rows := queryMaps(`SELECT * FROM qa_questions WHERE status IN ('verified','pending')
		AND (stem_head = ? OR stem_head = ?) LIMIT 80`, head8, head6)
	if len(rows) >= 5 {
		return rows
	}
	total := int64(0)
	if m := queryMap("SELECT COUNT(*) AS c FROM qa_questions"); m != nil {
		total = asInt(m["c"])
	}
	if total > 0 && total <= 5000 {
		return queryMaps(`SELECT * FROM qa_questions WHERE status IN ('verified','pending')
			ORDER BY id DESC LIMIT 5000`)
	}
	return rows
}

func miscQAAvgOptionSimilarity(local, dbOpts []map[string]any) float64 {
	if len(local) == 0 || len(dbOpts) == 0 {
		return 0
	}
	ln := make([]string, len(local))
	for i, o := range local {
		ln[i] = miscQANormOption(asStr(o["text"]), asStr(o["key"]))
	}
	dn := make([]string, len(dbOpts))
	for i, o := range dbOpts {
		dn[i] = miscQANormOption(asStr(o["text"]), asStr(o["key"]))
	}
	total := 0.0
	for _, b := range dn {
		best := 0.0
		for _, a := range ln {
			if s := miscQAOptionSimilarity(b, a); s > best {
				best = s
			}
		}
		total += best
	}
	return total / float64(len(dn))
}

func miscQASearch(stem string, options []map[string]any, qtype string) map[string]any {
	miscEnsureQASchema()
	stemNorm := miscQANormalize(stem)
	if len([]rune(stemNorm)) < 4 {
		return map[string]any{"hit": false, "reason": "题干过短"}
	}
	rows := miscQACandidates(stemNorm)
	if len(rows) == 0 {
		return map[string]any{"hit": false, "reason": "题库无候选"}
	}
	ids := make([]int64, len(rows))
	for i, row := range rows {
		ids[i] = asInt(row["id"])
	}
	variants := miscQAVariantsFor(ids)

	var best map[string]any
	bestScore := 0.0
	bestReason := "相似度过低"

	for _, row := range rows {
		dbStem := asStr(row["stem_norm"])
		stemSim := miscQADice(stemNorm, dbStem)
		for _, variant := range variants[asInt(row["id"])] {
			if s := miscQADice(stemNorm, variant); s > stemSim {
				stemSim = s
			}
		}
		dbOpts := miscQALoadOptions(row["options"])
		optSim := 0.0
		if len(dbOpts) > 0 && len(options) > 0 {
			optSim = miscQAAvgOptionSimilarity(options, dbOpts)
		}
		var answerLetter string
		var score float64
		if len(dbOpts) > 0 {
			ok, localKey, reason, _ := miscQAMapOptions(options, dbOpts, asStr(row["answer_letter"]))
			if ok {
				optSim = 1.0
			} else if stemSim >= 0.90 {
				localKey = miscQAAnswerByText(options, dbOpts, asStr(row["answer_text"]), asStr(row["answer_letter"]))
				if localKey != "" {
					ok = true
					if optSim < 0.85 {
						optSim = 0.85
					}
				}
			}
			if !ok {
				bestReason = reason
				continue
			}
			answerLetter = localKey
			score = 0.7*stemSim + 0.3*optSim
		} else {
			answerLetter = asStr(row["answer_letter"])
			score = stemSim
		}
		if score <= bestScore {
			continue
		}
		bestScore = score
		confidence := "low"
		if score >= 0.92 {
			confidence = "high"
		}
		best = map[string]any{
			"hit":           true,
			"question_id":   asInt(row["id"]),
			"score":         float64(int(score*10000+0.5)) / 10000,
			"answer_letter": answerLetter,
			"answer_text":   asStr(row["answer_text"]),
			"confidence":    confidence,
			"source":        "db",
			"status":        asStr(row["status"]),
		}
	}
	if best == nil {
		return map[string]any{"hit": false, "reason": bestReason,
			"best_score": float64(int(bestScore*10000+0.5)) / 10000}
	}
	execUpdate("UPDATE qa_questions SET hit_count = hit_count + 1 WHERE id = ?", asInt(best["question_id"]))
	miscQARememberVariant(asInt(best["question_id"]), stemNorm)
	return best
}

// ---------- 上报、投票、聚合 ----------

func miscQAStatusOf(qid int64) string {
	if row := queryMap("SELECT status FROM qa_questions WHERE id = ?", qid); row != nil {
		return asStr(row["status"])
	}
	return "pending"
}

func miscQAAddVote(qid int64, letter any, text, source, model string, confidence float64, userID any) {
	weight := 1.0
	switch {
	case source == "manual":
		weight = 10.0
	case confidence >= 0.9:
		weight = 3.0
	case confidence >= 0.6:
		weight = 1.5
	}
	var letterVal any
	if s := strings.TrimSpace(asStr(letter)); s != "" {
		letterVal = s
	}
	execSQL(`INSERT INTO qa_votes (question_id, answer_letter, answer_text, source, model, confidence, weight, user_id, created_at)
		VALUES (?,?,?,?,?,?,?,?,?)`, qid, letterVal, text, source, model, confidence, weight, userID, nowMs())
}

func miscQAAggregate(qid int64) {
	rows := queryMaps("SELECT answer_letter, answer_text, weight FROM qa_votes WHERE question_id = ?", qid)
	if len(rows) == 0 {
		return
	}
	tally := map[string]float64{}
	texts := map[string]string{}
	for _, row := range rows {
		key := strings.ToUpper(strings.TrimSpace(asStr(row["answer_letter"])))
		if key == "" {
			key = truncateRunes(miscQANormalize(asStr(row["answer_text"])), 20)
		}
		tally[key] += asFloat(row["weight"])
		if _, exists := texts[key]; !exists {
			texts[key] = asStr(row["answer_text"])
		}
	}
	total := 0.0
	for _, v := range tally {
		total += v
	}
	if total <= 0 {
		return
	}
	topKey, topWeight := "", 0.0
	for k, v := range tally {
		if v > topWeight {
			topKey, topWeight = k, v
		}
	}
	share := topWeight / total
	voteCount := len(rows)
	status := "pending"
	if voteCount >= 3 && share >= 0.85 {
		status = "verified"
	} else if len(tally) > 1 && share < 0.65 {
		status = "conflict"
	}
	execUpdate("UPDATE qa_questions SET status = ?, answer_text = ?, quality = ? WHERE id = ?",
		status, texts[topKey], float64(int(share*1000+0.5))/1000, qid)
	if topKey != "" && len([]rune(topKey)) <= 3 {
		execUpdate("UPDATE qa_questions SET answer_letter = ? WHERE id = ?", topKey, qid)
	}
}

func asFloat(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int64:
		return float64(x)
	case int:
		return float64(x)
	case string:
		f, _ := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f
	}
	return 0
}

func miscQAForceVerify(qid int64, letter any, text string) {
	row := queryMap("SELECT status FROM qa_questions WHERE id = ?", qid)
	if row != nil && asStr(row["status"]) == "verified" {
		return
	}
	var letterVal any
	if s := strings.TrimSpace(asStr(letter)); s != "" {
		letterVal = s
	}
	execUpdate("UPDATE qa_questions SET status = 'verified', answer_letter = ?, answer_text = ?, quality = 1.0 WHERE id = ?",
		letterVal, text, qid)
}

func miscQAContribute(stem string, options []map[string]any, qtype string, letter any, answerText, source, model string,
	confidence float64, rawOCR string, userID any, forceVerified bool) map[string]any {
	miscEnsureQASchema()
	stemNorm := miscQANormalize(stem)
	if len([]rune(stemNorm)) < 4 {
		return map[string]any{"ok": false, "reason": "题干过短"}
	}
	rows := queryMaps(`SELECT * FROM qa_questions WHERE status IN ('verified','pending') ORDER BY id DESC LIMIT 3000`)
	for _, row := range rows {
		qid := asInt(row["id"])
		if miscQADice(stemNorm, asStr(row["stem_norm"])) >= 0.95 {
			miscQAAddVote(qid, letter, answerText, source, model, confidence, userID)
			if rawOCR != "" {
				execSQL("INSERT INTO qa_variants (question_id, stem_norm, raw_ocr) VALUES (?,?,?)",
					qid, stemNorm, truncateRunes(rawOCR, 4000))
			}
			miscQAAggregate(qid)
			if forceVerified {
				miscQAForceVerify(qid, letter, answerText)
			}
			return map[string]any{"question_id": qid, "merged": true, "status": miscQAStatusOf(qid)}
		}
	}
	stemHead := string([]rune(stemNorm)[:minInt(len([]rune(stemNorm)), 8)])
	var letterVal any
	if s := strings.TrimSpace(asStr(letter)); s != "" {
		letterVal = s
	}
	qid := execSQL(`INSERT INTO qa_questions (type, stem, stem_norm, stem_head, options, answer_letter,
		answer_text, status, created_by, created_at) VALUES (?,?,?,?,?,?,?,?,?,?)`,
		qtype, stem, stemNorm, stemHead, miscJSONString(options), letterVal, answerText, "pending", userID, nowMs())
	if rawOCR != "" {
		execSQL("INSERT INTO qa_variants (question_id, stem_norm, raw_ocr) VALUES (?,?,?)",
			qid, stemNorm, truncateRunes(rawOCR, 4000))
	}
	miscQAAddVote(qid, letter, answerText, source, model, confidence, userID)
	miscQAAggregate(qid)
	if forceVerified {
		miscQAForceVerify(qid, letter, answerText)
	}
	return map[string]any{"question_id": qid, "merged": false, "status": miscQAStatusOf(qid)}
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// ---------- 模型与提示词 ----------

func miscQAListModels(includeSecret bool) []map[string]any {
	miscEnsureQASchema()
	out := []map[string]any{}
	for _, row := range queryMaps("SELECT * FROM qa_models ORDER BY sort ASC, id ASC") {
		item := map[string]any{
			"id":         asStr(row["id"]),
			"name":       asStr(row["name"]),
			"base_url":   asStr(row["base_url"]),
			"model_name": asStr(row["model_name"]),
			"role":       asStr(row["role"]),
			"enabled":    asBool(row["enabled"]),
			"sort":       asInt(row["sort"]),
		}
		if includeSecret {
			item["api_key"] = asStr(row["api_key"])
		}
		out = append(out, item)
	}
	return out
}

func miscQAGetModel(modelID string) map[string]any {
	miscEnsureQASchema()
	if modelID != "" {
		if row := queryMap("SELECT * FROM qa_models WHERE id = ? AND enabled = 1", modelID); row != nil {
			return row
		}
	}
	return queryMap("SELECT * FROM qa_models WHERE enabled = 1 ORDER BY sort ASC LIMIT 1")
}

var miscQAVisionHints = []string{"vl", "vision", "4o", "omni", "glm-4v", "gemini", "claude-3", "claude-4", "gpt-4.1"}

func miscQALooksVision(model map[string]any) bool {
	role := strings.ToLower(asStr(model["role"]))
	name := strings.ToLower(asStr(model["model_name"]))
	if strings.Contains(role, "vision") {
		return true
	}
	for _, k := range miscQAVisionHints {
		if strings.Contains(name, k) {
			return true
		}
	}
	return false
}

func miscQAGetVisionModel(modelID string) map[string]any {
	miscEnsureQASchema()
	var explicit map[string]any
	if modelID != "" {
		if row := queryMap("SELECT * FROM qa_models WHERE id = ? AND enabled = 1", modelID); row != nil {
			explicit = row
			if miscQALooksVision(explicit) {
				return explicit
			}
		}
	}
	if row := queryMap("SELECT * FROM qa_models WHERE enabled = 1 AND lower(IFNULL(role,'')) LIKE '%vision%' ORDER BY sort ASC LIMIT 1"); row != nil {
		return row
	}
	if explicit != nil {
		return explicit
	}
	return miscQAGetModel("")
}

func miscQABuildPrompt(qtype, stem string, options []map[string]any) string {
	miscEnsureQASchema()
	row := queryMap("SELECT template FROM qa_prompts WHERE type = ? AND enabled = 1 ORDER BY version DESC LIMIT 1", qtype)
	if row == nil {
		row = queryMap("SELECT template FROM qa_prompts WHERE type = 'default' AND enabled = 1 ORDER BY version DESC LIMIT 1")
	}
	template := miscQADefaultPrompt
	if row != nil {
		template = asStr(row["template"])
	}
	lines := []string{}
	for _, o := range options {
		lines = append(lines, asStr(o["key"])+". "+asStr(o["text"]))
	}
	optText := strings.Join(lines, "\n")
	if optText == "" {
		optText = "（无选项）"
	}
	template = strings.ReplaceAll(template, "{{type}}", qtype)
	template = strings.ReplaceAll(template, "{{stem}}", stem)
	return strings.ReplaceAll(template, "{{options}}", optText)
}

func miscQABuildVisionPrompt() string {
	miscEnsureQASchema()
	row := queryMap("SELECT template FROM qa_prompts WHERE type = 'vision' AND enabled = 1 ORDER BY version DESC LIMIT 1")
	if row != nil && strings.TrimSpace(asStr(row["template"])) != "" {
		return asStr(row["template"])
	}
	return miscQADefaultVisionPrompt
}

func miscQAParseAIJSON(text string) map[string]any {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	s := strings.TrimSpace(text)
	if strings.HasPrefix(s, "```") {
		s = regexp.MustCompile("^```[a-zA-Z]*\\s*").ReplaceAllString(s, "")
		s = regexp.MustCompile("\\s*```$").ReplaceAllString(s, "")
		s = strings.TrimSpace(s)
	}
	start := strings.Index(s, "{")
	end := strings.LastIndex(s, "}")
	if start < 0 || end <= start {
		return nil
	}
	var obj map[string]any
	if json.Unmarshal([]byte(s[start:end+1]), &obj) != nil {
		return nil
	}
	return obj
}

func miscQAIsAlpha(s string) bool {
	rs := []rune(s)
	if len(rs) == 0 {
		return false
	}
	for _, ch := range rs {
		if !unicode.IsLetter(ch) {
			return false
		}
	}
	return true
}

func miscQASanitize(parsed map[string]any, options []map[string]any) map[string]any {
	qtype := strings.ToLower(asStr(parsed["type"]))
	if qtype == "" {
		qtype = "choice"
	}
	letter := strings.ToUpper(strings.TrimSpace(asStr(parsed["answer_letter"])))
	text := strings.TrimSpace(asStr(parsed["answer_text"]))
	confidence := asFloat(parsed["confidence"])

	if len([]rune(letter)) > 1 && miscQAIsAlpha(letter) && len(options) > 2 {
		letter = strings.Join(strings.Split(letter, ""), ",")
	}
	keys := map[string]string{}
	for _, o := range options {
		keys[strings.ToUpper(asStr(o["key"]))] = asStr(o["text"])
	}
	if len(keys) > 0 {
		wanted := miscQASplitKeys(letter)
		if len(wanted) == 0 {
			return nil
		}
		for _, k := range wanted {
			if _, ok := keys[k]; !ok {
				return nil
			}
		}
		if text == "" {
			parts := []string{}
			for _, k := range wanted {
				parts = append(parts, keys[k])
			}
			text = strings.Join(parts, "、")
		} else {
			best := 0.0
			for _, k := range wanted {
				if s := miscQADice(miscQANormalize(text), miscQANormalize(keys[k])); s > best {
					best = s
				}
			}
			if best < 0.5 {
				parts := []string{}
				for _, k := range wanted {
					parts = append(parts, keys[k])
				}
				text = strings.Join(parts, "、")
			}
		}
	}
	if confidence < 0 {
		confidence = 0
	}
	if confidence > 1 {
		confidence = 1
	}
	return map[string]any{
		"type":          qtype,
		"answer_letter": letter,
		"answer_text":   text,
		"explain":       truncateRunes(asStr(parsed["explain"]), 200),
		"confidence":    confidence,
	}
}

func miscQAVisionResult(parsed map[string]any) (map[string]any, string, []map[string]any) {
	qtype := strings.ToLower(asStr(parsed["type"]))
	if qtype == "" {
		qtype = "choice"
	}
	letter := strings.ToUpper(strings.TrimSpace(asStr(parsed["answer_letter"])))
	text := strings.TrimSpace(asStr(parsed["answer_text"]))
	stem := strings.TrimSpace(asStr(parsed["stem"]))
	confidence := asFloat(parsed["confidence"])

	opts := []map[string]any{}
	if raw, ok := parsed["options"].([]any); ok {
		for _, it := range raw {
			o, ok := it.(map[string]any)
			if !ok {
				continue
			}
			k := strings.ToUpper(strings.TrimSuffix(strings.TrimSpace(asStr(o["key"])), "."))
			t := strings.TrimSpace(asStr(o["text"]))
			if k != "" && t != "" {
				opts = append(opts, map[string]any{"key": k, "text": t})
			}
		}
	}
	if len([]rune(letter)) > 1 && miscQAIsAlpha(letter) && !strings.Contains(letter, ",") {
		letter = strings.Join(strings.Split(letter, ""), ",")
	}
	keys := map[string]string{}
	for _, o := range opts {
		keys[asStr(o["key"])] = asStr(o["text"])
	}
	if len(keys) > 0 {
		rawKeys := miscQASplitKeys(letter)
		wanted := []string{}
		for _, k := range rawKeys {
			if _, ok := keys[k]; ok {
				wanted = append(wanted, k)
			}
		}
		letterOK := len(wanted) > 0 && len(wanted) == len(rawKeys)
		agree := true
		if letterOK && text != "" && len(wanted) == 1 {
			agree = miscQADice(miscQANormalize(text), miscQANormalize(keys[wanted[0]])) >= 0.55
		}
		if !letterOK || !agree {
			bestKey, bestScore := "", 0.0
			if text != "" {
				for k, v := range keys {
					if s := miscQADice(miscQANormalize(text), miscQANormalize(v)); s > bestScore {
						bestKey, bestScore = k, s
					}
				}
			}
			if bestScore >= 0.55 {
				letter = bestKey
			} else if !letterOK {
				letter = ""
				if confidence > 0.4 {
					confidence = 0.4
				}
			}
		}
	}
	if len(keys) > 0 && letter != "" && text == "" {
		parts := []string{}
		for _, k := range miscQASplitKeys(letter) {
			if v, ok := keys[k]; ok {
				parts = append(parts, v)
			}
		}
		text = strings.Join(parts, "、")
	}
	if text == "" && letter == "" {
		return nil, stem, opts
	}
	if confidence < 0 {
		confidence = 0
	}
	if confidence > 1 {
		confidence = 1
	}
	return map[string]any{
		"type":          qtype,
		"answer_letter": letter,
		"answer_text":   text,
		"explain":       truncateRunes(asStr(parsed["explain"]), 200),
		"confidence":    confidence,
	}, stem, opts
}

func miscQASaveSolution(result map[string]any, stem string, options []map[string]any, qtype string, model map[string]any, user User) map[string]any {
	if result == nil {
		return map[string]any{}
	}
	return miscQAContribute(stem, options, qtype, result["answer_letter"], asStr(result["answer_text"]),
		"ai", asStr(model["model_name"]), asFloat(result["confidence"]), "", asInt(user["id"]), true)
}

// ---------- SSE 模型调用 ----------

func miscQACallModelStream(model map[string]any, messages []any, readTimeout time.Duration, emit func(kind, piece string)) {
	base := strings.TrimRight(asStr(model["base_url"]), "/")
	key := strings.TrimSpace(asStr(model["api_key"]))
	name := asStr(model["model_name"])
	if base == "" || key == "" {
		emit("error", "模型未配置 base_url 或 api_key")
		return
	}
	body := map[string]any{
		"model":       name,
		"messages":    messages,
		"stream":      true,
		"max_tokens":  60000,
		"temperature": 0.2,
	}
	raw, _ := json.Marshal(body)
	ctx, cancel := context.WithTimeout(context.Background(), readTimeout+10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", base+"/chat/completions", bytes.NewReader(raw))
	if err != nil {
		emit("error", "AI 调用异常："+err.Error())
		return
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           (&net.Dialer{Timeout: 4 * time.Second}).DialContext,
			ResponseHeaderTimeout: readTimeout,
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			emit("error", "AI 接口超时")
		} else {
			emit("error", "AI 调用异常："+err.Error())
		}
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		emit("error", fmt.Sprintf("AI 接口返回 HTTP %d", resp.StatusCode))
		return
	}
	ctype := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ctype, "json") && !strings.Contains(ctype, "event-stream") {
		var data map[string]any
		if json.NewDecoder(resp.Body).Decode(&data) == nil {
			content := ""
			if choices, ok := data["choices"].([]any); ok && len(choices) > 0 {
				if ch, ok := choices[0].(map[string]any); ok {
					if msg, ok := ch["message"].(map[string]any); ok {
						content = asStr(msg["content"])
					}
				}
			}
			if content != "" {
				emit("delta", content)
			}
		}
		return
	}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 4<<20)
	gotContent := false
	lastFinish := ""
	reasoningChars := 0
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" {
			continue
		}
		if data == "[DONE]" {
			break
		}
		var obj map[string]any
		if json.Unmarshal([]byte(data), &obj) != nil {
			continue
		}
		if e, ok := obj["error"]; ok && e != nil {
			emit("error", truncateRunes(fmt.Sprint(e), 200))
			return
		}
		choices, _ := obj["choices"].([]any)
		for _, it := range choices {
			ch, ok := it.(map[string]any)
			if !ok {
				continue
			}
			delta, _ := ch["delta"].(map[string]any)
			if rc := asStr(delta["reasoning_content"]); rc != "" {
				reasoningChars += len([]rune(rc))
				emit("reasoning", rc)
			}
			piece := asStr(delta["content"])
			if piece == "" {
				piece = asStr(ch["text"])
			}
			if piece != "" {
				gotContent = true
				emit("delta", piece)
			}
			if fr := asStr(ch["finish_reason"]); fr != "" {
				lastFinish = fr
				emit("finish", fr)
			}
		}
	}
	if !gotContent {
		finish := lastFinish
		if finish == "" {
			finish = "无"
		}
		emit("error", fmt.Sprintf("上游只返回了思考过程，没有正文（finish_reason=%s，思考 %d 字）", finish, reasoningChars))
	}
}

func miscQAStreamAnswer(w http.ResponseWriter, model map[string]any, messages []any,
	finalize func(map[string]any) map[string]any, saveCB func(map[string]any) map[string]any,
	hint string, readTimeout time.Duration) {
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	flusher, _ := w.(http.Flusher)
	emit := func(obj map[string]any) {
		if flusher != nil {
			_, _ = fmt.Fprintf(w, "data: %s\n\n", miscJSONString(obj))
			flusher.Flush()
		}
	}
	started := time.Now()
	var acc strings.Builder
	errorMsg := ""
	miscQACallModelStream(model, messages, readTimeout, func(kind, piece string) {
		switch kind {
		case "delta":
			acc.WriteString(piece)
			emit(map[string]any{"delta": acc.String()})
		case "error":
			if errorMsg == "" {
				errorMsg = piece
			}
		}
	})
	elapsed := int(time.Since(started).Milliseconds())
	raw := strings.TrimSpace(acc.String())
	parsed := miscQAParseAIJSON(raw)
	if parsed == nil {
		msg := errorMsg
		if msg == "" {
			if raw == "" {
				msg = "模型无输出"
			} else {
				msg = "模型没有返回可解析的 JSON"
			}
		}
		if hint != "" && (strings.Contains(msg, "HTTP 400") || strings.Contains(msg, "HTTP 422") || strings.Contains(msg, "HTTP 415")) {
			msg = hint
		}
		emit(map[string]any{"done": true, "result": nil, "model": asStr(model["model_name"]),
			"elapsed_ms": elapsed, "error": msg})
		return
	}
	result := finalize(parsed)
	if result == nil {
		payload := map[string]any{"done": true, "result": nil, "model": asStr(model["model_name"]),
			"elapsed_ms": elapsed, "error": "模型返回的答案与选项不匹配"}
		if hint != "" {
			payload["hint"] = hint
		}
		emit(payload)
		return
	}
	var saved map[string]any
	if saveCB != nil {
		saved = saveCB(result)
	}
	payload := map[string]any{"done": true, "result": result, "model": asStr(model["model_name"]),
		"elapsed_ms": elapsed}
	if len(saved) > 0 {
		payload["saved"] = saved
	}
	if hint != "" {
		payload["hint"] = hint
	}
	emit(payload)
}

// ---------- QA 路由 ----------

func registerQARoutes(a *App) {
	miscEnsureQASchema()

	a.mux.HandleFunc("POST /api/v1/qa/search", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireUser(w, r); !ok {
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		stem := strings.TrimSpace(asStr(body["stem"]))
		if stem == "" {
			fail(w, 400, "题干为空")
			return
		}
		options := miscQALoadOptions(body["options"])
		qtype := asStr(body["type"])
		if qtype == "" {
			qtype = "choice"
		}
		okJSON(w, miscQASearch(stem, options, qtype))
	})

	a.mux.HandleFunc("POST /api/v1/qa/solve", func(w http.ResponseWriter, r *http.Request) {
		user, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		stem := strings.TrimSpace(asStr(body["stem"]))
		if stem == "" {
			fail(w, 400, "题干为空")
			return
		}
		options := miscQALoadOptions(body["options"])
		qtype := asStr(body["type"])
		if qtype == "" {
			qtype = "choice"
		}
		model := miscQAGetModel(asStr(body["model_id"]))
		if model == nil {
			fail(w, 503, "后台还没有配置可用的 AI 模型，请联系管理员")
			return
		}
		prompt := miscQABuildPrompt(qtype, stem, options)
		messages := []any{map[string]any{"role": "user", "content": prompt}}
		miscQAStreamAnswer(w, model, messages,
			func(parsed map[string]any) map[string]any { return miscQASanitize(parsed, options) },
			func(result map[string]any) map[string]any {
				return miscQASaveSolution(result, stem, options, qtype, model, user)
			}, "", 40*time.Second)
	})

	a.mux.HandleFunc("POST /api/v1/qa/solve-image", func(w http.ResponseWriter, r *http.Request) {
		user, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		image := strings.TrimSpace(asStr(body["image"]))
		imageURL := strings.TrimSpace(asStr(body["image_url"]))
		if image == "" && imageURL == "" {
			fail(w, 400, "缺少图片：image 传 data:image/...，或 image_url 传公网地址")
			return
		}
		if len(image) > 8*1024*1024 {
			fail(w, 413, "图片太大（base64 超过 8MB），客户端应先缩到 1600px 以内再传")
			return
		}
		imageSrc := imageURL
		if imageSrc == "" {
			imageSrc = image
		}
		if !(strings.HasPrefix(imageSrc, "data:image/") || strings.HasPrefix(imageSrc, "http://") || strings.HasPrefix(imageSrc, "https://")) {
			fail(w, 400, "image 必须是 data:image/... 或 http(s) 地址")
			return
		}
		model := miscQAGetVisionModel(asStr(body["model_id"]))
		if model == nil {
			fail(w, 503, "后台还没有配置可用的 AI 模型，请联系管理员")
			return
		}
		prompt := miscQABuildVisionPrompt()
		messages := []any{map[string]any{
			"role": "user",
			"content": []any{
				map[string]any{"type": "text", "text": prompt},
				map[string]any{"type": "image_url", "image_url": map[string]any{"url": imageSrc}},
			},
		}}
		hint := ""
		if !miscQALooksVision(model) {
			hint = "当前模型 " + asStr(model["model_name"]) + " 可能不支持图片输入；" +
				"请到 /admin-qa.html 新增一个多模态模型，并在「能力」里选「多模态（看图）」"
		}
		sink := map[string]any{}
		finalize := func(parsed map[string]any) map[string]any {
			result, stem, opts := miscQAVisionResult(parsed)
			sink["stem"] = stem
			sink["options"] = opts
			return result
		}
		save := func(result map[string]any) map[string]any {
			stem := asStr(sink["stem"])
			opts, _ := sink["options"].([]map[string]any)
			if len([]rune(miscQANormalize(stem))) < 8 || len(opts) < 2 {
				return map[string]any{}
			}
			if asFloat(result["confidence"]) < 0.5 {
				return map[string]any{}
			}
			qtype := asStr(result["type"])
			if qtype == "" {
				qtype = "choice"
			}
			return miscQASaveSolution(result, stem, opts, qtype, model, user)
		}
		miscQAStreamAnswer(w, model, messages, finalize, save, hint, 90*time.Second)
	})

	a.mux.HandleFunc("POST /api/v1/qa/contribute", func(w http.ResponseWriter, r *http.Request) {
		user, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		stem := strings.TrimSpace(asStr(body["stem"]))
		if stem == "" {
			fail(w, 400, "题干为空")
			return
		}
		options := miscQALoadOptions(body["options"])
		qtype := asStr(body["type"])
		if qtype == "" {
			qtype = "choice"
		}
		source := asStr(body["source"])
		if source == "" {
			source = "ai"
		}
		letter := body["answer_letter"]
		answerText := asStr(body["answer_text"])
		force := source == "ai" && (strings.TrimSpace(asStr(letter)) != "" || answerText != "")
		res := miscQAContribute(stem, options, qtype, letter, answerText, source, asStr(body["model"]),
			asFloat(body["confidence"]), asStr(body["raw_ocr"]), asInt(user["id"]), force)
		okJSON(w, res)
	})

	a.mux.HandleFunc("GET /api/v1/qa/models", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireUser(w, r); !ok {
			return
		}
		out := []map[string]any{}
		for _, m := range miscQAListModels(false) {
			if miscBool(m["enabled"]) {
				out = append(out, m)
			}
		}
		okJSON(w, out)
	})

	a.mux.HandleFunc("GET /api/v1/qa/admin/models", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		okJSON(w, map[string]any{"ok": true, "items": miscQAListModels(true)})
	})

	a.mux.HandleFunc("POST /api/v1/qa/admin/models", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		modelID := strings.TrimSpace(asStr(body["id"]))
		if modelID == "" {
			fail(w, 400, "缺少 id")
			return
		}
		name := strings.TrimSpace(asStr(body["name"]))
		if name == "" {
			name = modelID
		}
		modelName := strings.TrimSpace(asStr(body["model_name"]))
		if modelName == "" {
			modelName = modelID
		}
		role := strings.TrimSpace(asStr(body["role"]))
		if role == "" {
			role = "fast"
		}
		enabled := int64(1)
		if v, exists := body["enabled"]; exists && !miscBool(v) {
			enabled = 0
		}
		baseURL := strings.TrimRight(strings.TrimSpace(asStr(body["base_url"])), "/")
		execSQL(`INSERT INTO qa_models (id, name, base_url, api_key, model_name, role, enabled, sort, created_at)
			VALUES (?,?,?,?,?,?,?,?,?)
			ON CONFLICT(id) DO UPDATE SET name=excluded.name, base_url=excluded.base_url,
			api_key=excluded.api_key, model_name=excluded.model_name, role=excluded.role,
			enabled=excluded.enabled, sort=excluded.sort`,
			modelID, name, baseURL, strings.TrimSpace(asStr(body["api_key"])), modelName, role,
			enabled, asInt(body["sort"]), nowMs())
		okJSON(w, map[string]any{"ok": true})
	})

	a.mux.HandleFunc("DELETE /api/v1/qa/admin/models/{model_id}", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		execUpdate("DELETE FROM qa_models WHERE id = ?", r.PathValue("model_id"))
		okJSON(w, map[string]any{"ok": true})
	})

	a.mux.HandleFunc("GET /api/v1/qa/admin/questions", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		miscEnsureQASchema()
		limit := parseIntSafe(r.URL.Query().Get("limit"))
		if limit <= 0 {
			limit = 100
		}
		if limit > 500 {
			limit = 500
		}
		if limit < 1 {
			limit = 1
		}
		status := strings.TrimSpace(r.URL.Query().Get("status"))
		var rows []map[string]any
		if status != "" {
			rows = queryMaps("SELECT * FROM qa_questions WHERE status = ? ORDER BY id DESC LIMIT ?", status, limit)
		} else {
			rows = queryMaps("SELECT * FROM qa_questions ORDER BY id DESC LIMIT ?", limit)
		}
		items := []map[string]any{}
		for _, row := range rows {
			var opts any
			_ = json.Unmarshal([]byte(asStr(row["options"])), &opts)
			if opts == nil {
				opts = []any{}
			}
			items = append(items, map[string]any{
				"id":            asInt(row["id"]),
				"type":          asStr(row["type"]),
				"stem":          asStr(row["stem"]),
				"options":       opts,
				"answer_letter": asStr(row["answer_letter"]),
				"answer_text":   asStr(row["answer_text"]),
				"status":        asStr(row["status"]),
				"quality":       asFloat(row["quality"]),
				"hit_count":     asInt(row["hit_count"]),
				"created_at":    asInt(row["created_at"]),
			})
		}
		okJSON(w, map[string]any{"ok": true, "items": items})
	})

	a.mux.HandleFunc("POST /api/v1/qa/admin/questions/{qid}/status", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		status := strings.TrimSpace(asStr(body["status"]))
		switch status {
		case "pending", "verified", "conflict", "rejected":
		default:
			fail(w, 400, "非法状态")
			return
		}
		miscEnsureQASchema()
		execUpdate("UPDATE qa_questions SET status = ? WHERE id = ?", status, parseIntSafe(r.PathValue("qid")))
		okJSON(w, map[string]any{"ok": true})
	})

	a.mux.HandleFunc("DELETE /api/v1/qa/admin/questions/{qid}", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		miscEnsureQASchema()
		qid := parseIntSafe(r.PathValue("qid"))
		execUpdate("DELETE FROM qa_questions WHERE id = ?", qid)
		execUpdate("DELETE FROM qa_votes WHERE question_id = ?", qid)
		execUpdate("DELETE FROM qa_variants WHERE question_id = ?", qid)
		okJSON(w, map[string]any{"ok": true})
	})

	a.mux.HandleFunc("GET /api/v1/qa/admin/prompts", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		miscEnsureQASchema()
		okJSON(w, map[string]any{"ok": true, "items": queryMaps("SELECT * FROM qa_prompts ORDER BY type ASC, version DESC")})
	})

	a.mux.HandleFunc("POST /api/v1/qa/admin/prompts", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		miscEnsureQASchema()
		var body map[string]any
		_ = readJSON(r, &body)
		ptype := strings.TrimSpace(asStr(body["type"]))
		if ptype == "" {
			ptype = "default"
		}
		template := strings.TrimSpace(asStr(body["template"]))
		if template == "" {
			fail(w, 400, "模板不能为空")
			return
		}
		version := int64(1)
		if row := queryMap("SELECT MAX(version) AS v FROM qa_prompts WHERE type = ?", ptype); row != nil {
			version = asInt(row["v"]) + 1
		}
		execSQL("INSERT INTO qa_prompts (type, version, template, enabled, created_at) VALUES (?,?,?,1,?)",
			ptype, version, template, nowMs())
		okJSON(w, map[string]any{"ok": true, "version": version})
	})

	a.mux.HandleFunc("GET /api/v1/qa/admin/stats", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		miscEnsureQASchema()
		count := func(q string) int64 {
			if m := queryMap(q); m != nil {
				for _, v := range m {
					return asInt(v)
				}
			}
			return 0
		}
		okJSON(w, map[string]any{
			"ok":       true,
			"total":    count("SELECT COUNT(*) AS c FROM qa_questions"),
			"verified": count("SELECT COUNT(*) AS c FROM qa_questions WHERE status='verified'"),
			"pending":  count("SELECT COUNT(*) AS c FROM qa_questions WHERE status='pending'"),
			"conflict": count("SELECT COUNT(*) AS c FROM qa_questions WHERE status='conflict'"),
			"hits":     count("SELECT IFNULL(SUM(hit_count),0) AS c FROM qa_questions"),
		})
	})
}

// ============================================================ 红包

var (
	miscRPAssetNames = map[string]string{"points": "积分", "exp": "经验"}
	miscRPModeNames  = map[string]string{"random": "拼手气", "fixed": "固定"}
)

func miscPointBalance(userID int64) int64 {
	if m := queryMap("SELECT balance FROM point_accounts WHERE user_id = ?", userID); m != nil {
		return asInt(m["balance"])
	}
	return 0
}

func miscAddPoints(userID, delta int64, typ, ref, remark string) int64 {
	now := nowMs()
	if queryMap("SELECT user_id FROM point_accounts WHERE user_id = ?", userID) != nil {
		execUpdate("UPDATE point_accounts SET balance = balance + ?, updated_at = ? WHERE user_id = ?", delta, now, userID)
	} else {
		execSQL("INSERT INTO point_accounts (user_id, balance, updated_at) VALUES (?,?,?)", userID, delta, now)
	}
	bal := miscPointBalance(userID)
	execSQL("INSERT INTO point_logs (user_id, delta, balance_after, type, ref, remark, created_at) VALUES (?,?,?,?,?,?,?)",
		userID, delta, bal, typ, ref, remark, now)
	return bal
}

func miscAddExp(userID, delta int64, source, ref, remark string) int64 {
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
		execSQL("INSERT INTO user_exp (user_id, exp, updated_at) VALUES (?,?,?)", userID, newExp, now)
	}
	execSQL("INSERT INTO exp_logs (user_id, delta, exp_after, source, ref, remark, created_at) VALUES (?,?,?,?,?,?,?)",
		userID, real, newExp, source, ref, remark, now)
	return newExp
}

func miscRPStatus(row map[string]any) string {
	if asInt(row["grabbed_count"]) >= asInt(row["count"]) {
		return "done"
	}
	if nowMs() > asInt(row["expire_at"]) {
		return "expired"
	}
	return "active"
}

func miscRPBrief(packetID, viewerID int64) map[string]any {
	row := queryMap("SELECT * FROM red_packets WHERE id = ?", packetID)
	if row == nil {
		return nil
	}
	sender := queryMap("SELECT username, nickname FROM users WHERE id = ?", asInt(row["sender_id"]))
	senderName := "已注销用户"
	if sender != nil {
		n := asStr(sender["nickname"])
		if n == "" {
			n = asStr(sender["username"])
		}
		senderName = n
	}
	status := miscRPStatus(row)
	var myAmount any
	if viewerID != 0 {
		if g := queryMap("SELECT amount FROM red_packet_grabs WHERE packet_id = ? AND user_id = ?", packetID, viewerID); g != nil {
			myAmount = asInt(g["amount"])
		}
	}
	asset := asStr(row["asset"])
	mode := asStr(row["mode"])
	assetName := miscRPAssetNames[asset]
	if assetName == "" {
		assetName = asset
	}
	modeName := miscRPModeNames[mode]
	if modeName == "" {
		modeName = mode
	}
	return map[string]any{
		"id":            asInt(row["id"]),
		"asset":         asset,
		"assetName":     assetName,
		"mode":          mode,
		"modeName":      modeName,
		"total":         asInt(row["total"]),
		"count":         asInt(row["count"]),
		"per":           asInt(row["per"]),
		"remark":        asStr(row["remark"]),
		"senderId":      asInt(row["sender_id"]),
		"senderName":    senderName,
		"isAdminFree":   asBool(row["admin_free"]),
		"grabbedCount":  asInt(row["grabbed_count"]),
		"grabbedAmount": asInt(row["grabbed_amount"]),
		"status":        status,
		"expireAt":      asInt(row["expire_at"]),
		"createdAt":     asInt(row["created_at"]),
		"isMine":        viewerID != 0 && viewerID == asInt(row["sender_id"]),
		"myAmount":      myAmount,
		"canGrab":       viewerID != 0 && status == "active" && viewerID != asInt(row["sender_id"]) && myAmount == nil,
	}
}

func miscRPDetail(packetID, viewerID int64) map[string]any {
	d := miscRPBrief(packetID, viewerID)
	if d == nil {
		return nil
	}
	grabs := []map[string]any{}
	for _, row := range queryMaps(`SELECT g.user_id, g.amount, g.created_at,
		COALESCE(NULLIF(u.nickname,''), u.username, '已注销用户') AS name
		FROM red_packet_grabs g LEFT JOIN users u ON u.id = g.user_id
		WHERE g.packet_id = ? ORDER BY g.id`, packetID) {
		grabs = append(grabs, map[string]any{
			"userId":    asInt(row["user_id"]),
			"name":      asStr(row["name"]),
			"amount":    asInt(row["amount"]),
			"createdAt": asInt(row["created_at"]),
		})
	}
	d["grabs"] = grabs
	return d
}

func miscRPRandomAmount(remaining, leftCnt int64) int64 {
	if leftCnt <= 1 {
		return remaining
	}
	hi := remaining / leftCnt * 2
	if hi < 1 {
		hi = 1
	}
	maxHi := remaining - (leftCnt - 1)
	if maxHi < 1 {
		maxHi = 1
	}
	if hi > maxHi {
		hi = maxHi
	}
	if hi < 1 {
		hi = 1
	}
	return rand.Int63n(hi) + 1
}

func miscRPInsertChat(fromID int64, msgType, content string) map[string]any {
	ts := nowMs()
	inserted := execSQL(`INSERT INTO messages (room, from_id, to_id, type, content, mentions, created_at)
		VALUES ('group', ?, NULL, ?, ?, '', ?)`, fromID, msgType, content, ts)
	me := queryMap("SELECT * FROM users WHERE id = ?", fromID)
	name := ""
	avatar := ""
	if me != nil {
		name = displayNameOf(me)
		avatar = asStr(me["avatar"])
	}
	return map[string]any{
		"type":       "chat",
		"id":         inserted,
		"room":       "group",
		"fromId":     fromID,
		"fromName":   name,
		"fromAvatar": avatar,
		"fromLevel":  levelOf(expOf(fromID)),
		"toId":       nil,
		"msgType":    msgType,
		"content":    content,
		"mentions":   []any{},
		"filePath":   nil,
		"fileThumb":  nil,
		"fileName":   nil,
		"fileSize":   nil,
		"createdAt":  ts,
	}
}

func miscRPCreate(sender User, asset, mode string, total, count, per int64, remark string) map[string]any {
	asset = strings.ToLower(strings.TrimSpace(asset))
	mode = strings.ToLower(strings.TrimSpace(mode))
	if asset != "points" && asset != "exp" {
		return map[string]any{"error": "红包类型不合法"}
	}
	if mode != "random" && mode != "fixed" {
		return map[string]any{"error": "红包模式不合法"}
	}
	admin := asBool(sender["is_admin"])
	if asset == "exp" && !admin {
		return map[string]any{"error": "只有管理员可以发经验红包"}
	}
	if count < 1 || count > 100 {
		return map[string]any{"error": "红包个数需在 1~100 之间"}
	}
	if mode == "fixed" {
		if per < 1 {
			return map[string]any{"error": "单个金额至少 1"}
		}
		total = per * count
	} else {
		per = 0
		if total < count {
			return map[string]any{"error": "随机红包总额不能小于个数（每人至少 1）"}
		}
	}
	if total < 1 || total > 1_000_000 {
		return map[string]any{"error": "红包总额需在 1~1000000 之间"}
	}
	senderID := asInt(sender["id"])
	if asset == "points" && !admin {
		bal := miscPointBalance(senderID)
		if bal < total {
			return map[string]any{"error": "积分不足", "need": total, "balance": bal}
		}
	}
	remark = truncateRunes(strings.TrimSpace(remark), 40)
	now := nowMs()
	adminFree := int64(0)
	if admin {
		adminFree = 1
	}
	pid := execSQL(`INSERT INTO red_packets (room, sender_id, asset, mode, total, count, per, remark,
		admin_free, expire_at, created_at) VALUES ('group',?,?,?,?,?,?,?,?,?,?)`,
		senderID, asset, mode, total, count, per, remark, adminFree, now+24*3600*1000, now)
	if asset == "points" && !admin {
		ref := "红包#" + strconv.FormatInt(pid, 10)
		rk := remark
		if rk == "" {
			rk = "发红包"
		}
		miscAddPoints(senderID, -total, "redpacket_send", ref, rk)
	}
	payload := miscRPInsertChat(senderID, "redpacket", strconv.FormatInt(pid, 10))
	execUpdate("UPDATE red_packets SET msg_id = ? WHERE id = ?", asInt(payload["id"]), pid)
	payload["redpacketId"] = pid
	payload["redpacket"] = miscRPBrief(pid, 0)
	return map[string]any{
		"ok":      true,
		"id":      pid,
		"payload": payload,
		"packet":  miscRPBrief(pid, senderID),
	}
}

func miscRPExpireDue() int64 {
	now := nowMs()
	n := int64(0)
	for _, row := range queryMaps(`SELECT * FROM red_packets WHERE refunded = 0 AND expire_at < ?
		AND grabbed_count < count`, now) {
		left := asInt(row["total"]) - asInt(row["grabbed_amount"])
		if left > 0 && !asBool(row["admin_free"]) && asStr(row["asset"]) == "points" {
			ref := "红包#" + strconv.FormatInt(asInt(row["id"]), 10)
			miscAddPoints(asInt(row["sender_id"]), left, "redpacket_refund", ref, "红包过期退回")
		}
		execUpdate("UPDATE red_packets SET refunded = 1 WHERE id = ?", asInt(row["id"]))
		n++
	}
	execUpdate("UPDATE red_packets SET refunded = 1 WHERE refunded = 0 AND grabbed_count >= count")
	return n
}

func miscRPGrab(packetID int64, user User) map[string]any {
	row := queryMap("SELECT * FROM red_packets WHERE id = ?", packetID)
	if row == nil {
		return map[string]any{"error": "红包不存在"}
	}
	uid := asInt(user["id"])
	if uid == asInt(row["sender_id"]) {
		return map[string]any{"error": "不能领取自己发的红包"}
	}
	if g := queryMap("SELECT amount FROM red_packet_grabs WHERE packet_id = ? AND user_id = ?", packetID, uid); g != nil {
		return map[string]any{"ok": true, "already": true, "amount": asInt(g["amount"]), "packet": miscRPBrief(packetID, uid)}
	}
	if nowMs() > asInt(row["expire_at"]) {
		miscRPExpireDue()
		return map[string]any{"error": "红包已过期"}
	}
	if asInt(row["grabbed_count"]) >= asInt(row["count"]) {
		return map[string]any{"error": "手慢了，红包已被领完"}
	}
	remaining := asInt(row["total"]) - asInt(row["grabbed_amount"])
	leftCnt := asInt(row["count"]) - asInt(row["grabbed_count"])
	var amount int64
	if asStr(row["mode"]) == "fixed" {
		amount = asInt(row["per"])
	} else {
		amount = miscRPRandomAmount(remaining, leftCnt)
	}
	if amount > remaining {
		amount = remaining
	}
	if amount < 1 {
		amount = 1
	}
	inserted := execSQL("INSERT INTO red_packet_grabs (packet_id, user_id, amount, created_at) VALUES (?,?,?,?)",
		packetID, uid, amount, nowMs())
	if inserted == 0 {
		g2 := queryMap("SELECT amount FROM red_packet_grabs WHERE packet_id = ? AND user_id = ?", packetID, uid)
		got := int64(0)
		if g2 != nil {
			got = asInt(g2["amount"])
		}
		return map[string]any{"ok": true, "already": true, "amount": got, "packet": miscRPBrief(packetID, uid)}
	}
	execUpdate("UPDATE red_packets SET grabbed_count = grabbed_count + 1, grabbed_amount = grabbed_amount + ? WHERE id = ?",
		amount, packetID)

	sender := queryMap("SELECT username, nickname FROM users WHERE id = ?", asInt(row["sender_id"]))
	sname := ""
	if sender != nil {
		sname = asStr(sender["nickname"])
		if sname == "" {
			sname = asStr(sender["username"])
		}
	}
	if sname == "" {
		sname = "红包#" + strconv.FormatInt(packetID, 10)
	}
	if asStr(row["asset"]) == "points" {
		miscAddPoints(uid, amount, "redpacket_grab", sname, "抢红包")
	} else {
		miscAddExp(uid, amount, "redpacket", sname, "抢红包")
	}
	return map[string]any{"ok": true, "amount": amount, "packet": miscRPBrief(packetID, uid)}
}

func registerRedpacketRoutes(a *App) {
	a.mux.HandleFunc("POST /api/redpacket/send", func(w http.ResponseWriter, r *http.Request) {
		user, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		res := miscRPCreate(user, asStr(body["asset"]), asStr(body["mode"]),
			asInt(body["total"]), asInt(body["count"]), asInt(body["per"]), asStr(body["remark"]))
		if msg := asStr(res["error"]); msg != "" {
			fail(w, 400, msg)
			return
		}
		if payload, ok := res["payload"].(map[string]any); ok {
			a.hub.broadcastAll(payload, "")
		}
		okJSON(w, map[string]any{"ok": true, "id": asInt(res["id"]), "packet": res["packet"],
			"balance": miscPointBalance(asInt(user["id"]))})
	})

	a.mux.HandleFunc("GET /api/redpacket/{pid}", func(w http.ResponseWriter, r *http.Request) {
		user, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		pid := parseIntSafe(r.PathValue("pid"))
		d := miscRPDetail(pid, asInt(user["id"]))
		if d == nil {
			fail(w, 404, "红包不存在")
			return
		}
		okJSON(w, map[string]any{"ok": true, "packet": d})
	})

	a.mux.HandleFunc("POST /api/redpacket/{pid}/grab", func(w http.ResponseWriter, r *http.Request) {
		user, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		pid := parseIntSafe(r.PathValue("pid"))
		res := miscRPGrab(pid, user)
		if msg := asStr(res["error"]); msg != "" {
			fail(w, 400, msg)
			return
		}
		if pk, ok := res["packet"].(map[string]any); ok {
			a.hub.broadcastAll(map[string]any{
				"type":         "redpacket",
				"packetId":     pid,
				"grabbedCount": pk["grabbedCount"],
				"status":       pk["status"],
			}, "")
		}
		out := map[string]any{"ok": true}
		for k, v := range res {
			out[k] = v
		}
		out["balance"] = miscPointBalance(asInt(user["id"]))
		okJSON(w, out)
	})
}

// ============================================================ 米哈游抽卡链接

const (
	miscMiHoYoAppVersion = "2.81.1"
	miscMiHoYoAppID      = "bll8iq97cem8"
	miscMiHoYoK2Salt     = "QVu5OdwEWxkq9ygpYBgDprR5tI471HWQ"
	miscMiHoYoRolesURL   = "https://api-takumi.miyoushe.com/binding/api/getUserGameRolesByStoken"
	miscMiHoYoAuthURL    = "https://api-takumi.miyoushe.com/binding/api/genAuthKey"
)

var miscMiHoYoUA = "Mozilla/5.0 (Linux; Android 13; 22011211C Build/TP1A.220624.014; wv) " +
	"AppleWebKit/537.36 (KHTML, like Gecko) Version/4.0 Chrome/104.0.5112.97 " +
	"Mobile Safari/537.36 miHoYoBBS/" + miscMiHoYoAppVersion

var miscMiHoYoGames = map[string]map[string]string{
	"genshin": {
		"name": "原神", "biz": "hk4e_cn", "host": "public-operation-hk4e.mihoyo.com", "gacha_type": "301",
	},
	"starrail": {
		"name": "星穹铁道", "biz": "hkrpg_cn", "host": "public-operation-hkrpg.mihoyo.com", "gacha_type": "11",
	},
}

func miscMiHoYoDeviceID(userID int64, gameUID string) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("teatt-cloud:%d:%s", userID, gameUID)))
	return hex.EncodeToString(sum[:])[:32]
}

func miscMiHoYoCredentials(cookies any) (string, string, string) {
	cmap := map[string]string{}
	if arr, ok := cookies.([]any); ok {
		for _, it := range arr {
			m, ok := it.(map[string]any)
			if !ok {
				continue
			}
			name := asStr(m["name"])
			if name != "" {
				cmap[name] = asStr(m["value"])
			}
		}
	}
	stoken := cmap["stoken"]
	mid := cmap["mid"]
	if mid == "" {
		mid = cmap["account_mid_v2"]
	}
	if mid == "" {
		mid = cmap["ltmid_v2"]
	}
	uid := cmap["stuid"]
	for _, k := range []string{"account_id", "ltuid", "ltuid_v2", "account_id_v2"} {
		if uid != "" {
			break
		}
		uid = cmap[k]
	}
	return stoken, mid, uid
}

func miscMiHoYoAccounts(a *App, userID int64) []map[string]any {
	out := []map[string]any{}
	seen := map[string]bool{}
	for _, row := range queryMaps("SELECT game_uid, data FROM cloud_cookies WHERE user_id=? AND game IN ('genshin','starrail')", userID) {
		rawData, ok := row["data"].([]byte)
		if !ok {
			rawData = []byte(asStr(row["data"]))
		}
		cookies, err := decryptBlob(a.cfg, rawData)
		if err != nil {
			continue
		}
		stoken, mid, uid := miscMiHoYoCredentials(cookies)
		if stoken == "" {
			continue
		}
		key := mid + "|" + stoken
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, map[string]any{
			"stoken":    stoken,
			"mid":       mid,
			"stuid":     uid,
			"device_id": miscMiHoYoDeviceID(userID, asStr(row["game_uid"])),
		})
	}
	return out
}

func miscMiHoYoDS1() string {
	t := nowS()
	const letters = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	b := make([]byte, 6)
	for i := range b {
		b[i] = letters[rand.Intn(len(letters))]
	}
	r := string(b)
	sum := md5.Sum([]byte(fmt.Sprintf("salt=%s&t=%d&r=%s", miscMiHoYoK2Salt, t, r)))
	return fmt.Sprintf("%d,%s,%s", t, r, hex.EncodeToString(sum[:]))
}

func miscMiHoYoHeaders(stoken, mid, deviceID, clientType string) map[string]string {
	cookie := "stoken=" + stoken
	if mid != "" {
		cookie = "mid=" + mid + ";" + cookie
	}
	dev := deviceID
	if dev == "" {
		dev = "teatt-gacha"
	}
	return map[string]string{
		"User-Agent":        miscMiHoYoUA,
		"x-rpc-app_version": miscMiHoYoAppVersion,
		"x-rpc-client_type": clientType,
		"x-rpc-app_id":      miscMiHoYoAppID,
		"x-rpc-device_id":   dev,
		"DS":                miscMiHoYoDS1(),
		"Cookie":            cookie,
		"Accept":            "application/json, text/plain, */*",
		"x-requested-with":  "com.mihoyo.hyperion",
		"Referer":           "https://app.mihoyo.com",
	}
}

func miscMiHoYoRequest(method, rawURL string, body any, headers map[string]string) (map[string]any, error) {
	var reader io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, rawURL, reader)
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var data map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return nil, err
	}
	return data, nil
}

func miscMiHoYoFailure(data map[string]any) string {
	code := asInt(data["retcode"])
	msg := asStr(data["message"])
	if msg == "" {
		msg = "请求失败"
	}
	switch code {
	case -100, -111, -101:
		return "米游社 stoken 已失效，请重新抓取包含 stoken 的 Cookie"
	case 1016:
		return "该游戏账号没有绑定这个米游社账号"
	case 1002:
		return "请求参数不正确"
	}
	return fmt.Sprintf("%s（retcode=%d）", msg, code)
}

func miscMiHoYoFetchRoles(stoken, mid, deviceID string) map[string]any {
	data, err := miscMiHoYoRequest("GET", miscMiHoYoRolesURL, nil, miscMiHoYoHeaders(stoken, mid, deviceID, "2"))
	if err != nil {
		return map[string]any{"ok": false, "msg": "获取游戏账号失败：" + err.Error(), "list": []any{}}
	}
	if asInt(data["retcode"]) != 0 {
		return map[string]any{"ok": false, "msg": miscMiHoYoFailure(data), "list": []any{}}
	}
	list := []any{}
	if d, ok := data["data"].(map[string]any); ok {
		if arr, ok := d["list"].([]any); ok {
			list = arr
		}
	}
	out := []map[string]any{}
	for _, it := range list {
		g, ok := it.(map[string]any)
		if !ok {
			continue
		}
		biz := asStr(g["game_biz"])
		if biz != "hk4e_cn" && biz != "hkrpg_cn" {
			continue
		}
		game := "genshin"
		if biz == "hkrpg_cn" {
			game = "starrail"
		}
		out = append(out, map[string]any{
			"game_biz":    biz,
			"game":        game,
			"game_name":   miscMiHoYoGames[game]["name"],
			"game_uid":    asStr(g["game_uid"]),
			"region":      asStr(g["region"]),
			"region_name": asStr(g["region_name"]),
			"nickname":    asStr(g["nickname"]),
			"level":       g["level"],
			"is_official": asBool(g["is_official"]),
		})
	}
	return map[string]any{"ok": true, "msg": "", "list": out}
}

func miscMiHoYoGenAuthKey(stoken, mid, deviceID, gameBiz, gameUID, region string) map[string]any {
	uid, err := strconv.ParseInt(strings.TrimSpace(gameUID), 10, 64)
	if err != nil {
		return map[string]any{"ok": false, "msg": "游戏 UID 不合法"}
	}
	body := map[string]any{
		"game_biz":   gameBiz,
		"game_uid":   uid,
		"region":     region,
		"auth_appid": "webview_gacha",
	}
	data, err := miscMiHoYoRequest("POST", miscMiHoYoAuthURL, body, miscMiHoYoHeaders(stoken, mid, deviceID, "5"))
	if err != nil {
		return map[string]any{"ok": false, "msg": "生成抽卡链接失败：" + err.Error()}
	}
	if asInt(data["retcode"]) != 0 {
		return map[string]any{"ok": false, "msg": miscMiHoYoFailure(data)}
	}
	payload, _ := data["data"].(map[string]any)
	authkey := ""
	authkeyVer := int64(1)
	signType := int64(2)
	if payload != nil {
		authkey = asStr(payload["authkey"])
		if v := asInt(payload["authkey_ver"]); v != 0 {
			authkeyVer = v
		}
		if v := asInt(payload["sign_type"]); v != 0 {
			signType = v
		}
	}
	if authkey == "" {
		return map[string]any{"ok": false, "msg": "接口没有返回 authkey"}
	}
	return map[string]any{"ok": true, "authkey": authkey, "authkey_ver": authkeyVer, "sign_type": signType}
}

func miscMiHoYoBuildLink(game, authkey, region string) map[string]any {
	cfg := miscMiHoYoGames[game]
	if region == "" {
		if game == "genshin" {
			region = "cn_gf01"
		} else {
			region = "prod_gf_cn"
		}
	}
	q := url.Values{}
	q.Set("win_mode", "fullscreen")
	q.Set("no_joypad_close", "1")
	q.Set("authkey_ver", "1")
	q.Set("sign_type", "2")
	q.Set("auth_appid", "webview_gacha")
	q.Set("init_type", "301")
	q.Set("lang", "zh-cn")
	q.Set("device_type", "mobile")
	q.Set("plat_type", "android")
	q.Set("region", region)
	q.Set("authkey", authkey)
	q.Set("game_biz", cfg["biz"])
	q.Set("gacha_type", cfg["gacha_type"])
	q.Set("page", "1")
	q.Set("size", "5")
	q.Set("end_id", "0")
	link := "https://" + cfg["host"] + "/gacha_info/api/getGachaLog?" + q.Encode()
	return map[string]any{"url": link, "api_url": link, "expires_in": 24 * 3600}
}

func miscMiHoYoRolesForUser(a *App, userID int64) ([]map[string]any, []string, error) {
	accs := miscMiHoYoAccounts(a, userID)
	if len(accs) == 0 {
		return nil, nil, fmt.Errorf("云游戏 Cookie 里没有 stoken，请重新抓取包含 stoken 的 Cookie")
	}
	roles := []map[string]any{}
	errors := []string{}
	for _, acc := range accs {
		res := miscMiHoYoFetchRoles(asStr(acc["stoken"]), asStr(acc["mid"]), asStr(acc["device_id"]))
		if !miscBool(res["ok"]) {
			errors = append(errors, asStr(res["msg"]))
			continue
		}
		if list, ok := res["list"].([]map[string]any); ok {
			for _, role := range list {
				role["mid"] = asStr(acc["mid"])
				roles = append(roles, role)
			}
		}
	}
	return roles, errors, nil
}

func miscMiHoYoLinkForUser(a *App, userID int64, game, gameUID, region, mid string) (map[string]any, error) {
	if _, ok := miscMiHoYoGames[game]; !ok {
		return nil, fmt.Errorf("只支持原神和星穹铁道")
	}
	if gameUID == "" || region == "" {
		return nil, fmt.Errorf("缺少游戏账号 UID 或区服")
	}
	cfg := miscMiHoYoGames[game]
	accs := miscMiHoYoAccounts(a, userID)
	if mid != "" {
		filtered := []map[string]any{}
		for _, acc := range accs {
			if asStr(acc["mid"]) == mid {
				filtered = append(filtered, acc)
			}
		}
		accs = filtered
	}
	if len(accs) == 0 {
		return nil, fmt.Errorf("云游戏 Cookie 里没有 stoken，请重新抓取包含 stoken 的 Cookie")
	}
	last := "Cookie 里没有 stoken"
	for _, acc := range accs {
		got := miscMiHoYoGenAuthKey(asStr(acc["stoken"]), asStr(acc["mid"]), asStr(acc["device_id"]),
			cfg["biz"], gameUID, region)
		if miscBool(got["ok"]) {
			link := miscMiHoYoBuildLink(game, asStr(got["authkey"]), region)
			out := map[string]any{
				"game":      game,
				"game_name": cfg["name"],
				"game_uid":  gameUID,
				"region":    region,
			}
			for k, v := range link {
				out[k] = v
			}
			return out, nil
		}
		last = asStr(got["msg"])
	}
	return nil, fmt.Errorf("%s", last)
}

func registerMihoyoRoutes(a *App) {
	a.mux.HandleFunc("GET /api/mihoyo/gacha/roles", func(w http.ResponseWriter, r *http.Request) {
		user, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		roles, errors, err := miscMiHoYoRolesForUser(a, asInt(user["id"]))
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		okJSON(w, map[string]any{"ok": true, "roles": roles, "errors": errors})
	})

	a.mux.HandleFunc("POST /api/mihoyo/gacha/link", func(w http.ResponseWriter, r *http.Request) {
		user, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		game := strings.TrimSpace(asStr(body["game"]))
		gameUID := strings.TrimSpace(asStr(body["game_uid"]))
		region := strings.TrimSpace(asStr(body["region"]))
		mid := strings.TrimSpace(asStr(body["mid"]))
		res, err := miscMiHoYoLinkForUser(a, asInt(user["id"]), game, gameUID, region, mid)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		out := map[string]any{"ok": true}
		for k, v := range res {
			out[k] = v
		}
		okJSON(w, out)
	})
}

// ============================================================ 局域网：发现（无发现服务时降级）

func registerLANRoutes(a *App) {
	a.mux.HandleFunc("GET /api/lan/info", func(w http.ResponseWriter, r *http.Request) {
		okJSON(w, map[string]any{
			"ok": true, "enabled": false, "lan_mode": a.cfg.LANMode, "port": nil, "name": "",
		})
	})
	a.mux.HandleFunc("GET /api/lan/identity", func(w http.ResponseWriter, r *http.Request) {
		okJSON(w, map[string]any{"ok": true, "enabled": false})
	})
	a.mux.HandleFunc("GET /api/lan/peers", func(w http.ResponseWriter, r *http.Request) {
		okJSON(w, map[string]any{"ok": true, "enabled": false, "peers": []any{}})
	})
	a.mux.HandleFunc("POST /api/lan/peers/add", func(w http.ResponseWriter, r *http.Request) {
		okJSON(w, map[string]any{"ok": false, "msg": "当前未启用局域网模式"})
	})
	a.mux.HandleFunc("GET /api/lan/history", func(w http.ResponseWriter, r *http.Request) {
		okJSON(w, map[string]any{"ok": false, "msg": "当前未启用局域网模式", "messages": []any{}})
	})
	a.mux.HandleFunc("POST /api/lan/control", func(w http.ResponseWriter, r *http.Request) {
		okJSON(w, map[string]any{"ok": false, "msg": "当前未启用局域网模式"})
	})
	a.mux.HandleFunc("POST /api/lan/relay", func(w http.ResponseWriter, r *http.Request) {
		okJSON(w, map[string]any{"ok": false, "msg": "当前未启用局域网互传"})
	})
	a.mux.HandleFunc("POST /api/lan/relay/file", func(w http.ResponseWriter, r *http.Request) {
		okJSON(w, map[string]any{"ok": false, "msg": "当前未启用局域网互传"})
	})
}

// ============================================================ 局域网点对点直传

type miscTransfer struct {
	id        string
	fileName  string
	size      int64
	from      string
	fromIP    string
	part      string
	written   int64
	status    string
	createdAt int64
}

var (
	miscTrMu       sync.Mutex
	miscTransfers  = map[string]*miscTransfer{}
	miscReceived   = []map[string]any{}
	miscMaxRecv    = 200
	miscBadNameSet = `<>:"/\|?*`
)

func miscSourceIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	peer := r.RemoteAddr
	if err == nil {
		peer = host
	}
	if peer == "127.0.0.1" || peer == "::1" {
		if xf := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-For"), ",")[0]); xf != "" {
			return xf
		}
	}
	return peer
}

func miscLANAllowed(r *http.Request) bool {
	ip := net.ParseIP(strings.TrimSpace(miscSourceIP(r)))
	if ip == nil {
		return false
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	for _, cidr := range []string{
		"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "127.0.0.0/8",
		"169.254.0.0/16", "::1/128", "fc00::/7", "fe80::/10",
	} {
		_, network, err := net.ParseCIDR(cidr)
		if err == nil && network.Contains(ip) {
			return true
		}
	}
	return false
}

func miscRequireLAN(w http.ResponseWriter, r *http.Request) bool {
	if !miscLANAllowed(r) {
		fail(w, 403, "仅限局域网访问")
		return false
	}
	return true
}

func miscSafeName(name string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	parts := strings.Split(name, "/")
	name = strings.TrimSpace(parts[len(parts)-1])
	for _, ch := range miscBadNameSet {
		name = strings.ReplaceAll(name, string(ch), "_")
	}
	name = strings.Trim(name, " .")
	name = truncateRunes(name, 180)
	if name == "" {
		return "unnamed"
	}
	return name
}

func miscUniquePath(path string) string {
	if _, err := os.Stat(path); err != nil {
		return path
	}
	ext := filepath.Ext(path)
	stem := strings.TrimSuffix(filepath.Base(path), ext)
	dir := filepath.Dir(path)
	for i := 1; i < 100000; i++ {
		cand := filepath.Join(dir, fmt.Sprintf("%s (%d)%s", stem, i, ext))
		if _, err := os.Stat(cand); err != nil {
			return cand
		}
	}
	return filepath.Join(dir, fmt.Sprintf("%s-%d%s", stem, nowS(), ext))
}

func registerLANTransferRoutes(a *App) {
	recvDir := filepath.Join(a.cfg.DataDir, "lan_received")
	_ = os.MkdirAll(recvDir, 0o755)

	a.mux.HandleFunc("POST /api/lan/tr/begin", func(w http.ResponseWriter, r *http.Request) {
		if !miscRequireLAN(w, r) {
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		tid := truncateRunes(strings.TrimSpace(asStr(body["transferId"])), 64)
		if tid == "" {
			fail(w, 400, "缺少 transferId")
			return
		}
		name := miscSafeName(asStr(body["fileName"]))
		size := asInt(body["size"])
		if size < 0 {
			size = 0
		}
		miscTrMu.Lock()
		st := miscTransfers[tid]
		if st == nil {
			part := filepath.Join(recvDir, "."+tid+".part")
			if err := os.WriteFile(part, []byte{}, 0o644); err != nil {
				miscTrMu.Unlock()
				fail(w, 500, "无法创建接收文件："+err.Error())
				return
			}
			fromName := asStr(body["fromName"])
			if fromName == "" {
				fromName = asStr(body["fromIp"])
			}
			st = &miscTransfer{
				id:        tid,
				fileName:  name,
				size:      size,
				from:      fromName,
				fromIP:    asStr(body["fromIp"]),
				part:      part,
				written:   0,
				status:    "active",
				createdAt: nowMs(),
			}
			miscTransfers[tid] = st
		} else {
			if size > 0 {
				st.size = size
			}
			if name != "" {
				st.fileName = name
			}
		}
		miscTrMu.Unlock()
		okJSON(w, map[string]any{"ok": true, "id": tid})
	})

	a.mux.HandleFunc("PUT /api/lan/tr/{tid}/data", func(w http.ResponseWriter, r *http.Request) {
		if !miscRequireLAN(w, r) {
			return
		}
		tid := r.PathValue("tid")
		miscTrMu.Lock()
		st := miscTransfers[tid]
		var part string
		if st != nil {
			part = st.part
		}
		miscTrMu.Unlock()
		if st == nil {
			fail(w, 404, "传输不存在")
			return
		}
		offset := parseIntSafe(r.URL.Query().Get("offset"))
		if offset < 0 {
			offset = 0
		}
		f, err := os.OpenFile(part, os.O_RDWR, 0o644)
		if err != nil {
			fail(w, 500, "无法写入接收文件："+err.Error())
			return
		}
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			_ = f.Close()
			fail(w, 500, "无法写入接收文件："+err.Error())
			return
		}
		buf := make([]byte, 256*1024)
		var written int64
		for {
			n, rerr := r.Body.Read(buf)
			if n > 0 {
				if _, werr := f.Write(buf[:n]); werr != nil {
					_ = f.Close()
					fail(w, 500, "无法写入接收文件："+werr.Error())
					return
				}
				written += int64(n)
			}
			if rerr != nil {
				break
			}
		}
		_ = f.Sync()
		_ = f.Close()
		miscTrMu.Lock()
		if cur := miscTransfers[tid]; cur != nil {
			cur.written += written
		}
		miscTrMu.Unlock()
		okJSON(w, map[string]any{"ok": true, "written": written})
	})

	a.mux.HandleFunc("POST /api/lan/tr/{tid}/finish", func(w http.ResponseWriter, r *http.Request) {
		if !miscRequireLAN(w, r) {
			return
		}
		tid := r.PathValue("tid")
		miscTrMu.Lock()
		st := miscTransfers[tid]
		if st == nil {
			miscTrMu.Unlock()
			fail(w, 404, "传输不存在")
			return
		}
		part := st.part
		expected := st.size
		name := st.fileName
		from := st.from
		fromIP := st.fromIP
		miscTrMu.Unlock()

		actual := int64(0)
		if fi, err := os.Stat(part); err == nil {
			actual = fi.Size()
		}
		if expected > 0 && actual < expected {
			okJSON(w, map[string]any{"ok": false,
				"msg": fmt.Sprintf("文件不完整（%d/%d 字节）", actual, expected)})
			return
		}
		dest := miscUniquePath(filepath.Join(recvDir, name))
		if err := os.Rename(part, dest); err != nil {
			okJSON(w, map[string]any{"ok": false, "msg": "落盘失败：" + err.Error()})
			return
		}
		record := map[string]any{
			"id":         tid,
			"name":       filepath.Base(dest),
			"size":       actual,
			"from":       from,
			"fromIp":     fromIP,
			"path":       dest,
			"finishedAt": nowMs(),
		}
		miscTrMu.Lock()
		miscReceived = append([]map[string]any{record}, miscReceived...)
		if len(miscReceived) > miscMaxRecv {
			miscReceived = miscReceived[:miscMaxRecv]
		}
		delete(miscTransfers, tid)
		miscTrMu.Unlock()
		okJSON(w, map[string]any{"ok": true, "name": filepath.Base(dest), "path": dest, "dir": recvDir})
	})

	a.mux.HandleFunc("POST /api/lan/tr/{tid}/abort", func(w http.ResponseWriter, r *http.Request) {
		if !miscRequireLAN(w, r) {
			return
		}
		tid := r.PathValue("tid")
		miscTrMu.Lock()
		st := miscTransfers[tid]
		delete(miscTransfers, tid)
		miscTrMu.Unlock()
		if st != nil {
			_ = os.Remove(st.part)
		}
		okJSON(w, map[string]any{"ok": true})
	})

	a.mux.HandleFunc("GET /api/lan/tr/inbox", func(w http.ResponseWriter, r *http.Request) {
		if !miscRequireLAN(w, r) {
			return
		}
		limit := parseIntSafe(r.URL.Query().Get("limit"))
		if limit <= 0 {
			limit = 100
		}
		if limit > int64(miscMaxRecv) {
			limit = int64(miscMaxRecv)
		}
		miscTrMu.Lock()
		active := []map[string]any{}
		for _, st := range miscTransfers {
			if st.status != "active" {
				continue
			}
			active = append(active, map[string]any{
				"id":        st.id,
				"fileName":  st.fileName,
				"size":      st.size,
				"written":   st.written,
				"from":      st.from,
				"fromIp":    st.fromIP,
				"createdAt": st.createdAt,
				"status":    "active",
			})
		}
		received := append([]map[string]any{}, miscReceived[:minInt(len(miscReceived), int(limit))]...)
		miscTrMu.Unlock()
		okJSON(w, map[string]any{"ok": true, "enabled": true, "dir": recvDir, "active": active, "received": received})
	})
}

// ============================================================ 注册

func registerMiscRoutes(a *App) {
	registerTipsRoutes(a)
	registerWallpaperRoutes(a)
	registerClientSettingsRoutes(a)
	registerQARoutes(a)
	registerRedpacketRoutes(a)
	registerMihoyoRoutes(a)
	registerLANRoutes(a)
	registerLANTransferRoutes(a)

	// 红包到期结算：与 Python 端一致，每分钟检查一次未领完的红包并退款。
	go func() {
		ticker := time.NewTicker(60 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			miscRPExpireDue()
		}
	}()
}
