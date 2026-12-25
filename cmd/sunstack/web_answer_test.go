//go:build !windows

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
	"github.com/Lucklyric/sunstack/internal/web"
)

// askingCLI is a stand-in CLI in a pane of a host that asks what real ones asked.
type askingCLI struct {
	tm        *tmuxFixture
	env       []string // for the host it is on
	sid, pane string
}

// startAsking starts one. Each of shots is a captured question and which call
// of the captured record it is about.
func startAsking(t *testing.T, tool string, shots ...string) *askingCLI {
	t.Helper()
	work := filepath.Join(t.TempDir(), "kite")
	must(t, os.MkdirAll(work, 0o755))
	env := append(isolatedEnv(t), "SUNSTACK_TEST_DRIVE=asks", "SUNSTACK_TEST_TURN_MS=300")
	if len(shots) == 0 && tool != "codex" { // one that is only talked to; Codex's record is where asks puts it
		env = append(env, "SUNSTACK_TEST_DRIVE=1", "SUNSTACK_TEST_TURN_MS=1500")
	}
	if tool == "agy" {
		env = append(env, "SUNSTACK_TEST_AGY=plays", "SUNSTACK_AGY_SCAN=on")
	}
	events := envValue(env, "SUNSTACK_TEST_EVENTS")
	data := filepath.Join("..", "..", "internal", "core", "testdata", "asks")
	calls := strings.Split(readText(t, filepath.Join(data, tool+".jsonl")), "\n")
	for i, shot := range shots {
		var call int
		name, _, _ := strings.Cut(shot, "@")
		_, err := fmt.Sscanf(shot[len(name):], "@%d", &call)
		must(t, err)
		must(t, os.WriteFile(filepath.Join(events, fmt.Sprintf("ask-%s-%d.txt", tool, i+1)), []byte(readText(t, filepath.Join(data, name+".txt"))), 0o600))
		record := calls[2*call-2]
		for _, id := range []string{"toolu_000", "call_000"} { // each call is a new one
			record = strings.Replace(record, id+fmt.Sprint(call), id+fmt.Sprint(call)+"-"+fmt.Sprint(i), 1)
		}
		must(t, os.WriteFile(filepath.Join(events, fmt.Sprintf("ask-%s-%d.jsonl", tool, i+1)), []byte(record), 0o600))
	}
	a := &askingCLI{tm: privateTmux(t, work, env)}
	a.pane = a.tm.worker(t, tool, "")
	eventually(t, "the input box", func() bool {
		return core.ReadyForInput(tool, a.tm.tmux(t, "capture-pane", "-p", "-t", a.pane))
	})
	a.sid = standInSID(launches(t, a.tm.env)[0].PID)
	if tool == "codex" {
		d := newSharedDaemon(t, a.tm, work)
		record := filepath.Join(d.events, "sessions", "2026", "12", "07", "rollout-2026-12-07T11-02-00-"+a.sid+".jsonl")
		eventually(t, "its record", func() bool { _, err := os.Stat(record); return err == nil })
		must(t, d.show([]int{launches(t, a.tm.env)[0].PID}, []string{record}))
	}
	for _, e := range withTTYs(t, a.tm.env) {
		if k, _, _ := strings.Cut(e, "="); !slices.Contains([]string{"SUNSTACK_HOME", "SUNSTACK_TEST_DRIVE", "SUNSTACK_DRIVE_TRACE"}, k) {
			a.env = append(a.env, e)
		}
	}
	a.env = append(a.env, "SUNSTACK_TMUX_SOCKET="+a.tm.socket)
	return a
}

func (a *askingCLI) begin(t *testing.T) {
	t.Helper()
	a.tm.tmux(t, "send-keys", "-t", a.pane, "-l", "go")
	time.Sleep(100 * time.Millisecond)
	a.tm.tmux(t, "send-keys", "-t", a.pane, "Enter")
}

