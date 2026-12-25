package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
)

// Every operation one host asks another for is in both logs under one ID,
// with who asked and why it was allowed and never its text, and one that
// cannot be logged does not run. sunstack review reads the grant log and the
// logs of both hosts together and states what does not fit.
func TestOperationLogAndReview(t *testing.T) {
	t.Parallel()
	hub, addr, hosts := newOrg(t, "laptop")
	laptop := hosts[0]
	laptop.join(t, hub, addr)
	laptop.connector(t)
	const asker, worker, other = "00000000-0000-4000-8000-0000000000a7", "00000000-0000-4000-8000-0000000000b7", "00000000-0000-4000-8000-0000000000c7"
	run := func(id string, h *orgHost) map[string]any {
		return map[string]any{"pid": os.Getpid(), "sessionId": id, "cwd": h.home, "kind": "interactive", "status": "idle"}
	}
	claudeList(t, laptop.env, run(asker, laptop))
	claudeList(t, hub.env, run(worker, hub), run(other, hub))
	soon(t, "both hosts pinned", func() bool {
		return strings.Contains(laptop.run(t, "org", "keys").out, "hub-host") && strings.Contains(hub.run(t, "org", "keys").out, "laptop")
	})
	agent := &orgHost{name: laptop.name, home: laptop.home, env: append(append([]string{}, laptop.env...), "CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID="+asker)}
	log := func(h *orgHost) string { b, _ := os.ReadFile(h.file("log/ops.jsonl")); return string(b) }
	lines := func(h *orgHost) (out []core.OpLine) {
		for _, l := range strings.Split(strings.TrimSpace(log(h)), "\n") {
			var x core.OpLine
			must(t, json.Unmarshal([]byte(l), &x))
			out = append(out, x)
		}
		return out
	}
	type finding struct {
		Rule, Host, By string
		Info           bool
	}
	type answer struct {
		Findings []finding
		Limits   []string
		Compared []struct {
			Source  string
			Matched int
		}
	}
	review := func(h *orgHost, args ...string) (a answer, rules []string) {
		t.Helper()
		r := h.run(t, append([]string{"review", "--json"}, args...)...)
		expect(t, r, 0, "review")
		must(t, json.Unmarshal([]byte(r.out), &a))
		for _, f := range a.Findings {
			rules = append(rules, f.Rule+" "+f.Host)
		}
		return a, rules
	}

	// The user, then an agent under a grant, then a close nobody allowed.
	expect(t, laptop.run(t, "send", "hub-host:"+worker, "count the orders"), 0, "the user's message")
	r := agent.run(t, "send", "hub-host:"+worker, "count the orders")
	expect(t, r, 4, "an agent with no grant")
	r = laptop.run(t, "grant", asker, "--task", "orders", "--to", worker, "--kinds", "send", "--json")
	expect(t, r, 0, "grant")
	var g struct{ ID string }
	must(t, json.Unmarshal([]byte(r.out), &g))
	expect(t, agent.run(t, "send", "hub-host:"+worker, "count the orders", "--grant", g.ID), 0, "an agent's message")
	expect(t, laptop.run(t, "kill", "hub-host:"+worker, "--yes"), 1, "a close from a host not trusted")
	soon(t, "both messages delivered and logged", func() bool {
		return strings.Count(log(laptop), `"event":"end"`) == 3 && strings.Count(log(hub), `"event":"end"`) == 3
	})
	var got []string
	for _, h := range []*orgHost{laptop, hub} {
		for _, l := range lines(h) {
			if l.Event != "log_starts" {
				got = append(got, fmt.Sprintf("%s %s %s %s %s>%s:%s %s %s", l.Side, l.Event, l.Op, l.Class, l.FromHost, l.Host, l.Target[34:], l.By+"/"+l.Tool+"/"+l.Basis, l.Result))
			}
		}
	}
	slices.Sort(got)
	where := " laptop>hub-host:b7 "
	var want []string
	for _, w := range []string{
		"begin send types" + where + "user//user ", "end send types" + where + "user//user ok",
		"begin send types" + where + "agent/claude/grant:" + g.ID + " ", "end send types" + where + "agent/claude/grant:" + g.ID + " ok",
	} {
		want = append(want, "asked "+w, "ran "+w)
	}
	// Its user never said this host may ask: nothing began there.
	want = append(want, "asked begin close closes"+where+"user//user ", "asked end close closes"+where+"user//user untrusted", "ran end close closes"+where+"user//user untrusted")
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("the logs:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if strings.Contains(log(laptop)+log(hub), "orders") {
		t.Error("a log line holds the text of a message")
	}
	a, rules := review(laptop, "--host", "all")
	if len(rules) != 0 || len(a.Compared) != 1 || a.Compared[0].Source != "answer" || a.Compared[0].Matched != 3 {
		t.Fatalf("a clean review: %+v", a)
	}

	// With no line, nothing is asked, and nothing runs.
	block := func(h *orgHost) (undo func()) {
		p := h.file("log/ops.jsonl")
		must(t, os.Rename(p, p+".kept"))
		must(t, os.Mkdir(p, 0o755))
		return func() { must(t, os.Remove(p)); must(t, os.Rename(p+".kept", p)) }
	}
	undo := block(laptop)
	r = laptop.run(t, "send", "hub-host:"+other, "not logged")
	expect(t, r, 1, "a message that cannot be logged")
	requireContains(t, r.stderr, "op_log")
	if m, _ := filepath.Glob(laptop.file("outbox/*.json")); len(m) != 0 {
		t.Errorf("it is queued: %v", m)
	}
	undo()
	expect(t, hub.run(t, "org", "trust", "laptop"), 0, "trust")
	undo = block(hub)
	r = laptop.run(t, "kill", "hub-host:"+other, "--yes")
	expect(t, r, 1, "a close the other host cannot log")
	requireContains(t, r.stderr, "operation log")
	undo()

	// What does not fit. The logs begin well before, so a missing line counts.
	old := time.Now().Add(-time.Hour).UTC().Format("2006-01-02T15:04:05Z")
	edit := func(h *orgHost, f func(string) string) {
		must(t, os.WriteFile(h.file("log/ops.jsonl"), []byte(f(log(h))), 0o600))
	}
	for _, h := range []*orgHost{laptop, hub} {
		edit(h, func(s string) string {
			_, rest, _ := strings.Cut(s, "\n")
			return `{"v":1,"at":"` + old + `","event":"log_starts"}` + "\n" + rest
		})
	}
	var first core.OpLine
	for _, l := range lines(laptop) {
		if l.Basis == "grant:"+g.ID && l.Event == "begin" {
			first = l
		}
	}
	add := func(id, at, basis, target string) {
		l := first
		l.OpID, l.At, l.Basis, l.Target = id, at, basis, target
		b, _ := json.Marshal(l)
		edit(laptop, func(s string) string { return s + string(b) + "\n" })
	}
	expect(t, laptop.run(t, "grant", "end", g.ID), 0, "end the grant")
	add("x1", first.At, "grant:g0000", worker)
	add("x2", first.At, "grant:"+g.ID, other)
	add("x3", time.Now().Add(time.Minute).UTC().Format("2006-01-02T15:04:05Z"), "grant:"+g.ID, worker)
	edit(hub, func(s string) string { // the other host loses its lines of one message
		var keep []string
		for _, l := range strings.Split(s, "\n") {
			if !strings.Contains(l, first.OpID) {
				keep = append(keep, l)
			}
		}
		return strings.Join(keep, "\n")
	})
	// One it was asked for by a host before the log proves nothing.
	edit(hub, func(s string) string {
		return s + `{"v":1,"at":"` + first.At + `","event":"begin","op_id":"o1","side":"ran","from_host":"laptop","by":"not_told","op":"send","host":"hub-host","target":"` + worker + `"}` + "\n" +
			`{"v":1,"at":"` + first.At + `","event":"end","op_id":"o1","side":"ran","from_host":"laptop","by":"not_told","op":"send","host":"hub-host","target":"` + worker + `","result":"ok"}` + "\n"
	})
	for i := 0; i < 4; i++ {
		expect(t, agent.run(t, "send", "hub-host:"+other, "again"), 4, "refused")
	}
	a, rules = review(laptop, "--host", "hub-host")
	slices.Sort(rules)
	if want := []string{"after_end laptop", "no_grant laptop", "one_sided laptop", "outside_grant laptop", "refused_often laptop"}; !slices.Equal(rules, want) {
		t.Errorf("findings %v, want %v, limits %v", rules, want, a.Limits)
	}
	// A crowd is information. A log that starts too late proves nothing.
	for i := 0; i < 21; i++ {
		add(fmt.Sprintf("y%d", i), first.At, "reply", worker)
	}
	edit(hub, func(s string) string {
		return strings.Replace(s, old, time.Now().UTC().Format("2006-01-02T15:04:05Z"), 1)
	})
	a, rules = review(laptop, "--host", "hub-host")
	if slices.Contains(rules, "one_sided laptop") || !strings.Contains(strings.Join(a.Limits, "|"), "log_starts_later") {
		t.Errorf("a log that starts later: %v, limits %v", rules, a.Limits)
	}
	if !slices.ContainsFunc(a.Findings, func(f finding) bool { return f.Rule == "burst" && f.Info }) {
		t.Errorf("no burst: %+v", a.Findings)
	}
	requireContains(t, laptop.run(t, "review").out, "by claude session "+asker, "not checked: one_sided")
}

// A connector can bring the answer to a request at once. So the request is
// noted before it can leave: with no note, nothing is asked. An answer that
// no note matches is dropped, and the command would wait for it in vain.
func TestRequestIsNotedFirst(t *testing.T) {
	t.Parallel()
	hub, addr, hosts := newOrg(t, "laptop")
	laptop := hosts[0]
	laptop.join(t, hub, addr)
	expect(t, laptop.run(t, "sessions", "--host", "hub-host"), 0, "an answer")
	asked := laptop.file("remote/asked")
	must(t, os.RemoveAll(asked))
	must(t, os.WriteFile(asked, nil, 0o600))
	if r := laptop.run(t, "peek", "hub-host:%1"); r.code == 0 || strings.Contains(r.stderr, "no_answer") || strings.Contains(r.stderr, "timeout") {
		t.Errorf("asked with no note: %d %s", r.code, r.stderr)
	}
	if left, _ := filepath.Glob(laptop.file("outbox/*.json")); len(left) != 0 {
		t.Errorf("it can still leave: %v", left)
	}
}
