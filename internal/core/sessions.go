package core

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The session list (sunstack sessions). A session is one Claude Code
// transcript or one Codex thread on this host, found from the CLIs' own
// record files, whether or not it runs, has a tmux pane or works in a team.
// The process scan (scan.go) adds only what runs now. Team, agent and pane
// are further facts of a session (sunstack session <id>), never a condition
// for listing it.

// Session is the minimal row: what every reader gets first.
type Session struct {
	ID         string `json:"id"`
	Tool       string `json:"tool"` // claude or codex
	Host       string `json:"host"`
	Folder     string `json:"folder"`           // its working folder; empty when the record names none
	State      string `json:"state"`            // see SessionStates
	Reason     string `json:"reason,omitempty"` // why the state is unknown
	LastActive string `json:"last_active"`      // the record file's last write, UTC
	Name       string `json:"name,omitempty"`   // only when Sunstack or the CLI has one
	// Only on a row that comes from another host's last snapshot because the
	// host did not answer: why (no_answer, restricted, old_version, ...)
	// and the time of that snapshot.
	SourceReason string `json:"source_reason,omitempty"`
	AsOf         string `json:"as_of,omitempty"`
	// Archived: a Codex thread the user archived, listed with --archived.
	Archived bool `json:"archived,omitempty"`
	// With --match: the field that holds the text (folder, name, team or
	// title, the first of them in that order).
	Matched string `json:"matched,omitempty"`
	// With --reach or --detail, and always in sunstack session: how a
	// message gets to it now (now, next_prompt, resume, none), why it is not
	// now, and what changes that (reach.go).
	Reach       string `json:"reach,omitempty"`
	ReachReason string `json:"reach_reason,omitempty"`
	ReachFix    string `json:"reach_fix,omitempty"`
	// Only with --detail, each when known: how it was started (cli, app,
	// exec), its team and agent, its tmux pane, its title, and the first
	// line of its last prompt and of its last reply, with tokens masked.
	Origin     string `json:"origin,omitempty"`
	Team       string `json:"team,omitempty"`
	Agent      string `json:"agent,omitempty"`
	Pane       string `json:"pane,omitempty"`
	Title      string `json:"title,omitempty"`
	LastPrompt string `json:"last_prompt,omitempty"`
	LastReply  string `json:"last_reply,omitempty"`

	origin    string       // cli, app or exec
	path      string       // the record file
	at        time.Time    // LastActive
	label     string       // another host's agent session: <id>_<task>@<host>
	headless  bool         // a run of claude -p
	subagents int          // subagent threads of this session (Codex)
	live      *HostSession // the running process, when the scan lists it
}

// SessionStates are the states of a session and the one rule of each, in the
// order the help prints them.
var SessionStates = [][2]string{
	{"pending", "its CLI runs and waits on the user: an approval prompt, a menu or a question"},
	{"active", "its CLI runs and is in a turn (a Codex session with no tmux pane also shows active while it waits on an approval, which only the pane shows)"},
	{"idle", "its CLI runs and waits at its prompt"},
	{"not_running", "its record is on this host and no running CLI process holds it"},
	{"unknown", "it cannot be told, and reason says why: held_no_window (a running Codex process holds this thread's record and no window is proven for it: it may run outside tmux or in the app, or its window closed), ambiguous_thread (the same, and a Codex window in its folder has no proven thread, so it may be that window's), no_scan (this tool's processes were not looked at), scan_failed (the look was incomplete), cli_state (the CLI reports no state)"},
}

// sessionState maps the status word of the process scan (HostSession.Status)
// to the session state. legacyStatus is its inverse for the older views
// (org, tmux tree, the dashboard feed), which keep their words. These two
// functions are the only place the two vocabularies meet.
func sessionState(status string) (state, reason string) {
	switch status {
	case "busy":
		return "active", ""
	case "waiting", "blocked":
		return "pending", ""
	case "idle", "stale":
		return "idle", ""
	case "closed":
		return "not_running", ""
	}
	return "unknown", "cli_state"
}

func legacyStatus(s *Session) string {
	if s.live != nil {
		return s.live.Status
	}
	switch s.State {
	case "active":
		return "busy"
	case "pending":
		return "waiting"
	case "idle":
		return "idle"
	case "not_running":
		return "closed"
	}
	return "unknown"
}

