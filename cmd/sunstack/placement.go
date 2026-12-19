package main

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/Lucklyric/sunstack/internal/core"
)

func spawnLocation(place string, loc core.LaunchLocation) string {
	if loc.Where == "" {
		return "a tmux location that could not be verified"
	}
	where := map[string]string{
		"here":     "a pane beside this one",
		"window":   "a new tmux window",
		"existing": "an existing project window",
		"sibling":  "another pane in this window",
		"near":     "a pane beside the named session",
		"team":     "the tmux home " + loc.Window,
	}
	return where[place] + " at " + loc.Where
}

func fallbackMessage(loc core.LaunchLocation, name string) string {
	if loc.Reason != "caller_unknown" {
		return ""
	}
	where := loc.Where
	if where == "" {
		where = "pane " + loc.Pane + " (location unavailable)"
	}
	return fmt.Sprintf("Could not identify the caller's pane. Opened at %s instead. To bring it over, use sunstack tmux move %s --to <window>.", where, name)
}

// Never serialize a claim token, a resume command or launcher credentials.
func launchJSON(out io.Writer, loc core.LaunchLocation, name, tool, place, prompt string, running bool, launch *core.LaunchChoice) error {
	return json.NewEncoder(out).Encode(struct {
		core.LaunchLocation
		Name     string `json:"name"`
		Tool     string `json:"tool"`
		Place    string `json:"place,omitempty"`
		Launcher string `json:"launcher"`
		Running  bool   `json:"running"`
		Prompt   string `json:"prompt,omitempty"`
		Message  string `json:"message,omitempty"`
	}{loc, name, tool, place, launch.Name, running, prompt, fallbackMessage(loc, name)})
}
