//go:build !windows

package main

// sunstack tmux popup and install, sunstack tui, and the update that takes
// an older install's side panel away, against a fake tmux that logs its
// calls or a private tmux server.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Lucklyric/sunstack/internal/core"
)

const fakeTmux = `#!/bin/sh
if [ "$1" = "-V" ]; then echo 'tmux 3.5a'; exit 0; fi
echo "$*" >> "$STATE/log"
case "$*" in
  *"#{pane_current_path}") echo /work ;;
esac
`

// standInDashboard prints the arguments it was started with.
const standInDashboard = "#!/bin/sh\necho \"dashboard: $*\"\n"

func tmuxEnv(t *testing.T) ([]string, string) {
	t.Helper()
	env := isolatedEnv(t)
	dir, state := t.TempDir(), t.TempDir()
	must(t, os.WriteFile(filepath.Join(dir, "tmux"), []byte(fakeTmux), 0o755))
	dash := filepath.Join(dir, "sunstack-dashboard")
	must(t, os.WriteFile(dash, []byte(standInDashboard), 0o755))
	return append(env, "PATH="+dir+string(os.PathListSeparator)+"/usr/bin:/bin", "STATE="+state, "TMUX=fake,1,0", "TMUX_PANE=%1", "SUNSTACK_DASHBOARD="+dash), state
}

func tmuxLog(t *testing.T, state string) string {
	t.Helper()
	b, _ := os.ReadFile(filepath.Join(state, "log"))
	os.Remove(filepath.Join(state, "log")) // no calls: no log
	return string(b)
}

func TestTmuxPopupAndOutsideTmux(t *testing.T) {
	env, state := tmuxEnv(t)
	dash := envValue(env, "SUNSTACK_DASHBOARD")
	expect(t, sh(t, t.TempDir(), env, "tmux", "popup", "--client", "/dev/ttys9"), 0, "popup")
	if log := tmuxLog(t, state); !strings.Contains(log, "display-popup -E -w 90% -h 85% -T  sunstack  ctrl+] back to the list  -c /dev/ttys9 -d /work "+bin+" tmux popup-run "+dash+" --popup --pane %1") {
		t.Errorf("popup: %s", log)
	}
	// The pane the key was pressed in, as the binding passes it.
	expect(t, sh(t, t.TempDir(), env, "tmux", "popup", "--pane", "%4"), 0, "popup from a pane")
	if log := tmuxLog(t, state); !strings.Contains(log, dash+" --popup --pane %4") {
		t.Errorf("popup --pane: %s", log)
	}
	out := sh(t, t.TempDir(), append(env, "TMUX="), "tmux", "popup")
	expect(t, out, 2, "popup outside tmux")
	if !strings.Contains(out.stderr, "inside tmux") {
		t.Errorf("outside tmux: %s", out.stderr)
	}
	// No dashboard: one line that says how to get it, and no popup.
	tmuxLog(t, state)
	out = sh(t, t.TempDir(), append(env, "SUNSTACK_DASHBOARD=", "PATH="+filepath.Dir(dash)+"-none:/usr/bin:/bin"), "tmux", "popup")
	expect(t, out, 1, "popup without the dashboard")
	if !strings.Contains(out.stderr, "sunstack update") || !strings.Contains(out.stderr, "scripts/build-dashboard.sh") || strings.Count(strings.TrimSpace(out.stderr), "\n") != 0 {
		t.Errorf("missing dashboard: %q", out.stderr)
	}
	if log := tmuxLog(t, state); strings.Contains(log, "display-popup") {
		t.Errorf("a popup opened without the dashboard: %s", log)
	}
}

