package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	_ "golang.org/x/image/bmp"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	chatMaxUpload    = 50 << 20
	chatMaxAvatar    = 2 << 20
	chatMaxSticker   = 2 << 20
	chatMaxGroupFile = 2 << 30
	chatChunkSize    = 4 << 20
	chatGroupTTL     = 24 * 3600
	chatMaxNameLen   = 180
)

var (
	chatPMRe       = regexp.MustCompile(`^pm:(\d+):(\d+)$`)
	chatUploadIDRe = regexp.MustCompile(`^[0-9a-f]{32}$`)
	chatBadNameRe  = regexp.MustCompile(`[\\/:*?"<>|\x00-\x1f]`)

	chatImgExt     = map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true, ".bmp": true, ".svg": true, ".avif": true}
	chatAvatarExt  = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".bmp": true, ".webp": true}
	chatVidExt     = map[string]bool{".mp4": true, ".webm": true, ".ogv": true, ".ogg": true, ".m4v": true, ".mov": true}
	chatStickerExt = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".bmp": true}
)

// ---------- 通用小工具 ----------
func chatErr(w http.ResponseWriter, msg string, code int) {
	writeJSON(w, code, map[string]any{"ok": false, "error": msg})
}

// chatBool 兼容 JSON 布尔值与数据库 0/1。
func chatBool(v any) bool {
	if b, ok := v.(bool); ok {
		return b
	}
	return asInt(v) != 0
}

func chatOKJSON(w http.ResponseWriter, extra map[string]any) {
	if extra == nil {
		extra = map[string]any{}
	}
	extra["ok"] = true
	okJSON(w, extra)
}

func chatNullableStr(v any) any {
	if v == nil {
		return nil
	}
	return asStr(v)
}

func chatNullableInt(v any) any {
	if v == nil {
		return nil
	}
	return asInt(v)
}

func chatMaxInt64(vals ...int64) int64 {
	m := int64(0)
	for _, v := range vals {
		if v > m {
			m = v
		}
	}
	return m
}

func chatFileGet(file map[string]any, key string) any {
	if file == nil {
		return nil
	}
	v, ok := file[key]
	if !ok || v == nil {
		return nil
	}
	return v
}

// chatPMRoom 生成私聊房间号（小的 id 在前）。
func chatPMRoom(a, b int64) string {
	x, y := a, b
	if x > y {
		x, y = y, x
	}
	return fmt.Sprintf("pm:%d:%d", x, y)
}

func chatParseMentions(s string) []any {
	out := []any{}
	for _, x := range strings.Split(s, ",") {
		if x == "" {
			continue
		}
		if x == "all" {
			out = append(out, "all")
			continue
		}
		n := parseIntSafe(x)
		if n > 0 {
			out = append(out, n)
		}
	}
	return out
}

func chatNormMentions(arr any) string {
	list, _ := arr.([]any)
	all := false
	ids := []int64{}
	for i, v := range list {
		if i >= 200 {
			break
		}
		switch x := v.(type) {
		case string:
			if x == "all" || x == "0" {
				all = true
				continue
			}
		case nil:
			continue
		default:
			if asInt(x) == 0 {
				all = true
				continue
			}
		}
		n := asInt(v)
		if n > 0 && queryMap("SELECT id FROM users WHERE id = ?", n) != nil {
			ids = append(ids, n)
		}
	}
	if all {
		return ",all,"
	}
	if len(ids) == 0 {
		return ""
	}
	parts := make([]string, len(ids))
	for i, n := range ids {
		parts[i] = strconv.FormatInt(n, 10)
	}
	return "," + strings.Join(parts, ",") + ","
}

func chatUnreadFor(userID int64) map[string]int64 {
	// 未读按发送时间比较：离线补传的消息 id 更小但时间更新，按 id 会永远算已读。
	rows := queryMaps(`SELECT m.room AS room, COUNT(*) AS c FROM messages m
		LEFT JOIN read_state r ON r.user_id = ? AND r.room = m.room
		WHERE m.from_id != ? AND (m.room='group' OR m.to_id=?) AND m.recalled=0
        AND (m.created_at,m.id)>(COALESCE(r.last_read_at,0),COALESCE(r.last_read_id,0)) GROUP BY m.room`, userID, userID, userID)
	out := map[string]int64{}
	for _, r := range rows {
		c := asInt(r["c"])
		if c == 0 {
			continue
		}
		room := asStr(r["room"])
		if room == "group" || strings.HasPrefix(room, "pm:") {
			out[room] = c
		}
	}
	return out
}

func chatMentionFor(userID int64) bool {
	row := queryMap(`SELECT COUNT(*) AS c FROM messages m
		LEFT JOIN read_state r ON r.user_id = ? AND r.room = m.room
		WHERE m.room = 'group' AND m.from_id != ? AND m.recalled=0 AND (m.created_at,m.id)>(COALESCE(r.last_read_at,0),COALESCE(r.last_read_id,0))
		AND (m.mentions LIKE ? OR m.mentions LIKE '%,all,%')`,
		userID, userID, fmt.Sprintf("%%,%d,%%", userID))
	return row != nil && asInt(row["c"]) > 0
}

const (
	thumbMaxEdge     = 320
	thumbJPEGQuality = 82
)

// chatThumbLookupCache 缓存「原图路径 -> 缩略图 URL」，空串表示确认没有缩略图。
var chatThumbLookupCache sync.Map

// thumbGenerate 为本地原图生成 JPEG 缩略图（最长边 320px），返回相对 URL。
// 缩略图按原图内容的 SHA-256 命名（thumbs/<sha256>.jpg），同一 hash 已存在则直接复用。
// 解码失败（svg/avif/损坏文件等）时返回空串，不影响原文件上传。
func thumbGenerate(a *App, srcPath, digest string) string {
	digest = strings.ToLower(strings.TrimSpace(digest))
	if digest == "" {
		return ""
	}
	dir := filepath.Join(a.cfg.UploadDir, "thumbs")
	dst := filepath.Join(dir, digest+".jpg")
	url := "/uploads/thumbs/" + digest + ".jpg"
	if fileExists(dst) {
		return url
	}

	f, err := os.Open(srcPath)
	if err != nil {
		return ""
	}
	img, _, err := image.Decode(f)
	_ = f.Close()
	if err != nil {
		return ""
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return ""
	}
	nw, nh := w, h
	if w > thumbMaxEdge || h > thumbMaxEdge {
		if w >= h {
			nw = thumbMaxEdge
			nh = h * thumbMaxEdge / w
		} else {
			nh = thumbMaxEdge
			nw = w * thumbMaxEdge / h
		}
		if nw < 1 {
			nw = 1
		}
		if nh < 1 {
			nh = 1
		}
	}

	canvas := image.NewRGBA(image.Rect(0, 0, nw, nh))
	// 先铺白底，避免透明 PNG 转 JPEG 后透明区域发黑。
	draw.Draw(canvas, canvas.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.CatmullRom.Scale(canvas, canvas.Bounds(), img, b, draw.Over, nil)

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return ""
	}
	tmp, err := os.CreateTemp(dir, ".thumb-")
	if err != nil {
		return ""
	}
	tmpPath := tmp.Name()
	encErr := jpeg.Encode(tmp, canvas, &jpeg.Options{Quality: thumbJPEGQuality})
	closeErr := tmp.Close()
	if encErr != nil || closeErr != nil {
		_ = os.Remove(tmpPath)
		return ""
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		_ = os.Remove(tmpPath)
		return ""
	}
	return url
}

// chatThumbURL 返回消息气泡用的缩略图地址：
// - 优先兼容旧版 Python 生成的 thumbs/<原文件名 stem>.webp；
// - 新版缩略图以原图内容 SHA-256 命名，按需哈希原图后查找（结果会缓存）。
func chatThumbURL(a *App, p string) any {
	if p == "" || !strings.HasPrefix(p, "/uploads/images/") {
		return nil
	}
	base := path.Base(p)
	stem := strings.TrimSuffix(base, path.Ext(base))
	for _, ext := range []string{".webp", ".jpg"} {
		if fileExists(filepath.Join(a.cfg.UploadDir, "thumbs", stem+ext)) {
			return "/uploads/thumbs/" + stem + ext
		}
	}
	if v, ok := chatThumbLookupCache.Load(p); ok {
		if s := v.(string); s != "" {
			return s
		}
		return nil
	}

	url := ""
	src := filepath.Join(a.cfg.UploadDir, filepath.FromSlash(strings.TrimPrefix(p, "/uploads/")))
	if f, err := os.Open(src); err == nil {
		h := sha256.New()
		if _, err := io.Copy(h, f); err == nil {
			name := hex.EncodeToString(h.Sum(nil))
			if fileExists(filepath.Join(a.cfg.UploadDir, "thumbs", name+".jpg")) {
				url = "/uploads/thumbs/" + name + ".jpg"
			}
		}
		_ = f.Close()
	}
	chatThumbLookupCache.Store(p, url)
	if url == "" {
		return nil
	}
	return url
}

