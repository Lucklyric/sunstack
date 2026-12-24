package core

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

// The question a session waits with, and the user's answer to it. A
// question is known only when the screen shows all of it, and when the
// session's own record holds the same call: a command can draw anything on
// the screen, also a harmless question. Whatever is not known in full is not
// answered here, and the reason says why.

// Ask is one question that can be answered.
type Ask struct {
	ID      string      `json:"id"`              // of this one question, not of its words alone
	Kind    string      `json:"kind"`            // command, create, edit or choice
	Title   string      `json:"title"`           // as the CLI asks it
	About   string      `json:"about"`           // the whole command, or the file; from the record
	Added   string      `json:"added,omitempty"` // of a file: the lines that come
	Removed string      `json:"removed,omitempty"`
	Notes   []string    `json:"notes,omitempty"` // what the CLI says beside it
	Choices []AskChoice `json:"choices"`

	selected int
}

// AskChoice is one answer. Its kind: yes, keeps (it gives a permission for
// more than this once), no, pick (one of a question's own answers) or text
// (it wants typed words, so it is not offered).
type AskChoice struct {
	Text string `json:"text"`
	Note string `json:"note,omitempty"`
	Kind string `json:"kind"`
}

// askCall is a call that waits in a session's record, as far as a question
// is about it.
type askCall struct {
	id, kind, about, file string
	fileCut               bool   // the screen shows only the start of the file's path
	folder                string // a command's own, when it names one
	added, removed        string
	context               bool // added and removed can start and end within a line, with lines of the file between
	question              string
	labels                []string
}

// cliAsks is how a CLI asks.
type cliAsks struct {
	// read finds the question on the screen.
	read func(lines []string) (a *Ask, shown askCall, ok bool)
	// waits are the calls in the record that have no result yet. sure is
	// false when it has one that is not understood.
	waits func(record []byte) (calls []askCall, sure bool)
}

const (
	askCut     = "its question is not known, or not all of it is on the screen"
	askRecord  = "its record does not say the same as the screen"
	askNoCalls = "its record has no call that waits"
)

func squeeze(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)
}

// readAsk reads the question of a session from its screen and its record.
func readAsk(tool, sid, pane, screen string, record []byte) (*Ask, string) {
	c := cliOf(tool)
	for _, ts := range c.trust {
		if strings.Contains(screen, ts.title) {
			return nil, "it waits at " + ts.mark
		}
	}
	if c.asks == nil {
		return nil, "Sunstack does not know how " + c.label + " asks"
	}
	a, shown, ok := c.asks.read(strings.Split(strings.TrimRight(screen, "\n "), "\n"))
	if !ok {
		return nil, askCut
	}
	calls, sure := c.asks.waits(record)
	if !sure || len(calls) == 0 {
		return nil, askNoCalls
	}
	i := slices.IndexFunc(calls, func(w askCall) bool { return sameCall(shown, w) })
	if i < 0 {
		return nil, askRecord
	}
	w := calls[i]
	if strings.HasPrefix(w.question, questionTag) {
		return nil, "it asks for a Sunstack grant, which is given in its terminal"
	}
	a.About, a.Added, a.Removed = maskTokens(w.about), maskTokens(w.added), maskTokens(w.removed)
	if w.folder != "" {
		a.Notes = append(a.Notes, "In "+w.folder)
	}
	h := sha256.New()
	fmt.Fprintf(h, "%q", []string{sid, pane, w.id, a.Kind, squeeze(a.Title)})
	for _, x := range a.Choices {
		fmt.Fprintf(h, "%q", squeeze(x.Text))
	}
	a.ID = hex.EncodeToString(h.Sum(nil)[:12])
	return a, ""
}

// sameCall compares without spaces: a screen wraps, and does not say where.
func sameCall(shown, w askCall) bool {
	if shown.kind != w.kind {
		return false
	}
	switch w.kind {
	case "command":
		return w.about != "" && squeeze(shown.about) == squeeze(w.about)
	case "choice":
		return squeeze(shown.question) == squeeze(w.question) && slices.EqualFunc(shown.labels, w.labels, func(a, b string) bool { return squeeze(a) == squeeze(b) })
	}
	same := filepath.Base(squeeze(shown.file)) == filepath.Base(squeeze(w.file))
	if shown.fileCut {
		same = strings.HasPrefix(squeeze(w.file), squeeze(shown.file))
	}
	if w.file == "" || !same {
		return false
	}
	add, del := squeeze(shown.added), squeeze(shown.removed)
	if w.context {
		return add+del != "" && strings.Contains(add, squeeze(w.added)) && strings.Contains(del, squeeze(w.removed))
	}
	return add == squeeze(w.added) && del == squeeze(w.removed)
}

