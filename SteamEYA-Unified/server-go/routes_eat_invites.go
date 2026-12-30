package main

// Each invitation is one server-created chat message. Membership is separate
// from the wheel, restaurant, tasks and wallet. Nothing accepted here can
// choose a meal for another account or change any of those records.
import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

const eatInviteTTL int64 = 24 * 60 * 60 * 1000

const eatInviteSchema = `
CREATE TABLE IF NOT EXISTS eat_invites (
 message_id INTEGER PRIMARY KEY REFERENCES messages(id) ON DELETE CASCADE,
 kind TEXT NOT NULL CHECK(kind IN ('food','drink')),
 result_name TEXT NOT NULL,
 restaurant TEXT NOT NULL DEFAULT '',
 dish_snapshot_id INTEGER NOT NULL DEFAULT 0,
 inviter_name TEXT NOT NULL,
 expires_at INTEGER NOT NULL,
 revoked_at INTEGER NOT NULL DEFAULT 0,
 revision INTEGER NOT NULL DEFAULT 1
);
CREATE TABLE IF NOT EXISTS eat_invite_members (
 message_id INTEGER NOT NULL REFERENCES eat_invites(message_id) ON DELETE CASCADE,
 user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 joined_at INTEGER NOT NULL,
 PRIMARY KEY(message_id,user_id)
);
CREATE INDEX IF NOT EXISTS idx_eat_invite_members_time ON eat_invite_members(message_id,joined_at,user_id);
`

type inviteInput struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	Dish *int64 `json:"dishId"`
	To   *int64 `json:"toId"`
	Key  string `json:"clientMessageId"`
}
type inviteMember struct {
	ID          int64  `json:"id"`
	DisplayName string `json:"displayName"`
}
type inviteView struct {
	ID          int64          `json:"id"`
	Msg         int64          `json:"messageId"`
	Room        string         `json:"room"`
	Kind        string         `json:"kind"`
	Name        string         `json:"name"`
	Restaurant  string         `json:"restaurant"`
	InviterID   int64          `json:"inviterId"`
	InviterName string         `json:"inviterName"`
	To          *int64         `json:"toId"`
	Expires     int64          `json:"expiresAt"`
	Created     int64          `json:"createdAt"`
	Status      string         `json:"status"`
	Count       int64          `json:"participantCount"`
	Members     []inviteMember `json:"participants"`
	Joined      bool           `json:"joined"`
	CanRevoke   bool           `json:"canRevoke"`
	Revision    int64          `json:"revision"`
}
type inviteProblem struct {
	status int
	msg    string
}

func (p inviteProblem) Error() string { return p.msg }
func inviteNotFound() error           { return inviteProblem{404, "邀请不存在或不可见"} }
func inviteErr(w http.ResponseWriter, err error) {
	var p inviteProblem
	if errors.As(err, &p) {
		fail(w, p.status, p.msg)
		return
	}
	fail(w, 503, "暂时无法处理邀请，请稍后重试")
}

var inviteOriginProtection = http.NewCrossOriginProtection()

func inviteHuman(a *App, w http.ResponseWriter, r *http.Request) (int64, bool) {
	// Browser mutations are same-origin. Native requests without Origin /
	// Sec-Fetch-Site use their regular authenticated channel.
	if err := inviteOriginProtection.Check(r); err != nil {
		fail(w, 403, "请在本站内操作邀请")
		return 0, false
	}
	u, ok := a.requireUser(w, r)
	if !ok {
		return 0, false
	}
	if asBool(u["is_ai"]) {
		fail(w, 403, "仅限会员账号使用邀请")
		return 0, false
	}
	w.Header().Set("Cache-Control", "private, no-store")
	return asInt(u["id"]), true
}

// Start writes with a zero-row write, reserving SQLite's writer lock before
// checking idempotency, access, source rows or the expiry boundary. No old WAL
// snapshot is upgraded mid-transaction; all decisions and changes commit together.
func inviteBegin(write bool) (*sql.Tx, error) {
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	if write {
		if _, err = tx.Exec("UPDATE eat_invites SET revision=revision WHERE 0"); err != nil {
			tx.Rollback()
			return nil, err
		}
	}
	return tx, nil
}

