package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// ============================================================ 「小火人」AI 配置
// 对应 Python 端 aicore.py 的 DEFAULT_CONFIG / get_config / save_config。

const aiDefaultName = "小火人"

var aiHTTPClient = &http.Client{Timeout: 60 * time.Second}

var aiConfigDefaults = map[string]any{
	"enabled":            true,
	"name":               aiDefaultName,
	"base_url":           "https://api.deepseek.com",
	"api_key":            "",
	"model":              "deepseek-flash",
	"persona_private":    "你是「小火人」，用户的贴心私聊小助手。用中文、口语化、简短自然地聊天，像一个熟悉的朋友；回答尽量控制在几句话内，不要长篇大论，也不要罗列条条框框。",
	"persona_group":      "你是群聊里的「小火人」小助手。有人在群里 @ 你时参与聊天：可以接梗、答疑、给建议。语气活泼，回复 1~3 句为宜，别太长，也别复述别人的话。",
	"active_speak":       false,
	"active_gap_sec":     600,
	"active_daily_limit": 20,
	"quiet_start":        "",
	"quiet_end":          "",
	"max_context":        20,
	"max_tokens":         0, // 0 = 跟随模型最大输出（默认 60000）；>0 作为单次回复上限
	"temperature":        0.8,
	"cooldown_sec":       3,
	"group_daily_limit":  300,

	// 上下文自动压缩（私聊）
	"auto_compress":               true,
	"compress_threshold":          700000,
	"compress_keep_tokens":        20000,
	"compress_summary_max_tokens": 2000,
	"compress_model":              "",

	// 模型能力与选择
	"models":                   []any{},
	"enabled_models":           []any{}, // 管理员勾选的前台可选模型（有序）；为空时回退为默认模型一条
	"model_context_window":     100000000,
	"model_max_output":         60000,
	"reasoning_effort":         "",
	"thinking_display_enabled": true, "thinking_group_enabled": true, "thinking_model_modes": map[string]any{},
	"effort_styles": map[string]any{}, // 推理等级滑块样式：模型 id → 样式 id（空=自动）

	// 刷题模式（私聊）
	"quiz_enabled":            true,
	"quiz_course_id":          "chat-quiz",
	"quiz_threshold":          0.90,
	"quiz_stem_min":           0.80,
	"quiz_ambiguity_gap":      0.05,
	"quiz_allow_pending":      true,
	"quiz_search_all":         false,
	"quiz_ocr_model":          "",
	"quiz_ocr_confidence_min": 0.4,
	"quiz_store_answers":      true,
	"quiz_hit_prefix":         true,
	"quiz_answer_max_tokens":  4000,
}

// ============================================================ AI 自动配图配置
// 对应 Python 端 aigen.py 的 DEFAULT_CONFIG。

var aiImageConfigDefaults = map[string]any{
	"enabled":           false,
	"auto_on_create":    true,
	"daily_limit":       50,
	"retry_max":         2,
	"retry_backoff_sec": 20,
	"job_timeout_sec":   120,

	"text_base_url":    "https://api.deepseek.com",
	"text_api_key":     "",
	"text_model":       "deepseek-chat",
	"text_temperature": 0.7,
	"text_max_tokens":  200,
	"text_timeout_sec": 30,
	"prompt_system":    "你是美食摄影提示词专家。根据用户给出的店铺与菜品信息，输出一句可直接用于文生图模型的英文提示词。要求：只输出提示词本身，不要解释、不要引号、不要换行；描述主体、配料、餐具、光线、构图与景深；画面干净诱人；不要出现文字、招牌字、logo、人物、手部。",
	"prompt_template":  "菜品：{dish}\n店铺：{store}\n位置：{location}\n同店其他菜品：{siblings}\n请输出一条英文美食摄影提示词。",

	"image_base_url":    "https://api.openai.com/v1",
	"image_api_key":     "",
	"image_model":       "sensenova-u1.5-lite",
	"store_size":        "2048x1536",
	"dish_size":         "2048x2048",
	"image_timeout_sec": 90,
	"watermark":         false,
	"response_format":   "url",
	"output_format":     "webp",
	"prompt_extend":     true,
	"style_suffix":      "professional food photography, warm natural lighting, 45-degree angle, shallow depth of field, appetizing, high detail",
	"extra_prompt":      "",
	"negative_prompt":   "no text, no watermark, no logo, no people",
}

const (
	aiImageMaxBytes     = 10 * 1024 * 1024
	aiImageMaxPromptLen = 800
)

// aiBool 兼容 bool / 数字 / 字符串形式的布尔值（DB 和 JSON 都会遇到）。
func aiBool(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		s := strings.ToLower(strings.TrimSpace(x))
		return s == "1" || s == "true" || s == "yes" || s == "on"
	}
	return asInt(v) != 0
}

