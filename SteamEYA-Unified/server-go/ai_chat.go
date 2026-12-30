package main

// 「小火人」聊天回复：私聊与群聊 @ 触发，流式推送 ai_stream，结束后落库并广播正式消息。
// 对应 Python 端 aicore.py 的 _stream_reply / maybe_reply / _hist_messages。

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	aiMaxHistoryMessages   = 200
	aiMediaContextMessages = 10
	aiMaxImagesInContext   = 4
	aiMaxImageBytes        = 8 << 20
	aiMaxImageTotalChars   = 8 << 20
)

var (
	aiReplyMu     sync.Mutex
	aiLastReplyAt = map[string]float64{}
)

// aiMaybeReply 在消息落库后调用：私聊发给小火人、群里 @ 小火人时异步回复。
func aiMaybeReply(a *App, userID int64, toID *int64, room, mentions string, trigger map[string]any) {
	if !aiBool(aiGetConfig()["enabled"]) {
		return
	}
	aid := aiUserID()
	if aid == 0 || userID == aid {
		return
	}
	if toID != nil {
		if *toID == aid {
			go aiStreamReply(a, userID, aid, true, trigger)
		}
		return
	}
	if room == "group" && strings.Contains(mentions, fmt.Sprintf(",%d,", aid)) {
		go aiStreamReply(a, userID, aid, false, nil)
	}
}

func aiChatCooldown(room string) bool {
	gap := asInt(aiGetConfig()["cooldown_sec"])
	now := float64(time.Now().UnixNano()) / 1e9
	aiReplyMu.Lock()
	defer aiReplyMu.Unlock()
	if gap > 0 {
		if last, ok := aiLastReplyAt[room]; ok && now-last < float64(gap) {
			return false
		}
	}
	aiLastReplyAt[room] = now
	return true
}

func aiDailyCount(room string, fromID int64) int64 {
	row := queryMap("SELECT COUNT(*) AS c FROM messages WHERE room = ? AND from_id = ? AND created_at >= ?",
		room, fromID, bjDayStartMs())
	if row == nil {
		return 0
	}
	return asInt(row["c"])
}