func TestTmuxInstall(t *testing.T) {
	env, _ := tmuxEnv(t)
	env = append(env, "TMUX=")
	home := envValue(env, "HOME")
	conf := filepath.Join(home, ".tmux.conf")
	must(t, os.WriteFile(conf, []byte("set -g mouse on"), 0o644))
	r := sh(t, t.TempDir(), env, "tmux", "install")
	expect(t, r, 0, "install plan")
	if !strings.Contains(r.out, "--yes") || fileExists(filepath.Join(home, ".config", "sunstack", "sunstack.tmux")) {
		t.Fatalf("without --yes nothing is written: %s", r.out)
	}
	for range 2 { // twice: the source line goes in once
		expect(t, sh(t, t.TempDir(), env, "tmux", "install", "--yes"), 0, "install")
	}
	b, _ := os.ReadFile(conf)
	if got := string(b); !strings.HasPrefix(got, "set -g mouse on\n") || strings.Count(got, "source-file -q ~/.config/sunstack/sunstack.tmux\n") != 1 {
		t.Errorf("tmux.conf:\n%s", got)
	}
	// A comment or a longer path is not the source line (§41.3).
	for _, other := range []string{"# source-file -q ~/.config/sunstack/sunstack.tmux", "source-file -q ~/.config/sunstack/sunstack.tmux.backup"} {
		must(t, os.WriteFile(conf, []byte(other+"\n"), 0o644))
		expect(t, sh(t, t.TempDir(), env, "tmux", "install", "--yes"), 0, "install beside "+other)
		if b, _ := os.ReadFile(conf); !strings.HasPrefix(string(b), other+"\n") || !strings.Contains(string(b), "\nsource-file -q ~/.config/sunstack/sunstack.tmux\n") {
			t.Errorf("beside %q:\n%s", other, b)
		}
	}
	// An older install's absolute line becomes the portable one (§41.3).
	abs := "source-file -q " + core.ShellQuote(filepath.Join(home, ".config", "sunstack", "sunstack.tmux"))
	must(t, os.WriteFile(conf, []byte("set -g mouse on\n"+abs+"\nset -g x y\n"), 0o644))
	expect(t, sh(t, t.TempDir(), env, "tmux", "install", "--yes"), 0, "install over an absolute line")
	if b, _ := os.ReadFile(conf); string(b) != "set -g mouse on\nsource-file -q ~/.config/sunstack/sunstack.tmux\nset -g x y\n" {
		t.Errorf("absolute line not replaced:\n%s", b)
	}
	// The popup binding, and nothing of the side panel.
	f, _ := os.ReadFile(filepath.Join(home, ".config", "sunstack", "sunstack.tmux"))
	if !strings.Contains(string(f), `bind-key F run-shell -b "`) || !strings.Contains(string(f), ` tmux popup --pane '#{pane_id}' --client '#{client_name}'"`) {
		t.Errorf("sunstack.tmux has no popup binding:\n%s", f)
	}
	for _, gone := range []string{"bind-key S", "set-hook", "resurrect", "panel"} {
		if strings.Contains(string(f), gone) {
			t.Errorf("sunstack.tmux still has %q:\n%s", gone, f)
		}
	}
}

// What older tmux configs and tmux-resurrect still run stays quiet; the
// panel's own commands say it was removed.
func TestTmuxPanelCommandsRemoved(t *testing.T) {
	env, state := tmuxEnv(t)
	for _, args := range [][]string{{"panel"}, {"panel", "--pane", "%1"}, {"side", "left"}, {"scope", "org"}} {
		r := sh(t, t.TempDir(), env, append([]string{"tmux"}, args...)...)
		expect(t, r, 2, "tmux "+strings.Join(args, " "))
		// The one line, then the tmux commands' usage.
		first, help, _ := strings.Cut(r.stderr, "\n")
		if first != "sunstack: usage: the side panel was removed: use prefix F (sunstack tmux popup)" || strings.Contains(help, "panel") || !strings.Contains(help, "sunstack tmux popup") {
			t.Errorf("tmux %s: %q", strings.Join(args, " "), r.stderr)
		}
	}
	for _, args := range [][]string{{"restore"}, {"restore", "--if-attached", "--pane", "%1"}, {"resurrect", "before"}, {"resurrect", "after"}, {"follow", "--window", "@5"}} {
		r := sh(t, t.TempDir(), env, append([]string{"tmux"}, args...)...)
		expect(t, r, 0, "tmux "+strings.Join(args, " "))
		if r.out != "" || r.stderr != "" {
			t.Errorf("tmux %s printed %q %q", strings.Join(args, " "), r.out, r.stderr)
		}
	}
	if log := tmuxLog(t, state); log != "" {
		t.Errorf("the removed commands called tmux:\n%s", log)
	}
}

