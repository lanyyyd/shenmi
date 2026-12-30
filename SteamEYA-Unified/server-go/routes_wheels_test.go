package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func wheelCall(a *App, method, path, body, token string) (int, map[string]any, string) {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		r.AddCookie(&http.Cookie{Name: "token", Value: token})
	}
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	a.mux.ServeHTTP(w, r)
	var v map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &v)
	return w.Code, v, w.Body.String()
}
func TestSharedWheelsVisibilityRevisionAndSeed(t *testing.T) {
	a := aiTestApp(t)
	registerEatRoutes(a)
	execSQL("INSERT INTO users(id,username,password_hash,created_at) VALUES (202,'u2','',1),(203,'u3','',1)")
	execSQL("INSERT INTO sessions(token,user_id,device_id,created_at,last_seen) VALUES('u2tok',202,'local',1,1),('u3tok',203,'local',1,1)")
	call := func(method, path, body, token string, status int) map[string]any {
		t.Helper()
		code, v, raw := wheelCall(a, method, path, body, token)
		if code != status {
			t.Fatalf("%s %s: want %d got %d %s", method, path, status, code, raw)
		}
		return v
	}
	base := "/api/eat/wheels"
	get := func(id int64, token string, status int) map[string]any {
		return call("GET", fmt.Sprintf("%s/%d", base, id), "", token, status)
	}
	list := func(token string) []any { return call("GET", base, "", token, 200)["wheels"].([]any) }
	call("GET", base, "", "", 401)
	initial := list("utok")
	if len(initial) != 2 {
		t.Fatalf("presets: %v", initial)
	}
	food := initial[0].(map[string]any)
	drink := initial[1].(map[string]any)
	if food["kind"] != "food" || !asBool(food["autoDishes"]) || len(drink["items"].([]any)) != 16 {
		t.Fatal("preset seed mismatch")
	}
	fid, did := asInt(food["id"]), asInt(drink["id"])
	fp, dp := fmt.Sprintf("%s/%d", base, fid), fmt.Sprintf("%s/%d", base, did)
	call("DELETE", fp+"?revision=1", "", "utok", 403)
	call("PUT", fp, `{"revision":1,"name":"不能改预设名","visibility":"private","items":[{"name":"面"}],"autoDishes":true,"excludedDishIds":[31]}`, "utok", 200)
	f := get(fid, "u2tok", 200)["wheel"].(map[string]any)
	if f["visibility"] != "public" || f["name"] != "今天吃点啥" || len(f["items"].([]any)) != 1 || !asBool(f["editable"]) {
		t.Fatal(f)
	}
	// A second non-admin edits a shared preset, then two simultaneous updates race on its revision.
	call("PUT", dp, `{"revision":1,"items":[{"name":"豆浆","group":"日常"}]}`, "u2tok", 200)
	call("PUT", dp, `{"revision":1,"items":[{"name":"茶"}]}`, "utok", 409)
	codes := make(chan int, 2)
	var wg sync.WaitGroup
	for _, tok := range []string{"utok", "u2tok"} {
		wg.Add(1)
		go func(tok string) {
			defer wg.Done()
			n, _, _ := wheelCall(a, "PUT", dp, `{"revision":2,"items":[{"name":"橙汁","group":"果味"}]}`, tok)
			codes <- n
		}(tok)
	}
	wg.Wait()
	close(codes)
	wins, conflicts := 0, 0
	for code := range codes {
		if code == 200 {
			wins++
		} else if code == 409 {
			conflicts++
		}
	}
	if wins != 1 || conflicts != 1 {
		t.Fatalf("concurrent update statuses %d %d", wins, conflicts)
	}
	// Simulate upgrade/restart, including edited empty presets: no destructive reseed.
	if err := initEatWheels(); err != nil {
		t.Fatal(err)
	}
	if r := get(did, "utok", 200)["wheel"].(map[string]any); asInt(r["revision"]) != 3 || len(r["items"].([]any)) != 1 {
		t.Fatal(r)
	}
	// Private custom wheel: hidden from list, direct get, update and delete of even admin.
	c := call("POST", base, `{"name":"private-test","visibility":"private","items":[{"name":"秘密候选"}]}`, "utok", 200)["wheel"].(map[string]any)
	id := asInt(c["id"])
	path := fmt.Sprintf("%s/%d", base, id)
	if len(list("u2tok")) != 2 {
		t.Fatal("private wheel leaked")
	}
	for _, tok := range []string{"u2tok", "atok"} {
		get(id, tok, 404)
		call("PUT", path, `{"revision":1}`, tok, 404)
		call("DELETE", path+"?revision=1", "", tok, 404)
	}
	call("PUT", path, `{"name":"selected-test","visibility":"selected","items":[{"name":"指定候选"}],"viewers":[202,201,202],"revision":1}`, "utok", 200)
	got := get(id, "u2tok", 200)["wheel"].(map[string]any)
	if asBool(got["editable"]) || len(got["viewers"].([]any)) != 0 || len(list("u2tok")) != 3 || len(list("u3tok")) != 2 {
		t.Fatal("selected permission disclosure")
	}
	get(id, "u3tok", 404)
	call("PUT", path, `{"revision":2}`, "u2tok", 403)
	call("DELETE", path+"?revision=2", "", "u2tok", 403)
	call("PUT", path, `{"name":"bad","visibility":"selected","items":[{"name":"候选"}],"viewers":[4040],"revision":2}`, "utok", 400)
	call("PUT", path, `{"name":"public-test","visibility":"public","items":[{"name":"公开候选"}],"viewers":[202],"revision":2}`, "utok", 200)
	if len(list("u3tok")) != 3 {
		t.Fatal("public wheel hidden")
	}
	get(id, "u3tok", 200)
	call("PUT", path, `{"revision":3}`, "u3tok", 403)
	call("PUT", path, `{"name":"private-test","visibility":"private","items":[{"name":"收回权限"}],"revision":3}`, "utok", 200)
	get(id, "u2tok", 404)
	get(id, "u3tok", 404)
	call("DELETE", path+"?revision=3", "", "utok", 409)
	call("DELETE", path+"?revision=4", "", "utok", 200)
	get(id, "utok", 404)
	// No duplicate names, extra fields, bogus viewers or unknown ownership input accepted.
	call("POST", base, `{"name":"x","visibility":"private","items":[{"name":"x"},{"name":"X"}]}`, "utok", 400)
	call("POST", base, `{"name":"x","visibility":"public","items":[{"name":"x"}],"ownerId":202}`, "utok", 400)
	members := call("GET", "/api/eat/wheel-members", "", "utok", 200)
	raw, _ := json.Marshal(members)
	if strings.Contains(string(raw), "password") || strings.Contains(string(raw), "email") || strings.Contains(string(raw), "\"id\":101") {
		t.Fatalf("unnecessary fields: %s", raw)
	}
	// Real dish preview continues to point to a particular dish without mutating task state.
	execSQL("INSERT INTO eat_stores(id,name,created_at) VALUES(10,'店',1)")
	execSQL("INSERT INTO eat_dishes(id,store_id,name,created_at) VALUES(31,10,'豆腐',1),(32,10,'汤',1)")
	p := call("GET", "/api/eat/candidate?dishId=32", "", "utok", 200)["candidate"].(map[string]any)
	if asInt(p["dishId"]) != 32 || queryMap("SELECT COUNT(*) AS n FROM eat_tasks")["n"] != int64(0) {
		t.Fatal("candidate wrote task")
	}
	call("GET", "/api/eat/candidate?dishId=999", "", "utok", 404)
}
func TestSharedWheelMigrationPreservesLegacyRows(t *testing.T) {
	a := aiTestApp(t)
	// SQLite copied legacy shape: drop only feature tables in a new fixture DB.
	execSQL("INSERT INTO eat_stores(id,name,created_at) VALUES(10,'旧店铺',1)")
	execSQL("INSERT INTO eat_dishes(id,store_id,name,created_at) VALUES(31,10,'旧菜',1)")
	execSQL("INSERT INTO eat_tasks(owner_id,dish_id,store_id,created_at) VALUES(201,31,10,1)")
	execUpdate("DROP TABLE eat_wheels")
	if err := initEatWheels(); err != nil {
		t.Fatal(err)
	}
	registerEatRoutes(a)
	code, v, _ := wheelCall(a, "GET", "/api/eat/wheels", "", "utok")
	if code != 200 || len(v["wheels"].([]any)) != 2 || len(v["dishes"].([]any)) != 1 || asStr(queryMap("SELECT name FROM eat_dishes WHERE id=31")["name"]) != "旧菜" || asInt(queryMap("SELECT COUNT(*) AS n FROM eat_tasks")["n"]) != 1 {
		t.Fatal("migration changed legacy records", v)
	}
}