// aiStreamReply 生成并推送一条流式回复，结束后落库。
func aiStreamReply(a *App, userID, aid int64, isPrivate bool, trigger map[string]any) {
	cfg := aiGetConfig()
	if !aiBool(cfg["enabled"]) {
		return
	}
	room := "group"
	target := int64(0)
	if isPrivate {
		room = chatPMRoom(userID, aid)
		target = userID
	}
	if !aiChatCooldown(room) {
		return
	}
	if !isPrivate && aiDailyCount("group", aid) >= asInt(cfg["group_daily_limit"]) {
		return
	}

	sid := randomHex(16)
	aiName, aiAvatar := aiDisplayName(), ""
	if u := aiUser(); u != nil {
		aiAvatar = asStr(u["avatar"])
		if asStr(u["nickname"]) != "" {
			aiName = asStr(u["nickname"])
		}
	}
	// 刷题模式：私聊 + 用户开启 + 管理员总开关 + 触发消息是文字/图片
	if isPrivate && aiBool(cfg["quiz_enabled"]) && aiUserQuizMode(userID) && trigger != nil {
		if quizReply(a, cfg, userID, aid, trigger, sid, room, aiName, aiAvatar) {
			return
		}
	}

	persona := asStr(cfg["persona_group"])
	opts := aiCallOpts{Model: aiCfgStr(cfg, "model"), ReasoningEffort: aiCfgStr(cfg, "reasoning_effort")}
	var msgs []any
	if isPrivate {
		persona = asStr(cfg["persona_private"])
		opts.Model, opts.ReasoningEffort = aiUserEffectiveModel(cfg, userID)
		opts.MaxTokens = aiEffectiveMaxTokens(cfg, opts.Model)
		msgs = aiPrivateMessages(a, cfg, userID, aid, persona, opts.Model, sid, room)
	} else {
		opts.MaxTokens = aiEffectiveMaxTokens(cfg, opts.Model)
		msgs = []any{map[string]any{"role": "system", "content": persona}}
		msgs = append(msgs, aiBuildMessages(a, room, true, int(asInt(cfg["max_context"])))...)
	}

	opts.ThinkingMode = aiThinkingMode(cfg, opts.Model, isPrivate)
	live := &aiLive{id: sid, room: room, name: aiName, avatar: aiAvatar, bot: aid, target: target, started: time.Now()}
	aiSendFrame(a, target, a.liveAI.start(live))
	defer a.liveAI.remove(live)
	send := func(phase, text, status string, truncated bool) {
		if f := a.liveAI.frame(live, phase, text, status, truncated); f != nil {
			aiSendFrame(a, target, f)
		}
	}
	var full, answerBuf, summaryBuf, lateSummary strings.Builder
	var summaryEndedMs int64
	var lateTruncated bool
	var summaryRunes int
	var truncatePending, summaryClosed, summaryStarted bool
	lastAnswer, lastSummary := time.Now(), time.Time{}
	flushSummary := func() {
		if summaryBuf.Len() > 0 || truncatePending {
			send("thinking", summaryBuf.String(), "", truncatePending)
			summaryBuf.Reset()
			truncatePending = false
			lastSummary = time.Now()
		}
	}
	flushAnswer := func() {
		if answerBuf.Len() > 0 {
			send("delta", answerBuf.String(), "", false)
			answerBuf.Reset()
			lastAnswer = time.Now()
		}
	}
	endSummary := func(status string) {
		if !summaryClosed {
			summaryClosed = true
			summaryEndedMs = time.Since(live.started).Milliseconds()
			flushSummary()
			if summaryStarted {
				send("thinking_end", "", status, false)
			}
		}
	}
	errText := ""
	emit := func(kind, text string) {
		switch kind {
		case "thinking":
			if (summaryRunes >= aiSummaryLimit && live.truncated) || lateTruncated {
				return
			}
			if text == "" || (!summaryStarted && strings.TrimSpace(text) == "") {
				return
			}
			idx := 0
			for idx < len(text) && summaryRunes < aiSummaryLimit {
				_, n := utf8.DecodeRuneInString(text[idx:])
				idx += n
				summaryRunes++
			}
			summaryStarted = true
			// A few compatible gateways send a final summary after answer deltas.
			// Do not reopen the thinking UI or restart its timer; include these
			// public fragments, under the same cap, in the authoritative final row.
			if summaryClosed {
				lateSummary.WriteString(text[:idx])
				lateTruncated = idx < len(text)
				return
			}
			summaryBuf.WriteString(text[:idx])
			truncatePending = truncatePending || idx < len(text)
			if time.Since(lastSummary) >= 100*time.Millisecond || truncatePending {
				flushSummary()
			}
		case "delta":
			if text == "" {
				return
			}
			endSummary("completed")
			full.WriteString(text)
			answerBuf.WriteString(text)
			if time.Since(lastAnswer) >= 60*time.Millisecond {
				flushAnswer()
			}
		case "error":
			errText = text
			endSummary("interrupted")
			flushAnswer()
			if full.Len() == 0 {
				send("error", text, "interrupted", false)
			}
		}
	}
	usagePrompt := aiStreamCall(a, msgs, opts, emit)
	if errText != "" || full.Len() == 0 {
		endSummary("interrupted")
	} else {
		endSummary("completed")
	}
	flushAnswer()

	if isPrivate && usagePrompt > 0 {
		execUpdate("UPDATE ai_context_state SET last_prompt_tokens = ?, updated_at = ? WHERE user_id = ? AND ai_id = ?",
			usagePrompt, nowMs(), userID, aid)
	}

	final := strings.TrimSpace(full.String())
	if errText != "" {
		if final != "" {
			final += "\n\n" + errText
		} else {
			final = errText
		}
	}
	if final == "" {
		final = "（小火人没返回内容）"
	}
	var toPtr *int64
	if isPrivate {
		toPtr = &userID
	}
	a.liveAI.mu.Lock()
	summary := live.summaryInfo()
	a.liveAI.mu.Unlock()
	if lateSummary.Len() > 0 || lateTruncated {
		if summary == nil {
			summary = &aiPublicThinking{Status: "completed", DurationMs: summaryEndedMs}
		}
		summary.Text += lateSummary.String()
		summary.Truncated = summary.Truncated || lateTruncated
	}
	if summary != nil && errText != "" {
		summary.Status = "interrupted"
	}
	rep := chatInsertMeta(a, aid, "text", final, nil, toPtr, "", 0, "", sid, summary)
	a.liveAI.remove(live)
	if rep == nil {
		send("discard", "最终消息未保存，请重试", "interrupted", false)
		return
	}
	chatBroadcastChat(a, rep)
}