// What versions with the side panel installed and set: the file, sourced
// into tmux, and the follow hooks of an open panel.
const oldInstall = `# Sunstack panel and popup, written by sunstack tmux install (§40).
# Defaults: set -g @sunstack-side left|right, @sunstack-size 35%, @sunstack-scope org|team.
# What you choose in the panel (width, side, scope, open) is kept in ~/.sunstack/panel.json and wins.
# Reopens the panel where you attach; tmux-resurrect restores run the two hooks below.
set-hook -g session-created[42] "run-shell -b \"/old/sunstack tmux restore --if-attached --pane '#{pane_id}'\""
set-hook -g client-attached[42] "run-shell -b \"/old/sunstack tmux restore --if-attached --pane '#{pane_id}'\""
if-shell -F "#{&&:#{||:#{==:#{@resurrect-hook-pre-restore-all},},#{m:*sunstack*tmux resurrect*,#{@resurrect-hook-pre-restore-all}}},#{||:#{==:#{@resurrect-hook-post-restore-all},},#{m:*sunstack*tmux resurrect*,#{@resurrect-hook-post-restore-all}}}}" "set -g @resurrect-hook-pre-restore-all \"/old/sunstack tmux resurrect before\" ; set -g @resurrect-hook-post-restore-all \"/old/sunstack tmux resurrect after\""
bind-key S run-shell -b "/old/sunstack tmux panel --pane '#{pane_id}'"
bind-key F run-shell -b "/old/sunstack tmux popup --pane '#{pane_id}' --client '#{client_name}'"
`

// sunstack update rewrites an older sunstack.tmux and takes exactly the
// side panel's hooks, options and prefix S off the running server; the
// user's own hooks and keys stay.
func TestUpdateRemovesTheSidePanel(t *testing.T) {
	p := fixture(t)
	s := privateTmux(t, p, isolatedEnv(t))
	env := append(append([]string{}, s.env...), "SUNSTACK_TEST_MODE=exit")
	file := filepath.Join(envValue(env, "HOME"), ".config", "sunstack", "sunstack.tmux")
	must(t, os.MkdirAll(filepath.Dir(file), 0o755))
	must(t, os.WriteFile(file, []byte(oldInstall), 0o644))
	s.tmux(t, "source-file", file)
	for _, h := range []string{"session-window-changed[42]", "client-session-changed[42]"} {
		s.tmux(t, "set-hook", "-g", h, `run-shell -b "/old/sunstack tmux follow --window '#{window_id}'"`)
	}
	s.tmux(t, "set-option", "-g", "@sunstack-panel", "%3")
	// The user's own: another index of the same hook, a hook at 42 of their own, a key.
	s.tmux(t, "set-hook", "-g", "session-created[0]", "display-message mine")
	s.tmux(t, "set-hook", "-g", "client-detached[42]", "display-message mine")
	s.tmux(t, "bind-key", "T", "display-message", "mine")
	if hooks := s.tmux(t, "show-hooks", "-g"); strings.Count(hooks, "/old/sunstack") != 4 {
		t.Fatalf("the old install did not load:\n%s", hooks)
	}

	r := sh(t, p, env, "update", "--skip-binary", "--claude")
	expect(t, r, 0, "update")
	if !strings.Contains(r.out, "rewrote "+file) || !strings.Contains(r.out, "removed the side panel's hooks and prefix S") {
		t.Errorf("update said:\n%s", r.out)
	}
	if b, _ := os.ReadFile(file); !strings.HasPrefix(string(b), "# Sunstack popup") || strings.Contains(string(b), "panel") || !strings.Contains(string(b), "bind-key F ") {
		t.Errorf("sunstack.tmux:\n%s", b)
	}
	hooks := s.tmux(t, "show-hooks", "-g")
	if strings.Contains(hooks, "sunstack") || !strings.Contains(hooks, "session-created[0] display-message mine") || !strings.Contains(hooks, "client-detached[42] display-message mine") {
		t.Errorf("hooks after update:\n%s", hooks)
	}
	for _, opt := range []string{"@resurrect-hook-pre-restore-all", "@resurrect-hook-post-restore-all", "@sunstack-panel"} {
		if v := s.tmux(t, "show-options", "-gqv", opt); v != "" {
			t.Errorf("%s is still %q", opt, v)
		}
	}
	keys := s.tmux(t, "list-keys", "-T", "prefix")
	if strings.Contains(keys, "tmux panel") || !strings.Contains(keys, "display-message mine") || !strings.Contains(keys, "/old/sunstack tmux popup") {
		t.Errorf("keys after update:\n%s", keys)
	}

	// Again: nothing left to do, and a file the user wrote is not touched.
	must(t, os.WriteFile(file, []byte("# mine\n"), 0o644))
	r = sh(t, p, env, "update", "--skip-binary", "--claude")
	expect(t, r, 0, "update again")
	if strings.Contains(r.out, "rewrote") || strings.Contains(r.out, "removed the side panel") {
		t.Errorf("second update said:\n%s", r.out)
	}
	if b, _ := os.ReadFile(file); string(b) != "# mine\n" {
		t.Errorf("the user's file changed: %q", b)
	}
}

