// Package web is the web app that the connector serves: the user's hosts,
// tmux windows and agent sessions in a browser.
//
// It listens on this machine's Tailscale addresses and asks Tailscale who a
// connection comes from. Or it listens on 127.0.0.1 for Tailscale Serve, which
// the user sets up and which says who asks. It never does both.
package web

import (
	"crypto/subtle"
	"html"
	"io"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
)

const (
	loginHeader  = "Tailscale-User-Login"
	funnelHeader = "Tailscale-Funnel-Request"
	// From here to the handler: the app is on for reading only.
	readOnlyHeader = "Sunstack-Read-Only"
)

// access lets a request through to next, or answers it.
//
//   - The path begins with a secret that only the user has, or their Serve
//     entry. A program on this machine, or a website that calls this port
//     from a browser, does not know it.
//   - Who asks comes from the connection (byConnection), or on the listener
//     for Tailscale Serve from the header that Serve sets (byServe). Neither
//     knows a person for a tagged device or the internet.
//   - Every request of the user's browser counts as theirs, also one that
//     another website makes. The browser marks those.
type access struct {
	secret string
	// who names the person who asks, or why it cannot.
	who    func(*http.Request) (login, refused string)
	logins []string
	// tailnet: the browser sees the secret in its address.
	tailnet bool
	// readOnly refuses whatever changes something.
	readOnly bool
	seen     func() // a request came with a login
	next     http.Handler

	mu      sync.Mutex
	refused map[string]time.Time
}

func (a *access) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; font-src 'self'; connect-src 'self'; manifest-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
	first, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if subtle.ConstantTimeCompare([]byte(first), []byte(a.secret)) != 1 {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	login, why := a.who(r)
	if login != "" {
		a.seen()
	}
	switch {
	case why == "whois_failed":
		a.refuse(w, "", why, http.StatusForbidden, refusal{Title: "Tailscale did not say who asks", Text: "Try again in a moment. If it stays like this, look whether Tailscale runs on that machine."})
	case why == "proxy":
		a.refuse(w, "", why, http.StatusForbidden, refusal{Title: "A proxy passed this request on", Text: "Open the address itself. To use Tailscale Serve, run this on that machine, in a terminal:", Command: "sunstack web on --serve"})
	case login == "":
		a.refuse(w, "", "no_login", http.StatusForbidden, refusal{Title: "No Tailscale login came with this request", Text: "Open this address from a device that is signed in to your tailnet as a person. A tagged device and the public internet have no login."})
	case !slices.ContainsFunc(a.logins, func(l string) bool { return strings.EqualFold(l, login) }):
		a.refuse(w, login, "not_allowed", http.StatusForbidden, refusal{Title: login + " is not allowed here", Text: "The owner of this machine can allow it there, in a terminal:", Command: "sunstack web on --also " + login})
	case otherSite(r):
		a.refuse(w, login, "other_site", http.StatusForbidden, refusal{Title: "Another website asked for this", Text: "Open the address yourself."})
	case r.Method == http.MethodPost && (r.Header.Get("Origin") == "" || r.Header.Get("Content-Type") != "application/json"):
		// Only the app itself changes something. No form of a website sends JSON.
		a.refuse(w, login, "not_the_app", http.StatusForbidden, refusal{Title: "Only the app itself can do this", Text: "Open the address in a browser."})
	case r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodPost:
		h.Set("Allow", "GET, HEAD, POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
	case a.tailnet && r.URL.Path == "/"+a.secret:
		// The app's files are below the secret.
		http.Redirect(w, r, "/"+a.secret+"/", http.StatusFound)
	default:
		q := r.Clone(r.Context())
		q.URL.Path, q.URL.RawPath = "/"+rest, ""
		q.Header.Set(loginHeader, login)
		q.Header.Del(readOnlyHeader)
		if a.readOnly {
			q.Header.Set(readOnlyHeader, "yes")
			if r.Method == http.MethodPost && rest != "api/news/seen" {
				failed(w, &core.Error{Reason: "read_only", Msg: "the app is on for reading only: sunstack web on, in a terminal on that machine, allows more"})
				return
			}
		}
		a.next.ServeHTTP(w, q)
	}
}

// byServe is the login that Serve gave. Serve takes out one that came with
// the request.
func byServe(r *http.Request) (login, refused string) {
	if len(r.Header.Values(funnelHeader)) > 0 || len(r.Header.Values(loginHeader)) != 1 {
		return "", "no_login"
	}
	v, err := new(mime.WordDecoder).DecodeHeader(r.Header.Get(loginHeader))
	if v = strings.TrimSpace(core.VisibleControls(v)); err != nil || v == "" {
		return "", "no_login"
	}
	return v, ""
}

// otherSite says that a page of another website made the request. A link or
// a bookmark that opens the app itself is fine.
func otherSite(r *http.Request) bool {
	if o := r.Header.Get("Origin"); o != "" {
		u, err := url.Parse(o)
		if err != nil || u.Host == "" || u.Host != r.Host {
			return true
		}
	}
	switch r.Header.Get("Sec-Fetch-Site") {
	case "", "none", "same-origin":
		return false
	}
	return r.Header.Get("Sec-Fetch-Mode") != "navigate" || r.Header.Get("Sec-Fetch-Dest") != "document"
}

type refusal struct{ Title, Text, Command string }

// page is the answer of a refusal. It is not a template: that would add 2 MB
// to the binary for one page.
func (p refusal) page() string {
	command := ""
	if p.Command != "" {
		command = "\n<pre>" + html.EscapeString(p.Command) + "</pre>"
	}
	return `<!doctype html>
<html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Sunstack</title>
<h1>` + html.EscapeString(p.Title) + "</h1>\n<p>" + html.EscapeString(p.Text) + "</p>" + command + "\n</html>\n"
}

// refuse answers with the reason, and with nothing about hosts or sessions.
func (a *access) refuse(w http.ResponseWriter, login, reason string, code int, p refusal) {
	a.mu.Lock()
	k := reason + " " + login
	if a.refused == nil || len(a.refused) > 1000 {
		a.refused = map[string]time.Time{}
	}
	first := time.Since(a.refused[k]) > time.Hour
	if first {
		a.refused[k] = time.Now()
	}
	a.mu.Unlock()
	if first {
		record(login, "web", "", reason)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	_, _ = io.WriteString(w, p.page())
}

// record writes one read of a browser to the read log.
func record(login, kind, target, result string) {
	core.RecordRead(core.ReadEntry{From: core.LocalHostName(), By: "web:" + login, Kind: kind, Session: target, Result: result})
}
