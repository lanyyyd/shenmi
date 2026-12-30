package main

// 小火人私聊上下文：token 估算、摘要压缩、清除上下文、用户级设置（全局提示词 / 模型 / 推理强度）。
// 聊天记录本身（messages 表）不删；压缩/清除只影响发给模型的上下文。

import (
	"encoding/json"
	"fmt"
	"log"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	aiPrivateMaxRows           = 20000
	aiCompressChunkTokens      = 100000
	aiCompressMinThreshold     = 1000
	aiContextReserveTokens     = 4096
	aiImageTokenEstimate       = 1000
	aiMsgOverheadTokens        = 4
	aiSummaryPreviewRunes      = 200
	aiGlobalPromptMaxRunes     = 2000
	aiDefaultCompressThreshold = 700000
	aiDefaultKeepTokens        = 20000
	aiDefaultSummaryMaxTokens  = 2000
)

const aiCompressSystemPrompt = `你是一个对话摘要助手。请把「小火人」与用户的聊天记录压缩成简洁、信息完整的摘要。
要求：
1. 保留用户的身份信息、偏好、长期信息、约定与承诺、重要事实与结论、未完成的事项；
2. 省略寒暄、重复内容和无信息量的闲聊；
3. 不要编造，不要添加对话中没有的信息；
4. 用中文条目式输出，控制在约 {max_tokens} token 以内，只输出摘要正文。`

// 测试可替换摘要函数（默认调用真实模型）。
var aiSummarizeFn = aiSummarizeCall

var aiCtxLocks sync.Map // userID(int64) -> *sync.Mutex

func aiCtxLock(userID int64) *sync.Mutex {
	v, _ := aiCtxLocks.LoadOrStore(userID, &sync.Mutex{})
	return v.(*sync.Mutex)
}

// ---------- 用户级设置 ----------

func aiUserSettingsGet(userID int64) map[string]any {
	row := queryMap("SELECT * FROM ai_user_settings WHERE user_id = ?", userID)
	if row == nil {
		return map[string]any{
			"user_id": userID, "global_prompt": "", "model": "", "reasoning_effort": "", "quiz_mode": int64(0), "updated_at": int64(0),
		}
	}
	return row
}

func aiUserQuizMode(userID int64) bool {
	row := queryMap("SELECT quiz_mode FROM ai_user_settings WHERE user_id = ?", userID)
	return row != nil && asBool(row["quiz_mode"])
}

func aiUserQuizModeSet(userID int64, on bool) {
	v := 0
	if on {
		v = 1
	}
	execSQL(`INSERT INTO ai_user_settings (user_id, quiz_mode, updated_at) VALUES (?,?,?)
		ON CONFLICT(user_id) DO UPDATE SET quiz_mode = excluded.quiz_mode, updated_at = excluded.updated_at`,
		userID, v, nowMs())
}

func aiUserSettingsSave(userID int64, globalPrompt, model, effort string) {
	execSQL(`INSERT INTO ai_user_settings (user_id, global_prompt, model, reasoning_effort, updated_at)
		VALUES (?,?,?,?,?)
		ON CONFLICT(user_id) DO UPDATE SET
			global_prompt = excluded.global_prompt,
			model = excluded.model,
			reasoning_effort = excluded.reasoning_effort,
			updated_at = excluded.updated_at`,
		userID, globalPrompt, model, effort, nowMs())
}

func aiUserGlobalPrompt(userID int64) string {
	row := queryMap("SELECT global_prompt FROM ai_user_settings WHERE user_id = ?", userID)
	if row == nil {
		return ""
	}
	return asStr(row["global_prompt"])
}

func aiUserModelPrefs(userID int64) (string, string) {
	row := queryMap("SELECT model, reasoning_effort FROM ai_user_settings WHERE user_id = ?", userID)
	if row == nil {
		return "", ""
	}
	return strings.TrimSpace(asStr(row["model"])), strings.TrimSpace(asStr(row["reasoning_effort"]))
}

