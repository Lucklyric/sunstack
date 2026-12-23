package hub

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Lucklyric/sunstack/internal/core"
)

// What one host can do with another (sunstack org --by host): the facts an
// agent reads before a cross-host action. The local part comes from the
// checks the commands run (core.UserOnly, cannotAnswer, the pinned key, the
// grants); what the other host lets this one ask for comes from the permits
// in its last snapshot, and the other host has the last word when asked.

// AbilityKinds are the actions of the view, in its order: the session list,
// one session's facts, its prompts and replies, a pane's end, a message,
// starting a session, closing one session's pane, opening its tmux in a
// terminal, changing its windows and panes or running a command in one,
// updating sunstack.
var AbilityKinds = []string{"sessions", "session", "chat", "peek", "send", "spawn", "close", "terminal", panesKind, "update"}

// userOnlyKinds are for the user in a terminal on the asking host. The
// session calls are read only, so a Claude or Codex session may make them.
var userOnlyKinds = []string{"peek", "spawn", "terminal", "update"}

// sessionKinds need a host that knows the session requests.
var sessionKinds = []string{"sessions", "session", "chat"}

// grantKind is the request kind an action travels as; "" for a message.
func grantKind(kind string) string {
	switch kind {
	case "send":
		return ""
	case "spawn", "update":
		return kind
	case "close":
		return "spawn" // a close is a spawn request (spawn.go)
	case "terminal", panesKind:
		return controlKind
	}
	return "peek"
}

// Cannot is one action a host cannot do, why, and what changes that: the
// command, who runs it and where.
type Cannot struct {
	Kind   string `json:"kind"`
	Reason string `json:"reason"` // restricted, untrusted, old_version, user_only, no_answer, read_only, key_changed, managed, not_member
	Fix    string `json:"fix"`
}

// Abilities is what one side can do with the other.
type Abilities struct {
	Can    []string `json:"can"`
	Cannot []Cannot `json:"cannot"`
}

// HostAbilities is one other host of the org in the view.
type HostAbilities struct {
	Host       string `json:"host"`
	State      string `json:"state"` // live, stale, offline, not synced yet
	AgeSeconds int64  `json:"age_seconds"`
	Version    string `json:"version,omitempty"`
	// Understands: the actions its version answers at all.
	Understands []string `json:"understands"`
	Abilities            // what this caller can do with it
	// Here: what it can do on this host. Its Claude and Codex sessions make
	// only the session calls; peek, spawn and update are for its user.
	Here Abilities `json:"here"`
}

// CanAsk is the check a cross-host command runs before it asks host for
// kind, on this host's own facts. nil: it may ask.
func CanAsk(_, kind string) error {
	if slices.Contains(userOnlyKinds, kind) {
		what := "sunstack " + kind + " <host>:"
		if kind == "update" {
			what = "sunstack org update"
		}
		return core.UserOnly(what)
	}
	return nil
}

// HostsAbilities is the view for every other host of the org. agent: the
// caller is a Claude or Codex session, not the user in a terminal.
func HostsAbilities(v *OrgView, agent bool) []HostAbilities {
	out := []HostAbilities{}
	if v == nil {
		return out
	}
	c, _ := LoadConfig()
	me := core.LocalHostName()
	var self *HostView
	for _, h := range v.Hosts {
		if h.You {
			me, self = h.Name, h
		}
	}
	for _, h := range v.Hosts {
		if h.You {
			continue
		}
		a := HostAbilities{Host: h.Name, State: h.State, AgeSeconds: int64(h.ContactAge.Seconds()), Version: h.Version,
			Understands: []string{}, Abilities: Abilities{Can: []string{}, Cannot: []Cannot{}}, Here: Abilities{Can: []string{}, Cannot: []Cannot{}}}
		old := h.Org == nil || h.Org.Permits == nil
		for _, kind := range AbilityKinds {
			if kind == "close" || kind == "terminal" || kind == panesKind {
				// Only a host that says so in its permits knows the request.
				if self != nil && !old && knows(h, self.ID, kind) {
					a.Understands = append(a.Understands, kind)
				}
			} else if h.Org == nil || !old || !slices.Contains(sessionKinds, kind) {
				a.Understands = append(a.Understands, kind)
			}
			if no := cannotAsk(c, self, h, me, kind, agent); no != nil {
				a.Cannot = append(a.Cannot, *no)
			} else {
				a.Can = append(a.Can, kind)
			}
			if no := cannotHere(h, kind); no != nil {
				a.Here.Cannot = append(a.Here.Cannot, *no)
			} else {
				a.Here.Can = append(a.Here.Can, kind)
			}
		}
		if h.Org == nil {
			a.Understands = []string{} // never heard from: unknown
		}
		out = append(out, a)
	}
	return out
}

