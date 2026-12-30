package main

// QuickAnswer V2：按课程隔离的识题、检索与共享答案（从 Python app/qa_v2.py 移植）。
//
// 与 V1 的关系：
//   - V1 的 qa_questions 只作为只读历史库，旧版上报一律进 qa_legacy_quarantine；
//   - V2 承担「课程 → 题目 → 稳定选项 → 待核验答案 → 审核」这条链路；
//   - 归一化、相似度、选项相似度复用 routes_misc.go 里的 V1 实现，避免两套口径。

import (
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

const (
	qaV2MaxStemChars  = 2000
	qaV2MaxOptionChar = 500
	qaV2MaxOptions    = 10
	qaV2MaxRequestID  = 80
)

var qaV2QuestionTypes = map[string]bool{
	"choice": true, "multi": true, "judge": true, "fill": true, "short": true,
}

var qaV2UIWords = []string{
	"提交", "提交答案", "下一题", "下一頁", "上一题", "返回", "确认", "取消",
	"交卷", "开始答题", "保存", "退出", "关闭", "重新答题",
}

var qaV2UITailRe = regexp.MustCompile(`(提交|下一题|上一题|交卷|返回|确认|取消|保存|退出)$`)

// 否定词必须参与「是不是同一道题」的判断。
var qaV2NegWords = []string{
	"不正确", "不属于", "不是", "不能", "不包括", "错误的是", "不对",
	"不合法", "无需", "无须", "禁止", "除外", "不", "未", "非", "错误",
}

var qaV2NegatedPrefix = regexp.MustCompile("(?:不|非|未|不能|无法|禁止|不得|不应|不可|不可以|没有|并非|无需|无须|[−-])$")

var qaV2NumUnitRe = regexp.MustCompile(`(?i)([+-]?\d+(?:\.\d+)?)\s*(%|℃|°c|km|cm|mm|kg|mg|ml|kb|mb|gb|tb|厘米|毫米|千米|公里|公斤|毫升|分钟|小时|米|克|升|秒)?`)

var qaV2NumUnitFullRe = regexp.MustCompile(`(?i)^([+-]?\d+(?:\.\d+)?)\s*(%|℃|°c|km|cm|mm|kg|mg|ml|kb|mb|gb|tb|厘米|毫米|千米|公里|公斤|毫升|分钟|小时|米|克|升|秒)?$`)

var qaV2CmpRe = regexp.MustCompile(`[<>≤≥≠=+*/×÷^−-]`)

var qaV2LeadQ1Re = regexp.MustCompile(`^\s*第\s*\d{1,3}\s*题\s*[.．、,，:：)）]?\s*`)
var qaV2LeadDigitsRe = regexp.MustCompile(`^\s*\d{1,3}\s*`)
var qaV2SpaceRe = regexp.MustCompile(`[ \t]+`)
var qaV2CourseIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

const qaV2Schema = `
CREATE TABLE IF NOT EXISTS qa_courses (
    id          TEXT PRIMARY KEY,
    name        TEXT NOT NULL,
    enabled     INTEGER NOT NULL DEFAULT 1,
    visibility  TEXT NOT NULL DEFAULT 'all',
    sort        INTEGER NOT NULL DEFAULT 0,
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS qa_course_grants (
    course_id  TEXT NOT NULL,
    user_id    INTEGER NOT NULL,
    created_at INTEGER NOT NULL,
    PRIMARY KEY (course_id, user_id)
);
CREATE TABLE IF NOT EXISTS qa_questions_v2 (
    id                  INTEGER PRIMARY KEY AUTOINCREMENT,
    course_id           TEXT NOT NULL,
    type                TEXT NOT NULL DEFAULT 'choice',
    stem                TEXT NOT NULL,
    stem_norm           TEXT NOT NULL,
    stem_head           TEXT NOT NULL DEFAULT '',
    fingerprint         TEXT NOT NULL,
    status              TEXT NOT NULL DEFAULT 'pending',
    current_revision_id INTEGER,
    hit_count           INTEGER NOT NULL DEFAULT 0,
    version             INTEGER NOT NULL DEFAULT 1,
    created_by          INTEGER,
    created_at          INTEGER NOT NULL,
    updated_at          INTEGER NOT NULL,
    UNIQUE(course_id, fingerprint)
);
CREATE INDEX IF NOT EXISTS idx_qv2_course ON qa_questions_v2(course_id, type, status, id);
CREATE INDEX IF NOT EXISTS idx_qv2_head   ON qa_questions_v2(course_id, stem_head);
CREATE TABLE IF NOT EXISTS qa_options_v2 (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    question_id  INTEGER NOT NULL,
    option_id    TEXT NOT NULL,
    label        TEXT NOT NULL,
    text         TEXT NOT NULL,
    norm         TEXT NOT NULL,
    sort         INTEGER NOT NULL DEFAULT 0,
    UNIQUE(question_id, option_id)
);
CREATE INDEX IF NOT EXISTS idx_qov2_q ON qa_options_v2(question_id, sort);
CREATE TABLE IF NOT EXISTS qa_answer_revisions (
    id                INTEGER PRIMARY KEY AUTOINCREMENT,
    question_id       INTEGER NOT NULL,
    version           INTEGER NOT NULL DEFAULT 1,
    answer_option_ids TEXT NOT NULL DEFAULT '[]',
    answer_texts      TEXT NOT NULL DEFAULT '[]',
    explain           TEXT DEFAULT '',
    source            TEXT NOT NULL DEFAULT 'ai',
    model             TEXT DEFAULT '',
    confidence        REAL DEFAULT 0,
    reusable          INTEGER NOT NULL DEFAULT 1,
    review_status     TEXT NOT NULL DEFAULT 'pending',
    reviewed_by       INTEGER,
    reviewed_at       INTEGER,
    created_at        INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_qar_q ON qa_answer_revisions(question_id, id);
CREATE TABLE IF NOT EXISTS qa_feedback (
    id                INTEGER PRIMARY KEY AUTOINCREMENT,
    question_id       INTEGER NOT NULL,
    revision_id       INTEGER,
    user_id           INTEGER,
    kind              TEXT NOT NULL DEFAULT 'wrong',
    answer_option_ids TEXT DEFAULT '[]',
    note              TEXT DEFAULT '',
    status            TEXT NOT NULL DEFAULT 'open',
    created_at        INTEGER NOT NULL,
    handled_by        INTEGER,
    handled_at        INTEGER
);
CREATE INDEX IF NOT EXISTS idx_qfb_q ON qa_feedback(question_id, id);
CREATE INDEX IF NOT EXISTS idx_qfb_status ON qa_feedback(status, id);
CREATE TABLE IF NOT EXISTS qa_variants_v2 (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    question_id INTEGER NOT NULL,
    stem_norm   TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_qvar2_q ON qa_variants_v2(question_id, stem_norm);
CREATE TABLE IF NOT EXISTS qa_outbox (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    request_id    TEXT UNIQUE,
    payload       TEXT NOT NULL,
    attempts      INTEGER NOT NULL DEFAULT 0,
    last_error    TEXT DEFAULT '',
    next_attempt  INTEGER NOT NULL DEFAULT 0,
    created_at    INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS qa_resolve_log (
    request_id  TEXT PRIMARY KEY,
    user_id     INTEGER,
    course_id   TEXT,
    capture_id  TEXT,
    state       TEXT,
    response    TEXT NOT NULL,
    created_at  INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_qrl_created ON qa_resolve_log(created_at);
CREATE TABLE IF NOT EXISTS qa_legacy_quarantine (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    legacy_id     INTEGER NOT NULL DEFAULT 0,
    course_id     TEXT DEFAULT '',
    type          TEXT DEFAULT '',
    stem          TEXT DEFAULT '',
    options       TEXT DEFAULT '[]',
    answer_letter TEXT DEFAULT '',
    answer_text   TEXT DEFAULT '',
    raw_ocr       TEXT DEFAULT '',
    reason        TEXT DEFAULT '',
    created_at    INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_qlq_course ON qa_legacy_quarantine(course_id, id);
CREATE INDEX IF NOT EXISTS idx_qlq_legacy ON qa_legacy_quarantine(legacy_id);
`

var (
	qaV2SchemaMu    sync.Mutex
	qaV2SchemaReady bool
)

// qaV2EnsureSchema 懒建表；V2 复用 qa_models / qa_prompts，所以先建 V1 的表。
func qaV2EnsureSchema() {
	qaV2SchemaMu.Lock()
	defer qaV2SchemaMu.Unlock()
	if qaV2SchemaReady {
		return
	}
	miscEnsureQASchema()
	if _, err := db.Exec(qaV2Schema); err != nil {
		log.Printf("V2 建表失败: %v", err)
		return
	}
	ensureColumn("qa_answer_revisions", "explain", "TEXT DEFAULT ''")
	if queryMap("SELECT id FROM qa_courses LIMIT 1") == nil {
		execSQL("INSERT OR IGNORE INTO qa_courses (id, name, enabled, visibility, sort, created_at, updated_at) "+
			"VALUES (?,?,1,'all',?,?,?)", "general", "通用", 0, nowMs(), nowMs())
	}
	qaV2SchemaReady = true
}

// ============================================================ 文本与身份

type qaV2Option struct {
	Label    string `json:"label"`
	Text     string `json:"text"`
	OptionID string `json:"option_id,omitempty"`
	Norm     string `json:"norm,omitempty"`
	Sort     int    `json:"sort,omitempty"`
}

type qaV2Clean struct {
	Type    string       `json:"type"`
	Stem    string       `json:"stem"`
	Options []qaV2Option `json:"options"`
}

// qaV2JSON 与 Python json.dumps(ensure_ascii=False) 对齐：不转义 HTML 字符、不补空格。
func qaV2JSON(v any) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return ""
	}
	return strings.TrimRight(b.String(), "\n")
}

func qaV2StrictNorm(text string) string {
	if text == "" {
		return ""
	}
	s := norm.NFKC.String(text)
	s = strings.ReplaceAll(s, "\u00a0", " ")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	lines := make([]string, 0, 8)
	for _, ln := range strings.Split(s, "\n") {
		ln = strings.TrimSpace(qaV2SpaceRe.ReplaceAllString(ln, " "))
		if ln != "" {
			lines = append(lines, ln)
		}
	}
	s = strings.Join(lines, " ")
	s = qaV2StripLeadNumber(s)
	return strings.ToLower(strings.TrimSpace(s))
}

// qaV2StripLeadNumber 去掉题干开头的题号装饰，但不碰「10.5 米」这类小数。
func qaV2StripLeadNumber(s string) string {
	s = qaV2LeadQ1Re.ReplaceAllString(s, "")
	loc := qaV2LeadDigitsRe.FindStringIndex(s)
	if loc == nil {
		return s
	}
	rest := s[loc[1]:]
	if rest == "" {
		return s
	}
	rs := []rune(rest)
	switch rs[0] {
	case '．', '、', ',', '，', ':', '：', ')', '）':
		return strings.TrimLeft(string(rs[1:]), " \t")
	case '.':
		after := strings.TrimLeft(string(rs[1:]), " \t")
		if after == "" {
			return after
		}
		if !unicode.IsDigit([]rune(after)[0]) {
			return after
		}
	}
	return s
}

