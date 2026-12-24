package main

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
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

// webOn turns the app on for a host with a running connector and returns
// its address as ana sees it.
func (h *orgHost) webOn(t *testing.T) (address, target string) {
	t.Helper()
	r := h.run(t, "web", "on", "--login", "ana@example.com", "--port", freePort(t), "--json")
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
	expect(t, hub.run(t, "web", "on"), 2, "no login")
	expect(t, hub.run(t, "web", "on", "--login", "ana smith"), 2, "no login but a name")
	address, target := hub.webOn(t)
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
	soon(t, "ben gets in", func() bool { code, _ := webGet(t, ben+"/api/me"); return code == 200 })
	requireContains(t, hub.run(t, "web").out, "Last asked through Tailscale Serve: 2")
	expect(t, hub.run(t, "web", "off"), 0, "off")
	soon(t, "it is closed", func() bool { code, _ := webGet(t, address+"/api/me"); return code == 502 })
	if _, now := hub.webOn(t); now == target {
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
