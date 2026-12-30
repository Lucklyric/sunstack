package core

import (
	"context"
	"fmt"
	"net/url"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"
)

// The org snapshot (org design, v0.8): one collector for this host's teams,
// agents, boards, claims and running sessions. Every view renders it, and in
// v0.9 the same JSON is what a peer host returns.

// OrgSchema versions the snapshot's JSON.
const OrgSchema = 1

// Permits is what a host lets the other hosts of its org ask for: the
// answer of the check it runs on a request, for each host of its roster.
type Permits struct {
	// Hosts: by host ID, each request kind (peek, spawn, update, and close,
	// which a host that closes sessions for others names beside spawn) with ""
	// when that host may ask for it, else the reason code of the refusal.
	// A host or kind that is absent is unknown, never allowed.
	Hosts map[string]map[string]string `json:"hosts"`
}

// Org is this host's snapshot.
type Org struct {
	// Only the local dashboard receives non-default Claude config folders.
	BackgroundConfigs map[string]string `json:"-"`
	// SessionCounts: the sessions that do not run, as a count per working
	// folder. The snapshot another host gets carries these instead of a row
	// for each (older readers ignore the field).
	SessionCounts []FolderCount `json:"session_counts"`
	// The home the relative folders of the counts are under, and one total
	// for the folders past the ones named.
	SessionCountsHome string       `json:"session_counts_home,omitempty"`
	SessionCountsRest *FolderCount `json:"session_counts_rest,omitempty"`
	// Permits: what the other hosts of the org may ask this host for. Set
	// for the snapshot other hosts get; a host before it sends none.
	Permits *Permits `json:"permits,omitempty"`
	// Unlisted: the Codex windows the scan left out, with the reason code.
	// Local views only: panes and process IDs stay out of the hub snapshot.
	Unlisted []ScanIssue `json:"-"`

	Schema    int          `json:"schema"`
	Host      HostInfo     `json:"host"`
	At        string       `json:"at"`
	Teams     []*OrgTeam   `json:"teams"`
	Free      []*FreeGroup `json:"free"` // sessions outside any team
	Attention []string     `json:"attention"`
	// Panes: every tmux pane, also one with no session. Set for the
	// snapshot another host gets; nil is not known. A list with no pane is
	// left out too, so another host reads it as not known.
	Panes   []SeenPane     `json:"panes,omitempty"`
	Notes   []string       `json:"notes,omitempty"`
	SSH     []SSHPeer      `json:"ssh,omitempty"`     // set only in the snapshot that crosses hosts
	Trimmed string         `json:"trimmed,omitempty"` // what the snapshot that crosses hosts left out to fit
	Issues  map[string]int `json:"issues,omitempty"`  // issue counts by code, last 7 days (§26)
	// Sessions that ended in the last 7 days (RecentClosed), newest first.
	// One whose claim still stands names its agent (role and label) and
	// pane, and is also under its agent, as not seen.
	Closed []*HostSession `json:"closed,omitempty"`
}

// OrgTeam is one team on this host.
type OrgTeam struct {
	ID         string         `json:"id"` // team ID, or the root for a team without a TEAM file
	Name       string         `json:"name"`
	Root       string         `json:"root"`
	Objectives []OrgObjective `json:"objectives"`
	Issues     []string       `json:"issues"`
	Agents     []*OrgAgent    `json:"agents"`
	Free       []*HostSession `json:"free"` // sessions in this project that hold no claim
	project    *Project
	todo       []Issue // what waits on someone, for Next
}

// OrgObjective is a team objective with the open key results serving it.
type OrgObjective struct {
	Key  string   `json:"key"`
	Text string   `json:"text"`
	Due  string   `json:"due,omitempty"`
	KRs  []string `json:"krs"`
}

// OrgAgent is one agent with its current work and sessions.
type OrgAgent struct {
	DoneDates []string `json:"-"` // board dates for snapshot trimming, parallel to Done

	ID       string         `json:"id"`
	Duty     string         `json:"duty"`
	Now      []string       `json:"now"`
	Done     []string       `json:"done"` // Done entries still on the board, with how each was checked
	Pending  int            `json:"pending"`
	Sessions []*HostSession `json:"sessions"`
}

// FreeGroup is free sessions outside teams, grouped by git remote or folder.
type FreeGroup struct {
	Group    string         `json:"group"`
	Kind     string         `json:"kind,omitempty"` // remote or folder: what Group is (§28.2)
	Sessions []*HostSession `json:"sessions"`
}

