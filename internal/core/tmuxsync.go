package core

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// tmux sync. tmux is the truth about windows and panes, whoever changed
// them, so the connector has tmux tell it about every change.
//
// Its hooks do two things and start no process: they count, and they wake
// who waits (tmux wait-for). The counts are pane options that only go up, so
// nothing is lost however late they are read, and nothing grows. tmux never
// waits for Sunstack. With no connector the hooks only count.
//
//	@sunstack_in     inputs a tmux command sent to the pane (send-keys, paste-buffer)
//	@sunstack_own    the ones Sunstack sent (its mark goes in the same command)
//	@sunstack_seen   the ones of others that are in the log already
//	@sunstack_ended  the panes that ended by themselves (%5) or that
//	                 Sunstack closed (own:%5), the last ones
//	@sunstack_woke   a signal is out that no reader has taken
//
// Of two signals with nobody waiting the second takes the first back. So
// there is never a second one: the reader clears the mark when it reads.
//
// The typed text is in #{hook_arguments}: it is never read.

const (
	countKeys = "set-option -pF @sunstack_in '#{e|+:0#{@sunstack_in},1}' ; "
	endedKept = "#{=-600:@sunstack_ended}"
)

// tmuxHooks are the hooks, at an index of their own beside the user's. A
// key binding of copy mode and a mouse event run send-keys with -X or -M:
// that is no input.
func tmuxHooks(signal string) [][3]string {
	wakeSync := "if-shell -F '#{@sunstack_woke}' '' { set-option -g @sunstack_woke 1 ; wait-for -S " + signal + " }"
	return [][3]string{
		{"-g", "after-send-keys", "if-shell -F '#{?hook_flag_X,1,#{hook_flag_M}}' '' { " + countKeys + wakeSync + " }"},
		{"-g", "after-paste-buffer", countKeys + wakeSync},
		{"-gw", "pane-exited", "set-option -gF @sunstack_ended '" + endedKept + " #{hook_pane}' ; " + wakeSync},
		{"-g", "after-split-window", wakeSync},
		{"-g", "after-new-window", wakeSync},
		{"-g", "after-new-session", wakeSync},
		{"-g", "after-kill-pane", wakeSync},
		{"-gw", "window-layout-changed", wakeSync},
		{"-g", "window-linked", wakeSync},
		{"-g", "window-unlinked", wakeSync},
		{"-gw", "window-renamed", wakeSync},
		{"-g", "session-renamed", wakeSync},
		{"-g", "session-closed", wakeSync},
	}
}

// setTmuxHooks sets them all, again and again: a config that is read again
// can have cleared them. One that this tmux does not have is left out, and
// the timed look sees that change.
func setTmuxHooks(socket, signal string) {
	var all []string
	for _, h := range tmuxHooks(signal) {
		all = append(all, "set-hook", h[0], h[1]+"[1043]", h[2], ";")
	}
	if _, err := quickTmux(socket, all[:len(all)-1]...); err != nil {
		for _, h := range tmuxHooks(signal) {
			_, _ = quickTmux(socket, "set-hook", h[0], h[1]+"[1043]", h[2])
		}
	}
}

// ownMark is what goes behind a tmux command of Sunstack's own that types
// into a pane or closes it. tmux runs both as one, and no mark is left when
// the command failed.
func ownMark(args []string) []string {
	i := slices.Index(args, "-t")
	if i < 0 || i+1 >= len(args) {
		return nil
	}
	pane := args[i+1]
	switch args[0] {
	case "send-keys", "paste-buffer":
		return []string{";", "set-option", "-pF", "-t", pane, "@sunstack_own", "#{e|+:0#{@sunstack_own},1}"}
	case "kill-pane":
		return []string{";", "set-option", "-gF", "@sunstack_ended", endedKept + " own:" + pane}
	}
	return nil
}

// paneFormat is what every look at the panes asks for (parsePanes).
const paneFormat = "#{pane_tty}\t#{pane_id}\t#{session_name}:#{window_index}.#{pane_index}\t#{@sunstack_label}\t#{pane_current_command}\t#{@sunstack_launcher}\t#{@sunstack_started_by}\t#{window_name}\t#{pid}\t#{@sunstack_resume}" +
	"\t#{@sunstack_in}\t#{@sunstack_own}\t#{@sunstack_seen}\t#{window_id}\t#{pane_current_path}"

