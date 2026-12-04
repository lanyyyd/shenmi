package main

import (
	"archive/zip"
	"bytes"
	"compress/zlib"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	saveModUploadToken = "wdsjycd"
	saveModKeepLatest  = 3
	saveDownloadTTL    = 3600
	saveMaxBlobBytes   = 128 * 1024 * 1024
	saveSector         = 4096
)

type saveBuiltinGame struct{ key, name string }

// 顺序与 Python 端 BUILTIN_GAMES 的插入顺序一致。
var saveBuiltinGames = []saveBuiltinGame{
	{"pvz", "植物大战僵尸"},
	{"pvzhybrid", "植物大战僵尸杂交版新版"},
	{"minecraft", "我的世界"},
}

var (
	saveSeedMu sync.Mutex
	saveSeeded bool
)

// ---------------------------------------------------------------- 路径

func saveDir(a *App) string       { return filepath.Join(a.cfg.UploadDir, "saves") }
func saveCASDir(a *App) string    { return filepath.Join(saveDir(a), "cas") }
func saveCASTmpDir(a *App) string { return filepath.Join(saveDir(a), "cas-tmp") }
func saveTmpDir(a *App) string    { return filepath.Join(a.cfg.UploadDir, "saves-tmp") }

// ---------------------------------------------------------------- 游戏

func saveSeedGames() {
	saveSeedMu.Lock()
	defer saveSeedMu.Unlock()
	if saveSeeded {
		return
	}
	now := nowS()
	for _, g := range saveBuiltinGames {
		execSQL("INSERT INTO save_games (game_key, name, visible, created_at) VALUES (?,?,1,?) "+
			"ON CONFLICT(game_key) DO UPDATE SET name=excluded.name, visible=1", g.key, g.name, now)
	}
	saveSeeded = true
}

func saveBuiltinName(key string) (string, bool) {
	for _, g := range saveBuiltinGames {
		if g.key == key {
			return g.name, true
		}
	}
	return "", false
}

func saveGameNameMap() map[string]string {
	m := map[string]string{}
	for _, g := range saveBuiltinGames {
		m[g.key] = g.name
	}
	for _, row := range queryMaps("SELECT game_key, name FROM save_games") {
		key := asStr(row["game_key"])
		if _, ok := m[key]; !ok {
			m[key] = asStr(row["name"])
		}
	}
	return m
}

func saveGameExists(key string) bool {
	if key == "" {
		return false
	}
	_, ok := saveGameNameMap()[key]
	return ok
}

func saveDefaultName(ms int64) string {
	t := time.UnixMilli(ms).In(bjLoc)
	return fmt.Sprintf("%d年%d月%d日%02d:%02d", t.Year(), int(t.Month()), t.Day(), t.Hour(), t.Minute())
}

func saveUserDisplayName(u User) string {
	if u == nil {
		return ""
	}
	if n := asStr(u["nickname"]); n != "" {
		return n
	}
	return asStr(u["username"])
}

func saveNilInt(v any) any {
	if v == nil {
		return nil
	}
	return asInt(v)
}

func saveItem(row map[string]any, ownerName string) map[string]any {
	if row == nil {
		return map[string]any{}
	}
	savedAt := asInt(row["saved_at"])
	if savedAt == 0 {
		savedAt = asInt(row["created_at"])
	}
	source := asStr(row["source"])
	if source == "" {
		source = "auto"
	}
	return map[string]any{
		"id":          asInt(row["id"]),
		"game":        asStr(row["game"]),
		"name":        asStr(row["name"]),
		"remark":      asStr(row["remark"]),
		"size":        asInt(row["file_size"]),
		"fileName":    asStr(row["file_name"]),
		"shared":      asBool(row["shared"]),
		"sharedAt":    saveNilInt(row["shared_at"]),
		"createdAt":   asInt(row["created_at"]),
		"ownerId":     asInt(row["user_id"]),
		"ownerName":   ownerName,
		"source":      source,
		"gameVersion": asStr(row["game_version"]),
		"versionName": asStr(row["version_name"]),
		"saveName":    asStr(row["save_name"]),
		"saveFolder":  asStr(row["save_folder"]),
		"savePath":    asStr(row["save_path"]),
		"savedAt":     savedAt,
	}
}

func saveDownloadSig(a *App, id, exp int64) string {
	mac := hmac.New(sha256.New, []byte(a.cfg.SecretKey))
	mac.Write([]byte(fmt.Sprintf("save-download:%d:%d", id, exp)))
	return hex.EncodeToString(mac.Sum(nil))
}

func saveSafeZipName(row map[string]any) string {
	base := asStr(row["save_name"])
	if base == "" {
		base = asStr(row["name"])
	}
	if base == "" {
		base = "save"
	}
	if v := asStr(row["version_name"]); v != "" {
		base += "_" + v
	}
	ts := asInt(row["saved_at"])
	if ts == 0 {
		ts = asInt(row["created_at"])
	}
	base += "_" + time.UnixMilli(ts).In(bjLoc).Format("20060102-150405")
	base = strings.Map(func(r rune) rune {
		if strings.ContainsRune("\\/:*?\"<>|\r\n", r) {
			return '_'
		}
		return r
	}, base)
	return truncateRunes(base, 120) + ".zip"
}

func saveCanAccess(row map[string]any, user User) bool {
	return asInt(row["user_id"]) == asInt(user["id"]) || asBool(row["shared"]) || asBool(user["is_admin"])
}

func saveModUser(username string) User {
	name := truncateRunes(strings.TrimSpace(username), 64)
	if name == "" {
		return nil
	}
	return queryMap("SELECT * FROM users WHERE username=? AND is_active=1", name)
}

// ---------------------------------------------------------------- 增量备份

func saveWorldKey(versionName, saveFolder, saveName string) string {
	version := strings.TrimSpace(versionName)
	folder := strings.TrimSpace(saveFolder)
	if folder == "" {
		folder = strings.TrimSpace(saveName)
	}
	if folder == "" {
		folder = "world"
	}
	return truncateRunes(fmt.Sprintf("%s::%s", version, folder), 200)
}

func saveCASPath(a *App, userID int64, worldKey string) string {
	sum := sha256.Sum256([]byte(worldKey))
	digest := hex.EncodeToString(sum[:])[:24]
	return filepath.Join(saveCASDir(a), strconv.FormatInt(userID, 10), digest)
}

