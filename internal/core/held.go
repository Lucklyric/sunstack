package core

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// A held prompt is one a block (a menu, an approval prompt, a trust screen)
// stopped on its way into a session. It is kept so that drive --resume can go
// on once the user has answered, without sending it twice. Stage says how far
// it got: held (not typed), pending (read-back not yet proven), typed
// (verified in the input box behind a block), sent
// (Enter was pressed; the turn may be waiting behind the block).
type held struct {
	Target string    `json:"target"`
	Tool   string    `json:"tool"`
	Stage  string    `json:"stage"`
	Text   string    `json:"text,omitempty"` // the prompt as given
	Line   string    `json:"line,omitempty"` // as typed into the box
	Box    string    `json:"box,omitempty"`  // rows, preserving whitespace and wrapping
	Since  time.Time `json:"since"`
	// PID is the CLI process the prompt was held for. Pane IDs come back
	// after a tmux restart, so a held prompt counts only while that same
	// process still runs in the pane.
	PID     int       `json:"pid"`
	Started time.Time `json:"started,omitempty"`
	Socket  string    `json:"socket,omitempty"`
	// Command: the line is a slash command sent with drive --command, which
	// starts no turn to wait for.
	Command bool `json:"command,omitempty"`
	// Cancelled: the line is the prompt of a turn drive --cancel stopped,
	// which the CLI put back into the input box. --resume takes it out; it
	// is never entered again.
	Cancelled bool `json:"cancelled,omitempty"`
}

var (
	// blockWait is how long --resume and sunstack wait wait for the user to
	// answer a block before they return, so the caller can remind them.
	blockWait = 5 * time.Minute
	blockPoll = 2 * time.Second
)

func heldPath(socket, pane string) string {
	return filepath.Join(driveDir(), "held-"+paneKey(socket, pane)+".json")
}

// loadHeld reads the prompt held for the pane, if the CLI it was held for
// still runs there; one left by another process is dropped.
func loadHeld(socket, pane string) *held {
	b, err := os.ReadFile(heldPath(socket, pane))
	if err != nil {
		return nil
	}
	var h held
	if json.Unmarshal(b, &h) != nil {
		clearHeld(socket, pane)
		return nil
	}
	pid, started, ok := paneToolProc(socket, pane, h.Tool)
	if !ok || h.Socket != "" && !sameSocket(socket, h.Socket) {
		return nil
	}
	if h.PID == 0 || pid != h.PID || !h.Started.IsZero() && !h.Started.Equal(started) {
		clearHeld(socket, pane)
		return nil
	}
	return &h
}

func clearHeld(socket, pane string) { os.Remove(heldPath(socket, pane)) }

// The line drive last entered in a pane, kept after its turn began: a CLI
// puts the prompt of a turn stopped early back into its input box, and only
// this record tells that text from a user's draft.
func sentPath(socket, pane string) string {
	return filepath.Join(driveDir(), "sent-"+paneKey(socket, pane)+".json")
}

func saveSent(socket, pane string, h held) {
	h.Stage, h.Box = "sent", ""
	if b, err := json.Marshal(h); err == nil && os.MkdirAll(driveDir(), 0o700) == nil {
		_ = writeAtomicMode(sentPath(socket, pane), b, 0o600)
	}
}

func clearSent(socket, pane string) { os.Remove(sentPath(socket, pane)) }

// loadSent is the line drive last entered for the CLI that still runs in
// the pane; one of another process is dropped.
func loadSent(socket, pane string) *held {
	b, err := os.ReadFile(sentPath(socket, pane))
	if err != nil {
		return nil
	}
	var h held
	_ = json.Unmarshal(b, &h)
	pid, started, ok := paneToolProc(socket, pane, h.Tool)
	if !ok || h.PID == 0 || pid != h.PID || !h.Started.Equal(started) || h.Line == "" {
		clearSent(socket, pane)
		return nil
	}
	return &h
}

