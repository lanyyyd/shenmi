package main

// 云游戏模块：Cookie 上传/下载/检测/上报 + 云账号分享 + PushPlus 到期提醒 + 后台管理。
// 迁移自 server/app/routers/cloud.py 与 pushplus.py，加密格式与 Python Fernet 保持一致。

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"log"
	"math/rand"
	"net"
	"net/http"
	"net/mail"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const cloudUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 " +
	"(KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"

const cloudDefaultGame = "genshin"

type cloudGame struct {
	Name   string
	Biz    string
	Vendor string
	URL    string
}

var cloudGames = map[string]cloudGame{
	"genshin":  {"原神", "hk4e_cn", "mihoyo", "https://ys.mihoyo.com/cloud/#/"},
	"starrail": {"星穹铁道", "hkrpg_cn", "mihoyo", "https://sr.mihoyo.com/cloud/#/"},
	"yihuan":   {"异环", "yh", "wanmei", "https://yh.wanmei.com/cloud/index.html"},
	"bilibili": {"哔哩哔哩", "", "bilibili", "https://www.bilibili.com/"},
}

const (
	biliNavAPI          = "https://api.bilibili.com/x/web-interface/nav"
	wanmeiLoginAPI      = "https://id.wanmei.com/cloud/game/login"
	wanmeiInitConfigAPI = "https://id.wanmei.com/cloud/game/initConfig"
	wanmeiUserInfoAPI   = "https://id.wanmei.com/cloud/game/getUserInfo"
	mihoyoWebVerifyAPI  = "https://passport-api.mihoyo.com/account/ma-cn-session/web/webVerifyForGame"
)

type mihoyoWalletCfg struct{ URL, Host, Referer, Origin string }

var mihoyoCloudWallet = map[string]mihoyoWalletCfg{
	"genshin": {"https://api-cloudgame.mihoyo.com/hk4e_cg_cn/wallet/wallet/get",
		"api-cloudgame.mihoyo.com", "https://app.mihoyo.com/", "https://ys.mihoyo.com"},
	"starrail": {"https://cg-hkrpg-api.mihoyo.com/hkrpg_cn/cg/wallet/wallet/get?cost_method=0",
		"cg-hkrpg-api.mihoyo.com", "https://sr.mihoyo.com/", "https://sr.mihoyo.com"},
}

type mihoyoVerifyCfg struct{ AppID, Biz, Origin, Referer string }

var mihoyoWebVerify = map[string]mihoyoVerifyCfg{
	"genshin":  {"c76ync6mutq8", "hk4e_cn", "https://ys.mihoyo.com", "https://ys.mihoyo.com/cloud/"},
	"starrail": {"c90mr1bwo2rk", "hkrpg_cn", "https://sr.mihoyo.com", "https://sr.mihoyo.com/cloud/"},
}

// ---------- 通用小工具 ----------

func cloudNormalizeURL(raw string) string {
	u := strings.TrimSpace(raw)
	if u == "" {
		return ""
	}
	if !strings.HasPrefix(strings.ToLower(u), "http://") && !strings.HasPrefix(strings.ToLower(u), "https://") {
		u = "https://" + strings.TrimLeft(u, "/")
	}
	if len(u) > 500 {
		u = u[:500]
	}
	return u
}

func cloudSeedBuiltinGames() {
	now := nowS()
	for key, cfg := range cloudGames {
		execSQL("INSERT INTO cloud_games (game_key, name, url, vendor, biz, builtin, visible, created_at) "+
			"VALUES (?,?,?,?,?,1,1,?) ON CONFLICT(game_key) DO UPDATE SET name=excluded.name, "+
			"url=excluded.url, vendor=excluded.vendor, biz=excluded.biz, builtin=1, visible=1",
			key, cfg.Name, cfg.URL, cfg.Vendor, cfg.Biz, now)
	}
}

func cloudGameNameMap() map[string]string {
	m := map[string]string{}
	for k, v := range cloudGames {
		m[k] = v.Name
	}
	for _, row := range queryMaps("SELECT game_key, name FROM cloud_games") {
		k := asStr(row["game_key"])
		if _, ok := m[k]; !ok {
			m[k] = asStr(row["name"])
		}
	}
	return m
}

func cloudGameExists(key string) bool {
	if _, ok := cloudGames[key]; ok {
		return true
	}
	return queryMap("SELECT 1 FROM cloud_games WHERE game_key=?", key) != nil
}

func cloudGameName(key string) string {
	if g, ok := cloudGames[key]; ok {
		return g.Name
	}
	row := queryMap("SELECT name FROM cloud_games WHERE game_key=?", key)
	if row != nil {
		if n := asStr(row["name"]); n != "" {
			return n
		}
	}
	return key
}

// cloudCookieMap 把 Cookie 数组转成 name→value；cookies 来自 Fernet 解密的 JSON。
func cloudCookieMap(cookies any) map[string]string {
	out := map[string]string{}
	list, ok := cookies.([]any)
	if !ok {
		return out
	}
	for _, item := range list {
		c, ok := item.(map[string]any)
		if !ok {
			continue
		}
		name := asStr(c["name"])
		if name == "" {
			continue
		}
		out[name] = asStr(c["value"])
	}
	return out
}

func cloudCookieString(cmap map[string]string) string {
	keys := make([]string, 0, len(cmap))
	for k := range cmap {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+cmap[k])
	}
	return strings.Join(parts, "; ")
}

// cloudJSONDo 发送 HTTP 请求并解析 JSON（超时 12 秒），贴近 Python requests 的用法。
func cloudJSONDo(req *http.Request, timeout time.Duration) (map[string]any, error) {
	client := &http.Client{Timeout: timeout}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	var data map[string]any
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, fmt.Errorf("响应不是合法 JSON")
	}
	return data, nil
}

// cloudBool 兼容 JSON 布尔与 SQLite 整数两种来源。
func cloudBool(v any) bool {
	if b, ok := v.(bool); ok {
		return b
	}
	return asInt(v) != 0
}

// ---------- 米哈游云游戏钱包（剩余免费 / 付费时长）----------

func cloudMihoyoWallet(comboToken, game string) map[string]any {
	cfg, ok := mihoyoCloudWallet[game]
	if !ok {
		return map[string]any{"ok": false, "msg": game + " 暂不支持云游戏钱包查询"}
	}
	if comboToken == "" {
		return map[string]any{"ok": false, "msg": "缺少 combo_token，无法查询免费时长"}
	}
	req, err := http.NewRequest(http.MethodGet, cfg.URL, nil)
	if err != nil {
		return map[string]any{"ok": false, "msg": "请求失败：" + err.Error()}
	}
	req.Host = cfg.Host
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Referer", cfg.Referer)
	req.Header.Set("Origin", cfg.Origin)
	req.Header.Set("x-rpc-combo_token", comboToken)
	req.Header.Set("User-Agent", cloudUA)
	if game == "starrail" {
		req.Header.Set("x-rpc-client_type", "3")
		req.Header.Set("x-rpc-cg_game_biz", "hkrpg_cn")
		req.Header.Set("x-rpc-cg_game_id", "9000096")
		req.Header.Set("x-rpc-vendor_id", "2")
		req.Header.Set("x-rpc-op_biz", "clgm_hkrpg-cn")
		req.Header.Set("x-rpc-language", "zh-cn")
	}
	data, err := cloudJSONDo(req, 12*time.Second)
	if err != nil {
		return map[string]any{"ok": false, "msg": "请求失败：" + err.Error()}
	}
	rc := asInt(data["retcode"])
	if rc == -100 {
		return map[string]any{"ok": false, "expired": true, "msg": "combo_token 已失效，请重新抓取"}
	}
	if rc != 0 {
		msg := asStr(data["message"])
		if msg == "" {
			msg = "查询失败"
		}
		return map[string]any{"ok": false, "msg": fmt.Sprintf("%s（retcode=%d）", msg, rc)}
	}
	d, _ := data["data"].(map[string]any)
	if d == nil {
		d = map[string]any{}
	}
	ft, _ := d["free_time"].(map[string]any)
	var freeDuration any
	if ft != nil && asStr(ft["free_time"]) != "" {
		if n, err := strconv.ParseInt(strings.TrimSpace(asStr(ft["free_time"])), 10, 64); err == nil {
			freeDuration = n
		}
	}
	card, _ := d["play_card"].(map[string]any)
	if card == nil {
		card = map[string]any{}
	}
	var cardMinutes any
	if s := asStr(card["remaining_sec"]); s != "" {
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			m := int64(f) / 60
			if m < 0 {
				m = 0
			}
			cardMinutes = m
		}
	}
	coinObj, _ := d["coin"].(map[string]any)
	coin := any(nil)
	if coinObj != nil {
		coin = coinObj["coin_num"]
	}
	var coinMinutes any
	if s := asStr(coin); s != "" {
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			m := int64(f) / 10
			if m < 0 {
				m = 0
			}
			coinMinutes = m
		}
	}
	var paidDuration any
	if cardMinutes == nil {
		paidDuration = coinMinutes
	} else if coinMinutes == nil {
		paidDuration = cardMinutes
	} else {
		paidDuration = asInt(cardMinutes) + asInt(coinMinutes)
	}
	var totalDuration any
	if s := asStr(d["total_time"]); s != "" {
		if n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64); err == nil {
			totalDuration = n
		}
	}
	return map[string]any{
		"ok": true, "free_duration": freeDuration, "paid_duration": paidDuration,
		"total_duration": totalDuration, "play_card": asStr(card["short_msg"]),
		"coin": coin, "msg": "查询成功",
	}
}

func cloudWalletFields(wr map[string]any) map[string]any {
	return map[string]any{
		"free_duration": wr["free_duration"], "paid_duration": wr["paid_duration"],
		"total_duration": wr["total_duration"], "play_card": wr["play_card"], "coin": wr["coin"],
	}
}

func cloudWalletText(wr map[string]any) string {
	if !cloudBool(wr["ok"]) {
		return ""
	}
	parts := []string{}
	if wr["paid_duration"] != nil {
		parts = append(parts, fmt.Sprintf("剩余付费%d分钟", asInt(wr["paid_duration"])))
	}
	if wr["free_duration"] != nil {
		parts = append(parts, fmt.Sprintf("剩余免费%d分钟", asInt(wr["free_duration"])))
	}
	return strings.Join(parts, " ")
}

// ---------- 米哈游云游戏网页登录态 ----------

type cloudVerifyResult struct {
	State *bool
	Msg   string
}

