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
		seen := map[int]bool{}
		for _, l := range launches(t, s.env) {
			seen[l.PID] = true
		}
		// The daemon takes the thread up once the resumed window runs.
		up := make(chan error, 1)
		go func() {
			for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
				files, _ := filepath.Glob(filepath.Join(d.events, "launch-*.json"))
				for _, f := range files {
					n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(filepath.Base(f), "launch-"), ".json"))
					if err == nil && !seen[n] {
						up <- d.show([]int{n}, []string{record(pid)})
						return
					}
				}
			}
			up <- fmt.Errorf("no resumed window")
		}()
		r := sh(t, dir, s.env, "send", sid, text, "--resume", "--place", "window", "--wait")
		if err := <-up; err != nil {
			t.Fatalf("%v: %s%s", err, r.out, r.stderr)
		}
		expect(t, r, 0, "send --resume")
		requireContains(t, r.out, "delivery: after_resume", "reply: "+text)
		s.tmux(t, "kill-pane", "-t", field(paneRe, r.out))
	}
}
