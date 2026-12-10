package core

import "strings"

// VisibleControls replaces terminal control characters, apart from newline
// and tab, with their visible ^X form, so a file cannot drive the terminal.
func VisibleControls(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\n' || r == '\t':
			b.WriteRune(r)
		case r < 0x20:
			b.WriteByte('^')
			b.WriteRune(r + '@')
		case r == 0x7f:
			b.WriteString("^?")
		case r >= 0x80 && r < 0xa0:
			b.WriteString("^[" + string(rune(r-0x40)))
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
