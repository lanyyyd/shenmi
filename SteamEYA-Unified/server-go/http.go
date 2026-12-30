package main

import (
	"encoding/json"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"time"
)

// App 承载全局依赖与路由表，所有业务模块通过 registerXRoutes(a) 挂载。
type App struct {
	liveAI aiLiveRegistry
	cfg    *Config
	mux    *http.ServeMux
	hub    *Hub
	start  time.Time
}

func newApp(cfg *Config) *App {
	a := &App{cfg: cfg, mux: http.NewServeMux(), start: time.Now()}
	a.hub = newHub()
	registerAuthRoutes(a)
	registerChatRoutes(a)
	registerWSRoutes(a)
	registerSyncRoutes(a)
	registerCloudRoutes(a)
	registerSaveRoutes(a)
	registerSteamRoutes(a)
	registerAdminRoutes(a)
	registerUpdateRoutes(a)
	registerPointsRoutes(a)
	registerLevelRoutes(a)
	registerGachaRoutes(a)
	registerAIRoutes(a)
	registerEatRoutes(a)
	registerMiscRoutes(a)
	registerQAV2Routes(a)
	registerStatsRoutes(a)
	a.registerStatic()
	startActiveSpeak(a)
	return a
}

func (a *App) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.mux.ServeHTTP(w, r)
}

// ---------- JSON ----------
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func okJSON(w http.ResponseWriter, v any) { writeJSON(w, 200, v) }

// fail 保持 FastAPI 的 {"detail": "..."} 错误结构，前端无需改动。
func fail(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"detail": msg})
}

func readJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(r.Body, 64<<20))
	if err != nil {
		return err
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return nil
	}
	return json.Unmarshal(raw, dst)
}

func clientIP(r *http.Request) string {
	if xf := r.Header.Get("X-Forwarded-For"); xf != "" {
		return strings.TrimSpace(strings.Split(xf, ",")[0])
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil {
		return host
	}
	return r.RemoteAddr
}

// ---------- 鉴权 ----------
type User = map[string]any

func (a *App) loadUser(id int64) User {
	return queryMap("SELECT * FROM users WHERE id = ?", id)
}

func (a *App) resolveUser(r *http.Request) User {
	if auth := r.Header.Get("Authorization"); strings.HasPrefix(strings.ToLower(auth), "bearer ") {
		if p := decodeAccessToken(strings.TrimSpace(auth[7:])); p != nil {
			if uid, err := strconv.ParseInt(p.Sub, 10, 64); err == nil {
				if u := a.loadUser(uid); u != nil && asBool(u["is_active"]) &&
					asInt(u["token_version"]) == p.Ver {
					return u
				}
			}
		}
	}
	token := ""
	if c, err := r.Cookie("token"); err == nil {
		token = c.Value
	}
	if token == "" {
		token = r.Header.Get("x-token")
	}
	if token != "" {
		sess := queryMap("SELECT * FROM sessions WHERE token = ?", token)
		if sess != nil {
			if u := a.loadUser(asInt(sess["user_id"])); u != nil && asBool(u["is_active"]) {
				// Last activity is displayed at minute granularity. Coalesce repeated
				// authenticated polling into at most one SQLite write per 30 seconds.
				now := nowMs()
				cutoff := now - 30_000
				if asInt(sess["last_seen"]) <= cutoff {
					// Recheck in SQL for simultaneous requests carrying the same session.
					_, _ = db.Exec("UPDATE sessions SET last_seen = ? WHERE token = ? AND last_seen <= ?", now, token, cutoff)
				}
				return u
			}
		}
	}
	return nil
}

func (a *App) requireUser(w http.ResponseWriter, r *http.Request) (User, bool) {
	u := a.resolveUser(r)
	if u == nil {
		fail(w, 401, "未登录或凭据已失效")
		return nil, false
	}
	return u, true
}

func (a *App) requireAdmin(w http.ResponseWriter, r *http.Request) (User, bool) {
	u, ok := a.requireUser(w, r)
	if !ok {
		return nil, false
	}
	if !asBool(u["is_admin"]) {
		fail(w, 403, "仅管理员可操作")
		return nil, false
	}
	return u, true
}

// ---------- 用户公开结构 ----------
func levelThresholds() []int64 {
	def := []int64{0, 10, 20, 150, 450, 1080, 2880}
	raw := getSetting("level_config")
	if raw == "" {
		return def
	}
	var cfg struct {
		Thresholds []int64 `json:"thresholds"`
	}
	if json.Unmarshal([]byte(raw), &cfg) == nil && len(cfg.Thresholds) >= 2 {
		return cfg.Thresholds
	}
	return def
}

func levelOf(exp int64) int64 {
	th := levelThresholds()
	lv := int64(0)
	for i, t := range th {
		if exp >= t {
			lv = int64(i)
		}
	}
	return lv
}

func expOf(userID int64) int64 {
	m := queryMap("SELECT exp FROM user_exp WHERE user_id = ?", userID)
	if m == nil {
		return 0
	}
	return asInt(m["exp"])
}

func userPublic(u User) map[string]any {
	if u == nil {
		return map[string]any{}
	}
	uid := asInt(u["id"])
	exp := expOf(uid)
	nickname := asStr(u["nickname"])
	if nickname == "" {
		nickname = asStr(u["username"])
	}
	return map[string]any{
		"id":         uid,
		"username":   asStr(u["username"]),
		"nickname":   nickname,
		"avatar":     asStr(u["avatar"]),
		"title":      asStr(u["title"]),
		"titleColor": asStr(u["title_color"]),
		"email":      asStr(u["email"]),
		"isAdmin":    asBool(u["is_admin"]),
		"exp":        exp,
		"level":      levelOf(exp),
	}
}

func (a *App) loginResult(u User) map[string]any {
	token := createAccessToken(asInt(u["id"]), asStr(u["username"]), asBool(u["is_admin"]), asInt(u["token_version"]), 0)
	return map[string]any{
		"access_token": token,
		"token_type":   "bearer",
		"user":         userPublic(u),
	}
}

// ---------- 日志 ----------
func (a *App) logAction(u User, action, detail string, r *http.Request) {
	var uid any
	username := ""
	if u != nil {
		uid = asInt(u["id"])
		username = asStr(u["username"])
	}
	execSQL("INSERT INTO logs (user_id, username, action, detail, ip_address) VALUES (?,?,?,?,?)",
		uid, username, action, detail, clientIP(r))
}

// ---------- 静态资源 ----------

// Browser-visible resources are files, never a browsable directory. This keeps old
// capability URLs for ordinary media/files while no longer disclosing their names.
// Internal upload parts and group/save storage have dedicated API download routes.
func blockedUploadPath(name string) bool {
	parts := strings.Split(name, "/")
	if strings.Contains(name, "\\") {
		return true
	}
	for _, part := range parts {
		if part == "" || strings.HasPrefix(part, ".") {
			return true
		}
	}
	switch parts[0] {
	case "group-uploads", "groupfiles", "saves", "saves-tmp":
		return true
	}
	return false
}

// The web root still serves index.html, but no auto-generated file indexes or
// old manually kept backup scripts/styles from the source tree.
type staticWebFS struct{ root http.Dir }

func (fs staticWebFS) Open(name string) (http.File, error) {
	for _, part := range strings.Split(name, "/") {
		if strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".bak") || strings.Contains(part, ".bak-") {
			return nil, os.ErrNotExist
		}
	}
	f, err := fs.root.Open(name)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	if info.IsDir() {
		idx, err := fs.root.Open(path.Join(name, "index.html"))
		if err != nil {
			_ = f.Close()
			return nil, os.ErrNotExist
		}
		stat, err := idx.Stat()
		_ = idx.Close()
		if err != nil || !stat.Mode().IsRegular() {
			_ = f.Close()
			return nil, os.ErrNotExist
		}
	}
	return f, nil
}

