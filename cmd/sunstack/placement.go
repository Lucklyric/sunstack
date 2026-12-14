package main

import (
	"strings"

	"github.com/Lucklyric/sunstack/internal/core"
)

func spawnLocation(place, pane string) string {
	if place == "team" {
		return ""
	}
	where := "a pane beside this one"
	switch place {
	case "window":
		where = "a new tmux window"
	case "existing":
		where = "an existing project window"
	case "sibling":
		where = "another pane in this window"
	}
	if at, err := tmuxOut(core.TmuxArgs(tmuxSocket(), "display-message", "-p", "-t", pane, "#{session_name}:#{window_index}.#{pane_index} (#{window_name})")...); err == nil && at != "" {
		where += " at " + core.VisibleControls(strings.TrimSpace(at))
	}
	return where
}
