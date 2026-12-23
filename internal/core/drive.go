package core

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Driving a session (§47): hand a Claude Code or Codex session in a tmux
// pane a prompt, wait for the turn to end and read the reply. The turn's end
// and the reply come from the session's transcript, never from the screen;
// the screen only says whether the input box is ready and took the prompt.

// DriveOptions are the inputs of sunstack drive.
type DriveOptions struct {
	Driver *SessionLink // local caller, only for work accepted by the target
	Target string       // a free or plain session: label, session ID or pane
	Text   string       // the prompt; empty with Wait, Reply or Cancel
	NoWait bool         // return once the prompt is accepted
	Wait   bool         // send nothing: wait for the running turn
	Reply  bool         // send nothing: the last finished turn's reply
	Cancel bool         // interrupt the running turn
	Resume bool         // go on from a prompt a block held: wait for the answer, then send or follow it
	// Command: Text is one built-in slash command line. It is typed as it
	// is, and no reply is waited for (command.go).
	Command bool
	// Asker: the calling CLI session, when the caller is one and not the
	// user in a terminal. It needs a grant (Grant names it) to drive a
	// session outside its own team and folder that it did not start.
	// AskerDir is the folder it runs in.
	Asker, AskerDir, Grant string
	// AllowAgent lets sunstack wait look at an agent session; drive never types into one.
	AllowAgent bool
	// Timeout bounds the wait for the turn's end; 0 is driveTimeout.
	Timeout time.Duration
	// The caller's pane.
	Pane, Socket string
}

// DriveResult is what a drive did. Status is sent (accepted, not waited
// for), done, idle (nothing ran) or cancelled.
type DriveResult struct {
	Pane, Tool, Status, Reply string
	Note                      string // a trust screen sunstack answered on the way
	Command                   bool   // a slash command line was sent
	// Turn, for a command: started when the session went into a turn within
	// commandTurnWait of it (wait for it with --wait), else none.
	Turn string
}

var (
	driveTimeout = 10 * time.Minute
	// driveReady is how long a session may take to show its input box, and
	// driveAccept how long the transcript may take to show the new turn.
	driveReady  = 90 * time.Second
	driveAccept = 30 * time.Second
	drivePoll   = 400 * time.Millisecond
	// driveQuiet is how long the transcript must be still before a menu on
	// the screen counts as the session waiting for an answer.
	driveQuiet = 4 * time.Second
	// driveSettle is how long a Claude Code transcript must be still before
	// its idle report ends a turn with no end record.
	driveSettle = 3 * time.Second
	// driveMenu is how long a menu may show before a prompt is given up.
	driveMenu = 10 * time.Second
	// driveFooter is how long the input box may show without Codex's model
	// footer before a custom status line is assumed.
	driveFooter = 8 * time.Second
)

func driveDir() string { return filepath.Join(Home(), "drive") }

