package main

// 「刷题模式」：小火人私聊里开启后，文字/截图题目先查服务器题库（QA V2），
// 命中按匹配度返回至多三题，每题附独立 AI 作答；只有未命中才按配置入库。
// 题目/选项在入库前统一做清洗（去 UI 噪声、题号、markdown、答案/解析段），保证题库干净。

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strings"
	"time"
)

var (
	quizOptionMarkerRe       = regexp.MustCompile(`(?:^|\n|\s)[（(]?([A-DＡ-Ｄ])\s*[.、．:：)）]\s*`)
	quizQuestionTypePrefixRe = regexp.MustCompile(`^\s*(?:【\s*(?:单选|多选|判断|填空|简答)题?\s*】|\[\s*(?:单选|多选|判断|填空|简答)题?\s*\]|(?:单选|多选|判断|填空|简答)题?\s*[:：]?)\s*`)
	quizLabelPrefixRe        = regexp.MustCompile(`^\s*[A-DＡ-Ｄ]\s*[.、．:：)）]\s*`)
	quizTimeLineRe           = regexp.MustCompile(`^\d{1,2}:\d{2}$`)
	quizPageLineRe           = regexp.MustCompile(`^第\s*\d+\s*页$`)
	quizPageCountRe          = regexp.MustCompile(`^第\s*\d+\s*题\s*[/／]\s*共\s*\d+\s*题$`)
	quizFracLineRe           = regexp.MustCompile(`^\d{1,4}\s*/\s*\d{1,4}$`)
	quizPercentLineRe        = regexp.MustCompile(`^\d{1,3}%$`)
)

var quizExtraUILines = []string{
	"答题卡", "收藏", "纠错", "分享", "举报", "解析", "答案", "查看答案", "查看解析",
	"单选", "多选", "判断", "填空", "简答", "单选题", "多选题", "判断题", "填空题", "简答题",
	"未作答", "已作答", "我的答案", "正确答案",
	"5G", "4G", "WiFi", "Wi-Fi", "LTE", "HD", "中国移动", "中国联通", "中国电信", "电量",
}

var quizAnswerMarkers = []string{
	"【答案】", "【解析】", "正确答案：", "正确答案:", "答案：", "答案:", "解析：", "解析:",
}

func quizNormLetter(s string) string {
	s = strings.ToUpper(strings.TrimSpace(s))
	s = strings.Trim(s, "()（）[]【】.。、:： ")
	rs := []rune(s)
	if len(rs) == 1 && rs[0] >= 'Ａ' && rs[0] <= 'Ｄ' {
		rs[0] = rs[0] - 'Ａ' + 'A'
	}
	return string(rs)
}

func quizIsUINoiseLine(ln string) bool {
	s := strings.TrimSpace(ln)
	if s == "" {
		return true
	}
	for _, w := range qaV2UIWords {
		if s == w {
			return true
		}
	}
	for _, w := range quizExtraUILines {
		if s == w {
			return true
		}
	}
	return quizTimeLineRe.MatchString(s) || quizPageLineRe.MatchString(s) ||
		quizPageCountRe.MatchString(s) || quizFracLineRe.MatchString(s) || quizPercentLineRe.MatchString(s)
}

// quizCutAnswerMarker 找到「答案：/解析：/【答案】」等标记的位置（用于截掉误抄进来的答案/解析段）。
func quizCutAnswerMarker(s string) int {
	cut := -1
	for _, m := range quizAnswerMarkers {
		if i := strings.Index(s, m); i >= 0 && (cut < 0 || i < cut) {
			cut = i
		}
	}
	return cut
}

// quizCleanText 清洗题干/选项文本：去 markdown、去 UI 行、合并空白、截掉答案/解析、去 UI 尾巴。
func quizCleanText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.ReplaceAll(s, "**", "")
	s = strings.ReplaceAll(s, "__", "")
	s = strings.ReplaceAll(s, "`", "")
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	for _, ln := range lines {
		ln = strings.TrimSpace(ln)
		if ln == "" || quizIsUINoiseLine(ln) {
			continue
		}
		ln = strings.TrimLeft(ln, "-•·*> ")
		ln = strings.TrimSpace(ln)
		if ln == "" {
			continue
		}
		out = append(out, ln)
	}
	s = strings.Join(out, " ")
	s = strings.Join(strings.Fields(s), " ")
	if i := quizCutAnswerMarker(s); i == 0 {
		return ""
	} else if i > 0 {
		s = strings.TrimSpace(s[:i])
	}
	for {
		changed := false
		for _, w := range qaV2UIWords {
			if strings.HasSuffix(s, w) {
				s = strings.TrimSpace(strings.TrimSuffix(s, w))
				s = strings.TrimRight(s, " 　.。:：,，;；-—")
				changed = true
			}
		}
		if !changed {
			break
		}
	}
	return strings.TrimSpace(s)
}

// quizStripQuestionPrefix 去掉题型前缀（【单选题】等）、「题目：/题干：」和开头的题号。
func quizStripQuestionPrefix(s string) string {
	s = strings.TrimSpace(s)
	s = quizQuestionTypePrefixRe.ReplaceAllString(s, "")
	s = strings.TrimSpace(s)
	for _, p := range []string{"题目：", "题目:", "题干：", "题干:"} {
		s = strings.TrimSpace(strings.TrimPrefix(s, p))
	}
	return strings.TrimSpace(qaV2StripLeadNumber(s))
}