func cloudMihoyoWebVerify(cookieStr string, cmap map[string]string, game string) cloudVerifyResult {
	cfg, ok := mihoyoWebVerify[game]
	if !ok {
		return cloudVerifyResult{}
	}
	deviceID := cmap["_MHYUUID"]
	if deviceID == "" {
		deviceID = randomHex(16)
	}
	deviceFP := cmap["DEVICEFP"]
	if deviceFP == "" {
		deviceFP = randomHex(16)[:13]
	}
	lifecycle := cmap["MIHOYO_LOGIN_PLATFORM_LIFECYCLE_ID"]
	if lifecycle == "" {
		lifecycle = strconv.FormatInt(1_000_000_000+rand.Int63n(9_000_000_000), 10)
	}
	req, err := http.NewRequest(http.MethodPost, mihoyoWebVerifyAPI, nil)
	if err != nil {
		return cloudVerifyResult{Msg: "云游戏登录态接口请求失败：" + err.Error()}
	}
	req.Header.Set("Cookie", cookieStr)
	req.Header.Set("User-Agent", cloudUA)
	req.Header.Set("x-rpc-app_id", cfg.AppID)
	req.Header.Set("x-rpc-client_type", "25")
	req.Header.Set("x-rpc-game_biz", cfg.Biz)
	req.Header.Set("x-rpc-device_id", deviceID)
	req.Header.Set("x-rpc-device_fp", deviceFP)
	req.Header.Set("x-rpc-lifecycle_id", lifecycle)
	req.Header.Set("x-rpc-sdk_version", "2.50.1")
	req.Header.Set("Origin", cfg.Origin)
	req.Header.Set("Referer", cfg.Referer)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/plain, */*")
	data, err := cloudJSONDo(req, 12*time.Second)
	if err != nil {
		return cloudVerifyResult{Msg: "云游戏登录态接口请求失败：" + err.Error()}
	}
	rc := asInt(data["retcode"])
	yes, no := true, false
	if rc == 0 {
		return cloudVerifyResult{State: &yes, Msg: "云游戏登录态有效"}
	}
	if rc == -100 {
		msg := asStr(data["message"])
		if msg == "" {
			msg = "登录状态失效，请重新登录"
		}
		return cloudVerifyResult{State: &no, Msg: msg}
	}
	return cloudVerifyResult{Msg: fmt.Sprintf("云游戏登录态接口无法判定（retcode=%d）", rc)}
}

// B 站风控/限流类返回码：这些不是 Cookie 失效，而是这次请求被拦了。
var cloudBiliRiskCodes = map[int64]string{
	-352: "风控校验失败", -412: "请求被拦截", -400: "请求参数错误",
	-799: "请求过于频繁", -509: "请求过于频繁", -504: "服务调用超时",
}

func cloudCheckBilibili(cookieStr string, cmap map[string]string) map[string]any {
	if cmap["SESSDATA"] == "" {
		return map[string]any{"valid": false, "msg": "Cookie 中缺少 SESSDATA，未登录"}
	}
	req, err := http.NewRequest(http.MethodGet, biliNavAPI, nil)
	if err != nil {
		return map[string]any{"valid": nil, "msg": "请求失败：" + err.Error()}
	}
	req.Header.Set("Cookie", cookieStr)
	req.Header.Set("User-Agent", cloudUA)
	req.Header.Set("Referer", "https://www.bilibili.com/")
	req.Header.Set("Accept", "application/json, text/plain, */*")
	data, err := cloudJSONDo(req, 12*time.Second)
	if err != nil {
		return map[string]any{"valid": nil, "msg": "请求失败：" + err.Error()}
	}
	code := asInt(data["code"])
	d, _ := data["data"].(map[string]any)
	if d == nil {
		d = map[string]any{}
	}
	isLogin := asBool(d["isLogin"])
	if code == 0 && isLogin {
		vip := asInt(d["vipStatus"]) == 1
		msg := "有效"
		if vip {
			msg += "（大会员）"
		}
		levelInfo, _ := d["level_info"].(map[string]any)
		var level any
		if levelInfo != nil {
			level = levelInfo["current_level"]
		}
		return map[string]any{
			"valid": true, "msg": msg, "nickname": asStr(d["uname"]),
			"game_uid": strings.TrimSpace(asStr(d["mid"])), "level": level,
			"coin": d["money"], "vip": vip, "free_duration": nil,
		}
	}
	if code == -101 {
		return map[string]any{"valid": false, "msg": "账号未登录，Cookie 已失效"}
	}
	if code == 0 && !isLogin {
		return map[string]any{"valid": false, "msg": "账号未登录，Cookie 已失效"}
	}
	if risk, ok := cloudBiliRiskCodes[code]; ok {
		return map[string]any{"valid": nil, "msg": fmt.Sprintf("B 站风控拦截（%s，code=%d），请稍后再试", risk, code)}
	}
	msg := asStr(data["message"])
	if msg == "" {
		msg = "验证失败"
	}
	return map[string]any{"valid": false, "msg": fmt.Sprintf("%s（code=%d）", msg, code)}
}

func cloudWanmeiParams() url.Values {
	v := url.Values{}
	v.Set("appId", "10607")
	v.Set("deviceId", "yhweb_5f3a9c21")
	v.Set("bid", "com.pwrd.cloud.yh.laohuweb")
	v.Set("provider", "0")
	v.Set("channelId", "6800")
	v.Set("version", "1.1.5")
	v.Set("sdkVersion", "5.15.3.260622023945-wlweb-release")
	v.Set("env", "0")
	v.Set("deviceModel", "Chrome/120.0.0.0 Safari/537.36")
	v.Set("deviceSys", "6")
	v.Set("deviceType", "Windows")
	v.Set("deviceName", "Chrome/120.0.0.0")
	v.Set("oneAppId", "1289")
	v.Set("onePlatformId", "22")
	v.Set("t", strconv.FormatInt(time.Now().UnixMilli(), 10))
	return v
}

func cloudWanmeiHeaders(req *http.Request, cookieStr string) {
	req.Header.Set("Cookie", cookieStr)
	req.Header.Set("User-Agent", cloudUA)
	req.Header.Set("Referer", "https://yh.wanmei.com/")
	req.Header.Set("Origin", "https://yh.wanmei.com")
	req.Header.Set("Accept", "application/json, text/javascript, */*; q=0.01")
	req.Header.Set("X-Requested-With", "XMLHttpRequest")
}

func cloudFindUserID(obj any, depth int) int64 {
	if depth > 4 || obj == nil {
		return 0
	}
	switch v := obj.(type) {
	case map[string]any:
		for k, val := range v {
			lk := strings.ToLower(k)
			if lk == "userid" || lk == "uid" || lk == "user_id" {
				if f, ok := val.(float64); ok && f > 0 {
					return int64(f)
				}
			}
			if _, ok := val.(map[string]any); ok {
				if got := cloudFindUserID(val, depth+1); got > 0 {
					return got
				}
			} else if _, ok := val.([]any); ok {
				if got := cloudFindUserID(val, depth+1); got > 0 {
					return got
				}
			}
		}
	case []any:
		for _, it := range v {
			if got := cloudFindUserID(it, depth+1); got > 0 {
				return got
			}
		}
	}
	return 0
}

