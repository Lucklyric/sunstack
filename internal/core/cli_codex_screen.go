package core

import (
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// How Codex's screen is read: its input box, and its hook review.

var codexScreen = &cliScreen{
	mark: codexMark,
	line: codexLine,
	area: codexArea,
	box:  codexBox,
	// Its model footer ("<model> · <folder>") comes only after the hook
	// review it may show at start.
	started: codexStarted,
	insert:  vimInsert.MatchString,
	typed:   codexTyped,
	// The startup animation can surround any dim hint with single dots.
	hintNoise: "⠁⠂⠄⠈⠐⠠⡀⢀",
}

// Codex draws a different composer mark at Ultra effort.
func codexMark(line string) string {
	for _, mark := range []string{"›", "»"} {
		if strings.HasPrefix(strings.TrimSpace(line), mark) {
			return mark
		}
	}
	return ""
}

func codexLine(tail []string) (string, bool) {
	for i := len(tail) - 1; i >= 0; i-- {
		if mark := codexMark(tail[i]); mark != "" {
			return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(tail[i]), mark)), true
		}
	}
	return "", false
}

func codexArea(tail []string) []string {
	for i := len(tail) - 1; i >= 0; i-- {
		if codexMark(tail[i]) != "" {
			if menuLine.MatchString(tail[i]) && !codexTyped(tail, i) {
				return tail // a numbered choice: a menu, not the input box
			}
			return tail[i:]
		}
	}
	return tail
}

// codexTyped: under the input line come its wrapped lines and the status line
// with the model and the folder. Under a menu's option come the next one, and
// what Enter and Esc do. A status line of the user's own may name no folder:
// then it cannot be told, and counts as a menu.
func codexTyped(rows []string, at int) bool {
	if codexMark(rows[at]) == "" || strings.HasPrefix(rows[at], " ") {
		return false
	}
	status := false
	for _, l := range rows[at+1:] {
		if !status && optionLine.MatchString(l) || codexMenuKeys.MatchString(l) {
			return false
		}
		status = status || codexFolder.MatchString(l)
	}
	return status
}

// codexFolder is its status line, such as "gpt-6 high · ~/project".
var codexFolder = regexp.MustCompile(`^  \S.* · [~/]`)

// codexMenuKeys is in the last line of each of its menus.
var codexMenuKeys = regexp.MustCompile(`(?i)\b(enter|esc)\b|[↑↓]`)

// codexBox: a box can be framed with rules. One without a frame ends above
// the model footer or a custom status line.
func codexBox(lines []string) (start, end int, ok bool) {
	for i := len(lines) - 1; i >= 0; i-- {
		t := strings.TrimSpace(lines[i])
		if codexMark(t) == "" {
			continue
		}
		// A framed Codex composer ends at its lower border, before
		// the model footer (which can wrap) and the status row.
		if i > 0 {
			top := strings.TrimSpace(lines[i-1])
			if strings.HasPrefix(top, "───") && strings.Trim(top, "─") == "" {
				for j := len(lines) - 1; j > i; j-- {
					if strings.TrimSpace(lines[j]) != top {
						continue
					}
					k := j + 1
					for k < len(lines) && strings.TrimSpace(lines[k]) == "" {
						k++
					}
					if k == len(lines) || codexFooter.MatchString(lines[k]) {
						return i, j, true
					}
				}
			}
		}
		// The first footer-like row below the box: the hint row under
		// the model footer carries " · " too.
		for j := i + 1; j < len(lines); j++ {
			if codexFooter.MatchString(lines[j]) {
				end := j
				for end > i+1 && strings.TrimSpace(lines[end-1]) == "" {
					end--
				}
				return i, end, true
			}
		}
		end := i + 1
		for end < len(lines) && strings.TrimSpace(lines[end]) != "" {
			end++
		}
		return i, end, true
	}
	return 0, 0, false
}

func codexStarted(tail []string) bool {
	box := -1
	for i, l := range tail {
		if codexMark(l) != "" {
			box = i
		}
	}
	for _, l := range tail[box+1:] {
		if codexFooter.MatchString(l) && !strings.Contains(l, "? for shortcuts") {
			return true
		}
	}
	return false
}

