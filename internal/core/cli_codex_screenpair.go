package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

// The pane of a Codex session as a fact of its own. Several Codex windows in
// one folder share a writer, so no process evidence ties a window to its
// thread. The window's own screen can: it shows the prompts the user typed,
// and each candidate thread records them. This file compares the two
// mechanically, on every scan, and stores nothing. It reads the pane and
// never types into it. What it cannot decide it reports as facts, and an
// agent or the user may then state a pairing (sunstack pair), which is shown
// as stated and holds only while nothing contradicts it.

// screenPromptMin is the shortest prompt that counts as evidence: a shorter
// one ("yes", "continue") is likely to be in more than one thread.
const screenPromptMin = 20

// screenPrompts is how many of a thread's last prompts are compared.
const screenPrompts = 30

// ThreadCandidate is one thread a pane's window may show, with what the
// comparison found. No score: Matched counts the pane's visible prompts
// that this thread records word for word.
type ThreadCandidate struct {
	ID         string `json:"id"`
	Record     string `json:"record"`
	LastActive string `json:"last_active"`
	Matched    int    `json:"matched"`
}

// codexPromptBlocks returns the prompts a Codex pane shows above its input
// box, as Codex draws them: a row that starts with the prompt mark, then the
// rows the prompt wraps onto, indented by two spaces, up to a blank row.
func codexPromptBlocks(screen string) [][]string {
	lines := strings.Split(strings.ReplaceAll(screen, "\r", ""), "\n")
	end, _, ok := composerRows("codex", lines)
	if !ok {
		end = len(lines)
	}
	var blocks [][]string
	for i := 0; i < end; i++ {
		row := strings.TrimRight(lines[i], " ")
		mark := codexMark(row)
		if mark == "" || !strings.HasPrefix(row, mark+" ") {
			continue
		}
		block := []string{strings.TrimPrefix(row, mark+" ")}
		for i+1 < end {
			next := strings.TrimRight(lines[i+1], " ")
			if !strings.HasPrefix(next, "  ") || strings.TrimSpace(next) == "" {
				break
			}
			block = append(block, next[2:])
			i++
		}
		// The highlighted row of a menu carries the same mark: a numbered
		// option, or rows followed by the menu's key hints. It is no prompt.
		hint := ""
		for j := i + 1; j < end && hint == ""; j++ {
			hint = strings.ToLower(strings.TrimSpace(lines[j]))
		}
		if menuLine.MatchString(row) || strings.Contains(hint, "enter select") || strings.Contains(hint, "enter to ") || strings.Contains(hint, "esc ") && strings.Contains(hint, " · ") {
			continue
		}
		blocks = append(blocks, block)
	}
	return blocks
}

// blockIs reports whether the rows of a prompt block are exactly prompt, as
// drive's read-back compares a typed line: a wrap may hide one separating
// space, and spaces inside a row are never collapsed.
func blockIs(block []string, prompt string) bool {
	line := strings.TrimSpace(prompt)
	if line == "" || strings.ContainsAny(line, "\r\n") {
		return false
	}
	for i, row := range block {
		rest, ok := strings.CutPrefix(line, row)
		if !ok || row == "" {
			return false
		}
		line = rest
		if i+1 < len(block) && !strings.HasSuffix(row, " ") {
			line = strings.TrimPrefix(line, " ")
		}
	}
	return line == ""
}

// threadPrompts is the last prompts a Codex thread records, long enough to
// count as evidence.
func threadPrompts(path string) []string {
	var out []string
	for _, t := range codexTurns(tail(path, chatTail)) {
		if t.Role == "user" && utf8.RuneCountInString(strings.TrimSpace(t.Text)) >= screenPromptMin {
			out = append(out, t.Text)
		}
	}
	if len(out) > screenPrompts {
		out = out[len(out)-screenPrompts:]
	}
	return out
}

// A stated pairing: who said that the pane's window shows the thread, bound
// to the CLI process it was said for.
type statedPair struct {
	PID  int    `json:"pid"`
	Path string `json:"path"`
	By   string `json:"by"`
	At   string `json:"at"`
}

func statedPath(socket, pane string) string {
	return filepath.Join(driveDir(), "pair-"+paneKey(socket, pane)+".json")
}

// statedThread is the thread stated for the pane, while the CLI process it
// was stated for still runs there. One stated for another process is dropped.
func statedThread(socket, pane string, pid int) string {
	b, err := os.ReadFile(statedPath(socket, pane))
	if err != nil {
		return ""
	}
	var s statedPair
	if json.Unmarshal(b, &s) != nil || s.PID != pid || pid == 0 {
		os.Remove(statedPath(socket, pane))
		return ""
	}
	return s.Path
}

