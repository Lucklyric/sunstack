package core

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Typing /rename into the caller's own pane (sunstack name --retitle). The
// session is in a turn while it runs the command, so a detached copy of
// sunstack waits for that turn to end and then types the one line.

const (
	retitleWait = 2 * time.Minute
	retitlePoll = 500 * time.Millisecond
)

// OwnPane proves that pane is session sid's own, from a fresh look, and
// returns the session as it runs there, or why Sunstack may not type there.
func OwnPane(sid, pane, socket, title string) (*HostSession, error) {
	if !validCommand("/rename " + title) {
		return nil, fail(ExitUsage, "usage", "the title holds a character that cannot be typed as it is")
	}
	d, err := SessionRead(sid, false, true)
	if err != nil {
		return nil, err
	}
	if pane == "" || d.Pane != pane || d.Reach != "now" || d.live == nil || !sameSocket(d.live.socket, socket) {
		return nil, fail(ExitFail, "pane_not_proven", "no tmux pane is proven to be this session's")
	}
	return d.live, nil
}

// TypeOwnTitle waits until session sid's turn is over and its pane shows an
// empty input box, then types /rename <title> and presses Enter, once, with
// the checks of drive --command. pane, socket and pid (the CLI) come from
// the command that proved them: this step runs apart from the CLI and could
// not find them. It proves the session there again right before it types.
// It types nothing over a draft, a menu or an approval prompt, when the CLI
// changed, once wanted says the name is no longer that title, or after
// retitleWait. The next sunstack next shows the line again when it was not
// typed.
func TypeOwnTitle(sid, pane, socket, tool, title string, pid int, wanted func() bool) {
	_, started, ok := paneToolProc(socket, pane, tool)
	driveTrace("%s: retitle waits for the turn of process %d to end, CLI found %v", pane, pid, ok)
	if !ok || os.MkdirAll(filepath.Join(Home(), "locks"), 0o700) != nil {
		return
	}
	path := "" // the session's record, once proven
	proven := func() bool {
		s, err := OwnPane(sid, pane, socket, title)
		if err != nil || s.PID != pid || s.Transcript == "" {
			driveTrace("%s: retitle has no proof of the pane now: %v", pane, err)
			return false
		}
		path = s.Transcript
		return true
	}
	for end := time.Now().Add(retitleWait); time.Now().Before(end); time.Sleep(retitlePoll) {
		if p, s, ok := paneToolProc(socket, pane, tool); !ok || p != pid || !s.Equal(started) || !wanted() {
			driveTrace("%s: retitle gives up: the CLI or the name changed (CLI found %v)", pane, ok)
			return
		}
		if screen := paneScreen(socket, pane); !CLIReady(tool, screen) || hasMenu(screen) || checkBox(socket, pane, tool) != nil {
			continue
		}
		if path == "" && !proven() {
			continue
		}
		tr := &transcript{tool: tool, path: path}
		if tr.recent() != nil {
			continue
		}
		tr.settle(socket, pane)
		tr.adopt(socket, pane)
		if tr.started && !tr.ended {
			continue
		}
		if was := path; !proven() || path != was {
			continue
		}
		unlock, err := LockDirOnce(filepath.Join(Home(), "locks", "drive-"+paneKey(socket, pane)))
		if err != nil {
			continue
		}
		_, _, err = sendCommand(socket, pane, tool, "/rename "+title, pane, false)
		driveTrace("%s: retitle typed its line: %v", pane, err)
		untouched := loadHeld(socket, pane) == nil // no key of this line went out
		unlock()
		var e *Error
		if errors.As(err, &e) && untouched && (e.Reason == "draft" || e.Reason == "busy" || e.Reason == "blocked") {
			continue // the user was faster: wait on
		}
		return
	}
}

// FolderSlug is the project part of the title of a session that works as no
// agent in dir.
func FolderSlug(dir string) string { return folderSlug(dir) }

// OwnTitle reports whether title is <project>/<label>, with a label
// Sunstack takes.
func OwnTitle(project, title string) bool {
	label, ok := strings.CutPrefix(title, project+"/")
	return ok && ValidLabel(label)
}
