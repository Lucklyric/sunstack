//go:build !windows

package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
	"github.com/Lucklyric/sunstack/internal/web"
)

// freePort is a port that nothing listens on just now.
func freePort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	defer l.Close()
	return strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
}

// throughServe stands in for Tailscale Serve, for one signed-in person.
func throughServe(t *testing.T, target, login string) string {
	t.Helper()
	u, err := url.Parse(target)
	must(t, err)
	s := httptest.NewServer(&httputil.ReverseProxy{ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) { w.WriteHeader(http.StatusBadGateway) },
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(u)
			r.Out.Host = r.In.Host
			r.Out.Header.Set("Tailscale-User-Login", login)
		}})
	t.Cleanup(s.Close)
	return s.URL
}

func webGet(t *testing.T, address string) (int, string) {
	t.Helper()
	res, err := http.Get(address)
	if err != nil {
		return 0, err.Error()
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

// fakeTailscale stands in for the tailscale command, so that no test asks the
// real one: a tailnet whose addresses are this machine's loopback ones, where
// everything belongs to ana. A test changes an answer with a file in the
// host's own Sunstack home: status, whois, or either with .fail or .hang.
const fakeTailscale = `#!/bin/sh
f="$SUNSTACK_HOME/tailscale/$1"
if test -f "$f.hang"; then exec sleep 60; fi
if test -f "$f.fail"; then echo "no such thing" >&2; exit 1; fi
if test -f "$f"; then exec cat "$f"; fi
case "$1" in
status) echo '{"BackendState":"Running","Self":{"DNSName":"localhost.","UserID":7,"TailscaleIPs":["127.0.0.1","::1"]},"User":{"7":{"LoginName":"ana@example.com"}},"CurrentTailnet":{"MagicDNSEnabled":true}}';;
whois) echo '{"Node":{},"UserProfile":{"LoginName":"ana@example.com"}}';;
*) exit 2;;
esac
`

// tailscale changes what the stand-in says from now on, "" for as before.
func (h *orgHost) tailscale(t *testing.T, answer, says string) {
	t.Helper()
	dir := h.file("tailscale")
	must(t, os.MkdirAll(dir, 0o755))
	for _, name := range []string{"status", "whois"} {
		for _, how := range []string{"", ".fail", ".hang"} {
			os.Remove(filepath.Join(dir, name+how))
		}
	}
	if answer != "" {
		must(t, os.WriteFile(filepath.Join(dir, answer), []byte(says), 0o600))
	}
}

// webOn turns the app on for a host with a running connector and returns
// its address as ana sees it.
func (h *orgHost) webOn(t *testing.T) (address string) {
	t.Helper()
	r := h.run(t, "web", "on", "--port", freePort(t), "--json")
	expect(t, r, 0, "web on")
	var v struct{ Address string }
	must(t, json.Unmarshal([]byte(r.out), &v))
	address = strings.TrimSuffix(v.Address, "/")
	soon(t, "the app", func() bool { code, _ := webGet(t, address+"/api/me"); return code == 200 })
	return address
}

// The app on the tailnet: one command opens it, by the machine's name and by
// each of its addresses. Who asks is what Tailscale says of the connection,
// and nothing that the request says.
func TestWebTailnet(t *testing.T) {
	t.Parallel()
	hub, _, _ := newOrg(t, "laptop")
	address := hub.webOn(t)
	r := hub.run(t, "web")
	requireContains(t, r.out, "is on, for ana@example.com\n", "\n  "+address+"/\n", "is a secret", "Last asked: 2")
	if strings.Contains(r.out, "tailscale") || !strings.HasPrefix(address, "http://localhost:") {
		t.Errorf("web: %s", r.out)
	}
	secret := address[strings.LastIndex(address, "/"):]
	port := strings.TrimSuffix(strings.TrimPrefix(address, "http://localhost:"), secret)
	at := []string{"http://localhost:" + port, "http://127.0.0.1:" + port}
	if l, err := net.Listen("tcp", "[::1]:0"); err == nil { // a container can have none
		l.Close()
		at = append(at, "http://[::1]:"+port)
	}
	for _, a := range at {
		if code, body := webGet(t, a+secret); code != 200 || !strings.Contains(body, "<!doctype html>") {
			t.Errorf("%s without the last slash: %d %s", a, code, body)
		}
		if code, body := webGet(t, a+"/api/me"); code != 404 || body != "" {
			t.Errorf("%s without the secret: %d %s", a, code, body)
		}
	}
	addrs, err := net.InterfaceAddrs()
	must(t, err)
	for _, a := range addrs {
		if ip := a.(*net.IPNet).IP; !ip.IsLoopback() && !ip.IsLinkLocalUnicast() {
			if c, err := net.DialTimeout("tcp", net.JoinHostPort(ip.String(), port), time.Second); err == nil {
				c.Close()
				t.Errorf("it listens on another address of the machine too")
			}
		}
	}

	ask := func(headers ...string) (int, string) {
		q, err := http.NewRequest("GET", address+"/api/me", nil)
		must(t, err)
		for i := 0; i < len(headers); i += 2 {
			q.Header.Set(headers[i], headers[i+1])
		}
		res, err := http.DefaultClient.Do(q)
		must(t, err)
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	forged := []string{"Tailscale-User-Login", "ana@example.com", "Tailscale-User-Name", "Ana"}
	person := func(login string) string { return `{"Node":{},"UserProfile":{"LoginName":"` + login + `"}}` }
	// Ana herself is ana, whatever her request says.
	if code, body := ask("Tailscale-User-Login", "ben@example.com"); code != 200 || !strings.Contains(body, `"login":"ana@example.com"`) {
		t.Errorf("ana with a made-up header: %d %s", code, body)
	}
	if code, body := ask("X-Forwarded-For", "100.64.0.9"); code != 403 || !strings.Contains(body, "A proxy") {
		t.Errorf("through a proxy: %d %s", code, body)
	}
	before := strings.Count(readText(t, hub.file("log/reads.jsonl")), "web:ana@example.com")
	for _, c := range []struct{ what, answer, says, shows, logged string }{
		{"another person", "whois", person("ben@example.com"), "sunstack web on --also ben@example.com", `"by":"web:ben@example.com","kind":"web","result":"not_allowed"`},
		{"a tagged device", "whois", `{"Node":{"Tags":["tag:demo"]},"UserProfile":{"LoginName":"ana@example.com"}}`, "No Tailscale login", `"by":"web:","kind":"web","result":"no_login"`},
		{"a device that Tailscale does not know", "whois.fail", "", "did not say who asks", `"by":"web:","kind":"web","result":"whois_failed"`},
		{"an answer with no device", "whois", `{}`, "did not say who asks", ""},
		{"an answer that is none", "whois", "The app failed to start", "did not say who asks", ""},
		{"no answer", "whois.hang", "", "did not say who asks", ""},
	} {
		hub.tailscale(t, c.answer, c.says)
		time.Sleep(1100 * time.Millisecond) // an answer holds for a second
		began := time.Now()
		if code, body := ask(forged...); code != 403 || !strings.Contains(body, c.shows) || strings.Contains(body, "hub-host") {
			t.Errorf("%s: %d %s", c.what, code, body)
		}
		if took := time.Since(began); took > 8*time.Second {
			t.Errorf("%s: refused after %v", c.what, took)
		}
		requireContains(t, readText(t, hub.file("log/reads.jsonl")), c.logged)
	}
	log := readText(t, hub.file("log/reads.jsonl"))
	if strings.Count(log, "web:ana@example.com") != before || strings.Contains(log, secret[1:]) {
		t.Errorf("a refused request is logged as ana, or the secret is: %s", log)
	}
	hub.tailscale(t, "", "")
	soon(t, "ana gets in again", func() bool { code, _ := ask(); return code == 200 })

	// A login that is taken off ends the pages it has open.
	p := openPage(t, address)
	p.until(t, "a first state", func(web.State) bool { return true })
	expect(t, hub.run(t, "web", "on", "--login", "ben@example.com"), 0, "ben alone")
	over := time.After(10 * time.Second)
	for open := true; open; {
		select {
		case _, open = <-p.news:
		case <-over:
			t.Fatal("ana's page is still open")
		}
	}
	soon(t, "ana is out", func() bool { code, _ := webGet(t, address+"/api/me"); return code == 403 })

	// Tailscale goes away and comes back: the app says so and follows.
	expect(t, hub.run(t, "web", "off"), 0, "off")
	hub.tailscale(t, "status", `{"BackendState":"Stopped","Self":{}}`)
	r = hub.run(t, "web", "on", "--port", port)
	if expect(t, r, 2, "no login and no Tailscale"); !strings.Contains(r.stderr, "Tailscale is not connected") || !strings.Contains(r.stderr, "--login") {
		t.Errorf("web on: %s", r.stderr)
	}
	r = hub.run(t, "web", "on", "--port", port, "--login", "ana@example.com")
	expect(t, r, 0, "with a login")
	requireContains(t, r.out, "Its address is not known now: Tailscale is not connected")
	soon(t, "the reason", func() bool {
		return strings.Contains(hub.run(t, "web").out, "It cannot be served now, and is tried again: Tailscale is not connected")
	})
	hub.tailscale(t, "", "")
	soon(t, "it is served", func() bool {
		var v struct{ Address string }
		_ = json.Unmarshal([]byte(hub.run(t, "web", "--json").out), &v)
		code, _ := webGet(t, v.Address+"api/me")
		return code == 200
	})
	expect(t, hub.run(t, "web", "off"), 0, "off")
	hub.tailscale(t, "status", `{"BackendState":"Running","Self":{"UserID":7,"TailscaleIPs":["127.0.0.1"],"Tags":["tag:demo"]},"User":{"7":{"LoginName":"tagged-devices"}}}`)
	if r = hub.run(t, "web", "on"); r.code != 2 || !strings.Contains(r.stderr, "as no person") {
		t.Errorf("web on, on a tagged machine: %+v", r)
	}
}

// webOnServe is webOn behind Tailscale Serve.
func (h *orgHost) webOnServe(t *testing.T) (address, target string) {
	t.Helper()
	r := h.run(t, "web", "on", "--serve", "--login", "ana@example.com", "--port", freePort(t), "--json")
	expect(t, r, 0, "web on")
	var v struct{ Target string }
	must(t, json.Unmarshal([]byte(r.out), &v))
	address = throughServe(t, v.Target, "ana@example.com")
	soon(t, "the app", func() bool { code, _ := webGet(t, address+"/api/me"); return code == 200 })
	return address, v.Target
}

// The user turns the app on and off while the connector runs. A login that
// is added later needs no new Serve entry, and off closes it for everyone.
func TestWebOnOff(t *testing.T) {
	t.Parallel()
	hub, _, _ := newOrg(t, "laptop")
	requireContains(t, hub.run(t, "web").out, "is off")
	for _, args := range [][]string{{"on", "--login", "ana@example.com"}, {"off"}} {
		if r := sh(t, hub.home, append(append([]string{}, hub.env...), "CLAUDECODE=1"), append([]string{"web"}, args...)...); r.code != 2 || !strings.Contains(r.stderr, "user_only") {
			t.Errorf("an agent ran web %v: %+v", args, r)
		}
	}
	expect(t, hub.run(t, "web", "on", "--login", "ana smith"), 2, "no login but a name")
	address, target := hub.webOnServe(t)
	fi, err := os.Stat(hub.file("web.json"))
	if must(t, err); fi.Mode().Perm() != 0o600 {
		t.Errorf("web.json is %v", fi.Mode())
	}
	if code, body := webGet(t, address+"/api/me"); code != 200 || !strings.Contains(body, `"host":"hub-host"`) {
		t.Errorf("me: %d %s", code, body)
	}
	ben := throughServe(t, target, "ben@example.com")
	if code, _ := webGet(t, ben+"/api/me"); code != 403 {
		t.Errorf("ben, not on the list: %d", code)
	}
	r := hub.run(t, "web", "on", "--also", "ben@example.com")
	expect(t, r, 0, "also ben")
	if requireContains(t, r.out, "ana@example.com, ben@example.com"); strings.Contains(r.out, "tailscale serve") {
		t.Errorf("the Serve entry is good, and it asks for it again: %s", r.out)
	}
	// A setting of v0.30.0 names no way in: it stays with Serve.
	if text := readText(t, hub.file("web.json")); strings.Contains(text, "tailnet") {
		t.Errorf("a Serve setting that v0.30.0 would not write: %s", text)
	}
	soon(t, "ben gets in", func() bool { code, _ := webGet(t, ben+"/api/me"); return code == 200 })
	requireContains(t, hub.run(t, "web").out, "Last asked through Tailscale Serve: 2")
	r = hub.run(t, "web", "off")
	expect(t, r, 0, "off")
	requireContains(t, r.out, "Serve entry of before leads nowhere now")
	soon(t, "it is closed", func() bool { code, _ := webGet(t, address+"/api/me"); return code == 502 })
	if _, now := hub.webOnServe(t); now == target {
		t.Error("off and on again kept the secret")
	}
	// Someone else has the port: the user is told, and it is tried again.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	expect(t, hub.run(t, "web", "on", "--port", strconv.Itoa(l.Addr().(*net.TCPAddr).Port)), 0, "a port in use")
	soon(t, "the reason", func() bool { return strings.Contains(hub.run(t, "web").out, "cannot be served") })
	l.Close()
	soon(t, "it is served after all", func() bool { return !strings.Contains(hub.run(t, "web").out, "cannot be served") })
}

// page is an open connection of a browser: each state as it comes.
type page struct {
	news chan web.State
}

func openPage(t *testing.T, address string) *page {
	t.Helper()
	res, err := http.Get(address + "/api/events")
	must(t, err)
	t.Cleanup(func() { res.Body.Close() })
	p := &page{make(chan web.State, 100)}
	go func() {
		defer close(p.news)
		for s := bufio.NewScanner(res.Body); ; {
			s.Buffer(nil, 4<<20)
			for s.Scan() {
				var x web.State
				if b, ok := strings.CutPrefix(s.Text(), "data: "); ok && b != "null" && json.Unmarshal([]byte(b), &x) == nil {
					p.news <- x
				}
			}
			return
		}
	}()
	return p
}

// until waits for a state that fits and says how long it took.
func (p *page) until(t *testing.T, what string, fits func(web.State) bool) (web.State, time.Duration) {
	t.Helper()
	began, last, over := time.Now(), web.State{}, time.After(20*time.Second)
	for {
		select {
		case s, ok := <-p.news:
			if !ok {
				t.Fatalf("the page's connection ended before %s", what)
			}
			if last = s; fits(s) {
				return s, time.Since(began)
			}
		case <-over:
			b, _ := json.Marshal(last)
			t.Fatalf("no state with %s; the last: %s", what, b)
		}
	}
}

func hostIn(s web.State, name string) web.Host {
	for _, h := range s.Hosts {
		if h.Name == name {
			return *h
		}
	}
	return web.Host{}
}

func sessionIn(s web.State, host, id string) web.Session {
	for _, x := range hostIn(s, host).Sessions {
		if x.ID == id {
			return x
		}
	}
	return web.Session{}
}

// webLab is an org of two hosts, each with a private tmux server and a
// session in it, and a page of the app open on the hub.
type webLab struct {
	hub, laptop *orgHost
	here, far   *tmuxFixture
	address     string
	stopLaptop  func()
	set         map[string]func(state string)
	pane        map[string]string
}

const billingSID, kiteSID = "00000000-0000-4000-8000-0000000000b1", "00000000-0000-4000-8000-0000000000b2"

// With before, each tmux server is made ready by it first.
func newWebLab(t *testing.T, before ...func(*tmuxFixture)) *webLab {
	t.Helper()
	l := &webLab{here: attachable(t), far: attachable(t), set: map[string]func(string){}, pane: map[string]string{}}
	for _, f := range before {
		f(l.here)
		f(l.far)
	}
	// session puts a stand-in process in a new pane of a host.
	session := func(s *tmuxFixture, home, sid string) (env []string, set func(string), pane string) {
		pane = s.tmux(t, "split-window", "-d", "-P", "-F", "#{pane_id}", "-t", s.pane, "exec sleep 600")
		pid, _ := strconv.Atoi(s.show(t, pane, "#{pane_pid}"))
		env = []string{fmt.Sprintf(`SUNSTACK_TEST_PROCESS_TTYS={"%d":%q}`, pid, strings.TrimPrefix(s.show(t, pane, "#{pane_tty}"), "/dev/")), "SUNSTACK_TMUX_SOCKET=" + s.socket}
		work := filepath.Join(home, map[string]string{billingSID: "billing", kiteSID: "kite"}[sid])
		must(t, os.MkdirAll(work, 0o755))
		return env, func(state string) {
			dir := filepath.Join(home, ".claude", "sessions")
			must(t, os.MkdirAll(dir, 0o755))
			must(t, os.WriteFile(filepath.Join(dir, fmt.Sprint(pid)+".json"), []byte(`{"sessionId":"`+sid+`","entrypoint":"cli","status":"`+state+`"}`), 0o600))
			claudeList(t, []string{"SUNSTACK_CLAUDE_AGENTS=" + filepath.Join(home, "agents.json")}, map[string]any{"pid": pid, "sessionId": sid, "cwd": work, "kind": "interactive", "status": state, "name": "Secret plan"})
		}, pane
	}
	home := t.TempDir()
	hubEnv, set, pane := session(l.here, home, billingSID)
	l.set[billingSID], l.pane[billingSID] = set, pane
	set("idle")
	l.hub, _, _ = newOrgEnv(t, append(hubEnv, "HOME="+home, "USERPROFILE="+home, "SUNSTACK_CLAUDE_AGENTS="+filepath.Join(home, "agents.json")))
	addr := l.hub.serve(t)
	l.laptop = mkOrgHost(t, "laptop")
	env, set, pane := session(l.far, l.laptop.home, kiteSID)
	l.set[kiteSID], l.pane[kiteSID] = set, pane
	l.laptop.env = append(l.laptop.env, env...)
	set("busy")
	l.laptop.join(t, l.hub, addr)
	l.stopLaptop, _ = l.laptop.connector(t)
	l.address = l.hub.webOn(t)
	return l
}

// A page has both hosts' sessions and panes, and gets each change within a
// second, whoever made it in tmux. A window's name comes only when it asks
// that host for its windows.
func TestWebState(t *testing.T) {
	t.Parallel()
	l := newWebLab(t)
	p := openPage(t, l.address)
	s, _ := p.until(t, "both sessions", func(s web.State) bool {
		return sessionIn(s, "hub-host", billingSID).Pane != "" && sessionIn(s, "laptop", kiteSID).Pane != "" && len(hostIn(s, "laptop").Panes) == 2
	})
	if b := sessionIn(s, "hub-host", billingSID); b.Name != "billing" || b.Title != "Secret plan" || b.State != "idle" || s.Tools[b.Tool] != "Claude Code" || b.Pane != l.pane[billingSID] || !hostIn(s, "hub-host").You {
		t.Errorf("billing: %+v", b)
	}
	if k := sessionIn(s, "laptop", kiteSID); k.Name != "kite" || k.State != "active" || hostIn(s, "laptop").State != "live" {
		t.Errorf("kite: %+v", k)
	}
	for _, c := range []struct {
		host string
		tm   *tmuxFixture
	}{{"hub-host", l.here}, {"laptop", l.far}} {
		extra := c.tm.tmux(t, "new-window", "-d", "-n", "secret window", "-P", "-F", "#{pane_id}", "exec sleep 600")
		s, took := p.until(t, "a new pane on "+c.host, func(s web.State) bool {
			return slices.ContainsFunc(hostIn(s, c.host).Panes, func(x core.SeenPane) bool { return x.Pane == extra })
		})
		t.Logf("a new pane on %s: %v", c.host, took.Round(time.Millisecond))
		if took > 3*time.Second {
			t.Errorf("a new pane on %s took %v", c.host, took)
		}
		if b, _ := json.Marshal(s); strings.Contains(string(b), "secret window") {
			t.Errorf("a window's name is in the state: %s", b)
		}
		code, tree := webGet(t, l.address+"/api/tree?host="+c.host)
		if code != 200 || !strings.Contains(tree, `"window":"secret window"`) || !strings.Contains(tree, `"left":`) || !strings.Contains(tree, `"pane":"`+extra+`"`) {
			t.Errorf("the windows of %s: %d %s", c.host, code, tree)
		}
	}
	l.set[kiteSID]("waiting")
	l.far.tmux(t, "send-keys", "-t", l.pane[kiteSID], "x")
	s, _ = p.until(t, "kite waiting", func(s web.State) bool { return len(s.Waiting) == 1 })
	if w := s.Waiting[0]; w.Host != "laptop" || w.Session != kiteSID || w.Since == "" || sessionIn(s, "laptop", kiteSID).State != "pending" {
		t.Errorf("waiting: %+v", w)
	}
	// A page that comes later has it all at once.
	late, _ := openPage(t, l.address).until(t, "a first state", func(web.State) bool { return true })
	if len(late.Waiting) != 1 || len(late.Hosts) != 2 {
		t.Errorf("a late page: %+v", late)
	}
	// The laptop's user takes the permission back: the reason, with its fix.
	expect(t, l.laptop.run(t, "org", "deny", "hub-host", "peek"), 0, "deny")
	time.Sleep(1100 * time.Millisecond) // the last answer is kept for a second
	if code, body := webGet(t, l.address+"/api/tree?host=laptop"); code != 409 || !strings.Contains(body, `"reason":"restricted"`) || !strings.Contains(body, "sunstack org allow hub-host") {
		t.Errorf("the windows with no permission: %d %s", code, body)
	}
	if code, _ := webGet(t, l.address+"/api/tree?host=../x"); code != 409 {
		t.Errorf("no host's name: %d", code)
	}
}

// A busy host's snapshot is larger than one message to the hub. The app shows
// every pane all the same: of its own host, which needs no message, and of
// another, which leaves out old board text first. When that is not enough
// the other host's panes are not known, which is not the same as none, and
// the host itself still gives them.
func TestWebPanesOverTheLimit(t *testing.T) {
	t.Parallel()
	const windows, inEach = 10, 30
	l := newWebLab(t, func(tm *tmuxFixture) {
		for range windows { // panes with no program take no terminal of the machine
			win := tm.tmux(t, "new-window", "-d", "-t", "tests:", "-P", "-F", "#{window_id}", "exec sleep 600")
			var args []string
			for range inEach - 1 {
				args = append(args, "split-window", "-d", "-t", win, "", ";", "select-layout", "-t", win, "tiled", ";")
			}
			tm.tmux(t, args[:len(args)-1]...)
		}
	})
	all := 2 + windows*inEach
	// board gives a host a team with this much done and open work.
	board := func(h *orgHost, p string, done, open int) {
		text := strings.Repeat("the billing export ", 25)
		var b strings.Builder
		b.WriteString("## Now\n## Next\n")
		for i := range open {
			fmt.Fprintf(&b, "- 2026-12-01 KR%d [O1] %s\n", i+1, text)
		}
		b.WriteString("## Done\n")
		for i := range done {
			fmt.Fprintf(&b, "- 2026-11-01 KR%d %s (verified: test)\n", open+i+1, text)
		}
		must(t, os.WriteFile(filepath.Join(p, "sunstack", "BOARD.md"), []byte("## Objectives\n- 2026-11-01 O1 ship the export\n"), 0o644))
		must(t, os.WriteFile(filepath.Join(p, "sunstack", "builder.alice", "board.md"), []byte(b.String()), 0o644))
		expect(t, sh(t, p, h.env, "init"), 0, "init")
	}
	billing, kite := fixture(t), fixture(t)
	board(l.hub, billing, 1500, 5)
	board(l.laptop, kite, 1500, 5)
	soon(t, "the laptop's cut snapshot", func() bool {
		return strings.Contains(l.hub.run(t, "org", "--by", "host").out, "done entries not shown")
	})
	p := openPage(t, l.address)
	p.until(t, "every pane of both hosts", func(s web.State) bool {
		return len(hostIn(s, "hub-host").Panes) == all && len(hostIn(s, "laptop").Panes) == all
	})

	// So much open work that even the panes do not fit.
	board(l.hub, billing, 1500, 1500)
	board(l.laptop, kite, 1500, 1500)
	s, _ := p.until(t, "the laptop's panes left out", func(s web.State) bool { return hostIn(s, "laptop").Panes == nil })
	if x := sessionIn(s, "laptop", kiteSID); x.Pane != l.pane[kiteSID] || len(hostIn(s, "hub-host").Panes) != all {
		t.Errorf("kite is in pane %q, and the app's own host has %d panes", x.Pane, len(hostIn(s, "hub-host").Panes))
	}
	requireContains(t, l.hub.run(t, "org", "--by", "host").out, "the tmux panes")
	var tree struct{ Panes []core.TmuxPane }
	if code, body := webGet(t, l.address+"/api/tree?host=laptop"); code != 200 || json.Unmarshal([]byte(body), &tree) != nil || len(tree.Panes) != all {
		t.Errorf("the laptop itself gives %d panes, its tmux has %d: %d", len(tree.Panes), strings.Count(l.far.tmux(t, "list-panes", "-a"), "\n")+1, code)
	}
}

// The conversation of a session of every CLI, here and on another host, with
// no tool call and nothing that the CLI added. Opening one is a line in the
// read log, without its text.
func TestWebChat(t *testing.T) {
	t.Parallel()
	const claude, codex, agy = "00000000-0000-4000-8000-0000000000c1", "00000000-0000-4000-8000-0000000000c2", "00000000-0000-4000-8000-0000000000b1"
	none := filepath.Join(t.TempDir(), "windows")
	must(t, os.WriteFile(none, nil, 0o600))
	env := []string{"SUNSTACK_AGY_SCAN=on", "SUNSTACK_TEST_CODEX_WINDOWS=@" + none}
	hub, _, _ := newOrgEnv(t, env)
	addr := hub.serve(t)
	laptop := mkOrgHost(t, "laptop")
	laptop.env = append(laptop.env, env...)
	agyRecord, err := os.ReadFile("../../internal/core/testdata/records/brain/" + agy + "/.system_generated/logs/transcript.jsonl")
	must(t, err)
	for _, h := range []*orgHost{hub, laptop} {
		for path, text := range map[string]string{
			".claude/projects/-work-kite/" + claude + ".jsonl": `{"type":"user","timestamp":"2026-12-01T10:00:00Z","cwd":"/work/kite","message":{"content":"count the kites"}}
{"type":"user","message":{"content":"<system-reminder>added</system-reminder>"}}
{"type":"assistant","message":{"content":[{"type":"tool_use","name":"added"},{"type":"text","text":"There are 7 kites."}]}}
`,
			".codex/sessions/2026/12/01/rollout-x-" + codex + ".jsonl": `{"type":"session_meta","payload":{"id":"` + codex + `","cwd":"/work/billing"}}
{"type":"event_msg","timestamp":"2026-12-01T10:00:00Z","payload":{"type":"user_message","message":"count the bills"}}
{"type":"event_msg","payload":{"type":"agent_message","message":"There are 3 bills."}}
`,
			".gemini/antigravity-cli/brain/" + agy + "/.system_generated/logs/transcript.jsonl": string(agyRecord),
		} {
			path = filepath.Join(h.home, filepath.FromSlash(path))
			must(t, os.MkdirAll(filepath.Dir(path), 0o755))
			must(t, os.WriteFile(path, []byte(text), 0o600))
		}
	}
	laptop.join(t, hub, addr)
	laptop.connector(t)
	address := hub.webOn(t)
	soon(t, "the laptop", func() bool { code, _ := webGet(t, address+"/api/tree?host=laptop"); return code == 200 })
	for _, host := range []string{"hub-host", "laptop"} {
		for sid, want := range map[string][2]string{claude: {"count the kites", "There are 7 kites."}, codex: {"count the bills", "There are 3 bills."}, agy: {"count the orders", "There are 12 orders."}} {
			for range 2 {
				code, body := webGet(t, address+"/api/chat?host="+host+"&session="+sid+"&turns=20")
				if code != 200 || !strings.Contains(body, `"role":"user","text":"`+want[0]) || !strings.Contains(body, `"role":"assistant","text":"`+want[1]) || !strings.Contains(body, `"at":"2026-`) || strings.Contains(body, "added") {
					t.Errorf("%s on %s: %d %s", want[0], host, code, body)
				}
			}
		}
	}
	for _, q := range []string{"session=" + claude + "&turns=0", "session=x&turns=5", "session=00000000-0000-4000-8000-00000000dead&turns=5"} {
		if code, body := webGet(t, address+"/api/chat?host=hub-host&"+q); code != 409 || !strings.Contains(body, `"reason"`) {
			t.Errorf("%s: %d %s", q, code, body)
		}
	}
	log := readText(t, hub.file("log/reads.jsonl"))
	if n := strings.Count(log, `"by":"web:ana@example.com","kind":"chat","session":"laptop:`+claude+`","result":"ok"`); n != 1 {
		t.Errorf("%d lines for one conversation opened: %s", n, log)
	}
	there := readText(t, laptop.file("log/reads.jsonl"))
	requireContains(t, there, `"from":"hub-host"`, `"kind":"chat"`, claude)
	if strings.Contains(log+there, "kites") {
		t.Error("a log has what was said")
	}
}

type webScreen struct{ Host, Pane, Text, Reason, Message string }

// screens opens the live view of panes and returns the next screen that fits.
func openScreens(t *testing.T, address string, at ...string) func(what string, fits func(webScreen) bool) webScreen {
	t.Helper()
	res, err := http.Get(address + "/api/view?at=" + strings.Join(at, "&at="))
	must(t, err)
	t.Cleanup(func() { res.Body.Close() })
	news := make(chan webScreen, 1000)
	go func() {
		s := bufio.NewScanner(res.Body)
		s.Buffer(nil, 4<<20)
		for s.Scan() {
			var x webScreen
			if b, ok := strings.CutPrefix(s.Text(), "data: {"); ok && json.Unmarshal([]byte("{"+b), &x) == nil {
				news <- x
			}
		}
	}()
	return func(what string, fits func(webScreen) bool) webScreen {
		t.Helper()
		var last webScreen
		for {
			select {
			case last = <-news:
				if fits(last) {
					return last
				}
			case <-time.After(20 * time.Second):
				t.Fatalf("no screen with %s; the last: %+v", what, last)
			}
		}
	}
}

// A page shows panes of both hosts live, with their colors and without claim
// tokens. It attaches nothing to tmux. When the other host's user takes the
// permission back, its pane ends with the reason, and the other goes on.
func TestWebView(t *testing.T) {
	t.Parallel()
	l := newWebLab(t)
	openPage(t, l.address).until(t, "the laptop", func(s web.State) bool {
		return hostIn(s, "laptop").State == "live" && len(hostIn(s, "laptop").Panes) > 0
	})
	next := openScreens(t, l.address, "hub-host:%250", "laptop:%250")
	for _, c := range []struct {
		host string
		tm   *tmuxFixture
	}{{"hub-host", l.here}, {"laptop", l.far}} {
		began := time.Now()
		c.tm.tmux(t, "send-keys", "-t", c.tm.pane, `printf '\033[31mred\033[0m run --token abcdef0123456789\n'`, "Enter")
		s := next("the output on "+c.host, func(s webScreen) bool { return s.Host == c.host && strings.Contains(s.Text, "\x1b[31mred") })
		t.Logf("on %s after %v", c.host, time.Since(began).Round(time.Millisecond))
		if strings.Contains(s.Text, "abcdef0123456789") || !strings.Contains(s.Text, "--token ****") {
			t.Errorf("a token shows: %q", s.Text)
		}
		if c := c.tm.tmux(t, "list-clients"); c != "" {
			t.Errorf("something is attached: %s", c)
		}
	}
	expect(t, l.laptop.run(t, "org", "deny", "hub-host", "peek"), 0, "deny")
	if s := next("the end on the laptop", func(s webScreen) bool { return s.Reason != "" }); s.Host != "laptop" || s.Reason != "revoked" {
		t.Errorf("the permission taken back: %+v", s)
	}
	l.here.tmux(t, "send-keys", "-t", l.here.pane, "echo still-here", "Enter")
	next("the other goes on", func(s webScreen) bool { return s.Host == "hub-host" && strings.Contains(s.Text, "still-here") })
	if s := openScreens(t, l.address, "laptop:%250")("a refusal", func(s webScreen) bool { return s.Reason != "" }); s.Reason != "restricted" || !strings.Contains(s.Message, "sunstack org allow hub-host peek") {
		t.Errorf("with no permission: %+v", s)
	}
	if s := openScreens(t, l.address, "hub-host:%2599")("no pane", func(s webScreen) bool { return s.Reason != "" }); s.Reason != "no_pane" {
		t.Errorf("no such pane: %+v", s)
	}
	log := readText(t, l.hub.file("log/reads.jsonl"))
	if n := strings.Count(log, `"by":"web:ana@example.com","kind":"follow","session":"hub-host:%0","result":"ok"`); n != 1 || strings.Contains(log, "still-here") {
		t.Errorf("the read log: %s", log)
	}
}
