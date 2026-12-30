package main

import (
	"fmt"
	"testing"
)

func TestTipDatabaseFailureIsNotSuccess(t *testing.T) {
	a := aiTestApp(t)
	registerMiscRoutes(a)
	tid := execSQL("INSERT INTO tips(content,weight,active,created_at) VALUES('old',10,1,1)")
	path := fmt.Sprintf("/api/admin/tips/%d", tid)
	execUpdate("CREATE TRIGGER tips_fail BEFORE UPDATE ON tips BEGIN SELECT RAISE(ABORT,'fixture'); END")
	code, _, raw := wheelCall(a, "PUT", path, `{"weight":31}`, "atok")
	if code != 500 || asInt(queryMap("SELECT weight FROM tips WHERE id=?", tid)["weight"]) != 10 {
		t.Fatal(code, raw)
	}
	execUpdate("DROP TRIGGER tips_fail")
	code, result, raw := wheelCall(a, "PUT", path, `{"weight":31,"content":"new\\nline"}`, "atok")
	if code != 200 || asInt(result["tip"].(map[string]any)["weight"]) != 31 {
		t.Fatal(code, raw)
	}
}
