package main

import (
	"fmt"
	"testing"
)

func TestCustomWheelWeightsValidationMigrationAndSharing(t *testing.T) {
	a := aiTestApp(t)
	registerEatRoutes(a)
	execSQL("INSERT INTO users(id,username,password_hash,created_at) VALUES(202,'weight_friend','',1)")
	execSQL("INSERT INTO sessions(token,user_id,device_id,created_at,last_seen) VALUES('friend',202,'local',1,1)")
	base := "/api/eat/wheels"
	call := func(method, path, body, token string, status int) map[string]any {
		t.Helper()
		code, v, raw := wheelCall(a, method, path, body, token)
		if code != status {
			t.Fatalf("%s %s: %d want %d %s", method, path, code, status, raw)
		}
		return v
	}
	weights := func(w map[string]any) []float64 {
		t.Helper()
		items := w["items"].([]any)
		out := []float64{}
		for _, it := range items {
			m := it.(map[string]any)
			v, ok := m["weight"].(float64)
			if !ok {
				t.Fatal("weight missing", m)
			}
			out = append(out, v)
		}
		return out
	}
	assertWeights := func(w map[string]any, want ...float64) {
		t.Helper()
		got := weights(w)
		if len(got) != len(want) {
			t.Fatal(got, want)
		}
		for i, v := range want {
			if got[i] != v {
				t.Fatal(got, want)
			}
		}
	}
	// Read an old persisted shared-wheel record without any weight fields.
	old := execSQL(`INSERT INTO eat_wheels(kind,owner_id,name,visibility,items_json) VALUES('custom',201,'old-weight','public','[{"name":"甲"},{"name":"乙"}]')`)
	path := fmt.Sprintf("%s/%d", base, old)
	get := func(token string) map[string]any { return call("GET", path, "", token, 200)["wheel"].(map[string]any) }
	assertWeights(get("friend"), 1, 1)
	if asBool(get("friend")["editable"]) {
		t.Fatal("viewer edit permission leaked")
	}
	// A previously saved wheel can be changed to decimal and zero weights; authorized
	// viewers receive actual values (including explicit 0), not the default.
	put := `{"name":"old-weight","visibility":"selected","viewers":[202],"revision":1,"items":[{"name":"甲","weight":12.5},{"name":"乙","weight":0},{"name":"丙","weight":87.5}]}`
	assertWeights(call("PUT", path, put, "utok", 200)["wheel"].(map[string]any), 12.5, 0, 87.5)
	assertWeights(get("friend"), 12.5, 0, 87.5)
	call("PUT", path, put, "friend", 403)
	call("PUT", path, put, "utok", 409)
	if err := initEatWheels(); err != nil {
		t.Fatal(err)
	}
	assertWeights(get("utok"), 12.5, 0, 87.5)
	invalid := []string{
		`[{"name":"甲","weight":0},{"name":"乙","weight":0}]`,
		`[{"name":"甲","weight":-1}]`,
		`[{"name":"甲","weight":10000.01}]`,
		`[{"name":"甲","weight":0.001}]`,
		`[{"name":"甲","weight":"50"}]`,
		`[{"name":"甲","weight":1e1000}]`,
	}
	for _, items := range invalid {
		body := fmt.Sprintf(`{"name":"invalid","visibility":"public","items":%s}`, items)
		call("POST", base, body, "utok", 400)
		put2 := fmt.Sprintf(`{"name":"old-weight","visibility":"public","revision":2,"items":%s}`, items)
		call("PUT", path, put2, "utok", 400)
		assertWeights(get("utok"), 12.5, 0, 87.5)
	}
	// Missing weight remains 1; an explicit zero is not silently treated as default.
	mixed := call("POST", base, `{"name":"mixed","visibility":"public","items":[{"name":"one"},{"name":"none","weight":0},{"name":"tiny","weight":0.01},{"name":"large","weight":10000}]}`, "utok", 200)["wheel"].(map[string]any)
	assertWeights(mixed, 1, 0, 0.01, 10000)
	// A valid single positive option is allowed.
	single := call("POST", base, `{"name":"single","visibility":"private","items":[{"name":"active","weight":0.05},{"name":"off","weight":0}]}`, "utok", 200)["wheel"].(map[string]any)
	assertWeights(single, 0.05, 0)
	// Presets remain equal even when a client sends an arbitrary weight.
	presets := call("GET", base, "", "utok", 200)["wheels"].([]any)
	drink := presets[1].(map[string]any)
	dp := fmt.Sprintf("%s/%d", base, asInt(drink["id"]))
	d := call("PUT", dp, `{"revision":1,"items":[{"name":"饮料1","weight":100},{"name":"饮料2","weight":0}]}`, "utok", 200)["wheel"].(map[string]any)
	for _, item := range d["items"].([]any) {
		if _, ok := item.(map[string]any)["weight"]; ok {
			t.Fatal("preset weighted")
		}
	}
	call("PUT", path, `{"name":"old-weight","visibility":"private","revision":2,"items":[{"name":"私密","weight":0.01}]}`, "utok", 200)
	call("GET", path, "", "friend", 404)
}