// aiFloatOr 把 JSON/DB 中的数字安全转为 float64。
func aiFloatOr(v any, def float64) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case float32:
		return float64(x)
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case string:
		var f float64
		if _, err := fmt.Sscanf(strings.TrimSpace(x), "%g", &f); err == nil {
			return f
		}
	case nil:
		return def
	}
	return def
}

func aiJSONString(v any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return ""
	}
	return strings.TrimRight(buf.String(), "\n")
}

// aiMergeJSON 读取 settings 中存量的 JSON 并合并到默认值上。
func aiMergeJSON(raw string, defaults map[string]any) map[string]any {
	cfg := make(map[string]any, len(defaults))
	for k, v := range defaults {
		cfg[k] = v
	}
	if strings.TrimSpace(raw) == "" {
		return cfg
	}
	var stored map[string]any
	if json.Unmarshal([]byte(raw), &stored) == nil {
		for k, v := range stored {
			cfg[k] = v
		}
	}
	return cfg
}

// ---------- ai_config ----------

func aiGetConfig() map[string]any {
	return aiMergeJSON(getSetting("ai_config"), aiConfigDefaults)
}

func aiSaveConfig(patch map[string]any) map[string]any {
	cfg := aiGetConfig()
	_, hasModel := patch["model"]
	_, hasWindow := patch["model_context_window"]
	_, hasMaxOut := patch["model_max_output"]
	for k, v := range patch {
		if _, ok := aiConfigDefaults[k]; ok {
			cfg[k] = v
		}
	}
	if eff := strings.ToLower(strings.TrimSpace(asStr(cfg["reasoning_effort"]))); aiValidReasoningEffort(eff) {
		cfg["reasoning_effort"] = eff
	} else {
		cfg["reasoning_effort"] = ""
	}
	// 前台可选模型：去空、去重、限 50 个，保留管理员勾选顺序。
	cfg["enabled_models"] = aiEnabledModels(cfg)
	// 管理员切换模型但没带能力字段时：优先用模型缓存里的值，否则用默认值（100M / 60000）。
	if hasModel && (!hasWindow || !hasMaxOut) {
		info := aiModelCacheLookup(cfg, asStr(cfg["model"]))
		if info == nil {
			info = map[string]any{"contextWindow": aiDefaultContextWindow, "maxOutput": aiDefaultMaxOutput}
		}
		if !hasWindow {
			cfg["model_context_window"] = asInt(info["contextWindow"])
		}
		if !hasMaxOut {
			cfg["model_max_output"] = asInt(info["maxOutput"])
		}
	}
	if asInt(cfg["model_context_window"]) <= 0 {
		cfg["model_context_window"] = aiDefaultContextWindow
	}
	if asInt(cfg["model_max_output"]) <= 0 {
		cfg["model_max_output"] = aiDefaultMaxOutput
	}
	cfg["thinking_display_enabled"] = aiBool(cfg["thinking_display_enabled"])
	cfg["thinking_group_enabled"] = aiBool(cfg["thinking_group_enabled"])
	cfg["thinking_model_modes"] = aiModelThinkingModes(cfg["thinking_model_modes"])
	cfg["effort_styles"] = aiEffortStylesSanitize(cfg["effort_styles"])
	setSetting("ai_config", aiJSONString(cfg))
	name := strings.TrimSpace(asStr(cfg["name"]))
	if name == "" {
		name = aiDefaultName
	}
	execUpdate("UPDATE users SET nickname = ? WHERE is_ai = 1", truncateRunes(name, 20))
	return cfg
}

// A migrated Python DB may already own the bot identity. Only backfill a missing
// identity for a configured, enabled service; never claim an existing human username.
func ensureConfiguredAIUser(cfg map[string]any) error {
	if !aiBool(cfg["enabled"]) || aiCfgStr(cfg, "base_url") == "" || aiCfgStr(cfg, "api_key") == "" || aiCfgStr(cfg, "model") == "" {
		return nil
	}
	name := strings.TrimSpace(asStr(cfg["name"]))
	if name == "" {
		name = aiDefaultName
	}
	// The reserved colon is outside the registration/local-auth username alphabet.
	// The empty password hash cannot authenticate. Existing rooms keep their exact ID.
	_, err := db.Exec(`INSERT INTO users(username,password_hash,nickname,is_ai,created_at)
		SELECT 'sys:chat-ai:'||lower(hex(randomblob(8))), '', ?, 1, ?
		WHERE NOT EXISTS (SELECT 1 FROM users WHERE is_ai=1)`, truncateRunes(name, 20), nowMs())
	return err
}