func parsePanes(socket, out string) []paneInfo {
	var ps []paneInfo
	for _, l := range strings.Split(out, "\n") {
		f := strings.SplitN(l, "\t", 15)
		if len(f) != 15 {
			continue
		}
		n := func(s string) int64 { v, _ := strconv.ParseInt(s, 10, 64); return v }
		ps = append(ps, paneInfo{tty: strings.TrimPrefix(f[0], "/dev/"), id: f[1], where: f[2], socket: socket, label: f[3], cmd: f[4], launcher: f[5], starter: f[6], window: f[7], server: f[8], resume: f[9],
			in: n(f[10]), own: n(f[11]), seen: n(f[12]), windowID: f[13], cwd: f[14]})
	}
	return ps
}

// SeenPane is one tmux pane of a look, with or without a session in it. Its
// window's name and its title are not in it: a CLI writes them from the
// conversation.
type SeenPane struct {
	Pane    string `json:"pane"`
	Server  string `json:"server"` // tells the panes of two tmux servers apart
	Where   string `json:"where"`  // tmux session:window.pane
	Window  string `json:"window"`
	Command string `json:"command,omitempty"`
	Folder  string `json:"folder,omitempty"`
	Session string `json:"session,omitempty"`
	Tool    string `json:"tool,omitempty"`
}

func seenPanes(ps []paneInfo, sessions []*HostSession) []SeenPane {
	in := map[string]*HostSession{}
	for _, s := range sessions {
		if s.Pane != "" {
			in[s.TTY] = s
		}
	}
	out := []SeenPane{}
	for _, p := range ps {
		x := SeenPane{Pane: p.id, Server: serverKey(p), Where: p.where, Window: p.windowID, Command: p.cmd, Folder: p.cwd}
		if s := in[p.tty]; s != nil {
			x.Session, x.Tool = s.SessionID, s.Tool
		}
		out = append(out, x)
	}
	slices.SortFunc(out, func(a, b SeenPane) int { return strings.Compare(a.Server+a.Pane, b.Server+b.Pane) })
	return out
}

func serverKey(p paneInfo) string {
	sum := sha256.Sum256([]byte(p.socket + " " + p.server))
	return hex.EncodeToString(sum[:4])
}

// ---- the follower ----

const (
	syncEvery  = 10 * time.Second       // the hooks are set again, and the panes looked at without a signal
	syncJoin   = 100 * time.Millisecond // signals this close together are one look
	settleStep = 250 * time.Millisecond
	// settleFor is how long a touched pane is looked at again: a CLI takes a
	// moment to start its turn, or to end after its pane was closed.
	settleFor  = 2500 * time.Millisecond
	closeJudge = 300 * time.Millisecond // tmux says that a pane ended after the pane is gone
	inputQuiet = 2 * time.Second        // a run of direct inputs is one line of the log
	inputMost  = time.Minute
	// startFor is how long a touched pane with a CLI and no known session is
	// asked for one: Claude Code has it a few seconds after its start, Codex
	// from the first prompt on.
	startFor = 6 * time.Second
)

type followedPane struct {
	paneInfo
	touched time.Time
	session string // the session it holds, and its CLI
	tool    string
	cli     string // a CLI that runs there with no session known yet, as Codex before its first prompt
	unsaved bool   // seen is ahead of the pane's option
	// direct inputs since the last line of the log
	count       int64
	first, last time.Time
	before      bool // some of them came before this connector looked
	closed      time.Time
	asking      bool // its CLI is asked for its session
	asked       bool // for this touch it was, to no avail
	judged      bool // how it closed is settled, or cannot be told
}

type followedServer struct {
	server string
	panes  map[string]*followedPane
	order  []string
	gone   []*followedPane
	ended  string
}

type tmuxFollower struct {
	mu      sync.Mutex
	on      bool
	servers map[string]*followedServer // by socket
	base    []byte                     // the last look, as live.json has it
	sum     string
	settled bool
	found   map[string]time.Time // sessions started found, and when: a look that began before cannot have them
	changed func()               // a look differs from the one before
	look    func()               // a CLI runs in a pane and does not say which session: only a whole look can tell
}