// aiUserEffectiveModel 返回用户实际生效的模型与推理强度（用户没选就跟随管理员默认）。
func aiUserEffectiveModel(cfg map[string]any, userID int64) (string, string) {
	m, e := aiUserModelPrefs(userID)
	if m != "" {
		valid := false
		for _, x := range aiModelsPublic(cfg) {
			if asStr(x["id"]) == m {
				valid = true
				break
			}
		}
		if !valid {
			m = ""
		}
	}
	if m == "" {
		m = aiCfgStr(cfg, "model")
	}
	if e == "" {
		e = aiCfgStr(cfg, "reasoning_effort")
	}
	return m, e
}

// ---------- 上下文状态 ----------

func aiContextStateGet(userID, aiID int64) map[string]any {
	row := queryMap("SELECT * FROM ai_context_state WHERE user_id = ? AND ai_id = ?", userID, aiID)
	if row == nil {
		return map[string]any{
			"user_id": userID, "ai_id": aiID, "summary": "",
			"summary_until_msg_id": int64(0), "cleared_after_msg_id": int64(0),
			"last_prompt_tokens": int64(0), "compressed_at": int64(0), "updated_at": int64(0),
		}
	}
	return row
}

func aiContextStateSave(st map[string]any) {
	execSQL(`INSERT INTO ai_context_state
		(user_id, ai_id, summary, summary_until_msg_id, cleared_after_msg_id, last_prompt_tokens, compressed_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?)
		ON CONFLICT(user_id, ai_id) DO UPDATE SET
			summary = excluded.summary,
			summary_until_msg_id = excluded.summary_until_msg_id,
			cleared_after_msg_id = excluded.cleared_after_msg_id,
			last_prompt_tokens = excluded.last_prompt_tokens,
			compressed_at = excluded.compressed_at,
			updated_at = excluded.updated_at`,
		asInt(st["user_id"]), asInt(st["ai_id"]), asStr(st["summary"]),
		asInt(st["summary_until_msg_id"]), asInt(st["cleared_after_msg_id"]),
		asInt(st["last_prompt_tokens"]), asInt(st["compressed_at"]), asInt(st["updated_at"]))
}

func aiCtxBoundary(st map[string]any) int64 {
	a, b := asInt(st["cleared_after_msg_id"]), asInt(st["summary_until_msg_id"])
	if b > a {
		return b
	}
	return a
}

// ---------- token 估算 ----------

// aiEstimateTextTokens：汉字约 0.6 token/字，其他字符约 0.3 token/字符（粗略估算）。
func aiEstimateTextTokens(s string) int64 {
	if s == "" {
		return 0
	}
	var cjk, other int64
	for _, r := range s {
		switch {
		case unicode.Is(unicode.Han, r):
			cjk++
		case r >= 0x3000 && r <= 0x30FF, r >= 0xFF00 && r <= 0xFFEF, r >= 0xAC00 && r <= 0xD7AF:
			cjk++
		default:
			other++
		}
	}
	return int64(math.Ceil(float64(cjk)*0.6 + float64(other)*0.3))
}

func aiRowTextForEstimate(r map[string]any) string {
	typ := asStr(r["type"])
	switch typ {
	case "text":
		return asStr(r["content"])
	case "sticker":
		return "[表情]"
	default:
		return strings.TrimSpace("[" + typ + "] " + asStr(r["file_name"]) + " " + asStr(r["file_path"]))
	}
}

// aiMediaSelection 复刻 aiRowsToMessages 的媒体筛选：最近 10 条媒体消息内最多 4 张图片。
func aiMediaSelection(rows []map[string]any) (map[int64]bool, map[int64]bool) {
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
	return mediaSet, imgSet
}

func aiEstimateRowsTokens(rows []map[string]any, isGroup bool, aid int64) int64 {
	mediaSet, imgSet := aiMediaSelection(rows)
	var total int64
	for _, r := range rows {
		id := asInt(r["id"])
		typ := asStr(r["type"])
		if (typ == "image" || typ == "file" || typ == "video") && !mediaSet[id] {
			continue
		}
		if typ == "image" && imgSet[id] {
			total += aiImageTokenEstimate + aiMsgOverheadTokens
			continue
		}
		text := aiRowTextForEstimate(r)
		if isGroup && asInt(r["from_id"]) != aid {
			text = asStr(r["from_name"]) + ": " + text
		}
		total += aiEstimateTextTokens(text) + aiMsgOverheadTokens
	}
	return total
}

