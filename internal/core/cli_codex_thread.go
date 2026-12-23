package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Codex 0.172 and later write the threads of every window from one shared
// process, so two windows in one folder cannot be told apart by their files.
// A drive that typed a prompt can: the thread whose new user message is that
// prompt is the window's. It is remembered for the pane, bound to the CLI's
// process, so later waits, replies and resumes find it too.

type threadBinding struct {
	PID  int    `json:"pid"`
	Path string `json:"path"`
}

func threadBindPath(socket, pane string) string {
	return filepath.Join(driveDir(), "thread-"+paneKey(socket, pane)+".json")
}

// boundThread is the thread a drive found for the pane, while the same CLI
// process runs there.
func boundThread(socket, pane string, pid int) string {
	b, err := os.ReadFile(threadBindPath(socket, pane))
	if err != nil {
		return ""
	}
	var t threadBinding
	if json.Unmarshal(b, &t) != nil || t.PID != pid || pid == 0 {
		return ""
	}
	if _, err := os.Stat(t.Path); err != nil {
		return ""
	}
	return t.Path
}

func bindThread(socket, pane string, pid int, path string) {
	if os.MkdirAll(driveDir(), 0o700) != nil {
		return
	}
	if b, err := json.Marshal(threadBinding{PID: pid, Path: path}); err == nil {
		os.WriteFile(threadBindPath(socket, pane), b, 0o600)
	}
}

// threadByPrompt looks through the folder's shared threads for the one where
// a turn began after tr.since with tr.expect as its prompt. Exactly one must
// match; then it is bound to the pane and returned as the transcript to follow.
func threadByPrompt(socket, pane string, tr *transcript) *transcript {
	pid, started, ok := paneToolProc(socket, pane, "codex")
	if !ok {
		return nil
	}
	_, cwd, _ := openFiles(pid)
	var found *transcript
	for _, f := range sharedCodexThreads(cwd, started) {
		t := &transcript{tool: "codex", path: f, since: tr.since, expect: tr.expect, pin: true}
		t.poll()
		if t.started && t.matched {
			if found != nil {
				return nil // two threads took the same prompt: cannot tell
			}
			found = t
		}
	}
	if found != nil {
		bindThread(socket, pane, pid, found.path)
	}
	return found
}

// A shared writer can keep a thread open after its window has closed.
// Resolve positive matches first, then let pair consider only unclaimed
// threads. A stale binding or place can exclude a path but never identify a
// new CLI. It stops excluding once a window with no thread of its own claims
// the path (claimsThread): the path is then a candidate like any other.
func (pool *codexPool) matchRecorded(panes map[string]paneInfo) {
	if len(pool.shared) == 0 {
		return
	}
	reserved := map[string]bool{}
	held := map[string]bool{} // reserved for a window that runs now
	entries, _ := os.ReadDir(driveDir())
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), "thread-") || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		var b threadBinding
		data, err := os.ReadFile(filepath.Join(driveDir(), e.Name()))
		if err == nil && json.Unmarshal(data, &b) == nil && b.PID > 0 {
			reserved[b.Path] = true
			for _, w := range pool.windows {
				// A process that started after the binding was written only
				// reuses the number.
				if st, err := e.Info(); w.pid == b.PID && (err != nil || !w.started.After(st.ModTime())) {
					held[b.Path] = true
				}
			}
		}
	}
	for i := range pool.windows {
		w := &pool.windows[i]
		if w.rollout != "" {
			reserved[w.rollout], held[w.rollout] = true, true
			continue
		}
		p, ok := panes[w.tty]
		if !ok || w.cwd == "" {
			continue
		}
		bound := boundThread(p.socket, p.id, w.pid)
		process := strconv.Itoa(w.pid)
		resume, pid, _ := strings.Cut(p.resume, " ")
		_, launcherPID, _ := strings.Cut(p.launcher, " ")
		paths, _ := sharedThreads(pool.shared, w.cwd, w.started, pool.homes...)
		for _, path := range paths {
			id := transcriptID("codex", path)
			if !IsSessionID(id) {
				continue
			}
			match := bound == path || resume == id && pid == process
			r := readRan(id)
			if loc := r.Place; loc != nil && r.Pane != "" && loc.Tool == "codex" &&
				SamePath(loc.Dir, w.cwd) && loc.sameServer(p.socket, p.server) {
				reserved[path] = true
				seen, err := time.Parse(time.RFC3339, loc.Seen)
				// A manually started CLI has no launcher mark. Its process
				// must predate the observation on this very pane and server.
				current := seen.After(w.started) && launcherPID == "" ||
					!seen.Before(w.started) && launcherPID == process
				if !loc.Missing && r.Pane == p.id && err == nil && !w.started.IsZero() && current {
					match = true
				}
			}
			if match {
				reserved[path], held[path] = true, true
				if w.rollout != "" {
					w.conflict = true
				}
				w.rollout = path
			}
		}
		if w.conflict {
			w.rollout = ""
		}
	}
	for _, w := range pool.windows {
		p, ok := panes[w.tty]
		if !ok || w.cwd == "" || w.rollout != "" || w.conflict {
			continue
		}
		paths, _ := sharedThreads(pool.shared, w.cwd, w.started, pool.homes...)
		for _, path := range paths {
			if reserved[path] && !held[path] && claimsThread(w.pid, p, path) {
				delete(reserved, path)
			}
		}
	}
	free := pool.shared[:0]
	for _, path := range pool.shared {
		if !reserved[path] {
			free = append(free, path)
		}
	}
	pool.shared = free
}