var follower tmuxFollower

// FollowTmux follows the tmux servers of this host for the connector, for as
// long as it runs. changed is called after a look that differs, and look
// when only a look at all processes can tell more.
func FollowTmux(changed, look func()) {
	f := &follower
	f.mu.Lock()
	f.on, f.changed, f.look, f.servers = true, changed, look, map[string]*followedServer{}
	f.mu.Unlock()
	go f.settle()
	sock, _ := DefaultSocket()
	socks := []string{sock}
	if t := os.Getenv("TMUX"); t != "" {
		if s := strings.SplitN(t, ",", 2)[0]; !sameSocket(s, sock) {
			socks = append(socks, s)
		}
	}
	for _, s := range socks[1:] {
		go f.follow(s)
	}
	f.follow(socks[0])
}

// readArgs is one look at a server's panes: its first line is the server's
// own, then a line for each pane.
var readArgs = []string{"display-message", "-p", "#{socket_path}\t#{@sunstack_ended}", ";", "list-panes", "-a", "-F", paneFormat}

func (f *tmuxFollower) follow(socket string) {
	var signal atomic.Value
	go func() {
		for range time.Tick(syncEvery) {
			if s, _ := signal.Load().(string); s != "" && tmuxRuns(socket) {
				setTmuxHooks(socket, s)
				f.read(socket)
			}
		}
	}()
	for ; ; time.Sleep(time.Second) {
		if !tmuxRuns(socket) {
			continue
		}
		// A name of its own: what another reader left on the last one, or a
		// reader that was killed took from it, does not matter.
		name := "sunstack-sync-" + NewToken()
		setTmuxHooks(socket, name)
		_, _ = quickTmux(socket, "set-option", "-g", "@sunstack_woke", "")
		signal.Store(name)
		f.read(socket)
		for {
			// It ends at the next signal, at once when one came since the
			// last, or with the server.
			out, err := exec.Command("tmux", TmuxArgs(socket, append([]string{"wait-for", name, ";", "set-option", "-g", "@sunstack_woke", "", ";"}, readArgs...)...)...).Output()
			if err != nil || !f.take(socket, string(out)) {
				break
			}
			time.Sleep(syncJoin)
		}
		f.read(socket)
	}
}

// tmuxRuns asks the socket, not tmux: no process while there is no server.
func tmuxRuns(socket string) bool {
	c, err := net.DialTimeout("unix", socket, time.Second)
	if err == nil {
		c.Close()
	}
	return err == nil
}

func (f *tmuxFollower) read(socket string) {
	out, err := quickTmux(socket, readArgs...)
	if err != nil && tmuxRuns(socket) {
		return // it did not answer: that says nothing about its panes
	}
	f.take(socket, string(out))
}

// take compares a look at a server's panes with the one before. It reports
// whether the server answered.
func (f *tmuxFollower) take(socket, out string) bool {
	head, list, _ := strings.Cut(out, "\n")
	path, ended, ok := strings.Cut(head, "\t")
	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now()
	sv := f.servers[socket]
	if !ok {
		if sv != nil && len(sv.panes) > 0 { // the server is gone, and all its panes
			sv.end(now)
			f.refresh(now, now)
		}
		return false
	}
	rows := parsePanes(path, list)
	first := sv == nil || len(rows) > 0 && sv.server != rows[0].server
	if first {
		old := sv
		sv = &followedServer{panes: map[string]*followedPane{}}
		if old != nil {
			old.end(now)
			sv.gone = old.gone
		}
		f.servers[socket] = sv
	}
	sv.ended, sv.order = ended, nil
	here := map[string]bool{}
	for _, r := range rows {
		sv.server, here[r.id], sv.order = r.server, true, append(sv.order, r.id)
		p := sv.panes[r.id]
		if p == nil {
			p = &followedPane{paneInfo: r}
			sv.panes[r.id] = p
			if !first {
				p.touched = now
			}
		} else if r.in != p.in || r.where != p.where || r.cmd != p.cmd {
			p.touched, p.asked = now, false
			if r.cmd != p.cmd {
				p.cli = ""
			}
		}
		seen := max(p.seen, r.seen)
		p.paneInfo = r
		p.seen = seen
		if n := r.in - r.own - p.seen; n > p.count && !first && p.session+p.tool+p.cli == "" {
			p.seen, p.unsaved = p.seen+n, true // into a shell: that is no session's
		} else if n > p.count {
			if p.count == 0 {
				p.first = now
			}
			p.count, p.last, p.before = n, now, p.before || first
		}
	}
	for id, p := range sv.panes {
		if !here[id] {
			p.closed, p.touched = now, now
			sv.gone = append(sv.gone, p)
			delete(sv.panes, id)
		}
	}
	f.refresh(now, now.Add(-settleFor))
	return true
}