// SessionFilter narrows the list. The zero value keeps every session.
type SessionFilter struct {
	States []string  `json:"states,omitempty"` // any of these states
	Since  time.Time `json:"since"`            // last activity at or after
	Host   string    `json:"host,omitempty"`   // another host of the org, or all
	Folder string    `json:"folder,omitempty"` // this working folder (and with Below, what is under it)
	Tool   string    `json:"tool,omitempty"`
	Origin string    `json:"origin,omitempty"`  // cli, app or exec
	Team   string    `json:"team,omitempty"`    // a team's name or ID
	NoTeam bool      `json:"no_team,omitempty"` // only sessions whose folder is in no team
	Limit  int       `json:"limit,omitempty"`   // rows at most, newest activity first; 0 for all
	// Archived: include the archived Codex threads, which are left out and
	// only counted otherwise.
	Archived bool `json:"archived,omitempty"`
	// Detail: add to each shown row the facts a caller judges by (origin,
	// team, agent, pane, title, last prompt and reply).
	Detail bool `json:"detail,omitempty"`
	// Reach: add reach to each shown row.
	Reach bool `json:"reach,omitempty"`
	// Below: Folder also keeps the sessions of every folder under it.
	Below bool `json:"below,omitempty"`
	// Match: only sessions with this text in their folder, name, team or
	// title, letter case ignored. Each row names the field in matched.
	Match string `json:"match,omitempty"`
	// Group: answer with one row per group of these keys (GroupKeys) in
	// place of the sessions. GroupSince leaves out the groups whose newest
	// activity is before it, and counts them.
	Group      []string  `json:"group,omitempty"`
	GroupSince time.Time `json:"group_since,omitzero"`
	// Cached: a read may use the connector's last look at the processes
	// (cache.go). Set by the read commands only, never sent.
	Cached bool `json:"-"`
}

// SessionList is the answer of sunstack sessions.
type SessionList struct {
	Schema   int        `json:"schema"`
	Host     string     `json:"host"`
	At       string     `json:"at"`
	Total    int        `json:"total"`         // sessions before any filter
	Matched  int        `json:"matched"`       // after the filters, before the limit
	Cut      int        `json:"cut,omitempty"` // rows the limit left out
	Archived int        `json:"archived_not_shown,omitempty"`
	Sessions []*Session `json:"sessions"`
	// With --group: the keys, the groups in place of the sessions, and how
	// many groups are older than the days shown.
	GroupBy []string        `json:"group_by,omitempty"`
	Groups  []*SessionGroup `json:"groups,omitempty"`
	Older   int             `json:"older_groups,omitempty"`
	// LiveAsOf: the states are from the connector's look at this time, not
	// from a look by this call (--fresh makes one).
	LiveAsOf string   `json:"live_as_of,omitempty"`
	Notes    []string `json:"notes,omitempty"`
	// Hosts: with --host, where each host's rows come from.
	Hosts []HostSource `json:"hosts,omitempty"`
	// Honors: the newer options this answer applied (detail, reach, below,
	// match, group). A host that leaves one out runs a version before it.
	Honors []string `json:"honors,omitempty"`
	// OthersOnly: --host named another host, so no row is this host's.
	OthersOnly bool `json:"-"`
}

// HostSource says where one host's rows come from: its own answer now, or
// its last snapshot with the reason it did not answer and the snapshot's
// age. A snapshot holds rows for running sessions only; NotRunning counts
// the rest.
type HostSource struct {
	Host       string `json:"host"`
	Source     string `json:"source"` // answer, snapshot or none
	Reason     string `json:"reason,omitempty"`
	AsOf       string `json:"as_of,omitempty"`
	AgeSeconds int64  `json:"age_seconds,omitempty"`
	NotRunning *int   `json:"not_running,omitempty"` // absent: unknown, CountsReason says why
	// Missing: what this host's version did not do with the request:
	// "detail" (its rows carry the minimal fields only), "reach", "below"
	// (only the exact folder), "match" and "group" (done on this host, on
	// the rows and fields it sent).
	Missing []string `json:"missing,omitempty"`
	// LiveAsOf: this host answered from its connector's look at this time.
	LiveAsOf string `json:"live_as_of,omitempty"`
	// CountsReason: no_counts (the snapshot carries none) or folder_not_named
	// (it counts the newest folders one by one, and --folder is not one).
	CountsReason string `json:"counts_reason,omitempty"`
}

