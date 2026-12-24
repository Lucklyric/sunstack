package core

import (
	"fmt"
	"os"
	"time"
)

// TraceWait notes that a wait for session states has had its first look.
func TraceWait() { driveTrace("wait: first look done") }

// driveTrace appends one timed line to the file SUNSTACK_DRIVE_TRACE names.
// Unset, as it is by default, it does nothing. It explains a confirmation
// that failed: what drive saw after Enter, pass by pass. It never holds the
// prompt's text.
func driveTrace(format string, a ...any) {
	path := os.Getenv("SUNSTACK_DRIVE_TRACE")
	if path == "" {
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s drive[%d] %s\n", time.Now().UTC().Format("15:04:05.000000"), os.Getpid(), fmt.Sprintf(format, a...))
}