func aiUser() map[string]any {
	return queryMap("SELECT * FROM users WHERE is_ai = 1 ORDER BY id ASC LIMIT 1")
}

func aiUserID() int64 {
	u := aiUser()
	if u == nil {
		return 0
	}
	return asInt(u["id"])
}

func aiDisplayName() string {
	u := aiUser()
	if u != nil && asStr(u["nickname"]) != "" {
		return asStr(u["nickname"])
	}
	name := strings.TrimSpace(asStr(aiGetConfig()["name"]))
	if name == "" {
		return aiDefaultName
	}
	return name
}

// ---------- ai_image_config ----------

func aiImageGetConfig() map[string]any {
	return aiMergeJSON(getSetting("ai_image_config"), aiImageConfigDefaults)
}

func aiImageSaveConfig(patch map[string]any) map[string]any {
	cfg := aiImageGetConfig()
	// 兼容通用别名 base_url / api_key / model；显式的 image_* 优先。
	for alias, target := range map[string]string{
		"base_url": "image_base_url",
		"api_key":  "image_api_key",
		"model":    "image_model",
	} {
		v, ok := patch[alias]
		if !ok {
			continue
		}
		delete(patch, alias)
		if _, exists := patch[target]; !exists {
			patch[target] = v
		}
	}
	for k, v := range patch {
		if _, ok := aiImageConfigDefaults[k]; ok {
			cfg[k] = v
		} else if k == "size" {
			// 通用尺寸，作为 store_size / dish_size 都为空时的兜底。
			cfg[k] = v
		}
	}
	setSetting("ai_image_config", aiJSONString(cfg))
	return cfg
}

func aiImageMaskedConfig() map[string]any {
	cfg := aiImageGetConfig()
	for _, k := range []string{"text_api_key", "image_api_key"} {
		v := asStr(cfg[k])
		if len(v) > 4 {
			cfg[k] = "****" + v[len(v)-4:]
		} else if v != "" {
			cfg[k] = "****"
		} else {
			cfg[k] = ""
		}
	}
	return cfg
}

// aiCfgStr 按候选键顺序取第一个非空字符串，兼容旧的 image_* 与通用的 base_url/api_key/model。
func aiCfgStr(cfg map[string]any, keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(asStr(cfg[k])); v != "" {
			return v
		}
	}
	return ""
}

func aiImageReady() bool {
	cfg := aiImageGetConfig()
	return aiBool(cfg["enabled"]) &&
		aiCfgStr(cfg, "image_base_url", "base_url") != "" &&
		aiCfgStr(cfg, "image_api_key", "api_key") != "" &&
		aiCfgStr(cfg, "image_model", "model") != ""
}

func aiNow() int64 { return nowMs() }

func aiImageEndpoint(base, path string) string {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if base == "" {
		return ""
	}
	if strings.HasSuffix(base, path) {
		return base
	}
	return base + path
}

var aiFenceRe = regexp.MustCompile("(?s)```.*?```")
var aiSpaceRe = regexp.MustCompile(`\s+`)

func aiCleanPrompt(text string) string {
	s := strings.TrimSpace(text)
	s = strings.Trim(s, "\"'“”‘’` \n\r\t")
	s = aiFenceRe.ReplaceAllString(s, "")
	s = strings.TrimSpace(aiSpaceRe.ReplaceAllString(s, " "))
	return truncateRunes(s, aiImageMaxPromptLen)
}

func aiClipErr(msg string) string { return truncateRunes(msg, 200) }

func aiRV(row map[string]any, key, def string) string {
	if row == nil {
		return def
	}
	v, ok := row[key]
	if !ok || v == nil {
		return def
	}
	return asStr(v)
}

// ---------- 提示词 ----------

func aiTargetRow(kind string, targetID int64) map[string]any {
	if kind == "store" {
		return queryMap("SELECT * FROM eat_stores WHERE id = ?", targetID)
	}
	return queryMap("SELECT * FROM eat_dishes WHERE id = ?", targetID)
}

