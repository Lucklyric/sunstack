//go:build !windows

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
)

// sharedDaemon stands in for Codex's shared process: the test process holds
// the threads' files open (Linux reads its descriptors), and two files tell
// the ps and lsof stubs which windows run and which files are held.
type sharedDaemon struct {
	events, rows, held string
	open               []*os.File
}

func newSharedDaemon(t *testing.T, s *tmuxFixture, dir string) *sharedDaemon {
	events := envValue(s.env, "SUNSTACK_TEST_EVENTS")
	d := &sharedDaemon{events: events, rows: filepath.Join(events, "daemon-rows"), held: filepath.Join(events, "daemon-held")}
	s.env = append(s.env, "SUNSTACK_CODEX_SCAN=on", "CODEX_HOME="+events, "SUNSTACK_TEST_CODEX_WINDOWS=@"+d.rows,
		"SUNSTACK_TEST_SHARED_DIR="+dir, "SUNSTACK_TEST_WRITER="+strconv.Itoa(os.Getpid()), "SUNSTACK_TEST_SHARED_FILES=@"+d.held)
	t.Cleanup(func() { d.show(nil, nil) })
	return d
}

// show sets the windows that run and the threads the daemon holds.
func (d *sharedDaemon) show(windows []int, threads []string) error {
	for _, f := range d.open {
		f.Close()
	}
	d.open = nil
	handles := ""
	for i, path := range threads {
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		d.open = append(d.open, f)
		handles += fmt.Sprintf("f%d\nn%s\n", i+3, path)
	}
	rows := strconv.Itoa(os.Getpid()) + " ? Mon Dec 7 11:01:01 2026 codex\n"
	for _, pid := range windows {
		ps := exec.Command(os.Getenv("SUNSTACK_TEST_REAL_PS"), "-o", "pid=,tty=,lstart=", "-p", strconv.Itoa(pid))
		ps.Env = append(os.Environ(), "TZ=UTC", "LC_ALL=C")
		out, err := ps.Output()
		if err != nil {
			return err
		}
		rows += strings.TrimSpace(string(out)) + " codex\n"
	}
	for path, text := range map[string]string{d.held: handles, d.rows: rows} {
		if err := os.WriteFile(path+".tmp", []byte(text), 0o600); err != nil {
			return err
		}
		if err := os.Rename(path+".tmp", path); err != nil {
			return err
		}
	}
	return nil
}

// takeUp has the daemon hold threads once the next window runs, beside the
// windows that run already.
func (d *sharedDaemon) takeUp(t *testing.T, s *tmuxFixture, threads ...string) <-chan error {
	t.Helper()
	return d.takeUpBeside(t, s, nil, threads...)
}

func (d *sharedDaemon) takeUpBeside(t *testing.T, s *tmuxFixture, windows []int, threads ...string) <-chan error {
	t.Helper()
	seen := map[int]bool{}
	for _, l := range launches(t, s.env) {
		seen[l.PID] = true
	}
	up := make(chan error, 1)
	go func() {
		for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			files, _ := filepath.Glob(filepath.Join(d.events, "launch-*.json"))
			for _, f := range files {
				n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(filepath.Base(f), "launch-"), ".json"))
				if err == nil && !seen[n] {
					up <- d.show(append([]int{n}, windows...), threads)
					return
				}
			}
		}
		up <- fmt.Errorf("no resumed window")
	}()
	return up
}