// saveBlobRaw 解析客户端 blob 格式：1 字节标记（0 原样 / 1 zlib）+ 内容。
func saveBlobRaw(data []byte) ([]byte, error) {
	if len(data) == 0 {
		return []byte{}, nil
	}
	if data[0] == 1 {
		zr, err := zlib.NewReader(bytes.NewReader(data[1:]))
		if err != nil {
			return nil, err
		}
		defer zr.Close()
		return io.ReadAll(zr)
	}
	return data[1:], nil
}

func saveManifestHashes(manifest map[string]any) map[string]bool {
	out := map[string]bool{}
	files, _ := manifest["files"].([]any)
	for _, raw := range files {
		entry, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if asStr(entry["t"]) == "region" {
			if ts := asStr(entry["ts"]); ts != "" {
				out[ts] = true
			}
			chunks, _ := entry["chunks"].([]any)
			for _, c := range chunks {
				if s := asStr(c); s != "" {
					out[s] = true
				}
			}
		} else {
			if b := asStr(entry["b"]); b != "" {
				out[b] = true
			}
		}
	}
	return out
}

func saveValidManifest(manifest map[string]any) bool {
	if manifest == nil || asInt(manifest["v"]) != 2 {
		return false
	}
	_, ok := manifest["files"].([]any)
	return ok
}

func saveSafeRel(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	p = strings.TrimLeft(p, "/")
	parts := []string{}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			continue
		}
		parts = append(parts, seg)
	}
	return strings.Join(parts, "/")
}

func saveReadBlob(dest, sha string) []byte {
	if sha == "" {
		return nil
	}
	raw, err := os.ReadFile(filepath.Join(dest, sha))
	if err != nil {
		return nil
	}
	data, err := saveBlobRaw(raw)
	if err != nil {
		return nil
	}
	return data
}

// saveRebuildRegion 按 manifest 的区块清单重建 .mca，与客户端 RegionIndex.rebuild 保持一致。
func saveRebuildRegion(dest string, entry map[string]any) []byte {
	timestamps := saveReadBlob(dest, asStr(entry["ts"]))
	if timestamps == nil || len(timestamps) < saveSector {
		return nil
	}
	chunks, _ := entry["chunks"].([]any)
	records := make([][]byte, 1024)
	totalSectors := 2
	for i := 0; i < 1024; i++ {
		sha := ""
		if i < len(chunks) {
			sha = asStr(chunks[i])
		}
		if sha == "" {
			continue
		}
		record := saveReadBlob(dest, sha)
		if record == nil || len(record) < 5 {
			return nil
		}
		sectors := (len(record) + saveSector - 1) / saveSector
		if sectors > 255 {
			return nil
		}
		totalSectors += sectors
		records[i] = record
	}
	out := make([]byte, totalSectors*saveSector)
	copy(out[saveSector:saveSector*2], timestamps[:saveSector])
	sector := 2
	for i, record := range records {
		if record == nil {
			continue
		}
		sectors := (len(record) + saveSector - 1) / saveSector
		binary.BigEndian.PutUint32(out[i*4:i*4+4], uint32(sector<<8|sectors))
		copy(out[sector*saveSector:], record)
		sector += sectors
	}
	return out
}

// saveBuildZipFromSnapshot 把一份快照合成为兼容旧客户端的 zip。
func saveBuildZipFromSnapshot(a *App, snapshot map[string]any) (string, error) {
	var manifest map[string]any
	if err := json.Unmarshal([]byte(asStr(snapshot["manifest"])), &manifest); err != nil {
		return "", err
	}
	dest := saveCASPath(a, asInt(snapshot["user_id"]), asStr(snapshot["world_key"]))
	tmpDir := saveCASTmpDir(a)
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		return "", err
	}
	target := filepath.Join(tmpDir, fmt.Sprintf("snap-%d-%s.zip", asInt(snapshot["id"]), randomHex(4)))
	f, err := os.Create(target)
	if err != nil {
		return "", err
	}
	zw := zip.NewWriter(f)
	world := saveSafeRel(asStr(manifest["world"]))
	if world == "" {
		world = "world"
	}
	files, _ := manifest["files"].([]any)
	for _, raw := range files {
		entry, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		rel := saveSafeRel(asStr(entry["p"]))
		if rel == "" {
			continue
		}
		arc := world + "/" + rel
		if asStr(entry["t"]) == "region" {
			data := saveRebuildRegion(dest, entry)
			if data == nil {
				continue
			}
			// region 区块本身已压缩，直接存储避免二次压缩。
			w, err := zw.CreateHeader(&zip.FileHeader{Name: arc, Method: zip.Store})
			if err != nil {
				zw.Close()
				f.Close()
				os.Remove(target)
				return "", err
			}
			if _, err := w.Write(data); err != nil {
				zw.Close()
				f.Close()
				os.Remove(target)
				return "", err
			}
		} else {
			data := saveReadBlob(dest, asStr(entry["b"]))
			if data == nil {
				continue
			}
			w, err := zw.CreateHeader(&zip.FileHeader{Name: arc, Method: zip.Deflate})
			if err != nil {
				zw.Close()
				f.Close()
				os.Remove(target)
				return "", err
			}
			if _, err := w.Write(data); err != nil {
				zw.Close()
				f.Close()
				os.Remove(target)
				return "", err
			}
		}
	}
	if err := zw.Close(); err != nil {
		f.Close()
		os.Remove(target)
		return "", err
	}
	if err := f.Close(); err != nil {
		os.Remove(target)
		return "", err
	}
	return target, nil
}

// saveGCBlobs 删除该用户该世界里已不被任何快照引用的数据块。
func saveGCBlobs(a *App, userID int64, worldKey string) {
	live := map[string]bool{}
	for _, snap := range queryMaps(
		"SELECT manifest FROM cloud_save_snapshots WHERE user_id=? AND world_key=?",
		userID, worldKey) {
		var manifest map[string]any
		if json.Unmarshal([]byte(asStr(snap["manifest"])), &manifest) != nil {
			continue
		}
		for h := range saveManifestHashes(manifest) {
			live[h] = true
		}
	}
	for _, blob := range queryMaps(
		"SELECT sha256, path FROM cloud_save_blobs WHERE user_id=? AND world_key=?",
		userID, worldKey) {
		sha := asStr(blob["sha256"])
		if live[sha] {
			continue
		}
		if p := asStr(blob["path"]); p != "" {
			_ = os.Remove(p)
		}
		execUpdate("DELETE FROM cloud_save_blobs WHERE user_id=? AND world_key=? AND sha256=?",
			userID, worldKey, sha)
	}
}

