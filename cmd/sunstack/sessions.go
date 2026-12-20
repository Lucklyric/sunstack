package main

import (
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
	"github.com/Lucklyric/sunstack/internal/hub"
)

// sessionsLimit is how many rows sunstack sessions prints unless --limit
// says otherwise.
const sessionsLimit = 50

// refusal prints what a refused session command adds to its reason code:
// the JSON form, and for ambiguous the sessions that fit, as rows. The core
// picks none of them.
func refusal(out io.Writer, err error, asJSON bool) {
	e, ok := err.(*core.Error)
	if !ok {
		return
	}
	if asJSON {
		v := map[string]any{"schema": 1, "reason": e.Reason, "message": e.Msg}
		if len(e.Candidates) > 0 {
			v["candidates"] = e.Candidates
		}
		_ = json.NewEncoder(out).Encode(v)
		return
	}
	for _, c := range e.Candidates {
		state := c.State
		if c.Reason != "" {
			state += " (" + c.Reason + ")"
		}
		fmt.Fprintln(out, core.VisibleControls(fmt.Sprintf("  %-12s %-6s %s  %s  %s  %s", state, c.Tool, c.LastActive, c.ID, c.Folder, c.Name)))
	}
}

// sessionsCommand is sunstack sessions: every Claude Code and Codex session
// the CLIs' records hold on this host, as minimal rows, read only.
func sessionsCommand(rest []string, out io.Writer) (err error) {
	defer func() { refusal(out, err, slices.Contains(rest, "--json")) }()
	a, err := parse(rest, "state since days host folder tool origin team limit", "json no-team archived detail reach")
	if err != nil {
		return err
	}
	if err = a.atMost(0, "sessions"); err != nil {
		return err
	}
	bad := func(format string, v ...any) error {
		return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: fmt.Sprintf(format, v...)}
	}
	f := core.SessionFilter{Host: a.flags["host"], Folder: a.flags["folder"], Tool: a.flags["tool"], Origin: a.flags["origin"], Team: a.flags["team"], NoTeam: a.has("no-team"), Archived: a.has("archived"), Detail: a.has("detail"), Reach: a.has("reach"), Limit: sessionsLimit}
	if a.has("state") {
		for _, s := range strings.Split(a.flags["state"], ",") {
			if !slices.ContainsFunc(core.SessionStates, func(r [2]string) bool { return r[0] == s }) {
				return bad("--state takes pending, active, idle, not_running or unknown, separated by commas")
			}
			f.States = append(f.States, s)
		}
	}
	if f.Tool != "" && f.Tool != "claude" && f.Tool != "codex" {
		return bad("--tool takes claude or codex")
	}
	if f.Origin != "" && f.Origin != "cli" && f.Origin != "app" && f.Origin != "exec" {
		return bad("--origin takes cli, app or exec")
	}
	if f.Team != "" && f.NoTeam {
		return bad("--team and --no-team do not go together")
	}
	if a.has("since") && a.has("days") {
		return bad("--since and --days do not go together")
	}
	if a.has("days") {
		days, e := strconv.Atoi(a.flags["days"])
		if e != nil || days < 1 || days > 36500 {
			return bad("--days takes a positive number of days")
		}
		f.Since = time.Now().UTC().AddDate(0, 0, -days)
	}
	if raw := a.flags["since"]; a.has("since") {
		t, e := time.Parse(time.RFC3339, raw)
		if e != nil {
			t, e = time.Parse("2006-01-02", raw)
		}
		if e != nil {
			return bad("--since takes a UTC date (2026-12-01) or an RFC 3339 time")
		}
		f.Since = t
	}
	if a.has("limit") {
		n, e := strconv.Atoi(a.flags["limit"])
		if e != nil || n < 0 {
			return bad("--limit takes a number of rows, or 0 for all")
		}
		f.Limit = n
	}
	// One interface for every host: --host names another host of the org,
	// or all. Its rows are the same objects, told apart by the host field.
	host, limit := f.Host, f.Limit
	f.Host = ""
	local := host == "" || host == "all" || host == core.LocalHostName()
	var others []string
	switch {
	case host == "all":
		others = hub.OtherHosts()
	case !local:
		if _, _, ok := hub.HostID(host); !ok {
			return &core.Error{Code: core.ExitFail, Reason: "no_host", Msg: fmt.Sprintf("no host %s in this host's org (sunstack org lists the hosts)", host)}
		}
		others = []string{host}
	}
	if len(others) > 0 && f.Folder != "" && !filepath.IsAbs(f.Folder) {
		// Another host cannot resolve a path relative to this folder.
		if abs, err := filepath.Abs(f.Folder); err == nil {
			f.Folder = abs
		}
	}
	list := &core.SessionList{Schema: 1, Host: core.LocalHostName(), At: time.Now().UTC().Format("2006-01-02T15:04:05Z"), Sessions: []*core.Session{}, OthersOnly: !local}
	if local {
		own := f
		if len(others) > 0 {
			own.Limit, own.Detail, own.Reach = 0, false, false // cut once, after the hosts are merged; details only for the rows shown
		}
		if list, err = core.ListSessions(own); err != nil {
			return err
		}
	}
	for _, name := range others {
		f.Limit = limit
		// Read only, so an agent session may ask too, within what the other
		// host granted.
		answer, err := hub.Sessions(name, f)
		if err == nil {
			src := core.HostSource{Host: name, Source: "answer"}
			if f.Detail && !slices.Contains(answer.Honors, "detail") {
				src.Missing = append(src.Missing, "detail")
			}
			if (f.Reach || f.Detail) && !slices.Contains(answer.Honors, "reach") {
				src.Missing = append(src.Missing, "reach")
			}
			for _, s := range answer.Sessions {
				s.Host = name
			}
			list.Sessions = append(list.Sessions, answer.Sessions...)
			list.Total, list.Matched, list.Cut = list.Total+answer.Total, list.Matched+answer.Matched, list.Cut+answer.Cut
			list.Archived += answer.Archived
			list.Hosts = append(list.Hosts, src)
			continue
		}
		reason := hub.AskReason(err)
		rows, total, src := hub.SnapshotSessions(name, f, reason)
		list.Sessions = append(list.Sessions, rows...)
		list.Total, list.Matched = list.Total+total, list.Matched+len(rows)
		list.Hosts = append(list.Hosts, src)
	}
	if len(others) > 0 {
		core.SortSessions(list.Sessions)
		if limit > 0 && len(list.Sessions) > limit {
			list.Cut += len(list.Sessions) - limit
			list.Sessions = list.Sessions[:limit]
		}
		if f.Detail && local {
			core.FillDetail(list.Sessions) // this host's rows among them; another host's carry theirs
		}
		if (f.Reach || f.Detail) && local {
			core.FillReach(list.Sessions)
		}
	}
	if a.has("json") {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(list)
	}
	fmt.Fprint(out, core.VisibleControls(list.Text()))
	return nil
}

