package web

import (
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
)

// The app follows the machine's Tailscale addresses while the connector
// runs: it opens when Tailscale comes up, moves with a new address, ignores
// what happens to other addresses, and closes when Tailscale goes.
func TestFollowsTailscale(t *testing.T) {
	home := t.TempDir()
	t.Setenv("SUNSTACK_HOME", home)
	t.Setenv("HOME", home)
	t.Setenv("SUNSTACK_TMUX_SOCKET", filepath.Join(home, "no-tmux"))
	t.Setenv("SUNSTACK_CODEX_SCAN", "off")
	t.Setenv("SUNSTACK_AGY_SCAN", "off")
	t.Setenv("SUNSTACK_CLAUDE_AGENTS", filepath.Join(home, "agents.json"))
	t.Setenv("PATH", home+":"+os.Getenv("PATH"))
	status := filepath.Join(home, "status.json")
	if err := os.WriteFile(filepath.Join(home, "tailscale"), []byte("#!/bin/sh\necho x >>'"+home+"/asked'\ncat '"+status+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	up := func(ip string) {
		text := `{"BackendState":"Running","Self":{"TailscaleIPs":["` + ip + `"]}}`
		if ip == "" {
			text = `{"BackendState":"Stopped"}`
		}
		if err := os.WriteFile(status, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var here []string
	real := localIPs
	localIPs = func() []string { return here }
	defer func() { localIPs = real }()

	port := 0
	for i := 0; port == 0 && i < 20; i++ { // free on both addresses
		l, err := net.Listen("tcp", "[::1]:0")
		if err != nil {
			t.Skip("no second loopback address here")
		}
		at := l.Addr().(*net.TCPAddr).Port
		if l4, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(at))); err == nil {
			port = at
			l4.Close()
		}
		l.Close()
	}
	c, err := TurnOn([]string{"ana@example.com"}, port, false, true)
	if err != nil {
		t.Fatal(err)
	}
	s := server{logw: io.Discard}
	defer func() {
		if s.stop != nil {
			s.stop()
		}
	}()
	look := func(what string, open ...string) {
		t.Helper()
		s.look()
		for _, ip := range []string{"127.0.0.1", "::1"} {
			res, err := http.Get("http://" + net.JoinHostPort(ip, strconv.Itoa(c.Port)) + "/")
			if err == nil {
				res.Body.Close()
			}
			if (err == nil) != slices.Contains(open, ip) {
				t.Errorf("%s: %s is open: %v", what, ip, err == nil)
			}
		}
		if st := ReadStatus(); !slices.Equal(st.Listening, open) || (st.Error == "") != (len(open) > 0) {
			t.Errorf("%s: the status says %+v", what, st)
		}
	}
	asked := func() int { b, _ := os.ReadFile(filepath.Join(home, "asked")); return len(b) }

	up("")
	here = []string{"192.0.2.7"}
	look("Tailscale is down")
	n := asked()
	if s.look(); asked() != n {
		t.Error("it asks again at each look")
	}
	up("127.0.0.1")
	here = []string{"192.0.2.7", "127.0.0.1"}
	look("Tailscale is up", "127.0.0.1")
	n = asked()
	here = []string{"192.0.2.8", "127.0.0.1"}
	if look("another network", "127.0.0.1"); asked() != n {
		t.Error("another network's address starts it anew")
	}
	up("::1")
	here = []string{"192.0.2.8", "::1"}
	look("a new address", "::1")
	up("")
	here = []string{"192.0.2.8"}
	look("Tailscale is down again")
	up("192.0.2.9")
	s.tried = s.tried.Add(-retryAfter)
	look("an address that no interface has")
	if err := TurnOff(); err != nil {
		t.Fatal(err)
	}
	if s.look(); s.stop != nil || ReadStatus().PID != 0 {
		t.Error("it is not off")
	}
}