// saveDeleteSaveRow 删除一条 cloud_saves：zip 直接删文件，cas 删除快照并回收无引用的 blob。
func saveDeleteSaveRow(a *App, row map[string]any) {
	if row == nil {
		return
	}
	storage := asStr(row["storage"])
	if storage == "" {
		storage = "zip"
	}
	if storage == "cas" {
		snapshotID := asInt(row["snapshot_id"])
		if snapshotID != 0 {
			snap := queryMap("SELECT * FROM cloud_save_snapshots WHERE id=?", snapshotID)
			execUpdate("DELETE FROM cloud_save_snapshots WHERE id=?", snapshotID)
			if snap != nil {
				saveGCBlobs(a, asInt(snap["user_id"]), asStr(snap["world_key"]))
			}
		}
	} else if p := asStr(row["file_path"]); p != "" {
		_ = os.Remove(p)
	}
	execUpdate("DELETE FROM cloud_saves WHERE id=?", asInt(row["id"]))
}

// savePruneModSaves 模组存档保留：最新 3 份 + 昨天最新 1 份 + 三天前最新 1 份（去重）。
func savePruneModSaves(a *App, userID int64, versionName, saveName string) {
	rows := queryMaps(
		"SELECT id, COALESCE(saved_at, created_at) AS ts "+
			"FROM cloud_saves WHERE user_id=? AND game='minecraft' AND source='mod' "+
			"AND version_name=? AND save_name=? ORDER BY ts DESC, id DESC",
		userID, versionName, saveName)
	if len(rows) <= saveModKeepLatest {
		return
	}
	keep := map[int64]bool{}
	for i := 0; i < saveModKeepLatest && i < len(rows); i++ {
		keep[asInt(rows[i]["id"])] = true
	}
	now := time.Now().In(bjLoc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, bjLoc)
	for _, days := range []int{1, 3} {
		target := today.AddDate(0, 0, -days)
		for _, row := range rows {
			id := asInt(row["id"])
			if keep[id] {
				continue
			}
			ts := time.UnixMilli(asInt(row["ts"])).In(bjLoc)
			if ts.Year() == target.Year() && ts.Month() == target.Month() && ts.Day() == target.Day() {
				keep[id] = true
				break
			}
		}
	}
	for _, row := range rows {
		id := asInt(row["id"])
		if keep[id] {
			continue
		}
		full := queryMap("SELECT * FROM cloud_saves WHERE id=?", id)
		saveDeleteSaveRow(a, full)
	}
}

func saveModTokenOK(authorization string) bool {
	raw := strings.TrimSpace(authorization)
	if strings.HasPrefix(strings.ToLower(raw), "bearer ") {
		raw = strings.TrimSpace(raw[7:])
	}
	if raw == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(raw), []byte(saveModUploadToken)) == 1
}

// ---------------------------------------------------------------- 上传解析

type saveForm struct {
	fields map[string]string
	file   string
	name   string
	size   int64
}

// saveReadForm 流式解析 multipart/form-data：文件落临时目录，字段读入内存。
func saveReadForm(a *App, r *http.Request) (*saveForm, string) {
	mr, err := r.MultipartReader()
	if err != nil {
		return nil, "请求格式错误"
	}
	tmpDir := saveTmpDir(a)
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		return nil, "无法创建临时目录"
	}
	f := &saveForm{fields: map[string]string{}}
	for {
		part, perr := mr.NextPart()
		if perr == io.EOF {
			break
		}
		if perr != nil {
			if f.file != "" {
				_ = os.Remove(f.file)
			}
			return nil, "解析上传内容失败"
		}
		name := part.FormName()
		if name == "file" {
			f.name = part.FileName()
			tf, cerr := os.CreateTemp(tmpDir, "upload-*.zip")
			if cerr != nil {
				_ = part.Close()
				if f.file != "" {
					_ = os.Remove(f.file)
				}
				return nil, "无法创建临时文件"
			}
			n, copyErr := io.Copy(tf, part)
			closeErr := tf.Close()
			_ = part.Close()
			if copyErr != nil || closeErr != nil {
				_ = os.Remove(tf.Name())
				if f.file != "" {
					_ = os.Remove(f.file)
				}
				return nil, "保存上传文件失败"
			}
			if f.file != "" {
				_ = os.Remove(f.file)
			}
			f.file = tf.Name()
			f.size = n
		} else {
			raw, _ := io.ReadAll(io.LimitReader(part, 1<<20))
			_ = part.Close()
			f.fields[name] = string(raw)
		}
	}
	return f, ""
}

func saveMoveFile(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		_ = os.Remove(dst)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(dst)
		return err
	}
	_ = os.Remove(src)
	return nil
}

func saveHasZipExt(name string) bool {
	return strings.ToLower(filepath.Ext(name)) == ".zip"
}

func saveCompactJSON(v any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return strings.TrimRight(buf.String(), "\n")
}

func saveParseIDs(v any) []int64 {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]int64, 0, len(arr))
	for _, it := range arr {
		out = append(out, asInt(it))
	}
	return out
}

func saveBoolValue(v any, def bool) bool {
	if v == nil {
		return def
	}
	switch t := v.(type) {
	case bool:
		return t
	case float64:
		return t != 0
	case string:
		return t != "" && t != "0" && t != "false"
	}
	return asInt(v) != 0
}

func saveContentDisposition(name string) string {
	var ascii strings.Builder
	pure := true
	for _, r := range name {
		if r < 128 && r != '"' && r != '\\' {
			ascii.WriteRune(r)
		} else {
			ascii.WriteByte('_')
			pure = false
		}
	}
	if pure {
		return fmt.Sprintf("attachment; filename=\"%s\"", ascii.String())
	}
	return fmt.Sprintf("attachment; filename=\"%s\"; filename*=UTF-8''%s", ascii.String(), url.PathEscape(name))
}

func saveServeZip(w http.ResponseWriter, r *http.Request, path, filename string) {
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", saveContentDisposition(filename))
	http.ServeFile(w, r, path)
}