// sessionCommand is sunstack session <id>: one session's facts, or with
// --chat its recent prompts and replies, or with --transcript a range of
// them. Read only.
func sessionCommand(rest []string, out io.Writer) (err error) {
	defer func() { refusal(out, err, slices.Contains(rest, "--json")) }()
	a, err := parse(rest, "turns from to", "json chat transcript prompts")
	if err != nil {
		return err
	}
	bad := func(format string, v ...any) error {
		return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: fmt.Sprintf(format, v...)}
	}
	if len(a.pos) != 1 || a.pos[0] == "" {
		return bad("usage: sunstack session <id> [--prompts | --chat [--turns N] | --transcript [--from N] [--to M]] [--json]")
	}
	num := func(flag string, lo, hi, unset int) (int, error) {
		if !a.has(flag) {
			return unset, nil
		}
		n, e := strconv.Atoi(a.flags[flag])
		if e != nil || n < lo || n > hi {
			return 0, bad("--%s takes a number from %d to %d", flag, lo, hi)
		}
		return n, nil
	}
	emit := func(v any) error {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(v)
	}
	turns := func(t *core.SessionTurns) error {
		if a.has("json") {
			return emit(t)
		}
		if t.Total > 0 {
			fmt.Fprintf(out, "entries %d to %d of %d\n\n", t.From, t.To, t.Total)
		}
		if len(t.Turns) == 0 {
			fmt.Fprintf(out, "no conversation recorded for %s\n", t.SessionID)
		}
		for i, turn := range t.Turns {
			if i > 0 {
				fmt.Fprintln(out)
			}
			text := core.VisibleControls(turn.Text)
			if turn.Role == "user" {
				text = "› " + strings.ReplaceAll(text, "\n", "\n  ")
			}
			fmt.Fprintln(out, text)
		}
		return nil
	}
	// <host>:<id> reads a session on another host of the org, through the
	// hub. Read only, so an agent session may ask too.
	ref := a.pos[0]
	remote := ""
	if h, r, ok := hub.SplitAddress(ref); ok && h != core.LocalHostName() {
		remote, ref = h, r
	} else if ok {
		ref = r
	}
	switch {
	case a.has("prompts") && (a.has("chat") || a.has("transcript")):
		return bad("--prompts goes with the plain facts call")
	case a.has("chat") && a.has("transcript"):
		return bad("--chat and --transcript do not go together")
	case a.has("chat"):
		if a.has("from") || a.has("to") {
			return bad("--from and --to go with --transcript")
		}
		n, err := num("turns", 1, 200, 10)
		if err != nil {
			return err
		}
		var t *core.SessionTurns
		if remote != "" {
			t, err = hub.SessionTurns(remote, "chat", ref, n, 0, 0)
		} else {
			t, err = core.SessionRecent(ref, n)
		}
		if err != nil {
			return err
		}
		return turns(t)
	case a.has("transcript"):
		if a.has("turns") {
			return bad("--turns goes with --chat")
		}
		from, err := num("from", 1, 1<<30, 0)
		if err != nil {
			return err
		}
		to, err := num("to", 1, 1<<30, 0)
		if err != nil {
			return err
		}
		var t *core.SessionTurns
		if remote != "" {
			t, err = hub.SessionTurns(remote, "transcript", ref, 0, from, to)
		} else {
			t, err = core.SessionRange(ref, from, to)
		}
		if err != nil {
			return err
		}
		return turns(t)
	case a.has("turns") || a.has("from") || a.has("to"):
		return bad("--turns goes with --chat; --from and --to go with --transcript")
	}
	var d *core.SessionDetail
	if remote != "" {
		if d, err = hub.Session(remote, ref, a.has("prompts")); err == nil {
			d.Host = remote
		}
	} else {
		d, err = core.SessionFacts(ref, a.has("prompts"))
	}
	if err != nil {
		return err
	}
	if a.has("json") {
		return emit(d)
	}
	var b strings.Builder
	row := func(k, v string) {
		if v != "" {
			fmt.Fprintf(&b, "%-12s %s\n", k, v)
		}
	}
	state := d.State
	if d.Reason != "" {
		state += " (" + d.Reason + ")"
	}
	row("id", d.ID)
	row("tool", d.Tool+", started from "+d.Origin)
	row("host", d.Host)
	row("folder", d.Folder)
	row("state", state)
	row("last active", d.LastActive)
	reach := d.Reach
	if d.ReachReason != "" && d.Reach != "resume" {
		reach += " (" + d.ReachReason + ")"
	}
	if d.ReachFix != "" {
		reach += ": " + d.ReachFix
	}
	row("reach", reach)
	row("name", d.Name)
	row("title", d.Title)
	row("team", d.Team)
	row("agent", d.Agent)
	if d.Pane != "" {
		pane := d.Pane + " " + d.Where
		switch d.PaneProof {
		case "screen":
			pane += " (by its screen)"
		case "stated":
			pane += " (stated, not verified)"
		}
		row("pane", pane)
	} else {
		row("pane", "none ("+d.PaneReason+")")
	}
	row("launcher", d.Launcher)
	row("model", d.Model)
	record := fmt.Sprintf("%s (%d bytes", d.Record, d.Bytes)
	if d.Prompts != nil {
		record += fmt.Sprintf(", %d prompts", *d.Prompts)
	}
	if d.Archived {
		record += ", archived"
	}
	row("record", record+")")
	row("resume", d.Resume)
	if len(d.Subagents) > 0 {
		fmt.Fprintf(&b, "subagents    %d\n", len(d.Subagents))
		for _, s := range d.Subagents {
			fmt.Fprintf(&b, "  %s  %s  %s\n", s.State, s.LastActive, s.ID)
		}
	}
	fmt.Fprint(out, core.VisibleControls(b.String()))
	return nil
}

