package hub

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
)

// Grants (§20.7): which hosts may ask this one to spawn, peek or update.
// Joining the org is the permission for the kinds in memberDefault: a member
// host asks for them with nothing set here. The user sets a host apart with
// sunstack org allow or deny; its entry then holds exactly the kinds it may
// ask for, and membership adds nothing to it. An entry names the host by its
// ID and the fingerprint of the key it had then, so a renamed host or a
// changed key never inherits it.

// GrantKinds are the requests a grant can allow.
var GrantKinds = []string{"peek", "spawn", "update"}

// memberDefault are the kinds a member host may ask for with no entry here:
// peek reads (a pane's end, the session list, a session's facts, chat and
// transcript). trustKinds act on this host. A member with no entry may ask
// for them once the user here ran sunstack org trust for it: its key was
// pinned on the roster's word, which the hub alone vouches for.
var (
	memberDefault = []string{"peek"}
	trustKinds    = []string{"spawn", "update"}
)

// member says whether the host with this ID is a host of this org that may
// send: in the roster, with the key this host pinned for it. A read-only or
// managed host gets nothing by membership.
func member(hostID string) bool {
	p := loadPins()[hostID]
	if p == nil || p.Changed != nil || !p.Keys.valid() {
		return false
	}
	r := cachedHosts()
	if r == nil {
		return false
	}
	h := r.byID(hostID)
	return h != nil && h.CanSend && !h.Managed && h.Keys.equal(p.Keys)
}

// memberKinds is what the host may ask for with no entry here.
func memberKinds(hostID string) []string {
	var out []string
	for _, k := range GrantKinds {
		if permitNoEntry(hostID, k) == "" {
			out = append(out, k)
		}
	}
	return out
}

func permitNoEntry(hostID, kind string) string {
	switch {
	case !member(hostID):
		return "not_member"
	case slices.Contains(memberDefault, kind):
		return ""
	case slices.Contains(trustKinds, kind) && !loadPins()[hostID].Untrusted:
		return ""
	}
	return "untrusted"
}

// permit is the one check of a request: "" when the host with this ID may
// ask for kind, else the reason code. A host with an entry here has exactly
// its kinds, with the key it has now (restricted). Any other host needs to
// be a member (not_member), and for spawn and update the user's org trust
// (untrusted).
func permit(hostID, kind string) string {
	if kind == controlKind {
		return permitControl(hostID)
	}
	if !slices.Contains(GrantKinds, kind) {
		return "restricted"
	}
	if g, ok := loadGrants()[hostID]; ok {
		if validGrant(hostID, g) && slices.Contains(g.Kinds, kind) {
			return ""
		}
		return "restricted"
	}
	return permitNoEntry(hostID, kind)
}

// controlKind is the permission for a terminal here. It is a flag of its own,
// beside the kinds of an entry: neither membership nor trust nor an entry
// gives it.
const controlKind = "control"

func permitControl(hostID string) string {
	switch p := loadPins()[hostID]; {
	case !member(hostID):
		return "not_member"
	case p.Untrusted:
		return "untrusted"
	case !p.Control:
		return "no_control"
	}
	return ""
}

// permitFix is what changes a refusal of kind that the host called here
// gave the host called asker: the command, who runs it and where.
func permitFix(reason, here, asker, kind string) string {
	switch {
	case kind == controlKind && (reason == "no_control" || reason == "untrusted"):
		return fmt.Sprintf("on %s, in a terminal: sunstack org trust %s --control", here, asker)
	case reason == "untrusted":
		return fmt.Sprintf("on %s, in a terminal: sunstack org trust %s", here, asker)
	case reason == "not_member":
		return fmt.Sprintf("on %s, in a terminal: sunstack org keys shows the key it holds for %s; a changed key waits for sunstack org trust %s, and a read-only or managed host asks nothing", here, asker, asker)
	}
	return fmt.Sprintf("on %s, in a terminal: sunstack org allow %s %s", here, asker, kind)
}

