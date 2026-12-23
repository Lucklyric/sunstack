package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
	"github.com/Lucklyric/sunstack/internal/hub"
)

// alertsCommand is sunstack alerts: the setting, the count for the tmux
// status line, and the jump to the session that has waited longest. The
// connector does the alerting (hub.WatchAlerts).
func alertsCommand(rest []string, stdout io.Writer) error {
	a, err := parse(rest, "client", "json")
	if err == nil {
		err = a.atMost(1, "alerts")
	}
	if err != nil {
		return err
	}
	sub := ""
	if len(a.pos) == 1 {
		sub = a.pos[0]
	}
	l, recent := hub.Waiting(time.Now())
	switch sub {
	case "on", "off":
		if err := core.UserOnly("sunstack alerts " + sub); err != nil {
			return err
		}
		if err := hub.SetAlerts(sub == "on"); err != nil {
			return &core.Error{Code: core.ExitFail, Reason: "fs", Msg: err.Error()}
		}
		fmt.Fprintf(stdout, "sunstack: alerts are %s\n", sub)
		if sub == "on" {
			fmt.Fprintf(stdout, "For the count in the tmux status line and a key that goes to the session that waits longest, add these lines to your tmux config yourself:\n  set -ga status-right %s\n  bind-key N run-shell -b %s\n",
				tmuxDQ(" #("+selfCmd("alerts", "count")+")"), tmuxDQ(selfCmd("alerts", "next")+" --client '#{client_name}'"))
			if !hub.ConnectorRunning() {
				fmt.Fprintln(stdout, "No connector runs on this host, so nothing alerts yet: sunstack hub connect --install starts one.")
			}
		}
		return nil
	case "count":
		if on := hub.LoadAlerts().On; on && !recent {
			fmt.Fprintln(stdout, "■ ?")
		} else if on && len(l.Sessions) > 0 {
			fmt.Fprintf(stdout, "■ %d\n", len(l.Sessions))
		}
		return nil
	case "next":
		return alertNext(l, recent, a.flags["client"], stdout)
	case "":
	default:
		return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "sunstack alerts [on|off|count|next]"}
	}
	on := hub.LoadAlerts().On
	if a.has("json") {
		v := map[string]any{"schema": 1, "on": on, "at": l.At, "current": on && recent, "waiting": l.Sessions}
		if !on || l.Sessions == nil {
			v["waiting"] = []any{}
		}
		return json.NewEncoder(stdout).Encode(v)
	}
	switch {
	case !on:
		fmt.Fprintln(stdout, "sunstack: alerts are off (sunstack alerts on, in a terminal)")
		return nil
	case !recent:
		fmt.Fprintln(stdout, "sunstack: alerts are on, but no connector has looked in the last minute: none runs here, or it is an older version. sunstack hub connect --install starts this one; ~/.sunstack/log/hub-connect.log says why one stopped")
		return nil
	case len(l.Sessions) == 0:
		fmt.Fprintln(stdout, "sunstack: alerts are on; no session waits for you")
		return nil
	}
	fmt.Fprintln(stdout, "sunstack: alerts are on; waiting for you, the longest first:")
	for _, s := range l.Sessions {
		fmt.Fprintln(stdout, core.VisibleControls(fmt.Sprintf("  %s on %s  since %s  %s", s.Name, s.Host, s.Since, s.Session)))
	}
	return nil
}

// alertNext goes to the pane of the session that has waited longest on this
// host, or from one of them to the next. client is the tmux client whose key
// was pressed: it is moved, and shown what there is to say.
func alertNext(l *hub.WaitingList, recent bool, client string, stdout io.Writer) error {
	say := func(format string, v ...any) error {
		text := core.VisibleControls(fmt.Sprintf(format, v...))
		if client != "" {
			// A name is text there, not a tmux format or a time.
			return exec.Command("tmux", "display-message", "-c", client, strings.NewReplacer("#", "##", "%", "%%").Replace(text)).Run()
		}
		fmt.Fprintln(stdout, text)
		return nil
	}
	if !hub.LoadAlerts().On {
		return say("sunstack: alerts are off (sunstack alerts on, in a terminal)")
	}
	if !recent {
		return say("sunstack: no connector has looked for waiting sessions in the last minute")
	}
	var here []*hub.WaitingSession
	var there []string
	for _, s := range l.Sessions {
		switch {
		case s.Pane != "":
			here = append(here, s)
		case s.Host == core.LocalHostName():
			there = append(there, s.Name+" (outside tmux)")
		default:
			there = append(there, s.Name+" on "+s.Host)
		}
	}
	// From a pane of the list, the one after it.
	args := []string{"display-message", "-p", "#{pane_id}"}
	if client != "" {
		args = []string{"display-message", "-p", "-c", client, "#{pane_id}"}
	}
	if out, err := exec.Command("tmux", core.TmuxArgs(tmuxSocket(), args...)...).Output(); err == nil && tmuxSocket() != "" {
		at := strings.TrimSpace(string(out))
		for i, s := range here {
			if s.Pane == at && s.Socket == tmuxSocket() {
				here = append(append([]*hub.WaitingSession{}, here[i+1:]...), here[:i+1]...)
				break
			}
		}
	}
	for _, s := range here {
		in, err := exec.Command("tmux", core.TmuxArgs(s.Socket, "display-message", "-p", "-t", s.Pane, "#{session_name}")...).Output()
		if err != nil {
			continue // its pane closed since the last look
		}
		at := &core.AttachPlace{Socket: s.Socket, Pane: s.Pane, Session: strings.TrimSpace(string(in)), Label: s.Name}
		if client == "" {
			return attach(at, stdout)
		}
		if at.Socket != tmuxSocket() {
			return say("sunstack: %s waits on another tmux server: tmux -S %s attach -t %s", s.Name, at.Socket, at.Session)
		}
		for _, args := range [][]string{{"select-window", "-t", at.Pane}, {"select-pane", "-t", at.Pane}, {"switch-client", "-c", client, "-t", at.Pane}} {
			if out, err := exec.Command("tmux", core.TmuxArgs(at.Socket, args...)...).CombinedOutput(); err != nil {
				return &core.Error{Code: core.ExitFail, Reason: "tmux", Msg: "could not go to pane " + at.Pane + ": " + strings.TrimSpace(string(out))}
			}
		}
		return nil
	}
	if len(there) > 0 {
		return say("sunstack: waiting for you: %s", strings.Join(there, ", "))
	}
	return say("sunstack: no session waits for you")
}
