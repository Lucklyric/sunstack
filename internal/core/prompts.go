package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Trust screens (§37): after the user's one-time consent, a session Sunstack
// starts gets past Codex's hook review and Claude Code's folder trust check.

// Prompts is the user's choice per screen: ask (the default), on or off.
type Prompts struct {
	CodexHooks    string `json:"codex_hooks"`
	ClaudeFolders string `json:"claude_folders"`
	// ClaudePicks, CodexPicks: whether a pick in that CLI's question tool may
	// give a grant (grantpick.go). Anything but on is off.
	ClaudePicks string `json:"claude_picks,omitempty"`
	CodexPicks  string `json:"codex_picks,omitempty"`
}

func promptsPath() string { return filepath.Join(Home(), "prompts.json") }

// LoadPrompts reads the choices; anything unset or unknown is ask.
func LoadPrompts() Prompts {
	var p Prompts
	if b, err := os.ReadFile(promptsPath()); err == nil {
		_ = json.Unmarshal(b, &p)
	}
	norm := func(v string) string {
		if v == "on" || v == "off" {
			return v
		}
		return "ask"
	}
	for _, v := range []*string{&p.ClaudePicks, &p.CodexPicks} {
		if *v != "on" {
			*v = "off"
		}
	}
	return Prompts{norm(p.CodexHooks), norm(p.ClaudeFolders), p.ClaudePicks, p.CodexPicks}
}

// SavePrompts records the user's choices.
func SavePrompts(p Prompts) error {
	if err := os.MkdirAll(Home(), 0o700); err != nil {
		return fail(ExitFail, "fs", "%v", err)
	}
	b, _ := json.MarshalIndent(p, "", "  ")
	if err := writeAtomic(promptsPath(), append(b, '\n')); err != nil {
		return fail(ExitFail, "fs", "%v", err)
	}
	return nil
}

// trustScreen is one screen the watch knows: its title line, its options in
// order, which of them is the answer, and the selection marker.
type trustScreen struct {
	tool, mark, title, marker, setting, flag, footer string
	short                                            string                    // the mark without "'s"
	body                                             *regexp.Regexp            // the text from the title to the options, lines joined by one space
	bodyIs                                           func(lines []string) bool // instead of body, where a line of that text varies
	options                                          []string
	answer                                           int

	choice    func(Prompts) string     // the user's setting for it
	numbered  bool                     // its options have numbers
	titleMore bool                     // more text follows the title on its line
	inTeam    bool                     // answered only in a team's folder
	narrow    func(screen string) bool // the known screen, too narrow to check
	// reply answers it, instead of the selection of the answer.
	reply func(socket, pane string, ts trustScreen) (line string, ok bool)
	// blocksResume: a session that is resumed starts only behind it.
	blocksResume bool
	below        *regexp.Regexp // one line that can follow the footer: the CLI's status line
}

// trustScreens are the ones of every module (cli.go).
var trustScreens []trustScreen

// trustWatch is how long the watch looks for a trust screen after launch.
var trustWatch = 15 * time.Second

// parseMenu reads a trust screen exactly: never with the CLI's input box
// showing, the title as its own line, then every option in order as a full
// line (numbered for Codex), and exactly one line on the whole screen
// carrying the selection marker, on an option. It returns the selected
// option.
func parseMenu(screen string, ts trustScreen) (int, bool) {
	if ReadyForInput(ts.tool, screen) {
		return 0, false
	}
	lines := strings.Split(screen, "\n")
	start := -1
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if t == ts.title || ts.titleMore && strings.HasPrefix(t, ts.title) {
			start = i
			break
		}
	}
	if start < 0 {
		return 0, false
	}
	marked := 0
	for _, l := range lines {
		if strings.HasPrefix(strings.TrimSpace(l), ts.marker) {
			marked++
		}
	}
	if marked != 1 {
		return 0, false
	}
	// The text from the title to the first option is the known text, however
	// the screen wraps it; then the options are one block: every non-blank
	// line is the next known option in full; then the CLI's own footer.
	first := func(t string) bool {
		t = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(t), ts.marker))
		if ts.numbered {
			return t == "1. "+ts.options[0]
		}
		return t == ts.options[0]
	}
	opt := -1
	var body []string
	for i := start; i < len(lines); i++ {
		if first(lines[i]) {
			opt = i
			break
		}
		if t := strings.TrimSpace(lines[i]); t != "" {
			body = append(body, strings.Join(strings.Fields(t), " "))
		}
	}
	if opt < 0 || ts.bodyIs != nil && !ts.bodyIs(body) || ts.bodyIs == nil && !ts.body.MatchString(strings.Join(body, " ")) {
		return 0, false
	}
	next, sel, footer, below := 0, -1, false, false
	for _, l := range lines[opt:] {
		t := strings.TrimSpace(l)
		if footer {
			if t != "" && (ts.below == nil || below || !ts.below.MatchString(t)) {
				return 0, false // nothing may follow the footer
			}
			below = below || t != ""
			continue
		}
		if next == len(ts.options) {
			if t == "" {
				continue
			}
			if strings.Join(strings.Fields(t), " ") != ts.footer {
				return 0, false
			}
			footer = true
			continue
		}
		on := strings.HasPrefix(t, ts.marker)
		t = strings.TrimSpace(strings.TrimPrefix(t, ts.marker))
		want := ts.options[next]
		if ts.numbered {
			want = string(rune('1'+next)) + ". " + want
		}
		if t != want {
			return 0, false // the block is broken, or an option changed
		}
		if on {
			sel = next
		}
		next++
	}
	if next != len(ts.options) || sel < 0 || !footer {
		return 0, false
	}
	return sel, true
}

