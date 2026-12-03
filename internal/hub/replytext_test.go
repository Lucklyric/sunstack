package hub

import (
	"strings"
	"testing"
)

func TestReplyTextCutsLocalPaths(t *testing.T) {
	got := replyText(`spawn: no team at /Users/someone/codes/vault/team (open "/private/var/x/launch.json": denied); ~/x/y.md missing`)
	for _, bad := range []string{"/Users", "someone", "/private", "vault"} {
		if strings.Contains(got, bad) {
			t.Errorf("%q kept %q", got, bad)
		}
	}
	for _, want := range []string{"…/team", "…/launch.json", "…/y.md", "spawn: no team at"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q lacks %q", got, want)
		}
	}
}