func aiPromptContext(kind string, row map[string]any) map[string]string {
	if kind == "store" {
		dishes := queryMaps("SELECT name FROM eat_dishes WHERE store_id = ? ORDER BY id ASC LIMIT 8", asInt(row["id"]))
		names := make([]string, 0, len(dishes))
		for _, d := range dishes {
			names = append(names, asStr(d["name"]))
		}
		siblings := strings.Join(names, "、")
		if siblings == "" {
			siblings = "暂无"
		}
		return map[string]string{
			"dish":     "",
			"store":    asStr(row["name"]),
			"location": aiRV(row, "location", ""),
			"siblings": siblings,
		}
	}
	store := queryMap("SELECT * FROM eat_stores WHERE id = ?", asInt(row["store_id"]))
	dishes := queryMaps("SELECT name FROM eat_dishes WHERE store_id = ? AND id <> ? ORDER BY id ASC LIMIT 6",
		asInt(row["store_id"]), asInt(row["id"]))
	names := make([]string, 0, len(dishes))
	for _, d := range dishes {
		names = append(names, asStr(d["name"]))
	}
	siblings := strings.Join(names, "、")
	if siblings == "" {
		siblings = "暂无"
	}
	return map[string]string{
		"dish":     asStr(row["name"]),
		"store":    aiRV(store, "name", ""),
		"location": aiRV(store, "location", ""),
		"siblings": siblings,
	}
}

func aiFormatTemplate(tpl string, ctx map[string]string) string {
	if tpl == "" {
		return fmt.Sprintf("菜品：%s 店铺：%s 位置：%s", ctx["dish"], ctx["store"], ctx["location"])
	}
	out := tpl
	for _, k := range []string{"dish", "store", "location", "siblings"} {
		out = strings.ReplaceAll(out, "{"+k+"}", ctx[k])
	}
	return out
}

func aiFallbackPrompt(kind string, ctx map[string]string) string {
	cfg := aiImageGetConfig()
	var subject string
	if kind == "store" {
		subject = ctx["store"] + ", restaurant storefront and cozy dining scene, signature dishes"
	} else {
		subject = ctx["dish"] + ", authentic Chinese dish from " + ctx["store"]
	}
	parts := []string{subject}
	for _, k := range []string{"style_suffix", "extra_prompt", "negative_prompt"} {
		if v, ok := cfg[k]; ok && asStr(v) != "" {
			parts = append(parts, asStr(v))
		}
	}
	kept := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "" {
			kept = append(kept, p)
		}
	}
	return aiCleanPrompt(strings.Join(kept, ", "))
}

func aiAskTextModel(prompt string) string {
	cfg := aiImageGetConfig()
	base := strings.TrimSpace(asStr(cfg["text_base_url"]))
	key := strings.TrimSpace(asStr(cfg["text_api_key"]))
	model := strings.TrimSpace(asStr(cfg["text_model"]))
	if base == "" || key == "" || model == "" {
		return ""
	}
	body := map[string]any{
		"model": model,
		"messages": []map[string]any{
			{"role": "system", "content": asStr(cfg["prompt_system"])},
			{"role": "user", "content": prompt},
		},
		"temperature": aiFloatOr(cfg["text_temperature"], 0.7),
		"max_tokens":  asInt(cfg["text_max_tokens"]),
	}
	if body["max_tokens"] == 0 {
		body["max_tokens"] = 200
	}
	raw, err := aiPostJSON(aiImageEndpoint(base, "/chat/completions"), key, body)
	if err != nil {
		return ""
	}
	var data map[string]any
	if json.Unmarshal(raw, &data) != nil {
		return ""
	}
	choices, _ := data["choices"].([]any)
	if len(choices) == 0 {
		return ""
	}
	first, _ := choices[0].(map[string]any)
	msg, _ := first["message"].(map[string]any)
	return aiCleanPrompt(asStr(msg["content"]))
}

func aiPreviewPrompt(kind, name, store, location, siblings string) map[string]any {
	if kind != "store" {
		kind = "dish"
	}
	name = truncateRunes(strings.TrimSpace(name), 60)
	if siblings == "" {
		siblings = "暂无"
	}
	ctx := map[string]string{
		"dish":     name,
		"store":    truncateRunes(strings.TrimSpace(store), 60),
		"location": truncateRunes(strings.TrimSpace(location), 60),
		"siblings": siblings,
	}
	cfg := aiImageGetConfig()
	userMsg := aiFormatTemplate(asStr(cfg["prompt_template"]), ctx)
	prompt := aiAskTextModel(userMsg)
	source := "model"
	if prompt != "" {
		extras := []string{}
		for _, k := range []string{"style_suffix", "extra_prompt", "negative_prompt"} {
			if v := asStr(cfg[k]); v != "" {
				extras = append(extras, v)
			}
		}
		if len(extras) > 0 {
			prompt = aiCleanPrompt(prompt + ", " + strings.Join(extras, ", "))
		}
	} else {
		source = "template"
		prompt = aiFallbackPrompt(kind, ctx)
	}
	return map[string]any{"prompt": prompt, "source": source, "userMessage": userMsg}
}

// ---------- 模型请求 ----------

