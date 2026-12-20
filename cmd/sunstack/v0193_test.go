package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Lucklyric/sunstack/internal/core"
)

// A spawned session whose shell drops the tmux variables (Codex with
// shell_environment_policy inherit = "core") keeps the pane spawn recorded
// when it takes its claim with the spawn token.
func TestResumeKeepsSpawnedPane(t *testing.T) {
	t.Parallel()
	p := fixture(t)
	env := isolatedEnv(t)
	s := privateTmux(t, p, env)
	r := sh(t, p, s.env, "spawn", "reviewer", "--task", "keep", "--tool", "codex", "--place", "here")
	expect(t, r, 0, "spawn")
	pane := field(paneRe, r.out)
	pr, err := core.FindProject(p)
	must(t, err)
	claims, err := pr.Claims("reviewer")
	must(t, err)
	if len(claims) != 1 {
		t.Fatalf("claims after spawn: %d", len(claims))
	}
	asEnv := append(append([]string{}, env...), "CODEX_THREAD_ID=00000000-0000-4000-8000-000000000020")
	expect(t, sh(t, p, asEnv, "as", "reviewer", "--token", claims[0].Token, "--tool", "codex"), 0, "resume without tmux variables")
	claims, err = pr.Claims("reviewer")
	must(t, err)
	if len(claims) != 1 || claims[0].TmuxPane != pane || claims[0].TmuxSocket == "" {
		t.Fatalf("claim after resume: pane %q socket %q, want pane %s", claims[0].TmuxPane, claims[0].TmuxSocket, pane)
	}
	if claims[0].Launcher != "codex" {
		t.Fatalf("first as lost the chosen launcher: %q", claims[0].Launcher)
	}
	record := readFileOr(filepath.Join(envValue(env, "SUNSTACK_HOME"), "ran", claims[0].Session+".json"))
	requireContains(t, record, `"launcher":"codex"`, `"place":`)
	r = sh(t, p, s.env, "team", "--sessions")
	expect(t, r, 0, "sessions")
	if out := r.out; strings.Contains(out, "not in tmux") || !strings.Contains(out, "reviewer_keep") {
		t.Errorf("sessions after resume:\n%s", r.out)
	}
}

// A command from a Codex shell without tmux variables still finds its pane.
func TestCodexCallerFindsPane(t *testing.T) {
	p := fixture(t)
	s := privateTmux(t, p, isolatedEnv(t))
	out := filepath.Join(t.TempDir(), "out")
	line := fmt.Sprintf("cd %q && env -u TMUX -u TMUX_PANE CODEX_THREAD_ID=00000000-0000-4000-8000-000000000030 SUNSTACK_TMUX_SOCKET=%q %q name probe > %q 2>&1; echo done >> %q",
		p, s.socket, bin, out, out)
	s.tmux(t, "send-keys", "-t", s.pane, "-l", line)
	s.tmux(t, "send-keys", "-t", s.pane, "Enter")
	eventually(t, "the command ran", func() bool {
		b, _ := os.ReadFile(out)
		return strings.Contains(string(b), "done")
	})
	if got := s.tmux(t, "display-message", "-p", "-t", s.pane, "#{@sunstack_label}"); got != "probe" {
		b, _ := os.ReadFile(out)
		t.Fatalf("label %q; output:\n%s", got, b)
	}
}
