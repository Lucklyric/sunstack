package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Lucklyric/sunstack/internal/hub"
)

// org allow and deny are the user's: refused from an agent session, and
// a grant names the host's key (§20.7).
func TestOrgAllow(t *testing.T) {
	hubHost, addr, hosts := newOrg(t, "laptop")
	laptop := hosts[0]
	laptop.join(t, hubHost, addr)
	soon(t, "the hub pins laptop", func() bool {
		return strings.Contains(hubHost.run(t, "org", "keys").out, "laptop")
	})
	agent := &orgHost{name: hubHost.name, home: hubHost.home, env: append(append([]string{}, hubHost.env...), "CLAUDECODE=1")}
	r := agent.run(t, "org", "allow", "laptop", "spawn")
	expect(t, r, 2, "allow from an agent session")
	requireContains(t, r.stderr, "user_only")

	// So is a pane sunstack recorded for a session, even without the
	// CLI's variables.
	s := privateTmux(t, t.TempDir(), hubHost.env)
	s.tmux(t, "set-option", "-p", "-t", s.pane, "@sunstack_launch", "0123456789abcdef")
	inPane := &orgHost{name: hubHost.name, home: hubHost.home, env: append(append([]string{}, hubHost.env...), "TMUX="+envValue(s.env, "TMUX"), "TMUX_PANE="+s.pane)}
	expect(t, inPane.run(t, "org", "allow", "laptop", "spawn"), 2, "allow from a session's pane")

	r = hubHost.run(t, "org", "allow", "laptop", "spawn", "peek")
	expect(t, r, 0, "allow")
	requireContains(t, r.out, "laptop", "may now peek, spawn", "secrets printed there", "starts Claude or Codex")
	requireContains(t, hubHost.run(t, "org", "allow").out, "laptop: peek, spawn")
	expect(t, hubHost.run(t, "org", "allow", "laptop", "shell"), 1, "unknown kind")
	expect(t, hubHost.run(t, "org", "allow", "nobody", "peek"), 1, "unknown host")
	expect(t, hubHost.run(t, "org", "deny", "laptop", "peek", "spawn"), 0, "deny")
	requireContains(t, hubHost.run(t, "org", "allow").out, "No host may")

	// Agent grants are separate, scoped to stable local team IDs, and
	// grant management still refuses both CLI and pane agent identities.
	alpha := hubHost.team(t, "alpha")
	hubHost.team(t, "beta")
	legacy := hubHost.team(t, "legacy")
	must(t, os.Remove(filepath.Join(legacy, "sunstack", "TEAM")))
	for _, cmd := range []string{"allow", "deny"} {
		r := agent.run(t, "org", cmd, "laptop", "spawn", "--agents", "--teams", "alpha")
		expect(t, r, 2, cmd+" agent grants from an agent")
		requireContains(t, r.stderr, "user_only")
		expect(t, inPane.run(t, "org", cmd, "laptop", "spawn", "--agents"), 2, cmd+" agent grants from a recorded pane")
	}
	for _, args := range [][]string{
		{"allow", "laptop", "peek", "--agents"},
		{"allow", "laptop", "spawn", "--agents"},
		{"allow", "laptop", "spawn", "--agents", "--teams", "legacy"},
		{"allow", "laptop", "spawn", "--agents", "--teams", "alpha,"},
	} {
		r := hubHost.run(t, append([]string{"org"}, args...)...)
		if r.code == 0 {
			t.Errorf("invalid agent grant accepted: %v", args)
		}
	}
	for _, max := range []string{"0", "11", "two", ""} {
		expect(t, hubHost.run(t, "org", "allow", "laptop", "spawn", "--agents", "--teams", "alpha", "--max", max), 2, "invalid max")
	}
	for _, args := range [][]string{
		{"allow", "laptop", "spawn", "--teams", "alpha"},
		{"allow", "laptop", "spawn", "--max", "2"},
		{"allow", "laptop", "peek", "--agents", "--teams", "alpha", "--max", "2"},
		{"allow", "laptop", "spawn", "peek", "--agents", "--teams", "alpha"},
		{"deny", "laptop", "spawn", "--agents", "--teams", "alpha"},
		{"deny", "laptop", "spawn", "--agents", "--max", "2"},
	} {
		expect(t, hubHost.run(t, append([]string{"org"}, args...)...), 2, "invalid agent grant options")
	}
	r = hubHost.run(t, "org", "allow", "laptop", "spawn", "--agents", "--teams", "alpha,beta", "--max", "3")
	expect(t, r, 0, "allow agent spawn")
	requireContains(t, r.out, "spawn:agents", "max 3", "as you", "this host's permission rules", "repeated jobs keep costing")
	grants := func() map[string]*hub.Grant {
		t.Helper()
		var gs map[string]*hub.Grant
		must(t, json.Unmarshal([]byte(readText(t, hubHost.file("remote/allow.json"))), &gs))
		return gs
	}
	id := hostID(t, laptop)
	gs := grants()
	if gs[id] != nil || gs[id+":spawn:agents"] == nil {
		t.Fatalf("agent and user grants not separate: %+v", gs)
	}
	alphaID := ""
	for _, line := range strings.Split(readText(t, filepath.Join(alpha, "sunstack", "TEAM")), "\n") {
		if strings.HasPrefix(line, "id: ") {
			alphaID = strings.TrimPrefix(line, "id: ")
		}
	}
	if alphaID == "" || !slices.Contains(gs[id+":spawn:agents"].Teams, alphaID) || slices.Contains(gs[id+":spawn:agents"].Teams, "alpha") {
		t.Fatalf("agent grant stores names instead of IDs: %+v", gs[id+":spawn:agents"])
	}
	r = hubHost.run(t, "org", "allow", "laptop", "peek", "--agents")
	expect(t, r, 0, "copy spawn teams for peek")
	requireContains(t, r.out, "every pane in these teams", "your own sessions included")
	expect(t, hubHost.run(t, "org", "allow", "laptop", "spawn", "--agents", "--teams", "beta"), 0, "replace spawn grant")
	gs = grants()
	if gs[id+":spawn:agents"].Max != 2 || slices.Contains(gs[id+":spawn:agents"].Teams, alphaID) || !slices.Contains(gs[id+":peek:agents"].Teams, alphaID) {
		t.Errorf("regrant did not replace or changed peek copy: %+v", gs)
	}
	expect(t, hubHost.run(t, "org", "allow", "laptop", "spawn"), 0, "separate user grant")
	requireContains(t, hubHost.run(t, "org", "allow").out, "laptop: spawn, key", "laptop: spawn:agents, teams", "laptop: peek:agents, teams", "max 2", "age ")
	expect(t, hubHost.run(t, "org", "deny", "laptop", "spawn", "--agents"), 0, "deny agent spawn only")
	gs = grants()
	if gs[id+":spawn:agents"] != nil || gs[id+":peek:agents"] == nil || gs[id] == nil {
		t.Errorf("deny removed other grants: %+v", gs)
	}
	expect(t, hubHost.run(t, "org", "deny", "laptop", "peek", "--agents"), 0, "deny agent peek")
	// Explicit peek teams work without a spawn agent grant.
	r = hubHost.run(t, "org", "allow", "laptop", "peek", "--agents", "--teams", "alpha")
	expect(t, r, 0, "explicit peek teams")
	// Agent requests are not built yet: the grant says it has no effect.
	requireContains(t, r.out, "no effect for now")
}

