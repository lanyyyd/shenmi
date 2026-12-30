package main

// 局域网发现 + 互传（对应 Python 端 app/lan.py 与 app/routers/lan.py）。
//
//   - 发现：UDP 广播（默认 8899）自动发现同网段实例，另支持手动填写 IP 兜底；
//   - 互传：本机群聊消息异步转发到已发现对端的 /api/lan/relay(/file)，
//     对端落库后在本机广播，形成跨实例的局域网群聊与文件互传；
//   - 历史：GET /api/lan/history 供对端补齐它缺失的聊天记录。
//
// 端口约定：
//   - 发现用的 UDP 端口默认与 Python 一致（8899），可用 EYA_LAN_DISCOVERY_PORT 覆盖，
//     多实例同机测试时各实例填不同值即可；
//   - 对外广播的网关端口取 EYA_PORT（Go 版 main.go 的监听端口），未设置时回退
//     EYA_LAN_PORT（Python 网关的端口约定），最后回退 8897。

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	lanDiscoveryPortDefault = 8899
	lanBeaconInterval       = 3 * time.Second
	lanPeerTimeout          = 12 * time.Second
	lanHistoryMax           = 500
	lanControlTTL           = 60 * time.Second
	lanMaxUploadBytes       = 50 * 1024 * 1024

	lanPeerHello = "steameya"
)

// lanPeerInfo 是发现到（或手动添加）的对端，字段与 Python 端一致。
type lanPeerInfo struct {
	IP        string `json:"ip"`
	Name      string `json:"name"`
	Port      int    `json:"port"`
	InstallID string `json:"installId,omitempty"`
	User      string `json:"user,omitempty"`
	LastSeen  int64  `json:"lastSeen"`
}

// lanDiscovery 维护本实例的局域网发现状态。peers 以 IP 为键，带 TTL 过期。
type lanDiscovery struct {
	app           *App
	httpPort      int
	discoveryPort int
	name          string
	instanceID    string
	localIP       string
	version       string

	mu    sync.RWMutex
	peers map[string]*lanPeerInfo

	sock *net.UDPConn
	stop chan struct{}

	forwardOnce sync.Once
}

// 每个 App 独立一份发现实例，避免同进程内多个测试 App 互相串数据。
var (
	lanAppsMu sync.Mutex
	lanByApp  = map[*App]*lanDiscovery{}

	lanCtrlMu   sync.Mutex
	lanCtrlSeen = map[string]time.Time{}
)

func lanEnvInt(key string) int {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return 0
}

func lanDiscoveryEnabled(cfg *Config) bool {
	if v := strings.TrimSpace(os.Getenv("EYA_LAN_DISCOVERY")); v != "" {
		return v == "1"
	}
	// 与 Python 一致：离线/局域网模式默认开启，在线模式默认关闭。
	return cfg.LANMode
}

func lanHTTPPort() int {
	// 优先取 main.go 的 -addr / -addr=... 参数（显式指定时它覆盖 EYA_PORT）。
	for i, arg := range os.Args {
		val := ""
		switch {
		case strings.HasPrefix(arg, "-addr="):
			val = strings.TrimPrefix(arg, "-addr=")
		case arg == "-addr" && i+1 < len(os.Args):
			val = os.Args[i+1]
		}
		if val == "" {
			continue
		}
		if _, port, err := net.SplitHostPort(val); err == nil {
			if n, err := strconv.Atoi(port); err == nil && n > 0 {
				return n
			}
		}
	}
	if v := lanEnvInt("EYA_PORT"); v > 0 {
		return v
	}
	if v := lanEnvInt("EYA_LAN_PORT"); v > 0 {
		return v
	}
	return 8897
}

func lanDiscoveryPort(httpPort int) int {
	if v := lanEnvInt("EYA_LAN_DISCOVERY_PORT"); v > 0 {
		return v
	}
	if v := lanEnvInt("EYA_LAN_UDP_PORT"); v > 0 {
		return v
	}
	// EYA_LAN_PORT 在 Python 里是网关 HTTP 端口；只有当它不等于本机网关端口时，
	// 才把它当作发现端口的显式覆盖，避免与对外广播端口撞车。
	if v := lanEnvInt("EYA_LAN_PORT"); v > 0 && v != httpPort {
		return v
	}
	return lanDiscoveryPortDefault
}

func lanDeviceName() string {
	if v := strings.TrimSpace(os.Getenv("EYA_DEVICE_NAME")); v != "" {
		return v
	}
	if h, err := os.Hostname(); err == nil && strings.TrimSpace(h) != "" {
		return h
	}
	return "steameya"
}