// lookMu keeps two looks of one process apart: what a look proves about
// threads with no window (heldRecords) is shared, and the connector looks for
// its snapshot and for its alerts.
var lookMu sync.Mutex

// scanMu keeps two scans of the processes apart. A scan takes seconds, and a
// change that tmux tells of does not wait for it.
var scanMu sync.Mutex

// BuildOrg collects the snapshot. Teams found in a session's folder that are
// not indexed yet are registered on the way.
func BuildOrg() *Org {
	scanMu.Lock()
	defer scanMu.Unlock()
	began := time.Now()
	sessions, notes, issues := scanWithIssues(nil, nil)
	lookMu.Lock()
	defer lookMu.Unlock()
	publishScan()
	// Before the look is taken over: a snapshot that is a second younger than
	// its own look would leave the panes out (PatchOrg).
	at := now()
	if KeepLiveLook {
		sessions = follower.whole(began, sessions, notes, issues)
	}
	o := &Org{Schema: OrgSchema, Host: ThisHost(), At: at}
	o.Notes, o.Unlisted = notes, issues
	for _, s := range sessions {
		if s.Kind == "background" && s.ConfigDir != "" && s.SessionID != "" {
			if o.BackgroundConfigs == nil {
				o.BackgroundConfigs = map[string]string{}
			}
			o.BackgroundConfigs[s.SessionID] = s.ConfigDir
		}
	}
	if c := IssueCounts(time.Now().Add(-7 * 24 * time.Hour)); len(c) > 0 {
		o.Issues = c
	}
	teams := teamsFor(sessions)
	tm := newTmuxAsk()
	for _, p := range teams {
		p.once = &onLook{tm: tm}
	}
	defer func() {
		for _, p := range teams {
			p.once = nil // a later question is about then
		}
	}()
	byAgent := classifyAsking(tm, sessions, teams)
	today := time.Now()
	for _, p := range teams {
		t := p.orgTeam(sessions, byAgent[p.Root], today)
		o.Teams = append(o.Teams, t)
	}
	groups := map[string]*FreeGroup{}
	remotes := map[string]string{}
	for _, s := range sessions {
		if s.Agent != "" || s.Team != "" {
			continue
		}
		g, kind := realPath(s.Cwd), "folder"
		if r, ok := remotes[s.Cwd]; ok {
			g, kind = r, "remote"
		} else if r := remoteKept(s.Cwd); r != "" {
			remotes[s.Cwd], g, kind = r, r, "remote"
		}
		if g == "" {
			g = "(unknown folder)"
		}
		s.Group = g
		gk := kind + "\x00" + g // a folder and a remote with the same text stay apart
		if groups[gk] == nil {
			groups[gk] = &FreeGroup{Group: g, Kind: kind}
			o.Free = append(o.Free, groups[gk])
		}
		groups[gk].Sessions = append(groups[gk].Sessions, s)
	}
	sort.Slice(o.Free, func(i, j int) bool { return o.Free[i].Group < o.Free[j].Group })
	claimed := map[string]*HostSession{}
	for _, byID := range byAgent {
		for _, ss := range byID {
			for _, s := range ss {
				if s.SessionID != "" {
					claimed[s.SessionID] = s
				}
			}
		}
	}
	closed, rows := closedAndCounts(sessions, notes)
	o.SessionCounts, o.SessionCountsRest, o.SessionCountsHome = folderCountsHome(rows)
	for _, s := range closed {
		if c := claimed[s.SessionID]; c != nil {
			s.Agent, s.Label, s.Name = c.Agent, c.Label, ""
			if c.Pane != "" {
				s.Pane = c.Pane
			}
		}
		s.setTeam(teams)
		o.Closed = append(o.Closed, s)
	}
	for _, is := range o.Next() {
		o.Attention = append(o.Attention, is.Text+" ("+is.Do+")")
	}
	o.fillEmpty()
	return o
}

func (s *HostSession) setTeam(teams []*Project) {
	if p := TeamOf(s.Cwd, teams); p != nil {
		tf, ok := p.Team()
		s.Team, s.TeamName, s.TeamRoot = tf.ID, tf.Name, p.Root
		if !ok {
			s.Team = p.Root
		}
	}
}