// qaV2QuestionStopWords 疑问/口语修饰词：不影响题干语义，匹配前去掉。
// 否定词、数字、英文缩写不在此列，必须参与冲突校验。
var qaV2QuestionStopWords = []string{
	"什么", "哪一个", "哪一种", "哪个", "哪些", "哪种", "哪一项", "哪项", "如何", "怎么", "怎样", "请问", "一下", "啥",
}

func qaV2NormType(v any) string {
	t := strings.ToLower(strings.TrimSpace(asStr(v)))
	switch t {
	case "single", "单选":
		return "choice"
	case "多选":
		return "multi"
	}
	if qaV2QuestionTypes[t] {
		return t
	}
	return "choice"
}

func qaV2Fingerprint(courseID, qtype, stem string, options []qaV2Option) string {
	norms := make([]string, 0, len(options))
	for _, o := range options {
		norms = append(norms, qaV2StrictNorm(o.Text))
	}
	sort.Strings(norms)
	payload := []any{courseID, qtype, qaV2StrictNorm(stem), norms}
	sum := sha256.Sum256([]byte(qaV2JSON(payload)))
	return hex.EncodeToString(sum[:])
}

func qaV2OptionID(norm string, used map[string]bool) string {
	sum := sha1.Sum([]byte(norm))
	base := "o_" + hex.EncodeToString(sum[:])[:12]
	oid := base
	i := 2
	for used[oid] {
		oid = fmt.Sprintf("%s_%d", base, i)
		i++
	}
	used[oid] = true
	return oid
}

func qaV2Head(s string) string {
	rs := []rune(s)
	if len(rs) > 8 {
		rs = rs[:8]
	}
	return string(rs)
}

// ============================================================ 课程与权限

func qaV2ListCourses(user User) []map[string]any {
	qaV2EnsureSchema()
	out := []map[string]any{}
	for _, r := range queryMaps("SELECT * FROM qa_courses WHERE enabled = 1 ORDER BY sort ASC, id ASC") {
		if !qaV2CanAccess(r, user) {
			continue
		}
		out = append(out, map[string]any{"id": asStr(r["id"]), "name": asStr(r["name"])})
	}
	return out
}

func qaV2GetCourse(courseID string) map[string]any {
	qaV2EnsureSchema()
	if courseID == "" {
		return nil
	}
	return queryMap("SELECT * FROM qa_courses WHERE id = ?", courseID)
}

func qaV2CanAccess(course map[string]any, user User) bool {
	if course == nil || asInt(course["enabled"]) == 0 {
		return false
	}
	if asBool(user["is_admin"]) {
		return true
	}
	if asStr(course["visibility"]) == "" || asStr(course["visibility"]) == "all" {
		return true
	}
	uid := asInt(user["id"])
	if uid <= 0 {
		return false
	}
	return queryMap("SELECT 1 FROM qa_course_grants WHERE course_id = ? AND user_id = ?",
		asStr(course["id"]), uid) != nil
}

// ============================================================ 请求校验

func qaV2UITail(text string) string {
	lines := []string{}
	for _, ln := range strings.Split(text, "\n") {
		ln = strings.TrimSpace(ln)
		if ln != "" {
			lines = append(lines, ln)
		}
	}
	if len(lines) == 0 {
		return ""
	}
	last := lines[len(lines)-1]
	for _, w := range qaV2UIWords {
		if last == w {
			return w
		}
	}
	for _, w := range qaV2UIWords {
		if strings.HasSuffix(last, w) && len([]rune(last)) > len([]rune(w)) {
			prefix := []rune(last)[:len([]rune(last))-len([]rune(w))]
			if len(prefix) > 0 && unicode.IsSpace(prefix[len(prefix)-1]) {
				return w
			}
		}
	}
	if len(lines) > 1 && len([]rune(last)) <= 12 && qaV2UITailRe.MatchString(last) {
		return last
	}
	return ""
}

// qaV2ValidateQuestion 结构白名单：客户端说「高质量」不算数，服务端再验一遍。
func qaV2ValidateQuestion(qtype, stem, options any) (*qaV2Clean, string) {
	t := qaV2NormType(qtype)
	text := strings.TrimSpace(asStr(stem))

	if len([]rune(qaV2StrictNorm(text))) < 4 {
		return nil, "题干过短"
	}
	if len([]rune(text)) > qaV2MaxStemChars {
		return nil, "题干过长"
	}
	if tail := qaV2UITail(text); tail != "" {
		return nil, fmt.Sprintf("题干末尾疑似界面按钮（%s）", tail)
	}

	list, _ := options.([]any)
	if len(list) > qaV2MaxOptions {
		return nil, "选项过多"
	}

	clean := make([]qaV2Option, 0, len(list))
	seen := map[string]bool{}
	for _, raw := range list {
		item, ok := raw.(map[string]any)
		if !ok {
			return nil, "选项格式不正确"
		}
		label := strings.ToUpper(strings.TrimSpace(asStr(item["label"])))
		if label == "" {
			label = strings.ToUpper(strings.TrimSpace(asStr(item["key"])))
		}
		body := strings.TrimSpace(asStr(item["text"]))
		if label == "" {
			return nil, "选项缺少标签"
		}
		if seen[label] {
			return nil, fmt.Sprintf("选项标签重复（%s）", label)
		}
		seen[label] = true
		if body == "" {
			return nil, fmt.Sprintf("选项 %s 内容为空", label)
		}
		if len([]rune(body)) > qaV2MaxOptionChar {
			return nil, fmt.Sprintf("选项 %s 过长", label)
		}
		if tail := qaV2UITail(body); tail != "" {
			return nil, fmt.Sprintf("选项 %s 末尾疑似界面按钮（%s）", label, tail)
		}
		clean = append(clean, qaV2Option{Label: label, Text: body})
	}

	if (t == "choice" || t == "multi" || t == "judge") && len(clean) < 2 {
		return nil, "选项不足两项"
	}
	if t == "judge" && len(clean) != 2 {
		return nil, "判断题需要完整的真假两项"
	}
	for i, opt := range clean {
		expected := string(rune('A' + i))
		if opt.Label != expected {
			return nil, fmt.Sprintf("选项标签不连续（缺少 %s）", expected)
		}
	}
	return &qaV2Clean{Type: t, Stem: text, Options: clean}, ""
}

// ============================================================ 响应结构

type qaV2Resp struct {
	State        string
	Source       string
	QuestionID   int64
	RevisionID   int64
	CaptureID    string
	RequestID    string
	AnswerTexts  []string
	ScreenLabels []string
	ReviewStatus string
	SaveStatus   string
	Detail       string
	Score        float64
	Confidence   float64
	Retryable    bool
}

func (r qaV2Resp) mapValue() map[string]any {
	texts := r.AnswerTexts
	if texts == nil {
		texts = []string{}
	}
	labels := r.ScreenLabels
	if labels == nil {
		labels = []string{}
	}
	return map[string]any{
		"state":         r.State,
		"source":        r.Source,
		"question_id":   r.QuestionID,
		"revision_id":   r.RevisionID,
		"capture_id":    r.CaptureID,
		"request_id":    r.RequestID,
		"answer_texts":  texts,
		"screen_labels": labels,
		"review_status": r.ReviewStatus,
		"save_status":   r.SaveStatus,
		"detail":        r.Detail,
		"score":         roundTo(r.Score, 4),
		"confidence":    roundTo(r.Confidence, 3),
		"retryable":     r.Retryable,
	}
}

func roundTo(v float64, digits int) float64 {
	if v == 0 {
		return 0
	}
	pow := 1.0
	for i := 0; i < digits; i++ {
		pow *= 10
	}
	return float64(int64(v*pow+0.5*signOf(v))) / pow
}

func signOf(v float64) float64 {
	if v < 0 {
		return -1
	}
	return 1
}

func qaV2Remember(requestID string, user User, courseID, captureID string, resp map[string]any) {
	if requestID == "" {
		return
	}
	if _, err := db.Exec("INSERT OR REPLACE INTO qa_resolve_log "+
		"(request_id, user_id, course_id, capture_id, state, response, created_at) VALUES (?,?,?,?,?,?,?)",
		requestID, asInt(user["id"]), courseID, captureID, asStr(resp["state"]), qaV2JSON(resp), nowMs()); err != nil {
		log.Printf("V2 resolve 幂等记录失败: %v", err)
	}
}

func qaV2LoadOptions(questionID int64) []map[string]any {
	return queryMaps("SELECT * FROM qa_options_v2 WHERE question_id = ? ORDER BY sort ASC, id ASC", questionID)
}

func qaV2CurrentRevision(row map[string]any) map[string]any {
	rid := asInt(row["current_revision_id"])
	if rid == 0 {
		return queryMap("SELECT * FROM qa_answer_revisions WHERE question_id = ? ORDER BY id DESC LIMIT 1", asInt(row["id"]))
	}
	return queryMap("SELECT * FROM qa_answer_revisions WHERE id = ?", rid)
}

func qaV2JSONList(v any) []any {
	raw := asStr(v)
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var out []any
	if json.Unmarshal([]byte(raw), &out) != nil {
		return nil
	}
	return out
}

func qaV2StringList(v any) []string {
	out := []string{}
	for _, item := range qaV2JSONList(v) {
		out = append(out, asStr(item))
	}
	return out
}

// ============================================================ 选项映射

func qaV2MapExact(questionID int64, revision map[string]any, screen []qaV2Option) (map[string]any, string) {
	return qaV2MapExactRows(qaV2LoadOptions(questionID), revision, screen)
}

func qaV2MapExactRows(dbOptions []map[string]any, revision map[string]any, screen []qaV2Option) (map[string]any, string) {
	answerIDs := qaV2StringList(revision["answer_option_ids"])
	if len(answerIDs) == 0 {
		texts := qaV2StringList(revision["answer_texts"])
		if len(texts) > 0 {
			return map[string]any{"screen_labels": []string{}, "answer_texts": texts}, ""
		}
		return nil, "题库答案为空"
	}

	byID := map[string]map[string]any{}
	for _, opt := range dbOptions {
		byID[asStr(opt["option_id"])] = opt
	}
	screenByNorm := map[string][]qaV2Option{}
	for _, opt := range screen {
		n := qaV2StrictNorm(opt.Text)
		screenByNorm[n] = append(screenByNorm[n], opt)
	}

	labels := []string{}
	texts := []string{}
	for _, oid := range answerIDs {
		dbOpt := byID[oid]
		if dbOpt == nil {
			return nil, "题库答案引用了不存在的选项"
		}
		candidates := screenByNorm[asStr(dbOpt["norm"])]
		if len(candidates) != 1 {
			return nil, fmt.Sprintf("选项「%s」在屏幕上无法唯一确定", asStr(dbOpt["text"]))
		}
		labels = append(labels, candidates[0].Label)
		texts = append(texts, candidates[0].Text)
	}
	return map[string]any{"screen_labels": labels, "answer_texts": texts}, ""
}