// startedToResume reports whether the process's command line is codex resume
// <id>. A launcher command or node's shim before it is another process.
func startedToResume(pid int, id string) bool {
	cmd, done := quick("ps", "-ww", "-o", "command=", "-p", strconv.Itoa(pid))
	defer done()
	out, _ := cmd.Output()
	args := strings.Fields(string(out))
	for i := 1; i < len(args); i++ {
		if args[i-1] == "resume" && args[i] == id && IsSessionID(id) {
			return true
		}
	}
	return false
}

// launchedThread reports whether the Codex process a resume of this command
// just started in the pane runs the session. Codex's hooks run in the shared
// process, which cannot tell the pane, and a scan cannot tell several held
// threads of one folder apart. The launch can: no process held the thread's
// record before it, the pane's new process was started to resume exactly that
// thread, the shared process now holds the record, no other window has a claim
// to it, and the CLI is past its first screens. ss is a scan of this moment.
func launchedThread(o ReopenOptions, pane string, pid int, started time.Time, ss []*HostSession) bool {
	if !o.unheld || o.launched.IsZero() || started.Before(o.launched.Add(-2*time.Second)) ||
		!CLIReady("codex", paneScreen(o.Socket, pane)) || !startedToResume(pid, o.SessionID) {
		return false
	}
	for _, s := range ss {
		if (s.PID == pid) != (s.SessionID == o.SessionID) {
			return false
		}
	}
	cfg, err := LoadLaunch()
	if err != nil {
		return false
	}
	pool, err := readCodexPool()
	if err != nil || len(pool.failed) > 0 {
		return false
	}
	held := false
	for _, w := range pool.windows {
		if w.unreadable || w.pid != pid && startedToResume(w.pid, o.SessionID) {
			return false
		}
		if w.pid != pid || w.rollout != "" {
			continue
		}
		paths, _ := sharedThreads(pool.shared, w.cwd, w.started, cfg.codexHomes()...)
		for _, path := range paths {
			held = held || transcriptID("codex", path) == o.SessionID
		}
	}
	return held
}

// claimsThread reports whether the window itself points at the thread: its
// process was started as codex resume <id>, or its pane shows a prompt of the
// thread. The window may have changed threads since its start, so this never
// pairs the two. It only lets pair and matchScreens weigh the thread, and
// they prefer one that began after the window.
func claimsThread(pid int, p paneInfo, path string) bool {
	if startedToResume(pid, transcriptID("codex", path)) {
		return true
	}
	prompts := threadPrompts(path)
	for _, b := range codexPromptBlocks(paneScreen(p.socket, p.id)) {
		if utf8.RuneCountInString(strings.Join(b, " ")) < screenPromptMin {
			continue
		}
		for _, prompt := range prompts {
			if blockIs(b, prompt) {
				return true
			}
		}
	}
	return false
}
