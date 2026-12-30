package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func quizResetQASchema() {
	qaV2SchemaMu.Lock()
	qaV2SchemaReady = false
	qaV2SchemaMu.Unlock()
	miscQASchemaOnce = sync.Once{}
}

func quizTestApp(t *testing.T) *App {
	t.Helper()
	a := aiTestApp(t)
	quizResetQASchema()
	qaV2EnsureSchema()
	return a
}

func TestQuizParseTextQuestion(t *testing.T) {
	// 单选题 + 题号 + UI 噪声
	clean, err := quizParseTextQuestion("1. 下列说法正确的是（ ）\nA. 甲选项\nB. 乙选项\nC. 丙选项\nD. 丁选项\n提交")
	if err != nil {
		t.Fatal(err)
	}
	if clean.Type != "choice" || len(clean.Options) != 4 {
		t.Fatalf("unexpected clean: %+v", clean)
	}
	if strings.Contains(clean.Stem, "1.") || strings.Contains(clean.Stem, "提交") {
		t.Fatalf("stem not clean: %q", clean.Stem)
	}
	if clean.Options[1].Text != "乙选项" {
		t.Fatalf("option not clean: %+v", clean.Options)
	}

	// 多选
	clean, err = quizParseTextQuestion("（多选）下列属于水果的有？ A. 苹果 B. 香蕉 C. 土豆 D. 白菜")
	if err != nil || clean.Type != "multi" || len(clean.Options) != 4 {
		t.Fatalf("multi parse: %+v %v", clean, err)
	}

	// 判断题（无选项自动补 正确/错误）
	clean, err = quizParseTextQuestion("判断题：地球是圆的。")
	if err != nil || clean.Type != "judge" || len(clean.Options) != 2 || clean.Options[0].Text != "正确" {
		t.Fatalf("judge parse: %+v %v", clean, err)
	}

	// 填空题
	clean, err = quizParseTextQuestion("请简述光合作用的意义。")
	if err != nil || clean.Type != "fill" || len(clean.Options) != 0 {
		t.Fatalf("fill parse: %+v %v", clean, err)
	}

	// 清洗：markdown / 答案 / 解析 / UI 行
	clean, err = quizParseTextQuestion("**题目：** 第2题 下列关于速度的说法正确的是\nA. **速度是矢量**\nB. 速度是标量\nC. 速度没有方向\nD. 速度单位是米\n答案：A\n解析：速度有方向，是矢量。")
	if err != nil {
		t.Fatal(err)
	}
	if clean.Options[0].Text != "速度是矢量" {
		t.Fatalf("markdown not cleaned: %q", clean.Options[0].Text)
	}
	if strings.Contains(clean.Stem, "答案") || strings.Contains(clean.Stem, "解析") || strings.Contains(clean.Stem, "第2题") {
		t.Fatalf("stem not clean: %q", clean.Stem)
	}
	for _, o := range clean.Options {
		if strings.Contains(o.Text, "答案") || strings.Contains(o.Text, "解析") || strings.Contains(o.Text, "**") {
			t.Fatalf("option not clean: %q", o.Text)
		}
	}
}

func TestQuizLooksLikeQuestion(t *testing.T) {
	for _, s := range []string{"简洁一点", "谢谢", "你好", "好的", "再短一点"} {
		clean, err := quizParseTextQuestion(s)
		if err != nil {
			continue // 解析失败同样不会按题目处理
		}
		if quizLooksLikeQuestion(clean) {
			t.Fatalf("%q should not look like a question", s)
		}
	}
	for _, s := range []string{
		"下列关于水的说法正确的是？ A. 水由氢和氧组成 B. 水不是化合物 C. 水不能电解 D. 水有毒",
		"判断题：地球是圆的。",
		"请简述光合作用的意义。",
		"中国的首都是哪里？",
	} {
		clean, err := quizParseTextQuestion(s)
		if err != nil {
			t.Fatalf("parse %q: %v", s, err)
		}
		if !quizLooksLikeQuestion(clean) {
			t.Fatalf("%q should look like a question", s)
		}
	}
}