// Permits is what the hosts of the roster may ask this one for, for its
// snapshot: permit's answer for each.
func Permits() *core.Permits {
	p := &core.Permits{Hosts: map[string]map[string]string{}}
	if r := cachedHosts(); r != nil {
		for _, h := range r.Hosts {
			m := map[string]string{}
			for _, k := range GrantKinds {
				m[k] = permit(h.ID, k)
			}
			// A close travels as a spawn request. Naming it tells the other
			// hosts that this version answers one.
			m["close"] = m["spawn"]
			// It also tells them that this version answers a stream.
			m[controlKind] = permit(h.ID, controlKind)
			m[panesKind] = m[controlKind] // and operations on panes
			p.Hosts[h.ID] = m
		}
	}
	return p
}

// MemberNote says once, on a host of an org, what joining now gives: every
// host reads the others, and the hosts this one had pinned before are
// trusted for spawn and update. Empty after the first time.
func MemberNote() string {
	mark := filepath.Join(remoteDir(), "member-default.noted")
	if _, err := os.Stat(mark); err == nil {
		return ""
	}
	if writeFile(mark, []byte(stamp(time.Now())+"\n"), 0o600) != nil {
		return ""
	}
	var trusted []string
	for id, p := range loadPins() {
		if !p.Untrusted && member(id) {
			trusted = append(trusted, p.Name)
		}
	}
	sort.Strings(trusted)
	control := "No host is trusted for spawn and update here yet: sunstack org trust <host> accepts one."
	if len(trusted) > 0 {
		control = "Trusted for spawn and update here, as hosts this one already knew: " + strings.Join(trusted, ", ") + ". A host that joins later needs sunstack org trust <host> once."
	}
	return "\nnote (shown once): every host of this org may now peek on the others with nothing set: a pane's end, the session list, and a session's facts, prompts and replies. " +
		control + " A host you set apart with sunstack org allow keeps exactly what it had. To take a kind back from one host: sunstack org deny <host> peek|spawn|update. sunstack org --by host shows what each host can do.\n"
}

// Grant is one host's grant. User grants are keyed by host ID in allow.json;
// each agent grant has its own <host ID>:<kind>:agents entry.
type Grant struct {
	OrgID       string   `json:"org_id"`
	HostID      string   `json:"host_id"`
	Name        string   `json:"name"` // as when granted, for the listing
	Fingerprint string   `json:"fingerprint"`
	Kinds       []string `json:"kinds"`
	At          string   `json:"at"`
	Teams       []string `json:"teams,omitempty"` // agent grants: resolved local team IDs
	Max         int      `json:"max,omitempty"`
}

func allowPath() string { return filepath.Join(remoteDir(), "allow.json") }

func lockGrants() (func(), error) {
	return core.LockDir(filepath.Join(remoteDir(), "allow.lock"), "host grants")
}

func loadGrants() map[string]*Grant {
	gs := map[string]*Grant{}
	_ = readJSON(allowPath(), &gs)
	return gs
}

func orgID() string {
	if c, err := LoadConfig(); err == nil && c != nil {
		return c.OrgID
	}
	return ""
}

func checkKinds(kinds []string) error {
	if len(kinds) == 0 {
		return failErr("usage", "name what to allow: %s", strings.Join(GrantKinds, ", "))
	}
	for _, k := range kinds {
		if k == controlKind {
			return failErr("usage", "control is a flag of its own: sunstack org trust <host> --control gives it, --no-control takes it back")
		}
		if !slices.Contains(GrantKinds, k) {
			return failErr("usage", "%s cannot be granted; only %s", k, strings.Join(GrantKinds, ", "))
		}
	}
	return nil
}

