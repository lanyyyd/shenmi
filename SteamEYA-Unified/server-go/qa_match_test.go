package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const panelStem = "执行___命令，可以设置浮动控制面板的颜色深浅。"

func panelOptions() []map[string]any {
	return []map[string]any{
		{"label": "A", "text": "单位与标尺"}, {"label": "B", "text": "用户界面"},
		{"label": "C", "text": "常规设置"}, {"label": "D", "text": "性能设置"},
	}
}

func importPanel(t *testing.T, courseID, stem, label string) int64 {
	t.Helper()
	q, err := qaV2ImportVerified(courseID, "choice", stem, panelOptions(), []string{label}, "import")
	if err != nil {
		t.Fatal(err)
	}
	return asInt(q["question_id"])
}

func panelConfig() map[string]any {
	return aiSaveConfig(map[string]any{
		"quiz_enabled": true, "quiz_course_id": "chat-quiz", "quiz_threshold": 0.90,
		"quiz_stem_min": 0.80, "quiz_ambiguity_gap": 0.05, "quiz_allow_pending": true,
		"quiz_store_answers": true, "quiz_hit_prefix": true,
	})
}

func TestPanelFragmentsDefaultThreshold(t *testing.T) {
	a := quizTestApp(t)
	cfg := panelConfig()
	courseID := quizEnsureCourse(cfg)
	target := importPanel(t, courseID, panelStem, "B")
	// 题头相同的干扰项超过旧的 80 条上限，原题位于最早一条。
	for i := 0; i < 199; i++ {
		importPanel(t, courseID, fmt.Sprintf("设置浮动控制面板第%d个按钮的快捷键。", i+1), "C")
	}
	for _, s := range []string{panelStem, "执行什么命令，可以设置浮动控制面板的颜色深浅。",
		"设置浮动控制面板的颜色深浅。", "控制面板的颜色深浅", "执行___命令，可以设置浮动",
		"设置浮动控制面版的颜色深浅。", "第 5 题 设置浮动 控制面板 的颜色深浅？"} {
		clean, err := quizParseTextQuestion(s)
		if err != nil {
			t.Fatal(err)
		}
		hits := quizFindBankAnswers(cfg, courseID, clean, a.loadUser(201))
		if len(hits) != 1 || hits[0].QuestionID != target || strings.Join(hits[0].Labels, "") != "B" || strings.Join(hits[0].Texts, "") != "用户界面" {
			t.Fatalf("fragment %q: %d hits, expected B for %d", s, len(hits), target)
		}
	}
	clean, _ := quizParseTextQuestion("设置浮动控制面板的颜色深浅？ A. 常规设置 B. 性能设置 C. 单位与标尺 D. 用户界面")
	top := quizFindBankAnswer(cfg, courseID, clean)
	if top == nil || top.Labels[0] != "D" {
		t.Fatalf("reordered options: %+v", top)
	}
	if n := asInt(queryMap("SELECT COUNT(*) AS n FROM qa_variants_v2")["n"]); n != 0 {
		t.Fatalf("short stem saved as a variant: %d", n)
	}
	if n := asInt(queryMap("SELECT SUM(hit_count) AS n FROM qa_questions_v2")["n"]); n != 1 {
		t.Fatalf("expected one counted lookup; got %d", n)
	}
	for _, s := range []string{"执行什么命令，可以", "不能设置浮动控制面板的颜色深浅。", "无法判断的无关文字", "设置浮动控制面板的颜色深浅？ A. 删除 B. 复制 C. 新建 D. 剪切"} {
		clean, _ := quizParseTextQuestion(s)
		if hits := quizFindBankAnswers(cfg, courseID, clean, a.loadUser(201)); len(hits) != 0 {
			t.Fatalf("unexpected hit for %q: %+v", s, hits[0])
		}
	}
}

