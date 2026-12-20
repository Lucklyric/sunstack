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
)

// The list is a tool a caller shapes: a folder with what is below it, groups
// with counts, the fields it picks, and a text match that names the field
// it hit. The core counts and reports, and picks nothing.
func TestSessionsShape(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	s := privateTmux(t, p, isolatedEnv(t))
	home := envValue(s.env, "HOME")
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	billing, api, web, other := filepath.Join(root, "billing"), filepath.Join(root, "billing", "api"), filepath.Join(root, "billing", "web"), filepath.Join(root, "billing2")
	for _, d := range []string{api, web, other} {
		must(t, os.MkdirAll(d, 0o755))
	}
	line := func(v map[string]any) string { b, _ := json.Marshal(v); return string(b) + "\n" }
	const top, named, stale, beside, thread = "00000000-0000-4000-8000-0000000001a1", "00000000-0000-4000-8000-0000000001a2", "00000000-0000-4000-8000-0000000001a3", "00000000-0000-4000-8000-0000000001a4", "00000000-0000-4000-8000-0000000001b1"
	claude := func(sid, cwd string, age time.Duration, lines ...string) {
		path := filepath.Join(home, ".claude", "projects", "demo", sid+".jsonl")
		must(t, os.MkdirAll(filepath.Dir(path), 0o755))
		body := line(map[string]any{"type": "user", "cwd": cwd, "entrypoint": "cli", "message": map[string]any{"role": "user", "content": "a private prompt"}}) + strings.Join(lines, "")
		must(t, os.WriteFile(path, []byte(body), 0o600))
		at := time.Now().Add(-age)
		must(t, os.Chtimes(path, at, at))
	}
	claude(top, billing, 0, line(map[string]any{"type": "ai-title", "aiTitle": "Refund ledger"}))
	claude(named, api, time.Hour, line(map[string]any{"type": "custom-title", "customTitle": "kite-run", "sessionId": named}))
	claude(stale, web, 10*24*time.Hour)
	claude(beside, other, 2*time.Hour)
	rollout := filepath.Join(home, ".codex", "sessions", "2026", "12", "07", "rollout-2026-12-07T11-02-00-"+thread+".jsonl")
	must(t, os.MkdirAll(filepath.Dir(rollout), 0o755))
	must(t, os.WriteFile(rollout, []byte(line(map[string]any{"type": "session_meta", "payload": map[string]any{"id": thread, "cwd": api, "source": "exec", "originator": "codex_exec"}})), 0o600))
	at := time.Now().Add(-3 * time.Hour)
	must(t, os.Chtimes(rollout, at, at))
	claudeList(t, s.env, map[string]any{"pid": os.Getpid(), "sessionId": top, "cwd": billing, "kind": "interactive", "status": "busy"})

	ids := func(args ...string) []string {
		t.Helper()
		var out []string
		for _, r := range sessionList(t, p, s.env, args...).Sessions {
			out = append(out, r.ID)
		}
		slices.Sort(out)
		return out
	}
	// A folder is itself and what is below it; a folder beside it with the
	// same start of its name is not. --folder-only is the exact folder.
	if got := ids("--folder", billing); !slices.Equal(got, []string{top, named, stale, thread}) {
		t.Errorf("--folder with what is below: %v", got)
	}
	if got := ids("--folder", billing, "--folder-only"); !slices.Equal(got, []string{top}) {
		t.Errorf("--folder-only: %v", got)
	}
	expect(t, sh(t, p, s.env, "sessions", "--folder-only"), 2, "--folder-only with no folder")

	// Groups: the last 7 days, the group with a session in a turn first,
	// then newest activity; the older ones are counted.
	type group struct {
		Folder, Host, Tool, State, Day *string
		Sessions                       int
		States                         map[string]int
		LastActive                     string `json:"last_active"`
	}
	groups := func(args ...string) (g []group, older, cut int) {
		t.Helper()
		r := sh(t, p, s.env, append([]string{"sessions", "--json", "--group"}, args...)...)
		expect(t, r, 0, "sessions --group "+strings.Join(args, " "))
		var l struct {
			Groups   []group
			Sessions []any
			Older    int `json:"older_groups"`
			Cut      int
		}
		must(t, json.Unmarshal([]byte(r.out), &l))
		if len(l.Sessions) != 0 || strings.Contains(r.out, "private prompt") {
			t.Errorf("a group answer holds rows or prompt text: %s", r.out)
		}
		return l.Groups, l.Older, l.Cut
	}
	g, older, _ := groups("folder", "--folder", root)
	if len(g) != 3 || older != 1 || *g[0].Folder != billing || g[0].States["active"] != 1 || *g[1].Folder != api || g[1].Sessions != 2 || g[1].States["not_running"] != 1 || *g[2].Folder != other || g[0].Host == nil || g[0].Tool != nil {
		t.Fatalf("groups by folder: %+v, older %d", g, older)
	}
	if g, older, _ := groups("folder", "--folder", root, "--all"); len(g) != 4 || older != 0 || *g[3].Folder != web {
		t.Errorf("--all: %+v, older %d", g, older)
	}
	// An explicit time is a filter on the sessions, as in the list.
	if g, older, _ := groups("folder", "--folder", root, "--days", "30"); len(g) != 4 || older != 0 {
		t.Errorf("--days: %+v, older %d", g, older)
	}
	if g, _, cut := groups("folder", "--folder", root, "--limit", "1"); len(g) != 1 || cut != 2 {
		t.Errorf("--limit on groups: %+v, cut %d", g, cut)
	}
	g, _, _ = groups("tool,state", "--folder", root, "--all")
	if len(g) != 3 || *g[0].Tool != "claude" || *g[0].State != "active" || g[0].Folder != nil || g[0].Host != nil {
		t.Errorf("groups by tool and state: %+v", g)
	}
	if g, _, _ := groups("day", "--folder", root); len(g) != 1 && len(g) != 2 || *g[0].Day != time.Now().UTC().Format("2006-01-02") {
		t.Errorf("groups by day: %+v", g)
	}
	// In text a folder stands under the listed folder above it.
	text := sh(t, p, s.env, "sessions", "--group", "folder", "--folder", root).out
	requireContains(t, text, "\n  api ", "\n"+other+" ", "3 groups by folder, 5 of 5 sessions", "1 older groups not shown (--days N or --all)")
	if strings.Contains(text, "\n  "+other) || strings.Contains(text, api) {
		t.Errorf("the group text: %s", text)
	}
	for _, bad := range [][]string{{"--group", "project"}, {"--group", "folder,folder"}, {"--group", "folder", "--detail"}, {"--group", "folder", "--fields", "id"}, {"--group", "folder", "--all", "--days", "3"}, {"--all"}, {"--fields", "id,size"}, {"--match", " "}} {
		r := sh(t, p, s.env, append([]string{"sessions"}, bad...)...)
		expect(t, r, 2, "sessions "+strings.Join(bad, " "))
		if msg := r.out + r.stderr; len(bad) > 1 && (bad[1] == "project" && !strings.Contains(msg, "folder, host, team, tool, origin, state, day") || bad[1] == "id,size" && !strings.Contains(msg, "last_prompt, last_reply")) {
			t.Errorf("the refusal does not list the valid ones: %s", msg)
		}
	}

	// The caller picks the fields of a row. A field brings its reason.
	r := sh(t, p, s.env, "sessions", "--json", "--folder", billing, "--folder-only", "--fields", "id,state,title")
	expect(t, r, 0, "--fields")
	var picked struct {
		Fields   []string
		Sessions []map[string]any
	}
	must(t, json.Unmarshal([]byte(r.out), &picked))
	if len(picked.Sessions) != 1 || len(picked.Sessions[0]) != 3 || picked.Sessions[0]["id"] != top || picked.Sessions[0]["state"] != "active" || picked.Sessions[0]["title"] != "Refund ledger" || len(picked.Fields) != 3 {
		t.Errorf("--fields: %s", r.out)
	}
	requireContains(t, sh(t, p, s.env, "sessions", "--folder", root, "--fields", "state,name,reach").out, "state  name  reach\n", "not_running  kite-run  resume\n", "active  -  next_prompt (no_pane)\n", "5 of 5 sessions")

	// --match: a plain text in the folder, the name, the team or the title,
	// letter case ignored, and the row names the field.
	for text, want := range map[string][2]string{"KITE": {named, "name"}, "billing2": {beside, "folder"}, "refund LEDGER": {top, "title"}} {
		l := sessionList(t, p, s.env, "--match", text)
		if len(l.Sessions) != 1 || l.Sessions[0].ID != want[0] || l.Sessions[0].Matched != want[1] || l.Matched != 1 || l.Sessions[0].Title != "" {
			t.Errorf("--match %s: %+v", text, l.Sessions)
		}
	}
	if l := sessionList(t, p, s.env, "--match", "private prompt"); len(l.Sessions) != 0 {
		t.Errorf("a match reads no prompt: %+v", l.Sessions)
	}
	// The filters come first: a match then counts by group.
	if g, _, _ := groups("tool", "--match", "api", "--all"); len(g) != 2 || g[0].Sessions != 1 || g[1].Sessions != 1 {
		t.Errorf("--match with --group: %+v", g)
	}
}