// SnapshotRows turns the sessions of another host's snapshot o into rows,
// with the filters a snapshot can answer (state, time, tool, folder, team).
// total counts its sessions before the filters, the not running ones by
// their folder counts.
func SnapshotRows(o *Org, host string, f SessionFilter, reason, asOf string) (rows []*Session, total int, notRunning *int, countsReason string) {
	add := func(s *HostSession, team *OrgTeam) {
		if s.Status == "not seen" || s.Status == "closed" || s.SessionID == "" {
			return
		}
		total++
		r := &Session{ID: s.SessionID, Tool: s.Tool, Host: host, Folder: s.Cwd, LastActive: s.Activity.LastActive, Name: s.Name, SourceReason: reason, AsOf: asOf}
		r.State, r.Reason = sessionState(s.Status)
		r.headless = s.Headless
		if s.Label != "" {
			r.Name, r.label = s.Label, s.Label
		}
		r.at, _ = time.Parse("2006-01-02T15:04:05Z", r.LastActive)
		if team != nil {
			r.Team = team.Name
		}
		if f.Match != "" {
			r.Matched = MatchRow(r, f.Match)
		}
		switch {
		case len(f.States) > 0 && !slices.Contains(f.States, r.State),
			!f.Since.IsZero() && r.at.Before(f.Since),
			!folderKeeps(f, r.Folder),
			f.Match != "" && r.Matched == "",
			f.Tool != "" && r.Tool != f.Tool,
			f.Origin != "", // a snapshot does not carry it
			f.NoTeam && team != nil,
			f.Team != "" && (team == nil || f.Team != team.Name && f.Team != team.ID):
			return
		}
		rows = append(rows, r)
	}
	for _, t := range o.Teams {
		for _, a := range t.Agents {
			for _, s := range a.Sessions {
				add(s, t)
			}
		}
		for _, s := range t.Free {
			add(s, t)
		}
	}
	for _, g := range o.Free {
		for _, s := range g.Sessions {
			add(s, nil)
		}
	}
	if o.SessionCounts == nil {
		return rows, total, nil, "no_counts"
	}
	notRunning = new(int)
	named := false
	for _, c := range o.SessionCounts {
		total += c.NotRunning
		if folderKeeps(f, countFolder(o.SessionCountsHome, c.Folder)) {
			*notRunning += c.NotRunning
			named = true
		}
	}
	if rest := o.SessionCountsRest; rest != nil {
		total += rest.NotRunning
		switch {
		case f.Folder == "":
			*notRunning += rest.NotRunning
		case !named || f.Below:
			// It may be one of the folders the rest stands for, or below it.
			return rows, total, nil, "folder_not_named"
		}
	}
	if f.Match != "" {
		// The counts carry folders only, not the names a match also reads.
		return rows, total, nil, "match_not_counted"
	}
	return rows, total, notRunning, ""
}

// SortSessions puts rows of several hosts in the list's order: newest
// activity first.
func SortSessions(rows []*Session) {
	for _, r := range rows {
		if r.at.IsZero() {
			r.at, _ = time.Parse("2006-01-02T15:04:05Z", r.LastActive)
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if !rows[i].at.Equal(rows[j].at) {
			return rows[i].at.After(rows[j].at)
		}
		return rows[i].ID < rows[j].ID
	})
}

// LocalHostName is this host's name, as the rows of its sessions carry it.
func LocalHostName() string { return localHostName() }