// AnswerTrust watches a newly started pane for a trust screen and answers it
// when the user turned that choice on, only inside a team for Claude's
// folder check. It does nothing when the CLI is not running, and stops when
// the CLI exits, tmux cannot be read, or the CLI shows its input box. It
// returns a line for the user, or "" when no screen showed.
func AnswerTrust(socket, pane, tool string, inTeam, running bool) string {
	if !running {
		return ""
	}
	choice := LoadPrompts()
	begin := time.Now()
	deadline := begin.Add(trustWatch)
	looks := "" // a trust title seen on a screen that did not match yet
	for time.Now().Before(deadline) {
		screen := paneScreen(socket, pane)
		if screen == "" || !paneRunsTool(socket, pane, tool) {
			return "" // gone, or tmux cannot say: nothing to answer
		}
		if CLIReady(tool, screen) {
			return ""
		}
		for _, ts := range trustScreens {
			if ts.tool != tool || !strings.Contains(screen, ts.title) {
				continue
			}
			if _, ok := parseMenu(screen, ts); !ok {
				if narrowReview(screen, ts) {
					return ts.short + " needs the user, the screen is too narrow to check"
				}
				// It may still be drawing: read again until the watch ends.
				looks = "waiting at what looks like " + ts.mark + " in pane " + pane + ", but the screen is not the known one; answer it there"
				continue
			}
			setting := ts.choice(choice)
			if setting != "on" || ts.inTeam && !inTeam {
				why := "answer it there"
				if setting == "ask" {
					why += ", or have the user run sunstack prompts " + ts.flag + " on in a terminal (only the user may), so sunstack answers it from now on"
				}
				if ts.inTeam && !inTeam {
					why = "answer it there; sunstack answers it only in a team folder"
				}
				return "waiting at " + ts.mark + " in pane " + pane + ": " + why
			}
			if ts.reply != nil {
				if line, ok := ts.reply(socket, pane, ts); ok {
					return line + " (sunstack prompts)"
				}
			} else if selectAnswer(socket, pane, ts) {
				return selectionStatus(ts) + " (sunstack prompts)"
			}
			return "waiting at " + ts.mark + " in pane " + pane + ": the screen changed while answering; answer it there"
		}
		if looks == "" && time.Since(begin) > trustAppear {
			return "" // no trust screen showed at startup
		}
		time.Sleep(300 * time.Millisecond)
	}
	return looks
}

// StartPrompt is AnswerTrust for a session just started by spawn, free
// spawn or reopen. For a CLI that can show such a screen after the watch
// ends, it says how that one is answered.
func StartPrompt(socket, pane, tool string, inTeam, running bool) string {
	got := AnswerTrust(socket, pane, tool, inTeam, running)
	if f := cliOf(tool).lateScreen; got == "" && running && f != nil {
		got = f(socket, pane)
		if got != "" {
			return got
		}
	}
	if strings.HasPrefix(got, "waiting at") {
		got += "; sunstack wait " + pane + " returns once the user has chosen"
	}
	return got
}

// trustAppear is how long the watch waits for a trust screen to show at all.
var trustAppear = 6 * time.Second

// A wrapped option is only a diagnostic. Never unwrap it for selection.
func narrowReview(screen string, ts trustScreen) bool {
	return ts.narrow != nil && ts.narrow(screen)
}

func selectionStatus(ts trustScreen) string {
	return "answered " + ts.mark + ": " + ts.options[ts.answer]
}

// selectAnswer moves down one line at a time, reading the whole menu again
// after each key, and presses Enter only when a fresh read shows the exact
// menu with the answer, and only it, selected.
func selectAnswer(socket, pane string, ts trustScreen) bool {
	for i := 0; i <= len(ts.options); i++ {
		sel, ok := parseMenu(paneScreen(socket, pane), ts)
		if !ok || sel > ts.answer {
			return false
		}
		if sel == ts.answer {
			time.Sleep(150 * time.Millisecond)
			if again, ok := parseMenu(paneScreen(socket, pane), ts); !ok || again != ts.answer {
				return false
			}
			// Bounded: a stuck tmux must not hold the sweep's lock (§46.4).
			_, err := quickTmux(socket, "send-keys", "-t", pane, "Enter")
			return err == nil
		}
		if _, err := quickTmux(socket, "send-keys", "-t", pane, "Down"); err != nil {
			return false
		}
		time.Sleep(200 * time.Millisecond)
	}
	return false
}