func aiSendFrame(a *App, targetUser int64, frame map[string]any) {
	if targetUser > 0 {
		a.hub.sendUser(targetUser, frame)
		return
	}
	a.hub.broadcastAll(frame, "")
}

// ---------- 主动发言 ----------

var aiActiveOnce sync.Once

func startActiveSpeak(a *App) {
	aiActiveOnce.Do(func() {
		go func() {
			ticker := time.NewTicker(30 * time.Second)
			defer ticker.Stop()
			for range ticker.C {
				aiActiveSpeakOnce(a)
			}
		}()
	})
}

func aiActiveSpeakOnce(a *App) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("小火人主动发言异常: %v", r)
		}
	}()
	cfg := aiGetConfig()
	if !aiBool(cfg["enabled"]) || !aiBool(cfg["active_speak"]) {
		return
	}
	aid := aiUserID()
	if aid == 0 {
		return
	}
	// 硬性条件：至少有一个真人（非小火人）在线
	snap := a.hub.onlineSnapshot()
	users, _ := snap["users"].([]map[string]any)
	real := 0
	for _, u := range users {
		if asInt(u["id"]) != aid {
			real++
		}
	}
	if real == 0 {
		return
	}
	if aiInQuietHours(cfg, time.Now()) {
		return
	}
	last := queryMap("SELECT created_at FROM messages WHERE room = 'group' ORDER BY created_at DESC LIMIT 1")
	if last == nil {
		return
	}
	gap := asInt(cfg["active_gap_sec"])
	if gap < 0 {
		gap = 0
	}
	idle := float64(nowMs()-asInt(last["created_at"])) / 1000
	// 群要「刚热闹过又冷下来」：静默 >= gap，且不超过 gap+30 分钟
	if idle < float64(gap) || idle > float64(gap)+1800 {
		return
	}
	if aiDailyCount("group", aid) >= asInt(cfg["active_daily_limit"]) {
		return
	}
	if !aiChatCooldown("group") {
		return
	}
	msgs := []any{
		map[string]any{"role": "system", "content": asStr(cfg["persona_group"])},
		map[string]any{"role": "system", "content": "现在群里安静下来了，主动抛一个轻松的话题或问一句，简短（不超过 2 句），别 @ 所有人。"},
	}
	msgs = append(msgs, aiBuildMessages(a, "group", true, int(asInt(cfg["max_context"])))...)
	opts := aiCallOpts{Model: aiCfgStr(cfg, "model"), ReasoningEffort: aiCfgStr(cfg, "reasoning_effort")}
	opts.MaxTokens = aiEffectiveMaxTokens(cfg, opts.Model)
	text := aiCollect(a, msgs, opts)
	if strings.TrimSpace(text) == "" {
		return
	}
	rep := chatInsertChat(a, aid, "text", text, nil, nil, "", 0)
	if rep == nil {
		return
	}
	chatBroadcastChat(a, rep)
}

func aiCollect(a *App, msgs []any, opts aiCallOpts) string {
	var b strings.Builder
	aiStreamCall(a, msgs, opts, func(kind, text string) {
		if kind == "delta" {
			b.WriteString(text)
		}
	})
	return strings.TrimSpace(b.String())
}

func aiParseHM(s string) (int, bool) {
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) != 2 {
		return 0, false
	}
	h, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, false
	}
	return h*60 + m, true
}

// aiInQuietHours 判断当前是否处于免打扰时段；起止相同或留空视为未启用，支持跨零点。
func aiInQuietHours(cfg map[string]any, now time.Time) bool {
	start, ok1 := aiParseHM(aiCfgStr(cfg, "quiet_start"))
	end, ok2 := aiParseHM(aiCfgStr(cfg, "quiet_end"))
	if !ok1 || !ok2 || start == end {
		return false
	}
	cur := now.Hour()*60 + now.Minute()
	if start < end {
		return cur >= start && cur < end
	}
	return cur >= start || cur < end
}

// ---------- 上下文 ----------