// A drive binds a pane to its Codex thread. Once that window is gone, the
// binding keeps the thread from an unrelated new window of the folder, though
// the daemon still holds it, but not from a window that shows the thread's
// prompts or was started to resume it.
func TestStaleThreadBinding(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := privateTmux(t, dir, append(isolatedEnv(t), "SUNSTACK_TEST_DRIVE=shared", "SUNSTACK_TEST_TURN_MS=100"))
	d := newSharedDaemon(t, s, dir)
	record := func(pid int) string {
		return filepath.Join(d.events, "sessions", "2026", "12", "07", "rollout-2026-12-07T11-02-00-"+standInSID(pid)+".jsonl")
	}
	start := func() (pane string, pid int) {
		t.Helper()
		seen := map[int]bool{}
		for _, l := range launches(t, s.env) {
			seen[l.PID] = true
		}
		pane = s.worker(t, "codex", "")
		eventually(t, "the Codex window shows its input box", func() bool {
			return core.ReadyForInput("codex", s.tmux(t, "capture-pane", "-p", "-t", pane))
		})
		for _, l := range launches(t, s.env) {
			if !seen[l.PID] {
				pid = l.PID
			}
		}
		return pane, pid
	}
	shown := func() string {
		t.Helper()
		r := sh(t, dir, s.env, "tmux", "tree", "--json")
		expect(t, r, 0, "tree")
		var tree sessionTree
		must(t, json.Unmarshal([]byte(r.out), &tree))
		var out []string
		for _, sess := range tree.Sessions {
			for _, w := range sess.Windows {
				for _, p := range w.Panes {
					if p.SessionID != "" {
						out = append(out, p.Pane+" "+p.SessionID)
					}
				}
			}
		}
		return strings.Join(out, ", ")
	}

	// Two windows in one folder: only the prompt tells which thread is whose.
	const prompt = "count the orders of the kite shop"
	other, otherPID := start()
	driven, pid := start()
	sid := standInSID(pid)
	must(t, d.show([]int{otherPID, pid}, []string{record(otherPID), record(pid)}))
	expect(t, sh(t, dir, s.env, "drive", driven, prompt), 0, "drive")
	bind := filepath.Join(envValue(s.env, "SUNSTACK_HOME"), "drive", "thread-"+filepath.Base(s.socket)+"-"+strings.TrimPrefix(driven, "%")+".json")
	if b, err := os.ReadFile(bind); err != nil || !strings.Contains(string(b), record(pid)) {
		t.Fatalf("the drive bound no thread: %v %s", err, b)
	}
	s.tmux(t, "kill-pane", "-t", other)
	s.tmux(t, "kill-pane", "-t", driven)

	// An unrelated new window, with the closed session's thread still held.
	// Its process even reuses the number in the binding.
	fresh, freshPID := start()
	must(t, os.WriteFile(bind, []byte(fmt.Sprintf(`{"pid":%d,"path":%q}`, freshPID, record(pid))), 0o600))
	old := time.Now().Add(-time.Hour)
	must(t, os.Chtimes(bind, old, old))
	must(t, d.show([]int{freshPID}, []string{record(pid)}))
	if got := shown(); got != "" {
		t.Fatalf("an unrelated window was paired with the closed session's thread: %s", got)
	}
	// It shows that thread's prompt: the user resumed it there with /resume.
	must(t, os.WriteFile(filepath.Join(d.events, "screen-"+fresh), []byte("› "+prompt+"\n"), 0o600))
	s.tmux(t, "send-keys", "-t", fresh, "x", "BSpace")
	eventually(t, "the window shows the prompt", func() bool {
		return strings.Contains(s.tmux(t, "capture-pane", "-p", "-t", fresh), prompt)
	})
	if got := shown(); got != fresh+" "+sid {
		t.Fatalf("a window that shows the thread's prompt: %q", got)
	}
	s.tmux(t, "kill-pane", "-t", fresh)

	// Twice: the second time the place recorded by the first is stale too.
	for _, text := range []string{"and the totals", "and the refunds"} {
		must(t, d.show(nil, nil))
		must(t, os.WriteFile(bind, []byte(fmt.Sprintf(`{"pid":%d,"path":%q}`, pid, record(pid))), 0o600))
		up := d.takeUp(t, s, record(pid))
		r := sh(t, dir, s.env, "send", sid, text, "--resume", "--place", "window", "--wait")
		if err := <-up; err != nil {
			t.Fatalf("%v: %s%s", err, r.out, r.stderr)
		}
		expect(t, r, 0, "send --resume")
		requireContains(t, r.out, "delivery: after_resume", "reply: "+text)
		s.tmux(t, "kill-pane", "-t", field(paneRe, r.out))
	}
}

