// webdemo serves the web app with made-up data, behind a stand-in for
// Tailscale Serve that signs everyone in as ana@example.com. It touches no
// tmux, no session and no Sunstack home. The browser tests use it, and it is
// the way to look at the app without setting anything up.
//
//	go run ./scripts/webdemo [-listen 127.0.0.1:7799] [-many] [-counts 3,12,5]
//
// The test hooks change what the app shows: POST /demo/<name>.
package main

import (
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"

	"github.com/Lucklyric/sunstack/internal/web"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:7799", "where to serve the sample")
	many := flag.Bool("many", false, "about 20 windows")
	counts := flag.String("counts", "", "so many sessions that wait, work and are idle")
	flag.Parse()
	home, err := os.MkdirTemp("", "webdemo")
	if err != nil {
		log.Fatal(err)
	}
	os.Setenv("SUNSTACK_HOME", home) // for the read log
	os.Setenv("SUNSTACK_HOST_NAME", "studio")
	d := newSample(*many)
	var from web.Source = d
	if *counts != "" {
		var n [3]int
		if _, err := fmt.Sscanf(*counts, "%d,%d,%d", &n[0], &n[1], &n[2]); err != nil {
			log.Fatal(err)
		}
		c := newCounted(n[0], n[1], n[2])
		d, from = c.sample, c
	}
	app := httptest.NewServer(web.Protect("sample", []string{"ana@example.com"}, web.Handler(from)))
	target, _ := url.Parse(app.URL + "/sample")
	serve := &httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) {
		r.SetURL(target)
		r.Out.Host = r.In.Host
		r.Out.Header.Set("Tailscale-User-Login", "ana@example.com")
	}, ErrorLog: log.New(nowhere{}, "", 0)}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /demo/{name}", func(w http.ResponseWriter, r *http.Request) {
		if name := r.PathValue("name"); name == "cut" {
			app.CloseClientConnections()
		} else {
			d.change(name)
		}
	})
	mux.Handle("/", serve)
	l, err := net.Listen("tcp", *listen)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("the web app with made-up data: http://%s\n", l.Addr())
	log.Fatal(http.Serve(l, mux))
}

type nowhere struct{}

func (nowhere) Write(p []byte) (int, error) { return len(p), nil }
