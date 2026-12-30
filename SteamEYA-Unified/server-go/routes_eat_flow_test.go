package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Uses a new SQLite database under t.TempDir(), and synthetic HTTP requests only.
func TestEatPreviewConfirmAndRejoin(t *testing.T) {
	a := aiTestApp(t)
	registerEatRoutes(a)
	execSQL("INSERT INTO eat_stores(id,name,created_at) VALUES(10,'一号店',1),(20,'二号店',1)")
	execSQL("INSERT INTO eat_dishes(id,store_id,name,created_at) VALUES(31,10,'豆腐',1),(32,20,'汤',1)")
	call := func(method, path, body, token string, status int) map[string]any {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			r.AddCookie(&http.Cookie{Name: "token", Value: token})
		}
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		a.mux.ServeHTTP(w, r)
		var out map[string]any
		if w.Code != status || json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
		return out
	}
	const preview = "/api/eat/candidate"
	const confirm = "/api/eat/task/confirm"
	const personal = `{"dishId":32,"scope":"personal"}`
	const shared = `{"dishId":31,"scope":"shared"}`
	read := func(tok string) map[string]any { return call("GET", "/api/eat/task", "", tok, 200) }
	taskid := func(resp map[string]any) int64 { x, _ := resp["task"].(map[string]any); return asInt(x["id"]) }
	call("GET", preview, "", "", 401)
	x := call("GET", preview+"?storeId=10", "", "utok", 200)["candidate"].(map[string]any)
	if asInt(x["dishId"]) != 31 || read("utok")["task"] != nil {
		t.Fatal("preview wrote a task or chose the wrong store")
	}
	call("GET", preview+"?storeId=404", "", "utok", 404)
	g := taskid(call("POST", confirm, shared, "atok", 200))
	call("GET", preview, "", "utok", 200)
	if g == 0 || taskid(read("utok")) != g {
		t.Fatal("discarding or rerolling a preview changed shared task")
	}
	p := taskid(call("POST", confirm, personal, "utok", 200))
	if p == 0 || p == g || taskid(read("atok")) != g || !asBool(read("utok")["overridden"]) {
		t.Fatal("personal task leaked or not activated")
	}
	if taskid(call("POST", confirm, personal, "utok", 200)) != p {
		t.Fatal("duplicate confirmation recreated the task")
	}
	call("POST", confirm, `{"dishId":999,"scope":"shared"}`, "utok", 404)
	call("POST", confirm, `{"dishId":31}`, "utok", 400)
	if taskid(read("utok")) != p || taskid(read("atok")) != g {
		t.Fatal("invalid request changed state")
	}
	joined := call("POST", "/api/eat/task/rejoin", "{}", "utok", 200)
	if taskid(joined) != g || asBool(read("utok")["overridden"]) || eatPersonalTask(201) != nil {
		t.Fatal("rejoin did not restore shared task")
	}
	execSQL("INSERT INTO eat_optout(user_id,override,updated_at) VALUES(201,1,?)", bjDayStartMs()-1)
	if asBool(read("utok")["overridden"]) || taskid(read("utok")) != g {
		t.Fatal("yesterday's opt-out hid today's task")
	}
	execSQL("CREATE TRIGGER eat_fail BEFORE INSERT ON eat_tasks BEGIN SELECT RAISE(ABORT, 'test'); END")
	call("POST", confirm, `{"dishId":32,"scope":"shared"}`, "utok", 500)
	if taskid(read("utok")) != g || taskid(read("atok")) != g {
		t.Fatal("failure deleted shared task")
	}
}