var askOption = regexp.MustCompile(`^(\s*(?:[❯›] )?\s*)([1-9])\. (\S.*)$`)

// readChoices finds the numbered choices with the selection mark, the last
// on the screen. Each goes on in the lines under it that start where its own
// text does.
func readChoices(lines []string, mark string) (start, end int, texts [][]string, selected int, ok bool) {
	marked := -1
	for i, l := range lines {
		if askOption.MatchString(l) && strings.HasPrefix(strings.TrimSpace(l), mark) {
			marked = i
		}
	}
	for start = marked; start >= 0; start-- {
		if m := askOption.FindStringSubmatch(lines[start]); m != nil && m[2] == "1" {
			break
		}
	}
	if start < 0 {
		return
	}
	selected, column := -1, 0
	for end = start; end < len(lines); end++ {
		l := lines[end]
		if m := askOption.FindStringSubmatch(l); m != nil && m[2] == strconv.Itoa(len(texts)+1) {
			if strings.HasPrefix(strings.TrimSpace(l), mark) {
				if selected >= 0 {
					return
				}
				selected = len(texts)
			}
			column = len([]rune(m[1])) + 3
			texts = append(texts, []string{strings.TrimSpace(m[3])})
			continue
		}
		if t := strings.TrimLeft(l, " "); t == "" || len([]rune(l))-len([]rune(t)) < column {
			break
		}
		texts[len(texts)-1] = append(texts[len(texts)-1], strings.TrimSpace(l))
	}
	return start, end, texts, selected, selected >= 0 && len(texts) > 1
}

// after joins what is under the choices.
func after(lines []string) string { return strings.Join(strings.Fields(strings.Join(lines, " ")), " ") }

// kinds gives each choice its kind. One that is not known, or a last one
// that is not a no, says that the question is not known.
func kinds(texts [][]string, kind func(string) string) (cs []AskChoice, ok bool) {
	for _, t := range texts {
		c := AskChoice{Text: strings.Join(t, " ")}
		if c.Kind = kind(c.Text); c.Kind == "" {
			return nil, false
		}
		cs = append(cs, c)
	}
	return cs, len(cs) > 1 && cs[len(cs)-1].Kind == "no"
}

// askRecordTail is how much of the end of a record is read for its calls.
const askRecordTail = 4 << 20

func recordTail(path string) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.Size() > askRecordTail {
		if _, err := f.Seek(lineStart(path, st.Size()-askRecordTail), io.SeekStart); err != nil {
			return nil
		}
	}
	b, _ := io.ReadAll(io.LimitReader(f, 2*askRecordTail))
	return b
}

// PaneAsked is what one waiting session of this host asks, or why that is
// not known.
type PaneAsked struct {
	Session string `json:"session"`
	Pane    string `json:"pane,omitempty"`
	Ask     *Ask   `json:"ask,omitempty"`
	Why     string `json:"why,omitempty"`
}

// HostAsks reads the question of every session here that waits. The list of
// sessions is the connector's own: it is only to read, and an answer looks
// again.
func HostAsks() []PaneAsked {
	var ss []*HostSession
	if l := keptLook(func(*liveLook, time.Time) bool { return true }); l != nil {
		ss = l.hostSessions()
	} else {
		ss, _ = ScanSessions()
	}
	out := []PaneAsked{}
	for _, s := range ss {
		if StateOf(s.Status) != "pending" || s.Headless {
			continue
		}
		x := PaneAsked{Session: s.SessionID, Pane: s.Pane}
		switch f := cliOf(s.Tool).record; {
		case s.Pane == "":
			x.Why = "it runs in no tmux pane"
		case s.SessionID == "" || f == nil:
			x.Why = "which session it is, is not known"
		default:
			x.Ask, x.Why = readAsk(s.Tool, s.SessionID, s.Pane, paneScreen(s.socket, s.Pane), recordTail(f(s.SessionID)))
		}
		out = append(out, x)
	}
	return out
}

// answered are the questions that were answered here a moment ago: a second
// tap, or a request that is sent again, does nothing more.
var answered = struct {
	sync.Mutex
	at map[string]time.Time
}{at: map[string]time.Time{}}