// answers are the choices that the CLI got, in order.
func (a *askingCLI) answers(t *testing.T) (out []string) {
	t.Helper()
	for _, l := range submitted(t, a.tm.env) {
		if n, ok := strings.CutPrefix(l, "answer:"); ok {
			out = append(out, n)
		}
	}
	return out
}

type tap struct {
	Host     string `json:"host"`
	Pane     string `json:"pane"`
	Session  string `json:"session"`
	Question string `json:"question"`
	Kind     string `json:"kind"`
	Choice   int    `json:"choice"`
}

// post is a request of the app's page.
func post(ctx context.Context, address, path string, body any, change func(h http.Header)) (code int, reason, message string) {
	b, _ := json.Marshal(body)
	q, _ := http.NewRequestWithContext(ctx, "POST", address+path, bytes.NewReader(b))
	u, _ := url.Parse(address)
	q.Header.Set("Origin", u.Scheme+"://"+u.Host)
	q.Header.Set("Content-Type", "application/json")
	if change != nil {
		change(q.Header)
	}
	res, err := http.DefaultClient.Do(q)
	if err != nil {
		return 0, "lost", err.Error()
	}
	defer res.Body.Close()
	b, _ = io.ReadAll(res.Body)
	var v struct{ Reason, Message string }
	_ = json.Unmarshal(b, &v)
	return res.StatusCode, v.Reason, v.Message
}

// question waits for a host's question that is not one of old.
func question(t *testing.T, address, host string, old ...string) (q *core.Ask) {
	t.Helper()
	last := ""
	defer func() {
		if q == nil {
			t.Logf("the last answer: %s", last)
		}
	}()
	soon(t, "a question on "+host, func() bool {
		_, last = webGet(t, address+"/api/asks?host="+host)
		var v struct{ Asks []core.PaneAsked }
		_ = json.Unmarshal([]byte(last), &v)
		for _, x := range v.Asks {
			if x.Ask != nil && !slices.Contains(old, x.Ask.ID) {
				q = x.Ask
			}
		}
		return q != nil
	})
	return q
}

