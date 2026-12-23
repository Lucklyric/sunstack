package core

import (
	"errors"
	"os/exec"
	"strings"
)

// sendKeys presses keys in a pane. While a client is attached read-only
// (tmux attach -r), a newer tmux (3.8, not 3.3a) refuses send-keys from every
// process, so nothing arrives: that refusal is read_only_viewer, told apart from a tmux that
// did not answer, where the keys may have arrived.
func sendKeys(socket, pane string, keys ...string) error {
	_, err := quickTmux(socket, append([]string{"send-keys", "-t", pane}, keys...)...)
	var x *exec.ExitError
	if errors.As(err, &x) && strings.Contains(string(x.Stderr), "client is read-only") {
		return fail(ExitClaim, "read_only_viewer", "a read-only viewer is attached to that tmux (tmux attach -r), and tmux then takes no keys from anyone: detach it (tmux list-clients shows it) and try again")
	}
	return err
}

// viewerRefused returns sendKeys' refusal for a read-only viewer with what
// it means for this action, or nil for any other error.
func viewerRefused(err error, pane, what string) *Error {
	var e *Error
	if !errors.As(err, &e) || e.Reason != "read_only_viewer" {
		return nil
	}
	return fail(e.Code, e.Reason, "%s in pane %s: %s", what, pane, e.Msg)
}