func aiEstimateRowTokens(r map[string]any) int64 {
	if asStr(r["type"]) == "image" {
		return aiImageTokenEstimate + aiMsgOverheadTokens
	}
	return aiEstimateTextTokens(aiRowTextForEstimate(r)) + aiMsgOverheadTokens
}

// ---------- 私聊消息读取 ----------

// aiPrivateRows 取边界之后（id > afterID）的全部未撤回消息，按 id 升序；最多取最新 20000 条。
func aiPrivateRows(room string, afterID int64) []map[string]any {
	rows := queryMaps(`SELECT m.*, COALESCE(NULLIF(w.nickname,''), w.username, '') AS from_name
		FROM messages m LEFT JOIN users w ON w.id = m.from_id
		WHERE m.room = ? AND m.recalled = 0 AND m.type <> 'eat_invite' AND m.id > ? ORDER BY m.id DESC LIMIT ?`,
		room, afterID, aiPrivateMaxRows)
	for i, j := 0, len(rows)-1; i < j; i, j = i+1, j-1 {
		rows[i], rows[j] = rows[j], rows[i]
	}
	return rows
}

func aiPrivateLatestMsgID(room string) int64 {
	row := queryMap("SELECT COALESCE(MAX(id),0) AS mid FROM messages WHERE room = ?", room)
	if row == nil {
		return 0
	}
	return asInt(row["mid"])
}

// ---------- 阈值 / 最大输出 ----------

// aiCompressThreshold 生效的自动压缩阈值：min(配置阈值, 模型窗口 - 模型最大输出 - 4096)，下限 1000。
func aiCompressThreshold(cfg map[string]any, modelID string) int64 {
	th := asInt(cfg["compress_threshold"])
	if th <= 0 {
		th = aiDefaultCompressThreshold
	}
	info := aiModelInfo(cfg, modelID)
	cw := asInt(info["contextWindow"])
	if cw <= 0 {
		cw = aiDefaultContextWindow
	}
	mo := asInt(info["maxOutput"])
	if mo <= 0 {
		mo = aiDefaultMaxOutput
	}
	limit := cw - mo - aiContextReserveTokens
	if limit < aiCompressMinThreshold {
		limit = aiCompressMinThreshold
	}
	if th > limit {
		th = limit
	}
	return th
}

// ---------- 摘要调用 ----------

func aiRowSpeaker(r map[string]any, aid int64) string {
	if asInt(r["from_id"]) == aid {
		return "小火人"
	}
	if name := strings.TrimSpace(asStr(r["from_name"])); name != "" {
		return name
	}
	return "用户"
}

func aiRowDialogueLine(r map[string]any, aid int64) string {
	typ := asStr(r["type"])
	var text string
	switch typ {
	case "text":
		text = asStr(r["content"])
	case "sticker":
		text = "[表情]"
	case "image":
		text = "[图片]"
	case "video":
		text = "[视频] " + asStr(r["file_name"])
	case "file":
		text = "[文件] " + asStr(r["file_name"])
	default:
		text = strings.TrimSpace("[" + typ + "] " + asStr(r["file_name"]))
	}
	if strings.TrimSpace(text) == "" {
		text = "（空消息）"
	}
	return aiRowSpeaker(r, aid) + ": " + text
}

type aiCompressChunk struct {
	text   string
	lastID int64
	count  int
}

func aiBuildCompressChunks(rows []map[string]any, aid int64) []aiCompressChunk {
	chunks := []aiCompressChunk{}
	var b strings.Builder
	var cur int64
	var lastID int64
	var cnt int
	flush := func() {
		if b.Len() > 0 {
			chunks = append(chunks, aiCompressChunk{text: b.String(), lastID: lastID, count: cnt})
			b.Reset()
			cur, lastID, cnt = 0, 0, 0
		}
	}
	for _, r := range rows {
		line := aiRowDialogueLine(r, aid)
		t := aiEstimateTextTokens(line) + aiMsgOverheadTokens
		if b.Len() > 0 && cur+t > aiCompressChunkTokens {
			flush()
		}
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString(line)
		cur += t
		lastID = asInt(r["id"])
		cnt++
	}
	flush()
	return chunks
}

