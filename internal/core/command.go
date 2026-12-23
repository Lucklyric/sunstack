package core

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"
)

// Sending a built-in slash command (drive --command). A command such as
// /rename demo starts no model turn and may open a dialog, so nothing is
// read from the transcript: the line is typed as it is, read back, entered
// once, and the screen says how it went. Every check an ordinary prompt
// passes before Enter applies here too.

var (
	// commandAccept is how long the line may stay in the input box after Enter.
	commandAccept = 10 * time.Second
	// commandSettle is how long the screen is watched for a dialog after the
	// line left the input box.
	commandSettle = 1500 * time.Millisecond
	// commandTurnWait is how long the session is watched for a turn that
	// the command started.
	commandTurnWait = 3 * time.Second
)

var commandRe = regexp.MustCompile(`^/[A-Za-z][^\s]*( \S+)*$`)

// validCommand reports whether line is one slash command line that can be
// typed as it is: a short single line with single spaces, no character
// that opens another popup, and nothing a screen check reads as a menu.
func validCommand(line string) bool {
	if !commandRe.MatchString(line) || len([]rune(line)) > 160 || strings.ContainsAny(line, "@$\\") || hasDialog(line) {
		return false
	}
	for _, r := range line {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

var popupRow = regexp.MustCompile(`^\s*[›»❯]\s+(/\S+)(?:\s+\(([^()\s]+)\))?`)

// highlighted is the command the completion popup above the input box runs
// on Enter: its name and its alias, if it shows one. ok is false with no
// highlighted row. The popup is the block of rows directly above the box.
func highlighted(tool, screen string) (name, alias string, ok bool) {
	lines := strings.Split(strings.ReplaceAll(screen, "\r", ""), "\n")
	start, _, found := composerRows(tool, lines)
	if !found {
		return "", "", false
	}
	i := start - 1
	if i >= 0 && strings.HasPrefix(strings.TrimSpace(lines[i]), "─") {
		i-- // the box's top border
	}
	for ; i >= 0 && strings.TrimSpace(lines[i]) != ""; i-- {
		if m := popupRow.FindStringSubmatch(lines[i]); m != nil {
			return m[1], m[2], true
		}
	}
	return "", "", false
}

// takeOut removes the line this call typed into an empty input box, after a
// refusal before Enter: one Backspace per character, and only while the box
// reads back exactly that line with no dialog over it and the same process
// runs. sent says the Backspaces went out; empty says the box was then read
// empty again with the menu closed.
func takeOut(socket, pane, tool, line string, pid int, started time.Time) (sent, empty bool) {
	screen := paneScreen(socket, pane)
	p, s, ok := paneToolProc(socket, pane, tool)
	if !ok || p != pid || !s.Equal(started) || !exactLine(tool, screen, line) || !boxReady(tool, screen) {
		return false, false
	}
	if _, err := quickTmux(socket, "send-keys", "-t", pane, "-N", fmt.Sprint(len([]rune(line))), "BSpace"); err != nil {
		return true, false // the keys may have arrived
	}
	for i := 0; i < 10; i++ {
		time.Sleep(300 * time.Millisecond)
		if empty, known := boxEmpty(socket, pane, tool); !known || !empty {
			continue
		}
		screen = paneScreen(socket, pane)
		if _, _, menu := highlighted(tool, screen); !menu && ReadyForInput(tool, screen) {
			return true, checkBox(socket, pane, tool) == nil
		}
	}
	return true, false
}

// retract takes out the line this call typed after a refusal before Enter
// and says what the input box holds now. The recovery record goes only with
// a box proven empty. adopted: an earlier call typed the line, so it stays
// until --resume asks for it.
func retract(socket, pane, tool, line string, h held, adopted bool) (sent bool, left string) {
	empty := false
	if !adopted {
		sent, empty = takeOut(socket, pane, tool, line, h.PID, h.Started)
	}
	switch {
	case empty:
		clearHeld(socket, pane)
		return true, "nothing was left in the input box"
	case sent:
		return true, fmt.Sprintf("drive sent the removal of its own line but could not confirm the input box is empty: look at the pane (sunstack peek %s); while the line still shows, sunstack drive %s --resume tries the removal again", pane, h.Target)
	}
	return false, fmt.Sprintf("the line stays in the input box, recorded as drive's own: sunstack drive %s --resume takes it out", h.Target)
}

// sendCommand types one slash command line and presses Enter once. The
// caller holds the pane's drive lock. status is sent once the line left the
// input box and the box is back, or blocked (with an error holding the
// screen's last lines) when a menu or dialog shows afterwards.
func sendCommand(socket, pane, tool, line, target string, resume bool) (status, note string, err error) {
	if !validCommand(line) {
		return "", "", fail(ExitUsage, "usage", "--command takes one slash command line, such as /rename demo: it starts with /, has single spaces, at most 160 characters and none of @ $ \\")
	}
	h := held{Target: target, Tool: tool, Text: line, Line: line, Stage: "held", Command: true}
	typed := false
	if prev := loadHeld(socket, pane); prev != nil && prev.Tool == tool {
		screen := paneScreen(socket, pane)
		waiting := prev.Stage == "pending" || prev.Stage == "typed"
		switch {
		case prev.Stage == "sent" && exactLine(tool, screen, prev.Line):
			return "", "", uncertainEnter(pane)
		case waiting && prev.Command && prev.Text == line && unchangedBox(tool, screen, prev):
			h, typed = *prev, true // the same command, verified in the box: never typed again
		case waiting && exactLine(tool, screen, prev.Line):
			return "", "", fail(ExitClaim, "held_prompt", "pane %s holds a different line typed by drive. Nothing changed. Use sunstack drive %s --resume for that line", pane, target)
		}
	}
	if !typed {
		if note, err = waitBox(socket, pane, tool, paneInTeam(socket, pane)); err != nil {
			if e, ok := err.(*Error); ok && e.Reason == "blocked" && !strings.Contains(e.Msg, "nothing was sent") {
				e.Msg += "; nothing was sent"
			}
			return "", note, err
		}
		// A turn already running would queue the command behind it.
		if path := paneTranscript(socket, pane, tool); path != "" {
			tr := &transcript{tool: tool, path: path}
			if err := tr.recent(); err != nil {
				return "", note, err
			}
			tr.settle(socket, pane)
			tr.adopt(socket, pane)
			if tr.started && !tr.ended {
				return "", note, fail(ExitClaim, "busy", "the session in pane %s is in a turn; wait for it (sunstack drive %s --wait) or stop it (--cancel)", pane, target)
			}
		}
		pid, started, ok := paneToolProc(socket, pane, tool)
		if !ok {
			return "", note, fail(ExitFail, "changed", "cannot verify the process in pane %s. Nothing typed", pane)
		}
		if err := checkBox(socket, pane, tool); err != nil {
			return "", note, err
		}
		h.PID, h.Started, h.Socket, h.Since, h.Stage = pid, started, socket, time.Now().UTC(), "pending"
		if err := saveHeld(socket, pane, h); err != nil {
			return "", note, fail(ExitFail, "fs", "cannot save command recovery state. Nothing typed: %v", err)
		}
		if err := sendKeys(socket, pane, "-l", line); err != nil {
			if e := viewerRefused(err, pane, "nothing was typed"); e != nil {
				clearHeld(socket, pane)
				return "", note, e
			}
			return "", note, fail(ExitFail, "tmux", "could not confirm typing in pane %s. Enter was not pressed. Check the box before using --resume: %v", pane, err)
		}
		for i := 0; i < 10; i++ {
			time.Sleep(300 * time.Millisecond)
			if exactLine(tool, paneScreen(socket, pane), line) {
				break
			}
		}
	}
	screen := paneScreen(socket, pane)
	if !exactLine(tool, screen, line) {
		if leadingSpace(tool, screen) && boxReady(tool, screen) {
			return "", note, fail(ExitClaim, "draft", "pane %s contains additional whitespace. Left the draft untouched and did not press Enter", pane)
		}
		return "", note, unverifiedLine(pane, target)
	}
	if !boxReady(tool, screen) {
		e := fail(ExitWait, "blocked", "a menu or prompt opened in pane %s while typing; nothing was sent, and the command waits in the input box behind it", pane)
		e.Stdout = maskTokens(strings.Join(screenTail(screen, 15), "\n")) + "\n"
		e.typedBox = composerText(tool, screen)
		h.Stage = "typed"
		holdOnBlock(e, socket, pane, tool, target, h)
		return "", note, e
	}
	// Enter runs the row the completion popup highlights. It must be the
	// command that was typed, by its name or its alias.
	word, _, _ := strings.Cut(line, " ")
	if name, alias, ok := highlighted(tool, screen); ok && name != word && (alias == "" || "/"+alias != word) {
		// --resume may take out the line an earlier call recorded as typed.
		_, left := retract(socket, pane, tool, line, h, typed && !resume)
		return "", note, fail(ExitClaim, "not_exact", "the completion menu in pane %s would run %s, not %s. Enter was not pressed, and %s. Send the command by its full name", pane, name, word, left)
	}
	if err := markEntering(socket, pane, &h, screen); err != nil {
		// A box that changed is a draft now: never touched.
		if e, ok := err.(*Error); ok && e.Reason != "draft" {
			if sent, left := retract(socket, pane, tool, line, h, typed); sent {
				e.Msg += "; " + left
			}
		}
		return "", note, err
	}
	if err := sendKeys(socket, pane, "Enter"); err != nil {
		if e := viewerRefused(err, pane, "the command waits in the input box and Enter was not pressed (sunstack drive "+target+" --resume takes it out)"); e != nil {
			keepTyped(err, socket, pane, &h)
			return "", note, e
		}
		return "", note, fail(ExitFail, "tmux", "could not press Enter in pane %s: %v", pane, err)
	}
	want := squash(line)
	for sent := time.Now(); ; time.Sleep(drivePoll) {
		screen = paneScreen(socket, pane)
		if got, ok := inputText(tool, screen); !ok || got != want {
			break
		}
		if time.Since(sent) > commandAccept {
			// No proof either way: never reported as not sent, never sent again.
			return "", note, fail(ExitWait, "unconfirmed", "the command still shows in the input box of pane %s after %s, but it may already have run; look at the session (sunstack peek %s) before anything is sent again", pane, commandAccept, pane)
		}
	}
	// The line left the box: the command ran. Its outcome is on the screen,
	// so no record is left for --resume to act on.
	clearHeld(socket, pane)
	saveSent(socket, pane, h)
	if tool == "codex" && word != "/rename" {
		// A command may have changed the window's thread (/new, /resume), so
		// the thread a prompt proved is no longer evidence. /rename, which
		// Sunstack types itself, keeps the thread.
		os.Remove(threadBindPath(socket, pane))
	}
	for left := time.Now(); ; time.Sleep(drivePoll) {
		screen = paneScreen(socket, pane)
		if blockedScreen(tool, screen) {
			break
		}
		if time.Since(left) > commandSettle {
			if ReadyForInput(tool, screen) {
				return "sent", note, nil
			}
			break
		}
	}
	e := fail(ExitWait, "blocked", "the command was sent, and pane %s now shows a menu or dialog (or no input box); answer it there (sunstack attach %s). Do not send the command again", pane, target)
	e.Stdout = maskTokens(strings.Join(screenTail(screen, 15), "\n")) + "\n"
	return "blocked", note, e
}