// end makes every pane one that is gone. Nothing says how a server ended.
func (sv *followedServer) end(now time.Time) {
	for _, p := range sv.panes {
		p.closed, p.judged = now, true
		sv.gone = append(sv.gone, p)
	}
	sv.panes, sv.order = map[string]*followedPane{}, nil
}

// settle looks again at the panes that were just touched, judges the closed
// ones and writes the log.
func (f *tmuxFollower) settle() {
	for range time.Tick(settleStep) {
		var read []string
		f.mu.Lock()
		now, active := time.Now(), false
		for sock, sv := range f.servers {
			for _, p := range sv.panes {
				active = active || now.Sub(p.touched) < settleFor
				if p.session+p.tool == "" && !p.asking && !p.asked && !p.touched.IsZero() {
					p.asking = true
					go f.started(p, p.paneInfo, now.Sub(p.touched) > startFor)
				}
				if p.count > 0 && (now.Sub(p.last) > inputQuiet || now.Sub(p.first) > inputMost) || p.unsaved && now.Sub(p.touched) > inputQuiet {
					f.logInput(p)
				}
			}
			sv.gone = slices.DeleteFunc(sv.gone, func(p *followedPane) bool { return p.judged && now.Sub(p.closed) > settleFor })
			for _, p := range sv.gone {
				active = true
				if p.count > 0 {
					f.logInput(p)
				}
				if !p.judged && now.Sub(p.closed) > closeJudge {
					read = append(read, sock)
				}
			}
		}
		if active || f.settled {
			// Once more after the last: that look is of settled panes.
			f.refresh(now, now.Add(-settleFor-settleStep))
			f.settled = active
		}
		f.mu.Unlock()
		for _, sock := range slices.Compact(read) {
			f.judge(sock)
		}
	}
}

// started asks the CLI in the foreground of a touched pane for its session,
// and only that one. With last, and a CLI there that gives none, all
// processes are looked at.
func (f *tmuxFollower) started(p *followedPane, at paneInfo, last bool) {
	s, cli := sessionIn(at)
	runs := cli != ""
	f.mu.Lock()
	defer f.mu.Unlock()
	p.asking = false
	p.cli = ""
	if s == nil {
		p.cli = cli
		if last || !runs && time.Since(p.touched) > settleFor {
			p.asked = true
			if runs && f.look != nil {
				f.look()
			}
		}
		return
	}
	// Known elsewhere already: the next whole look settles it.
	p.asked = !f.adopt(s, at)
}

// adopt takes a session that started into the last look.
func (f *tmuxFollower) adopt(s *HostSession, at paneInfo) bool {
	var l liveLook
	if json.Unmarshal(f.base, &l) != nil || slices.ContainsFunc(l.Sessions, func(x liveSession) bool {
		return x.HostSession != nil && (x.PID == s.PID || x.SessionID == s.SessionID)
	}) {
		return false
	}
	l.Sessions = append(l.Sessions, liveSession{HostSession: s, Socket: at.socket, Window: at.window, Transcript: s.Transcript, ConfigDir: s.ConfigDir})
	f.base, _ = json.Marshal(l)
	now := time.Now()
	if f.found == nil {
		f.found = map[string]time.Time{}
	}
	f.found[s.SessionID] = now
	f.refresh(now, now.Add(-settleFor))
	return true
}