// Remote peek (§20.5): granted on the host that has the session, asked by
// the user, answered sealed; pane text never sits in a file in the clear.
func TestRemotePeek(t *testing.T) {
	// The hub-host's sessions run on a private tmux server, which its
	// connector knows as the default one.
	events := t.TempDir() // the stand-in CLI records what it was given here
	s := privateTmux(t, t.TempDir(), []string{"SUNSTACK_TEST_EVENTS=" + events})
	hubHost, addr, hosts := newOrgEnv(t, []string{"SUNSTACK_TMUX_SOCKET=" + s.socket}, "laptop")
	laptop := hosts[0]
	laptop.join(t, hubHost, addr)
	laptop.connector(t)
	p := hubHost.team(t, "shop")
	s.start(t, "claude", "idle")
	sid := "00000000-0000-4000-8000-000000000031"
	claim := append(append(append([]string{}, hubHost.env...), s.env...), "CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID="+sid)
	expect(t, sh(t, p, claim, "as", "builder.alice"), 0, "claim in the pane")
	s.tmux(t, "send-keys", "-t", s.pane, "-l", "PEEK-MARKER-7 --token 0123456789abcdef")
	soon(t, "both hosts pinned", func() bool {
		return strings.Contains(laptop.run(t, "org", "keys").out, "hub-host") && strings.Contains(hubHost.run(t, "org", "keys").out, "laptop")
	})

	// Not granted yet: the hub-host answers with a sealed refusal.
	r := laptop.run(t, "peek", "hub-host:shop/builder.alice", "--lines", "5")
	expect(t, r, 1, "peek without a grant")
	requireContains(t, r.stderr, "not allowed", "org allow laptop peek")

	// Even a signed user request cannot use this host's agent grant.
	expect(t, hubHost.run(t, "org", "allow", "laptop", "peek", "--agents", "--teams", "shop"), 0, "allow agent peek only")
	r = laptop.run(t, "peek", "hub-host:shop/builder.alice", "--lines", "5")
	expect(t, r, 1, "user peek with only an agent grant")
	requireContains(t, r.stderr, "not allowed")

	expect(t, hubHost.run(t, "org", "allow", "laptop", "peek"), 0, "allow peek")
	r = laptop.run(t, "peek", "hub-host:shop/builder.alice", "--lines", "5")
	expect(t, r, 0, "peek")
	requireContains(t, r.out, "builder.alice on hub-host", "PEEK-MARKER-7", "--token ****")
	// A spawned session's first prompt holds its claim token; peek masks it.
	if strings.Contains(r.out, "0123456789abcdef") {
		t.Errorf("remote peek shows the token: %s", r.out)
	}
	if l := sh(t, p, s.env, "peek", s.pane); strings.Contains(l.out, "0123456789abcdef") || !strings.Contains(l.out, "--token ****") {
		t.Errorf("local peek: %s", l.out)
	}

	// Refused: pane IDs across hosts, too many lines, an agent session.
	expect(t, laptop.run(t, "peek", "hub-host:%1"), 1, "pane ID across hosts")
	expect(t, laptop.run(t, "peek", "hub-host:shop/builder.alice", "--lines", "80"), 2, "more than 50 lines")
	agent := &orgHost{name: laptop.name, home: laptop.home, env: append(append([]string{}, laptop.env...), "CODEX_THREAD_ID="+sid)}
	expect(t, agent.run(t, "peek", "hub-host:shop/builder.alice"), 2, "peek from an agent session")

	// No file on either host, or at the hub, holds the pane text.
	for _, h := range []*orgHost{hubHost, laptop} {
		filepath.WalkDir(filepath.Join(h.home, ".sunstack"), func(path string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				if b, _ := os.ReadFile(path); strings.Contains(string(b), "PEEK-MARKER-7") {
					t.Errorf("%s holds the pane text", path)
				}
			}
			return nil
		})
	}
}