// TreeSessions reads the same session sources as org, without registering
// teams, updating caches, pruning history or scanning unrelated boards.
func TreeSessions(socket string) ([]*HostSession, []string, []ScanIssue) {
	dirs := foundDirs()
	live, notes, issues := scanWithIssues(dirs, nil)
	teams := discoverTeams(live, false)
	claims := classify(live, teams)
	o := &Org{Notes: notes, Closed: recentClosed(live, notes, dirs)}
	for _, s := range o.Closed {
		s.setTeam(teams)
	}
	for _, p := range teams {
		t := &OrgTeam{Root: p.Root}
		for _, id := range p.Agents() {
			t.Agents = append(t.Agents, &OrgAgent{ID: id, Sessions: claims[p.Root][id]})
		}
		o.Teams = append(o.Teams, t)
	}
	free := &FreeGroup{}
	for _, s := range live {
		if s.Agent == "" {
			free.Sessions = append(free.Sessions, s)
		}
	}
	o.Free = []*FreeGroup{free}
	all := o.LocalSessions(socket)
	// The canonical folder identifies the project. Origin is metadata only.
	// Keep raw URLs, authentication parameters and account names out of the tree.
	remotes := map[string]string{}
	for _, s := range all {
		if s.TeamRoot != "" || s.Cwd == "" {
			continue
		}
		s.Cwd = realPath(s.Cwd)
		remote, known := remotes[s.Cwd]
		if !known {
			raw := gitRemote(s.Cwd)
			if i := strings.IndexAny(raw, "?#"); i >= 0 {
				raw = raw[:i]
			}
			remote = normalizeRemote(raw)
			remotes[s.Cwd] = remote
		}
		s.Group = remote
	}
	return all, o.Notes, issues
}

// LocalSessions adds local-only metadata after finding lost claims. The
// hub marshals BuildOrg directly, without window names or saved locations.
func (o *Org) LocalSessions(socket string) []*HostSession {
	o.AddLost(socket)
	var all []*HostSession
	for _, team := range o.Teams {
		for _, a := range team.Agents {
			all = append(all, a.Sessions...)
		}
		all = append(all, team.Free...)
	}
	for _, group := range o.Free {
		all = append(all, group.Sessions...)
	}
	all = append(all, o.Closed...)
	for _, s := range all {
		s.Project, s.WindowName = s.ProjectName(), s.window
	}
	return all
}

// fillEmpty turns nil lists into empty ones, so the JSON never has nulls.
func (o *Org) fillEmpty() {
	if o.Teams == nil {
		o.Teams = []*OrgTeam{}
	}
	if o.Free == nil {
		o.Free = []*FreeGroup{}
	}
	if o.Attention == nil {
		o.Attention = []string{}
	}
	for _, t := range o.Teams {
		if t.Objectives == nil {
			t.Objectives = []OrgObjective{}
		}
		if t.Issues == nil {
			t.Issues = []string{}
		}
		if t.Agents == nil {
			t.Agents = []*OrgAgent{}
		}
		if t.Free == nil {
			t.Free = []*HostSession{}
		}
		for i := range t.Objectives {
			if t.Objectives[i].KRs == nil {
				t.Objectives[i].KRs = []string{}
			}
		}
		for _, a := range t.Agents {
			if a.Now == nil {
				a.Now = []string{}
			}
			if a.Done == nil {
				a.Done = []string{}
			}
			if a.Sessions == nil {
				a.Sessions = []*HostSession{}
			}
		}
	}
}

// teamsFor is the indexed teams plus any team a session runs in, which is
// registered on the way.
func teamsFor(sessions []*HostSession) []*Project { return discoverTeams(sessions, true) }

func discoverTeams(sessions []*HostSession, register bool) []*Project {
	teams := IndexedProjects()
	checked := map[string]bool{}
	for _, s := range sessions {
		if s.Cwd == "" || checked[s.Cwd] {
			continue
		}
		checked[s.Cwd] = true
		if p, err := FindProject(realPath(s.Cwd)); err == nil && !hasRoot(teams, p.Root) {
			if register {
				_ = p.Register()
			}
			teams = append(teams, p)
		}
	}
	sort.Slice(teams, func(i, j int) bool { return teams[i].Root < teams[j].Root })
	return teams
}

