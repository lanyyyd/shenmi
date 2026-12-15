package main

import (
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"time"
)

type enginePayload struct {
	Game       string           `json:"game"`
	Browser    string           `json:"browser"`
	URL        string           `json:"url"`
	Name       string           `json:"name"`
	Cookies    []map[string]any `json:"cookies"`
	ComboToken string           `json:"combo_token"`
	DriverPath string           `json:"driver_path"`
	All        bool             `json:"all"`
	// PreferProfile=true 时先检查固定 profile 是否已登录同一个账号；
	// 已登录就直接复用（并回传最新 Cookie 供客户端续期），不再清 Cookie 重注入。
	PreferProfile bool `json:"prefer_profile"`
}

func decodePayload(r *http.Request) enginePayload {
	var p enginePayload
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&p)
	}
	// 不再把缺失的 game 默认成 genshin：那会在客户端丢 key 时静默打开原神。
	if p.Browser == "" {
		p.Browser = "edge"
	}
	p.URL = strings.TrimSpace(p.URL)
	p.Name = strings.TrimSpace(p.Name)
	if p.Cookies == nil {
		p.Cookies = []map[string]any{}
	}
	return p
}

func requireGame(w http.ResponseWriter, p enginePayload) bool {
	if strings.TrimSpace(p.Game) == "" {
		writeJSON(w, jsonObj{"ok": false, "msg": "缺少游戏参数"})
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func withCORS(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "*")
		w.Header().Set("Access-Control-Allow-Headers", "*")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusOK)
			return
		}
		h.ServeHTTP(w, r)
	})
}

func (e *engine) handleHealth(w http.ResponseWriter, _ *http.Request) {
	items := make([]jsonObj, 0, len(gameOrder))
	for _, key := range gameOrder {
		cfg := games[key]
		items = append(items, jsonObj{
			"key":    key,
			"name":   cfg.Name,
			"url":    cfg.URL,
			"vendor": cfg.Vendor,
		})
	}
	writeJSON(w, jsonObj{"ok": true, "selenium_ready": true, "games": items})
}

func (e *engine) handleStatus(w http.ResponseWriter, _ *http.Request) {
	e.mu.Lock()
	alive := e.aliveGames()
	e.mu.Unlock()
	writeJSON(w, jsonObj{"ok": true, "alive": alive})
}