// aiSummarizeCall 调摘要模型，把「已有摘要 + 本块对话」合并成一份新摘要。
func aiSummarizeCall(a *App, cfg map[string]any, prevSummary, chunk string, maxTokens int64) (string, error) {
	base := strings.TrimRight(strings.TrimSpace(aiCfgStr(cfg, "base_url")), "/")
	key := strings.TrimSpace(aiCfgStr(cfg, "api_key"))
	if base == "" || key == "" {
		return "", fmt.Errorf("未配置接口地址或 API Key")
	}
	model := strings.TrimSpace(aiCfgStr(cfg, "compress_model"))
	if model == "" {
		model = aiCfgStr(cfg, "model")
	}
	if model == "" {
		return "", fmt.Errorf("未配置摘要模型")
	}
	if maxTokens <= 0 {
		maxTokens = aiDefaultSummaryMaxTokens
	}
	if mo := asInt(aiModelInfo(cfg, model)["maxOutput"]); mo > 0 && maxTokens > mo {
		maxTokens = mo
	}
	sys := strings.ReplaceAll(aiCompressSystemPrompt, "{max_tokens}", fmt.Sprintf("%d", maxTokens))
	prev := strings.TrimSpace(prevSummary)
	if prev == "" {
		prev = "（无）"
	}
	user := "【已有摘要】\n" + prev + "\n\n【新增对话】\n" + chunk +
		"\n\n请把已有摘要与新增对话合并为一份新的完整摘要，只输出摘要正文。"
	body := map[string]any{
		"model": model,
		"messages": []map[string]any{
			{"role": "system", "content": sys},
			{"role": "user", "content": user},
		},
		"stream":      false,
		"temperature": 0.3,
		"max_tokens":  maxTokens,
	}
	raw, err := aiPostJSONTimeout(base+"/chat/completions", key, body, 5*time.Minute)
	if err != nil {
		return "", err
	}
	var resp map[string]any
	if json.Unmarshal(raw, &resp) != nil {
		return "", fmt.Errorf("摘要返回解析失败")
	}
	choices := aiChoices(resp)
	if len(choices) == 0 {
		return "", fmt.Errorf("摘要没有返回内容")
	}
	msg, _ := choices[0]["message"].(map[string]any)
	text := strings.TrimSpace(asStr(msg["content"]))
	if text == "" {
		return "", fmt.Errorf("摘要为空")
	}
	return text, nil
}

// aiSplitKeepRows 从最新往回保留累计 ≤ keepTokens 的消息（至少保留 2 条），其余交给摘要。
func aiSplitKeepRows(rows []map[string]any, keepTokens int64) (summarize, keep []map[string]any) {
	if keepTokens < 0 {
		keepTokens = 0
	}
	idx := len(rows)
	var kept int64
	for idx > 0 {
		t := aiEstimateRowTokens(rows[idx-1])
		keptCount := len(rows) - idx
		if keptCount >= 2 && kept+t > keepTokens {
			break
		}
		kept += t
		idx--
	}
	return rows[:idx], rows[idx:]
}

// aiCompressRows 把 rows 中较早的消息分块摘要，返回合并后的摘要、摘要覆盖到的最后消息 id 和保留的最近消息。
func aiCompressRows(a *App, cfg map[string]any, prevSummary string, rows []map[string]any, aid int64, keepTokens, maxSummaryTokens int64) (summary string, until int64, kept []map[string]any, summarized int, err error) {
	summarize, kept := aiSplitKeepRows(rows, keepTokens)
	if len(summarize) == 0 {
		return prevSummary, 0, rows, 0, nil
	}
	chunks := aiBuildCompressChunks(summarize, aid)
	summary = strings.TrimSpace(prevSummary)
	for _, ch := range chunks {
		out, e := aiSummarizeFn(a, cfg, summary, ch.text, maxSummaryTokens)
		if e != nil {
			return prevSummary, 0, rows, 0, e
		}
		summary = strings.TrimSpace(out)
		until = ch.lastID
		summarized += ch.count
	}
	return summary, until, kept, summarized, nil
}

type aiCompressOutcome struct {
	BeforeTokens    int64
	AfterTokens     int64
	Summarized      int
	SummarizedUntil int64
	Summary         string
	Nothing         bool
	CompressedAt    int64
}

