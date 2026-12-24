package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// The host inbox (v0.8.1): messages to a Claude Code or Codex session that
// works as no agent. They live in ~/.sunstack/inbox/<session ID>/, keyed by
// the Claude session ID or Codex thread ID, so the session finds them through
// its own environment. Delivery and nudges follow the team inbox's rules.

var sessionIDRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// IsSessionID reports whether s looks like a Claude session or Codex thread ID.
func IsSessionID(s string) bool { return sessionIDRe.MatchString(s) }

var replyHostRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$`)

// IsReplySession accepts what a message's from_session may hold: a session
// ID on this host, or <host>:<session ID> for one on another host.
func IsReplySession(s string) bool {
	if h, id, ok := strings.Cut(s, ":"); ok {
		return replyHostRe.MatchString(h) && IsSessionID(id)
	}
	return IsSessionID(s)
}

func hostInboxDir(sid string) string { return filepath.Join(Home(), "inbox", sid) }
func hostTakenDir(sid string) string { return filepath.Join(hostInboxDir(sid), ".taken") }
func hostArchive() string            { return filepath.Join(Home(), "log", "messages") }

// FindSession finds a running session on this host by tmux pane (%N) or by
// session ID, with its team and agent if it has one.
func FindSession(ref, callerSocket string) (*HostSession, error) {
	all, _ := ScanSessions()
	classify(all, teamsFor(all))
	caller := ""
	if strings.HasPrefix(ref, "%") {
		// Pane IDs repeat across tmux servers: only the caller's counts.
		pid, ok := serverPID(callerSocket)
		if !ok {
			return nil, fail(ExitFail, "no_tmux", "a pane ID names a pane on your own tmux server; run inside tmux, or use the session ID (sunstack org --by host)")
		}
		caller = pid
	}
	dup := DuplicateSessions(all)
	for _, s := range all {
		if ref != "" && s.SessionID == ref {
			if err := checkMessages(s.Tool); err != nil {
				return nil, err
			}
			s.Dup = dup[ref]
			return s, nil
		}
		if strings.HasPrefix(ref, "%") && s.Pane == ref {
			if pid, ok := serverPID(s.socket); ok && pid == caller {
				if err := checkMessages(s.Tool); err != nil {
					return nil, err
				}
				s.Dup = dup[s.SessionID] // by pane too: the other process shares it
				return s, nil
			}
		}
	}
	if strings.HasPrefix(ref, "%") {
		// A CLI that has had no prompt yet has no session ID, so no inbox.
		for _, tool := range CLINames() {
			if runs, known := paneTool(callerSocket, ref, tool); known && runs {
				if err := checkMessages(tool); err != nil {
					return nil, err
				}
				return nil, fail(ExitFail, "no_session_yet", "the %s session in pane %s has had no prompt yet, so it has no inbox; give it its first prompt with sunstack drive %s \"...\", then send", toolName(tool), ref, ref)
			}
		}
	}
	if err := readOnlySession(ref); err != nil {
		return nil, err
	}
	return nil, fail(ExitFail, "not_found", "no running session %s on this host (sunstack org --by host lists them)", ref)
}

// FreePane finds the one pane on this host's default tmux server, or the
// caller's, whose free session is called label (sunstack name, spawn
// --free --name); none when no pane or more than one is.
func FreePane(label string) (pane string, ok bool) {
	if !labelRe.MatchString(label) {
		return "", false
	}
	ps := panesByLabel(label)
	if len(ps) != 1 {
		return "", false
	}
	return ps[0].id, true
}

// SendToSession writes a message into a free session's host inbox and nudges
// it. A session that works as an agent should be sent to by its agent label.
func SendToSession(s *HostSession, o SendOptions) (*SendResult, error) {
	if strings.TrimSpace(o.Body) == "" {
		return nil, fail(ExitUsage, "missing_arguments", "the message text is empty")
	}
	if o.Replaces != "" {
		return nil, fail(ExitUsage, "usage", "--replaces is for a task to an agent")
	}
	if len(o.Body) > MaxMessage {
		return nil, fail(ExitUsage, "usage", "the message is larger than %d KB; put long text in a file and send its path", MaxMessage>>10)
	}
	if o.Type == "" {
		o.Type = "fyi"
	}
	if !hasType(o.Type) || o.Type == "shutdown" || o.Type == "answer" {
		return nil, fail(ExitUsage, "usage", "type must be task, question, handoff, fyi or done for a session without an agent")
	}
	if o.Type == "task" {
		if err := CheckBrief(o.Body); err != nil {
			return nil, err
		}
	}
	if !IsSessionID(s.SessionID) {
		return nil, fail(ExitFail, "not_found", "that session has no session ID sunstack can address")
	}
	if o.Op != "" && !opRe.MatchString(o.Op) {
		return nil, fail(ExitUsage, "usage", "invalid --op: letters, digits, . _ - only, at most 64")
	}
	if o.ReplyTo != "" && !msgIDRe.MatchString(o.ReplyTo) {
		return nil, fail(ExitUsage, "usage", "invalid --reply-to message id: %s", o.ReplyTo)
	}
	if o.FromSession != "" && !IsReplySession(o.FromSession) {
		o.FromSession = ""
	}
	from := "user"
	if o.FromLabel != "" {
		from = o.FromLabel
	}
	to := "session " + s.SessionID
	dir := hostInboxDir(s.SessionID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fail(ExitFail, "fs", "%v", err)
	}
	m := &Message{From: from, To: to, At: now(), Type: o.Type, ReplyTo: o.ReplyTo, Body: o.Body, Op: o.Op, FromSession: o.FromSession, FromHost: o.FromHost}
	if from == "user" {
		m.Via = o.Via
	}
	release := func() {}
	if o.Op != "" {
		locks := filepath.Join(Home(), "locks")
		if err := os.MkdirAll(locks, 0o755); err != nil {
			return nil, fail(ExitFail, "fs", "%v", err)
		}
		unlock, err := lockDir(filepath.Join(locks, "inbox-"+s.SessionID), "this session's inbox")
		if err != nil {
			return nil, err
		}
		if prev := findOp(m, dir, hostArchive(), ""); prev != nil {
			unlock()
			return &SendResult{ID: prev.ID, To: to, Note: "already sent with this --op; not sent again"}, nil
		}
		if prev := findOp(m, hostTakenDir(s.SessionID), "", ""); prev != nil {
			unlock()
			return &SendResult{ID: prev.ID, To: to, Note: "already sent with this --op; not sent again"}, nil
		}
		if o.ID != "" && idUsed(o.ID, dir, hostArchive(), "") || o.ID != "" && idUsed(o.ID, hostTakenDir(s.SessionID), "", "") {
			unlock()
			return nil, fail(ExitFail, "conflict", "a different message with id %s is already here", o.ID)
		}
		release = unlock
	}
	defer func() { release() }()
	var tmp string
	for i := 0; ; i++ {
		m.ID = newMessageID(from)
		if o.ID != "" {
			if !msgIDRe.MatchString(o.ID) || i > 0 {
				return nil, fail(ExitUsage, "usage", "invalid or duplicate message id %s", o.ID)
			}
			m.ID = o.ID
		}
		tmp = filepath.Join(dir, "."+m.ID+".tmp")
		if o.ID != "" {
			dropStaleTmp(tmp, o.Op != "")
		}
		f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, os.ErrExist) && i < 5 {
			continue
		}
		if err != nil {
			return nil, fail(ExitFail, "fs", "%v", err)
		}
		_, werr := f.WriteString(m.text())
		if werr == nil {
			werr = f.Sync() // on disk before anyone acks it as delivered
		}
		cerr := f.Close()
		if werr != nil || cerr != nil {
			os.Remove(tmp)
			return nil, fail(ExitFail, "fs", "could not write the message")
		}
		break
	}
	if err := os.Rename(tmp, filepath.Join(dir, m.ID+".md")); err != nil {
		os.Remove(tmp)
		return nil, fail(ExitFail, "fs", "%v", err)
	}
	SyncDir(dir)
	if o.FromHost == "" {
		hostEvent("send")
	}
	o.Sender.messaged(s.SessionID)
	release()
	release = func() {}
	res := &SendResult{ID: m.ID, To: to}
	if o.NoNudge {
		res.Note = "not nudged (--no-nudge)"
		return res, nil
	}
	if quietFyi(o, from) {
		res.Note = fyiNote
		return res, nil
	}
	if len(s.Dup) > 1 {
		// Two processes share it: a nudge could reach the stale one (§34.1).
		res.Note = "not nudged (" + dupNote(s.SessionID, s.Dup) + "); the message waits and shows at that session's next prompt"
		return res, nil
	}
	res.Nudged, res.Note = nudgeSession(s, m)
	return res, nil
}

// nudgeSession types the check prompt into a free session's pane, under the
// same rules as an agent nudge: only into an idle input box.
func nudgeSession(s *HostSession, m *Message) (string, string) {
	wait := "; the message waits and shows at that session's next prompt"
	if s.Pane == "" || !takesMessages(s.Tool) {
		return "", "not nudged (the session is not in a tmux pane)" + wait
	}
	locks := filepath.Join(Home(), "locks")
	if err := os.MkdirAll(locks, 0o755); err != nil {
		return "", "not nudged" + wait
	}
	unlock, err := lockDir(filepath.Join(locks, "nudge-"+s.SessionID), "a nudge")
	if err != nil {
		return "", "not nudged (another nudge is in progress)" + wait
	}
	defer unlock()
	if nudgeWaiting(hostNudgedPath(s.SessionID)) {
		return "", "not nudged (a nudge is already waiting)" + wait
	}
	if !paneRunsTool(s.socket, s.Pane, s.Tool) {
		return "", "not nudged (the pane is not running " + s.Tool + " in the foreground)" + wait
	}
	markNudged(hostNudgedPath(s.SessionID)) // first, as for an agent nudge
	if err := typeInto(s.socket, s.Pane, s.Tool, NudgePrompt(s.Tool, m)); err != nil {
		os.Remove(hostNudgedPath(s.SessionID))
		return "", "not nudged (" + err.Error() + ")" + wait
	}
	return s.Tool + " " + s.Pane, ""
}

// HostCheck lists the messages for this free session: pending and taken.
func HostCheck(sid string) ([]*Message, error) {
	if !IsSessionID(sid) {
		return nil, fail(ExitUsage, "no_session", "this CLI did not give its session ID (CLAUDE_CODE_SESSION_ID or CODEX_THREAD_ID)")
	}
	os.Remove(hostNudgedPath(sid))
	var out []*Message
	for _, d := range []struct{ dir, state string }{{hostTakenDir(sid), "taken (by this session)"}, {hostInboxDir(sid), "pending"}} {
		for _, n := range listNames(d.dir, ".md") {
			if m, err := parseMessage(filepath.Join(d.dir, n)); err == nil {
				m.State = d.state
				out = append(out, m)
			}
		}
	}
	return out, nil
}

// HostWaiting counts a session's new and taken host-inbox messages, with the
// time the oldest taken one was taken.
func HostWaiting(sid string) (fresh, taken int, oldest time.Time) {
	if !IsSessionID(sid) {
		return 0, 0, time.Time{}
	}
	taken, oldest = takenIn(hostTakenDir(sid))
	return len(listNames(hostInboxDir(sid), ".md")), taken, oldest
}

// HostPending counts what waits for a session in the host inbox.
func HostPending(sid string) int {
	if !IsSessionID(sid) {
		return 0
	}
	return len(listNames(hostInboxDir(sid), ".md")) + len(listNames(hostTakenDir(sid), ".md"))
}

// HostMove takes (ack false) or archives (ack true) one of this session's
// messages.
func HostMove(sid, msgID string, ack bool) error {
	if !IsSessionID(sid) {
		return fail(ExitUsage, "no_session", "this CLI did not give its session ID (CLAUDE_CODE_SESSION_ID or CODEX_THREAD_ID)")
	}
	if !msgIDRe.MatchString(msgID) {
		return fail(ExitUsage, "usage", "invalid message id")
	}
	locks := filepath.Join(Home(), "locks")
	if err := os.MkdirAll(locks, 0o755); err != nil {
		return fail(ExitFail, "fs", "%v", err)
	}
	unlock, err := lockDir(filepath.Join(locks, "inbox-"+sid), "this session's inbox")
	if err != nil {
		return err
	}
	defer unlock()
	os.Remove(hostNudgedPath(sid))
	pending := filepath.Join(hostInboxDir(sid), msgID+".md")
	taken := filepath.Join(hostTakenDir(sid), msgID+".md")
	src := ""
	switch {
	case exists(taken):
		src = taken
	case exists(pending):
		src = pending
	case exists(filepath.Join(hostArchive(), msgID+".md")):
		return fail(ExitFail, "done", "message %s was already acked", msgID)
	default:
		return fail(ExitFail, "not_found", "no message %s for this session", msgID)
	}
	dst := taken
	if ack {
		dst = filepath.Join(hostArchive(), msgID+".md")
	}
	if src == dst {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return fail(ExitFail, "fs", "%v", err)
	}
	if err := os.Rename(src, dst); err != nil {
		return fail(ExitFail, "fs", "%v", err)
	}
	stampTaken(dst, ack)
	return nil
}

// ResolveTeam finds an indexed team by name or ID.
func ResolveTeam(ref string) (*Project, error) {
	if filepath.IsAbs(ref) {
		return FindProject(ref)
	}
	var hits []*Project
	for _, p := range IndexedProjects() {
		t, _ := p.Team()
		if t.ID == ref || strings.EqualFold(t.Name, ref) {
			hits = append(hits, p)
		}
	}
	switch len(hits) {
	case 0:
		return nil, fail(ExitFail, "not_found", "no team %q on this host (sunstack teams lists them)", ref)
	case 1:
		return hits[0], nil
	}
	var roots []string
	for _, h := range hits {
		roots = append(roots, h.Root)
	}
	return nil, fail(ExitUsage, "ambiguous", "%s matches several teams on this host (%s), for example two checkouts of one repo; address the session by its tmux pane or session ID instead (sunstack org --by host)", ref, strings.Join(roots, ", "))
}

// TeamLabel is how a sender in this team is named to another team.
func (p *Project) TeamLabel(id string) string {
	t, _ := p.Team()
	// A message header treats # as a comment, so keep it out of the name.
	return fmt.Sprintf("%s/%s", strings.ReplaceAll(t.Name, "#", "-"), id)
}

// VerifySender checks that token is a live claim on id, for a message sent
// as that agent to another team or a session.
func (p *Project) VerifySender(id, token string) error {
	claims, err := p.Claims(id)
	if err != nil {
		return err
	}
	if findToken(claims, token) == nil {
		return fail(ExitClaim, "token", "sending as %s needs this session's --token", id)
	}
	return nil
}

// DuplicateSessions maps each CLI session ID seen in more than one live pane
// to those panes (§34.1).
func DuplicateSessions(all []*HostSession) map[string][]string {
	panes := map[string][]string{}
	for _, s := range all {
		if s.SessionID != "" && s.Pane != "" {
			panes[s.SessionID] = append(panes[s.SessionID], s.Pane)
		}
	}
	for id, ps := range panes {
		if len(ps) < 2 {
			delete(panes, id)
		}
	}
	return panes
}

// dupNote says a session runs in more than one pane.
func dupNote(sid string, panes []string) string {
	return fmt.Sprintf("session %s runs in panes %s: close one", sid, strings.Join(panes, ", "))
}

// DuplicateChecks warns about each CLI session running in more than one
// pane: nudges, clean and recovery skip it until one is closed (§34.1).
func DuplicateChecks() []Check {
	all, _ := ScanSessions()
	var out []Check
	for sid, panes := range DuplicateSessions(all) {
		out = append(out, Check{Level: "warn", Area: "sessions", Msg: dupNote(sid, panes),
			Fix: "close the older pane's CLI; nudges, clean and identity recovery skip this session until then"})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Msg < out[j].Msg })
	return out
}