// cannotAsk says why this caller cannot do kind with h; nil when it can.
func cannotAsk(c *Config, self, h *HostView, me, kind string, agent bool) *Cannot {
	no := func(reason, format string, v ...any) *Cannot {
		return &Cannot{Kind: kind, Reason: reason, Fix: fmt.Sprintf(format, v...)}
	}
	gk := grantKind(kind)
	switch {
	case h.KeyChanged:
		return no("key_changed", "on %s, in a terminal: compare fingerprints (sunstack org keys), then sunstack org trust %s", me, h.Name)
	case agent && slices.Contains(userOnlyKinds, kind):
		return no("user_only", "the user runs it in a terminal on %s, not a Claude Code or Codex session", me)
	case gk == "" && self != nil && !self.CanSend && !self.Managed:
		return no("read_only", "%s is read-only in the org: on the hub, sunstack hub revoke %s, then invite it again without --read-only", me, me)
	case gk == "":
		return nil // a message waits at the hub for a host that is away
	case c.IsManaged():
		return no("managed", "%s is a managed host and asks no other host: ask from another host of the org", me)
	case !h.CanSend && !h.Managed:
		return no("read_only", "%s is read-only in the org and cannot answer: on the hub, sunstack hub revoke %s, then invite it again without --read-only", h.Name, h.Name)
	case h.Org == nil || h.State == "offline" || h.State == "not synced yet":
		return no("no_answer", "%s is %s: on %s, start its connector (sunstack hub connect)", h.Name, h.State, h.Name)
	case h.Org.Permits == nil:
		// It answers only what its user allowed by hand, which it does not
		// publish, so no yes is shown for it.
		return no("old_version", "upgrade %s: on %s, sunstack update (until then it answers only what its user allowed there with sunstack org allow %s %s)", h.Name, h.Name, me, gk)
	}
	// What h's own check answers for this host, as its snapshot has it.
	var reason string
	known := false
	if self != nil {
		reason, known = h.Org.Permits.Hosts[self.ID][gk]
	}
	switch {
	case kind == "terminal" && !known && knows(h, self.ID, "peek"):
		return no("old_version", "upgrade %s: on %s, sunstack update (its version opens no terminal for another host; sunstack attach uses SSH for it)", h.Name, h.Name)
	case kind == panesKind && !knows(h, self.ID, kind) && knows(h, self.ID, "peek"):
		return no("old_version", "upgrade %s: on %s, sunstack update (its version changes no pane for another host)", h.Name, h.Name)
	case kind == "close" && known && !knows(h, self.ID, kind):
		return no("old_version", "upgrade %s: on %s, sunstack update (its version closes no session for another host)", h.Name, h.Name)
	case !known:
		return no("no_answer", "%s has not said yet what %s may ask for: sunstack org --refresh on %s, then look again", h.Name, me, me)
	case reason != "":
		return no(reason, "%s", permitFix(reason, h.Name, me, gk))
	}
	return nil
}

// knows reports whether h's snapshot says it answers a close or a terminal: a
// host with the request publishes the kind in its permits.
func knows(h *HostView, selfID, kind string) bool {
	if kind == "terminal" {
		kind = controlKind
	}
	if h.Org == nil || h.Org.Permits == nil {
		return false
	}
	_, ok := h.Org.Permits.Hosts[selfID][kind]
	return ok
}

// cannotHere says why h cannot do kind on this host; nil when it can.
func cannotHere(h *HostView, kind string) *Cannot {
	me := core.LocalHostName()
	no := func(reason, format string, v ...any) *Cannot {
		return &Cannot{Kind: kind, Reason: reason, Fix: fmt.Sprintf(format, v...)}
	}
	gk := grantKind(kind)
	switch {
	case h.KeyChanged:
		return no("key_changed", "on %s, in a terminal: compare fingerprints (sunstack org keys), then sunstack org trust %s", me, h.Name)
	case !h.CanSend && !h.Managed:
		return no("read_only", "%s is read-only in the org: on the hub, sunstack hub revoke %s, then invite it again without --read-only", h.Name, h.Name)
	case gk != "":
		if reason := permit(h.ID, gk); reason != "" {
			return no(reason, "%s", permitFix(reason, me, h.Name, gk))
		}
	}
	return nil
}

// AbilitiesText is the view's lines for one host in sunstack org --by host.
func (a HostAbilities) Text() string {
	side := func(x Abilities) string {
		s := strings.Join(x.Can, ", ")
		if s == "" {
			s = "nothing"
		}
		for _, no := range x.Cannot {
			s += fmt.Sprintf("\n      no %s (%s): %s", no.Kind, no.Reason, no.Fix)
		}
		return s
	}
	return fmt.Sprintf("  you can here -> %s: %s\n  %s can -> here: %s\n", a.Host, side(a.Abilities), a.Host, side(a.Here))
}