func qaV2OptionSim(a, b string) float64 {
	if qaV2NumUnitFullRe.MatchString(a) || qaV2NumUnitFullRe.MatchString(b) {
		if a == b {
			return 1
		}
		return 0
	}
	return miscQAOptionSimilarity(a, b)
}

type qaV2Perm struct {
	total float64
	perm  []int
}

func qaV2Perms(n int) [][]int {
	idx := make([]int, n)
	for i := range idx {
		idx[i] = i
	}
	out := [][]int{}
	var walk func(int)
	walk = func(k int) {
		if k == n {
			cp := make([]int, n)
			copy(cp, idx)
			out = append(out, cp)
			return
		}
		for i := k; i < n; i++ {
			idx[k], idx[i] = idx[i], idx[k]
			walk(k + 1)
			idx[k], idx[i] = idx[i], idx[k]
		}
	}
	walk(0)
	return out
}

// qaV2AssignOptions 最大权重一对一匹配，和选项顺序无关。
func qaV2AssignOptions(dbNorms, screenNorms []string) (map[int]int, float64, [][]float64, []qaV2Perm) {
	n := len(dbNorms)
	if n == 0 || n != len(screenNorms) {
		return nil, 0, nil, nil
	}
	sim := make([][]float64, n)
	for i := range dbNorms {
		sim[i] = make([]float64, n)
		for j := range screenNorms {
			sim[i][j] = qaV2OptionSim(dbNorms[i], screenNorms[j])
		}
	}

	if n <= 6 {
		scored := make([]qaV2Perm, 0, 64)
		for _, perm := range qaV2Perms(n) {
			total := 0.0
			for i := 0; i < n; i++ {
				total += sim[i][perm[i]]
			}
			scored = append(scored, qaV2Perm{total: total, perm: perm})
		}
		sort.SliceStable(scored, func(i, j int) bool { return scored[i].total > scored[j].total })

		top := scored[0]
		weak := 1.0
		for i := 0; i < n; i++ {
			if sim[i][top.perm[i]] < weak {
				weak = sim[i][top.perm[i]]
			}
		}
		avg := top.total / float64(n)
		if weak < 0.60 || avg < 0.72 {
			return nil, 0, nil, nil
		}
		if len(scored) > 1 && top.total-scored[1].total < 0.04*float64(n) {
			return nil, 0, nil, nil
		}
		mapping := map[int]int{}
		for i := 0; i < n; i++ {
			mapping[i] = top.perm[i]
		}
		ranked := scored
		if len(ranked) > 8 {
			ranked = ranked[:8]
		}
		return mapping, avg, sim, ranked
	}

	type pair struct {
		score float64
		i, j  int
	}
	pairs := make([]pair, 0, n*n)
	for i := 0; i < n; i++ {
		for j := 0; j < n; j++ {
			pairs = append(pairs, pair{sim[i][j], i, j})
		}
	}
	sort.SliceStable(pairs, func(a, b int) bool { return pairs[a].score > pairs[b].score })

	mapping := map[int]int{}
	used := map[int]bool{}
	for _, p := range pairs {
		if p.score < 0.60 {
			break
		}
		if _, ok := mapping[p.i]; ok || used[p.j] {
			continue
		}
		mapping[p.i] = p.j
		used[p.j] = true
	}
	if len(mapping) != n {
		return nil, 0, nil, nil
	}
	total := 0.0
	for i := 0; i < n; i++ {
		total += sim[i][mapping[i]]
	}
	avg := total / float64(n)
	if avg < 0.78 {
		return nil, 0, nil, nil
	}
	return mapping, avg, sim, nil
}

func qaV2MapFuzzy(dbOptions []map[string]any, revision map[string]any, screen []qaV2Option,
	assignment map[int]int, sim [][]float64, ranked []qaV2Perm) (map[string]any, string) {
	answerIDs := qaV2StringList(revision["answer_option_ids"])
	if len(answerIDs) == 0 {
		texts := qaV2StringList(revision["answer_texts"])
		if len(texts) > 0 {
			return map[string]any{"screen_labels": []string{}, "answer_texts": texts}, ""
		}
		return nil, "题库答案为空"
	}

	indexOf := map[string]int{}
	for i, opt := range dbOptions {
		indexOf[asStr(opt["option_id"])] = i
	}

	labels := []string{}
	texts := []string{}
	for _, oid := range answerIDs {
		idx, ok := indexOf[oid]
		if !ok {
			return nil, "题库答案无法映射到当前选项"
		}
		screenIdx, ok := assignment[idx]
		if !ok {
			return nil, "题库答案无法映射到当前选项"
		}
		best := sim[idx][screenIdx]
		second := 0.0
		for j := range screen {
			if j != screenIdx && sim[idx][j] > second {
				second = sim[idx][j]
			}
		}
		if best-second < 0.12 && best < 0.90 {
			return nil, fmt.Sprintf("选项「%s」与另一个选项太接近，无法确认", screen[screenIdx].Text)
		}
		if len(ranked) > 0 {
			topTotal := ranked[0].total
			for _, item := range ranked[1:] {
				if topTotal-item.total > 0.03*float64(len(dbOptions)) {
					break
				}
				if item.perm[idx] != screenIdx {
					return nil, "选项存在多种同样合理的对应关系"
				}
			}
		}
		labels = append(labels, screen[screenIdx].Label)
		texts = append(texts, screen[screenIdx].Text)
	}
	return map[string]any{"screen_labels": labels, "answer_texts": texts}, ""
}

// ============================================================ 检索

func qaV2CriticalConflict(a, b string) bool {
	if a == b {
		return false
	}
	if start := strings.Index(b, a); start >= 0 {
		// 允许省略片段以外的数值，但不能截断数值、单位或紧邻的否定词。
		if qaV2NegatedPrefix.MatchString(b[:start]) {
			return true
		}
		end := start + len(a)
		for _, span := range qaV2NumUnitRe.FindAllStringIndex(b, -1) {
			if (span[0] < start && start < span[1]) || (span[0] < end && end < span[1]) {
				return true
			}
		}
		return false
	}
	set := func(s string) map[string]bool {
		out := map[string]bool{}
		for _, w := range qaV2NegWords {
			if strings.Contains(s, w) {
				out[w] = true
			}
		}
		return out
	}
	sa, sb := set(a), set(b)
	if len(sa) != len(sb) {
		return true
	}
	for k := range sa {
		if !sb[k] {
			return true
		}
	}

	numeric := func(text string) []string {
		out := []string{}
		for _, m := range qaV2NumUnitRe.FindAllStringSubmatch(text, -1) {
			out = append(out, m[1]+"|"+strings.ToLower(m[2]))
		}
		return out
	}
	na, nb := numeric(a), numeric(b)
	if len(na) != len(nb) {
		return true
	}
	for i := range na {
		if na[i] != nb[i] {
			return true
		}
	}

	ca := qaV2CmpRe.FindAllString(a, -1)
	cb := qaV2CmpRe.FindAllString(b, -1)
	return strings.Join(ca, "") != strings.Join(cb, "")
}

func qaV2Fragile(options []qaV2Option) bool {
	for _, o := range options {
		for _, p := range miscQAFragile {
			if strings.Contains(o.Text, p) {
				return true
			}
		}
	}
	return false
}

func qaV2RememberVariant(questionID int64, stemNorm string) {
	if stemNorm == "" {
		return
	}
	row := queryMap("SELECT COUNT(*) AS c FROM qa_variants_v2 WHERE question_id = ?", questionID)
	if asInt(row["c"]) >= 50 {
		return
	}
	if queryMap("SELECT id FROM qa_variants_v2 WHERE question_id = ? AND stem_norm = ? LIMIT 1", questionID, stemNorm) != nil {
		return
	}
	execSQL("INSERT INTO qa_variants_v2 (question_id, stem_norm) VALUES (?,?)", questionID, stemNorm)
}

type qaFuzzyOpts struct {
	MinStemSim   float64
	MinScore     float64
	AmbiguityGap float64
	AllowPending bool
	Chat         bool // 兼容文字/截图自动推断的题型
}

var qaV2DefaultFuzzyOpts = qaFuzzyOpts{MinStemSim: 0.80, MinScore: 0.92, AmbiguityGap: 0.06}

func qaV2ReviewStatus(revision map[string]any) string {
	if revision == nil {
		return ""
	}
	return asStr(revision["review_status"])
}

// ============================================================ 主流程

// 无选项仅在查询时允许。导入、AI 入库仍须通过完整题目校验。
func qaV2ValidateLookup(kind, stem, options any) (*qaV2Clean, string) {
	t := qaV2NormType(kind)
	list, ok := options.([]any)
	if (options == nil || (ok && len(list) == 0)) && (t == "choice" || t == "multi" || t == "judge") {
		clean, reason := qaV2ValidateQuestion("fill", stem, nil)
		if clean != nil {
			clean.Type = t
			if raw := strings.TrimSpace(asStr(kind)); raw == "" || strings.EqualFold(raw, "stem") {
				// 没有题型的片段只用于检索，不能当成填空题作答并写入题库。
				clean.Type = "stem"
			}
		}
		return clean, reason
	}
	return qaV2ValidateQuestion(kind, stem, options)
}

func qaV2Resolve(payload map[string]any, user User) map[string]any {
	qaV2EnsureSchema()
	started := time.Now()

	courseID := strings.TrimSpace(asStr(payload["course_id"]))
	requestID := truncateRunes(strings.TrimSpace(asStr(payload["request_id"])), qaV2MaxRequestID)
	captureID := truncateRunes(strings.TrimSpace(asStr(payload["capture_id"])), qaV2MaxRequestID)

	course := qaV2GetCourse(courseID)
	if course == nil || asInt(course["enabled"]) == 0 {
		return qaV2Resp{State: "unavailable", Detail: "课程不存在或已停用", CaptureID: captureID, RequestID: requestID}.mapValue()
	}
	if !qaV2CanAccess(course, user) {
		return qaV2Resp{State: "unavailable", Detail: "没有该课程的访问权限", CaptureID: captureID, RequestID: requestID}.mapValue()
	}

	// 先把上次没写成功的答案补上，失败不影响本次作答。
	qaV2DrainOutbox(3)

	clean, reason := qaV2ValidateLookup(payload["type"], payload["stem"], payload["options"])
	if clean == nil {
		resp := qaV2Resp{State: "needs_review", Detail: reason, CaptureID: captureID, RequestID: requestID}.mapValue()
		qaV2Remember(requestID, user, courseID, captureID, resp)
		return resp
	}

	if requestID != "" {
		row := queryMap("SELECT * FROM qa_resolve_log WHERE request_id = ?", requestID)
		if row != nil && asInt(row["user_id"]) == asInt(user["id"]) {
			var cached map[string]any
			if json.Unmarshal([]byte(asStr(row["response"])), &cached) == nil && cached != nil {
				return cached
			}
		}
	}

	resp := qaV2ResolveCore(course, clean, requestID, captureID, user, started)
	qaV2Remember(requestID, user, courseID, captureID, resp)
	return resp
}