// ListSessions returns the sessions f keeps, newest activity first. It
// walks the record files first and applies the filters a record answers by
// itself (time, folder, tool, origin, team). The look at the processes,
// which is most of the time, covers only the tools that can still have a
// row in the answer.
func ListSessions(f SessionFilter) (*SessionList, error) {
	out := &SessionList{Schema: 1, Host: localHostName(), At: now(), Sessions: []*Session{}}
	if f.Host != "" && f.Host != out.Host {
		return nil, fail(ExitFail, "no_host", "host %s is not this host (%s)", f.Host, out.Host)
	}
	folder := ""
	if f.Folder != "" {
		abs, err := filepath.Abs(f.Folder)
		if err != nil {
			return nil, fail(ExitUsage, "usage", "--folder: %v", err)
		}
		folder = realPath(abs)
	}
	teams := map[string]*Project{} // by folder
	teamOf := func(dir string) *Project {
		if dir == "" {
			return nil
		}
		p, ok := teams[dir]
		if !ok {
			p, _ = FindProject(dir)
			teams[dir] = p
		}
		return p
	}
	inFolder := func(dir string) bool {
		if dir == "" {
			return false
		}
		rel, err := filepath.Rel(folder, realPath(dir))
		return err == nil && (rel == "." || f.Below && filepath.IsLocal(rel))
	}
	// keeps applies the filters a record answers without the processes.
	keeps := func(s *Session) bool {
		switch {
		case !f.Since.IsZero() && s.at.Before(f.Since),
			folder != "" && !inFolder(s.Folder),
			f.Tool != "" && s.Tool != f.Tool,
			f.Origin != "" && s.origin != f.Origin:
			return false
		}
		if f.Team != "" || f.NoTeam {
			p := teamOf(s.Folder)
			if f.NoTeam && p != nil {
				return false
			}
			if f.Team != "" {
				if p == nil {
					return false
				}
				tf, _ := p.Team()
				if f.Team != p.Slug() && f.Team != tf.ID && f.Team != tf.Name {
					return false
				}
			}
		}
		return true
	}
	var dirs []string
	if f.Tool != "codex" {
		dirs = claudeConfigDirs(false)
	}
	records, archived := sessionRecords(dirs, f.Archived)
	out.Archived = archived
	// A tool's processes are looked at when one of its records is still in
	// the answer, or when the answer may hold a session that runs (which
	// may have no record yet).
	running := len(f.States) == 0
	for _, st := range f.States {
		running = running || st != "not_running"
	}
	want := map[string]bool{"claude": running && f.Tool != "codex", "codex": running && f.Tool != "claude"}
	for _, s := range records {
		if !s.Archived && keeps(s) {
			want[s.Tool] = true
		}
	}
	var live []*HostSession
	if want["claude"] || want["codex"] {
		if l, notes, _, at, ok := cachedLookFor(f.Cached); ok {
			// The connector's look covers both tools.
			live, out.Notes, out.LiveAsOf, want = l, notes, liveStamp(at), map[string]bool{"claude": true, "codex": true}
		} else {
			live, out.Notes, _ = scanTools(dirs, nil, want["claude"], want["codex"])
		}
	}
	defer saveRecords()
	all := joinRecords(records, live, out.Notes, want)
	out.Total = len(all)
	for _, s := range all {
		if len(f.States) > 0 && !slices.Contains(f.States, s.State) || !keeps(s) {
			continue
		}
		if f.Match != "" || slices.Contains(f.Group, "team") {
			if p := teamOf(s.Folder); p != nil {
				s.Team = p.Slug()
			}
		}
		if f.Match != "" {
			// The title is in the record, so it is read last, and only for
			// a row nothing else matched.
			if s.Matched = MatchRow(s, f.Match); s.Matched == "" && s.path != "" && !s.Archived {
				t := &Session{Title: recordActivity(s).Title}
				s.Matched = MatchRow(t, f.Match)
			}
			if s.Matched == "" {
				continue
			}
		}
		out.Sessions = append(out.Sessions, s)
	}
	out.Matched = len(out.Sessions)
	if f.Folder != "" && f.Below {
		out.Honors = append(out.Honors, "below")
	}
	if f.Match != "" {
		out.Honors = append(out.Honors, "match")
	}
	if len(f.Group) > 0 {
		out.Honors = append(out.Honors, "group")
		out.GroupBy = f.Group
		out.Groups, out.Older, out.Cut = ShapeGroups(GroupSessions(out.Sessions, f.Group), f.GroupSince, f.Limit)
		out.Sessions = []*Session{}
		return out, nil
	}
	if f.Limit > 0 && len(out.Sessions) > f.Limit {
		out.Cut = len(out.Sessions) - f.Limit
		out.Sessions = out.Sessions[:f.Limit]
	}
	if f.Detail {
		out.Honors = append(out.Honors, "detail")
		FillDetail(out.Sessions)
	}
	if f.Reach || f.Detail {
		out.Honors = append(out.Honors, "reach")
		FillReach(out.Sessions)
	}
	return out, nil
}