// chatShapeMsg 与 Python chat_logic.shape_msg 对齐。
func chatShapeMsg(a *App, r map[string]any, viewer User) map[string]any {
	return chatShapeMsgView(a, r, viewer, true)
}
func chatShapeMsgView(a *App, r map[string]any, viewer User, includeSummary bool) map[string]any {
	recalled := asBool(r["recalled"])
	isAdmin := viewer != nil && asBool(viewer["is_admin"])
	isSender := viewer != nil && asInt(r["from_id"]) == asInt(viewer["id"])
	invite := asStr(r["type"]) == "eat_invite"
	hide := recalled && (invite || (!isAdmin && !isSender))
	fromExp := asInt(r["from_exp"])

	typ := asStr(r["type"])
	content := asStr(r["content"])
	var mentions []any
	var filePath, fileThumb, fileName, fileSize any
	if hide {
		typ = "text"
		content = ""
		mentions = []any{}
	} else {
		mentions = chatParseMentions(asStr(r["mentions"]))
		filePath = chatNullableStr(r["file_path"])
		fileThumb = chatThumbURL(a, asStr(r["file_path"]))
		fileName = chatNullableStr(r["file_name"])
		fileSize = chatNullableInt(r["file_size"])
	}

	out := map[string]any{
		"id":         asInt(r["id"]),
		"room":       asStr(r["room"]),
		"fromId":     asInt(r["from_id"]),
		"fromName":   asStr(r["from_name"]),
		"fromAvatar": asStr(r["from_avatar"]),
		"fromLevel":  levelOf(fromExp),
		"toId":       chatNullableInt(r["to_id"]),
		"type":       typ,
		"content":    content,
		"mentions":   mentions,
		"filePath":   filePath,
		"fileThumb":  fileThumb,
		"fileName":   fileName,
		"fileSize":   fileSize,
		"recalled":   recalled,
		"createdAt":  asInt(r["created_at"]),
	}
	if invite {
		out["type"] = "text" // old clients render the plain, non-interactive fallback
		if !hide && viewer != nil && !asBool(viewer["is_ai"]) && chatInRoom(asInt(viewer["id"]), asStr(r["room"])) {
			out["eatInviteId"] = asInt(r["id"])
		} else {
			out["content"] = ""
		}
	}
	if sid := asStr(r["ai_stream_id"]); sid != "" && viewer != nil && chatInRoom(asInt(viewer["id"]), asStr(r["room"])) {
		out["streamId"] = sid
		if !recalled && includeSummary {
			var v aiPublicThinking
			if raw := asStr(r["ai_thinking"]); raw != "" && json.Unmarshal([]byte(raw), &v) == nil && v.Text != "" {
				out["thinking"] = &v
			}
		}
	}
	if isSender && asStr(r["send_key"]) != "" {
		out["clientMessageId"] = asStr(r["send_key"])
	}
	if asStr(r["type"]) == "redpacket" {
		out["redpacketId"] = asInt(r["content"])
	}
	return out
}

func chatGetMsg(msgID int64) map[string]any {
	return queryMap(`SELECT m.*, COALESCE(NULLIF(u.nickname,''), u.username, '已注销用户') AS from_name,
		COALESCE(u.avatar,'') AS from_avatar, COALESCE(e.exp, 0) AS from_exp FROM messages m
		LEFT JOIN users u ON u.id = m.from_id
		LEFT JOIN user_exp e ON e.user_id = m.from_id WHERE m.id = ?`, msgID)
}

// chatInsertChat 插入一条聊天消息并返回广播 payload。
func chatInsertChat(a *App, fromID int64, msgType, content string, file map[string]any,
	toID *int64, mentions string, createdAt int64) map[string]any {
	return chatInsertWithKey(a, fromID, msgType, content, file, toID, mentions, createdAt, "")
}

func chatInsertWithKey(a *App, fromID int64, msgType, content string, file map[string]any,
	toID *int64, mentions string, createdAt int64, key string) map[string]any {

	return chatInsertMeta(a, fromID, msgType, content, file, toID, mentions, createdAt, key, "", nil)
}
func chatInsertMeta(a *App, fromID int64, msgType, content string, file map[string]any, toID *int64, mentions string, createdAt int64, key, sid string, thinking *aiPublicThinking) map[string]any {
	var summaryJSON string
	if thinking != nil && thinking.Text != "" {
		summaryJSON = aiJSONString(thinking)
	}
	me := queryMap("SELECT * FROM users WHERE id = ?", fromID)
	room := "group"
	if toID != nil {
		room = chatPMRoom(fromID, *toID)
	}
	ts := createdAt
	if ts == 0 {
		ts = nowMs()
	}
	installID, clientMsgID := "", ""
	if a.cfg.LANMode {
		installID = a.cfg.InstallID
		if installID == "" {
			installID = "local"
		}
		clientMsgID = randomHex(16)
	}
	synced := int64(1)
	if installID != "" {
		synced = 0
	}

	var fileURL, fileName, fileSize any
	if file != nil {
		if v := chatFileGet(file, "url"); v != nil {
			fileURL = asStr(v)
		}
		if v := chatFileGet(file, "name"); v != nil {
			fileName = asStr(v)
		}
		if v := chatFileGet(file, "size"); v != nil {
			fileSize = asInt(v)
		}
	}
	var toArg any
	if toID != nil {
		toArg = *toID
	}
	result, err := db.Exec(`INSERT INTO messages (room, from_id, to_id, type, content, file_path, file_name, file_size,
        mentions, created_at, install_id, client_msg_id, synced,send_key,ai_stream_id,ai_thinking) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
        ON CONFLICT(from_id,send_key) WHERE send_key<>'' DO NOTHING`,
		room, fromID, toArg, msgType, content, fileURL, fileName, fileSize, mentions, ts, installID, clientMsgID, synced, key, sid, summaryJSON)
	if err != nil {
		return nil
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return nil
	}
	mid, _ := result.LastInsertId()
	var toVal any
	if toID != nil {
		toVal = *toID
	}
	thumb := chatFileGet(file, "thumb")
	if thumb == nil || asStr(thumb) == "" {
		thumb = chatThumbURL(a, asStr(chatFileGet(file, "url")))
	}
	fromAvatar := ""
	if me != nil {
		fromAvatar = asStr(me["avatar"])
	}
	payload := map[string]any{
		"type":       "chat",
		"id":         mid,
		"room":       room,
		"fromId":     fromID,
		"fromName":   displayNameOf(me),
		"fromAvatar": fromAvatar,
		"fromLevel":  levelOf(expOf(fromID)),
		"toId":       toVal,
		"msgType":    msgType,
		"content":    content,
		"mentions":   chatParseMentions(mentions),
		"filePath":   fileURL,
		"fileThumb":  thumb,
		"fileName":   fileName,
		"fileSize":   fileSize,
		"createdAt":  ts,
	}
	if sid != "" {
		payload["streamId"] = sid
	}
	if summaryJSON != "" {
		payload["thinking"] = thinking
	}
	if key != "" {
		payload["clientMessageId"] = key
	}
	return payload
}

func chatBroadcastChat(a *App, payload map[string]any) {
	if asStr(payload["room"]) == "group" {
		a.hub.broadcastAll(payload, "")
		return
	}
	a.hub.sendUser(asInt(payload["fromId"]), payload)
	if payload["toId"] != nil {
		a.hub.sendUser(asInt(payload["toId"]), payload)
	}
}

