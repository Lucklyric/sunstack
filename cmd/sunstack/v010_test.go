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
	t.Parallel()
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
	requireContains(t, r.out, "laptop", "may now peek, spawn", "May include secrets", "starts Claude or Codex")
	requireContains(t, hubHost.run(t, "org", "allow").out, "laptop: peek, spawn")
	expect(t, hubHost.run(t, "org", "allow", "laptop", "shell"), 1, "unknown kind")
	expect(t, hubHost.run(t, "org", "allow", "nobody", "peek"), 1, "unknown host")
	expect(t, hubHost.run(t, "org", "deny", "laptop", "peek", "spawn"), 0, "deny")
	// Its entry stays, with nothing: without one it would have what joining gives.
	requireContains(t, hubHost.run(t, "org", "allow").out, "Every host of the org may peek here", "laptop: nothing")

	// A terminal here is a permission of its own: trust does not give it, an
	// agent never does, and it says what it allows.
	view := func() string { return hubHost.run(t, "org", "allow").out }
	expect(t, hubHost.run(t, "org", "trust", "laptop"), 0, "trust")
	requireContains(t, view(), "open a terminal here (sunstack org trust <host> --control): none")
	expect(t, agent.run(t, "org", "trust", "laptop", "--control"), 2, "control from an agent session")
	expect(t, hubHost.run(t, "org", "allow", "laptop", "control"), 1, "control is no kind of an entry")
	r = hubHost.run(t, "org", "trust", "laptop", "--control")
	expect(t, r, 0, "control")
	requireContains(t, r.out, "see and type in every", "answer any prompt", "never an agent", "--no-control takes it back")
	requireContains(t, view(), "--control): laptop")
	expect(t, hubHost.run(t, "org", "trust", "laptop", "--no-control"), 0, "no control")
	requireContains(t, view(), "--control): none")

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
	if gs[id] == nil || len(gs[id].Kinds) != 0 || gs[id+":spawn:agents"] == nil {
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
	requireContains(t, hubHost.run(t, "org", "allow").out, "laptop: spawn, key", "laptop: spawn:agents, teams", "laptop: peek:agents, teams", "max 2", "age ", "Agent requests are not built yet, so agent grants have no effect.")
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
	t.Parallel()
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

	// Taken back from the laptop: the hub-host answers with a sealed refusal
	// that names the reason and who changes it, where and how.
	expect(t, hubHost.run(t, "org", "deny", "laptop", "peek"), 0, "deny peek")
	r := laptop.run(t, "peek", "hub-host:shop/builder.alice", "--lines", "5")
	expect(t, r, 1, "peek after a deny")
	requireContains(t, r.stderr, "restricted: hub-host does not let laptop peek", "on hub-host, in a terminal: sunstack org allow laptop peek")

	// Even a signed user request cannot use this host's agent grant.
	expect(t, hubHost.run(t, "org", "allow", "laptop", "peek", "--agents", "--teams", "shop"), 0, "allow agent peek only")
	r = laptop.run(t, "peek", "hub-host:shop/builder.alice", "--lines", "5")
	expect(t, r, 1, "user peek with only an agent grant")
	requireContains(t, r.stderr, "restricted")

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
	t.Parallel()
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

	for _, target := range [][]string{
		{"hub-host:shop/builder.alice"},
		{"--free", "--team", "hub-host:shop"},
		{"--free", "--beside", "hub-host:00000000-0000-4000-8000-000000000010"},
	} {
		for _, opt := range [][]string{{"--read-only"}, {"--full-auto"}, {"--model", "opus"}, {"--effort", "high"}, {"--title", "review"}} {
			args := append([]string{"spawn", "--yes"}, target...)
			r := laptop.run(t, append(args, opt...)...)
			expect(t, r, 2, "unsupported remote spawn option")
			requireContains(t, r.stderr, "usage", opt[0])
		}
	}
	for _, dir := range []string{"outbox", "outbox/sent"} {
		files, err := filepath.Glob(filepath.Join(laptop.file(dir), "*.json"))
		must(t, err)
		if len(files) != 0 {
			t.Fatalf("unsupported remote spawn sent requests: %v", files)
		}
	}

	r := laptop.run(t, "spawn", "hub-host:shop/builder.alice", "--task", "remote", "--tool", "claude", "--yes")
	expect(t, r, 1, "spawn without a grant")
	requireContains(t, r.stderr, "untrusted: hub-host does not let laptop spawn", "on hub-host, in a terminal: sunstack org trust laptop")
	expect(t, laptop.run(t, "spawn", "hub-host:shop/builder.alice", "--tool", "claude"), 2, "no --yes without a terminal")
	agent := &orgHost{name: laptop.name, home: laptop.home, env: append(append([]string{}, laptop.env...), "CLAUDECODE=1")}
	expect(t, agent.run(t, "spawn", "hub-host:shop/builder.alice", "--yes"), 2, "spawn from an agent session")

	// One org trust of the new host by the user here, and it may spawn.
	expect(t, hubHost.run(t, "org", "trust", "laptop"), 0, "trust the laptop")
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

	// A read is answered beside a slow request: a CLI that does not stay up
	// is waited for, for seconds.
	s.tmux(t, "set-environment", "-g", "SUNSTACK_TEST_MODE", "exit")
	panes := func() int { return len(strings.Fields(s.tmux(t, "list-panes", "-a", "-F", "#{pane_id}"))) }
	before, slow := panes(), make(chan struct{})
	go func() {
		defer close(slow)
		sh(t, laptop.home, laptop.env, "spawn", "--free", "--team", "hub-host:shop", "--name", "slow", "--tool", "codex", "--yes")
	}()
	soon(t, "the slow spawn began", func() bool { return panes() > before })
	r = laptop.run(t, "sessions", "--host", "hub-host", "--json")
	requireContains(t, r.out, `"source": "answer"`)
	select {
	case <-slow:
		t.Error("the read was answered only after the slow spawn")
	default:
	}
	<-slow
}

