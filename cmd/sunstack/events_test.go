package main

import (
	"bufio"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// watchEvents runs sunstack events --json on h until the test ends. next
// returns the next event, and raw all the output so far.
func (h *orgHost) watchEvents(t *testing.T) (next func(what string) map[string]any, raw func() string) {
	t.Helper()
	cmd := exec.Command(bin, "events", "--json")
	cmd.Dir, cmd.Env = h.home, append(cleanEnv(), h.env...)
	out, err := cmd.StdoutPipe()
	must(t, err)
	notes, err := cmd.StderrPipe()
	must(t, err)
	must(t, cmd.Start())
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	if ready, err := bufio.NewReader(notes).ReadString('\n'); err != nil || !strings.Contains(ready, "watching") {
		t.Fatalf("events did not start: %q %v", ready, err)
	}
	lines, all := make(chan string, 100), ""
	go func() {
		for s := bufio.NewScanner(out); s.Scan(); {
			lines <- s.Text()
		}
	}()
	return func(what string) map[string]any {
		t.Helper()
		select {
		case l := <-lines:
			all += l + "\n"
			var e map[string]any
			must(t, json.Unmarshal([]byte(l), &e))
			return e
		case <-time.After(15 * time.Second):
			t.Fatalf("no event: %s; so far:\n%s", what, all)
			return nil
		}
	}, func() string { return all }
}

// sunstack events reports each state change once, with what it proves and no
// text of the conversation, for this host and the org's others. sunstack
// wait --for waits for the same states, and a session that stops or a host
// that cannot be reached ends the wait with its own result.
func TestEventsAndWaitFor(t *testing.T) {
	t.Parallel()
	hub, addr, hosts := newOrg(t, "laptop")
	laptop := hosts[0]
	laptop.join(t, hub, addr)
	stopLaptop, _ := laptop.connector(t)
	const a, b, c, far = "00000000-0000-4000-8000-0000000000e1", "00000000-0000-4000-8000-0000000000e2", "00000000-0000-4000-8000-0000000000e3", "00000000-0000-4000-8000-0000000000e4"
	// Each host's sessions, as its Claude Code lists them. The name is one
	// Claude Code made from the conversation.
	put := func(h *orgHost, states ...string) {
		t.Helper()
		var list []map[string]any
		for i := 0; i < len(states); i += 2 {
			list = append(list, map[string]any{"pid": os.Getpid(), "sessionId": states[i], "cwd": h.home, "kind": "interactive", "status": states[i+1], "name": "Secret plan"})
		}
		claudeList(t, h.env, list...)
	}
	put(hub, a, "idle", b, "idle", c, "idle")
	put(laptop, far, "busy")
	soon(t, "the laptop's session at the hub", func() bool {
		return strings.Contains(hub.run(t, "org", "--json").out, far) || strings.Contains(hub.run(t, "sessions", "--host", "all", "--json").out, far)
	})
	soon(t, "the hub's own look", func() bool { return strings.Contains(hub.run(t, "sessions", "--json").out, c) })

	next, raw := hub.watchEvents(t)
	expectEvent := func(event, host, id, from, state string) {
		t.Helper()
		e := next(event)
		if e["event"] != event || e["host"] != host || e["session"] != id || e["from"] != from || e["state"] != state || e["after"] == "" || e["at"] == "" {
			t.Fatalf("want %s of %s on %s (%s to %s), got %v", event, id, host, from, state, e)
		}
	}
	// The wait runs while the states change: it has had its first look.
	waiting := func(args ...string) func() (result, map[string]any) {
		t.Helper()
		done, trace := make(chan result, 1), filepath.Join(t.TempDir(), "trace")
		env := append(append([]string{}, hub.env...), "SUNSTACK_DRIVE_TRACE="+trace)
		go func() { done <- sh(t, hub.home, env, append([]string{"wait", "--json"}, args...)...) }()
		soon(t, "the first look of a wait", func() bool { _, err := os.Stat(trace); return err == nil })
		return func() (result, map[string]any) {
			t.Helper()
			r := <-done
			var v map[string]any
			if err := json.Unmarshal([]byte(r.out), &v); err != nil {
				t.Fatalf("wait %v printed no JSON (%v): %+v", args, err, r)
			}
			return r, v
		}
	}
	// A plugin's claude -p comes and goes on both hosts, and is no session.
	const helper = "00000000-0000-4000-8000-0000000000e9"
	for _, h := range []*orgHost{hub, laptop} {
		dir := filepath.Join(h.home, ".claude", "sessions")
		must(t, os.MkdirAll(dir, 0o755))
		must(t, os.WriteFile(filepath.Join(dir, strconv.Itoa(os.Getpid())+".json"), []byte(`{"sessionId":"`+helper+`","entrypoint":"sdk-cli"}`), 0o600))
	}
	put(hub, a, "idle", b, "idle", c, "idle", helper, "busy")
	put(laptop, far, "busy", helper, "busy")
	soon(t, "both helpers in the list", func() bool {
		return strings.Count(hub.run(t, "sessions", "--host", "all", "--state", "active", "--json").out, helper) == 2
	})
	time.Sleep(1200 * time.Millisecond) // events has looked since
	put(laptop, far, "busy")
	put(hub, a, "busy", b, "idle", c, "idle")
	expectEvent("turn_started", "hub-host", a, "idle", "active")
	both := waiting(a, b, "--for", "idle")
	either := waiting(a, "laptop:"+far, "--any", "--for", "pending")
	put(hub, a, "idle", b, "idle", c, "idle")
	expectEvent("turn_ended", "hub-host", a, "active", "idle")
	r, v := both()
	if expect(t, r, 0, "both idle"); v["result"] != "reached" || !strings.Contains(r.out, `"event":"turn_ended"`) {
		t.Fatalf("both idle: %s", r.out)
	}
	// Another host's change, for both commands.
	put(laptop, far, "waiting")
	expectEvent("needs_user", "laptop", far, "active", "pending")
	r, v = either()
	if expect(t, r, 0, "one pending"); v["result"] != "reached" || !strings.Contains(r.out, `"reached":true,"changed":true,"event":"needs_user"`) {
		t.Fatalf("one of them pending: %s", r.out)
	}
	// A session that stops is a result of its own.
	stops := waiting(b, "--for", "pending")
	put(hub, a, "idle", c, "idle")
	expectEvent("gone", "hub-host", b, "idle", "not_running")
	r, v = stops()
	if expect(t, r, 5, "a session that stops"); v["result"] != "not_running" {
		t.Fatalf("a session that stops: %s", r.out)
	}
	for word, text := range map[string]string{"the name made from the conversation": "Secret", "a claim of success": "done"} {
		if strings.Contains(raw(), text) {
			t.Errorf("an event carries %s:\n%s", word, raw())
		}
	}
	r = hub.run(t, "wait", a, "--for", "active", "--timeout", "1")
	expect(t, r, 5, "timeout")
	requireContains(t, r.stderr, "timeout")
	requireContains(t, r.out, a+": idle")
	// Names that fit several sessions are refused with the sessions, and the
	// words of other tools are no state.
	r = hub.run(t, "wait", "Secret plan", "--for", "idle")
	expect(t, r, 1, "ambiguous")
	requireContains(t, r.stderr, "ambiguous")
	requireContains(t, r.out, a, c)
	expect(t, hub.run(t, "wait", a, "--for", "done"), 2, "no such state")
	expect(t, hub.run(t, "wait", a, "--any"), 2, "--any without --for")

	// The laptop goes away: its last contact was long ago.
	gone := waiting("laptop:"+far, "--for", "idle")
	stopLaptop()
	// A request of the laptop that was under way when it stopped can still
	// write a contact of now, however late: the old one is put back then.
	const old = "2026-01-02T03:04:05Z - laptop\n"
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			seen, _ := filepath.Glob(filepath.Join(hub.home, ".sunstack", "hub", "*", "seen", "*"))
			for _, f := range seen {
				if b, _ := os.ReadFile(f); string(b) != old {
					_ = os.WriteFile(f, []byte(old), 0o600)
				}
			}
			select {
			case <-stop:
				return
			case <-time.After(50 * time.Millisecond):
			}
		}
	}()
	defer func() { close(stop); <-stopped }()
	if e := next("the host is lost"); e["event"] != "host_lost" || e["host"] != "laptop" || e["reason"] != "no_contact" {
		t.Fatalf("a host out of reach: %v", e)
	}
	r, v = gone()
	if expect(t, r, 5, "a host out of reach"); v["result"] != "host_lost" || !strings.Contains(r.out, `"reached":false`) {
		t.Fatalf("a wait on a host out of reach: %s", r.out)
	}
}