func inviteRead(tx *sql.Tx, id, uid int64) (v inviteView, err error) {
	var revoked int64
	err = tx.QueryRow(`SELECT m.id,m.room,m.from_id,m.to_id,m.created_at,i.kind,i.result_name,i.restaurant,i.inviter_name,i.expires_at,i.revoked_at,i.revision,
 (SELECT count(*) FROM eat_invite_members p WHERE p.message_id=m.id),
 EXISTS(SELECT 1 FROM eat_invite_members p WHERE p.message_id=m.id AND p.user_id=?)
 FROM messages m JOIN eat_invites i ON i.message_id=m.id
 JOIN users viewer ON viewer.id=? AND viewer.is_active=1 AND COALESCE(viewer.is_ai,0)=0
 WHERE m.id=? AND m.type='eat_invite' AND m.recalled=0 AND (m.room='group' OR m.from_id=? OR m.to_id=?)`,
		uid, uid, id, uid, uid).Scan(&v.ID, &v.Room, &v.InviterID, &v.To, &v.Created, &v.Kind, &v.Name, &v.Restaurant, &v.InviterName, &v.Expires, &revoked, &v.Revision, &v.Count, &v.Joined)
	if errors.Is(err, sql.ErrNoRows) {
		return v, inviteNotFound()
	}
	if err != nil {
		return v, err
	}
	v.Msg = v.ID
	v.Status = "open"
	if revoked > 0 {
		v.Status = "revoked"
	} else if nowMs() >= v.Expires {
		v.Status = "expired"
	}
	v.CanRevoke = v.InviterID == uid && v.Status == "open"
	v.Members = []inviteMember{}
	rows, err := tx.Query(`SELECT p.user_id,COALESCE(NULLIF(u.nickname,''),u.username,'已注销用户')
 FROM eat_invite_members p LEFT JOIN users u ON u.id=p.user_id
 WHERE p.message_id=? ORDER BY p.joined_at,p.user_id LIMIT 30`, id)
	if err != nil {
		return v, err
	}
	defer rows.Close()
	for rows.Next() {
		var m inviteMember
		if err = rows.Scan(&m.ID, &m.DisplayName); err != nil {
			return v, err
		}
		v.Members = append(v.Members, m)
	}
	return v, rows.Err()
}
func inviteGet(id, uid int64) (v inviteView, err error) {
	tx, err := inviteBegin(false)
	if err != nil {
		return v, err
	}
	defer tx.Rollback()
	v, err = inviteRead(tx, id, uid)
	if err == nil {
		err = tx.Commit()
	}
	return
}

