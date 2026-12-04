package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const updateMaxInstaller = 500 * 1024 * 1024

var updatePlatforms = map[string]bool{"windows": true, "android": true}
var updateEditions = map[string]bool{"standard": true, "nojiyu": true}

func updateNormPlatform(v string) string {
	p := strings.ToLower(strings.TrimSpace(v))
	if updatePlatforms[p] {
		return p
	}
	return "windows"
}

func updateNormEdition(v string) string {
	e := strings.ToLower(strings.TrimSpace(v))
	if updateEditions[e] {
		return e
	}
	return "standard"
}

func updateBool(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		s := strings.ToLower(strings.TrimSpace(x))
		return s == "1" || s == "true" || s == "yes" || s == "on"
	}
	return asInt(v) != 0
}

func updateTokenName(n int) string { return randomHex((n + 1) / 2)[:n] }

func updateReleaseOut(row map[string]any) map[string]any {
	platform := asStr(row["platform"])
	if platform == "" {
		platform = "windows"
	}
	edition := asStr(row["edition"])
	if edition == "" {
		edition = "standard"
	}
	id := asInt(row["id"])
	return map[string]any{
		"id":            id,
		"version":       asStr(row["version"]),
		"notes":         asStr(row["notes"]),
		"fileName":      asStr(row["file_name"]),
		"fileSize":      asInt(row["file_size"]),
		"sha256":        asStr(row["sha256"]),
		"platform":      platform,
		"edition":       edition,
		"active":        asBool(row["active"]),
		"downloadCount": asInt(row["download_count"]),
		"updatedAt":     asInt(row["created_at"]),
		"url":           "/api/update/download/" + strconv.FormatInt(id, 10),
	}
}

func updateReleasesDir(a *App) string {
	dir := filepath.Join(a.cfg.UploadDir, "releases")
	_ = os.MkdirAll(dir, 0o755)
	return dir
}

func updatePruneVersions(a *App, platform, edition string) int {
	keep := int64(5)
	if raw := strings.TrimSpace(getSetting("release_keep")); raw != "" {
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil {
			keep = n
		}
	}
	if keep <= 0 {
		return 0
	}
	rows := []map[string]any{}
	for _, row := range queryMaps("SELECT id, file_path, active, edition FROM app_releases WHERE platform=? ORDER BY id DESC", platform) {
		if edition != "" {
			e := asStr(row["edition"])
			if e == "" {
				e = "standard"
			}
			if e != edition {
				continue
			}
		}
		rows = append(rows, row)
	}
	if int64(len(rows)) <= keep {
		return 0
	}
	keepIDs := map[int64]bool{}
	for _, row := range rows {
		if asBool(row["active"]) {
			keepIDs[asInt(row["id"])] = true
		}
	}
	for _, row := range rows {
		if int64(len(keepIDs)) >= keep {
			break
		}
		keepIDs[asInt(row["id"])] = true
	}
	dir := updateReleasesDir(a)
	removed := 0
	for _, row := range rows {
		id := asInt(row["id"])
		if keepIDs[id] {
			continue
		}
		_ = os.Remove(filepath.Join(dir, filepath.Base(asStr(row["file_path"]))))
		execUpdate("DELETE FROM app_releases WHERE id = ?", id)
		removed++
	}
	return removed
}

// ---------- GitHub 自动更新配置（Go 版：仅保留配置读写，自动下载未实现）----------

