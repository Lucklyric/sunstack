package core

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// A grant is the user's yes to one asking session for one task: inside its
// scope that session resumes sessions, and sends to or drives sessions
// outside its own team and folder, without asking again. The user gives it
// with one terminal command; the core checks every use against the record
// and judges nothing. Whether the work still fits the task label is the
// agent's judgment (the skills).

// GrantKinds are the actions a grant can cover. layout is for windows and
// panes, run for a command in a new pane (panes.go).
var GrantKinds = []string{"send", "drive", "resume", "layout", "run"}

const (
	grantDefault = 8 * time.Hour
	grantMax     = 24 * time.Hour
)

// Grant is one record, in <home>/grants/<id>.json.
type Grant struct {
	ID      string   `json:"id"`
	Session string   `json:"session"` // the asking session; a grant never moves to another
	Tool    string   `json:"tool,omitempty"`
	Task    string   `json:"task"`
	Targets []string `json:"targets"` // session:<id>, folder:<path>, team:<name>, host:<name>, all-hosts
	Kinds   []string `json:"kinds"`
	Since   string   `json:"since"`
	Until   string   `json:"until"`
	Uses    int      `json:"uses"`
	LastUse string   `json:"last_use,omitempty"`
	// The asking session's CLI process when the grant was given. The grant
	// ends when that process is gone, and /clear in it ends it too.
	PID     int    `json:"pid,omitempty"`
	Started string `json:"started,omitempty"`
	Ended   string `json:"ended,omitempty"`
	Why     string `json:"why,omitempty"` // time, clear, process, user, holder
	// Via: how the user gave it: terminal (the grant command), chat (the
	// reply "grant <code>" in a conversation, seen by its prompt hook) or
	// pick (the first option of the question that asked, grantpick.go).
	Via string `json:"via,omitempty"`
	// ViaSession: for a chat grant whose reply was typed in another
	// conversation than the asking one, that session. Untold: the asking
	// session has not been told of the grant yet (GrantNotice tells it).
	ViaSession string `json:"via_session,omitempty"`
	Untold     bool   `json:"untold,omitempty"`
}

// GrantTarget is what a use acts on, as facts.
type GrantTarget struct {
	Session, Folder, Team, Host string
}

func (t GrantTarget) String() string {
	var parts []string
	for _, kv := range [][2]string{{"session", t.Session}, {"folder", t.Folder}, {"team", t.Team}, {"host", t.Host}} {
		if kv[1] != "" {
			parts = append(parts, kv[0]+":"+kv[1])
		}
	}
	return strings.Join(parts, " ")
}

func grantsDir() string          { return filepath.Join(Home(), "grants") }
func grantPath(id string) string { return filepath.Join(grantsDir(), id+".json") }

// GrantLogPath is where every giving, use, refusal and ending is written,
// one JSON line each, with no message text.
func GrantLogPath() string { return filepath.Join(Home(), "log", "grants.jsonl") }

type grantLine struct {
	At      string `json:"at"`
	Event   string `json:"event"` // given, used, refused, ended
	Grant   string `json:"grant,omitempty"`
	Session string `json:"session,omitempty"`
	Kind    string `json:"kind,omitempty"`
	Target  string `json:"target,omitempty"`
	Result  string `json:"result,omitempty"`
}