func lanLocalIP() string {
	conn, err := net.DialTimeout("udp", "8.8.8.8:80", 300*time.Millisecond)
	if err == nil {
		defer conn.Close()
		if a, ok := conn.LocalAddr().(*net.UDPAddr); ok && a.IP != nil && !a.IP.IsUnspecified() {
			return a.IP.String()
		}
	}
	return "127.0.0.1"
}

// lanVersion 本实例版本：优先环境变量，其次已发布的客户端安装包版本。
func lanVersion() string {
	if v := strings.TrimSpace(os.Getenv("EYA_VERSION")); v != "" {
		return v
	}
	row := queryMap(`SELECT version FROM app_releases WHERE platform = 'windows' AND active = 1
		ORDER BY id DESC LIMIT 1`)
	if row == nil {
		return ""
	}
	return strings.TrimSpace(asStr(row["version"]))
}

// lanForApp 返回该 App 的发现实例；未启用时返回 nil（接口据此降级）。
func lanForApp(a *App) *lanDiscovery {
	lanAppsMu.Lock()
	defer lanAppsMu.Unlock()
	if d, ok := lanByApp[a]; ok {
		return d
	}
	if !lanDiscoveryEnabled(a.cfg) {
		lanByApp[a] = nil
		return nil
	}
	httpPort := lanHTTPPort()
	ip := lanLocalIP()
	name := lanDeviceName()
	instanceID := strings.TrimSpace(a.cfg.InstallID)
	if instanceID == "" {
		instanceID = fmt.Sprintf("%s@%s:%d", name, ip, httpPort)
	}
	instanceID = truncateRunes(instanceID, 64)
	d := &lanDiscovery{
		app:           a,
		httpPort:      httpPort,
		discoveryPort: lanDiscoveryPort(httpPort),
		name:          name,
		instanceID:    instanceID,
		localIP:       ip,
		version:       lanVersion(),
		peers:         map[string]*lanPeerInfo{},
		stop:          make(chan struct{}),
	}
	lanByApp[a] = d
	d.start()
	lanStartForwarder(a, d)
	mode := "online"
	if a.cfg.LANMode {
		mode = "lan"
	}
	log.Printf("局域网发现已启用：name=%s port=%d discovery=%d mode=%s",
		d.name, d.httpPort, d.discoveryPort, mode)
	return d
}

func (d *lanDiscovery) start() {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: d.discoveryPort})
	if err != nil {
		// 端口被占用或网络不可用：不让进程崩溃，仅记录并保持「已启用但只有手动对端」。
		log.Printf("局域网发现：UDP 端口 %d 监听失败: %v", d.discoveryPort, err)
		return
	}
	_ = conn.SetReadBuffer(1 << 20)
	d.sock = conn
	go d.loop()
}

func (d *lanDiscovery) loop() {
	buf := make([]byte, 2048)
	var lastBeacon time.Time
	for {
		select {
		case <-d.stop:
			d.prune()
			return
		default:
		}
		now := time.Now()
		if now.Sub(lastBeacon) >= lanBeaconInterval {
			lastBeacon = now
			d.beacon()
		}
		_ = d.sock.SetReadDeadline(now.Add(500 * time.Millisecond))
		n, remote, err := d.sock.ReadFromUDP(buf)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				if d.prune() {
					d.app.hub.broadcastOnline()
				}
				continue
			}
			continue
		}
		d.handleBeacon(buf[:n], remote.IP.String())
	}
}

func (d *lanDiscovery) beacon() {
	nickname, username := lanLocalUserNames()
	display := nickname
	if display == "" {
		display = username
	}
	raw, err := json.Marshal(map[string]any{
		"app":       lanPeerHello,
		"name":      d.name,
		"port":      d.httpPort,
		"installId": d.instanceID,
		"user":      display,
		"username":  username,
		"nickname":  nickname,
		"ip":        d.localIP,
		"version":   d.version,
	})
	if err != nil {
		return
	}
	dstIPs := []string{"255.255.255.255", "127.0.0.1"}
	for _, ip := range dstIPs {
		dst := &net.UDPAddr{IP: net.ParseIP(ip), Port: d.discoveryPort}
		if dst.IP == nil {
			continue
		}
		_, _ = d.sock.WriteToUDP(raw, dst)
	}
}

