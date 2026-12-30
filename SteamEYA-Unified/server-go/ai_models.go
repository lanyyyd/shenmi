package main

// 模型能力与「获取模型」：后台填 base_url + API Key 后请求供应商 /models，
// 解析模型 id 与上下文窗口 / 最大输出；取不到就用默认值（100M / 60000）。

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	aiDefaultContextWindow int64 = 100000000 // 100M tokens
	aiDefaultMaxOutput     int64 = 60000
)

// 推理强度选项：value 会作为 reasoning_effort 传给 OpenAI 兼容接口；空值表示不传。
var aiReasoningEffortOptions = []map[string]any{
	{"value": "", "label": "默认"},
	{"value": "low", "label": "低"},
	{"value": "medium", "label": "中"},
	{"value": "high", "label": "高"},
	{"value": "max", "label": "Max"},
}

var aiEffortStyleIds = map[string]bool{
	"off": true, "deepseek": true, "deepseek-winter": true, "openai": true,
	"claude": true, "gemini": true, "grok": true, "kimi": true, "glm": true,
	"qwen": true, "minimax": true,
}

// aiEffortStylesSanitize 清洗「模型 → 推理等级滑块样式」映射（只保留已知样式 id）。
func aiEffortStylesSanitize(v any) map[string]any {
	out := map[string]any{}
	m, ok := v.(map[string]any)
	if !ok {
		return out
	}
	for k, val := range m {
		model := strings.TrimSpace(asStr(k))
		style := strings.TrimSpace(asStr(val))
		if model == "" || style == "" || !aiEffortStyleIds[style] {
			continue
		}
		out[model] = style
	}
	return out
}

func aiValidReasoningEffort(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "low", "medium", "high", "max":
		return true
	}
	return false
}

func aiReasoningEffortLabel(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	for _, o := range aiReasoningEffortOptions {
		if asStr(o["value"]) == s {
			return asStr(o["label"])
		}
	}
	return s
}

func aiFirstPositiveInt(v any) int64 {
	switch x := v.(type) {
	case float64:
		if x > 0 {
			return int64(x)
		}
	case float32:
		if x > 0 {
			return int64(x)
		}
	case int:
		if x > 0 {
			return int64(x)
		}
	case int64:
		if x > 0 {
			return x
		}
	case json.Number:
		if n, err := x.Int64(); err == nil && n > 0 {
			return n
		}
	case string:
		if n, err := strconv.ParseInt(strings.TrimSpace(x), 10, 64); err == nil && n > 0 {
			return n
		}
	}
	return 0
}

func aiModelContextWindowFrom(m map[string]any) int64 {
	for _, k := range []string{
		"context_length", "context_window", "max_context_length", "max_input_tokens",
		"max_model_len", "context_size", "max_context",
	} {
		if n := aiFirstPositiveInt(m[k]); n > 0 {
			return n
		}
	}
	if tp, ok := m["top_provider"].(map[string]any); ok {
		for _, k := range []string{"context_length", "context_window", "max_input_tokens"} {
			if n := aiFirstPositiveInt(tp[k]); n > 0 {
				return n
			}
		}
	}
	if lim, ok := m["limits"].(map[string]any); ok {
		for _, k := range []string{"context_length", "context_window", "max_input_tokens"} {
			if n := aiFirstPositiveInt(lim[k]); n > 0 {
				return n
			}
		}
	}
	return 0
}

func aiModelMaxOutputFrom(m map[string]any) int64 {
	for _, k := range []string{
		"max_output_tokens", "max_completion_tokens", "max_tokens",
		"max_output", "output_token_limit",
	} {
		if n := aiFirstPositiveInt(m[k]); n > 0 {
			return n
		}
	}
	if tp, ok := m["top_provider"].(map[string]any); ok {
		for _, k := range []string{"max_completion_tokens", "max_output_tokens", "max_tokens"} {
			if n := aiFirstPositiveInt(tp[k]); n > 0 {
				return n
			}
		}
	}
	if lim, ok := m["limits"].(map[string]any); ok {
		for _, k := range []string{"max_output_tokens", "max_completion_tokens", "max_tokens"} {
			if n := aiFirstPositiveInt(lim[k]); n > 0 {
				return n
			}
		}
	}
	return 0
}