// The connector's last look can be from before a turn that began without
// tmux telling of it. A wait does not end on it.
func TestWaitLooksItself(t *testing.T) {
	t.Parallel()
	const a, b = "00000000-0000-4000-8000-0000000000e5", "00000000-0000-4000-8000-0000000000e6"
	hub := mkOrgHost(t, "hub-host")
	hub.env = append(hub.env, "SUNSTACK_HUB_SNAP_MS=9000")
	expect(t, hub.run(t, "hub", "init", "testorg"), 0, "hub init")
	put := func(states ...string) {
		var list []map[string]any
		for i := 0; i < len(states); i += 2 {
			list = append(list, map[string]any{"pid": os.Getpid(), "sessionId": states[i], "cwd": hub.home, "kind": "interactive", "status": states[i+1]})
		}
		claudeList(t, hub.env, list...)
	}
	put(a, "idle", b, "busy")
	hub.serve(t)
	soon(t, "the connector's look", func() bool { _, err := os.Stat(hub.file("cache/live.json")); return err == nil })
	put(a, "busy", b, "busy")
	if out := hub.run(t, "sessions", "--json").out; !strings.Contains(out, `"idle"`) {
		t.Fatalf("the kept look is not the old one, so this proves nothing: %s", out)
	}
	r := hub.run(t, "wait", a, "--for", "idle", "--timeout", "2", "--json")
	if r.code != 5 || !strings.Contains(r.out, `"result":"timeout"`) || !strings.Contains(r.out, `"state":"active"`) {
		t.Errorf("a wait for a session at work, that was idle in the kept look: %d %s", r.code, r.out)
	}
	r = hub.run(t, "wait", a, "--for", "active", "--json")
	if expect(t, r, 0, "it is active"); !strings.Contains(r.out, `"result":"reached"`) {
		t.Errorf("for active: %s", r.out)
	}
}