func qaV2ResolveCore(course map[string]any, clean *qaV2Clean, requestID, captureID string, user User, started time.Time) map[string]any {
	courseID := asStr(course["id"])
	fp := qaV2Fingerprint(courseID, clean.Type, clean.Stem, clean.Options)
	elapsed := func() float64 { return float64(time.Since(started).Milliseconds()) }

	base := func(r qaV2Resp) map[string]any {
		if r.CaptureID == "" {
			r.CaptureID = captureID
		}
		if r.RequestID == "" {
			r.RequestID = requestID
		}
		return r.mapValue()
	}

	// ---------- 1. 已核验：精确指纹 ----------
	row := queryMap("SELECT * FROM qa_questions_v2 WHERE course_id = ? AND fingerprint = ?", courseID, fp)
	if row != nil {
		revision := qaV2CurrentRevision(row)
		if asStr(row["status"]) == "verified" && revision != nil && qaV2ReviewStatus(revision) == "verified" {
			mapped, why := qaV2MapExact(asInt(row["id"]), revision, clean.Options)
			if mapped == nil {
				return base(qaV2Resp{State: "needs_review", Detail: why, QuestionID: asInt(row["id"]),
					RevisionID: asInt(revision["id"]), Source: "db"})
			}
			qaV2CountHit(asInt(row["id"]))
			return base(qaV2Resp{State: "verified_hit", Source: "db_verified", QuestionID: asInt(row["id"]),
				RevisionID:  asInt(revision["id"]),
				AnswerTexts: toStrings(mapped["answer_texts"]), ScreenLabels: toStrings(mapped["screen_labels"]),
				ReviewStatus: "verified", SaveStatus: "saved",
				Detail: fmt.Sprintf("题库已核验 · %.0fms", elapsed()),
				Score:  1.0, Confidence: 1.0})
		}
	}

	// ---------- 2. 已核验：课程内模糊命中 ----------
	hits := qaV2RankMatches(courseID, clean, qaV2DefaultFuzzyOpts)
	if len(hits) > 1 && hits[0].Score-hits[1].Score < qaV2DefaultFuzzyOpts.AmbiguityGap {
		return base(qaV2Resp{State: "needs_review", Detail: "多道题相似，请补充题干或选项"})
	}
	if len(hits) > 0 {
		hit := hits[0]
		qaV2CountHit(hit.QuestionID)
		if !hit.Partial {
			qaV2RememberVariant(hit.QuestionID, miscQANormalize(clean.Stem))
		}
		resp := base(qaV2Resp{State: "verified_hit", Source: "db_verified", QuestionID: hit.QuestionID,
			RevisionID: hit.RevisionID, AnswerTexts: hit.Texts, ScreenLabels: hit.Labels,
			ReviewStatus: "verified", SaveStatus: "saved",
			Detail: fmt.Sprintf("题库已核验 · 相似度 %.0f%% · %.0fms", hit.Score*100, elapsed()),
			Score:  hit.Score, Confidence: hit.Score})
		resp["matched_stem"] = hit.Question.Stem
		if len(clean.Options) == 0 && len(hit.Question.Options) > 0 {
			resp["options_from_bank"] = true
			resp["options"] = hit.Question.Options
		}
		return resp
	}
	if len(clean.Options) == 0 && (clean.Type == "stem" || clean.Type == "choice" || clean.Type == "multi" || clean.Type == "judge") {
		return base(qaV2Resp{State: "needs_review", Detail: "未匹配到题库，请补充题干或完整选项"})
	}

	// ---------- 3. 待核验：只允许精确复用 ----------
	if row != nil {
		revision := qaV2CurrentRevision(row)
		if asStr(row["status"]) == "pending" && revision != nil &&
			qaV2ReviewStatus(revision) == "pending" && qaV2PendingUsable(row, revision, user) {
			mapped, why := qaV2MapExact(asInt(row["id"]), revision, clean.Options)
			if mapped == nil {
				return base(qaV2Resp{State: "needs_review", Detail: why, QuestionID: asInt(row["id"]),
					RevisionID: asInt(revision["id"]), Source: "db"})
			}
			return base(qaV2Resp{State: "pending_hit", Source: "db_pending", QuestionID: asInt(row["id"]),
				RevisionID:  asInt(revision["id"]),
				AnswerTexts: toStrings(mapped["answer_texts"]), ScreenLabels: toStrings(mapped["screen_labels"]),
				ReviewStatus: "pending", SaveStatus: "saved",
				Detail: "AI 参考 · 待核验", Score: 1.0, Confidence: asFloat(revision["confidence"])})
		}
	}

	// ---------- 4. AI ----------
	unlock := qaV2FingerprintLock(courseID + ":" + fp)
	defer unlock()

	row = queryMap("SELECT * FROM qa_questions_v2 WHERE course_id = ? AND fingerprint = ?", courseID, fp)
	if row != nil {
		revision := qaV2CurrentRevision(row)
		if asStr(row["status"]) == "verified" && revision != nil && qaV2ReviewStatus(revision) == "verified" {
			if mapped, _ := qaV2MapExact(asInt(row["id"]), revision, clean.Options); mapped != nil {
				qaV2CountHit(asInt(row["id"]))
				return base(qaV2Resp{State: "verified_hit", Source: "db_verified", QuestionID: asInt(row["id"]),
					RevisionID:  asInt(revision["id"]),
					AnswerTexts: toStrings(mapped["answer_texts"]), ScreenLabels: toStrings(mapped["screen_labels"]),
					ReviewStatus: "verified", SaveStatus: "saved",
					Detail: fmt.Sprintf("题库已核验 · %.0fms", elapsed()),
					Score:  1.0, Confidence: 1.0})
			}
		}
		if asStr(row["status"]) == "pending" && revision != nil &&
			qaV2ReviewStatus(revision) == "pending" && qaV2PendingUsable(row, revision, user) {
			if mapped, _ := qaV2MapExact(asInt(row["id"]), revision, clean.Options); mapped != nil {
				return base(qaV2Resp{State: "pending_hit", Source: "db_pending", QuestionID: asInt(row["id"]),
					RevisionID:  asInt(revision["id"]),
					AnswerTexts: toStrings(mapped["answer_texts"]), ScreenLabels: toStrings(mapped["screen_labels"]),
					ReviewStatus: "pending", SaveStatus: "saved",
					Detail: "AI 参考 · 待核验", Score: 1.0, Confidence: asFloat(revision["confidence"])})
			}
		}
	}

	model := qaV2TextModel()
	if model == nil {
		return base(qaV2Resp{State: "unavailable", Detail: "后台还没有配置可用的 AI 模型"})
	}

	parsed, errMsg := qaV2AskAI(model, clean)
	if parsed == nil {
		if errMsg == "" {
			errMsg = "模型没有给出可用答案"
		}
		return base(qaV2Resp{State: "unavailable", Detail: errMsg, Retryable: true})
	}

	modelName := asStr(model["model_name"])
	userID := asInt(user["id"])
	saveStatus := "saved"
	var saved map[string]any
	func() {
		defer func() {
			if rec := recover(); rec != nil {
				log.Printf("V2 入库 panic: %v", rec)
				saveStatus = "not_saved"
			}
		}()
		res, err := qaV2PersistAI(courseID, clean, parsed, modelName, userID)
		if err != nil {
			log.Printf("V2 入库失败: %v", err)
			saveStatus = "not_saved"
			qaV2EnqueueOutbox(requestID, courseID, clean, parsed, modelName, userID, err.Error())
			return
		}
		saved = res
	}()

	questionID, revisionID, status := int64(0), int64(0), "pending"
	if saved != nil {
		questionID = asInt(saved["question_id"])
		revisionID = asInt(saved["revision_id"])
		if s := asStr(saved["status"]); s != "" {
			status = s
		}
	}
	detail := "AI 作答 · 本次未保存，稍后会自动补写"
	if saveStatus == "saved" {
		detail = "AI 作答 · 已写入待核验"
	}
	return base(qaV2Resp{State: "ai_answer", Source: "ai", QuestionID: questionID, RevisionID: revisionID,
		AnswerTexts: toStrings(parsed["answer_texts"]), ScreenLabels: toStrings(parsed["labels"]),
		ReviewStatus: status, SaveStatus: saveStatus, Detail: detail,
		Confidence: asFloat(parsed["confidence"])})
}

func toStrings(v any) []string {
	switch x := v.(type) {
	case []string:
		return x
	case []any:
		out := make([]string, 0, len(x))
		for _, item := range x {
			out = append(out, asStr(item))
		}
		return out
	}
	return []string{}
}

func qaV2CountHit(questionID int64) {
	execUpdate("UPDATE qa_questions_v2 SET hit_count = hit_count + 1 WHERE id = ?", questionID)
}

func qaV2PendingUsable(row, revision map[string]any, user User) bool {
	if asInt(revision["reusable"]) == 1 {
		return true
	}
	author := asInt(row["created_by"])
	return author > 0 && author == asInt(user["id"])
}

func qaV2TextModel() map[string]any {
	rows := queryMaps("SELECT * FROM qa_models WHERE enabled = 1 ORDER BY sort ASC, id ASC")
	if len(rows) == 0 {
		return nil
	}
	for _, row := range rows {
		if strings.ToLower(asStr(row["role"])) != "vision" {
			return row
		}
	}
	return rows[0]
}

// ============================================================ 并发合并

var (
	qaV2LocksMu sync.Mutex
	qaV2Locks   = map[string]*sync.Mutex{}
)

func qaV2FingerprintLock(key string) func() {
	qaV2LocksMu.Lock()
	lock, ok := qaV2Locks[key]
	if !ok {
		lock = &sync.Mutex{}
		qaV2Locks[key] = lock
	}
	qaV2LocksMu.Unlock()

	lock.Lock()
	return func() {
		lock.Unlock()
		qaV2LocksMu.Lock()
		if len(qaV2Locks) > 2048 {
			delete(qaV2Locks, key)
		}
		qaV2LocksMu.Unlock()
	}
}

// ============================================================ AI

const qaV2AIJSONHint = "只输出 JSON，不要 markdown 代码块，不要任何前后缀解释。" +
	`格式：{"type":"choice|multi|judge|fill|short","answer_letter":"A",` +
	`"answer_text":"...","explain":"不超过40字","confidence":0.0-1.0}`

