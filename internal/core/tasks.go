package core

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The delegation ledger (§17.2), derived from messages, never stored: a task
// or a question (§33) is open until a done message replies to it. A task from the user or
// another team, whose reply cannot land in this team, is also closed once
// its recipient acks it.

// openDays is how long a task may stay open before the board flags it.
const openDays = 3

// TaskInfo is one task message and what came of it.
type TaskInfo struct {
	ID, Type, From, To, Session, At, Goal, Follows string // Type: task or question
	FromSession                                    string // the CLI session that sent it, for one with no agent
	State                                          string // pending, taken, acked
	Returned                                       string // "<label> <time>" when put back unfinished (§31)
	Replies                                        []TaskReply
	Open                                           bool
}

// TaskReply is a done message answering a task.
type TaskReply struct {
	ID, At   string
	Verified bool   // it carries a verified: line
	Rev      string // the commit its verified: line names after @ (§33)
	mod      time.Time
}

// allMessages reads every message of the team: pending, taken and archived.
func (p *Project) allMessages() []*Message {
	l := p.once
	if l == nil {
		return p.messagesNow()
	}
	if !l.has.messages {
		l.messages, l.has.messages = p.messagesNow(), true
	}
	return l.messages
}

func (p *Project) messagesNow() []*Message {
	var out []*Message
	read := func(dir, state string) {
		for _, n := range dirNames(dir) {
			if !strings.HasSuffix(n, ".md") {
				continue
			}
			f := filepath.Join(dir, n)
			if m, st := messagesRead.at(f, func() *Message { return readMessage(f) }); m != nil {
				one := *m
				m := &one
				m.State = state
				if state == "taken" {
					m.takenBy = filepath.Base(dir)
				}
				if st != nil {
					m.mod = st.ModTime()
				}
				out = append(out, m)
			}
		}
	}
	ids, _ := os.ReadDir(p.local("inbox"))
	for _, d := range ids {
		if !d.IsDir() {
			continue
		}
		read(p.inboxDir(d.Name()), "pending")
		tokens, _ := os.ReadDir(p.local("inbox", d.Name(), ".taken"))
		for _, tk := range tokens {
			read(p.local("inbox", d.Name(), ".taken", tk.Name()), "taken")
		}
	}
	read(p.messageArchive(), "acked")
	return out
}

// messagesRead: a message does not change, and the connector reads them all
// at every look.
var messagesRead fileMemo[*Message]

// told is what the task list takes from a message's body.
type told struct {
	goal, rev string
	verified  bool
}

func readMessage(path string) *Message {
	m, _ := parseMessage(path)
	if m == nil {
		return nil
	}
	m.told = told{rev: verifiedRev(m.Body), verified: hasVerifiedLine(m.Body)}
	if m.Type != "question" {
		m.told.goal = BriefGoal(m.Body)
		return m
	}
	for _, l := range strings.Split(m.Body, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			m.told.goal = l // its first line stands in for the Goal
			break
		}
	}
	return m
}

// findMessage finds one message of the team by ID, wherever it is.
func (p *Project) findMessage(id string) *Message {
	for _, m := range p.allMessages() {
		if m.ID == id {
			return m
		}
	}
	return nil
}