// ---------------------------------------------------------------- 路由

func registerSaveRoutes(a *App) {
	a.mux.HandleFunc("GET /api/save/games", func(w http.ResponseWriter, r *http.Request) { saveGamesRoute(a, w, r) })
	a.mux.HandleFunc("POST /api/save/games", func(w http.ResponseWriter, r *http.Request) { saveCreateGameRoute(a, w, r) })

	a.mux.HandleFunc("POST /api/save/upload", func(w http.ResponseWriter, r *http.Request) { saveUploadRoute(a, w, r) })
	a.mux.HandleFunc("POST /api/save/mod/upload", func(w http.ResponseWriter, r *http.Request) { saveModUploadRoute(a, w, r) })
	a.mux.HandleFunc("POST /api/save/mod/v2/prepare", func(w http.ResponseWriter, r *http.Request) { saveModPrepareRoute(a, w, r) })
	a.mux.HandleFunc("POST /api/save/mod/v2/upload", func(w http.ResponseWriter, r *http.Request) { saveModUploadV2Route(a, w, r) })

	a.mux.HandleFunc("GET /api/save/list", func(w http.ResponseWriter, r *http.Request) { saveListRoute(a, w, r) })
	a.mux.HandleFunc("GET /api/save/shared", func(w http.ResponseWriter, r *http.Request) { saveSharedRoute(a, w, r) })
	a.mux.HandleFunc("GET /api/save/download-url", func(w http.ResponseWriter, r *http.Request) { saveDownloadURLRoute(a, w, r) })
	a.mux.HandleFunc("GET /api/save/download", func(w http.ResponseWriter, r *http.Request) { saveDownloadRoute(a, w, r) })
	a.mux.HandleFunc("POST /api/save/remark", func(w http.ResponseWriter, r *http.Request) { saveRemarkRoute(a, w, r) })
	a.mux.HandleFunc("POST /api/save/share", func(w http.ResponseWriter, r *http.Request) { saveShareRoute(a, w, r) })
	a.mux.HandleFunc("POST /api/save/delete", func(w http.ResponseWriter, r *http.Request) { saveDeleteRoute(a, w, r) })

	a.mux.HandleFunc("GET /api/save/admin/list", func(w http.ResponseWriter, r *http.Request) { saveAdminListRoute(a, w, r) })
	a.mux.HandleFunc("POST /api/save/admin/delete", func(w http.ResponseWriter, r *http.Request) { saveAdminDeleteRoute(a, w, r) })
}

// ---------------------------------------------------------------- 游戏列表

func saveGamesRoute(a *App, w http.ResponseWriter, r *http.Request) {
	saveSeedGames()
	user := a.resolveUser(r)
	var uid int64
	if user != nil {
		uid = asInt(user["id"])
	}
	rows := queryMaps(
		"SELECT game_key, name, save_dir, visible, created_by FROM save_games "+
			"WHERE visible=1 OR created_by=? ORDER BY created_at", uid)

	games := make([]map[string]any, 0, len(rows)+len(saveBuiltinGames))
	seen := map[string]bool{}
	for _, g := range saveBuiltinGames {
		games = append(games, map[string]any{
			"key": g.key, "name": g.name, "save_dir": "", "builtin": true,
			"visible": true, "mine": false,
		})
		seen[g.key] = true
	}
	for _, row := range rows {
		key := asStr(row["game_key"])
		if seen[key] {
			continue
		}
		if _, ok := saveBuiltinName(key); ok {
			continue
		}
		games = append(games, map[string]any{
			"key": key, "name": asStr(row["name"]), "save_dir": asStr(row["save_dir"]),
			"builtin": false, "visible": asBool(row["visible"]), "mine": asInt(row["created_by"]) == uid,
		})
	}
	okJSON(w, map[string]any{"ok": true, "games": games})
}

func saveCreateGameRoute(a *App, w http.ResponseWriter, r *http.Request) {
	var payload map[string]any
	_ = readJSON(r, &payload)
	user := a.resolveUser(r)
	if user == nil {
		okJSON(w, map[string]any{"ok": false, "msg": "未登录"})
		return
	}
	name := truncateRunes(strings.TrimSpace(asStr(payload["name"])), 40)
	saveDirVal := truncateRunes(strings.TrimSpace(asStr(payload["save_dir"])), 400)
	if name == "" {
		okJSON(w, map[string]any{"ok": false, "msg": "游戏名不能为空"})
		return
	}
	saveSeedGames()

	for _, g := range saveBuiltinGames {
		if g.name == name {
			okJSON(w, map[string]any{"ok": true, "key": g.key, "name": g.name, "existing": true, "builtin": true})
			return
		}
	}
	existing := queryMap("SELECT game_key, name, save_dir FROM save_games WHERE name=?", name)
	if existing != nil {
		key := asStr(existing["game_key"])
		oldDir := asStr(existing["save_dir"])
		if saveDirVal != "" && saveDirVal != oldDir {
			execUpdate("UPDATE save_games SET save_dir=? WHERE game_key=?", saveDirVal, key)
		}
		finalDir := saveDirVal
		if finalDir == "" {
			finalDir = oldDir
		}
		okJSON(w, map[string]any{
			"ok": true, "key": key, "name": asStr(existing["name"]),
			"existing": true, "save_dir": finalDir,
		})
		return
	}
	gameKey := "save_" + randomHex(5)
	execSQL("INSERT INTO save_games (game_key, name, save_dir, created_by, created_at) VALUES (?,?,?,?,?)",
		gameKey, name, saveDirVal, asInt(user["id"]), nowS())
	okJSON(w, map[string]any{"ok": true, "key": gameKey, "name": name, "save_dir": saveDirVal, "existing": false})
}

// ---------------------------------------------------------------- 上传

