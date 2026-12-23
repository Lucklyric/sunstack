//go:build !windows

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The test process holds the files like a shared writer, even after a CLI
// exits. Linux inspects its descriptors directly. macOS uses the lsof stub.
type sharedWorker struct {
	pane, tty, pid, path, sid string
}

func startShared(t *testing.T, s *tmuxFixture, dir, name string) sharedWorker {
	t.Helper()
	r := sh(t, dir, s.env, "spawn", "--free", "--tool", "codex", "--name", name, "--note", "demo")
	expect(t, r, 0, "spawn")
	pane := field(paneRe, r.out)
	mark := strings.Fields(s.tmux(t, "show-options", "-pqv", "-t", pane, "@sunstack_launcher"))
	if len(mark) != 2 {
		t.Fatal("missing launcher PID")
	}
	pid, err := strconv.Atoi(mark[1])
	must(t, err)
	tty := s.tmux(t, "display-message", "-p", "-t", pane, "#{pane_tty}")
	path := filepath.Join(envValue(s.env, "SUNSTACK_TEST_EVENTS"), "rollout-"+name+".jsonl")
	sid := standInSID(pid)
	file, err := os.Create(path)
	must(t, err)
	t.Cleanup(func() { file.Close() })
	must(t, json.NewEncoder(file).Encode(map[string]any{"type": "session_meta", "payload": map[string]string{
		"id": sid, "cwd": dir, "source": "cli", "timestamp": "2026-12-07T11:02:00Z",
	}}))
	return sharedWorker{pane, tty, mark[1], path, sid}
}

func sharedScan(s *tmuxFixture, dir string, files, live []sharedWorker) {
	writer := strconv.Itoa(os.Getpid())
	const start = " Mon Dec 7 11:01:01 2026 codex\n"
	rows := writer + " ?" + start
	var handles string
	for _, w := range live {
		rows += w.pid + " " + w.tty + start
	}
	for i, w := range files {
		handles += fmt.Sprintf("f%d\nn%s\n", i+3, w.path)
	}
	s.env = append(s.env, "SUNSTACK_CODEX_SCAN=on", "CODEX_HOME="+envValue(s.env, "SUNSTACK_TEST_EVENTS"),
		"SUNSTACK_TEST_CODEX_WINDOWS="+rows, "SUNSTACK_TEST_SHARED_DIR="+dir,
		"SUNSTACK_TEST_WRITER="+writer, "SUNSTACK_TEST_SHARED_FILES="+handles)
}

func TestSharedClosedWorker(t *testing.T) {
	t.Parallel()
	dir := fixture(t)
	s := privateTmux(t, dir, isolatedEnv(t))
	a := startShared(t, s, dir, "billing")
	b := startShared(t, s, dir, "kite")
	both := []sharedWorker{a, b}
	sharedScan(s, dir, both, both)
	// A first prompt identified the second worker by pane and PID.
	drive := filepath.Join(envValue(s.env, "SUNSTACK_HOME"), "drive")
	must(t, os.MkdirAll(drive, 0700))
	path := filepath.Join(drive, "thread-"+filepath.Base(s.socket)+"-"+strings.TrimPrefix(b.pane, "%")+".json")
	must(t, os.WriteFile(path, []byte(fmt.Sprintf(`{"pid":%s,"path":%q}`, b.pid, b.path)), 0600))
	check := func(workers ...sharedWorker) {
		t.Helper()
		r := sh(t, dir, s.env, "tmux", "tree", "--sessions", "--json")
		expect(t, r, 0, "tree")
		var tree sessionTree
		must(t, json.Unmarshal([]byte(r.out), &tree))
		found := map[string]treeRow{}
		for _, sess := range tree.Sessions {
			for _, win := range sess.Windows {
				for _, p := range win.Panes {
					found[p.Pane] = p
				}
			}
		}
		if len(tree.Notes) != 0 || len(found) != len(workers) || found[a.pane].Name != "billing" {
			t.Fatalf("unexpected tree: %s", r.out)
		}
		for _, w := range workers {
			if found[w.pane].SessionID != w.sid {
				t.Fatalf("wrong identity: %s", r.out)
			}
		}
	}
	check(a, b)
	expect(t, sh(t, dir, s.env, "kill", "kite", "--yes"), 0, "kill")
	eventually(t, "second worker exits", func() bool { pid, _ := strconv.Atoi(b.pid); return !processAlive(pid) })
	sharedScan(s, dir, both, []sharedWorker{a})
	check(a)
	moved := workspaceCall(t, s, dir, 0, "move", "billing", "--new-window", "--yes")
	if len(moved.Done) != 1 || moved.Plan.Panes[0].ID != a.sid {
		t.Fatal(moved)
	}
	check(a)
}