// classify marks each session with the team and agent it works as, and
// returns, per team root and agent, its sessions: the matched ones, plus a
// "not seen" entry for a claim no running process matches. Sessions holding
// no claim are placed in the deepest team whose project holds their folder.
func classify(sessions []*HostSession, teams []*Project) map[string]map[string][]*HostSession {
	return classifyAsking(newTmuxAsk(), sessions, teams)
}

func classifyAsking(tm *tmuxAsk, sessions []*HostSession, teams []*Project) map[string]map[string][]*HostSession {
	host := localHostName()
	out := map[string]map[string][]*HostSession{}
	dup := DuplicateSessions(sessions)
	for _, p := range teams {
		tf, ok := p.Team()
		tid := tf.ID
		if !ok {
			tid = p.Root
		}
		out[p.Root] = map[string][]*HostSession{}
		for _, id := range p.Agents() {
			claims, _ := p.Claims(id)
			for _, c := range claims {
				var s *HostSession
				for _, x := range sessions {
					if x.Agent != "" {
						continue
					}
					// With the session in two panes, only the claim's own
					// pane matches (§34.1).
					bySession := c.Session != "" && x.SessionID == c.Session &&
						(dup[c.Session] == nil || c.TmuxPane != "" && x.Pane == c.TmuxPane && tm.same(c) &&
							sameTmuxServer(c, tm.server(x.socket), tm.server))
					// A pane can be reused by a later session: when both sides
					// know their session ID, they must agree.
					byPane := c.TmuxPane != "" && x.Pane == c.TmuxPane && tm.same(c) &&
						sameTmuxServer(c, tm.server(x.socket), tm.server) &&
						(c.Session == "" || x.SessionID == "" || c.Session == x.SessionID)
					if bySession || byPane {
						s = x
						break
					}
				}
				if s == nil {
					// No running process matches the claim: outside tmux with
					// no session ID recorded, or the session has ended.
					where := tm.where(c)
					if where != "" && where != "pane closed" && tm.changed(c) {
						// A restarted server reuses pane IDs: the one
						// recorded is not this session's any more.
						where = "pane closed"
					} else if where != "" && where != "pane closed" && where != "tmux unavailable" {
						if runs, known := paneTool(c.TmuxSocket, c.TmuxPane, c.Tool); known && !runs {
							where = "left pane" // the pane is there, but the session is not
						}
					}
					s = &HostSession{Tool: c.Tool, Status: "not seen", Reach: "none", SessionID: c.Session, Pane: c.TmuxPane, Where: where}
				}
				s.Team, s.TeamName, s.TeamRoot, s.Agent, s.Label = tid, tf.Name, p.Root, id, c.Label(id)+"@"+host
				s.Doing, s.DoingAt = c.Doing, c.DoingAt
				out[p.Root][id] = append(out[p.Root][id], s)
			}
		}
	}
	for _, s := range sessions {
		if s.Agent != "" || s.Cwd == "" {
			continue
		}
		s.setTeam(teams)
	}
	return out
}

func (p *Project) orgTeam(sessions []*HostSession, byAgent map[string][]*HostSession, today time.Time) *OrgTeam {
	tf, ok := p.Team()
	t := &OrgTeam{ID: tf.ID, Name: tf.Name, Root: p.Root, project: p}
	if !ok {
		t.ID = p.Root
	}
	boards := p.LoadBoards()
	findings := p.Findings(today)
	for _, is := range findings {
		t.Issues = append(t.Issues, is.Text)
	}
	t.todo = append(p.waiting(), findings...)
	for _, it := range boards.Team {
		if it.Section != "Objectives" || it.Done {
			continue
		}
		obj := OrgObjective{Key: it.Key, Text: it.Text, Due: it.Due}
		for _, id := range sortedKeys(boards.Agents) {
			for _, kr := range boards.Agents[id] {
				if kr.Obj == it.Key && !kr.Done {
					obj.KRs = append(obj.KRs, fmt.Sprintf("%s %s (%s)", kr.Ref(), kr.Text, strings.ToLower(kr.Section)))
				}
			}
		}
		t.Objectives = append(t.Objectives, obj)
	}
	for _, st := range p.Status() {
		a := &OrgAgent{ID: st.ID, Duty: st.Duty, Pending: st.Inbox}
		for _, it := range boards.Agents[st.ID] {
			if it.Section == "Now" && !it.Done {
				line := it.Key + " " + it.Text
				if it.By != "" {
					line += " (by " + it.By + ")"
				}
				a.Now = append(a.Now, line)
			}
			if it.Section == "Done" {
				v := it.Verified
				if v == "" {
					v = "missing"
				}
				a.DoneDates = append(a.DoneDates, it.Date)
				a.Done = append(a.Done, fmt.Sprintf("%s %s (verified: %s)", it.Key, it.Text, v))
			}
		}
		a.Sessions = append(a.Sessions, byAgent[st.ID]...)
		t.Agents = append(t.Agents, a)
	}
	for _, s := range sessions {
		if s.Agent == "" && s.TeamRoot == p.Root {
			t.Free = append(t.Free, s)
		}
	}
	return t
}

