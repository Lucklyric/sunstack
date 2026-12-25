package core

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// The options of a reply in the tmux popup: the user chooses one, and it is
// written into the session's input box as the user's own draft. Enter is
// never pressed. Unlike what drive types it is recorded nowhere as
// Sunstack's (held, sent): nothing later may enter it or take it out.

func init() { OpClasses["option"] = "types" }

// OfferedOption is an option with the name to choose it by, which holds only
// for this very list, and why it cannot be typed.
type OfferedOption struct {
	ReplyOption
	ID  string `json:"id"`
	Why string `json:"why,omitempty"`
}

// OfferedOptions are the options that the last reply of a session on this
// host ends with.
func OfferedOptions(sid string) []OfferedOption {
	path, tool := findTranscript(sid)
	if path == "" {
		return nil
	}
	return offered(OptionsOf(ChatTurns(path, tool, 1)))
}

func offered(all []ReplyOption) (out []OfferedOption) {
	sum := sha256.New()
	for _, o := range all {
		sum.Write([]byte(o.Text + "\n"))
	}
	of := hex.EncodeToString(sum.Sum(nil))[:16]
	for i, o := range all {
		x := OfferedOption{ReplyOption: o, ID: of + "-" + strconv.Itoa(i+1)}
		if !plainPrompt(o.Text) || RefuseGrantReply(o.Text) != nil {
			x.Why = "This option has characters or words that the CLI could take as its own: type the answer there"
		}
		out = append(out, x)
	}
	return out
}

// WriteOption writes the option id into the input box of a pane, for the
// user alone. It changes nothing unless the pane runs that session, which is
// idle with an empty box and still offers this list.
func WriteOption(pane, sid, id string) (err error) {
	if err := TerminalOnly("writing an option"); err != nil {
		return err
	}
	if !strings.HasPrefix(pane, "%") || !IsSessionID(sid) || id == "" {
		return fail(ExitUsage, "usage", "name the pane, its session and the option")
	}
	host := localHostName()
	line := NewOpInfo("user").Begin("here", NewMessageID("user"), host, host, "option", sid)
	line.Pane = pane
	if err := RecordOp(line); err != nil {
		return err
	}
	defer func() { EndOp(line, err) }()

	socket, _ := DefaultSocket()
	unlock, err := LockDirOnce(filepath.Join(Home(), "locks", "drive-"+paneKey(socket, pane)))
	if err != nil {
		return fail(ExitClaim, "busy", "Something else is being typed there now")
	}
	defer unlock()
	tool, path, err := sessionInPane(socket, pane, sid)
	if err != nil {
		return err
	}
	if path == "" {
		return fail(ExitClaim, "changed", "Its options changed")
	}
	tr := &transcript{tool: tool, path: path}
	if err := tr.recent(); err != nil {
		return err
	}
	tr.settle(socket, pane)
	tr.adopt(socket, pane)
	if tr.started && !tr.ended {
		return fail(ExitClaim, "busy", "It is working now")
	}
	if !ReadyForInput(tool, paneScreen(socket, pane)) {
		return fail(ExitWait, "blocked", "It shows a question or a menu, or no input box")
	}
	text := ""
	for _, o := range offered(OptionsOf(ChatTurns(path, tool, 1))) {
		if o.ID == id {
			if text = o.Text; o.Why != "" {
				return fail(ExitUsage, "usage", "%s", o.Why)
			}
		}
	}
	if text == "" {
		return fail(ExitClaim, "changed", "Its options changed")
	}
	// drive --resume enters a line it once typed, when the box shows just that.
	if h := loadHeld(socket, pane); h != nil && (h.Line == text || h.Text == text) {
		return fail(ExitClaim, "held_prompt", "Sunstack tried to send this one before and has not finished: type the answer there")
	}
	pid, started, ok := paneToolProc(socket, pane, tool)
	if !ok {
		return fail(ExitFail, "changed", "It cannot be told what runs there")
	}
	if e := checkBox(socket, pane, tool); e != nil {
		if e.Reason == "draft" {
			return fail(ExitClaim, "draft", "Its input box already has text")
		}
		return fail(e.Code, e.Reason, "Its input box cannot be read")
	}
	if p, s, ok := paneToolProc(socket, pane, tool); !ok || p != pid || !s.Equal(started) {
		return fail(ExitFail, "changed", "Another session runs there now")
	}
	if err := sendKeys(socket, pane, "-l", text); err != nil {
		var e *Error
		if errors.As(err, &e) {
			return e
		}
		return fail(ExitFail, "tmux", "tmux did not say whether it was written: look there")
	}
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		if exactLine(tool, paneScreen(socket, pane), text) {
			return nil
		}
	}
	return fail(ExitWait, "unconfirmed", "It was written, but does not show there as it should: look there. Enter was not pressed")
}