func aiPrivateSystemTokens(cfg map[string]any, userID int64, summary string) int64 {
	return aiEstimateTextTokens(asStr(cfg["persona_private"])) +
		aiEstimateTextTokens(aiUserGlobalPrompt(userID)) +
		aiEstimateTextTokens(summary) + 12
}

// aiCompressForUser 对某用户与小火的私聊做一次压缩（自动/手动共用）；按用户加锁。
func aiCompressForUser(a *App, cfg map[string]any, userID, aid int64, modelID string, manual bool) (aiCompressOutcome, error) {
	room := chatPMRoom(userID, aid)
	lock := aiCtxLock(userID)
	lock.Lock()
	defer lock.Unlock()

	st := aiContextStateGet(userID, aid)
	boundary := aiCtxBoundary(st)
	rows := aiPrivateRows(room, boundary)
	prevSummary := asStr(st["summary"])
	before := aiPrivateSystemTokens(cfg, userID, prevSummary) + aiEstimateRowsTokens(rows, false, aid)

	keepTokens := asInt(cfg["compress_keep_tokens"])
	if keepTokens <= 0 {
		keepTokens = aiDefaultKeepTokens
	}
	maxSum := asInt(cfg["compress_summary_max_tokens"])
	if maxSum <= 0 {
		maxSum = aiDefaultSummaryMaxTokens
	}

	summary, until, kept, n, err := aiCompressRows(a, cfg, prevSummary, rows, aid, keepTokens, maxSum)
	if err != nil {
		return aiCompressOutcome{BeforeTokens: before}, err
	}
	if n == 0 || until <= 0 {
		return aiCompressOutcome{BeforeTokens: before, AfterTokens: before, Nothing: true, Summary: prevSummary}, nil
	}
	now := nowMs()
	st["summary"] = summary
	st["summary_until_msg_id"] = until
	st["compressed_at"] = now
	after := aiPrivateSystemTokens(cfg, userID, summary) + aiEstimateRowsTokens(kept, false, aid)
	st["last_prompt_tokens"] = after
	st["updated_at"] = now
	aiContextStateSave(st)
	return aiCompressOutcome{
		BeforeTokens: before, AfterTokens: after, Summarized: n,
		SummarizedUntil: until, Summary: summary, CompressedAt: now,
	}, nil
}

// aiClearContextForUser 清除上下文：边界设为当前最新消息 id，清空摘要；不删聊天记录。
func aiClearContextForUser(userID, aid int64) int64 {
	lock := aiCtxLock(userID)
	lock.Lock()
	defer lock.Unlock()

	room := chatPMRoom(userID, aid)
	latest := aiPrivateLatestMsgID(room)
	st := aiContextStateGet(userID, aid)
	st["cleared_after_msg_id"] = latest
	st["summary"] = ""
	st["summary_until_msg_id"] = int64(0)
	st["last_prompt_tokens"] = int64(0)
	st["compressed_at"] = int64(0)
	st["updated_at"] = nowMs()
	aiContextStateSave(st)
	return latest
}

func aiTrimRowsToTokens(rows []map[string]any, budget int64) []map[string]any {
	if budget <= 0 {
		return nil
	}
	idx := len(rows)
	var kept int64
	for idx > 0 {
		t := aiEstimateRowTokens(rows[idx-1])
		if kept+t > budget && len(rows)-idx >= 1 {
			break
		}
		kept += t
		idx--
	}
	return rows[idx:]
}