// sessionIn is the session of the CLI in the foreground of a pane, from what
// its own process has, or only that CLI's name.
func sessionIn(p paneInfo) (*HostSession, string) {
	if pid, _, ok := paneToolProc(p.socket, p.id, "claude"); ok {
		for _, dir := range append([]string{""}, readClaudeDirs()...) {
			c := claudeFile(dir, pid, "")
			if c.SessionID == "" || c.Status == "" {
				continue
			}
			s := &HostSession{Tool: "claude", Kind: "interactive", PID: pid, SessionID: c.SessionID, Cwd: c.Cwd, Status: c.Status, TTY: p.tty, ConfigDir: dir, Headless: c.Entrypoint == headless}
			s.Transcript = claudeTranscriptIn(dir, c.SessionID)
			return s, "claude"
		}
		return nil, "claude"
	}
	if pid, _, ok := paneToolProc(p.socket, p.id, "codex"); ok {
		files, cwd, err := openFiles(pid)
		r := mainRollout(files)
		if err != nil && r == "" || r == "" || !inCodexHomes(r, []string{codexHome()}) {
			return nil, "codex"
		}
		s := &HostSession{Tool: "codex", Kind: "interactive", PID: pid, TTY: p.tty, Cwd: cwd, Transcript: r}
		s.SessionID, s.Status, s.Activity = codexRollout(r)
		if s.SessionID == "" || s.Status == "" {
			return nil, "codex" // its file has only begun
		}
		return s, "codex"
	}
	return nil, ""
}

// judge says of the panes that closed with a session in them whether they
// ended by themselves, were closed by Sunstack, or by a tmux command.
func (f *tmuxFollower) judge(socket string) {
	out, err := quickTmux(socket, "display-message", "-p", "#{pid}\t#{@sunstack_ended}")
	server, ended, _ := strings.Cut(strings.TrimSpace(string(out)), "\t")
	f.mu.Lock()
	defer f.mu.Unlock()
	sv := f.servers[socket]
	if sv == nil {
		return
	}
	for _, p := range sv.gone {
		if p.judged || time.Since(p.closed) <= closeJudge {
			continue
		}
		p.judged = true
		names := strings.Fields(ended)
		// With the server gone or full of endings, nothing says how.
		if p.session+p.tool+p.cli == "" || err != nil || server != p.server || slices.Contains(names, p.id) || slices.Contains(names, "own:"+p.id) || len(names) > 80 {
			continue
		}
		_ = RecordOp(OpLine{Event: directTmux, Op: "close", Tool: p.tool + p.cli, Session: p.session, Pane: p.id})
	}
}

// directTmux is the event of a line about a tmux command that was not
// Sunstack's. tmux does not say whose it was.
const directTmux = "direct_tmux"

// logInput writes one line for the direct inputs since the last, when the
// pane holds a session.
func (f *tmuxFollower) logInput(p *followedPane) {
	n := p.count
	if n > 0 && p.session+p.tool+p.cli != "" {
		l := OpLine{Event: directTmux, Op: "input", Tool: p.tool + p.cli, Session: p.session, Pane: p.id, Count: n, First: liveStamp(p.first)}
		if p.before { // which session was in the pane then is not known
			l.Session, l.First, l.Reason = "", "", "not_followed"
		}
		if RecordOp(l) != nil {
			return // the next round tries again
		}
	}
	p.count, p.seen, p.before, p.unsaved = 0, p.seen+n, false, false
	if p.closed.IsZero() {
		_, _ = quickTmux(p.socket, "set-option", "-p", "-t", p.id, "@sunstack_seen", strconv.FormatInt(p.seen, 10))
	}
}