// pinByName finds a trusted host by name, now: the roster's host by that
// name, else the one pin with it.
func pinByName(name string) (string, *Pin, error) {
	pins := loadPins()
	id, listed := "", ""
	if r := cachedHosts(); r != nil {
		if h := r.byName(name); h != nil {
			id, listed = h.ID, h.Name
		}
	}
	if id == "" {
		for pid, p := range pins {
			if strings.EqualFold(p.Name, name) {
				if id != "" {
					return "", nil, failErr("ambiguous", "two hosts are called %s (sunstack org keys lists them)", name)
				}
				id = pid
			}
		}
	}
	p := pins[id]
	switch {
	case p == nil:
		return "", nil, failErr("not_found", "no host %s in the org (sunstack org keys lists them)", name)
	case p.Changed != nil:
		return "", nil, failErr("key_changed", "%s's key changed; compare fingerprints and run sunstack org trust %s first", p.Name, p.Name)
	case listed != "" && !strings.EqualFold(p.Name, listed):
		return "", nil, failErr("name_changed", "the hub now lists another host as %s (pinned as %s); ask the hub's user, and check sunstack org keys", listed, p.Name)
	}
	return id, p, nil
}

// Allow grants kinds to the host called name, resolved once, now.
func Allow(name string, kinds []string) (*Grant, error) {
	if err := checkKinds(kinds); err != nil {
		return nil, err
	}
	unlock, err := lockGrants()
	if err != nil {
		return nil, err
	}
	defer unlock()
	id, p, err := pinByName(name)
	if err != nil {
		return nil, err
	}
	gs := loadGrants()
	g, stored := entryFor(gs, id, p)
	g.Name, g.At = p.Name, time.Now().UTC().Format(time.RFC3339)
	for _, k := range kinds {
		if !slices.Contains(g.Kinds, k) {
			g.Kinds = append(g.Kinds, k)
			stored = true
		}
	}
	sort.Strings(g.Kinds)
	if !stored {
		// Already what every member may ask for: no entry is made, so a
		// later wider default is not held back by it.
		return g, nil
	}
	gs[id] = g
	return g, writeJSON(allowPath(), gs, 0o600)
}

// entryFor is the entry to change for a pinned host: its own when it holds
// for the host's key (stored), else a new one. A new one starts from what
// membership gives, unless a void entry stood there: that host had nothing.
func entryFor(gs map[string]*Grant, id string, p *Pin) (g *Grant, stored bool) {
	if g = gs[id]; validGrant(id, g) {
		return g, true
	}
	n := &Grant{OrgID: orgID(), HostID: id, Fingerprint: p.Keys.Fingerprint()}
	if g == nil {
		n.Kinds = memberKinds(id)
	}
	return n, g != nil
}

// Deny removes kinds from the host called name. Its entry stays, also once
// empty: without one the host would have what membership gives.
func Deny(name string, kinds []string) error {
	if err := checkKinds(kinds); err != nil {
		return err
	}
	unlock, err := lockGrants()
	if err != nil {
		return err
	}
	id, p, err := pinByName(name)
	if err != nil {
		unlock()
		var e *core.Error
		if errors.As(err, &e) && e.Reason == "not_found" {
			return deny(name, kinds, false) // a host no longer pinned: by the name its entry has
		}
		return err
	}
	defer unlock()
	gs := loadGrants()
	g, _ := entryFor(gs, id, p)
	g.Name, g.At = p.Name, time.Now().UTC().Format(time.RFC3339)
	g.Kinds = slices.DeleteFunc(g.Kinds, func(k string) bool { return slices.Contains(kinds, k) })
	if g.Kinds == nil {
		g.Kinds = []string{}
	}
	gs[id] = g
	return writeJSON(allowPath(), gs, 0o600)
}

