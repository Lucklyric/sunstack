package hub

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
)

// Alerts (sunstack alerts): while the user has them on, the connector tells
// the user once when a session begins to wait for them, and keeps the list
// of the waiting sessions for the tmux status line and the jump key. The
// changes come from a Watcher, so an alert and an event are one decision.

// Alerts is the user's choice, in <home>/alerts.json. Off unless on.
type Alerts struct {
	On bool `json:"on"`
}

func alertsPath() string  { return filepath.Join(core.Home(), "alerts.json") }
func waitingPath() string { return filepath.Join(core.Home(), "cache", "waiting.json") }

// LoadAlerts reads the choice.
func LoadAlerts() Alerts {
	var a Alerts
	_ = readJSON(alertsPath(), &a)
	return a
}

// SetAlerts records the choice.
func SetAlerts(on bool) error { return writeJSON(alertsPath(), Alerts{On: on}, 0o600) }

// WaitingSession is one session that waits for the user.
type WaitingSession struct {
	Host    string `json:"host"`
	Session string `json:"session"`
	Name    string `json:"name"`  // its Sunstack name, else its folder's name
	Since   string `json:"since"` // when it was first seen waiting
	Pane    string `json:"pane,omitempty"`
	Socket  string `json:"socket,omitempty"`
}

// WaitingList is what the connector last saw, the longest wait first.
type WaitingList struct {
	At       string            `json:"at"`
	Sessions []*WaitingSession `json:"sessions"`
}

// waitingFor is how long the list may be used: past it, no connector
// refreshes it and the count is unknown.
const waitingFor = time.Minute

// Waiting returns the list, and whether it is recent enough to use.
func Waiting(now time.Time) (*WaitingList, bool) {
	l := &WaitingList{}
	if readJSON(waitingPath(), l) != nil {
		return l, false
	}
	at, ok := parseStamp(l.At)
	return l, ok && now.Sub(at) < waitingFor
}

// alertEvery is how often the connector looks for new changes.
const alertEvery = 2 * time.Second

// WatchAlerts runs for as long as the connector does, connected or not.
func WatchAlerts(logw io.Writer) {
	var w *Watcher
	since := map[string]string{} // host and session, to when it began to wait
	for ; ; rest(w) {
		if !LoadAlerts().On {
			if w != nil {
				w = nil
				os.Remove(waitingPath())
			}
			continue
		}
		if w == nil {
			w = &Watcher{History: true}
			// A connector that restarts goes on with the times it had.
			since = map[string]string{}
			if l, _ := Waiting(time.Now()); l != nil {
				for _, s := range l.Sessions {
					since[s.Host+" "+s.Session] = s.Since
				}
			}
		}
		changes, _, _ := w.Poll()
		l := waitingNow(w, since)
		if err := writeJSON(waitingPath(), l, 0o600); err != nil {
			fmt.Fprintf(logw, "%s alerts: %v\n", stamp(time.Now()), err)
		}
		var fresh []*WaitingSession
		for _, c := range changes {
			for _, s := range l.Sessions {
				if s.Host == c.Host && s.Session == c.ID && !lookedAt(s) {
					fresh = append(fresh, s)
				}
			}
		}
		if text := alertText(fresh); text != "" {
			if err := notify("Sunstack: needs you", text); err != nil {
				fmt.Fprintf(logw, "%s alerts: no notification: %v\n", stamp(time.Now()), err)
			}
		}
	}
}

func rest(w *Watcher) {
	if w == nil {
		time.Sleep(alertEvery)
		return
	}
	w.Rest(alertEvery)
}

// WaitingNow is waitingNow for another reader with its own watcher, which
// keeps in since when each session began to wait.
func WaitingNow(w *Watcher, since map[string]string) *WaitingList { return waitingNow(w, since) }

// waitingNow is the list from what the watcher sees now. A host that cannot
// be seen has no part in it.
func waitingNow(w *Watcher, since map[string]string) *WaitingList {
	now := stamp(time.Now())
	l := &WaitingList{At: now, Sessions: []*WaitingSession{}}
	still := map[string]bool{}
	for host, sessions := range w.Seeing() {
		for _, s := range sessions {
			if s.State != "pending" {
				continue
			}
			k := host + " " + s.ID
			still[k] = true
			if since[k] == "" {
				since[k] = now
			}
			x := &WaitingSession{Host: host, Session: s.ID, Name: s.Label, Since: since[k]}
			if x.Name == "" {
				x.Name = filepath.Base(s.Folder)
			}
			if host == core.LocalHostName() {
				x.Pane, x.Socket = s.Place()
			}
			l.Sessions = append(l.Sessions, x)
		}
	}
	for k := range since {
		if !still[k] {
			delete(since, k)
		}
	}
	sort.Slice(l.Sessions, func(i, j int) bool {
		a, b := l.Sessions[i], l.Sessions[j]
		if a.Since != b.Since {
			return a.Since < b.Since
		}
		return a.Host+a.Session < b.Host+b.Session
	})
	return l
}

// alertText is one notification for the sessions that began to wait.
func alertText(ss []*WaitingSession) string {
	var names []string
	for _, s := range ss {
		names = append(names, s.Name+" on "+s.Host)
	}
	if len(names) > 3 {
		names = append(names[:3], fmt.Sprintf("and %d more", len(ss)-3))
	}
	return core.VisibleControls(strings.Join(names, ", "))
}

// lookedAt reports whether the user looks at the session's pane right now: a
// tmux client that has the terminal's focus shows it. Without tmux's
// focus-events that cannot be told, and it is false. A client of control mode
// always says that it has the focus: it is a program, as the app's terminal.
func lookedAt(s *WaitingSession) bool {
	if s.Pane == "" {
		return false
	}
	out, err := exec.Command("tmux", core.TmuxArgs(s.Socket, "list-clients", "-F", "#{focus-events} #{client_control_mode} #{pane_id} #{client_flags}")...).Output()
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) == 4 && f[0] == "1" && f[1] != "1" && f[2] == s.Pane && contains(strings.Split(f[3], ","), "focused") {
			return true
		}
	}
	return false
}

// notify shows a desktop notification: Notification Center on macOS, and
// notify-send on Linux when it is there. The text is an argument, never part
// of a script.
func notify(title, text string) error {
	args := []string{"notify-send", "--", title, text}
	if runtime.GOOS == "darwin" {
		args = []string{"osascript", "-e", "on run argv", "-e", "display notification (item 2 of argv) with title (item 1 of argv)", "-e", "end run", title, text}
	} else if _, err := exec.LookPath(args[0]); err != nil {
		return nil
	}
	cmd := exec.Command(args[0], args[1:]...)
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		_ = cmd.Process.Kill()
		return fmt.Errorf("%s did not answer", args[0])
	}
}
