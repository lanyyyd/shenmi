package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSyncKeepsOfflineRecipientsAndPendingReceipts(t *testing.T) {
	a := chatTestApp(t)
	execUpdate("UPDATE users SET nickname='同名' WHERE id IN(12,13)")
	submit := func(messages ...map[string]any) (int, map[string]any) {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"install_id": "synthetic-device", "messages": messages})
		req := httptest.NewRequest("POST", "/api/sync/push", bytes.NewReader(body))
		req.AddCookie(&http.Cookie{Name: "token", Value: "test"})
		rec := httptest.NewRecorder()
		a.mux.ServeHTTP(rec, req)
		var out map[string]any
		if e := json.Unmarshal(rec.Body.Bytes(), &out); e != nil {
			t.Fatal(e)
		}
		return rec.Code, out
	}
	msg := func(id, room, to string) map[string]any {
		return map[string]any{"client_msg_id": id, "room": room, "to_username": to, "type": "text", "content": "local QA", "created_at": 123}
	}
	group, private, pending := msg("group", "", ""), msg("private", "pm", "user12"), msg("needs-name", "pm", "同名")
	code, d := submit(group, private, pending)
	if code != 409 || asBool(d["ok"]) || asInt(d["accepted"]) != 2 || len(d["pending"].([]any)) != 1 {
		t.Fatal(code, d)
	}
	if asStr(queryMap("SELECT room FROM messages WHERE client_msg_id='group'")["room"]) != "group" || asInt(queryMap("SELECT to_id FROM messages WHERE client_msg_id='private'")["to_id"]) != 12 || queryMap("SELECT id FROM messages WHERE client_msg_id='needs-name'") != nil {
		t.Fatal("intended recipients/queue")
	}
	pending["to_username"] = "user13"
	code, d = submit(group, private, pending)
	if code != 200 || !asBool(d["ok"]) || asInt(d["accepted"]) != 1 || asInt(d["skipped"]) != 2 || asInt(queryMap("SELECT to_id FROM messages WHERE client_msg_id='needs-name'")["to_id"]) != 13 {
		t.Fatal(code, d)
	}
	execUpdate("UPDATE users SET nickname='曾用昵称' WHERE id=12")
	code, d = submit(msg("alias", "pm", "曾用昵称"), msg("older", "", "user12"))
	if code != 200 || asInt(d["accepted"]) != 2 {
		t.Fatal(code, d)
	}
	code, d = submit(msg("unresolved", "pm", "不在通讯录"), msg("no_contact", "pm", ""), msg("mixed", "group", "user13"))
	if code != 409 || asInt(d["accepted"]) != 0 || len(d["pending"].([]any)) != 3 {
		t.Fatal(code, d)
	}
	if _, e := db.Exec("CREATE TRIGGER unavailable_fixture BEFORE INSERT ON messages BEGIN SELECT RAISE(ABORT,'fixture'); END"); e != nil {
		t.Fatal(e)
	}
	code, d = submit(msg("retry", "pm", "user12"))
	if code != 503 || asInt(d["accepted"]) != 0 || len(d["pending"].([]any)) != 1 {
		t.Fatal(code, d)
	}
}
