package core

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// How Claude Code's transcripts are read.

func claudeTurns(b []byte) []ChatTurn {
	var turns []ChatTurn
	for _, l := range bytes.Split(b, []byte("\n")) {
		var e struct {
			Type      string `json:"type"`
			At        string `json:"timestamp"`
			Meta      bool   `json:"isMeta"`
			Sidechain bool   `json:"isSidechain"`
			Compact   bool   `json:"isCompactSummary"`
			Message   struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(l, &e) != nil || (e.Type != "user" && e.Type != "assistant") || e.Meta || e.Sidechain || e.Compact {
			continue
		}
		var texts []string
		var s string
		var parts []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(e.Message.Content, &s) == nil {
			texts = append(texts, s)
		} else if json.Unmarshal(e.Message.Content, &parts) == nil {
			for _, p := range parts {
				if p.Type == "text" && p.Text != "" {
					texts = append(texts, p.Text)
				}
			}
		}
		for _, t := range texts {
			if strings.TrimSpace(t) == "" || (e.Type == "user" && injected.MatchString(t)) {
				continue
			}
			turns = append(turns, ChatTurn{Role: e.Type, Text: strings.TrimSpace(t), At: e.At})
		}
	}
	return turns
}

func claudeRecord(sid string) string { return claudeTranscriptIn("", sid) }

// claudeTitle: the last /rename record in the transcript. A transcript with
// none was never renamed.
var claudeTitle = &cliTitle{
	where: func(sid string) (string, []byte) {
		return claudeTranscriptIn("", sid), []byte(`"type":"custom-title"`)
	},
	read: func(line []byte, sid string) (string, bool) {
		var e struct {
			Type    string `json:"type"`
			Session string `json:"sessionId"`
			Custom  string `json:"customTitle"`
		}
		ok := json.Unmarshal(line, &e) == nil && e.Type == "custom-title" && (e.Session == "" || e.Session == sid)
		return e.Custom, ok
	},
	noneIsUntitled: true,
}

// claudeSubagents: the transcripts in a session's subagents folder.
func claudeSubagents(s *Session, add func(id, path string)) {
	files, _ := filepath.Glob(filepath.Join(strings.TrimSuffix(s.path, ".jsonl"), "subagents", "*.jsonl"))
	for _, f := range files {
		add(strings.TrimSuffix(filepath.Base(f), ".jsonl"), f)
	}
}

func claudeModelNamed(e *modelRecord) string {
	if e.Type == "assistant" && e.Message.Model != "<synthetic>" {
		return e.Message.Model
	}
	return ""
}

func claudeRecordID(path string) string {
	return strings.TrimSuffix(filepath.Base(path), ".jsonl")
}

// claudeActivity reads a Claude Code transcript's tail: its title, the last
// prompt the user typed and the first line of the last text reply.
func claudeActivity(path string) Activity {
	var a Activity
	for _, l := range bytes.Split(tail(path, 512<<10), []byte("\n")) {
		var e struct {
			Type       string `json:"type"`
			AITitle    string `json:"aiTitle"`
			LastPrompt string `json:"lastPrompt"`
			Message    struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(l, &e) != nil {
			continue
		}
		switch e.Type {
		case "ai-title":
			a.Title = oneLine(e.AITitle)
		case "last-prompt":
			if t := oneLine(e.LastPrompt); t != "" {
				a.LastPrompt = t
			}
		case "user":
			var s string
			if json.Unmarshal(e.Message.Content, &s) == nil {
				if t := oneLine(s); t != "" && !strings.HasPrefix(t, "<") {
					a.LastPrompt = t
				}
			}
		case "assistant":
			var parts []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			}
			if json.Unmarshal(e.Message.Content, &parts) == nil {
				for _, p := range parts {
					if p.Type == "text" {
						if t := oneLine(p.Text); t != "" {
							a.LastReply = t
						}
					}
				}
			}
		}
	}
	a.LastActive = modTime(path)
	return a
}

// localRecord marks Claude Code user records that are no prompt: a local
// command, its output, and notes the CLI adds.
var localRecord = []string{"<command-name>", "<command-message>", "<command-args>", "<local-command-", "<bash-input>", "<bash-stdout>", "<bash-stderr>", "<task-notification>", "<system-reminder>"}

func claudeTurnLine(t *transcript, e *turnRecord, held bool) {
	switch e.Type {
	case "user":
		// A prompt is a string, or text parts; a tool result is neither.
		var s string
		var parts []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(e.Message.Content, &s) != nil {
			if json.Unmarshal(e.Message.Content, &parts) != nil {
				return
			}
			for _, p := range parts {
				if p.Type == "text" {
					s += p.Text
				}
			}
			if s == "" {
				// A tool result: what Claude wrote before it was not the answer.
				t.reply, t.msgID = nil, ""
				return
			}
		}
		if strings.HasPrefix(strings.TrimSpace(s), "[Request interrupted") {
			t.end("interrupted")
			return
		}
		// A compaction summary, a local command and its output are user
		// records too, and no turn follows them.
		if e.Meta || e.Compact {
			return
		}
		for _, l := range localRecord {
			if strings.HasPrefix(strings.TrimSpace(s), l) {
				return
			}
		}
		if !held {
			t.begin()
			t.prompt(s)
		}
	case "assistant":
		// Claude writes only inside a turn. With none open, a turn began
		// that no prompt record announced: a slash command started it.
		if (!t.started || t.ended) && !held {
			t.begin()
		}
		var parts []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(e.Message.Content, &parts) == nil {
			for _, p := range parts {
				if p.Type != "text" {
					continue
				}
				// The answer is the last message, not earlier commentary.
				if e.Message.ID != t.msgID {
					t.reply, t.msgID = nil, e.Message.ID
				}
				t.say(p.Text)
			}
		}
	case "system":
		if e.Subtype == "turn_duration" {
			t.end("done")
		}
	}
}

// claudeReport is what Claude Code itself says of one of its processes.
func claudeReport(pid int) *HostSession {
	list, _ := claudeSessionsOf(pid)
	for _, s := range list {
		if s.PID == pid {
			return s
		}
	}
	return nil
}

// claudeRecordOf: the file of the session ID Claude Code reports for the
// process.
func claudeRecordOf(_, _ string, pid int, _ time.Time) string {
	if s := claudeReport(pid); s != nil {
		return s.Transcript
	}
	return ""
}

func claudeOrigin(sid, _ string) (cwd string, ok bool) {
	t := claudeTranscriptIn("", sid)
	if t == "" {
		return "", false
	}
	f, err := os.Open(t)
	if err == nil {
		defer f.Close()
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1<<20), 8<<20)
		for i := 0; i < 200 && sc.Scan(); i++ {
			var e struct {
				Cwd string `json:"cwd"`
			}
			if json.Unmarshal(sc.Bytes(), &e) == nil && e.Cwd != "" {
				return e.Cwd, true
			}
		}
	}
	return "", true
}