// The daemon holds several threads of the folder and the resumed pane shows
// no prompt, so no scan can tell its thread. The launch can, and marks the
// pane. It never does so at a first screen, for a thread that something held
// before the launch, or for one the daemon never took up.
func TestResumeAmongHeldThreads(t *testing.T) {
	t.Parallel()
	const sid = "00000000-0000-4000-8000-0000000000d1"
	setup := func(t *testing.T, env ...string) (string, *tmuxFixture, *sharedDaemon, []string) {
		dir := t.TempDir()
		s := privateTmux(t, dir, append(append(isolatedEnv(t), "SUNSTACK_TEST_DRIVE=shared", "SUNSTACK_TEST_TURN_MS=100"), env...))
		d := newSharedDaemon(t, s, dir)
		var records []string
		for _, id := range []string{sid, "00000000-0000-4000-8000-0000000000d2", "00000000-0000-4000-8000-0000000000d3"} {
			path := filepath.Join(d.events, "sessions", "2026", "12", "07", "rollout-2026-12-07T11-02-00-"+id+".jsonl")
			must(t, os.MkdirAll(filepath.Dir(path), 0o755))
			b, err := json.Marshal(map[string]any{"type": "session_meta", "payload": map[string]any{"id": id, "cwd": dir, "source": "cli", "timestamp": "2026-12-07T11:02:00Z"}})
			must(t, err)
			must(t, os.WriteFile(path, append(b, '\n'), 0o600))
			records = append(records, path)
		}
		return dir, s, d, records
	}
	mark := func(t *testing.T, s *tmuxFixture, pane string) string {
		return s.tmux(t, "show-options", "-pqv", "-t", pane, "@sunstack_resume")
	}
	t.Run("confirmed", func(t *testing.T) {
		t.Parallel()
		dir, s, d, records := setup(t)
		// The launcher is a wrapper that stays in front of the CLI.
		wrapper := filepath.Join(t.TempDir(), "kite-run")
		must(t, os.WriteFile(wrapper, []byte("#!/bin/sh\ncodex \"$@\"\n"), 0o755))
		home := envValue(s.env, "SUNSTACK_HOME")
		must(t, os.MkdirAll(home, 0o700))
		b, err := json.Marshal(map[string]any{"launchers": map[string]any{"kite": map[string]any{"tool": "codex", "cmd": []string{wrapper}}}, "default": map[string]string{"codex": "kite"}})
		must(t, err)
		must(t, os.WriteFile(filepath.Join(home, "launch.json"), b, 0o600))
		must(t, d.show(nil, records[1:]))
		up := d.takeUp(t, s, records...)
		r := sh(t, dir, s.env, "send", sid, "and the totals", "--resume", "--place", "window", "--wait")
		if err := <-up; err != nil {
			t.Fatalf("%v: %s%s", err, r.out, r.stderr)
		}
		expect(t, r, 0, "send --resume among held threads")
		requireContains(t, r.out, "delivery: after_resume", "reply: and the totals")
		pane := field(paneRe, r.out)
		l := launches(t, s.env)
		if len(l) != 1 || mark(t, s, pane) != sid+" "+strconv.Itoa(l[0].PID) {
			t.Fatalf("the pane's mark: %q, launches %v", mark(t, s, pane), l)
		}
		// An unrelated new window of the folder is still not paired.
		fresh := s.worker(t, "codex", "")
		eventually(t, "the unrelated window runs", func() bool { return len(launches(t, s.env)) == 2 })
		var pids []int
		for _, l := range launches(t, s.env) {
			pids = append(pids, l.PID)
		}
		must(t, d.show(pids, records))
		r = sh(t, dir, s.env, "tmux", "tree", "--json")
		expect(t, r, 0, "tree")
		var tree sessionTree
		must(t, json.Unmarshal([]byte(r.out), &tree))
		found := map[string]string{}
		for _, sess := range tree.Sessions {
			for _, w := range sess.Windows {
				for _, p := range w.Panes {
					found[p.Pane] = p.SessionID
				}
			}
		}
		if found[pane] != sid || found[fresh] != "" {
			t.Fatalf("after the resume, with an unrelated window %s: %v", fresh, found)
		}
	})
	for _, c := range []struct {
		name, want string
		env        []string
		before     int // the first record held before the launch
		after      int // and after it
	}{
		{"hook review", "The pane shows Codex's hook review", []string{"SUNSTACK_TEST_MODE=codexhooks"}, 1, 0},
		{"hook review after the input box", "", []string{"SUNSTACK_TEST_LATEHOOKS=2500"}, 1, 0},
		{"held before the launch", "", nil, 0, 0},
		{"never held", "", nil, 1, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir, s, d, records := setup(t, c.env...)
			must(t, d.show(nil, records[c.before:]))
			up := d.takeUp(t, s, records[c.after:]...)
			r := sh(t, dir, s.env, "reopen", sid, "--place", "window")
			if err := <-up; err != nil {
				t.Fatalf("%v: %s%s", err, r.out, r.stderr)
			}
			if r.code == 0 {
				t.Fatalf("the resume was confirmed: %s%s", r.out, r.stderr)
			}
			requireContains(t, r.stderr, "unconfirmed", c.want)
			if m := mark(t, s, field(paneRe, r.stderr)); m != "" {
				t.Fatalf("an unconfirmed resume left the mark %q", m)
			}
		})
	}
}