// pairCommand is sunstack pair: an agent or the user states which thread a
// Codex pane shows, when no evidence decides it.
func pairCommand(rest []string, out io.Writer) (err error) {
	defer func() { refusal(out, err, slices.Contains(rest, "--json")) }()
	a, err := parse(rest, "", "json clear")
	if err != nil {
		return err
	}
	usage := &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "usage: sunstack pair <pane> <thread id> [--json], or sunstack pair <pane> --clear"}
	if len(a.pos) < 1 || !strings.HasPrefix(a.pos[0], "%") || a.has("clear") != (len(a.pos) == 1) || len(a.pos) > 2 {
		return usage
	}
	var res *core.PairResult
	if a.has("clear") {
		res, err = core.ClearPairing(tmuxSocket(), a.pos[0])
	} else {
		by := "user"
		if tool, session := detectTool(); session != "" {
			by = tool + " session " + session
		}
		res, err = core.StatePairing(tmuxSocket(), a.pos[0], a.pos[1], by)
	}
	if err != nil {
		return err
	}
	if a.has("json") {
		return json.NewEncoder(out).Encode(res)
	}
	if res.Cleared {
		fmt.Fprintf(out, "sunstack: the pairing stated for pane %s is removed\n", res.Pane)
		return nil
	}
	fmt.Fprintf(out, "sunstack: pane %s is stated to show thread %s (by %s). It is shown as stated, not verified, and is dropped when that CLI exits or a screen contradicts it\n", res.Pane, res.SessionID, res.By)
	return nil
}