func aiRecentRows(room string, limit int) []map[string]any {
	if limit <= 0 {
		limit = 20
	}
	if limit > aiMaxHistoryMessages {
		limit = aiMaxHistoryMessages
	}
	rows := queryMaps(`SELECT m.*, COALESCE(NULLIF(w.nickname,''), w.username, '') AS from_name
		FROM messages m LEFT JOIN users w ON w.id = m.from_id
		WHERE m.room = ? AND m.recalled = 0 AND m.type <> 'eat_invite' ORDER BY m.id DESC LIMIT ?`, room, limit)
	for i, j := 0, len(rows)-1; i < j; i, j = i+1, j-1 {
		rows[i], rows[j] = rows[j], rows[i]
	}
	return rows
}

func aiImageDataURL(a *App, filePath string) string {
	p := asStr(filePath)
	if !strings.HasPrefix(p, "/uploads/") {
		return ""
	}
	fp := filepath.Join(a.cfg.UploadDir, strings.TrimPrefix(p, "/uploads/"))
	st, err := os.Stat(fp)
	if err != nil || st.Size() > aiMaxImageBytes {
		return ""
	}
	raw, err := os.ReadFile(fp)
	if err != nil {
		return ""
	}
	mimeType := mime.TypeByExtension(filepath.Ext(fp))
	if !strings.HasPrefix(mimeType, "image/") {
		mimeType = "image/jpeg"
	}
	return "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(raw)
}

func aiBuildMessages(a *App, room string, isGroup bool, limit int) []any {
	rows := aiRecentRows(room, limit)
	aid := aiUserID()
	return aiRowsToMessages(a, rows, isGroup, aid)
}

// aiRowsToMessages 把消息行转换为模型消息（复刻媒体筛选与群聊发言人前缀）。
func aiRowsToMessages(a *App, rows []map[string]any, isGroup bool, aid int64) []any {
	mediaFrom := len(rows) - aiMediaContextMessages
	if mediaFrom < 0 {
		mediaFrom = 0
	}
	mediaSet := map[int64]bool{}
	for _, r := range rows[mediaFrom:] {
		mediaSet[asInt(r["id"])] = true
	}
	imgSet := map[int64]bool{}
	for i := len(rows) - 1; i >= 0 && len(imgSet) < aiMaxImagesInContext; i-- {
		r := rows[i]
		if asStr(r["type"]) == "image" && mediaSet[asInt(r["id"])] {
			imgSet[asInt(r["id"])] = true
		}
	}

	out := make([]any, 0, len(rows))
	imgChars := 0
	for _, r := range rows {
		id := asInt(r["id"])
		typ := asStr(r["type"])
		if (typ == "image" || typ == "file" || typ == "video") && !mediaSet[id] {
			continue
		}
		isAI := asInt(r["from_id"]) == aid
		prefix := ""
		if isGroup && !isAI {
			prefix = asStr(r["from_name"]) + ": "
		}
		role := "user"
		if isAI {
			role = "assistant"
		}
		if typ == "image" && imgSet[id] {
			if du := aiImageDataURL(a, asStr(r["file_path"])); du != "" && imgChars+len(du) <= aiMaxImageTotalChars {
				imgChars += len(du)
				out = append(out, map[string]any{
					"role": role,
					"content": []any{
						map[string]any{"type": "text", "text": prefix + "[图片]"},
						map[string]any{"type": "image_url", "image_url": map[string]any{"url": du}},
					},
				})
				continue
			}
		}
		var text string
		switch typ {
		case "text":
			text = asStr(r["content"])
		case "sticker":
			text = "[表情]"
		default:
			text = strings.TrimSpace("[" + typ + "] " + asStr(r["file_name"]) + " " + asStr(r["file_path"]))
		}
		out = append(out, map[string]any{"role": role, "content": prefix + text})
	}
	return out
}

// ---------- 模型调用（SSE） ----------