// refresh updates the last look at the processes with what tmux says now,
// and reads the state again of the sessions in the panes touched since.
// The caller holds f.mu.
func (f *tmuxFollower) refresh(now, since time.Time) *liveLook {
	var l liveLook
	if len(f.base) == 0 || json.Unmarshal(f.base, &l) != nil || now.Sub(l.At) > time.Minute {
		return nil
	}
	byTTY := map[string]*followedPane{}
	var rows []paneInfo
	gone := map[string]bool{} // panes that are no more, by terminal
	for _, sock := range slices.Sorted(maps.Keys(f.servers)) {
		sv := f.servers[sock]
		for _, id := range sv.order {
			if p := sv.panes[id]; p != nil {
				byTTY[p.tty] = p
				rows = append(rows, p.paneInfo)
			}
		}
		for _, p := range sv.gone {
			gone[p.tty] = true
		}
	}
	var kept []liveSession
	held := map[*followedPane]bool{}
	for _, s := range l.Sessions {
		if s.HostSession == nil {
			continue
		}
		p := byTTY[s.TTY]
		if s.TTY == "" || p != nil && gone[s.TTY] && s.Pane != p.id {
			p = nil // the terminal's number is another pane's now
		}
		if s.Kind == "background" {
			kept = append(kept, s)
			continue
		}
		if s.PID > 0 && (p == nil && (s.Pane != "" || gone[s.TTY]) || p != nil && !p.touched.Before(since)) {
			if procGone(s.PID, "") {
				continue
			}
			s.stateNow(p)
		}
		if p == nil {
			if s.Pane != "" {
				s.Pane, s.Where, s.Reach = "", "", "next prompt"
			}
		} else {
			s.Pane, s.Where, s.Reach = p.id, p.where, "nudge"
			if p.label != "" {
				s.Name = p.label
			}
		}
		if p != nil {
			held[p], p.session, p.tool = true, s.SessionID, s.Tool
			s.Socket, s.Window = p.socket, p.window
		} else if s.TTY != "" {
			s.Socket, s.Window = "", ""
		}
		kept = append(kept, s)
	}
	l.Sessions = kept
	for _, i := range l.Issues { // a Codex window whose thread is not known
		for _, p := range byTTY {
			if i.Pane == p.id && !held[p] {
				held[p], p.session, p.tool = true, "", "codex"
			}
		}
	}
	for _, p := range byTTY {
		if !held[p] {
			p.session, p.tool = "", ""
		} else {
			p.cli = ""
		}
	}
	l.Seen, l.Followed = now.UTC(), true
	l.Panes = seenPanes(rows, l.hostSessions())
	f.publish(&l)
	return &l
}

// stateNow reads the state of one running session from what its CLI keeps,
// without a look at the other processes.
func (s *liveSession) stateNow(p *followedPane) {
	switch s.Tool {
	case "claude":
		if st := claudeFile(s.ConfigDir, s.PID, s.SessionID).Status; st == "busy" || st == "idle" || st == "waiting" {
			s.Status = st
		}
	case "codex":
		if s.Transcript == "" {
			return
		}
		if _, st, a := codexRollout(s.Transcript); st != "" {
			s.Status, s.Activity = st, a
		}
		if p != nil {
			if screen := paneScreen(p.socket, p.id); screen != "" && paneWaits("codex", screen) {
				s.Status = "waiting"
			}
		}
	}
}

// publish keeps a look for the readers, and tells them when it differs.
func (f *tmuxFollower) publish(l *liveLook) {
	type row struct {
		ID     string `json:"session_id"`
		PID    int    `json:"pid,omitempty"`
		Status string `json:"status"`
		Pane   string `json:"pane"`
		Where  string `json:"where"`
	}
	rows := []row{}
	for _, s := range l.Sessions {
		rows = append(rows, row{s.SessionID, s.PID, s.Status, s.Pane, s.Where})
	}
	b, err := json.Marshal(map[string]any{"sessions": rows, "panes": l.Panes})
	if err != nil {
		return
	}
	differs := string(b) != f.sum
	if full, err := json.Marshal(l); err == nil {
		f.base = full
	}
	writeCache("live.json", l)
	if differs {
		f.sum = string(b)
		writeCache("now.json", map[string]any{"schema": 1, "sessions": rows})
		if f.changed != nil {
			go f.changed()
		}
	}
}

// whole takes a look at all processes that began at began. What tmux said
// meanwhile is newer, and counts.
func (f *tmuxFollower) whole(began time.Time, sessions []*HostSession, notes []string, issues []ScanIssue) []*HostSession {
	l := newLiveLook(began, sessions, notes, issues)
	l.Panes = seenPanes(slices.Collect(maps.Values(tmuxPanes())), sessions)
	f.mu.Lock()
	defer f.mu.Unlock()
	var last liveLook
	if len(f.found) > 0 && json.Unmarshal(f.base, &last) == nil {
		for _, s := range last.Sessions {
			if s.HostSession != nil && f.found[s.SessionID].After(began) && !slices.ContainsFunc(sessions, func(x *HostSession) bool { return x.SessionID == s.SessionID }) {
				l.Sessions = append(l.Sessions, s)
			}
		}
		maps.DeleteFunc(f.found, func(_ string, at time.Time) bool { return at.Before(began) })
	}
	f.base, _ = json.Marshal(l)
	if f.on && len(f.servers) > 0 {
		if n := f.refresh(time.Now(), began.Add(-settleFor)); n != nil {
			return n.hostSessions()
		}
	}
	f.publish(l)
	return l.hostSessions()
}