func cloudCheckWanmei(cookieStr string) map[string]any {
	var valid any // nil = 无法判定
	var uid int64
	failMsg := ""

	req, _ := http.NewRequest(http.MethodPost, wanmeiLoginAPI, strings.NewReader(cloudWanmeiParams().Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	cloudWanmeiHeaders(req, cookieStr)
	if data, err := cloudJSONDo(req, 12*time.Second); err != nil {
		failMsg = "请求失败：" + err.Error()
	} else {
		code := asInt(data["code"])
		switch {
		case code == 0:
			valid = true
			uid = cloudFindUserID(data["result"], 0)
		case code == 10004:
			msg := asStr(data["message"])
			if msg == "" {
				msg = "登录态失效"
			}
			return map[string]any{"valid": false, "msg": msg}
		default:
			msg := asStr(data["message"])
			if msg == "" {
				msg = "验证失败"
			}
			failMsg = fmt.Sprintf("%s（code=%d）", msg, code)
		}
	}
	if cloudBool(valid) && uid == 0 {
		req2, _ := http.NewRequest(http.MethodGet, wanmeiInitConfigAPI+"?"+cloudWanmeiParams().Encode(), nil)
		cloudWanmeiHeaders(req2, cookieStr)
		if d2, err := cloudJSONDo(req2, 12*time.Second); err == nil && asInt(d2["code"]) == 0 {
			uid = cloudFindUserID(d2["result"], 0)
		}
	}
	var freeDuration, totalDuration any
	if uid > 0 {
		q := cloudWanmeiParams()
		q.Set("userId", strconv.FormatInt(uid, 10))
		req3, _ := http.NewRequest(http.MethodGet, wanmeiUserInfoAPI+"?"+q.Encode(), nil)
		cloudWanmeiHeaders(req3, cookieStr)
		if u, err := cloudJSONDo(req3, 12*time.Second); err == nil {
			code := asInt(u["code"])
			if code == 0 {
				res, _ := u["result"].(map[string]any)
				if res != nil {
					valid = true
					if v := asInt(res["userId"]); v > 0 {
						uid = v
					}
					freeDuration = res["remainedFreeDuration"]
					totalDuration = res["remainedDuration"]
				}
			} else if code == 10004 {
				msg := asStr(u["message"])
				if msg == "" {
					msg = "登录态失效"
				}
				return map[string]any{"valid": false, "msg": msg}
			}
		}
	}
	if cloudBool(valid) {
		gameUID := ""
		if uid > 0 {
			gameUID = strconv.FormatInt(uid, 10)
		}
		return map[string]any{
			"valid": true, "msg": "有效", "game_uid": gameUID, "nickname": "",
			"free_duration": freeDuration, "total_duration": totalDuration,
		}
	}
	if failMsg == "" {
		failMsg = "无法确定登录态"
	}
	return map[string]any{"valid": nil, "msg": failMsg}
}

// 抖音网页登录态探测。大部分 aweme 接口需要 a_bogus/msToken 浏览器签名，
// 服务端算不出来；webcast/user/me 是少数只认 Cookie 的接口，未登录固定 20003。
const (
	douyinWebcastMeAPI   = "https://www.douyin.com/webcast/user/me/"
	douyinProfileSelfAPI = "https://www.douyin.com/aweme/v1/web/user/profile/self/"
	// webcast/user/me 返回 20003 时是否直接判定失效。
	douyinTrustWebcastNegative = true
)

func cloudDouyinProbeParams() url.Values {
	q := url.Values{}
	q.Set("device_platform", "webapp")
	q.Set("aid", "6383")
	q.Set("channel", "channel_pc_web")
	q.Set("pc_client_type", "1")
	q.Set("version_code", "170400")
	q.Set("version_name", "17.4.0")
	q.Set("cookie_enabled", "true")
	q.Set("platform", "PC")
	return q
}

// cloudIsDouyinGame 按 cloud_games 里的名称/地址识别抖音。
func cloudIsDouyinGame(game string) bool {
	row := queryMap("SELECT name, url FROM cloud_games WHERE game_key=?", game)
	if row == nil {
		return false
	}
	text := strings.ToLower(asStr(row["name"]) + " " + asStr(row["url"]))
	return strings.Contains(text, "douyin") || strings.Contains(text, "抖音")
}

// cloudDouyinExpiry 从 sid_guard 解析登录凭证到期时间。
func cloudDouyinExpiry(cmap map[string]string) (int64, string) {
	parts := strings.Split(cmap["sid_guard"], "|")
	if len(parts) < 3 {
		return 0, ""
	}
	created, err1 := strconv.ParseInt(strings.TrimSpace(parts[1]), 10, 64)
	validSec, err2 := strconv.ParseFloat(strings.TrimSpace(parts[2]), 64)
	if err1 != nil || err2 != nil {
		return 0, ""
	}
	expiresAt := created + int64(validSec)
	if len(parts) >= 4 {
		if dt, err := mail.ParseDate(strings.ReplaceAll(strings.TrimSpace(parts[3]), "+", " ")); err == nil {
			expiresAt = dt.Unix()
		}
	}
	if expiresAt <= 0 {
		return 0, ""
	}
	return expiresAt, time.Unix(expiresAt, 0).In(bjLoc).Format("2006-01-02 15:04")
}

// cloudDouyinProbe 在线探测抖音登录态：state=true 有效 / false 未登录 / nil 无法判断。
func cloudDouyinProbe(cookieStr string) map[string]any {
	params := cloudDouyinProbeParams().Encode()
	endpoints := []struct{ url, kind string }{
		{douyinWebcastMeAPI, "webcast"},
		{douyinProfileSelfAPI, "profile"},
	}
	for _, ep := range endpoints {
		req, err := http.NewRequest(http.MethodGet, ep.url+"?"+params, nil)
		if err != nil {
			continue
		}
		req.Header.Set("Cookie", cookieStr)
		req.Header.Set("User-Agent", cloudUA)
		req.Header.Set("Referer", "https://www.douyin.com/")
		req.Header.Set("Accept", "application/json, text/plain, */*")
		data, err := cloudJSONDo(req, 8*time.Second)
		if err != nil {
			continue
		}
		code := asInt(data["status_code"])
		if code == 0 {
			user, _ := data["user"].(map[string]any)
			if user == nil {
				if d, ok := data["data"].(map[string]any); ok {
					user, _ = d["user"].(map[string]any)
				}
			}
			return map[string]any{"state": true, "endpoint": ep.kind, "nickname": asStr(user["nickname"])}
		}
		if ep.kind == "webcast" && code == 20003 {
			return map[string]any{"state": false, "endpoint": ep.kind, "msg": "抖音返回未登录"}
		}
	}
	return map[string]any{"state": nil}
}

// cloudCheckDouyin 抖音（自定义游戏）登录态检测：本地过期时间 + 在线 Cookie 探测。
func cloudCheckDouyin(cmap map[string]string) map[string]any {
	if cmap["sessionid"] == "" && cmap["sessionid_ss"] == "" {
		return map[string]any{"valid": false, "msg": "Cookie 中缺少 sessionid，未登录"}
	}
	expiresAt, expiresText := cloudDouyinExpiry(cmap)
	if expiresAt != 0 && nowS() >= expiresAt {
		return map[string]any{"valid": false,
			"msg":        fmt.Sprintf("登录凭证已于 %s 过期，请重新抓取", expiresText),
			"expires_at": expiresAt, "expires_text": expiresText}
	}
	probe := cloudDouyinProbe(cloudCookieString(cmap))
	extra := ""
	if expiresText != "" {
		extra = fmt.Sprintf("（凭证有效期至 %s）", expiresText)
	}
	state, _ := probe["state"].(bool)
	if _, ok := probe["state"].(bool); ok && state {
		return map[string]any{"valid": true, "msg": "Cookie 有效" + extra,
			"nickname": asStr(probe["nickname"]), "game_uid": "",
			"expires_at": expiresAt, "expires_text": expiresText}
	}
	if _, ok := probe["state"].(bool); ok && !state {
		if !douyinTrustWebcastNegative {
			return map[string]any{"valid": nil, "expires_at": expiresAt, "expires_text": expiresText,
				"msg": "抖音返回未登录，但服务端无法确认是否由缺少浏览器签名导致，请重新抓取后再检测"}
		}
		if cmap["ttwid"] == "" {
			return map[string]any{"valid": nil, "expires_at": expiresAt, "expires_text": expiresText,
				"msg": "抖音返回未登录，但 Cookie 缺少 ttwid，服务端无法确认，请重新抓取后再检测"}
		}
		return map[string]any{"valid": false, "expires_at": expiresAt, "expires_text": expiresText,
			"msg": "抖音返回未登录，登录凭证已失效或被吊销，请重新抓取" + extra}
	}
	return map[string]any{"valid": nil, "expires_at": expiresAt, "expires_text": expiresText,
		"msg": "抖音接口需要浏览器签名，服务端无法在线确认登录态" + extra + "；上号若仍无登录态请重新抓取"}
}

// ---------- Trae（自定义游戏）登录态检测 ----------

// traeTokenAPI 是 Trae web IDE 取访问令牌的接口：带 Cookie 请求，登录态有效返回 200 与 Result.Token，失效返回 401。
const traeTokenAPI = "https://api.trae.cn/cloudide/api/v3/common/GetUserToken"

// cloudIsTraeGame 按 cloud_games 里的名称/地址识别 Trae。
func cloudIsTraeGame(game string) bool {
	row := queryMap("SELECT name, url FROM cloud_games WHERE game_key=?", game)
	if row == nil {
		return false
	}
	text := strings.ToLower(asStr(row["name"]) + " " + asStr(row["url"]))
	return strings.Contains(text, "trae")
}

// cloudJWTExp 取 JWT 载荷里的 exp（秒），解析失败返回 0。
func cloudJWTExp(token string) int64 {
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return 0
	}
	seg := parts[1]
	if pad := len(seg) % 4; pad != 0 {
		seg += strings.Repeat("=", 4-pad)
	}
	raw, err := base64.URLEncoding.DecodeString(seg)
	if err != nil {
		return 0
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return 0
	}
	return asInt(payload["exp"])
}

// cloudTraeToken 请求 Trae 的 GetUserToken，返回 HTTP 状态码与解析后的 JSON。
func cloudTraeToken(cookieStr string) (int, map[string]any, error) {
	req, err := http.NewRequest(http.MethodPost, traeTokenAPI, strings.NewReader("{}"))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Cookie", cookieStr)
	req.Header.Set("User-Agent", cloudUA)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Referer", "https://www.trae.cn/")
	req.Header.Set("Origin", "https://www.trae.cn")
	client := &http.Client{Timeout: 12 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	var data map[string]any
	if err := json.Unmarshal(raw, &data); err != nil {
		return resp.StatusCode, nil, fmt.Errorf("响应不是合法 JSON")
	}
	return resp.StatusCode, data, nil
}

// cloudCheckTrae Trae 登录态检测：以 X-Cloudide-Session 为准，服务端在线换一次访问令牌确认。
func cloudCheckTrae(cmap map[string]string) map[string]any {
	if cmap["X-Cloudide-Session"] == "" && cmap["sid_guard"] == "" {
		return map[string]any{"valid": false, "msg": "Cookie 中缺少 X-Cloudide-Session，未登录，请重新抓取"}
	}
	status, data, err := cloudTraeToken(cloudCookieString(cmap))
	if err != nil {
		return map[string]any{"valid": nil, "msg": "检测请求失败：" + err.Error()}
	}
	result, _ := data["Result"].(map[string]any)
	token := asStr(result["Token"])
	if status == http.StatusOK && token != "" {
		msg := "Cookie 有效"
		if exp := cloudJWTExp(token); exp > 0 {
			msg = "Cookie 有效（接口访问令牌有效至 " + time.Unix(exp, 0).In(bjLoc).Format("2006-01-02 15:04") + "）"
		}
		return map[string]any{"valid": true, "msg": msg, "game_uid": asStr(result["UserID"])}
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return map[string]any{"valid": false, "msg": "Trae 返回未授权，登录态已失效，请重新抓取"}
	}
	return map[string]any{"valid": nil, "msg": fmt.Sprintf("Trae 返回异常（HTTP %d），无法确认登录态", status)}
}

// cloudCheckCookieValid 与 Python check_cookie_valid 一一对应。
func cloudCheckCookieValid(cookies any, game, comboToken string) map[string]any {
	cfg, known := cloudGames[game]
	cmap := cloudCookieMap(cookies)
	if len(cmap) == 0 {
		return map[string]any{"valid": nil, "msg": "Cookie 为空"}
	}
	cookieStr := cloudCookieString(cmap)
	if !known {
		// 自定义游戏里的抖音：登录态以关键票据是否存在为准，服务端再轻量探测一次。
		if cloudIsDouyinGame(game) {
			return cloudCheckDouyin(cmap)
		}
		if cloudIsTraeGame(game) {
			return cloudCheckTrae(cmap)
		}
		return map[string]any{"valid": true, "msg": "自定义游戏不做有效性校验", "nickname": "", "game_uid": ""}
	}
	if comboToken == "" {
		comboToken = cmap["combo_token"]
	}
	if comboToken == "" {
		comboToken = cmap["x-rpc-combo_token"]
	}
	if cfg.Vendor == "wanmei" {
		return cloudCheckWanmei(cookieStr)
	}
	if cfg.Vendor == "bilibili" {
		return cloudCheckBilibili(cookieStr, cmap)
	}

	// 旧方法第一步：角色接口（拿昵称 / UID）
	legacy := map[string]any{"valid": nil, "msg": "无法确定登录态"}
	roleURL := "https://api-takumi.mihoyo.com/binding/api/getUserGameRolesByCookie?game_biz=" + url.QueryEscape(cfg.Biz)
	req, _ := http.NewRequest(http.MethodGet, roleURL, nil)
	req.Header.Set("Cookie", cookieStr)
	req.Header.Set("User-Agent", cloudUA)
	req.Header.Set("Referer", "https://webstatic.mihoyo.com/")
	req.Header.Set("Accept", "application/json, text/plain, */*")
	if data, err := cloudJSONDo(req, 12*time.Second); err != nil {
		legacy = map[string]any{"valid": nil, "msg": "请求失败：" + err.Error()}
	} else {
		retcode := asInt(data["retcode"])
		if retcode == 0 {
			d, _ := data["data"].(map[string]any)
			roles := []any{}
			if d != nil {
				if list, ok := d["list"].([]any); ok {
					roles = list
				}
			}
			role := map[string]any{}
			if len(roles) > 0 {
				role, _ = roles[0].(map[string]any)
			}
			msg := "Cookie 有效"
			if len(roles) == 0 {
				msg = "Cookie 有效（未查询到角色）"
			}
			legacy = map[string]any{
				"valid": true, "msg": msg, "nickname": asStr(role["nickname"]),
				"game_uid": asStr(role["game_uid"]), "level": role["level"],
				"region": asStr(role["region_name"]), "role_count": len(roles),
			}
		} else if retcode == -100 || retcode == -101 || retcode == 10001 || retcode == -110 {
			msg := asStr(data["message"])
			if msg == "" {
				msg = "Cookie 已失效"
			}
			legacy = map[string]any{"valid": false, "msg": msg}
		} else {
			msg := asStr(data["message"])
			if msg == "" {
				msg = "验证失败"
			}
			legacy = map[string]any{"valid": false, "msg": fmt.Sprintf("%s（retcode=%d）", msg, retcode)}
		}
	}

	wallet := map[string]any{"ok": false}
	if comboToken != "" {
		wallet = cloudMihoyoWallet(comboToken, game)
	}
	durText := cloudWalletText(wallet)
	verify := cloudMihoyoWebVerify(cookieStr, cmap, game)

	result := map[string]any{
		"nickname": asStr(legacy["nickname"]), "game_uid": asStr(legacy["game_uid"]),
		"level": legacy["level"], "region": asStr(legacy["region"]),
		"role_count": legacy["role_count"], "verify_msg": verify.Msg,
	}
	for k, v := range cloudWalletFields(wallet) {
		result[k] = v
	}
	finish := func(valid bool, head string) map[string]any {
		result["valid"] = valid
		result["msg"] = strings.TrimSpace(head + " " + durText)
		return result
	}
	if verify.State != nil && *verify.State {
		return finish(true, "Cookie有效")
	}
	if verify.State != nil && !*verify.State {
		return finish(false, "Cookie无效")
	}
	if lv, ok := legacy["valid"].(bool); ok && lv {
		if comboToken == "" {
			return finish(false, "未抓取到游戏凭证 combo_token，请先进入云游戏再抓取")
		}
		if !cloudBool(wallet["ok"]) || wallet["free_duration"] == nil {
			msg := ""
			if cloudBool(wallet["expired"]) {
				msg = "云游戏凭证已失效，请重新抓取"
			} else {
				wm := asStr(wallet["msg"])
				if wm == "" {
					wm = "接口未返回时长"
				}
				msg = "未获取到剩余免费时长：" + wm
			}
			return finish(false, msg)
		}
		return finish(true, "Cookie有效")
	}
	if lv, ok := legacy["valid"].(bool); ok && !lv {
		reason := asStr(legacy["msg"])
		if reason != "" {
			return finish(false, "Cookie无效（"+reason+"）")
		}
		return finish(false, "Cookie无效")
	}
	result["valid"] = nil
	result["msg"] = asStr(legacy["msg"])
	if result["msg"] == "" {
		result["msg"] = "无法确定登录态"
	}
	return result
}

// ---------- 「在玩」会话（简化版 presence）----------

type cloudPresenceEntry struct {
	game  string
	uid   string
	until time.Time
}

var (
	cloudPresenceMu sync.Mutex
	cloudPresence   = map[int64]cloudPresenceEntry{}
)

func cloudNoteCloudLogin(userID int64, game, uid string) {
	if game != "genshin" && game != "starrail" {
		return
	}
	var row map[string]any
	if uid != "" {
		row = queryMap("SELECT game_uid, combo_token FROM cloud_cookies WHERE user_id=? AND game=? AND game_uid=?", userID, game, uid)
	}
	if row == nil {
		row = queryMap("SELECT game_uid, combo_token FROM cloud_cookies WHERE user_id=? AND game=? ORDER BY updated_at DESC, id DESC LIMIT 1", userID, game)
	}
	if row == nil || asStr(row["combo_token"]) == "" {
		return
	}
	g := asStr(row["game_uid"])
	now := time.Now()
	cloudPresenceMu.Lock()
	defer cloudPresenceMu.Unlock()
	if cur, ok := cloudPresence[userID]; ok && cur.until.After(now) && cur.game == game && cur.uid == g {
		cur.until = now.Add(3 * time.Hour)
		cloudPresence[userID] = cur
		return
	}
	cloudPresence[userID] = cloudPresenceEntry{game: game, uid: g, until: now.Add(3 * time.Hour)}
}

func cloudNotePlaying(userID int64, game, uid string) {
	if game == "" {
		return
	}
	g := uid
	var row map[string]any
	if uid != "" {
		row = queryMap("SELECT game_uid FROM cloud_cookies WHERE user_id=? AND game=? AND game_uid=?", userID, game, uid)
	}
	if row == nil {
		row = queryMap("SELECT game_uid FROM cloud_cookies WHERE user_id=? AND game=? ORDER BY updated_at DESC, id DESC LIMIT 1", userID, game)
	}
	if row != nil && asStr(row["game_uid"]) != "" {
		g = asStr(row["game_uid"])
	}
	cloudPresenceMu.Lock()
	cloudPresence[userID] = cloudPresenceEntry{game: game, uid: g, until: time.Now().Add(90 * time.Second)}
	cloudPresenceMu.Unlock()
}

func cloudNoteStopped(userID int64, game string) {
	cloudPresenceMu.Lock()
	defer cloudPresenceMu.Unlock()
	if cur, ok := cloudPresence[userID]; ok {
		if game == "" || cur.game == game {
			delete(cloudPresence, userID)
		}
	}
}

func cloudPlayerOf(game, uid string, excludeUser int64) map[string]any {
	if game == "" {
		return nil
	}
	now := time.Now()
	found := int64(0)
	cloudPresenceMu.Lock()
	for userID, s := range cloudPresence {
		if userID == excludeUser || !s.until.After(now) || s.game != game {
			continue
		}
		if uid != "" && s.uid != uid {
			continue
		}
		found = userID
		break
	}
	cloudPresenceMu.Unlock()
	if found == 0 {
		return nil
	}
	row := queryMap("SELECT id, username, nickname FROM users WHERE id=?", found)
	return map[string]any{
		"user_id": found, "username": asStr(row["username"]), "nickname": asStr(row["nickname"]),
		"game": game, "game_name": cloudGameName(game), "uid": uid,
	}
}

// ---------- 上号日志 ----------

const cloudLoginDedupeS = 60

func cloudRecordLogin(userID int64, game, ip, uid string) {
	cloudNoteCloudLogin(userID, game, uid)
	now := nowS()
	execUpdate("UPDATE users SET last_login_at=? WHERE id=?", nowMs(), userID)
	last := queryMap("SELECT login_at FROM cloud_login_logs WHERE user_id=? AND game=? ORDER BY login_at DESC, id DESC LIMIT 1", userID, game)
	if last != nil && asInt(last["login_at"]) > 0 && now-asInt(last["login_at"]) < cloudLoginDedupeS {
		return
	}
	execSQL("INSERT INTO cloud_login_logs (user_id, game, login_at, client_ip) VALUES (?,?,?,?)", userID, game, now, ip)
}

// ---------- 上传 Cookie ----------

func cloudUploadHandler(a *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		var payload map[string]any
		if err := readJSON(r, &payload); err != nil {
			fail(w, 400, "请求数据格式错误")
			return
		}
		game := asStr(payload["game"])
		if game == "" {
			game = cloudDefaultGame
		}
		cookies := payload["cookies"]
		list, _ := cookies.([]any)
		comboToken := asStr(payload["combo_token"])
		if comboToken == "" {
			for _, item := range list {
				c, _ := item.(map[string]any)
				name := strings.ToLower(asStr(c["name"]))
				if name == "combo_token" || name == "x-rpc-combo_token" {
					comboToken = asStr(c["value"])
					break
				}
			}
		}
		if !cloudGameExists(game) {
			fail(w, 400, "未知游戏")
			return
		}
		if len(list) == 0 {
			fail(w, 400, "Cookie 数据为空")
			return
		}
		result := cloudCheckCookieValid(cookies, game, comboToken)
		_, builtin := cloudGames[game]
		// 客户端只在服务端判定不出来时才有发言权；服务端明确判定失效时不能被覆盖成「有效」。
		if v, _ := payload["valid"].(bool); v && !builtin {
			if rv, ok := result["valid"].(bool); !ok || rv {
				result["valid"] = true
				result["msg"] = "本地浏览器确认已登录"
			}
		}
		gameUID := strings.TrimSpace(asStr(result["game_uid"]))
		if len(gameUID) > 64 {
			gameUID = gameUID[:64]
		}
		// 上号器回传时可能只拿到非 httpOnly 的 Cookie（如 Trae 只剩 gfkadpd），
		// 这种残缺上传识别不出账号身份；同游戏已有记录时直接拒绝，避免生成空账号把真账号顶掉。
		if gameUID == "" {
			if existing := queryMap("SELECT id FROM cloud_cookies WHERE user_id = ? AND game = ? LIMIT 1",
				asInt(user["id"]), game); existing != nil {
				fail(w, 400, "未识别到账号身份，可能只回传了非登录 Cookie，请用能导出 httpOnly Cookie 的方式重新抓取")
				return
			}
		}
		blob, err := encryptBlob(a.cfg, cookies)
		if err != nil {
			fail(w, 500, "数据加密失败")
			return
		}
		now := nowS()
		// 有效 / 失效 / 未判定（如抖音缺签名、网络失败）三态入库，未判定存 NULL 而不是 0。
		var validVal any
		if v, ok := result["valid"].(bool); ok {
			if v {
				validVal = int64(1)
			} else {
				validVal = int64(0)
			}
		}
		execSQL("INSERT INTO cloud_cookies (user_id, game, game_uid, data, combo_token, updated_at, "+
			"valid, checked_at, nickname, free_duration, paid_duration, total_duration) VALUES (?,?,?,?,?,?,?,?,?,?,?,?) "+
			"ON CONFLICT(user_id, game, game_uid) DO UPDATE SET data=excluded.data, "+
			"combo_token=COALESCE(NULLIF(excluded.combo_token,''), cloud_cookies.combo_token), "+
			"updated_at=excluded.updated_at, valid=excluded.valid, checked_at=excluded.checked_at, "+
			"nickname=excluded.nickname, free_duration=excluded.free_duration, "+
			"paid_duration=excluded.paid_duration, total_duration=excluded.total_duration",
			asInt(user["id"]), game, gameUID, blob, comboToken, now, validVal, now,
			asStr(result["nickname"]), result["free_duration"], result["paid_duration"], result["total_duration"])
		execUpdate("UPDATE cloud_games SET visible=1 WHERE game_key=? AND visible=0", game)

		var valid any
		if v, ok := result["valid"].(bool); ok {
			valid = v
		}
		okJSON(w, map[string]any{
			"ok": true, "msg": "上传成功", "valid": valid,
			"nickname": asStr(result["nickname"]), "uid": gameUID, "detail": asStr(result["msg"]),
		})
	}
}

// ---------- 内部转发：让旧 6966 上号器服务跨库同步 ----------

func cloudRelayKey(cfg *Config) string {
	if k := strings.TrimSpace(os.Getenv("CLOUD_RELAY_KEY")); k != "" {
		return k
	}
	raw, err := os.ReadFile(filepath.Join(cfg.DataDir, "cloud_relay.key"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

func cloudLoadUserMap(cfg *Config) map[string]any {
	out := map[string]any{}
	raw, err := os.ReadFile(filepath.Join(cfg.DataDir, "cloud_user_map.json"))
	if err != nil {
		return out
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) == nil && m != nil {
		return m
	}
	return out
}

func cloudEnsureUser(username, nickname string) map[string]any {
	if len(username) > 32 {
		username = username[:32]
	}
	if username == "" {
		return nil
	}
	if row := queryMap("SELECT * FROM users WHERE username = ?", username); row != nil {
		return row
	}
	nick := nickname
	if nick == "" {
		nick = username
	}
	if len(nick) > 20 {
		nick = nick[:20]
	}
	uid := execSQL("INSERT INTO users (username, password_hash, nickname, created_at) VALUES (?,?,?,?)",
		username, "relay$"+randomHex(24), nick, nowMs())
	if uid == 0 {
		return nil
	}
	return queryMap("SELECT * FROM users WHERE id = ?", uid)
}

func cloudRelayHandler(a *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key := cloudRelayKey(a.cfg)
		if key == "" || r.Header.Get("x-relay-key") != key {
			fail(w, 403, "forbidden")
			return
		}
		host := r.RemoteAddr
		if h, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
			host = h
		}
		if host != "127.0.0.1" && host != "::1" {
			fail(w, 403, "forbidden")
			return
		}
		var payload map[string]any
		if err := readJSON(r, &payload); err != nil {
			fail(w, 400, "请求数据格式错误")
			return
		}
		game := asStr(payload["game"])
		if _, ok := cloudGames[game]; !ok {
			fail(w, 400, "未知游戏")
			return
		}
		cookies, _ := payload["cookies"].([]any)
		if len(cookies) == 0 {
			fail(w, 400, "Cookie 数据为空")
			return
		}
		srcUser := strings.TrimSpace(asStr(payload["username"]))
		target := srcUser
		if mapped := asStr(cloudLoadUserMap(a.cfg)[srcUser]); mapped != "" {
			target = strings.TrimSpace(mapped)
		}
		user := cloudEnsureUser(target, srcUser)
		if user == nil {
			fail(w, 400, "无法确定目标用户")
			return
		}
		var validVal any
		if v, ok := payload["valid"].(bool); ok {
			if v {
				validVal = 1
			} else {
				validVal = 0
			}
		}
		gameUID := strings.TrimSpace(asStr(payload["game_uid"]))
		if len(gameUID) > 64 {
			gameUID = gameUID[:64]
		}
		now := nowS()
		blob, err := encryptBlob(a.cfg, cookies)
		if err != nil {
			fail(w, 500, "数据加密失败")
			return
		}
		execSQL("INSERT INTO cloud_cookies (user_id, game, game_uid, data, combo_token, updated_at, valid, "+
			"checked_at, nickname, free_duration, paid_duration, total_duration) VALUES (?,?,?,?,?,?,?,?,?,?,?,?) "+
			"ON CONFLICT(user_id, game, game_uid) DO UPDATE SET data=excluded.data, "+
			"combo_token=COALESCE(NULLIF(excluded.combo_token,''), cloud_cookies.combo_token), "+
			"updated_at=excluded.updated_at, valid=excluded.valid, checked_at=excluded.checked_at, "+
			"nickname=excluded.nickname, free_duration=excluded.free_duration, "+
			"paid_duration=excluded.paid_duration, total_duration=excluded.total_duration",
			asInt(user["id"]), game, gameUID, blob, asStr(payload["combo_token"]), now, validVal, now,
			asStr(payload["nickname"]), payload["free_duration"], payload["paid_duration"], payload["total_duration"])
		okJSON(w, map[string]any{"ok": true, "userId": asInt(user["id"]),
			"username": asStr(user["username"]), "uid": gameUID})
	}
}

// ---------- 下载 / 删除自己的云账号 ----------

func cloudDownloadHandler(a *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		q := r.URL.Query()
		game := q.Get("game")
		if game == "" {
			game = "genshin"
		}
		uid := strings.TrimSpace(q.Get("uid"))
		ownerID := asInt(user["id"])
		if o := q.Get("owner"); o != "" {
			if v, err := strconv.ParseInt(o, 10, 64); err == nil && v != 0 {
				ownerID = v
			}
		}
		if ownerID != asInt(user["id"]) {
			if uid == "" {
				fail(w, 400, "分享账号必须指定 UID")
				return
			}
			shared := queryMap("SELECT 1 FROM cloud_shares WHERE owner_id=? AND target_id=? AND game=? AND game_uid=?",
				ownerID, asInt(user["id"]), game, uid)
			if shared == nil {
				fail(w, 403, "该账号未分享给你")
				return
			}
		}
		var row map[string]any
		if uid != "" {
			row = queryMap("SELECT data, combo_token, updated_at, game_uid FROM cloud_cookies WHERE user_id=? AND game=? AND game_uid=?",
				ownerID, game, uid)
		} else {
			// 没指定 uid 时优先取身份明确且有效的账号，避免残缺上传的空账号把真账号顶掉。
			row = queryMap("SELECT data, combo_token, updated_at, game_uid FROM cloud_cookies "+
				"WHERE user_id=? AND game=? AND game_uid<>'' AND valid=1 ORDER BY updated_at DESC, id DESC LIMIT 1",
				ownerID, game)
			if row == nil {
				row = queryMap("SELECT data, combo_token, updated_at, game_uid FROM cloud_cookies WHERE user_id=? AND game=? "+
					"ORDER BY updated_at DESC, id DESC LIMIT 1", ownerID, game)
			}
		}
		if row == nil {
			fail(w, 404, "该账号尚未上传该游戏的 Cookie")
			return
		}
		cookies, err := decryptBlob(a.cfg, []byte(asStr(row["data"])))
		if err != nil {
			fail(w, 500, "数据解密失败")
			return
		}
		gu := asStr(row["game_uid"])
		if gu == "" {
			gu = uid
		}
		cloudRecordLogin(asInt(user["id"]), game, clientIP(r), gu)
		okJSON(w, map[string]any{
			"ok": true, "cookies": cookies, "combo_token": asStr(row["combo_token"]),
			"game_uid": asStr(row["game_uid"]), "owner_id": ownerID, "updated_at": row["updated_at"],
		})
	}
}

func cloudDeleteMyHandler(a *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		q := r.URL.Query()
		game := q.Get("game")
		if game == "" {
			game = "genshin"
		}
		uid := strings.TrimSpace(q.Get("uid"))
		userID := asInt(user["id"])
		var deleted int64
		if uid != "" {
			deleted = execUpdate("DELETE FROM cloud_cookies WHERE user_id=? AND game=? AND game_uid=?", userID, game, uid)
		} else {
			row := queryMap("SELECT id, game_uid FROM cloud_cookies WHERE user_id=? AND game=? ORDER BY updated_at DESC, id DESC LIMIT 1",
				userID, game)
			if row != nil {
				deleted = execUpdate("DELETE FROM cloud_cookies WHERE id=? AND user_id=?", asInt(row["id"]), userID)
				uid = asStr(row["game_uid"])
			}
		}
		if deleted == 0 {
			fail(w, 404, "没有找到要删除的云账号")
			return
		}
		execUpdate("DELETE FROM cloud_shares WHERE owner_id=? AND game=? AND game_uid=?", userID, game, uid)
		okJSON(w, map[string]any{"ok": true, "deleted": deleted})
	}
}

