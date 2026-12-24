package core

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// How agy's sessions are read: the processes with a terminal, and the
// transcript of each conversation, brain/<id>/.system_generated/logs/
// transcript.jsonl. Its databases are not read.

// agyOff turns all of it off (tests).
func agyOff() bool { return os.Getenv("SUNSTACK_AGY_SCAN") == "off" }

func agyScanned() bool {
	if agyOff() {
		return false
	}
	_, err := exec.LookPath("agy")
	return err == nil
}

// agyScan lists the agy processes with a terminal. One holds the lock of the
// conversation it shows, and of no other, also after /clear. A window on a
// shared server holds none, so its row has no session ID.
func agyScan(*scanInput) (list []*HostSession, err error) {
	if !agyScanned() {
		return nil, nil
	}
	cmd, done := quick("ps", "-axo", "pid=,tty=,lstart=,comm=")
	cmd.Env = append(os.Environ(), "TZ=UTC", "LC_ALL=C") // one format to parse
	out, err := cmd.Output()
	done()
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, l := range strings.Split(string(out), "\n") {
		f := strings.Fields(l)
		// pid, tty, lstart as five fields, comm.
		if len(f) < 8 || cliProcess(strings.Join(f[7:], " ")) != agyCLI || f[1] == "?" || f[1] == "??" {
			continue
		}
		pid, _ := strconv.Atoi(f[0])
		tty := strings.TrimPrefix(f[1], "/dev/")
		if seen[tty] {
			continue // a process of the one listed
		}
		seen[tty] = true
		files, cwd, _ := openFiles(pid)
		s := &HostSession{Tool: agyCLI.name, Kind: "interactive", PID: pid, TTY: tty, Cwd: cwd, Status: "unknown", SessionID: agyShown(files)}
		if s.SessionID != "" {
			s.Transcript = agyRecordPath(s.SessionID)
			s.Activity = agyActivity(s.Transcript)
		}
		list = append(list, s)
	}
	return list, nil
}

// agyShown is the conversation whose lock is among a process's open files,
// "" with none or with more than one.
func agyShown(files []string) (id string) {
	dir := realPath(filepath.Join(agyHome(), "presence"))
	for _, f := range files {
		sid, ok := strings.CutSuffix(filepath.Base(f), ".lock")
		if !ok || !IsSessionID(sid) || realPath(filepath.Dir(f)) != dir || sid == id {
			continue
		}
		if id != "" {
			return ""
		}
		id = sid
	}
	return id
}

func agyStateNow(s *liveSession, p *followedPane) {
	s.Status = "unknown"
	if p != nil {
		s.Status = agyScreenState(paneScreen(p.socket, p.id))
	}
}

const agyTranscript = ".system_generated/logs/transcript.jsonl"

// agyRecordPath finds a conversation's transcript.
func agyRecordPath(sid string) string {
	path := filepath.Join(agyHome(), "brain", sid, filepath.FromSlash(agyTranscript))
	if agyOff() || !IsSessionID(sid) || !isFile(path) {
		return ""
	}
	return path
}

func isFile(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular()
}

// agyRecordID is the conversation a transcript is of, by its place.
func agyRecordID(path string) string {
	dir, ok := strings.CutSuffix(filepath.ToSlash(path), "/"+agyTranscript)
	if id := dir[strings.LastIndexByte(dir, '/')+1:]; ok && IsSessionID(id) {
		return id
	}
	return ""
}

func agyRecords([]string, bool) (rows []*Session, archived int) {
	if agyOff() {
		return nil, 0
	}
	folders, children := agyFolders(), map[string]int{}
	for _, f := range agyTranscripts() {
		id := agyRecordID(f)
		st, err := os.Stat(f)
		if err != nil || id == "" {
			continue
		}
		if parent := agyParent(f, st); parent != "" {
			children[parent]++
			continue
		}
		title, _ := SessionTitle(agyCLI.name, id)
		rows = append(rows, &Session{ID: id, Tool: agyCLI.name, Name: title, Folder: folders[id], path: f, at: st.ModTime(), origin: "cli"})
	}
	for _, s := range rows {
		s.subagents = children[s.ID]
	}
	return rows, 0
}

