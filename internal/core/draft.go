package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Only the composer, with its SGR codes. Coordinates are zero-based pane cells.
type draftBox struct {
	Tool, Pane  string
	Start, X, Y int
	Rows        string
	Truncated   bool
	empty       bool
}

func checkBox(socket, pane, tool string) *Error {
	b := readBox(socket, pane, tool)
	if b == nil {
		return fail(ExitFail, "not_accepted", "could not read the input box of pane %s; nothing was sent", pane)
	}
	if b.empty {
		// The styled capture trims trailing spaces. When the cursor is
		// elsewhere, check the space-preserving capture before typing.
		if b.X == 2 && b.Y == b.Start {
			return nil
		}
		switch strings.TrimSpace(sgrRe.ReplaceAllString(b.Rows, "")) {
		case "›", "»", "❯":
		default:
			return nil // styled placeholder
		}
		screen := paneScreen(socket, pane)
		text, ok := inputText(tool, screen)
		if !ok {
			return fail(ExitFail, "not_accepted", "could not recheck the input box of pane %s. Nothing typed", pane)
		}
		if text == "" && !leadingSpace(tool, screen) {
			return nil
		}
	}
	// A line drive typed and did not enter is drive's own, not a draft.
	if h := loadHeld(socket, pane); h != nil && h.Tool == tool && (h.Stage == "pending" || h.Stage == "typed") && exactLine(tool, paneScreen(socket, pane), h.Line) {
		return fail(ExitClaim, "held_prompt", "the input box of pane %s holds a line drive typed and did not enter; it was left as it was and nothing was sent. sunstack drive %s --resume goes on with it: it enters a held prompt and takes a refused command line out", pane, h.Target)
	}
	return fail(ExitClaim, "draft", "the input box of pane %s holds a draft; it was left as it was and nothing was sent%s", pane, b.save())
}

// save keeps five private captures. Only a basename goes in a diagnostic.
// Bound the input before JSON escaping, including control codes.
func (b *draftBox) save() string {
	if b == nil {
		return ""
	}
	dir := filepath.Join(Home(), "log")
	unlock, err := LockDirOnce(filepath.Join(dir, "draft.lock"))
	if err != nil {
		return ""
	}
	defer unlock()
	if len(b.Rows) > 2048 {
		b.Rows, b.Truncated = b.Rows[:2048], true
	}
	data, err := json.Marshal(b)
	if err != nil || len(data) > 16<<10 {
		return ""
	}
	name := "draft-" + time.Now().UTC().Format("20060102-150405.000000000") + ".json"
	if writeAtomicMode(filepath.Join(dir, name), data, 0600) != nil {
		return ""
	}
	files, _ := filepath.Glob(filepath.Join(dir, "draft-????????-??????.?????????.json"))
	for len(files) > 5 {
		_ = os.Remove(files[0])
		files = files[1:]
	}
	return " (Sunstack log: " + name + ")"
}