func (e *engine) handleBrowserOpen(w http.ResponseWriter, r *http.Request) {
	p := decodePayload(r)
	if !requireGame(w, p) {
		return
	}
	target := navigateTarget(p.Game, p.URL)
	if target == "" {
		writeJSON(w, jsonObj{"ok": false, "msg": "该游戏未配置打开地址"})
		return
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	s, reused, err := e.getCapture(p.Game, p.Browser)
	if err != nil {
		writeJSON(w, jsonObj{"ok": false, "msg": err.Error()})
		return
	}
	if !reused {
		if err := s.navigate(target); err != nil {
			writeJSON(w, jsonObj{"ok": false, "msg": err.Error()})
			return
		}
	} else if err := s.ensurePage(target); err != nil {
		writeJSON(w, jsonObj{"ok": false, "msg": err.Error()})
		return
	}
	writeJSON(w, jsonObj{
		"ok":     true,
		"reused": reused,
		"name":   displayName(p.Game, p.URL, p.Name),
	})
}

func (e *engine) handleBrowserCleanup(w http.ResponseWriter, r *http.Request) {
	p := decodePayload(r)
	game := p.Game
	if p.All {
		game = ""
	}
	killed := e.cleanupBrowsers(game)
	writeJSON(w, jsonObj{"ok": true, "killed": killed})
}

func (e *engine) handleCapture(w http.ResponseWriter, r *http.Request) {
	p := decodePayload(r)
	if !requireGame(w, p) {
		return
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	s := e.capture[p.Game]
	if s != nil && !s.alive() {
		s.close()
		delete(e.capture, p.Game)
		s = nil
	}
	if s == nil {
		writeJSON(w, jsonObj{"ok": false, "msg": cookieCountMessage(p.Game, p.URL, p.Name)})
		return
	}

	cookies, err := captureCookies(s, p.Game, p.URL)
	if err != nil {
		writeJSON(w, jsonObj{"ok": false, "msg": err.Error()})
		return
	}

	combo := ""
	if cfg, ok := games[p.Game]; ok && cfg.Vendor == "mihoyo" {
		combo = captureComboToken(s, 30)
	}
	writeJSON(w, jsonObj{
		"ok":          true,
		"cookies":     cookies,
		"combo_token": combo,
		"count":       len(cookies),
	})
}

func (e *engine) handleLogin(w http.ResponseWriter, r *http.Request) {
	p := decodePayload(r)
	if !requireGame(w, p) {
		return
	}
	if len(p.Cookies) == 0 {
		writeJSON(w, jsonObj{"ok": false, "msg": "缺少 Cookie"})
		return
	}
	target := navigateTarget(p.Game, p.URL)
	if target == "" {
		writeJSON(w, jsonObj{"ok": false, "msg": "该游戏未配置打开地址"})
		return
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	s, reused, err := e.getLogin(p.Game, p.Browser)
	if err != nil {
		writeJSON(w, jsonObj{"ok": false, "msg": err.Error()})
		return
	}

	// profile 优先：浏览器 profile 自己会落盘登录态，只要还是同一个账号，
	// 直接复用并回传最新 Cookie 就算「自动续期」，不需要重新扫码。
	// 账号不同（例如上别人的共享号）才清掉旧 Cookie 注入本次账号，避免串号。
	if p.PreferProfile {
		if profileCookies, err := captureCookies(s, p.Game, p.URL); err == nil &&
			len(profileCookies) > 0 && sameAccount(profileCookies, p.Cookies, p.Game, p.URL) {
			if reused {
				_ = s.ensurePage(target)
			} else {
				_ = s.navigate(target)
			}
			if isDouyinTarget(p.Game, p.URL, p.Name) {
				// 复用 profile 时也回首页让抖音重写一次 msToken，
				// 避免 profile 里留着过期签名，登录正常但搜索被风控。
				_ = s.navigate("https://www.douyin.com/")
				time.Sleep(2 * time.Second)
				_ = s.navigate(target)
				time.Sleep(2 * time.Second)
			}
			if checkLoginStatus(s, 10, p.Game, p.URL, p.Name) {
				writeJSON(w, jsonObj{
					"ok":        true,
					"logged_in": true,
					"reused":    true,
					"refreshed": true,
					"cookies":   profileCookies,
					"count":     len(profileCookies),
				})
				return
			}
		}
	}

	// Clear the profile's previous account before injecting the new cookies.
	// 抖音先只注入稳定登录票据，msToken/ttwid/s_v_web_id 等设备票据留给页面
	// 按当前浏览器重新生成；否则登录能过，搜索会被风控挡。
	if err := injectCookies(s, p.Cookies, p.Game, p.URL, true, true); err != nil {
		writeJSON(w, jsonObj{"ok": false, "msg": err.Error()})
		return
	}
	if isDouyinTarget(p.Game, p.URL, p.Name) {
		// 让抖音页面自己跑一遍初始化，重新写 msToken/ttwid/s_v_web_id。
		_ = s.navigate("https://www.douyin.com/")
		time.Sleep(2 * time.Second)
	}
	if err := s.navigate(target); err != nil {
		writeJSON(w, jsonObj{"ok": false, "msg": err.Error()})
		return
	}
	time.Sleep(3 * time.Second)

	loggedIn := checkLoginStatus(s, 15, p.Game, p.URL, p.Name)

	// 只注入稳定 Cookie 仍登录不了时，回退到完整注入，保证上号本身可用。
	if !loggedIn && isDouyinTarget(p.Game, p.URL, p.Name) {
		log.Printf("抖音仅注入稳定 Cookie 后仍未登录，回退注入全部 Cookie 重试")
		if err := injectCookies(s, p.Cookies, p.Game, p.URL, true, false); err == nil {
			_ = s.navigate("https://www.douyin.com/")
			time.Sleep(2 * time.Second)
			_ = s.navigate(target)
			time.Sleep(3 * time.Second)
			loggedIn = checkLoginStatus(s, 15, p.Game, p.URL, p.Name)
		}
	}

	fresh, _ := captureCookies(s, p.Game, p.URL)
	logDouyinCookieState(s, p.Game, p.URL, p.Name, fresh, loggedIn)
	writeJSON(w, jsonObj{
		"ok":        true,
		"logged_in": loggedIn,
		"reused":    reused,
		"refreshed": loggedIn,
		"cookies":   fresh,
		"count":     len(fresh),
	})
}

// logDouyinCookieState 只写日志，不改变页面。搜索再出问题时，能直接看出
// 页面有没有重新生成 msToken/ttwid，以及自动化标记是否还暴露着。
func logDouyinCookieState(s *session, game, rawURL, name string, cookies []outCookie, loggedIn bool) {
	if !isDouyinTarget(game, rawURL, name) {
		return
	}
	present := make(map[string]bool, len(cookies))
	for _, c := range cookies {
		present[strings.ToLower(c.Name)] = true
	}
	var webdriver any
	_ = s.eval("navigator.webdriver", &webdriver)
	log.Printf("抖音登录诊断：logged_in=%v webdriver=%v sessionid=%v ttwid=%v msToken=%v s_v_web_id=%v webid=%v",
		loggedIn, webdriver,
		present["sessionid"], present["ttwid"], present["mstoken"],
		present["s_v_web_id"], present["webid"])
}

// handleCookies 用固定的登录 profile 打开一次页面，检测登录态并返回最新 Cookie。
// 不注入、不清理 Cookie，用于「检测有效性」和静默续期；profile 未登录时 logged_in=false。
func (e *engine) handleCookies(w http.ResponseWriter, r *http.Request) {
	p := decodePayload(r)
	if !requireGame(w, p) {
		return
	}
	target := navigateTarget(p.Game, p.URL)
	if target == "" {
		writeJSON(w, jsonObj{"ok": false, "msg": "该游戏未配置打开地址"})
		return
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	s, reused, err := e.getLogin(p.Game, p.Browser)
	if err != nil {
		writeJSON(w, jsonObj{"ok": false, "msg": err.Error()})
		return
	}

	if reused {
		_ = s.ensurePage(target)
	} else {
		_ = s.navigate(target)
	}
	time.Sleep(2 * time.Second)

	cookies, err := captureCookies(s, p.Game, p.URL)
	if err != nil {
		writeJSON(w, jsonObj{"ok": false, "msg": err.Error()})
		return
	}
	loggedIn := checkLoginStatus(s, 15, p.Game, p.URL, p.Name)
	mismatch := false
	if loggedIn && len(p.Cookies) > 0 && !sameAccount(cookies, p.Cookies, p.Game, p.URL) {
		// 本地 profile 登录的是另一个账号（常见于刚上过共享号），不能拿它代表当前账号。
		loggedIn = false
		mismatch = true
	}
	writeJSON(w, jsonObj{
		"ok":               true,
		"logged_in":        loggedIn,
		"profile_mismatch": mismatch,
		"reused":           reused,
		"cookies":          cookies,
		"count":            len(cookies),
	})
}

func (e *engine) handleCheck(w http.ResponseWriter, r *http.Request) {
	p := decodePayload(r)
	if strings.TrimSpace(p.Game) == "" {
		writeJSON(w, jsonObj{"ok": true, "valid": nil, "msg": "缺少游戏参数"})
		return
	}
	result := checkCookieValid(p.Cookies, p.Game, p.ComboToken)
	result["ok"] = true
	writeJSON(w, result)
}

// handleQr 打开抖音登录页并返回二维码图片地址（data: 或 https:）。
// 客户端把二维码直接显示在弹窗里，扫码后用 /engine/qr/status 轮询登录结果。
func (e *engine) handleQr(w http.ResponseWriter, r *http.Request) {
	p := decodePayload(r)
	if !requireGame(w, p) {
		return
	}
	target := navigateTarget(p.Game, p.URL)
	if target == "" {
		writeJSON(w, jsonObj{"ok": false, "msg": "该游戏未配置打开地址"})
		return
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	s, reused, err := e.getCapture(p.Game, p.Browser)
	if err != nil {
		writeJSON(w, jsonObj{"ok": false, "msg": err.Error()})
		return
	}

	if reused {
		_ = s.ensurePage(target)
	} else {
		_ = s.navigate(target)
	}
	time.Sleep(2500 * time.Millisecond)

	// 已经登录（例如刚才用普通登录/之前抓过）就不用再出二维码。
	if douyinSessionCookiePresent(s, p.Game, p.URL) {
		writeJSON(w, jsonObj{"ok": true, "logged_in": true, "reused": reused})
		return
	}

	qr := extractDouyinQr(s)
	if qr == "" {
		clickDouyinLogin(s)
		time.Sleep(1500 * time.Millisecond)
		qr = extractDouyinQr(s)
	}
	if qr == "" {
		writeJSON(w, jsonObj{"ok": false, "msg": "没有找到抖音二维码，请改用普通登录"})
		return
	}
	writeJSON(w, jsonObj{"ok": true, "logged_in": false, "qr": qr, "reused": reused})
}

// handleQrStatus 轮询扫码结果：抖音登录成功后一定会写入 sessionid Cookie。
func (e *engine) handleQrStatus(w http.ResponseWriter, r *http.Request) {
	p := decodePayload(r)
	if !requireGame(w, p) {
		return
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	s := e.capture[p.Game]
	if s == nil || !s.alive() {
		writeJSON(w, jsonObj{"ok": true, "logged_in": false, "msg": "登录页未打开"})
		return
	}
	writeJSON(w, jsonObj{"ok": true, "logged_in": douyinSessionCookiePresent(s, p.Game, p.URL)})
}

// extractDouyinQr 从抖音登录弹窗里取二维码；优先转成 dataURL，避免 blob: 地址
// 离开原页面后无法显示。
func extractDouyinQr(s *session) string {
	var src string
	js := `(function(){` +
		`var img=document.querySelector('#animate_qrcode_container img');` +
		`if(img&&img.complete&&img.naturalWidth>0){` +
		`try{var c=document.createElement('canvas');c.width=img.naturalWidth;c.height=img.naturalHeight;` +
		`c.getContext('2d').drawImage(img,0,0);var d=c.toDataURL('image/png');` +
		`if(d&&d.length>100)return d;}catch(e){}` +
		`var u=img.currentSrc||img.src||'';if(u)return u;}` +
		`var cv=document.querySelector('#animate_qrcode_container canvas');` +
		`if(cv){try{var d2=cv.toDataURL('image/png');if(d2&&d2.length>100)return d2;}catch(e){}}` +
		`return '';})()`
	if err := s.eval(js, &src); err != nil {
		return ""
	}
	return strings.TrimSpace(src)
}

// clickDouyinLogin 首页没有自动弹登录框时，点一下「登录 / 扫码登录」入口。
func clickDouyinLogin(s *session) bool {
	var clicked bool
	js := `(function(){` +
		`function vis(e){return e&&e.offsetParent!==null;}` +
		`function clickText(sel,texts){var ns=document.querySelectorAll(sel);` +
		`for(var i=0;i<ns.length;i++){var el=ns[i],t=(el.innerText||el.textContent||'').trim();` +
		`if(!t)continue;for(var j=0;j<texts.length;j++){` +
		`if((t===texts[j]||t.indexOf(texts[j])>=0)&&t.length<=8&&vis(el)){el.click();return true;}}}` +
		`return false;}` +
		`if(clickText('button,a,div,span',['登录','登录/注册']))return true;` +
		`if(clickText('#douyin_login_comp_flat_panel p,#douyin_login_comp_flat_panel div,` +
		`#douyin_login_comp_flat_panel span',['扫码登录','二维码登录']))return true;` +
		`var p=document.querySelector('#douyin_login_comp_flat_panel p');` +
		`if(p&&vis(p)){p.click();return true;}` +
		`var img=document.querySelector('#animate_qrcode_container img');` +
		`if(img&&vis(img)){img.click();return true;}return false;})()`
	_ = s.eval(js, &clicked)
	return clicked
}

// douyinSessionCookiePresent 判断当前 profile 是否已经登录抖音。
func douyinSessionCookiePresent(s *session, game, rawURL string) bool {
	cs, err := captureCookies(s, game, rawURL)
	if err != nil {
		return false
	}
	for _, c := range cs {
		if strings.EqualFold(c.Name, "sessionid") && strings.TrimSpace(c.Value) != "" {
			return true
		}
	}
	return false
}

func registerRoutes(mux *http.ServeMux, e *engine) {
	mux.HandleFunc("/engine/health", e.handleHealth)
	mux.HandleFunc("/engine/status", e.handleStatus)
	mux.HandleFunc("/engine/browser/open", e.handleBrowserOpen)
	mux.HandleFunc("/engine/browser/cleanup", e.handleBrowserCleanup)
	mux.HandleFunc("/engine/capture", e.handleCapture)
	mux.HandleFunc("/engine/cookies", e.handleCookies)
	mux.HandleFunc("/engine/qr", e.handleQr)
	mux.HandleFunc("/engine/qr/status", e.handleQrStatus)
	mux.HandleFunc("/engine/login", e.handleLogin)
	mux.HandleFunc("/engine/check", e.handleCheck)
}
