package hub

import (
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
)

// Watcher gives core.Tracker its looks: this host's from its connector (or
// its own look at the processes when no connector runs), another host's from
// the snapshot the connector received. It asks no host for anything.
type Watcher struct {
	core.Tracker
	Hosts []string // only these hosts; nil for this host and every other of the org
	// History: report every change the looks show, for a reader that follows
	// them. A reader that asks for the state now leaves it unset.
	History bool

	last   time.Time // of the last look at this host
	stamp  time.Time // of what the connector knows, when it was last read
	took   time.Time // when this process took it
	failed int       // looks at this host in a row that were incomplete
}

// WatchEvery is how often a watcher looks for a new look. A change the
// connector tells of ends the wait at once.
const WatchEvery = time.Second

// Rest waits until there may be something new, at most for most.
func (w *Watcher) Rest(most time.Duration) {
	for end := time.Now().Add(most); time.Now().Before(end); time.Sleep(min(100*time.Millisecond, max(time.Until(end), 0))) {
		if fi, err := os.Stat(core.ChangeStamp()); err == nil && !fi.ModTime().Equal(w.stamp) {
			w.stamp = fi.ModTime()
			return
		}
	}
}

func (w *Watcher) covers(host string) bool { return w.Hosts == nil || slices.Contains(w.Hosts, host) }

// take is a look at this host. reason says why its sessions cannot be seen.
func (w *Watcher) take(l core.Look, failed []string) (changes []core.Change, panes []core.PaneChange, reason string) {
	w.last, w.took = l.At, time.Now()
	panes = w.SeePanes(l)
	changes = w.See(l)
	// One incomplete look is a process that ended meanwhile.
	if w.failed++; len(failed) == 0 {
		w.failed = 0
	} else if w.failed >= 3 {
		reason = "scan_failed_" + strings.Join(failed, "_")
	}
	return changes, panes, reason
}

// Confirm looks at this host's processes itself, now. The connector's look
// can have a state from before it: tmux does not tell of every turn. ok is
// false when a CLI's sessions could not be listed.
func (w *Watcher) Confirm() (changes []core.Change, ok bool) {
	never := time.Now().Add(time.Hour) // no look that is kept is newer
	l, failed, _ := core.LookHere(w.Sessions(core.LocalHostName()), never, true, w.History)
	changes, _, reason := w.take(l, failed)
	w.Lost(core.LocalHostName(), reason, time.Now())
	return changes, len(failed) == 0
}

// Poll takes the looks that are new and returns the changes they show.
func (w *Watcher) Poll() (changes []core.Change, panes []core.PaneChange, hosts []*core.HostChange) {
	now := time.Now()
	lost := func(host, reason string) {
		if c := w.Lost(host, reason, now); c != nil {
			hosts = append(hosts, c)
		}
	}
	if me := core.LocalHostName(); w.covers(me) {
		// A connector looks every snapEvery. Without its look, this process
		// makes one half as often again: a look costs seconds of CPU time.
		due := now.Sub(w.took) > snapEvery()*3/2
		if l, failed, ok := core.LookHere(w.Sessions(me), w.last, due, w.History); ok {
			c, p, reason := w.take(l, failed)
			changes, panes = append(changes, c...), append(panes, p...)
			lost(me, reason)
		}
	}
	v := LoadView(now)
	if v == nil {
		return changes, panes, hosts
	}
	for _, h := range v.Hosts {
		if h.You || !w.covers(h.Name) {
			continue
		}
		if h.Org != nil {
			l := core.LookAt(h.Org, h.Name, w.Sessions(h.Name))
			panes = append(panes, w.SeePanes(l)...)
			changes = append(changes, w.See(l)...)
		}
		_, _, _, already := w.Seen(h.Name, "")
		switch {
		case h.State == "live" && h.Org != nil:
			lost(h.Name, "")
		case h.State == "live":
			lost(h.Name, "no_snapshot")
		case already != "": // asked once: the answer takes the connector's lock
		case !ConnectorRunning():
			lost(h.Name, "no_connector") // this host hears of no other
		default:
			lost(h.Name, "no_contact")
		}
	}
	return changes, panes, hosts
}