func inviteCreate(uid int64, p inviteInput) (v inviteView, fresh bool, err error) {
	tx, err := inviteBegin(true)
	if err != nil {
		return v, false, err
	}
	defer tx.Rollback()
	var originalID, savedDish int64
	var typ string
	err = tx.QueryRow(`SELECT m.id,m.type,COALESCE(i.dish_snapshot_id,0) FROM messages m LEFT JOIN eat_invites i ON i.message_id=m.id
 WHERE m.from_id=? AND m.send_key=?`, uid, p.Key).Scan(&originalID, &typ, &savedDish)
	dish := int64(0)
	if p.Dish != nil {
		dish = *p.Dish
	}
	if err == nil {
		if typ != "eat_invite" {
			return v, false, inviteProblem{409, "发送编号已被其他消息使用"}
		}
		v, err = inviteRead(tx, originalID, uid)
		if err != nil {
			return v, false, err
		}
		if (v.To == nil) != (p.To == nil) || (v.To != nil && *v.To != *p.To) || v.Kind != p.Kind || dish != savedDish || (dish == 0 && v.Name != p.Name) {
			return v, false, inviteProblem{409, "发送编号与之前的邀请不一致，请重新选择分享"}
		}
		return v, false, tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return v, false, err
	}
	var sender string
	err = tx.QueryRow("SELECT COALESCE(NULLIF(nickname,''),username) FROM users WHERE id=? AND is_active=1 AND COALESCE(is_ai,0)=0", uid).Scan(&sender)
	if errors.Is(err, sql.ErrNoRows) {
		return v, false, inviteProblem{403, "账号不可用"}
	}
	if err != nil {
		return v, false, err
	}
	room := "group"
	if p.To != nil {
		if *p.To == uid {
			return v, false, inviteProblem{400, "请选择其他会员或群聊"}
		}
		var found int64
		err = tx.QueryRow("SELECT id FROM users WHERE id=? AND is_active=1 AND COALESCE(is_ai,0)=0", *p.To).Scan(&found)
		if errors.Is(err, sql.ErrNoRows) {
			return v, false, inviteProblem{404, "联系人不存在或不可用"}
		}
		if err != nil {
			return v, false, err
		}
		room = chatPMRoom(uid, *p.To)
	}
	name, restaurant := p.Name, ""
	if dish != 0 {
		err = tx.QueryRow("SELECT d.name,s.name FROM eat_dishes d JOIN eat_stores s ON s.id=d.store_id WHERE d.id=?", dish).Scan(&name, &restaurant)
		if errors.Is(err, sql.ErrNoRows) {
			return v, false, inviteProblem{409, "菜品已删除，请重新选择"}
		}
		if err != nil {
			return v, false, err
		}
	}
	emoji, verb := "🍽️", "吃"
	if p.Kind == "drink" {
		emoji, verb = "🥤", "喝"
	}
	content := emoji + " 一起" + verb + "：" + name
	if restaurant != "" {
		content += "（" + restaurant + "）"
	}
	content += " · 请使用支持邀请卡片的客户端加入"
	ts := nowMs()
	result, err := tx.Exec(`INSERT INTO messages(room,from_id,to_id,type,content,created_at,send_key,synced)
 VALUES(?,?,?,'eat_invite',?,?,?,1)`, room, uid, p.To, content, ts, p.Key)
	if err != nil {
		return v, false, err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return v, false, err
	}
	_, err = tx.Exec("INSERT INTO eat_invites(message_id,kind,result_name,restaurant,dish_snapshot_id,inviter_name,expires_at) VALUES(?,?,?,?,?,?,?)", id, p.Kind, name, restaurant, dish, sender, ts+eatInviteTTL)
	if err != nil {
		return v, false, err
	}
	_, err = tx.Exec("INSERT INTO eat_invite_members(message_id,user_id,joined_at) VALUES(?,?,?)", id, uid, ts)
	if err != nil {
		return v, false, err
	}
	v, err = inviteRead(tx, id, uid)
	if err != nil {
		return v, false, err
	}
	if err = tx.Commit(); err != nil {
		return v, false, err
	}
	return v, true, nil
}
func inviteAct(uid, id int64, action string) (v inviteView, changed bool, err error) {
	tx, err := inviteBegin(true)
	if err != nil {
		return v, false, err
	}
	defer tx.Rollback()
	v, err = inviteRead(tx, id, uid)
	if err != nil {
		return v, false, err
	}
	switch action {
	case "join":
		if v.Status != "open" {
			return v, false, inviteProblem{409, "邀请已结束，不能加入"}
		}
		if !v.Joined {
			var res sql.Result
			stamp := nowMs()
			res, err = tx.Exec(`INSERT INTO eat_invite_members(message_id,user_id,joined_at)
                SELECT message_id,?,? FROM eat_invites WHERE message_id=? AND revoked_at=0 AND expires_at>?`, uid, stamp, id, stamp)
			if err == nil {
				n, e := res.RowsAffected()
				if e != nil {
					return v, false, e
				}
				if n != 1 {
					return v, false, inviteProblem{409, "邀请已结束，不能加入"}
				}
			}
			changed = true
		}
	case "leave":
		if uid == v.InviterID {
			return v, false, inviteProblem{409, "发起人可撤销邀请，不能单独退出"}
		}
		if v.Joined {
			_, err = tx.Exec("DELETE FROM eat_invite_members WHERE message_id=? AND user_id=?", id, uid)
			changed = true
		}
	case "revoke":
		if uid != v.InviterID {
			return v, false, inviteProblem{403, "仅发起人可撤销邀请"}
		}
		if v.Status == "expired" {
			return v, false, inviteProblem{409, "邀请已过期"}
		}
		if v.Status != "revoked" {
			_, err = tx.Exec("UPDATE eat_invites SET revoked_at=? WHERE message_id=?", nowMs(), id)
			changed = true
		}
	default:
		return v, false, inviteNotFound()
	}
	if err != nil {
		return v, false, err
	}
	if changed {
		_, err = tx.Exec("UPDATE eat_invites SET revision=revision+1 WHERE message_id=?", id)
		if err != nil {
			return v, false, err
		}
		v, err = inviteRead(tx, id, uid)
		if err != nil {
			return v, false, err
		}
	}
	if err = tx.Commit(); err != nil {
		return v, false, err
	}
	return v, changed, nil
}