func TestQuizReplyNonQuestionFallsBack(t *testing.T) {
	a := quizTestApp(t)
	cfg := aiSaveConfig(map[string]any{"quiz_enabled": true, "quiz_course_id": "chat-quiz", "quiz_store_answers": true})
	trigger := map[string]any{"id": int64(1), "msgType": "text", "type": "text", "content": "简洁一点"}
	if quizReply(a, cfg, 201, 101, trigger, "sid", "pm:101:201", "小火人", "") {
		t.Fatal("non-question should fall back to normal AI")
	}
	row := queryMap("SELECT COUNT(*) AS c FROM qa_questions_v2")
	if asInt(row["c"]) != 0 {
		t.Fatalf("non-question should not be persisted, count=%d", asInt(row["c"]))
	}
}

func TestQuizActionShortenAndRegenerate(t *testing.T) {
	a := aiTestApp(t)
	quizResetQASchema()
	qaV2EnsureSchema()
	registerQuizUserRoutes(a)

	answerJSON := `{"type":"choice","answer_letter":"A","answer_text":"水由氢和氧组成","explain":"水是化合物","confidence":0.95}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			w.WriteHeader(404)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		content := answerJSON
		if msgs, ok := body["messages"].([]any); ok {
			for _, m := range msgs {
				mm, _ := m.(map[string]any)
				if s := asStr(mm["content"]); strings.Contains(s, "简写") {
					content = "答案：A（简写）"
				}
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": content}}},
		})
	}))
	defer srv.Close()
	aiSaveConfig(map[string]any{
		"enabled": true, "base_url": srv.URL, "api_key": "k", "model": "mock-model",
		"model_context_window": 1000000, "model_max_output": 65536, "max_tokens": 0, "cooldown_sec": 0,
		"quiz_enabled": true, "quiz_course_id": "chat-quiz", "quiz_threshold": 0.85,
		"quiz_stem_min": 0.75, "quiz_ambiguity_gap": 0.05, "quiz_allow_pending": true,
		"quiz_store_answers": false, "quiz_hit_prefix": true, "quiz_answer_max_tokens": 4000,
	})

	room := chatPMRoom(201, 101)
	qid := execSQL("INSERT INTO messages(room, from_id, type, content, created_at) VALUES (?,?,?,?,?)",
		room, 201, "text", "下列关于水的说法正确的是？ A. 水由氢和氧组成 B. 水不是化合物 C. 水不能电解 D. 水有毒", nowMs())
	aidMsg := execSQL("INSERT INTO messages(room, from_id, to_id, type, content, created_at) VALUES (?,?,?,?,?,?)",
		room, 101, 201, "text", "答案：A. 水由氢和氧组成\n解析：水是化合物", nowMs()+1)
	if qid == 0 || aidMsg == 0 {
		t.Fatal("fixture messages")
	}
	req := func(token, body string) (int, map[string]any) {
		r := httptest.NewRequest("POST", "/api/ai/quiz/action", strings.NewReader(body))
		if token != "" {
			r.AddCookie(&http.Cookie{Name: "token", Value: token})
		}
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		a.mux.ServeHTTP(w, r)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	if code, _ := req("", `{"action":"shorten","messageId":`+asStr(aidMsg)+`}`); code != 401 {
		t.Fatalf("unauthenticated should be 401, got %d", code)
	}
	waitContent := func(sub string) string {
		for i := 0; i < 100; i++ {
			row := queryMap("SELECT content FROM messages WHERE room = ? AND from_id = 101 AND id > ? ORDER BY id DESC LIMIT 1", room, aidMsg)
			if row != nil && strings.Contains(asStr(row["content"]), sub) {
				return asStr(row["content"])
			}
			time.Sleep(20 * time.Millisecond)
		}
		return ""
	}

	code, out := req("utok", `{"action":"shorten","messageId":`+asStr(aidMsg)+`}`)
	if code != 200 || !aiBool(out["ok"]) {
		t.Fatalf("shorten request: %d %v", code, out)
	}
	if got := waitContent("简写"); got == "" {
		t.Fatal("shorten reply not persisted")
	}

	last := queryMap("SELECT id FROM messages WHERE room = ? AND from_id = 101 ORDER BY id DESC LIMIT 1", room)
	code, out = req("utok", `{"action":"regenerate","messageId":`+asStr(asInt(last["id"]))+`}`)
	if code != 200 || !aiBool(out["ok"]) {
		t.Fatalf("regenerate request: %d %v", code, out)
	}
	if got := waitContent("答案：A. 水由氢和氧组成"); got == "" {
		t.Fatal("regenerate reply not persisted")
	}
}

func TestQuizCleanFromParsed(t *testing.T) {
	parsed := map[string]any{
		"type": "choice",
		"stem": "12:30\n【单选题】1. **下列关于水的说法正确的是？**\n提交",
		"options": []any{
			map[string]any{"label": "Ａ", "text": "A. **水由氢和氧组成**"},
			map[string]any{"key": "B", "text": "水不是化合物"},
			map[string]any{"label": "C", "text": "水不能电解"},
			map[string]any{"label": "D", "text": "水有毒"},
		},
		"confidence": 0.93,
	}
	clean, conf := quizCleanFromParsed(parsed)
	if clean == nil || conf < 0.9 {
		t.Fatalf("clean failed: %+v %v", clean, conf)
	}
	if clean.Stem != "下列关于水的说法正确的是？" {
		t.Fatalf("unexpected stem: %q", clean.Stem)
	}
	if len(clean.Options) != 4 || clean.Options[0].Label != "A" || clean.Options[0].Text != "水由氢和氧组成" {
		t.Fatalf("unexpected options: %+v", clean.Options)
	}
}

func TestQuizStemOnlyMatchesChoice(t *testing.T) {
	a := quizTestApp(t)
	_ = a
	cfg := aiSaveConfig(map[string]any{
		"quiz_enabled": true, "quiz_course_id": "chat-quiz", "quiz_threshold": 0.9,
		"quiz_stem_min": 0.1, "quiz_ambiguity_gap": 0.05, "quiz_allow_pending": true,
	})
	courseID := quizEnsureCourse(cfg)
	opts := []map[string]any{
		{"label": "A", "text": "“首选项”/“单位与标尺”"},
		{"label": "B", "text": "“首选项”/“用户界面”"},
		{"label": "C", "text": "“首选项”/“常规”"},
		{"label": "D", "text": "“首选项”/“性能”"},
	}
	if _, err := qaV2ImportVerified(courseID, "choice", "执行（ ）命令，可以设置浮动控制面板的颜色深浅。", opts, []string{"B"}, "import"); err != nil {
		t.Fatal(err)
	}
	clean, err := quizParseTextQuestion("执行命令，可以设置浮动控制面板的颜色深浅。")
	if err != nil {
		t.Fatal(err)
	}
	if len(clean.Options) != 0 {
		t.Fatalf("expected stem-only parse, got %+v", clean)
	}
	ans := quizFindBankAnswer(cfg, courseID, clean)
	if ans == nil || len(ans.Labels) != 1 || ans.Labels[0] != "B" || len(ans.Texts) != 1 || ans.Texts[0] != "“首选项”/“用户界面”" || !ans.Verified {
		t.Fatalf("stem-only should hit choice: %+v", ans)
	}
	// 加疑问/口语词、少标点、少占位符都应命中
	for _, q := range []string{
		"执行什么命令，可以设置浮动控制面板的颜色深浅。",
		"执行哪个命令，可以设置浮动控制面板的颜色深浅。",
		"执行啥命令，可以设置浮动控制面板的颜色深浅。",
		"执行命令可以设置浮动控制面板的颜色深浅",
		"设置浮动控制面板的颜色深浅。",
		"浮动控制面板",
		"浮动控制面板的颜色",
		"执行___命令，可以设置浮动",
		"设置浮动控制面版的颜色深浅。",
	} {
		qc, err := quizParseTextQuestion(q)
		if err != nil {
			t.Fatalf("parse %q: %v", q, err)
		}
		qa := quizFindBankAnswer(cfg, courseID, qc)
		if qa == nil || len(qa.Labels) != 1 || qa.Labels[0] != "B" {
			t.Fatalf("%q should hit B, got %+v", q, qa)
		}
	}
	// 带选项、题干多了“什么”也应命中
	full, err := quizParseTextQuestion("执行什么命令，可以设置浮动控制面板的颜色深浅？ A. “首选项”/“单位与标尺” B. “首选项”/“用户界面” C. “首选项”/“常规” D. “首选项”/“性能”")
	if err != nil {
		t.Fatal(err)
	}
	if fa := quizFindBankAnswer(cfg, courseID, full); fa == nil || len(fa.Labels) != 1 || fa.Labels[0] != "B" {
		t.Fatalf("full options with 什么 should hit B, got %+v", fa)
	}
	// 无关文字不能误命中
	c2, err := quizParseTextQuestion("完全无关的另一段文字内容测试。")
	if err != nil {
		t.Fatal(err)
	}
	if ans2 := quizFindBankAnswer(cfg, courseID, c2); ans2 != nil {
		t.Fatalf("unrelated text should not hit: %+v", ans2)
	}
	// 否定冲突：可以/不能 不能互相命中
	if _, err := qaV2ImportVerified(courseID, "choice", "执行（ ）命令，不能清除文档中的参考线。", []map[string]any{
		{"label": "A", "text": "“编辑”/“清除”"}, {"label": "B", "text": "“视图”/“参考线”/“清除参考线”"},
		{"label": "C", "text": "“编辑”/“粘贴”"}, {"label": "D", "text": "“编辑”/“剪切”"},
	}, []string{"C"}, "import"); err != nil {
		t.Fatal(err)
	}
	c3, err := quizParseTextQuestion("执行什么命令，可以清除文档中的参考线。")
	if err != nil {
		t.Fatal(err)
	}
	if ans3 := quizFindBankAnswer(cfg, courseID, c3); ans3 != nil {
		t.Fatalf("negation conflict should not hit: %+v", ans3)
	}
}

func TestQuizFindBankAnswerPendingAndConflict(t *testing.T) {
	a := quizTestApp(t)
	_ = a
	cfg := aiSaveConfig(map[string]any{
		"quiz_enabled": true, "quiz_course_id": "chat-quiz", "quiz_threshold": 0.85,
		"quiz_stem_min": 0.75, "quiz_ambiguity_gap": 0.05, "quiz_allow_pending": true,
	})
	courseID := quizEnsureCourse(cfg)
	if courseID != "chat-quiz" {
		t.Fatalf("course = %q", courseID)
	}
	clean, err := quizParseTextQuestion("下列关于水的说法正确的是？ A. 水由氢和氧组成 B. 水不是化合物 C. 水不能电解 D. 水有毒")
	if err != nil {
		t.Fatal(err)
	}
	parsed := map[string]any{
		"labels": []string{"A"}, "answer_texts": []string{"水由氢和氧组成"},
		"explain": "水是化合物", "confidence": 0.95, "type": "choice",
	}
	res, err := qaV2PersistAI(courseID, clean, parsed, "mock-model", 201)
	if err != nil || res == nil {
		t.Fatalf("persist: %v %v", res, err)
	}

	// 精确命中 pending
	ans := quizFindBankAnswer(cfg, courseID, clean)
	if ans == nil || ans.Labels[0] != "A" || ans.Texts[0] != "水由氢和氧组成" || !ans.Pending || ans.Explain != "水是化合物" {
		t.Fatalf("exact pending hit: %+v", ans)
	}
	// 模糊命中 pending（换了个别字/标点）
	clean2, err := quizParseTextQuestion("以下关于水的说法正确的是? A. 水由氢和氧组成 B. 水不是化合物 C. 水不能电解 D. 水有毒")
	if err != nil {
		t.Fatal(err)
	}
	ans = quizFindBankAnswer(cfg, courseID, clean2)
	if ans == nil || ans.Labels[0] != "A" || !ans.Pending {
		t.Fatalf("fuzzy pending hit: %+v", ans)
	}
	// 关闭 allow_pending 后 pending 不参与模糊命中
	cfgOff := aiSaveConfig(map[string]any{"quiz_allow_pending": false})
	if ans := quizFindBankAnswer(cfgOff, courseID, clean2); ans != nil {
		t.Fatalf("pending should not hit when disabled: %+v", ans)
	}

	// 数字冲突：1+1 不能命中 1+2
	c1, _ := quizParseTextQuestion("1+1=? A. 1 B. 2 C. 3 D. 4")
	if c1 == nil {
		t.Fatal("parse 1+1")
	}
	if _, err := qaV2PersistAI(courseID, c1, map[string]any{
		"labels": []string{"B"}, "answer_texts": []string{"2"}, "confidence": 0.95, "type": "choice",
	}, "mock-model", 201); err != nil {
		t.Fatal(err)
	}
	c2, err := quizParseTextQuestion("1+2=? A. 1 B. 2 C. 3 D. 4")
	if err != nil {
		t.Fatal(err)
	}
	if ans := quizFindBankAnswer(cfg, courseID, c2); ans != nil {
		t.Fatalf("number conflict should not hit: %+v", ans)
	}
}

func quizTestMockAI(t *testing.T, answerJSON string, ocrJSON string) (*httptest.Server, *int64, *int64) {
	t.Helper()
	var answerCalls, ocrCalls int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			w.WriteHeader(404)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		isOCR := false
		if msgs, ok := body["messages"].([]any); ok {
			for _, m := range msgs {
				mm, _ := m.(map[string]any)
				if arr, ok := mm["content"].([]any); ok {
					for _, c := range arr {
						if cm, ok := c.(map[string]any); ok && asStr(cm["type"]) == "image_url" {
							isOCR = true
						}
					}
				}
			}
		}
		content := answerJSON
		if isOCR {
			atomic.AddInt64(&ocrCalls, 1)
			content = ocrJSON
		} else {
			atomic.AddInt64(&answerCalls, 1)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": content}}},
		})
	}))
	return srv, &answerCalls, &ocrCalls
}

func quizWSReadChat(t *testing.T, conn *websocket.Conn, fromID int64) map[string]any {
	t.Helper()
	for i := 0; i < 30; i++ {
		var m map[string]any
		if err := conn.ReadJSON(&m); err != nil {
			t.Fatalf("read frame: %v", err)
		}
		if asStr(m["type"]) == "chat" && asInt(m["fromId"]) == fromID {
			return m
		}
	}
	t.Fatalf("no chat frame from %d", fromID)
	return nil
}

func quizOpenWS(t *testing.T, a *App) *websocket.Conn {
	t.Helper()
	wsDone := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(wsDone)
		a.mux.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/ws?token=test", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = conn.Close()
		select {
		case <-wsDone:
		case <-time.After(2 * time.Second):
			t.Error("websocket did not close")
		}
	})
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	for i := 0; i < 2; i++ {
		var m map[string]any
		if err := conn.ReadJSON(&m); err != nil {
			t.Fatalf("handshake: %v", err)
		}
	}
	return conn
}

func TestQuizPrivateWSFlow(t *testing.T) {
	a := chatTestApp(t)
	execUpdate("UPDATE users SET is_ai=1 WHERE id=13")
	quizResetQASchema()
	qaV2EnsureSchema()
	registerAIPrivateRoutes(a)

	answerJSON := `{"type":"choice","answer_letter":"A","answer_text":"水由氢和氧组成","explain":"水是化合物","confidence":0.95}`
	ocrJSON := `{"type":"choice","stem":"【单选题】1. 下列关于水的说法正确的是？","options":[{"label":"A","text":"水由氢和氧组成"},{"label":"B","text":"水不是化合物"},{"label":"C","text":"水不能电解"},{"label":"D","text":"水有毒"}],"confidence":0.96}`
	srv, answerCalls, ocrCalls := quizTestMockAI(t, answerJSON, ocrJSON)
	defer srv.Close()

	aiSaveConfig(map[string]any{
		"enabled": true, "base_url": srv.URL, "api_key": "k", "model": "mock-model",
		"model_context_window": 1000000, "model_max_output": 65536, "max_tokens": 0, "cooldown_sec": 0,
		"quiz_enabled": true, "quiz_course_id": "chat-quiz", "quiz_threshold": 0.85,
		"quiz_stem_min": 0.75, "quiz_ambiguity_gap": 0.05, "quiz_allow_pending": true,
		"quiz_store_answers": true, "quiz_hit_prefix": true, "quiz_answer_max_tokens": 4000,
	})
	aiUserQuizModeSet(11, true)

	conn := quizOpenWS(t, a)

	// 第一次：文字题，题库没有 → AI 作答并入库
	q1 := "下列关于水的说法正确的是？ A. 水由氢和氧组成 B. 水不是化合物 C. 水不能电解 D. 水有毒"
	if err := conn.WriteJSON(map[string]any{"type": "chat", "msgType": "text", "content": q1, "to": 13}); err != nil {
		t.Fatal(err)
	}
	rep := quizWSReadChat(t, conn, 13)
	content := asStr(rep["content"])
	if !strings.Contains(content, "AI 作答") || !strings.Contains(content, "答案：A. 水由氢和氧组成") || !strings.Contains(content, "解析：水是化合物") {
		t.Fatalf("unexpected first reply: %q", content)
	}
	if atomic.LoadInt64(answerCalls) != 1 {
		t.Fatalf("answer calls = %d", atomic.LoadInt64(answerCalls))
	}
	// 入库内容必须干净
	row := queryMap("SELECT * FROM qa_questions_v2 WHERE course_id = 'chat-quiz'")
	if row == nil {
		t.Fatal("question not persisted")
	}
	if asStr(row["stem"]) != "下列关于水的说法正确的是？" {
		t.Fatalf("stored stem not clean: %q", row["stem"])
	}
	opts := qaV2LoadOptions(asInt(row["id"]))
	if len(opts) != 4 || asStr(opts[0]["text"]) != "水由氢和氧组成" {
		t.Fatalf("stored options not clean: %v", opts)
	}
	if asStr(row["status"]) != "pending" {
		t.Fatalf("status = %q", row["status"])
	}
	rev := qaV2CurrentRevision(row)
	if asStr(rev["explain"]) != "水是化合物" {
		t.Fatalf("explain not stored: %v", rev["explain"])
	}

	// 第二次：文字略有不同（换字/标点/题号/UI 噪声）→ 命中题库并独立复核
	q2 := "第1题 以下关于水的说法正确的是? A、水由氢和氧组成 B、水不是化合物 C、水不能电解 D、水有毒 提交"
	if err := conn.WriteJSON(map[string]any{"type": "chat", "msgType": "text", "content": q2, "to": 13}); err != nil {
		t.Fatal(err)
	}
	rep = quizWSReadChat(t, conn, 13)
	content = asStr(rep["content"])
	if !strings.Contains(content, "题库命中") || !strings.Contains(content, "答案：A. 水由氢和氧组成") {
		t.Fatalf("unexpected second reply: %q", content)
	}
	if atomic.LoadInt64(answerCalls) != 2 || !strings.Contains(content, "【题库答案】") || !strings.Contains(content, "【AI 答案】") {
		t.Fatalf("bank hit must include one independent AI response, calls=%d text=%q", atomic.LoadInt64(answerCalls), content)
	}
	if atomic.LoadInt64(ocrCalls) != 0 {
		t.Fatalf("text flow should not call OCR, ocr calls = %d", atomic.LoadInt64(ocrCalls))
	}
}

func TestQuizImageOCRFlow(t *testing.T) {
	a := chatTestApp(t)
	execUpdate("UPDATE users SET is_ai=1 WHERE id=13")
	quizResetQASchema()
	qaV2EnsureSchema()
	registerAIPrivateRoutes(a)

	answerJSON := `{"type":"choice","answer_letter":"B","answer_text":"乙选项","explain":"乙是对的","confidence":0.95}`
	ocrJSON := `{"type":"choice","stem":"**1. 下列说法正确的是（ ）**\n提交","options":[{"label":"A","text":"**甲选项**"},{"label":"B","text":"乙选项"},{"label":"C","text":"丙选项"},{"label":"D","text":"丁选项"}],"confidence":0.96}`
	srv, answerCalls, ocrCalls := quizTestMockAI(t, answerJSON, ocrJSON)
	defer srv.Close()

	aiSaveConfig(map[string]any{
		"enabled": true, "base_url": srv.URL, "api_key": "k", "model": "mock-vision",
		"model_context_window": 1000000, "model_max_output": 65536, "max_tokens": 0, "cooldown_sec": 0,
		"quiz_enabled": true, "quiz_course_id": "chat-quiz", "quiz_threshold": 0.85,
		"quiz_stem_min": 0.75, "quiz_ambiguity_gap": 0.05, "quiz_allow_pending": true,
		"quiz_store_answers": true, "quiz_hit_prefix": true, "quiz_answer_max_tokens": 4000,
	})
	aiUserQuizModeSet(11, true)

	// 造一张本地图片（1x1 PNG）供 aiImageDataURL 读取
	a.cfg.UploadDir = filepath.Join(t.TempDir(), "uploads")
	imgDir := filepath.Join(a.cfg.UploadDir, "images")
	if err := os.MkdirAll(imgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	pngBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 0}
	if err := os.WriteFile(filepath.Join(imgDir, "quiz-test.png"), pngBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	conn := quizOpenWS(t, a)
	if err := conn.WriteJSON(map[string]any{
		"type": "chat", "msgType": "image", "content": "", "to": 13,
		"file": map[string]any{"url": "/uploads/images/quiz-test.png", "name": "quiz-test.png", "size": len(pngBytes)},
	}); err != nil {
		t.Fatal(err)
	}
	rep := quizWSReadChat(t, conn, 13)
	content := asStr(rep["content"])
	if !strings.Contains(content, "AI 作答") || !strings.Contains(content, "答案：B. 乙选项") {
		t.Fatalf("unexpected image reply: %q", content)
	}
	if atomic.LoadInt64(ocrCalls) != 1 || atomic.LoadInt64(answerCalls) != 1 {
		t.Fatalf("calls ocr=%d answer=%d", atomic.LoadInt64(ocrCalls), atomic.LoadInt64(answerCalls))
	}
	row := queryMap("SELECT * FROM qa_questions_v2 WHERE course_id = 'chat-quiz'")
	if row == nil || asStr(row["stem"]) != "下列说法正确的是（ ）" {
		t.Fatalf("stored stem not clean: %v", row)
	}
	opts := qaV2LoadOptions(asInt(row["id"]))
	if len(opts) != 4 || asStr(opts[0]["text"]) != "甲选项" {
		t.Fatalf("stored options not clean: %v", opts)
	}

	// 同一道题再发文字（不同标点）→ 题库命中并独立复核
	if err := conn.WriteJSON(map[string]any{"type": "chat", "msgType": "text", "content": "下列说法正确的是? A. 甲选项 B. 乙选项 C. 丙选项 D. 丁选项", "to": 13}); err != nil {
		t.Fatal(err)
	}
	rep = quizWSReadChat(t, conn, 13)
	content = asStr(rep["content"])
	if !strings.Contains(content, "题库命中") || !strings.Contains(content, "答案：B. 乙选项") {
		t.Fatalf("unexpected text-after-image reply: %q", content)
	}
	if atomic.LoadInt64(answerCalls) != 2 || atomic.LoadInt64(ocrCalls) != 1 || !strings.Contains(content, "【AI 答案】") {
		t.Fatalf("text bank hit should verify once without OCR: ocr=%d answer=%d", atomic.LoadInt64(ocrCalls), atomic.LoadInt64(answerCalls))
	}
}

func TestQuizSettingsToggle(t *testing.T) {
	a := quizTestApp(t)
	registerAIPrivateRoutes(a)
	req := func(method, path, body string) (int, map[string]any) {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.AddCookie(&http.Cookie{Name: "token", Value: "utok"})
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		a.mux.ServeHTTP(w, r)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	code, out := req("POST", "/api/ai/private/settings", `{"quizMode":true}`)
	if code != 200 || !aiBool(out["quizMode"]) || !aiBool(out["quizEnabled"]) {
		t.Fatalf("enable quiz: %d %v", code, out)
	}
	if !aiUserQuizMode(201) {
		t.Fatal("quiz mode not saved")
	}
	code, out = req("POST", "/api/ai/private/settings", `{"quizMode":false}`)
	if code != 200 || aiBool(out["quizMode"]) {
		t.Fatalf("disable quiz: %d %v", code, out)
	}
	// 其它设置不能把 quiz_mode 冲掉
	aiUserQuizModeSet(201, true)
	req("POST", "/api/ai/private/settings", `{"globalPrompt":"x"}`)
	if !aiUserQuizMode(201) {
		t.Fatal("global prompt save reset quiz mode")
	}
}

func TestQuizAdminTestMatchAndLogs(t *testing.T) {
	a := quizTestApp(t)
	registerAIPrivateRoutes(a)
	registerQuizAdminRoutes(a)
	cfg := aiSaveConfig(map[string]any{"quiz_enabled": true, "quiz_course_id": "chat-quiz", "quiz_threshold": 0.85, "quiz_stem_min": 0.75, "quiz_ambiguity_gap": 0.05, "quiz_allow_pending": true})
	courseID := quizEnsureCourse(cfg)
	clean, err := quizParseTextQuestion("下列关于水的说法正确的是？ A. 水由氢和氧组成 B. 水不是化合物 C. 水不能电解 D. 水有毒")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := qaV2PersistAI(courseID, clean, map[string]any{
		"labels": []string{"A"}, "answer_texts": []string{"水由氢和氧组成"}, "explain": "水是化合物",
		"confidence": 0.95, "type": "choice",
	}, "mock-model", 201); err != nil {
		t.Fatal(err)
	}
	req := func(method, path, body, token string) (int, map[string]any) {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.AddCookie(&http.Cookie{Name: "token", Value: token})
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		a.mux.ServeHTTP(w, r)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	code, out := req("POST", "/api/admin/quiz/test-match", `{"text":"以下关于水的说法正确的是? A. 水由氢和氧组成 B. 水不是化合物 C. 水不能电解 D. 水有毒"}`, "atok")
	if code != 200 || !aiBool(out["ok"]) || !aiBool(out["hit"]) {
		t.Fatalf("test-match: %d %v", code, out)
	}
	ans, _ := out["answer"].(map[string]any)
	if ans == nil || asStr(ans["explain"]) != "水是化合物" || !aiBool(ans["pending"]) {
		t.Fatalf("test-match answer: %v", ans)
	}
	code, _ = req("POST", "/api/admin/quiz/test-match", `{"text":"1+1=? A. 1 B. 2"}`, "utok")
	if code != 403 {
		t.Fatalf("non-admin should be 403, got %d", code)
	}
	code, out = req("GET", "/api/admin/quiz/logs?limit=10", "", "atok")
	if code != 200 || !aiBool(out["ok"]) {
		t.Fatalf("logs: %d %v", code, out)
	}
}

func TestQuizImageFragmentStreamsRankedAndCapped(t *testing.T) {
	a := chatTestApp(t)
	execUpdate("UPDATE users SET is_ai=1 WHERE id=13")
	quizResetQASchema()
	qaV2EnsureSchema()
	registerAIPrivateRoutes(a)
	cfg := panelConfig()
	courseID := quizEnsureCourse(cfg)
	for _, s := range []string{panelStem, "查看浮动控制面板", "浮动控制面板", "如何改变浮动控制面板的大小"} {
		importPanel(t, courseID, s, "B")
	}
	srv, answerCalls, ocrCalls := quizTestMockAI(t,
		`{"type":"choice","answer_letter":"C","answer_text":"常规设置","confidence":0.9}`,
		`{"type":"choice","stem":"浮动控制面板","options":[],"confidence":0.97}`)
	defer srv.Close()
	aiSaveConfig(map[string]any{"enabled": true, "base_url": srv.URL, "api_key": "test", "model": "mock-vision", "cooldown_sec": 0})
	aiUserQuizModeSet(11, true)
	a.cfg.UploadDir = t.TempDir()
	if err := os.MkdirAll(filepath.Join(a.cfg.UploadDir, "images"), 0o755); err != nil {
		t.Fatal(err)
	}
	pngBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 0}
	if err := os.WriteFile(filepath.Join(a.cfg.UploadDir, "images", "panel.png"), pngBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	conn := quizOpenWS(t, a)
	if err := conn.WriteJSON(map[string]any{"type": "chat", "msgType": "image", "to": 13, "file": map[string]any{
		"url": "/uploads/images/panel.png", "name": "panel.png", "size": len(pngBytes),
	}}); err != nil {
		t.Fatal(err)
	}

	var order []string
	streams := map[string]string{}
	completed := 0
	for completed < 3 {
		var frame map[string]any
		if err := conn.ReadJSON(&frame); err != nil {
			t.Fatal(err)
		}
		sid := asStr(frame["streamId"])
		switch asStr(frame["type"]) {
		case "ai_stream":
			if asStr(frame["phase"]) == "start" {
				if _, duplicate := streams[sid]; duplicate || sid == "" {
					t.Fatal("reused or empty stream ID")
				}
				order = append(order, sid)
				streams[sid] = ""
			} else if asStr(frame["phase"]) == "delta" {
				streams[sid] += asStr(frame["text"])
			}
		case "chat":
			if asInt(frame["fromId"]) != 13 {
				continue
			}
			msg := asStr(frame["content"])
			if len(order) != 3 || sid != order[completed] || streams[sid] != msg || !strings.Contains(msg, "答案：B. 用户界面") || !strings.Contains(msg, "答案：C. 常规设置") {
				t.Fatalf("incorrect stream completion %+v: %s", order, msg)
			}
			if completed == 0 {
				for _, streamID := range order {
					if !strings.Contains(streams[streamID], "【题库答案】") {
						t.Fatal("bank preview delayed by AI")
					}
				}
			}
			completed++
		}
	}
	if atomic.LoadInt64(ocrCalls) != 1 || atomic.LoadInt64(answerCalls) != 3 {
		t.Fatalf("wanted 1 OCR and 3 answers, got %d and %d", atomic.LoadInt64(ocrCalls), atomic.LoadInt64(answerCalls))
	}
	if count := asInt(queryMap("SELECT count(*) AS n FROM quiz_lookup_logs WHERE source_type='image'")["n"]); count != 3 {
		t.Fatalf("logged %d replies", count)
	}
}
