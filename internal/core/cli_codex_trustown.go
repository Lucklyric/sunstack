package core

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// sunstack prompts trust-own <pane>: at Codex's hook review in one pane,
// trust the hooks that are Sunstack's own and leave every other hook as it
// is. It opens "Review hooks", reads each hook that needs review on Codex's
// own pages, and presses the trust key only on a hook whose source is the
// Sunstack plugin and whose command is Sunstack's hook command, both read
// whole from the screen. Every page is read exactly before each key and
// again after it; a screen that is not the known one ends the run. It never
// presses the key that trusts all hooks, and never a key that turns a hook
// on or off.

// OwnHookCommand is the command of Sunstack's own hooks, as the plugin's
// hooks.json has it, and ownHookSource how Codex names the plugin.
const (
	OwnHookCommand = "command -v sunstack >/dev/null 2>&1 && sunstack hook || true"
	ownHookSource  = "Plugin - sunstack@sunstack"
)

// HookVerdict is one hook that needed review: trusted, or left as it was.
type HookVerdict struct {
	Event   string `json:"event"`
	Index   int    `json:"index"`
	Title   string `json:"title"`
	Source  string `json:"source"`
	Command string `json:"command,omitempty"`
	Result  string `json:"result"` // trusted or left
	Why     string `json:"why,omitempty"`
}

// TrustOwnResult is what trust-own did in one pane.
type TrustOwnResult struct {
	Schema  int           `json:"schema"`
	Pane    string        `json:"pane"`
	Hooks   []HookVerdict `json:"hooks"`
	Trusted int           `json:"trusted"`
	Left    int           `json:"left"`
	// Closed: the review was closed at the end, so the session goes on.
	Closed bool `json:"closed"`
}

var (
	hookReviewRe  = regexp.MustCompile(`^(1 hook needs review before it can run|[1-9][0-9]* hooks need review before they can run)\.$`)
	hookEventRe   = regexp.MustCompile(`^(› |  )([A-Za-z]+) +([0-9]+) +([0-9]+) +(?:([0-9]+) +)?\S.*$`)
	hookTitleRe   = regexp.MustCompile(`^  ([A-Za-z]+) hooks$`)
	hookHandlerRe = regexp.MustCompile(`^(› |  )\[([!x ])\] +([0-9]+)  (.+)$`)
	hookDetailRe  = regexp.MustCompile(`^  (Event|Matcher|Source|Command|Mode|Timeout|Context|Trust|Handler|MCP Server|MCP Tool) {2,}(\S.*)$`)
)

const (
	hookEventsFooter     = "  t trust all · enter review · esc close"
	hookEventsDoneFooter = "  enter details · esc close"
	hookTrustFooter      = "  t trust · esc back"
)

var hookHandlerFooters = []string{hookTrustFooter, "  space/enter toggle · esc back", "  Managed (always on) · esc back"}

// hookBlock is the screen from the last line that satisfies title to the
// last line with text, which must be one of the footers: nothing may follow
// a hook page.
func hookBlock(screen string, title func(string) bool, footers ...string) (lines []string, footer string, ok bool) {
	all := strings.Split(screen, "\n")
	for i := range all {
		all[i] = strings.TrimRight(all[i], " \r")
	}
	end := len(all) - 1
	for end >= 0 && all[end] == "" {
		end--
	}
	if end < 0 {
		return nil, "", false
	}
	for _, f := range footers {
		if all[end] == f {
			footer = f
		}
	}
	if footer == "" {
		return nil, "", false
	}
	for i := end - 1; i >= 0; i-- {
		if title(all[i]) {
			return all[i:end], footer, true
		}
	}
	return nil, "", false
}

type hookEventRow struct {
	name   string
	review int
}

// hookEvents is Codex's page of hook events.
type hookEvents struct {
	rows []hookEventRow
	sel  int
}

func parseHookEvents(screen string) (*hookEvents, bool) {
	lines, footer, ok := hookBlock(screen, func(l string) bool { return l == "  Hooks" }, hookEventsFooter, hookEventsDoneFooter)
	if !ok {
		return nil, false
	}
	review := footer == hookEventsFooter
	want := []string{"Lifecycle hooks from config and enabled plugins."}
	head := "Event Installed Active Description"
	if review {
		want, head = append(want, "⚠ "), "Event Installed Active Review Description"
	}
	p := &hookEvents{sel: -1}
	step, issues := 0, false
	for _, l := range lines[1:] {
		t := strings.TrimSpace(l)
		switch {
		case t == "":
		case step == len(want) && !issues && t == "Issues":
			// Codex lists the hook files it could not load above the table,
			// as free text that may run over several lines.
			issues = true
		case issues && step == len(want) && strings.Join(strings.Fields(t), " ") != head:
		case step < len(want):
			if want[step] == "⚠ " {
				if !strings.HasPrefix(t, "⚠ ") || !hookReviewRe.MatchString(strings.TrimPrefix(t, "⚠ ")) {
					return nil, false
				}
			} else if t != want[step] {
				return nil, false
			}
			step++
		case step == len(want):
			if strings.Join(strings.Fields(t), " ") != head {
				return nil, false
			}
			step++
		case t == "↑" || t == "↓":
		default:
			m := hookEventRe.FindStringSubmatch(l)
			if m == nil || (m[5] != "") != review {
				return nil, false
			}
			n, _ := strconv.Atoi(m[5])
			if m[1] == "› " {
				if p.sel >= 0 {
					return nil, false
				}
				p.sel = len(p.rows)
			}
			p.rows = append(p.rows, hookEventRow{m[2], n})
		}
	}
	if step != len(want)+1 || p.sel < 0 {
		return nil, false
	}
	return p, true
}

