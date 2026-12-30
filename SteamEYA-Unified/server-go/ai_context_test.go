package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func aiTestApp(t *testing.T) *App {
	t.Helper()
	root := t.TempDir()
	cfg := &Config{DataDir: root, DBPath: filepath.Join(root, "test.db"), AdminUser: "admin", AdminPass: "temporary"}
	if err := initDB(cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	// 小火人 + 普通用户
	if execSQL("INSERT INTO users(id,username,password_hash,nickname,is_ai,created_at) VALUES (101,'ai','','小火人',1,1)") == 0 {
		t.Fatal("fixture ai user")
	}
	if execSQL("INSERT INTO users(id,username,password_hash,created_at) VALUES (201,'u1','',1)") == 0 {
		t.Fatal("fixture user")
	}
	execSQL("INSERT INTO sessions(token,user_id,device_id,created_at,last_seen) VALUES ('utok',201,'local',1,1)")
	execSQL("INSERT INTO sessions(token,user_id,device_id,created_at,last_seen) VALUES ('atok',1,'local',1,1)")
	return &App{cfg: cfg, hub: newHub(), mux: http.NewServeMux()}
}

func aiTestInsertMsg(t *testing.T, room string, from int64, content string) int64 {
	t.Helper()
	id := execSQL("INSERT INTO messages(room, from_id, type, content, created_at) VALUES (?,?,?,?,?)",
		room, from, "text", content, nowMs())
	if id == 0 {
		t.Fatal("insert message failed")
	}
	return id
}

func TestAIEstimateTextTokens(t *testing.T) {
	if got := aiEstimateTextTokens("你好世界"); got != 3 { // 4*0.6=2.4 → 3
		t.Fatalf("han estimate = %d, want 3", got)
	}
	if got := aiEstimateTextTokens("hello"); got != 2 { // 5*0.3=1.5 → 2
		t.Fatalf("ascii estimate = %d, want 2", got)
	}
	if got := aiEstimateTextTokens(""); got != 0 {
		t.Fatalf("empty estimate = %d", got)
	}
}

func TestAIParseModelsResponse(t *testing.T) {
	// OpenAI 风格：没有能力字段 → 默认 100M / 60000
	models, err := aiParseModelsResponse([]byte(`{"object":"list","data":[{"id":"deepseek-chat","object":"model"}]}`))
	if err != nil || len(models) != 1 {
		t.Fatalf("parse openai: %v %v", models, err)
	}
	if asInt(models[0]["contextWindow"]) != aiDefaultContextWindow || asInt(models[0]["maxOutput"]) != aiDefaultMaxOutput || asStr(models[0]["source"]) != "default" {
		t.Fatalf("unexpected defaults: %v", models[0])
	}
	// OpenRouter 风格：带 context_length 与 top_provider
	models, err = aiParseModelsResponse([]byte(`{"data":[{"id":"x/y","context_length":128000,"top_provider":{"max_completion_tokens":8192}}]}`))
	if err != nil || len(models) != 1 {
		t.Fatalf("parse openrouter: %v %v", models, err)
	}
	if asInt(models[0]["contextWindow"]) != 128000 || asInt(models[0]["maxOutput"]) != 8192 || asStr(models[0]["source"]) != "provider" {
		t.Fatalf("unexpected provider meta: %v", models[0])
	}
	// 顶层数组 + 其他字段名
	models, err = aiParseModelsResponse([]byte(`[{"id":"a","context_window":64000,"max_output_tokens":4096}]`))
	if err != nil || len(models) != 1 || asInt(models[0]["contextWindow"]) != 64000 || asInt(models[0]["maxOutput"]) != 4096 {
		t.Fatalf("parse array: %v %v", models, err)
	}
	if _, err := aiParseModelsResponse([]byte(`{"error":"bad"}`)); err == nil {
		t.Fatal("want error for response without model list")
	}
}

func TestAICompressThreshold(t *testing.T) {
	cfg := map[string]any{"compress_threshold": 700000, "model_context_window": 100000000, "model_max_output": 60000, "model": "m"}
	if got := aiCompressThreshold(cfg, "m"); got != 700000 {
		t.Fatalf("default threshold = %d, want 700000", got)
	}
	cfg["model_context_window"] = 128000
	cfg["model_max_output"] = 60000
	if got := aiCompressThreshold(cfg, "m"); got != 128000-60000-aiContextReserveTokens {
		t.Fatalf("small window threshold = %d", got)
	}
}

func TestAICompressRowsWithFakeSummarizer(t *testing.T) {
	a := aiTestApp(t)
	orig := aiSummarizeFn
	defer func() { aiSummarizeFn = orig }()
	calls := 0
	aiSummarizeFn = func(a *App, cfg map[string]any, prev, chunk string, maxTokens int64) (string, error) {
		calls++
		if !strings.Contains(chunk, "旧消息") {
			t.Fatalf("chunk missing old messages: %q", chunk)
		}
		if !strings.Contains(prev, "旧摘要") {
			t.Fatalf("prev summary not passed: %q", prev)
		}
		return "新摘要", nil
	}
	rows := []map[string]any{}
	for i := 1; i <= 6; i++ {
		rows = append(rows, map[string]any{
			"id": int64(i), "from_id": int64(201), "type": "text",
			"content":   fmt.Sprintf("旧消息 %d：这是一段比较长的测试对话内容，用来触发摘要。", i),
			"from_name": "u1",
		})
	}
	summary, until, kept, n, err := aiCompressRows(a, map[string]any{}, "旧摘要", rows, 101, 10, 200)
	if err != nil {
		t.Fatal(err)
	}
	if calls == 0 || summary != "新摘要" || n == 0 {
		t.Fatalf("compress failed: calls=%d summary=%q n=%d", calls, summary, n)
	}
	if until <= 0 || until >= 6 {
		t.Fatalf("unexpected until=%d", until)
	}
	if len(kept) < 2 {
		t.Fatalf("should keep at least 2 rows, got %d", len(kept))
	}
	if asInt(kept[0]["id"]) != until+1 {
		t.Fatalf("kept rows should start after until: kept0=%v until=%d", kept[0]["id"], until)
	}
}

func TestAIPrivateContextAutoCompress(t *testing.T) {
	a := aiTestApp(t)
	room := chatPMRoom(201, 101)
	for i := 0; i < 6; i++ {
		aiTestInsertMsg(t, room, 201, strings.Repeat("这是一段很长的聊天内容，用来把上下文撑到阈值以上。", 3))
	}
	aiTestInsertMsg(t, room, 101, "好的，我记住了。")
	aiSaveConfig(map[string]any{
		"enabled": true, "auto_compress": true, "compress_threshold": 120, "compress_keep_tokens": 20,
		"compress_summary_max_tokens": 200, "model": "deepseek-flash",
	})
	aiUserSettingsSave(201, "请用简短中文回答", "", "")
	orig := aiSummarizeFn
	defer func() { aiSummarizeFn = orig }()
	aiSummarizeFn = func(a *App, cfg map[string]any, prev, chunk string, maxTokens int64) (string, error) {
		return "摘要：用户一直在测试上下文压缩。", nil
	}
	cfg := aiGetConfig()
	msgs := aiPrivateMessages(a, cfg, 201, 101, "你是小火人", "deepseek-flash", "", room)
	if len(msgs) == 0 {
		t.Fatal("no messages built")
	}
	foundSummary := false
	foundGlobal := false
	for _, m := range msgs {
		mm := m.(map[string]any)
		if asStr(mm["role"]) == "system" && strings.Contains(asStr(mm["content"]), "摘要：用户一直在测试") {
			foundSummary = true
		}
		if asStr(mm["role"]) == "system" && strings.Contains(asStr(mm["content"]), "请用简短中文回答") {
			foundGlobal = true
		}
	}
	if !foundSummary {
		t.Fatalf("summary system message not found in %v", msgs)
	}
	if !foundGlobal {
		t.Fatalf("global prompt system message not found in %v", msgs)
	}
	st := aiContextStateGet(201, 101)
	if asStr(st["summary"]) == "" || asInt(st["summary_until_msg_id"]) <= 0 {
		t.Fatalf("context state not saved: %v", st)
	}
	// 摘要边界之前的长消息不应再逐条出现
	before := 0
	for _, m := range msgs {
		mm := m.(map[string]any)
		if asStr(mm["role"]) == "user" && strings.Contains(asStr(mm["content"]), "用来把上下文撑到阈值以上") {
			before++
		}
	}
	if before > 2 {
		t.Fatalf("old messages should be summarized, got %d raw", before)
	}
}

func TestAIStreamCallOptsAndUsage(t *testing.T) {
	_ = aiTestApp(t)
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			w.WriteHeader(404)
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"你好\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":123,\"completion_tokens\":4}}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()
	aiSaveConfig(map[string]any{
		"base_url": srv.URL, "api_key": "k", "model": "user-model",
		"model_context_window": 1000000, "model_max_output": 65536, "max_tokens": 0,
	})
	var text string
	usage := aiStreamCall(nil, []any{map[string]any{"role": "user", "content": "hi"}},
		aiCallOpts{Model: "user-model", ReasoningEffort: "max"},
		func(kind, s string) {
			if kind == "delta" {
				text += s
			}
		})
	if text != "你好" || usage != 123 {
		t.Fatalf("stream text=%q usage=%d", text, usage)
	}
	if asStr(got["model"]) != "user-model" || asStr(got["reasoning_effort"]) != "max" || asInt(got["max_tokens"]) != 65536 {
		t.Fatalf("unexpected request body: %v", got)
	}
}

func TestAIPrivateClearContext(t *testing.T) {
	_ = aiTestApp(t)
	room := chatPMRoom(201, 101)
	aiTestInsertMsg(t, room, 201, "第一句")
	last := aiTestInsertMsg(t, room, 201, "第二句")
	aiSaveConfig(map[string]any{"auto_compress": true})
	cleared := aiClearContextForUser(201, 101)
	if cleared != last {
		t.Fatalf("clearedAfter=%d want %d", cleared, last)
	}
	st := aiContextStateGet(201, 101)
	if asInt(st["cleared_after_msg_id"]) != last || asStr(st["summary"]) != "" {
		t.Fatalf("unexpected state: %v", st)
	}
	if rows := aiPrivateRows(room, aiCtxBoundary(st)); len(rows) != 0 {
		t.Fatalf("rows after clear should be empty, got %d", len(rows))
	}
}

func TestAISaveConfigModelMeta(t *testing.T) {
	_ = aiTestApp(t)
	aiSaveConfig(map[string]any{"models": []any{
		map[string]any{"id": "m-small", "contextWindow": 128000, "maxOutput": 8192, "source": "provider"},
	}})
	cfg := aiSaveConfig(map[string]any{"model": "m-small"})
	if asInt(cfg["model_context_window"]) != 128000 || asInt(cfg["model_max_output"]) != 8192 {
		t.Fatalf("model meta not applied: %v %v", cfg["model_context_window"], cfg["model_max_output"])
	}
	cfg = aiSaveConfig(map[string]any{"model": "m-unknown"})
	if asInt(cfg["model_context_window"]) != aiDefaultContextWindow || asInt(cfg["model_max_output"]) != aiDefaultMaxOutput {
		t.Fatalf("unknown model should fall back to defaults: %v %v", cfg["model_context_window"], cfg["model_max_output"])
	}
}

func TestAIPrivateRoutes(t *testing.T) {
	a := aiTestApp(t)
	registerAIPrivateRoutes(a)
	registerAIModelRoutes(a)
	req := func(method, path, body, token string) (int, map[string]any) {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.AddCookie(&http.Cookie{Name: "token", Value: token})
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		a.mux.ServeHTTP(w, r)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	aiSaveConfig(map[string]any{"enabled": true, "model": "deepseek-flash"})

	code, out := req("GET", "/api/ai/private/settings", "", "utok")
	if code != 200 || !aiBool(out["ok"]) {
		t.Fatalf("get settings: %d %v", code, out)
	}
	if len(out["models"].([]any)) == 0 || out["efforts"] == nil {
		t.Fatalf("settings missing models/efforts: %v", out)
	}

	code, out = req("POST", "/api/ai/private/settings", `{"globalPrompt":"  回答简短一点  "}`, "utok")
	if code != 200 || asStr(out["globalPrompt"]) != "回答简短一点" {
		t.Fatalf("save prompt: %d %v", code, out)
	}
	code, out = req("POST", "/api/ai/private/settings", `{"reasoningEffort":"max"}`, "utok")
	if code != 200 || asStr(out["reasoningEffort"]) != "max" {
		t.Fatalf("save effort: %d %v", code, out)
	}
	code, _ = req("POST", "/api/ai/private/settings", `{"reasoningEffort":"ultra"}`, "utok")
	if code != 400 {
		t.Fatalf("invalid effort should be 400, got %d", code)
	}

	room := chatPMRoom(201, 101)
	for i := 0; i < 3; i++ {
		aiTestInsertMsg(t, room, 201, strings.Repeat("测试压缩对话内容。", 20))
	}
	orig := aiSummarizeFn
	defer func() { aiSummarizeFn = orig }()
	aiSummarizeFn = func(a *App, cfg map[string]any, prev, chunk string, maxTokens int64) (string, error) {
		return "压缩后的摘要", nil
	}
	aiSaveConfig(map[string]any{"compress_keep_tokens": 1})
	code, out = req("POST", "/api/ai/private/compress", "", "utok")
	if code != 200 || !aiBool(out["ok"]) {
		t.Fatalf("manual compress: %d %v", code, out)
	}
	if asInt(out["beforeTokens"]) <= asInt(out["afterTokens"]) {
		t.Fatalf("compress should reduce tokens: %v -> %v", out["beforeTokens"], out["afterTokens"])
	}
	code, out = req("POST", "/api/ai/private/clear", "", "utok")
	if code != 200 || !aiBool(out["ok"]) {
		t.Fatalf("clear: %d %v", code, out)
	}

	// 管理员获取模型：指向本地 mock 的 /models
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/models" || r.Header.Get("Authorization") != "Bearer sk-test" {
			w.WriteHeader(401)
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"mock-model","context_length":256000,"max_output_tokens":16000}]}`))
	}))
	defer mock.Close()
	code, out = req("POST", "/api/admin/ai/models", fmt.Sprintf(`{"base_url":%q,"api_key":"sk-test"}`, mock.URL), "atok")
	if code != 200 || !aiBool(out["ok"]) {
		t.Fatalf("admin fetch models: %d %v", code, out)
	}
	if len(aiModelsCache(aiGetConfig())) != 1 || asStr(aiModelsCache(aiGetConfig())[0]["id"]) != "mock-model" {
		t.Fatalf("models cache not saved: %v", aiModelsCache(aiGetConfig()))
	}
	code, _ = req("POST", "/api/admin/ai/models", fmt.Sprintf(`{"base_url":%q,"api_key":"sk-test"}`, mock.URL), "utok")
	if code != 403 {
		t.Fatalf("non-admin should be 403, got %d", code)
	}
}

func TestAIPrivateWSReplyUsesUserModel(t *testing.T) {
	a := chatTestApp(t) // 注册了 chat / ws / sync；用户 11 有 token 'test'，13 是 AI
	execUpdate("UPDATE users SET is_ai=1 WHERE id=13")
	registerAIPrivateRoutes(a)

	gotCh := make(chan map[string]any, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			w.WriteHeader(404)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		gotCh <- body
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"收到\"}}]}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	aiSaveConfig(map[string]any{
		"enabled": true, "base_url": srv.URL, "api_key": "k", "model": "admin-model",
		"model_context_window": 1000000, "model_max_output": 65536, "max_tokens": 0, "cooldown_sec": 0,
		"models": []any{map[string]any{"id": "user-model", "contextWindow": 1000000, "maxOutput": 65536, "source": "provider"}},
	})
	aiUserSettingsSave(11, "全局提示词内容", "user-model", "max")

	finished := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(finished)
		a.mux.ServeHTTP(w, r)
	}))
	defer server.Close()
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/ws?token=test", nil)
	if err != nil {
		t.Fatal(err)
	}
	// A hijacked WebSocket is not waited on by httptest.Server.Close.
	defer func() {
		_ = conn.Close()
		select {
		case <-finished:
		case <-time.After(5 * time.Second):
			t.Error("websocket handler did not stop")
		}
	}()
	_ = conn.SetReadDeadline(time.Now().Add(8 * time.Second))

	// 跳过 ready / online
	for i := 0; i < 2; i++ {
		var m map[string]any
		if err := conn.ReadJSON(&m); err != nil {
			t.Fatalf("handshake frame: %v", err)
		}
	}
	if err := conn.WriteJSON(map[string]any{"type": "chat", "msgType": "text", "content": "你好", "to": 13}); err != nil {
		t.Fatal(err)
	}
	var final map[string]any
	for i := 0; i < 20; i++ {
		var m map[string]any
		if err := conn.ReadJSON(&m); err != nil {
			t.Fatalf("read frame: %v", err)
		}
		if asStr(m["type"]) == "chat" && asInt(m["fromId"]) == 13 {
			final = m
			break
		}
	}
	if final == nil {
		t.Fatal("no AI reply chat frame received")
	}
	if asStr(final["content"]) != "收到" {
		t.Fatalf("unexpected AI reply: %v", final)
	}
	select {
	case body := <-gotCh:
		if asStr(body["model"]) != "user-model" || asStr(body["reasoning_effort"]) != "max" || asInt(body["max_tokens"]) != 65536 {
			t.Fatalf("unexpected model request: %v", body)
		}
		msgs, _ := body["messages"].([]any)
		foundGlobal := false
		for _, x := range msgs {
			if mm, ok := x.(map[string]any); ok && strings.Contains(asStr(mm["content"]), "全局提示词内容") {
				foundGlobal = true
			}
		}
		if !foundGlobal {
			t.Fatalf("global prompt missing in request messages: %v", msgs)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("model request not captured")
	}
}
