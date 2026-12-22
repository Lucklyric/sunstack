package core

import (
	"strings"
	"testing"
)

// reach is decided from the row's own facts: a proven pane is now, a
// session that runs with no pane waits for its next prompt, a record with
// no process is resumed, and nothing unknown is called reachable.
func TestReach(t *testing.T) {
	const id = "00000000-0000-4000-8000-0000000000aa"
	for _, c := range []struct {
		name          string
		s             Session
		reach, reason string
		fix           string
	}{
		{"a proven pane", Session{State: "idle", live: &HostSession{Pane: "%3"}}, "now", "", ""},
		{"a pane proven by its screen", Session{State: "idle", live: &HostSession{Pane: "%3", PaneProof: "screen"}}, "now", "", ""},
		{"a stated pane", Session{State: "idle", live: &HostSession{Pane: "%3", PaneProof: "stated"}}, "next_prompt", "pane_not_proven", "sunstack drive %3"},
		{"two panes", Session{State: "idle", live: &HostSession{Pane: "%3", Dup: []string{"%3", "%4"}}}, "next_prompt", "two_panes", "close all but one"},
		{"outside tmux", Session{State: "active", origin: "cli", live: &HostSession{}}, "next_prompt", "no_pane", "sunstack reopen " + id},
		{"started from the app", Session{State: "idle", origin: "app", live: &HostSession{}}, "next_prompt", "hook_not_proven", "--resume"},
		{"a background session", Session{State: "idle", origin: "cli", live: &HostSession{Reach: "background"}}, "next_prompt", "background", "claude attach"},
		{"not running", Session{State: "not_running", path: "record"}, "resume", "not_running", "sunstack send " + id + " \"<text>\" --resume"},
		{"archived", Session{State: "not_running", path: "record", Archived: true}, "none", "archived", "unarchive"},
		{"no proven window", Session{State: "unknown", Reason: "held_no_window", path: "record"}, "none", "held_no_window", "If its window was just closed"},
		{"an ambiguous thread", Session{State: "unknown", Reason: "ambiguous_thread", path: "record"}, "none", "ambiguous_thread", "sunstack pair"},
		{"not scanned", Session{State: "unknown", Reason: "no_scan", path: "record"}, "none", "no_scan", "again"},
	} {
		s := c.s
		s.ID = id
		s.setReach()
		if s.Reach != c.reach || s.ReachReason != c.reason || !strings.Contains(s.ReachFix, c.fix) {
			t.Errorf("%s: reach %q (%s) fix %q, want %q (%s) with %q", c.name, s.Reach, s.ReachReason, s.ReachFix, c.reach, c.reason, c.fix)
		}
	}
}