// ---------- 云账号分享 ----------

func cloudOwnedAccount(userID int64, game, uid string) map[string]any {
	if uid == "" {
		return nil
	}
	return queryMap("SELECT id FROM cloud_cookies WHERE user_id=? AND game=? AND game_uid=?", userID, game, uid)
}

func cloudShareUsersHandler(a *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		rows := queryMaps("SELECT id, username, nickname, avatar FROM users WHERE id<>? AND is_active=1 AND is_ai=0 ORDER BY id ASC",
			asInt(user["id"]))
		okJSON(w, map[string]any{"ok": true, "users": rows})
	}
}

func cloudShareTargetsHandler(a *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		q := r.URL.Query()
		game, uid := q.Get("game"), q.Get("uid")
		if uid == "" {
			fail(w, 400, "缺少 UID")
			return
		}
		if cloudOwnedAccount(asInt(user["id"]), game, uid) == nil {
			fail(w, 404, "账号不存在")
			return
		}
		rows := queryMaps("SELECT u.id, u.username, u.nickname, u.avatar FROM cloud_shares s "+
			"JOIN users u ON u.id=s.target_id WHERE s.owner_id=? AND s.game=? AND s.game_uid=? ORDER BY u.id ASC",
			asInt(user["id"]), game, uid)
		okJSON(w, map[string]any{"ok": true, "users": rows})
	}
}