func sortedKeys(m map[string][]Item) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// openWork names the open task or question an agent's session holds, for
// a waiting line: " on task <id> from <sender>", or "" when none is open.
func openWork(tasks []*TaskInfo, id, label string) string {
	for i := len(tasks) - 1; i >= 0; i-- {
		t := tasks[i]
		if t.Open && t.To == id && (t.Session == "" || t.Session == label || strings.HasPrefix(label, t.Session)) {
			return fmt.Sprintf(" on %s %s from %s", t.Type, t.ID, t.From)
		}
	}
	return ""
}

// Next is what waits on the user across this host, ranked as sunstack next
// ranks a team: sessions at a prompt or blocked, mail they will not see
// until their next prompt, and each team's work that waits on someone. Board
// drift is left to sunstack next inside the team.
func (o *Org) Next() []Issue {
	var out []Issue
	seen := map[*HostSession]bool{}
	waiting := func(s *HostSession, team string, workOf func() string) {
		if seen[s] || (s.Status != "waiting" && s.Status != "blocked") {
			return
		}
		work := ""
		if workOf != nil {
			work = workOf()
		}
		seen[s] = true
		do := "answer it where it runs"
		switch {
		case s.Where != "":
			do = "sunstack attach " + sessionName(s)
		case s.Reach == "background":
			do = "answer it in Claude Code's background sessions (claude agents)"
		}
		out = append(out, Issue{"user", "user", fmt.Sprintf("%s: %s is %s for you (%s)%s", team, sessionName(s), s.Status, placeOf(s), work), do})
	}
	outside := func(s *HostSession, team, who string, n int) {
		do := "it sees them at its next prompt"
		if s.SessionID != "" && s.Reach == "next prompt" {
			do = "exit it, then sunstack reopen " + s.SessionID + " to move it into tmux"
		}
		out = append(out, Issue{"blocked", "user", fmt.Sprintf("%s: %d message(s) wait for %s, which is outside tmux", team, n, who), do})
	}
	for _, t := range o.Teams {
		// The ledger is read only when one of the team's sessions waits.
		var tasks []*TaskInfo
		loaded := false
		for _, a := range t.Agents {
			reachable := false
			for _, s := range a.Sessions {
				id, s := a.ID, s
				waiting(s, t.Name, func() string {
					if !loaded && t.project != nil {
						tasks, loaded = t.project.Tasks(), true
					}
					return openWork(tasks, id, sessionName(s))
				})
				reachable = reachable || s.Reach == "nudge"
			}
			if a.Pending > 0 && len(a.Sessions) > 0 && !reachable {
				outside(a.Sessions[0], t.Name, a.ID, a.Pending)
			}
		}
		for _, s := range t.Free {
			waiting(s, t.Name, nil)
			if s.Pending > 0 && s.Reach != "nudge" {
				outside(s, t.Name, sessionName(s), s.Pending)
			}
		}
		for _, is := range t.todo {
			if is.Kind != "drift" {
				is.Text = t.Name + ": " + is.Text
				is.Do = "in " + t.Root + ": " + is.Do
				out = append(out, is)
			}
		}
	}
	for _, g := range o.Free {
		for _, s := range g.Sessions {
			waiting(s, g.Group, nil)
			if s.Pending > 0 && s.Reach != "nudge" {
				outside(s, g.Group, sessionName(s), s.Pending)
			}
		}
	}
	Rank(out, "")
	return out
}

func sessionName(s *HostSession) string {
	switch {
	case s.Label != "":
		return s.Label
	case s.Name != "":
		return s.Tool + " " + s.Name
	}
	return s.Tool + " session"
}