// ChangeStamp is a file that changes when what is known of this host's or
// another host's sessions and panes does. Readers look at its time.
func ChangeStamp() string { return cacheFile("now.json") }

// TellChange tells the readers that another host's part changed.
func TellChange() {
	now := time.Now()
	_ = os.Chtimes(ChangeStamp(), now, now) // with no connector there is no such file, and they look by themselves
}

// patch brings the sessions and panes of a snapshot up to a look.
func (o *Org) patch(l *liveLook) {
	now := map[string]*HostSession{}
	for _, s := range l.hostSessions() {
		now[s.SessionID+" "+strconv.Itoa(s.PID)] = s
	}
	fix := func(ss []*HostSession, claimed bool) []*HostSession {
		out := []*HostSession{}
		for _, s := range ss {
			if s.Status == "not seen" || s.PID == 0 {
				out = append(out, s)
				continue
			}
			k := s.SessionID + " " + strconv.Itoa(s.PID)
			n := now[k]
			delete(now, k)
			switch {
			case n != nil:
				s.Status, s.Pane, s.Where, s.Reach = n.Status, n.Pane, n.Where, n.Reach
				s.Activity.LastActive = n.Activity.LastActive
			case claimed:
				s.Status, s.Reach, s.PID = "not seen", "none", 0
			default:
				continue
			}
			out = append(out, s)
		}
		return out
	}
	for _, t := range o.Teams {
		t.Free = fix(t.Free, false)
		for _, a := range t.Agents {
			a.Sessions = fix(a.Sessions, true)
		}
	}
	for _, g := range o.Free {
		g.Sessions = fix(g.Sessions, false)
	}
	// One that started since is under its team, or its folder. The next
	// whole snapshot has its git remote.
	for _, s := range now {
		if s.SessionID == "" || s.Kind == "background" {
			continue
		}
		s.Activity = Activity{LastActive: s.Activity.LastActive}
		var team *OrgTeam
		for _, t := range o.Teams {
			if (s.Cwd == t.Root || strings.HasPrefix(s.Cwd, t.Root+"/")) && (team == nil || len(t.Root) > len(team.Root)) {
				team = t
			}
		}
		if team != nil {
			s.Team, s.TeamName, s.TeamRoot = team.ID, team.Name, team.Root
			team.Free = append(team.Free, s)
			continue
		}
		s.Group = realPath(s.Cwd)
		o.Free = append(o.Free, &FreeGroup{Group: s.Group, Kind: "folder", Sessions: []*HostSession{s}})
	}
	o.Panes, o.At = l.Panes, liveStamp(l.Seen)
}

// PatchOrg brings a snapshot of this host up to what the follower knows now.
// It is false when there is nothing newer.
func PatchOrg(o *Org) bool {
	f := &follower
	f.mu.Lock()
	defer f.mu.Unlock()
	var l liveLook
	if len(f.base) == 0 || json.Unmarshal(f.base, &l) != nil || l.Panes == nil || liveStamp(l.Seen) < o.At {
		return false
	}
	o.patch(&l)
	return true
}

type claudeState struct {
	SessionID  string `json:"sessionId"`
	Entrypoint string `json:"entrypoint"`
	Status     string `json:"status"`
	Cwd        string `json:"cwd"`
}

// headless is the entrypoint of claude -p.
const headless = "sdk-cli"

// claudeFile is what Claude Code keeps for one of its processes, empty when
// it is not of the session sid ("" for any).
func claudeFile(dir string, pid int, sid string) (c claudeState) {
	if dir == "" {
		dir = DefaultClaudeDir()
	}
	b, err := os.ReadFile(filepath.Join(dir, "sessions", fmt.Sprint(pid)+".json"))
	if err != nil || json.Unmarshal(b, &c) != nil || sid != "" && c.SessionID != sid {
		return claudeState{}
	}
	return c
}