func cloudSaveShareHandler(a *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		var payload map[string]any
		if err := readJSON(r, &payload); err != nil {
			fail(w, 400, "请求数据格式错误")
			return
		}
		game := asStr(payload["game"])
		uid := asStr(payload["uid"])
		userID := asInt(user["id"])
		if uid == "" {
			fail(w, 400, "缺少 UID")
			return
		}
		if cloudOwnedAccount(userID, game, uid) == nil {
			fail(w, 404, "账号不存在")
			return
		}
		seen := map[int64]bool{}
		ids := []int64{}
		if raw, ok := payload["user_ids"].([]any); ok {
			for _, val := range raw {
				tid := asInt(val)
				if tid != 0 && tid != userID && !seen[tid] {
					seen[tid] = true
					ids = append(ids, tid)
				}
			}
		}
		validIDs := []int64{}
		if len(ids) > 0 {
			placeholders := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
			args := make([]any, len(ids))
			for i, id := range ids {
				args[i] = id
			}
			for _, row := range queryMaps("SELECT id FROM users WHERE id IN ("+placeholders+") AND is_active=1 AND is_ai=0", args...) {
				validIDs = append(validIDs, asInt(row["id"]))
			}
		}
		execUpdate("DELETE FROM cloud_shares WHERE owner_id=? AND game=? AND game_uid=?", userID, game, uid)
		now := nowS()
		for _, tid := range validIDs {
			execSQL("INSERT OR IGNORE INTO cloud_shares (owner_id, game, game_uid, target_id, created_at) VALUES (?,?,?,?,?)",
				userID, game, uid, tid, now)
		}
		users := []map[string]any{}
		if len(validIDs) > 0 {
			placeholders := strings.TrimSuffix(strings.Repeat("?,", len(validIDs)), ",")
			args := make([]any, len(validIDs))
			for i, id := range validIDs {
				args[i] = id
			}
			users = queryMaps("SELECT id, username, nickname, avatar FROM users WHERE id IN ("+placeholders+") ORDER BY id ASC", args...)
		}
		okJSON(w, map[string]any{"ok": true, "count": len(validIDs), "users": users})
	}
}

// ---------- 上号 / 在玩状态上报 ----------

func cloudReportLoginHandler(a *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		var payload map[string]any
		_ = readJSON(r, &payload)
		game := asStr(payload["game"])
		if game == "" {
			game = "genshin"
		}
		uid := strings.TrimSpace(asStr(payload["uid"]))
		cloudRecordLogin(asInt(user["id"]), game, clientIP(r), uid)
		a.hub.broadcastOnline()
		okJSON(w, map[string]any{"ok": true})
	}
}

func cloudReportPlayHandler(a *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		var payload map[string]any
		_ = readJSON(r, &payload)
		game := asStr(payload["game"])
		if game == "" {
			game = "genshin"
		}
		cloudNotePlaying(asInt(user["id"]), game, strings.TrimSpace(asStr(payload["uid"])))
		a.hub.broadcastOnline()
		okJSON(w, map[string]any{"ok": true})
	}
}

func cloudReportStopHandler(a *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		var payload map[string]any
		_ = readJSON(r, &payload)
		cloudNoteStopped(asInt(user["id"]), strings.TrimSpace(asStr(payload["game"])))
		a.hub.broadcastOnline()
		okJSON(w, map[string]any{"ok": true})
	}
}

func cloudReportSteamHandler(a *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireUser(w, r); !ok {
			return
		}
		var payload map[string]any
		_ = readJSON(r, &payload)
		// Steam 进程状态只影响 presence；简化实现下直接刷新在线快照。
		a.hub.broadcastOnline()
		okJSON(w, map[string]any{"ok": true})
	}
}

func cloudPlayingHandler(a *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		q := r.URL.Query()
		game, uid := q.Get("game"), q.Get("uid")
		if game == "" {
			fail(w, 400, "缺少游戏")
			return
		}
		player := cloudPlayerOf(game, uid, asInt(user["id"]))
		okJSON(w, map[string]any{"ok": true, "playing": player})
	}
}

// ---------- 检测有效性 ----------

func cloudCheckHandler(a *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		var payload map[string]any
		if err := readJSON(r, &payload); err != nil {
			fail(w, 400, "请求数据格式错误")
			return
		}
		game := asStr(payload["game"])
		if game == "" {
			game = "genshin"
		}
		uid := strings.TrimSpace(asStr(payload["uid"]))
		userID := asInt(user["id"])
		var row map[string]any
		if uid != "" {
			row = queryMap("SELECT id, data, combo_token, game_uid, nickname FROM cloud_cookies WHERE user_id=? AND game=? AND game_uid=?",
				userID, game, uid)
		} else {
			row = queryMap("SELECT id, data, combo_token, game_uid, nickname FROM cloud_cookies WHERE user_id=? AND game=? "+
				"ORDER BY updated_at DESC, id DESC LIMIT 1", userID, game)
		}
		if row == nil {
			fail(w, 404, "尚未上传该游戏 Cookie")
			return
		}
		cookies, err := decryptBlob(a.cfg, []byte(asStr(row["data"])))
		if err != nil {
			fail(w, 500, "数据解密失败")
			return
		}
		result := cloudCheckCookieValid(cookies, game, asStr(row["combo_token"]))
		var validState any
		if v, ok := result["valid"].(bool); ok {
			if v {
				validState = 1
			} else {
				validState = 0
			}
		}
		gu := asStr(result["game_uid"])
		if gu == "" {
			gu = asStr(row["game_uid"])
		}
		nick := asStr(result["nickname"])
		if nick == "" {
			nick = asStr(row["nickname"])
		}
		execSQL("UPDATE cloud_cookies SET valid=?, checked_at=?, game_uid=?, nickname=?, free_duration=?, "+
			"paid_duration=?, total_duration=? WHERE id=?",
			validState, nowS(), gu, nick, result["free_duration"], result["paid_duration"], result["total_duration"], asInt(row["id"]))
		out := map[string]any{"ok": true}
		for k, v := range result {
			out[k] = v
		}
		okJSON(w, out)
	}
}