// afterCancel looks at the input box once a turn was stopped. A CLI puts
// the prompt of a turn stopped before any output back into the box. When
// that text reads back exactly the line drive entered for that turn (own),
// and the box was empty before the cancel, it is taken out with the guarded
// removal, so the next prompt is not refused as a draft. Any other text is
// left as it is. The note says what the box holds.
func afterCancel(socket, pane, tool, target string, rec *held, own, emptyBefore bool) string {
	restored := false
	for end := time.Now().Add(2 * time.Second); !restored && time.Now().Before(end); time.Sleep(drivePoll) {
		empty, known := boxEmpty(socket, pane, tool)
		restored = known && !empty
	}
	if !restored {
		clearSent(socket, pane)
		return ""
	}
	if rec == nil || !own || !emptyBefore || !exactLine(tool, paneScreen(socket, pane), rec.Line) {
		return fmt.Sprintf("the input box holds text that is not proven to be the stopped turn's prompt; it was left as it was (sunstack peek %s shows it)", pane)
	}
	sent, empty := takeOut(socket, pane, tool, rec.Line, rec.PID, rec.Started)
	if empty {
		clearSent(socket, pane)
		return "the CLI put the turn's prompt back into the input box; it was taken out and the box is empty"
	}
	// Still drive's own line: the next call says so, and --resume removes it.
	h := *rec
	h.Target, h.Stage, h.Cancelled, h.Socket, h.Since = target, "typed", true, socket, time.Now().UTC()
	_ = saveHeld(socket, pane, h)
	if sent {
		return fmt.Sprintf("the CLI put the turn's prompt back into the input box; its removal was sent but the box could not be confirmed empty: sunstack drive %s --resume tries again", target)
	}
	return fmt.Sprintf("the CLI put the turn's prompt back into the input box; it stays there, recorded as drive's own: sunstack drive %s --resume takes it out", target)
}

// holdOnBlock records a prompt a block stopped and names the next step.
func holdOnBlock(err error, socket, pane, tool, target string, h held) {
	e, ok := err.(*Error)
	if !ok || e.Reason != "blocked" {
		return
	}
	if old := loadHeld(socket, pane); old != nil {
		h.Since = old.Since
		if h.Stage == "sent" && old.Line != "" && h.Line == "" {
			h.Text, h.Line = old.Text, old.Line
		}
	}
	if h.Since.IsZero() {
		h.Since = time.Now().UTC()
	}
	h.Target, h.Tool = target, tool
	pid, started, ok := paneToolProc(socket, pane, tool)
	if h.PID == 0 {
		h.PID, h.Started, h.Socket = pid, started, socket
	}
	h.Box = e.typedBox
	if !ok || h.PID != pid || !h.Started.Equal(started) || saveHeld(socket, pane, h) != nil {
		e.Msg += fmt.Sprintf(" (resume state not saved, Enter pressed: %t; inspect pane %s before proceeding)", h.Stage == "sent", pane)
		return
	}
	e.Msg += fmt.Sprintf(" (sunstack attach %s goes there); once it is answered: sunstack drive %s --resume", target, target)
}

func saveHeld(socket, pane string, h held) error {
	if err := os.MkdirAll(driveDir(), 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(h)
	if err != nil {
		return err
	}
	return publishFile(heldPath(socket, pane), b, 0600, true)
}

// Compare against the recorded line one row at a time. A wrap can hide
// one word separator or split a token. Never collapse spaces inside a row.
func exactLine(tool, screen, line string) bool {
	rows := strings.Split(strings.ReplaceAll(screen, "\r", ""), "\n")
	start, end, ok := composerRows(tool, rows)
	if !ok || line == "" || line != strings.TrimSpace(line) {
		return false
	}
	mark := cliOf(tool).screen.mark(rows[start])
	// capture-pane -J preserves right-side padding, even on the final
	// row. A repaint may clear only part of the row. The recorded line
	// cannot end in space, and the pre-typing draft check is separate.
	for i := start; i < end; i++ {
		row := strings.TrimRight(rows[i], " ")
		if i == start {
			row = strings.TrimLeft(row, " ")
			if cliOf(tool).screen.hardSpace && strings.HasPrefix(row, mark+"\u00a0") {
				row = strings.TrimPrefix(row, mark+"\u00a0")
			} else {
				row, ok = strings.CutPrefix(row, mark+" ")
			}
		} else {
			row, ok = strings.CutPrefix(row, "  ")
		}
		if !ok || strings.TrimSpace(row) == "" {
			return false
		}
		line, ok = strings.CutPrefix(line, row)
		if !ok {
			return false
		}
		if i+1 < end && !strings.HasSuffix(row, " ") && !strings.HasPrefix(line, "  ") {
			line = strings.TrimPrefix(line, " ")
		}
	}
	return line == ""
}

func unchangedBox(tool, screen string, h *held) bool {
	return exactLine(tool, screen, h.Line) && boxReady(tool, screen) &&
		(h.Stage == "pending" || h.Box != "" && h.Box == composerText(tool, screen))
}

func uncertainEnter(pane string) *Error {
	return fail(ExitWait, "unconfirmed", "Enter was already attempted in pane %s. The recorded line is still visible. Check the session before sending anything else", pane)
}

func unverifiedLine(pane, target string) *Error {
	return fail(ExitFail, "not_accepted", "could not verify the line drive typed in pane %s. Enter was not pressed. The line is recorded. Retry the same prompt or use sunstack drive %s --resume once the box is visible", pane, target)
}

// A previously verified line changed in a readable composer. Treat it as
// a draft. A missing or rearranged composer may just be mid-redraw.
func changedLine(pane, target, screen string, h *held) *Error {
	if !boxReady(h.Tool, screen) || exactLine(h.Tool, screen, h.Line) {
		return unverifiedLine(pane, target)
	}
	return fail(ExitClaim, "draft", "the input in pane %s differs from drive's recorded line. Left the draft untouched and did not press Enter", pane)
}

// Save the attempt before Enter so an uncertain delivery cannot be retried.
func markEntering(socket, pane string, h *held, screen string) error {
	if current := loadHeld(socket, pane); current == nil || *current != *h {
		return fail(ExitClaim, "changed", "the recorded prompt or process changed. Enter was not pressed")
	}
	// The generated path alone cannot prove the saved brief is unchanged.
	if h.Text != "" && h.Line != h.Text {
		path := strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(h.Line, "Read the file "), "Read @"), " and follow the instructions in it.")
		if filepath.Dir(path) != driveDir() {
			return fail(ExitClaim, "changed", "unexpected prompt file. Enter was not pressed")
		}
		data, err := os.ReadFile(path)
		if err != nil || string(data) != strings.TrimRight(h.Text, "\n")+"\n" {
			return fail(ExitClaim, "changed", "the recorded prompt file is missing or changed. Enter was not pressed")
		}
	}
	before := *h
	h.Stage = "sent"
	if err := saveHeld(socket, pane, *h); err != nil {
		return fail(ExitFail, "fs", "could not save the resume transition. Enter was not pressed: %v", err)
	}
	// Process checks and the durable write can take time. Re-read the
	// composer immediately before handing control to pressEnter.
	last := paneScreen(socket, pane)
	if !unchangedBox(h.Tool, last, &before) || composerText(h.Tool, last) != composerText(h.Tool, screen) {
		*h = before
		if err := saveHeld(socket, pane, before); err != nil {
			return fail(ExitFail, "fs", "input changed and recovery could not be saved. Enter was not pressed: %v", err)
		}
		return changedLine(pane, h.Target, last, h)
	}
	return nil
}