// aiParseModelsResponse 解析 OpenAI 兼容的 /models 返回（{data:[...]} 或数组）。
func aiParseModelsResponse(raw []byte) ([]map[string]any, error) {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, fmt.Errorf("返回不是有效 JSON")
	}
	var items []any
	switch x := v.(type) {
	case []any:
		items = x
	case map[string]any:
		if arr, ok := x["data"].([]any); ok {
			items = arr
		} else if arr, ok := x["models"].([]any); ok {
			items = arr
		}
	}
	if items == nil {
		return nil, fmt.Errorf("未找到模型列表（缺少 data 数组）")
	}
	seen := map[string]bool{}
	out := make([]map[string]any, 0, len(items))
	for _, it := range items {
		m, ok := it.(map[string]any)
		if !ok {
			continue
		}
		id := strings.TrimSpace(asStr(m["id"]))
		if id == "" {
			id = strings.TrimSpace(asStr(m["name"]))
		}
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		cw := aiModelContextWindowFrom(m)
		mo := aiModelMaxOutputFrom(m)
		source := "default"
		if cw > 0 || mo > 0 {
			source = "provider"
		}
		if cw <= 0 {
			cw = aiDefaultContextWindow
		}
		if mo <= 0 {
			mo = aiDefaultMaxOutput
		}
		out = append(out, map[string]any{
			"id": id, "contextWindow": cw, "maxOutput": mo, "source": source,
		})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("模型列表为空")
	}
	sort.Slice(out, func(i, j int) bool { return asStr(out[i]["id"]) < asStr(out[j]["id"]) })
	return out, nil
}