func aiChoices(obj map[string]any) []map[string]any {
	raw, _ := obj["choices"].([]any)
	out := make([]map[string]any, 0, len(raw))
	for _, c := range raw {
		if m, ok := c.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

type aiCallOpts struct {
	Model           string
	ReasoningEffort string
	ThinkingMode    string // zero or off: no public summary channel
	MaxTokens       int64
}

// aiStreamCall 调模型流式接口；opts 指定模型 / 推理强度 / 最大输出，返回供应商 usage 里的 prompt_tokens（没有则 0）。
func aiStreamCall(a *App, msgs []any, opts aiCallOpts, emit func(kind, text string)) int64 {
	cfg := aiGetConfig()
	key := strings.TrimSpace(aiCfgStr(cfg, "api_key"))
	if key == "" {
		emit("error", "（小火人还没配置 API Key，请管理员在后台「AI 设置」里填写～）")
		return 0
	}
	base := strings.TrimRight(strings.TrimSpace(aiCfgStr(cfg, "base_url")), "/")
	if base == "" {
		emit("error", "（小火人没配置接口地址）")
		return 0
	}
	model := strings.TrimSpace(opts.Model)
	if model == "" {
		model = aiCfgStr(cfg, "model")
	}
	maxTok := opts.MaxTokens
	if maxTok <= 0 {
		maxTok = aiEffectiveMaxTokens(cfg, model)
	}
	body := map[string]any{
		"model":      model,
		"messages":   msgs,
		"stream":     true,
		"max_tokens": maxTok,
	}
	if eff := strings.TrimSpace(opts.ReasoningEffort); eff != "" {
		body["reasoning_effort"] = eff
	}
	if opts.ThinkingMode == "openrouter_summary" {
		v := map[string]any{"summary": "auto"}
		if effort, ok := body["reasoning_effort"]; ok {
			v["effort"] = effort
			delete(body, "reasoning_effort")
		}
		body["reasoning"] = v
	}
	if t := aiFloatOr(cfg["temperature"], 0); t > 0 {
		body["temperature"] = t
	}
	raw, _ := json.Marshal(body)

	req, err := http.NewRequest("POST", base+"/chat/completions", bytes.NewReader(raw))
	if err != nil {
		emit("error", "（小火人开小差了："+err.Error()+"）")
		return 0
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 10 * time.Minute}).Do(req)
	if err != nil {
		emit("error", "（小火人开小差了："+err.Error()+"）")
		return 0
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		log.Printf("AI 流式调用失败 HTTP %d", resp.StatusCode)
		emit("error", fmt.Sprintf("（小火人调用失败：HTTP %d）", resp.StatusCode))
		return 0
	}

	var promptTokens int64
	readUsage := func(obj map[string]any) {
		if u, ok := obj["usage"].(map[string]any); ok {
			if n := asInt(u["prompt_tokens"]); n > 0 {
				promptTokens = n
			}
		}
	}

	var textFilter, summaryFilter aiPublicTextFilter
	output := func(msg map[string]any, fallback string) {
		if opts.ThinkingMode == "openrouter_summary" || opts.ThinkingMode == "public_summary" {
			if v := summaryFilter.write(aiPublicSummary(msg), false); v != "" {
				emit("thinking", v)
			}
		}
		text := aiAnswerText(msg)
		if text == "" {
			text = fallback
		}
		if v := textFilter.write(text, false); v != "" {
			emit("delta", v)
		}
	}
	finishOutput := func() {
		if v := summaryFilter.write("", true); v != "" {
			emit("thinking", v)
		}
		if v := textFilter.write("", true); v != "" {
			emit("delta", v)
		}
	}
	ctype := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ctype, "json") && !strings.Contains(ctype, "event-stream") {
		var data map[string]any
		if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&data); err != nil || data["error"] != nil {
			emit("error", "（小火人接口返回异常，请重试）")
			return 0
		}
		readUsage(data)
		if choices := aiChoices(data); len(choices) > 0 {
			msg, _ := choices[0]["message"].(map[string]any)
			output(msg, "")
		}
		finishOutput()
		return promptTokens
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64*1024), 4<<20)
	finished := false
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		d := strings.TrimSpace(line[5:])
		if d == "" {
			continue
		}
		if d == "[DONE]" {
			finished = true
			break
		}
		var obj map[string]any
		if json.Unmarshal([]byte(d), &obj) != nil {
			continue
		}
		if obj["error"] != nil {
			emit("error", "（小火人回复中断，请重试）")
			return promptTokens
		}
		readUsage(obj)
		if choices := aiChoices(obj); len(choices) > 0 {
			ch := choices[0]
			msg, _ := ch["delta"].(map[string]any)
			fallback, _ := ch["text"].(string)
			output(msg, fallback)
			if reason, _ := ch["finish_reason"].(string); reason != "" {
				finished = true
			}
		}
	}
	finishOutput()
	if sc.Err() != nil || !finished {
		emit("error", "（小火人回复中断，请重试）")
	}

	return promptTokens
}