func deny(name string, kinds []string, agents bool) error {
	unlock, err := lockGrants()
	if err != nil {
		return err
	}
	defer unlock()
	gs := loadGrants()
	pins := loadPins()
	for key, g := range gs {
		isAgent := key != g.HostID
		if isAgent != agents || (agents && !slices.Contains(g.Kinds, kinds[0])) {
			continue
		}
		// The host's name now; the name at grant time only for a host
		// no longer pinned.
		current := g.Name
		if p := pins[g.HostID]; p != nil {
			current = p.Name
		}
		if strings.EqualFold(current, name) {
			g.Kinds = slices.DeleteFunc(g.Kinds, func(k string) bool { return slices.Contains(kinds, k) })
			if len(g.Kinds) == 0 {
				delete(gs, key)
			}
			return writeJSON(allowPath(), gs, 0o600)
		}
	}
	return failErr("not_found", "%s has no grant here", name)
}

// Allowed says whether the host with this ID may ask for kind (permit).
func Allowed(hostID, kind string) bool { return permit(hostID, kind) == "" }

func validGrant(hostID string, g *Grant) bool {
	p := loadPins()[hostID]
	return g != nil && g.HostID == hostID && p != nil && p.Changed == nil && g.OrgID == orgID() &&
		g.Fingerprint == p.Keys.Fingerprint()
}

func agentKind(kind string) (string, error) {
	if kind != "spawn" && kind != "peek" {
		return "", failErr("usage", "only spawn and peek can be granted to agents")
	}
	return kind + ":agents", nil
}

// AllowAgents replaces one agent grant, separate from the user's grants.
// Team names are resolved once to IDs; nil teams for peek copies the current
// valid spawn agent grant's teams. max is a concurrency cap, not a budget.
func AllowAgents(name, kind string, teams []string, max int) (*Grant, error) {
	k, err := agentKind(kind)
	if err != nil {
		return nil, err
	}
	if max < 1 || max > 10 {
		return nil, failErr("usage", "--max must be 1 to 10")
	}
	var ids []string
	for _, name := range teams {
		if strings.TrimSpace(name) == "" {
			return nil, failErr("usage", "--teams needs local team names")
		}
		p, err := core.ResolveTeam(name)
		if err != nil {
			return nil, err
		}
		t, ok := p.Team()
		if !ok {
			return nil, failErr("usage", "%s has no valid TEAM file; migrate the team first", name)
		}
		if !slices.Contains(ids, t.ID) {
			ids = append(ids, t.ID)
		}
	}
	unlock, err := lockGrants()
	if err != nil {
		return nil, err
	}
	defer unlock()
	id, p, err := pinByName(name)
	if err != nil {
		return nil, err
	}
	gs := loadGrants()
	if kind == "peek" && teams == nil {
		spawn := gs[id+":spawn:agents"]
		if !validGrant(id, spawn) || !slices.Contains(spawn.Kinds, "spawn:agents") {
			return nil, failErr("usage", "peek --agents needs --teams or a spawn --agents grant")
		}
		ids = slices.Clone(spawn.Teams)
	}
	if len(ids) == 0 {
		return nil, failErr("usage", "--teams needs at least one local team")
	}
	sort.Strings(ids)
	g := &Grant{OrgID: orgID(), HostID: id, Name: p.Name, Fingerprint: p.Keys.Fingerprint(),
		Kinds: []string{k}, At: stamp(time.Now()), Teams: ids, Max: max}
	gs[id+":"+k] = g
	return g, writeJSON(allowPath(), gs, 0o600)
}

// DenyAgents removes only this kind's agent grant, leaving other grants.
func DenyAgents(name, kind string) error {
	k, err := agentKind(kind)
	if err != nil {
		return err
	}
	return deny(name, []string{k}, true)
}

// AgentAllowed checks only an agent grant for kind (spawn or peek), bound
// to this org, the host's current key, and the resolved local team ID.
// The returned max applies across all teams in that grant.
func AgentAllowed(hostID, kind, teamID string) (max int, ok bool) {
	k, err := agentKind(kind)
	if err != nil {
		return 0, false
	}
	g := loadGrants()[hostID+":"+k]
	if !validGrant(hostID, g) || !slices.Contains(g.Kinds, k) || !slices.Contains(g.Teams, teamID) || g.Max < 1 || g.Max > 10 {
		return 0, false
	}
	return g.Max, true
}