func aiPostJSON(url, key string, body any) ([]byte, error) {
	return aiPostJSONTimeout(url, key, body, 60*time.Second)
}

// aiPostJSONTimeout 同 aiPostJSON，但允许按生图配置指定更长的超时。
func aiPostJSONTimeout(url, key string, body any, timeout time.Duration) ([]byte, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	client := aiHTTPClient
	if timeout > 0 {
		client = &http.Client{Timeout: timeout}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d %s", resp.StatusCode, truncateRunes(string(raw), 160))
	}
	return raw, nil
}

func aiLooksImage(raw []byte) bool {
	if len(raw) < 16 {
		return false
	}
	if bytes.HasPrefix(raw, []byte("\x89PNG\r\n\x1a\n")) || bytes.HasPrefix(raw, []byte("\xff\xd8")) {
		return true
	}
	if bytes.HasPrefix(raw, []byte("GIF87a")) || bytes.HasPrefix(raw, []byte("GIF89a")) {
		return true
	}
	if bytes.HasPrefix(raw, []byte("RIFF")) && len(raw) >= 12 && string(raw[8:12]) == "WEBP" {
		return true
	}
	if bytes.HasPrefix(raw, []byte("BM")) {
		return true
	}
	return false
}

func aiDownloadImage(url string) ([]byte, error) {
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		return nil, fmt.Errorf("图片地址不合法")
	}
	resp, err := aiHTTPClient.Get(url)
	if err != nil {
		return nil, fmt.Errorf("下载图片失败：%v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("下载图片失败：HTTP %d", resp.StatusCode)
	}
	ctype := strings.ToLower(resp.Header.Get("Content-Type"))
	if ctype != "" && !strings.HasPrefix(ctype, "image/") && !strings.HasPrefix(ctype, "application/octet-stream") {
		return nil, fmt.Errorf("返回内容不是图片")
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, aiImageMaxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("下载图片失败：%v", err)
	}
	if len(raw) > aiImageMaxBytes {
		return nil, fmt.Errorf("图片超过 10MB")
	}
	if !aiLooksImage(raw) {
		return nil, fmt.Errorf("下载内容不是有效图片")
	}
	return raw, nil
}

func aiGenerateImage(prompt, size string) ([]byte, error) {
	cfg := aiImageGetConfig()
	base := aiCfgStr(cfg, "image_base_url", "base_url")
	key := aiCfgStr(cfg, "image_api_key", "api_key")
	model := aiCfgStr(cfg, "image_model", "model")
	if key == "" {
		return nil, fmt.Errorf("未配置生图 API Key")
	}
	if base == "" {
		return nil, fmt.Errorf("未配置生图接口地址")
	}
	if strings.TrimSpace(size) == "" {
		size = strings.TrimSpace(asStr(cfg["size"]))
	}
	body := map[string]any{
		"model":           model,
		"prompt":          prompt,
		"n":               1,
		"size":            size,
		"watermark":       aiBool(cfg["watermark"]),
		"response_format": asStr(cfg["response_format"]),
		"output_format":   asStr(cfg["output_format"]),
		"prompt_extend":   aiBool(cfg["prompt_extend"]),
	}
	if body["size"] == "" {
		body["size"] = "1024x1024"
	}
	timeout := time.Duration(asInt(cfg["image_timeout_sec"])) * time.Second
	if timeout <= 0 {
		timeout = 90 * time.Second
	}
	if jobTimeout := time.Duration(asInt(cfg["job_timeout_sec"])) * time.Second; jobTimeout > 0 && timeout > jobTimeout {
		timeout = jobTimeout
	}
	raw, err := aiPostJSONTimeout(aiImageEndpoint(base, "/images/generations"), key, body, timeout)
	if err != nil {
		return nil, fmt.Errorf("生图失败：%v", err)
	}
	var data map[string]any
	if json.Unmarshal(raw, &data) != nil {
		return nil, fmt.Errorf("生图接口返回格式错误")
	}
	items, _ := data["data"].([]any)
	var item map[string]any
	if len(items) > 0 {
		item, _ = items[0].(map[string]any)
	}
	var img []byte
	switch {
	case item != nil && asStr(item["b64_json"]) != "":
		decoded, err := base64.StdEncoding.DecodeString(asStr(item["b64_json"]))
		if err != nil {
			return nil, fmt.Errorf("生图结果解码失败")
		}
		img = decoded
	case item != nil && asStr(item["url"]) != "":
		img, err = aiDownloadImage(asStr(item["url"]))
		if err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("生图接口未返回图片")
	}
	if !aiLooksImage(img) {
		return nil, fmt.Errorf("生图接口返回的不是有效图片")
	}
	return img, nil
}