func updateGHConfig() map[string]any {
	cfg := map[string]any{
		"enabled":  false,
		"interval": int64(360),
		"keep":     int64(5),
		"repo":     "lanyyyd/shenmi",
		"mirrors":  []any{"https://gh.dayiu.cn"},
		"token":    "",
	}
	var stored map[string]any
	if raw := strings.TrimSpace(getSetting("gh_update_config")); raw != "" {
		if json.Unmarshal([]byte(raw), &stored) == nil && stored != nil {
			for k := range cfg {
				if v, ok := stored[k]; ok {
					cfg[k] = v
				}
			}
		}
	}
	cfg["enabled"] = updateBool(cfg["enabled"])
	if n := asInt(cfg["interval"]); n >= 5 {
		cfg["interval"] = n
	} else {
		cfg["interval"] = int64(360)
	}
	if raw := strings.TrimSpace(getSetting("release_keep")); raw != "" {
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n >= 0 {
			cfg["keep"] = n
		}
	}
	mirrors := []any{}
	switch x := cfg["mirrors"].(type) {
	case []any:
		mirrors = x
	case string:
		for _, line := range strings.Split(x, "\n") {
			if strings.TrimSpace(line) != "" {
				mirrors = append(mirrors, strings.TrimSpace(line))
			}
		}
	}
	cfg["mirrors"] = mirrors
	return cfg
}

func updateGHSave(payload map[string]any) map[string]any {
	cfg := updateGHConfig()
	if v, ok := payload["enabled"]; ok {
		cfg["enabled"] = updateBool(v)
	}
	if v, ok := payload["interval"]; ok {
		n := asInt(v)
		if n < 5 {
			n = 360
		}
		cfg["interval"] = n
	}
	if v, ok := payload["repo"]; ok {
		repo := strings.Trim(strings.TrimSpace(asStr(v)), "/")
		if repo != "" {
			cfg["repo"] = repo
		}
	}
	if v, ok := payload["mirrors"]; ok {
		mirrors := []any{}
		if arr, ok := v.([]any); ok {
			for _, m := range arr {
				if s := strings.TrimSpace(asStr(m)); s != "" {
					mirrors = append(mirrors, s)
				}
			}
		} else {
			for _, line := range strings.Split(asStr(v), "\n") {
				if s := strings.TrimSpace(line); s != "" {
					mirrors = append(mirrors, s)
				}
			}
		}
		cfg["mirrors"] = mirrors
	}
	if v, ok := payload["token"]; ok {
		token := strings.TrimSpace(asStr(v))
		if token != "" && !strings.HasPrefix(token, "*") {
			cfg["token"] = token
		}
	}
	if v, ok := payload["keep"]; ok {
		keep := asInt(v)
		if keep < 0 {
			keep = 5
		}
		cfg["keep"] = keep
		setSetting("release_keep", strconv.FormatInt(keep, 10))
	}
	raw, _ := json.Marshal(cfg)
	setSetting("gh_update_config", string(raw))
	return cfg
}

func updateGHPublicConfig(cfg map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range cfg {
		if k == "token" {
			continue
		}
		out[k] = v
	}
	out["hasToken"] = asStr(cfg["token"]) != ""
	return out
}