func placeOf(s *HostSession) string {
	switch {
	case s.Hidden != nil:
		return "pane " + s.Pane + ", " + s.Hidden.Place()
	case s.Where == "pane closed":
		return "pane " + s.Pane + " closed"
	case s.Where == "left pane":
		return "pane " + s.Pane + " no longer runs " + s.Tool
	case s.Where != "":
		return "tmux " + s.Where + " " + s.Pane
	case s.Reach == "background":
		return "background"
	case s.SessionID != "":
		return "outside tmux (messages wait for its next prompt), id " + s.SessionID
	case s.PID > 0:
		return fmt.Sprintf("outside tmux, pid %d", s.PID)
	}
	return "no tmux pane"
}

// gitWait bounds one git call: macOS can hold a service's access to a
// protected folder (Downloads, Documents) until the user answers, and the
// snapshot must not wait for that.
var gitWait = 2 * time.Second

// gitRemote is the folder's origin URL without any credentials in it.
func gitRemote(dir string) string {
	ctx, cancel := context.WithTimeout(context.Background(), gitWait)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "remote", "get-url", "origin")
	cmd.WaitDelay = gitWait
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	r := strings.TrimSpace(string(out))
	if u, err := url.Parse(r); err == nil && u.User != nil {
		u.User = nil
		r = u.String()
	}
	return r
}

// remotesKept are the remotes of folders as the connector last asked git.
var remotesKept = struct {
	sync.Mutex
	of map[string]string
	at time.Time
}{}

// remoteKept is gitRemote, for the connector at most a minute old: it asks
// for each session's folder at every look.
func remoteKept(dir string) string {
	if !KeepLiveLook {
		return gitRemote(dir)
	}
	k := &remotesKept
	k.Lock()
	defer k.Unlock()
	if time.Since(k.at) > time.Minute {
		k.of, k.at = map[string]string{}, time.Now()
	}
	r, ok := k.of[dir]
	if !ok {
		r = gitRemote(dir)
		k.of[dir] = r
	}
	return r
}