type hookHandlerRow struct {
	index int
	mark  string // "!" needs review, "x" on, " " off
	title string
}

// hookHandlers is Codex's page of one event's hooks, with the details of
// the selected one. wrapped: a detail whose value runs over more than one
// line, so it was not read whole.
type hookHandlers struct {
	event   string
	rows    []hookHandlerRow
	sel     int
	detail  map[string]string
	wrapped map[string]bool
	footer  string
}

func parseHookHandlers(screen string) (*hookHandlers, bool) {
	lines, footer, ok := hookBlock(screen, hookTitleRe.MatchString, hookHandlerFooters...)
	if !ok {
		return nil, false
	}
	p := &hookHandlers{event: hookTitleRe.FindStringSubmatch(lines[0])[1], sel: -1, detail: map[string]string{}, wrapped: map[string]bool{}, footer: footer}
	sub, last := false, ""
	for _, l := range lines[1:] {
		t := strings.TrimSpace(l)
		switch {
		case t == "":
		case !sub:
			if !hookReviewRe.MatchString(t) && t != "Turn hooks on or off. Your changes are saved automatically." {
				return nil, false
			}
			sub = true
		case last == "" && (t == "↑" || t == "↓"):
		case last == "" && hookHandlerRe.MatchString(l):
			m := hookHandlerRe.FindStringSubmatch(l)
			n, _ := strconv.Atoi(m[3])
			if m[1] == "› " {
				if p.sel >= 0 {
					return nil, false
				}
				p.sel = len(p.rows)
			}
			p.rows = append(p.rows, hookHandlerRow{n, m[2], m[4]})
		case hookDetailRe.MatchString(l):
			m := hookDetailRe.FindStringSubmatch(l)
			if _, twice := p.detail[m[1]]; twice {
				return nil, false
			}
			last = m[1]
			p.detail[last] = m[2]
		case last != "" && strings.HasPrefix(l, "    "):
			p.wrapped[last] = true // the rest of a value too long for one line
		default:
			return nil, false
		}
	}
	if !sub || p.sel < 0 || p.detail["Event"] != p.event || p.detail["Trust"] == "" {
		return nil, false
	}
	return p, true
}

// TrustOwnHooks runs trust-own in pane, which must show Codex's hook review:
// its first screen, or the page of events behind "Review hooks".
func TrustOwnHooks(socket, pane string) (*TrustOwnResult, error) {
	if !paneRunsTool(socket, pane, "codex") {
		return nil, fail(ExitFail, "not_codex", "pane %s does not run Codex: trust-own is for Codex's hook review", pane)
	}
	unlock, err := LockDirOnce(filepath.Join(Home(), "locks", "drive-"+paneKey(socket, pane)))
	if err != nil {
		return nil, fail(ExitClaim, "busy", "another sunstack command is typing into pane %s", pane)
	}
	defer unlock()
	return trustOwnHooks(socket, pane)
}

// answerHookReview answers Codex's hook review for the user who turned
// --codex-hooks on: the trust-own way, so only Sunstack's own hooks are
// trusted and "Trust all" is never picked. ok is false when the review was
// not gone through to its end.
func answerHookReview(socket, pane string, ts trustScreen) (line string, ok bool) {
	r, err := trustOwnHooks(socket, pane)
	if err != nil || !r.Closed {
		return "", false
	}
	line = fmt.Sprintf("answered %s: %d of Sunstack's own hooks trusted", ts.mark, r.Trusted)
	if r.Left > 0 {
		line += fmt.Sprintf(", %d other left untrusted (they do not run until reviewed there: /hooks)", r.Left)
	}
	return line, true
}

