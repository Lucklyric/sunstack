package core

import (
	"fmt"
	"os"
	"strings"
)

// WaitingOn lists, for a sender, the agent sessions on this host that hold
// work it sent (an open task or question) and now wait at a menu or an
// approval prompt in their pane, each with the command that goes there. The
// sender learns of the block without the user hunting for the pane. Work
// sent to another team on this host counts too (v0.19.17): there the
// sender is <team>/<id>, and the jump goes by pane.
func (p *Project) WaitingOn(from, fromSession string) []Issue {
	out := p.waitingFor(from, fromSession, "")
	cross := from
	if from != "user" {
		cross = p.TeamLabel(from)
	}
	for _, q := range IndexedProjects() {
		if q.Root == p.Root {
			continue
		}
		t, _ := q.Team()
		out = append(out, q.waitingFor(cross, fromSession, t.Name)...)
	}
	return out
}

// waitingFor is WaitingOn within one team's ledger. team is "" for the
// caller's own team, else that team's name, which goes in front of each
// session's name.
func (p *Project) waitingFor(from, fromSession, team string) []Issue {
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
			name, jump := w.label, w.label
			if team != "" {
				name, jump = team+"/"+w.label, w.pane
			}
			out = append(out, Issue{"user", "user", fmt.Sprintf("%s (your %s %s) waits at a menu or an approval prompt in pane %s", name, t.Type, t.ID, w.pane), "answer it there: sunstack attach " + jump})
		}
	}
	return out
}
