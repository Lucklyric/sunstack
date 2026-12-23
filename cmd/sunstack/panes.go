package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
	"github.com/Lucklyric/sunstack/internal/hub"
	"github.com/Lucklyric/sunstack/internal/setup"
)

// Operations on any pane: sunstack tmux split, close and so on, and sunstack
// run. They act at once, since each can be taken back; only a close with no
// undo asks. The rules are in internal/core/panes.go.

// paneHost takes a host of the org off a target. What is before the colon
// can also be a tmux session (kite:2), so it is a host only when the org has
// one of that name.
func paneHost(target string) (host, rest string) {
	h, addr, ok := hub.SplitAddress(target)
	if !ok {
		return "", target
	}
	if h == core.LocalHostName() {
		return "", addr
	}
	if _, _, known := hub.HostID(h); known {
		return h, addr
	}
	return "", target
}

func paneCaller(grant string) core.PaneCaller {
	who, dir := asker()
	c := core.PaneCaller{Session: who, Dir: dir, Grant: grant, Socket: tmuxSocket(), Pane: tmuxPane()}
	c.Team, _ = core.FindProject("")
	if c.Dir == "" {
		c.Dir, _ = os.Getwd()
	}
	return c
}

// paneDo runs an operation here or on another host.
func paneDo(host string, r core.PaneRequest, grant string) (*core.PaneResult, error) {
	if host != "" {
		return nil, workError("old_version", "no operations on another host yet")
	}
	if r.Dir != "" {
		// From the caller's folder, which the core does not know.
		if abs, err := filepath.Abs(r.Dir); err == nil {
			r.Dir = abs
		}
	}
	return core.PaneAct(r, paneCaller(grant))
}

var paneFlags = map[string][2]string{
	"new-session":    {"dir name grant", "json yes"},
	"new-window":     {"dir name grant", "focus json yes"},
	"split":          {"size dir grant", "right left above below focus json yes"},
	"resize":         {"width height grant", "json yes"},
	"zoom":           {"grant", "on off json yes"},
	"swap":           {"grant", "json yes"},
	"rename-session": {"grant", "json yes"},
	"close":          {"for grant", "now json yes"},
	"hide":           {"grant", "json yes"},
	"undo":           {"grant", "json yes"},
	"hidden":         {"host", "json"},
}

// oneOf is the one switch of names that is set.
func oneOf(a *args, names ...string) (string, error) {
	got := ""
	for _, n := range names {
		if a.has(n) {
			if got != "" {
				return "", workError("usage", "choose one of --"+strings.Join(names, ", --"))
			}
			got = n
		}
	}
	return got, nil
}

func paneCommand(sub string, rest []string, in io.Reader, out, stderr io.Writer) (err error) {
	asJSON := slices.Contains(rest, "--json")
	defer func() { paneRefusal(out, sub, err, asJSON) }()
	a, err := parse(rest, paneFlags[sub][0], paneFlags[sub][1])
	if err != nil {
		return err
	}
	if sub == "hidden" {
		return hiddenCommand(a, out)
	}
	r := core.PaneRequest{Op: sub, Name: a.flags["name"], Dir: a.flags["dir"], Size: a.flags["size"], Width: a.flags["width"], Height: a.flags["height"], Focus: a.has("focus"), Now: a.has("now")}
	n := map[string]int{"swap": 2, "rename-session": 2}[sub]
	if n == 0 {
		n = 1
	}
	if len(a.pos) != n && !(sub == "undo" && len(a.pos) == 0) {
		return workError("usage", "wrong arguments for tmux "+sub)
	}
	host := ""
	if len(a.pos) > 0 {
		host, r.Target = paneHost(a.pos[0])
	}
	switch sub {
	case "swap":
		other := ""
		if other, r.To = paneHost(a.pos[1]); other != host {
			return workError("usage", "both panes are on one host")
		}
	case "rename-session":
		r.Name = a.pos[1]
	case "split":
		if r.Side, err = oneOf(a, "right", "left", "above", "below"); err != nil {
			return err
		}
	case "zoom":
		if r.Zoom, err = oneOf(a, "on", "off"); err != nil {
			return err
		}
	case "close":
		if v := a.flags["for"]; v != "" {
			d, err := time.ParseDuration(v)
			if err != nil || a.has("now") || d < time.Second {
				return workError("usage", "--for takes a time such as 10m or 1h, and does not go with --now")
			}
			r.For = int(d.Round(time.Second) / time.Second)
		}
		if a.has("now") && !a.has("yes") {
			if !setup.IsTerminal(os.Stdin) {
				return workError("confirm", "--now ends the program with no undo: add --yes")
			}
			if !setup.Confirm(in, stderr, "End what runs in "+a.pos[0]+" now, with no undo?", false) {
				return workError("cancelled", "nothing was closed")
			}
		}
	}
	res, err := paneDo(host, r, a.flags["grant"])
	if err != nil {
		return err
	}
	return paneShow(out, res, asJSON)
}