func (a *App) aiSaveImage(raw []byte) (string, error) {
	ext := ".png"
	switch {
	case bytes.HasPrefix(raw, []byte("\xff\xd8")):
		ext = ".jpg"
	case bytes.HasPrefix(raw, []byte("RIFF")) && len(raw) >= 12 && string(raw[8:12]) == "WEBP":
		ext = ".webp"
	case bytes.HasPrefix(raw, []byte("GIF8")):
		ext = ".gif"
	case bytes.HasPrefix(raw, []byte("BM")):
		ext = ".bmp"
	}
	name := fmt.Sprintf("ai-%d-%s%s", nowMs(), randomHex(6), ext)
	dir := filepath.Join(a.cfg.UploadDir, "eat")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("保存图片失败")
	}
	if err := os.WriteFile(filepath.Join(dir, name), raw, 0o644); err != nil {
		return "", fmt.Errorf("保存图片失败")
	}
	return "/uploads/eat/" + name, nil
}

// ---------- 队列 ----------

func aiSetTargetStatus(kind string, targetID int64, status, errMsg string) {
	table := "eat_dishes"
	if kind == "store" {
		table = "eat_stores"
	}
	execUpdate("UPDATE "+table+" SET image_status = ?, image_error = ? WHERE id = ?",
		status, aiClipErr(errMsg), targetID)
}

// aiEnqueue 入队一张配图任务，返回任务 id（未入队返回 0）。
func aiEnqueue(kind string, targetID int64, force bool, extraPrompt string, regen bool) int64 {
	cfg := aiImageGetConfig()
	if !force && !regen && !(aiBool(cfg["enabled"]) && aiBool(cfg["auto_on_create"])) {
		return 0
	}
	row := aiTargetRow(kind, targetID)
	if row == nil {
		return 0
	}
	if !regen && strings.TrimSpace(aiRV(row, "image", "")) != "" {
		return 0
	}
	if regen {
		execUpdate("UPDATE ai_image_jobs SET status = 'canceled', error = ?, updated_at = ?, finished_at = ? "+
			"WHERE kind = ? AND target_id = ? AND status IN ('queued','running')",
			"已被重新生图替换", aiNow(), aiNow(), kind, targetID)
	} else if queryMap("SELECT id FROM ai_image_jobs WHERE kind = ? AND target_id = ? "+
		"AND status IN ('queued','running') LIMIT 1", kind, targetID) != nil {
		return 0
	}
	mode := "auto"
	if regen {
		mode = "regen"
	}
	jid := execSQL("INSERT INTO ai_image_jobs (kind, target_id, status, extra_prompt, mode, created_at, updated_at) "+
		"VALUES (?,?,?,?,?,?,?)",
		kind, targetID, "queued", truncateRunes(strings.TrimSpace(extraPrompt), 300), mode, aiNow(), aiNow())
	aiSetTargetStatus(kind, targetID, "queued", "")
	return jid
}

// aiTodayDone 今日已成功生成的配图数。
func aiTodayDone() int64 {
	row := queryMap("SELECT COUNT(*) AS c FROM ai_image_jobs WHERE status = 'ok' AND finished_at >= ?", bjDayStartMs())
	return asInt(row["c"])
}

func aiImageStats() map[string]any {
	rows := queryMaps("SELECT status, COUNT(*) AS c FROM ai_image_jobs GROUP BY status")
	byStatus := map[string]any{}
	for _, r := range rows {
		byStatus[asStr(r["status"])] = asInt(r["c"])
	}
	pending := asInt(byStatus["queued"]) + asInt(byStatus["running"])
	return map[string]any{
		"byStatus":  byStatus,
		"todayDone": aiTodayDone(),
		"pending":   pending,
	}
}

func aiImageScan(scope string, limit int64, dryRun bool) map[string]any {
	stores := []map[string]any{}
	dishes := []map[string]any{}
	if scope == "all" || scope == "stores" {
		stores = queryMaps("SELECT id, name, location FROM eat_stores "+
			"WHERE TRIM(COALESCE(image,'')) = '' AND COALESCE(image_status,'') NOT IN ('queued','running') "+
			"ORDER BY id ASC LIMIT ?", limit)
	}
	if scope == "all" || scope == "dishes" {
		dishes = queryMaps("SELECT d.id, d.name, s.name AS store_name FROM eat_dishes d "+
			"LEFT JOIN eat_stores s ON s.id = d.store_id "+
			"WHERE TRIM(COALESCE(d.image,'')) = '' AND COALESCE(d.image_status,'') NOT IN ('queued','running') "+
			"ORDER BY d.id ASC LIMIT ?", limit)
	}
	queued := int64(0)
	if !dryRun {
		for _, s := range stores {
			if aiEnqueue("store", asInt(s["id"]), true, "", false) != 0 {
				queued++
			}
		}
		for _, d := range dishes {
			if aiEnqueue("dish", asInt(d["id"]), true, "", false) != 0 {
				queued++
			}
		}
	}
	return map[string]any{
		"stores": stores,
		"dishes": dishes,
		"queued": queued,
		"dryRun": dryRun,
	}
}