func qaV2AskAI(model map[string]any, clean *qaV2Clean) (map[string]any, string) {
	opts := make([]map[string]any, 0, len(clean.Options))
	for _, o := range clean.Options {
		opts = append(opts, map[string]any{"key": o.Label, "text": o.Text})
	}
	prompt := miscQABuildPrompt(clean.Type, clean.Stem, opts)
	if strings.TrimSpace(prompt) == "" {
		lines := []string{}
		for _, o := range clean.Options {
			lines = append(lines, o.Label+". "+o.Text)
		}
		prompt = fmt.Sprintf("题目类型：%s\n题干：%s\n选项：\n%s\n\n%s",
			clean.Type, clean.Stem, strings.Join(lines, "\n"), qaV2AIJSONHint)
	}

	content, errMsg := qaV2CallModelOnce(model, []any{map[string]any{"role": "user", "content": prompt}})
	if content == "" {
		return nil, errMsg
	}
	parsed := miscQAParseAIJSON(content)
	if parsed == nil {
		return nil, "模型没有返回可解析的 JSON"
	}
	return qaV2SanitizeAI(parsed, clean)
}

// qaV2SanitizeAI 把模型输出钉死在给定的临时选项标签上。
func qaV2SanitizeAI(parsed map[string]any, clean *qaV2Clean) (map[string]any, string) {
	qtype := qaV2NormType(parsed["type"])
	if strings.TrimSpace(asStr(parsed["type"])) == "" {
		qtype = qaV2NormType(clean.Type)
	}
	labels := make([]string, 0, len(clean.Options))
	byLabel := map[string]qaV2Option{}
	for _, o := range clean.Options {
		labels = append(labels, o.Label)
		byLabel[o.Label] = o
	}

	rawLetter := strings.ToUpper(strings.TrimSpace(asStr(parsed["answer_letter"])))
	text := strings.TrimSpace(asStr(parsed["answer_text"]))
	confidence := asFloat(parsed["confidence"])
	if confidence < 0 {
		confidence = 0
	}
	if confidence > 1 {
		confidence = 1
	}

	// 「AC」这种没分隔符的多选
	if len([]rune(rawLetter)) > 1 && qaV2AllLetters(rawLetter) && !strings.Contains(rawLetter, ",") && len(labels) > 2 {
		rawLetter = strings.Join(strings.Split(rawLetter, ""), ",")
	}

	chosen := []string{}
	for _, k := range miscQASplitKeys(rawLetter) {
		if _, ok := byLabel[k]; ok {
			chosen = append(chosen, k)
		}
	}

	// 判断题：模型可能给 T/F，映射到「正确/错误」那一项
	if qtype == "judge" && len(labels) == 2 && len(chosen) == 0 {
		want := ""
		switch rawLetter {
		case "T", "TRUE", "对", "正确":
			want = "对"
		case "F", "FALSE", "错", "错误":
			want = "错"
		}
		if want != "" {
			for _, opt := range clean.Options {
				if miscQANormOption(opt.Text, opt.Label) == want {
					chosen = []string{opt.Label}
					break
				}
			}
		}
	}

	// 字母缺失/不合法时，用答案文本反定位（要求最佳明显高于次佳）
	if len(labels) > 0 && len(chosen) == 0 && text != "" {
		type scored struct {
			score float64
			label string
		}
		list := make([]scored, 0, len(clean.Options))
		for _, o := range clean.Options {
			list = append(list, scored{miscQAOptionSimilarity(miscQANormalize(text), miscQANormalize(o.Text)), o.Label})
		}
		sort.SliceStable(list, func(i, j int) bool { return list[i].score > list[j].score })
		if len(list) > 0 && list[0].score >= 0.75 {
			second := 0.0
			if len(list) > 1 {
				second = list[1].score
			}
			if list[0].score >= 0.92 || list[0].score-second >= 0.12 {
				chosen = []string{list[0].label}
			}
		}
	}

	chosen = dedupeStrings(chosen)

	if len(labels) > 0 {
		if len(chosen) == 0 {
			return nil, "模型答案不在给定选项内"
		}
		if qtype == "multi" && len(chosen) < 2 {
			// 多选只给一个也算合法，但降置信，并且不让它进入他人复用池。
			if confidence > 0.49 {
				confidence = 0.49
			}
		}
		texts := make([]string, 0, len(chosen))
		for _, k := range chosen {
			texts = append(texts, byLabel[k].Text)
		}
		return map[string]any{
			"labels":       chosen,
			"answer_texts": texts,
			"confidence":   confidence,
			"explain":      truncateRunes(asStr(parsed["explain"]), 200),
			"type":         qtype,
		}, ""
	}

	// 无选项题（填空/简答）
	if text == "" {
		text = strings.TrimSpace(asStr(parsed["answer_text"]))
	}
	if text == "" {
		return nil, "模型没有给出答案正文"
	}
	return map[string]any{
		"labels":       []string{},
		"answer_texts": []string{text},
		"confidence":   confidence,
		"explain":      truncateRunes(asStr(parsed["explain"]), 200),
		"type":         qtype,
	}, ""
}

func qaV2AllLetters(s string) bool {
	if s == "" {
		return false
	}
	for _, ch := range s {
		if !unicode.IsLetter(ch) {
			return false
		}
	}
	return true
}