// blockedScreen reports whether the screen waits for the user: a trust
// screen, or a menu or an approval prompt where the input box would be.
func blockedScreen(tool, screen string) bool {
	return trustTitle(tool, screen) || paneWaits(tool, screen)
}

// waitUnblocked waits until the pane no longer waits for the user. It
// answers a trust screen as the user chose (prompts), and never presses a
// key on anything else.
func waitUnblocked(socket, pane, tool string, d time.Duration, since time.Time) error {
	inTeam := paneInTeam(socket, pane)
	deadline := time.Now().Add(d)
	for {
		screen := paneScreen(socket, pane)
		if screen == "" {
			return fail(ExitFail, "no_pane", "could not read tmux pane %s", pane)
		}
		if runs, known := paneTool(socket, pane, tool); known && !runs {
			return exitedErr(pane, tool)
		}
		if trustTitle(tool, screen) {
			if got := AnswerTrust(socket, pane, tool, inTeam, true); strings.HasPrefix(got, "answered") {
				continue
			}
		}
		if !blockedScreen(tool, screen) {
			return nil
		}
		if time.Now().After(deadline) {
			e := fail(ExitWait, "still_blocked", "the session in pane %s still waits for an answer (blocked for %s); remind the user, then run this again", pane, time.Since(since).Round(time.Second))
			e.Stdout = maskTokens(strings.Join(screenTail(screen, 15), "\n")) + "\n"
			return e
		}
		time.Sleep(blockPoll)
	}
}

