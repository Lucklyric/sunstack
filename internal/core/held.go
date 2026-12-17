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
// it got: held (not typed), typed (in the input box behind the block), sent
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
	PID int `json:"pid"`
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
	if pid, _, ok := paneToolProc(socket, pane, h.Tool); !ok || h.PID == 0 || pid != h.PID {
		clearHeld(socket, pane)
		return nil
	}
	return &h
}

func clearHeld(socket, pane string) { os.Remove(heldPath(socket, pane)) }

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
	pid, _, ok := paneToolProc(socket, pane, tool)
	h.PID, h.Box = pid, e.typedBox
	if !ok || saveHeld(socket, pane, h) != nil {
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

func unchangedBox(tool, screen string, h *held) bool {
	got, ok := inputText(tool, screen)
	return ok && got == squash(h.Line) && h.Box != "" && h.Box == composerText(tool, screen) && !leadingSpace(tool, screen) && boxReady(tool, screen)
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
	case h == nil || h.Stage == "sent" || h.Line == "":
		clearHeld(socket, pane)
		next.Wait = true
		return Drive(p, next)
	case h.Stage == "held":
		clearHeld(socket, pane)
		next.Text = h.Text
		return Drive(p, next)
	}
	// typed: the line waits in the input box; only Enter is left.
	unlock, err := LockDirOnce(filepath.Join(Home(), "locks", "drive-"+paneKey(socket, pane)))
	if err != nil {
		return nil, err
	}
	if current := loadHeld(socket, pane); current == nil || *current != *h {
		unlock()
		return nil, fail(ExitClaim, "changed", "the held prompt changed while waiting; nothing sent")
	}
	screen := paneScreen(socket, pane)
	if !unchangedBox(tool, screen, h) {
		clearHeld(socket, pane)
		unlock()
		return nil, fail(ExitClaim, "draft", "the input box of pane %s changed; nothing was sent%s", pane, captureBox(socket, pane, tool).save())
	}
	tr := &transcript{tool: tool, path: paneTranscript(socket, pane, tool)}
	if err := tr.recent(); err != nil {
		unlock()
		return nil, err
	}
	if tr.started && !tr.ended {
		unlock()
		return nil, fail(ExitClaim, "busy", "the session is in a turn; nothing was sent")
	}
	if !unchangedBox(tool, paneScreen(socket, pane), h) {
		clearHeld(socket, pane)
		unlock()
		return nil, fail(ExitClaim, "draft", "the input box changed before Enter; nothing was sent")
	}
	// Record the attempt before Enter. A crash or uncertain delivery must
	// never cause a second resume to press Enter on the same prompt.
	h.Stage = "sent"
	if err := saveHeld(socket, pane, *h); err != nil {
		unlock()
		return nil, fail(ExitFail, "fs", "could not save the resume transition; Enter was not pressed: %v", err)
	}
	tr, note, err := pressEnter(socket, pane, tool, h.Line, o.Target, paneInTeam(socket, pane), "", tr)
	unlock()
	res.Note = note
	if err != nil {
		holdOnBlock(err, socket, pane, tool, o.Target, held{Stage: "sent", Text: h.Text, Line: h.Line})
		return res, err
	}
	if !checkNudge(h.Line) {
		hostEvent("drive")
		o.Driver.drove(tr, socket, pane)
	}
	clearHeld(socket, pane)
	r, err := finish(res, tr, socket, pane, o.Target, driveTimeout)
	holdOnBlock(err, socket, pane, tool, o.Target, held{Stage: "sent"})
	return r, err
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