// Remote spawn (§20.4): the receiving host starts the session in the team's
// home after its own checks; the reply never carries the claim token.
func TestRemoteSpawn(t *testing.T) {
	events := t.TempDir()
	s := privateTmux(t, t.TempDir(), []string{"SUNSTACK_TEST_EVENTS=" + events})
	hubHost, addr, hosts := newOrgEnv(t, []string{"SUNSTACK_TMUX_SOCKET=" + s.socket}, "laptop")
	laptop := hosts[0]
	laptop.join(t, hubHost, addr)
	laptop.connector(t)
	p := hubHost.team(t, "shop")
	must(t, os.MkdirAll(filepath.Join(p, "web"), 0o755))
	soon(t, "both hosts pinned", func() bool {
		return strings.Contains(laptop.run(t, "org", "keys").out, "hub-host") && strings.Contains(hubHost.run(t, "org", "keys").out, "laptop")
	})

	r := laptop.run(t, "spawn", "hub-host:shop/builder.alice", "--task", "remote", "--tool", "claude", "--yes")
	expect(t, r, 1, "spawn without a grant")
	requireContains(t, r.stderr, "not allowed")
	expect(t, laptop.run(t, "spawn", "hub-host:shop/builder.alice", "--tool", "claude"), 2, "no --yes without a terminal")
	agent := &orgHost{name: laptop.name, home: laptop.home, env: append(append([]string{}, laptop.env...), "CLAUDECODE=1")}
	expect(t, agent.run(t, "spawn", "hub-host:shop/builder.alice", "--yes"), 2, "spawn from an agent session")

	expect(t, hubHost.run(t, "org", "allow", "laptop", "spawn"), 0, "allow spawn")
	r = laptop.run(t, "spawn", "hub-host:shop/builder.alice", "--task", "remote", "--tool", "claude", "--note", "say hello", "--yes")
	expect(t, r, 0, "remote spawn")
	requireContains(t, r.out, "builder.alice_remote on hub-host", "ss-shop-")
	if strings.Contains(r.out, "token") {
		t.Errorf("the reply shows the token: %s", r.out)
	}
	pane := field(paneRe, r.out)
	if got := s.tmux(t, "show-options", "-p", "-v", "-t", pane, "@sunstack_request"); got == "" {
		t.Error("the pane does not carry the request ID")
	}

	r = laptop.run(t, "spawn", "--free", "--team", "hub-host:shop", "--dir", "web", "--name", "helper", "--tool", "codex", "--yes")
	expect(t, r, 0, "remote free spawn")
	requireContains(t, r.out, "helper on hub-host")
	// A new free session has no session ID until its first prompt; peek
	// finds it by its label in the team.
	expect(t, hubHost.run(t, "org", "allow", "laptop", "peek"), 0, "allow peek")
	soon(t, "peek the free session by label", func() bool {
		r := laptop.run(t, "peek", "hub-host:shop/helper", "--lines", "5")
		return r.code == 0 && strings.Contains(r.out, "helper on hub-host")
	})
	r = laptop.run(t, "peek", "hub-host:shop/nobody", "--lines", "5")
	expect(t, r, 1, "peek an unknown name")
	requireContains(t, r.stderr, "no agent or free session nobody")
	r = laptop.run(t, "spawn", "--free", "--team", "hub-host:shop", "--dir", "../outside", "--tool", "codex", "--yes")
	expect(t, r, 1, "a --dir that leaves the team")
	requireContains(t, r.stderr, "subfolder")

	eventually(t, "two launches", func() bool { return len(launches(t, []string{"SUNSTACK_TEST_EVENTS=" + events})) == 2 })
	var args []string
	for _, e := range launches(t, []string{"SUNSTACK_TEST_EVENTS=" + events}) {
		args = append(args, e.Cwd+" "+strings.Join(e.Args, " "))
	}
	requireContains(t, strings.Join(args, "|"), "say hello", "/web")
}