// ---------- 我的云账号 ----------

func cloudMyHandler(a *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		includeShared := asInt(r.URL.Query().Get("include_shared")) == 1
		userID := asInt(user["id"])
		rows := queryMaps("SELECT game, updated_at, valid, checked_at, nickname, game_uid, free_duration, paid_duration, "+
			"total_duration, data FROM cloud_cookies WHERE user_id=? ORDER BY game, updated_at DESC, id DESC", userID)
		names := cloudGameNameMap()

		build := func(row map[string]any, ownerID int64, ownerName, ownerUsername string, shared bool) map[string]any {
			item := map[string]any{}
			for k, v := range row {
				if k == "data" || k == "owner_nickname" {
					continue
				}
				item[k] = v
			}
			game := asStr(item["game"])
			item["game_name"] = names[game]
			if item["game_name"] == "" {
				item["game_name"] = game
			}
			item["shared"] = shared
			item["owner_id"] = ownerID
			item["owner_name"] = ownerName
			item["owner_username"] = ownerUsername
			if item["paid_duration"] == nil {
				free, total := item["free_duration"], item["total_duration"]
				if free != nil && total != nil {
					d := asInt(total) - asInt(free)
					if d < 0 {
						d = 0
					}
					item["paid_duration"] = d
				}
			}
			return item
		}

		out := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			out = append(out, build(row, 0, "", "", false))
		}
		if includeShared {
			sharedRows := queryMaps("SELECT c.game, c.updated_at, c.valid, c.checked_at, c.nickname, c.game_uid, "+
				"c.free_duration, c.paid_duration, c.total_duration, c.data, c.user_id AS owner_id, "+
				"u.username AS owner_username, u.nickname AS owner_nickname FROM cloud_shares s "+
				"JOIN cloud_cookies c ON c.user_id=s.owner_id AND c.game=s.game AND c.game_uid=s.game_uid "+
				"JOIN users u ON u.id=s.owner_id WHERE s.target_id=? ORDER BY c.game, c.updated_at DESC, c.id DESC", userID)
			for _, row := range sharedRows {
				ownerID := asInt(row["owner_id"])
				ownerNick := asStr(row["owner_nickname"])
				ownerUsername := asStr(row["owner_username"])
				ownerName := ownerNick
				if ownerName == "" {
					ownerName = ownerUsername
				}
				if ownerName == "" {
					ownerName = fmt.Sprintf("用户%d", ownerID)
				}
				out = append(out, build(row, ownerID, ownerName, ownerUsername, true))
			}
		}
		okJSON(w, map[string]any{"ok": true, "games": out})
	}
}

// ---------- 游戏列表 / 新增自定义游戏 ----------

func cloudListGamesHandler(a *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		cloudSeedBuiltinGames()
		userID := asInt(user["id"])
		rows := queryMaps("SELECT game_key, name, url, vendor, builtin, visible, created_by FROM cloud_games "+
			"WHERE visible=1 OR created_by=? ORDER BY builtin DESC, id", userID)
		games := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			vendor := asStr(row["vendor"])
			if vendor == "" {
				vendor = "custom"
			}
			games = append(games, map[string]any{
				"key": asStr(row["game_key"]), "name": asStr(row["name"]), "url": asStr(row["url"]),
				"vendor": vendor, "builtin": asBool(row["builtin"]), "visible": asBool(row["visible"]),
				"mine": asInt(row["created_by"]) == userID,
			})
		}
		okJSON(w, map[string]any{"ok": true, "games": games})
	}
}

func cloudCreateGameHandler(a *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		var payload map[string]any
		if err := readJSON(r, &payload); err != nil {
			fail(w, 400, "请求数据格式错误")
			return
		}
		name := strings.TrimSpace(asStr(payload["name"]))
		if len([]rune(name)) > 40 {
			name = string([]rune(name)[:40])
		}
		gameURL := cloudNormalizeURL(asStr(payload["url"]))
		if name == "" {
			fail(w, 400, "游戏名不能为空")
			return
		}
		if gameURL == "" {
			fail(w, 400, "请填写游戏地址")
			return
		}
		if !strings.Contains(gameURL, "://") {
			fail(w, 400, "地址格式不正确")
			return
		}
		cloudSeedBuiltinGames()
		existing := queryMap("SELECT game_key, visible, created_by FROM cloud_games WHERE name=?", name)
		if existing != nil {
			okJSON(w, map[string]any{"ok": true, "key": asStr(existing["game_key"]),
				"existing": true, "visible": asBool(existing["visible"])})
			return
		}
		gameKey := "custom_" + randomHex(16)[:12]
		execSQL("INSERT INTO cloud_games (game_key, name, url, vendor, biz, builtin, visible, created_by, created_at) "+
			"VALUES (?,?,?,?,?,0,0,?,?)", gameKey, name, gameURL, "custom", "", asInt(user["id"]), nowS())
		okJSON(w, map[string]any{"ok": true, "key": gameKey, "existing": false, "visible": false})
	}
}

// ---------- PushPlus 绑定与到期提醒 ----------

const (
	pushplusOpenAPI      = "https://www.pushplus.plus/api/open"
	pushplusAccessKeyAPI = "https://www.pushplus.plus/api/common/openApi/getAccessKey"
	pushplusSendAPI      = "https://www.pushplus.plus/send"
	pushplusQRTTL        = 600
	pushplusAccessSafe   = 300
)

var (
	pushAccessMu     sync.Mutex
	pushAccessKey    string
	pushAccessExpire int64
)

func cloudPushConfig() map[string]any {
	raw := getSetting("push_config")
	if raw == "" {
		return map[string]any{}
	}
	var cfg map[string]any
	if json.Unmarshal([]byte(raw), &cfg) == nil && cfg != nil {
		return cfg
	}
	return map[string]any{}
}

func cloudPushConfigured() bool {
	cfg := cloudPushConfig()
	return strings.TrimSpace(asStr(cfg["token"])) != "" && strings.TrimSpace(asStr(cfg["secretKey"])) != ""
}

func cloudPushGetAccessKey(force bool) (string, error) {
	cfg := cloudPushConfig()
	token := strings.TrimSpace(asStr(cfg["token"]))
	secret := strings.TrimSpace(asStr(cfg["secretKey"]))
	if token == "" || secret == "" {
		return "", fmt.Errorf("管理员尚未配置 PushPlus Token / SecretKey")
	}
	now := time.Now().Unix()
	pushAccessMu.Lock()
	defer pushAccessMu.Unlock()
	if !force && pushAccessKey != "" && now < pushAccessExpire-pushplusAccessSafe {
		return pushAccessKey, nil
	}
	body, _ := json.Marshal(map[string]any{"token": token, "secretKey": secret})
	req, _ := http.NewRequest(http.MethodPost, pushplusAccessKeyAPI, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := cloudJSONDo(req, 12*time.Second)
	if err != nil {
		return "", fmt.Errorf("获取 AccessKey 失败：%v", err)
	}
	if asInt(resp["code"]) != 200 {
		msg := asStr(resp["msg"])
		if msg == "" {
			msg = "获取 AccessKey 失败"
		}
		detail := strings.TrimSpace(asStr(resp["data"]))
		if detail != "" && !strings.Contains(msg, detail) {
			msg += "（" + detail + "）"
		}
		return "", fmt.Errorf("%s；请确认已开启开放接口，且服务器 IP 在安全 IP 列表中", msg)
	}
	data, _ := resp["data"].(map[string]any)
	key := strings.TrimSpace(asStr(data["accessKey"]))
	if key == "" {
		return "", fmt.Errorf("PushPlus 未返回 AccessKey")
	}
	expires := asInt(data["expiresIn"])
	if expires <= 0 {
		expires = 7200
	}
	pushAccessKey = key
	pushAccessExpire = now + expires
	return key, nil
}

func cloudPushCreateQR(userID int64) (map[string]any, error) {
	if !cloudPushConfigured() {
		return nil, fmt.Errorf("管理员尚未启用 PushPlus 推送（需要 Token + SecretKey）")
	}
	nonce := randomHex(16)
	now := nowS()
	execUpdate("DELETE FROM push_bind_nonces WHERE user_id = ? OR expires_at < ?", userID, now)
	execSQL("INSERT INTO push_bind_nonces (nonce, user_id, created_at, expires_at) VALUES (?,?,?,?)",
		nonce, userID, now, now+pushplusQRTTL)
	key, err := cloudPushGetAccessKey(false)
	if err != nil {
		execUpdate("DELETE FROM push_bind_nonces WHERE nonce = ?", nonce)
		return nil, err
	}
	q := url.Values{}
	q.Set("content", nonce)
	q.Set("second", strconv.Itoa(pushplusQRTTL))
	q.Set("scanCount", "1")
	req, _ := http.NewRequest(http.MethodGet, pushplusOpenAPI+"/friend/getQrCode?"+q.Encode(), nil)
	req.Header.Set("access-key", key)
	resp, err := cloudJSONDo(req, 12*time.Second)
	if err != nil {
		execUpdate("DELETE FROM push_bind_nonces WHERE nonce = ?", nonce)
		return nil, fmt.Errorf("生成二维码失败：%v", err)
	}
	if asInt(resp["code"]) != 200 {
		execUpdate("DELETE FROM push_bind_nonces WHERE nonce = ?", nonce)
		msg := asStr(resp["msg"])
		if msg == "" {
			msg = "生成二维码失败"
		}
		return nil, fmt.Errorf("%s", msg)
	}
	data, _ := resp["data"].(map[string]any)
	qrURL := strings.TrimSpace(asStr(data["qrCodeImgUrl"]))
	if qrURL == "" {
		execUpdate("DELETE FROM push_bind_nonces WHERE nonce = ?", nonce)
		return nil, fmt.Errorf("PushPlus 未返回二维码图片地址")
	}
	return map[string]any{"nonce": nonce, "url": qrURL, "expiresIn": pushplusQRTTL}, nil
}

func cloudPushHandleCallback(a *App, payload map[string]any) {
	if asStr(payload["event"]) != "add_friend" {
		return
	}
	nonce := strings.TrimSpace(asStr(payload["qrCode"]))
	info, _ := payload["friendInfo"].(map[string]any)
	token := strings.TrimSpace(asStr(info["token"]))
	if nonce == "" || token == "" {
		return
	}
	row := queryMap("SELECT * FROM push_bind_nonces WHERE nonce = ?", nonce)
	now := nowS()
	if row == nil || asInt(row["expires_at"]) < now {
		return
	}
	execUpdate("DELETE FROM push_bind_nonces WHERE nonce = ?", nonce)
	blob, err := encryptBlob(a.cfg, token)
	if err != nil {
		return
	}
	nickname := strings.TrimSpace(asStr(info["nickName"]))
	if len([]rune(nickname)) > 64 {
		nickname = string([]rune(nickname)[:64])
	}
	execSQL("INSERT INTO push_bindings (user_id, friend_token, nickname, enabled, bound_at, updated_at) "+
		"VALUES (?,?,?,?,?,?) ON CONFLICT(user_id) DO UPDATE SET friend_token=excluded.friend_token, "+
		"nickname=excluded.nickname, enabled=1, updated_at=excluded.updated_at",
		asInt(row["user_id"]), blob, nickname, 1, now, now)
}

func cloudPushStatus(userID int64) map[string]any {
	row := queryMap("SELECT nickname, enabled, bound_at FROM push_bindings WHERE user_id = ?", userID)
	return map[string]any{
		"configured": cloudPushConfigured(),
		"bound":      row != nil,
		"enabled":    row != nil && asBool(row["enabled"]),
		"nickname":   asStr(row["nickname"]),
		"boundAt":    asInt(row["bound_at"]),
	}
}

func cloudPushFriendToken(a *App, userID int64) string {
	row := queryMap("SELECT friend_token FROM push_bindings WHERE user_id = ? AND enabled = 1", userID)
	if row == nil {
		return ""
	}
	v, err := decryptBlob(a.cfg, []byte(asStr(row["friend_token"])))
	if err != nil {
		return ""
	}
	return asStr(v)
}

func cloudPushSendToUser(a *App, userID int64, title, contentHTML string) bool {
	cfg := cloudPushConfig()
	token := strings.TrimSpace(asStr(cfg["token"]))
	friend := cloudPushFriendToken(a, userID)
	if token == "" || friend == "" {
		return false
	}
	body, _ := json.Marshal(map[string]any{
		"token": token, "to": friend, "title": title, "content": contentHTML, "template": "html",
	})
	req, _ := http.NewRequest(http.MethodPost, pushplusSendAPI, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := cloudJSONDo(req, 12*time.Second)
	if err != nil {
		log.Printf("PushPlus 推送异常：%v", err)
		return false
	}
	if asInt(resp["code"]) != 200 {
		log.Printf("PushPlus 推送失败：%s", asStr(resp["msg"]))
		return false
	}
	return true
}

func cloudPushNotifyExpired(a *App, userID int64, gameName, account string) {
	title := "云游戏账号失效提醒"
	content := "<b>云游戏 Cookie 已失效</b><br>" +
		"游戏：" + html.EscapeString(orDefault(gameName, "未知游戏")) + "<br>" +
		"账号：" + html.EscapeString(orDefault(account, "未命名账号")) + "<br><br>" +
		"请打开 SteamEYA 客户端 → 云游戏，重新更新 Cookie 后再上号。"
	cloudPushSendToUser(a, userID, title, content)
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func cloudPushNotifyExpiredAsync(a *App, userID int64, gameName, account string) {
	go cloudPushNotifyExpired(a, userID, gameName, account)
}

// ---------- PushPlus HTTP 接口 ----------

func cloudExpiryStatusHandler(a *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		out := map[string]any{"ok": true}
		for k, v := range cloudPushStatus(asInt(user["id"])) {
			out[k] = v
		}
		okJSON(w, out)
	}
}

func cloudExpiryQRHandler(a *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		data, err := cloudPushCreateQR(asInt(user["id"]))
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		out := map[string]any{"ok": true}
		for k, v := range data {
			out[k] = v
		}
		okJSON(w, out)
	}
}

func cloudExpiryEnabledHandler(a *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		var payload map[string]any
		_ = readJSON(r, &payload)
		enabled := int64(0)
		if cloudBool(payload["enabled"]) {
			enabled = 1
		}
		if execUpdate("UPDATE push_bindings SET enabled = ?, updated_at = ? WHERE user_id = ?",
			enabled, nowS(), asInt(user["id"])) == 0 {
			fail(w, 404, "尚未绑定推送")
			return
		}
		out := map[string]any{"ok": true}
		for k, v := range cloudPushStatus(asInt(user["id"])) {
			out[k] = v
		}
		okJSON(w, out)
	}
}