func (d *lanDiscovery) handleBeacon(raw []byte, ip string) {
	var info struct {
		App       string `json:"app"`
		Name      string `json:"name"`
		Port      int    `json:"port"`
		InstallID string `json:"installId"`
		User      string `json:"user"`
	}
	if json.Unmarshal(raw, &info) != nil || info.App != lanPeerHello {
		return
	}
	// 跳过自己：本机 IP、同名同端口、同 install_id。
	if ip == "" || ip == d.localIP {
		return
	}
	if info.Name == d.name && info.Port == d.httpPort {
		return
	}
	installID := truncateRunes(strings.TrimSpace(info.InstallID), 64)
	if installID != "" && installID == d.instanceID {
		return
	}
	name := strings.TrimSpace(info.Name)
	if name == "" {
		name = ip
	}
	port := info.Port
	if port <= 0 {
		port = d.httpPort
	}
	user := truncateRunes(strings.TrimSpace(info.User), 20)
	peer := &lanPeerInfo{
		IP: ip, Name: name, Port: port, InstallID: installID, User: user, LastSeen: nowMs(),
	}

	d.mu.Lock()
	old := d.peers[ip]
	d.peers[ip] = peer
	changed := old == nil || old.User != user || old.Name != name || old.Port != port
	d.mu.Unlock()

	// 离线（局域网）模式下把对端登记为在线用户，在线列表才能看到局域网里的其他人。
	added := false
	if d.app.cfg.LANMode {
		added = lanMarkPeerOnline(d.app, peer)
	}
	if changed || added {
		d.app.hub.broadcastOnline()
	}
}

// prune 清理超过 TTL 的对端，返回是否有变化。
func (d *lanDiscovery) prune() bool {
	cutoff := nowMs() - lanPeerTimeout.Milliseconds()
	d.mu.Lock()
	stale := make([]*lanPeerInfo, 0)
	for ip, p := range d.peers {
		if p.LastSeen < cutoff {
			stale = append(stale, p)
			delete(d.peers, ip)
		}
	}
	d.mu.Unlock()
	for _, p := range stale {
		if p.InstallID != "" {
			lanDropPeerOnline(p.InstallID)
		}
	}
	return len(stale) > 0
}

func (d *lanDiscovery) snapshot() []*lanPeerInfo {
	d.prune()
	d.mu.RLock()
	out := make([]*lanPeerInfo, 0, len(d.peers))
	for _, p := range d.peers {
		cp := *p
		out = append(out, &cp)
	}
	d.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].IP < out[j].IP })
	return out
}

func (d *lanDiscovery) addManual(ip string, port int, name string) *lanPeerInfo {
	ip = strings.TrimSpace(ip)
	if name == "" {
		name = ip
	}
	peer := &lanPeerInfo{IP: ip, Name: name, Port: port, LastSeen: nowMs()}
	d.mu.Lock()
	d.peers[ip] = peer
	d.mu.Unlock()
	return peer
}

func (d *lanDiscovery) identity() map[string]any {
	return map[string]any{
		"installId": d.instanceID,
		"name":      d.name,
		"port":      d.httpPort,
		"ip":        d.localIP,
		"user":      d.localUser(),
		"version":   d.version,
	}
}

// lanLocalUserNames 取本机最近活跃的登录用户昵称/用户名，写进 UDP 广播供对端显示。
func lanLocalUserNames() (string, string) {
	row := queryMap(`SELECT u.nickname, u.username FROM online o JOIN users u ON u.id = o.user_id
		WHERE o.conn_id NOT LIKE 'lan:%' AND o.last_seen >= ?
		ORDER BY o.last_seen DESC LIMIT 1`, nowMs()-onlineTTLMs)
	if row == nil {
		return "", ""
	}
	return strings.TrimSpace(asStr(row["nickname"])), strings.TrimSpace(asStr(row["username"]))
}

func (d *lanDiscovery) localUser() string {
	nickname, username := lanLocalUserNames()
	if nickname != "" {
		return nickname
	}
	return username
}

// ---------------- 对端在线登记（仅局域网模式） ----------------