// aiFetchModels 请求 {base_url}/models 并解析模型列表。
func aiFetchModels(baseURL, apiKey string) ([]map[string]any, error) {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		return nil, fmt.Errorf("接口地址为空")
	}
	req, err := http.NewRequest(http.MethodGet, base+"/models", nil)
	if err != nil {
		return nil, err
	}
	if k := strings.TrimSpace(apiKey); k != "" {
		req.Header.Set("Authorization", "Bearer "+k)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := (&http.Client{Timeout: 20 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d %s", resp.StatusCode, truncateRunes(strings.TrimSpace(string(raw)), 200))
	}
	return aiParseModelsResponse(raw)
}

func aiNormalizeModelEntry(m map[string]any) map[string]any {
	cw := aiFirstPositiveInt(m["contextWindow"])
	if cw <= 0 {
		cw = aiFirstPositiveInt(m["context_window"])
	}
	if cw <= 0 {
		cw = aiDefaultContextWindow
	}
	mo := aiFirstPositiveInt(m["maxOutput"])
	if mo <= 0 {
		mo = aiFirstPositiveInt(m["max_output"])
	}
	if mo <= 0 {
		mo = aiDefaultMaxOutput
	}
	src := strings.TrimSpace(asStr(m["source"]))
	if src == "" {
		src = "default"
	}
	return map[string]any{
		"id": strings.TrimSpace(asStr(m["id"])), "contextWindow": cw, "maxOutput": mo, "source": src,
	}
}

// aiModelsCache 读取 ai_config.models 缓存（供应商返回的模型列表）。
func aiModelsCache(cfg map[string]any) []map[string]any {
	raw, ok := cfg["models"]
	if !ok || raw == nil {
		return nil
	}
	out := []map[string]any{}
	add := func(m map[string]any) {
		e := aiNormalizeModelEntry(m)
		if asStr(e["id"]) != "" {
			out = append(out, e)
		}
	}
	switch arr := raw.(type) {
	case []any:
		for _, it := range arr {
			if m, ok := it.(map[string]any); ok {
				add(m)
			}
		}
	case []map[string]any:
		for _, m := range arr {
			add(m)
		}
	}
	return out
}

// aiModelInfo 返回指定模型的能力信息（上下文窗口 / 最大输出）；找不到时回退到配置或默认值。
func aiModelInfo(cfg map[string]any, modelID string) map[string]any {
	modelID = strings.TrimSpace(modelID)
	defaultModel := strings.TrimSpace(asStr(cfg["model"]))
	if modelID == "" {
		modelID = defaultModel
	}
	for _, m := range aiModelsCache(cfg) {
		if asStr(m["id"]) == modelID {
			return m
		}
	}
	if modelID == "" || modelID == defaultModel {
		cw := asInt(cfg["model_context_window"])
		if cw <= 0 {
			cw = aiDefaultContextWindow
		}
		mo := asInt(cfg["model_max_output"])
		if mo <= 0 {
			mo = aiDefaultMaxOutput
		}
		return map[string]any{"id": modelID, "contextWindow": cw, "maxOutput": mo, "source": "config"}
	}
	return map[string]any{"id": modelID, "contextWindow": aiDefaultContextWindow, "maxOutput": aiDefaultMaxOutput, "source": "default"}
}

// aiModelCacheLookup 只在模型缓存里查（不读配置默认值）；找不到返回 nil。
func aiModelCacheLookup(cfg map[string]any, modelID string) map[string]any {
	modelID = strings.TrimSpace(modelID)
	for _, m := range aiModelsCache(cfg) {
		if asStr(m["id"]) == modelID {
			return m
		}
	}
	return nil
}

// aiEnabledModels 读取管理员勾选的前台可选模型：去空、去重、限 50 个，保留顺序。
func aiEnabledModels(cfg map[string]any) []string {
	out := []string{}
	seen := map[string]bool{}
	add := func(v any) {
		id := strings.TrimSpace(asStr(v))
		if id == "" || seen[id] || len(out) >= 50 {
			return
		}
		seen[id] = true
		out = append(out, id)
	}
	switch arr := cfg["enabled_models"].(type) {
	case []any:
		for _, it := range arr {
			add(it)
		}
	case []string:
		for _, it := range arr {
			add(it)
		}
	}
	return out
}

// aiModelsPublic 返回可给前端展示的模型列表（不含任何密钥）。
// 管理员勾选了「前台可选模型」时只返回勾选的那些（顺序一致，勾几个显示几个）；
// 没勾选时回退到旧逻辑：缓存里的全部模型，缓存为空则给出默认模型一条。
func aiModelsPublic(cfg map[string]any) []map[string]any {
	if enabled := aiEnabledModels(cfg); len(enabled) > 0 {
		out := make([]map[string]any, 0, len(enabled))
		for _, id := range enabled {
			info := aiModelCacheLookup(cfg, id)
			if info == nil {
				info = aiModelInfo(cfg, id)
			}
			out = append(out, map[string]any{
				"id": id, "contextWindow": asInt(info["contextWindow"]),
				"maxOutput": asInt(info["maxOutput"]), "source": asStr(info["source"]),
			})
		}
		return out
	}
	cache := aiModelsCache(cfg)
	if len(cache) > 0 {
		out := make([]map[string]any, 0, len(cache))
		for _, m := range cache {
			out = append(out, map[string]any{
				"id": asStr(m["id"]), "contextWindow": asInt(m["contextWindow"]),
				"maxOutput": asInt(m["maxOutput"]), "source": asStr(m["source"]),
			})
		}
		return out
	}
	model := strings.TrimSpace(asStr(cfg["model"]))
	if model == "" {
		return []map[string]any{}
	}
	info := aiModelInfo(cfg, model)
	return []map[string]any{{
		"id": model, "contextWindow": asInt(info["contextWindow"]),
		"maxOutput": asInt(info["maxOutput"]), "source": asStr(info["source"]),
	}}
}

// aiEffectiveMaxTokens 计算单次回复的 max_tokens：后台配置为正数且不超过模型最大输出时用配置，否则用模型最大输出。
func aiEffectiveMaxTokens(cfg map[string]any, modelID string) int64 {
	info := aiModelInfo(cfg, modelID)
	mo := asInt(info["maxOutput"])
	if mo <= 0 {
		mo = aiDefaultMaxOutput
	}
	mt := asInt(cfg["max_tokens"])
	if mt <= 0 || mt > mo {
		mt = mo
	}
	return mt
}

// ---------- 路由 ----------

func registerAIModelRoutes(a *App) {
	a.mux.HandleFunc("POST /api/admin/ai/models", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		var payload map[string]any
		_ = readJSON(r, &payload)
		if payload == nil {
			payload = map[string]any{}
		}
		cfg := aiGetConfig()
		base := strings.TrimSpace(asStr(payload["base_url"]))
		if base == "" {
			base = strings.TrimSpace(asStr(cfg["base_url"]))
		}
		key := strings.TrimSpace(asStr(payload["api_key"]))
		if key == "" || strings.HasPrefix(key, "****") {
			key = strings.TrimSpace(asStr(cfg["api_key"]))
		}
		if base == "" || key == "" {
			fail(w, 400, "请先填写接口地址和 API Key")
			return
		}
		models, err := aiFetchModels(base, key)
		if err != nil {
			fail(w, 502, "获取模型失败："+err.Error())
			return
		}
		cfg["models"] = models
		setSetting("ai_config", aiJSONString(cfg))
		okJSON(w, map[string]any{"ok": true, "models": models, "count": len(models)})
	})

	a.mux.HandleFunc("GET /api/ai/models", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireUser(w, r); !ok {
			return
		}
		cfg := aiGetConfig()
		okJSON(w, map[string]any{
			"ok": true, "models": aiModelsPublic(cfg), "defaultModel": aiCfgStr(cfg, "model"),
		})
	})
}