func saveUploadRoute(a *App, w http.ResponseWriter, r *http.Request) {
	form, errMsg := saveReadForm(a, r)
	if form == nil {
		okJSON(w, map[string]any{"ok": false, "msg": errMsg})
		return
	}
	if form.file != "" {
		defer os.Remove(form.file)
	}
	user := a.resolveUser(r)
	if user == nil {
		okJSON(w, map[string]any{"ok": false, "msg": "未登录"})
		return
	}
	game := form.fields["game"]
	if !saveGameExists(game) {
		okJSON(w, map[string]any{"ok": false, "msg": "未知游戏"})
		return
	}
	if !saveHasZipExt(form.name) {
		okJSON(w, map[string]any{"ok": false, "msg": "仅支持单个 .zip 压缩包"})
		return
	}
	if form.size <= 0 || form.file == "" {
		okJSON(w, map[string]any{"ok": false, "msg": "文件为空"})
		return
	}

	now := nowMs()
	itemName := truncateRunes(strings.TrimSpace(form.fields["name"]), 60)
	if itemName == "" {
		itemName = saveDefaultName(now)
	}
	rel := fmt.Sprintf("%d/%s/%s.zip", asInt(user["id"]), game, randomHex(16))
	absPath := filepath.Join(saveDir(a), filepath.FromSlash(rel))
	if err := saveMoveFile(form.file, absPath); err != nil {
		okJSON(w, map[string]any{"ok": false, "msg": "保存文件失败"})
		return
	}
	form.file = ""

	source := "auto"
	if form.fields["source"] == "drag" {
		source = "drag"
	}
	sid := execSQL(
		"INSERT INTO cloud_saves (user_id, game, name, remark, file_path, file_name, file_size, "+
			"shared, source, created_at) VALUES (?,?,?,?,?,?,?,0,?,?)",
		asInt(user["id"]), game, itemName, truncateRunes(form.fields["remark"], 200), absPath,
		truncateRunes(form.name, 200), form.size, source, now)
	execUpdate("UPDATE save_games SET visible=1 WHERE game_key=? AND visible=0", game)
	cleanDir := truncateRunes(strings.TrimSpace(form.fields["save_dir"]), 400)
	if cleanDir != "" {
		execUpdate("UPDATE save_games SET save_dir=? WHERE game_key=? AND (save_dir IS NULL OR save_dir='')",
			cleanDir, game)
	}
	row := queryMap("SELECT * FROM cloud_saves WHERE id = ?", sid)
	okJSON(w, map[string]any{"ok": true, "save": saveItem(row, saveUserDisplayName(user))})
}

func saveModUploadRoute(a *App, w http.ResponseWriter, r *http.Request) {
	form, errMsg := saveReadForm(a, r)
	if form == nil {
		okJSON(w, map[string]any{"ok": false, "msg": errMsg})
		return
	}
	if form.file != "" {
		defer os.Remove(form.file)
	}
	if !saveModTokenOK(r.Header.Get("Authorization")) {
		okJSON(w, map[string]any{"ok": false, "msg": "上传口令无效"})
		return
	}
	username := form.fields["username"]
	user := saveModUser(username)
	if user == nil {
		okJSON(w, map[string]any{"ok": false, "msg": fmt.Sprintf("用户不存在：%s", username)})
		return
	}
	if !saveHasZipExt(form.name) {
		okJSON(w, map[string]any{"ok": false, "msg": "仅支持 .zip 存档"})
		return
	}
	if form.size <= 0 || form.file == "" {
		okJSON(w, map[string]any{"ok": false, "msg": "文件为空"})
		return
	}

	saveSeedGames()
	now := nowMs()
	savedMs := asInt(form.fields["saved_at"])
	if savedMs <= 0 {
		savedMs = now
	}
	version := truncateRunes(strings.TrimSpace(form.fields["version_name"]), 120)
	world := truncateRunes(strings.TrimSpace(form.fields["save_name"]), 120)
	folder := truncateRunes(strings.TrimSpace(form.fields["save_folder"]), 120)
	itemName := world
	if itemName == "" {
		itemName = folder
	}
	if itemName == "" {
		itemName = saveDefaultName(savedMs)
	}

	rel := fmt.Sprintf("%d/minecraft/%s.zip", asInt(user["id"]), randomHex(16))
	absPath := filepath.Join(saveDir(a), filepath.FromSlash(rel))
	if err := saveMoveFile(form.file, absPath); err != nil {
		okJSON(w, map[string]any{"ok": false, "msg": "保存文件失败"})
		return
	}
	form.file = ""

	sid := execSQL(
		"INSERT INTO cloud_saves (user_id, game, name, remark, file_path, file_name, file_size, "+
			"shared, source, game_version, version_name, save_name, save_folder, save_path, saved_at, "+
			"created_at) VALUES (?,?,?,?,?,?,?,0,'mod',?,?,?,?,?,?,?)",
		asInt(user["id"]), "minecraft", itemName, "", absPath, truncateRunes(form.name, 200), form.size,
		truncateRunes(strings.TrimSpace(form.fields["game_version"]), 40), version, world, folder,
		truncateRunes(strings.TrimSpace(form.fields["save_path"]), 400), savedMs, now)
	execUpdate("UPDATE save_games SET visible=1 WHERE game_key='minecraft' AND visible=0")
	savePruneModSaves(a, asInt(user["id"]), version, world)

	row := queryMap("SELECT * FROM cloud_saves WHERE id = ?", sid)
	okJSON(w, map[string]any{"ok": true, "save": saveItem(row, saveUserDisplayName(user))})
}

func saveModPrepareRoute(a *App, w http.ResponseWriter, r *http.Request) {
	var payload map[string]any
	_ = readJSON(r, &payload)
	if !saveModTokenOK(r.Header.Get("Authorization")) {
		okJSON(w, map[string]any{"ok": false, "msg": "上传口令无效"})
		return
	}
	username := asStr(payload["username"])
	user := saveModUser(username)
	if user == nil {
		okJSON(w, map[string]any{"ok": false, "msg": fmt.Sprintf("用户不存在：%s", username)})
		return
	}
	manifest, _ := payload["manifest"].(map[string]any)
	if !saveValidManifest(manifest) {
		okJSON(w, map[string]any{"ok": false, "msg": "manifest 格式不支持"})
		return
	}
	version := truncateRunes(strings.TrimSpace(asStr(payload["version_name"])), 120)
	world := truncateRunes(strings.TrimSpace(asStr(payload["save_name"])), 120)
	folder := truncateRunes(strings.TrimSpace(asStr(payload["save_folder"])), 120)
	worldKey := saveWorldKey(version, folder, world)
	hashes := saveManifestHashes(manifest)
	dest := saveCASPath(a, asInt(user["id"]), worldKey)
	rows := queryMaps("SELECT sha256 FROM cloud_save_blobs WHERE user_id=? AND world_key=?",
		asInt(user["id"]), worldKey)
	present := map[string]bool{}
	for _, row := range rows {
		sha := asStr(row["sha256"])
		if _, err := os.Stat(filepath.Join(dest, sha)); err == nil {
			present[sha] = true
		}
	}
	missing := make([]string, 0, len(hashes))
	for h := range hashes {
		if !present[h] {
			missing = append(missing, h)
		}
	}
	sort.Strings(missing)
	okJSON(w, map[string]any{
		"ok": true, "world_key": worldKey, "missing": missing,
		"present": len(hashes) - len(missing), "total": len(hashes),
	})
}