// trustOwnHooks is TrustOwnHooks for a caller that may type into the pane.
func trustOwnHooks(socket, pane string) (*TrustOwnResult, error) {
	var review trustScreen
	for _, ts := range trustScreens {
		if ts.setting == "codex" {
			review = ts
		}
	}
	res := &TrustOwnResult{Schema: 1, Pane: pane, Hooks: []HookVerdict{}}
	changed := func(what string) (*TrustOwnResult, error) {
		return res, fail(ExitFail, "changed", "the screen in pane %s was not the expected one %s; nothing more was pressed. Look at the pane (sunstack attach %s)", pane, what, pane)
	}
	key := func(k string) bool {
		_, err := quickTmux(socket, "send-keys", "-t", pane, k)
		return err == nil
	}
	// until reads the screen until ok holds, for 3 seconds at most.
	until := func(ok func(screen string) bool) bool {
		for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(60 * time.Millisecond) {
			if ok(paneScreen(socket, pane)) {
				return true
			}
			if time.Now().After(deadline) {
				return false
			}
		}
	}
	events := func() *hookEvents { p, _ := parseHookEvents(paneScreen(socket, pane)); return p }
	handlers := func() *hookHandlers { p, _ := parseHookHandlers(paneScreen(socket, pane)); return p }

	// From the first screen: "Review hooks" is its first option.
	if sel, ok := parseMenu(paneScreen(socket, pane), review); ok {
		for ; sel > 0; sel-- {
			want := sel - 1
			if !key("Up") || !until(func(s string) bool { now, ok := parseMenu(s, review); return ok && now == want }) {
				return changed("while moving to Review hooks")
			}
		}
		time.Sleep(150 * time.Millisecond)
		if now, ok := parseMenu(paneScreen(socket, pane), review); !ok || now != 0 || !key("Enter") {
			return changed("before opening Review hooks")
		}
		if !until(func(s string) bool { _, ok := parseHookEvents(s); return ok }) {
			return changed("after opening Review hooks")
		}
	} else if events() == nil {
		return nil, fail(ExitFail, "not_hook_review", "pane %s does not show Codex's hook review (its first screen, or its list of hook events); nothing was pressed", pane)
	}

	seenEvents := map[string]bool{}
	for range 64 {
		ev := events()
		if ev == nil {
			return changed("on the list of hook events")
		}
		cur := ev.rows[ev.sel]
		if seenEvents[cur.name] {
			break
		}
		seenEvents[cur.name] = true
		if cur.review > 0 {
			if !key("Enter") || !until(func(s string) bool { h, ok := parseHookHandlers(s); return ok && h.event == cur.name }) {
				return changed("after opening " + cur.name)
			}
			seenHooks := map[int]bool{}
			for range 128 {
				h := handlers()
				if h == nil || h.event != cur.name {
					return changed("on the hooks of " + cur.name)
				}
				row := h.rows[h.sel]
				if seenHooks[row.index] {
					break
				}
				seenHooks[row.index] = true
				if row.mark == "!" {
					v := HookVerdict{Event: cur.name, Index: row.index, Title: row.title, Source: h.detail["Source"], Command: h.detail["Command"], Result: "left"}
					switch {
					case h.wrapped["Source"] || h.wrapped["Command"]:
						v.Why = "its source or command is longer than one line of the pane, so it was not read whole"
					case v.Source != ownHookSource:
						v.Why = "its source is not the Sunstack plugin"
					case v.Command != OwnHookCommand:
						v.Why = "its command is not Sunstack's hook command"
					case h.footer != hookTrustFooter:
						v.Why = "Codex offers no trust key for it"
					default:
						// The same hook must still be the selected one.
						time.Sleep(150 * time.Millisecond)
						again := handlers()
						if again == nil || again.event != cur.name || again.rows[again.sel] != row || again.detail["Source"] != ownHookSource || again.detail["Command"] != OwnHookCommand || again.footer != hookTrustFooter || !key("t") {
							res.Hooks, res.Left = append(res.Hooks, v), res.Left+1
							return changed("before trusting hook " + strconv.Itoa(row.index) + " of " + cur.name)
						}
						if !until(func(s string) bool {
							now, ok := parseHookHandlers(s)
							return ok && now.event == cur.name && now.rows[now.sel].index == row.index && now.rows[now.sel].mark != "!"
						}) {
							v.Why = "the trust key was pressed, and the page did not show it trusted"
							res.Hooks, res.Left = append(res.Hooks, v), res.Left+1
							return changed("after trusting hook " + strconv.Itoa(row.index) + " of " + cur.name)
						}
						v.Result = "trusted"
					}
					res.Hooks = append(res.Hooks, v)
					if v.Result == "trusted" {
						res.Trusted++
					} else {
						res.Left++
					}
				}
				if len(h.rows) == 1 && !strings.Contains(paneScreen(socket, pane), "↓") {
					break
				}
				if !key("Down") || !until(func(s string) bool {
					now, ok := parseHookHandlers(s)
					return ok && now.event == cur.name && now.rows[now.sel].index != row.index
				}) {
					break // one hook, or the list did not move: nothing more to read
				}
			}
			if h := handlers(); h == nil || h.event != cur.name {
				return changed("before leaving the hooks of " + cur.name)
			}
			if !key("Escape") || !until(func(s string) bool { e, ok := parseHookEvents(s); return ok && e.rows[e.sel].name == cur.name }) {
				return changed("after leaving the hooks of " + cur.name)
			}
		}
		if !key("Down") || !until(func(s string) bool { e, ok := parseHookEvents(s); return ok && e.rows[e.sel].name != cur.name }) {
			break
		}
	}
	// Close the review: the session goes on, and the hooks left untrusted do
	// not run until the user reviews them (/hooks in that session).
	if events() == nil {
		return changed("before closing the review")
	}
	if key("Escape") && until(func(s string) bool { _, ok := parseHookEvents(s); return !ok }) {
		res.Closed = true
	}
	return res, nil
}