func registerUpdateRoutes(a *App) {
	a.mux.HandleFunc("GET /api/update/public/latest", func(w http.ResponseWriter, r *http.Request) {
		p := updateNormPlatform(r.URL.Query().Get("platform"))
		e := updateNormEdition(r.URL.Query().Get("edition"))
		row := queryMap(`SELECT id, version, file_name, file_size FROM app_releases
			WHERE active = 1 AND platform = ? AND COALESCE(edition, 'standard') = ?
			ORDER BY id DESC LIMIT 1`, p, e)
		if row == nil {
			okJSON(w, map[string]any{"ok": true, "available": false, "platform": p, "edition": e})
			return
		}
		okJSON(w, map[string]any{
			"ok": true, "available": true, "platform": p, "edition": e,
			"version":  asStr(row["version"]),
			"fileName": asStr(row["file_name"]),
			"fileSize": asInt(row["file_size"]),
			"url":      "/api/update/download/" + strconv.FormatInt(asInt(row["id"]), 10),
		})
	})

	a.mux.HandleFunc("GET /api/update/latest", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireUser(w, r); !ok {
			return
		}
		p := updateNormPlatform(r.URL.Query().Get("platform"))
		e := updateNormEdition(r.URL.Query().Get("edition"))
		row := queryMap(`SELECT * FROM app_releases WHERE active = 1 AND platform = ?
			AND COALESCE(edition, 'standard') = ? ORDER BY id DESC LIMIT 1`, p, e)
		if row == nil {
			okJSON(w, map[string]any{"ok": true, "available": false, "platform": p, "edition": e})
			return
		}
		out := updateReleaseOut(row)
		out["ok"] = true
		out["available"] = true
		out["platform"] = p
		out["edition"] = e
		okJSON(w, out)
	})

	a.mux.HandleFunc("GET /api/update/download/{rid}", func(w http.ResponseWriter, r *http.Request) {
		rid := parseIntSafe(r.PathValue("rid"))
		row := queryMap("SELECT * FROM app_releases WHERE id = ?", rid)
		if row == nil {
			fail(w, 404, "版本不存在")
			return
		}
		name := filepath.Base(asStr(row["file_path"]))
		path := filepath.Join(updateReleasesDir(a), name)
		st, err := os.Stat(path)
		if err != nil || st.IsDir() {
			fail(w, 404, "安装包文件缺失")
			return
		}
		execUpdate("UPDATE app_releases SET download_count = download_count + 1 WHERE id = ?", rid)
		display := asStr(row["file_name"])
		if display == "" {
			display = name
		}
		display = strings.NewReplacer("\"", "", "\r", "", "\n", "").Replace(display)
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", "attachment; filename=\""+display+"\"")
		http.ServeFile(w, r, path)
	})

	// ---------- 管理侧 ----------
	a.mux.HandleFunc("GET /api/admin/releases", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		platform := strings.TrimSpace(r.URL.Query().Get("platform"))
		edition := strings.TrimSpace(r.URL.Query().Get("edition"))
		rows := []map[string]any{}
		if platform != "" {
			rows = queryMaps("SELECT * FROM app_releases WHERE platform = ? ORDER BY id DESC", updateNormPlatform(platform))
			if edition != "" {
				e := updateNormEdition(edition)
				filtered := rows[:0]
				for _, row := range rows {
					re := asStr(row["edition"])
					if re == "" {
						re = "standard"
					}
					if re == e {
						filtered = append(filtered, row)
					}
				}
				rows = filtered
			}
		} else {
			rows = queryMaps("SELECT * FROM app_releases ORDER BY id DESC")
		}
		out := []map[string]any{}
		for _, row := range rows {
			out = append(out, updateReleaseOut(row))
		}
		okJSON(w, map[string]any{"ok": true, "releases": out})
	})

	a.mux.HandleFunc("POST /api/admin/releases", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		if err := r.ParseMultipartForm(16 << 20); err != nil {
			fail(w, 400, "上传失败：无法解析文件")
			return
		}
		file, hdr, err := r.FormFile("file")
		if err != nil {
			fail(w, 400, "请选择安装包文件")
			return
		}
		defer file.Close()
		version := strings.TrimSpace(r.FormValue("version"))
		if version == "" {
			fail(w, 400, "请填写版本号")
			return
		}
		notes := r.FormValue("notes")
		p := updateNormPlatform(r.FormValue("platform"))
		e := "standard"
		if p == "windows" {
			e = updateNormEdition(r.FormValue("edition"))
		}
		if hdr.Size > updateMaxInstaller {
			fail(w, 413, "安装包超过 500MB")
			return
		}
		rawName := hdr.Filename
		if rawName == "" {
			if p == "android" {
				rawName = "app.apk"
			} else {
				rawName = "setup.exe"
			}
		}
		ext := strings.ToLower(filepath.Ext(rawName))
		if len(ext) > 12 {
			ext = ext[:12]
		}
		if ext == "" {
			if p == "android" {
				ext = ".apk"
			} else {
				ext = ".exe"
			}
		}
		name := fmt.Sprintf("%d-%s%s", nowMs(), updateTokenName(6), ext)
		dir := updateReleasesDir(a)
		dest := filepath.Join(dir, name)
		out, err := os.Create(dest)
		if err != nil {
			fail(w, 500, "保存安装包失败")
			return
		}
		h := sha256.New()
		size, err := io.Copy(io.MultiWriter(out, h), file)
		cerr := out.Close()
		if err != nil || cerr != nil {
			_ = os.Remove(dest)
			fail(w, 500, "保存安装包失败")
			return
		}
		if size == 0 {
			_ = os.Remove(dest)
			fail(w, 400, "安装包为空")
			return
		}
		if size > updateMaxInstaller {
			_ = os.Remove(dest)
			fail(w, 413, "安装包超过 500MB")
			return
		}
		sha := hex.EncodeToString(h.Sum(nil))

		execUpdate("UPDATE app_releases SET active = 0 WHERE platform = ? AND COALESCE(edition, 'standard') = ?", p, e)
		rid := execSQL(`INSERT INTO app_releases (version, notes, file_path, file_name, file_size, sha256,
			platform, edition, active, created_at) VALUES (?,?,?,?,?,?,?,?,1,?)`,
			version, notes, "/uploads/releases/"+name, rawName, size, sha, p, e, nowMs())
		updatePruneVersions(a, p, e)
		okJSON(w, map[string]any{"ok": true, "id": rid, "platform": p, "edition": e})
	})

	a.mux.HandleFunc("POST /api/admin/releases/activate", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		rid := asInt(body["id"])
		row := queryMap("SELECT id, platform, edition FROM app_releases WHERE id = ?", rid)
		if row == nil {
			fail(w, 404, "版本不存在")
			return
		}
		p := updateNormPlatform(asStr(row["platform"]))
		e := updateNormEdition(asStr(row["edition"]))
		execUpdate("UPDATE app_releases SET active = 0 WHERE platform = ? AND COALESCE(edition, 'standard') = ?", p, e)
		execUpdate("UPDATE app_releases SET active = 1 WHERE id = ?", rid)
		okJSON(w, map[string]any{"ok": true, "platform": p, "edition": e})
	})

	a.mux.HandleFunc("POST /api/admin/releases/update", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		rid := asInt(body["id"])
		if queryMap("SELECT id FROM app_releases WHERE id = ?", rid) == nil {
			fail(w, 404, "版本不存在")
			return
		}
		notes, exists := body["notes"]
		if !exists {
			fail(w, 400, "缺少更新内容")
			return
		}
		execUpdate("UPDATE app_releases SET notes = ? WHERE id = ?", truncateRunes(asStr(notes), 5000), rid)
		okJSON(w, map[string]any{"ok": true})
	})

	a.mux.HandleFunc("DELETE /api/admin/releases/{rid}", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		rid := parseIntSafe(r.PathValue("rid"))
		row := queryMap("SELECT * FROM app_releases WHERE id = ?", rid)
		if row == nil {
			fail(w, 404, "版本不存在")
			return
		}
		_ = os.Remove(filepath.Join(updateReleasesDir(a), filepath.Base(asStr(row["file_path"]))))
		execUpdate("DELETE FROM app_releases WHERE id = ?", rid)
		okJSON(w, map[string]any{"ok": true})
	})

	// ---------- GitHub 自动更新 ----------
	a.mux.HandleFunc("GET /api/admin/gh-update", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		cfg := updateGHConfig()
		var status map[string]any
		if raw := strings.TrimSpace(getSetting("gh_update_status")); raw != "" {
			_ = json.Unmarshal([]byte(raw), &status)
		}
		if status == nil {
			status = map[string]any{}
		}
		okJSON(w, map[string]any{
			"ok":       true,
			"config":   updateGHPublicConfig(cfg),
			"status":   status,
			"progress": map[string]any{"active": false},
		})
	})

	a.mux.HandleFunc("POST /api/admin/gh-update/config", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		cfg := updateGHSave(body)
		okJSON(w, map[string]any{"ok": true, "config": updateGHPublicConfig(cfg)})
	})

	a.mux.HandleFunc("POST /api/admin/gh-update/run", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		okJSON(w, map[string]any{"ok": false, "msg": "当前 Go 版本暂未实现 GitHub 自动下载，请手动上传安装包"})
	})

	a.mux.HandleFunc("GET /api/admin/gh-update/probe", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		okJSON(w, map[string]any{"ok": false, "msg": "当前 Go 版本暂未实现下载源测速"})
	})
}