// sunstack tui runs the dashboard in its place, with the pane it was opened
// from; the old dashboard's flags are accepted.
func TestTuiRunsTheDashboard(t *testing.T) {
	t.Parallel()
	env, _ := tmuxEnv(t)
	for _, c := range []struct {
		args []string
		more []string
		want string
	}{
		{[]string{"tui"}, nil, "dashboard: --pane %1"},
		{[]string{"tui", "--org", "--compact"}, nil, "dashboard: --pane %1"},
		{[]string{"tui", "--popup"}, nil, "dashboard: --pane %1 --popup"},
		{[]string{"tui"}, []string{"TMUX=", "TMUX_PANE="}, "dashboard:"},
	} {
		r := sh(t, t.TempDir(), append(append([]string{}, env...), c.more...), c.args...)
		expect(t, r, 0, strings.Join(c.args, " "))
		if strings.TrimSpace(r.out) != c.want {
			t.Errorf("%v %v: %q", c.args, c.more, r.out)
		}
	}
	// Beside the executable, found through a symlink to it.
	dir, link := t.TempDir(), t.TempDir()
	b, err := os.ReadFile(bin)
	must(t, err)
	must(t, os.WriteFile(filepath.Join(dir, "sunstack"), b, 0o755))
	must(t, os.WriteFile(filepath.Join(dir, "sunstack-dashboard"), []byte(standInDashboard), 0o755))
	must(t, os.Symlink(filepath.Join(dir, "sunstack"), filepath.Join(link, "sunstack")))
	cmd := exec.Command(filepath.Join(link, "sunstack"), "tui")
	cmd.Env = append(cleanEnv(), append(env, "SUNSTACK_DASHBOARD=", "TMUX=", "TMUX_PANE=")...)
	if out, err := cmd.Output(); err != nil || strings.TrimSpace(string(out)) != "dashboard:" {
		t.Errorf("beside the executable: %q %v", out, err)
	}
	// Missing: one line that says how to get it.
	r := sh(t, t.TempDir(), append(env, "SUNSTACK_DASHBOARD=", "PATH=/usr/bin:/bin"), "tui")
	expect(t, r, 1, "tui without the dashboard")
	if !strings.Contains(r.stderr, "sunstack-dashboard is not installed: run sunstack update, or scripts/build-dashboard.sh in a source checkout") {
		t.Errorf("missing dashboard: %q", r.stderr)
	}
}