func lanMarkPeerOnline(a *App, peer *lanPeerInfo) bool {
	if !a.cfg.LANMode || peer == nil {
		return false
	}
	installID := strings.TrimSpace(peer.InstallID)
	if installID == "" {
		return false
	}
	user := lanEnsurePeerUser(a, installID, peer.User, peer.IP)
	if user == nil {
		return false
	}
	name := truncateRunes(strings.TrimSpace(peer.User), 20)
	if name != "" && asStr(user["nickname"]) != name {
		execUpdate("UPDATE users SET nickname = ? WHERE id = ?", name, asInt(user["id"]))
	}
	connID := "lan:" + installID
	now := nowMs()
	if queryMap("SELECT conn_id FROM online WHERE conn_id = ?", connID) != nil {
		execUpdate("UPDATE online SET last_seen = ?, ip = ? WHERE conn_id = ?",
			now, truncateRunes(peer.IP, 64), connID)
		return false
	}
	execSQL("INSERT INTO online (conn_id, user_id, device_id, ip, ua, connected_at, last_seen) VALUES (?,?,?,?,?,?,?)",
		connID, asInt(user["id"]), "lan", truncateRunes(peer.IP, 64), "", now, now)
	return true
}

func lanDropPeerOnline(installID string) {
	if strings.TrimSpace(installID) == "" {
		return
	}
	execUpdate("DELETE FROM online WHERE conn_id = ?", "lan:"+installID)
}

// ---------------- 影子用户与消息落库 ----------------

func lanPeerUsername(origin string) string {
	sum := sha1.Sum([]byte(origin))
	return "pt_" + hex.EncodeToString(sum[:])[:16]
}

// lanEnsurePeerUser 为对端实例落一个本地「影子用户」，让转来的消息能正常归属。
func lanEnsurePeerUser(a *App, origin, name, ip string) User {
	username := lanPeerUsername(origin)
	if row := queryMap("SELECT * FROM users WHERE username = ?", username); row != nil {
		return row
	}
	disp := truncateRunes(strings.TrimSpace(name), 20)
	if disp == "" {
		disp = "局域网用户"
	}
	uid := execSQL("INSERT INTO users (username, password_hash, nickname, created_at, reg_ip) VALUES (?,?,?,?,?)",
		username, randomHex(16), disp, nowMs(), truncateRunes(ip, 64))
	if uid == 0 {
		return queryMap("SELECT * FROM users WHERE username = ?", username)
	}
	return queryMap("SELECT * FROM users WHERE id = ?", uid)
}

