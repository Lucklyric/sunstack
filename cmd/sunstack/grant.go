package main

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
)

// questionTools are the question tools whose pick a hook sees.
var questionTools = map[string]string{"claude": "AskUserQuestion", "codex": "request_user_input_async"}

// grantCommand is sunstack grant: the user's yes to one session for one
// task (core/grant.go). Giving one, and ending another session's, are the
// user's, in a terminal. Viewing is open, and so is --ask, which writes
// nothing and prints the line for the user to run.
func grantCommand(rest []string, out io.Writer) error {
	a, err := parse(rest, "task to kinds for", "ask json all")
	if err != nil {
		return err
	}
	bad := func(format string, v ...any) error {
		return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: fmt.Sprintf(format, v...)}
	}
	list := func(v string) []string {
		var xs []string
		for _, x := range strings.Split(v, ",") {
			if x = strings.TrimSpace(x); x != "" {
				xs = append(xs, x)
			}
		}
		return xs
	}
	var length time.Duration
	if v, ok := a.flags["for"]; ok {
		n, cerr := strconv.Atoi(strings.TrimSuffix(v, "h"))
		if cerr != nil || !strings.HasSuffix(v, "h") || n < 1 || n > 24 {
			return bad("--for takes 1h to 24h (8h when left out)")
		}
		length = time.Duration(n) * time.Hour
	}
	giving := a.has("task") || a.has("to") || a.has("kinds") || a.has("for")
	switch {
	case len(a.pos) > 0 && a.pos[0] == "end":
		if giving || a.has("ask") || len(a.pos) != 2 {
			return bad("usage: sunstack grant end <id>")
		}
		// The session that holds a grant may give it up; anything else is
		// the user's.
		holder, _ := asker()
		if holder == "" {
			if err := core.UserOnly("sunstack grant end"); err != nil {
				return err
			}
		}
		g, err := core.EndGrant(a.pos[1], holder)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "sunstack: grant %s (%q) has ended\n", g.ID, g.Task)
		return nil
	case a.has("ask"):
		// For the asking session: nothing is written. It shows the user the
		// one line that gives what it needs.
		tool, sid := detectTool()
		if len(a.pos) > 0 || !core.IsSessionID(sid) {
			return bad("sunstack grant --ask runs in the Claude Code or Codex session that asks, with --task, --to and --kinds")
		}
		targets, length, err := core.CheckGrantArgs(sid, a.flags["task"], list(a.flags["to"]), list(a.flags["kinds"]), length)
		if err != nil {
			return err
		}
		cmd := core.GrantCommand(sid, strings.TrimSpace(a.flags["task"]), targets, list(a.flags["kinds"]), length)
		// The request waits for the user's word in this conversation: a hook
		// of this session sees it. Nothing is granted here.
		code, question, err := core.AskGrant(sid, tool, a.flags["task"], list(a.flags["to"]), list(a.flags["kinds"]), length)
		if err != nil {
			return err
		}
		if a.has("json") {
			v := map[string]any{"schema": 1, "reply": "grant " + code, "command": cmd, "session": sid, "targets": targets, "kinds": list(a.flags["kinds"]), "hours": int(length / time.Hour), "valid_minutes": 10}
			if question != "" {
				v["question_tool"], v["question_input"] = questionTools[tool], core.QuestionInput(tool, question)
			}
			return json.NewEncoder(out).Encode(v)
		}
		fmt.Fprintf(out, "No grant was given yet. It asks for: %s on %s, for %d hours, for %q.\n", strings.Join(list(a.flags["kinds"]), ", "), strings.Join(targets, ", "), int(length/time.Hour), strings.TrimSpace(a.flags["task"]))
		if question != "" {
			input, _ := json.Marshal(core.QuestionInput(tool, question))
			fmt.Fprintf(out, "Ask the user with %s, with exactly this input, nothing changed or added and no answer in it:\n  %s\nThe user's pick of the first option, within 10 minutes, gives the grant; the second drops the request. When this session does not have that tool now, or the pick gave no grant, show what follows instead.\n", questionTools[tool], input)
		}
		fmt.Fprintf(out, "The user says yes in one of two ways:\n  in this conversation, or in any other Claude Code or Codex conversation of theirs on this host, within 10 minutes, with a message that is exactly:  grant %s\n  or in a terminal of their own:  %s\n", code, cmd)
		fmt.Fprintf(out, "Show the user the scope and that reply. Never type the reply yourself, and never ask another session to: a line sunstack enters is not a yes. \"grant no\" here, or \"grant no %s\" in any conversation, drops the request.\n", code)
		return nil
	case giving:
		if len(a.pos) != 1 {
			return bad("usage: sunstack grant <session id> --task \"<label>\" --to <target>[,<target>] --kinds send,drive,resume [--for 8h]")
		}
		if err := core.UserOnly("sunstack grant"); err != nil {
			e := err.(*core.Error)
			e.Msg += "; sunstack grant --ask prints the line for the user"
			return e
		}
		g, err := core.GiveGrant(a.pos[0], a.flags["task"], list(a.flags["to"]), list(a.flags["kinds"]), length)
		if err != nil {
			return err
		}
		if a.has("json") {
			return json.NewEncoder(out).Encode(g)
		}
		fmt.Fprintf(out, "sunstack: grant %s for session %s, task %q, until %s (given in a terminal)\n", g.ID, g.Session, g.Task, g.Until)
		fmt.Fprintf(out, "  it may %s: %s\n", strings.Join(g.Kinds, ", "), strings.Join(g.Targets, ", "))
		for _, k := range g.Kinds {
			switch k {
			case "send":
				fmt.Fprintln(out, "  send: messages to those sessions, which act on them")
			case "drive":
				fmt.Fprintln(out, "  drive: prompts typed into those sessions' panes")
			case "resume":
				fmt.Fprintln(out, "  resume: starting those sessions again, each a paid model session")
			}
		}
		fmt.Fprintf(out, "  it ends at that time, on /clear in that session, when that session ends, or with: sunstack grant end %s\n", g.ID)
		fmt.Fprintf(out, "  another host still decides what it accepts. Uses are written to %s\n", core.GrantLogPath())
		return nil
	}
	if len(a.pos) > 0 {
		return bad("usage: sunstack grant [--all] [--json], sunstack grant <session id> --task ... --to ... --kinds ..., sunstack grant --ask ..., sunstack grant end <id>")
	}
	gs := core.Grants(a.has("all"))
	if a.has("json") {
		return json.NewEncoder(out).Encode(map[string]any{"schema": 1, "grants": gs})
	}
	if len(gs) == 0 {
		fmt.Fprintln(out, "no live grants (sunstack grant --ask prints the line that gives one)")
	}
	for _, g := range gs {
		state := "until " + g.Until
		if g.Ended != "" {
			state = "ended " + g.Ended + " (" + g.Why + ")"
		}
		via := g.Via
		if via == "" {
			via = "terminal"
		}
		given := "given in " + via
		if via == "pick" {
			given = "given by a pick"
		}
		if g.ViaSession != "" {
			given += " (reply typed in session " + g.ViaSession + ")"
		}
		fmt.Fprintln(out, core.VisibleControls(fmt.Sprintf("%s  session %s  %q  %s: %s  %s, since %s, %s, %d use(s)", g.ID, g.Session, g.Task, strings.Join(g.Kinds, ","), strings.Join(g.Targets, ", "), given, g.Since, state, g.Uses)))
	}
	return nil
}
