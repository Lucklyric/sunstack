package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Live is one session's claim on an agent ID, in _local/live/<id>/<token>.json.
// Several sessions may work as the same agent, each with its own claim.
type Live struct {
	Tool        string `json:"tool"`
	Host        string `json:"host"`
	Token       string `json:"token"`
	Claimed     string `json:"claimed"`
	LastContact string `json:"last_contact"`
	Session     string `json:"session,omitempty"`
	Launcher    string `json:"launcher,omitempty"` // host-local name, never command or environment
	TmuxPane    string `json:"tmux_pane,omitempty"`
	TmuxSocket  string `json:"tmux_socket,omitempty"`
	Task        string `json:"task,omitempty"`        // what this session works on, up to 20 characters
	PaneTitle   string `json:"pane_title,omitempty"`  // the tmux pane title before as, restored on release
	Spawned     bool   `json:"spawned,omitempty"`     // the pane was opened by sunstack spawn
	TmuxServer  string `json:"tmux_server,omitempty"` // tmux server PID when claimed; pane IDs restart with a new server
	CLIPID      int    `json:"cli_pid,omitempty"`     // the pane's foreground CLI process when claimed (§34.10)
	Doing       string `json:"doing,omitempty"`       // one line: what this session is doing now
	DoingAt     string `json:"doing_at,omitempty"`    // when Doing was set

	path string // where it was read from
}

// Label names a session: <id>_<task>, or just <id> when it has no task.
func (l *Live) Label(id string) string {
	if l.Task == "" {
		return id
	}
	return id + "_" + l.Task
}

var taskRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,19}$`)

// ValidTask checks a session task label: lowercase, digits and -, 1 to 20 characters.
func ValidTask(s string) bool { return taskRe.MatchString(s) }

func (p *Project) claimDir(id string) string { return p.local("live", id) }

// legacyClaim is the single-claim file of protocol 1, still read so claims
// made by an older version keep working until they are released.
func (p *Project) legacyClaim(id string) string { return p.local("live", id+".json") }

func (p *Project) readClaim(id, path string) (*Live, error) {
	if err := p.noSymlink(path); err != nil {
		return nil, err
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fail(ExitFail, "bad_claim", "cannot read a claim on %s: %v", id, err)
	}
	var l Live
	if json.Unmarshal(b, &l) != nil || !tokenRe.MatchString(l.Token) {
		return nil, fail(ExitFail, "bad_claim", "the claim file %s is damaged; check it, then delete it to free %s", path, id)
	}
	l.path = path
	return &l, nil
}

var tokenRe = regexp.MustCompile(`^[0-9a-f]{16}$`)

// Claims lists the sessions working as id, oldest first. A claim file that
// exists but cannot be read or parsed is an error, never "free": state
// changes stop until it is repaired.
func (p *Project) Claims(id string) ([]*Live, error) {
	if !safeID(id) {
		return nil, fail(ExitUsage, "usage", "invalid id: %q", id)
	}
	var out []*Live
	if l, err := p.readClaim(id, p.legacyClaim(id)); err != nil {
		return nil, err
	} else if l != nil {
		out = append(out, l)
	}
	if err := p.noSymlink(p.claimDir(id)); err != nil {
		return nil, err
	}
	for _, n := range listNames(p.claimDir(id), ".json") {
		l, err := p.readClaim(id, filepath.Join(p.claimDir(id), n))
		if err != nil {
			return nil, err
		}
		if l != nil {
			out = append(out, l)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Claimed < out[j].Claimed })
	return out, nil
}

func findToken(claims []*Live, token string) *Live {
	for _, c := range claims {
		if token != "" && c.Token == token {
			return c
		}
	}
	return nil
}

// writeLive stores l under its token, moving a legacy claim file if needed.
func (p *Project) writeLive(id string, l *Live) error {
	b, _ := json.MarshalIndent(l, "", "  ")
	path := filepath.Join(p.claimDir(id), l.Token+".json")
	if err := publishFile(path, append(b, '\n'), 0o600, true); err != nil {
		return err
	}
	if l.path != "" && l.path != path {
		os.Remove(l.path)
	}
	l.path = path
	return nil
}

func (p *Project) removeLive(l *Live) error {
	if err := os.Remove(l.path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func claimLines(claims []*Live) string {
	var b strings.Builder
	for _, c := range claims {
		b.WriteString(c.ClaimLine() + "\n")
	}
	return b.String()
}

// ClaimLine describes an existing claim for the user and for --expect.
func (l *Live) ClaimLine() string {
	pane := l.TmuxPane
	if pane == "" {
		pane = "-"
	}
	task := l.Task
	if task == "" {
		task = "-"
	}
	return fmt.Sprintf("claim=%s task=%s tool=%s host=%s pane=%s last_contact=%s", l.Token, task, l.Tool, l.Host, pane, l.LastContact)
}

// AsOptions are the inputs of `sunstack as`.
type AsOptions struct {
	Arg      string // id or title
	Tool     string
	Token    string // resume with this token
	Takeover bool
	Expect   string // token shown in the refusal
	Join     bool   // work as this agent alongside the sessions already on it
	Task     string // short label for what this session works on
	Pane     string // $TMUX_PANE
	Socket   string // tmux server socket, from $TMUX
	Server   string // tmux server PID, from $TMUX
	Session  string // CLI session id, when known
}

// AsResult is a successful claim.
type AsResult struct {
	ID     string
	Mode   string // claimed | joined | resumed | taken_over
	Token  string
	Task   string
	Others []*Live // other sessions working as this agent
}

// Roster lists "id<TAB>free|active:<n>|unknown<TAB>role" lines.
func (p *Project) Roster(prefix string) string {
	var b strings.Builder
	for _, id := range p.Agents() {
		if prefix != "" && !strings.HasPrefix(id, prefix) {
			continue
		}
		state := "free"
		if cs, err := p.Claims(id); err != nil {
			state = "unknown"
		} else if len(cs) > 0 {
			state = fmt.Sprintf("active:%d", len(cs))
		}
		agent, _ := os.ReadFile(p.RolePath(id))
		fmt.Fprintf(&b, "%s\t%s\t%s\n", id, state, Duty(agent))
	}
	return b.String()
}

// resolve maps an id or a title with exactly one instance to an id.
func (p *Project) resolve(arg string) (string, error) {
	if arg == "" {
		r := p.Roster("")
		if r == "" {
			return "", fail(ExitFail, "empty_team", "no agents hired yet; use the hire skill, or sunstack hire <title> <name>")
		}
		return "", &Error{Code: ExitUsage, Reason: "missing_arguments", Msg: "choose an id", Stdout: "missing_arguments: id\n" + r}
	}
	if p.HasAgent(arg) {
		if !ValidID(arg) {
			return "", fail(ExitUsage, "usage", "invalid id: %s", arg)
		}
		return arg, nil
	}
	if ValidID(arg) && strings.Contains(arg, ".") {
		return "", fail(ExitFail, "not_found", "no agent %s; hire it first", arg)
	}
	if !ValidPart(arg) {
		return "", fail(ExitUsage, "usage", "invalid id or title: %s", arg)
	}
	var matches []string
	for _, id := range p.Agents() {
		if ValidID(id) && strings.HasPrefix(id, arg+".") {
			matches = append(matches, id)
		}
	}
	sort.Strings(matches)
	switch len(matches) {
	case 0:
		return "", fail(ExitFail, "not_found", "no agent %s; hire it first", arg)
	case 1:
		return matches[0], nil
	}
	return "", &Error{Code: ExitUsage, Reason: "missing_arguments", Msg: "several instances of " + arg,
		Stdout: "missing_arguments: id\n" + p.Roster(arg+".")}
}

// checkIdentityFiles makes sure the files an identity is built from are real,
// readable and conflict-free before anything is claimed.
func (p *Project) checkIdentityFiles(id string) error {
	for _, f := range []struct {
		path     string
		required bool
	}{
		{filepath.Join(p.Dir, "PROTOCOL.md"), true},
		{p.RolePath(id), true},
		{filepath.Join(p.Dir, "PILLARS.md"), false},
		{filepath.Join(p.AgentDir(id), "pillars.md"), false},
		{filepath.Join(p.AgentDir(id), "context.md"), false},
	} {
		rel, _ := filepath.Rel(p.Root, f.path)
		if err := p.noSymlink(f.path); err != nil {
			return err
		}
		b, ok, err := readMaybe(f.path)
		switch {
		case err != nil:
			return fail(ExitFail, "fs", "cannot read %s: %v", rel, err)
		case !ok && f.required:
			return fail(ExitFail, "missing_file", "%s is missing; run sunstack init or sunstack health", rel)
		case HasConflictMarkers(b):
			return fail(ExitFail, "conflict", "merge conflict markers in %s; resolve them first", rel)
		}
	}
	return nil
}

func samePane(l *Live, pane, socket string) bool {
	return pane != "" && l.TmuxPane == pane && (l.TmuxSocket == "" || socket == "" || l.TmuxSocket == socket)
}

// As claims, resumes or takes over an agent ID (design §6, §7).
func (p *Project) As(o AsOptions) (*AsResult, error) {
	if o.Task != "" && !ValidTask(o.Task) {
		return nil, fail(ExitUsage, "usage", "invalid task %q: lowercase letters, digits and -, at most 20 characters", o.Task)
	}
	id, err := p.resolve(o.Arg)
	if err != nil {
		return nil, err
	}
	if err := p.checkIdentityFiles(id); err != nil {
		return nil, err
	}

	unlock, err := p.lock(id)
	if err != nil {
		return nil, err
	}
	defer unlock()
	if !p.HasAgent(id) {
		return nil, fail(ExitFail, "not_found", "%s was removed while waiting", id)
	}

	claims, err := p.Claims(id)
	if err != nil {
		return nil, err
	}
	// Sessions whose pane is confirmed closed are gone; do not ask to join them.
	claims, _ = p.pruneStale(id, claims, "", false)
	res := &AsResult{ID: id}
	claimed := now()
	var replace *Live // a claim this one replaces
	var pane *Live
	for _, c := range claims {
		if samePane(c, o.Pane, o.Socket) {
			pane = c
		}
	}
	switch {
	case o.Token != "":
		mine := findToken(claims, o.Token)
		if mine == nil {
			return nil, fail(ExitClaim, "token", "token does not match any claim on %s (taken over or released?)", id)
		}
		res.Mode, res.Token, claimed, replace = "resumed", mine.Token, mine.Claimed, mine
		if o.Task == "" {
			o.Task = mine.Task
		}
		// A CLI whose shell drops the tmux variables (Codex with
		// shell_environment_policy inherit = "core") keeps the pane its
		// claim already names, unless that pane is gone.
		if o.Pane == "" && mine.TmuxPane != "" && !paneGone(mine) {
			o.Pane, o.Socket, o.Server = mine.TmuxPane, mine.TmuxSocket, mine.TmuxServer
		}
	case o.Takeover:
		if o.Expect == "" {
			return nil, fail(ExitUsage, "usage", "--takeover needs --expect <claim shown in the refusal>")
		}
		replace = findToken(claims, o.Expect)
		if replace == nil {
			e := fail(ExitClaim, "occupied", "the claim %s on %s is gone or changed; confirm again with a current claim line", o.Expect, id)
			e.Stdout = claimLines(claims)
			return nil, e
		}
		res.Mode, res.Token = "taken_over", NewToken()
	case len(claims) == 0:
		res.Mode, res.Token = "claimed", NewToken()
	case pane != nil:
		e := fail(ExitClaim, "occupied_same_pane", "%s is claimed from this same tmux pane; confirm with the user, then rerun with --takeover --expect %s", id, pane.Token)
		e.Stdout = pane.ClaimLine() + "\n"
		return nil, e
	case o.Join:
		res.Mode, res.Token = "joined", NewToken()
	default:
		e := fail(ExitClaim, "active", "%d other session(s) are working as %s; with the user's OK, join them (--join) or pick another agent", len(claims), id)
		e.Stdout = claimLines(claims)
		return nil, e
	}

	host, _ := os.Hostname()
	if i := strings.IndexByte(host, '.'); i > 0 {
		host = host[:i]
	}
	l := &Live{Tool: o.Tool, Host: host, Token: res.Token, Claimed: claimed, LastContact: now(),
		Session: o.Session, TmuxPane: o.Pane, TmuxSocket: o.Socket, TmuxServer: o.Server, Task: o.Task}
	// Session names must be unique, so send, dismiss and kill can name one.
	if labelTaken(claims, id, l.Label(id), replace) {
		return nil, taskTaken(id, l.Label(id))
	}
	res.Task = o.Task
	for _, c := range claims {
		if c != replace {
			res.Others = append(res.Others, c)
		}
	}
	if l.Tool == "" {
		l.Tool = "unknown"
	}
	if replace != nil {
		l.Spawned = replace.Spawned && replace.TmuxPane == l.TmuxPane
		if res.Mode == "resumed" {
			if l.Tool == replace.Tool && l.TmuxPane == replace.TmuxPane && l.TmuxSocket == replace.TmuxSocket {
				l.Launcher = replace.Launcher
			}
			l.Doing, l.DoingAt = replace.Doing, replace.DoingAt
		}
		// Resumed: rewritten in place. Taken over: the new claim is written
		// under its own token and writeLive then removes the old file, so a
		// failed write leaves the old claim as it was.
		l.path = replace.path
	}
	if l.TmuxPane != "" && l.TmuxSocket != "" {
		if pid, _, ok := paneToolProc(l.TmuxSocket, l.TmuxPane, l.Tool); ok {
			l.CLIPID = pid
		}
		// Remember the pane's title so release can put it back.
		if replace != nil && replace.PaneTitle != "" && replace.TmuxPane == l.TmuxPane {
			l.PaneTitle = replace.PaneTitle
		} else if out, err := quickTmux(l.TmuxSocket, "display-message", "-p", "-t", l.TmuxPane, "#{pane_title}"); err == nil {
			l.PaneTitle = strings.TrimSpace(string(out))
		}
	}
	if err := p.writeLive(id, l); err != nil {
		return nil, fail(ExitFail, "fs", "%v", err)
	}
	if IsSessionID(l.Session) && l.TmuxPane != "" {
		RecordRan(l.Session, Ran{Pane: l.TmuxPane, Launcher: l.Launcher, Place: panePlace(l.TmuxSocket, l.TmuxPane, l.Tool)})
	}
	if res.Mode == "taken_over" {
		os.RemoveAll(p.sessionTmp(id, replace.Token)) // only once the new claim exists
	}
	fields := []string{"tool=" + l.Tool}
	if l.Task != "" {
		fields = append(fields, "task="+l.Task)
	}
	if l.TmuxPane != "" {
		fields = append(fields, "pane="+l.TmuxPane)
		// Name the pane after the session so tmux shows who works there; only
		// when we know which tmux server the pane lives on.
		if l.TmuxSocket != "" {
			quickTmux(l.TmuxSocket, "select-pane", "-t", l.TmuxPane, "-T", l.Title(p, id))
		}
	}
	p.LogEvent(map[string]string{"claimed": "claim", "joined": "join", "resumed": "resume", "taken_over": "takeover"}[res.Mode], id, fields...)
	return res, nil
}

// Bundle is the identity text printed after a successful as.
func (p *Project) Bundle(r *AsResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "sunstack: %s %s\n", r.Mode, r.ID)
	b.WriteString(p.sinceLastSave(r.ID))
	section := func(title, path string) {
		if c, err := os.ReadFile(path); err == nil {
			fmt.Fprintf(&b, "\n===== %s =====\n%s", title, c)
			if len(c) > 0 && c[len(c)-1] != '\n' {
				b.WriteByte('\n')
			}
		}
	}
	section("PROTOCOL.md", filepath.Join(p.Dir, "PROTOCOL.md"))
	section("PILLARS.md (team)", filepath.Join(p.Dir, "PILLARS.md"))
	section("BOARD.md (team: objectives, the user's key results, directives)", p.teamBoardPath())
	section(r.ID+"/"+filepath.Base(p.RolePath(r.ID)), p.RolePath(r.ID))
	section(r.ID+"/pillars.md", filepath.Join(p.AgentDir(r.ID), "pillars.md"))
	section(r.ID+"/board.md", p.boardPath(r.ID))
	section(r.ID+"/context.md", filepath.Join(p.AgentDir(r.ID), "context.md"))
	boards := p.LoadBoards()
	if un := boards.Unaligned(r.ID); len(un) > 0 {
		b.WriteString("\n===== directives not aligned yet (check your board against each, then set aligned: to the last) =====\n")
		for _, d := range un {
			fmt.Fprintf(&b, "%s %s %s\n", d.Key, d.Date, d.Text)
		}
	}
	if len(r.Others) > 0 {
		b.WriteString("\n===== other sessions working as this agent (work on a different key result; merge on mismatch) =====\n")
		for _, c := range r.Others {
			fmt.Fprintf(&b, "%s: %s on %s, last contact %s\n", c.Label(r.ID), c.Tool, c.Host, c.LastContact)
		}
	}
	if months := listNames(p.archiveDir(r.ID), ".md"); len(months) > 0 {
		fmt.Fprintf(&b, "\n===== archive (not loaded; read %s/archive/<month>.md only when you need history) =====\n%s\n", r.ID, strings.Join(months, ", "))
	}
	b.WriteString("\n===== threads =====\n")
	for _, n := range listNames(filepath.Join(p.AgentDir(r.ID), "threads"), ".md") {
		b.WriteString(strings.TrimSuffix(n, ".md") + "\n")
	}
	var inbox, returned []string
	for _, n := range listNames(p.local("inbox", r.ID), ".md") {
		if m, err := parseMessage(filepath.Join(p.local("inbox", r.ID), n)); err == nil && m.Returned != "" && (m.Type == "task" || m.Type == "handoff") {
			label, at := m.ReturnedBy()
			returned = append(returned, fmt.Sprintf("%s (from %s, returned by %s %s ago)", n, m.From, label, Ago(at)))
			continue
		}
		inbox = append(inbox, n)
	}
	if len(returned) > 0 {
		b.WriteString("\n===== returned, no owner: decide before new work (take it, or ask its sender whether it still holds) =====\n")
		b.WriteString(strings.Join(returned, "\n") + "\n")
	}
	b.WriteString("\n===== inbox (listed only; act on it only if spawned for it or the user asks) =====\n")
	for _, n := range inbox {
		b.WriteString(n + "\n")
	}
	b.WriteString(p.StateText(r.ID, r.Token, r.Task))
	return b.String()
}

// StateText is the session state block: what every later command needs.
func (p *Project) StateText(id, token, taskLabel string) string {
	task := taskLabel
	if task == "" {
		task = "-"
	}
	return fmt.Sprintf(`