// aiPrivateMessages 组装私聊上下文：人设 + 用户全局提示词 + 摘要 + 边界后的消息。
// 达到阈值且开启自动压缩时先压缩再组装；压缩失败或仍超阈值则丢弃最旧消息兜底。
func aiPrivateMessages(a *App, cfg map[string]any, userID, aid int64, persona, modelID, sid, room string) []any {
	globalPrompt := aiUserGlobalPrompt(userID)
	threshold := aiCompressThreshold(cfg, modelID)

	load := func() (rows []map[string]any, summary string, tokens int64) {
		st := aiContextStateGet(userID, aid)
		rows = aiPrivateRows(room, aiCtxBoundary(st))
		summary = asStr(st["summary"])
		tokens = aiPrivateSystemTokens(cfg, userID, summary) + aiEstimateRowsTokens(rows, false, aid)
		return
	}
	rows, summary, tokens := load()

	if aiBool(cfg["auto_compress"]) && tokens >= threshold {
		if sid != "" {
			a.hub.sendUser(userID, map[string]any{
				"type": "ai_stream", "phase": "compress", "stage": "start", "streamId": sid, "room": room,
			})
		}
		out, err := aiCompressForUser(a, cfg, userID, aid, modelID, false)
		if err != nil {
			log.Printf("小火人自动压缩失败 user=%d: %v", userID, err)
		} else if !out.Nothing {
			log.Printf("小火人自动压缩完成 user=%d: %d -> %d tokens（摘要 %d 条消息）", userID, out.BeforeTokens, out.AfterTokens, out.Summarized)
		}
		if sid != "" {
			a.hub.sendUser(userID, map[string]any{
				"type": "ai_stream", "phase": "compress", "stage": "end", "streamId": sid, "room": room,
			})
		}
		rows, summary, tokens = load()
	}

	if tokens >= threshold {
		budget := threshold - aiPrivateSystemTokens(cfg, userID, summary)
		if budget < 0 {
			budget = 0
		}
		rows = aiTrimRowsToTokens(rows, budget)
	}

	msgs := make([]any, 0, len(rows)+3)
	msgs = append(msgs, map[string]any{"role": "system", "content": persona})
	if strings.TrimSpace(globalPrompt) != "" {
		msgs = append(msgs, map[string]any{
			"role":    "system",
			"content": "【用户自定义全局提示词】以下为当前用户设置的偏好，请在不违背基本人设的前提下遵守：\n" + globalPrompt,
		})
	}
	if strings.TrimSpace(summary) != "" {
		msgs = append(msgs, map[string]any{
			"role":    "system",
			"content": "以下是此前对话的摘要（较早的消息已压缩，细节可能不完整）：\n" + summary,
		})
	}
	msgs = append(msgs, aiRowsToMessages(a, rows, false, aid)...)
	return msgs
}

// ---------- 设置 / 状态 ----------

func aiPrivateContextStatus(cfg map[string]any, userID, aid int64, modelID string) map[string]any {
	empty := map[string]any{
		"tokens": int64(0), "limit": aiCompressThreshold(cfg, modelID),
		"modelWindow": aiDefaultContextWindow, "modelMaxOutput": aiDefaultMaxOutput,
		"msgCount": 0, "hasSummary": false, "summaryPreview": "", "summaryLength": 0,
		"compressedAt": int64(0), "clearedAfter": int64(0),
	}
	if aid == 0 {
		return empty
	}
	st := aiContextStateGet(userID, aid)
	rows := aiPrivateRows(chatPMRoom(userID, aid), aiCtxBoundary(st))
	summary := asStr(st["summary"])
	tokens := aiPrivateSystemTokens(cfg, userID, summary) + aiEstimateRowsTokens(rows, false, aid)
	info := aiModelInfo(cfg, modelID)
	cw := asInt(info["contextWindow"])
	if cw <= 0 {
		cw = aiDefaultContextWindow
	}
	mo := asInt(info["maxOutput"])
	if mo <= 0 {
		mo = aiDefaultMaxOutput
	}
	return map[string]any{
		"tokens":         tokens,
		"limit":          aiCompressThreshold(cfg, modelID),
		"modelWindow":    cw,
		"modelMaxOutput": mo,
		"msgCount":       len(rows),
		"hasSummary":     strings.TrimSpace(summary) != "",
		"summaryPreview": truncateRunes(strings.TrimSpace(summary), aiSummaryPreviewRunes),
		"summaryLength":  len([]rune(summary)),
		"compressedAt":   asInt(st["compressed_at"]),
		"clearedAfter":   asInt(st["cleared_after_msg_id"]),
	}
}