// FillDetail adds to this host's rows the facts a caller judges by. Each is
// left out when it is not known; none is guessed.
func FillDetail(rows []*Session) {
	teams := map[string]string{}
	for _, s := range rows {
		if s.origin == "" && s.path == "" && s.live == nil {
			continue // another host's row
		}
		s.Origin = s.origin
		if l := s.live; l != nil {
			s.Agent, s.Pane = l.Agent, l.Pane
		}
		if s.Folder != "" {
			name, ok := teams[s.Folder]
			if !ok {
				if p, err := FindProject(s.Folder); err == nil && p != nil {
					name = p.Slug()
				}
				teams[s.Folder] = name
			}
			s.Team = name
		}
		if s.path == "" || s.Archived {
			continue // no record yet, or one stored compressed
		}
		a := recordActivity(s)
		s.Title, s.LastPrompt, s.LastReply = maskTokens(a.Title), maskTokens(a.LastPrompt), maskTokens(a.LastReply)
	}
}

// recordActivity reads what a session's record says of its conversation.
func recordActivity(s *Session) Activity {
	read := func() (a Activity) {
		if s.Tool == "claude" {
			return claudeActivity(s.path)
		}
		_, _, a = codexRollout(s.path)
		return a
	}
	st, err := os.Stat(s.path)
	if err != nil {
		return read()
	}
	return recordFact(s.path, st, func(r *recordFacts) **Activity { return &r.Activity }, read)
}

// joinSessions is the list itself: every record on this host, with the
// state the process scan proves for it, newest activity first. A running
// session whose record is not written yet is a row too.
func joinSessions(live []*HostSession, notes, dirs []string) []*Session {
	records, _ := sessionRecords(dirs, false)
	return joinRecords(records, live, notes, nil)
}

// joinRecords gives each record its state from the scan. scanned names the
// tools whose processes were looked at; nil means both. A record of a tool
// that was not looked at gets unknown (no_scan).
func joinRecords(rows []*Session, live []*HostSession, notes []string, scanned map[string]bool) []*Session {
	host := localHostName() // reading the list writes nothing, not even host.json
	byLive := map[string]*Session{}
	for _, s := range rows {
		byLive[s.ID] = s
	}
	// What an absent process proves, per tool.
	absent := map[string][2]string{"claude": {"not_running", ""}, "codex": {"not_running", ""}}
	switch {
	case !claudeScanned() || scanned != nil && !scanned["claude"]:
		absent["claude"] = [2]string{"unknown", "no_scan"}
	case scanMissed(notes, "claude"):
		absent["claude"] = [2]string{"unknown", "scan_failed"}
	}
	codex := codexFactsNow()
	switch {
	case !codexScanned() || scanned != nil && !scanned["codex"]:
		absent["codex"] = [2]string{"unknown", "no_scan"}
	case codex.blind:
		absent["codex"] = [2]string{"unknown", "scan_failed"}
	}
	for _, s := range rows {
		a := absent[s.Tool]
		s.State, s.Reason = a[0], a[1]
		// A Codex thread a running Codex process holds open, with no window
		// proven for it: it may run in a window that is in no tmux pane, in
		// the app, or nowhere (the shared process keeps a thread's file open
		// after its window closed). Where a Codex window of its folder has
		// no proven thread, it may be that window's.
		if s.Tool == "codex" && a[0] == "not_running" && !s.Archived && codex.open[realPath(s.path)] {
			s.State, s.Reason = "unknown", "held_no_window"
			if s.Folder != "" && codex.loose[realPath(s.Folder)] {
				s.Reason = "ambiguous_thread"
			}
		}
	}
	for _, l := range live {
		if l.SessionID == "" {
			continue
		}
		s := byLive[l.SessionID]
		if s == nil {
			s = &Session{ID: l.SessionID, Tool: l.Tool, Folder: l.Cwd, path: l.Transcript, origin: "cli", at: time.Now().UTC()}
			if t, err := time.Parse("2006-01-02T15:04:05Z", l.Activity.LastActive); err == nil {
				s.at = t
			}
			byLive[l.SessionID] = s
			rows = append(rows, s)
		}
		s.live, s.headless = l, l.Headless
		s.State, s.Reason = sessionState(l.Status)
		if s.Folder == "" {
			s.Folder = l.Cwd
		}
		if l.Name != "" {
			s.Name = l.Name
		}
	}
	for _, s := range rows {
		s.Host = host
		// To the second, as the row shows it: the same order on every host.
		s.at = s.at.UTC().Truncate(time.Second)
		s.LastActive = s.at.Format("2006-01-02T15:04:05Z")
		if s.Name == "" {
			s.Name = readRan(s.ID).Name
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if !rows[i].at.Equal(rows[j].at) {
			return rows[i].at.After(rows[j].at)
		}
		return rows[i].ID < rows[j].ID
	})
	return rows
}

