package core

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

// sunstack review: the grant log and the operation log read together. It
// states what does not fit and judges nothing. A rule that cannot be checked
// says so, so an empty answer means what it says.

// Finding is one thing that does not fit, or with Info one worth knowing.
type Finding struct {
	Rule    string `json:"rule"` // see ReviewRules
	Info    bool   `json:"info,omitempty"`
	Host    string `json:"host"` // whose log says it
	At      string `json:"at"`
	OpID    string `json:"op_id,omitempty"`
	By      string `json:"by"` // user, or the session's CLI and ID
	Op      string `json:"op,omitempty"`
	Target  string `json:"target,omitempty"` // <host>:<target>
	Count   int    `json:"count,omitempty"`
	Message string `json:"message"`
}

// ReviewRules are the rules, in the order of the help.
var ReviewRules = [][2]string{
	{"no_grant", "an agent asked another host for an operation, and no grant in this host's log stands behind it"},
	{"outside_grant", "the grant it names was given to another session, or does not cover that kind or target"},
	{"after_end", "it was asked after its grant had ended, by this host's clock"},
	{"one_sided", "one of the two hosts has the operation as done and the other has no line of it"},
	{"refused_often", "5 or more refusals of one caller within an hour"},
	{"burst", "information: more than 20 operations, or more than 5 targets, of one caller within a minute"},
	{"direct_tmux", "information: a tmux command that was not Sunstack's typed into or closed a pane that held a session; tmux does not say whose it was"},
}

// OpRefusals are the results of an operation this host does not let the
// asking host ask for.
var OpRefusals = []string{"restricted", "untrusted", "not_member"}

const (
	burstOps, burstTargets = 20, 5
	refusedOften           = 5
	endGrace               = 5 * time.Second // between a grant's check and the operation's line
)

// Review is one host's part.
type Review struct {
	Host string `json:"host"`
	Ops  OpLog  `json:"ops"`
	// GrantLog says from when on the grant log is whole, or why it cannot be
	// read: then the grant rules were not checked (Unchecked counts).
	GrantStarts string    `json:"grant_log_starts,omitempty"`
	GrantReason string    `json:"grant_log_reason,omitempty"`
	Unchecked   int       `json:"grants_not_checked,omitempty"` // operations older than the grant log
	Findings    []Finding `json:"findings"`
}

// ReviewHere reviews this host's own logs since a time.
func ReviewHere(since time.Time) *Review {
	r := &Review{Host: localHostName(), Ops: ReadOpLog(since), Findings: []Finding{}}
	lines, err := readGrantLog()
	if os.IsNotExist(err) {
		err = nil // no grant was ever given or refused here
	}
	if err != nil {
		r.GrantReason = "unreadable"
	}
	given, ended := map[string]grantLine{}, map[string]string{}
	for _, l := range lines {
		if r.GrantStarts == "" || l.At < r.GrantStarts {
			r.GrantStarts = l.At
		}
		switch l.Event {
		case "given":
			given[l.Grant] = l
		case "ended":
			ended[l.Grant] = l.At
		}
	}
	_, rotated := os.Stat(filepath.Join(filepath.Dir(GrantLogPath()), "grants.1.jsonl"))
	var refusals []OpLine
	for _, l := range lines {
		if at := parseTime(l.At); l.Event == "refused" && !at.Before(since) {
			refusals = append(refusals, OpLine{At: l.At, FromHost: r.Host, By: "agent", Session: l.Session})
		}
	}
	for _, l := range r.Ops.Lines {
		if l.Event == "end" && l.Side == "ran" && slices.Contains(OpRefusals, l.Result) {
			refusals = append(refusals, l)
		}
		if l.Event != "begin" || l.Side != "asked" && l.Side != "here" || l.byUser() && l.Basis == "user" || l.Basis == "reply" || l.Basis == "own" || l.Basis == "started" || err != nil {
			continue
		}
		id, named := strings.CutPrefix(l.Basis, "grant:")
		g, ok := given[id]
		switch {
		case !named || id == "":
			r.add("no_grant", l, "the log names no grant for it")
		case !ok && rotated == nil && l.At < r.GrantStarts:
			r.Unchecked++ // log_starts_later: its line may have been in a file that is gone
		case !ok:
			r.add("no_grant", l, "grant "+id+" is not in the grant log")
		case g.Session != l.Session:
			r.add("outside_grant", l, "grant "+id+" was given to another session")
		case !coversOp(g, l):
			r.add("outside_grant", l, "grant "+id+" covers "+g.Kind+" on "+g.Target)
		default:
			end := ended[id]
			if rec := loadGrant(id); rec != nil && (end == "" || rec.Until < end) {
				end = rec.Until // its time was over before anyone looked
			}
			if t := parseTime(end); end != "" && parseTime(l.At).After(t.Add(endGrace)) {
				r.add("after_end", l, "grant "+id+" had ended at "+end)
			}
		}
	}
	r.direct()
	r.crowds(refusals)
	return r
}