// matchScreens pairs the windows that process evidence leaves ambiguous. A
// window is paired with a thread when its pane shows prompts of that thread
// and of no other candidate, and no other ambiguous window's pane shows a
// prompt of that thread. A stated pairing counts when the thread is a
// candidate and the screens do not contradict it. Every other ambiguous
// window stays ambiguous and keeps the facts of the comparison.
func (pool *codexPool) matchScreens(panes map[string]paneInfo) {
	type loose struct {
		w       *codexWindow
		pane    paneInfo
		inPane  bool
		cands   []string
		found   map[string]int
		matched []string // candidates the pane shows a prompt of
		visible int
	}
	var all []*loose
	for i := range pool.windows {
		w := &pool.windows[i]
		if _, ambiguous := pool.pair(*w); !ambiguous || w.unreadable || w.cwd == "" {
			continue
		}
		l := &loose{w: w, found: map[string]int{}}
		l.pane, l.inPane = panes[w.tty]
		l.cands, _ = sharedThreads(pool.shared, w.cwd, time.Time{}, pool.homes...)
		var blocks [][]string
		if l.inPane {
			for _, b := range codexPromptBlocks(paneScreen(l.pane.socket, l.pane.id)) {
				if utf8.RuneCountInString(strings.Join(b, " ")) >= screenPromptMin {
					blocks = append(blocks, b)
				}
			}
		}
		l.visible = len(blocks)
		for _, c := range l.cands {
			prompts := threadPrompts(c)
			for _, b := range blocks {
				for _, p := range prompts {
					if blockIs(b, p) {
						l.found[c]++
						break
					}
				}
			}
			if l.found[c] > 0 {
				l.matched = append(l.matched, c)
			}
		}
		all = append(all, l)
	}
	shownElsewhere := func(l *loose, c string) bool {
		for _, o := range all {
			if o != l && o.found[c] > 0 {
				return true
			}
		}
		return false
	}
	paired := map[*loose]string{}
	proof := map[*loose]string{}
	for _, l := range all {
		if !l.w.conflict && len(l.matched) == 1 && !shownElsewhere(l, l.matched[0]) {
			paired[l], proof[l] = l.matched[0], "screen"
		}
	}
	stated := map[*loose]string{}
	for _, l := range all {
		if !l.inPane || l.w.conflict {
			continue
		}
		path := statedThread(l.pane.socket, l.pane.id, l.w.pid)
		if path == "" {
			continue
		}
		candidate := false
		for _, c := range l.cands {
			candidate = candidate || c == path
		}
		// The screens contradict it: this pane shows another thread's
		// prompts and none of this one's, or another pane shows this one's.
		if !candidate || l.found[path] == 0 && len(l.matched) > 0 || shownElsewhere(l, path) || paired[l] != "" && paired[l] != path {
			os.Remove(statedPath(l.pane.socket, l.pane.id))
			continue
		}
		stated[l] = path
	}
	for l, path := range stated {
		taken := false
		for o, other := range stated {
			taken = taken || o != l && other == path
		}
		for o, other := range paired {
			taken = taken || o != l && other == path
		}
		if !taken && paired[l] == "" {
			paired[l], proof[l] = path, "stated"
		}
	}
	for _, l := range all {
		if path := paired[l]; path != "" {
			l.w.rollout, l.w.proof = path, proof[l]
			continue
		}
		// Still ambiguous, whatever the pairs of the other windows leave.
		l.w.conflict = true
		l.w.visible = l.visible
		switch {
		case !l.inPane:
			l.w.compare = "no_pane"
		case l.visible == 0:
			l.w.compare = "no_visible_prompt"
		case len(l.matched) == 0:
			l.w.compare = "no_match"
		case len(l.matched) > 1:
			l.w.compare = "several_match"
		default:
			l.w.compare = "shared_match"
		}
		for _, c := range l.cands {
			held := false // by a window paired in this scan
			for _, p := range paired {
				held = held || p == c
			}
			if held {
				continue
			}
			l.w.cands = append(l.w.cands, ThreadCandidate{ID: transcriptID("codex", c), Record: c, LastActive: modTime(c), Matched: l.found[c]})
		}
	}
	// A paired thread is no candidate of another window.
	free := pool.shared[:0]
	for _, path := range pool.shared {
		taken := false
		for _, p := range paired {
			taken = taken || p == path
		}
		if !taken {
			free = append(free, path)
		}
	}
	pool.shared = free
}