// gitTop is the top folder of the repository dir is in, or "".
func gitTop(dir string) string {
	ctx, cancel := context.WithTimeout(context.Background(), gitWait)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--show-toplevel")
	cmd.WaitDelay = gitWait
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// OrgView renders the snapshot: "attention", "team", "agent" or "host".
func (o *Org) Text(view string) string {
	var b strings.Builder
	switch view {
	case "attention":
		o.writeAttention(&b)
	case "agent":
		o.writePeople(&b)
	case "host":
		o.writeHosts(&b)
	default:
		o.writeAttention(&b)
		b.WriteString("\n")
		o.writeWork(&b)
	}
	for _, n := range o.Notes {
		fmt.Fprintf(&b, "\nnote: %s\n", n)
	}
	return b.String()
}

func (o *Org) writeAttention(b *strings.Builder) {
	if n := len(o.Attention); n > 0 {
		fmt.Fprintf(b, "Needs you on %s: %d thing(s) (sunstack org --attention)\n", o.Host.Name, n)
	} else {
		fmt.Fprintf(b, "Needs you on %s: nothing\n", o.Host.Name)
	}
}

func sessionLine(s *HostSession) string {
	line := fmt.Sprintf("%s  %s, %s, %s", sessionName(s), s.Tool, s.Status, placeOf(s))
	if s.Doing != "" {
		line += "\n      doing: " + s.Doing
		if len(s.DoingAt) >= 10 {
			line += " (" + s.DoingAt[:10] + ")"
		}
	} else if s.Activity.LastPrompt != "" {
		line += "\n      last prompt: " + s.Activity.LastPrompt
	}
	if s.Activity.LastActive != "" {
		line += "\n      last active " + s.Activity.LastActive
	}
	return line
}

func freeLine(s *HostSession) string {
	line := fmt.Sprintf("%s  %s, %s", sessionName(s), s.Status, placeOf(s))
	if s.Pending > 0 {
		line += fmt.Sprintf(", %d message(s) waiting", s.Pending)
	}
	if s.Activity.Title != "" {
		line += "\n      title: " + s.Activity.Title
	}
	if s.Activity.LastPrompt != "" {
		line += "\n      last prompt: " + s.Activity.LastPrompt
	}
	if s.Activity.LastReply != "" {
		line += "\n      last reply: " + s.Activity.LastReply
	}
	if s.Activity.LastActive != "" {
		line += "\n      last active " + s.Activity.LastActive
	}
	return line
}

func (o *Org) writeWork(b *strings.Builder) {
	if len(o.Teams) == 0 {
		b.WriteString("No teams on this host yet (sunstack teams --scan <dir> finds them).\n")
	}
	for _, t := range o.Teams {
		fmt.Fprintf(b, "Team %s  %s\n", t.Name, t.Root)
		if len(t.Objectives) == 0 {
			b.WriteString("  no objectives yet\n")
		}
		for _, ob := range t.Objectives {
			due := ""
			if ob.Due != "" {
				due = " (due " + ob.Due + ")"
			}
			fmt.Fprintf(b, "  %s %s%s\n", ob.Key, ob.Text, due)
			if len(ob.KRs) == 0 {
				b.WriteString("    no open key results\n")
			}
			for _, kr := range ob.KRs {
				fmt.Fprintf(b, "    %s\n", kr)
			}
		}
		for _, a := range t.Agents {
			for _, s := range a.Sessions {
				fmt.Fprintf(b, "  session %s\n", sessionLine(s))
			}
		}
		for _, s := range t.Free {
			fmt.Fprintf(b, "  free %s\n", freeLine(s))
		}
		if n := len(t.Issues); n > 0 {
			fmt.Fprintf(b, "  %d board item(s) need attention (sunstack next --root %s)\n", n, t.Root)
		}
		b.WriteString("\n")
	}
	if len(o.Free) > 0 {
		b.WriteString("Sessions outside teams\n")
		for _, g := range o.Free {
			fmt.Fprintf(b, "  %s\n", g.Group)
			for _, s := range g.Sessions {
				fmt.Fprintf(b, "    %s\n", freeLine(s))
			}
		}
	}
}

func (o *Org) writePeople(b *strings.Builder) {
	for _, t := range o.Teams {
		fmt.Fprintf(b, "Team %s\n", t.Name)
		for _, a := range t.Agents {
			fmt.Fprintf(b, "  %s  %s\n", a.ID, a.Duty)
			for _, n := range a.Now {
				fmt.Fprintf(b, "    now: %s\n", n)
			}
			for _, d := range a.Done {
				fmt.Fprintf(b, "    done: %s\n", d)
			}
			if a.Pending > 0 {
				fmt.Fprintf(b, "    %d message(s) waiting\n", a.Pending)
			}
			if len(a.Sessions) == 0 {
				b.WriteString("    no live session\n")
			}
			for _, s := range a.Sessions {
				fmt.Fprintf(b, "    %s\n", sessionLine(s))
			}
		}
		b.WriteString("\n")
	}
}

func (o *Org) writeHosts(b *strings.Builder) {
	fmt.Fprintf(b, "Host %s\n", o.Host.Name)
	if s := IssueLine(o.Issues); s != "" {
		fmt.Fprintf(b, "  %s\n", s)
	}
	n := 0
	for _, t := range o.Teams {
		for _, a := range t.Agents {
			for _, s := range a.Sessions {
				fmt.Fprintf(b, "  %s\n", tagFirst(sessionLine(s), "["+t.Name+"]"))
				n++
			}
		}
		for _, s := range t.Free {
			fmt.Fprintf(b, "  %s\n", tagFirst(freeLine(s), "[free in "+t.Name+"]"))
			n++
		}
	}
	for _, g := range o.Free {
		for _, s := range g.Sessions {
			fmt.Fprintf(b, "  %s\n", tagFirst(freeLine(s), "[free: "+g.Group+"]"))
			n++
		}
	}
	if n == 0 {
		b.WriteString("  no Claude Code or Codex sessions running\n")
	}
}

func hasRoot(teams []*Project, root string) bool {
	for _, t := range teams {
		if t.Root == root {
			return true
		}
	}
	return false
}

// tagFirst puts a tag at the end of the first line of a multi-line entry.
func tagFirst(entry, tag string) string {
	first, rest, ok := strings.Cut(entry, "\n")
	if !ok {
		return entry + "  " + tag
	}
	return first + "  " + tag + "\n" + rest
}

// sameTmuxServer reports whether a pane found on the server with PID pid is
// on the claim's tmux server. Older claims have no server PID; their socket
// is asked instead.
func sameTmuxServer(c *Live, pid string, serverOf func(string) string) bool {
	if pid == "" {
		return false
	}
	if c.TmuxServer != "" {
		return pid == c.TmuxServer
	}
	return serverOf(c.TmuxSocket) == pid
}
