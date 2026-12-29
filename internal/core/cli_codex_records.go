package core

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// How Codex's rollouts are read.

// codexTurns reads Codex's user and agent messages; builds that record them
// only as response items are read from those.
func codexTurns(b []byte) []ChatTurn {
	var events, items []ChatTurn
	for _, l := range bytes.Split(b, []byte("\n")) {
		var e struct {
			Type    string `json:"type"`
			At      string `json:"timestamp"`
			Payload struct {
				Type    string `json:"type"`
				Role    string `json:"role"`
				Message string `json:"message"`
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			} `json:"payload"`
		}
		if json.Unmarshal(l, &e) != nil {
			continue
		}
		add := func(list *[]ChatTurn, role, text string) {
			if text = strings.TrimSpace(text); text != "" && !(role == "user" && injected.MatchString(text)) {
				*list = append(*list, ChatTurn{Role: role, Text: text, At: e.At})
			}
		}
		switch {
		case e.Type == "event_msg" && e.Payload.Type == "user_message":
			add(&events, "user", e.Payload.Message)
		case e.Type == "event_msg" && e.Payload.Type == "agent_message":
			add(&events, "assistant", e.Payload.Message)
		case e.Type == "response_item" && e.Payload.Type == "message":
			for _, c := range e.Payload.Content {
				switch {
				case e.Payload.Role == "user" && c.Type == "input_text":
					add(&items, "user", c.Text)
				case e.Payload.Role == "assistant" && c.Type == "output_text":
					add(&items, "assistant", c.Text)
				}
			}
		}
	}
	if len(events) > 0 {
		return events
	}
	return items
}

// codexHome is $CODEX_HOME, else ~/.codex.
func codexHome() string {
	if h := os.Getenv("CODEX_HOME"); h != "" {
		return h
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".codex")
}

// codexRecord finds a thread's rollout in the default Codex home.
func codexRecord(sid string) string { return codexRecordIn(codexHome(), sid) }

func codexRecordIn(home, sid string) string {
	if m := codexRollouts(filepath.Join(home, "sessions"), "-"+sid+".jsonl"); len(m) > 0 {
		return m[0]
	}
	return ""
}

// codexRollouts are the rollout files with a suffix under a sessions folder,
// which has one folder for each year, month and day.
func codexRollouts(root, suffix string) (files []string) {
	for _, y := range dirNames(root) {
		for _, m := range dirNames(filepath.Join(root, y)) {
			for _, d := range dirNames(filepath.Join(root, y, m)) {
				day := filepath.Join(root, y, m, d)
				for _, f := range dirNames(day) {
					if strings.HasPrefix(f, "rollout-") && strings.HasSuffix(f, suffix) {
						files = append(files, filepath.Join(day, f))
					}
				}
			}
		}
	}
	return files
}

// codexTitle: the last thread name in the session index. Codex indexes a
// thread by itself, so no entry means not known yet.
var codexTitle = &cliTitle{
	where: func(sid string) (string, []byte) {
		return filepath.Join(codexHome(), "session_index.jsonl"), []byte(`"id":"` + sid + `"`)
	},
	read: func(line []byte, sid string) (string, bool) {
		var e struct {
			ID         string `json:"id"`
			ThreadName string `json:"thread_name"`
		}
		ok := json.Unmarshal(line, &e) == nil && e.ID == sid
		return e.ThreadName, ok
	},
}

// codexSubagents: the threads that name it as their parent.
func codexSubagents(s *Session, add func(id, path string)) {
	// A subagent thread is filed by the day it began, in its parent's home.
	home := filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(s.path))))
	files := codexRollouts(home, ".jsonl")
	for _, f := range files {
		var m struct {
			Payload struct {
				ID     string `json:"id"`
				Parent string `json:"parent_thread_id"`
			} `json:"payload"`
		}
		if json.Unmarshal(firstLine(f), &m) == nil && m.Payload.Parent == s.ID && m.Payload.ID != "" {
			add(m.Payload.ID, f)
		}
	}
}

