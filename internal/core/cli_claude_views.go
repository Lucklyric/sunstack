package core

import (
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// A background Claude Code session has no pane of its own; `claude attach
// <job>` shows it in a terminal. attachViews finds the tmux panes where such
// a client runs, with one ps call for the whole scan and only when there is a
// background session.

var interpreter = regexp.MustCompile(`^(node|python|sh|bash)[\d.]*$`)

// attachID is the ID a command attaches to, or "": the command is exactly
// `claude attach <id>` (claude in any folder), which one interpreter word may
// run. A command that only contains those words (an editor, a grep, an echo)
// is none.
func attachID(command string) string {
	w := strings.Fields(command)
	at := 0
	if len(w) == 4 && interpreter.MatchString(strings.ToLower(filepath.Base(w[0]))) {
		at = 1
	}
	if len(w) != at+3 || filepath.Base(w[at]) != "claude" || w[at+1] != "attach" {
		return ""
	}
	return w[at+2]
}

// attachViews sets Attached on each background session: the panes whose
// terminal runs `claude attach <id>` in its foreground (stat has + or the
// process group is the terminal's), where the ID has at least 8 characters
// and starts the ID of that one background session only. An ID two sessions
// share shows neither.
func attachViews(sessions []*HostSession, panes map[string]paneInfo) {
	var bg []*HostSession
	for _, s := range sessions {
		if s.Kind == "background" && s.SessionID != "" {
			bg = append(bg, s)
		}
	}
	if len(bg) == 0 || len(panes) == 0 {
		return
	}
	const columns = "tty=,pid=,pgid=,tpgid=,stat=,command="
	lines, ok := kernelPSTerminals(columns)
	if !ok {
		var err error
		if lines, err = psTTY(columns); err != nil {
			return
		}
	}
	type view struct {
		order int
		pane  AttachedPane
	}
	found := map[*HostSession][]view{}
	for _, l := range lines {
		f := strings.Fields(l)
		if len(f) < 6 {
			continue
		}
		tty := strings.TrimPrefix(f[0], "/dev/")
		tpgid, _ := strconv.Atoi(f[3])
		front := strings.Contains(f[4], "+") || (tpgid > 0 && f[2] == f[3])
		id := attachID(strings.Join(f[5:], " "))
		p, inTmux := panes[tty]
		if id == "" || len(id) < 8 || !front || !inTmux {
			continue
		}
		var match []*HostSession
		for _, s := range bg {
			if strings.HasPrefix(s.SessionID, id) {
				match = append(match, s)
			}
		}
		if len(match) == 1 {
			found[match[0]] = append(found[match[0]], view{p.order, AttachedPane{Pane: p.id, Where: p.where}})
		}
	}
	for s, vs := range found {
		sort.Slice(vs, func(i, j int) bool { return vs[i].order < vs[j].order })
		for i, v := range vs {
			if i == 0 || v.pane.Pane != vs[i-1].pane.Pane {
				s.Attached = append(s.Attached, v.pane)
			}
		}
	}
}