func quizCleanOption(s string) string {
	s = quizCleanText(s)
	s = quizLabelPrefixRe.ReplaceAllString(s, "")
	return strings.TrimSpace(s)
}

// quizCleanFromParsed 把 OCR/视觉模型返回的 JSON 清洗成可入库的干净题目。
func quizCleanFromParsed(parsed map[string]any) (*qaV2Clean, float64) {
	if parsed == nil {
		return nil, 0
	}
	qtype := qaV2NormType(parsed["type"])
	stem := quizStripQuestionPrefix(quizCleanText(asStr(parsed["stem"])))
	if stem == "" {
		return nil, 0
	}
	options := []any{}
	if list, ok := parsed["options"].([]any); ok {
		for i, raw := range list {
			item, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			label := quizNormLetter(asStr(item["label"]))
			if label == "" {
				label = quizNormLetter(asStr(item["key"]))
			}
			if label == "" {
				label = string(rune('A' + i))
			}
			text := quizCleanOption(asStr(item["text"]))
			if text == "" {
				continue
			}
			options = append(options, map[string]any{"label": label, "text": text})
		}
	}
	// 截图没截全、模型没给选项时：不能因为类型是选择题/判断题就直接判失败，
	// 降级成无选项题（fill/short），后续按题干去题库兜底匹配（题库里可能是判断题/简答题）。
	if len(options) < 2 && (qtype == "choice" || qtype == "multi" || qtype == "judge") {
		options = nil
		qtype = "fill"
		if len([]rune(stem)) > 120 {
			qtype = "short"
		}
	}
	clean, _ := qaV2ValidateQuestion(qtype, stem, options)
	if clean == nil {
		return nil, 0
	}
	conf := asFloat(parsed["confidence"])
	if conf < 0 {
		conf = 0
	}
	if conf > 1 {
		conf = 1
	}
	return clean, conf
}

type quizMarker struct {
	label        string
	start        int
	contentStart int
}

func quizFindOptionMarkers(text string) []quizMarker {
	idxs := quizOptionMarkerRe.FindAllStringSubmatchIndex(text, -1)
	out := make([]quizMarker, 0, len(idxs))
	for _, m := range idxs {
		if len(m) < 4 {
			continue
		}
		label := quizNormLetter(text[m[2]:m[3]])
		if len(label) != 1 || label < "A" || label > "D" {
			continue
		}
		out = append(out, quizMarker{label: label, start: m[2], contentStart: m[1]})
	}
	return out
}

func quizLooksMulti(text string) bool {
	for _, k := range []string{"多选", "多项选择", "不定项"} {
		if strings.Contains(text, k) {
			return true
		}
	}
	return false
}

func quizLooksJudge(text string, opts []any) bool {
	if strings.Contains(text, "判断") || strings.Contains(text, "对错") {
		return true
	}
	if len(opts) == 2 {
		t0, t1 := "", ""
		if m, ok := opts[0].(map[string]any); ok {
			t0 = strings.TrimSpace(asStr(m["text"]))
		}
		if m, ok := opts[1].(map[string]any); ok {
			t1 = strings.TrimSpace(asStr(m["text"]))
		}
		yes := t0 == "正确" || t0 == "对" || t0 == "√"
		no := t1 == "错误" || t1 == "错" || t1 == "×"
		if yes && no {
			return true
		}
	}
	return false
}

// quizParseTextQuestion 解析用户直接发来的文字题目（题号 / A-D 选项 / 题型）。
func quizParseTextQuestion(raw string) (*qaV2Clean, error) {
	rawText := quizCleanText(raw)
	text := quizStripQuestionPrefix(rawText)
	if strings.TrimSpace(text) == "" {
		return nil, fmt.Errorf("空题目")
	}
	markers := quizFindOptionMarkers(text)
	var stem string
	var opts []any
	if len(markers) >= 2 && markers[0].label == "A" {
		ok := true
		for i, m := range markers {
			if m.label != string(rune('A'+i)) {
				ok = false
				break
			}
		}
		if ok {
			stem = strings.TrimSpace(text[:markers[0].start])
			for i, m := range markers {
				end := len(text)
				if i+1 < len(markers) {
					end = markers[i+1].start
				}
				body := quizCleanOption(text[m.contentStart:end])
				if body == "" {
					ok = false
					break
				}
				opts = append(opts, map[string]any{"label": m.label, "text": body})
			}
		}
		if !ok {
			opts = nil
			stem = text
		}
	} else {
		stem = text
	}
	stem = quizStripQuestionPrefix(quizCleanText(stem))
	if stem == "" {
		return nil, fmt.Errorf("题干为空")
	}
	qtype := "fill"
	if len(opts) >= 2 {
		qtype = "choice"
		if quizLooksMulti(rawText) {
			qtype = "multi"
		}
		if quizLooksJudge(rawText, opts) {
			qtype = "judge"
		}
	} else {
		opts = nil
		if quizLooksJudge(rawText, nil) {
			qtype = "judge"
			opts = []any{
				map[string]any{"label": "A", "text": "正确"},
				map[string]any{"label": "B", "text": "错误"},
			}
		} else if len([]rune(stem)) > 120 {
			qtype = "short"
		}
	}
	clean, reason := qaV2ValidateQuestion(qtype, stem, opts)
	if clean == nil {
		return nil, fmt.Errorf("%s", reason)
	}
	return clean, nil
}

