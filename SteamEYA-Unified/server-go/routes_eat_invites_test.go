package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func newInviteFixture(t *testing.T) *App {
	t.Helper()
	a := aiTestApp(t)
	registerEatRoutes(a)
	registerChatRoutes(a)
	registerSyncRoutes(a)
	registerWSRoutes(a)
	registerAdminRoutes(a)
	registerStatsRoutes(a)
	if _, err := db.Exec(`INSERT INTO users(id,username,nickname,password_hash,created_at,is_active) VALUES(202,'member-b','同名','','1',1),(203,'member-c','同名','','1',1),(204,'disabled','','','1',0);
 INSERT INTO sessions(token,user_id,device_id,created_at,last_seen) VALUES('btok',202,'b',1,1),('ctok',203,'c',1,1),('ai-test',101,'ai',1,1),('offtok',204,'off',1,1);
 INSERT INTO eat_stores(id,name,created_at) VALUES(311,'街角小馆',1);
 INSERT INTO eat_dishes(id,store_id,name,created_at) VALUES(312,311,'蘑菇面',1);
 INSERT INTO eat_tasks(id,owner_id,store_id,dish_id,created_at) VALUES(313,202,311,312,1);
 INSERT INTO eat_optout(user_id,override,updated_at) VALUES(202,1,1);
 INSERT INTO point_accounts(user_id,balance,updated_at) VALUES(202,17,1);`); err != nil {
		t.Fatal(err)
	}
	return a
}
func inviteCall(t *testing.T, a *App, method, path string, body any, tok string, want int) map[string]any {
	t.Helper()
	s := ""
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		s = string(b)
	}
	n, v, raw := wheelCall(a, method, path, s, tok)
	if n != want {
		t.Fatalf("%s %s %d want %d; %s", method, path, n, want, raw)
	}
	return v
}
func inviteFixture(v map[string]any) map[string]any {
	out, _ := v["invite"].(map[string]any)
	return out
}
func invCount(t *testing.T, q string, p ...any) int64 {
	t.Helper()
	var n int64
	if err := db.QueryRow(q, p...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

const invBase = "/api/eat/invites"

func TestEatInviteAudienceAndIdempotentLifeCycle(t *testing.T) {
	a := newInviteFixture(t)
	p := map[string]any{"kind": "drink", "name": "桂花茶", "toId": 202, "clientMessageId": "share-private-1"}
	call := func(m, path string, b any, tok string, code int) map[string]any {
		return inviteCall(t, a, m, path, b, tok, code)
	}
	call("POST", invBase, p, "", 401)
	call("POST", invBase, p, "offtok", 401)
	call("POST", invBase, p, "ai-test", 403)
	v := inviteFixture(call("POST", invBase, p, "utok", 200))
	id := asInt(v["id"])
	path := fmt.Sprintf("%s/%d", invBase, id)
	if id <= 0 || asInt(v["messageId"]) != id || v["room"] != chatPMRoom(201, 202) || asInt(v["participantCount"]) != 1 || !asBool(v["joined"]) || !asBool(v["canRevoke"]) || asInt(v["expiresAt"])-asInt(v["createdAt"]) != eatInviteTTL {
		t.Fatal(v)
	}
	if asInt(inviteFixture(call("POST", invBase, p, "utok", 200))["id"]) != id {
		t.Fatal("repeat created new invite")
	}
	p["toId"] = 203
	call("POST", invBase, p, "utok", 409)
	p["toId"] = 202
	p["name"] = "另一杯"
	call("POST", invBase, p, "utok", 409)
	p["name"] = "桂花茶"
	p["inviterId"] = 203
	call("POST", invBase, p, "utok", 400)
	for _, tok := range []string{"ctok", "atok"} {
		for _, suffix := range []string{"", "/join", "/leave", "/revoke"} {
			m := "POST"
			if suffix == "" {
				m = "GET"
			}
			call(m, path+suffix, nil, tok, 404)
		}
	}
	call("GET", path, nil, "ai-test", 403)
	b := inviteFixture(call("GET", path, nil, "btok", 200))
	if asBool(b["joined"]) || asBool(b["canRevoke"]) || asInt(b["inviterId"]) != 201 {
		t.Fatal(b)
	}
	call("POST", path+"/revoke", nil, "btok", 403)
	for i := 0; i < 2; i++ {
		v = inviteFixture(call("POST", path+"/join", nil, "btok", 200))
		if asInt(v["participantCount"]) != 2 || asInt(v["revision"]) != 2 || !asBool(v["joined"]) {
			t.Fatal(v)
		}
	}
	for i := 0; i < 2; i++ {
		v = inviteFixture(call("POST", path+"/leave", nil, "btok", 200))
		if asInt(v["participantCount"]) != 1 || asInt(v["revision"]) != 3 || asBool(v["joined"]) {
			t.Fatal(v)
		}
	}
	call("POST", path+"/leave", nil, "utok", 409)
	for i := 0; i < 2; i++ {
		v = inviteFixture(call("POST", path+"/revoke", nil, "utok", 200))
		if v["status"] != "revoked" || asBool(v["canRevoke"]) || asInt(v["revision"]) != 4 {
			t.Fatal(v)
		}
	}
	call("POST", path+"/join", nil, "btok", 409)
	// No join/leave/revoke generated a second chat row, a meal/task action, wallet or review write.
	if invCount(t, "SELECT COUNT(*) FROM messages") != 1 || invCount(t, "SELECT COUNT(*) FROM eat_tasks WHERE id=313 AND owner_id=202 AND dish_id=312") != 1 ||
		invCount(t, "SELECT COUNT(*) FROM eat_tasks") != 1 || invCount(t, "SELECT COUNT(*) FROM eat_optout WHERE user_id=202 AND override=1") != 1 ||
		invCount(t, "SELECT balance FROM point_accounts WHERE user_id=202") != 17 || invCount(t, "SELECT COUNT(*) FROM eat_reviews") != 0 || invCount(t, "SELECT COUNT(*) FROM point_logs") != 0 {
		t.Fatal("unexpected side effect")
	}
	// Legacy standard history and new fields coexist. Third-party PM metadata does not surface in scoped views.
	for _, ep := range []string{"/api/history?room=pm:201:202", "/api/sync/pull", "/api/search?type=text&q=桂花茶", "/api/chat/conversations"} {
		group := call("GET", ep, nil, "btok", 200)["messages"].([]any)
		if len(group) != 1 {
			t.Fatalf("recipient %s %v", ep, group)
		}
		m := group[0].(map[string]any)
		if m["type"] != "text" || asInt(m["eatInviteId"]) != id || !strings.Contains(asStr(m["content"]), "桂花茶") {
			t.Fatal(m)
		}
	}
	for _, ep := range []string{"/api/search?q=桂花茶", "/api/sync/pull", "/api/chat/conversations", "/api/admin/room-messages?room=pm:201:202"} {
		tok := "ctok"
		if strings.Contains(ep, "admin") {
			tok = "atok"
		}
		if ms := call("GET", ep, nil, tok, 200)["messages"].([]any); len(ms) != 0 {
			t.Fatalf("unexpected PM data %s %v", ep, ms)
		}
	}
	call("GET", "/api/history?room=pm:201:202", nil, "ctok", 403)
	if cs := call("GET", "/api/admin/conversations", nil, "atok", 200)["conversations"].([]any); len(cs) != 0 {
		t.Fatal("invite-only PM listed for unrelated moderator", cs)
	}
	if dash := call("GET", "/api/admin/dashboard", nil, "atok", 200); strings.Contains(fmt.Sprint(dash), "桂花茶") {
		t.Fatal("dashboard unexpectedly showed private result")
	}
}
func TestEatInviteGroupSnapshotExpiryAndAtomicFailure(t *testing.T) {
	a := newInviteFixture(t)
	bads := []map[string]any{{"kind": "other", "name": "ok"}, {"kind": "food", "name": ""}, {"kind": "food", "name": strings.Repeat("面", 121)}, {"kind": "drink", "dishId": 312}, {"kind": "food", "toId": 0, "name": "ok"}, {"kind": "food", "toId": "202", "name": "ok"}, {"kind": "food", "toId": 201, "name": "ok"}, {"kind": "drink", "name": "x", "weight": 10}}
	for _, p := range bads {
		p["clientMessageId"] = "bad"
		inviteCall(t, a, "POST", invBase, p, "utok", 400)
	}
	for _, to := range []int{101, 204, 999} {
		inviteCall(t, a, "POST", invBase, map[string]any{"kind": "drink", "name": "果汁", "toId": to, "clientMessageId": "bad"}, "utok", 404)
	}
	inviteCall(t, a, "POST", invBase, map[string]any{"kind": "food", "dishId": 987, "name": "old", "clientMessageId": "missing"}, "utok", 409)
	p := map[string]any{"kind": "food", "dishId": 312, "name": "客户端旧名", "clientMessageId": "group-meal-1"}
	if _, err := db.Exec("CREATE TRIGGER fail_invite BEFORE INSERT ON eat_invite_members BEGIN SELECT RAISE(ABORT,'synthetic test'); END"); err != nil {
		t.Fatal(err)
	}
	inviteCall(t, a, "POST", invBase, p, "utok", 503)
	if invCount(t, "SELECT COUNT(*) FROM eat_invites") != 0 || invCount(t, "SELECT COUNT(*) FROM messages") != 0 {
		t.Fatal("partial message/invite")
	}
	if _, err := db.Exec("DROP TRIGGER fail_invite"); err != nil {
		t.Fatal(err)
	}
	v := inviteFixture(inviteCall(t, a, "POST", invBase, p, "utok", 200))
	id := asInt(v["id"])
	path := fmt.Sprintf("%s/%d", invBase, id)
	if v["name"] != "蘑菇面" || v["restaurant"] != "街角小馆" || v["toId"] != nil || v["room"] != "group" {
		t.Fatal(v)
	}
	if _, err := db.Exec("DELETE FROM eat_dishes WHERE id=312"); err != nil {
		t.Fatal(err)
	}
	if asStr(inviteFixture(inviteCall(t, a, "POST", invBase, p, "utok", 200))["name"]) != "蘑菇面" {
		t.Fatal("snapshot lost across source edit")
	}
	for _, tok := range []string{"btok", "ctok"} {
		inviteCall(t, a, "POST", path+"/join", nil, tok, 200)
	}
	if v = inviteFixture(inviteCall(t, a, "GET", path, nil, "btok", 200)); asInt(v["participantCount"]) != 3 || len(v["participants"].([]any)) != 3 {
		t.Fatal(v)
	}
	if rows := aiRecentRows("group", 10); len(rows) != 0 {
		t.Fatal("member invitation sent to AI context")
	}
	if _, err := db.Exec("UPDATE eat_invites SET expires_at=? WHERE message_id=?", nowMs()-1, id); err != nil {
		t.Fatal(err)
	}
	expired := inviteFixture(inviteCall(t, a, "GET", path, nil, "utok", 200))
	if expired["status"] != "expired" || asBool(expired["canRevoke"]) {
		t.Fatal(expired)
	}
	inviteCall(t, a, "POST", path+"/join", nil, "atok", 409)
	inviteCall(t, a, "POST", path+"/revoke", nil, "utok", 409)
	if invCount(t, "SELECT COUNT(*) FROM messages") != 1 {
		t.Fatal("expiry/join spam")
	}
	a.cfg.LANMode = true
	cap := inviteCall(t, a, "GET", invBase+"/capabilities", nil, "btok", 200)
	if cap["available"] != false {
		t.Fatal(cap)
	}
	inviteCall(t, a, "POST", invBase, p, "utok", 409)
}
func TestEatInviteConcurrentCreateJoinAndMembershipBound(t *testing.T) {
	a := newInviteFixture(t)
	body := `{"kind":"drink","name":"冰咖啡","toId":null,"clientMessageId":"conc-share"}`
	run := func(p, b, tok string) {
		t.Helper()
		var wg sync.WaitGroup
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				c, _, s := wheelCall(a, "POST", p, b, tok)
				if c != 200 {
					t.Errorf("%s got %d %s", p, c, s)
				}
			}()
		}
		wg.Wait()
	}
	run(invBase, body, "utok")
	if invCount(t, "SELECT COUNT(*) FROM eat_invites") != 1 || invCount(t, "SELECT COUNT(*) FROM messages") != 1 {
		t.Fatal("duplicate create")
	}
	id := invCount(t, "SELECT message_id FROM eat_invites")
	path := fmt.Sprintf("%s/%d", invBase, id)
	run(path+"/join", "", "btok")
	run(path+"/join", "", "ctok")
	if invCount(t, "SELECT COUNT(*) FROM eat_invite_members") != 3 || invCount(t, "SELECT revision FROM eat_invites") != 3 {
		t.Fatal("duplicate members")
	}
	// Big group cards return a bounded preview, but joined and total remain exact beyond the preview.
	for i := 0; i < 35; i++ {
		uid := 1000 + i
		if _, err := db.Exec("INSERT INTO users(id,username,password_hash,created_at) VALUES(?,?, '',1)", uid, fmt.Sprintf("extra%d", i)); err != nil {
			t.Fatal(err)
		}
		_, _, err := inviteAct(int64(uid), id, "join")
		if err != nil {
			t.Fatal(err)
		}
	}
	v, err := inviteGet(id, 1034)
	if err != nil || v.Count != 38 || len(v.Members) != 30 || !v.Joined {
		t.Fatal(v, err)
	}
	run(path+"/leave", "", "btok")
	if invCount(t, "SELECT COUNT(*) FROM eat_invite_members") != 37 {
		t.Fatal("duplicate leave")
	}
}
func TestEatInviteExistingDatabaseMigrationAndRestart(t *testing.T) {
	a := newInviteFixture(t)
	if _, err := db.Exec("DROP TABLE eat_invite_members; DROP TABLE eat_invites; INSERT INTO messages (room,from_id,type,content,created_at) VALUES ('group',201,'text','existing',1)"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := initDB(a.cfg); err != nil {
		t.Fatal(err)
	}
	p := map[string]any{"kind": "drink", "name": "气泡水", "clientMessageId": "restart"}
	v := inviteFixture(inviteCall(t, a, "POST", invBase, p, "utok", 200))
	id := asInt(v["id"])
	path := fmt.Sprintf("%s/%d", invBase, id)
	inviteCall(t, a, "POST", path+"/join", nil, "btok", 200)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := initDB(a.cfg); err != nil {
		t.Fatal(err)
	}
	got := inviteFixture(inviteCall(t, a, "GET", path, nil, "btok", 200))
	if !asBool(got["joined"]) || asInt(got["participantCount"]) != 2 || got["status"] != "open" {
		t.Fatal(got)
	}
	if invCount(t, "SELECT COUNT(*) FROM messages WHERE content='existing'") != 1 || invCount(t, "SELECT COUNT(*) FROM eat_wheels WHERE kind IN ('food','drink')") != 2 {
		t.Fatal("additive migration modified legacy data")
	}
}
func TestEatInviteWebSocketDeliveryAndRecall(t *testing.T) {
	a := newInviteFixture(t)
	var handlerWG sync.WaitGroup
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handlerWG.Add(1)
		defer handlerWG.Done()
		a.ServeHTTP(w, r)
	}))
	var sockets []*websocket.Conn
	defer func() {
		for _, c := range sockets {
			c.Close()
		}
		srv.Close()
		handlerWG.Wait()
	}()
	type feed chan map[string]any
	connect := func(tok string) (*websocket.Conn, feed) {
		t.Helper()
		c, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/ws?token="+tok, nil)
		if err != nil {
			t.Fatal(err)
		}
		sockets = append(sockets, c)
		ch := make(feed, 64)
		go func() {
			defer close(ch)
			for {
				var v map[string]any
				if err := c.ReadJSON(&v); err != nil {
					return
				}
				ch <- v
			}
		}()
		return c, ch
	}
	wait := func(ch feed, kind string) map[string]any {
		t.Helper()
		timer := time.NewTimer(3 * time.Second)
		defer timer.Stop()
		for {
			select {
			case x, ok := <-ch:
				if !ok {
					t.Fatal("socket closed before ", kind)
				}
				if x["type"] == kind {
					return x
				}
			case <-timer.C:
				t.Fatal("timeout waiting for " + kind)
			}
		}
	}
	s, sa := connect("utok")
	_, sb := connect("btok")
	third, sc := connect("ctok")
	wait(sa, "ready")
	wait(sb, "ready")
	wait(sc, "ready")
	p := map[string]any{"kind": "drink", "name": "椰子水", "toId": 202, "clientMessageId": "wire-share"}
	v := inviteFixture(inviteCall(t, a, "POST", invBase, p, "utok", 200))
	id := asInt(v["id"])
	path := fmt.Sprintf("%s/%d", invBase, id)
	for _, ch := range []feed{sa, sb} {
		m := wait(ch, "chat")
		if m["msgType"] != "text" || asInt(m["eatInviteId"]) != id || !strings.Contains(asStr(m["content"]), "椰子水") {
			t.Fatal(m)
		}
	}
	inviteCall(t, a, "POST", path+"/join", nil, "btok", 200)
	for _, ch := range []feed{sa, sb} {
		m := wait(ch, "eat_invite_update")
		if asInt(m["inviteId"]) != id || m["room"] != "pm:201:202" || m["participants"] != nil {
			t.Fatal(m)
		}
	}
	if err := s.WriteJSON(map[string]any{"type": "recall", "id": id}); err != nil {
		t.Fatal(err)
	}
	for _, ch := range []feed{sa, sb} {
		wait(ch, "eat_invite_update")
		m := wait(ch, "recall")
		if asInt(m["id"]) != id {
			t.Fatal(m)
		}
	}
	inviteCall(t, a, "GET", path, nil, "btok", 404)
	inviteCall(t, a, "POST", path+"/join", nil, "btok", 404)
	m := inviteCall(t, a, "GET", "/api/history?room=pm:201:202", nil, "btok", 200)["messages"].([]any)[0].(map[string]any)
	if !asBool(m["recalled"]) || m["eatInviteId"] != nil || asStr(m["content"]) != "" {
		t.Fatal(m)
	}
	// A ping/pong barrier proves the third connection is still alive without any of the invite events.
	if err := third.WriteJSON(map[string]any{"type": "ping"}); err != nil {
		t.Fatal(err)
	}
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
barrier:
	for {
		select {
		case e, ok := <-sc:
			if !ok {
				t.Fatal("observer disconnected")
			}
			if e["type"] == "pong" {
				break barrier
			}
			if e["type"] == "chat" || e["type"] == "eat_invite_update" || e["type"] == "recall" {
				t.Fatal("private event on observer", e)
			}
		case <-timer.C:
			t.Fatal("ping barrier timeout")
		}
	}

	// A group is a different true audience. Presence may have aged out while the socket is open.
	if _, err := db.Exec("DELETE FROM online WHERE user_id=203"); err != nil {
		t.Fatal(err)
	}
	gp := map[string]any{"kind": "food", "name": "馄饨", "clientMessageId": "wire-group"}
	g := inviteFixture(inviteCall(t, a, "POST", invBase, gp, "utok", 200))
	gid := asInt(g["id"])
	for _, ch := range []feed{sa, sb, sc} {
		m := wait(ch, "chat")
		if asInt(m["eatInviteId"]) != gid || m["room"] != "group" {
			t.Fatal(m)
		}
	}
	inviteCall(t, a, "POST", fmt.Sprintf("%s/%d/join", invBase, gid), nil, "ctok", 200)
	for _, ch := range []feed{sa, sb, sc} {
		m := wait(ch, "eat_invite_update")
		if asInt(m["inviteId"]) != gid || m["room"] != "group" {
			t.Fatal(m)
		}
	}
}
func TestEatInviteConcurrentRevokeBlocksFurtherJoins(t *testing.T) {
	a := newInviteFixture(t)
	v := inviteFixture(inviteCall(t, a, "POST", invBase, map[string]any{"kind": "food", "name": "小笼包", "clientMessageId": "join-race"}, "utok", 200))
	id := asInt(v["id"])
	p := fmt.Sprintf("%s/%d", invBase, id)
	// Requests may commit in either order. Once revoked, participant count must not increase.
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		code, _, _ := wheelCall(a, "POST", p+"/revoke", "", "utok")
		if code != 200 {
			t.Error("revoke", code)
		}
	}()
	go func() {
		defer wg.Done()
		code, _, _ := wheelCall(a, "POST", p+"/join", "", "btok")
		if code != 200 && code != 409 {
			t.Error("join", code)
		}
	}()
	wg.Wait()
	state := inviteFixture(inviteCall(t, a, "GET", p, nil, "ctok", 200))
	count := asInt(state["participantCount"])
	if state["status"] != "revoked" || count < 1 || count > 2 {
		t.Fatal(state)
	}
	inviteCall(t, a, "POST", p+"/join", nil, "ctok", 409)
	if invCount(t, "SELECT COUNT(*) FROM eat_invite_members WHERE message_id=?", id) != count {
		t.Fatal("closed invite gained a member")
	}
	if invCount(t, "SELECT COUNT(*) FROM messages") != 1 {
		t.Fatal("state changes emitted extra chat messages")
	}
}
