package main

import (
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Only provider-authored *public summaries* may enter this channel. For the
// OpenRouter Chat Completions adapter see:
// https://openrouter.ai/docs/guides/best-practices/reasoning-tokens
// Raw reasoning.text, encrypted traces, tool payloads, reasoning_content and
// similarly named arbitrary fields are deliberately not supported.
const aiSummaryLimit = 8192
const aiMaxSnapshots = 128
const aiMaxSnapshotBody = 256 << 10

type aiPublicThinking struct {
	Text       string `json:"text"`
	DurationMs int64  `json:"durationMs"`
	Truncated  bool   `json:"truncated"`
	Status     string `json:"status"`
}

func aiModelThinkingModes(v any) map[string]any {
	result := map[string]any{}
	modes, _ := v.(map[string]any)
	for id, raw := range modes {
		id = strings.TrimSpace(id)
		mode, _ := raw.(string)
		if id != "" && len(id) <= 256 && (mode == "off" || mode == "public_summary" || mode == "openrouter_summary") {
			result[id] = mode
		}
	}
	return result
}
func aiThinkingMode(cfg map[string]any, model string, private bool) string {
	if !aiBool(cfg["thinking_display_enabled"]) || (!private && !aiBool(cfg["thinking_group_enabled"])) {
		return "off"
	}
	m, _ := cfg["thinking_model_modes"].(map[string]any)
	switch m[model] {
	case "off":
		return "off"
	case "openrouter_summary":
		return "openrouter_summary"
	}
	return "public_summary"
}
func aiPublicSummary(msg map[string]any) string {
	// Whitelist strings; never stringify arbitrary provider objects.
	var b strings.Builder
	if details, ok := msg["reasoning_details"].([]any); ok {
		for _, d := range details {
			m, _ := d.(map[string]any)
			if t, _ := m["type"].(string); t == "reasoning.summary" {
				if s, ok := m["summary"].(string); ok {
					b.WriteString(s)
				}
			}
		}
	}
	if b.Len() > 0 {
		return b.String()
	}
	s, _ := msg["reasoning_summary"].(string)
	return s
}

func aiAnswerText(msg map[string]any) string {
	if s, ok := msg["content"].(string); ok {
		return s
	}
	var b strings.Builder
	if parts, ok := msg["content"].([]any); ok {
		for _, p := range parts {
			m, _ := p.(map[string]any)
			if typ, _ := m["type"].(string); typ == "text" || typ == "output_text" {
				s, _ := m["text"].(string)
				b.WriteString(s)
			}
		}
	}
	return b.String()
}

// Strip inline private <think> regions rather than mislabelling them a public
// summary or leaking them into the answer. Retain at most a partial delimiter
// between chunks, never the discarded text itself.
type aiPublicTextFilter struct {
	pending string
	depth   int
}

func (f *aiPublicTextFilter) write(chunk string, final bool) string {
	s := f.pending + chunk
	f.pending = ""
	var out strings.Builder
	for len(s) > 0 {
		i := strings.IndexByte(s, '<')
		if i < 0 {
			if f.depth == 0 {
				out.WriteString(s)
			}
			break
		}
		if f.depth == 0 {
			out.WriteString(s[:i])
		}
		s = s[i:]
		prefix := s
		if len(prefix) > len("</think>") {
			prefix = prefix[:len("</think>")]
		}
		lower := strings.ToLower(prefix)
		switch {
		case strings.HasPrefix(lower, "<think>"):
			f.depth++
			s = s[len("<think>"):]
		case strings.HasPrefix(lower, "</think>"):
			if f.depth > 0 {
				f.depth--
			}
			s = s[len("</think>"):]
		case !final && (strings.HasPrefix("<think>", lower) || strings.HasPrefix("</think>", lower)):
			f.pending = s
			return out.String()
		default:
			if f.depth == 0 {
				out.WriteByte('<')
			}
			s = s[1:]
		}
	}
	return out.String()
}

// One provider goroutine is the sole writer per stream. The registry lock
// protects short, in-memory snapshot operations, never websocket writes or DB.
type aiLiveRegistry struct {
	mu   sync.Mutex
	byID map[string]*aiLive
}
type aiLive struct {
	id, room, name, avatar  string
	bot, target             int64
	started                 time.Time
	seq                     int64
	summary, body           strings.Builder
	summaryRunes            int
	truncated, bodyOverflow bool
	status                  string
	duration                int64
}

func (l *aiLive) meta(phase string) map[string]any {
	var to any
	if l.target > 0 {
		to = l.target
	}
	return map[string]any{"type": "ai_stream", "phase": phase, "streamId": l.id, "seq": l.seq, "room": l.room, "fromId": l.bot, "fromName": l.name, "fromAvatar": l.avatar, "toId": to, "createdAt": l.started.UnixMilli(), "startedAt": l.started.UnixMilli()}
}
func (l *aiLive) summaryInfo() *aiPublicThinking {
	if l.summary.Len() == 0 {
		return nil
	}
	d := l.duration
	if l.status == "streaming" {
		d = time.Since(l.started).Milliseconds()
	}
	return &aiPublicThinking{Text: l.summary.String(), DurationMs: d, Truncated: l.truncated, Status: l.status}
}
func (l *aiLive) appendSummary(s string) string {
	if l.status != "streaming" || l.truncated {
		return ""
	}
	left := aiSummaryLimit - l.summaryRunes
	idx := 0
	for idx < len(s) && left > 0 {
		_, n := utf8.DecodeRuneInString(s[idx:])
		idx += n
		left--
		l.summaryRunes++
	}
	if idx < len(s) {
		l.truncated = true
	}
	s = s[:idx]
	l.summary.WriteString(s)
	return s
}
func (r *aiLiveRegistry) start(l *aiLive) map[string]any {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.byID == nil {
		r.byID = map[string]*aiLive{}
	}
	if len(r.byID) < aiMaxSnapshots {
		r.byID[l.id] = l
	}
	l.seq = 1
	l.status = "streaming"
	return l.meta("start")
}
func (r *aiLiveRegistry) remove(l *aiLive) { r.mu.Lock(); delete(r.byID, l.id); r.mu.Unlock() }
func (r *aiLiveRegistry) frame(l *aiLive, phase, text, status string, truncated bool) map[string]any {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch phase {
	case "thinking":
		clipped := l.appendSummary(text)
		if clipped == "" && !truncated {
			return nil
		}
		text = clipped
		l.truncated = l.truncated || truncated
	case "thinking_end":
		l.status = status
		l.duration = time.Since(l.started).Milliseconds()
		if l.summary.Len() == 0 {
			return nil
		}
	case "delta":
		if !l.bodyOverflow && l.body.Len()+len(text) <= aiMaxSnapshotBody {
			l.body.WriteString(text)
		} else {
			l.bodyOverflow = true
		}
	case "error":
		l.status = "interrupted"
		if l.duration == 0 {
			l.duration = time.Since(l.started).Milliseconds()
		}
	}
	l.seq++
	out := l.meta(phase)
	if phase == "thinking" || phase == "thinking_end" {
		out["durationMs"] = time.Since(l.started).Milliseconds()
		out["truncated"] = l.truncated
		out["status"] = l.status
	}
	if text != "" {
		out["text"] = text
	}
	return out
}
func (r *aiLiveRegistry) snapshots(uid int64) []map[string]any {
	r.mu.Lock()
	defer r.mu.Unlock()
	var frames []map[string]any
	for _, l := range r.byID {
		if uid == 0 || l.bodyOverflow || (l.target != 0 && l.target != uid) || !chatInRoom(uid, l.room) {
			continue
		}
		m := l.meta("snapshot")
		m["text"] = l.body.String()
		if x := l.summaryInfo(); x != nil {
			m["thinking"] = x
			m["durationMs"] = x.DurationMs
		}
		frames = append(frames, m)
	}
	return frames
}