const (
	answeredFor  = time.Minute
	answerLooks  = 3 * time.Second // how long it waits for the question to go
	answerRedraw = 200 * time.Millisecond
)

// planAnswer is the answer to the question r.Ask in a pane, with the choice
// r.Choice counted from 1. The user alone gives it.
func (o *paneOp) planAnswer() error {
	r := o.r
	if o.c.Session != "" {
		return fail(ExitClaim, "user_only", "only the user answers a question")
	}
	p := o.byID(r.Target)
	if p == nil {
		return fail(ExitFail, "no_pane", "pane %s is gone", r.Target)
	}
	o.res.Pane, o.target = p.Pane, r.Session
	tool := ""
	for _, name := range CLINames() {
		if cliOf(name).asks != nil && paneRunsTool(o.socket, p.Pane, name) {
			tool = name
		}
	}
	if tool == "" {
		return fail(ExitFail, "exited", "no session runs in pane %s whose questions are answered here", p.Pane)
	}
	// Not the kept list: the process in the pane now, and the record it has.
	path := paneTranscript(o.socket, p.Pane, tool)
	if path == "" || transcriptID(tool, path) != r.Session {
		return fail(ExitFail, "not_proven", "it cannot be proven that pane %s runs that session: answer it there", p.Pane)
	}
	look := func() (*Ask, string) {
		return readAsk(tool, r.Session, p.Pane, paneScreen(o.socket, p.Pane), recordTail(path))
	}
	gone := func(a *Ask, why string) error {
		screen := paneScreen(o.socket, p.Pane)
		switch {
		case a != nil:
			return fail(ExitClaim, "changed", "it asks something else now")
		case screen != "" && !paneWaits(tool, screen):
			return fail(ExitClaim, "already_answered", "it was already answered")
		}
		return fail(ExitClaim, "changed", "the question cannot be read now: %s", why)
	}
	answered.Lock()
	for id, at := range answered.at {
		if time.Since(at) > answeredFor {
			delete(answered.at, id)
		}
	}
	_, twice := answered.at[r.Ask]
	answered.Unlock()
	if twice {
		return fail(ExitClaim, "already_answered", "it was already answered")
	}
	a, why := look()
	if a == nil || a.ID != r.Ask {
		return gone(a, why)
	}
	want := r.Choice - 1
	if want < 0 || want >= len(a.Choices) || a.Choices[want].Kind == "text" || a.Choices[want].Kind != r.Kind {
		return fail(ExitUsage, "usage", "no such choice")
	}
	o.do = func() error {
		unlock, err := LockDirOnce(filepath.Join(Home(), "locks", "drive-"+paneKey(o.socket, p.Pane)))
		if err != nil {
			return fail(ExitClaim, "busy", "a prompt is being typed into pane %s", p.Pane)
		}
		defer unlock()
		// One step at a time, and Enter only on a screen that shows this very
		// question with this choice selected, twice in a row.
		for steps, sure := 0, 0; sure < 2; {
			a, why := look()
			if a == nil || a.ID != r.Ask {
				return gone(a, why)
			}
			if a.selected == want {
				if sure++; sure < 2 {
					time.Sleep(answerRedraw / 2)
				}
				continue
			}
			if sure = 0; steps > 2*len(a.Choices) {
				return fail(ExitFail, "not_selected", "the choice could not be selected in pane %s: answer it there", p.Pane)
			}
			steps++
			key := "Down"
			if a.selected > want {
				key = "Up"
			}
			if err := sendKeys(o.socket, p.Pane, key); err != nil {
				return err
			}
			time.Sleep(answerRedraw)
		}
		answered.Lock()
		answered.at[r.Ask] = time.Now()
		answered.Unlock()
		if err := sendKeys(o.socket, p.Pane, "Enter"); err != nil {
			return err
		}
		for end := time.Now().Add(answerLooks); time.Now().Before(end); {
			time.Sleep(answerRedraw)
			if a, _ := look(); a != nil && a.ID == r.Ask {
				continue
			}
			if s := paneScreen(o.socket, p.Pane); s != "" {
				return nil
			}
		}
		return fail(ExitWait, "not_confirmed", "the answer was given in pane %s, but the question still shows: look there", p.Pane)
	}
	return nil
}

// About adds to the line of an answer which pane it is in and the kind of the
// choice. The words of neither side are in it.
func (l *OpLine) About(r PaneRequest) {
	if r.Op == "answer" {
		l.Pane, l.Reason = r.Target, r.Kind
	}
}