func dedupeStrings(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

func qaV2CallModelOnce(model map[string]any, messages []any) (string, string) {
	base := strings.TrimRight(asStr(model["base_url"]), "/")
	key := strings.TrimSpace(asStr(model["api_key"]))
	name := asStr(model["model_name"])
	if base == "" || key == "" {
		return "", "模型未配置 base_url 或 api_key"
	}

	body := map[string]any{
		"model":       name,
		"messages":    messages,
		"stream":      false,
		"max_tokens":  2000,
		"temperature": 0.1,
	}
	raw, _ := json.Marshal(body)

	req, err := http.NewRequest(http.MethodPost, base+"/chat/completions", strings.NewReader(string(raw)))
	if err != nil {
		return "", "AI 调用异常：" + err.Error()
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{Timeout: 45 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		if strings.Contains(err.Error(), "timeout") || strings.Contains(err.Error(), "deadline") {
			return "", "AI 接口超时"
		}
		return "", "AI 调用异常：" + err.Error()
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return "", "AI 返回内容无法解析"
	}
	if resp.StatusCode != 200 {
		return "", fmt.Sprintf("AI 接口返回 HTTP %d", resp.StatusCode)
	}

	var parsed map[string]any
	if json.Unmarshal(data, &parsed) != nil {
		return "", "AI 返回内容无法解析"
	}
	choices, _ := parsed["choices"].([]any)
	content := ""
	if len(choices) > 0 {
		if c, ok := choices[0].(map[string]any); ok {
			if msg, ok := c["message"].(map[string]any); ok {
				content = asStr(msg["content"])
			}
		}
	}
	if strings.TrimSpace(content) == "" {
		return "", "模型没有返回内容"
	}
	return content, ""
}

// ============================================================ 写入

func qaV2PersistAI(courseID string, clean *qaV2Clean, parsed map[string]any, modelName string, userID int64) (map[string]any, error) {
	fp := qaV2Fingerprint(courseID, clean.Type, clean.Stem, clean.Options)
	now := nowMs()
	confidence := asFloat(parsed["confidence"])
	reusable := 0
	if confidence >= 0.5 {
		reusable = 1
	}
	answerTexts := toStrings(parsed["answer_texts"])
	labels := toStrings(parsed["labels"])
	explain := truncateRunes(strings.TrimSpace(asStr(parsed["explain"])), 500)

	row := queryMap("SELECT * FROM qa_questions_v2 WHERE course_id = ? AND fingerprint = ?", courseID, fp)

	if row == nil {
		var createdBy any
		if userID > 0 {
			createdBy = userID
		}
		qid := execSQL("INSERT INTO qa_questions_v2 "+
			"(course_id, type, stem, stem_norm, stem_head, fingerprint, status, "+
			" hit_count, version, created_by, created_at, updated_at) "+
			"VALUES (?,?,?,?,?,?, 'pending', 0, 1, ?, ?, ?)",
			courseID, clean.Type, clean.Stem, miscQANormalize(clean.Stem),
			qaV2Head(qaV2StrictNorm(clean.Stem)), fp, createdBy, now, now)
		if qid == 0 {
			return nil, fmt.Errorf("题目写入失败")
		}

		used := map[string]bool{}
		optionIDs := make([]string, 0, len(clean.Options))
		for i, opt := range clean.Options {
			n := qaV2StrictNorm(opt.Text)
			oid := qaV2OptionID(n, used)
			optionIDs = append(optionIDs, oid)
			execSQL("INSERT INTO qa_options_v2 (question_id, option_id, label, text, norm, sort) VALUES (?,?,?,?,?,?)",
				qid, oid, opt.Label, opt.Text, n, i)
		}

		answerIDs, ok := qaV2LabelsToOptionIDs(clean.Options, optionIDs, labels)
		if !ok {
			return nil, fmt.Errorf("模型答案无法映射到选项")
		}
		rev := execSQL("INSERT INTO qa_answer_revisions "+
			"(question_id, version, answer_option_ids, answer_texts, source, model, "+
			" explain, confidence, reusable, review_status, created_at) VALUES (?,?,?,?,?,?,?,?,?,?,?)",
			qid, 1, qaV2JSON(answerIDs), qaV2JSON(answerTexts), "ai", modelName,
			explain, confidence, reusable, "pending", now)
		execUpdate("UPDATE qa_questions_v2 SET current_revision_id = ?, updated_at = ? WHERE id = ?", rev, now, qid)
		return map[string]any{"question_id": qid, "revision_id": rev, "status": "pending"}, nil
	}

	qid := asInt(row["id"])
	status := asStr(row["status"])
	if status == "" {
		status = "pending"
	}
	if status == "verified" {
		return map[string]any{"question_id": qid, "revision_id": asInt(row["current_revision_id"]), "status": "verified"}, nil
	}

	dbOptions := qaV2LoadOptions(qid)
	byNorm := map[string][]map[string]any{}
	for _, opt := range dbOptions {
		n := asStr(opt["norm"])
		byNorm[n] = append(byNorm[n], opt)
	}

	answerIDs := make([]string, 0, len(labels))
	for _, label := range labels {
		var opt *qaV2Option
		for i := range clean.Options {
			if clean.Options[i].Label == label {
				opt = &clean.Options[i]
				break
			}
		}
		if opt == nil {
			return nil, fmt.Errorf("模型答案标签不存在")
		}
		matches := byNorm[qaV2StrictNorm(opt.Text)]
		if len(matches) != 1 {
			return nil, fmt.Errorf("选项「%s」在题库中无法唯一确定", opt.Text)
		}
		answerIDs = append(answerIDs, asStr(matches[0]["option_id"]))
	}

	current := queryMap("SELECT * FROM qa_answer_revisions WHERE question_id = ? ORDER BY id DESC LIMIT 1", qid)
	same := false
	if current != nil {
		same = sameStringSet(qaV2StringList(current["answer_option_ids"]), answerIDs)
	}
	if same {
		execUpdate("UPDATE qa_questions_v2 SET updated_at = ? WHERE id = ?", now, qid)
		return map[string]any{"question_id": qid, "revision_id": asInt(current["id"]), "status": status}, nil
	}

	version := asInt(row["version"]) + 1
	newStatus := "pending"
	reviewStatus := "pending"
	if current != nil {
		newStatus = "conflict"
		reviewStatus = "conflict"
	}
	rev := execSQL("INSERT INTO qa_answer_revisions "+
		"(question_id, version, answer_option_ids, answer_texts, source, model, "+
		" explain, confidence, reusable, review_status, created_at) VALUES (?,?,?,?,?,?,?,?,?,?,?)",
		qid, version, qaV2JSON(answerIDs), qaV2JSON(answerTexts), "ai", modelName,
		explain, confidence, reusable, reviewStatus, now)
	execUpdate("UPDATE qa_questions_v2 SET status = ?, current_revision_id = ?, version = ?, "+
		"updated_at = ? WHERE id = ?", newStatus, rev, version, now, qid)
	return map[string]any{"question_id": qid, "revision_id": rev, "status": newStatus}, nil
}

func sameStringSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	ca := map[string]int{}
	for _, s := range a {
		ca[s]++
	}
	for _, s := range b {
		ca[s]--
		if ca[s] < 0 {
			return false
		}
	}
	return true
}

func qaV2LabelsToOptionIDs(options []qaV2Option, optionIDs, labels []string) ([]string, bool) {
	byLabel := map[string]string{}
	for i, o := range options {
		if i < len(optionIDs) {
			byLabel[o.Label] = optionIDs[i]
		}
	}
	out := []string{}
	for _, label := range labels {
		oid, ok := byLabel[label]
		if !ok {
			return nil, false
		}
		out = append(out, oid)
	}
	return out, true
}

// qaV2ImportVerified 迁移/人工录入用：直接写入一条 verified 答案。
func qaV2ImportVerified(courseID, qtype, stem string, options []map[string]any, answerLabels []string, source string) (map[string]any, error) {
	qaV2EnsureSchema()

	list := make([]any, 0, len(options))
	for _, o := range options {
		list = append(list, o)
	}
	clean, reason := qaV2ValidateQuestion(qtype, stem, list)
	if clean == nil {
		return nil, fmt.Errorf("%s", reason)
	}

	labels := make([]string, 0, len(answerLabels))
	for _, x := range answerLabels {
		labels = append(labels, strings.ToUpper(asStr(x)))
	}
	byLabel := map[string]qaV2Option{}
	for _, o := range clean.Options {
		byLabel[o.Label] = o
	}
	for _, k := range labels {
		if _, ok := byLabel[k]; !ok {
			return nil, fmt.Errorf("答案不在选项内")
		}
	}

	fp := qaV2Fingerprint(courseID, clean.Type, clean.Stem, clean.Options)
	now := nowMs()

	row := queryMap("SELECT * FROM qa_questions_v2 WHERE course_id = ? AND fingerprint = ?", courseID, fp)
	if row != nil && asStr(row["status"]) == "verified" {
		return map[string]any{"question_id": asInt(row["id"]), "revision_id": asInt(row["current_revision_id"]), "skipped": true}, nil
	}

	var qid int64
	var chosenIDs []string
	if row == nil {
		qid = execSQL("INSERT INTO qa_questions_v2 "+
			"(course_id, type, stem, stem_norm, stem_head, fingerprint, status, "+
			" hit_count, version, created_by, created_at, updated_at) "+
			"VALUES (?,?,?,?,?,?, 'verified', 0, 1, NULL, ?, ?)",
			courseID, clean.Type, clean.Stem, miscQANormalize(clean.Stem),
			qaV2Head(qaV2StrictNorm(clean.Stem)), fp, now, now)
		used := map[string]bool{}
		allIDs := make([]string, 0, len(clean.Options))
		for i, opt := range clean.Options {
			n := qaV2StrictNorm(opt.Text)
			oid := qaV2OptionID(n, used)
			allIDs = append(allIDs, oid)
			execSQL("INSERT INTO qa_options_v2 (question_id, option_id, label, text, norm, sort) VALUES (?,?,?,?,?,?)",
				qid, oid, opt.Label, opt.Text, n, i)
		}
		ids, ok := qaV2LabelsToOptionIDs(clean.Options, allIDs, labels)
		if !ok {
			return nil, fmt.Errorf("答案不在选项内")
		}
		chosenIDs = ids
	} else {
		qid = asInt(row["id"])
		dbOptions := qaV2LoadOptions(qid)
		byNorm := map[string][]map[string]any{}
		for _, opt := range dbOptions {
			n := asStr(opt["norm"])
			byNorm[n] = append(byNorm[n], opt)
		}
		for _, label := range labels {
			n := qaV2StrictNorm(byLabel[label].Text)
			matches := byNorm[n]
			if len(matches) != 1 {
				return nil, fmt.Errorf("选项「%s」在题库中无法唯一确定", byLabel[label].Text)
			}
			chosenIDs = append(chosenIDs, asStr(matches[0]["option_id"]))
		}
		chosenIDs = dedupeStrings(chosenIDs)
	}

	chosenTexts := make([]string, 0, len(labels))
	for _, k := range labels {
		chosenTexts = append(chosenTexts, byLabel[k].Text)
	}
	version := int64(1)
	if row != nil {
		version = asInt(row["version"]) + 1
	}
	if source == "" {
		source = "import"
	}
	rev := execSQL("INSERT INTO qa_answer_revisions "+
		"(question_id, version, answer_option_ids, answer_texts, source, model, "+
		" confidence, reusable, review_status, created_at) VALUES (?,?,?,?,?, '', 1, 1, 'verified', ?)",
		qid, version, qaV2JSON(chosenIDs), qaV2JSON(chosenTexts), source, now)
	execUpdate("UPDATE qa_questions_v2 SET status = 'verified', current_revision_id = ?, "+
		"version = ?, updated_at = ? WHERE id = ?", rev, version, now, qid)
	return map[string]any{"question_id": qid, "revision_id": rev, "skipped": false}, nil
}

// ============================================================ outbox

type qaV2OutboxPayload struct {
	CourseID  string         `json:"course_id"`
	Clean     qaV2Clean      `json:"clean"`
	Parsed    map[string]any `json:"parsed"`
	ModelName string         `json:"model_name"`
	UserID    int64          `json:"user_id"`
	RequestID string         `json:"request_id"`
}

func qaV2EnqueueOutbox(requestID, courseID string, clean *qaV2Clean, parsed map[string]any,
	modelName string, userID int64, errMsg string) {
	if requestID == "" {
		requestID = fmt.Sprintf("auto-%d", nowMs())
	}
	payload := qaV2JSON(qaV2OutboxPayload{
		CourseID: courseID, Clean: *clean, Parsed: parsed,
		ModelName: modelName, UserID: userID, RequestID: requestID,
	})
	if _, err := db.Exec("INSERT OR REPLACE INTO qa_outbox "+
		"(request_id, payload, attempts, last_error, next_attempt, created_at) VALUES (?,?,0,?,?,?)",
		requestID, payload, truncateRunes(errMsg, 300), nowMs()+30_000, nowMs()); err != nil {
		log.Printf("outbox 入队失败: %v", err)
	}
}

func qaV2DrainOutbox(limit int) map[string]int {
	qaV2EnsureSchema()
	if limit < 1 {
		limit = 1
	}
	if limit > 20 {
		limit = 20
	}
	rows := queryMaps("SELECT * FROM qa_outbox WHERE attempts < 5 AND next_attempt <= ? ORDER BY id ASC LIMIT ?",
		nowMs(), limit)

	done, failed := 0, 0
	for _, row := range rows {
		var payload qaV2OutboxPayload
		if err := json.Unmarshal([]byte(asStr(row["payload"])), &payload); err != nil {
			failed++
			attempts := asInt(row["attempts"]) + 1
			execUpdate("UPDATE qa_outbox SET attempts = ?, last_error = ?, next_attempt = ? WHERE id = ?",
				attempts, truncateRunes(err.Error(), 300), nowMs()+60_000*attempts, asInt(row["id"]))
			continue
		}
		clean := payload.Clean
		if _, err := qaV2PersistAI(payload.CourseID, &clean, payload.Parsed, payload.ModelName, payload.UserID); err != nil {
			failed++
			attempts := asInt(row["attempts"]) + 1
			execUpdate("UPDATE qa_outbox SET attempts = ?, last_error = ?, next_attempt = ? WHERE id = ?",
				attempts, truncateRunes(err.Error(), 300), nowMs()+60_000*attempts, asInt(row["id"]))
			continue
		}
		execSQL("DELETE FROM qa_outbox WHERE id = ?", asInt(row["id"]))
		done++
	}
	return map[string]int{"done": done, "failed": failed}
}

// ============================================================ 视觉转录

const qaV2TranscribePrompt = "你是 OCR 转录器，只负责把图片里的题目抄成结构化文本，不要作答。\n" +
	"图片是一道题的截图，可能混着导航栏、按钮、广告、页码、水印，全部忽略。\n\n" +
	"要求：\n" +
	"1. 只输出 JSON，不要 markdown 代码块，不要前后缀解释。\n" +
	"2. 格式：{\"type\":\"choice|multi|judge|fill|short\",\"stem\":\"题干全文\"," +
	"\"options\":[{\"label\":\"A\",\"text\":\"...\"}],\"confidence\":0.0-1.0}\n" +
	"3. stem 与 options 必须逐字抄图里的内容；换行合并成空格，不要改写、不要补全、不要编选项。\n" +
	"4. 选项标签用图里的字母（A/B/C/D）；看不清就按出现顺序补 A、B、C，不要跳号。\n" +
	"5. 判断题没有字母选项时，options 输出两项：A=正确、B=错误。\n" +
	"6. 只看到清晰的题干片段时，stem 照抄可见部分，没有选项时 options 给空数组。图里没有题目时，confidence 给 0，stem 留空。"

func qaV2Transcribe(courseID, image string, user User, modelID string) map[string]any {
	qaV2EnsureSchema()

	course := qaV2GetCourse(courseID)
	if course == nil || asInt(course["enabled"]) == 0 {
		return map[string]any{"state": "unavailable", "detail": "课程不存在或已停用"}
	}
	if !qaV2CanAccess(course, user) {
		return map[string]any{"state": "unavailable", "detail": "没有该课程的访问权限"}
	}
	if image == "" {
		return map[string]any{"state": "unavailable", "detail": "缺少图片"}
	}

	model := miscQAGetVisionModel(modelID)
	if model == nil {
		return map[string]any{"state": "unavailable", "detail": "后台还没有配置可用的视觉模型"}
	}

	messages := []any{map[string]any{
		"role": "user",
		"content": []any{
			map[string]any{"type": "text", "text": qaV2TranscribePrompt},
			map[string]any{"type": "image_url", "image_url": map[string]any{"url": image}},
		},
	}}
	content, errMsg := qaV2CallModelOnce(model, messages)
	if content == "" {
		if errMsg == "" {
			errMsg = "视觉模型没有返回内容"
		}
		return map[string]any{"state": "unavailable", "detail": errMsg}
	}

	parsed := miscQAParseAIJSON(content)
	if parsed == nil {
		return map[string]any{"state": "needs_review", "detail": "视觉模型没有返回可解析的 JSON"}
	}

	qtype := qaV2NormType(parsed["type"])
	stem := asStr(parsed["stem"])
	options := []any{}
	if list, ok := parsed["options"].([]any); ok {
		for i, raw := range list {
			item, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			label := strings.ToUpper(strings.TrimSpace(asStr(item["label"])))
			if label == "" {
				label = strings.ToUpper(strings.TrimSpace(asStr(item["key"])))
			}
			if label == "" {
				label = string(rune('A' + i))
			}
			text := strings.TrimSpace(asStr(item["text"]))
			if text != "" {
				options = append(options, map[string]any{"label": label, "text": text})
			}
		}
	}

	clean, reason := qaV2ValidateLookup(qtype, stem, options)
	if clean == nil {
		return map[string]any{"state": "needs_review", "detail": reason}
	}

	confidence := asFloat(parsed["confidence"])
	if confidence < 0 {
		confidence = 0
	}
	if confidence > 1 {
		confidence = 1
	}
	return map[string]any{
		"state":      "transcribed",
		"type":       clean.Type,
		"stem":       clean.Stem,
		"options":    clean.Options,
		"confidence": confidence,
		"model":      asStr(model["model_name"]),
		"detail":     "",
	}
}

// ============================================================ 反馈

func qaV2Feedback(payload map[string]any, user User) map[string]any {
	qaV2EnsureSchema()

	courseID := strings.TrimSpace(asStr(payload["course_id"]))
	course := qaV2GetCourse(courseID)
	if course == nil || asInt(course["enabled"]) == 0 {
		return map[string]any{"ok": false, "detail": "课程不存在或已停用"}
	}
	if !qaV2CanAccess(course, user) {
		return map[string]any{"ok": false, "detail": "没有该课程的访问权限"}
	}

	qid := asInt(payload["question_id"])
	row := queryMap("SELECT * FROM qa_questions_v2 WHERE id = ? AND course_id = ?", qid, courseID)
	if row == nil {
		return map[string]any{"ok": false, "detail": "题目不存在"}
	}

	kind := strings.ToLower(strings.TrimSpace(asStr(payload["kind"])))
	if kind == "" {
		kind = "wrong"
	}
	if kind != "wrong" && kind != "confirm" {
		return map[string]any{"ok": false, "detail": "反馈类型不合法"}
	}

	revisionID := asInt(payload["revision_id"])
	if revisionID == 0 {
		revisionID = asInt(row["current_revision_id"])
	}

	validIDs := map[string]bool{}
	for _, o := range qaV2LoadOptions(qid) {
		validIDs[asStr(o["option_id"])] = true
	}
	answerIDs := []string{}
	if list, ok := payload["answer_option_ids"].([]any); ok {
		for _, item := range list {
			s := asStr(item)
			if validIDs[s] {
				answerIDs = append(answerIDs, s)
			}
		}
	}

	fid := execSQL("INSERT INTO qa_feedback "+
		"(question_id, revision_id, user_id, kind, answer_option_ids, note, status, created_at) "+
		"VALUES (?,?,?,?,?,?, 'open', ?)",
		qid, revisionID, asInt(user["id"]), kind, qaV2JSON(answerIDs),
		truncateRunes(asStr(payload["note"]), 500), nowMs())

	// 报错立即把题从「已核验」拉回冲突，停止继续扩散错误答案。
	if kind == "wrong" && asStr(row["status"]) == "verified" {
		execUpdate("UPDATE qa_questions_v2 SET status = 'conflict', updated_at = ? WHERE id = ?", nowMs(), qid)
		execUpdate("UPDATE qa_answer_revisions SET review_status = 'conflict' "+
			"WHERE question_id = ? AND review_status = 'verified'", qid)
	}
	return map[string]any{"ok": true, "feedback_id": fid}
}

// ============================================================ 管理端

func qaV2AdminListCourses() []map[string]any {
	qaV2EnsureSchema()
	out := []map[string]any{}
	for _, row := range queryMaps("SELECT * FROM qa_courses ORDER BY sort ASC, id ASC") {
		out = append(out, map[string]any{
			"id":         asStr(row["id"]),
			"name":       asStr(row["name"]),
			"enabled":    asBool(row["enabled"]),
			"visibility": asStr(row["visibility"]),
			"sort":       asInt(row["sort"]),
		})
	}
	return out
}

func qaV2SaveCourse(courseID, name string, enabled bool, visibility string, sortVal int64) error {
	qaV2EnsureSchema()
	cid := strings.TrimSpace(courseID)
	if cid == "" {
		return fmt.Errorf("课程 ID 不能为空")
	}
	if !qaV2CourseIDRe.MatchString(cid) {
		return fmt.Errorf("课程 ID 只能用小写字母、数字、下划线和短横线")
	}
	if visibility != "all" && visibility != "restricted" {
		visibility = "all"
	}
	if strings.TrimSpace(name) == "" {
		name = cid
	}
	enabledVal := 0
	if enabled {
		enabledVal = 1
	}
	if _, err := db.Exec("INSERT INTO qa_courses (id, name, enabled, visibility, sort, created_at, updated_at) "+
		"VALUES (?,?,?,?,?,?,?) "+
		"ON CONFLICT(id) DO UPDATE SET name=excluded.name, enabled=excluded.enabled, "+
		"visibility=excluded.visibility, sort=excluded.sort, updated_at=excluded.updated_at",
		cid, strings.TrimSpace(name), enabledVal, visibility, sortVal, nowMs(), nowMs()); err != nil {
		return err
	}
	return nil
}

func qaV2DeleteCourse(courseID string) map[string]any {
	qaV2EnsureSchema()
	row := queryMap("SELECT COUNT(*) AS c FROM qa_questions_v2 WHERE course_id = ?", courseID)
	count := asInt(row["c"])
	if count > 0 {
		execUpdate("UPDATE qa_courses SET enabled = 0, updated_at = ? WHERE id = ?", nowMs(), courseID)
		return map[string]any{"ok": true, "disabled": true, "questions": count}
	}
	execSQL("DELETE FROM qa_course_grants WHERE course_id = ?", courseID)
	execSQL("DELETE FROM qa_courses WHERE id = ?", courseID)
	return map[string]any{"ok": true, "disabled": false, "questions": 0}
}

func qaV2ListGrants(courseID string) []int64 {
	qaV2EnsureSchema()
	out := []int64{}
	for _, r := range queryMaps("SELECT user_id FROM qa_course_grants WHERE course_id = ? ORDER BY user_id", courseID) {
		out = append(out, asInt(r["user_id"]))
	}
	return out
}

func qaV2SetGrant(courseID string, userID int64, allowed bool) {
	qaV2EnsureSchema()
	if allowed {
		execSQL("INSERT OR IGNORE INTO qa_course_grants (course_id, user_id, created_at) VALUES (?,?,?)",
			courseID, userID, nowMs())
		return
	}
	execSQL("DELETE FROM qa_course_grants WHERE course_id = ? AND user_id = ?", courseID, userID)
}

func qaV2AdminListQuestions(courseID, status string, limit int) []map[string]any {
	qaV2EnsureSchema()

	sql := "SELECT * FROM qa_questions_v2 WHERE 1=1"
	args := []any{}
	if courseID != "" {
		sql += " AND course_id = ?"
		args = append(args, courseID)
	}
	if status != "" {
		sql += " AND status = ?"
		args = append(args, status)
	}
	if limit < 1 {
		limit = 1
	}
	if limit > 500 {
		limit = 500
	}
	sql += " ORDER BY id DESC LIMIT ?"
	args = append(args, limit)

	out := []map[string]any{}
	for _, row := range queryMaps(sql, args...) {
		revision := qaV2CurrentRevision(row)
		options := []map[string]any{}
		for _, o := range qaV2LoadOptions(asInt(row["id"])) {
			options = append(options, map[string]any{
				"option_id": asStr(o["option_id"]),
				"label":     asStr(o["label"]),
				"text":      asStr(o["text"]),
			})
		}
		var rev any
		if revision != nil {
			rev = map[string]any{
				"id":                asInt(revision["id"]),
				"version":           asInt(revision["version"]),
				"answer_option_ids": qaV2JSONList(revision["answer_option_ids"]),
				"answer_texts":      qaV2JSONList(revision["answer_texts"]),
				"source":            asStr(revision["source"]),
				"model":             asStr(revision["model"]),
				"confidence":        asFloat(revision["confidence"]),
				"reusable":          asBool(revision["reusable"]),
				"review_status":     asStr(revision["review_status"]),
				"created_at":        asInt(revision["created_at"]),
			}
		}
		out = append(out, map[string]any{
			"id":         asInt(row["id"]),
			"course_id":  asStr(row["course_id"]),
			"type":       asStr(row["type"]),
			"stem":       asStr(row["stem"]),
			"status":     asStr(row["status"]),
			"hit_count":  asInt(row["hit_count"]),
			"version":    asInt(row["version"]),
			"created_at": asInt(row["created_at"]),
			"options":    options,
			"revision":   rev,
		})
	}
	return out
}

func qaV2ReviewQuestion(questionID int64, status string, adminID int64, revisionID int64, answerOptionIDs any) (map[string]any, error) {
	qaV2EnsureSchema()

	if status != "verified" && status != "conflict" && status != "rejected" {
		return nil, fmt.Errorf("非法状态")
	}
	row := queryMap("SELECT * FROM qa_questions_v2 WHERE id = ?", questionID)
	if row == nil {
		return nil, fmt.Errorf("题目不存在")
	}

	var revision map[string]any
	if revisionID > 0 {
		revision = queryMap("SELECT * FROM qa_answer_revisions WHERE id = ? AND question_id = ?", revisionID, questionID)
	}
	if revision == nil {
		revision = qaV2CurrentRevision(row)
	}

	now := nowMs()

	// 管理员可以顺手改标准答案：按稳定 option_id 重建一条人工 revision。
	if status == "verified" {
		if list, ok := answerOptionIDs.([]any); ok && len(list) > 0 {
			valid := map[string]bool{}
			dbOptions := qaV2LoadOptions(questionID)
			for _, o := range dbOptions {
				valid[asStr(o["option_id"])] = true
			}
			ids := []string{}
			for _, item := range list {
				s := asStr(item)
				if valid[s] {
					ids = append(ids, s)
				}
			}
			if len(ids) == 0 {
				return nil, fmt.Errorf("答案不在选项内")
			}
			texts := []string{}
			for _, o := range dbOptions {
				if containsString(ids, asStr(o["option_id"])) {
					texts = append(texts, asStr(o["text"]))
				}
			}
			version := asInt(row["version"]) + 1
			newRev := execSQL("INSERT INTO qa_answer_revisions "+
				"(question_id, version, answer_option_ids, answer_texts, source, model, "+
				" confidence, reusable, review_status, reviewed_by, reviewed_at, created_at) "+
				"VALUES (?,?,?,?, 'manual', '', 1, 1, 'verified', ?, ?, ?)",
				questionID, version, qaV2JSON(ids), qaV2JSON(texts), adminID, now, now)
			execUpdate("UPDATE qa_questions_v2 SET status = 'verified', current_revision_id = ?, "+
				"version = ?, updated_at = ? WHERE id = ?", newRev, version, now, questionID)
			return map[string]any{"ok": true, "status": "verified", "revision_id": newRev}, nil
		}
	}

	if revision != nil {
		execUpdate("UPDATE qa_answer_revisions SET review_status = ?, reviewed_by = ?, reviewed_at = ? "+
			"WHERE id = ?", status, adminID, now, asInt(revision["id"]))
	}
	execUpdate("UPDATE qa_questions_v2 SET status = ?, updated_at = ? WHERE id = ?", status, now, questionID)

	rid := int64(0)
	if revision != nil {
		rid = asInt(revision["id"])
	}
	return map[string]any{"ok": true, "status": status, "revision_id": rid}, nil
}

func containsString(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}

func qaV2AdminListFeedback(status string, limit int) []map[string]any {
	qaV2EnsureSchema()
	sql := "SELECT f.*, q.course_id, q.stem, q.status AS question_status " +
		"FROM qa_feedback f LEFT JOIN qa_questions_v2 q ON q.id = f.question_id"
	args := []any{}
	if status != "" {
		sql += " WHERE f.status = ?"
		args = append(args, status)
	}
	if limit < 1 {
		limit = 1
	}
	if limit > 500 {
		limit = 500
	}
	sql += " ORDER BY f.id DESC LIMIT ?"
	args = append(args, limit)

	out := []map[string]any{}
	for _, row := range queryMaps(sql, args...) {
		out = append(out, map[string]any{
			"id":              asInt(row["id"]),
			"question_id":     asInt(row["question_id"]),
			"revision_id":     asInt(row["revision_id"]),
			"course_id":       asStr(row["course_id"]),
			"stem":            asStr(row["stem"]),
			"question_status": asStr(row["question_status"]),
			"user_id":         asInt(row["user_id"]),
			"kind":            asStr(row["kind"]),
			"note":            asStr(row["note"]),
			"status":          asStr(row["status"]),
			"created_at":      asInt(row["created_at"]),
		})
	}
	return out
}

func qaV2HandleFeedback(feedbackID int64, action string, adminID int64) (map[string]any, error) {
	qaV2EnsureSchema()
	if action != "resolved" && action != "dismissed" {
		return nil, fmt.Errorf("非法操作")
	}
	execUpdate("UPDATE qa_feedback SET status = ?, handled_by = ?, handled_at = ? WHERE id = ?",
		action, adminID, nowMs(), feedbackID)
	return map[string]any{"ok": true}, nil
}

func qaV2Stats(courseID string) map[string]any {
	qaV2EnsureSchema()

	where := ""
	args := []any{}
	if courseID != "" {
		where = " WHERE course_id = ?"
		args = append(args, courseID)
	}
	count := func(extra string, extraArgs ...any) int64 {
		row := queryMap("SELECT COUNT(*) AS c FROM qa_questions_v2"+where+extra, append(append([]any{}, args...), extraArgs...)...)
		return asInt(row["c"])
	}
	andWhere := " AND"
	if where == "" {
		andWhere = " WHERE"
	}

	total := count("")
	verified := count(andWhere + " status='verified'")
	pending := count(andWhere + " status='pending'")
	conflict := count(andWhere + " status='conflict'")
	hitsRow := queryMap("SELECT IFNULL(SUM(hit_count),0) AS c FROM qa_questions_v2"+where, args...)

	openRow := queryMap("SELECT COUNT(*) AS c FROM qa_feedback WHERE status = 'open'")
	outboxRow := queryMap("SELECT COUNT(*) AS c FROM qa_outbox")

	states := map[string]int64{}
	for _, row := range queryMaps("SELECT state, COUNT(*) AS c FROM qa_resolve_log "+
		"WHERE created_at >= ? GROUP BY state", nowMs()-7*24*3600*1000) {
		states[asStr(row["state"])] = asInt(row["c"])
	}

	return map[string]any{
		"ok":                true,
		"total":             total,
		"verified":          verified,
		"pending":           pending,
		"conflict":          conflict,
		"hits":              asInt(hitsRow["c"]),
		"open_feedback":     asInt(openRow["c"]),
		"resolve_states_7d": states,
		"outbox":            asInt(outboxRow["c"]),
	}
}

// ============================================================ 路由

func registerQAV2Routes(a *App) {
	qaV2EnsureSchema()

	a.mux.HandleFunc("GET /api/v2/qa/courses", func(w http.ResponseWriter, r *http.Request) {
		user, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		okJSON(w, map[string]any{"ok": true, "items": qaV2ListCourses(user)})
	})

	a.mux.HandleFunc("POST /api/v2/qa/resolve", func(w http.ResponseWriter, r *http.Request) {
		user, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		var payload map[string]any
		_ = readJSON(r, &payload)
		if payload == nil {
			payload = map[string]any{}
		}
		okJSON(w, qaV2Resolve(payload, user))
	})

	a.mux.HandleFunc("POST /api/v2/qa/transcribe", func(w http.ResponseWriter, r *http.Request) {
		user, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		var payload map[string]any
		_ = readJSON(r, &payload)
		image := strings.TrimSpace(asStr(payload["image"]))
		if len(image) > 8*1024*1024 {
			fail(w, 413, "图片太大（base64 超过 8MB），客户端应先缩到 1600px 以内")
			return
		}
		if image != "" && !strings.HasPrefix(image, "data:image/") {
			fail(w, 400, "image 必须是 data:image/... 形式")
			return
		}
		okJSON(w, qaV2Transcribe(strings.TrimSpace(asStr(payload["course_id"])), image, user, asStr(payload["model_id"])))
	})

	a.mux.HandleFunc("POST /api/v2/qa/feedback", func(w http.ResponseWriter, r *http.Request) {
		user, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		var payload map[string]any
		_ = readJSON(r, &payload)
		okJSON(w, qaV2Feedback(payload, user))
	})

	// ---------- 管理端 ----------

	a.mux.HandleFunc("GET /api/v2/qa/admin/courses", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		okJSON(w, map[string]any{"ok": true, "items": qaV2AdminListCourses()})
	})

	a.mux.HandleFunc("POST /api/v2/qa/admin/courses", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		var payload map[string]any
		_ = readJSON(r, &payload)
		enabled := true
		if v, ok := payload["enabled"]; ok {
			enabled = asBool(v)
		}
		visibility := strings.TrimSpace(asStr(payload["visibility"]))
		if visibility == "" {
			visibility = "all"
		}
		if err := qaV2SaveCourse(asStr(payload["id"]), asStr(payload["name"]), enabled, visibility, asInt(payload["sort"])); err != nil {
			fail(w, 400, err.Error())
			return
		}
		okJSON(w, map[string]any{"ok": true})
	})

	a.mux.HandleFunc("DELETE /api/v2/qa/admin/courses/{course_id}", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		okJSON(w, qaV2DeleteCourse(r.PathValue("course_id")))
	})

	a.mux.HandleFunc("GET /api/v2/qa/admin/courses/{course_id}/grants", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		okJSON(w, map[string]any{"ok": true, "user_ids": qaV2ListGrants(r.PathValue("course_id"))})
	})

	a.mux.HandleFunc("POST /api/v2/qa/admin/courses/{course_id}/grants", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		var payload map[string]any
		_ = readJSON(r, &payload)
		userID := asInt(payload["user_id"])
		if userID <= 0 {
			fail(w, 400, "user_id 不合法")
			return
		}
		allowed := true
		if v, ok := payload["allowed"]; ok {
			allowed = asBool(v)
		}
		courseID := r.PathValue("course_id")
		qaV2SetGrant(courseID, userID, allowed)
		okJSON(w, map[string]any{"ok": true, "user_ids": qaV2ListGrants(courseID)})
	})

	a.mux.HandleFunc("GET /api/v2/qa/admin/questions", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		limit := 100
		if v := strings.TrimSpace(r.URL.Query().Get("limit")); v != "" {
			if n, err := strconv.Atoi(v); err == nil {
				limit = n
			}
		}
		okJSON(w, map[string]any{"ok": true, "items": qaV2AdminListQuestions(
			strings.TrimSpace(r.URL.Query().Get("course_id")),
			strings.TrimSpace(r.URL.Query().Get("status")), limit)})
	})

	a.mux.HandleFunc("POST /api/v2/qa/admin/questions/{question_id}/review", func(w http.ResponseWriter, r *http.Request) {
		admin, ok := a.requireAdmin(w, r)
		if !ok {
			return
		}
		questionID, err := strconv.ParseInt(r.PathValue("question_id"), 10, 64)
		if err != nil || questionID <= 0 {
			fail(w, 400, "题目 ID 不合法")
			return
		}
		var payload map[string]any
		_ = readJSON(r, &payload)
		result, err := qaV2ReviewQuestion(questionID, strings.TrimSpace(asStr(payload["status"])),
			asInt(admin["id"]), asInt(payload["revision_id"]), payload["answer_option_ids"])
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		okJSON(w, result)
	})

	a.mux.HandleFunc("GET /api/v2/qa/admin/feedback", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		limit := 100
		if v := strings.TrimSpace(r.URL.Query().Get("limit")); v != "" {
			if n, err := strconv.Atoi(v); err == nil {
				limit = n
			}
		}
		okJSON(w, map[string]any{"ok": true, "items": qaV2AdminListFeedback(
			strings.TrimSpace(r.URL.Query().Get("status")), limit)})
	})

	a.mux.HandleFunc("POST /api/v2/qa/admin/feedback/{feedback_id}", func(w http.ResponseWriter, r *http.Request) {
		admin, ok := a.requireAdmin(w, r)
		if !ok {
			return
		}
		feedbackID, err := strconv.ParseInt(r.PathValue("feedback_id"), 10, 64)
		if err != nil || feedbackID <= 0 {
			fail(w, 400, "反馈 ID 不合法")
			return
		}
		var payload map[string]any
		_ = readJSON(r, &payload)
		result, err := qaV2HandleFeedback(feedbackID, strings.TrimSpace(asStr(payload["action"])), asInt(admin["id"]))
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		okJSON(w, result)
	})

	a.mux.HandleFunc("GET /api/v2/qa/admin/stats", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.requireAdmin(w, r); !ok {
			return
		}
		okJSON(w, qaV2Stats(strings.TrimSpace(r.URL.Query().Get("course_id"))))
	})
}
