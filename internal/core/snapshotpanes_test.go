package core

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A snapshot has the panes of its own look, also when more than a second
// passes while the look is taken over: times are kept in whole seconds.
func TestSnapshotHasItsPanes(t *testing.T) {
	home := t.TempDir()
	agents := filepath.Join(home, "agents.json")
	if err := os.WriteFile(agents, []byte("[]"), 0o600); err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{"HOME": home, "USERPROFILE": home, "SUNSTACK_HOME": filepath.Join(home, ".sunstack"), "SUNSTACK_CLAUDE_AGENTS": agents,
		"SUNSTACK_CODEX_SCAN": "off", "SUNSTACK_TMUX_SOCKET": filepath.Join(home, "no-tmux"), "TMUX": ""} {
		t.Setenv(k, v)
	}
	kept, base := KeepLiveLook, follower.base
	KeepLiveLook = true
	defer func() { KeepLiveLook, follower.base = kept, base }()
	follower.mu.Lock() // what a busy machine does to it
	time.AfterFunc(2*time.Second, follower.mu.Unlock)
	o := BuildOrg()
	if !PatchOrg(o) || o.Panes == nil {
		t.Errorf("the snapshot of %s left out the panes of its own look", o.At)
	}
}