// Tasks lists every task message with its replies, oldest first.
func (p *Project) Tasks() []*TaskInfo {
	msgs := p.allMessages()
	// A reply counts only when it comes from the agent the task went to.
	to := map[string]string{}
	for _, m := range msgs {
		if ledgerType(m.Type) {
			to[m.ID] = m.To
		}
	}
	kind, sender, senderSession := map[string]string{}, map[string]string{}, map[string]string{}
	for _, m := range msgs {
		if ledgerType(m.Type) {
			kind[m.ID], sender[m.ID], senderSession[m.ID] = m.Type, m.From, m.FromSession
		}
	}
	replies := map[string][]TaskReply{}
	for _, m := range msgs {
		if m.ReplyTo == "" || to[m.ReplyTo] == "" {
			continue
		}
		// A task closes on a done from its recipient. A question closes on a
		// done or fyi from its recipient (an answer, however it came), or
		// from its sender (withdrawn) (§33, v0.17.1).
		ok := m.Type == "done" && m.From == to[m.ReplyTo]
		if kind[m.ReplyTo] == "question" {
			ok = (m.Type == "done" || m.Type == "fyi") && (m.From == to[m.ReplyTo] || SameSender(m.From, m.FromSession, sender[m.ReplyTo], senderSession[m.ReplyTo]))
		}
		if ok {
			replies[m.ReplyTo] = append(replies[m.ReplyTo], TaskReply{ID: m.ID, At: m.At, Verified: m.told.verified, Rev: m.told.rev, mod: m.mod})
		}
	}
	for id := range replies {
		// Oldest first, wherever stored: by the second in the ID, then by the
		// file's time, which a move to the archive keeps.
		rs := replies[id]
		sort.Slice(rs, func(i, j int) bool {
			if a, b := idSecond(rs[i].ID), idSecond(rs[j].ID); a != b {
				return a < b
			}
			return rs[i].mod.Before(rs[j].mod)
		})
	}
	var out []*TaskInfo
	for _, m := range msgs {
		if !ledgerType(m.Type) {
			continue
		}
		t := &TaskInfo{ID: m.ID, Type: m.Type, From: m.From, To: m.To, Session: m.Session, FromSession: m.FromSession, At: m.At, Follows: m.Follows, State: m.State, Returned: m.Returned, Replies: replies[m.ID], Goal: m.told.goal}
		ownSender := p.HasAgent(m.From)
		t.Open = len(t.Replies) == 0 && (ownSender || m.State != "acked")
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Ago is the time since an RFC 3339 moment, in minutes, hours or days.
func Ago(at string) string {
	t, err := time.Parse(time.RFC3339, at)
	if err != nil {
		return "some time"
	}
	switch d := time.Since(t); {
	case d < 2*time.Hour:
		return fmt.Sprintf("%d minutes", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d hours", int(d.Hours()))
	default:
		return fmt.Sprintf("%d days", int(d.Hours()/24))
	}
}

// idSecond is the time part of a message ID (its first 16 characters).
func idSecond(id string) string {
	if len(id) < 16 {
		return id
	}
	return id[:16]
}

// taskFindings flags tasks open too long, and chains that failed twice.
func (p *Project) taskFindings(today time.Time) []Issue {
	var out []Issue
	// A returned handoff has no ledger entry; it is flagged while it waits.
	for _, m := range p.allMessages() {
		if m.Type == "handoff" && m.State == "pending" && m.Returned != "" {
			owner := m.From
			if !p.HasAgent(owner) {
				owner = "user"
			}
			label, at := m.ReturnedBy()
			out = append(out, Issue{"blocked", owner, fmt.Sprintf("handoff %s from %s to %s was returned unfinished by %s %s ago; nobody has it", m.ID, m.From, m.To, label, Ago(at)),
				m.From + " judges whether it still holds: leave it for " + m.To + ", send it again, or tell " + m.To + " it is no longer needed"})
		}
	}
	tasks := p.Tasks()
	byID := map[string]*TaskInfo{}
	followed := map[string]bool{}
	for _, t := range tasks {
		byID[t.ID] = t
		if t.Follows != "" {
			followed[t.Follows] = true
		}
	}
	for _, t := range tasks {
		owner := t.From
		if !p.HasAgent(owner) {
			owner = "user"
		}
		if at, err := time.Parse("2006-01-02T15:04:05Z", t.At); err == nil && t.Open && today.Sub(at) > openDays*24*time.Hour {
			out = append(out, Issue{"blocked", owner, fmt.Sprintf("%s %s from %s to %s has been open since %s", t.Type, t.ID, t.From, t.To, at.Format("2006-01-02")),
				"sunstack tasks; check progress read-only (org --by agent, peek), never ask \"are you done?\""})
		}
		if t.Type != "task" {
			continue // returns and failed rounds are about tasks
		}
		if t.Open && t.State == "pending" && t.Returned != "" {
			label, at := (&Message{Returned: t.Returned}).ReturnedBy()
			out = append(out, Issue{"blocked", owner, fmt.Sprintf("task %s from %s to %s was returned unfinished by %s %s ago; nobody has it", t.ID, t.From, t.To, label, Ago(at)),
				t.From + " judges whether it still holds: leave it for " + t.To + ", re-send it (--follows or --replaces), or tell " + t.To + " it is no longer needed"})
		}
		if followed[t.ID] {
			continue // judged at the end of its chain
		}
		// A round failed when its latest reply carries no verified: line.
		failed := 0
		seen := map[string]bool{}
		for c := t; c != nil && !seen[c.ID]; c = byID[c.Follows] {
			seen[c.ID] = true
			if n := len(c.Replies); n > 0 && !c.Replies[n-1].Verified {
				failed++
			}
			if c.Follows == "" {
				break
			}
		}
		lastOK := len(t.Replies) > 0 && t.Replies[len(t.Replies)-1].Verified
		if failed >= 2 && !lastOK {
			out = append(out, Issue{"user", owner, fmt.Sprintf("task %s from %s to %s failed twice (replies without verified:); send no third round", t.ID, t.From, t.To),
				owner + " makes it an ask to the user (save skill)"})
		}
	}
	return out
}

// TaskRow is one row of sunstack tasks: what the text prints and --json
// gives.
type TaskRow struct {
	ID      string         `json:"id"`
	Type    string         `json:"type"` // task or question
	From    string         `json:"from"`
	To      string         `json:"to"`    // the session it went to, else the agent
	State   string         `json:"state"` // pending, taken, acked, returned by <label> <age> ago, or closed
	Since   string         `json:"since"` // the day it was sent
	Goal    string         `json:"goal,omitempty"`
	Follows string         `json:"follows,omitempty"`
	Replies []TaskRowReply `json:"replies,omitempty"`
}

// TaskRowReply is a done reply to a task row.
type TaskRowReply struct {
	ID       string `json:"id"`
	Status   string `json:"status"` // as the text prints it: done with verified:, answered, …
	Verified bool   `json:"verified"`
	Rev      string `json:"rev,omitempty"`
}

// TaskRows lists the delegation ledger's rows: open ones, or all; from one
// sender; of one type.
func (p *Project) TaskRows(all bool, from, typ string) []TaskRow {
	var rows []TaskRow
	since := map[string]string{} // one git call per commit, however many replies name it
	for _, t := range p.Tasks() {
		if (!all && !t.Open) || (from != "" && t.From != from) || (typ != "" && t.Type != typ) {
			continue
		}
		to := t.To
		if t.Session != "" {
			to = t.Session
		}
		state := t.State
		if !t.Open {
			state = "closed"
		} else if t.State == "pending" && t.Returned != "" {
			label, at := (&Message{Returned: t.Returned}).ReturnedBy()
			state = "returned by " + label + " " + Ago(at) + " ago"
		}
		row := TaskRow{ID: t.ID, Type: t.Type, From: t.From, To: to, State: state, Since: strings.SplitN(t.At, "T", 2)[0], Goal: t.Goal, Follows: t.Follows}
		for _, r := range t.Replies {
			v := "done with verified:"
			if !r.Verified {
				v = "done without verified:"
			} else if r.Rev != "" {
				v = "done, verified @ " + r.Rev
				c, seen := since[r.Rev]
				if !seen {
					if n, ok := p.commitsSince(r.Rev); ok {
						c = fmt.Sprintf(", %d commits since", n)
					}
					since[r.Rev] = c
				}
				v += c
			}
			if t.Type == "question" {
				v = "answered"
			}
			row.Replies = append(row.Replies, TaskRowReply{ID: r.ID, Status: v, Verified: r.Verified, Rev: r.Rev})
		}
		rows = append(rows, row)
	}
	return rows
}

// TasksText prints the rows of TaskRows.
func (p *Project) TasksText(all bool, from, typ string) string {
	var b strings.Builder
	rows := p.TaskRows(all, from, typ)
	for _, t := range rows {
		kind := ""
		if t.Type == "question" {
			kind = "question  "
		}
		fmt.Fprintf(&b, "%s  %s%s -> %s  %s  since %s\n", t.ID, kind, t.From, t.To, t.State, t.Since)
		if t.Goal != "" {
			fmt.Fprintf(&b, "    %s\n", t.Goal)
		}
		if t.Follows != "" {
			fmt.Fprintf(&b, "    follows %s\n", t.Follows)
		}
		for _, r := range t.Replies {
			fmt.Fprintf(&b, "    reply %s: %s\n", r.ID, r.Status)
		}
	}
	if len(rows) == 0 {
		if all {
			return "no tasks\n"
		}
		return "no open tasks\n"
	}
	return b.String()
}

// checkReplaces accepts --replaces only for an open task that the same
// sender (or the user) sent to the same recipient (§31).
func (p *Project) checkReplaces(o SendOptions, from, to string) error {
	if o.Type != "task" {
		return fail(ExitUsage, "usage", "--replaces is for a task")
	}
	if !msgIDRe.MatchString(o.Replaces) {
		return fail(ExitUsage, "usage", "invalid --replaces message id: %s", o.Replaces)
	}
	for _, t := range p.Tasks() {
		if t.ID != o.Replaces || t.Type != "task" {
			continue
		}
		switch {
		case !t.Open:
			return fail(ExitUsage, "usage", "--replaces: task %s is already closed", t.ID)
		case t.To != to:
			return fail(ExitUsage, "usage", "--replaces: task %s went to %s, not %s", t.ID, t.To, to)
		case from != "user" && t.From != from:
			return fail(ExitUsage, "usage", "--replaces: task %s was sent by %s; only its sender or the user may replace it", t.ID, t.From)
		}
		return nil
	}
	return fail(ExitUsage, "usage", "--replaces: no open task %s in this team", o.Replaces)
}

// followContext quotes an earlier task and its replies for a follow-up
// (§17.4), so the new round carries the whole scope.
func (p *Project) followContext(id string) (string, error) {
	if !msgIDRe.MatchString(id) {
		return "", fail(ExitUsage, "usage", "invalid --follows message id: %s", id)
	}
	prev := p.findMessage(id)
	if prev == nil {
		return "", fail(ExitFail, "not_found", "no message %s in this team", id)
	}
	if prev.Type != "task" {
		return "", fail(ExitUsage, "usage", "--follows names a task; %s is a %s", id, prev.Type)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\nContext: earlier round %s, quoted below\n", id)
	quote := func(text string) {
		for _, l := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
			fmt.Fprintf(&b, "  > %s\n", l)
		}
	}
	quote(prev.Body)
	for _, m := range p.allMessages() {
		if m.Type == "done" && m.ReplyTo == id {
			fmt.Fprintf(&b, "  > reply %s from %s:\n", m.ID, m.From)
			quote(m.Body)
		}
	}
	return b.String(), nil
}

// hasVerifiedLine says whether a reply carries its own verified: line with
// something after it. Quoted lines and "not verified:" do not count.
func hasVerifiedLine(body string) bool {
	for _, l := range strings.Split(body, "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, ">") {
			continue
		}
		l = strings.TrimPrefix(strings.ToLower(l), "(")
		if v, ok := strings.CutPrefix(l, "verified:"); ok && strings.TrimSpace(strings.TrimSuffix(v, ")")) != "" {
			return true
		}
	}
	return false
}

// ledgerType says whether a message type is tracked until a done reply.
func ledgerType(t string) bool { return t == "task" || t == "question" }

var revRe = regexp.MustCompile(`@\s*([0-9a-f]{7,40})\s*\)?\s*$`)

// verifiedRev is the commit a reply's own verified: line ends with, after @;
// an @ inside the check itself (git diff @ <rev>) does not count.
func verifiedRev(body string) string {
	for _, l := range strings.Split(body, "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, ">") {
			continue
		}
		if v, ok := strings.CutPrefix(strings.TrimPrefix(strings.ToLower(l), "("), "verified:"); ok {
			if m := revRe.FindStringSubmatch(v); m != nil {
				return m[1]
			}
		}
	}
	return ""
}

// commitsSince counts the commits after rev that touch the project folder,
// so a parent repo's commits elsewhere do not count.
func (p *Project) commitsSince(rev string) (int, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), gitWait)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", p.Root, "rev-list", "--count", rev+"..HEAD", "--", ".")
	cmd.WaitDelay = gitWait
	out, err := cmd.Output()
	if err != nil {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(out)))
	return n, err == nil
}