// resumeDrive goes on from a held prompt once the user has answered the
// block: it sends a prompt that was not typed, presses Enter on one that
// waits in the box, or follows the turn of one that was sent.
func resumeDrive(p *Project, o DriveOptions, res *DriveResult, socket, pane, tool string) (*DriveResult, error) {
	h := loadHeld(socket, pane)
	since := time.Now()
	if h != nil {
		since = h.Since
	}
	wait := o.Timeout
	if wait <= 0 {
		wait = blockWait
	}
	if err := waitUnblocked(socket, pane, tool, wait, since); err != nil {
		return nil, err
	}
	next := o
	next.Resume, next.Timeout = false, 0
	switch {
	case h != nil && h.Cancelled:
		// The prompt of a stopped turn: taken out, never entered again.
		if _, empty := takeOut(socket, pane, tool, h.Line, h.PID, h.Started); !empty {
			return nil, changedLine(pane, o.Target, paneScreen(socket, pane), h)
		}
		clearHeld(socket, pane)
		clearSent(socket, pane)
		res.Status, res.Note = "removed", "the stopped turn's prompt was taken out of the input box"
		return res, nil
	case h != nil && h.Command:
		if h.Stage == "sent" && exactLine(tool, paneScreen(socket, pane), h.Line) {
			return nil, uncertainEnter(pane)
		}
		res.Status, res.Command = "sent", true
		if h.Stage == "sent" {
			clearHeld(socket, pane)
			return res, nil
		}
		unlock, err := LockDirOnce(filepath.Join(Home(), "locks", "drive-"+paneKey(socket, pane)))
		if err != nil {
			return nil, err
		}
		res.Status, res.Note, err = sendCommand(socket, pane, tool, h.Text, o.Target, true)
		unlock()
		return res, err
	case h == nil || h.Stage == "sent" || h.Line == "":
		if h != nil && h.Stage == "sent" && exactLine(tool, paneScreen(socket, pane), h.Line) {
			return nil, uncertainEnter(pane)
		}
		if h != nil {
			clearHeld(socket, pane)
		}
		next.Wait = true
		return Drive(p, next)
	case h.Stage == "held":
		clearHeld(socket, pane)
		next.Text = h.Text
		return Drive(p, next)
	}
	unlock, err := LockDirOnce(filepath.Join(Home(), "locks", "drive-"+paneKey(socket, pane)))
	if err != nil {
		return nil, err
	}
	tr, note, err := enterHeld(socket, pane, o.Target, h)
	unlock()
	res.Note = note
	if err != nil {
		return res, err
	}
	if !checkNudge(h.Line) {
		hostEvent("drive")
		o.Driver.drove(tr, socket, pane)
	}
	r, err := finish(res, tr, socket, pane, o.Target, driveTimeout)
	holdOnBlock(err, socket, pane, tool, o.Target, held{Stage: "sent"})
	return r, err
}

// keepTyped puts the record of a line whose Enter tmux refused back to
// typed: it was certainly not sent, so --resume may press Enter.
func keepTyped(err error, socket, pane string, h *held) {
	if viewerRefused(err, pane, "") != nil {
		h.Stage = "typed"
		_ = saveHeld(socket, pane, *h)
	}
}

// enterHeld is shared by an identical retry and --resume, under the pane
// lock. Never type the line again or remove any characters from the box.
func enterHeld(socket, pane, target string, h *held) (*transcript, string, error) {
	if err := RefuseGrantReply(h.Line); err != nil {
		return nil, "", err // typed there by an older sunstack
	}
	tool := h.Tool
	screen := paneScreen(socket, pane)
	if !unchangedBox(tool, screen, h) {
		return nil, "", changedLine(pane, target, screen, h)
	}
	tr := &transcript{tool: tool, path: paneTranscript(socket, pane, tool)}
	if err := tr.recent(); err != nil {
		return nil, "", err
	}
	tr.settle(socket, pane)
	if tr.started && !tr.ended {
		return nil, "", fail(ExitClaim, "busy", "the session is in a turn. Nothing sent")
	}
	inTeam := paneInTeam(socket, pane)
	last := paneScreen(socket, pane)
	if !unchangedBox(tool, last, h) || composerText(tool, last) != composerText(tool, screen) {
		return nil, "", changedLine(pane, target, last, h)
	}
	if err := markEntering(socket, pane, h, last); err != nil {
		return nil, "", err
	}
	tr, note, err := pressEnter(socket, pane, tool, h.Line, target, inTeam, "", tr)
	keepTyped(err, socket, pane, h)
	if err != nil {
		holdOnBlock(err, socket, pane, tool, target, *h)
	} else {
		clearHeld(socket, pane)
	}
	return tr, note, err
}

// WaitReady is sunstack wait: it waits until a session no longer waits for
// the user and shows its input box. It types nothing, so it also looks at
// agent sessions.
func WaitReady(p *Project, target string, d time.Duration, callerPane, callerSocket string) (string, error) {
	pane, socket, tool, err := driveTarget(p, DriveOptions{Target: target, AllowAgent: true, Pane: callerPane, Socket: callerSocket})
	if err != nil {
		return "", err
	}
	if d <= 0 {
		d = blockWait
	}
	since := time.Now()
	if h := loadHeld(socket, pane); h != nil {
		since = h.Since
	}
	deadline := time.Now().Add(d)
	for {
		left := time.Until(deadline)
		if left <= 0 {
			left = time.Millisecond
		}
		if err := waitUnblocked(socket, pane, tool, left, since); err != nil {
			return pane, err
		}
		if ReadyForInput(tool, paneScreen(socket, pane)) {
			return pane, nil
		}
		if time.Now().After(deadline) {
			return pane, fail(ExitWait, "timeout", "the session in pane %s shows no input box after %s (still starting?): sunstack peek %s shows the pane", pane, d.Round(time.Second), pane)
		}
		time.Sleep(blockPoll)
	}
}