// The user answers a session's question with a tap: once, only the question
// that was shown, and only where the pane is. Nothing of its text is logged.
func TestWebAnswer(t *testing.T) {
	t.Parallel()
	here := startAsking(t, "claude", "claude-command-160x50@1", "claude-command-160x50@1", "claude-choice-100x40@5", "claude-edit-160x50@3")
	far := startAsking(t, "claude", "claude-long-160x50@4", "claude-command-160x50@1")
	hub, _, _ := newOrgEnv(t, here.env)
	addr := hub.serve(t)
	laptop := mkOrgHost(t, "laptop")
	laptop.env = append(laptop.env, far.env...)
	laptop.env = append(laptop.env, "SUNSTACK_HOST_NAME=laptop", "SUNSTACK_MACHINE_NAME=laptop")
	laptop.join(t, hub, addr)
	laptop.connector(t)
	address := hub.webOn(t)
	ctx := context.Background()
	here.begin(t)
	far.begin(t)

	one := question(t, address, "hub-host")
	if one.Kind != "command" || one.About != "mkdir demo-out" || len(one.Choices) != 4 || one.Choices[1].Kind != "keeps" {
		t.Fatalf("the question: %+v", one)
	}
	no := tap{"hub-host", here.pane, here.sid, one.ID, "no", 4}
	for name, change := range map[string]func(http.Header){
		"no origin":       func(h http.Header) { h.Del("Origin") },
		"another website": func(h http.Header) { h.Set("Origin", "https://evil.example") },
		"a form":          func(h http.Header) { h.Set("Content-Type", "text/plain") },
	} {
		if code, _, _ := post(ctx, address, "/api/answer", no, change); code != 403 {
			t.Errorf("%s: %d", name, code)
		}
	}
	wrong := no
	wrong.Choice = 2 // it keeps a permission, and was not shown as that
	if _, reason, _ := post(ctx, address, "/api/answer", wrong, nil); reason != "usage" {
		t.Errorf("another kind of choice: %s", reason)
	}
	if got := here.answers(t); len(got) != 0 {
		t.Fatalf("answered by a refused request: %v", got)
	}
	began := time.Now()
	if code, reason, message := post(ctx, address, "/api/answer", no, nil); code != 200 {
		t.Fatalf("no: %s %s", reason, message)
	}
	t.Logf("answered here after %v", time.Since(began).Round(time.Millisecond))
	if _, reason, _ := post(ctx, address, "/api/answer", no, nil); reason != "already_answered" {
		t.Errorf("the same tap again: %s", reason)
	}

	// The same words again are a new question. Two taps at once answer it once.
	two := question(t, address, "hub-host", one.ID)
	if _, reason, _ := post(ctx, address, "/api/answer", no, nil); reason != "already_answered" {
		t.Errorf("a late tap on the first: %s", reason)
	}
	var wg sync.WaitGroup
	done := make(chan string, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			code, reason, _ := post(ctx, address, "/api/answer", tap{"hub-host", here.pane, here.sid, two.ID, "yes", 1}, nil)
			done <- fmt.Sprint(code, reason)
		}()
	}
	wg.Wait()
	if a, b := <-done, <-done; (a == "200") == (b == "200") {
		t.Errorf("two taps: %s, %s", a, b)
	}

	// The connection is lost after the tap: it is given, once.
	three := question(t, address, "hub-host", one.ID, two.ID)
	cad := tap{"hub-host", here.pane, here.sid, three.ID, "pick", 2}
	short, cancel := context.WithTimeout(ctx, 60*time.Millisecond)
	post(short, address, "/api/answer", cad, nil)
	cancel()
	soon(t, "the answer of a lost request", func() bool { return len(here.answers(t)) == 3 })
	if _, reason, _ := post(ctx, address, "/api/answer", cad, nil); reason != "already_answered" {
		t.Errorf("sent again after a lost connection: %s", reason)
	}

	// Answered in the pane meanwhile.
	four := question(t, address, "hub-host", one.ID, two.ID, three.ID)
	if four.Kind != "edit" || four.Added != "second line" {
		t.Errorf("the edit: %+v", four)
	}
	here.tm.tmux(t, "send-keys", "-t", here.pane, "Enter")
	soon(t, "the user's own answer", func() bool { return len(here.answers(t)) == 4 })
	if _, reason, _ := post(ctx, address, "/api/answer", tap{"hub-host", here.pane, here.sid, four.ID, "no", 3}, nil); reason != "already_answered" {
		t.Errorf("answered in the pane: %s", reason)
	}
	if got := strings.Join(here.answers(t), " "); got != "4 1 2 1" {
		t.Errorf("the CLI got %s", got)
	}

	// Another host needs its control.
	long := question(t, address, "laptop")
	if !strings.HasPrefix(long.About, "for f in one two three") {
		t.Errorf("the whole command: %q", long.About)
	}
	yes := tap{"laptop", far.pane, far.sid, long.ID, "yes", 1}
	if _, reason, message := post(ctx, address, "/api/answer", yes, nil); reason != "untrusted" || !strings.Contains(message, "sunstack org trust hub-host --control") {
		t.Errorf("without control: %s %s", reason, message)
	}
	expect(t, laptop.run(t, "org", "trust", "hub-host", "--control"), 0, "control")
	began = time.Now()
	if code, reason, message := post(ctx, address, "/api/answer", yes, nil); code != 200 {
		t.Errorf("with control: %s %s", reason, message)
	}
	t.Logf("answered there after %v", time.Since(began).Round(time.Millisecond))
	if got := strings.Join(far.answers(t), " "); got != "1" {
		t.Errorf("the CLI there got %s", got)
	}
	for name, h := range map[string]*orgHost{"here": hub, "there": laptop} {
		log := readText(t, h.file("log/ops.jsonl"))
		requireContains(t, log, `"by":"web:ana@example.com"`, `"op":"answer"`, `"target":"`+far.sid+`"`, `"reason":"yes"`, `"result":"untrusted"`)
		if strings.Contains(log, "demo-out") || strings.Contains(log, "currency") {
			t.Errorf("text in the log %s: %s", name, log)
		}
	}
	if r := hub.run(t, "review", "--json"); strings.Contains(r.out, `"op": "answer"`) || strings.Contains(r.out, "no_grant") {
		t.Errorf("the user's own answers are findings: %s", r.out)
	}
}

