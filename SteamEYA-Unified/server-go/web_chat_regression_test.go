package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Synthetic local users and message metadata only; no external services.
func TestWebChatSearchAndReconnect(t *testing.T) {
	a := chatTestApp(t)
	req := func(path string, wantCode int) map[string]any {
		t.Helper()
		r := httptest.NewRequest("GET", "/api/"+path, nil)
		r.AddCookie(&http.Cookie{Name: "token", Value: "test"})
		w := httptest.NewRecorder()
		a.mux.ServeHTTP(w, r)
		if w.Code != wantCode {
			t.Fatalf("%s: want %d got %d %s", path, wantCode, w.Code, w.Body.String())
		}
		var out map[string]any
		if json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatalf("%s: invalid JSON %s", path, w.Body.String())
		}
		return out
	}
	add := func(from, to, ts int64, typ, content, name string) int64 {
		t.Helper()
		var peer *int64
		if to > 0 {
			peer = &to
		}
		var file map[string]any
		if name != "" {
			file = map[string]any{"url": "/uploads/test/" + name, "name": name, "size": 3}
		}
		msg := chatInsertChat(a, from, typ, content, file, peer, "", ts)
		if msg == nil {
			t.Fatalf("fixture %s", typ)
		}
		return asInt(msg["id"])
	}
	assertIDs := func(out map[string]any, want ...int64) {
		t.Helper()
		if !chatBool(out["ok"]) {
			t.Fatal(out)
		}
		items, ok := out["messages"].([]any)
		if !ok || len(items) != len(want) {
			t.Fatalf("want %v got %v", want, out)
		}
		for i, v := range items {
			if asInt(v.(map[string]any)["id"]) != want[i] {
				t.Fatalf("want %v got %v", want, out)
			}
		}
	}
	image := add(12, 0, 1000, "image", "", "image.png")
	video := add(12, 0, 1500, "video", "", "movie.mp4")
	legacy := add(13, 0, 1600, "file", "", "legacy.webm")
	add(13, 0, 1700, "file", "", "note.txt")
	old := add(12, 0, 800, "text", "needle", "")
	recent := add(13, 0, 2000, "text", "needle", "")
	add(12, 13, 1900, "text", "needle private", "")
	assertIDs(req("search?room=group&type=media", 200), legacy, video, image)
	assertIDs(req("search?room=group&type=image", 200), image)
	assertIDs(req("search?room=group&type=media&frm=1200&to=1600", 200), legacy, video)
	assertIDs(req("search?room=group&type=media&from=1200&to=1600", 200), legacy, video)
	assertIDs(req("search?room=group&type=media&sender_id=13", 200), legacy)
	req("search?room=group&frm=2000&to=1000", 400)
	req("search?room=pm:12:13", 403)
	first := req("search?room=group&q=needle&limit=1", 200)
	assertIDs(first, recent)
	if !chatBool(first["hasMore"]) || asInt(first["nextOffset"]) != 1 {
		t.Fatal(first)
	}
	snapshot := asInt(first["snapshot"])
	inserted := add(12, 0, 3000, "text", "needle", "")
	last := req(fmt.Sprintf("search?room=group&q=needle&limit=1&offset=1&snapshot=%d", snapshot), 200)
	assertIDs(last, old)
	if chatBool(last["hasMore"]) {
		t.Fatal(last)
	}
	anchor := req(fmt.Sprintf("history?room=group&around=%d&limit=3", old), 200)
	if asInt(anchor["anchorId"]) != old {
		t.Fatal(anchor)
	}
	// New DB IDs can carry older timestamps after offline sync, and must still be fetched.
	backfilled := add(13, 0, 500, "text", "late sync", "")
	end := add(12, 0, 4000, "text", "live", "")
	gap := req(fmt.Sprintf("history?room=group&after_id=%d&limit=1", inserted), 200)
	assertIDs(gap, backfilled)
	if !chatBool(gap["hasNewer"]) || asInt(gap["nextAfterId"]) != backfilled {
		t.Fatal(gap)
	}
	gap = req(fmt.Sprintf("history?room=group&after_id=%d&limit=1", backfilled), 200)
	assertIDs(gap, end)
	if chatBool(gap["hasNewer"]) {
		t.Fatal(gap)
	}
	req("history?room=pm:12:13&after_id=1", 403)
}
