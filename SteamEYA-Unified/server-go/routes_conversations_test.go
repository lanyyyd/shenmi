package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func chatTestApp(t *testing.T) *App {
	root := t.TempDir()
	cfg := &Config{DataDir: root, DBPath: filepath.Join(root, "test.db"), AdminUser: "local", AdminPass: "temporary"}
	if err := initDB(cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, id := range []int{11, 12, 13} {
		if execSQL("INSERT INTO users(id,username,password_hash,created_at) VALUES (?,?,'',1)", id, fmt.Sprintf("user%d", id)) == 0 {
			t.Fatal("fixture")
		}
	}
	execSQL("INSERT INTO sessions(token,user_id,device_id,created_at,last_seen) VALUES ('test',11,'local',1,1)")
	a := &App{cfg: cfg, hub: newHub(), mux: http.NewServeMux()}
	registerChatRoutes(a)
	registerWSRoutes(a)
	registerSyncRoutes(a)
	return a
}

func TestConversationHistory(t *testing.T) {
	a := chatTestApp(t)
	req := func(path, body string) map[string]any {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		r := httptest.NewRequest(method, "/api/"+path, strings.NewReader(body))
		r.AddCookie(&http.Cookie{Name: "token", Value: "test"})
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		a.mux.ServeHTTP(w, r)
		var out map[string]any
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil || !chatBool(out["ok"]) {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
		return out
	}
	add := func(from, to, ts int64, mentions string) int64 {
		var peer *int64
		if to > 0 {
			peer = &to
		}
		return asInt(chatInsertChat(a, from, "text", "hi", nil, peer, mentions, ts)["id"])
	}
	add(12, 13, 800, "")
	execUpdate("UPDATE users SET is_ai=1 WHERE id=13")
	for _, pinned := range []bool{true, false} {
		if !pinned {
			req("contacts/pin", `{"peerId":13,"pinned":false}`)
		}
		req("contacts/note", `{"peerId":13,"note":"助手"}`)
		contacts := req("contacts", "")
		if (len(contacts["pinned"].([]any)) > 0) != pinned {
			t.Fatal("note changed pin", contacts)
		}
	}
	first, second, late := add(12, 0, 1000, ""), add(12, 0, 1000, ",11,"), add(12, 0, 900, "")
	pm := add(11, 12, 1001, "")
	read := func(id int64) map[string]any {
		return req("read", fmt.Sprintf(`{"room":"group","lastVisibleMessageId":%d}`, id))
	}
	unread := read(first)["unread"].(map[string]any)
	if len(unread) != 1 || asInt(unread["group"]) != 1 {
		t.Fatal(unread)
	}
	if asInt(read(late)["lastReadId"]) != first || !chatBool(read(late)["mentionGroup"]) {
		t.Fatal("regressed read cursor")
	}
	win := req("history?around=-1", "")
	if asInt(win["anchorId"]) != second || len(win["messages"].([]any)) != 3 {
		t.Fatal(win)
	}
	for dir, want := range map[string]int64{"before": late, "after": second} {
		data := req(fmt.Sprintf("history?%s=%d&%s_ts=1000", dir, first, dir), "")
		msgs := data["messages"].([]any)
		if len(msgs) != 1 || asInt(msgs[0].(map[string]any)["id"]) != want {
			t.Fatal(data)
		}
	}
	page := req("chat/conversations?limit=1", "")
	if asInt(page["maxId"]) != pm || asInt(page["nextCursor"]) != 1 {
		t.Fatal(page)
	}
	add(12, 0, 2000, "")
	more := req(fmt.Sprintf("chat/conversations?cursor=1&snapshot=%d", pm), "")
	items := more["messages"].([]any)
	if len(items) != 1 || asInt(items[0].(map[string]any)["id"]) != second {
		t.Fatal(more)
	}
	execUpdate("UPDATE messages SET recalled=1 WHERE id=?", second)
	if chatBool(req("unread", "")["mentionGroup"]) || asInt(req("chat/recalls", "")["ids"].([]any)[0]) != second {
		t.Fatal("recall")
	}
	if asInt(req("search?q=hi", "")["count"]) != 4 {
		t.Fatal("search")
	}
}

func TestParallelChatRetry(t *testing.T) {
	a := chatTestApp(t)
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); chatInsertWithKey(a, 11, "text", "hi", nil, nil, "", 0, "one") }()
	}
	wg.Wait()
	if asInt(queryMap("SELECT COUNT(*) n FROM messages")["n"]) != 1 {
		t.Fatal("duplicate send")
	}
	if chatInsertWithKey(a, 12, "text", "hi", nil, nil, "", 0, "one") == nil {
		t.Fatal("different sender")
	}
}

func TestChatEchoAndAck(t *testing.T) {
	a := chatTestApp(t)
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
	defer func() {
		_ = conn.Close()
		select {
		case <-finished:
		case <-time.After(5 * time.Second):
			t.Error("websocket handler did not stop")
		}
	}()
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	frame := func(kind string) map[string]any {
		t.Helper()
		var msg map[string]any
		if err := conn.ReadJSON(&msg); err != nil || asStr(msg["type"]) != kind {
			t.Fatalf("want %s, got %v: %v", kind, msg, err)
		}
		return msg
	}
	if !chatBool(frame("ready")["chatV2"]) {
		t.Fatal("ready")
	}
	frame("online")
	msg := map[string]any{"type": "chat", "content": "hi", "clientMessageId": "phone_01"}
	if err := conn.WriteJSON(msg); err != nil {
		t.Fatal(err)
	}
	id := frame("chat")["id"]
	if frame("chat_ack")["id"] != id {
		t.Fatal("ack")
	}
	conn.WriteJSON(msg)
	if frame("chat_ack")["id"] != id {
		t.Fatal("retry")
	}
	conn.WriteJSON(map[string]any{"type": "chat", "content": "legacy"})
	if frame("chat")["content"] != "legacy" {
		t.Fatal("legacy")
	}
	conn.WriteJSON(map[string]any{"type": "chat", "clientMessageId": "invalid"})
	frame("chat_error")
	if asInt(queryMap("SELECT COUNT(*) n FROM messages")["n"]) != 2 {
		t.Fatal("count")
	}
}