func saveModUploadV2Route(a *App, w http.ResponseWriter, r *http.Request) {
	form, errMsg := saveReadForm(a, r)
	if form == nil {
		okJSON(w, map[string]any{"ok": false, "msg": errMsg})
		return
	}
	if form.file != "" {
		defer os.Remove(form.file)
	}
	if !saveModTokenOK(r.Header.Get("Authorization")) {
		okJSON(w, map[string]any{"ok": false, "msg": "上传口令无效"})
		return
	}
	username := form.fields["username"]
	user := saveModUser(username)
	if user == nil {
		okJSON(w, map[string]any{"ok": false, "msg": fmt.Sprintf("用户不存在：%s", username)})
		return
	}
	if !saveHasZipExt(form.name) {
		okJSON(w, map[string]any{"ok": false, "msg": "仅支持 .zip 增量包"})
		return
	}
	if form.size <= 0 || form.file == "" {
		okJSON(w, map[string]any{"ok": false, "msg": "文件为空"})
		return
	}
	okJSON(w, saveStoreIncremental(a, user, form.file, form.name,
		form.fields["version_name"], form.fields["game_version"], form.fields["save_name"],
		form.fields["save_folder"], form.fields["save_path"], asInt(form.fields["saved_at"]), form.size))
}

func saveShortSHA(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}

// saveStoreIncremental 接收 manifest + 缺失数据块，落库为 cas 快照。
func saveStoreIncremental(a *App, user User, packPath, fname, versionName, gameVersion,
	saveName, saveFolder, savePath string, savedAt, packSize int64) map[string]any {
	failMsg := func(msg string) map[string]any { return map[string]any{"ok": false, "msg": msg} }

	zr, err := zip.OpenReader(packPath)
	if err != nil {
		return failMsg("增量包不是有效 zip")
	}
	defer zr.Close()

	var manifestRaw []byte
	for _, f := range zr.File {
		if f.Name != "manifest.json" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			break
		}
		manifestRaw, _ = io.ReadAll(rc)
		_ = rc.Close()
		break
	}
	if manifestRaw == nil {
		return failMsg("增量包缺少 manifest.json")
	}
	var manifest map[string]any
	if err := json.Unmarshal(manifestRaw, &manifest); err != nil {
		return failMsg("增量包缺少 manifest.json")
	}
	if !saveValidManifest(manifest) {
		return failMsg("manifest 版本不支持")
	}

	version := truncateRunes(strings.TrimSpace(versionName), 120)
	world := truncateRunes(strings.TrimSpace(saveName), 120)
	folder := truncateRunes(strings.TrimSpace(saveFolder), 120)
	worldKey := saveWorldKey(version, folder, world)
	dest := saveCASPath(a, asInt(user["id"]), worldKey)
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return failMsg("创建数据块目录失败")
	}
	now := nowS()
	type blobStat struct{ size, refSize int64 }
	stored := map[string]blobStat{}

	for _, f := range zr.File {
		if !strings.HasPrefix(f.Name, "blobs/") {
			continue
		}
		sha := strings.TrimSpace(f.Name[len("blobs/"):])
		if sha == "" || strings.Contains(sha, "/") {
			continue
		}
		if f.UncompressedSize64 > uint64(saveMaxBlobBytes) {
			return failMsg(fmt.Sprintf("数据块过大：%s", saveShortSHA(sha)))
		}
		rc, err := f.Open()
		if err != nil {
			return failMsg(fmt.Sprintf("数据块解压失败：%s", saveShortSHA(sha)))
		}
		data, readErr := io.ReadAll(rc)
		_ = rc.Close()
		if readErr != nil {
			return failMsg(fmt.Sprintf("数据块解压失败：%s", saveShortSHA(sha)))
		}
		raw, err := saveBlobRaw(data)
		if err != nil {
			return failMsg(fmt.Sprintf("数据块解压失败：%s", saveShortSHA(sha)))
		}
		sum := sha256.Sum256(raw)
		if hex.EncodeToString(sum[:]) != sha {
			return failMsg(fmt.Sprintf("数据块校验失败：%s", saveShortSHA(sha)))
		}
		target := filepath.Join(dest, sha)
		if _, err := os.Stat(target); err != nil {
			if err := os.WriteFile(target, data, 0o644); err != nil {
				return failMsg(fmt.Sprintf("数据块写入失败：%s", saveShortSHA(sha)))
			}
		}
		stored[sha] = blobStat{size: int64(len(data)), refSize: int64(len(raw))}
	}

	hashes := saveManifestHashes(manifest)
	rows := queryMaps("SELECT sha256 FROM cloud_save_blobs WHERE user_id=? AND world_key=?",
		asInt(user["id"]), worldKey)
	present := map[string]bool{}
	for _, row := range rows {
		present[asStr(row["sha256"])] = true
	}
	for sha := range stored {
		present[sha] = true
	}
	missing := 0
	for h := range hashes {
		if !present[h] {
			missing++
			continue
		}
		if _, err := os.Stat(filepath.Join(dest, h)); err != nil {
			missing++
		}
	}
	if missing > 0 {
		return failMsg(fmt.Sprintf("缺少 %d 个数据块，请重试备份", missing))
	}

	for sha, st := range stored {
		execSQL("INSERT INTO cloud_save_blobs (user_id, world_key, sha256, size, ref_size, path, created_at) "+
			"VALUES (?,?,?,?,?,?,?) ON CONFLICT(user_id, world_key, sha256) DO UPDATE SET "+
			"size=excluded.size, ref_size=excluded.ref_size, path=excluded.path",
			asInt(user["id"]), worldKey, sha, st.size, st.refSize, filepath.Join(dest, sha), now)
	}

	var totalSize int64
	if files, ok := manifest["files"].([]any); ok {
		for _, raw := range files {
			if f, ok := raw.(map[string]any); ok {
				totalSize += asInt(f["s"])
			}
		}
	}
	savedMs := savedAt
	if savedMs <= 0 {
		savedMs = nowMs()
	}
	itemName := world
	if itemName == "" {
		itemName = folder
	}
	if itemName == "" {
		itemName = saveDefaultName(savedMs)
	}
	manifestJSON := saveCompactJSON(manifest)
	cleanSavePath := truncateRunes(strings.TrimSpace(savePath), 400)
	cleanGameVersion := truncateRunes(strings.TrimSpace(gameVersion), 40)

	snapID := execSQL(
		"INSERT INTO cloud_save_snapshots (user_id, game, world_key, version_name, save_name, "+
			"save_folder, save_path, game_version, manifest, total_size, upload_size, status, "+
			"saved_at, created_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,'ready',?,?)",
		asInt(user["id"]), "minecraft", worldKey, version, world, folder,
		cleanSavePath, cleanGameVersion, manifestJSON,
		totalSize, packSize, savedMs, nowMs())
	sid := execSQL(
		"INSERT INTO cloud_saves (user_id, game, name, remark, file_path, file_name, file_size, "+
			"shared, source, game_version, version_name, save_name, save_folder, save_path, saved_at, "+
			"storage, snapshot_id, created_at) VALUES (?,?,?,?,?,?,?,0,'mod',?,?,?,?,?,?,'cas',?,?)",
		asInt(user["id"]), "minecraft", itemName, "", "", truncateRunes(fname, 200), totalSize,
		cleanGameVersion, version, world, folder, cleanSavePath, savedMs, snapID, nowMs())
	execUpdate("UPDATE cloud_save_snapshots SET cloud_save_id=? WHERE id=?", sid, snapID)
	execUpdate("UPDATE save_games SET visible=1 WHERE game_key='minecraft' AND visible=0")
	savePruneModSaves(a, asInt(user["id"]), version, world)

	row := queryMap("SELECT * FROM cloud_saves WHERE id = ?", sid)
	return map[string]any{
		"ok": true, "save": saveItem(row, saveUserDisplayName(user)), "snapshotId": snapID,
	}
}