// Two Codex windows of one folder that nothing tells apart (no prompt shows)
// block a resume only of a session that a window may show. A session of
// another folder that no process holds is resumed, confirmed and answered,
// and later sends reach it.
func TestResumeBesideAmbiguousWindows(t *testing.T) {
	t.Parallel()
	const sid = "00000000-0000-4000-8000-0000000000d1"
	setup := func(t *testing.T) (billing string, s *tmuxFixture, d *sharedDaemon, panes []string, pids []int, held []string, record string) {
		root := t.TempDir()
		billing = filepath.Join(root, "billing")
		kite := filepath.Join(root, "kite")
		must(t, os.MkdirAll(billing, 0o755))
		must(t, os.MkdirAll(kite, 0o755))
		s = privateTmux(t, kite, append(isolatedEnv(t), "SUNSTACK_TEST_DRIVE=shared", "SUNSTACK_TEST_TURN_MS=100"))
		d = newSharedDaemon(t, s, kite)
		dir := filepath.Join(d.events, "sessions", "2026", "12", "07")
		for range 2 {
			panes = append(panes, s.worker(t, "codex", ""))
		}
		for _, p := range panes {
			eventually(t, "the Codex window shows its input box", func() bool {
				return core.ReadyForInput("codex", s.tmux(t, "capture-pane", "-p", "-t", p))
			})
		}
		for _, l := range launches(t, s.env) {
			pids = append(pids, l.PID)
			held = append(held, filepath.Join(dir, "rollout-2026-12-07T11-02-00-"+standInSID(l.PID)+".jsonl"))
		}
		record = filepath.Join(dir, "rollout-2026-12-07T11-02-00-"+sid+".jsonl")
		b, err := json.Marshal(map[string]any{"type": "session_meta", "payload": map[string]any{"id": sid, "cwd": billing, "source": "cli", "timestamp": "2026-12-07T11:02:00Z"}})
		must(t, err)
		must(t, os.WriteFile(record, append(b, '\n'), 0o600))
		must(t, d.show(pids, held))
		r := sh(t, kite, s.env, "tmux", "tree", "--json")
		requireContains(t, r.out, "ambiguous_thread")
		return
	}
	t.Run("another folder", func(t *testing.T) {
		t.Parallel()
		billing, s, d, _, pids, held, record := setup(t)
		up := d.takeUpBeside(t, s, pids, append(held, record)...)
		r := sh(t, billing, s.env, "send", sid, "and the totals", "--resume", "--place", "window", "--wait")
		if err := <-up; err != nil {
			t.Fatalf("%v: %s%s", err, r.out, r.stderr)
		}
		expect(t, r, 0, "send --resume beside ambiguous windows")
		requireContains(t, r.out, "delivery: after_resume", "reply: and the totals")
		r = sh(t, billing, s.env, "drive", field(paneRe, r.out), "and the refunds")
		expect(t, r, 0, "a later prompt")
		requireContains(t, r.out, "reply: and the refunds")
		r = sh(t, billing, s.env, "session", sid, "--fresh", "--json")
		expect(t, r, 0, "session")
		requireContains(t, r.out, `"reach": "now"`)
	})
	refused := func(t *testing.T, billing string, s *tmuxFixture, want ...string) {
		t.Helper()
		before := len(launches(t, s.env))
		r := sh(t, billing, s.env, "reopen", sid, "--place", "window")
		if r.code == 0 {
			t.Fatalf("resumed: %s%s", r.out, r.stderr)
		}
		requireContains(t, r.stderr, append(want, "sunstack: ambiguous_thread", "Nothing was started")...)
		if strings.Contains(r.stderr, "try again") || len(launches(t, s.env)) != before {
			t.Fatalf("refusal: %s, launches %v", r.stderr, launches(t, s.env))
		}
	}
	t.Run("record held", func(t *testing.T) {
		t.Parallel()
		billing, s, d, panes, pids, held, record := setup(t)
		must(t, d.show(pids, append(held, record)))
		refused(t, billing, s, "settle pane", panes[0], panes[1])
	})
	t.Run("a window just started to resume it", func(t *testing.T) {
		t.Parallel()
		billing, s, d, _, pids, held, _ := setup(t)
		s.worker(t, "codex resume "+sid, "")
		eventually(t, "the third window", func() bool { return len(launches(t, s.env)) == 3 })
		for _, l := range launches(t, s.env) {
			if len(l.Args) == 2 {
				pids = append(pids, l.PID)
			}
		}
		must(t, d.show(pids, held))
		refused(t, billing, s, "was started to resume session "+sid)
	})
}
