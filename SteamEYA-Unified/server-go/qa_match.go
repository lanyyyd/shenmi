package main

import (
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// 匹配时可以去掉空位、疑问词和排版，但不改变入库指纹和题目原文。
func qaV2CoreStem(text string) string {
	rs := []rune(qaV2StrictNorm(text))
	var b strings.Builder
	for i, r := range rs {
		decimal := r == '.' && i > 0 && i+1 < len(rs) && unicode.IsDigit(rs[i-1]) && unicode.IsDigit(rs[i+1])
		if decimal || unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("+*/%=<>≤≥≠×÷^°−-", r) {
			b.WriteRune(r)
		}
	}
	const why = "\x01why\x01"
	s := strings.ReplaceAll(b.String(), "为什么", why)
	for _, w := range qaV2QuestionStopWords {
		s = strings.ReplaceAll(s, w, "")
	}
	s = strings.ReplaceAll(s, why, "为什么")
	return strings.ReplaceAll(s, "以下", "下列")
}

var qaV2GenericRe = regexp.MustCompile(`下列|以下|有关|关于|说法|描述|选项|其中|正确|错误|的是|属于|可以|执行|命令|请选择|选择|判断|内容|包括|问题|回答|简述`)

// 题干片段必须含具体信息，避免“下列说法正确的是”一类套话命中一批题。
func qaV2Distinctive(s string) bool {
	return utf8.RuneCountInString(s) >= 4 && utf8.RuneCountInString(qaV2GenericRe.ReplaceAllString(s, "")) >= 2
}

// 计算短查询与原题任意连续区域的最小编辑距离，不对缺失的前后文扣分。
// 首行全为零，末行取最小值。只保留最近两行。
func qaV2LocalDistance(query, stored []rune) int {
	prev, next := make([]int, len(stored)+1), make([]int, len(stored)+1)
	for i, a := range query {
		next[0] = i + 1
		for j, b := range stored {
			cost := 0
			if a != b {
				cost = 1
			}
			next[j+1] = min(prev[j]+cost, prev[j+1]+1, next[j]+1)
		}
		prev, next = next, prev
	}
	d := len(query)
	for _, v := range prev {
		d = min(d, v)
	}
	return d
}

// 查询覆盖优先。若多个原题都包含该片段，覆盖原题比例更高的排前面。
func qaV2CoreSim(query, stored string) float64 {
	if query == "" || stored == "" {
		return 0
	}
	if query == stored {
		return 1
	}
	n, m := utf8.RuneCountInString(query), utf8.RuneCountInString(stored)
	coverage := min(1.0, float64(n)/float64(m))
	if strings.Contains(stored, query) && qaV2Distinctive(query) {
		return 0.88 + 0.10*coverage
	}
	// 保留整题 Dice 比对。较短的片段允许少量 OCR 错字，先用连续字串筛掉无关题。
	var score float64
	if min(n, m)*2 >= max(n, m) {
		score = miscQADice(query, stored)
	}
	if n > 256 || n > m+max(2, n/5) {
		return score
	}
	if n < 9 || !qaV2Distinctive(query) {
		if m <= n+2 {
			score = max(score, 1-float64(miscQALev(query, stored))/float64(max(n, m)))
		}
		return score
	}
	q := []rune(query)
	width := n / 3
	for i := 0; i < 3; i++ {
		if strings.Contains(stored, string(q[i*width:(i+1)*width])) {
			ratio := 1 - float64(qaV2LocalDistance(q, []rune(stored)))/float64(n)
			if ratio >= 0.88 {
				score = max(score, 0.80+0.08*coverage+0.08*ratio)
			}
			break
		}
	}
	return score
}

type qaV2Match struct {
	QuestionID int64
	RevisionID int64
	CourseID   string
	Question   qaV2Clean // 原题题干；有屏幕选项时使用屏幕顺序
	Labels     []string
	Texts      []string
	Explain    string
	Score      float64
	Pending    bool
	Verified   bool
	Exact      bool
	Partial    bool
}

func qaV2SortMatches(hits []*qaV2Match) {
	sort.Slice(hits, func(i, j int) bool {
		a, b := hits[i], hits[j]
		if a.Score != b.Score {
			return a.Score > b.Score
		}
		if a.Verified != b.Verified {
			return a.Verified
		}
		if a.Exact != b.Exact {
			return a.Exact
		}
		return a.QuestionID < b.QuestionID
	})
}

func qaV2CompatibleType(clean *qaV2Clean, kind string, chat bool) bool {
	if clean.Type == kind {
		return true
	}
	if len(clean.Options) == 0 && (clean.Type == "stem" || clean.Type == "fill" || clean.Type == "short") {
		return true // 自动识别的无选项题可能是任何题型
	}
	return chat && (clean.Type == "choice" || clean.Type == "multi") && (kind == "choice" || kind == "multi")
}

// 未提供选项时恢复题库选项；提供了选项就必须能安全地映射到这一次的顺序。
func qaV2MatchOptions(row map[string]any, screen []qaV2Option) ([]qaV2Option, map[string]any, float64) {
	dbOptions := qaV2LoadOptions(asInt(row["id"]))
	stored := make([]qaV2Option, 0, len(dbOptions))
	for _, o := range dbOptions {
		stored = append(stored, qaV2Option{Label: asStr(o["label"]), Text: asStr(o["text"]), Norm: asStr(o["norm"])})
	}
	if len(screen) == 0 {
		mapped, _ := qaV2MapExactRows(dbOptions, row, stored)
		return stored, mapped, 1
	}
	if len(stored) != len(screen) {
		return nil, nil, 0
	}
	dbNorms := make([]string, len(stored))
	screenNorms := make([]string, len(screen))
	sameOrder := true
	for i, o := range screen {
		dbNorms[i] = stored[i].Norm
		screenNorms[i] = qaV2StrictNorm(o.Text)
		if screenNorms[i] == "" || dbNorms[i] == "" {
			return nil, nil, 0
		}
		if screenNorms[i] != dbNorms[i] {
			sameOrder = false
		}
	}
	if sameOrder {
		mapped, _ := qaV2MapExactRows(dbOptions, row, screen)
		return screen, mapped, 1
	}
	if qaV2Fragile(stored) || qaV2Fragile(screen) {
		return nil, nil, 0
	}
	// 同一组选项换序时直接按文本身份映射，避免相近但不同的选项被
	// 模糊分配误判为歧义，也无需枚举所有排列。
	left, right := slices.Clone(dbNorms), slices.Clone(screenNorms)
	slices.Sort(left)
	slices.Sort(right)
	if slices.Equal(left, right) {
		mapped, _ := qaV2MapExactRows(dbOptions, row, screen)
		return screen, mapped, 1
	}
	assignment, avg, sim, ranked := qaV2AssignOptions(dbNorms, screenNorms)
	if assignment == nil {
		return nil, nil, 0
	}
	for i, j := range assignment {
		if qaV2CriticalConflict(dbNorms[i], screenNorms[j]) {
			return nil, nil, 0
		}
	}
	mapped, _ := qaV2MapFuzzy(dbOptions, row, screen, assignment, sim, ranked)
	return screen, mapped, avg
}

// 题库规模为每科数百题。扫描本课程的有效版本，不依赖相同题头、最近 80 条或首个命中。
// 先批量读取版本和变体，只有通过题干门槛的少数题才需要加载选项。
func qaV2RankMatches(courseID string, clean *qaV2Clean, opts qaFuzzyOpts) []*qaV2Match {
	query := qaV2CoreStem(clean.Stem)
	fp := qaV2Fingerprint(courseID, clean.Type, clean.Stem, clean.Options)
	rows := queryMaps(`SELECT q.id,q.type,q.stem,q.status,q.fingerprint,r.id AS revision_id,
                r.answer_option_ids,r.answer_texts,r.explain
            FROM qa_questions_v2 q JOIN qa_answer_revisions r
              ON r.question_id=q.id AND r.id=COALESCE(NULLIF(q.current_revision_id,0),
                 (SELECT max(id) FROM qa_answer_revisions WHERE question_id=q.id))
            WHERE q.course_id=? AND ((q.status='verified' AND r.review_status='verified')
                OR (? AND q.status='pending' AND r.review_status='pending' AND r.reusable=1))`, courseID, opts.AllowPending)
	variants := map[int64][]string{}
	for _, v := range queryMaps(`SELECT v.question_id,v.stem_norm FROM qa_variants_v2 v
        JOIN qa_questions_v2 q ON q.id=v.question_id WHERE q.course_id=?`, courseID) {
		id := asInt(v["question_id"])
		variants[id] = append(variants[id], asStr(v["stem_norm"]))
	}
	var hits []*qaV2Match
	for _, row := range rows {
		kind := asStr(row["type"])
		if !qaV2CompatibleType(clean, kind, opts.Chat) {
			continue
		}
		id, stem := asInt(row["id"]), asStr(row["stem"])
		exact := asStr(row["fingerprint"]) == fp
		core := qaV2CoreStem(stem)
		stemSim := 1.0
		if !exact {
			if query == "" || core == "" || qaV2CriticalConflict(query, core) {
				continue
			}
			if len(clean.Options) == 0 && query != core && !qaV2Distinctive(query) {
				continue
			}
			stemSim = qaV2CoreSim(query, core)
			for _, v := range variants[id] {
				if stemSim >= 0.98 {
					break
				}
				// 旧的短变体不能把一次片段查询升级成整题命中。
				if 5*utf8.RuneCountInString(v) < 4*utf8.RuneCountInString(core) {
					continue
				}
				stemSim = max(stemSim, min(0.98, qaV2CoreSim(query, qaV2CoreStem(v))))
			}
			if stemSim < opts.MinStemSim || 0.7*stemSim+0.3 < opts.MinScore {
				continue
			}
		}
		options, mapped, optScore := qaV2MatchOptions(row, clean.Options)
		if mapped == nil {
			continue
		}
		score := 0.7*stemSim + 0.3*optScore
		if !exact && score < opts.MinScore {
			continue
		}
		verified := asStr(row["status"]) == "verified"
		hits = append(hits, &qaV2Match{
			QuestionID: id, RevisionID: asInt(row["revision_id"]), CourseID: courseID,
			Question: qaV2Clean{Type: kind, Stem: stem, Options: options},
			Labels:   toStrings(mapped["screen_labels"]), Texts: toStrings(mapped["answer_texts"]),
			Explain: strings.TrimSpace(asStr(row["explain"])), Score: score, Verified: verified, Pending: !verified,
			Exact: exact, Partial: utf8.RuneCountInString(query) < utf8.RuneCountInString(core),
		})
	}
	qaV2SortMatches(hits)
	return hits
}