func cloudExpiryUnbindHandler(a *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		execUpdate("DELETE FROM push_bindings WHERE user_id = ?", asInt(user["id"]))
		out := map[string]any{"ok": true}
		for k, v := range cloudPushStatus(asInt(user["id"])) {
			out[k] = v
		}
		okJSON(w, out)
	}
}

func cloudExpiryTestHandler(a *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		content := "<b>绑定成功</b><br>这是一条测试消息。之后云游戏 Cookie 被每日检测判定为失效时，会通过微信提醒你。"
		if !cloudPushSendToUser(a, asInt(user["id"]), "推送绑定测试", content) {
			fail(w, 400, "推送失败：请确认已扫码绑定，且管理员已配置 PushPlus")
			return
		}
		okJSON(w, map[string]any{"ok": true})
	}
}

func cloudPushplusCallbackHandler(a *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		_ = readJSON(r, &payload)
		cloudPushHandleCallback(a, payload)
		okJSON(w, map[string]any{"code": 200, "msg": "success"})
	}
}

// ---------- 管理员：云游戏账号管理 ----------

func cloudAdminGamesHandler(a *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		admin, ok := a.requireAdmin(w, r)
		if !ok {
			return
		}
		cloudSeedBuiltinGames()
		rows := queryMaps("SELECT g.game_key, g.name, g.url, g.vendor, g.builtin, g.visible, g.created_by, g.created_at, " +
			"COALESCE(NULLIF(u.nickname,''), u.username, '') AS creator " +
			"FROM cloud_games g LEFT JOIN users u ON u.id = g.created_by ORDER BY g.builtin DESC, g.id")
		out := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			d := map[string]any{}
			for k, v := range row {
				d[k] = v
			}
			cnt := queryMap("SELECT COUNT(*) AS c FROM cloud_cookies WHERE game=?", asStr(row["game_key"]))
			d["cookie_count"] = asInt(cnt["c"])
			d["builtin"] = asBool(row["builtin"])
			d["visible"] = asBool(row["visible"])
			d["mine"] = asInt(row["created_by"]) == asInt(admin["id"])
			out = append(out, d)
		}
		okJSON(w, map[string]any{"ok": true, "games": out})
	}
}

func cloudAdminDeleteGameHandler(a *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		admin, ok := a.requireAdmin(w, r)
		if !ok {
			return
		}
		gameKey := r.PathValue("game_key")
		row := queryMap("SELECT game_key, name, builtin FROM cloud_games WHERE game_key=?", gameKey)
		if row == nil {
			fail(w, 404, "游戏不存在")
			return
		}
		if asBool(row["builtin"]) {
			fail(w, 400, "内置游戏不能删除")
			return
		}
		cnt := queryMap("SELECT COUNT(*) AS c FROM cloud_cookies WHERE game=?", gameKey)
		cookies := asInt(cnt["c"])
		execSQL("DELETE FROM cloud_cookies WHERE game=?", gameKey)
		execSQL("DELETE FROM cloud_games WHERE game_key=?", gameKey)
		execSQL("INSERT INTO logs (user_id, username, action, detail, ip_address, created_at) VALUES (?,?,?,?,?,?)",
			asInt(admin["id"]), asStr(admin["username"]), "delete_cloud_game",
			fmt.Sprintf("%s（%s），连带删除 %d 条云端 Cookie", asStr(row["name"]), gameKey, cookies),
			"", bjNow().Format("2006-01-02T15:04:05"))
		okJSON(w, map[string]any{"ok": true, "deleted_cookies": cookies})
	}
}

func cloudAdminStatsHandler(a *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		total := queryMap("SELECT COUNT(*) AS c FROM cloud_cookies")
		valid := queryMap("SELECT COUNT(*) AS c FROM cloud_cookies WHERE valid = 1")
		users := queryMap("SELECT COUNT(DISTINCT user_id) AS c FROM cloud_cookies")
		logs := queryMap("SELECT COUNT(*) AS c FROM cloud_login_logs")
		okJSON(w, map[string]any{
			"total": asInt(total["c"]), "valid": asInt(valid["c"]),
			"users": asInt(users["c"]), "logs": asInt(logs["c"]),
		})
	}
}

func cloudAdminAccountsHandler(a *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		rows := queryMaps("SELECT c.id, c.user_id, c.game, c.combo_token, c.updated_at, c.valid, c.checked_at, " +
			"c.game_uid, c.nickname, c.free_duration, c.paid_duration, c.total_duration, c.data, " +
			"COALESCE(NULLIF(u.nickname,''), u.username, '（已注销用户）') AS user_name, u.username " +
			"FROM cloud_cookies c LEFT JOIN users u ON u.id = c.user_id ORDER BY c.updated_at DESC")
		names := cloudGameNameMap()
		out := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			d := map[string]any{}
			for k, v := range row {
				if k == "data" || k == "combo_token" {
					continue
				}
				d[k] = v
			}
			game := asStr(row["game"])
			d["game_name"] = names[game]
			if d["game_name"] == "" {
				d["game_name"] = game
			}
			d["has_combo_token"] = strings.TrimSpace(asStr(row["combo_token"])) != ""
			out = append(out, d)
		}
		okJSON(w, map[string]any{"ok": true, "accounts": out})
	}
}

// cloudCheckAccountRow 检测一条 cloud_cookies 并回写状态；返回原始检测结果（含 valid_state）。
func cloudCheckAccountRow(a *App, row map[string]any) map[string]any {
	rowID := asInt(row["id"])
	prevValid := row["valid"]
	notified := asBool(row["expiry_notified"])
	cookies, err := decryptBlob(a.cfg, []byte(asStr(row["data"])))
	if err != nil {
		return map[string]any{"valid": nil, "msg": "数据解密失败", "valid_state": nil}
	}
	result := cloudCheckCookieValid(cookies, asStr(row["game"]), asStr(row["combo_token"]))
	var validVal any
	if v, ok := result["valid"].(bool); ok {
		if v {
			validVal = int64(1)
		} else {
			validVal = int64(0)
		}
	}
	gu := asStr(result["game_uid"])
	if gu == "" {
		gu = asStr(row["game_uid"])
	}
	nick := asStr(result["nickname"])
	if nick == "" {
		nick = asStr(row["nickname"])
	}
	if validVal == nil {
		execSQL("UPDATE cloud_cookies SET checked_at=?, game_uid=?, nickname=?, free_duration=?, "+
			"paid_duration=?, total_duration=? WHERE id=?",
			nowS(), gu, nick, result["free_duration"], result["paid_duration"], result["total_duration"], rowID)
	} else {
		execSQL("UPDATE cloud_cookies SET valid=?, checked_at=?, game_uid=?, nickname=?, free_duration=?, "+
			"paid_duration=?, total_duration=? WHERE id=?",
			validVal, nowS(), gu, nick, result["free_duration"], result["paid_duration"], result["total_duration"], rowID)
	}

	// 失效提醒只在「非失效 → 失效」的转折点推送一次。
	if asInt(validVal) == 1 {
		if notified {
			execUpdate("UPDATE cloud_cookies SET expiry_notified=0 WHERE id=?", rowID)
		}
	} else if validVal != nil && asInt(validVal) == 0 {
		prevIsZero := prevValid != nil && asInt(prevValid) == 0
		if !prevIsZero && !notified {
			execUpdate("UPDATE cloud_cookies SET expiry_notified=1 WHERE id=?", rowID)
			userID := asInt(row["user_id"])
			if userID != 0 {
				game := asStr(row["game"])
				account := nick
				if nick != "" && gu != "" {
					account = fmt.Sprintf("%s（UID %s）", nick, gu)
				} else if nick == "" {
					account = gu
				}
				cloudPushNotifyExpiredAsync(a, userID, cloudGameName(game), account)
			}
		}
	}
	result["valid_state"] = validVal
	return result
}