func codexModelNamed(e *modelRecord) string {
	if e.Type == "turn_context" {
		return e.Payload.Model
	}
	return ""
}

func codexRecordID(path string) string {
	var meta struct {
		Payload struct {
			ID string `json:"id"`
		} `json:"payload"`
	}
	_ = json.Unmarshal(firstLine(path), &meta)
	return meta.Payload.ID
}

func codexActivity(path string) Activity {
	_, _, a := codexRollout(path)
	return a
}

// boundary is the last start or end of a turn in the first end bytes of a
// record.
type boundary struct {
	file      os.FileInfo
	end       int64
	state, id string
}

var codexBoundaries struct {
	sync.Mutex
	of map[string]boundary
}

const (
	boundaryPiece = 4 << 20
	boundaryFar   = 512 << 20
)

// codexBoundary looks for it from the end back. A turn can go on for hours,
// so its start can be far away: idle is never inferred from a history that
// was not read to there. What was found holds until more is written, and then
// only that is read.
func codexBoundary(path string) (state, id string) {
	f, err := os.Open(path)
	if err != nil {
		return "unknown", ""
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "unknown", ""
	}
	codexBoundaries.Lock()
	known, ok := codexBoundaries.of[path]
	codexBoundaries.Unlock()
	from := max(0, st.Size()-boundaryFar)
	if ok = ok && os.SameFile(known.file, st) && known.end <= st.Size() && known.end >= from; ok {
		from = known.end
	}
	whole := int64(-1) // the end of the last whole line
	var rest []byte    // the start of a line that goes on in the piece after
	for at := st.Size(); at > from; {
		n := min(boundaryPiece, at-from)
		at -= n
		b := make([]byte, n, n+int64(len(rest)))
		if _, err := f.ReadAt(b, at); err != nil {
			return "unknown", ""
		}
		b = append(b, rest...)
		if whole < 0 {
			if i := bytes.LastIndexByte(b, '\n'); i >= 0 {
				whole = at + int64(i) + 1
			}
		}
		first := 0
		if at > from || at > 0 && !ok {
			if first = bytes.IndexByte(b, '\n') + 1; first == 0 {
				rest = b
				continue
			}
		}
		if state, id = lastBoundary(b[first:]); state != "" {
			break
		}
		rest = b[:first:first]
	}
	if state == "" {
		if !ok {
			return "unknown", ""
		}
		state, id = known.state, known.id
	}
	if whole < 0 {
		whole = from
	}
	codexBoundaries.Lock()
	defer codexBoundaries.Unlock()
	if codexBoundaries.of == nil || len(codexBoundaries.of) > 20000 {
		codexBoundaries.of = map[string]boundary{}
	}
	codexBoundaries.of[path] = boundary{st, whole, state, id}
	return state, id
}

var boundaryNames = [][]byte{[]byte("task_started"), []byte("task_complete"), []byte("turn_aborted"), []byte("session_meta")}

// lastBoundary is the last one in these lines, or nothing.
func lastBoundary(b []byte) (state, id string) {
	for len(b) > 0 {
		b = bytes.TrimSuffix(b, []byte("\n"))
		i := bytes.LastIndexByte(b, '\n') + 1
		line := b[i:]
		b = b[:i]
		if !slices.ContainsFunc(boundaryNames, func(n []byte) bool { return bytes.Contains(line, n) }) {
			continue
		}
		var e struct {
			Type    string
			Payload struct {
				Type   string
				TurnID string `json:"turn_id"`
			}
		}
		if json.Unmarshal(line, &e) != nil {
			continue
		}
		if e.Type == "session_meta" {
			return "idle", ""
		}
		if e.Type != "event_msg" {
			continue
		}
		switch e.Payload.Type {
		case "task_started":
			return "busy", e.Payload.TurnID
		case "task_complete", "turn_aborted":
			return "idle", ""
		}
	}
	return "", ""
}