func paneRefusal(out io.Writer, op string, err error, asJSON bool) {
	if err == nil || !asJSON {
		return
	}
	r := core.PaneResult{Schema: 1, Op: op, Host: core.LocalHostName(), Result: "refused", Reason: "error", Message: err.Error()}
	var e *core.Error
	if errors.As(err, &e) {
		r.Reason, r.Message = e.Reason, e.Msg
	}
	_ = json.NewEncoder(out).Encode(r)
}

func paneShow(out io.Writer, r *core.PaneResult, asJSON bool) error {
	if asJSON {
		return json.NewEncoder(out).Encode(r)
	}
	on := ""
	if r.Host != core.LocalHostName() {
		on = " on " + r.Host
	}
	what := map[string]string{"close": "closed", "hide": "hidden", "undo": "back", "split": "new pane", "new-window": "new window, pane", "new-session": "new tmux session, pane", "run": "runs in"}[r.Op]
	if what == "" {
		what = r.Op
	}
	text := "sunstack: " + what + " " + r.Pane + on
	if r.OtherPane != "" {
		text += " and " + r.OtherPane
	}
	if r.Undo == "" && r.Where != "" {
		text += " at " + r.Where
	}
	switch {
	case r.HiddenUntil != "":
		text += ". Its program goes on until " + clockOf(r.HiddenUntil) + "; until then: " + r.Undo
	case r.Undo != "":
		text += ". Its program goes on; to bring it back: " + r.Undo
	}
	if r.Message != "" {
		text += ". " + strings.ToUpper(r.Message[:1]) + r.Message[1:]
	}
	fmt.Fprintln(out, core.VisibleControls(text))
	return nil
}

func clockOf(at string) string {
	if t, err := time.Parse(time.RFC3339, at); err == nil {
		return t.Local().Format("15:04")
	}
	return at
}

// hiddenList is sunstack tmux hidden.
type hiddenList struct {
	Schema int          `json:"schema"`
	Host   string       `json:"host"`
	Panes  []hiddenItem `json:"panes"`
}

type hiddenItem struct {
	Pane     string `json:"pane"`
	Name     string `json:"name,omitempty"`
	From     string `json:"from"`
	Folder   string `json:"folder,omitempty"`
	Program  string `json:"program,omitempty"`
	Kind     string `json:"kind"` // closed or hidden
	By       string `json:"by"`
	FromHost string `json:"from_host,omitempty"`
	At       string `json:"at"`
	Until    string `json:"until,omitempty"`
}

func hiddenOf(ps []*core.TmuxPane, host string) hiddenList {
	l := hiddenList{Schema: 1, Host: host, Panes: []hiddenItem{}}
	for _, p := range ps {
		h := p.Hidden
		l.Panes = append(l.Panes, hiddenItem{p.Pane, p.Name, h.From, p.Folder, p.Program, h.Kind, h.By, h.FromHost, h.At, h.Until})
	}
	return l
}

func hiddenCommand(a *args, out io.Writer) error {
	if err := a.atMost(0, "tmux hidden"); err != nil {
		return err
	}
	socket := tmuxSocket()
	if socket == "" {
		socket, _ = core.DefaultSocket()
	}
	ps, err := core.HiddenPanes(socket)
	if err != nil {
		return err
	}
	l := hiddenOf(ps, core.LocalHostName())
	if a.has("json") {
		return json.NewEncoder(out).Encode(l)
	}
	if len(l.Panes) == 0 {
		fmt.Fprintln(out, "sunstack: no hidden panes")
	}
	for _, h := range l.Panes {
		until := "no limit"
		if h.Until != "" {
			until = "until " + clockOf(h.Until)
		}
		fmt.Fprintln(out, core.VisibleControls(fmt.Sprintf("%-5s %-7s %-12s by %s, was %s  %s  %s", h.Pane, h.Kind, until, h.By, h.From, h.Program, h.Folder)))
	}
	return nil
}

