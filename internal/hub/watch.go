package hub

import (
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

	last   time.Time // when the last look at this host began
	took   time.Time // when this process took it
	failed int       // looks at this host in a row that were incomplete
}

// WatchEvery is how often a watcher looks for a new look.
const WatchEvery = time.Second

func (w *Watcher) covers(host string) bool { return w.Hosts == nil || slices.Contains(w.Hosts, host) }

// Poll takes the looks that are new and returns the changes they show.
func (w *Watcher) Poll() (changes []core.Change, hosts []*core.HostChange) {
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
			w.last, w.took = l.At, time.Now()
			changes = append(changes, w.See(l)...)
			reason := ""
			// One incomplete look is a process that ended meanwhile.
			if w.failed++; len(failed) == 0 {
				w.failed = 0
			} else if w.failed >= 3 {
				reason = "scan_failed_" + strings.Join(failed, "_")
			}
			lost(me, reason)
		}
	}
	v := LoadView(now)
	if v == nil {
		return changes, hosts
	}
	for _, h := range v.Hosts {
		if h.You || !w.covers(h.Name) {
			continue
		}
		if h.Org != nil {
			changes = append(changes, w.See(core.LookAt(h.Org, h.Name, w.Sessions(h.Name)))...)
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
	return changes, hosts
}
