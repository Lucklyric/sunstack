package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Two Codex windows in one folder share a writer. What each pane shows on
// its screen ties it to its thread: exact, unique in both directions, and
// checked again on every scan. What the screens do not decide stays refused
// with the facts of the comparison, and a stated pairing is shown as stated.
func TestSharedScreenPairing(t *testing.T) {
	t.Parallel()
	dir := fixture(t)
	s := privateTmux(t, dir, isolatedEnv(t))
	a := startShared(t, s, dir, "billing")
	b := startShared(t, s, dir, "kite")
	both := []sharedWorker{a, b}
	sharedScan(s, dir, both, both)
	events := envValue(s.env, "SUNSTACK_TEST_EVENTS")
	const exportOrders, trainModel = "export the billing orders of last week as a file", "train the demo model once more and report the loss"
	record := func(w sharedWorker, prompts ...string) {
		f, err := os.OpenFile(w.path, os.O_APPEND|os.O_WRONLY, 0o600)
		must(t, err)
		defer f.Close()
		for _, p := range prompts {
			must(t, json.NewEncoder(f).Encode(map[string]any{"type": "event_msg", "payload": map[string]any{"type": "user_message", "message": p}}))
		}
	}
	// show draws rows above the pane's input box, as Codex draws a conversation.
	show := func(w sharedWorker, rows string) {
		t.Helper()
		must(t, os.WriteFile(filepath.Join(events, "screen-"+w.pane), []byte(rows), 0o600))
		s.tmux(t, "send-keys", "-t", w.pane, "x", "BSpace")
		eventually(t, "the pane redraws", func() bool {
			screen := s.tmux(t, "capture-pane", "-p", "-t", w.pane)
			first, _, _ := strings.Cut(strings.TrimSpace(rows), "\n")
			return strings.Contains(screen, strings.TrimSpace(first)) && !strings.Contains(screen, "› x")
		})
	}
	type view struct {
		found    map[string]string // pane: session ID and proof
		unlisted map[string]string // pane: reason and how the comparison ended
		cands    map[string]int    // pane: candidates named
		text     string
	}
	scan := func() view {
		t.Helper()
		r := sh(t, dir, withTTYs(t, s.env), "tmux", "tree", "--sessions", "--json")
		expect(t, r, 0, "tree")
		var tree sessionTree
		must(t, json.Unmarshal([]byte(r.out), &tree))
		v := view{map[string]string{}, map[string]string{}, map[string]int{}, sh(t, dir, withTTYs(t, s.env), "tmux", "tree").out}
		for _, sess := range tree.Sessions {
			for _, win := range sess.Windows {
				for _, p := range win.Panes {
					v.found[p.Pane] = p.SessionID + " " + p.Status + " " + p.PaneProof
				}
			}
		}
		for _, u := range tree.Unlisted {
			v.unlisted[u.Pane] = u.Reason + " " + u.Compare
			v.cands[u.Pane] = len(u.Candidates)
			if u.Where == "" || u.Folder == "" {
				t.Errorf("an unlisted pane without its place or folder: %+v", u)
			}
		}
		return v
	}
	record(a, "yes", exportOrders)
	record(b, "yes", trainModel)

	// Each pane shows a prompt of its own thread, one of them wrapped.
	show(a, "› export the billing orders of last\n  week as a file\n\n• Done.\n")
	show(b, "› yes\n\n• OK\n\n› "+trainModel+"\n")
	v := scan()
	if len(v.unlisted) != 0 || v.found[a.pane] != a.sid+" idle screen" || v.found[b.pane] != b.sid+" idle screen" {
		t.Fatalf("each pane shows its own prompt: found %v, unlisted %v", v.found, v.unlisted)
	}
	list := sessionList(t, dir, withTTYs(t, s.env), "--state", "idle")
	if len(list.Sessions) != 2 {
		t.Fatalf("the session list after pairing: %+v", list.Sessions)
	}
	requireContains(t, sh(t, dir, withTTYs(t, s.env), "session", a.sid).out, "pane         "+a.pane, "(by its screen)")

	// A menu's highlighted row carries the prompt mark and is no prompt.
	show(a, "  Your demo recap\n\n› Watch the recap of this year now\n  Do not ask again for this year\n\n  ↑↓ choose · enter select · esc dismiss\n")
	if v := scan(); v.unlisted[a.pane] != "ambiguous_thread no_visible_prompt" {
		t.Fatalf("a menu row counted as a prompt: found %v, unlisted %v", v.found, v.unlisted)
	}
	show(a, "› export the billing orders of last\n  week as a file\n\n• Done.\n")

	// One pane starts a new thread: its screen is cleared, and the pairing
	// is gone on the next scan. The other pane is not paired by elimination.
	show(a, "\n")
	v = scan()
	if v.found[b.pane] != b.sid+" idle screen" || v.unlisted[a.pane] != "ambiguous_thread no_visible_prompt" || v.found[a.pane] != "" || v.cands[a.pane] != 1 {
		t.Fatalf("after a cleared screen: found %v, unlisted %v, candidates %v", v.found, v.unlisted, v.cands)
	}
	requireContains(t, v.text, "Unlisted Codex windows", a.pane, "no_visible_prompt, 0 visible prompt(s)", "candidate "+a.sid)

	// An agent or the user states the pairing: shown as stated.
	r := sh(t, dir, s.env, "pair", a.pane, a.sid, "--json")
	expect(t, r, 0, "state a pairing")
	requireContains(t, r.out, `"proof":"stated"`, `"by":"user"`)
	v = scan()
	if v.found[a.pane] != a.sid+" idle stated" || len(v.unlisted) != 0 {
		t.Fatalf("a stated pairing: found %v, unlisted %v", v.found, v.unlisted)
	}
	requireContains(t, v.text, "(pane stated, not verified)")
	// What is checked when it is stated.
	if r := sh(t, dir, s.env, "pair", b.pane, a.sid, "--json"); r.code == 0 || !strings.Contains(r.out, `"reason":"held"`) {
		t.Errorf("a thread another pane holds: exit %d %s", r.code, r.out)
	}
	if r := sh(t, dir, s.env, "pair", s.pane, a.sid, "--json"); r.code == 0 || !strings.Contains(r.out, `"reason":"no_cli"`) {
		t.Errorf("a pane with no Codex: exit %d %s", r.code, r.out)
	}
	if r := sh(t, dir, s.env, "pair", a.pane, "00000000-0000-4000-8000-00000000ffff", "--json"); r.code == 0 || !strings.Contains(r.out, `"reason":"not_found"`) {
		t.Errorf("an unknown thread: exit %d %s", r.code, r.out)
	}
	expect(t, sh(t, dir, s.env, "pair", a.pane), 2, "pair without a thread")

	// The screen contradicts the stated pairing: this pane now shows a
	// prompt of the other thread. The statement is dropped, and two panes
	// that show the same prompt stay refused.
	show(a, "› "+trainModel+"\n")
	v = scan()
	if v.found[a.pane] != "" || v.found[b.pane] != "" {
		t.Fatalf("two panes with the same prompt: found %v", v.found)
	}
	if v.unlisted[a.pane] != "ambiguous_thread shared_match" || v.unlisted[b.pane] != "ambiguous_thread shared_match" {
		t.Fatalf("two panes with the same prompt: unlisted %v", v.unlisted)
	}
	if files, _ := filepath.Glob(filepath.Join(envValue(s.env, "SUNSTACK_HOME"), "drive", "pair-*.json")); len(files) != 0 {
		t.Errorf("the contradicted statement was kept: %v", files)
	}
	// A prompt that both threads record decides nothing: the pane that
	// shows it fits two threads, and the other pane's thread is one of them.
	record(a, trainModel)
	show(a, "› "+exportOrders+"\n")
	show(b, "› "+trainModel+"\n")
	v = scan()
	if len(v.found) != 0 || v.unlisted[a.pane] != "ambiguous_thread shared_match" || v.unlisted[b.pane] != "ambiguous_thread several_match" || v.cands[b.pane] != 2 {
		t.Fatalf("a prompt in two threads: found %v, unlisted %v", v.found, v.unlisted)
	}
	expect(t, sh(t, dir, s.env, "pair", a.pane, "--clear"), 1, "clear with nothing stated")
}