func agyTranscripts() []string {
	files, _ := filepath.Glob(filepath.Join(agyHome(), "brain", "*", filepath.FromSlash(agyTranscript)))
	return files
}

// agySender is in the first line of a subagent's record: a message of the
// conversation that started it.
var agySender = regexp.MustCompile(`^\[Message\] timestamp=\S+ sender=([0-9a-f-]{36}) `)

func agyParent(path string, st os.FileInfo) string {
	return recordFact(path, st, func(r *recordFacts) **recordHead { return &r.Head }, func() (h recordHead) {
		var l agyLine
		if json.Unmarshal(firstLine(path), &l) == nil && l.Source == "SYSTEM" && l.Type == "SYSTEM_MESSAGE" {
			_, in, _ := strings.Cut(l.Content, "<SYSTEM_MESSAGE>\n")
			if m := agySender.FindStringSubmatch(in); m != nil && IsSessionID(m[1]) {
				h.Parent = m[1]
			}
		}
		return h
	}).Parent
}

// agySubagents: the conversations whose first line names it.
func agySubagents(s *Session, add func(id, path string)) {
	for _, f := range agyTranscripts() {
		if st, err := os.Stat(f); err == nil && agyParent(f, st) == s.ID {
			add(agyRecordID(f), f)
		}
	}
}

// agyFolders is the folder of each conversation, from the list of what was
// typed. A transcript does not name it.
func agyFolders() map[string]string {
	folders := map[string]string{}
	b, _ := os.ReadFile(filepath.Join(agyHome(), "history.jsonl"))
	for _, line := range bytes.Split(b, []byte("\n")) {
		var e struct {
			ID     string `json:"conversationId"`
			Folder string `json:"workspace"`
		}
		if json.Unmarshal(line, &e) == nil && filepath.IsAbs(e.Folder) {
			folders[e.ID] = e.Folder
		}
	}
	return folders
}

// agyOrigin is the folder a conversation ran in.
func agyOrigin(sid, _ string) (cwd string, ok bool) {
	if agyRecordPath(sid) == "" {
		return "", false
	}
	return agyFolders()[sid], true
}

func agyRecordOf(_, _ string, pid int, _ time.Time) string {
	files, _, _ := openFiles(pid)
	return agyRecordPath(agyShown(files))
}

// agyTurnLine reads a prompt and the answers to it. No line says that a turn
// is over: settle asks the screen.
func agyTurnLine(t *transcript, e *turnRecord, held bool) {
	l := agyLine{Type: e.Type, Source: e.Source}
	_ = json.Unmarshal(e.Content, &l.Content)
	switch {
	case l.Type == agyPrompt && l.Source == "USER_EXPLICIT":
		if held {
			t.end("done") // a new prompt: the turn before it is over
			return
		}
		t.begin()
		t.prompt(l.text())
	case l.Type == agyReply && !(held && t.ended):
		if !t.started || t.ended {
			t.begin()
		}
		// The answer is the last message, not what was said before a tool.
		t.reply = nil
		t.say(l.text())
		t.answered = len(e.Calls) == 0 && t.reply != nil
	case l.Source != "SYSTEM" || l.Type == "SYSTEM_MESSAGE":
		t.answered = false // a result, or a message that goes on with the turn
	}
}

// agyTitle: a small file of its own, title:"..." with Go's kind of quotes.
var agyTitle = &cliTitle{
	where: func(sid string) (string, []byte) {
		return filepath.Join(agyHome(), "annotations", sid+".pbtxt"), []byte(`title:"`)
	},
	read: func(line []byte, _ string) (string, bool) {
		in, ok := strings.CutPrefix(string(line), "title:")
		if !ok {
			return "", false
		}
		quoted, err := strconv.QuotedPrefix(in)
		if err != nil {
			return "", false
		}
		title, err := strconv.Unquote(quoted)
		return title, err == nil
	},
	noneIsUntitled: true,
}

