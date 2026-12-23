package core

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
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

// agyScan lists the agy processes with a terminal. Which conversation one has
// is not told, so a row has no session ID.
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
		_, cwd, _ := openFiles(pid)
		list = append(list, &HostSession{Tool: agyCLI.name, Kind: "interactive", PID: pid, TTY: tty, Cwd: cwd, Status: "unknown"})
	}
	return list, nil
}

// agyStateNow: only the wait at the trust check is told.
func agyStateNow(s *liveSession, p *followedPane) {
	s.Status = "unknown"
	if p != nil && paneWaits(agyCLI.name, paneScreen(p.socket, p.id)) {
		s.Status = "waiting"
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
	files, _ := filepath.Glob(filepath.Join(agyHome(), "brain", "*", filepath.FromSlash(agyTranscript)))
	for _, f := range files {
		id := agyRecordID(f)
		if st, err := os.Stat(f); err == nil && id != "" {
			rows = append(rows, &Session{ID: id, Tool: agyCLI.name, path: f, at: st.ModTime(), origin: "cli"})
		}
	}
	return rows, 0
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
			turns = append(turns, ChatTurn{Role: "user", Text: t})
		case l.Type == agyReply:
			turns = append(turns, ChatTurn{Role: "assistant", Text: t})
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

// agyUsage reads the tokens of a transcript. Whether its input tokens include
// the cached ones is not known, so the input stays uncounted.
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
		case l.Type == agyReply:
			if l.Model != "" {
				u.model = usageModel(l.Model)
				p.model = u.model
			}
			p.output, p.cacheRead = l.Output, l.CacheRead
			u.s.Partial = true // its input is not counted
			if i := len(u.points) - 1; i >= 0 && u.points[i].turn {
				u.points[i].model = u.model
			}
		default:
			return false
		}
		return true
	},
}