// sessionRecords reads the record files: Claude Code transcripts in each
// config folder's projects, and Codex threads in each Codex home's sessions.
// It reads the head of each file only. Subagent threads are no rows: they
// count on their parent. Archived Codex threads (archived_sessions in a Codex
// home) are rows only when asked for; archived counts the ones left out.
// An archived thread is stored compressed, so only its file name and last
// write are read: its ID, and no folder.
func sessionRecords(dirs []string, withArchived bool) (rows []*Session, archived int) {
	seen := map[string]bool{}
	for _, d := range append([]string{DefaultClaudeDir()}, dirs...) {
		files, _ := filepath.Glob(filepath.Join(d, "projects", "*", "*.jsonl"))
		for _, f := range files {
			id := strings.TrimSuffix(filepath.Base(f), ".jsonl")
			st, err := os.Stat(f)
			if err != nil || !IsSessionID(id) || seen["claude "+id] {
				continue
			}
			seen["claude "+id] = true
			s := &Session{ID: id, Tool: "claude", path: f, at: st.ModTime(), origin: "cli"}
			head := recordFact(f, st, func(r *recordFacts) **recordHead { return &r.Head }, func() (h recordHead) {
				h.Folder, h.Name, h.Origin = claudeHead(f)
				return h
			})
			s.Folder, s.Name, s.origin = head.Folder, head.Name, head.Origin
			rows = append(rows, s)
		}
	}
	homes := []string{codexHome()}
	if cfg, err := LoadLaunch(); err == nil {
		homes = cfg.codexHomes()
	}
	children := map[string]int{}
	byID := map[string]*Session{}
	for _, home := range homes {
		files, _ := filepath.Glob(filepath.Join(home, "sessions", "*", "*", "*", "rollout-*.jsonl"))
		for _, f := range files {
			st, err := os.Stat(f)
			if err != nil {
				continue
			}
			var m struct {
				ID      string `json:"id"` // the older form, with no payload
				Payload struct {
					ID         string          `json:"id"`
					Cwd        string          `json:"cwd"`
					Source     json.RawMessage `json:"source,omitempty"`
					Originator string          `json:"originator"`
					Parent     string          `json:"parent_thread_id"`
				} `json:"payload"`
			}
			// Only what the list needs of the first line is kept.
			meta := recordFact(f, st, func(r *recordFacts) **json.RawMessage { return &r.Codex }, func() json.RawMessage {
				_ = json.Unmarshal(firstLine(f), &m)
				raw, _ := json.Marshal(m)
				return raw
			})
			_ = json.Unmarshal(meta, &m)
			id := m.Payload.ID
			if id == "" {
				id = m.ID
			}
			if base := strings.TrimSuffix(filepath.Base(f), ".jsonl"); id == "" && len(base) > 36 {
				id = base[len(base)-36:]
			}
			if !IsSessionID(id) {
				continue
			}
			if m.Payload.Parent != "" || len(m.Payload.Source) > 0 && m.Payload.Source[0] != '"' {
				children[m.Payload.Parent]++
				continue
			}
			if old := byID[id]; old != nil && !st.ModTime().After(old.at) {
				continue
			}
			s := &Session{ID: id, Tool: "codex", Folder: m.Payload.Cwd, path: f, at: st.ModTime(), origin: "app"}
			var source string
			_ = json.Unmarshal(m.Payload.Source, &source)
			switch {
			case source == "exec":
				s.origin = "exec"
			case m.Payload.Originator == "codex-tui" || m.Payload.Originator == "" && source == "cli":
				s.origin = "cli"
			}
			if old := byID[id]; old != nil {
				*old = *s
				continue
			}
			byID[id] = s
			rows = append(rows, s)
		}
	}
	for id, n := range children {
		if s := byID[id]; s != nil {
			s.subagents = n
		}
	}
	for _, home := range homes {
		files, _ := filepath.Glob(filepath.Join(home, "archived_sessions", "rollout-*"))
		for _, f := range files {
			base := strings.TrimSuffix(strings.TrimSuffix(filepath.Base(f), ".zst"), ".jsonl")
			st, err := os.Stat(f)
			if err != nil || len(base) < 36 || !IsSessionID(base[len(base)-36:]) || byID[base[len(base)-36:]] != nil {
				continue
			}
			if !withArchived {
				archived++
				continue
			}
			s := &Session{ID: base[len(base)-36:], Tool: "codex", Archived: true, path: f, at: st.ModTime(), origin: "app"}
			byID[s.ID] = s
			rows = append(rows, s)
		}
	}
	return rows, archived
}