// claudeUsage reads the tokens of a transcript.
var claudeUsage = &cliUsage{
	meta: claudeUsageMeta, event: claudeUsageEvent,
	id: func(path string) string {
		if id := recordBase(path); IsSessionID(id) {
			return id
		}
		return ""
	},
	places: func(*LaunchConfig) (out [][2]string) {
		for _, d := range append([]string{DefaultClaudeDir()}, claudeConfigDirs(false, &processTable{})...) {
			out = append(out, [2]string{d, "projects"})
		}
		return out
	},
}

// claudeUsageMeta takes the session's facts. It reports whether the record is
// another session's.
func claudeUsageMeta(u *usageRead, e *usageRecord) bool {
	if e.SessionID != "" && e.SessionID != u.expected {
		return true
	}
	u.s.ID = u.expected
	if e.Entrypoint == "cli" {
		u.s.Launcher = u.s.Tool
	}
	if e.Type == "custom-title" && ValidTitle(e.CustomTitle) {
		u.s.Name = e.CustomTitle
	}
	if u.s.Folder == "" {
		u.s.Folder = e.Cwd
	}
	return false
}

// claudeUsageEvent fills in a point of use and reports whether there is one.
// Claude stores incremental message usage. Duplicate message IDs can be
// streamed snapshots, so keep only the last usage for each assistant message.
func claudeUsageEvent(u *usageRead, e *usageRecord, p *usagePoint) bool {
	switch e.Type {
	case "user":
		if e.IsMeta || e.IsCompactSummary || !userTurn(e.Message.Content) {
			return false
		}
		p.turn = true
	case "assistant":
		if e.Message.Model != "" {
			u.model = usageModel(e.Message.Model)
			p.model = u.model
		}
		if used := e.Message.Usage; used != nil {
			p.uncached, p.cacheRead, p.cacheCreate, p.output = used.Input, used.CacheRead, used.CacheCreate, used.Output
			if used.Input != nil && used.CacheCreate != nil && used.CacheRead != nil {
				n := *used.Input + *used.CacheCreate + *used.CacheRead
				p.input, p.context = &n, &n
			}
			if id := e.Message.ID; id != "" {
				if i, ok := u.messages[id]; ok {
					u.points[i] = *p
					return false
				}
				u.messages[id] = len(u.points)
			}
		} else {
			u.s.Partial = true
		}
		// The first response supplies the model for its initiating turn.
		if i := len(u.points) - 1; i >= 0 && u.points[i].turn {
			u.points[i].model = u.model
		}
	case "system":
		if !strings.Contains(string(u.line), `"compact_boundary"`) {
			return false
		}
		p.reset = true
	default:
		return false
	}
	return true
}

func userTurn(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	if raw[0] == '"' {
		return true
	}
	var blocks []struct{ Type string }
	if json.Unmarshal(raw, &blocks) != nil {
		return false
	}
	for _, b := range blocks {
		if b.Type == "text" || b.Type == "image" {
			return true
		}
	}
	return false
}
