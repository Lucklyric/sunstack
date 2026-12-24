package core

import "fmt"

// How a message gets to a session now (reach), as a fact a caller reads
// before it sends: now (it runs in a tmux pane Sunstack may type into),
// next_prompt (it runs, and a message waits until someone types in it),
// resume (it does not run and has a record), or none. reach_reason says why
// it is not now, and reach_fix what changes that.
func (s *Session) setReach() {
	set := func(how, reason, format string, a ...any) {
		s.Reach, s.ReachReason, s.ReachFix = how, reason, fmt.Sprintf(format, a...)
	}
	l := s.live
	switch {
	case cliOf(s.Tool).readOnly:
		set("none", "not_supported", "Sunstack only reads sessions of %s so far: use it in its own terminal", toolName(s.Tool))
	case checkMessages(s.Tool) != nil && (l == nil || l.Pane == ""):
		set("none", "not_supported", "%s shows no Sunstack messages yet: hand it a prompt with sunstack drive", toolName(s.Tool))
	case s.Archived:
		set("none", "archived", "an archived Codex thread is not resumed by Sunstack: unarchive it in Codex first")
	case s.State == "not_running" && s.path == "":
		set("none", "no_record", "no record of it is on this host")
	case s.State == "not_running":
		set("resume", "not_running", "sunstack send %s \"<text>\" --resume starts it in a tmux pane and gives it the message (a paid session)", s.ID)
	case s.State == "unknown" && s.Reason == "ambiguous_thread":
		set("none", s.Reason, "a Codex window in its folder may show it: sunstack tmux tree --json lists the panes, sunstack pair <pane> %s states one", s.ID)
	case s.State == "unknown" && s.Reason == "held_no_window":
		set("none", s.Reason, "a Codex process holds its record and no window is proven for it: open it in a tmux pane (codex resume %s), or close Codex where it runs. If its window was just closed, Codex can hold the record for about a minute more: try again then", s.ID)
	case s.State == "unknown" || l == nil:
		set("none", s.Reason, "its state could not be read: run the command again")
	case len(l.Dup) > 1:
		set("next_prompt", "two_panes", "it runs in more than one pane: close all but one")
	case l.Pane != "" && l.PaneProof == "stated":
		set("next_prompt", "pane_not_proven", "its pane is stated, not verified: a prompt sent with sunstack drive %s proves it", l.Pane)
	case l.Pane != "" && checkMessages(s.Tool) != nil:
		set("none", "no_messages", "%s shows no Sunstack messages yet: hand it a prompt with sunstack drive %s", toolName(s.Tool), l.Pane)
	case l.Pane != "":
		s.Reach, s.ReachReason, s.ReachFix = "now", "", ""
	case l.Reach == "background":
		set("next_prompt", "background", "a Claude Code background session: claude attach it in a tmux pane")
	case s.origin != "" && s.origin != "cli":
		// A message is stored for it, but the prompt hook that shows it is
		// proven for the CLIs only.
		set("next_prompt", "hook_not_proven", "it was started from the app (%s): it is not proven to show waiting messages. Close it there, then sunstack send %s \"<text>\" --resume", s.origin, s.ID)
	default:
		set("next_prompt", "no_pane", "it runs outside tmux: exit it there (/exit), then sunstack reopen %s moves it into a pane", s.ID)
	}
}

// inPane: the session is proven to run in the pane named, alone.
func (s *Session) inPane() bool { return s.Reach == "now" || s.ReachReason == "no_messages" }

// FillReach sets reach on this host's rows.
func FillReach(rows []*Session) {
	for _, s := range rows {
		if s.path != "" || s.live != nil {
			s.setReach()
		}
	}
}