// claudeHead reads the start of a Claude Code transcript: the working
// folder of its first record that names one, the name the user gave the
// session, and where it was started from. A transcript whose first 256 KB
// name no folder gets it from its end.
func claudeHead(path string) (folder, name, origin string) {
	origin = "cli"
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	scan := func(data []byte) {
		for _, l := range bytes.Split(data, []byte("\n")) {
			if folder != "" && !bytes.Contains(l, []byte(`"custom-title"`)) {
				continue
			}
			var e struct {
				Type       string `json:"type"`
				Cwd        string `json:"cwd"`
				Title      string `json:"customTitle"`
				Entrypoint string `json:"entrypoint"`
			}
			if json.Unmarshal(l, &e) != nil {
				continue
			}
			if e.Type == "custom-title" && e.Title != "" {
				name = oneLine(e.Title)
			}
			if folder == "" && e.Cwd != "" {
				folder = e.Cwd
				if e.Entrypoint != "" && e.Entrypoint != "cli" {
					origin = "app"
				}
			}
		}
	}
	head := make([]byte, 256<<10)
	n, _ := bufio.NewReader(f).Read(head)
	for n < len(head) {
		m, err := f.Read(head[n:])
		if m == 0 || err != nil {
			break
		}
		n += m
	}
	scan(head[:n])
	if folder == "" {
		scan(tail(path, 64<<10))
	}
	return
}

// Text is the list grouped by working folder, the folders in the order of
// their newest session.
func (l *SessionList) Text() string {
	var b strings.Builder
	if l.GroupBy != nil {
		l.groupText(&b)
	}
	var order []string
	groups := map[string][]*Session{}
	for _, s := range l.Sessions {
		key := s.Host + "\x00" + s.Folder
		if _, ok := groups[key]; !ok {
			order = append(order, key)
		}
		groups[key] = append(groups[key], s)
	}
	for _, key := range order {
		host, folder, _ := strings.Cut(key, "\x00")
		if folder == "" {
			folder = "(no folder in the record)"
		}
		if host != l.Host {
			folder += "  on " + host
		}
		b.WriteString(folder + "\n")
		for _, s := range groups[key] {
			state := s.State
			if s.Reason != "" {
				state += " (" + s.Reason + ")"
			}
			if s.Archived {
				state += ", archived"
			}
			line := "  " + pad(state, 12) + " " + pad(s.Tool, 6) + " " + s.LastActive + "  " + s.ID
			if s.Name != "" {
				line += "  " + s.Name
			}
			b.WriteString(line + "\n")
			var facts []string
			if s.Reach != "" {
				reach := "reach " + s.Reach
				if s.ReachReason != "" && s.Reach != "resume" {
					reach += " (" + s.ReachReason + ")"
				}
				facts = append(facts, reach)
			}
			for _, kv := range [][2]string{{"origin", s.Origin}, {"team", s.Team}, {"agent", s.Agent}, {"pane", s.Pane}, {"title", s.Title}} {
				if kv[1] != "" {
					facts = append(facts, kv[0]+" "+kv[1])
				}
			}
			if len(facts) > 0 {
				b.WriteString("      " + strings.Join(facts, ", ") + "\n")
			}
			if s.LastPrompt != "" {
				b.WriteString("      › " + s.LastPrompt + "\n")
			}
			if s.LastReply != "" {
				b.WriteString("      • " + s.LastReply + "\n")
			}
		}
	}
	return b.String() + l.Footer()
}

