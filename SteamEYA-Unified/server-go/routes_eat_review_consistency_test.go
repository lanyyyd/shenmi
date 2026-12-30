package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEatReviewMenuConsistency(t *testing.T) {
	a := aiTestApp(t)
	registerEatRoutes(a)
	execSQL("INSERT INTO eat_stores(id,name,owner_id,created_at) VALUES (10,'一楼',201,1),(20,'二楼',201,1)")
	execSQL("INSERT INTO eat_dishes(id,store_id,name,price,owner_id,created_at) VALUES (11,10,'豆腐',9.5,201,1),(12,10,'青菜',5,201,1)")
	req := func(m, path, body, token string, want int) map[string]any {
		t.Helper()
		r := httptest.NewRequest(m, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(&http.Cookie{Name: "token", Value: token})
		w := httptest.NewRecorder()
		a.mux.ServeHTTP(w, r)
		var v map[string]any
		if w.Code != want || json.Unmarshal(w.Body.Bytes(), &v) != nil {
			t.Fatalf("%s %s: %d %s", m, path, w.Code, w.Body.String())
		}
		return v
	}
	const reviews = "/api/eat/reviews"
	const dish = "/api/eat/dishes/11"
	const task = "/api/eat/task"
	getTask := func(user string) int64 {
		r := req("GET", task, "", user, 200)
		v, _ := r["task"].(map[string]any)
		return asInt(v["dishId"])
	}
	review := func(user, body string, want bool) int64 {
		v := req("POST", reviews, body, user, 200)
		if asBool(v["taskCompleted"]) != want {
			t.Fatalf("wrong completion: %v", v)
		}
		return asInt(v["review"].(map[string]any)["id"])
	}
	confirm := func(user string, id int, scope string) {
		req("POST", task+"/confirm", fmt.Sprintf(`{"dishId":%d,"scope":"%s"}`, id, scope), user, 200)
	}
	confirm("atok", 11, "shared")
	rid := review("utok", `{"dishId":12,"guestIds":[1,1,99999]}`, false)
	if getTask("utok") != 11 {
		t.Fatal("unrelated review hid shared task")
	}
	if asInt(queryMap("SELECT COUNT(*) AS n FROM eat_review_guests WHERE review_id=?", rid)["n"]) != 1 {
		t.Fatal("guest association incorrect")
	}
	req("POST", reviews, `{"dishId":12,"storeId":20}`, "utok", 409)
	req("POST", reviews, fmt.Sprintf(`{"dishId":11,"parentId":%d}`, rid), "utok", 409)
	review("utok", `{"dishId":11}`, true)
	if getTask("utok") != 0 || getTask("atok") != 11 {
		t.Fatal("completed shared task affected wrong people")
	}
	confirm("utok", 12, "personal")
	review("utok", `{"dishId":11}`, false)
	if getTask("utok") != 12 {
		t.Fatal("unrelated review cleared personal task")
	}
	review("utok", fmt.Sprintf(`{"parentId":%d}`, rid), true)
	if getTask("utok") != 0 {
		t.Fatal("matched follow-up failed to complete")
	}
	for _, bad := range []string{`-1`, `"2x"`, `""`, `null`, `"Infinity"`} {
		req("PUT", dish, `{"price":`+bad+`}`, "utok", 400)
	}
	if asInt(queryMap("SELECT price*100 AS p FROM eat_dishes WHERE id=11")["p"]) != 950 {
		t.Fatal("invalid price persisted")
	}
	req("PUT", dish, `{"price":0}`, "utok", 200)
	req("PUT", dish, `{"price":"10.25"}`, "utok", 200)
	req("POST", "/api/eat/dishes", `{"storeId":10,"name":"旧版不传价"}`, "utok", 200)
	req("POST", "/api/eat/dishes", `{"storeId":10,"name":"新菜","price":-1}`, "utok", 400)
	// Simulate local storage failure. Do not acknowledge a partial delete or completed review.
	execSQL("CREATE TRIGGER qa_eat_fail BEFORE DELETE ON eat_dishes BEGIN SELECT RAISE(ABORT,'qa'); END")
	req("DELETE", dish, "", "utok", 500)
	if getTask("atok") != 11 {
		t.Fatal("failed delete removed task")
	}
	execSQL("DROP TRIGGER qa_eat_fail")
	stale := queryMap("SELECT * FROM eat_dishes WHERE id=11")
	req("DELETE", dish, "", "utok", 200)
	if _, err := eatConfirmTask(201, stale, "personal"); err == nil || queryMap("SELECT id FROM eat_tasks WHERE dish_id=11") != nil {
		t.Fatal("stale confirmation persisted after concurrent deletion")
	}
	if getTask("atok") != 0 {
		t.Fatal("blank task")
	}
	req("POST", reviews, `{"storeId":10,"dishId":11,"comment":"stale"}`, "utok", 409)
	execSQL("INSERT INTO eat_tasks (owner_id,store_id,dish_id,created_at) VALUES(NULL,10,11,?)", nowMs())
	if getTask("atok") != 0 {
		t.Fatal("legacy dangling row exposed")
	}
	confirm("utok", 12, "personal")
	execSQL("CREATE TRIGGER qa_eat_task_fail BEFORE DELETE ON eat_tasks BEGIN SELECT RAISE(ABORT,'qa'); END")
	req("POST", reviews, `{"dishId":12,"comment":"不能部分保存"}`, "utok", 500)
	if queryMap("SELECT id FROM eat_reviews WHERE comment='不能部分保存'") != nil || getTask("utok") != 12 {
		t.Fatal("failed review was partially committed")
	}
	execSQL("DROP TRIGGER qa_eat_task_fail")
	req("DELETE", "/api/eat/stores/10", "", "utok", 200)
	if getTask("utok") != 0 {
		t.Fatal("deleted store left a task")
	}
}