func (a *App) registerStatic() {
	uploads := http.Dir(a.cfg.UploadDir)
	a.mux.Handle("/uploads/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/uploads/")
		if blockedUploadPath(name) {
			w.Header().Set("Cache-Control", "no-store")
			http.NotFound(w, r)
			return
		}
		f, err := uploads.Open(name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
		// Attachments may contain arbitrary user content. Only actual media MIME
		// types are inline; HTML/JS/CSS and other file types become downloads.
		// CSP also prevents executable SVG/HTML content if navigated to directly.
		ct := mime.TypeByExtension(strings.ToLower(path.Ext(name)))
		if ct == "" { // older uploads may have no extension
			var head [512]byte
			n, _ := f.Read(head[:])
			if _, err := f.Seek(0, io.SeekStart); err != nil {
				http.NotFound(w, r)
				return
			}
			ct = http.DetectContentType(head[:n])
		}
		if strings.HasPrefix(ct, "image/") || strings.HasPrefix(ct, "video/") || strings.HasPrefix(ct, "audio/") {
			w.Header().Set("Content-Type", ct)
		} else {
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Disposition", "attachment")
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "sandbox; script-src 'none'; object-src 'none'; base-uri 'none'")
		w.Header().Set("Cache-Control", "public, max-age=2592000, immutable")
		w.Header().Set("Accept-Ranges", "bytes")
		http.ServeContent(w, r, info.Name(), info.ModTime(), f)
	}))
	web := http.FileServer(staticWebFS{root: http.Dir(a.cfg.WebDir)})
	a.mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if p == "/" || strings.HasSuffix(p, ".html") || strings.HasSuffix(p, ".js") || strings.HasSuffix(p, ".css") {
			w.Header().Set("Cache-Control", "no-cache, must-revalidate")
			w.Header().Set("Pragma", "no-cache")
		}
		web.ServeHTTP(w, r)
	}))
}

// withMiddleware 统一处理 CORS、OPTIONS 与访问日志。
func (a *App) withMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Token")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusOK)
			return
		}
		start := time.Now()
		next.ServeHTTP(w, r)
		if strings.HasPrefix(r.URL.Path, "/api/") && time.Since(start) > 800*time.Millisecond {
			log.Printf("慢请求 %s %s %s", r.Method, r.URL.Path, time.Since(start))
		}
	})
}
