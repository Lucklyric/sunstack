package main

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
)

// sessionsLimit is how many rows sunstack sessions prints unless --limit
// says otherwise.
const sessionsLimit = 50

// sessionsCommand is sunstack sessions: every Claude Code and Codex session
// the CLIs' records hold on this host, as minimal rows, read only.
func sessionsCommand(rest []string, out io.Writer) (err error) {
	if slices.Contains(rest, "--json") {
		defer func() {
			if e, ok := err.(*core.Error); ok {
				_ = json.NewEncoder(out).Encode(map[string]any{"schema": 1, "reason": e.Reason, "message": e.Msg})
			}
		}()
	}
	a, err := parse(rest, "state since days host folder tool origin team limit", "json no-team")
	if err != nil {
		return err
	}
	if err = a.atMost(0, "sessions"); err != nil {
		return err
	}
	bad := func(format string, v ...any) error {
		return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: fmt.Sprintf(format, v...)}
	}
	f := core.SessionFilter{Host: a.flags["host"], Folder: a.flags["folder"], Tool: a.flags["tool"], Origin: a.flags["origin"], Team: a.flags["team"], NoTeam: a.has("no-team"), Limit: sessionsLimit}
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
	list, err := core.ListSessions(f)
	if err != nil {
		return err
	}
	if a.has("json") {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(list)
	}
	fmt.Fprint(out, core.VisibleControls(list.Text()))
	return nil
}
