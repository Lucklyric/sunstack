package web

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/Lucklyric/sunstack/internal/core"
)

// serve stands in for Tailscale Serve: the same Go proxy, which puts the
// target's path first, keeps the host, and replaces the identity headers by
// what it knows of the caller.
func serve(t *testing.T, target string, who func(h http.Header)) *httptest.Server {
	t.Helper()
	u, err := url.Parse(target)
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewServer(&httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) {
		r.SetURL(u)
		r.Out.Host = r.In.Host
		r.Out.Header.Set("X-Forwarded-Host", r.In.Host)
		for k := range r.Out.Header {
			if strings.HasPrefix(strings.ReplaceAll(k, "_", "-"), "Tailscale-") {
				delete(r.Out.Header, k)
			}
		}
		who(r.Out.Header)
	}})
	t.Cleanup(s.Close)
	return s
}

func login(l string) func(http.Header) { return func(h http.Header) { h.Set(loginHeader, l) } }

func ask(t *testing.T, address, method string, headers ...string) (int, string, http.Header) {
	t.Helper()
	q, err := http.NewRequest(method, address, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < len(headers); i += 2 {
		q.Header.Set(headers[i], headers[i+1])
	}
	res, err := http.DefaultClient.Do(q)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b), res.Header
}

// Who gets in: only a login on the list, only through the user's Serve
// entry, and not for another website. Everyone else gets the reason and no
// name of a host or a session.
func TestAccess(t *testing.T) {
	t.Setenv("SUNSTACK_HOME", t.TempDir())
	t.Setenv("SUNSTACK_HOST_NAME", "kite")
	secret := core.NewToken()
	direct := httptest.NewServer(Protect(secret, []string{"Ana@example.com", "jörg@example.com"}, Handler(Here{})))
	defer direct.Close()
	target := direct.URL + "/" + secret
	ana := serve(t, target, login("ana@example.com"))
	own := strings.TrimPrefix(ana.URL, "http://")
	me := "/api/me"
	for _, c := range []struct {
		what, url, method string
		headers           []string
		code              int
		says              string
	}{
		{"an allowed login", ana.URL + me, "GET", nil, 200, `"login":"ana@example.com"`},
		{"the page", ana.URL + "/", "GET", []string{"Sec-Fetch-Site", "none", "Sec-Fetch-Mode", "navigate", "Sec-Fetch-Dest", "document"}, 200, "<!doctype html>"},
		{"a login in another alphabet", serve(t, target, login("=?utf-8?q?j=C3=B6rg@example.com?=")).URL + me, "GET", nil, 200, "jörg"},
		{"its own page's request", ana.URL + me, "GET", []string{"Sec-Fetch-Site", "same-origin", "Origin", "http://" + own}, 200, "kite"},
		{"a link on another site", ana.URL + "/", "GET", []string{"Sec-Fetch-Site", "cross-site", "Sec-Fetch-Mode", "navigate", "Sec-Fetch-Dest", "document"}, 200, "<!doctype html>"},

		{"a program here with a made-up login", direct.URL + me, "GET", []string{loginHeader, "ana@example.com"}, 404, ""},
		{"with a wrong secret", direct.URL + "/" + core.NewToken() + me, "GET", []string{loginHeader, "ana@example.com"}, 404, ""},
		{"a made-up login through Serve", serve(t, target, login("ben@example.com")).URL + me, "GET", []string{loginHeader, "ana@example.com", "Tailscale_User_Login", "ana@example.com"}, 403, "sunstack web on --also ben@example.com"},
		{"a login with HTML in it", serve(t, target, login("<b>x</b>@example.com")).URL + me, "GET", nil, 403, "&lt;b&gt;x&lt;/b&gt;@example.com"},
		{"a tagged device", serve(t, target, func(http.Header) {}).URL + me, "GET", []string{loginHeader, "ana@example.com"}, 403, "No Tailscale login"},
		{"the internet", serve(t, target, func(h http.Header) { h.Set(funnelHeader, "?1"); login("ana@example.com")(h) }).URL + me, "GET", nil, 403, "No Tailscale login"},
		{"another site's request", ana.URL + me, "GET", []string{"Sec-Fetch-Site", "cross-site", "Sec-Fetch-Mode", "cors", "Sec-Fetch-Dest", "empty"}, 403, "Another website"},
		{"another site, an older browser", ana.URL + me, "GET", []string{"Origin", "https://shop.example"}, 403, "Another website"},
		{"another site's frame", ana.URL + "/", "GET", []string{"Sec-Fetch-Site", "cross-site", "Sec-Fetch-Mode", "navigate", "Sec-Fetch-Dest", "iframe"}, 403, "Another website"},
		{"a machine of the same tailnet", ana.URL + me, "GET", []string{"Sec-Fetch-Site", "same-site", "Sec-Fetch-Mode", "cors"}, 403, "Another website"},
		{"a write", ana.URL + me, "POST", nil, 403, ""},
		{"a file outside the app", ana.URL + "/..%2f..%2fweb.go", "GET", nil, 404, ""},
	} {
		code, body, h := ask(t, c.url, c.method, c.headers...)
		if code != c.code || !strings.Contains(body, c.says) || c.code == 404 && c.says == "" && !strings.Contains(c.what, "outside") && body != "" {
			t.Errorf("%s: %d %q", c.what, code, body)
		}
		if code != 200 && strings.Contains(body, "kite") {
			t.Errorf("%s: the answer names the host: %s", c.what, body)
		}
		if h.Get("X-Frame-Options") != "DENY" || h.Get("Access-Control-Allow-Origin") != "" || !strings.Contains(h.Get("Content-Security-Policy"), "frame-ancestors 'none'") {
			t.Errorf("%s: headers %v", c.what, h)
		}
	}
	// A refused login is in the read log, once in a while and not each time.
	log, _ := os.ReadFile(core.ReadLogPath())
	if n := strings.Count(string(log), `"by":"web:ben@example.com","kind":"web","result":"not_allowed"`); n != 1 || strings.Contains(string(log), secret) {
		t.Errorf("the read log: %s", log)
	}
	ben := serve(t, target, login("ben@example.com"))
	for range 3 {
		ask(t, ben.URL+me, "GET")
	}
	if again, _ := os.ReadFile(core.ReadLogPath()); len(again) != len(log) {
		t.Error("each refusal is a line")
	}
}
