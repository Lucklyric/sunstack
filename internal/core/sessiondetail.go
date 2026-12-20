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

// One session on request (sunstack session <id>): its full facts, then its
// recent prompts and replies, then a part of its transcript by range. Each
// is one read-only call, asked for only when the list's row is not enough.

// SessionDetail is every fact of one session. Team, agent and pane are
// facts here, each absent when it does not apply.
type SessionDetail struct {
	Schema int `json:"schema"`
	Session
	Origin   string `json:"origin"` // cli, app or exec
	Team     string `json:"team,omitempty"`
	TeamRoot string `json:"team_root,omitempty"`
	Agent    string `json:"agent,omitempty"`
	Label    string `json:"label,omitempty"`
	// The tmux pane, when one is proven. Otherwise pane_reason says why
	// there is none: not_running, no_pane (it runs in no pane of the tmux
	// servers read) or ambiguous_thread.
	Pane       string `json:"pane,omitempty"`
	Where      string `json:"where,omitempty"`
	PaneProof  string `json:"pane_proof,omitempty"` // screen or stated, when no process evidence ties the pane
	PaneReason string `json:"pane_reason,omitempty"`
	// With ambiguous_thread: the panes whose window may show this thread.
	PaneCandidates []string `json:"pane_candidates,omitempty"`
	Launcher       string   `json:"launcher,omitempty"`
	Model          string   `json:"model,omitempty"`
	Title          string   `json:"title,omitempty"`
	Resume         string   `json:"resume,omitempty"` // for a session that does not run
	Record         string   `json:"record,omitempty"` // the transcript or thread file on its host
	Bytes          int64    `json:"bytes"`
	// Prompts the user typed, over the whole record. Only with --prompts:
	// counting reads the whole record, which can be hundreds of megabytes.
	Prompts *int `json:"prompts,omitempty"`
	// Subagent threads of this session: no rows of the list.
	Subagents []Subagent `json:"subagents"`
	// LiveAsOf: the state and pane are from the connector's look at this
	// time, not from a look by this call (--fresh makes one).
	LiveAsOf string `json:"live_as_of,omitempty"`
}

// Subagent is one subagent thread of a session.
type Subagent struct {
	ID         string `json:"id"`
	LastActive string `json:"last_active"`
	State      string `json:"state"` // not_running, or unknown while its parent runs
}

// findSession resolves ref among this host's sessions: a session ID, the
// start of one (8 characters or more) or a session's name, when exactly one
// session fits.
// It serves the reads of a record's text, which show no live state, so it
// may use the connector's look.
func findSession(ref string) (*Session, error) {
	s, _, _, err := resolveSession(ref, true)
	return s, err
}

// resolveSession looks at the processes itself, unless cached is set and
// the connector's look may be used: asOf is then that look's time.
func resolveSession(ref string, cached bool) (found *Session, issues []ScanIssue, asOf time.Time, err error) {
	defer saveRecords()
	s, issues, asOf, err := resolveIn(ref, cached)
	return s, issues, asOf, err
}

func resolveIn(ref string, cached bool) (*Session, []ScanIssue, time.Time, error) {
	look, lookNotes, lookIssues, asOf, useLook := cachedLookFor(cached)
	pick := func(rows []*Session) ([]*Session, *Session) {
		var found []*Session
		for _, s := range rows {
			if s.ID == ref {
				return nil, s
			}
			if len(ref) >= 8 && strings.HasPrefix(s.ID, ref) || s.Name != "" && s.Name == ref {
				found = append(found, s)
			}
		}
		return found, nil
	}
	// The records answer an ID, or the start of one, by themselves. Then
	// only that session's tool is looked at among the processes.
	dirs := readClaudeDirs()
	records, _ := sessionRecords(dirs, true)
	var issues []ScanIssue
	var all []*Session
	if found, exact := pick(records); exact != nil || len(found) == 1 && strings.HasPrefix(found[0].ID, ref) {
		if exact == nil {
			exact = found[0]
		}
		want := map[string]bool{exact.Tool: true}
		var live []*HostSession
		var notes []string
		switch {
		case exact.Archived:
		case useLook:
			live, notes, issues, want = look, lookNotes, lookIssues, nil
		default:
			live, notes, issues = scanTools(dirs, nil, want["claude"], want["codex"])
		}
		all = joinRecords(records, live, notes, want)
	} else {
		// A name, or a session with no record yet: the whole look.
		dirs = claudeConfigDirs(false)
		var live []*HostSession
		var notes []string
		if useLook {
			live, notes, issues = look, lookNotes, lookIssues
		} else {
			live, notes, issues = scanWithIssues(dirs, nil)
		}
		records, _ = sessionRecords(dirs, true)
		all = joinRecords(records, live, notes, nil)
	}
	found, exact := pick(all)
	switch {
	case exact != nil:
		return exact, issues, asOf, nil
	case len(found) == 0:
		return nil, nil, asOf, fail(ExitFail, "not_found", "no session %s in this host's records (sunstack sessions lists them)", ref)
	case len(found) == 1:
		return found[0], issues, asOf, nil
	}
	e := fail(ExitFail, "ambiguous", "%d sessions fit %s; use a full session ID", len(found), ref)
	e.Candidates = found
	return nil, nil, asOf, e
}