// runOnPane is sunstack run: a command in a new pane.
func runOnPane(rest []string, out, stderr io.Writer) (err error) {
	asJSON, command := false, ""
	opts := rest
	if i := slices.Index(rest, "--"); i >= 0 {
		opts = rest[:i]
		words := rest[i+1:]
		if command = strings.Join(words, " "); len(words) > 1 {
			// As typed: each word stays one. A single one is a line for a shell.
			quoted := make([]string, len(words))
			for j, w := range words {
				quoted[j] = core.ShellQuote(w)
			}
			command = strings.Join(quoted, " ")
		}
	}
	asJSON = slices.Contains(opts, "--json")
	defer func() {
		var e *core.Error
		if !(errors.As(err, &e) && e.Reason == "exit_code") {
			paneRefusal(out, "run", err, asJSON)
		}
	}()
	a, err := parse(opts, "on name dir size lines timeout result grant", "right left above below new-window focus wait close json yes")
	if err != nil {
		return err
	}
	lines := core.RunLines
	if v := a.flags["lines"]; v != "" {
		if lines, err = strconv.Atoi(v); err != nil || lines < 1 || lines > core.PaneLines {
			return workError("usage", fmt.Sprintf("--lines must be 1 to %d", core.PaneLines))
		}
	}
	if a.has("result") {
		if command != "" || len(a.pos) > 0 {
			return workError("usage", "--result reads a pane, and takes no command")
		}
		host, pane := paneHost(a.flags["result"])
		res, err := outcome(host, pane, lines)
		if err != nil {
			return err
		}
		return runEnd(out, res, asJSON)
	}
	if command == "" || len(a.pos) > 0 {
		return workError("usage", "give the command after a lone --")
	}
	r := core.PaneRequest{Op: "run", Name: a.flags["name"], Dir: a.flags["dir"], Size: a.flags["size"], New: a.has("new-window"), Focus: a.has("focus"), Command: command}
	if r.Side, err = oneOf(a, "right", "left", "above", "below"); err != nil {
		return err
	}
	host := ""
	if host, r.Target = paneHost(a.flags["on"]); r.Target == "" {
		if r.Target = tmuxPane(); r.Target == "" {
			return workError("usage", "name the pane to run beside: --on <pane or session>")
		}
	}
	if a.has("close") && !a.has("wait") {
		r.Keep = "failed"
	}
	var limit time.Duration
	if v := a.flags["timeout"]; v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || !a.has("wait") {
			return workError("usage", "--timeout takes seconds, with --wait")
		}
		limit = time.Duration(n) * time.Second
	}
	res, err := paneDo(host, r, a.flags["grant"])
	if err != nil {
		return err
	}
	if !a.has("wait") {
		return paneShow(out, res, asJSON)
	}
	message := res.Message
	ended, err := awaitRun(host, res, limit)
	if err != nil {
		return err
	}
	end, err := outcome(host, res.Pane, lines)
	if err != nil {
		return err
	}
	end.Op, end.OpID, end.Message = "run", res.OpID, message
	if !ended {
		if asJSON {
			_ = json.NewEncoder(out).Encode(end)
		}
		return &core.Error{Code: core.ExitWait, Reason: "exit_code", Msg: "the command in pane " + res.Pane + " still runs: sunstack run --result " + res.Pane}
	}
	if a.has("close") && end.ExitCode != nil && *end.ExitCode == 0 {
		if _, err := paneDo(host, core.PaneRequest{Op: "close", Target: res.Pane, Now: true}, ""); err == nil {
			end.Pane, end.Where = "", ""
		}
	}
	return runEnd(out, end, asJSON)
}

// awaitRun waits for the end of a command that runEnd then shows.
func awaitRun(_ string, r *core.PaneResult, limit time.Duration) (bool, error) {
	return core.PaneEnds(r.Server, r.Pane, limit)
}

func outcome(host, pane string, lines int) (*core.PaneResult, error) {
	return core.PaneOutcome(pane, lines, paneCaller(""))
}

// runEnd shows a command's last lines, and ends with its exit code.
func runEnd(out io.Writer, r *core.PaneResult, asJSON bool) error {
	if asJSON {
		if err := json.NewEncoder(out).Encode(r); err != nil {
			return err
		}
	} else {
		for _, l := range r.Lines {
			fmt.Fprintln(out, core.VisibleControls(l))
		}
	}
	switch {
	case r.Running != nil && *r.Running:
		if !asJSON {
			fmt.Fprintf(out, "sunstack: the command in pane %s still runs\n", r.Pane)
		}
		return nil
	case r.Signal != "":
		return &core.Error{Code: 128, Reason: "exit_code", Msg: "the command was ended by signal " + r.Signal}
	case r.ExitCode != nil && *r.ExitCode != 0:
		return &core.Error{Code: *r.ExitCode, Reason: "exit_code", Msg: fmt.Sprintf("the command ended with exit code %d", *r.ExitCode)}
	}
	return nil
}