// PairResult is the answer of sunstack pair.
type PairResult struct {
	Schema    int    `json:"schema"`
	Pane      string `json:"pane"`
	SessionID string `json:"session_id,omitempty"`
	Proof     string `json:"proof,omitempty"` // stated: said by By, not verified
	By        string `json:"by,omitempty"`
	Cleared   bool   `json:"cleared,omitempty"`
}

// StatePairing records that the Codex window in pane shows thread ref, as
// said by the caller (by). It checks what can be checked: the pane runs
// Codex, no pane is proven to hold the thread, and the thread is one of the
// pane's candidates (a thread of its folder that no other pane holds). The pairing is shown as stated, and each scan drops it when the
// pane's CLI has exited or the screens contradict it.
func StatePairing(socket, pane, ref, by string) (*PairResult, error) {
	if socket == "" {
		socket, _ = DefaultSocket()
	}
	pid, _, ok := paneToolProc(socket, pane, "codex")
	if !ok {
		return nil, fail(ExitFail, "no_cli", "pane %s runs no Codex on this tmux server; only a Codex pane is paired with a thread", pane)
	}
	fits := func(id string) bool { return id == ref || len(ref) >= 8 && strings.HasPrefix(id, ref) }
	dirs := claudeConfigDirs(false, &processTable{})
	live, notes, issues := scanWithIssues(dirs, nil)
	path, id := "", ""
	ambiguous := false
	for _, l := range live {
		// A pane whose pairing is only stated may be stated again.
		ambiguous = ambiguous || l.Tool == "codex" && l.Pane == pane && l.PaneProof == "stated"
		if l.Tool != "codex" || !fits(l.SessionID) || l.Pane == "" {
			continue
		}
		if l.Pane != pane || l.PaneProof != "stated" {
			return nil, fail(ExitClaim, "held", "thread %s is already held by pane %s", l.SessionID, l.Pane)
		}
		path, id = l.Transcript, l.SessionID // stated for this pane before: said again
	}
	for _, issue := range issues {
		if issue.Pane != pane {
			continue
		}
		ambiguous = true
		var fit []*Session
		for _, c := range issue.Candidates {
			if fits(c.ID) {
				path, id = c.Record, c.ID
				fit = append(fit, &Session{ID: c.ID, Tool: "codex", Host: localHostName(), Folder: issue.Folder, State: "unknown", Reason: "ambiguous_thread", LastActive: c.LastActive})
			}
		}
		if len(fit) > 1 {
			e := fail(ExitFail, "ambiguous", "%d candidate threads of pane %s fit %s; use a full thread ID", len(fit), pane, ref)
			e.Candidates = fit
			return nil, e
		}
	}
	if path == "" {
		_, cwd, _ := openFiles(pid)
		for _, s := range joinSessions(live, notes, dirs) {
			if s.Tool == "codex" && fits(s.ID) && (s.Folder == "" || cwd == "" || realPath(cwd) != realPath(s.Folder)) {
				return nil, fail(ExitClaim, "other_folder", "thread %s is of another folder than the one pane %s works in", s.ID, pane)
			}
		}
		if !ambiguous {
			return nil, fail(ExitClaim, "proven", "the thread of pane %s is already proven; only a pane that sunstack tmux tree lists as unlisted is paired", pane)
		}
		return nil, fail(ExitFail, "not_found", "thread %s is none of the candidates of pane %s (sunstack tmux tree --json lists them under unlisted)", ref, pane)
	}
	s := &Session{ID: id, path: path}
	if os.MkdirAll(driveDir(), 0o700) != nil {
		return nil, fail(ExitFail, "fs", "cannot save the pairing")
	}
	b, _ := json.Marshal(statedPair{PID: pid, Path: s.path, By: by, At: now()})
	if err := os.WriteFile(statedPath(socket, pane), b, 0o600); err != nil {
		return nil, fail(ExitFail, "fs", "cannot save the pairing: %v", err)
	}
	return &PairResult{Schema: 1, Pane: pane, SessionID: s.ID, Proof: "stated", By: by}, nil
}

// ClearPairing removes the pairing stated for pane.
func ClearPairing(socket, pane string) (*PairResult, error) {
	if socket == "" {
		socket, _ = DefaultSocket()
	}
	if err := os.Remove(statedPath(socket, pane)); err != nil {
		return nil, fail(ExitFail, "not_found", "no pairing is stated for pane %s", pane)
	}
	return &PairResult{Schema: 1, Pane: pane, Cleared: true}, nil
}