// codexRollout reads a rollout's tail: the thread ID, busy or idle (a turn
// started and not yet complete), and the last prompt and reply.
func codexRollout(path string) (id, status string, a Activity) {
	r := codexRolloutsRead.get(path, func() (r codexRead) {
		r.id, r.status, r.a = readCodexRollout(path)
		return r
	})
	return r.id, r.status, r.a
}

type codexRead struct {
	id, status string
	a          Activity
}

// codexRolloutsRead: most threads rest, and each look reads the end of all.
var codexRolloutsRead fileMemo[codexRead]

func readCodexRollout(path string) (id, status string, a Activity) {
	var meta struct {
		Payload struct {
			ID string `json:"id"`
		} `json:"payload"`
	}
	_ = json.Unmarshal(firstLine(path), &meta)
	id = meta.Payload.ID
	status = ""
	for _, l := range bytes.Split(tail(path, 2<<20), []byte("\n")) {
		var e struct {
			Type    string `json:"type"`
			Payload struct {
				Type    string `json:"type"`
				Message string `json:"message"`
				Role    string `json:"role"`
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			} `json:"payload"`
		}
		if json.Unmarshal(l, &e) != nil {
			continue
		}
		if e.Type == "response_item" && e.Payload.Type == "message" {
			// Newer Codex builds record prompts and replies only here.
			for _, c := range e.Payload.Content {
				t := oneLine(c.Text)
				switch {
				case t == "":
				case e.Payload.Role == "user" && c.Type == "input_text" && !strings.HasPrefix(t, "<"):
					a.LastPrompt = t
				case e.Payload.Role == "assistant" && c.Type == "output_text":
					a.LastReply = t
				}
			}
			continue
		}
		if e.Type != "event_msg" {
			continue
		}
		switch e.Payload.Type {
		case "task_started":
			status = "busy"
		case "task_complete", "turn_aborted":
			status = "idle"
		case "user_message":
			if t := oneLine(e.Payload.Message); t != "" && !strings.HasPrefix(t, "<") {
				a.LastPrompt = t
			}
		case "agent_message":
			if t := oneLine(e.Payload.Message); t != "" {
				a.LastReply = t
			}
		}
	}
	if status == "" {
		status, _ = codexBoundary(path)
	}
	a.LastActive = modTime(path)
	return id, status, a
}

func codexTurnLine(t *transcript, e *turnRecord, held bool) {
	ours := e.Payload.TurnID == "" || t.turnID == "" || e.Payload.TurnID == t.turnID
	switch {
	case e.Type == "event_msg" && e.Payload.Type == "task_started":
		if !held {
			t.begin()
			t.turnID = e.Payload.TurnID
		}
	case e.Type == "event_msg" && e.Payload.Type == "user_message" && t.started && !held:
		t.prompt(e.Payload.Message)
	case e.Type == "response_item" && e.Payload.Type == "message" && e.Payload.Role == "user" && t.started && !held:
		for _, c := range e.Payload.Content {
			t.prompt(c.Text)
		}
	case e.Type == "event_msg" && e.Payload.Type == "task_complete" && ours:
		if s := strings.TrimSpace(e.Payload.Last); s != "" {
			t.reply = []string{s}
		} else if n := len(t.reply); n > 1 {
			t.reply = t.reply[n-1:] // the last message is the answer
		}
		t.end("done")
	case e.Type == "event_msg" && e.Payload.Type == "turn_aborted" && ours:
		t.end("interrupted")
	case e.Type == "response_item" && e.Payload.Type == "message" && e.Payload.Role == "assistant":
		for _, c := range e.Payload.Content {
			if c.Type == "output_text" {
				t.say(c.Text)
			}
		}
	}
}

// codexRecordOf: the rollout the process holds open, or the shared process
// writes for it.
func codexRecordOf(socket, pane string, pid int, started time.Time) string {
	files, cwd, _ := openFiles(pid)
	r := mainRollout(files)
	if r == "" {
		r = sharedCodexRollout(pid, cwd, started)
	}
	if r != "" {
		if old := boundThread(socket, pane, pid); old != "" && old != r {
			os.Remove(threadBindPath(socket, pane))
		}
		return r
	}
	// Two windows in one folder: the thread a drive found by its prompt.
	return boundThread(socket, pane, pid)
}

