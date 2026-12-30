package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// Use local fixtures only: no upstream credentials, network models or production rooms.
func TestAIPublicSummaryTransport(t *testing.T) {
	_ = aiTestApp(t)
	for _, tc := range []struct {
		name, mode, response, ctype, answer, summary string
		failure                                      bool
	}{
		{"typed SSE, hidden lanes and split inline markup", "openrouter_summary",
			"data: {\"choices\":[{\"delta\":{\"reasoning_details\":[{\"type\":\"reasoning.text\",\"text\":\"PRIVATE\"},{\"type\":\"reasoning.summary\",\"summary\":\"摘要\"},{\"type\":\"reasoning.encrypted\",\"data\":\"PRIVATE\"}],\"reasoning_content\":\"PRIVATE\",\"content\":\"<thi\"}}]}\n\ndata: {\"choices\":[{\"delta\":{\"reasoning_summary\":\"二\",\"content\":\"nk>PRIVATE</th\"}}]}\n\ndata: {\"choices\":[{\"delta\":{\"content\":\"ink>回答\"}}]}\n\ndata: [DONE]\n", "text/event-stream", "回答", "摘要二", false},
		{"non streaming typed content", "public_summary", `{"choices":[{"message":{"content":[{"type":"reasoning","text":"PRIVATE"},{"type":"text","text":"正文"}],"reasoning_summary":"思考摘要","tool_calls":[{"text":"PRIVATE"}]}}]}`, "application/json", "正文", "思考摘要", false},
		{"provider without summaries", "public_summary", `{"choices":[{"message":{"content":"正文","reasoning_content":"PRIVATE","reasoning":{"text":"PRIVATE"}}}]}`, "application/json", "正文", "", false},
		{"disabled", "off", `{"choices":[{"message":{"content":"正文","reasoning_summary":"not requested"}}]}`, "application/json", "正文", "", false},
		{"object masquerading as summary", "public_summary", `{"choices":[{"message":{"content":"正文","reasoning_summary":{"reasoning":"PRIVATE"},"reasoning_details":[{"type":"other","summary":"PRIVATE"}]}}]}`, "application/json", "正文", "", false},
		{"error after summary", "public_summary", "data: {\"choices\":[{\"delta\":{\"reasoning_summary\":\"开头\"}}]}\n\ndata: {\"error\":{\"message\":\"PRIVATE\"}}\n", "text/event-stream", "", "开头", true},
		{"EOF after summary", "public_summary", "data: {\"choices\":[{\"delta\":{\"reasoning_summary\":\"开头\"}}]}\n", "text/event-stream", "", "开头", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var request map[string]any
			gotRequest := make(chan map[string]any, 1)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var m map[string]any
				_ = json.NewDecoder(r.Body).Decode(&m)
				gotRequest <- m
				w.Header().Set("Content-Type", tc.ctype)
				io.WriteString(w, tc.response)
			}))
			defer srv.Close()
			aiSaveConfig(map[string]any{"base_url": srv.URL, "api_key": "test", "model": "fixture"})
			out := map[string]string{}
			aiStreamCall(nil, nil, aiCallOpts{Model: "fixture", ReasoningEffort: "high", ThinkingMode: tc.mode}, func(k, v string) { out[k] += v })
			request = <-gotRequest
			if out["thinking"] != tc.summary || out["delta"] != tc.answer || (out["error"] != "") != tc.failure || strings.Contains(aiJSONString(out), "PRIVATE") {
				t.Fatal(out)
			}
			if tc.mode == "openrouter_summary" {
				reasoning, _ := request["reasoning"].(map[string]any)
				if reasoning["summary"] != "auto" || reasoning["effort"] != "high" || request["reasoning_effort"] != nil {
					t.Fatal(request)
				}
			} else if request["reasoning_effort"] != "high" || request["reasoning"] != nil {
				t.Fatal(request)
			}
		})
	}
}

func TestAISummaryFallbackAndAdminSettings(t *testing.T) {
	_ = aiTestApp(t)
	cfg := aiSaveConfig(map[string]any{"thinking_model_modes": map[string]any{"a": "off", "b": "openrouter_summary", "bad": "reasoning_content"}})
	if aiThinkingMode(cfg, "a", true) != "off" || aiThinkingMode(cfg, "b", false) != "openrouter_summary" || aiThinkingMode(cfg, "bad", true) != "public_summary" || aiThinkingMode(cfg, "new", true) != "public_summary" {
		t.Fatal(cfg["thinking_model_modes"])
	}
	cfg = aiSaveConfig(map[string]any{"thinking_group_enabled": false})
	if aiThinkingMode(cfg, "b", false) != "off" || aiThinkingMode(cfg, "b", true) != "openrouter_summary" {
		t.Fatal("group setting")
	}
	cfg = aiSaveConfig(map[string]any{"thinking_display_enabled": false})
	if aiThinkingMode(cfg, "b", true) != "off" {
		t.Fatal("global setting")
	}
}