// GrantsText lists what other hosts may ask this one for, for sunstack org
// allow with no arguments.
func GrantsText() string {
	gs := loadGrants()
	var b strings.Builder
	fmt.Fprintf(&b, "Every host of the org may %s here (joining is the permission). spawn and update need sunstack org trust <host> once.\n", strings.Join(memberDefault, ", "))
	b.WriteString("Take a kind back from one host with sunstack org deny <host> peek|spawn|update.\n")
	if len(gs) > 0 {
		b.WriteString("Hosts set apart, each with exactly these:\n")
	}
	ids := make([]string, 0, len(gs))
	for id := range gs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	hasAgents := false
	for _, id := range ids {
		g := gs[id]
		name := g.Name
		state := ""
		if p := loadPins()[g.HostID]; p != nil {
			name = p.Name
			if p.Changed != nil || p.Keys.Fingerprint() != g.Fingerprint {
				state = "  (void: its key changed since; grant again after sunstack org trust)"
			}
		}
		kinds := strings.Join(g.Kinds, ", ")
		if kinds == "" {
			kinds = "nothing"
		}
		if len(g.Teams) > 0 {
			hasAgents = true
			fmt.Fprintf(&b, "  %s: %s, teams %s, max %d, key %s, age %s%s\n", name, kinds, strings.Join(teamNames(g.Teams), ", "), g.Max, g.Fingerprint, core.SSHAge(g.At), state)
		} else {
			fmt.Fprintf(&b, "  %s: %s, key %s%s\n", name, kinds, g.Fingerprint, state)
		}
	}
	if hasAgents {
		b.WriteString("Agent requests are not built yet, so agent grants have no effect.\n")
	}
	var control []string
	for id, p := range loadPins() {
		if permit(id, controlKind) == "" {
			control = append(control, p.Name)
		}
	}
	sort.Strings(control)
	if len(control) == 0 {
		control = []string{"none"}
	}
	fmt.Fprintf(&b, "Hosts whose user may open a terminal here (sunstack org trust <host> --control): %s\n", strings.Join(control, ", "))
	b.WriteString("Session lists and reads other hosts made here are recorded in " + core.ReadLogPath() + "\n")
	return b.String()
}

// teamNames names granted team IDs by this host's index, keeping the ID for
// a team no longer indexed.
func teamNames(ids []string) []string {
	names := map[string]string{}
	for _, p := range core.IndexedProjects() {
		if t, ok := p.Team(); ok && t.ID != "" {
			names[t.ID] = t.Name
		}
	}
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = id
		if n := names[id]; n != "" {
			out[i] = n
		}
	}
	return out
}

// GrantWarning is what each kind exposes, printed when it is granted.
func GrantWarning(kinds []string) string {
	var b strings.Builder
	for _, k := range kinds {
		switch k {
		case "peek":
			b.WriteString("  peek: shows up to 50 lines of a session's pane, the list of this host's sessions, running or not,\n")
			b.WriteString("        and each one's facts, prompts and replies (sunstack sessions --host, sunstack session <host>:<id>),\n")
			b.WriteString("        to that host's user and, for the session calls, its Claude and Codex sessions. May include secrets\n")
		case "spawn":
			b.WriteString("  spawn: starts Claude or Codex as you on this host, in a team folder\n")
		case "update":
			b.WriteString("  update: replaces sunstack on this host and restarts its connector\n")
		case "spawn:agents":
			b.WriteString("  spawn:agents: agents of that host may start Claude or Codex sessions as you, in these teams, under this host's permission rules\n  repeated jobs keep costing; max limits concurrency, not a budget\n")
		case "peek:agents":
			b.WriteString("  peek:agents: shows every pane in these teams, your own sessions included; pane text may include secrets\n")
		}
	}
	return b.String()
}