// lanInsertChat 与 chatInsertChat 等价，但显式写入局域网来源标识（install_id/client_msg_id）。
func lanInsertChat(a *App, fromID int64, msgType, content string, file map[string]any,
	createdAt int64, installID, clientMsgID string) map[string]any {

	me := queryMap("SELECT * FROM users WHERE id = ?", fromID)
	ts := createdAt
	if ts == 0 {
		ts = nowMs()
	}
	var fileURL, fileName, fileSize any
	if file != nil {
		if v := chatFileGet(file, "url"); v != nil {
			fileURL = asStr(v)
		}
		if v := chatFileGet(file, "name"); v != nil {
			fileName = asStr(v)
		}
		if v := chatFileGet(file, "size"); v != nil {
			fileSize = asInt(v)
		}
	}
	synced := int64(1)
	if installID != "" {
		synced = 0
	}
	mid := execSQL(`INSERT INTO messages (room, from_id, to_id, type, content, file_path, file_name, file_size,
		mentions, created_at, install_id, client_msg_id, synced) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		"group", fromID, nil, msgType, content, fileURL, fileName, fileSize, "", ts, installID, clientMsgID, synced)

	thumb := chatFileGet(file, "thumb")
	if thumb == nil || asStr(thumb) == "" {
		thumb = chatThumbURL(a, asStr(chatFileGet(file, "url")))
	}
	fromAvatar := ""
	if me != nil {
		fromAvatar = asStr(me["avatar"])
	}
	return map[string]any{
		"type":       "chat",
		"id":         mid,
		"room":       "group",
		"fromId":     fromID,
		"fromName":   displayNameOf(me),
		"fromAvatar": fromAvatar,
		"fromLevel":  levelOf(expOf(fromID)),
		"toId":       nil,
		"msgType":    msgType,
		"content":    content,
		"mentions":   []any{},
		"filePath":   fileURL,
		"fileThumb":  thumb,
		"fileName":   fileName,
		"fileSize":   fileSize,
		"createdAt":  ts,
	}
}

// lanInboundMessage 把对端转来的消息落库并返回广播 payload；重复消息返回 nil。
func lanInboundMessage(a *App, payload map[string]any) map[string]any {
	origin := strings.TrimSpace(asStr(payload["origin"]))
	cid := truncateRunes(strings.TrimSpace(asStr(payload["clientMsgId"])), 64)
	if origin == "" || cid == "" {
		return nil
	}
	installID := truncateRunes(strings.TrimSpace(asStr(payload["installId"])), 64)
	if installID == "" {
		installID = truncateRunes(origin, 64)
	}
	// 幂等：同一来源实例的同一条消息只落库一次（与 messages 唯一索引一致）。
	if queryMap("SELECT id FROM messages WHERE install_id=? AND client_msg_id=?", installID, cid) != nil {
		return nil
	}
	user := lanEnsurePeerUser(a, origin, asStr(payload["fromName"]), asStr(payload["fromIp"]))
	if user == nil {
		return nil
	}
	msgType := asStr(payload["type"])
	switch msgType {
	case "text", "image", "file", "video", "sticker":
	default:
		msgType = "text"
	}
	content := truncateRunes(asStr(payload["content"]), 4000)
	var file map[string]any
	if fm, ok := payload["file"].(map[string]any); ok {
		file = fm
	}
	createdAt := asInt(payload["createdAt"])
	out := lanInsertChat(a, asInt(user["id"]), msgType, content, file, createdAt, installID, cid)
	if out == nil || asInt(out["id"]) == 0 {
		// 并发重试时唯一索引可能会挡掉第二次插入，按去重处理。
		if queryMap("SELECT id FROM messages WHERE install_id=? AND client_msg_id=?", installID, cid) != nil {
			return nil
		}
	}
	return out
}

// ---------------- 控制指令去重与转发 ----------------

func lanMarkControl(controlID string) bool {
	if controlID == "" {
		return false
	}
	now := time.Now()
	lanCtrlMu.Lock()
	defer lanCtrlMu.Unlock()
	for k, t := range lanCtrlSeen {
		if now.Sub(t) > lanControlTTL {
			delete(lanCtrlSeen, k)
		}
	}
	if _, ok := lanCtrlSeen[controlID]; ok {
		return false
	}
	lanCtrlSeen[controlID] = now
	return true
}

func lanStringList(v any) []string {
	out := make([]string, 0)
	switch x := v.(type) {
	case []any:
		for _, it := range x {
			if s := strings.TrimSpace(asStr(it)); s != "" {
				out = append(out, s)
			}
		}
	case []string:
		for _, it := range x {
			if s := strings.TrimSpace(it); s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

func lanUniqueStrings(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

func lanContainsString(list []string, v string) bool {
	if v == "" {
		return false
	}
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

// lanForwardControl 把控制指令异步转发给同网段对端；visited 用于阻断环形转发。
func lanForwardControl(d *lanDiscovery, action, mode, controlID string, visited []string) {
	peers := d.snapshot()
	if len(peers) == 0 {
		return
	}
	seen := lanUniqueStrings(append(append([]string{}, visited...), d.instanceID))
	body, err := json.Marshal(map[string]any{
		"action": action, "mode": mode, "controlId": controlID, "visited": seen,
	})
	if err != nil {
		return
	}
	go func() {
		client := &http.Client{Timeout: 5 * time.Second}
		for _, p := range peers {
			url := fmt.Sprintf("http://%s:%d/api/lan/control", p.IP, p.Port)
			req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
			if err != nil {
				continue
			}
			req.Header.Set("Content-Type", "application/json")
			resp, err := client.Do(req)
			if err != nil {
				continue
			}
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
		}
	}()
}

// ---------------- 本机消息转发到对端 ----------------

func lanSelfInstallID(a *App) string {
	if id := strings.TrimSpace(a.cfg.InstallID); id != "" {
		return truncateRunes(id, 64)
	}
	// 与 chatInsertChat 在 LAN 模式下写入的默认值保持一致。
	return "local"
}

func lanStartForwarder(a *App, d *lanDiscovery) {
	d.forwardOnce.Do(func() {
		lastID := int64(0)
		if m := queryMap("SELECT COALESCE(MAX(id),0) AS id FROM messages WHERE room = 'group'"); m != nil {
			lastID = asInt(m["id"])
		}
		go func() {
			ticker := time.NewTicker(time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-d.stop:
					return
				case <-ticker.C:
				}
				rows := queryMaps(`SELECT id, from_id, type, content, file_path, file_name, file_size,
					created_at, install_id, client_msg_id FROM messages
					WHERE room = 'group' AND type <> 'eat_invite' AND id > ? ORDER BY id ASC LIMIT 200`, lastID)
				if len(rows) == 0 {
					continue
				}
				peers := d.snapshot()
				for _, row := range rows {
					lastID = chatMaxInt64(lastID, asInt(row["id"]))
					installID := strings.TrimSpace(asStr(row["install_id"]))
					// 只转发本机产生的消息；对端转发进来的消息由幂等去重挡住，避免环状风暴。
					if installID != "" && installID != lanSelfInstallID(a) {
						continue
					}
					if len(peers) == 0 {
						continue
					}
					lanForwardRow(a, d, row, peers)
				}
			}
		}()
	})
}

func lanForwardRow(a *App, d *lanDiscovery, row map[string]any, peers []*lanPeerInfo) {
	fromName := ""
	if u := queryMap("SELECT nickname, username FROM users WHERE id = ?", asInt(row["from_id"])); u != nil {
		fromName = asStr(u["nickname"])
		if fromName == "" {
			fromName = asStr(u["username"])
		}
	}
	installID := strings.TrimSpace(asStr(row["install_id"]))
	if installID == "" {
		installID = d.instanceID
	}
	cid := strings.TrimSpace(asStr(row["client_msg_id"]))
	if cid == "" {
		cid = randomHex(16)
	}
	common := map[string]any{
		"origin":      d.instanceID,
		"installId":   truncateRunes(installID, 64),
		"clientMsgId": truncateRunes(cid, 64),
		"fromName":    fromName,
		"fromIp":      d.localIP,
		"type":        asStr(row["type"]),
		"content":     asStr(row["content"]),
		"createdAt":   asInt(row["created_at"]),
	}
	localPath := ""
	filePath := asStr(row["file_path"])
	if strings.HasPrefix(filePath, "/uploads/") {
		cand := filepath.Join(a.cfg.UploadDir, filepath.FromSlash(strings.TrimPrefix(filePath, "/uploads/")))
		if _, err := os.Stat(cand); err == nil {
			localPath = cand
		}
	}
	fileName := asStr(row["file_name"])
	if fileName == "" && localPath != "" {
		fileName = filepath.Base(localPath)
	}
	for _, p := range peers {
		lanPostToPeer(p, common, localPath, fileName)
	}
}

func lanPostToPeer(p *lanPeerInfo, common map[string]any, localPath, fileName string) {
	if p == nil || strings.TrimSpace(p.IP) == "" || p.Port <= 0 {
		return
	}
	baseURL := fmt.Sprintf("http://%s:%d/api/lan", p.IP, p.Port)
	if localPath == "" {
		raw, err := json.Marshal(common)
		if err != nil {
			return
		}
		req, err := http.NewRequest(http.MethodPost, baseURL+"/relay", bytes.NewReader(raw))
		if err != nil {
			return
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
		if err != nil {
			return
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		return
	}

	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		defer pw.Close()
		for k, v := range common {
			_ = mw.WriteField(k, asStr(v))
		}
		if fileName != "" {
			_ = mw.WriteField("fileName", fileName)
		}
		fw, err := mw.CreateFormFile("file", fileName)
		if err == nil {
			if f, ferr := os.Open(localPath); ferr == nil {
				_, _ = io.Copy(fw, f)
				_ = f.Close()
			}
		}
		_ = mw.Close()
	}()
	req, err := http.NewRequest(http.MethodPost, baseURL+"/relay/file", pr)
	if err != nil {
		_ = pr.Close()
		return
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := (&http.Client{Timeout: 60 * time.Second}).Do(req)
	if err != nil {
		_ = pr.Close()
		return
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
}

// ---------------- 文件名字编码修复 ----------------

// lanFixName 修复 multipart 文件名的编码错乱（对应 Python 的 _fix_name）。
func lanFixName(name string) string {
	if name == "" {
		return ""
	}
	buf := make([]byte, 0, len(name))
	for _, r := range name {
		if r > 0xFF {
			return name
		}
		buf = append(buf, byte(r))
	}
	if utf8.Valid(buf) {
		return string(buf)
	}
	return name
}

// ---------------- 路由注册 ----------------

func registerLANRoutes(a *App) {
	d := lanForApp(a)

	a.mux.HandleFunc("GET /api/lan/info", func(w http.ResponseWriter, r *http.Request) {
		if d == nil {
			okJSON(w, map[string]any{
				"ok": true, "enabled": false, "lan_mode": a.cfg.LANMode,
				"port": nil, "name": "", "installId": strings.TrimSpace(a.cfg.InstallID),
				"listenPort": nil, "discoveryPort": nil, "self": nil,
			})
			return
		}
		okJSON(w, map[string]any{
			"ok": true, "enabled": true, "lan_mode": a.cfg.LANMode,
			"port": d.httpPort, "name": d.name,
			"installId": d.instanceID, "listenPort": d.httpPort, "discoveryPort": d.discoveryPort,
			"self": d.identity(),
		})
	})

	a.mux.HandleFunc("GET /api/lan/identity", func(w http.ResponseWriter, r *http.Request) {
		if d == nil {
			okJSON(w, map[string]any{"ok": true, "enabled": false})
			return
		}
		out := map[string]any{"ok": true, "enabled": true}
		for k, v := range d.identity() {
			out[k] = v
		}
		okJSON(w, out)
	})

	a.mux.HandleFunc("GET /api/lan/peers", func(w http.ResponseWriter, r *http.Request) {
		if d == nil {
			okJSON(w, map[string]any{"ok": true, "enabled": false, "peers": []any{}})
			return
		}
		okJSON(w, map[string]any{"ok": true, "enabled": true, "peers": d.snapshot()})
	})

	a.mux.HandleFunc("POST /api/lan/peers/add", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = readJSON(r, &body)
		if d == nil {
			okJSON(w, map[string]any{"ok": false, "msg": "当前未启用局域网模式"})
			return
		}
		ip := strings.TrimSpace(asStr(body["ip"]))
		port := int(asInt(body["port"]))
		if ip == "" || port <= 0 {
			okJSON(w, map[string]any{"ok": false, "msg": "请填写正确的 IP 与端口"})
			return
		}
		peer := d.addManual(ip, port, strings.TrimSpace(asStr(body["name"])))
		okJSON(w, map[string]any{"ok": true, "peer": peer})
	})

	a.mux.HandleFunc("GET /api/lan/history", func(w http.ResponseWriter, r *http.Request) {
		if d == nil {
			okJSON(w, map[string]any{"ok": false, "msg": "当前未启用局域网模式", "messages": []any{}})
			return
		}
		since := parseIntSafe(r.URL.Query().Get("since"))
		if since < 0 {
			since = 0
		}
		limit := parseIntSafe(r.URL.Query().Get("limit"))
		if limit <= 0 {
			limit = 200
		}
		if limit > lanHistoryMax {
			limit = lanHistoryMax
		}
		rows := queryMaps(`SELECT m.id, m.type, m.content, m.file_path, m.file_name, m.file_size,
			m.created_at, m.install_id, m.client_msg_id, m.recalled,
			COALESCE(NULLIF(u.nickname,''), u.username, '局域网用户') AS from_name
			FROM messages m LEFT JOIN users u ON u.id = m.from_id
			WHERE m.room = 'group' AND m.type <> 'eat_invite' AND m.created_at > ?
			ORDER BY m.created_at DESC, m.id DESC LIMIT ?`, since, limit)

		ident := d.identity()
		ip, _ := ident["ip"].(string)
		port, _ := ident["port"].(int)
		messages := make([]map[string]any, 0, len(rows))
		// 取「最新 N 条」再按时间正序返回，后加入的设备先看到最近的聊天。
		for i := len(rows) - 1; i >= 0; i-- {
			row := rows[i]
			url := asStr(row["file_path"])
			var file any
			if url != "" {
				if strings.HasPrefix(url, "/uploads/") && ip != "" && port > 0 {
					url = fmt.Sprintf("http://%s:%d%s", ip, port, url)
				}
				file = map[string]any{
					"url":  url,
					"name": asStr(row["file_name"]),
					"size": asInt(row["file_size"]),
				}
			}
			messages = append(messages, map[string]any{
				"type":        asStr(row["type"]),
				"content":     asStr(row["content"]),
				"createdAt":   asInt(row["created_at"]),
				"fromName":    asStr(row["from_name"]),
				"fromIp":      ip,
				"installId":   asStr(row["install_id"]),
				"clientMsgId": asStr(row["client_msg_id"]),
				"recalled":    asBool(row["recalled"]),
				"file":        file,
			})
		}
		okJSON(w, map[string]any{"ok": true, "messages": messages})
	})

	a.mux.HandleFunc("POST /api/lan/control", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = readJSON(r, &body)
		if d == nil {
			okJSON(w, map[string]any{"ok": false, "msg": "当前未启用局域网模式"})
			return
		}
		action := strings.ToLower(strings.TrimSpace(asStr(body["action"])))
		if action != "panic" && action != "mode" {
			okJSON(w, map[string]any{"ok": false, "msg": "不支持的控制指令"})
			return
		}
		mode := "offline"
		if strings.ToLower(strings.TrimSpace(asStr(body["mode"]))) == "online" {
			mode = "online"
		}
		controlID := truncateRunes(strings.TrimSpace(asStr(body["controlId"])), 64)
		visited := lanStringList(body["visited"])

		// 已经处理过本实例 / 重复指令：直接结束，不再广播与转发。
		if lanContainsString(visited, d.instanceID) {
			okJSON(w, map[string]any{"ok": true, "dedup": true})
			return
		}
		if controlID != "" && !lanMarkControl(controlID) {
			okJSON(w, map[string]any{"ok": true, "dedup": true})
			return
		}

		if action == "panic" {
			a.hub.broadcastAll(map[string]any{"type": "panic", "mode": "", "at": nowMs()}, "")
		} else {
			a.hub.broadcastAll(map[string]any{"type": "mode", "mode": mode, "at": nowMs()}, "")
		}
		lanForwardControl(d, action, mode, controlID, visited)
		okJSON(w, map[string]any{"ok": true})
	})

	a.mux.HandleFunc("POST /api/lan/relay", func(w http.ResponseWriter, r *http.Request) {
		if d == nil {
			okJSON(w, map[string]any{"ok": false, "msg": "当前未启用局域网互传"})
			return
		}
		var body map[string]any
		if err := readJSON(r, &body); err != nil || body == nil {
			fail(w, 400, "请求体格式错误")
			return
		}
		out := lanInboundMessage(a, body)
		if out == nil {
			okJSON(w, map[string]any{"ok": true, "dedup": true})
			return
		}
		a.hub.broadcastAll(out, "")
		okJSON(w, map[string]any{"ok": true, "id": out["id"]})
	})

	relayFile := func(w http.ResponseWriter, r *http.Request) {
		if d == nil {
			okJSON(w, map[string]any{"ok": false, "msg": "当前未启用局域网互传"})
			return
		}
		if err := r.ParseMultipartForm(8 << 20); err != nil {
			fail(w, 400, "请求格式错误："+err.Error())
			return
		}
		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
		}
		f, fh, err := r.FormFile("file")
		if err != nil {
			fail(w, 400, "请上传文件")
			return
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, lanMaxUploadBytes+1))
		if err != nil {
			fail(w, 500, "读取文件失败："+err.Error())
			return
		}
		if len(data) == 0 {
			okJSON(w, map[string]any{"ok": false, "msg": "空文件"})
			return
		}
		if len(data) > lanMaxUploadBytes {
			okJSON(w, map[string]any{"ok": false, "msg": "文件超过 50MB 限制", "code": 413})
			return
		}

		kind := r.FormValue("type")
		switch kind {
		case "image", "video", "sticker":
		default:
			kind = "file"
		}
		sub := map[string]string{"image": "images", "video": "videos", "sticker": "stickers"}[kind]
		if sub == "" {
			sub = "files"
		}
		rawName := lanFixName(r.FormValue("fileName"))
		if rawName == "" {
			rawName = lanFixName(fh.Filename)
		}
		ext := strings.ToLower(path.Ext(rawName))
		if len(ext) > 12 {
			ext = ext[:12]
		}
		stored := fmt.Sprintf("%d-%s%s", nowMs(), randomHex(6), ext)

		destDir := filepath.Join(a.cfg.UploadDir, sub)
		_ = os.MkdirAll(destDir, 0o755)
		dest := filepath.Join(destDir, stored)
		if err := os.WriteFile(dest, data, 0o644); err != nil {
			fail(w, 500, "保存文件失败："+err.Error())
			return
		}
		url := "/uploads/" + sub + "/" + stored
		name := rawName
		if name == "" {
			name = stored
		}

		payload := map[string]any{
			"origin":      r.FormValue("origin"),
			"installId":   r.FormValue("installId"),
			"clientMsgId": r.FormValue("clientMsgId"),
			"fromName":    r.FormValue("fromName"),
			"fromIp":      r.FormValue("fromIp"),
			"type":        kind,
			"content":     r.FormValue("content"),
			"createdAt":   parseIntSafe(r.FormValue("createdAt")),
			"file": map[string]any{
				"url": url, "thumb": nil, "name": name, "size": len(data),
			},
		}
		out := lanInboundMessage(a, payload)
		if out == nil {
			okJSON(w, map[string]any{"ok": true, "dedup": true, "url": url})
			return
		}
		a.hub.broadcastAll(out, "")
		okJSON(w, map[string]any{"ok": true, "id": out["id"], "url": url})
	}
	a.mux.HandleFunc("POST /api/lan/relay/file", relayFile)
	a.mux.HandleFunc("POST /api/lan/relay-file", relayFile)
}