func grantLog(l grantLine) {
	if l.At == "" {
		l.At = now()
	}
	b, err := json.Marshal(l)
	if err != nil || os.MkdirAll(filepath.Dir(GrantLogPath()), 0o700) != nil {
		return
	}
	unlock, err := LockDir(filepath.Join(filepath.Dir(GrantLogPath()), "grants.lock"), "the grant log")
	if err != nil {
		return
	}
	defer unlock()
	if fi, err := os.Stat(GrantLogPath()); err == nil && fi.Size() > issueMax {
		_ = os.Rename(GrantLogPath(), filepath.Join(filepath.Dir(GrantLogPath()), "grants.1.jsonl"))
	}
	if f, err := os.OpenFile(GrantLogPath(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		_, _ = f.Write(append(b, '\n'))
		f.Close()
	}
}

// NormalTarget turns what the user typed after --to into a target: a session
// ID, all-hosts, host:<name>, team:<name>, or a folder (folder:<path> or a
// path, made absolute).
func NormalTarget(s string) (string, error) {
	s = strings.TrimSpace(s)
	kind, value, has := strings.Cut(s, ":")
	switch {
	case s == "all-hosts":
		return s, nil
	case IsSessionID(s):
		return "session:" + s, nil
	case has && kind == "session" && IsSessionID(value):
		return s, nil
	case has && (kind == "host" || kind == "team") && value != "" && !strings.ContainsAny(value, " /,"):
		return s, nil
	case has && kind == "folder":
		s = value
	case has || s == "":
		return "", fail(ExitUsage, "usage", "--to takes a session ID, a folder, team:<name>, host:<name> or all-hosts; not %q", s)
	}
	abs, err := filepath.Abs(s)
	if err != nil || abs == string(filepath.Separator) {
		return "", fail(ExitUsage, "usage", "--to %s: not a folder a grant can name", s)
	}
	return "folder:" + realPath(abs), nil
}

// under reports whether dir is base or below it.
func under(dir, base string) bool {
	if dir == "" || base == "" {
		return false
	}
	rel, err := filepath.Rel(realPath(base), realPath(dir))
	return err == nil && filepath.IsLocal(rel)
}

func (g *Grant) covers(t GrantTarget) bool {
	for _, want := range g.Targets {
		kind, value, _ := strings.Cut(want, ":")
		switch {
		case want == "all-hosts" && t.Host != "",
			kind == "session" && value == t.Session,
			kind == "host" && t.Host != "" && strings.EqualFold(value, t.Host),
			kind == "team" && t.Team != "" && value == t.Team,
			kind == "folder" && under(t.Folder, value):
			return true
		}
	}
	return false
}

// live closes the grant when it has ended on its own (its time, or the
// asking session's process), and reports whether it still holds.
func (g *Grant) live() bool {
	if g.Ended != "" {
		return false
	}
	why := ""
	if t, err := time.Parse(time.RFC3339, g.Until); err != nil || !time.Now().Before(t) {
		why = "time"
	} else if procGone(g.PID, g.Started) {
		why = "process"
	}
	if why == "" {
		return true
	}
	g.end(why)
	return false
}

func (g *Grant) save() error {
	b, err := json.MarshalIndent(g, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(grantsDir(), 0o700); err != nil {
		return err
	}
	return writeAtomicMode(grantPath(g.ID), b, 0o600)
}

func (g *Grant) end(why string) {
	g.Ended, g.Why = now(), why
	_ = g.save()
	grantLog(grantLine{Event: "ended", Grant: g.ID, Session: g.Session, Result: why})
}

func loadGrant(id string) *Grant {
	if !opRe.MatchString(id) {
		return nil
	}
	b, err := os.ReadFile(grantPath(id))
	var g Grant
	if err != nil || json.Unmarshal(b, &g) != nil || g.ID != id {
		return nil
	}
	return &g
}

// Grants lists the grants, the live ones first and newest first; all adds
// the ended ones of the last 7 days.
func Grants(all bool) []*Grant {
	out := []*Grant{}
	files, _ := filepath.Glob(filepath.Join(grantsDir(), "*.json"))
	for _, f := range files {
		g := loadGrant(strings.TrimSuffix(filepath.Base(f), ".json"))
		if g == nil {
			continue
		}
		if !g.live() {
			if t, err := time.Parse("2006-01-02T15:04:05Z", g.Ended); err == nil && time.Since(t) > 7*24*time.Hour {
				os.Remove(f)
				continue
			}
			if !all {
				continue
			}
		}
		out = append(out, g)
	}
	sort.Slice(out, func(i, j int) bool {
		if (out[i].Ended == "") != (out[j].Ended == "") {
			return out[i].Ended == ""
		}
		return out[i].Since > out[j].Since
	})
	return out
}

// What the log says of a live grant.
const (
	GrantLogged    = "logged"           // a line gives this grant, with this scope
	GrantNotInLog  = "not_in_log"       // the log covers its start and no line gives it
	GrantLogLater  = "log_starts_later" // the log does not go back to its start
	GrantLogUnread = "log_unreadable"
)

// GrantView is a grant as it is shown: the record, and for a live one what
// the log says of it.
type GrantView struct {
	*Grant
	Log string `json:"log,omitempty"`
}

// GrantViews is Grants with each live one looked up in the log.
func GrantViews(all bool) []GrantView {
	out := []GrantView{}
	var lines []grantLine
	var err error
	for i, g := range Grants(all) {
		if i == 0 {
			lines, err = readGrantLog()
		}
		v := GrantView{Grant: g}
		if g.Ended == "" {
			v.Log = g.inLog(lines, err)
		}
		out = append(out, v)
	}
	return out
}

// readGrantLog reads the log and the older file it moved to. A missing log
// or a line that does not parse is an error: the line that gives a grant
// could be the one lost.
func readGrantLog() ([]grantLine, error) {
	var out []grantLine
	// The current file first: a line that moves meanwhile is read twice, not missed.
	for i, path := range []string{GrantLogPath(), filepath.Join(filepath.Dir(GrantLogPath()), "grants.1.jsonl")} {
		b, err := os.ReadFile(path)
		if i > 0 && os.IsNotExist(err) {
			break
		} else if err != nil {
			return nil, err
		}
		for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
			var l grantLine
			if line == "" {
				continue
			} else if err := json.Unmarshal([]byte(line), &l); err != nil {
				return nil, err
			}
			out = append(out, l)
		}
	}
	return out, nil
}

func (g *Grant) inLog(lines []grantLine, err error) string {
	if err != nil {
		return GrantLogUnread
	}
	since, serr := time.Parse(time.RFC3339, g.Since)
	covers := false
	for _, l := range lines {
		if l.Event == "given" && l.Grant == g.ID && l.Session == g.Session && l.Kind == strings.Join(g.Kinds, ",") && l.Target == strings.Join(g.Targets, " ") {
			return GrantLogged
		}
		if at, err := time.Parse(time.RFC3339, l.At); err == nil && (serr != nil || !at.After(since)) {
			covers = true
		}
	}
	if !covers {
		return GrantLogLater
	}
	return GrantNotInLog
}

// EndCommand is the line that ends the grant.
func (g GrantView) EndCommand() string { return "sunstack grant end " + g.ID }

// GrantIssues are the live grants that need the user: those that no line in
// the log gives. The others are information.
func GrantIssues(gs []GrantView) []Issue {
	var out []Issue
	for _, g := range gs {
		if g.Log == GrantNotInLog {
			out = append(out, Issue{Kind: "user", Owner: "user", Text: VisibleControls(fmt.Sprintf("grant %s of session %s, %q, is not in the log: end it if you did not give it", g.ID, g.Session, g.Task)), Do: g.EndCommand()})
		}
	}
	return out
}

// Text is the grant on one line.
func (g GrantView) Text() string {
	state := "until " + g.Until
	if g.Ended != "" {
		state = "ended " + g.Ended + " (" + g.Why + ")"
	}
	given := "given in " + orElse(g.Via, "terminal")
	if g.Via == "pick" {
		given = "given by a pick"
	}
	if g.ViaSession != "" {
		given += " (reply typed in session " + g.ViaSession + ")"
	}
	mark := map[string]string{
		GrantNotInLog:  ", not in the log",
		GrantLogLater:  ", the log does not go back to its start",
		GrantLogUnread: ", the log cannot be read",
	}[g.Log]
	return VisibleControls(fmt.Sprintf("%s  session %s  %q  %s: %s  %s, since %s, %s, %d use(s)%s", g.ID, g.Session, g.Task, strings.Join(g.Kinds, ","), strings.Join(g.Targets, ", "), given, g.Since, state, g.Uses, mark))
}

// GrantCommand is the one line the user runs to give a grant.
func GrantCommand(session, task string, targets, kinds []string, length time.Duration) string {
	cmd := fmt.Sprintf("sunstack grant %s --task %s --to %s --kinds %s", session, strconv.Quote(task), strings.Join(targets, ","), strings.Join(kinds, ","))
	if length > 0 && length != grantDefault {
		cmd += " --for " + strconv.Itoa(int(length/time.Hour)) + "h"
	}
	return cmd
}

// CheckGrantArgs validates what a grant names. Targets are normalized.
func CheckGrantArgs(session, task string, targets, kinds []string, length time.Duration) ([]string, time.Duration, error) {
	if !IsSessionID(session) {
		return nil, 0, fail(ExitUsage, "usage", "a grant names the asking session by its session ID (sunstack sessions lists them)")
	}
	if task = strings.TrimSpace(task); task == "" || len([]rune(task)) > 40 || strings.ContainsAny(task, "\n\r\"") {
		return nil, 0, fail(ExitUsage, "usage", "--task takes a label of 1 to 40 characters on one line, with no double quote")
	}
	if len(kinds) == 0 {
		return nil, 0, fail(ExitUsage, "usage", "--kinds takes one or more of %s", strings.Join(GrantKinds, ", "))
	}
	for _, k := range kinds {
		if !slices.Contains(GrantKinds, k) {
			return nil, 0, fail(ExitUsage, "usage", "%s is not a kind a grant covers; only %s. Rule changes, org allow, deny, trust and update stay outside any grant. Closing a session has no kind of its own: a grant that covers resume for it covers the close", k, strings.Join(GrantKinds, ", "))
		}
	}
	if len(targets) == 0 {
		return nil, 0, fail(ExitUsage, "usage", "--to names what the session may act on: a session ID, a folder, team:<name>, host:<name> or all-hosts")
	}
	var norm []string
	for _, t := range targets {
		n, err := NormalTarget(t)
		if err != nil {
			return nil, 0, err
		}
		if !slices.Contains(norm, n) {
			norm = append(norm, n)
		}
	}
	if length == 0 {
		length = grantDefault
	}
	if length < time.Minute || length > grantMax {
		return nil, 0, fail(ExitUsage, "usage", "--for takes 1h to 24h (8h when left out)")
	}
	return norm, length, nil
}

// GiveGrant records a grant for a session that runs now. The command that
// calls it is the user's (core.UserOnly).
func GiveGrant(session, task string, targets, kinds []string, length time.Duration) (*Grant, error) {
	targets, length, err := CheckGrantArgs(session, task, targets, kinds, length)
	if err != nil {
		return nil, err
	}
	s, err := FindSession(session, "")
	if err != nil {
		return nil, fail(ExitFail, "not_found", "no running Claude Code or Codex session %s on this host: a grant is given to a session that runs", session)
	}
	return newGrant(session, s.Tool, task, targets, kinds, length, s.PID, "terminal")
}

func newGrant(session, tool, task string, targets, kinds []string, length time.Duration, pid int, via string) (*Grant, error) {
	raw := make([]byte, 4)
	_, _ = rand.Read(raw)
	g := &Grant{ID: "g" + hex.EncodeToString(raw), Session: session, Tool: tool, Task: strings.TrimSpace(task), Targets: targets, Kinds: slices.Clone(kinds),
		Since: time.Now().UTC().Format(time.RFC3339), Until: time.Now().Add(length).UTC().Format(time.RFC3339), PID: pid, Via: via}
	sort.Strings(g.Kinds)
	if pid > 0 {
		g.Started = ProcStart(pid)
	}
	// The line first, with the record's own time: a record that can be seen has
	// its line, and the log reaches back to its start (inLog).
	grantLog(grantLine{At: g.Since, Event: "given", Grant: g.ID, Session: session, Kind: strings.Join(g.Kinds, ","), Target: strings.Join(targets, " "), Result: via})
	if err := g.save(); err != nil {
		grantLog(grantLine{Event: "ended", Grant: g.ID, Session: session, Result: "not_saved"})
		return nil, fail(ExitFail, "fs", "%v", err)
	}
	return g, nil
}

// A pending request: what sunstack grant --ask recorded for the asking
// session, until the user answers "grant <code>" in that conversation. It is
// good for one use and for pendingFor.
type pendingGrant struct {
	Session string   `json:"session"`
	Task    string   `json:"task"`
	Targets []string `json:"targets"`
	Kinds   []string `json:"kinds"`
	Hours   int      `json:"hours"`
	Code    string   `json:"code"`
	At      string   `json:"at"`
	// The question that may give it by a pick, the CLI that shows it, and
	// the call of Claude Code's question tool that showed it unanswered.
	Tool     string `json:"tool,omitempty"`
	Question string `json:"question,omitempty"`
	Shown    string `json:"shown,omitempty"`
}

const pendingFor = 10 * time.Minute

func pendingPath(session string) string {
	return filepath.Join(grantsDir(), "pending-"+session+".json")
}

// AskGrant records the asking session's request and returns the short code
// of the reply that gives it, and the question whose first option gives it
// ("" when only the reply does). Nothing is granted.
func AskGrant(session, tool, task string, targets, kinds []string, length time.Duration) (code, question string, err error) {
	targets, length, err = CheckGrantArgs(session, task, targets, kinds, length)
	if err != nil {
		return "", "", err
	}
	const letters = "abcdefghjkmnpqrstuvwxyz" // no i, l, o: read aloud and typed by hand
	// Unique among the pending requests of this host: the reply may be typed
	// in any conversation, so the code alone names the request.
	letter := make([]byte, 4)
	for try := 0; ; try++ {
		raw := make([]byte, 4)
		_, _ = rand.Read(raw)
		for i, b := range raw {
			letter[i] = letters[int(b)%len(letters)]
		}
		if other := pendingByCode(string(letter)); other == nil || other.Session == session {
			break
		}
		if try > 50 {
			return "", "", fail(ExitFail, "busy", "no free reply code: too many grant requests wait on this host; try again in 10 minutes")
		}
	}
	p := pendingGrant{Session: session, Task: strings.TrimSpace(task), Targets: targets, Kinds: kinds, Hours: int(length / time.Hour), Code: string(letter), At: time.Now().UTC().Format(time.RFC3339), Tool: tool}
	p.Question = grantQuestion(&p)
	b, _ := json.Marshal(p)
	if err := os.MkdirAll(grantsDir(), 0o700); err != nil {
		return "", "", fail(ExitFail, "fs", "%v", err)
	}
	if err := writeAtomicMode(pendingPath(session), b, 0o600); err != nil {
		return "", "", fail(ExitFail, "fs", "%v", err)
	}
	grantLog(grantLine{Event: "asked", Session: session, Kind: strings.Join(kinds, ","), Target: strings.Join(targets, " ")})
	return p.Code, p.Question, nil
}

var chatGrantRe = regexp.MustCompile(`^grant\s+(?:(no)\s+)?([a-z]{2,8})$`)

// grantReply is the parts of a prompt that answers a grant request, nil for
// any other prompt.
func grantReply(prompt string) []string {
	return chatGrantRe.FindStringSubmatch(strings.ToLower(strings.TrimSpace(prompt)))
}

// RefuseGrantReply refuses text that Sunstack is asked to type and that
// answers a grant request: only the user types that.
func RefuseGrantReply(text string) error {
	if grantReply(text) == nil {
		return nil
	}
	return fail(ExitUsage, "grant_reply", "%q is a reply to a grant request, and only the user gives it, by typing it. Sunstack did not enter it. If it is meant as an ordinary prompt, word it differently", strings.TrimSpace(text))
}

// enteredReply reports whether Sunstack entered the reply to this request
// into any pane since the request was made (the code did not exist before).
// A record that cannot be read is an error.
func enteredReply(p *pendingGrant) (bool, error) {
	at, err := time.Parse(time.RFC3339, p.At)
	if err != nil {
		return false, err
	}
	files, err := os.ReadDir(driveDir())
	if os.IsNotExist(err) {
		return false, nil // nothing was ever entered
	} else if err != nil {
		return false, err
	}
	for _, f := range files {
		if !strings.HasPrefix(f.Name(), "sent-") && !strings.HasPrefix(f.Name(), "held-") || !strings.HasSuffix(f.Name(), ".json") {
			continue
		}
		path := filepath.Join(driveDir(), f.Name())
		st, err := os.Stat(path)
		if err == nil && st.ModTime().Before(at) {
			continue
		}
		var b []byte
		if err == nil {
			b, err = os.ReadFile(path)
		}
		if os.IsNotExist(err) {
			continue // a record drive took away meanwhile
		}
		var h held
		if err == nil {
			err = json.Unmarshal(b, &h)
		}
		if err != nil {
			return false, fmt.Errorf("%s: %w", f.Name(), err)
		}
		if m := grantReply(h.Line); m != nil && m[2] == p.Code {
			return true, nil
		}
	}
	return false, nil
}

func readPending(path string) *pendingGrant {
	b, err := os.ReadFile(path)
	var p pendingGrant
	if err != nil || json.Unmarshal(b, &p) != nil || !IsSessionID(p.Session) || path != pendingPath(p.Session) {
		return nil
	}
	return &p
}

// pendingByCode is the pending request of this host with that reply code,
// whatever its age; nil when there is none.
func pendingByCode(code string) *pendingGrant {
	files, _ := filepath.Glob(filepath.Join(grantsDir(), "pending-*.json"))
	for _, f := range files {
		if p := readPending(f); p != nil && p.Code == code {
			return p
		}
	}
	return nil
}

func (p *pendingGrant) expired() bool {
	at, err := time.Parse(time.RFC3339, p.At)
	return err != nil || time.Since(at) > pendingFor
}

// ChatGrant is the prompt hook's part: the user answered a grant request in
// a conversation. session is the conversation the prompt was submitted in,
// prompt what was submitted. It returns the line the hook adds to the prompt, or "" when
// the prompt is not an answer to a grant request.
//
// "grant <code>" turns the pending request with that code into a live grant
// for the session that asked: this session's own request, or, typed in
// another of the user's conversations on this host, another session's.
// "grant no" and "grant end" drop this session's own request, and
// "grant no <code>" the request with that code.
//
// What counts as the user's word is decided here and nowhere else: the
// prompt hook of a submitted prompt. A line Sunstack itself entered into any
// pane of this host is never a yes, and neither is a hook call made by the
// session that asked.
func ChatGrant(session, prompt string, pid int, tool string) string {
	for _, name := range CLINames() {
		c := cliOf(name)
		if c.question == nil || c.question.inPrompt == nil {
			continue
		}
		if q, answer, ok := c.question.inPrompt(prompt); ok && IsSessionID(session) {
			if !picksOn(name) {
				return ""
			}
			return grantPick(session, name, q, answer, "", pid)
		}
	}
	m := grantReply(prompt)
	if m == nil || !IsSessionID(session) {
		return ""
	}
	said, byCode := m[2], m[1] != ""
	own := readPending(pendingPath(session))
	p := own
	plain := !byCode && (said == "no" || said == "end") // this session's own request
	if byCode || (!plain && (own == nil || own.Code != said)) {
		// Not this session's own request by its code: the one with that code.
		if other := pendingByCode(said); other != nil {
			p = other
		} else if byCode || own == nil {
			return "[sunstack] no grant: no pending request has that code on this host (sunstack grant --ask makes one, good for 10 minutes). Nothing changed."
		}
	}
	if p == nil {
		return "[sunstack] no grant: this session has no pending request (sunstack grant --ask makes one). To drop another session's request: grant no <code>."
	}
	drop := func() { os.Remove(pendingPath(p.Session)) }
	note := func(event, result, text string) string {
		grantLog(grantLine{Event: event, Session: p.Session, Kind: strings.Join(p.Kinds, ","), Target: strings.Join(p.Targets, " "), Result: result})
		return "[sunstack] " + text
	}
	if p.expired() {
		drop()
		return note("refused", "request_expired", "no grant: the request is older than 10 minutes. Ask again with sunstack grant --ask.")
	}
	if byCode || plain {
		drop()
		return note("refused", "declined", "the pending grant request was dropped. Nothing was granted.")
	}
	// What Sunstack typed is not the user's word. The hook may run in a
	// process that all Codex sessions share, which does not know the pane.
	if entered, err := enteredReply(p); err != nil {
		return note("refused", "record_unreadable", "no grant: sunstack cannot read its record of the lines it entered, so it cannot tell that the user typed this one ("+err.Error()+"). The user can run the line in a terminal instead. Nothing changed.")
	} else if entered {
		drop()
		return note("refused", "typed_by_sunstack", "no grant: that line was entered into a pane by sunstack, not typed by the user. The request was dropped; ask again with sunstack grant --ask.")
	}
	if said != p.Code {
		return note("refused", "wrong_code", "no grant: that code does not match the pending request. Nothing changed.")
	}
	if p.Session == session {
		drop()
		g, err := newGrant(session, tool, p.Task, p.Targets, p.Kinds, time.Duration(p.Hours)*time.Hour, pid, "chat")
		if err != nil {
			return "[sunstack] no grant: it could not be recorded."
		}
		return givenLine(g, "in this conversation")
	}
	// Another session asked. It must run, so the grant can end with it, and
	// this hook call must not be its own doing.
	asked, err := FindSession(p.Session, "")
	if err != nil || asked.PID <= 0 {
		drop()
		return note("refused", "not_running", "no grant: the session that asked ("+p.Session+") no longer runs. The request was dropped.")
	}
	if slices.Contains(Ancestors(), asked.PID) {
		drop()
		return note("refused", "own_request", "no grant: this hook call was made by the session that asked, not by a prompt of the user. The request was dropped; only the user answers it.")
	}
	drop()
	g, err := newGrantFrom(p, asked, session)
	if err != nil {
		return "[sunstack] no grant: it could not be recorded."
	}
	who := asked.Tool + " session " + p.Session
	if name := orElse(asked.Label, asked.Name); name != "" {
		who = asked.Tool + " session " + name + " (" + p.Session + ")"
	}
	return VisibleControls(fmt.Sprintf("[sunstack] The user gave grant %s from this conversation to another session: %s in %s. Task %q: %s on %s, until %s. That session is told at its next prompt; this session got nothing. End it with sunstack grant end %s (the user, in a terminal).",
		g.ID, who, orElse(asked.Cwd, "an unknown folder"), g.Task, strings.Join(g.Kinds, ", "), strings.Join(g.Targets, ", "), g.Until, g.ID))
}

// givenLine tells the asking session of the grant it just got.
func givenLine(g *Grant, how string) string {
	return fmt.Sprintf("[sunstack] The user gave grant %s %s for %q: %s on %s, until %s. Name it on each use (--grant %s). It ends at that time, on /clear, when this session ends, or with sunstack grant end %s.",
		g.ID, how, g.Task, strings.Join(g.Kinds, ", "), strings.Join(g.Targets, ", "), g.Until, g.ID, g.ID)
}

// newGrantFrom records the grant of a request answered in another
// conversation (via), for the running session that asked.
func newGrantFrom(p *pendingGrant, asked *HostSession, via string) (*Grant, error) {
	g, err := newGrant(p.Session, asked.Tool, p.Task, p.Targets, p.Kinds, time.Duration(p.Hours)*time.Hour, asked.PID, "chat")
	if err != nil {
		return nil, err
	}
	g.ViaSession, g.Untold = via, true
	return g, g.save()
}

// GrantNotice tells a session, once, of the live grants the user gave it
// from another conversation: the line its prompt hook adds. "" when there
// is nothing to tell.
func GrantNotice(session string) string {
	var out []string
	for _, g := range Grants(false) {
		if g.Session != session || !g.Untold {
			continue
		}
		g.Untold = false
		if g.save() != nil {
			continue
		}
		out = append(out, fmt.Sprintf("[sunstack] The user gave this session grant %s in another conversation for %q: %s on %s, until %s. Name it on each use (--grant %s). It ends at that time, on /clear, when this session ends, or with sunstack grant end %s.",
			g.ID, g.Task, strings.Join(g.Kinds, ", "), strings.Join(g.Targets, ", "), g.Until, g.ID, g.ID))
	}
	return strings.Join(out, " ")
}

// CLIAncestor is the nearest process above this one that is a Claude Code or
// Codex CLI, for a hook that the CLI runs: 0 when none is found.
func CLIAncestor() int {
	for _, pid := range Ancestors() {
		cmd, done := quick("ps", "-o", "comm=", "-p", strconv.Itoa(pid))
		b, err := cmd.Output()
		done()
		name := strings.ToLower(filepath.Base(strings.TrimSpace(string(b))))
		if err == nil && (name == "node" || slices.ContainsFunc(CLINames(), func(n string) bool { return strings.Contains(name, n) })) {
			return pid
		}
	}
	return 0
}

// EndGrant ends one grant. holder: the calling session, which may end only
// its own; empty for the user.
func EndGrant(id, holder string) (*Grant, error) {
	g := loadGrant(id)
	if g == nil {
		return nil, fail(ExitFail, "not_found", "no grant %s (sunstack grant lists them)", id)
	}
	if holder != "" && g.Session != holder {
		return nil, fail(ExitUsage, "user_only", "grant %s is another session's: only the user ends it, in a terminal", id)
	}
	if !g.live() {
		return g, nil
	}
	why := "user"
	if holder != "" {
		why = "holder"
	}
	g.end(why)
	return g, nil
}

// EndGrantsOfProcess ends the live grants given to a session of one of
// these CLI processes: /clear starts a new conversation in the same process.
func EndGrantsOfProcess(pids []int, why string) {
	for _, g := range Grants(false) {
		if g.PID > 0 && slices.Contains(pids, g.PID) {
			g.end(why)
		}
	}
}

// Ancestors are the process IDs above this one, nearest first.
func Ancestors() []int {
	var out []int
	for pid := os.Getppid(); pid > 1 && len(out) < 8; {
		out = append(out, pid)
		cmd, done := quick("ps", "-o", "ppid=", "-p", strconv.Itoa(pid))
		b, err := cmd.Output()
		done()
		next, cerr := strconv.Atoi(strings.TrimSpace(string(b)))
		if err != nil || cerr != nil {
			break
		}
		pid = next
	}
	return out
}

// UseGrant checks one action of the asking session against the grant it
// names, counts the use and writes it to the log. Refusals: no_grant,
// out_of_scope, expired, each with the one command that fixes it.
func UseGrant(session, id, kind string, t GrantTarget) error {
	ask := func(targets []string) string {
		if len(targets) == 0 {
			targets = []string{"<target>"}
		}
		return "ask with sunstack grant --ask --task \"<what this is for>\" --to " + strings.Join(targets, ",") + " --kinds " + kind + ": the user then replies \"grant <code>\" in this conversation, or runs in a terminal: " + GrantCommand(session, "<what this is for>", targets, []string{kind}, 0)
	}
	want := []string{}
	switch {
	case t.Session != "":
		want = []string{t.Session}
	case t.Host != "":
		want = []string{"host:" + t.Host}
	case t.Team != "":
		want = []string{"team:" + t.Team}
	case t.Folder != "":
		want = []string{"folder:" + t.Folder}
	}
	refuse := func(reason, format string, a ...any) error {
		grantLog(grantLine{Event: "refused", Grant: id, Session: session, Kind: kind, Target: t.String(), Result: reason})
		return fail(ExitClaim, reason, format, a...)
	}
	if id == "" {
		for _, g := range Grants(false) {
			if g.Session == session && slices.Contains(g.Kinds, kind) && g.covers(t) {
				return refuse("no_grant", "this needs a grant, and grant %s (%q) covers it: name it with --grant %s", g.ID, g.Task, g.ID)
			}
		}
		return refuse("no_grant", "this session has no grant to %s %s; %s", kind, t, ask(want))
	}
	g := loadGrant(id)
	switch {
	case g == nil:
		return refuse("no_grant", "no grant %s; %s", id, ask(want))
	case g.Session != session:
		return refuse("no_grant", "grant %s was given to another session; a grant never moves. %s", id, ask(want))
	case !g.live():
		why := map[string]string{"time": "its time is over", "clear": "the session was cleared", "process": "the session it was given to ended", "user": "the user ended it", "holder": "the session ended it"}[g.Why]
		return refuse("expired", "grant %s (%q) has ended: %s. For a new one, ask again with sunstack grant --ask (the user replies in this conversation), or %s", id, g.Task, why, "the user runs in a terminal: "+GrantCommand(session, g.Task, g.Targets, g.Kinds, 0))
	case !slices.Contains(g.Kinds, kind):
		return refuse("out_of_scope", "grant %s (%q) covers %s, not %s. For a grant that does, ask with sunstack grant --ask (the user replies in this conversation), or %s", id, g.Task, strings.Join(g.Kinds, ", "), kind, "the user runs in a terminal: "+GrantCommand(session, g.Task, g.Targets, append(slices.Clone(g.Kinds), kind), 0))
	case !g.covers(t):
		return refuse("out_of_scope", "grant %s (%q) covers %s, not %s. For a grant that does, ask with sunstack grant --ask (the user replies in this conversation), or %s", id, g.Task, strings.Join(g.Targets, ", "), t, "the user runs in a terminal: "+GrantCommand(session, g.Task, append(slices.Clone(g.Targets), want...), g.Kinds, 0))
	}
	g.Uses, g.LastUse = g.Uses+1, now()
	_ = g.save()
	grantLog(grantLine{Event: "used", Grant: id, Session: session, Kind: kind, Target: t.String(), Result: "ok"})
	return nil
}

// InsideOwn reports whether a target is the asking session's own ground,
// where it acts with no grant as before: a session of its own team, one in
// its folder or below, or one it started.
func InsideOwn(p *Project, askerDir, asker, targetDir, targetTeamRoot, targetSession, socket, pane string) bool {
	if p != nil && (targetTeamRoot != "" && realPath(targetTeamRoot) == realPath(p.Root) || under(targetDir, p.Root)) {
		return true
	}
	if under(targetDir, askerDir) {
		return true
	}
	if IsSessionID(asker) {
		if r := readRan(targetSession); targetSession != "" && r.StartedBy != nil && r.StartedBy.SessionID == asker {
			return true
		}
		if pane != "" {
			if mark, err := quickTmux(socket, "display-message", "-p", "-t", pane, "#{@sunstack_started_by}"); err == nil && strings.Contains(string(mark), `"`+asker+`"`) {
				return true
			}
		}
	}
	return false
}

// LocalTarget is a session of this host as a grant target.
func LocalTarget(session, dir string) GrantTarget {
	t := GrantTarget{Session: session, Folder: dir, Host: localHostName()}
	if p, err := FindProject(dir); err == nil && p != nil && dir != "" {
		t.Team = p.Slug()
	}
	return t
}

// IsReply reports whether a send to recipient answers a message the caller
// received from it: msgID is in the session's host inbox (pending, taken or
// archived), or in the inbox of the agent it sends as, and it came from
// that recipient. Answering what one was sent needs no grant.
func IsReply(session string, p *Project, agent, msgID, recipient string) bool {
	if !msgIDRe.MatchString(msgID) {
		return false
	}
	var m *Message
	if IsSessionID(session) {
		for _, dir := range []string{hostInboxDir(session), hostTakenDir(session), hostArchive()} {
			if got, err := parseMessage(filepath.Join(dir, msgID+".md")); err == nil && got.To == "session "+session {
				m = got
				break
			}
		}
	}
	if m == nil && p != nil && agent != "" {
		if got := p.findMessage(msgID); got != nil && got.To == agent {
			m = got
		}
	}
	if m == nil {
		return false
	}
	from := m.From
	if m.FromHost != "" && !strings.HasPrefix(from, m.FromHost+":") {
		from = m.FromHost + ":" + from
	}
	return recipient == m.From || recipient == from || m.FromSession != "" && (recipient == m.FromSession || recipient == m.FromHost+":"+m.FromSession)
}