// ---------- 会话 ----------
func chatIssueSession(a *App, w http.ResponseWriter, r *http.Request, userID int64, deviceID string) string {
	token := randomHex(32)
	did := deviceID
	if len(did) > 64 {
		did = did[:64]
	}
	if did == "" {
		did = randomHex(16)
	}
	t := nowMs()
	ip := clientIP(r)
	ua := truncateRunes(r.UserAgent(), 200)
	execSQL("INSERT INTO sessions (token, user_id, device_id, ua, ip, created_at, last_seen) VALUES (?,?,?,?,?,?,?)",
		token, userID, did, ua, ip, t, t)
	execUpdate("UPDATE users SET last_ip = ? WHERE id = ?", ip, userID)
	http.SetCookie(w, &http.Cookie{
		Name: "token", Value: token, Path: "/", MaxAge: 30 * 86400,
		HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
	return token
}

// ---------- 邀请码 ----------
func chatInviteConfig() map[string]any {
	out := map[string]any{"required": true}
	raw := getSetting("invite_config")
	if raw == "" {
		return out
	}
	var cfg map[string]any
	if json.Unmarshal([]byte(raw), &cfg) == nil {
		for k, v := range cfg {
			out[k] = v
		}
	}
	return out
}

func chatInviteAvailable() int64 {
	m := queryMap("SELECT COUNT(*) AS c FROM invite_codes WHERE active=1 AND (max_uses=0 OR used_count < max_uses)")
	if m == nil {
		return 0
	}
	return asInt(m["c"])
}

func chatConsumeInvite(raw string) (int64, string) {
	code := strings.ToUpper(strings.TrimSpace(raw))
	if code == "" {
		return 0, "请填写邀请码"
	}
	row := queryMap("SELECT * FROM invite_codes WHERE code = ?", code)
	if row == nil {
		return 0, "邀请码无效"
	}
	if !asBool(row["active"]) {
		return 0, "该邀请码已被停用"
	}
	maxUses := asInt(row["max_uses"])
	if maxUses > 0 && asInt(row["used_count"]) >= maxUses {
		return 0, "该邀请码使用次数已达上限"
	}
	n := execUpdate("UPDATE invite_codes SET used_count = used_count + 1 WHERE id=? AND active=1 AND (max_uses=0 OR used_count < max_uses)", asInt(row["id"]))
	if n == 0 {
		return 0, "该邀请码已失效"
	}
	return asInt(row["id"]), ""
}

// ---------- 文件名解码 ----------
func chatDecodeUploadName(name string) string {
	if name == "" {
		return name
	}
	dec := &mime.WordDecoder{}
	if out, err := dec.DecodeHeader(name); err == nil {
		name = out
	}
	// 还原被 latin-1 误编码的 UTF-8。
	rs := []rune(name)
	allLatin := true
	buf := make([]byte, 0, len(rs))
	for _, c := range rs {
		if c > 0xFF {
			allLatin = false
			break
		}
		buf = append(buf, byte(c))
	}
	if allLatin && utf8.Valid(buf) {
		return string(buf)
	}
	return name
}

func chatSniffMedia(data []byte) (string, string) {
	has := func(prefix string) bool { return strings.HasPrefix(string(data), prefix) }
	switch {
	case has("\x89PNG\r\n\x1a\n"):
		return "image", ".png"
	case has("\xff\xd8\xff"):
		return "image", ".jpg"
	case has("GIF87a"), has("GIF89a"):
		return "image", ".gif"
	case has("BM"):
		return "image", ".bmp"
	case has("RIFF") && len(data) >= 12 && string(data[8:12]) == "WEBP":
		return "image", ".webp"
	case len(data) >= 8 && string(data[4:8]) == "ftyp":
		return "video", ".mp4"
	case has("\x1a\x45\xdf\xa3"):
		return "video", ".webm"
	}
	return "", ""
}

// ---------- 贴纸 ----------
func chatStickerOut(s map[string]any) map[string]any {
	return map[string]any{
		"id": asInt(s["id"]), "url": asStr(s["file_path"]), "name": asStr(s["file_name"]),
		"size": asInt(s["file_size"]), "sendCount": asInt(s["send_count"]),
		"uploaderId": asInt(s["uploader_id"]), "createdAt": asInt(s["created_at"]),
	}
}

// ---------- 群文件 ----------
func chatGroupFileShape(row map[string]any, viewer User) map[string]any {
	canDelete := asInt(row["uploader_id"]) == asInt(viewer["id"]) || asBool(viewer["is_admin"])
	return map[string]any{
		"id":             asInt(row["id"]),
		"name":           asStr(row["name"]),
		"size":           asInt(row["size"]),
		"downloads":      asInt(row["downloads"]),
		"createdAt":      asInt(row["created_at"]),
		"uploaderId":     asInt(row["uploader_id"]),
		"uploaderName":   asStr(row["from_name"]),
		"uploaderAvatar": asStr(row["from_avatar"]),
		"canDelete":      canDelete,
		"url":            "/api/chat/group-files/download/" + asStr(row["share_key"]),
	}
}

func chatGroupUploadRoot(a *App) string {
	return filepath.Join(a.cfg.UploadDir, "group-uploads")
}

func chatGroupFileRoot(a *App) string {
	return filepath.Join(a.cfg.UploadDir, "groupfiles")
}

func chatSafeName(raw string) string {
	name := ""
	if t := strings.TrimSpace(raw); t != "" {
		name = path.Base(t)
	}
	name = chatBadNameRe.ReplaceAllString(name, "_")
	name = strings.Trim(name, " .")
	if name == "" {
		name = "未命名文件"
	}
	return truncateRunes(name, chatMaxNameLen)
}

type chatUploadMeta struct {
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	UserID    int64  `json:"user_id"`
	CreatedAt int64  `json:"created_at"`
}

func chatLoadMeta(a *App, uploadID string) *chatUploadMeta {
	if !chatUploadIDRe.MatchString(uploadID) {
		return nil
	}
	raw, err := os.ReadFile(filepath.Join(chatGroupUploadRoot(a), uploadID, "meta.json"))
	if err != nil {
		return nil
	}
	var meta chatUploadMeta
	if json.Unmarshal(raw, &meta) != nil {
		return nil
	}
	return &meta
}

func chatCleanupStale(a *App) {
	root := chatGroupUploadRoot(a)
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	deadline := nowS() - chatGroupTTL
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if info.ModTime().Unix() < deadline {
			_ = os.RemoveAll(filepath.Join(root, e.Name()))
		}
	}
}

// ---------- 路由注册 ----------
func registerChatRoutes(a *App) {
	registerConversationRoutes(a)
	// 邀请码信息
	a.mux.HandleFunc("GET /api/invite-info", func(w http.ResponseWriter, r *http.Request) {
		chatOKJSON(w, map[string]any{
			"required":  chatBool(chatInviteConfig()["required"]),
			"available": chatInviteAvailable(),
		})
	})

	// 注册
	a.mux.HandleFunc("POST /api/register", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = readJSON(r, &body)
		username := strings.TrimSpace(asStr(body["username"]))
		password := asStr(body["password"])
		nickname := truncateRunes(strings.TrimSpace(asStr(body["nickname"])), 20)
		if nickname == "" {
			nickname = username
		}
		email := truncateRunes(strings.TrimSpace(asStr(body["email"])), 120)
		deviceID := asStr(body["deviceId"])
		invite := asStr(body["inviteCode"])
		if !usernameRe.MatchString(username) {
			chatErr(w, "用户名需 2-20 位（中文/字母/数字/下划线）", 400)
			return
		}
		if len([]rune(password)) < 6 {
			chatErr(w, "密码至少 6 位", 400)
			return
		}
		if queryMap("SELECT id FROM users WHERE username = ?", username) != nil {
			chatErr(w, "用户名已被占用", 409)
			return
		}
		if chatBool(chatInviteConfig()["required"]) {
			if _, msg := chatConsumeInvite(invite); msg != "" {
				chatErr(w, msg, 400)
				return
			}
		}
		uid := execSQL("INSERT INTO users (username, password_hash, nickname, email, created_at, reg_ip) VALUES (?,?,?,?,?,?)",
			username, hashPassword(password), nickname, email, nowMs(), clientIP(r))
		if uid == 0 {
			chatErr(w, "注册失败", 500)
			return
		}
		chatIssueSession(a, w, r, uid, deviceID)
		grantExpQuiet(uid, "daily_login", bjDay(), "每日首登")
		chatOKJSON(w, map[string]any{"user": userPublic(a.loadUser(uid))})
	})

	// 登录
	a.mux.HandleFunc("POST /api/login", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = readJSON(r, &body)
		username := strings.TrimSpace(asStr(body["username"]))
		password := asStr(body["password"])
		u := queryMap("SELECT * FROM users WHERE username = ?", username)
		if u == nil || !verifyPassword(password, asStr(u["password_hash"])) {
			chatErr(w, "用户名或密码错误", 401)
			return
		}
		if !asBool(u["is_active"]) {
			chatErr(w, "账号已被封禁", 403)
			return
		}
		if needsRehash(asStr(u["password_hash"])) {
			execUpdate("UPDATE users SET password_hash = ? WHERE id = ?", hashPassword(password), asInt(u["id"]))
		}
		execUpdate("UPDATE users SET last_login_at = ? WHERE id = ?", nowMs(), asInt(u["id"]))
		chatIssueSession(a, w, r, asInt(u["id"]), asStr(body["deviceId"]))
		grantExpQuiet(asInt(u["id"]), "daily_login", bjDay(), "每日首登")
		chatOKJSON(w, map[string]any{"user": userPublic(a.loadUser(asInt(u["id"])))})
	})

	// 退出
	a.mux.HandleFunc("POST /api/logout", func(w http.ResponseWriter, r *http.Request) {
		token := ""
		if c, err := r.Cookie("token"); err == nil {
			token = c.Value
		}
		if token == "" {
			token = r.Header.Get("x-token")
		}
		if token != "" {
			execUpdate("DELETE FROM sessions WHERE token = ?", token)
		}
		http.SetCookie(w, &http.Cookie{Name: "token", Value: "", Path: "/", MaxAge: -1, HttpOnly: true})
		chatOKJSON(w, nil)
	})

	// 当前用户
	a.mux.HandleFunc("GET /api/me", func(w http.ResponseWriter, r *http.Request) {
		u := a.resolveUser(r)
		var up any
		if u != nil {
			up = userPublic(u)
		}
		chatOKJSON(w, map[string]any{"user": up})
	})

	// 用 JWT 换会话 cookie 并跳转
	a.mux.HandleFunc("GET /api/autologin", func(w http.ResponseWriter, r *http.Request) {
		jwt := r.URL.Query().Get("jwt")
		redirect := r.URL.Query().Get("redirect")
		if redirect == "" {
			redirect = "/"
		}
		p := decodeAccessToken(jwt)
		if p == nil {
			chatErr(w, "无效的令牌", 401)
			return
		}
		uid, err := strconv.ParseInt(p.Sub, 10, 64)
		if err != nil {
			chatErr(w, "无效的令牌", 401)
			return
		}
		u := a.loadUser(uid)
		if u == nil || !asBool(u["is_active"]) {
			chatErr(w, "用户不存在或已禁用", 401)
			return
		}
		chatIssueSession(a, w, r, uid, "webview")
		http.Redirect(w, r, redirect, http.StatusTemporaryRedirect)
	})

	// 个人资料
	a.mux.HandleFunc("POST /api/profile", func(w http.ResponseWriter, r *http.Request) {
		u := a.resolveUser(r)
		if u == nil {
			chatErr(w, "请先登录", 401)
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		if v, ok := body["nickname"]; ok && v != nil {
			nick := truncateRunes(strings.TrimSpace(asStr(v)), 20)
			if nick == "" {
				chatErr(w, "昵称不能为空", 400)
				return
			}
			execUpdate("UPDATE users SET nickname = ? WHERE id = ?", nick, asInt(u["id"]))
			a.hub.broadcastOnline()
			chatOKJSON(w, map[string]any{"nickname": nick})
			return
		}
		if op, ok := body["oldPassword"]; ok && op != nil {
			if np, ok2 := body["newPassword"]; ok2 && np != nil {
				if !verifyPassword(asStr(op), asStr(u["password_hash"])) {
					chatErr(w, "原密码错误", 400)
					return
				}
				if len([]rune(asStr(np))) < 6 {
					chatErr(w, "新密码至少 6 位", 400)
					return
				}
				// 改密码 → token_version +1：所有旧 JWT 立即失效，再清会话踢下线
				execUpdate("UPDATE users SET password_hash = ?, token_version = COALESCE(token_version, 0) + 1 WHERE id = ?",
					hashPassword(asStr(np)), asInt(u["id"]))
				execUpdate("DELETE FROM sessions WHERE user_id = ?", asInt(u["id"]))
				chatOKJSON(w, map[string]any{"msg": "密码已修改，请重新登录"})
				return
			}
		}
		chatErr(w, "缺少参数", 400)
	})

	// 头像
	a.mux.HandleFunc("POST /api/profile/avatar", func(w http.ResponseWriter, r *http.Request) {
		u := a.resolveUser(r)
		if u == nil {
			chatErr(w, "请先登录", 401)
			return
		}
		f, fh, err := r.FormFile("file")
		if err != nil {
			chatErr(w, "请上传头像文件", 400)
			return
		}
		defer f.Close()
		ext := strings.ToLower(path.Ext(fh.Filename))
		ct := fh.Header.Get("Content-Type")
		if !strings.HasPrefix(ct, "image/") || !chatAvatarExt[ext] {
			chatErr(w, "头像仅支持 png/jpg/gif/webp/bmp，且不超过 2MB", 400)
			return
		}
		data, _ := io.ReadAll(io.LimitReader(f, chatMaxAvatar+1))
		if len(data) > chatMaxAvatar {
			chatErr(w, "头像需 2MB 以内", 400)
			return
		}
		name := fmt.Sprintf("%d-%s%s", nowMs(), randomHex(6), ext)
		if err := os.WriteFile(filepath.Join(a.cfg.UploadDir, "avatars", name), data, 0o644); err != nil {
			chatErr(w, "保存头像失败", 500)
			return
		}
		url := "/uploads/avatars/" + name
		prev := asStr(u["avatar"])
		execUpdate("UPDATE users SET avatar = ? WHERE id = ?", url, asInt(u["id"]))
		if strings.HasPrefix(prev, "/uploads/avatars/") {
			_ = os.Remove(filepath.Join(a.cfg.UploadDir, strings.TrimPrefix(prev, "/uploads/")))
		}
		chatOKJSON(w, map[string]any{"avatar": url})
	})

	// 在线快照
	a.mux.HandleFunc("GET /api/online", func(w http.ResponseWriter, r *http.Request) {
		snap := a.hub.onlineSnapshot()
		snap["ok"] = true
		okJSON(w, snap)
	})

	// 用户列表
	a.mux.HandleFunc("GET /api/users", func(w http.ResponseWriter, r *http.Request) {
		u := a.resolveUser(r)
		if u == nil {
			chatErr(w, "请先登录", 401)
			return
		}
		snap := a.hub.onlineSnapshot()
		onlineMap := map[int64]map[string]any{}
		if list, ok := snap["users"].([]map[string]any); ok {
			for _, x := range list {
				onlineMap[asInt(x["id"])] = x
			}
		}
		rows := queryMaps(`SELECT u.id, u.username, u.nickname, u.avatar, u.title, u.title_color, u.last_login_at, u.is_ai,
			(SELECT MAX(o.last_seen) FROM online o WHERE o.user_id = u.id) AS online_seen,
			(SELECT MAX(s.last_seen) FROM sessions s WHERE s.user_id = u.id) AS session_seen,
			(SELECT MAX(m.created_at) FROM messages m WHERE m.from_id = u.id) AS msg_seen,
			COALESCE(e.exp, 0) AS exp
			FROM users u LEFT JOIN user_exp e ON e.user_id = u.id
			WHERE u.is_active=1 AND u.is_admin=0 ORDER BY u.id DESC`)
		out := []map[string]any{}
		for _, row := range rows {
			uid := asInt(row["id"])
			if a.cfg.LANMode {
				if _, online := onlineMap[uid]; !online || asBool(row["is_ai"]) {
					continue
				}
			}
			loginSeen := asInt(row["last_login_at"])
			if loginSeen > 0 && loginSeen < 1_000_000_000_000 {
				loginSeen *= 1000
			}
			lastSeen := chatMaxInt64(loginSeen, asInt(row["online_seen"]), asInt(row["session_seen"]), asInt(row["msg_seen"]))
			info := onlineMap[uid]
			activity := ""
			devices := []any{}
			if info != nil {
				activity = asStr(info["activity"])
				if d, ok := info["devices"].([]any); ok {
					devices = d
				}
			}
			exp := asInt(row["exp"])
			out = append(out, map[string]any{
				"id": asInt(row["id"]), "username": asStr(row["username"]), "nickname": asStr(row["nickname"]),
				"avatar": asStr(row["avatar"]), "displayName": displayNameOf(row),
				"title": asStr(row["title"]), "titleColor": asStr(row["title_color"]),
				"level": levelOf(exp), "exp": exp, "online": info != nil, "lastSeen": lastSeen,
				"activity": activity, "devices": devices, "isAi": asBool(row["is_ai"]),
			})
		}
		chatOKJSON(w, map[string]any{"users": out})
	})

	// 历史消息
	a.mux.HandleFunc("GET /api/history", func(w http.ResponseWriter, r *http.Request) {
		u := a.resolveUser(r)
		if u == nil {
			chatErr(w, "请先登录", 401)
			return
		}
		room := r.URL.Query().Get("room")
		if room == "" {
			room = "group"
		}
		limit := parseIntSafe(r.URL.Query().Get("limit"))
		if r.URL.Query().Get("limit") == "" {
			limit = 500
		}
		if limit < 1 {
			limit = 1
		}
		if limit > 500 {
			limit = 500
		}
		if chatHistoryWindow(a, w, r, u, room, limit) {
			return
		}
		before := parseIntSafe(r.URL.Query().Get("before"))
		beforeTS := parseIntSafe(r.URL.Query().Get("before_ts"))

		base := `SELECT m.*, COALESCE(NULLIF(w.nickname,''), w.username, '已注销用户') AS from_name,
			COALESCE(w.avatar,'') AS from_avatar, COALESCE(e.exp, 0) AS from_exp
			FROM messages m LEFT JOIN users w ON w.id = m.from_id
			LEFT JOIN user_exp e ON e.user_id = m.from_id `
		// 按真实发送时间排序：离线补传的消息入库晚、id 大，但发送时间可能更早。
		// 分页游标用 (created_at, id) 组合，老客户端只传 before=id 时仍按 id 兜底。
		const order = " ORDER BY m.created_at DESC, m.id DESC LIMIT ?"
		cursor := func(cond string, args []any) (string, []any) {
			if beforeTS != 0 {
				if before == 0 {
					before = 9223372036854775807
				}
				cond += " AND (m.created_at < ? OR (m.created_at = ? AND m.id < ?))"
				args = append(args, beforeTS, beforeTS, before)
			} else if before != 0 {
				cond += " AND m.id < ?"
				args = append(args, before)
			}
			return cond, args
		}
		var rows []map[string]any
		if room == "group" {
			cond, args := cursor("WHERE m.room='group'", []any{})
			rows = queryMaps(base+cond+order, append(args, limit)...)
		} else {
			m := chatPMRe.FindStringSubmatch(room)
			if m == nil {
				chatErr(w, "房间参数错误", 400)
				return
			}
			pa, _ := strconv.ParseInt(m[1], 10, 64)
			pb, _ := strconv.ParseInt(m[2], 10, 64)
			uid := asInt(u["id"])
			if uid != pa && uid != pb {
				chatErr(w, "无权查看该会话", 403)
				return
			}
			cond, args := cursor("WHERE m.room=?", []any{room})
			rows = queryMaps(base+cond+order, append(args, limit)...)
		}
		msgs := make([]map[string]any, 0, len(rows))
		for i := len(rows) - 1; i >= 0; i-- {
			msgs = append(msgs, chatShapeMsg(a, rows[i], u))
		}
		chatOKJSON(w, map[string]any{"messages": msgs, "hasMore": int64(len(rows)) == limit})
	})

	// 未读
	a.mux.HandleFunc("GET /api/unread", func(w http.ResponseWriter, r *http.Request) {
		u := a.resolveUser(r)
		if u == nil {
			chatErr(w, "请先登录", 401)
			return
		}
		uid := asInt(u["id"])
		chatOKJSON(w, map[string]any{"unread": chatUnreadFor(uid), "mentionGroup": chatMentionFor(uid)})
	})

	// 标记已读
	a.mux.HandleFunc("POST /api/read", func(w http.ResponseWriter, r *http.Request) {
		u := a.resolveUser(r)
		if u == nil {
			chatErr(w, "请先登录", 401)
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		room := asStr(body["room"])
		if !chatInRoom(asInt(u["id"]), room) {
			chatErr(w, "无权查看该会话", 403)
			return
		}
		var target map[string]any
		if id, ok := body["lastVisibleMessageId"]; ok {
			target = queryMap("SELECT id,created_at FROM messages WHERE room=? AND id=?", room, asInt(id))
			if target == nil {
				chatErr(w, "消息不属于该会话", 400)
				return
			}
		} else {
			target = queryMap("SELECT id,created_at FROM messages WHERE room=? ORDER BY created_at DESC,id DESC LIMIT 1", room)
		}
		_, err := db.Exec(`INSERT INTO read_state (user_id,room,last_read_id,last_read_at,updated_at) VALUES(?,?,?,?,?)
            ON CONFLICT(user_id,room) DO UPDATE SET last_read_id=excluded.last_read_id,
            last_read_at=excluded.last_read_at,updated_at=excluded.updated_at
            WHERE (excluded.last_read_at,excluded.last_read_id)>(read_state.last_read_at,read_state.last_read_id)`,
			u["id"], room, asInt(target["id"]), asInt(target["created_at"]), nowMs())
		if err != nil {
			chatErr(w, "保存已读位置失败", 500)
			return
		}
		stored := queryMap("SELECT last_read_id,last_read_at FROM read_state WHERE user_id=? AND room=?", u["id"], room)
		maxID, maxTS := asInt(stored["last_read_id"]), asInt(stored["last_read_at"])
		a.hub.broadcastRead(u, room, maxID, maxTS)
		uid := asInt(u["id"])
		chatOKJSON(w, map[string]any{"lastReadId": maxID, "lastReadAt": maxTS, "unread": chatUnreadFor(uid), "mentionGroup": chatMentionFor(uid)})
	})

	// 已读状态
	a.mux.HandleFunc("GET /api/read-state", func(w http.ResponseWriter, r *http.Request) {
		u := a.resolveUser(r)
		if u == nil {
			chatErr(w, "请先登录", 401)
			return
		}
		room := r.URL.Query().Get("room")
		if !chatInRoom(asInt(u["id"]), room) {
			chatErr(w, "无权查看该会话", 403)
			return
		}
		rows := queryMaps(`SELECT r.user_id, r.last_read_id, r.last_read_at, r.updated_at,
			COALESCE(NULLIF(w.nickname,''), w.username) AS username
			FROM read_state r JOIN users w ON w.id = r.user_id WHERE r.room = ?`, room)
		states := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			states = append(states, map[string]any{
				"userId": asInt(row["user_id"]), "username": asStr(row["username"]),
				"lastReadId": asInt(row["last_read_id"]), "lastReadAt": asInt(row["last_read_at"]),
				"updatedAt": asInt(row["updated_at"]),
			})
		}
		chatOKJSON(w, map[string]any{"states": states})
	})

	// 搜索
	a.mux.HandleFunc("GET /api/search", func(w http.ResponseWriter, r *http.Request) {
		u := a.resolveUser(r)
		if u == nil {
			chatErr(w, "请先登录", 401)
			return
		}
		q := r.URL.Query().Get("q")
		typ := r.URL.Query().Get("type")
		sender := r.URL.Query().Get("sender")
		room := r.URL.Query().Get("room")
		frm := parseIntSafe(r.URL.Query().Get("frm"))
		if r.URL.Query().Get("frm") == "" {
			frm = parseIntSafe(r.URL.Query().Get("from"))
		}
		to := parseIntSafe(r.URL.Query().Get("to"))
		limit := parseIntSafe(r.URL.Query().Get("limit"))
		if r.URL.Query().Get("limit") == "" {
			limit = 50
		}
		if limit > 200 {
			limit = 200
		}
		offset := max(int64(0), parseIntSafe(r.URL.Query().Get("offset")))
		if frm > 0 && to > 0 && frm > to {
			chatErr(w, "开始日期不能晚于结束日期", 400)
			return
		}
		snapshot := asInt(queryMap("SELECT COALESCE(MAX(id),0) AS mid FROM messages")["mid"])
		if raw := r.URL.Query().Get("snapshot"); raw != "" {
			snapshot = min(snapshot, max(int64(0), parseIntSafe(raw)))
		}

		if room != "" && !chatInRoom(asInt(u["id"]), room) {
			chatErr(w, "无权查看该会话", 403)
			return
		}
		limit = max(int64(1), limit)
		where := []string{"m.recalled=0", "m.id<=?"}
		params := []any{snapshot}
		uid := asInt(u["id"])
		if room == "group" {
			where = append(where, "m.room='group'")
		} else if chatPMRe.MatchString(room) {
			where = append(where, "m.room=?")
			params = append(params, room)
		} else {
			where = append(where, "(m.room='group' OR m.from_id=? OR m.to_id=?)")
			params = append(params, uid, uid)
		}
		if typ == "media" {
			// 兼容旧消息中以 file 存储的视频；新格式仍直接按 image / video 分类。
			where = append(where, "(m.type IN ('image','video') OR (m.type='file' AND (LOWER(m.file_name) LIKE '%.mp4' OR LOWER(m.file_name) LIKE '%.webm' OR LOWER(m.file_name) LIKE '%.ogv' OR LOWER(m.file_name) LIKE '%.ogg' OR LOWER(m.file_name) LIKE '%.m4v' OR LOWER(m.file_name) LIKE '%.mov')))")
		} else if typ == "text" {
			where = append(where, "m.type IN ('text','eat_invite')")
		} else if typ == "file" || typ == "image" || typ == "video" || typ == "redpacket" || typ == "sticker" {
			where = append(where, "m.type=?")
			params = append(params, typ)
		}
		if q != "" {
			like := "%" + q + "%"
			switch typ {
			case "file":
				where = append(where, "m.file_name LIKE ?")
				params = append(params, like)
			case "image", "video", "media":
				// 媒体类型不按内容过滤
			case "text":
				where = append(where, "m.content LIKE ?")
				params = append(params, like)
			default:
				where = append(where, "(m.content LIKE ? OR m.file_name LIKE ?)")
				params = append(params, like, like)
			}
		}
		if senderID := parseIntSafe(r.URL.Query().Get("sender_id")); senderID > 0 {
			where = append(where, "m.from_id=?")
			params = append(params, senderID)
		} else if sender != "" {
			like := "%" + sender + "%"
			where = append(where, "(w.nickname LIKE ? OR w.username LIKE ?)")
			params = append(params, like, like)
		}
		if frm != 0 {
			where = append(where, "m.created_at >= ?")
			params = append(params, frm)
		}
		if to != 0 {
			where = append(where, "m.created_at <= ?")
			params = append(params, to)
		}
		sql := `SELECT m.*, COALESCE(NULLIF(w.nickname,''), w.username, '已注销用户') AS from_name,
			COALESCE(w.avatar,'') AS from_avatar, COALESCE(e.exp, 0) AS from_exp
			FROM messages m LEFT JOIN users w ON w.id = m.from_id
			LEFT JOIN user_exp e ON e.user_id = m.from_id WHERE ` + strings.Join(where, " AND ") +
			" ORDER BY m.created_at DESC,m.id DESC LIMIT ? OFFSET ?"
		params = append(params, limit+1, offset)
		rows := queryMaps(sql, params...)
		hasMore := int64(len(rows)) > limit
		if hasMore {
			rows = rows[:limit]
		}
		msgs := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			msgs = append(msgs, chatShapeMsgView(a, row, u, false))
		}
		chatOKJSON(w, map[string]any{
			"messages": msgs, "count": len(rows),
			"hasMore": hasMore, "nextOffset": offset + int64(len(rows)), "snapshot": snapshot,
		})
	})

	// 普通文件上传
	a.mux.HandleFunc("POST /api/upload", func(w http.ResponseWriter, r *http.Request) {
		u := a.resolveUser(r)
		if u == nil {
			chatErr(w, "请先登录", 401)
			return
		}
		f, fh, err := r.FormFile("file")
		if err != nil {
			chatErr(w, "请上传文件", 400)
			return
		}
		defer f.Close()
		rawName := chatDecodeUploadName(fh.Filename)
		ext := strings.ToLower(path.Ext(rawName))
		mt := strings.ToLower(fh.Header.Get("Content-Type"))
		isImg := strings.HasPrefix(mt, "image/") || chatImgExt[ext]
		isVid := !isImg && (strings.HasPrefix(mt, "video/") || chatVidExt[ext])

		tmp, err := os.CreateTemp(a.cfg.UploadDir, ".upload-")
		if err != nil {
			chatErr(w, "保存失败", 500)
			return
		}
		tmpPath := tmp.Name()
		hasher := sha256.New()
		buf := make([]byte, 1<<20)
		head := make([]byte, 0, 32)
		var size int64
		failed := false
		for {
			n, rerr := f.Read(buf)
			if n > 0 {
				size += int64(n)
				if size > chatMaxUpload {
					failed = true
					break
				}
				if len(head) < 32 {
					need := 32 - len(head)
					if n < need {
						head = append(head, buf[:n]...)
					} else {
						head = append(head, buf[:need]...)
					}
				}
				_, _ = hasher.Write(buf[:n])
				_, _ = tmp.Write(buf[:n])
			}
			if rerr == io.EOF {
				break
			}
			if rerr != nil {
				failed = true
				break
			}
		}
		_ = tmp.Close()
		if failed {
			_ = os.Remove(tmpPath)
			if size > chatMaxUpload {
				chatErr(w, "文件超过 50MB 限制", 413)
			} else {
				chatErr(w, "读取文件失败", 500)
			}
			return
		}
		if !isImg && !isVid {
			kind, sniffExt := chatSniffMedia(head)
			if kind == "image" {
				isImg = true
				if ext == "" {
					ext = sniffExt
				}
			} else if kind == "video" {
				isVid = true
				if ext == "" {
					ext = sniffExt
				}
			}
		}
		sub := "files"
		if isImg {
			sub = "images"
		} else if isVid {
			sub = "videos"
		}
		digest := hex.EncodeToString(hasher.Sum(nil))
		nameExt := ext
		if len(nameExt) > 12 {
			nameExt = nameExt[:12]
		}
		name := digest[:32] + nameExt
		dst := filepath.Join(a.cfg.UploadDir, sub, name)
		dedup := fileExists(dst)
		if dedup {
			_ = os.Remove(tmpPath)
		} else if err := os.Rename(tmpPath, dst); err != nil {
			_ = os.Remove(tmpPath)
			chatErr(w, "保存失败", 500)
			return
		}

		ref := rawName
		if ref == "" {
			ref = name
		}
		grantExpQuiet(asInt(u["id"]), "upload", truncateRunes(ref, 80), "发送文件")

		displayName := rawName
		if displayName == "" {
			displayName = name
		}
		// 只给图片生成气泡预览用的小图；原图保持原样，点开看的还是原文件。视频暂不生成。
		var thumbURL any
		if isImg {
			if t := thumbGenerate(a, dst, digest); t != "" {
				thumbURL = t
				chatThumbLookupCache.Store("/uploads/"+sub+"/"+name, t)
			}
		}
		chatOKJSON(w, map[string]any{
			"url": "/uploads/" + sub + "/" + name, "thumbUrl": thumbURL, "name": displayName,
			"size": size, "isImage": isImg, "isVideo": isVid, "dedup": dedup,
		})
	})

	// 表情包列表
	a.mux.HandleFunc("GET /api/stickers", func(w http.ResponseWriter, r *http.Request) {
		u := a.resolveUser(r)
		if u == nil {
			chatErr(w, "请先登录", 401)
			return
		}
		sortBy := r.URL.Query().Get("sort")
		if sortBy == "" {
			sortBy = "hot"
		}
		limit := parseIntSafe(r.URL.Query().Get("limit"))
		if r.URL.Query().Get("limit") == "" {
			limit = 120
		}
		if limit > 300 {
			limit = 300
		}
		offset := parseIntSafe(r.URL.Query().Get("offset"))
		if offset < 0 {
			offset = 0
		}
		order := "send_count DESC, id DESC"
		if sortBy == "time" {
			order = "id DESC"
		}
		rows := queryMaps("SELECT * FROM stickers WHERE active=1 ORDER BY "+order+" LIMIT ? OFFSET ?", limit, offset)
		total := int64(0)
		if m := queryMap("SELECT COUNT(*) AS c FROM stickers WHERE active=1"); m != nil {
			total = asInt(m["c"])
		}
		stickers := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			stickers = append(stickers, chatStickerOut(row))
		}
		chatOKJSON(w, map[string]any{
			"sort": sortBy, "stickers": stickers, "total": total, "isAdmin": asBool(u["is_admin"]),
		})
	})

	// 上传表情包
	a.mux.HandleFunc("POST /api/stickers", func(w http.ResponseWriter, r *http.Request) {
		u := a.resolveUser(r)
		if u == nil {
			chatErr(w, "请先登录", 401)
			return
		}
		f, fh, err := r.FormFile("file")
		if err != nil {
			chatErr(w, "请上传表情文件", 400)
			return
		}
		defer f.Close()
		ext := strings.ToLower(path.Ext(fh.Filename))
		ct := fh.Header.Get("Content-Type")
		if !strings.HasPrefix(ct, "image/") || !chatStickerExt[ext] {
			chatErr(w, "仅支持 png/jpg/gif/webp/bmp，且不超过 2MB", 400)
			return
		}
		data, _ := io.ReadAll(io.LimitReader(f, chatMaxSticker+1))
		if len(data) > chatMaxSticker {
			chatErr(w, "表情包需 2MB 以内", 413)
			return
		}
		sum := sha256.Sum256(data)
		h := hex.EncodeToString(sum[:])
		exist := queryMap("SELECT * FROM stickers WHERE hash = ?", h)
		if exist != nil {
			if !asBool(exist["active"]) {
				execUpdate("UPDATE stickers SET active=1 WHERE id=?", asInt(exist["id"]))
			}
			chatOKJSON(w, map[string]any{
				"sticker": chatStickerOut(queryMap("SELECT * FROM stickers WHERE id=?", asInt(exist["id"]))),
				"dedup":   true,
			})
			return
		}
		storedName := fmt.Sprintf("%d-%s%s", nowMs(), h[:12], ext)
		if err := os.WriteFile(filepath.Join(a.cfg.UploadDir, "stickers", storedName), data, 0o644); err != nil {
			chatErr(w, "保存表情失败", 500)
			return
		}
		fname := fh.Filename
		if fname == "" {
			fname = storedName
		}
		sid := execSQL(`INSERT INTO stickers (file_path, file_name, file_size, hash, uploader_id, send_count, active, created_at)
			VALUES (?,?,?,?,?,0,1,?)`,
			"/uploads/stickers/"+storedName, truncateRunes(fname, 200), len(data), h, asInt(u["id"]), nowMs())
		chatOKJSON(w, map[string]any{
			"sticker": chatStickerOut(queryMap("SELECT * FROM stickers WHERE id=?", sid)),
		})
	})

	// 删除表情包
	a.mux.HandleFunc("DELETE /api/stickers/{sticker_id}", func(w http.ResponseWriter, r *http.Request) {
		u := a.resolveUser(r)
		if u == nil {
			chatErr(w, "请先登录", 401)
			return
		}
		if !asBool(u["is_admin"]) {
			chatErr(w, "需要管理员权限", 403)
			return
		}
		sid := parseIntSafe(r.PathValue("sticker_id"))
		s := queryMap("SELECT * FROM stickers WHERE id = ?", sid)
		if s == nil {
			chatErr(w, "表情不存在", 404)
			return
		}
		execUpdate("UPDATE stickers SET active=0 WHERE id=?", sid)
		chatOKJSON(w, nil)
	})

	// 联系人备注 / 置顶
	a.mux.HandleFunc("GET /api/contacts", func(w http.ResponseWriter, r *http.Request) {
		u := a.resolveUser(r)
		if u == nil {
			chatErr(w, "请先登录", 401)
			return
		}
		uid := asInt(u["id"])
		rows := queryMaps("SELECT peer_id, note, pinned FROM contact_notes WHERE owner_id = ?", uid)
		notes := map[string]string{}
		pinnedSet := map[int64]bool{}
		for _, row := range rows {
			if note := asStr(row["note"]); note != "" {
				notes[strconv.FormatInt(asInt(row["peer_id"]), 10)] = note
			}
			if asBool(row["pinned"]) {
				pinnedSet[asInt(row["peer_id"])] = true
			}
		}
		aiID := int64(0)
		if ai := queryMap("SELECT id FROM users WHERE is_ai = 1 LIMIT 1"); ai != nil {
			aiID = asInt(ai["id"])
		}
		if aiID != 0 {
			has := queryMap("SELECT pinned FROM contact_notes WHERE owner_id = ? AND peer_id = ?", uid, aiID)
			if has == nil || asInt(has["pinned"]) == 1 {
				pinnedSet[aiID] = true
			}
		}
		pinned := make([]int64, 0, len(pinnedSet))
		for id := range pinnedSet {
			pinned = append(pinned, id)
		}
		sort.Slice(pinned, func(i, j int) bool { return pinned[i] < pinned[j] })
		chatOKJSON(w, map[string]any{"notes": notes, "pinned": pinned, "aiId": aiID})
	})

	a.mux.HandleFunc("POST /api/contacts/note", func(w http.ResponseWriter, r *http.Request) {
		u := a.resolveUser(r)
		if u == nil {
			chatErr(w, "请先登录", 401)
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		peer := asInt(body["peerId"])
		note := truncateRunes(strings.TrimSpace(asStr(body["note"])), 30)
		uid := asInt(u["id"])
		if peer <= 0 || peer == uid {
			chatErr(w, "联系人无效", 400)
			return
		}
		person := queryMap("SELECT is_ai FROM users WHERE id = ?", peer)
		if person == nil {
			chatErr(w, "用户不存在", 404)
			return
		}
		execSQL(`INSERT INTO contact_notes (owner_id, peer_id, note, pinned, updated_at) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT(owner_id, peer_id) DO UPDATE SET note = excluded.note, updated_at = excluded.updated_at`,
			uid, peer, note, asInt(person["is_ai"]), nowMs())
		chatOKJSON(w, map[string]any{"note": note})
	})

	a.mux.HandleFunc("POST /api/contacts/pin", func(w http.ResponseWriter, r *http.Request) {
		u := a.resolveUser(r)
		if u == nil {
			chatErr(w, "请先登录", 401)
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		peer := asInt(body["peerId"])
		pinned := int64(0)
		if chatBool(body["pinned"]) {
			pinned = 1
		}
		uid := asInt(u["id"])
		if peer <= 0 || peer == uid {
			chatErr(w, "联系人无效", 400)
			return
		}
		if queryMap("SELECT id FROM users WHERE id = ?", peer) == nil {
			chatErr(w, "用户不存在", 404)
			return
		}
		execSQL(`INSERT INTO contact_notes (owner_id, peer_id, note, pinned, updated_at) VALUES (?, ?, '', ?, ?)
			ON CONFLICT(owner_id, peer_id) DO UPDATE SET pinned = excluded.pinned, updated_at = excluded.updated_at`,
			uid, peer, pinned, nowMs())
		chatOKJSON(w, map[string]any{"pinned": pinned != 0})
	})

	// ---------- 群文件 ----------
	a.mux.HandleFunc("GET /api/chat/group-files", func(w http.ResponseWriter, r *http.Request) {
		u := a.resolveUser(r)
		if u == nil {
			chatErr(w, "请先登录", 401)
			return
		}
		keyword := strings.TrimSpace(r.URL.Query().Get("keyword"))
		offset := parseIntSafe(r.URL.Query().Get("offset"))
		if offset < 0 {
			offset = 0
		}
		limit := parseIntSafe(r.URL.Query().Get("limit"))
		if r.URL.Query().Get("limit") == "" {
			limit = 100
		}
		if limit < 1 {
			limit = 1
		}
		if limit > 200 {
			limit = 200
		}
		where := ""
		params := []any{}
		if keyword != "" {
			where = " WHERE g.name LIKE ?"
			params = append(params, "%"+keyword+"%")
		}
		q := `SELECT g.*, COALESCE(NULLIF(w.nickname,''), w.username, '已注销用户') AS from_name,
			COALESCE(w.avatar,'') AS from_avatar
			FROM group_files g LEFT JOIN users w ON w.id = g.uploader_id` + where +
			" ORDER BY g.id DESC LIMIT ? OFFSET ?"
		rows := queryMaps(q, append(params, limit+1, offset)...)
		hasMore := int64(len(rows)) > limit
		if hasMore {
			rows = rows[:limit]
		}
		files := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			files = append(files, chatGroupFileShape(row, u))
		}
		chatOKJSON(w, map[string]any{"files": files, "hasMore": hasMore, "nextOffset": offset + int64(len(rows))})
	})

	a.mux.HandleFunc("POST /api/chat/group-files/upload/init", func(w http.ResponseWriter, r *http.Request) {
		u := a.resolveUser(r)
		if u == nil {
			chatErr(w, "请先登录", 401)
			return
		}
		var body map[string]any
		_ = readJSON(r, &body)
		name := chatSafeName(asStr(body["name"]))
		size := asInt(body["size"])
		if size <= 0 {
			chatErr(w, "文件为空", 400)
			return
		}
		if size > chatMaxGroupFile {
			chatErr(w, "单个文件不能超过 2GB", 413)
			return
		}
		chatCleanupStale(a)
		uploadID := randomHex(16)
		dir := filepath.Join(chatGroupUploadRoot(a), uploadID)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			chatErr(w, "创建上传会话失败", 500)
			return
		}
		meta := chatUploadMeta{Name: name, Size: size, UserID: asInt(u["id"]), CreatedAt: nowMs()}
		raw, _ := json.Marshal(meta)
		if err := os.WriteFile(filepath.Join(dir, "meta.json"), raw, 0o644); err != nil {
			chatErr(w, "创建上传会话失败", 500)
			return
		}
		chatOKJSON(w, map[string]any{
			"uploadId": uploadID, "chunkSize": chatChunkSize,
			"chunks": (size + chatChunkSize - 1) / chatChunkSize,
		})
	})

	a.mux.HandleFunc("PUT /api/chat/group-files/upload/{upload_id}/{index}", func(w http.ResponseWriter, r *http.Request) {
		u := a.resolveUser(r)
		if u == nil {
			chatErr(w, "请先登录", 401)
			return
		}
		uploadID := r.PathValue("upload_id")
		index := parseIntSafe(r.PathValue("index"))
		meta := chatLoadMeta(a, uploadID)
		if meta == nil {
			chatErr(w, "上传会话不存在或已过期", 404)
			return
		}
		if meta.UserID != asInt(u["id"]) {
			chatErr(w, "无权上传到该会话", 403)
			return
		}
		chunks := (meta.Size + chatChunkSize - 1) / chatChunkSize
		if index < 0 || index >= chunks {
			chatErr(w, "分片序号越界", 400)
			return
		}
		target := filepath.Join(chatGroupUploadRoot(a), uploadID, fmt.Sprintf("%d.part", index))
		out, err := os.Create(target)
		if err != nil {
			chatErr(w, "分片写入失败", 500)
			return
		}
		n, cerr := io.Copy(out, io.LimitReader(r.Body, chatChunkSize+1))
		_ = out.Close()
		if cerr != nil {
			_ = os.Remove(target)
			chatErr(w, "分片写入失败", 400)
			return
		}
		if n > chatChunkSize {
			_ = os.Remove(target)
			chatErr(w, "分片超过大小限制", 413)
			return
		}
		chatOKJSON(w, map[string]any{"index": index, "size": n})
	})

	a.mux.HandleFunc("POST /api/chat/group-files/upload/{upload_id}/complete", func(w http.ResponseWriter, r *http.Request) {
		u := a.resolveUser(r)
		if u == nil {
			chatErr(w, "请先登录", 401)
			return
		}
		uploadID := r.PathValue("upload_id")
		meta := chatLoadMeta(a, uploadID)
		if meta == nil {
			chatErr(w, "上传会话不存在或已过期", 404)
			return
		}
		if meta.UserID != asInt(u["id"]) {
			chatErr(w, "无权完成该上传", 403)
			return
		}
		dir := filepath.Join(chatGroupUploadRoot(a), uploadID)
		entries, _ := os.ReadDir(dir)
		type partInfo struct {
			idx  int
			name string
		}
		parts := []partInfo{}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".part") {
				continue
			}
			stem := strings.TrimSuffix(e.Name(), ".part")
			idx, err := strconv.Atoi(stem)
			if err != nil {
				continue
			}
			parts = append(parts, partInfo{idx: idx, name: e.Name()})
		}
		sort.Slice(parts, func(i, j int) bool { return parts[i].idx < parts[j].idx })
		expected := (meta.Size + chatChunkSize - 1) / chatChunkSize
		if int64(len(parts)) != expected {
			chatErr(w, fmt.Sprintf("分片不完整：%d/%d", len(parts), expected), 400)
			return
		}
		merged := filepath.Join(dir, "merged")
		out, err := os.Create(merged)
		if err != nil {
			chatErr(w, "合并分片失败", 500)
			return
		}
		hasher := sha256.New()
		var total int64
		for _, p := range parts {
			src, oerr := os.Open(filepath.Join(dir, p.name))
			if oerr != nil {
				continue
			}
			n, _ := io.Copy(io.MultiWriter(out, hasher), src)
			total += n
			_ = src.Close()
		}
		_ = out.Close()
		if total != meta.Size {
			_ = os.Remove(merged)
			chatErr(w, "文件大小与声明不一致", 400)
			return
		}
		digest := hex.EncodeToString(hasher.Sum(nil))
		ext := strings.ToLower(path.Ext(meta.Name))
		if len(ext) > 12 {
			ext = ext[:12]
		}
		diskName := digest[:32] + ext
		dst := filepath.Join(chatGroupFileRoot(a), diskName)
		if fileExists(dst) {
			_ = os.Remove(merged)
		} else if err := os.Rename(merged, dst); err != nil {
			_ = os.Remove(merged)
			chatErr(w, "保存文件失败", 500)
			return
		}
		shareKey := randomHex(16)
		fid := execSQL(`INSERT INTO group_files (name, disk_name, size, sha256, uploader_id, downloads, share_key, created_at)
			VALUES (?,?,?,?,?,0,?,?)`,
			meta.Name, diskName, total, digest, asInt(u["id"]), shareKey, nowMs())
		_ = os.RemoveAll(dir)
		grantExpQuiet(asInt(u["id"]), "upload", truncateRunes(meta.Name, 80), "上传群文件")
		row := queryMap(`SELECT g.*, COALESCE(NULLIF(w.nickname,''), w.username, '已注销用户') AS from_name,
			COALESCE(w.avatar,'') AS from_avatar
			FROM group_files g LEFT JOIN users w ON w.id = g.uploader_id WHERE g.id = ?`, fid)
		chatOKJSON(w, map[string]any{"file": chatGroupFileShape(row, u)})
	})

	a.mux.HandleFunc("DELETE /api/chat/group-files/{file_id}", func(w http.ResponseWriter, r *http.Request) {
		u := a.resolveUser(r)
		if u == nil {
			chatErr(w, "请先登录", 401)
			return
		}
		fid := parseIntSafe(r.PathValue("file_id"))
		row := queryMap("SELECT * FROM group_files WHERE id = ?", fid)
		if row == nil {
			chatErr(w, "文件不存在", 404)
			return
		}
		if asInt(row["uploader_id"]) != asInt(u["id"]) && !asBool(u["is_admin"]) {
			chatErr(w, "只能删除自己上传的文件", 403)
			return
		}
		execUpdate("DELETE FROM group_files WHERE id = ?", fid)
		if remain := queryMap("SELECT COUNT(*) AS c FROM group_files WHERE disk_name = ?", asStr(row["disk_name"])); remain == nil || asInt(remain["c"]) == 0 {
			_ = os.Remove(filepath.Join(chatGroupFileRoot(a), asStr(row["disk_name"])))
		}
		chatOKJSON(w, nil)
	})

	a.mux.HandleFunc("GET /api/chat/group-files/download/{share_key}", func(w http.ResponseWriter, r *http.Request) {
		shareKey := r.PathValue("share_key")
		row := queryMap("SELECT * FROM group_files WHERE share_key = ?", shareKey)
		if row == nil {
			chatErr(w, "文件不存在", 404)
			return
		}
		p := filepath.Join(chatGroupFileRoot(a), asStr(row["disk_name"]))
		st, err := os.Stat(p)
		if err != nil || st.IsDir() {
			chatErr(w, "文件已被清理", 404)
			return
		}
		execUpdate("UPDATE group_files SET downloads = downloads + 1 WHERE id = ?", asInt(row["id"]))
		f, err := os.Open(p)
		if err != nil {
			chatErr(w, "文件已被清理", 404)
			return
		}
		defer f.Close()
		w.Header().Set("Content-Type", "application/octet-stream")
		if cd := mime.FormatMediaType("attachment", map[string]string{"filename": asStr(row["name"])}); cd != "" {
			w.Header().Set("Content-Disposition", cd)
		}
		http.ServeContent(w, r, "", st.ModTime(), f)
	})
}