// ---------------------------------------------------------------- 列表 / 共享 / 下载

func saveListRoute(a *App, w http.ResponseWriter, r *http.Request) {
	user := a.resolveUser(r)
	if user == nil {
		okJSON(w, map[string]any{"ok": false, "msg": "未登录"})
		return
	}
	game := r.URL.Query().Get("game")
	if game == "" {
		game = "pvz"
	}
	rows := queryMaps(
		"SELECT * FROM cloud_saves WHERE user_id=? AND game=? "+
			"ORDER BY COALESCE(saved_at, created_at) DESC, id DESC",
		asInt(user["id"]), game)
	saves := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		saves = append(saves, saveItem(row, ""))
	}
	okJSON(w, map[string]any{"ok": true, "saves": saves})
}

func saveSharedRoute(a *App, w http.ResponseWriter, r *http.Request) {
	user := a.resolveUser(r)
	if user == nil {
		okJSON(w, map[string]any{"ok": false, "msg": "未登录"})
		return
	}
	game := r.URL.Query().Get("game")
	if game == "" {
		game = "pvz"
	}
	rows := queryMaps(
		"SELECT s.*, COALESCE(NULLIF(u.nickname,''), u.username) AS owner_name "+
			"FROM cloud_saves s JOIN users u ON u.id = s.user_id "+
			"WHERE s.game=? AND s.shared=1 "+
			"ORDER BY COALESCE(s.saved_at, s.created_at) DESC, s.id DESC", game)
	saves := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		saves = append(saves, saveItem(row, asStr(row["owner_name"])))
	}
	okJSON(w, map[string]any{"ok": true, "saves": saves})
}

func saveDownloadURLRoute(a *App, w http.ResponseWriter, r *http.Request) {
	user := a.resolveUser(r)
	if user == nil {
		okJSON(w, map[string]any{"ok": false, "msg": "未登录"})
		return
	}
	id := asInt(r.URL.Query().Get("id"))
	row := queryMap("SELECT * FROM cloud_saves WHERE id = ?", id)
	if row == nil {
		okJSON(w, map[string]any{"ok": false, "msg": "存档不存在"})
		return
	}
	if !saveCanAccess(row, user) {
		okJSON(w, map[string]any{"ok": false, "msg": "无权下载该存档"})
		return
	}
	exp := nowS() + saveDownloadTTL
	urlStr := fmt.Sprintf("/api/save/download?id=%d&exp=%d&sig=%s", id, exp, saveDownloadSig(a, id, exp))
	okJSON(w, map[string]any{"ok": true, "url": urlStr, "expires": exp})
}

func saveDownloadRoute(a *App, w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	id := asInt(q.Get("id"))
	exp := asInt(q.Get("exp"))
	sig := q.Get("sig")
	row := queryMap("SELECT * FROM cloud_saves WHERE id = ?", id)
	if row == nil {
		fail(w, 404, "存档不存在")
		return
	}
	signed := exp > nowS() && sig != "" && hmac.Equal([]byte(sig), []byte(saveDownloadSig(a, id, exp)))
	if !signed {
		user := a.resolveUser(r)
		if user == nil {
			fail(w, 401, "未登录")
			return
		}
		if !saveCanAccess(row, user) {
			fail(w, 403, "无权下载该存档")
			return
		}
	}
	storage := asStr(row["storage"])
	if storage == "" {
		storage = "zip"
	}
	if storage == "cas" {
		snapshot := queryMap("SELECT * FROM cloud_save_snapshots WHERE id=?", asInt(row["snapshot_id"]))
		if snapshot == nil {
			fail(w, 404, "存档快照已丢失")
			return
		}
		temp, err := saveBuildZipFromSnapshot(a, snapshot)
		if err != nil {
			fail(w, 500, "合成存档失败")
			return
		}
		defer os.Remove(temp)
		saveServeZip(w, r, temp, saveSafeZipName(row))
		return
	}
	p := asStr(row["file_path"])
	if p == "" {
		fail(w, 404, "存档文件已丢失")
		return
	}
	if _, err := os.Stat(p); err != nil {
		fail(w, 404, "存档文件已丢失")
		return
	}
	saveServeZip(w, r, p, saveSafeZipName(row))
}