// Codex asks in its own way. The question of the first call is answered.
func TestWebAnswerCodex(t *testing.T) {
	t.Parallel()
	c := startAsking(t, "codex", "codex-create-60x40@2", "codex-long-60x40@4")
	hub, _, _ := newOrgEnv(t, c.env)
	hub.serve(t)
	address := hub.webOn(t)
	c.begin(t)
	one := question(t, address, "hub-host")
	if one.Kind != "edit" || one.About != "notes.md" || one.Added != "# Notes\nfirst line\n" {
		t.Errorf("the edit: %+v", one)
	}
	if code, reason, message := post(context.Background(), address, "/api/answer", tap{"hub-host", c.pane, c.sid, one.ID, "no", 3}, nil); code != 200 {
		t.Errorf("no: %s %s", reason, message)
	}
	two := question(t, address, "hub-host", one.ID)
	if code, reason, message := post(context.Background(), address, "/api/answer", tap{"hub-host", c.pane, c.sid, two.ID, "yes", 1}, nil); code != 200 {
		t.Errorf("yes: %s %s", reason, message)
	}
	if got := strings.Join(c.answers(t), " "); got != "3 1" {
		t.Errorf("the CLI got %s", got)
	}
}

// What happens is told also when no page was open, for both hosts, without
// a word of a conversation. A page is told that there is something new.
func TestWebNews(t *testing.T) {
	t.Parallel()
	l := newWebLab(t)
	p := openPage(t, l.address)
	p.until(t, "the laptop", func(s web.State) bool { return hostIn(s, "laptop").State == "live" })
	time.Sleep(1500 * time.Millisecond) // the feed has seen how things stand
	l.set[billingSID]("waiting")
	l.set[kiteSID]("idle")
	extra := l.here.tmux(t, "new-window", "-d", "-P", "-F", "#{pane_id}", "exec sleep 600")
	var v struct {
		News []web.News
		Seen int64
	}
	has := func(event, host, session string) func() bool {
		return func() bool {
			_, body := webGet(t, l.address+"/api/news")
			v.News = nil
			must(t, json.Unmarshal([]byte(body), &v))
			if strings.Contains(body, "Secret") {
				t.Fatalf("a title in the news: %s", body)
			}
			return slices.ContainsFunc(v.News, func(n web.News) bool { return n.Event == event && n.Host == host && n.Session == session })
		}
	}
	soon(t, "billing waits", has("needs_user", "hub-host", billingSID))
	soon(t, "kite's turn ended", has("turn_ended", "laptop", kiteSID))
	soon(t, "the new pane is known", func() bool {
		_, body := webGet(t, l.address+"/api/state")
		return strings.Contains(body, `"`+extra+`"`)
	})
	l.here.tmux(t, "kill-pane", "-t", extra)
	soon(t, "the pane closed", has("pane_closed", "hub-host", ""))
	s, _ := p.until(t, "the number of the news", func(s web.State) bool { return s.News >= v.News[0].N })
	if code, _, _ := post(context.Background(), l.address, "/api/news/seen", map[string]any{"n": s.News}, nil); code != 200 {
		t.Errorf("seen: %d", code)
	}
	if has("", "", "")(); v.Seen != s.News {
		t.Errorf("seen %d, want %d", v.Seen, s.News)
	}
}