// Footer is the last lines of the list: the counts, the hosts the rows are
// from and what each did not do, and the notes.
func (l *SessionList) Footer() string {
	var b strings.Builder
	// The hosts the rows are from, not the host the command ran on.
	var from []string
	if !l.OthersOnly {
		from = append(from, l.Host)
	}
	for _, h := range l.Hosts {
		from = append(from, h.Host)
	}
	if l.GroupBy != nil {
		b.WriteString(fmt.Sprintf("%d groups by %s, %d of %d sessions on %s", len(l.Groups), strings.Join(l.GroupBy, ", "), l.Matched, l.Total, strings.Join(from, ", ")))
		if l.Older > 0 {
			b.WriteString(fmt.Sprintf("; %d older groups not shown (--days N or --all)", l.Older))
		}
		if l.Cut > 0 {
			b.WriteString(fmt.Sprintf("; %d more groups were cut by --limit", l.Cut))
		}
	} else {
		b.WriteString(strconv.Itoa(len(l.Sessions)) + " of " + strconv.Itoa(l.Total) + " sessions on " + strings.Join(from, ", "))
	}
	if l.Cut > 0 && l.GroupBy == nil {
		b.WriteString("; " + strconv.Itoa(l.Cut) + " more match and were cut by --limit (newest activity first)")
	}
	if l.Archived > 0 {
		b.WriteString(fmt.Sprintf("; %d archived not shown (--archived)", l.Archived))
	}
	b.WriteString("\n")
	for _, h := range l.Hosts {
		for _, m := range h.Missing {
			if m == "reach" {
				b.WriteString(fmt.Sprintf("host %s runs a version before reach: sunstack org --by host says what you can do with it\n", h.Host))
			}
			if text := map[string]string{
				"below": "--folder with what is below it: its rows are of that exact folder only",
				"match": "--match: this host searched the rows it sent, in the fields they carry",
				"group": "--group: this host counted the rows it sent, at most its newest 300",
			}[m]; text != "" {
				b.WriteString(fmt.Sprintf("host %s runs a version before %s\n", h.Host, text))
			}
			if m == "detail" {
				b.WriteString(fmt.Sprintf("host %s runs a version before --detail: its rows have the minimal fields only (sunstack session %s:<id> reads one)\n", h.Host, h.Host))
			}
		}
		switch h.Source {
		case "snapshot":
			more := "how many more do not run there is unknown (" + h.CountsReason + ")"
			if h.NotRunning != nil {
				more = fmt.Sprintf("%d more do not run there", *h.NotRunning)
			}
			b.WriteString(fmt.Sprintf("host %s did not answer (%s): its running sessions are from its snapshot of %s; %s\n", h.Host, h.Reason, h.AsOf, more))
		case "none":
			b.WriteString(fmt.Sprintf("host %s did not answer (%s) and this host holds no snapshot of it\n", h.Host, h.Reason))
		}
	}
	if t, err := time.Parse("2006-01-02T15:04:05Z", l.LiveAsOf); err == nil && time.Since(t) > time.Second {
		b.WriteString(fmt.Sprintf("states as of %s, %ds ago, from the connector's look (--fresh looks now)\n", l.LiveAsOf, int(time.Since(t).Seconds())))
	}
	for _, n := range l.Notes {
		b.WriteString("note: " + n + "\n")
	}
	return b.String()
}

func pad(s string, n int) string {
	if len(s) >= n {
		return s
	}
	return s + strings.Repeat(" ", n-len(s))
}