// ---------- 课程 ----------

func quizEnsureCourse(cfg map[string]any) string {
	qaV2EnsureSchema()
	courseID := strings.TrimSpace(aiCfgStr(cfg, "quiz_course_id"))
	if courseID == "" {
		courseID = "chat-quiz"
	}
	if row := qaV2GetCourse(courseID); row != nil {
		if asInt(row["enabled"]) == 1 {
			return courseID
		}
		return ""
	}
	if err := qaV2SaveCourse(courseID, "小火人刷题", true, "all", 0); err == nil {
		return courseID
	}
	if err := qaV2SaveCourse("chat-quiz", "小火人刷题", true, "all", 0); err == nil {
		return "chat-quiz"
	}
	return ""
}

// ---------- 题库检索 ----------

const quizMaxHits = 3

func quizFuzzyOptsFromConfig(cfg map[string]any, allowPending bool) qaFuzzyOpts {
	return qaFuzzyOpts{
		MinStemSim:   aiFloatOr(cfg["quiz_stem_min"], 0.80),
		MinScore:     aiFloatOr(cfg["quiz_threshold"], 0.90),
		AmbiguityGap: aiFloatOr(cfg["quiz_ambiguity_gap"], 0.05),
		AllowPending: allowPending,
		Chat:         true,
	}
}

// 私聊可以展示多个候选。相近的分数不再互相排除，也不把片段当作题干变体写回。
func quizFindBankAnswers(cfg map[string]any, courseID string, clean *qaV2Clean, user User) []*qaV2Match {
	if clean == nil || !qaV2CanAccess(qaV2GetCourse(courseID), user) {
		return nil
	}
	opts := quizFuzzyOptsFromConfig(cfg, aiBool(cfg["quiz_allow_pending"]))
	hits := qaV2RankMatches(courseID, clean, opts)
	if len(hits) == 0 && aiBool(cfg["quiz_search_all"]) {
		opts.AllowPending = false
		for _, course := range queryMaps("SELECT * FROM qa_courses WHERE enabled=1 AND id<>?", courseID) {
			if qaV2CanAccess(course, user) {
				hits = append(hits, qaV2RankMatches(asStr(course["id"]), clean, opts)...)
			}
		}
		qaV2SortMatches(hits)
	}
	// 同一题可能出现在多个课程或以不同标点重复导入。保留得分最高的一份。
	seen := map[string]bool{}
	out := make([]*qaV2Match, 0, quizMaxHits)
	for _, hit := range hits {
		q := hit.Question
		key := qaV2Fingerprint("", q.Type, qaV2CoreStem(q.Stem), q.Options)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, hit)
		if len(out) == quizMaxHits {
			break
		}
	}
	return out
}

func quizRecordHits(cfg map[string]any, clean *qaV2Clean, hits []*qaV2Match) {
	for _, hit := range hits {
		qaV2CountHit(hit.QuestionID)
	}
	gap := aiFloatOr(cfg["quiz_ambiguity_gap"], 0.05)
	if len(hits) > 0 && !hits[0].Partial && (len(hits) == 1 || hits[0].Score-hits[1].Score >= gap) {
		qaV2RememberVariant(hits[0].QuestionID, miscQANormalize(clean.Stem))
	}
}

// 保留只读取最佳答案的入口。后台调试使用只读查询，不累加命中次数。
func quizFindBankAnswer(cfg map[string]any, courseID string, clean *qaV2Clean) *qaV2Match {
	return quizFindBankAnswerEx(cfg, courseID, clean, true)
}

func quizFindBankAnswerEx(cfg map[string]any, courseID string, clean *qaV2Clean, mutate bool) *qaV2Match {
	hits := quizFindBankAnswers(cfg, courseID, clean, nil)
	if len(hits) == 0 {
		return nil
	}
	if mutate {
		quizRecordHits(cfg, clean, hits[:1])
	}
	return hits[0]
}

// ---------- OCR（视觉模型只做题目转录） ----------

func quizOCRCandidates(cfg map[string]any, userID int64) []map[string]any {
	base := strings.TrimRight(strings.TrimSpace(aiCfgStr(cfg, "base_url")), "/")
	key := strings.TrimSpace(aiCfgStr(cfg, "api_key"))
	out := make([]map[string]any, 0, 3)
	seen := map[string]bool{}
	add := func(baseURL, apiKey, model string) {
		baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
		apiKey = strings.TrimSpace(apiKey)
		model = strings.TrimSpace(model)
		if baseURL == "" || apiKey == "" || model == "" {
			return
		}
		k := baseURL + "|" + model
		if seen[k] {
			return
		}
		seen[k] = true
		out = append(out, map[string]any{"base_url": baseURL, "api_key": apiKey, "model_name": model})
	}
	if m := strings.TrimSpace(aiCfgStr(cfg, "quiz_ocr_model")); m != "" {
		add(base, key, m)
	}
	if effModel, _ := aiUserEffectiveModel(cfg, userID); effModel != "" {
		add(base, key, effModel)
	}
	miscEnsureQASchema()
	if m := miscQAGetVisionModel(""); m != nil && miscQALooksVision(m) {
		add(asStr(m["base_url"]), asStr(m["api_key"]), asStr(m["model_name"]))
	}
	return out
}

