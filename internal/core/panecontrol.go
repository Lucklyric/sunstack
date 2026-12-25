package core

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"unicode"
)

// A terminal of one pane is a client of tmux's control mode: tmux writes
// what the pane's program writes, and takes commands. It has no size of its
// own, brings nothing to the front and shows no window.

// Control is that client, on the session that has the pane. The pane itself
// must not be the target: attach would make it the active one.
func (v *ViewPane) Control() (*exec.Cmd, error) {
	if err := RequireTmux("a terminal of one pane"); err != nil {
		return nil, err
	}
	cmd := exec.Command("tmux", TmuxArgs(v.Socket, "-C", "attach-session", "-f", "ignore-size", "-t", v.Session)...)
	cmd.Env = append(withoutTMUX(os.Environ()), "TERM=xterm-256color")
	return cmd, nil
}

// ownLine is ownMark for a command line of control mode.
func ownLine(args ...string) string {
	line := strings.Join(args, " ")
	for _, a := range ownMark(args) {
		if strings.HasPrefix(a, "#") {
			a = "'" + a + "'"
		}
		line += " " + a
	}
	return line
}

// KeysLine is the command that types p into the pane, byte by byte.
func (v *ViewPane) KeysLine(p []byte) string {
	args := []string{"send-keys", "-H", "-t", v.Pane}
	for _, c := range p {
		args = append(args, fmt.Sprintf("%x", c))
	}
	return ownLine(args...)
}

// pasted is a text without control characters but tab and line end. One of
// them could say that the paste is over, and the line ends after it would
// submit.
func pasted(p []byte) []byte {
	s := strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(strings.ToValidUTF8(string(p), ""))
	return []byte(strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, s))
}

// PasteLines are the commands that paste p. tmux knows whether the program
// wants to be told of a paste, so that its line ends do not submit it.
func (v *ViewPane) PasteLines(p []byte) (lines []string) {
	p = pasted(p)
	name := "sunstack-" + NewToken()
	for more := ""; len(p) > 0; more = "-a " {
		n := min(len(p), 4000)
		var b strings.Builder
		for _, c := range p[:n] {
			fmt.Fprintf(&b, "\\%03o", c)
		}
		lines = append(lines, "set-buffer "+more+"-b "+name+` "`+b.String()+`"`)
		p = p[n:]
	}
	if lines != nil {
		lines = append(lines, ownLine("paste-buffer", "-p", "-d", "-b", name, "-t", v.Pane))
	}
	return lines
}
