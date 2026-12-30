package web

import (
	"cmp"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
	"github.com/Lucklyric/sunstack/internal/hub"
)

// pin is a session that the user keeps on top. The dashboard has the same
// ones, in its file: by folder, role and name, so that a new session of that
// name is the pinned one too, once the session it was set for is gone.
type pin struct {
	Folder   string `json:"folder"`
	Role     string `json:"role"`
	Name     string `json:"name"`
	ID       string `json:"id"`
	Pane     string `json:"pane"`
	Tool     string `json:"tool"`
	Launcher string `json:"launcher"`
}

func pinsPath() string { return filepath.Join(core.Home(), "dashboard.json") }

// pinsMost is how many a host can have.
const pinsMost = 50

var pinsMu sync.Mutex

// readPins gives the pins by host ID, and the whole file, whose other parts
// are the dashboard's.
func readPins() (pins map[string][]pin, file map[string]json.RawMessage, err error) {
	pins, file = map[string][]pin{}, map[string]json.RawMessage{}
	b, err := os.ReadFile(pinsPath())
	if errors.Is(err, fs.ErrNotExist) {
		return pins, file, nil
	}
	if err == nil {
		err = json.Unmarshal(b, &file)
	}
	if err == nil && file["pins"] != nil {
		err = json.Unmarshal(file["pins"], &pins)
	}
	if file == nil { // it says null
		file = map[string]json.RawMessage{}
	}
	if pins == nil {
		pins = map[string][]pin{}
	}
	return pins, file, err
}

// pinFor is what the dashboard would write for a session.
func pinFor(s *core.HostSession) pin {
	label, _, _ := strings.Cut(s.Label, "@")
	name, _, _ := strings.Cut(s.Name, "@")
	if task, ok := strings.CutPrefix(label, s.Agent+"_"); ok && s.Agent != "" && task != "" {
		name = task
	} else if s.Agent == "" {
		name = cmp.Or(name, label)
	}
	return pin{Folder: cmp.Or(s.TeamRoot, s.Cwd), Role: s.Agent, Name: cmp.Or(name, s.Tool), ID: s.SessionID, Pane: s.Pane, Tool: s.Tool, Launcher: s.Launcher}
}

// pinned is the place of a session among its host's pins, from 1, or 0. here
// are the IDs of the sessions that the host has now.
func pinned(pins []pin, here map[string]bool, s *core.HostSession) int {
	if s.SessionID == "" {
		return 0
	}
	if i := slices.IndexFunc(pins, func(p pin) bool { return p.ID == s.SessionID }); i >= 0 {
		return i + 1
	}
	p := pinFor(s)
	return 1 + slices.IndexFunc(pins, func(x pin) bool {
		return x.Folder == p.Folder && x.Role == p.Role && x.Name == p.Name && !(x.ID != "" && here[x.ID])
	})
}

// eachSession calls fn with every session of a host that the lists show.
func eachSession(o *core.Org, fn func(s *core.HostSession, team string)) {
	all := func(ss []*core.HostSession, team string) {
		for _, s := range ss {
			if !s.Headless && s.Status != "not seen" {
				fn(s, team)
			}
		}
	}
	for _, t := range o.Teams {
		for _, a := range t.Agents {
			all(a.Sessions, t.Name)
		}
		all(t.Free, t.Name)
	}
	for _, g := range o.Free {
		all(g.Sessions, "")
	}
}

func sessionIDs(o *core.Org) map[string]bool {
	ids := map[string]bool{}
	eachSession(o, func(s *core.HostSession, _ string) { ids[s.SessionID] = true })
	return ids
}

// Pin keeps a session on top of the lists, or no more.
func (Here) Pin(host, session string, on bool) error {
	v := hub.LoadSeen(time.Now())
	if v == nil { // in no org
		me := core.ThisHost()
		v = &hub.OrgView{Hosts: []*hub.HostView{{ID: me.ID, Name: core.LocalHostName(), You: true}}}
	}
	for _, h := range v.Hosts {
		if h.Name != host {
			continue
		}
		o := h.Org
		if h.You {
			o = hub.OrgHere()
		}
		if o != nil {
			return setPin(h.ID, o, session, on)
		}
	}
	return &core.Error{Reason: "not_found", Msg: "nothing is known of " + host + " now"}
}

func setPin(hostID string, o *core.Org, session string, on bool) error {
	var s *core.HostSession
	eachSession(o, func(x *core.HostSession, _ string) {
		if x.SessionID == session {
			s = x
		}
	})
	if s == nil {
		return &core.Error{Reason: "not_found", Msg: "the session is no longer there"}
	}
	pinsMu.Lock()
	defer pinsMu.Unlock()
	all, file, err := readPins()
	if err != nil { // never written over
		return &core.Error{Reason: "fs", Msg: "the pins cannot be read: " + err.Error()}
	}
	at := pinned(all[hostID], sessionIDs(o), s)
	switch {
	case on == (at > 0):
		return nil
	case on && len(all[hostID]) >= pinsMost:
		return &core.Error{Reason: "too_many", Msg: "no more than 50 sessions of a host can be pinned"}
	case on:
		all[hostID] = append(all[hostID], pinFor(s))
	default:
		all[hostID] = slices.Delete(all[hostID], at-1, at)
	}
	if len(all[hostID]) == 0 {
		delete(all, hostID)
	}
	delete(file, "pins")
	if len(all) > 0 {
		file["pins"], _ = json.Marshal(all)
	}
	b, err := json.MarshalIndent(file, "", "  ")
	if err == nil {
		err = core.WriteFile(pinsPath(), append(b, '\n'), 0o600)
	}
	if err != nil {
		return &core.Error{Reason: "fs", Msg: err.Error()}
	}
	core.TellChange() // every open page, and the popup's rows
	return nil
}