// SessionFacts is one session's facts from a look at the processes by this
// call: what every action decides by.
func SessionFacts(ref string, countPrompts bool) (*SessionDetail, error) {
	return SessionRead(ref, countPrompts, true)
}

// SessionRead is sunstack session <id>, a read: unless fresh is set it may
// use the connector's look, and then says so in live_as_of.
func SessionRead(ref string, countPrompts, fresh bool) (*SessionDetail, error) {
	s, issues, asOf, err := resolveSession(ref, !fresh)
	if err != nil {
		return nil, err
	}
	defer saveRecords()
	s.setReach()
	d := &SessionDetail{Schema: 1, Session: *s, Origin: s.origin, Record: s.path, Subagents: []Subagent{}, LiveAsOf: liveStamp(asOf)}
	hs := s.live
	if hs == nil {
		hs = &HostSession{Tool: s.Tool, SessionID: s.ID, Cwd: s.Folder, Status: "closed"}
	}
	teams := discoverTeams([]*HostSession{hs}, false)
	if s.live != nil {
		classify([]*HostSession{hs}, teams)
	} else {
		hs.setTeam(teams)
	}
	d.Team, d.TeamRoot, d.Agent, d.Label = hs.TeamName, hs.TeamRoot, hs.Agent, hs.Label
	rec := readRan(s.ID)
	d.Launcher = rec.Launcher
	switch {
	case s.live != nil && s.live.Pane != "":
		d.Pane, d.Where, d.PaneProof = s.live.Pane, s.live.Where, s.live.PaneProof
		if s.live.Launcher != "" {
			d.Launcher = s.live.Launcher
		}
	case s.live != nil:
		d.PaneReason = "no_pane"
	case s.Reason == "held_no_window":
		d.PaneReason = "no_pane" // if it runs, it runs in no pane Sunstack reads
	case s.Reason == "ambiguous_thread":
		d.PaneReason = "ambiguous_thread"
		for _, issue := range issues {
			for _, c := range issue.Candidates {
				if c.ID == s.ID && issue.Pane != "" {
					d.PaneCandidates = append(d.PaneCandidates, issue.Pane)
				}
			}
		}
	default:
		d.PaneReason = "not_running"
	}
	if s.State == "not_running" {
		d.Resume = "sunstack reopen " + s.ID
		if ValidLauncherName(d.Launcher) {
			d.Resume += " --launcher " + d.Launcher
		}
	}
	if st, err := os.Stat(s.path); s.path != "" && err == nil {
		d.Bytes = st.Size()
		if !s.Archived { // an archived thread is stored compressed
			d.Title = maskTokens(recordActivity(s).Title)
			d.Model = recordFact(s.path, st, func(r *recordFacts) **string { return &r.Model }, func() string { return recordModel(s.path, s.Tool) })
		}
		if countPrompts && !s.Archived {
			n := recordFact(s.path, st, func(r *recordFacts) **int { return &r.Prompts }, func() (n int) {
				eachTurn(s.path, s.Tool, func(t ChatTurn) {
					if t.Role == "user" {
						n++
					}
				})
				return n
			})
			d.Prompts = &n
		}
	}
	running := s.State == "active" || s.State == "idle" || s.State == "pending"
	for _, k := range subagentRecords(s) {
		sub := Subagent{ID: k.ID, LastActive: k.at.UTC().Format("2006-01-02T15:04:05Z"), State: "not_running"}
		if running {
			sub.State = "unknown"
		}
		d.Subagents = append(d.Subagents, sub)
	}
	return d, nil
}

