package core

import (
	"fmt"
	"os"
	"strings"
)

// WaitingOn lists, for a sender, the agent sessions on this host that hold
// work it sent (an open task or question) and now wait at a menu or an
// approval prompt in their pane, each with the command that goes there. The
// sender learns of the block without the user hunting for the pane.
func (p *Project) WaitingOn(from, fromSession string) []Issue {
	host, _ := os.Hostname()
	if i := strings.IndexByte(host, '.'); i > 0 {
		host = host[:i]
	}
	// Panes first: reading them is cheap, and the ledger is read only when
	// one of them waits.
	type waiter struct{ id, label, pane string }
	var waiting []waiter
	for _, id := range p.Agents() {
		claims, _ := p.Claims(id)
		for _, c := range claims {
			if c.TmuxPane == "" || (c.Host != "" && c.Host != host) || (c.Tool != "claude" && c.Tool != "codex") {
				continue
			}
			if screen := paneScreen(c.TmuxSocket, c.TmuxPane); screen != "" && paneWaits(c.Tool, screen) {
				waiting = append(waiting, waiter{id, c.Label(id), c.TmuxPane})
			}
		}
	}
	if len(waiting) == 0 {
		return nil
	}
	var out []Issue
	seen := map[string]bool{}
	for _, t := range p.Tasks() {
		if !t.Open || !SameSender(from, fromSession, t.From, t.FromSession) {
			continue
		}
		for _, w := range waiting {
			if w.id != t.To || seen[w.label] || (t.Session != "" && t.Session != w.label) {
				continue
			}
			seen[w.label] = true
			out = append(out, Issue{"user", "user", fmt.Sprintf("%s (your %s %s) waits at a menu or an approval prompt in pane %s", w.label, t.Type, t.ID, w.pane), "answer it there: sunstack attach " + w.label})
		}
	}
	return out
}