// Share and invalidation share the same audience. A viewer-dependent payload
// (e.g. joined/canRevoke or the participant list) is never broadcast.
func inviteBroadcast(a *App, room string, owner int64, to *int64, event map[string]any) {
	if a.hub == nil {
		return
	}
	// Only currently connected, still active human accounts, counted once per device.
	a.hub.mu.RLock()
	list := make([]*wsClient, 0, len(a.hub.clients))
	for _, c := range a.hub.clients {
		if room == "group" || c.userID == owner || (to != nil && c.userID == *to) {
			list = append(list, c)
		}
	}
	a.hub.mu.RUnlock()
	if len(list) == 0 {
		return
	}
	// One indexed eligibility check on actual connected users. A foreground
	// socket can outlive the presence TTL (e.g. a suspended timer on mobile).
	ids := make([]int64, 0, len(list))
	seen := map[int64]bool{}
	for _, c := range list {
		if !seen[c.userID] {
			ids = append(ids, c.userID)
			seen[c.userID] = true
		}
	}
	wanted, _ := json.Marshal(ids)
	rows, err := db.Query(`SELECT u.id FROM json_each(?) active JOIN users u ON u.id=active.value
 WHERE u.is_active=1 AND COALESCE(u.is_ai,0)=0`, string(wanted))
	if err != nil {
		return
	}
	allowed := map[int64]bool{}
	for rows.Next() {
		var id int64
		if rows.Scan(&id) != nil {
			rows.Close()
			return
		}
		allowed[id] = true
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return
	}
	for _, c := range list {
		if allowed[c.userID] {
			c.send(event)
		}
	}
}
func inviteInvalidate(a *App, id int64, room string, owner int64, to *int64) {
	inviteBroadcast(a, room, owner, to, map[string]any{"type": "eat_invite_update", "inviteId": id, "messageId": id, "room": room})
}
func registerEatInviteRoutes(a *App) {
	a.mux.HandleFunc("GET /api/eat/invites/capabilities", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := inviteHuman(a, w, r); !ok {
			return
		}
		okJSON(w, map[string]any{"ok": true, "available": !a.cfg.LANMode, "version": 1, "ttlSeconds": eatInviteTTL / 1000})
	})
	a.mux.HandleFunc("POST /api/eat/invites", func(w http.ResponseWriter, r *http.Request) {
		uid, ok := inviteHuman(a, w, r)
		if !ok {
			return
		}
		if a.cfg.LANMode {
			fail(w, 409, "离线局域网暂不支持跨端邀请，请连接在线服务")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 8192)
		defer r.Body.Close()
		var p inviteInput
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if err := dec.Decode(&p); err != nil || dec.Decode(new(any)) != io.EOF {
			fail(w, 400, "邀请内容格式不正确")
			return
		}
		p.Name = strings.TrimSpace(p.Name)
		if (p.Kind != "food" && p.Kind != "drink") || !chatKeyRE.MatchString(p.Key) || (p.Dish != nil && (*p.Dish <= 0 || p.Kind != "food")) || (p.To != nil && *p.To <= 0) || (p.Dish == nil && !validWheelText(p.Name, 120)) || (p.Dish != nil && p.Name != "" && !validWheelText(p.Name, 120)) {
			fail(w, 400, "请检查邀请类型、结果名称、目标和发送编号")
			return
		}
		v, fresh, err := inviteCreate(uid, p)
		if err != nil {
			inviteErr(w, err)
			return
		}
		if fresh {
			if row := chatGetMsg(v.ID); row != nil {
				m := chatShapeMsg(a, row, map[string]any{"id": uid})
				delete(m, "clientMessageId")
				m["type"] = "chat"
				m["msgType"] = "text"
				inviteBroadcast(a, v.Room, uid, v.To, m)
			}
		}
		okJSON(w, map[string]any{"ok": true, "invite": v})
	})
	a.mux.HandleFunc("GET /api/eat/invites/{id}", func(w http.ResponseWriter, r *http.Request) {
		uid, ok := inviteHuman(a, w, r)
		if !ok {
			return
		}
		v, err := inviteGet(parseIntSafe(r.PathValue("id")), uid)
		if err != nil {
			inviteErr(w, err)
			return
		}
		okJSON(w, map[string]any{"ok": true, "invite": v})
	})
	for _, action := range []string{"join", "leave", "revoke"} {
		a.mux.HandleFunc("POST /api/eat/invites/{id}/"+action, func(w http.ResponseWriter, r *http.Request) {
			uid, ok := inviteHuman(a, w, r)
			if !ok {
				return
			}
			if a.cfg.LANMode {
				fail(w, 409, "离线局域网暂不支持更改邀请，请连接在线服务")
				return
			}
			v, changed, err := inviteAct(uid, parseIntSafe(r.PathValue("id")), action)
			if err != nil {
				inviteErr(w, err)
				return
			}
			if changed {
				inviteInvalidate(a, v.ID, v.Room, v.InviterID, v.To)
			}
			okJSON(w, map[string]any{"ok": true, "invite": v})
		})
	}
}
