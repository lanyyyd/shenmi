package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// checkLoginStatus is check_login_status (vendor branches included).
// rawURL/name identify custom games (Douyin has no built-in config entry).
func checkLoginStatus(s *session, timeout int, game, rawURL, name string) bool {
	cfg := cfgFor(game, rawURL)
	if cfg.Vendor == "wanmei" {
		return checkWanmeiLoginStatus(s, timeout)
	}
	if cfg.Vendor == "bilibili" {
		return checkBilibiliLoginStatus(s, timeout)
	}
	// 自定义游戏里的抖音：登录态以页面 DOM 为准。抖音接口需要 a_bogus/msToken
	// 等浏览器签名，服务端 HTTP 探测不可靠；页面出现可见登录弹窗/二维码即未登录。
	// 判定方式参考 Kounva/TikTokcn-AutoSpark 的 #douyin_login_comp_flat_panel 检测。
	if cfg.Vendor == "custom" && isDouyinTarget(game, rawURL, name) {
		return checkDouyinLoginStatus(s, timeout)
	}

	if !waitForBody(s, timeout) {
		return false
	}
	time.Sleep(2 * time.Second)

	var pageText string
	if err := s.eval("document.body ? document.body.innerText : ''", &pageText); err != nil {
		return false
	}

	loginKeywords := []string{"扫码登录", "请登录", "登录后", "二维码登录", "短信登录", "密码登录"}
	hasLoginPrompt := false
	for _, kw := range loginKeywords {
		if strings.Contains(pageText, kw) {
			hasLoginPrompt = true
			break
		}
	}

	loggedInKeywords := []string{"开始游戏", "进入游戏", "我的钱包", "游戏时长", "退出登录", "uid"}
	hasLoggedIn := false
	for _, kw := range loggedInKeywords {
		if strings.Contains(pageText, kw) {
			hasLoggedIn = true
			break
		}
	}

	if hasLoginPrompt && !hasLoggedIn {
		return false
	}
	if hasLoggedIn {
		return true
	}

	var res jsonObj
	js := `fetch('/account/auth/info').then(r=>r.json()).catch(e=>({}))`
	if err := s.evalAwait(js, &res, time.Duration(timeout)*time.Second); err == nil {
		if numEq(res["retcode"], 0) {
			return true
		}
	}

	return !hasLoginPrompt
}

// isDouyinTarget 判断自定义游戏是不是抖音（key 可能是 custom_xxx，名字/地址里才有线索）。
func isDouyinTarget(game, rawURL, name string) bool {
	text := strings.ToLower(game + " " + rawURL + " " + name)
	return strings.Contains(text, "douyin") || strings.Contains(text, "抖音")
}

// checkDouyinLoginStatus 参考 TikTokcn-AutoSpark：可见登录面板/二维码即未登录，
// 否则认为 profile 里的登录态仍然有效。仅靠接口探测无法得到这个结论。
func checkDouyinLoginStatus(s *session, timeout int) bool {
	if !waitForBody(s, timeout) {
		return false
	}
	time.Sleep(2 * time.Second)

	var hasLoginPanel bool
	js := `(function(){` +
		`function vis(e){if(!e)return false;` +
		`for(var p=e;p;p=p.parentElement){var ps=getComputedStyle(p);` +
		`if(ps.display==='none'||ps.visibility==='hidden'||parseFloat(ps.opacity||'1')===0)return false;}` +
		`var r=e.getBoundingClientRect();` +
		`return r.width>0&&r.height>0&&r.bottom>0&&r.right>0&&r.top<innerHeight&&r.left<innerWidth;}` +
		`var ids=['douyin_login_comp_flat_panel','animate_qrcode_container'];` +
		`for(var i=0;i<ids.length;i++){if(vis(document.getElementById(ids[i])))return true;}return false;})()`
	if err := s.eval(js, &hasLoginPanel); err != nil {
		return false
	}
	if hasLoginPanel {
		return false
	}

	var host string
	if err := s.eval("location.hostname", &host); err != nil {
		return false
	}
	// 还在抖音站点且页面有内容，才按「无登录弹窗 = 已登录」处理；
	// 避免 about:blank / 跳转到错误页时误判为已登录。
	if !strings.Contains(strings.ToLower(host), "douyin.com") {
		return false
	}
	var text string
	if err := s.eval("document.body ? document.body.innerText : ''", &text); err != nil {
		return false
	}
	return len([]rune(strings.TrimSpace(text))) > 30
}

// sameAccount 判断本地 profile 里登录的是不是同一批 Cookie 对应的账号。
// 没有可比对的身份字段时返回 true（优先复用 profile，避免误清已登录会话）。
func sameAccount(profile []outCookie, incoming []map[string]any, game, rawURL string) bool {
	keys := identityCookieKeys(game, rawURL)
	prof := make(map[string]string, len(profile))
	for _, c := range profile {
		prof[strings.ToLower(c.Name)] = c.Value
	}
	inc := make(map[string]string, len(incoming))
	for _, c := range incoming {
		name, _ := c["name"].(string)
		value, _ := c["value"].(string)
		if name != "" {
			inc[strings.ToLower(name)] = value
		}
	}
	for _, key := range keys {
		k := strings.ToLower(key)
		pv, pok := prof[k]
		iv, iok := inc[k]
		if pok && iok && pv != "" && iv != "" && pv != iv {
			return false
		}
	}
	return true
}

func identityCookieKeys(game, rawURL string) []string {
	text := strings.ToLower(game + " " + rawURL)
	switch {
	case strings.Contains(text, "douyin"):
		return []string{"sessionid", "sessionid_ss", "uid_tt", "sid_tt"}
	case strings.Contains(text, "bilibili"):
		return []string{"SESSDATA", "DedeUserID"}
	case strings.Contains(text, "mihoyo"), strings.Contains(text, "genshin"), strings.Contains(text, "starrail"):
		return []string{"ltoken_v2", "ltuid_v2", "account_id", "cookie_token_v2"}
	default:
		return []string{"sessionid", "SESSDATA", "ltoken_v2", "token", "access_token"}
	}
}

func waitForBody(s *session, timeout int) bool {
	deadline := time.Now().Add(time.Duration(timeout) * time.Second)
	for {
		var ok bool
		if err := s.eval("!!document.body", &ok); err == nil && ok {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// checkWanmeiLoginStatus is _check_wanmei_login: run the login API inside the
// page so the page's own cookies are used.
func checkWanmeiLoginStatus(s *session, timeout int) bool {
	js := fmt.Sprintf(
		`fetch(%s,{method:'POST',credentials:'include',headers:{'Content-Type':'application/x-www-form-urlencoded'},body:%s})`+
			`.then(function(r){return r.json();}).then(function(d){return d&&d.code;}).catch(function(e){return -1;})`,
		strconv.Quote(wanmeiLoginAPI), strconv.Quote(wanmeiBody()))

	var code any
	if err := s.evalAwait(js, &code, time.Duration(timeout)*time.Second); err != nil {
		return false
	}
	return numEq(code, 0)
}

// checkBilibiliLoginStatus is _check_bilibili_login.
func checkBilibiliLoginStatus(s *session, timeout int) bool {
	js := fmt.Sprintf(
		`fetch(%s,{credentials:'include'}).then(function(r){return r.json();})`+
			`.then(function(d){return !!(d&&d.code===0&&d.data&&d.data.isLogin);}).catch(function(e){return false;})`,
		strconv.Quote(biliNavAPI))

	var loggedIn bool
	if err := s.evalAwait(js, &loggedIn, time.Duration(timeout)*time.Second); err != nil {
		return false
	}
	return loggedIn
}