func quizOCRWithModel(m map[string]any, dataURL string) (*qaV2Clean, float64, error) {
	base := strings.TrimRight(asStr(m["base_url"]), "/")
	key := strings.TrimSpace(asStr(m["api_key"]))
	model := strings.TrimSpace(asStr(m["model_name"]))
	if base == "" || key == "" || model == "" {
		return nil, 0, fmt.Errorf("OCR 模型未配置完整")
	}
	body := map[string]any{
		"model": model,
		"messages": []any{map[string]any{
			"role": "user",
			"content": []any{
				map[string]any{"type": "text", "text": qaV2TranscribePrompt},
				map[string]any{"type": "image_url", "image_url": map[string]any{"url": dataURL}},
			},
		}},
		"stream":      false,
		"temperature": 0,
		"max_tokens":  2000,
	}
	raw, err := aiPostJSONTimeout(base+"/chat/completions", key, body, 2*time.Minute)
	if err != nil {
		return nil, 0, err
	}
	var resp map[string]any
	if json.Unmarshal(raw, &resp) != nil {
		return nil, 0, fmt.Errorf("OCR 返回解析失败")
	}
	choices := aiChoices(resp)
	if len(choices) == 0 {
		return nil, 0, fmt.Errorf("OCR 没有返回内容")
	}
	msg, _ := choices[0]["message"].(map[string]any)
	content := strings.TrimSpace(asStr(msg["content"]))
	if content == "" {
		return nil, 0, fmt.Errorf("OCR 没有返回内容")
	}
	parsed := miscQAParseAIJSON(content)
	if parsed == nil {
		return nil, 0, fmt.Errorf("OCR 返回不是有效 JSON")
	}
	clean, conf := quizCleanFromParsed(parsed)
	if clean == nil {
		return nil, conf, fmt.Errorf("OCR 未识别到完整题目")
	}
	return clean, conf, nil
}