// RepliesOnHost lists every message on this host that replies to another:
// in each indexed team (pending, taken, archived) and in the host inboxes
// and their archive. Replies to mail sent to other hosts land in any of them.
func RepliesOnHost() []*Message {
	var out []*Message
	for _, p := range IndexedProjects() {
		for _, m := range p.allMessages() {
			if m.ReplyTo != "" {
				out = append(out, m)
			}
		}
	}
	add := func(dir string) {
		for _, n := range listNames(dir, ".md") {
			if m, err := parseMessage(filepath.Join(dir, n)); err == nil && m.ReplyTo != "" {
				out = append(out, m)
			}
		}
	}
	sids, _ := os.ReadDir(filepath.Join(Home(), "inbox"))
	for _, d := range sids {
		if d.IsDir() && IsSessionID(d.Name()) {
			add(hostInboxDir(d.Name()))
			add(hostTakenDir(d.Name()))
		}
	}
	add(hostArchive())
	return out
}

// RemoteReply says whether m, received from another host, answers a message
// of type typ that was sent there to address to: a done from that recipient,
// or for a question also an fyi (§33, v0.17.1). The recipient is
// <host>:<team>/<id> (a <team>/<id>_<task> address matches its agent), or,
// for a session-ID address, the reply's from_session.
func RemoteReply(m *Message, typ, host, to string) bool {
	if m.Type != "done" && !(typ == "question" && m.Type == "fyi") {
		return false
	}
	want := host + ":" + to
	if IsSessionID(to) {
		// Only that session got it. It replies as user with its from_session,
		// or as the agent it works as, from the same host.
		return m.FromSession == want || strings.HasPrefix(m.From, host+":")
	}
	return m.From == want || strings.HasPrefix(want, m.From+"_")
}

// SameSender says whether a message comes from the sender of another: the
// same agent, or for the user, the same session when the first names one.
func SameSender(from, fromSession, origFrom, origSession string) bool {
	if from != origFrom {
		return false
	}
	user := from == "user" || strings.HasSuffix(from, ":user") // here, or <host>:user
	return origSession == "" || !user || fromSession == origSession
}
