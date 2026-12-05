package main

import (
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// App 承载全局依赖与路由表，所有业务模块通过 registerXRoutes(a) 挂载。
type App struct {
	cfg   *Config
	mux   *http.ServeMux
	hub   *Hub
	start time.Time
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
				_, _ = db.Exec("UPDATE sessions SET last_seen = ? WHERE token = ?", nowMs(), token)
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
		"id":       uid,
		"username": asStr(u["username"]),
		"nickname": nickname,
		"avatar":   asStr(u["avatar"]),
		"email":    asStr(u["email"]),
		"isAdmin":  asBool(u["is_admin"]),
		"exp":      exp,
		"level":    levelOf(exp),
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
func (a *App) registerStatic() {
	uploads := http.StripPrefix("/uploads/", http.FileServer(http.Dir(a.cfg.UploadDir)))
	a.mux.Handle("/uploads/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=2592000, immutable")
		w.Header().Set("Accept-Ranges", "bytes")
		uploads.ServeHTTP(w, r)
	}))
	web := http.FileServer(http.Dir(a.cfg.WebDir))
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