// agyLine is one step of a conversation, as far as Sunstack reads it.
type agyLine struct {
	Step      *int     `json:"step_index"`
	Source    string   `json:"source"`
	Type      string   `json:"type"`
	CreatedAt string   `json:"created_at"`
	Content   string   `json:"content"`
	Cut       []string `json:"truncated_fields"`
	Model     string   `json:"model"`
	Input     *int64   `json:"input_tokens"`
	Output    *int64   `json:"output_tokens"`
	CacheRead *int64   `json:"cache_read_tokens"`
}

const (
	agyPrompt = "USER_INPUT"       // of the user when its source is USER_EXPLICIT
	agyReply  = "PLANNER_RESPONSE" // one call of the model
)

// text is what the user typed, or what the model wrote. A prompt is wrapped
// in a tag, and agy's own notes follow it.
func (l *agyLine) text() string {
	t := l.Content
	if l.Type == agyPrompt {
		if _, in, ok := strings.Cut(t, "<USER_REQUEST>"); ok {
			t = in
			if i := strings.LastIndex(t, "</USER_REQUEST>"); i >= 0 {
				t = t[:i]
			}
		}
	}
	if t = strings.TrimSpace(t); t != "" && slices.Contains(l.Cut, "content") {
		t += " [cut in agy's record]"
	}
	return t
}

func agyTurns(b []byte) (turns []ChatTurn) {
	for _, raw := range bytes.Split(b, []byte("\n")) {
		var l agyLine
		if json.Unmarshal(raw, &l) != nil {
			continue
		}
		t := l.text()
		switch {
		case t == "":
		case l.Type == agyPrompt && l.Source == "USER_EXPLICIT":
			turns = append(turns, ChatTurn{Role: "user", Text: t, At: l.CreatedAt})
		case l.Type == agyReply:
			turns = append(turns, ChatTurn{Role: "assistant", Text: t, At: l.CreatedAt})
		}
	}
	return turns
}

func agyActivity(path string) (a Activity) {
	for _, t := range agyTurns(tail(path, chatTail)) {
		if t.Role == "user" {
			a.LastPrompt, a.LastReply = oneLine(t.Text), ""
		} else {
			a.LastReply = oneLine(t.Text)
		}
	}
	a.LastActive = modTime(path)
	return a
}

func agyModelNamed(e *modelRecord) (model string) {
	if e.Type == agyReply {
		_ = json.Unmarshal(e.Model, &model)
	}
	return model
}

// agyUsage reads the tokens of a transcript. Its input tokens are without the
// cached ones.
var agyUsage = &cliUsage{
	places: func(*LaunchConfig) [][2]string {
		if agyOff() {
			return nil
		}
		return [][2]string{{agyHome(), "brain"}}
	},
	id: agyRecordID,
	// Other folders of a conversation hold the files it made.
	skip: func(dir string) bool {
		rest, _ := strings.CutPrefix(dir, "brain")
		_, in, deep := strings.Cut(strings.TrimPrefix(rest, "/"), "/")
		return deep && !strings.HasPrefix(agyTranscript, in+"/")
	},
	meta: func(u *usageRead, e *usageRecord) bool {
		var l agyLine
		if json.Unmarshal(u.line, &l) == nil {
			e.Timestamp = l.CreatedAt
		}
		u.s.ID = u.expected
		return false
	},
	event: func(u *usageRead, e *usageRecord, p *usagePoint) bool {
		var l agyLine
		if json.Unmarshal(u.line, &l) != nil {
			u.s.Partial = true
			return false
		}
		switch {
		case l.Type == agyPrompt && l.Source == "USER_EXPLICIT":
			p.turn = true
		case l.Type == agyReply || l.Type == "CHECKPOINT": // the latter sums the conversation up
			if l.Model != "" {
				u.model = usageModel(l.Model)
				p.model = u.model
			}
			p.output, p.cacheRead, p.uncached = l.Output, l.CacheRead, l.Input
			if l.Input != nil && l.CacheRead != nil {
				n := *l.Input + *l.CacheRead
				p.input, p.context = &n, &n
			}
			if i := len(u.points) - 1; i >= 0 && u.points[i].turn {
				u.points[i].model = u.model
			}
		default:
			return false
		}
		return true
	},
}