func TestSharedWorkspaceGuards(t *testing.T) {
	t.Parallel()
	dir := fixture(t)
	s := privateTmux(t, dir, isolatedEnv(t))
	a := startShared(t, s, dir, "billing")
	b := startShared(t, s, dir, "kite")
	both := []sharedWorker{a, b}
	sharedScan(s, dir, both, both)
	s.tmux(t, "set-environment", "-g", "SUNSTACK_TEST_DRIVE", "1")
	sibling := s.worker(t, "claude", "SUNSTACK_TEST_DRIVE=1")
	eventually(t, "sibling CLI", func() bool {
		return strings.Contains(s.tmux(t, "capture-pane", "-p", "-t", sibling), "Test Claude")
	})
	other := newWorkerWindow(t, s, "demo", dir)
	s.tmux(t, "split-window", "-d", "-t", other, "/bin/sh")
	r := sh(t, dir, withTTYs(t, s.env), "tmux", "tree", "--sessions", "--json")
	expect(t, r, 0, "tree")
	var tree sessionTree
	must(t, json.Unmarshal([]byte(r.out), &tree))
	requireContains(t, strings.Join(tree.Notes, " "), a.pid+" (ambiguous thread) in pane "+a.pane,
		b.pid+" (ambiguous thread) in pane "+b.pane, "sunstack name <label> in that pane")
	// Both panes are named with a reason code, and neither is listed.
	unlisted := map[string]string{}
	for _, u := range tree.Unlisted {
		unlisted[u.Pane] = strconv.Itoa(u.PID) + " " + u.Reason
	}
	if len(unlisted) != 2 || unlisted[a.pane] != a.pid+" ambiguous_thread" || unlisted[b.pane] != b.pid+" ambiguous_thread" {
		t.Fatalf("unlisted: %+v", tree.Unlisted)
	}
	// The text view and org --json name them too.
	requireContains(t, sh(t, dir, s.env, "tmux", "tree").out, "Unlisted Codex windows", a.pane+"  process "+a.pid+"  ambiguous_thread")
	requireContains(t, sh(t, dir, s.env, "org", "--json").out, `"unlisted"`, `"reason": "ambiguous_thread"`)
	for _, session := range tree.Sessions {
		for _, win := range session.Windows {
			for _, row := range win.Panes {
				if row.Pane == a.pane || row.Pane == b.pane {
					t.Fatal("guessed a shared thread")
				}
			}
		}
	}
	for _, args := range [][]string{
		{"move", sibling, "--new-window"}, {"open", dir, "--tool", "claude"},
		{"move", a.pane, "--new-window"}, {"move", "kite", "--to", other},
		{"move", other, "--to", b.pane}, {"layout", a.pane, "--layout", "tiled"},
	} {
		got := workspaceCall(t, s, dir, 1, args...)
		if got.Reason != "scan_failed" || !strings.Contains(got.Message, "ambiguous thread") {
			t.Fatalf("%v: %+v", args, got)
		}
	}
	got := workspaceCall(t, s, dir, 0, "move", other, "--new-window", "--yes")
	if len(got.Done) != 1 || got.Plan.Panes[0].Pane != other {
		t.Fatal(got)
	}
}

// A command may change a Codex window's thread, so drive --command drops
// the thread a prompt proved for the pane, except after /rename. Without that
// record a window is listed only on other evidence, else refused.
func TestSharedCommandThread(t *testing.T) {
	t.Parallel()
	dir := fixture(t)
	s := privateTmux(t, dir, append(isolatedEnv(t), "SUNSTACK_TEST_DRIVE=1"))
	a := startShared(t, s, dir, "billing")
	b := startShared(t, s, dir, "kite")
	both := []sharedWorker{a, b}
	sharedScan(s, dir, both, both)
	drive := filepath.Join(envValue(s.env, "SUNSTACK_HOME"), "drive")
	must(t, os.MkdirAll(drive, 0700))
	bind := filepath.Join(drive, "thread-"+filepath.Base(s.socket)+"-"+strings.TrimPrefix(b.pane, "%")+".json")
	must(t, os.WriteFile(bind, []byte(fmt.Sprintf(`{"pid":%s,"path":%q}`, b.pid, b.path)), 0600))
	tree := func() (found map[string]string, unlisted map[string]string) {
		t.Helper()
		r := sh(t, dir, s.env, "tmux", "tree", "--sessions", "--json")
		expect(t, r, 0, "tree")
		var tree sessionTree
		must(t, json.Unmarshal([]byte(r.out), &tree))
		found, unlisted = map[string]string{}, map[string]string{}
		for _, sess := range tree.Sessions {
			for _, win := range sess.Windows {
				for _, p := range win.Panes {
					found[p.Pane] = p.SessionID
				}
			}
		}
		for _, u := range tree.Unlisted {
			unlisted[u.Pane] = u.Reason
		}
		return found, unlisted
	}
	expect(t, sh(t, dir, s.env, "drive", "kite", "--command", "/rename demo"), 0, "rename the bound pane")
	if found, unlisted := tree(); found[a.pane] != a.sid || found[b.pane] != b.sid || len(unlisted) != 0 {
		t.Fatalf("after /rename: listed %v, unlisted %v", found, unlisted)
	}
	expect(t, sh(t, dir, s.env, "drive", "kite", "--command", "/status"), 0, "another command")
	if _, err := os.Stat(bind); err == nil {
		t.Error("the recorded thread outlived a command that may have changed it")
	}
	// Each pane is now listed by other evidence or refused with the reason
	// code, never listed under another thread. Which one depends on what the
	// platform's process inspection still sees.
	found, unlisted := tree()
	for _, w := range both {
		if found[w.pane] != w.sid && (found[w.pane] != "" || unlisted[w.pane] != "ambiguous_thread") {
			t.Fatalf("after another command: listed %v, unlisted %v", found, unlisted)
		}
	}
}