func TestAIStreamFinalHistoryAuthorizationAndRecall(t *testing.T) {
	a := aiTestApp(t)
	registerChatRoutes(a)
	registerSyncRoutes(a)
	const secret = "SUMMARY-ONLY-CANARY"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"message":{"reasoning_summary":"SUMMARY-ONLY-CANARY","content":"answer"}}]}`)
	}))
	defer srv.Close()
	aiSaveConfig(map[string]any{"enabled": true, "base_url": srv.URL, "api_key": "fixture", "model": "fixture", "cooldown_sec": 0, "auto_compress": false, "quiz_enabled": false})
	aiStreamReply(a, 201, 101, true, nil)
	row := queryMap("SELECT * FROM messages WHERE ai_stream_id<>''")
	if row == nil || asStr(row["content"]) != "answer" || strings.Contains(asStr(row["content"]), secret) {
		t.Fatal(row)
	}
	sid := asStr(row["ai_stream_id"])
	mid := asInt(row["id"])
	room := chatPMRoom(101, 201)
	test := func(path, token string) string {
		r := httptest.NewRequest("GET", path, nil)
		r.AddCookie(&http.Cookie{Name: "token", Value: token})
		w := httptest.NewRecorder()
		a.mux.ServeHTTP(w, r)
		return w.Body.String()
	}
	for _, path := range []string{"/api/history?room=" + room, "/api/history?room=" + room + "&around=" + fmt.Sprint(mid), "/api/sync/pull?since=0"} {
		mine := test(path, "utok")
		if !strings.Contains(mine, sid) || !strings.Contains(mine, secret) || !strings.Contains(mine, `"status":"completed"`) {
			t.Fatal(path, mine)
		}
		if strings.Contains(test(path, "atok"), secret) {
			t.Fatal("private summary leaked to another user", path)
		}
	}
	if strings.Contains(test("/api/search?room="+room+"&q="+secret, "utok"), secret) {
		t.Fatal("search indexed summary")
	}
	for _, path := range []string{"/api/search?room=" + room + "&q=answer", "/api/chat/conversations"} {
		got := test(path, "utok")
		if !strings.Contains(got, "answer") || strings.Contains(got, secret) {
			t.Fatal("preview leaked or lost body", path, got)
		}
	}
	if strings.Contains(aiJSONString(aiBuildMessages(a, room, false, 20)), secret) {
		t.Fatal("summary in model history")
	}
	execUpdate("UPDATE messages SET recalled=1 WHERE id=?", mid)
	if strings.Contains(test("/api/history?room="+room, "utok"), secret) || asStr(chatGetMsg(mid)["ai_thinking"]) != "" {
		t.Fatal("recall retained summary")
	}
}

func TestAISummaryTruncationAndInterruptedReply(t *testing.T) {
	a := aiTestApp(t)
	s := strings.Repeat("蛙", aiSummaryLimit+2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"reasoning_summary\":%q}}]}\n\n", s)
	}))
	defer srv.Close()
	aiSaveConfig(map[string]any{"enabled": true, "model": "fixture", "base_url": srv.URL, "api_key": "fixture", "cooldown_sec": 0, "auto_compress": false, "quiz_enabled": false})
	aiStreamReply(a, 201, 101, true, nil)
	m := queryMap("SELECT * FROM messages WHERE ai_stream_id<>''")
	var think aiPublicThinking
	if m == nil || json.Unmarshal([]byte(asStr(m["ai_thinking"])), &think) != nil || !think.Truncated || think.Status != "interrupted" || think.Text != strings.Repeat("蛙", aiSummaryLimit) || strings.Contains(asStr(m["content"]), "蛙") {
		t.Fatalf("expected separated, bounded, interrupted reply (%v)", m != nil)
	}
}

func TestAISnapshotsAreCumulativeScopedAndSequenced(t *testing.T) {
	var r aiLiveRegistry
	x := &aiLive{id: "a", room: chatPMRoom(101, 201), bot: 101, target: 201, started: time.Now().Add(-time.Second)}
	y := &aiLive{id: "b", room: "group", bot: 101, started: time.Now()}
	r.start(x)
	r.start(y)
	f := r.frame(x, "thinking", "visible", "", false)
	if asInt(f["seq"]) != 2 {
		t.Fatal(f)
	}
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for k := 0; k < 60; k++ {
				for _, m := range r.snapshots(202) {
					if m["room"] != "group" {
						t.Error("cross-room snapshot")
						return
					}
				}
			}
		}()
	}
	r.frame(x, "thinking", " summary", "", false)
	snap := r.snapshots(201)
	var mine map[string]any
	for _, m := range snap {
		if m["streamId"] == "a" {
			mine = m
		}
	}
	if mine == nil || asInt(mine["seq"]) != 3 || mine["thinking"].(*aiPublicThinking).Text != "visible summary" || asInt(mine["durationMs"]) < 990 {
		t.Fatal(mine)
	}
	r.frame(x, "thinking_end", "", "completed", false)
	r.frame(x, "delta", "answer", "", false)
	for _, m := range r.snapshots(201) {
		if m["streamId"] == "a" && (m["text"] != "answer" || asInt(m["seq"]) != 5 || m["thinking"].(*aiPublicThinking).Status != "completed") {
			t.Fatal(m)
		}
	}
	r.remove(x)
	r.remove(y)
	wg.Wait()
	if len(r.snapshots(201)) != 0 {
		t.Fatal("finished stream remained active")
	}
}

func TestAILatePublicSummaryIsFinalOnly(t *testing.T) {
	a := aiTestApp(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Answer\"}}]}\n\ndata: {\"choices\":[{\"delta\":{\"reasoning_summary\":\"late public summary\"}}]}\n\ndata: [DONE]\n")
	}))
	defer srv.Close()
	aiSaveConfig(map[string]any{"enabled": true, "model": "fixture", "base_url": srv.URL, "api_key": "fixture", "cooldown_sec": 0, "auto_compress": false, "quiz_enabled": false})
	aiStreamReply(a, 201, 101, true, nil)
	m := queryMap("SELECT * FROM messages WHERE ai_stream_id<>''")
	var info aiPublicThinking
	if asStr(m["content"]) != "Answer" || json.Unmarshal([]byte(asStr(m["ai_thinking"])), &info) != nil || info.Text != "late public summary" || info.Status != "completed" {
		t.Fatal(m)
	}
}