var codexFooter = regexp.MustCompile(`^\s*[^\s·›»].* · \S`)

// vimInsert matches the mode word Codex shows on its status line with vim keys.
var vimInsert = regexp.MustCompile(`(^|\s)INSERT(\s|$)`)

// codexHookReview is Codex's screen for hooks that are new or changed.
var codexHookReview = trustScreen{
	tool: "codex", title: "Hooks need review", marker: "›", setting: "codex", flag: "--codex-hooks", mark: "Codex's hook review",
	body:    regexp.MustCompile(`^Hooks need review [1-9][0-9]? hooks? (is|are) new or changed\. Hooks can run outside the sandbox after you trust them\.$`),
	options: []string{"Review hooks", "Trust all and continue", "Continue without trusting (hooks won't run)"}, answer: 1,
	footer:   "enter confirm · esc skip",
	short:    "Codex hook review",
	choice:   func(p Prompts) string { return p.CodexHooks },
	numbered: true,
	narrow: func(screen string) bool {
		return strings.Contains(screen, "3. Continue without trusting (hooks\n") && strings.Contains(screen, "won't run)")
	},
	blocksResume: true,
}

// codexLateScreen: Codex can show its hook review after the watch ends, so
// while the user has not chosen (ask) and Codex is not ready yet, it says
// how that screen is answered.
func codexLateScreen(socket, pane string) string {
	if LoadPrompts().CodexHooks == "ask" && !CLIReady(codexCLI.name, paneScreen(socket, pane)) {
		return "Codex may stop at its hook review in pane " + pane + ": answer it there, or have the user run sunstack prompts --codex-hooks on in a terminal (only the user may), so sunstack answers it from now on; sunstack wait " + pane + " returns once the user has chosen"
	}
	return ""
}

// SweepHookReviews looks at every tmux pane on the default server and the
// caller's for Codex's hook review, whoever started the session and however
// long ago (§46.4), and answers it when the user chose on. It reads the
// screen exactly as the watch at launch does, and returns one line per pane
// it answered or left waiting. Only one sweep runs at a time on a host.
func SweepHookReviews() []string {
	ts := codexHookReview
	var panes []paneInfo
	for _, p := range tmuxPanes() {
		// Codex runs as node or under its own name; every other pane is
		// skipped without reading its screen.
		if c := strings.ToLower(p.cmd); c == "node" || strings.Contains(c, "codex") {
			panes = append(panes, p)
		}
	}
	if len(panes) == 0 {
		return nil
	}
	sort.Slice(panes, func(i, j int) bool { return panes[i].id < panes[j].id })
	unlock, err := LockDir(filepath.Join(Home(), "locks", "prompts-sweep"), "the hook review sweep")
	if err != nil {
		return nil
	}
	defer unlock()
	on := LoadPrompts().CodexHooks == "on"
	var lines []string
	for _, p := range panes {
		screen := paneScreen(p.socket, p.id)
		if !strings.Contains(screen, ts.title) || ReadyForInput(ts.tool, screen) || !paneRunsTool(p.socket, p.id, ts.tool) {
			continue
		}
		where := fmt.Sprintf("pane %s (%s)", p.id, p.where)
		switch _, known := parseMenu(screen, ts); {
		case !known && narrowReview(screen, ts):
			lines = append(lines, where+" needs the user, the screen is too narrow to check")
		case !known:
			lines = append(lines, where+" waits at what looks like "+ts.mark+", but the screen is not the known one; answer it there")
		case !on:
			lines = append(lines, where+" waits at "+ts.mark+": answer it there, or let sunstack answer it: sunstack prompts "+ts.flag+" on")
		default:
			if line, ok := answerHookReview(p.socket, p.id, ts); ok {
				lines = append(lines, where+": "+line)
				continue
			}
			lines = append(lines, where+" waits at "+ts.mark+": the screen changed while answering; answer it there")
		}
	}
	return lines
}