// subagentRecords lists a session's subagent threads, newest first: Codex
// threads that name it as their parent, and the transcripts in a Claude Code
// session's subagents folder.
func subagentRecords(s *Session) []*Session {
	var out []*Session
	add := func(id, path string) {
		if st, err := os.Stat(path); err == nil {
			out = append(out, &Session{ID: id, path: path, at: st.ModTime()})
		}
	}
	if s.Tool == "claude" && s.path != "" {
		files, _ := filepath.Glob(filepath.Join(strings.TrimSuffix(s.path, ".jsonl"), "subagents", "*.jsonl"))
		for _, f := range files {
			add(strings.TrimSuffix(filepath.Base(f), ".jsonl"), f)
		}
	}
	if s.Tool == "codex" && s.path != "" {
		// A subagent thread is filed by the day it began, in its parent's home.
		home := filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(s.path))))
		files, _ := filepath.Glob(filepath.Join(home, "*", "*", "*", "rollout-*.jsonl"))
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
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].at.After(out[j-1].at); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// recordModel is the model a record names last, from its end.
func recordModel(path, tool string) string {
	model := ""
	for _, l := range bytes.Split(tail(path, chatTail), []byte("\n")) {
		var e struct {
			Type    string `json:"type"`
			Message struct {
				Model string `json:"model"`
			} `json:"message"`
			Payload struct {
				Model string `json:"model"`
			} `json:"payload"`
		}
		if !bytes.Contains(l, []byte(`"model"`)) || json.Unmarshal(l, &e) != nil {
			continue
		}
		switch {
		case tool == "claude" && e.Type == "assistant" && e.Message.Model != "" && e.Message.Model != "<synthetic>":
			model = e.Message.Model
		case tool == "codex" && e.Type == "turn_context" && e.Payload.Model != "":
			model = e.Payload.Model
		}
	}
	return model
}

// eachTurn reads a whole record in parts and calls f for each prompt and
// reply text, in order, with the same rules as ChatTurns.
func eachTurn(path, tool string, f func(ChatTurn)) {
	file, err := os.Open(path)
	if err != nil {
		return
	}
	defer file.Close()
	r := bufio.NewReaderSize(file, 1<<20)
	var part []byte
	flush := func() {
		var turns []ChatTurn
		if tool == "codex" {
			turns = codexTurns(part)
		} else {
			turns = claudeTurns(part)
		}
		for _, t := range turns {
			f(t)
		}
		part = part[:0]
	}
	for {
		line, err := r.ReadBytes('\n')
		part = append(part, line...)
		if len(part) >= 4<<20 || err != nil {
			flush()
		}
		if err != nil {
			return
		}
	}
}

// SessionTurns is the answer of session --chat and --transcript: turns
// From to To of Total, numbered from 1 at the record's start. Secrets the
// pane redaction covers are masked.
type SessionTurns struct {
	Schema    int        `json:"schema"`
	SessionID string     `json:"session_id"`
	Tool      string     `json:"tool"`
	Host      string     `json:"host"`
	Total     int        `json:"total,omitempty"`
	From      int        `json:"from,omitempty"`
	To        int        `json:"to,omitempty"`
	Turns     []ChatTurn `json:"turns"`
}

// transcriptSpan is the most prompt and reply texts one --transcript call
// returns.
const transcriptSpan = 200

// SessionRecent is session <id> --chat: the last n prompts with their
// replies, from the record's end.
func SessionRecent(ref string, n int) (*SessionTurns, error) {
	s, err := findSession(ref)
	if err != nil {
		return nil, err
	}
	out := &SessionTurns{Schema: 1, SessionID: s.ID, Tool: s.Tool, Host: s.Host, Turns: []ChatTurn{}}
	if s.path == "" {
		return nil, fail(ExitFail, "no_record", "session %s runs and has written no record yet", s.ID)
	}
	if s.Archived {
		return nil, fail(ExitFail, "archived", "thread %s is archived and stored compressed; unarchive it in Codex to read it", s.ID)
	}
	out.Turns = append(out.Turns, ChatTurns(s.path, s.Tool, n)...)
	return out, nil
}

// SessionRange is session <id> --transcript: the prompt and reply texts
// numbered from to to (1 is the first of the record; 0 for to is the last),
// at most transcriptSpan of them.
func SessionRange(ref string, from, to int) (*SessionTurns, error) {
	s, err := findSession(ref)
	if err != nil {
		return nil, err
	}
	if s.path == "" {
		return nil, fail(ExitFail, "no_record", "session %s runs and has written no record yet", s.ID)
	}
	if s.Archived {
		return nil, fail(ExitFail, "archived", "thread %s is archived and stored compressed; unarchive it in Codex to read it", s.ID)
	}
	out := &SessionTurns{Schema: 1, SessionID: s.ID, Tool: s.Tool, Host: s.Host, Turns: []ChatTurn{}}
	var all []ChatTurn
	eachTurn(s.path, s.Tool, func(t ChatTurn) { all = append(all, t) })
	out.Total = len(all)
	if to <= 0 || to > len(all) {
		to = len(all)
	}
	if from <= 0 {
		from = max(1, to-transcriptSpan+1)
	}
	if from > to {
		return out, nil
	}
	if to-from+1 > transcriptSpan {
		return nil, fail(ExitUsage, "usage", "--transcript returns at most %d entries a call; ask for a shorter range", transcriptSpan)
	}
	out.From, out.To = from, to
	for _, t := range all[from-1 : to] {
		t.Text = maskTokens(t.Text)
		out.Turns = append(out.Turns, t)
	}
	return out, nil
}