func aiPrivateSettingsPayload(userID int64) map[string]any {
	cfg := aiGetConfig()
	aid := aiUserID()
	prefs := aiUserSettingsGet(userID)
	userModel := strings.TrimSpace(asStr(prefs["model"]))
	userEffort := strings.TrimSpace(asStr(prefs["reasoning_effort"]))
	// 用户选的模型若已不在前台可选列表里，实际生效回落到管理员默认模型。
	effModel, effEffort := aiUserEffectiveModel(cfg, userID)
	return map[string]any{
		"ok":              true,
		"globalPrompt":    asStr(prefs["global_prompt"]),
		"model":           userModel,
		"reasoningEffort": userEffort,
		"effectiveModel":  effModel,
		"effectiveEffort": effEffort,
		"defaultModel":    aiCfgStr(cfg, "model"),
		"defaultEffort":   aiCfgStr(cfg, "reasoning_effort"),
		"models":          aiModelsPublic(cfg),
		"efforts":         aiReasoningEffortOptions,
		"effortStyles":    aiEffortStylesSanitize(cfg["effort_styles"]),
		"autoCompress":    aiBool(cfg["auto_compress"]),
		"threshold":       aiCompressThreshold(cfg, effModel),
		"quizMode":        aiBool(prefs["quiz_mode"]),
		"quizEnabled":     aiBool(cfg["quiz_enabled"]),
		"context":         aiPrivateContextStatus(cfg, userID, aid, effModel),
	}
}

// ---------- 路由 ----------

func registerAIPrivateRoutes(a *App) {
	a.mux.HandleFunc("GET /api/ai/private/settings", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		okJSON(w, aiPrivateSettingsPayload(asInt(u["id"])))
	})

	a.mux.HandleFunc("POST /api/ai/private/settings", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		uid := asInt(u["id"])
		var payload map[string]any
		_ = readJSON(r, &payload)
		if payload == nil {
			payload = map[string]any{}
		}
		prefs := aiUserSettingsGet(uid)
		gp := asStr(prefs["global_prompt"])
		model := strings.TrimSpace(asStr(prefs["model"]))
		effort := strings.TrimSpace(asStr(prefs["reasoning_effort"]))

		if v, exists := payload["globalPrompt"]; exists {
			gp = truncateRunes(strings.TrimSpace(asStr(v)), aiGlobalPromptMaxRunes)
		}
		if v, exists := payload["model"]; exists {
			m := strings.TrimSpace(asStr(v))
			if m != "" {
				valid := false
				for _, x := range aiModelsPublic(aiGetConfig()) {
					if asStr(x["id"]) == m {
						valid = true
						break
					}
				}
				if !valid {
					fail(w, 400, "该模型不在可用列表里")
					return
				}
			}
			model = m
		}
		if v, exists := payload["reasoningEffort"]; exists {
			e := strings.ToLower(strings.TrimSpace(asStr(v)))
			if !aiValidReasoningEffort(e) {
				fail(w, 400, "不支持的推理强度")
				return
			}
			effort = e
		}
		aiUserSettingsSave(uid, gp, model, effort)
		if v, exists := payload["quizMode"]; exists {
			aiUserQuizModeSet(uid, aiBool(v))
		}
		okJSON(w, aiPrivateSettingsPayload(uid))
	})

	a.mux.HandleFunc("POST /api/ai/private/compress", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		uid := asInt(u["id"])
		aid := aiUserID()
		if aid == 0 {
			fail(w, 400, "小火人未配置")
			return
		}
		cfg := aiGetConfig()
		modelID, _ := aiUserEffectiveModel(cfg, uid)
		out, err := aiCompressForUser(a, cfg, uid, aid, modelID, true)
		if err != nil {
			fail(w, 502, "压缩失败："+err.Error())
			return
		}
		payload := aiPrivateSettingsPayload(uid)
		payload["beforeTokens"] = out.BeforeTokens
		payload["afterTokens"] = out.AfterTokens
		payload["nothing"] = out.Nothing
		payload["summarized"] = out.Summarized
		payload["compressedAt"] = out.CompressedAt
		if out.Nothing {
			payload["message"] = "对话太短，无需压缩"
		}
		okJSON(w, payload)
	})

	a.mux.HandleFunc("POST /api/ai/private/clear", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		uid := asInt(u["id"])
		aid := aiUserID()
		if aid == 0 {
			fail(w, 400, "小火人未配置")
			return
		}
		cleared := aiClearContextForUser(uid, aid)
		payload := aiPrivateSettingsPayload(uid)
		payload["clearedAfter"] = cleared
		okJSON(w, payload)
	})
}