// Remote update (§20.6): the asked host updates, answers with its version,
// then ends its connector; the restarted connector sends the reply.
func TestRemoteUpdate(t *testing.T) {
	hubHost, addr, hosts := newOrg(t, "laptop")
	laptop := hosts[0]
	laptop.env = append(laptop.env, "SUNSTACK_SERVICE=1", "SUNSTACK_UPDATE_CMD=echo updated", "SUNSTACK_NO_UPDATE_CHECK=1")
	hubHost.env = append(hubHost.env, "SUNSTACK_NO_UPDATE_CHECK=1")
	laptop.join(t, hubHost, addr)
	laptop.connector(t)
	soon(t, "both hosts pinned", func() bool {
		return strings.Contains(hubHost.run(t, "org", "keys").out, "laptop") && strings.Contains(laptop.run(t, "org", "keys").out, "hub-host")
	})
	// The roster carries each host's version.
	soon(t, "versions in the roster", func() bool {
		return strings.Count(hubHost.run(t, "hub", "hosts").out, "version unknown") == 0
	})

	// The hub host's cached roster as it was before the laptop joined: the
	// request reads the roster again instead of saying there is no laptop.
	var cached map[string]any
	must(t, json.Unmarshal([]byte(readText(t, hubHost.file("remote/roster.json"))), &cached))
	ro := cached["roster"].(map[string]any)
	var kept []any
	for _, h := range ro["hosts"].([]any) {
		if h.(map[string]any)["name"] != "laptop" {
			kept = append(kept, h)
		}
	}
	ro["hosts"] = kept
	stale, _ := json.Marshal(cached)
	must(t, os.WriteFile(hubHost.file("remote/roster.json"), stale, 0o600))

	r := hubHost.run(t, "org", "update", "laptop", "--yes")
	expect(t, r, 1, "update without a grant")
	requireContains(t, r.out, "not allowed")

	expect(t, laptop.run(t, "org", "allow", "hub-host", "update"), 0, "allow update")
	done := make(chan result, 1)
	go func() { done <- hubHost.run(t, "org", "update", "laptop", "--yes") }()
	// The laptop's connector ends after queuing its reply; start it again,
	// as the service manager would.
	soon(t, "the update ran", func() bool {
		// The request before the grant was answered at once, never journaled.
		j := readFileOr(laptop.file("remote/requests.json"))
		return strings.Count(j, `"status": "done"`)+strings.Count(j, `"status":"done"`) == 1
	})
	// Until the old connector has exited, a new one finds it busy.
	var logs func() string
	soon(t, "a new connector", func() bool {
		var stop func()
		stop, logs = laptop.connector(t)
		time.Sleep(500 * time.Millisecond)
		if strings.Contains(logs(), "busy") {
			stop()
			return false
		}
		return true
	})
	select {
	case r = <-done:
	case <-time.After(90 * time.Second):
		t.Fatalf("no update reply; laptop connector: %s\noutbox: %v\nsent: %v", logs(), readFileOr(laptop.file("remote/requests.json")), entries(laptop.file("outbox")))
	}
	expect(t, r, 0, "update")
	requireContains(t, r.out, "laptop updated", "its connector restarts")
}

func readFileOr(path string) string {
	b, _ := os.ReadFile(path)
	return string(b)
}

func entries(dir string) []string {
	var out []string
	es, _ := os.ReadDir(dir)
	for _, e := range es {
		out = append(out, e.Name())
	}
	return out
}

// A host's org name can differ from its machine's host name; the roster
// and the views carry both, and either names the host.
func TestHostMachineName(t *testing.T) {
	hubHost, addr, hosts := newOrg(t, "laptop")
	laptop := hosts[0]
	laptop.env = append(laptop.env, "SUNSTACK_MACHINE_NAME=laptop-box-7")
	laptop.join(t, hubHost, addr)
	soon(t, "the machine name in the roster", func() bool {
		laptop.run(t, "org", "--refresh")
		return strings.Contains(hubHost.run(t, "hub", "hosts").out, "laptop-box-7")
	})
	expect(t, hubHost.run(t, "org", "--refresh"), 0, "refresh")
	requireContains(t, hubHost.run(t, "org", "--by", "host").out, "laptop · laptop-box-7")
	expect(t, hubHost.run(t, "org", "allow", "laptop-box-7", "peek"), 0, "allow by machine name")
	requireContains(t, hubHost.run(t, "org", "allow").out, "laptop: peek")
}