===== session state =====
root: %s
id: %s
token: %s
task: %s
session_name: %s
protocol: %d
Pass --root, the id and --token explicitly on every later snapshot, commit and release.
Before ending or switching identity, run the Sunstack save skill, then sunstack release.
`, p.Root, id, token, task, (&Live{Task: taskLabel}).Label(id), ProtocolVersion)
}

// Held is a claim held by the calling CLI session.
type Held struct {
	ID     string
	L      *Live
	ByPane bool // matched by tmux pane only: likely this session, not certain
}

// HeldBy finds the claims of the calling CLI session: by its session ID, or,
// when none matches (a Codex session, or a Claude Code session after /clear
// got a new ID), by its tmux pane on a tmux server that has not restarted.
func (p *Project) HeldBy(session, pane, socket string) []Held {
	var bySession, byPane []Held
	for _, id := range p.Agents() {
		claims, _ := p.Claims(id)
		for _, c := range claims {
			switch {
			case session != "" && c.Session == session:
				// The same session ID in another pane that still runs it is a
				// second process, not this one: never hand it the claim (§34.1).
				if pane != "" && c.TmuxPane != "" && !samePane(c, pane, socket) && p.paneRunsSession(c) {
					continue
				}
				bySession = append(bySession, Held{id, c, false})
			case pane != "" && samePane(c, pane, socket) && sameServer(c):
				byPane = append(byPane, Held{id, c, true})
			}
		}
	}
	if len(bySession) > 0 {
		return bySession
	}
	return byPane
}

func listNames(dir, suffix string) []string {
	entries, _ := os.ReadDir(dir)
	var out []string
	for _, e := range entries {
		n := e.Name()
		if !e.IsDir() && strings.HasSuffix(n, suffix) && !strings.HasPrefix(n, ".") {
			out = append(out, n)
		}
	}
	return out
}

// sessionTmp is one session's scratch space for candidates.
func (p *Project) sessionTmp(id, token string) string { return p.local("tmp", id, token) }

// requireToken must be called with the ID lock held.
func (p *Project) requireToken(id, token string) (*Live, error) {
	if token == "" {
		return nil, fail(ExitClaim, "token", "missing --token; run as again (design §7)")
	}
	claims, err := p.Claims(id)
	if err != nil {
		return nil, err
	}
	cur := findToken(claims, token)
	if cur == nil {
		return nil, fail(ExitClaim, "token", "token does not match any claim on %s (taken over or released?)", id)
	}
	return cur, nil
}

// Release drops this session's claim; other sessions on the same ID keep theirs.
func (p *Project) Release(id, token string) error { return p.ReleaseSession(id, token, "") }

// ReleaseSession is Release by the CLI session session (its ID, when the
// claim does not record one yet), which marks a spawned pane as released by it.
func (p *Project) ReleaseSession(id, token, session string) (err error) {
	if !ValidID(id) {
		return fail(ExitUsage, "usage", "invalid id: %s", id)
	}
	var returned []*Message
	var stuck []string
	defer func() { // after the unlock below
		if failed := p.notifyReturned(id, returned); len(failed) > 0 && err == nil {
			err = fail(ExitFail, "notice", "released %s, but %s", id, strings.Join(failed, "; "))
		}
		var ce *Error
		if len(stuck) > 0 && (err == nil || errors.As(err, &ce) && ce.Reason == "notice") {
			err = fail(ExitFail, "stranded", "released %s, but message(s) %s could not go back to its inbox and stay taken with no session: fix the inbox folder's permissions, then run sunstack check as %s", id, strings.Join(stuck, ", "), id)
		}
	}()
	unlock, err := p.lock(id)
	if err != nil {
		return err
	}
	defer unlock()
	cur, err := p.requireToken(id, token)
	if err != nil {
		return err
	}
	if err := p.removeLive(cur); err != nil {
		return fail(ExitFail, "fs", "%v", err)
	}
	if cur.TmuxPane != "" && cur.TmuxSocket != "" && cur.PaneTitle != "" {
		quickTmux(cur.TmuxSocket, "select-pane", "-t", cur.TmuxPane, "-T", cur.PaneTitle)
	}
	// Mark a spawned pane with the session that released it, so clean closes
	// it only while that same session still runs there (§51).
	if cur.Session != "" {
		session = cur.Session
	}
	if cur.Spawned && session != "" && cur.TmuxPane != "" && cur.TmuxSocket != "" && sameServer(cur) {
		if mark, err := quickTmux(cur.TmuxSocket, "show-options", "-p", "-v", "-t", cur.TmuxPane, "@sunstack"); err == nil && strings.TrimSpace(string(mark)) == p.Root+"|"+id {
			quickTmux(cur.TmuxSocket, "set-option", "-p", "-t", cur.TmuxPane, "@sunstack_released", session)
		}
	}
	os.RemoveAll(p.sessionTmp(id, token))
	p.clearNudged(id, token)
	rest, _ := p.Claims(id)
	returned, stuck = p.requeue(id, rest, map[string]string{token: cur.Label(id)}) // messages this session took but did not ack go back
	if len(rest) == 0 {
		os.RemoveAll(p.local("tmp", id))
		os.Remove(p.claimDir(id))
	}
	p.LogEvent("release", id)
	return nil
}

// serverPID asks the tmux server on socket for its process ID.
func serverPID(socket string) (string, bool) {
	if _, err := exec.LookPath("tmux"); err != nil {
		return "", false
	}
	cmd, done := quick("tmux", TmuxArgs(socket, "display-message", "-p", "#{pid}")...)
	defer done()
	out, err := cmd.Output()
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(out)), true
}

// serverChanged reports whether the claim's tmux server answered with a
// different process ID: a restart confirmed, not just a server that did not
// answer. For status only; actions keep the stricter sameServer.
func serverChanged(c *Live) bool {
	if c.TmuxServer == "" {
		return false
	}
	pid, ok := serverPID(c.TmuxSocket)
	return ok && pid != c.TmuxServer
}

// sameServer reports whether the claim's tmux server is still the one
// running: a restarted server reuses pane IDs for unrelated panes.
func sameServer(c *Live) bool {
	if c.TmuxServer == "" {
		return true // claims made before the server was recorded
	}
	pid, ok := serverPID(c.TmuxSocket)
	return ok && pid == c.TmuxServer
}

// paneGone reports whether a claim's tmux pane is confirmed closed: its tmux
// server's socket is gone, a different server now runs on that socket, or the
// server answers and does not list the pane. When tmux cannot be asked, the
// pane is not assumed gone.
func paneGone(c *Live) bool {
	socket, pane := c.TmuxSocket, c.TmuxPane
	if socket == "" || pane == "" {
		return false
	}
	if _, err := os.Stat(socket); os.IsNotExist(err) {
		return true
	}
	if _, err := exec.LookPath("tmux"); err != nil {
		return false
	}
	if pid, ok := serverPID(socket); ok && c.TmuxServer != "" && pid != c.TmuxServer {
		return true
	}
	lp, done := quick("tmux", TmuxArgs(socket, "list-panes", "-a", "-F", "#{pane_id}")...)
	defer done()
	out, err := lp.Output()
	if err != nil {
		return false
	}
	for _, l := range strings.Split(string(out), "\n") {
		if strings.TrimSpace(l) == pane {
			return false
		}
	}
	return true
}

// pruneStale drops claims whose pane is confirmed closed, puts their taken
// messages back and returns the claims left. Caller holds id's lock.
func (p *Project) pruneStale(id string, claims []*Live, only string, explicit bool) ([]*Live, []string) {
	var keep []*Live
	var dropped []string
	gone := map[string]string{}
	for _, c := range claims {
		if (only == "" || c.Label(id) == only) && paneGone(c) && (explicit || !recoverable(c)) {
			if p.removeLive(c) == nil {
				os.RemoveAll(p.sessionTmp(id, c.Token))
				dropped = append(dropped, c.Label(id))
				gone[c.Token] = c.Label(id)
				p.LogEvent("prune", c.Label(id), "pane="+c.TmuxPane)
				continue
			}
		}
		keep = append(keep, c)
	}
	if len(dropped) > 0 {
		p.requeue(id, keep, gone) // marked and logged; a pruned claim sends no mail; a stuck one waits for the next
	}
	return keep, dropped
}

// ReleaseStale drops the claims of an agent (or of one session) whose tmux
// pane is confirmed closed. It needs no token: nobody can still use them.
func (p *Project) ReleaseStale(target string) ([]string, error) {
	id, session := target, ""
	if i := strings.LastIndex(target, "_"); i > 0 && p.HasAgent(target[:i]) {
		id, session = target[:i], target
	}
	if !ValidID(id) || !p.HasAgent(id) {
		return nil, fail(ExitFail, "not_found", "no agent %s", id)
	}
	unlock, err := p.lock(id)
	if err != nil {
		return nil, err
	}
	defer unlock()
	claims, err := p.Claims(id)
	if err != nil {
		return nil, err
	}
	_, dropped := p.pruneStale(id, claims, session, true)
	return dropped, nil
}

// SetDoing records, in this session's claim, one line on what it is doing
// now, so org views can show it without reading the session.
func (p *Project) SetDoing(id, token, line string) error {
	line = strings.TrimSpace(line)
	if strings.ContainsAny(line, "\n\r") || len([]rune(line)) > 120 {
		return fail(ExitUsage, "usage", "doing is one line of at most 120 characters")
	}
	if !ValidID(id) {
		return fail(ExitUsage, "usage", "invalid id: %s", id)
	}
	unlock, err := p.lock(id)
	if err != nil {
		return err
	}
	defer unlock()
	me, err := p.requireToken(id, token)
	if err != nil {
		return err
	}
	me.Doing, me.DoingAt = line, now()
	if line == "" {
		me.DoingAt = ""
	}
	if err := p.writeLive(id, me); err != nil {
		return fail(ExitFail, "fs", "%v", err)
	}
	return nil
}

// paneRunsSession says whether the claim's own pane still runs its session,
// or a session the scan cannot name: then a second pane with the same
// session ID is another process, not a move (§34.1).
func (p *Project) paneRunsSession(c *Live) bool {
	// A pane that no longer runs the CLI is gone, whatever the scan says.
	if runs, known := paneTool(c.TmuxSocket, c.TmuxPane, c.Tool); known && !runs {
		return false
	}
	all, notes, issues := scanWithIssues(nil, nil)
	if scanMissed(notes, c.Tool) && !ambiguousOnly(notes, issues) {
		return true // the scan could not tell: never treat that as gone
	}
	serverOf := func(socket string) string { pid, _ := serverPID(socket); return pid }
	for _, s := range all {
		if s.Pane == c.TmuxPane && sameTmuxServer(c, serverOf(s.socket), serverOf) {
			return s.SessionID == "" || s.SessionID == c.Session
		}
	}
	// Not in the scan: gone only if the pane no longer runs the CLI.
	runs, known := paneTool(c.TmuxSocket, c.TmuxPane, c.Tool)
	return runs || !known
}