// Remote update (§20.6): the asked host updates, answers with its version,
// then ends its connector; the restarted connector sends the reply.
func TestRemoteUpdate(t *testing.T) {
	t.Parallel()
	hubHost, addr, hosts := newOrg(t, "desk", "laptop")
	desk, laptop := hosts[0], hosts[1]
	laptop.env = append(laptop.env, "SUNSTACK_SERVICE=1", "SUNSTACK_UPDATE_CMD=echo updated", "SUNSTACK_NO_UPDATE_CHECK=1")
	hubHost.env = append(hubHost.env, "SUNSTACK_NO_UPDATE_CHECK=1")
	desk.env = append(desk.env, "SUNSTACK_NO_UPDATE_CHECK=1")
	// The desk joins before the laptop and runs no connector yet: its cached
	// roster has no laptop, and nothing renews it.
	desk.join(t, hubHost, addr)
	laptop.join(t, hubHost, addr)
	_, _, firstExited := laptop.connectorProc(t)
	soon(t, "both hosts pinned", func() bool {
		return strings.Contains(hubHost.run(t, "org", "keys").out, "laptop") && strings.Contains(laptop.run(t, "org", "keys").out, "hub-host")
	})
	// The roster carries each host's version.
	soon(t, "the laptop's version in the roster", func() bool {
		for _, l := range strings.Split(hubHost.run(t, "hub", "hosts").out, "\n") {
			if strings.HasPrefix(strings.TrimSpace(l), "laptop") {
				return !strings.Contains(l, "version unknown")
			}
		}
		return false
	})

	r := hubHost.run(t, "org", "update", "laptop", "--yes")
	expect(t, r, 1, "update without a grant")
	requireContains(t, r.out, "untrusted", "sunstack org trust hub-host")

	// A request from a host whose cached roster has no laptop reads the
	// roster again instead of saying there is no laptop. Its connector starts
	// once the request is queued, to bring the answer.
	if strings.Contains(readText(t, desk.file("remote/roster.json")), `"laptop"`) {
		t.Fatal("the desk's cached roster already lists the laptop")
	}
	asked := make(chan result, 1)
	go func() { asked <- desk.run(t, "org", "update", "laptop", "--yes") }()
	soon(t, "the desk's request queued", func() bool {
		select {
		case r = <-asked:
			t.Fatalf("the desk's request ended before it was queued: %s%s", r.out, r.stderr)
		default:
		}
		m, _ := filepath.Glob(desk.file("remote/asked/*.json"))
		return len(m) == 1
	})
	desk.connector(t)
	select {
	case r = <-asked:
	case <-time.After(90 * time.Second):
		t.Fatal("no answer to the desk's request")
	}
	expect(t, r, 1, "update from the desk without a grant")
	requireContains(t, r.out, "untrusted")

	expect(t, laptop.run(t, "org", "allow", "hub-host", "update"), 0, "allow update")
	done := make(chan result, 1)
	go func() { done <- hubHost.run(t, "org", "update", "laptop", "--yes") }()
	// The laptop's connector ends after queuing its reply; once it has, start
	// it again, as the service manager would.
	soon(t, "the update ran", func() bool {
		// The requests before the grant were answered at once, never journaled.
		j := readFileOr(laptop.file("remote/requests.json"))
		return strings.Count(j, `"status": "done"`)+strings.Count(j, `"status":"done"`) == 1
	})
	select {
	case <-firstExited:
	case <-time.After(30 * time.Second):
		t.Fatal("the laptop's connector did not end after the update")
	}
	_, logs := laptop.connector(t)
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
	t.Parallel()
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
	expect(t, hubHost.run(t, "org", "allow", "laptop-box-7", "spawn"), 0, "allow by machine name")
	requireContains(t, hubHost.run(t, "org", "allow").out, "laptop: peek, spawn")
}
