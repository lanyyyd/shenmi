package main

import (
	"encoding/json"
	"strconv"
	"strings"
	"sync"

	"github.com/gorilla/websocket"
)

const onlineTTLMs = 90_000

type wsClient struct {
	conn     *websocket.Conn
	connID   string
	userID   int64
	username string
	nickname string
	deviceID string
	mu       sync.Mutex
}

func (c *wsClient) send(v any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sendLocked(v)
}
func (c *wsClient) sendLocked(v any) {
	raw, err := json.Marshal(v)
	if err != nil {
		return
	}
	_ = c.conn.WriteMessage(websocket.TextMessage, raw)
}

// Hub 维护所有在线 WebSocket 连接，并负责在线快照广播。
type Hub struct {
	mu      sync.RWMutex
	clients map[string]*wsClient
}

func newHub() *Hub { return &Hub{clients: map[string]*wsClient{}} }

func (h *Hub) add(c *wsClient) {
	h.mu.Lock()
	h.clients[c.connID] = c
	h.mu.Unlock()
	execSQL("INSERT INTO online (conn_id, user_id, device_id, ip, ua, connected_at, last_seen) VALUES (?,?,?,?,?,?,?)",
		c.connID, c.userID, c.deviceID, "", "", nowMs(), nowMs())
}

func (h *Hub) remove(connID string) {
	h.mu.Lock()
	delete(h.clients, connID)
	h.mu.Unlock()
	execUpdate("DELETE FROM online WHERE conn_id = ?", connID)
}

func (h *Hub) kickUser(userID int64) {
	h.mu.Lock()
	targets := []*wsClient{}
	for id, c := range h.clients {
		if c.userID == userID {
			targets = append(targets, c)
			delete(h.clients, id)
		}
	}
	h.mu.Unlock()
	for _, c := range targets {
		_ = c.conn.Close()
	}
	execUpdate("DELETE FROM online WHERE user_id = ?", userID)
	h.broadcastOnline()
}

func (h *Hub) sendUser(userID int64, v any) {
	h.mu.RLock()
	list := make([]*wsClient, 0, len(h.clients))
	for _, c := range h.clients {
		if c.userID == userID {
			list = append(list, c)
		}
	}
	h.mu.RUnlock()
	for _, c := range list {
		c.send(v)
	}
}

func (h *Hub) broadcastAll(v any, except string) {
	h.mu.RLock()
	list := make([]*wsClient, 0, len(h.clients))
	for id, c := range h.clients {
		if id != except {
			list = append(list, c)
		}
	}
	h.mu.RUnlock()
	for _, c := range list {
		c.send(v)
	}
}

func onlineRows() []map[string]any {
	cutoff := nowMs() - onlineTTLMs
	execUpdate("DELETE FROM online WHERE last_seen < ?", cutoff)
	return queryMaps("SELECT * FROM online WHERE last_seen >= ?", cutoff)
}

func displayNameOf(u User) string {
	if u == nil {
		return ""
	}
	if n := asStr(u["nickname"]); n != "" {
		return n
	}
	return asStr(u["username"])
}

// activityOf 由云游戏/Steam 心跳维护；当前无心跳时返回空串。
func activityOf(userID int64) string { return "" }

func splitRoom(room string) []string { return strings.Split(room, ":") }

func parseIntSafe(s string) int64 {
	n, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	return n
}

func (h *Hub) onlineSnapshot() map[string]any {
	rows := onlineRows()
	users := map[int64]map[string]any{}
	order := []int64{}
	for _, r := range rows {
		uid := asInt(r["user_id"])
		u := queryMap("SELECT * FROM users WHERE id = ?", uid)
		if u == nil {
			continue
		}
		if _, ok := users[uid]; !ok {
			users[uid] = map[string]any{
				"id": asInt(u["id"]), "username": asStr(u["username"]), "nickname": asStr(u["nickname"]),
				"avatar": asStr(u["avatar"]), "displayName": displayNameOf(u), "devices": []any{},
				"title": asStr(u["title"]), "titleColor": asStr(u["title_color"]),
				"activity": activityOf(uid),
			}
			order = append(order, uid)
		}
		users[uid]["devices"] = append(users[uid]["devices"].([]any), map[string]any{
			"deviceId": asStr(r["device_id"]), "ip": asStr(r["ip"]), "ua": asStr(r["ua"]), "at": asInt(r["connected_at"]),
		})
	}
	list := make([]map[string]any, 0, len(order))
	for _, uid := range order {
		list = append(list, users[uid])
	}
	return map[string]any{"users": list, "onlineUsers": len(list), "onlineDevices": len(rows)}
}

func (h *Hub) broadcastOnline() {
	snap := h.onlineSnapshot()
	h.broadcastAll(map[string]any{"type": "online", "users": snap["users"],
		"onlineUsers": snap["onlineUsers"], "onlineDevices": snap["onlineDevices"]}, "")
}

func (h *Hub) broadcastRead(u User, room string, lastReadID, lastReadAt int64) {
	payload := map[string]any{"type": "read", "room": room, "userId": asInt(u["id"]),
		"username": displayNameOf(u), "lastReadId": lastReadID, "lastReadAt": lastReadAt}
	if room == "group" {
		h.broadcastAll(payload, "")
		return
	}
	parts := splitRoom(room)
	if len(parts) == 3 {
		h.sendUser(parseIntSafe(parts[1]), payload)
		h.sendUser(parseIntSafe(parts[2]), payload)
	}
}