func codexThreadFolder(sid, home string) (cwd string, ok bool) {
	if r := codexRecordIn(home, sid); r != "" {
		return rolloutCwd(r), true
	}
	return "", false
}

// codexUsage reads the tokens of a rollout.
var codexUsage = &cliUsage{
	meta: codexUsageMeta, event: codexUsageEvent,
	id: func(path string) string {
		if id := recordBase(path); strings.HasPrefix(id, "rollout-") {
			return id
		}
		return ""
	},
	places: func(cfg *LaunchConfig) (out [][2]string) {
		for _, d := range cfg.codexHomes() {
			out = append(out, [2]string{d, "sessions"}, [2]string{d, "archived_sessions"})
		}
		return out
	},
	names:    usageThreadNames,
	reviewer: "codex-auto-review",
}

func codexUsageMeta(u *usageRead, e *usageRecord) bool {
	if e.Type != "session_meta" {
		return false
	}
	if u.s.ID == "" {
		u.s.ID = e.Payload.ID
		u.s.Folder = e.Payload.Cwd
		if string(e.Payload.Source) == `"cli"` || e.Payload.Originator == "codex_cli_rs" {
			u.s.Launcher = u.s.Tool
		}
	}
	return false
}

func codexUsageEvent(u *usageRead, e *usageRecord, p *usagePoint) bool {
	if e.Type == "turn_context" || e.Type == "session_meta" {
		if e.Payload.Model != "" {
			u.model = usageModel(e.Payload.Model)
		}
		if len(u.started) > 0 {
			u.points[u.started[len(u.started)-1]].model = u.model
		}
		return false
	}
	if e.Type == "compacted" {
		p.reset = true
	} else if e.Type == "event_msg" {
		switch e.Payload.Type {
		case "task_started":
			if id := e.Payload.Turn; id != "" {
				if u.turns[id] {
					return false
				}
				u.turns[id] = true
			}
			u.started = append(u.started, len(u.points))
		case "user_message":
			u.users = append(u.users, len(u.points))
		case "token_count":
			info := e.Payload.Info
			if info == nil {
				return false
			}
			p.input = delta(info.Total.Input, u.prev.Input)
			p.output = delta(info.Total.Output, u.prev.Output)
			// Codex reports cached reads inside its cumulative input.
			// Use deltas for cache counters too, including repeated events.
			if info.Total.Cached == nil {
				info.Total.Cached = info.Total.CacheRead
			}
			if info.Total.Written == nil {
				info.Total.Written = info.Total.CacheCreate
			}
			if info.Total.Cached != nil {
				p.cacheRead = delta(info.Total.Cached, u.prev.Cached)
				u.prev.Cached = info.Total.Cached
			}
			if info.Total.Written != nil {
				p.cacheCreate = delta(info.Total.Written, u.prev.Written)
				u.prev.Written = info.Total.Written
			}
			if p.input != nil && p.cacheRead != nil && *p.input >= *p.cacheRead {
				n := *p.input - *p.cacheRead
				p.uncached = &n
			}
			if info.Total.Input != nil {
				u.prev.Input = info.Total.Input
			}
			if info.Total.Output != nil {
				u.prev.Output = info.Total.Output
			}
			p.context, p.window = info.Last.Total, info.Window
		case "task_complete", "turn_aborted":
		default:
			return false
		}
	} else {
		return false
	}
	return true
}

// Read only explicit thread names, once per account, without using prompt text.
func usageThreadNames(root *os.Root) map[string]string {
	f, err := root.Open("session_index.jsonl")
	if err != nil {
		return nil
	}
	defer f.Close()
	names := map[string]string{}
	scan := bufio.NewScanner(f)
	for scan.Scan() {
		var e struct {
			ID   string
			Name string `json:"thread_name"`
		}
		if json.Unmarshal(scan.Bytes(), &e) == nil && IsSessionID(e.ID) && ValidTitle(e.Name) {
			names[e.ID] = e.Name
		}
	}
	return names
}