func quizOCR(a *App, cfg map[string]any, userID int64, filePath string) (*qaV2Clean, error) {
	dataURL := aiImageDataURL(a, filePath)
	if dataURL == "" {
		return nil, fmt.Errorf("图片读取失败或超过大小限制")
	}
	minConf := aiFloatOr(cfg["quiz_ocr_confidence_min"], 0.4)
	cands := quizOCRCandidates(cfg, userID)
	if len(cands) == 0 {
		return nil, fmt.Errorf("没有可用的 OCR 模型")
	}
	var lastErr error
	lowConf := false
	for _, m := range cands {
		clean, conf, err := quizOCRWithModel(m, dataURL)
		if err == nil && clean != nil {
			if conf >= minConf {
				return clean, nil
			}
			lowConf = true
			lastErr = fmt.Errorf("OCR 置信度过低（%.2f）", conf)
			continue
		}
		if err != nil {
			lastErr = err
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("OCR 失败")
	}
	if lowConf {
		log.Printf("刷题 OCR 置信度过低: %v", lastErr)
	}
	return nil, lastErr
}

func quizExtractQuestion(a *App, cfg map[string]any, userID int64, trigger map[string]any) (*qaV2Clean, string, error) {
	typ := asStr(trigger["msgType"])
	if typ == "" {
		typ = asStr(trigger["type"])
	}
	switch typ {
	case "image":
		clean, err := quizOCR(a, cfg, userID, asStr(trigger["filePath"]))
		if err != nil {
			return nil, "image", err
		}
		return clean, "image", nil
	case "text":
		clean, err := quizParseTextQuestion(asStr(trigger["content"]))
		if err != nil {
			return nil, "text", err
		}
		return clean, "text", nil
	}
	return nil, typ, fmt.Errorf("不支持的消息类型")
}

// ---------- AI 作答 ----------

func quizAskAI(a *App, cfg map[string]any, userID int64, clean *qaV2Clean) (map[string]any, string, error) {
	base := strings.TrimRight(strings.TrimSpace(aiCfgStr(cfg, "base_url")), "/")
	key := strings.TrimSpace(aiCfgStr(cfg, "api_key"))
	if base == "" || key == "" {
		return nil, "", fmt.Errorf("未配置接口地址或 API Key")
	}
	modelID, effort := aiUserEffectiveModel(cfg, userID)
	if modelID == "" {
		return nil, "", fmt.Errorf("未配置模型")
	}
	opts := make([]map[string]any, 0, len(clean.Options))
	for _, o := range clean.Options {
		opts = append(opts, map[string]any{"key": o.Label, "text": o.Text})
	}
	prompt := miscQABuildPrompt(clean.Type, clean.Stem, opts)
	if strings.TrimSpace(prompt) == "" {
		lines := make([]string, 0, len(clean.Options))
		for _, o := range clean.Options {
			lines = append(lines, o.Label+". "+o.Text)
		}
		prompt = fmt.Sprintf("题目类型：%s\n题干：%s\n选项：\n%s\n\n%s",
			clean.Type, clean.Stem, strings.Join(lines, "\n"), qaV2AIJSONHint)
	}
	maxTok := asInt(cfg["quiz_answer_max_tokens"])
	if maxTok <= 0 {
		maxTok = 4000
	}
	if mo := asInt(aiModelInfo(cfg, modelID)["maxOutput"]); mo > 0 && maxTok > mo {
		maxTok = mo
	}
	body := map[string]any{
		"model":       modelID,
		"messages":    []map[string]any{{"role": "user", "content": prompt}},
		"stream":      false,
		"temperature": 0.1,
		"max_tokens":  maxTok,
	}
	if eff := strings.TrimSpace(effort); eff != "" {
		body["reasoning_effort"] = eff
	}
	raw, err := aiPostJSONTimeout(base+"/chat/completions", key, body, 5*time.Minute)
	if err != nil {
		return nil, modelID, err
	}
	var resp map[string]any
	if json.Unmarshal(raw, &resp) != nil {
		return nil, modelID, fmt.Errorf("AI 返回解析失败")
	}
	choices := aiChoices(resp)
	if len(choices) == 0 {
		return nil, modelID, fmt.Errorf("AI 没有返回内容")
	}
	msg, _ := choices[0]["message"].(map[string]any)
	content := strings.TrimSpace(asStr(msg["content"]))
	if content == "" {
		return nil, modelID, fmt.Errorf("AI 没有返回内容")
	}
	parsed := miscQAParseAIJSON(content)
	if parsed == nil {
		return nil, modelID, fmt.Errorf("AI 返回不是有效 JSON")
	}
	sanitized, why := qaV2SanitizeAI(parsed, clean)
	if sanitized == nil {
		return nil, modelID, fmt.Errorf("AI 答案不可用：%s", why)
	}
	return sanitized, modelID, nil
}

// ---------- 回复 ----------

func quizFormatAnswer(labels, texts []string, explain, prefix string) string {
	var b strings.Builder
	if prefix != "" {
		b.WriteString(prefix)
		b.WriteString("\n")
	}
	if len(labels) > 0 {
		if len(labels) == 1 && len(texts) > 0 {
			b.WriteString("答案：" + labels[0] + ". " + texts[0])
		} else {
			b.WriteString("答案：" + strings.Join(labels, "、"))
			if len(texts) > 0 {
				b.WriteString("（" + strings.Join(texts, "；") + "）")
			}
		}
	} else if len(texts) > 0 {
		b.WriteString("答案：" + strings.Join(texts, "；"))
	}
	if ex := strings.TrimSpace(explain); ex != "" {
		b.WriteString("\n解析：" + ex)
	}
	return strings.TrimSpace(b.String())
}

func quizHitPrefix(cfg map[string]any, ans *qaV2Match) string {
	if !aiBool(cfg["quiz_hit_prefix"]) {
		return ""
	}
	pct := int(ans.Score*100 + 0.5)
	if ans.Pending {
		return fmt.Sprintf("【题库命中 · 相似度 %d%% · AI待核验】", pct)
	}
	return fmt.Sprintf("【题库命中 · 相似度 %d%%】", pct)
}

func quizAIPrefix(cfg map[string]any, saved bool) string {
	if !aiBool(cfg["quiz_hit_prefix"]) {
		return ""
	}
	if saved {
		return "【AI 作答 · 已收入题库（待核验）】"
	}
	return "【AI 作答】"
}

func quizSendStart(a *App, userID, aid int64, room, sid, aiName, aiAvatar string) {
	a.hub.sendUser(userID, map[string]any{
		"type": "ai_stream", "phase": "start", "streamId": sid, "room": room,
		"fromId": aid, "fromName": aiName, "fromAvatar": aiAvatar,
		"toId": userID, "createdAt": nowMs(),
	})
}

func quizSendDelta(a *App, userID int64, sid, text string) {
	a.hub.sendUser(userID, map[string]any{"type": "ai_stream", "phase": "delta", "streamId": sid, "text": text})
}

func quizSendChat(a *App, aid, userID int64, text, sid string) {
	rep := chatInsertChat(a, aid, "text", text, nil, &userID, "", 0)
	if rep == nil {
		return
	}
	if sid != "" {
		rep["streamId"] = sid
	}
	chatBroadcastChat(a, rep)
}

func quizLogLookup(userID int64, room string, msgID int64, sourceType, questionText, courseID string, matchedID int64, score float64, result string) {
	execSQL(`INSERT INTO quiz_lookup_logs (user_id, room, msg_id, source_type, question_text, stem_norm,
		course_id, matched_question_id, score, result, created_at) VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
		userID, room, msgID, sourceType, truncateRunes(questionText, 2000), miscQANormalize(questionText),
		courseID, matchedID, score, result, nowMs())
}

// quizLooksLikeQuestion 粗判一段文字像不像题目。
// 刷题模式下用户也可能发「简洁一点」「你好」这类普通聊天，这类未命中时不入库，
// 直接回退给普通 AI 对话。
func quizLooksLikeQuestion(clean *qaV2Clean) bool {
	if clean == nil {
		return false
	}
	if len(clean.Options) >= 2 {
		return true
	}
	text := strings.TrimSpace(clean.Stem)
	if text == "" {
		return false
	}
	for _, kw := range []string{
		"?", "？", "（ ）", "()", "（  ）", "下列", "以下", "哪", "什么", "为什么", "怎么", "如何",
		"是否", "属于", "正确", "错误", "判断", "简述", "谈谈", "论述", "说明", "列举", "包括",
		"含义", "意义", "特点", "是指", "称为", "标志", "区别", "作用", "原则", "要求", "定义",
		"概念", "内容", "过程", "原因", "影响", "关系", "特征", "方针", "政策", "制度",
	} {
		if strings.Contains(text, kw) {
			return true
		}
	}
	runes := []rune(text)
	if len(runes) >= 12 {
		return true
	}
	// 带句末标点的完整陈述句（判断题常见写法）
	if len(runes) >= 6 {
		last := runes[len(runes)-1]
		if last == '。' || last == '！' || last == '!' {
			return true
		}
	}
	return false
}

// quizReply 处理一条刷题消息；返回 true 表示已回复（题库命中或 AI 作答），false 表示回退普通 AI 回复。
func quizReply(a *App, cfg map[string]any, userID, aid int64, trigger map[string]any, sid, room, aiName, aiAvatar string) bool {
	clean, sourceType, err := quizExtractQuestion(a, cfg, userID, trigger)
	if err != nil || clean == nil {
		if err != nil && sourceType != "text" {
			log.Printf("刷题提取题目失败 user=%d: %v", userID, err)
		}
		return false
	}
	courseID := quizEnsureCourse(cfg)
	user := a.loadUser(userID)
	if courseID == "" || !qaV2CanAccess(qaV2GetCourse(courseID), user) {
		return false
	}
	msgID := asInt(trigger["id"])
	hits := quizFindBankAnswers(cfg, courseID, clean, user)
	if len(hits) == 0 {
		// 没有问号的短片段也先查题库；普通聊天未命中时仍走原对话，不写库。
		if sourceType == "text" && !quizLooksLikeQuestion(clean) {
			return false
		}
		fp := qaV2Fingerprint(courseID, clean.Type, clean.Stem, clean.Options)
		unlock := qaV2FingerprintLock(courseID + ":" + fp)
		hits = quizFindBankAnswers(cfg, courseID, clean, user)
		if len(hits) == 0 {
			defer unlock()
			quizReplyMiss(a, cfg, userID, aid, room, sid, aiName, aiAvatar, msgID, courseID, sourceType, clean)
			return true
		}
		unlock()
	}
	quizRecordHits(cfg, clean, hits)
	// 每道题使用独立的流。先按排名显示所有题库结果，再并行复核，
	// 最终消息仍按排名写入聊天记录，慢请求不会阻塞其他题目的题库答案。
	type review struct {
		text string
		ok   bool
	}
	type reply struct {
		sid, bank string
		done      chan review
	}
	replies := make([]reply, len(hits))
	for i, hit := range hits {
		if i > 0 {
			sid = randomHex(16)
		}
		quizSendStart(a, userID, aid, room, sid, aiName, aiAvatar)
		heading := ""
		if len(hits) > 1 {
			heading = fmt.Sprintf("【匹配 %d/%d】", i+1, len(hits))
		}
		bankText := heading + "题目：" + hit.Question.Stem + "\n【题库答案】\n" +
			quizFormatAnswer(hit.Labels, hit.Texts, hit.Explain, quizHitPrefix(cfg, hit))
		if len(clean.Options) == 0 && len(hit.Labels) > 0 {
			bankText += "\n（字母按题库原顺序）"
		}
		quizSendDelta(a, userID, sid, bankText)
		replies[i] = reply{sid, bankText, make(chan review, 1)}
	}
	for i, hit := range hits {
		go func() {
			// 只传完整题面，不把已存答案或解析交给模型。
			parsed, _, err := quizAskAI(a, cfg, userID, &hit.Question)
			replies[i].done <- review{quizAIText(cfg, parsed, err, false), err == nil}
		}()
	}
	for i, hit := range hits {
		r := replies[i]
		ai := <-r.done
		extra := "\n\n【AI 答案】\n" + ai.text
		quizSendDelta(a, userID, r.sid, extra)
		result := "bank_verified"
		if hit.Pending {
			result = "bank_pending"
		}
		if ai.ok {
			result += "+ai"
		} else {
			result += "+ai_error"
		}
		quizLogLookup(userID, room, msgID, sourceType, clean.Stem, hit.CourseID, hit.QuestionID, hit.Score, result)
		quizSendChat(a, aid, userID, r.bank+extra, r.sid)
	}
	return true
}

func quizAIText(cfg map[string]any, parsed map[string]any, err error, saved bool) string {
	if err != nil {
		return "AI 作答失败：" + err.Error()
	}
	return quizFormatAnswer(toStrings(parsed["labels"]), toStrings(parsed["answer_texts"]),
		asStr(parsed["explain"]), quizAIPrefix(cfg, saved))
}

// 只有未命中才写回 AI 作答，不能用复核答案覆盖已导入或已审核的题。
func quizReplyMiss(a *App, cfg map[string]any, userID, aid int64, room, sid, aiName, aiAvatar string,
	msgID int64, courseID, sourceType string, clean *qaV2Clean) {
	quizSendStart(a, userID, aid, room, sid, aiName, aiAvatar)
	parsed, modelName, err := quizAskAI(a, cfg, userID, clean)
	saved := false
	if err == nil && aiBool(cfg["quiz_store_answers"]) {
		if _, perr := qaV2PersistAI(courseID, clean, parsed, modelName, userID); perr != nil {
			log.Printf("刷题入库失败 user=%d: %v", userID, perr)
		} else {
			saved = true
		}
	}
	text := quizAIText(cfg, parsed, err, saved)
	if sourceType == "image" {
		text = "【题库答案】\n未命中题库\n\n【AI 答案】\n" + text
	}
	result := "ai"
	if err != nil {
		result = "ai_error"
	}
	quizLogLookup(userID, room, msgID, sourceType, clean.Stem, courseID, 0, 0, result)
	quizSendDelta(a, userID, sid, text)
	quizSendChat(a, aid, userID, text, sid)
}

// ---------- 刷题回复的「缩」与「重新回答」 ----------

const quizShortenInstruction = "请把下面这条答题回复简写一下，按照学生答题的语言说，如果是简答题能列序号就列序号一条一条回答：\n\n"

// quizChatOnce 普通非流式 AI 调用（不经过题库），返回正文文本。
func quizChatOnce(cfg map[string]any, userID int64, prompt string) (string, error) {
	base := strings.TrimRight(strings.TrimSpace(aiCfgStr(cfg, "base_url")), "/")
	key := strings.TrimSpace(aiCfgStr(cfg, "api_key"))
	if base == "" || key == "" {
		return "", fmt.Errorf("未配置接口地址或 API Key")
	}
	modelID, effort := aiUserEffectiveModel(cfg, userID)
	if modelID == "" {
		return "", fmt.Errorf("未配置模型")
	}
	msgs := []map[string]any{}
	if persona := strings.TrimSpace(asStr(cfg["persona_private"])); persona != "" {
		msgs = append(msgs, map[string]any{"role": "system", "content": persona})
	}
	msgs = append(msgs, map[string]any{"role": "user", "content": prompt})
	body := map[string]any{
		"model": modelID, "messages": msgs, "stream": false, "temperature": 0.3,
		"max_tokens": aiEffectiveMaxTokens(cfg, modelID),
	}
	if eff := strings.TrimSpace(effort); eff != "" {
		body["reasoning_effort"] = eff
	}
	raw, err := aiPostJSONTimeout(base+"/chat/completions", key, body, 2*time.Minute)
	if err != nil {
		return "", err
	}
	var resp map[string]any
	if json.Unmarshal(raw, &resp) != nil {
		return "", fmt.Errorf("AI 返回解析失败")
	}
	choices := aiChoices(resp)
	if len(choices) == 0 {
		return "", fmt.Errorf("AI 没有返回内容")
	}
	msg, _ := choices[0]["message"].(map[string]any)
	content := strings.TrimSpace(asStr(msg["content"]))
	if content == "" {
		return "", fmt.Errorf("AI 没有返回内容")
	}
	return content, nil
}

// quizFindTriggerBefore 在私聊里找某条 AI 回复之前最近的一条「题目」消息（图片或像题目的文字）。
func quizFindTriggerBefore(room string, userID, beforeMsgID int64) map[string]any {
	rows := queryMaps("SELECT * FROM messages WHERE room = ? AND from_id = ? AND id < ? ORDER BY id DESC LIMIT 20",
		room, userID, beforeMsgID)
	for _, row := range rows {
		mt := asStr(row["type"])
		trigger := map[string]any{
			"id": asInt(row["id"]), "msgType": mt, "type": mt,
			"content": asStr(row["content"]), "filePath": asStr(row["file_path"]),
		}
		if mt == "image" && asStr(row["file_path"]) != "" {
			return trigger
		}
		if mt == "text" {
			if clean, err := quizParseTextQuestion(asStr(row["content"])); err == nil &&
				(quizLooksLikeQuestion(clean) || queryMap("SELECT 1 FROM quiz_lookup_logs WHERE room=? AND user_id=? AND msg_id=? AND matched_question_id>0 LIMIT 1", room, userID, asInt(row["id"])) != nil) {
				return trigger
			}
		}
	}
	return nil
}

func quizShortenReply(a *App, cfg map[string]any, userID, aid int64, room, sid, aiName, aiAvatar, old string) {
	quizSendStart(a, userID, aid, room, sid, aiName, aiAvatar)
	content, err := quizChatOnce(cfg, userID, quizShortenInstruction+old)
	if err != nil {
		quizSendChat(a, aid, userID, "（简写失败："+err.Error()+"）", sid)
		return
	}
	quizSendDelta(a, userID, sid, content)
	quizSendChat(a, aid, userID, content, sid)
}

func quizRegenerateReply(a *App, cfg map[string]any, userID, aid int64, room, sid, aiName, aiAvatar string, msgID int64) {
	trigger := quizFindTriggerBefore(room, userID, msgID)
	if trigger == nil {
		quizSendChat(a, aid, userID, "（刷题模式：没找到这条回复对应的原题，无法重新回答）", sid)
		return
	}
	if !quizReply(a, cfg, userID, aid, trigger, sid, room, aiName, aiAvatar) {
		quizSendChat(a, aid, userID, "（刷题模式：原题无法解析，无法重新回答）", sid)
	}
}

func registerQuizUserRoutes(a *App) {
	a.mux.HandleFunc("POST /api/ai/quiz/action", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		var payload map[string]any
		_ = readJSON(r, &payload)
		if payload == nil {
			payload = map[string]any{}
		}
		action := strings.TrimSpace(asStr(payload["action"]))
		if action != "shorten" && action != "regenerate" {
			fail(w, 400, "不支持的操作")
			return
		}
		msgID := asInt(payload["messageId"])
		if msgID <= 0 {
			fail(w, 400, "消息 ID 不合法")
			return
		}
		uid := asInt(u["id"])
		aid := aiUserID()
		if aid == 0 {
			fail(w, 400, "小火人未初始化")
			return
		}
		cfg := aiGetConfig()
		if !aiBool(cfg["enabled"]) {
			fail(w, 400, "小火人未启用")
			return
		}
		room := chatPMRoom(uid, aid)
		msg := queryMap("SELECT * FROM messages WHERE id = ?", msgID)
		if msg == nil || asInt(msg["from_id"]) != aid || asStr(msg["room"]) != room || asInt(msg["to_id"]) != uid {
			fail(w, 404, "只能操作自己私聊里的小火人回复")
			return
		}
		aiName, aiAvatar := aiDisplayName(), ""
		if au := aiUser(); au != nil {
			aiAvatar = asStr(au["avatar"])
		}
		sid := randomHex(16)
		if action == "shorten" {
			old := strings.TrimSpace(asStr(msg["content"]))
			if old == "" {
				fail(w, 400, "这条回复没有文字内容")
				return
			}
			go quizShortenReply(a, cfg, uid, aid, room, sid, aiName, aiAvatar, old)
		} else {
			go quizRegenerateReply(a, cfg, uid, aid, room, sid, aiName, aiAvatar, msgID)
		}
		okJSON(w, map[string]any{"ok": true})
	})
}

// ---------- 管理端调试 ----------

func registerQuizAdminRoutes(a *App) {
	a.mux.HandleFunc("POST /api/admin/quiz/test-match", func(w http.ResponseWriter, r *http.Request) {
		admin, ok := a.requireAdmin(w, r)
		if !ok {
			return
		}
		var payload map[string]any
		_ = readJSON(r, &payload)
		if payload == nil {
			payload = map[string]any{}
		}
		cfg := aiGetConfig()
		courseID := quizEnsureCourse(cfg)
		if courseID == "" {
			fail(w, 400, "刷题课程不可用")
			return
		}
		var clean *qaV2Clean
		if strings.TrimSpace(asStr(payload["text"])) != "" {
			c, err := quizParseTextQuestion(asStr(payload["text"]))
			if err != nil {
				fail(w, 400, "题目解析失败："+err.Error())
				return
			}
			clean = c
		} else {
			c, reason := qaV2ValidateLookup(payload["type"], payload["stem"], payload["options"])
			if c == nil {
				fail(w, 400, "题目校验失败："+reason)
				return
			}
			clean = c
		}
		opts := make([]map[string]any, 0, len(clean.Options))
		for _, o := range clean.Options {
			opts = append(opts, map[string]any{"label": o.Label, "text": o.Text})
		}
		resp := map[string]any{
			"ok":       true,
			"courseId": courseID,
			"question": map[string]any{"type": clean.Type, "stem": clean.Stem, "options": opts},
			"hit":      false,
		}
		hits := quizFindBankAnswers(cfg, courseID, clean, admin)
		answers := make([]map[string]any, 0, len(hits))
		for _, ans := range hits {
			answers = append(answers, map[string]any{
				"questionId": ans.QuestionID, "courseId": ans.CourseID, "stem": ans.Question.Stem, "type": ans.Question.Type,
				"labels": ans.Labels, "texts": ans.Texts, "explain": ans.Explain, "score": ans.Score,
				"pending": ans.Pending, "verified": ans.Verified,
			})
		}
		resp["answers"] = answers
		if len(answers) > 0 {
			resp["hit"] = true
			resp["answer"] = answers[0] // 兼容旧后台
		} else {
			nearest := qaV2RankMatches(courseID, clean, qaFuzzyOpts{MinStemSim: 0.0001, MinScore: 0.0001, AllowPending: true, Chat: true})
			if len(nearest) > 0 {
				best := nearest[0]
				resp["best"] = map[string]any{"questionId": best.QuestionID, "score": best.Score,
					"pending": best.Pending, "verified": best.Verified, "labels": best.Labels, "texts": best.Texts}
			}
		}
		okJSON(w, resp)
	})

	a.mux.HandleFunc("GET /api/admin/quiz/logs", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		limit := parseIntSafe(r.URL.Query().Get("limit"))
		if limit <= 0 {
			limit = 50
		}
		if limit > 200 {
			limit = 200
		}
		rows := queryMaps("SELECT * FROM quiz_lookup_logs ORDER BY id DESC LIMIT ?", limit)
		items := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			items = append(items, map[string]any{
				"id": asInt(row["id"]), "userId": asInt(row["user_id"]), "room": asStr(row["room"]),
				"msgId": asInt(row["msg_id"]), "sourceType": asStr(row["source_type"]),
				"questionText": asStr(row["question_text"]), "courseId": asStr(row["course_id"]),
				"matchedQuestionId": asInt(row["matched_question_id"]), "score": asFloat(row["score"]),
				"result": asStr(row["result"]), "createdAt": asInt(row["created_at"]),
			})
		}
		okJSON(w, map[string]any{"ok": true, "items": items})
	})
}