func TestQuizRankedRepliesWithIndependentAI(t *testing.T) {
	a := quizTestApp(t)
	cfg := panelConfig()
	courseID := quizEnsureCourse(cfg)
	stems := []string{"浮动控制面板", "显示浮动控制面板", "窗口中的浮动控制面板", panelStem}
	labels := []string{"A", "B", "C", "D"}
	for _, i := range []int{3, 0, 2, 1} {
		importPanel(t, courseID, stems[i], labels[i])
	}
	// This text is deliberately shorter than quizLooksLikeQuestion's threshold.
	q, err := quizParseTextQuestion(stems[0])
	if err != nil || quizLooksLikeQuestion(q) {
		t.Fatalf("invalid fixture %v", err)
	}
	var calls atomic.Int64
	lastStarted := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var body struct{ Messages []struct{ Content string } }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Messages) != 1 {
			t.Errorf("bad AI request: %v", err)
			http.Error(w, "bad request", 400)
			return
		}
		prompt := body.Messages[0].Content
		i := -1
		for j, stem := range stems {
			if strings.Contains(prompt, "题干："+stem+"\n") {
				i = j
			}
		}
		if i < 0 || i >= 3 || !strings.Contains(prompt, "B. 用户界面") || strings.Contains(prompt, "题库原解析") {
			t.Errorf("unexpected AI prompt #%d: %q", i+1, prompt)
		}
		if i == 2 {
			close(lastStarted)
		}
		if i == 0 {
			select {
			case <-lastStarted:
			case <-time.After(3 * time.Second):
				t.Error("first review blocked other questions")
			}
		}
		if i == 1 { // failed verification still returns the bank answer and continues
			fmt.Fprint(w, `{"choices":[]}`)
			return
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"{\"type\":\"choice\",\"answer_letter\":\"D\",\"answer_text\":\"性能设置\",\"confidence\":0.95}"}}]}`)
	}))
	defer server.Close()
	cfg["base_url"], cfg["model"], cfg["api_key"] = server.URL, "test-model", "test"
	execUpdate("UPDATE qa_answer_revisions SET explain='题库原解析'")
	room := chatPMRoom(201, 101)
	msgID := aiTestInsertMsg(t, room, 201, stems[0])
	if !quizReply(a, cfg, 201, 101, map[string]any{"msgType": "text", "content": stems[0], "id": msgID}, "stream", room, "答题", "") {
		t.Fatal("missed short text")
	}
	msgs := queryMaps("SELECT id,content FROM messages WHERE from_id=101 ORDER BY id")
	logs := queryMaps("SELECT * FROM quiz_lookup_logs ORDER BY id")
	if len(msgs) != 3 || calls.Load() != 3 || len(logs) != 3 {
		t.Fatalf("messages=%d logs=%d calls=%d", len(msgs), len(logs), calls.Load())
	}
	score := 1.0
	for i, m := range msgs {
		content := asStr(m["content"])
		if !strings.Contains(content, fmt.Sprintf("【匹配 %d/3】题目：%s\n", i+1, stems[i])) ||
			!strings.Contains(content, "【题库答案】") || !strings.Contains(content, "答案："+labels[i]+". ") ||
			!strings.Contains(content, "【AI 答案】") || !strings.Contains(content, "题库原解析") {
			t.Errorf("bad reply #%d: %s", i+1, content)
		}
		if (i == 1 && !strings.Contains(content, "AI 作答失败")) || (i != 1 && !strings.Contains(content, "答案：D. 性能设置")) {
			t.Error(content)
		}
		if asFloat(logs[i]["score"]) > score || asInt(logs[i]["msg_id"]) != msgID {
			t.Fatalf("rank/log mismatch %v", logs)
		}
		score = asFloat(logs[i]["score"])
	}
	if n := asInt(queryMap("SELECT count(*) AS n FROM qa_answer_revisions")["n"]); n != 4 {
		t.Fatal("AI overwrote a bank hit")
	}
	if n := asInt(queryMap("SELECT sum(hit_count) AS n FROM qa_questions_v2")["n"]); n != 3 {
		t.Fatalf("wrong hit count %d", n)
	}
	if got := quizFindTriggerBefore(room, 201, asInt(msgs[2]["id"])); asInt(got["id"]) != msgID {
		t.Fatal("short fragment lost on regenerate")
	}
}

func TestQuizAdminMultipleReadOnly(t *testing.T) {
	a := quizTestApp(t)
	registerQuizAdminRoutes(a)
	cfg := panelConfig()
	courseID := quizEnsureCourse(cfg)
	for _, s := range []string{"显示浮动控制面板", "隐藏浮动控制面板", "切换浮动控制面板", panelStem} {
		importPanel(t, courseID, s, "B")
	}
	for _, body := range []string{`{"text":"浮动控制面板"}`, `{"type":"choice","stem":"浮动控制面板","options":[]}`} {
		req := httptest.NewRequest("POST", "/api/admin/quiz/test-match", strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: "token", Value: "atok"})
		w := httptest.NewRecorder()
		a.mux.ServeHTTP(w, req)
		var out struct {
			Hit     bool
			Answers []struct {
				Stem  string
				Score float64
			}
			Answer struct{ Stem string }
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || !out.Hit || len(out.Answers) != 3 || out.Answer.Stem != out.Answers[0].Stem || out.Answer.Stem != "显示浮动控制面板" {
			t.Fatalf("invalid response: %d %s", w.Code, w.Body.String())
		}
	}
	if n := asInt(queryMap("SELECT sum(hit_count) AS n FROM qa_questions_v2")["n"]); n != 0 {
		t.Fatal("admin debug counted hits")
	}
	if n := asInt(queryMap("SELECT count(*) AS n FROM qa_variants_v2")["n"]); n != 0 {
		t.Fatal("admin debug learned variants")
	}
}

func TestQuizCrossCourseScopeAndOrder(t *testing.T) {
	a := quizTestApp(t)
	cfg := panelConfig()
	courseID := quizEnsureCourse(cfg)
	for _, name := range []string{"hist", "math", "private", "disabled", "copy"} {
		visibility := "all"
		if name == "private" {
			visibility = "restricted"
		}
		if err := qaV2SaveCourse(name, name, name != "disabled", visibility, 0); err != nil {
			t.Fatal(err)
		}
	}
	importPanel(t, "hist", panelStem, "B")
	importPanel(t, "math", "显示浮动控制面板", "B")
	importPanel(t, "copy", "显示浮动控制面板。", "B")
	importPanel(t, "private", "浮动控制面板", "C")
	importPanel(t, "disabled", "浮动控制面板", "D")
	q, _ := quizParseTextQuestion("浮动控制面板")
	u := a.loadUser(201)
	if got := quizFindBankAnswers(cfg, courseID, q, u); len(got) != 0 {
		t.Fatal("searched other courses when disabled")
	}
	cfg["quiz_search_all"] = true
	got := quizFindBankAnswers(cfg, courseID, q, u)
	if len(got) != 2 || got[0].CourseID != "math" || got[1].CourseID != "hist" {
		t.Fatalf("expected two distinct accessible questions, got %+v", got)
	}
	qaV2SetGrant("private", 201, true)
	got = quizFindBankAnswers(cfg, courseID, q, u)
	if len(got) != 3 || got[0].CourseID != "private" {
		t.Fatal("grant not respected")
	}
	importPanel(t, courseID, panelStem, "B")
	got = quizFindBankAnswers(cfg, courseID, q, u)
	if len(got) != 1 || got[0].CourseID != courseID {
		t.Fatal("must preserve primary course preference")
	}
}

func TestQAResolveBareStemNoPartialImport(t *testing.T) {
	a := quizTestApp(t)
	cfg := panelConfig()
	courseID := quizEnsureCourse(cfg)
	importPanel(t, courseID, panelStem, "B")
	for _, kind := range []any{"choice", "fill", "short", "stem", nil} {
		resp := qaV2Resolve(map[string]any{"course_id": courseID, "type": kind, "stem": "设置浮动控制面板的颜色深浅。", "options": []any{}}, a.loadUser(201))
		if asStr(resp["state"]) != "verified_hit" || asStr(resp["matched_stem"]) != panelStem || !asBool(resp["options_from_bank"]) || strings.Join(toStrings(resp["answer_texts"]), "") != "用户界面" {
			t.Fatalf("bad response: %v", resp)
		}
	}
	for _, kind := range []any{"choice", "stem", nil} {
		miss := qaV2Resolve(map[string]any{"course_id": courseID, "type": kind, "stem": "未见过的题目", "options": []any{}}, a.loadUser(201))
		if asStr(miss["state"]) != "needs_review" {
			t.Fatalf("unexpected new partial question: %v", miss)
		}
	}
	cropped, _ := quizCleanFromParsed(map[string]any{
		"type": "choice", "stem": "设置浮动控制面板的颜色深浅。",
		"options": []any{map[string]any{"label": "A", "text": "单位与标尺"}},
	})
	if cropped == nil || len(cropped.Options) != 0 {
		t.Fatalf("partial OCR options should not be used as a full list: %+v", cropped)
	}
	if hits := quizFindBankAnswers(cfg, courseID, cropped, a.loadUser(201)); len(hits) != 1 || len(hits[0].Question.Options) != 4 {
		t.Fatalf("expected recovery of all four stored options: %+v", hits)
	}
	if c, _ := qaV2ValidateQuestion("choice", "设置浮动控制面板的颜色深浅。", nil); c != nil {
		t.Fatal("weakened import validation")
	}
}

func TestQACriticalDifferences(t *testing.T) {
	for _, pair := range [][2]string{
		{"水温升高10度", "水温升高11度"},
		{"正确的是", "不正确的是"},
		{"长度是150厘米", "长度是150毫米"},
		{"计算1+2的结果", "计算1-2的结果"},
		{"范围大于等于5", "范围大于等于15"},
		{"判断水温是否>5", "判断水温是否<5"},
		{"计算5.5+2的结果", "计算55+2的结果"},
	} {
		if !qaV2CriticalConflict(qaV2CoreStem(pair[0]), qaV2CoreStem(pair[1])) {
			t.Error(pair)
		}
	}
}
