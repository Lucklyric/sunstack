package web

import (
	"bufio"
	"compress/gzip"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
)

// The dashboard's file has the pins of both, and keeps what else is in it. A
// pin goes on with a new session of its name once its own is gone.
func TestPins(t *testing.T) {
	t.Setenv("SUNSTACK_HOME", t.TempDir())
	if err := os.WriteFile(pinsPath(), []byte(`{"panel":false,"pins":{"h2":[{"folder":"/work/shop","role":"","name":"cart","id":"other","pane":"%9","tool":"codex","launcher":""}]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	docs := &core.HostSession{Tool: "claude", SessionID: "s1", Name: "docs", Cwd: "/work/docs", Pane: "%1", Status: "idle"}
	core1 := &core.HostSession{Tool: "claude", SessionID: "s2", Agent: "builder.core", Label: "builder.core_export@studio", TeamRoot: "/work/kite", Cwd: "/work/kite/api", Status: "busy"}
	o := &core.Org{Teams: []*core.OrgTeam{{Root: "/work/kite", Agents: []*core.OrgAgent{{ID: "builder.core", Sessions: []*core.HostSession{core1}}}}}, Free: []*core.FreeGroup{{Sessions: []*core.HostSession{docs}}}}
	places := func() []int {
		all, file, err := readPins()
		if err != nil || string(file["panel"]) != "false" || len(all["h2"]) != 1 {
			t.Fatalf("the rest of the file: %v %v %v", all, file, err)
		}
		ids := sessionIDs(o)
		return []int{pinned(all["h1"], ids, docs), pinned(all["h1"], ids, core1)}
	}
	for _, step := range []struct {
		id   string
		on   bool
		want []int
	}{{"s2", true, []int{0, 1}}, {"s1", true, []int{2, 1}}, {"s1", true, []int{2, 1}}, {"s2", false, []int{1, 0}}, {"s2", true, []int{1, 2}}} {
		if err := setPin("h1", o, step.id, step.on); err != nil {
			t.Fatal(err)
		}
		if got := places(); !slices.Equal(got, step.want) {
			t.Errorf("after %v: %v", step, got)
		}
	}
	all, _, _ := readPins()
	if want := (pin{"/work/kite", "builder.core", "export", "s2", "", "claude", ""}); all["h1"][1] != want {
		t.Errorf("a pin of an agent: %+v", all["h1"][1])
	}
	docs.SessionID = "s3" // a new conversation
	if got := places(); !slices.Equal(got, []int{1, 2}) {
		t.Errorf("a new session of the same name: %v", got)
	}
	docs.Name = "notes"
	if got := places(); got[0] != 0 {
		t.Errorf("a session of another name: %v", got)
	}
	if err := setPin("h1", o, "gone", true); err == nil {
		t.Error("a session that is not there was pinned")
	}
	if err := os.WriteFile(pinsPath(), []byte(`{"pins":`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := setPin("h1", o, "s3", true); err == nil {
		t.Error("a file that cannot be read was written over")
	}
}

// A pinned one is above what works, and one that waits is above both.
func TestPinnedRows(t *testing.T) {
	s := arrange(&State{Hosts: []*Host{{Name: "studio", State: "live", Sessions: []Session{
		{ID: "a", Name: "a", State: "active"}, {ID: "b", Name: "b", State: "idle", Pinned: 2}, {ID: "c", Name: "c", State: "unknown", Pinned: 1},
		{ID: "d", Name: "d", State: "pending", Pinned: 3}, {ID: "e", Name: "e", State: "pending"}, {ID: "f", Name: "f", State: "idle"}}}},
		Waiting: []Waiting{{"studio", "e", "2026-12-01T10:00:00Z"}, {"studio", "d", "2026-12-01T10:05:00Z"}}})
	got := ""
	for _, r := range s.Rows {
		got += r.Name
	}
	if got != "edcbaf" {
		t.Errorf("the order is %s", got)
	}
}

// still is a source with one state that it shows again when it is asked to.
type still struct {
	Here
	again chan string
}

func (s *still) States(stop <-chan struct{}, show func(*State)) {
	for host := "studio"; ; {
		show(&State{Host: host, Hosts: []*Host{{Name: host, State: "live"}}})
		select {
		case <-stop:
			return
		case host = <-s.again:
		}
	}
}

// Packed answers: each event of a stream comes at once, a file comes whole,
// and a refusal can be read.
func TestZipped(t *testing.T) {
	t.Setenv("SUNSTACK_HOME", t.TempDir())
	from := &still{again: make(chan string)}
	s := httptest.NewServer(Handler(from))
	t.Cleanup(s.Close) // after the answers are closed: a stream would hold it
	get := func(path string) (*http.Response, *bufio.Reader) {
		q, _ := http.NewRequest("GET", s.URL+path, nil)
		q.Header.Set("Accept-Encoding", "gzip") // set here, the client does not unpack it
		res, err := http.DefaultClient.Do(q)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { res.Body.Close() })
		if res.Header.Get("Content-Encoding") != "gzip" {
			return res, bufio.NewReader(res.Body)
		}
		z, err := gzip.NewReader(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res, bufio.NewReader(z)
	}
	late := time.AfterFunc(10*time.Second, func() { s.CloseClientConnections() })
	defer late.Stop()
	res, events := get("/api/events")
	line := func(has string) {
		for {
			l, err := events.ReadString('\n')
			if err != nil {
				t.Fatalf("no %s: %v", has, err)
			}
			if strings.Contains(l, has) {
				return
			}
		}
	}
	line(`"host":"studio"`)
	select {
	case from.again <- "kite":
	case <-time.After(5 * time.Second):
		t.Fatal("nobody follows the states")
	}
	line(`"host":"kite"`)
	if res.Header.Get("Content-Encoding") != "gzip" {
		t.Error("the stream is not packed")
	}
	for path, want := range map[string]string{"/": "<!doctype html>", "/app.js": "// The page", "/api/tree?host=%20": `"reason":"usage"`, "/api/none": "404", "/none.js": "404"} {
		_, b := get(path)
		all := new(strings.Builder)
		_, _ = b.WriteTo(all)
		if !strings.Contains(all.String(), want) {
			t.Errorf("%s: %.80q", path, all)
		}
	}
	if res, _ := get("/symbols.woff2"); res.Header.Get("Content-Encoding") != "" {
		t.Error("the font is packed twice")
	}
}

// The page names every module it is made of, so a phone asks for all at once.
func TestModulesAhead(t *testing.T) {
	page, _ := fs.ReadFile(app, "app/index.html")
	files, _ := fs.Glob(app, "app/*.js")
	for _, f := range files {
		if name := strings.TrimPrefix(f, "app/"); name != "app.js" && !strings.Contains(string(page), `<link rel="modulepreload" href="`+name+`">`) {
			t.Errorf("index.html does not name %s", name)
		}
	}
	if n := strings.Count(string(page), "modulepreload"); n != len(files)-1 {
		t.Errorf("index.html names %d modules, and there are %d beside app.js", n, len(files)-1)
	}
}