// ---------------------------------------------------------------- 备注 / 分享 / 删除

func saveRemarkRoute(a *App, w http.ResponseWriter, r *http.Request) {
	user, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	var payload map[string]any
	_ = readJSON(r, &payload)
	sid := asInt(payload["id"])
	row := queryMap("SELECT * FROM cloud_saves WHERE id = ?", sid)
	if row == nil || asInt(row["user_id"]) != asInt(user["id"]) {
		okJSON(w, map[string]any{"ok": false, "msg": "存档不存在或无权操作"})
		return
	}
	execUpdate("UPDATE cloud_saves SET remark = ? WHERE id = ?", truncateRunes(asStr(payload["remark"]), 200), sid)
	okJSON(w, map[string]any{"ok": true})
}

func saveShareRoute(a *App, w http.ResponseWriter, r *http.Request) {
	user, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	var payload map[string]any
	_ = readJSON(r, &payload)
	ids := saveParseIDs(payload["ids"])
	shared := true
	if v, exists := payload["shared"]; exists {
		shared = saveBoolValue(v, true)
	}
	if len(ids) == 0 {
		okJSON(w, map[string]any{"ok": false, "msg": "未选择存档"})
		return
	}
	now := nowMs()
	changed := 0
	for _, sid := range ids {
		row := queryMap("SELECT * FROM cloud_saves WHERE id = ?", sid)
		if row == nil || asInt(row["user_id"]) != asInt(user["id"]) {
			continue
		}
		var sharedVal int
		var sharedAt any
		if shared {
			sharedVal = 1
			sharedAt = now
		}
		execUpdate("UPDATE cloud_saves SET shared = ?, shared_at = ? WHERE id = ?", sharedVal, sharedAt, sid)
		changed++
	}
	okJSON(w, map[string]any{"ok": true, "changed": changed})
}

func saveDeleteRoute(a *App, w http.ResponseWriter, r *http.Request) {
	user, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	var payload map[string]any
	_ = readJSON(r, &payload)
	removed := 0
	for _, sid := range saveParseIDs(payload["ids"]) {
		row := queryMap("SELECT * FROM cloud_saves WHERE id = ?", sid)
		if row == nil || asInt(row["user_id"]) != asInt(user["id"]) {
			continue
		}
		saveDeleteSaveRow(a, row)
		removed++
	}
	okJSON(w, map[string]any{"ok": true, "removed": removed})
}

// ---------------------------------------------------------------- 管理后台

func saveAdminListRoute(a *App, w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requireAdmin(w, r); !ok {
		return
	}
	q := r.URL.Query()
	kw := strings.TrimSpace(q.Get("q"))
	game := q.Get("game")
	source := q.Get("source")
	limit := 200
	if v := q.Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			limit = n
		}
	}
	if limit < 1 {
		limit = 1
	}
	if limit > 500 {
		limit = 500
	}

	where := []string{}
	args := []any{}
	if kw != "" {
		like := "%" + truncateRunes(kw, 60) + "%"
		where = append(where, "(u.username LIKE ? OR COALESCE(NULLIF(u.nickname,''), u.username) LIKE ? "+
			"OR s.name LIKE ? OR s.save_name LIKE ?)")
		args = append(args, like, like, like, like)
	}
	if game != "" {
		where = append(where, "s.game = ?")
		args = append(args, game)
	}
	if source != "" {
		where = append(where, "s.source = ?")
		args = append(args, source)
	}
	clause := ""
	if len(where) > 0 {
		clause = " WHERE " + strings.Join(where, " AND ")
	}

	total := int64(0)
	if m := queryMap("SELECT COUNT(*) AS c FROM cloud_saves s JOIN users u ON u.id = s.user_id"+clause, args...); m != nil {
		total = asInt(m["c"])
	}
	queryArgs := append(append([]any{}, args...), limit)
	rows := queryMaps(
		"SELECT s.*, u.username AS owner_username, "+
			"COALESCE(NULLIF(u.nickname,''), u.username) AS owner_name "+
			"FROM cloud_saves s JOIN users u ON u.id = s.user_id"+clause+" "+
			"ORDER BY COALESCE(s.saved_at, s.created_at) DESC, s.id DESC LIMIT ?", queryArgs...)

	names := saveGameNameMap()
	saves := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		item := saveItem(row, asStr(row["owner_name"]))
		ts := asInt(row["saved_at"])
		if ts == 0 {
			ts = asInt(row["created_at"])
		}
		gameKey := asStr(row["game"])
		gameName := names[gameKey]
		if gameName == "" {
			gameName = gameKey
		}
		item["owner"] = asStr(row["owner_username"])
		item["gameName"] = gameName
		item["savedAtText"] = time.UnixMilli(ts).In(bjLoc).Format("2006-01-02 15:04")
		saves = append(saves, item)
	}
	okJSON(w, map[string]any{"ok": true, "total": total, "saves": saves})
}

func saveAdminDeleteRoute(a *App, w http.ResponseWriter, r *http.Request) {
	admin, ok := a.requireAdmin(w, r)
	if !ok {
		return
	}
	var payload map[string]any
	_ = readJSON(r, &payload)
	ids := saveParseIDs(payload["ids"])
	removed := 0
	for _, sid := range ids {
		row := queryMap("SELECT * FROM cloud_saves WHERE id = ?", sid)
		if row == nil {
			continue
		}
		saveDeleteSaveRow(a, row)
		removed++
	}
	if removed > 0 {
		idStrs := make([]string, 0, len(ids))
		for _, sid := range ids {
			idStrs = append(idStrs, strconv.FormatInt(sid, 10))
		}
		execSQL("INSERT INTO logs (user_id, username, action, detail, ip_address, created_at) "+
			"VALUES (?,?,?,?,?,?)",
			asInt(admin["id"]), asStr(admin["username"]), "删除云存档",
			fmt.Sprintf("删除 %d 个云存档（id=%s）", removed, strings.Join(idStrs, ",")), "",
			time.Now().Format("2006-01-02T15:04:05.000000"))
	}
	okJSON(w, map[string]any{"ok": true, "removed": removed})
}