// The same options on another host run there, before its reply is cut to
// one frame, so a group counts every session and a match searches them all.
func TestRemoteSessionsShape(t *testing.T) {
	t.Parallel()
	hubHost, addr, hosts := newOrg(t, "laptop")
	laptop := hosts[0]
	laptop.join(t, hubHost, addr)
	laptop.connector(t)
	line := func(v map[string]any) string { b, _ := json.Marshal(v); return string(b) + "\n" }
	work, api := filepath.Join(hubHost.home, "billing"), filepath.Join(hubHost.home, "billing", "api")
	must(t, os.MkdirAll(api, 0o755))
	write := func(h *orgHost, n int, cwd string) {
		path := filepath.Join(h.home, ".claude", "projects", "demo", fmt.Sprintf("00000000-0000-4000-8000-%012d.jsonl", n))
		must(t, os.MkdirAll(filepath.Dir(path), 0o755))
		must(t, os.WriteFile(path, []byte(line(map[string]any{"type": "user", "cwd": cwd, "message": map[string]any{"role": "user", "content": "x"}})), 0o600))
	}
	// More sessions in one folder than one reply carries rows.
	for n := 1; n <= 310; n++ {
		write(hubHost, n, api)
	}
	write(hubHost, 900, work)
	write(laptop, 901, laptop.home)
	type answer struct {
		Groups []struct {
			Folder, Host *string
			Sessions     int
		}
		Sessions []struct{ ID, Host, Matched string }
		Matched  int
		Cut      int
		Hosts    []struct {
			Host, Source string
			Missing      []string
		}
	}
	ask := func(args ...string) (a answer) {
		t.Helper()
		r := laptop.run(t, append([]string{"sessions", "--json"}, args...)...)
		expect(t, r, 0, "sessions "+strings.Join(args, " "))
		must(t, json.Unmarshal([]byte(r.out), &a))
		return a
	}
	var a answer
	soon(t, "the hub-host answers the laptop", func() bool {
		a = ask("--host", "all", "--group", "folder")
		return len(a.Hosts) == 1 && a.Hosts[0].Source == "answer"
	})
	if len(a.Groups) != 3 || len(a.Hosts[0].Missing) != 0 || len(a.Sessions) != 0 || a.Matched != 312 {
		t.Fatalf("groups of every host: %+v", a)
	}
	seen := map[string]int{}
	for _, g := range a.Groups {
		seen[*g.Host+" "+*g.Folder] = g.Sessions
	}
	if seen["hub-host "+api] != 310 || seen["hub-host "+work] != 1 || seen["laptop "+laptop.home] != 1 {
		t.Errorf("the counts by folder and host: %v", seen)
	}
	requireContains(t, laptop.run(t, "sessions", "--host", "hub-host", "--group", "folder").out, "\n  api ", "2 groups by folder, 311 of 311 sessions on hub-host\n")
	// A folder with what is below it, and a match, both on the other host.
	if a := ask("--host", "hub-host", "--folder", work, "--limit", "5"); len(a.Sessions) != 5 || a.Matched != 311 || len(a.Hosts[0].Missing) != 0 {
		t.Errorf("a folder and below on another host: matched %d, %+v", a.Matched, a.Hosts)
	}
	if a := ask("--host", "hub-host", "--folder", work, "--folder-only"); len(a.Sessions) != 1 || a.Matched != 1 {
		t.Errorf("the exact folder on another host: %+v", a)
	}
	// A read may use the connector's last look at the processes, and says
	// so, on this host and in another host's answer. --fresh looks itself.
	type looked struct {
		LiveAsOf string `json:"live_as_of"`
		Hosts    []struct {
			LiveAsOf string `json:"live_as_of"`
		}
	}
	look := func(args ...string) (l looked) {
		t.Helper()
		r := laptop.run(t, append([]string{"sessions", "--json", "--limit", "1"}, args...)...)
		expect(t, r, 0, "sessions "+strings.Join(args, " "))
		must(t, json.Unmarshal([]byte(r.out), &l))
		return l
	}
	soon(t, "a read uses the connector's look", func() bool {
		l := look("--host", "all")
		return l.LiveAsOf != "" && l.Hosts[0].LiveAsOf != ""
	})
	if l := look("--fresh"); l.LiveAsOf != "" {
		t.Errorf("--fresh used the kept look: %+v", l)
	}
	var d struct {
		LiveAsOf string `json:"live_as_of"`
	}
	soon(t, "a read of one session uses it", func() bool {
		must(t, json.Unmarshal([]byte(laptop.run(t, "session", fmt.Sprintf("00000000-0000-4000-8000-%012d", 901), "--json").out), &d))
		return d.LiveAsOf != ""
	})
	if r := laptop.run(t, "session", fmt.Sprintf("00000000-0000-4000-8000-%012d", 901), "--json", "--fresh"); strings.Contains(r.out, "live_as_of") {
		t.Errorf("session --fresh used the kept look: %s", r.out)
	}
	if a := ask("--host", "all", "--match", "BILLING/api", "--limit", "3"); len(a.Sessions) != 3 || a.Matched != 310 || a.Sessions[0].Matched != "folder" || a.Sessions[0].Host != "hub-host" || len(a.Hosts[0].Missing) != 0 {
		t.Errorf("a match on every host: %+v", a)
	}
}