// plainPrompt reports whether text can be typed into the input box as it
// is: one short line that opens no completion popup or command, and holds
// nothing ReadyForInput would read as a menu. Anything else goes in a file.
func plainPrompt(text string) bool {
	if text == "" || len([]rune(text)) > 160 || strings.ContainsAny(text, "\n\r\t@$\\") || strings.ContainsAny(text[:1], "/!#?") {
		return false
	}
	if text != strings.TrimSpace(text) || hasDialog(text) || menuLine.MatchString(text) {
		return false
	}
	for _, r := range text {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// driveLine is what drive types for a prompt: the prompt itself when it is
// plain, else one fixed line naming a file that holds it. Claude Code takes
// the file as an @ mention, which it reads without asking; Codex reads a
// path in any sandbox.
func driveLine(tool, text string) (string, error) {
	if plainPrompt(text) {
		return text, nil
	}
	if err := os.MkdirAll(driveDir(), 0o700); err != nil {
		return "", fail(ExitFail, "fs", "%v", err)
	}
	// Old prompt files go: a session reads its file within the turn.
	if old, _ := filepath.Glob(filepath.Join(driveDir(), "*.md")); len(old) > 0 {
		for _, f := range old {
			if st, err := os.Stat(f); err == nil && time.Since(st.ModTime()) > 7*24*time.Hour {
				os.Remove(f)
			}
		}
	}
	b := make([]byte, 5)
	if _, err := rand.Read(b); err != nil {
		return "", fail(ExitFail, "fs", "%v", err)
	}
	path := filepath.Join(driveDir(), hex.EncodeToString(b)+".md")
	if err := os.WriteFile(path, []byte(strings.TrimRight(text, "\n")+"\n"), 0o600); err != nil {
		return "", fail(ExitFail, "fs", "%v", err)
	}
	if strings.ContainsAny(path, " \t") {
		return "", fail(ExitFail, "fs", "the sunstack home %s has a space in its path; a prompt file there cannot be named in one word", Home())
	}
	if tool == "claude" {
		return "Read @" + path + " and follow the instructions in it.", nil
	}
	return "Read the file " + path + " and follow the instructions in it.", nil
}

// inputText is everything typed in the CLI's input box, with the lines a
// narrow pane wraps it into joined and all spaces dropped, so it compares
// with what was typed however it wraps. ok is false with no input box.
func inputText(tool, screen string) (string, bool) {
	lines := strings.Split(strings.ReplaceAll(screen, "\r", ""), "\n")
	start, end, ok := composerRows(tool, lines)
	if !ok {
		return "", false
	}
	mark := "❯"
	if tool == "codex" {
		mark = codexMark(lines[start])
	}
	parts := []string{strings.TrimPrefix(strings.TrimSpace(lines[start]), mark)}
	parts = append(parts, lines[start+1:end]...)
	return strings.Join(strings.Fields(strings.Join(parts, " ")), ""), true
}

// Compare the two captures without losing changes to whitespace or wrapped rows.
func composerText(tool, screen string) string {
	lines := strings.Split(strings.ReplaceAll(screen, "\r", ""), "\n")
	start, end, ok := composerRows(tool, lines)
	if !ok {
		return ""
	}
	return strings.Join(lines[start:end], "\n")
}

// composerRows finds the CLI's input box on a screen of plain text: from its
// prompt mark to its end, as each CLI draws it, never by a blank row, which
// a draft may hold. Both CLIs can frame the box with rules. Unframed
// Codex boxes end above the model footer or a custom status line.
func composerRows(tool string, lines []string) (start, end int, ok bool) {
	rule := func(l string) bool {
		t := strings.TrimSpace(l)
		return strings.HasPrefix(t, "───") || strings.HasSuffix(t, "───")
	}
	for i := len(lines) - 1; i >= 0; i-- {
		t := strings.TrimSpace(lines[i])
		switch tool {
		case "claude":
			if !strings.HasPrefix(t, "❯") || i == 0 || !rule(lines[i-1]) {
				continue
			}
			for j := i + 1; j < len(lines); j++ {
				if rule(lines[j]) {
					return i, j, true
				}
			}
			return 0, 0, false
		case "codex":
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
	}
	return 0, 0, false
}

func onlyBlank(lines []string) bool {
	for _, l := range lines {
		if strings.TrimSpace(l) != "" {
			return false
		}
	}
	return true
}

// turn is what a transcript says about its last turn.
type turn struct {
	started, ended bool
	matched        bool   // the turn holds the prompt this drive sent
	turnID, msgID  string // Codex's turn, Claude's last assistant message
	how            string // done or interrupted, once ended
	reply          []string
	at             time.Time // when the last record was read
	last           time.Time // the last record's own time
}

// transcript follows one session's transcript from an offset, a whole line
// at a time, and keeps the state of its last turn.
type transcript struct {
	tool, path string
	off        int64
	since      time.Time // records before it are not this drive's
	expect     string    // the typed line: the prompt to find, as typed
	pin        bool      // follow one turn: stop at its end, ignore later ones
	guessed    bool      // the running turn's start is not in the part read: matched is no evidence
	turn
}

// recent reads the usual tail and recovers an earlier active turn when
// needed. A new CLI may have no transcript until its first prompt.
func (t *transcript) recent() error {
	if t.path == "" {
		return nil
	}
	if st, err := os.Stat(t.path); err == nil && st.Size() > 8<<20 {
		t.off = lineStart(t.path, st.Size()-8<<20)
	}
	t.poll()
	if t.tool == "codex" && !t.started {
		state, id := codexBoundary(t.path)
		switch state {
		case "unknown":
			return fail(ExitClaim, "busy", "Codex turn state is unknown; nothing was sent")
		case "busy":
			t.started, t.matched, t.turnID, t.guessed = true, true, id, true
		}
	}
	return nil
}

// poll reads the lines added since the last poll.
func (t *transcript) poll() {
	f, err := os.Open(t.path)
	if err != nil {
		return
	}
	defer f.Close()
	if _, err := f.Seek(t.off, io.SeekStart); err != nil {
		return
	}
	r := bufio.NewReaderSize(f, 1<<16)
	for !(t.pin && t.ended && t.matched) {
		line, err := r.ReadBytes('\n')
		if err != nil {
			return // a line still being written is read at the next poll
		}
		t.off += int64(len(line))
		t.at = time.Now()
		t.record(line)
	}
}

// localRecord marks Claude Code user records that are no prompt: a local
// command, its output, and notes the CLI adds.
var localRecord = []string{"<command-name>", "<command-message>", "<command-args>", "<local-command-", "<bash-input>", "<bash-stdout>", "<bash-stderr>", "<task-notification>", "<system-reminder>"}

func squash(s string) string { return strings.Join(strings.Fields(s), "") }

func (t *transcript) record(line []byte) {
	var e struct {
		Type      string `json:"type"`
		Subtype   string `json:"subtype"`
		Timestamp string `json:"timestamp"`
		Sidechain bool   `json:"isSidechain"`
		Meta      bool   `json:"isMeta"`
		Compact   bool   `json:"isCompactSummary"`
		Message   struct {
			ID      string          `json:"id"`
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"message"`
		Payload struct {
			Type    string `json:"type"`
			Role    string `json:"role"`
			TurnID  string `json:"turn_id"`
			Message string `json:"message"`
			Last    string `json:"last_agent_message"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &e) != nil || e.Sidechain {
		return
	}
	at, terr := time.Parse(time.RFC3339Nano, e.Timestamp)
	if terr == nil && at.After(t.last) {
		t.last = at
	}
	if !t.since.IsZero() && (terr != nil || at.Before(t.since)) {
		return
	}
	held := t.pin && t.started && t.matched // a later prompt is not this turn
	begin := func() {
		t.started, t.ended, t.matched, t.how, t.reply, t.turnID, t.msgID = true, false, t.expect == "", "", nil, "", ""
	}
	prompt := func(s string) {
		// A check nudge may come back expanded (a slash command's tags, a
		// skill's text): it is ours when it names the check skill.
		if t.expect != "" && (strings.TrimSpace(s) == t.expect || checkNudge(t.expect) && strings.Contains(s, "sunstack:check")) {
			t.matched = true
		}
	}
	end := func(how string) {
		if t.started {
			t.ended, t.how = true, how
		}
	}
	text := func(s string) {
		if s = strings.TrimSpace(s); s != "" {
			t.reply = append(t.reply, s)
		}
	}
	if t.tool == "codex" {
		ours := e.Payload.TurnID == "" || t.turnID == "" || e.Payload.TurnID == t.turnID
		switch {
		case e.Type == "event_msg" && e.Payload.Type == "task_started":
			if !held {
				begin()
				t.turnID = e.Payload.TurnID
			}
		case e.Type == "event_msg" && e.Payload.Type == "user_message" && t.started && !held:
			prompt(e.Payload.Message)
		case e.Type == "response_item" && e.Payload.Type == "message" && e.Payload.Role == "user" && t.started && !held:
			for _, c := range e.Payload.Content {
				prompt(c.Text)
			}
		case e.Type == "event_msg" && e.Payload.Type == "task_complete" && ours:
			if s := strings.TrimSpace(e.Payload.Last); s != "" {
				t.reply = []string{s}
			} else if n := len(t.reply); n > 1 {
				t.reply = t.reply[n-1:] // the last message is the answer
			}
			end("done")
		case e.Type == "event_msg" && e.Payload.Type == "turn_aborted" && ours:
			end("interrupted")
		case e.Type == "response_item" && e.Payload.Type == "message" && e.Payload.Role == "assistant":
			for _, c := range e.Payload.Content {
				if c.Type == "output_text" {
					text(c.Text)
				}
			}
		}
		return
	}
	switch e.Type {
	case "user":
		// A prompt is a string, or text parts; a tool result is neither.
		var s string
		var parts []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(e.Message.Content, &s) != nil {
			if json.Unmarshal(e.Message.Content, &parts) != nil {
				return
			}
			for _, p := range parts {
				if p.Type == "text" {
					s += p.Text
				}
			}
			if s == "" {
				// A tool result: what Claude wrote before it was not the answer.
				t.reply, t.msgID = nil, ""
				return
			}
		}
		if strings.HasPrefix(strings.TrimSpace(s), "[Request interrupted") {
			end("interrupted")
			return
		}
		// A compaction summary, a local command and its output are user
		// records too, and no turn follows them.
		if e.Meta || e.Compact {
			return
		}
		for _, l := range localRecord {
			if strings.HasPrefix(strings.TrimSpace(s), l) {
				return
			}
		}
		if !held {
			begin()
			prompt(s)
		}
	case "assistant":
		// Claude writes only inside a turn. With none open, a turn began
		// that no prompt record announced: a slash command started it.
		if (!t.started || t.ended) && !held {
			begin()
		}
		var parts []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(e.Message.Content, &parts) == nil {
			for _, p := range parts {
				if p.Type != "text" {
					continue
				}
				// The answer is the last message, not earlier commentary.
				if e.Message.ID != t.msgID {
					t.reply, t.msgID = nil, e.Message.ID
				}
				text(p.Text)
			}
		}
	case "system":
		if e.Subtype == "turn_duration" {
			end("done")
		}
	}
}

// adopt marks a Claude Code turn that the transcript announces with no
// prompt record: a slash command started it, and its record is a command
// tag. Claude Code's own report decides: busy. The turn then ends as any
// other does (a turn_duration record, an interrupt, or settle).
func (t *transcript) adopt(socket, pane string) {
	if t.tool != "claude" || t.started && !t.ended {
		return
	}
	pid, _, ok := paneToolProc(socket, pane, "claude")
	if !ok {
		return
	}
	list, _ := claudeSessionsOf(pid)
	for _, s := range list {
		if s.PID == pid && s.Status == "busy" {
			t.started, t.ended, t.matched, t.how = true, false, t.expect == "", ""
		}
	}
}

// commandTurn says whether a slash command just entered started a turn: it
// watches for commandTurnWait whether the session goes into one.
func commandTurn(socket, pane, tool string) bool {
	for end := time.Now().Add(commandTurnWait); time.Now().Before(end); time.Sleep(drivePoll) {
		path := paneTranscript(socket, pane, tool)
		if path == "" {
			continue
		}
		tr := &transcript{tool: tool, path: path}
		if tr.recent() != nil {
			return false
		}
		if tr.adopt(socket, pane); tr.started && !tr.ended {
			return true
		}
	}
	return false
}

// settle ends a Claude Code turn that the transcript leaves open: a version
// that writes no turn_duration record, or a prompt no turn followed. Claude
// Code's own report decides: idle, with the transcript still for a moment.
func (t *transcript) settle(socket, pane string) {
	if t.tool != "claude" || !t.started || t.ended || time.Since(t.last) < driveSettle {
		return
	}
	// Idle alone is not enough: at an approval prompt the turn is not over.
	if screen := paneScreen(socket, pane); !ReadyForInput("claude", screen) || hasMenu(screen) {
		return
	}
	pid, _, ok := paneToolProc(socket, pane, "claude")
	if !ok {
		return
	}
	list, _ := claudeSessionsOf(pid)
	for _, s := range list {
		if s.PID == pid && s.Status == "idle" {
			t.ended, t.how = true, "done"
		}
	}
}

// paneTranscript finds the transcript of the session in a pane: the rollout
// the Codex process holds open, or the file of the session ID Claude Code
// reports for the process. Empty when there is none yet, or it cannot be told.
func paneTranscript(socket, pane, tool string) string {
	pid, started, ok := paneToolProc(socket, pane, tool)
	if !ok {
		return ""
	}
	if tool == "codex" {
		files, cwd, _ := openFiles(pid)
		r := mainRollout(files)
		if r == "" {
			r = sharedCodexRollout(pid, cwd, started)
		}
		if r != "" {
			if old := boundThread(socket, pane, pid); old != "" && old != r {
				os.Remove(threadBindPath(socket, pane))
			}
			return r
		}
		// Two windows in one folder: the thread a drive found by its prompt.
		return boundThread(socket, pane, pid)
	}
	list, _ := claudeSessionsOf(pid)
	for _, s := range list {
		if s.PID == pid {
			return s.Transcript
		}
	}
	return ""
}

// driveTarget resolves the session to drive and checks it may be driven: a
// Claude Code or Codex session in a tmux pane that works as no agent, and
// not the caller's own.
func driveTarget(p *Project, o DriveOptions) (pane, socket, tool string, err error) {
	if strings.HasPrefix(o.Target, "%") {
		// A pane of the caller's tmux server, or the default one (as peek).
		pane, socket = o.Target, o.Socket
		if socket == "" {
			socket, _ = DefaultSocket()
		}
	} else {
		at, err := FindAttach(p, o.Target)
		if err != nil {
			return "", "", "", err
		}
		pane, socket = at.Pane, at.Socket
	}
	if pane == o.Pane && socket == o.Socket {
		return "", "", "", fail(ExitUsage, "own_session", "%s is this session; a session does not drive itself", o.Target)
	}
	out, terr := quickTmux(socket, "display-message", "-p", "-t", pane, "#{@sunstack}\t#{@sunstack_tool}\t#{pane_current_path}")
	if terr != nil {
		return "", "", "", fail(ExitFail, "tmux", "could not read pane %s: %v", pane, terr)
	}
	marks := strings.Split(strings.TrimRight(string(out), "\n"), "\t")
	agent := marks[0] != ""
	// A session that took an agent with sunstack as carries no mark: its
	// claim names the pane. The caller's team, the team of the pane's
	// folder and every team this host knows are looked at.
	teams := IndexedProjects()
	if p != nil {
		teams = append(teams, p)
	}
	if len(marks) > 2 {
		if t, err := FindProject(marks[2]); err == nil {
			teams = append(teams, t)
		}
	}
	seen := map[string]bool{}
	for _, t := range teams {
		if agent || seen[t.Root] {
			continue
		}
		seen[t.Root] = true
		for _, id := range t.Agents() {
			claims, _ := t.Claims(id)
			for _, c := range claims {
				if samePane(c, pane, socket) {
					agent = true
				}
			}
		}
	}
	if agent && !o.AllowAgent {
		return "", "", "", fail(ExitUsage, "agent_session", "%s works as an agent; its work comes through its inbox: sunstack send", o.Target)
	}
	if len(marks) > 1 && CLISupported(marks[1]) {
		tool = marks[1]
	}
	// The mark says what was started there; the foreground says what runs.
	for _, t := range append([]string{tool}, cliInFront()...) {
		if t != "" && paneRunsTool(socket, pane, t) {
			return pane, socket, t, nil
		}
	}
	if tool != "" {
		return pane, socket, tool, nil // still starting, or exited: the caller says which
	}
	return "", "", "", fail(ExitFail, "no_cli", "pane %s runs neither Claude Code nor Codex in the foreground", pane)
}

// Drive runs one sunstack drive. p is the team the caller is in, if any.
func Drive(p *Project, o DriveOptions) (*DriveResult, error) {
	pane, socket, tool, err := driveTarget(p, o)
	if e, ok := err.(*Error); ok && e.Reason == "agent_session" && o.Resume {
		// An agent session is resumed only for the check command send --wait
		// typed there; drive never types anything else into it.
		agent := o
		agent.AllowAgent = true
		if pane, socket, tool, err = driveTarget(p, agent); err == nil {
			if h := loadHeld(socket, pane); h == nil || !checkNudge(h.Line) {
				return nil, e
			}
			o = agent
		}
	}
	if err != nil {
		return nil, err
	}
	res := &DriveResult{Pane: pane, Tool: tool}
	timeout := o.Timeout
	if timeout <= 0 {
		timeout = driveTimeout
	}
	if o.Asker != "" && (o.Text != "" || o.Cancel || o.Resume) {
		dir := ""
		if out, err := quickTmux(socket, "display-message", "-p", "-t", pane, "#{pane_current_path}"); err == nil {
			dir = strings.TrimSpace(string(out))
		}
		sid := ""
		if path := paneTranscript(socket, pane, tool); path != "" {
			sid = transcriptID(tool, path)
		}
		if !InsideOwn(p, o.AskerDir, o.Asker, dir, "", sid, socket, pane) {
			if err := UseGrant(o.Asker, o.Grant, "drive", LocalTarget(sid, dir)); err != nil {
				return nil, err
			}
		}
	}
	if o.Resume {
		return resumeDrive(p, o, res, socket, pane, tool)
	}
	if o.Text == "" {
		// The state of the session's last turn, whoever started it.
		path := paneTranscript(socket, pane, tool)
		if path == "" {
			if !paneRunsTool(socket, pane, tool) {
				return nil, exitedErr(pane, tool)
			}
			return nil, fail(ExitFail, "no_transcript", "the session in pane %s has no transcript yet (no prompt so far), or sunstack could not find it; sunstack peek %s shows the pane", pane, pane)
		}
		tr := &transcript{tool: tool, path: path}
		var rec *held
		if o.Cancel {
			// The line drive entered for this CLI: its turn is found by it.
			if rec = loadSent(socket, pane); rec != nil && !rec.Command {
				tr.expect = rec.Line
			}
		}
		if err := tr.recent(); err != nil {
			return nil, err
		}
		tr.settle(socket, pane)
		tr.adopt(socket, pane)
		switch {
		case o.Reply:
			if !tr.started {
				return nil, fail(ExitFail, "no_turn", "the session in pane %s has had no turn yet", pane)
			}
			if !tr.ended {
				return nil, fail(ExitWait, "running", "the session in pane %s has no finished turn to read; sunstack drive %s --wait", pane, o.Target)
			}
			res.Status, res.Reply = tr.how, strings.Join(tr.reply, "\n\n")
			return res, nil
		case o.Cancel:
			if !tr.started || tr.ended {
				res.Status = "idle"
				return res, nil
			}
			// Esc at a menu or an approval prompt would answer it.
			if screen := paneScreen(socket, pane); !ReadyForInput(tool, screen) && (hasDialog(screen) || hasMenu(screen)) {
				e := fail(ExitWait, "blocked", "the session in pane %s waits at a menu or an approval prompt; answer it there", pane)
				e.Stdout = maskTokens(strings.Join(screenTail(screen, 15), "\n")) + "\n"
				return nil, e
			}
			esc := func() error {
				if err := sendKeys(socket, pane, "Escape"); err != nil {
					if e := viewerRefused(err, pane, "the turn was not stopped"); e != nil {
						return e
					}
					return fail(ExitFail, "tmux", "could not reach pane %s: %v", pane, err)
				}
				return nil
			}
			insert := insertMode(tool, paneScreen(socket, pane))
			// Drive's own turn: its prompt is in the transcript's running turn
			// (a command line leaves none to compare). And no text in the box
			// now: whatever shows there after the stop came from the CLI.
			own := rec != nil && (rec.Command || tr.matched && !tr.guessed)
			emptyBefore, known := boxEmpty(socket, pane, tool)
			emptyBefore = emptyBefore && known
			if err := esc(); err != nil {
				return nil, err
			}
			if insert {
				// An input box with vim keys: the first Esc only leaves insert
				// mode, in both CLIs, and Esc in normal mode stops the turn.
				for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(drivePoll) {
					if tr.poll(); tr.ended {
						break
					}
					if !insertMode(tool, paneScreen(socket, pane)) {
						if err := esc(); err != nil {
							return nil, err
						}
						break
					}
				}
			}
			err := follow(tr, socket, pane, 15*time.Second)
			driveTrace("%s: cancel: insert mode before Esc %v, turn ended %v (%s)", pane, insert, tr.ended, tr.how)
			if insert {
				restoreInsert(socket, pane, tool) // the input mode as it was found
			}
			if err != nil && tr.how != "interrupted" {
				return nil, fail(ExitWait, "running", "Esc was pressed in pane %s, but the turn has not stopped: stop it in its pane (sunstack attach %s), or wait for it (sunstack drive %s --wait)", pane, o.Target, o.Target)
			}
			clearHeld(socket, pane) // the turn a held prompt waited on is gone
			res.Status, res.Note = "cancelled", afterCancel(socket, pane, tool, o.Target, rec, own, emptyBefore)
			return res, nil
		}
		if !tr.started || tr.ended {
			res.Status, res.Reply = "idle", strings.Join(tr.reply, "\n\n")
			return res, nil
		}
		tr.pin = true // this turn, not one started after it
		r, err := finish(res, tr, socket, pane, o.Target, timeout)
		holdOnBlock(err, socket, pane, tool, o.Target, held{Stage: "sent"})
		return r, err
	}

	if err := os.MkdirAll(filepath.Join(Home(), "locks"), 0o700); err != nil {
		return nil, fail(ExitFail, "fs", "%v", err)
	}
	// One driver types into a pane at a time.
	unlock, err := LockDirOnce(filepath.Join(Home(), "locks", "drive-"+paneKey(socket, pane)))
	if err != nil {
		return nil, fail(ExitClaim, "busy", "another sunstack drive is sending a prompt to pane %s", pane)
	}
	if o.Command {
		res.Command = true
		res.Status, res.Note, err = sendCommand(socket, pane, tool, o.Text, o.Target, false)
		unlock()
		if err == nil && res.Status == "sent" {
			if res.Turn = "none"; commandTurn(socket, pane, tool) {
				res.Turn = "started"
			}
		}
		if res.Status != "" {
			hostEvent("drive")
		}
		return res, err
	}
	tr, note, _, err := sendPrompt(socket, pane, tool, o.Text, o.Target, o.AllowAgent && checkNudge(o.Text))
	unlock()
	res.Note = note
	if err != nil {
		return res, err
	}
	if !o.AllowAgent {
		hostEvent("drive")
		o.Driver.drove(tr, socket, pane)
	}
	if o.NoWait {
		res.Status = "sent"
		return res, nil
	}
	r, err := finish(res, tr, socket, pane, o.Target, timeout)
	holdOnBlock(err, socket, pane, tool, o.Target, held{Stage: "sent"})
	return r, err
}

// checkNudge reports whether line is exactly a check command that a nudge or
// send --wait types: the only thing ever typed into an agent session.
func checkNudge(line string) bool {
	for _, tool := range CLINames() {
		for _, typ := range MessageTypes {
			if line == NudgePrompt(tool, &Message{Type: typ}) {
				return true
			}
		}
	}
	return false
}

func paneKey(socket, pane string) string {
	return strings.NewReplacer("/", "_", "%", "").Replace(filepath.Base(socket) + "-" + pane)
}

func exitedErr(pane, tool string) error {
	return fail(ExitFail, "exited", "%s is not running in pane %s (it exited, or the pane shows a shell)", toolName(tool), pane)
}

// toolName is the CLI as the user reads it.
func toolName(tool string) string {
	if c := cliNamed(tool); c != nil {
		return c.label
	}
	return "the CLI " + strconv.Quote(tool)
}

// lineStart is the offset of the first whole line at or after off.
func lineStart(path string, off int64) int64 {
	f, err := os.Open(path)
	if err != nil || off <= 0 {
		return 0
	}
	defer f.Close()
	if _, err := f.Seek(off, io.SeekStart); err != nil {
		return 0
	}
	skipped, err := bufio.NewReaderSize(f, 1<<16).ReadBytes('\n')
	if err != nil {
		return 0
	}
	return off + int64(len(skipped))
}

// The caller holds the pane's drive lock. Recover the original line before
// generating a new prompt file, whose random name would never match it.
func sendPrompt(socket, pane, tool, text, target string, nudge bool) (tr *transcript, note, stage string, err error) {
	if err := RefuseGrantReply(text); err != nil {
		return nil, "", "", err
	}
	h := held{Target: target, Tool: tool, Text: text, Line: text, Stage: "held"}
	if prev := loadHeld(socket, pane); prev != nil && prev.Tool == tool {
		if prev.Stage == "sent" && exactLine(tool, paneScreen(socket, pane), prev.Line) {
			return nil, "", prev.Stage, uncertainEnter(pane)
		}
		if (prev.Stage == "pending" || prev.Stage == "typed") && prev.Text == text && !prev.Command && !prev.Cancelled {
			tr, note, err = enterHeld(socket, pane, target, prev)
			if err == nil {
				saveSent(socket, pane, *prev)
			}
			return tr, note, prev.Stage, err
		}
		if (prev.Stage == "pending" || prev.Stage == "typed") && exactLine(tool, paneScreen(socket, pane), prev.Line) {
			return nil, "", prev.Stage, fail(ExitClaim, "held_prompt", "pane %s holds a different prompt typed by drive. Nothing changed. Use sunstack drive %s --resume for that prompt", pane, target)
		}
	}
	if !nudge {
		h.Line, err = driveLine(tool, text)
		if err != nil {
			return nil, "", "", err
		}
	}
	tr, note, err = typePrompt(socket, pane, &h)
	if err == nil {
		clearHeld(socket, pane)
		saveSent(socket, pane, h)
	} else if e, ok := err.(*Error); ok && e.Reason == "blocked" {
		if e.stage != "" {
			h.Stage = e.stage
		}
		holdOnBlock(err, socket, pane, tool, target, h)
	}
	return tr, note, h.Stage, err
}

func paneInTeam(socket, pane string) bool {
	out, err := quickTmux(socket, "display-message", "-p", "-t", pane, "#{pane_current_path}")
	if err != nil {
		return false
	}
	_, notTeam := FindProject(strings.TrimSpace(string(out))) // as spawn decides it
	return notTeam == nil
}

// waitBox waits until the CLI shows its input box, answering a trust screen
// as the user chose. It presses no other key.
func waitBox(socket, pane, tool string, inTeam bool) (note string, err error) {
	begin := time.Now()
	var menu, ready time.Time // since when a menu, or the bare input box, shows
	for {
		screen := paneScreen(socket, pane)
		runs, known := paneTool(socket, pane, tool)
		switch {
		case screen == "":
			return note, fail(ExitFail, "no_pane", "could not read tmux pane %s", pane)
		case known && !runs && time.Since(begin) > 5*time.Second:
			return note, exitedErr(pane, tool)
		case runs && CLIReady(tool, screen):
		case runs && ReadyForInput(tool, screen) && !ready.IsZero() && time.Since(ready) > driveFooter:
			// A status line set up without the model footer: go on.
		case runs && ReadyForInput(tool, screen):
			// Codex draws its input box before its hook review (§47.2).
			if ready.IsZero() {
				ready = time.Now()
			}
			time.Sleep(drivePoll)
			continue
		default:
			ready = time.Time{}
			if runs {
				// A trust screen: answered when the user chose on (§37).
				switch got := AnswerTrust(socket, pane, tool, inTeam, true); {
				case strings.HasPrefix(got, "answered"):
					note = got
					continue
				case got != "":
					return note, fail(ExitWait, "blocked", "the session in pane %s is %s", pane, got)
				}
			}
			switch {
			case !runs || !(hasDialog(screen) || hasMenu(screen)):
				menu = time.Time{}
			case menu.IsZero():
				menu = time.Now()
			}
			if time.Since(begin) > driveReady || (!menu.IsZero() && time.Since(menu) > driveMenu) {
				e := fail(ExitWait, "blocked", "the session in pane %s shows no empty input box (a menu, an approval prompt, or it is still starting); nothing was sent", pane)
				e.Stdout = maskTokens(strings.Join(screenTail(screen, 15), "\n")) + "\n"
				return note, e
			}
			time.Sleep(drivePoll)
			continue
		}
		break
	}
	return note, nil
}

func typePrompt(socket, pane string, h *held) (*transcript, string, error) {
	tool, line, target := h.Tool, h.Line, h.Target
	inTeam := paneInTeam(socket, pane)
	note, err := waitBox(socket, pane, tool, inTeam)
	if err != nil {
		return nil, note, err
	}
	// A turn already running would queue the prompt behind it.
	path := paneTranscript(socket, pane, tool)
	tr := &transcript{tool: tool, path: path}
	if path != "" {
		if err := tr.recent(); err != nil {
			return nil, note, err
		}
		tr.settle(socket, pane)
		tr.adopt(socket, pane)
		if tr.started && !tr.ended {
			return nil, note, fail(ExitClaim, "busy", "the session in pane %s is in a turn; wait for it (sunstack drive %s --wait) or stop it (--cancel)", pane, target)
		}
	}
	// Pin the foreground CLI before checking the empty box. Without a
	// durable record we would have no way to recover a failed read-back.
	pid, started, ok := paneToolProc(socket, pane, tool)
	if !ok {
		return nil, note, fail(ExitFail, "changed", "cannot verify the process in pane %s. Nothing typed", pane)
	}
	if err := checkBox(socket, pane, tool); err != nil {
		return nil, note, err
	}
	h.PID, h.Started, h.Socket, h.Since, h.Stage = pid, started, socket, time.Now().UTC(), "pending"
	if err := saveHeld(socket, pane, *h); err != nil {
		return nil, note, fail(ExitFail, "fs", "cannot save prompt recovery state. Nothing typed: %v", err)
	}
	driveTrace("%s: input box ready and empty, typing the line", pane)
	if err := sendKeys(socket, pane, "-l", line); err != nil {
		if e := viewerRefused(err, pane, "nothing was typed"); e != nil {
			clearHeld(socket, pane)
			return nil, note, e
		}
		// A timed-out tmux client may have delivered the literal keys.
		return nil, note, fail(ExitFail, "tmux", "could not confirm typing in pane %s. Enter was not pressed. Check the box before using --resume: %v", pane, err)
	}
	var screen string
	for i := 0; i < 10; i++ {
		time.Sleep(300 * time.Millisecond)
		screen = paneScreen(socket, pane)
		if exactLine(tool, screen, line) {
			break
		}
	}
	driveTrace("%s: line typed, read back exactly: %t", pane, exactLine(tool, screen, line))
	if !exactLine(tool, screen, line) {
		if leadingSpace(tool, screen) && boxReady(tool, screen) {
			return nil, note, fail(ExitClaim, "draft", "pane %s contains additional whitespace. Left the draft untouched and did not press Enter", pane)
		}
		return nil, note, unverifiedLine(pane, target)
	}
	// A menu that opened while typing would take the Enter.
	last := paneScreen(socket, pane)
	if !boxReady(tool, last) {
		e := fail(ExitWait, "blocked", "a menu or prompt opened in pane %s while typing; nothing was sent, and the prompt waits in the input box behind it", pane)
		e.Stdout = maskTokens(strings.Join(screenTail(last, 15), "\n")) + "\n"
		e.stage = "typed"
		e.typedBox = composerText(tool, screen)
		return nil, note, e
	}
	if !exactLine(tool, last, line) || composerText(tool, last) != composerText(tool, screen) {
		return nil, note, changedLine(pane, target, last, h)
	}
	if err := markEntering(socket, pane, h, last); err != nil {
		return nil, note, err
	}
	tr, note, err = pressEnter(socket, pane, tool, line, target, inTeam, note, tr)
	keepTyped(err, socket, pane, h)
	return tr, note, err
}

// pressEnter sends the line typed in the input box and confirms from the
// transcript that a turn with it began.
func pressEnter(socket, pane, tool, line, target string, inTeam bool, note string, tr *transcript) (*transcript, string, error) {
	want := squash(line)
	// Only a turn that begins after Enter, and holds this prompt, counts.
	tr.started, tr.ended, tr.matched, tr.how, tr.reply = false, false, false, "", nil
	tr.since, tr.expect, tr.pin = time.Now(), strings.TrimSpace(line), true
	driveTrace("%s: Enter, transcript %q at offset %d", pane, tr.path, tr.off)
	if err := sendKeys(socket, pane, "Enter"); err != nil {
		if e := viewerRefused(err, pane, "the prompt waits in the input box and Enter was not pressed (sunstack drive "+target+" --resume presses it)"); e != nil {
			return nil, note, e
		}
		return nil, note, fail(ExitFail, "tmux", "could not press Enter in pane %s: %v", pane, err)
	}
	pass := 0
	for sent := time.Now(); time.Since(sent) < driveAccept; time.Sleep(drivePoll) {
		pass++
		// A trust screen that came up over the prompt: the prompt may wait
		// behind it, so it is answered as the user chose, never resent.
		if screen := paneScreen(socket, pane); trustTitle(tool, screen) {
			got := AnswerTrust(socket, pane, tool, inTeam, true)
			if !strings.HasPrefix(got, "answered") {
				if got == "" {
					got = "showing a trust screen"
				}
				e := fail(ExitWait, "blocked", "the session in pane %s is %s; the prompt may be waiting behind it, so do not send it again", pane, got)
				e.Stdout = maskTokens(strings.Join(screenTail(screen, 15), "\n")) + "\n"
				e.stage = "sent"
				return nil, note, e
			}
			note, sent = got, time.Now()
		}
		if tr.path == "" {
			// A new session's transcript starts with its first prompt.
			tr.path = paneTranscript(socket, pane, tool)
		}
		if tr.path == "" && tool == "codex" {
			// Several Codex windows in one folder: the thread is the one
			// whose new prompt is the line just typed.
			if found := threadByPrompt(socket, pane, tr); found != nil {
				tr = found
			}
		}
		if tr.path == "" {
			_, _, proc := paneToolProc(socket, pane, tool)
			driveTrace("%s: pass %d found no transcript (CLI process found: %t)", pane, pass, proc)
		}
		if tr.path != "" {
			from := tr.off
			tr.poll()
			size := int64(-1)
			if st, err := os.Stat(tr.path); err == nil {
				size = st.Size()
			}
			driveTrace("%s: pass %d read %q offset %d to %d of %d, turn started %t, prompt matched %t, newest record %s", pane, pass, tr.path, from, tr.off, size, tr.started, tr.matched, tr.last.UTC().Format("15:04:05.000000"))
			if tr.started && tr.matched {
				// Still in the input box (a slash command a menu held back):
				// not taken yet, whatever the transcript recorded.
				if got, ok := inputText(tool, paneScreen(socket, pane)); ok && got == want {
					continue
				}
				return tr, note, nil
			}
		}
	}
	driveTrace("%s: the %s wait for the turn expired after %d passes, transcript %q at offset %d", pane, driveAccept, pass, tr.path, tr.off)
	// No proof either way: never reported as not sent, never sent again.
	if got, ok := inputText(tool, paneScreen(socket, pane)); ok && got == want {
		return nil, note, fail(ExitWait, "unconfirmed", "no turn with the prompt was seen within %s and it shows in the input box of pane %s, but it may already have been sent; look at the session (sunstack peek %s) before anything is sent again", driveAccept, pane, pane)
	}
	if tr.path == "" {
		return nil, note, fail(ExitWait, "unconfirmed", "the prompt left the input box of pane %s, but sunstack cannot find the session's transcript, so it cannot tell when the turn ends; it was probably sent, so do not send it again: sunstack peek %s shows the pane", pane, pane)
	}
	return nil, note, fail(ExitWait, "unconfirmed", "the prompt left the input box of pane %s, but its transcript shows no turn with it after %s; it was probably sent, so do not send it again: sunstack peek %s shows the pane", pane, driveAccept, pane)
}

// boxReady is ReadyForInput for an input box holding a line drive typed,
// which may wrap: no menu or approval prompt, and the box is there.
func boxReady(tool, screen string) bool {
	area := strings.Join(promptArea(tool, screenTail(screen, 15)), "\n")
	if hasDialog(area) || hasMenu(area) {
		return false
	}
	_, ok := inputText(tool, screen)
	return ok
}

// leadingSpace reports blank space typed before the text in the input box:
// a draft of spaces, which dropping spaces to compare would hide.
func leadingSpace(tool, screen string) bool {
	lines := screenTail(screen, 15)
	for i := len(lines) - 1; i >= 0; i-- {
		t := strings.TrimLeft(lines[i], " ")
		mark := "❯"
		if tool == "codex" {
			mark = codexMark(t)
		}
		if mark == "" || !strings.HasPrefix(t, mark) {
			continue
		}
		r := []rune(strings.TrimPrefix(t, mark))
		return len(r) > 1 && unicode.IsSpace(r[0]) && unicode.IsSpace(r[1])
	}
	return false
}

// CLIReady reports whether the CLI shows its input box and is done
// starting: for Codex, also its model footer ("<model> · <folder>"), which it
// draws only after the hook review it may show at start (§47.2).
func CLIReady(tool, screen string) bool {
	if !ReadyForInput(tool, screen) {
		return false
	}
	if tool != "codex" {
		return true
	}
	tail := screenTail(screen, 15)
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

// trustTitle reports whether a known trust screen's title shows.
func trustTitle(tool, screen string) bool {
	for _, ts := range trustScreens {
		if ts.tool == tool && strings.Contains(screen, ts.title) {
			return true
		}
	}
	return false
}

// follow reads the transcript until the turn ends. It gives up when the
// time is over, the CLI exits, or the screen shows a menu while the
// transcript is still.
func follow(tr *transcript, socket, pane string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	tr.at = time.Now()
	for looked := time.Now(); ; time.Sleep(drivePoll) {
		if tr.poll(); tr.ended {
			return nil
		}
		if time.Now().After(deadline) {
			return fail(ExitWait, "timeout", "the turn in pane %s has not ended after %s", pane, timeout.Round(time.Second))
		}
		if time.Since(looked) < 3*time.Second {
			continue
		}
		looked = time.Now()
		if runs, known := paneTool(socket, pane, tr.tool); known && !runs {
			return exitedErr(pane, tr.tool)
		}
		if time.Since(tr.at) > driveQuiet {
			// Only the prompt area counts: a reply quoting a menu is not one.
			if screen := paneScreen(socket, pane); screen != "" && paneWaits(tr.tool, screen) {
				e := fail(ExitWait, "blocked", "the session in pane %s waits at a menu or an approval prompt; answer it there", pane)
				e.Stdout = maskTokens(strings.Join(screenTail(screen, 15), "\n")) + "\n"
				return e
			}
		}
		if tr.settle(socket, pane); tr.ended {
			return nil
		}
	}
}

func hasMenu(screen string) bool {
	for _, l := range screenTail(screen, 15) {
		if menuLine.MatchString(l) {
			return true
		}
	}
	return false
}

// finish waits for the turn and fills in its reply.
func finish(res *DriveResult, tr *transcript, socket, pane, target string, timeout time.Duration) (*DriveResult, error) {
	if err := follow(tr, socket, pane, timeout); err != nil {
		if e, ok := err.(*Error); ok && e.Reason == "timeout" {
			e.Msg += "; it is still running: sunstack drive " + target + " --wait"
		}
		return res, err
	}
	res.Status, res.Reply = tr.how, strings.Join(tr.reply, "\n\n")
	if tr.how == "interrupted" {
		return res, fail(ExitWait, "interrupted", "the turn in pane %s was interrupted before it ended", pane)
	}
	return res, nil
}

// Match a short greeting or polite request only at the beginning. Never
// search the rest of a sentence for an example of a Sunstack request.
const askLeadIn = `(?:(?:(?:could|can|would)[ \t]+you|please|hey|ok|so|then)[ \t,]+){0,6}`

var (
	nudgeAsk    = regexp.MustCompile(`(?i)^` + askLeadIn + `((ask|let|check|have)\s+sunstack[\s,:]+|use\s+sunstack\s+to\s+|sunstack\s*,\s*)[^\s,:]`)
	nudgeCodex  = regexp.MustCompile(`(?i)(^|[^a-z0-9_])codex([^a-z0-9_]|$)`)
	nudgeClaude = regexp.MustCompile(`(?i)(^|[^a-z0-9_])((spawn|launch|start|drive|open|another|second)[a-z ]{0,24} claude([^a-z0-9_]|$)|claude +(pane|co-?worker|worker|instance|cli))`)
)

// PromptNudge gives a request addressed to Sunstack priority over a worker
// named inside it. Explicit commands and skill invocations already route it.
func PromptNudge(prompt string) string {
	prompt = strings.TrimSpace(prompt)
	lower := strings.ToLower(prompt)
	if strings.HasPrefix(lower, "/sunstack:") || strings.HasPrefix(lower, "$sunstack:") {
		return ""
	}
	if nudgeAsk.MatchString(prompt) {
		return " [sunstack] For a request addressed to Sunstack, load the Sunstack ask skill first unless already loaded. Skip this if Sunstack is only the topic."
	}
	if strings.HasPrefix(lower, "sunstack ") {
		return ""
	}
	who := ""
	switch {
	case nudgeCodex.MatchString(prompt):
		who = "Codex"
	case nudgeClaude.MatchString(prompt):
		who = "a Claude Code co-worker"
	default:
		return ""
	}
	return " [sunstack] This prompt names " + who + ". If it asks " + who + " to do something, load the Sunstack drive skill first: the co-worker runs in a tmux pane beside this one (sunstack spawn --free, sunstack drive), never headless. Skip this when the skill is already loaded, or " + who + " is only the topic."
}

var (
	sessionWord = `(session|conversation|thread|chat)`
	nudgeName   = regexp.MustCompile(`(?i)\b(name|title|rename|retitle|call)\b[^.?!\n]{0,40}\b(this|my|our|current) ` + sessionWord + `\b` +
		`|\b(suggest|pick|give|choose|propose|need|want|good|better|new)\b[^.?!\n]{0,40}\b` + sessionWord + ` (name|title)\b` +
		`|\b(this|my|our|current) ` + sessionWord + `\b[^.?!\n]{0,20}\b(called|named)\b`)
)

// NameNudge puts the naming rules before the model when a prompt asks for a
// name for its session: Codex shows it only the names of the skills. line
// gives the /rename line with <label> for the label.
func NameNudge(prompt string, line func() string) string {
	if !nudgeName.MatchString(prompt) {
		return ""
	}
	return " [sunstack] If this asks for a name for this session, load the Sunstack spawn skill and follow its \"Suggest a name\": a label for the work (a-z, 0-9 and -, at most 20 characters), two options (\"<label> (Recommended)\", then \"Keep the current name\"), and always this line with the label filled in, alone in its own code block: " + line() + ". Skip this if a session's name is only the topic."
}

// vimInsert matches the mode word Codex shows on its status line with vim keys.
var vimInsert = regexp.MustCompile(`(^|\s)INSERT(\s|$)`)

// insertMode reports whether the CLI's input box has vim keys and shows
// insert mode: "-- INSERT --" under Claude Code's box, INSERT on Codex's
// status line. Without vim keys neither shows.
func insertMode(tool, screen string) bool {
	for _, l := range screenTail(screen, 2) {
		if tool == "claude" && strings.Contains(l, "-- INSERT --") || tool == "codex" && vimInsert.MatchString(l) {
			return true
		}
	}
	return false
}

// restoreInsert puts an input box that left insert mode back into it: a, as
// in vim, which also puts the cursor back where Esc took it from (Esc moves
// it one left, onto the last character of text in the box; i would leave it
// there). Only at the input box, never at a menu or an approval prompt.
func restoreInsert(socket, pane, tool string) {
	if screen := paneScreen(socket, pane); insertMode(tool, screen) || !ReadyForInput(tool, screen) {
		driveTrace("%s: insert mode not restored: insert %v, ready %v, tail %q", pane, insertMode(tool, screen), ReadyForInput(tool, screen), screenTail(screen, 6))
		return
	}
	if _, err := quickTmux(socket, "send-keys", "-t", pane, "a"); err != nil {
		return
	}
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end) && !insertMode(tool, paneScreen(socket, pane)); {
		time.Sleep(drivePoll)
	}
	driveTrace("%s: a pressed to return to insert mode, shown: %v", pane, insertMode(tool, paneScreen(socket, pane)))
}