// ============================================================ 注册

func registerAIRoutes(a *App) {
	// AI 配图后台 worker（全局只启动一次）
	startAIImageWorker(a)
	registerAIModelRoutes(a)
	registerAIPrivateRoutes(a)
	registerQuizAdminRoutes(a)
	registerQuizUserRoutes(a)

	a.mux.HandleFunc("GET /api/ai/config", func(w http.ResponseWriter, r *http.Request) {
		cfg := aiGetConfig()
		u := aiUser()
		uid := int64(0)
		avatar := ""
		if u != nil {
			uid = asInt(u["id"])
			avatar = asStr(u["avatar"])
		}
		okJSON(w, map[string]any{
			"ok":                 true,
			"enabled":            aiBool(cfg["enabled"]),
			"name":               aiDisplayName(),
			"userId":             uid,
			"avatar":             avatar,
			"activeSpeak":        aiBool(cfg["active_speak"]),
			"model":              aiCfgStr(cfg, "model"),
			"modelContextWindow": asInt(cfg["model_context_window"]),
			"modelMaxOutput":     asInt(cfg["model_max_output"]),
			"reasoningEffort":    aiCfgStr(cfg, "reasoning_effort"),
			"autoCompress":       aiBool(cfg["auto_compress"]),
			"compressThreshold":  asInt(cfg["compress_threshold"]),
			"quizEnabled":        aiBool(cfg["quiz_enabled"]),
		})
	})

	a.mux.HandleFunc("GET /api/admin/ai-config", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		okJSON(w, map[string]any{"ok": true, "config": aiGetConfig()})
	})

	a.mux.HandleFunc("POST /api/admin/ai-config", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		var payload map[string]any
		_ = readJSON(r, &payload)
		if payload == nil {
			payload = map[string]any{}
		}
		cfg := aiSaveConfig(payload)
		if err := ensureConfiguredAIUser(cfg); err != nil {
			fail(w, 500, "AI 配置已保存，但助手账号初始化失败，请重试保存")
			return
		}
		okJSON(w, map[string]any{"ok": true, "config": cfg})
	})

	a.mux.HandleFunc("GET /api/admin/ai-image-config", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		okJSON(w, map[string]any{
			"ok":     true,
			"config": aiImageMaskedConfig(),
			"stats":  aiImageStats(),
			"ready":  aiImageReady(),
		})
	})

	a.mux.HandleFunc("POST /api/admin/ai-image-config", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		var payload map[string]any
		_ = readJSON(r, &payload)
		if payload == nil {
			payload = map[string]any{}
		}
		for _, k := range []string{"text_api_key", "image_api_key"} {
			if aiBool(payload["clear_"+k]) {
				payload[k] = ""
				delete(payload, "clear_"+k)
				continue
			}
			// 掩码（**** 开头）或空值表示「不修改」
			v := asStr(payload[k])
			if strings.HasPrefix(v, "****") || v == "" {
				delete(payload, k)
			}
			delete(payload, "clear_"+k)
		}
		aiImageSaveConfig(payload)
		okJSON(w, map[string]any{
			"ok":     true,
			"config": aiImageMaskedConfig(),
			"stats":  aiImageStats(),
			"ready":  aiImageReady(),
		})
	})

	a.mux.HandleFunc("POST /api/admin/ai-image/test-prompt", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		var payload map[string]any
		_ = readJSON(r, &payload)
		kind := "dish"
		if asStr(payload["kind"]) == "store" {
			kind = "store"
		}
		name := strings.TrimSpace(asStr(payload["name"]))
		if name == "" {
			fail(w, 400, "请填写名称")
			return
		}
		out := aiPreviewPrompt(kind, name, asStr(payload["store"]), asStr(payload["location"]), asStr(payload["siblings"]))
		resp := map[string]any{"ok": true}
		for k, v := range out {
			resp[k] = v
		}
		okJSON(w, resp)
	})

	a.mux.HandleFunc("POST /api/admin/ai-image/test-generate", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		var payload map[string]any
		_ = readJSON(r, &payload)
		kind := "dish"
		if asStr(payload["kind"]) == "store" {
			kind = "store"
		}
		prompt := strings.TrimSpace(asStr(payload["prompt"]))
		if prompt == "" {
			name := strings.TrimSpace(asStr(payload["name"]))
			if name == "" {
				fail(w, 400, "请填写提示词或名称")
				return
			}
			prompt = asStr(aiPreviewPrompt(kind, name, asStr(payload["store"]), asStr(payload["location"]), "")["prompt"])
		}
		cfg := aiImageGetConfig()
		size := strings.TrimSpace(asStr(payload["size"]))
		if size == "" {
			if kind == "store" {
				size = asStr(cfg["store_size"])
			} else {
				size = asStr(cfg["dish_size"])
			}
		}
		raw, err := aiGenerateImage(prompt, size)
		if err != nil {
			fail(w, 400, aiClipErr(err.Error()))
			return
		}
		url, err := a.aiSaveImage(raw)
		if err != nil {
			fail(w, 400, aiClipErr(err.Error()))
			return
		}
		okJSON(w, map[string]any{"ok": true, "url": url, "prompt": prompt, "size": size})
	})

	a.mux.HandleFunc("POST /api/admin/ai-image/scan", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		var payload map[string]any
		_ = readJSON(r, &payload)
		scope := asStr(payload["scope"])
		if scope == "" {
			scope = "all"
		}
		if scope != "all" && scope != "stores" && scope != "dishes" {
			fail(w, 400, "scope 只能是 all / stores / dishes")
			return
		}
		limit := asInt(payload["limit"])
		if limit == 0 {
			limit = 200
		}
		if limit < 1 {
			limit = 1
		}
		if limit > 500 {
			limit = 500
		}
		dry := true
		if v, ok := payload["dryRun"]; ok {
			dry = aiBool(v)
		}
		out := aiImageScan(scope, limit, dry)
		resp := map[string]any{"ok": true}
		for k, v := range out {
			resp[k] = v
		}
		okJSON(w, resp)
	})

	a.mux.HandleFunc("GET /api/admin/ai-image/jobs", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		q := r.URL.Query()
		status := strings.TrimSpace(q.Get("status"))
		limit := parseIntSafe(q.Get("limit"))
		if limit == 0 {
			limit = 50
		}
		if limit < 1 {
			limit = 1
		}
		if limit > 200 {
			limit = 200
		}
		offset := parseIntSafe(q.Get("offset"))
		if offset < 0 {
			offset = 0
		}
		var rows []map[string]any
		var total int64
		if status != "" {
			rows = queryMaps("SELECT * FROM ai_image_jobs WHERE status = ? ORDER BY id DESC LIMIT ? OFFSET ?",
				status, limit, offset)
			total = asInt(queryMap("SELECT COUNT(*) AS c FROM ai_image_jobs WHERE status = ?", status)["c"])
		} else {
			rows = queryMaps("SELECT * FROM ai_image_jobs ORDER BY id DESC LIMIT ? OFFSET ?", limit, offset)
			total = asInt(queryMap("SELECT COUNT(*) AS c FROM ai_image_jobs")["c"])
		}
		okJSON(w, map[string]any{
			"ok":    true,
			"jobs":  rows,
			"total": total,
			"stats": aiImageStats(),
		})
	})

	a.mux.HandleFunc("POST /api/admin/ai-image/jobs/{job_id}/retry", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		jobID := parseIntSafe(r.PathValue("job_id"))
		job := queryMap("SELECT * FROM ai_image_jobs WHERE id = ?", jobID)
		if job == nil {
			fail(w, 404, "任务不存在")
			return
		}
		execUpdate("UPDATE ai_image_jobs SET status = 'queued', error = '', attempts = 0, updated_at = ? WHERE id = ?",
			aiNow(), jobID)
		aiSetTargetStatus(asStr(job["kind"]), asInt(job["target_id"]), "queued", "")
		okJSON(w, map[string]any{"ok": true})
	})

	a.mux.HandleFunc("POST /api/admin/ai-image/jobs/{job_id}/cancel", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		jobID := parseIntSafe(r.PathValue("job_id"))
		job := queryMap("SELECT * FROM ai_image_jobs WHERE id = ?", jobID)
		if job == nil {
			fail(w, 404, "任务不存在")
			return
		}
		st := asStr(job["status"])
		if st != "queued" && st != "running" {
			fail(w, 400, "只有排队中/生成中的任务可以取消")
			return
		}
		execUpdate("UPDATE ai_image_jobs SET status = 'canceled', error = '已手动取消', updated_at = ?, finished_at = ? WHERE id = ?",
			aiNow(), aiNow(), jobID)
		aiSetTargetStatus(asStr(job["kind"]), asInt(job["target_id"]), "", "")
		okJSON(w, map[string]any{"ok": true})
	})
}