func cloudAdminCheckHandler(a *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		var payload map[string]any
		_ = readJSON(r, &payload)
		rowID := asInt(payload["id"])
		row := queryMap("SELECT * FROM cloud_cookies WHERE id = ?", rowID)
		if row == nil {
			fail(w, 404, "记录不存在")
			return
		}
		result := cloudCheckAccountRow(a, row)
		out := map[string]any{"ok": true, "id": rowID}
		for k, v := range result {
			out[k] = v
		}
		okJSON(w, out)
	}
}

// ---------- 定时检测设置 ----------

const cloudSettingDefaultAt = "04:30"

func cloudDailySettings() map[string]any {
	at := getSetting("cloud_daily_check_at")
	if at == "" {
		at = cloudSettingDefaultAt
	}
	return map[string]any{
		"daily_check_enabled": getSetting("cloud_daily_check_enabled") == "1",
		"daily_check_at":      at,
		"last_run":            getSetting("cloud_daily_check_last"),
	}
}

func cloudAdminSettingsGetHandler(a *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		out := map[string]any{"ok": true}
		for k, v := range cloudDailySettings() {
			out[k] = v
		}
		okJSON(w, out)
	}
}

func cloudAdminSettingsPutHandler(a *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		var payload map[string]any
		if err := readJSON(r, &payload); err != nil {
			fail(w, 400, "请求数据格式错误")
			return
		}
		if _, exists := payload["daily_check_enabled"]; exists {
			if cloudBool(payload["daily_check_enabled"]) {
				setSetting("cloud_daily_check_enabled", "1")
			} else {
				setSetting("cloud_daily_check_enabled", "0")
			}
		}
		at := strings.TrimSpace(asStr(payload["daily_check_at"]))
		if at != "" {
			parts := strings.Split(at, ":")
			hh, mm := -1, -1
			if len(parts) >= 2 {
				if h, err := strconv.Atoi(strings.TrimSpace(parts[0])); err == nil {
					hh = h
				}
				if m, err := strconv.Atoi(strings.TrimSpace(parts[1])); err == nil {
					mm = m
				}
			}
			if hh < 0 || hh >= 24 || mm < 0 || mm >= 60 {
				fail(w, 400, "时间格式应为 HH:MM")
				return
			}
			setSetting("cloud_daily_check_at", fmt.Sprintf("%02d:%02d", hh, mm))
		}
		out := map[string]any{"ok": true}
		for k, v := range cloudDailySettings() {
			out[k] = v
		}
		okJSON(w, out)
	}
}

// ---------- 管理员：删除 / 分配 / 用户列表 / 日志 ----------

func cloudAdminDeleteAccountHandler(a *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		rowID := asInt(r.PathValue("row_id"))
		row := queryMap("SELECT user_id, game, game_uid FROM cloud_cookies WHERE id = ?", rowID)
		if row == nil {
			fail(w, 404, "记录不存在")
			return
		}
		execSQL("DELETE FROM cloud_cookies WHERE id = ?", rowID)
		execUpdate("DELETE FROM cloud_shares WHERE owner_id=? AND game=? AND game_uid=?",
			asInt(row["user_id"]), asStr(row["game"]), asStr(row["game_uid"]))
		okJSON(w, map[string]any{"ok": true})
	}
}

func cloudAdminAssignHandler(a *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		rowID := asInt(r.PathValue("row_id"))
		row := queryMap("SELECT * FROM cloud_cookies WHERE id = ?", rowID)
		if row == nil {
			fail(w, 404, "记录不存在")
			return
		}
		var payload map[string]any
		_ = readJSON(r, &payload)
		userID := asInt(payload["user_id"])
		username := strings.TrimSpace(asStr(payload["username"]))
		var target map[string]any
		if userID != 0 {
			target = queryMap("SELECT * FROM users WHERE id = ?", userID)
		} else if username != "" {
			target = queryMap("SELECT * FROM users WHERE username = ?", username)
		}
		if target == nil {
			fail(w, 400, "指定的用户不存在")
			return
		}
		if asInt(target["id"]) == asInt(row["user_id"]) {
			okJSON(w, map[string]any{"ok": true, "user_id": asInt(target["id"]), "username": asStr(target["username"])})
			return
		}
		conflict := queryMap("SELECT id FROM cloud_cookies WHERE user_id = ? AND game = ? AND game_uid = ?",
			asInt(target["id"]), asStr(row["game"]), asStr(row["game_uid"]))
		if conflict != nil {
			fail(w, 409, "该用户已有同一游戏、同一 UID 的云端账号，请先删除或合并后再分配")
			return
		}
		execUpdate("UPDATE cloud_cookies SET user_id = ? WHERE id = ?", asInt(target["id"]), rowID)
		okJSON(w, map[string]any{"ok": true, "user_id": asInt(target["id"]), "username": asStr(target["username"])})
	}
}

func cloudAdminUsersHandler(a *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		rows := queryMaps("SELECT id, username, nickname, is_active FROM users ORDER BY id ASC")
		okJSON(w, map[string]any{"ok": true, "users": rows})
	}
}

func cloudAdminLogsHandler(a *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		rows := queryMaps("SELECT l.id, l.game, l.login_at, l.client_ip, " +
			"COALESCE(NULLIF(u.nickname,''), u.username, '（已注销用户）') AS user_name, u.username " +
			"FROM cloud_login_logs l LEFT JOIN users u ON u.id = l.user_id ORDER BY l.login_at DESC LIMIT 100")
		okJSON(w, map[string]any{"ok": true, "logs": rows})
	}
}

// ---------- 每日定时检测调度 ----------

func cloudSchedulerRunOnce(a *App) {
	rows := queryMaps("SELECT * FROM cloud_cookies ORDER BY id")
	for _, row := range rows {
		cloudCheckAccountRow(a, row)
		time.Sleep(time.Second)
	}
	setSetting("cloud_daily_check_last", bjNow().Format("2006-01-02 15:04"))
}

func cloudSchedulerLoop(a *App) {
	for {
		func() {
			defer func() {
				if rec := recover(); rec != nil {
					log.Printf("云游戏定时检测调度异常：%v", rec)
				}
			}()
			if getSetting("cloud_daily_check_enabled") != "1" {
				return
			}
			at := getSetting("cloud_daily_check_at")
			if at == "" {
				at = cloudSettingDefaultAt
			}
			hh, mm := 4, 30
			if parts := strings.Split(at, ":"); len(parts) >= 2 {
				if h, err := strconv.Atoi(strings.TrimSpace(parts[0])); err == nil {
					hh = h
				}
				if m, err := strconv.Atoi(strings.TrimSpace(parts[1])); err == nil {
					mm = m
				}
			}
			now := bjNow()
			target := time.Date(now.Year(), now.Month(), now.Day(), hh, mm, 0, 0, bjLoc)
			today := now.Format("2006-01-02")
			last := getSetting("cloud_daily_check_last")
			if !now.Before(target) && !strings.HasPrefix(last, today) {
				setSetting("cloud_daily_check_last", today+" 进行中")
				cloudSchedulerRunOnce(a)
			}
		}()
		time.Sleep(30 * time.Second)
	}
}

// ---------- 路由注册 ----------

func registerCloudRoutes(a *App) {
	// 用户端：游戏 / Cookie
	a.mux.HandleFunc("GET /api/cloud/games", cloudListGamesHandler(a))
	a.mux.HandleFunc("POST /api/cloud/games", cloudCreateGameHandler(a))
	a.mux.HandleFunc("POST /api/cloud/upload", cloudUploadHandler(a))
	a.mux.HandleFunc("POST /api/cloud/internal/relay", cloudRelayHandler(a))
	a.mux.HandleFunc("GET /api/cloud/download", cloudDownloadHandler(a))
	a.mux.HandleFunc("DELETE /api/cloud/my", cloudDeleteMyHandler(a))

	// 用户端：分享
	a.mux.HandleFunc("GET /api/cloud/share/users", cloudShareUsersHandler(a))
	a.mux.HandleFunc("GET /api/cloud/share", cloudShareTargetsHandler(a))
	a.mux.HandleFunc("POST /api/cloud/share", cloudSaveShareHandler(a))

	// 用户端：状态上报 / 检测
	a.mux.HandleFunc("POST /api/cloud/report_login", cloudReportLoginHandler(a))
	a.mux.HandleFunc("POST /api/cloud/report_play", cloudReportPlayHandler(a))
	a.mux.HandleFunc("POST /api/cloud/report_stop", cloudReportStopHandler(a))
	a.mux.HandleFunc("POST /api/cloud/report_steam", cloudReportSteamHandler(a))
	a.mux.HandleFunc("GET /api/cloud/playing", cloudPlayingHandler(a))
	a.mux.HandleFunc("POST /api/cloud/check", cloudCheckHandler(a))
	a.mux.HandleFunc("GET /api/cloud/my", cloudMyHandler(a))

	// 用户端：PushPlus 到期提醒
	a.mux.HandleFunc("GET /api/cloud/expiry-push", cloudExpiryStatusHandler(a))
	a.mux.HandleFunc("POST /api/cloud/expiry-push/qr", cloudExpiryQRHandler(a))
	a.mux.HandleFunc("POST /api/cloud/expiry-push/enabled", cloudExpiryEnabledHandler(a))
	a.mux.HandleFunc("POST /api/cloud/expiry-push/unbind", cloudExpiryUnbindHandler(a))
	a.mux.HandleFunc("POST /api/cloud/expiry-push/test", cloudExpiryTestHandler(a))
	a.mux.HandleFunc("POST /api/cloud/pushplus/callback", cloudPushplusCallbackHandler(a))

	// 后台管理
	a.mux.HandleFunc("GET /api/cloud/admin/games", cloudAdminGamesHandler(a))
	a.mux.HandleFunc("DELETE /api/cloud/admin/games/{game_key}", cloudAdminDeleteGameHandler(a))
	a.mux.HandleFunc("GET /api/cloud/admin/stats", cloudAdminStatsHandler(a))
	a.mux.HandleFunc("GET /api/cloud/admin/accounts", cloudAdminAccountsHandler(a))
	a.mux.HandleFunc("POST /api/cloud/admin/check", cloudAdminCheckHandler(a))
	a.mux.HandleFunc("GET /api/cloud/admin/settings", cloudAdminSettingsGetHandler(a))
	a.mux.HandleFunc("PUT /api/cloud/admin/settings", cloudAdminSettingsPutHandler(a))
	a.mux.HandleFunc("DELETE /api/cloud/admin/accounts/{row_id}", cloudAdminDeleteAccountHandler(a))
	a.mux.HandleFunc("PUT /api/cloud/admin/accounts/{row_id}", cloudAdminAssignHandler(a))
	a.mux.HandleFunc("GET /api/cloud/admin/users", cloudAdminUsersHandler(a))
	a.mux.HandleFunc("GET /api/cloud/admin/logs", cloudAdminLogsHandler(a))

	// 每日定时检测（对应 Python cloud_schedule.start_background）
	go cloudSchedulerLoop(a)
}