// direct adds one information for each session and operation of direct tmux
// commands.
func (r *Review) direct() {
	at := map[string]int{}
	for _, l := range r.Ops.Lines {
		if l.Event != directTmux {
			continue
		}
		target := l.Session
		if target == "" {
			target = "pane " + l.Pane
		}
		n := int(max(l.Count, 1))
		if i, ok := at[l.Op+target+l.Reason]; ok {
			r.Findings[i].Count += n
			continue
		}
		at[l.Op+target+l.Reason] = len(r.Findings)
		first := l.First
		if first == "" {
			first = l.At
		}
		r.Findings = append(r.Findings, Finding{Rule: "direct_tmux", Info: true, Host: r.Host, At: first, By: "not_told", Op: l.Op, Target: r.Host + ":" + target, Count: n})
	}
	for i := range r.Findings {
		if f := &r.Findings[i]; f.Rule == "direct_tmux" {
			f.Message = "closed with tmux itself"
			if f.Op == "input" {
				f.Message = fmt.Sprintf("%d input(s) sent with tmux itself", f.Count)
			}
		}
	}
}

func parseTime(s string) time.Time { t, _ := time.Parse(time.RFC3339, s); return t }

// coversOp says whether the grant a log line gives covers an operation, by
// the same rule that the command checked.
func coversOp(g grantLine, l OpLine) bool {
	need := map[string]string{"send": "send", "resume": "resume", "close": "resume", "run": "run"}[l.Op]
	if need == "" && PaneOps[l.Op] == "layout" {
		need = "layout"
	}
	if l.Op == "close" && !IsSessionID(l.Target) { // of a pane it made
		need = "layout"
		if strings.Contains(","+g.Kind+",", ",run,") {
			need = "run"
		}
	}
	if l.Side == "here" {
		// What it was for is a pane, which the log does not place. The grant
		// covered it when it was used, or it did not run.
		return need != "" && strings.Contains(","+g.Kind+",", ","+need+",")
	}
	if need == "" || !strings.Contains(","+g.Kind+",", ","+need+",") {
		return false
	}
	t := GrantTarget{Host: l.Host}
	if IsSessionID(l.Target) {
		t.Session = l.Target
	}
	return (&Grant{Targets: strings.Fields(g.Target)}).covers(t)
}

// byUser: the user, in a terminal or in the web app.
func (l OpLine) byUser() bool { return l.By == "user" || strings.HasPrefix(l.By, "web:") }

func (l OpLine) caller() string {
	switch {
	case l.By != "agent" && l.By != "agent:unknown":
		return l.By
	case l.Session == "":
		return strings.TrimSpace(l.Tool + " " + l.By)
	}
	return strings.TrimSpace(l.Tool + " session " + l.Session)
}

func (r *Review) add(rule string, l OpLine, message string) *Finding {
	by := l.caller()
	if !strings.EqualFold(l.FromHost, r.Host) {
		by += " on " + l.FromHost
	}
	r.Findings = append(r.Findings, Finding{Rule: rule, Host: r.Host, At: l.At, OpID: l.OpID, By: by, Op: l.Op, Target: l.Host + ":" + l.Target, Message: message})
	return &r.Findings[len(r.Findings)-1]
}

// OneSided adds a finding for an operation that one of two logs lacks.
func (r *Review) OneSided(l OpLine, other string) {
	r.add("one_sided", l, other+" has no line of it")
}

// crowds adds burst and refused_often, one finding for each caller: its
// densest minute, or hour.
func (r *Review) crowds(refusals []OpLine) {
	by := func(ls []OpLine, keep func(OpLine) bool) map[string][]OpLine {
		out := map[string][]OpLine{}
		for _, l := range ls {
			if keep(l) {
				k := l.Side + "|" + l.FromHost + "|" + l.caller()
				out[k] = append(out[k], l)
			}
		}
		return out
	}
	for _, ls := range by(r.Ops.Lines, func(l OpLine) bool {
		return l.Event == "begin" && !(l.Side == "here" && l.byUser()) // the user's own windows: no news
	}) {
		n, targets, first := densest(ls, time.Minute)
		if n > burstOps || targets > burstTargets {
			f := r.add("burst", first, fmt.Sprintf("%d operations on %d targets within a minute", n, targets))
			f.Info, f.Count, f.OpID, f.Op, f.Target = true, n, "", "", ""
		}
	}
	for _, ls := range by(refusals, func(OpLine) bool { return true }) {
		if n, _, first := densest(ls, time.Hour); n >= refusedOften {
			f := r.add("refused_often", first, fmt.Sprintf("%d refusals within an hour", n))
			f.Count, f.OpID, f.Op, f.Target = n, "", "", ""
		}
	}
	sort.SliceStable(r.Findings, func(i, j int) bool { return r.Findings[i].At < r.Findings[j].At })
}

// densest finds the window with the most lines: how many, on how many
// targets, and its first line.
func densest(ls []OpLine, window time.Duration) (n, targets int, first OpLine) {
	sort.SliceStable(ls, func(i, j int) bool { return ls[i].At < ls[j].At })
	for i, l := range ls {
		seen, k := map[string]bool{}, 0
		for _, m := range ls[i:] {
			if parseTime(m.At).Sub(parseTime(l.At)) > window {
				break
			}
			seen[m.Host+":"+m.Target], k = true, k+1
		}
		if k > n || len(seen) > targets {
			n, targets, first = max(n, k), max(targets, len(seen)), l
		}
	}
	return n, targets, first
}
