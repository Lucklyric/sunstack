// Package setup installs, updates and removes the Sunstack plugin in Claude
// Code and Codex, and updates the sunstack binary itself (design §6, §10).
package setup

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
	"golang.org/x/term"
)

const (
	Repo        = "Lucklyric/sunstack"
	Marketplace = "sunstack"
	Plugin      = "sunstack@sunstack"
	AllowRule   = "Bash(sunstack *)"
	AskRule     = "Bash(sunstack amend *)"
)

// AskRules are the sunstack commands the user always approves: changing an
// agent's rules or the team objectives, creating, renaming or deleting an
// agent, closing a session, and adding a directive or answering an ask in
// the user's name, halting the team, and changing how this host starts a
// session (sunstack launch).
var AskRules = []string{AskRule, "Bash(sunstack hire *)", "Bash(sunstack rename *)", "Bash(sunstack fire *)", "Bash(sunstack kill *)", "Bash(sunstack clean --yes*)", "Bash(sunstack clean * --yes*)", "Bash(sunstack direct *)", "Bash(sunstack answer *)", "Bash(sunstack halt *)",
	"Bash(sunstack hub init *)", "Bash(sunstack hub invite *)", "Bash(sunstack hub invite)", "Bash(sunstack hub revoke *)", "Bash(sunstack org join *)", "Bash(sunstack org leave)", "Bash(sunstack org leave *)", "Bash(sunstack org trust *)", "Bash(sunstack prompts --*)",
	"Bash(sunstack launch set *)", "Bash(sunstack launch unset *)", "Bash(sunstack launch default *)", "Bash(sunstack launch use *)"}

// RetiredAskRules are rules earlier versions wrote; setup removes them.
// Claude Code reads their trailing ":*" as its old prefix syntax, so they
// matched nothing. sunstack itself refuses peek and spawn on another host
// from an agent session (§20.7).
// The org allow, deny and update rules went in 0.10.4: sunstack refuses
// those from any agent session itself, so asking first only added a step.
var RetiredAskRules = []string{"Bash(sunstack peek *:*)", "Bash(sunstack spawn *:*)", "Bash(sunstack hub allow *)",
	"Bash(sunstack org allow *)", "Bash(sunstack org deny *)", "Bash(sunstack org update *)"}

// Targets says which CLIs to act on.
type Targets struct{ Claude, Codex bool }

// Detect fills in the CLIs found on PATH when neither was requested.
func Detect(t Targets) Targets {
	if t.Claude || t.Codex {
		return t
	}
	_, e1 := exec.LookPath("claude")
	_, e2 := exec.LookPath("codex")
	return Targets{Claude: e1 == nil, Codex: e2 == nil}
}

// run shows and runs one command, streaming its output. A claude command
// acts on the caller's config folder (its CLAUDE_CONFIG_DIR, else ~/.claude),
// as the permission rules do (ClaudeSettingsPath).
func run(out io.Writer, name string, args ...string) error {
	return runIn(out, "", name, args...)
}

// runIn is run on Claude config folder dir instead ("" the caller's).
func runIn(out io.Writer, dir, name string, args ...string) error {
	if dir != "" {
		fmt.Fprintf(out, "$ CLAUDE_CONFIG_DIR=%s %s %s\n", dir, name, strings.Join(args, " "))
	} else {
		fmt.Fprintf(out, "$ %s %s\n", name, strings.Join(args, " "))
	}
	cmd := exec.Command(name, args...)
	if dir != "" {
		cmd.Env = core.ClaudeEnv(dir)
	}
	cmd.Stdout, cmd.Stderr = out, out
	return cmd.Run()
}

// Confirm asks a yes/no question on a terminal. Without a terminal it returns
// def, so a non-interactive call never blocks.
func Confirm(in io.Reader, out io.Writer, q string, def bool) bool {
	if f, ok := in.(*os.File); !ok || !isTerminal(f) {
		return def
	}
	fmt.Fprintf(out, "%s [y/N] ", q)
	line, _ := bufio.NewReader(in).ReadString('\n')
	a := strings.ToLower(strings.TrimSpace(line))
	return a == "y" || a == "yes"
}

func isTerminal(f *os.File) bool { return term.IsTerminal(int(f.Fd())) }

// IsTerminal reports whether f is an interactive terminal.
func IsTerminal(f *os.File) bool { return isTerminal(f) }

// InstallClaude adds the marketplace if needed, refreshes it, and installs or
// updates the plugin, so running it again always ends on the latest version.
func InstallClaude(out io.Writer) error {
	_ = run(out, "claude", "plugin", "marketplace", "add", Repo) // fails harmlessly when already added
	if err := run(out, "claude", "plugin", "marketplace", "update", Marketplace); err != nil {
		return err
	}
	if err := run(out, "claude", "plugin", "install", Plugin); err != nil {
		return err
	}
	return run(out, "claude", "plugin", "update", Plugin)
}

// InstallCodex adds the marketplace if needed, refreshes its snapshot, and
// installs the plugin from it.
func InstallCodex(out io.Writer) error {
	_ = run(out, "codex", "plugin", "marketplace", "add", Repo) // fails harmlessly when already added
	if err := run(out, "codex", "plugin", "marketplace", "upgrade", Marketplace); err != nil {
		return err
	}
	return run(out, "codex", "plugin", "add", Plugin)
}

// UpdateClaude refreshes the marketplace and updates the plugin.
func UpdateClaude(out io.Writer) error { return updateClaudeIn(out, "") }

func updateClaudeIn(out io.Writer, dir string) error {
	if err := runIn(out, dir, "claude", "plugin", "marketplace", "update", Marketplace); err != nil {
		return err
	}
	return runIn(out, dir, "claude", "plugin", "update", Plugin)
}

// UpdateClaudeDirs updates the plugin in every other Claude config folder
// of this host that already has it (~/.claude, and accounts run side by side
// with CLAUDE_CONFIG_DIR), after run updated the caller's own. It never
// installs into one that does not have it. It returns the folders whose
// update failed.
func UpdateClaudeDirs(out io.Writer) []string {
	own := core.DefaultClaudeDir()
	if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
		own = d
	}
	var failed []string
	for _, d := range append([]string{core.DefaultClaudeDir()}, core.ClaudeConfigDirs()...) {
		if core.SamePath(d, own) || !core.ClaudeHasSunstack(d) {
			continue
		}
		fmt.Fprintf(out, "updating the plugin in Claude config folder %s\n", d)
		if err := updateClaudeIn(out, d); err != nil {
			fmt.Fprintf(out, "! %s: %v\n", d, err)
			failed = append(failed, d)
			continue
		}
		// Its own settings file (not a link to a shared one) gets the newer
		// ask rules too, where the user already allowed sunstack there.
		path := filepath.Join(d, "settings.json")
		if st, err := os.Lstat(path); err != nil || !st.Mode().IsRegular() {
			continue
		}
		if hasAllowRuleAt(path) && !hasClaudeRulesAt(path) {
			if _, err := setClaudeRulesAt(path, true); err != nil {
				fmt.Fprintf(out, "! ask rules in %s: %v\n", path, err)
				failed = append(failed, d)
			} else {
				fmt.Fprintf(out, "updated the ask rules in %s\n", path)
			}
		}
	}
	return failed
}

// UpdateLaunchers brings the plugin up to date through every launcher of
// this host whose command or environment differs from the plain CLI (a
// wrapper such as an account switcher, or a CODEX_HOME), for tool "claude"
// or "codex". The launcher's own command runs the plugin commands, so the
// config folder it picks is the one updated, whatever the wrapper is. A
// launcher spawns Sunstack sessions, so the plugin is installed there when
// missing. Launchers with the same command and environment run once. It
// returns the launchers whose update failed.
func UpdateLaunchers(out io.Writer, tool string) []string {
	c, err := core.LoadLaunch()
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(c.Launchers))
	for n := range c.Launchers {
		names = append(names, n)
	}
	sort.Strings(names)
	seen := map[string]bool{}
	var failed []string
	for _, n := range names {
		l := c.Launchers[n]
		if l.Tool != tool || ((len(l.Cmd) == 0 || (len(l.Cmd) == 1 && l.Cmd[0] == tool)) && len(l.Env) == 0) {
			continue // the plain CLI, updated already
		}
		if len(l.Cmd) == 0 && len(l.Env) == 1 && l.Env["CLAUDE_CONFIG_DIR"] != "" {
			continue // a config folder UpdateClaudeDirs covers
		}
		key := l.Program() + "\x00" + strings.Join(l.Cmd, "\x00") + "\x00" + fmt.Sprint(l.Env)
		if seen[key] {
			continue
		}
		seen[key] = true
		fmt.Fprintf(out, "updating the plugin through launcher %s\n", n)
		steps := [][]string{{"plugin", "marketplace", "add", Repo}, {"plugin", "marketplace", "update", Marketplace}, {"plugin", "install", Plugin}, {"plugin", "update", Plugin}}
		if tool == "codex" {
			steps = [][]string{{"plugin", "marketplace", "add", Repo}, {"plugin", "marketplace", "upgrade", Marketplace}, {"plugin", "add", Plugin}}
		}
		for i, s := range steps {
			if err := runLauncher(out, l, s...); err != nil && i > 0 { // add fails harmlessly when already added
				fmt.Fprintf(out, "! launcher %s: %v\n", n, err)
				failed = append(failed, n)
				break
			}
		}
	}
	return failed
}

// runLauncher runs the launcher's command (not its own options) with args,
// in its environment.
func runLauncher(out io.Writer, l core.Launcher, args ...string) error {
	cmd := append([]string{l.Program()}, args...)
	if len(l.Cmd) > 1 {
		cmd = append(append([]string{l.Program()}, l.Cmd[1:]...), args...)
	}
	fmt.Fprintf(out, "$ %s\n", strings.Join(cmd, " "))
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	c := exec.CommandContext(ctx, cmd[0], cmd[1:]...)
	env := withShellEnv(core.ClaudeEnv("")) // the wrapper or the launcher's env picks the folder
	for k, v := range l.Env {
		env = append(env, k+"="+core.ExpandHome(v))
	}
	c.Env = env
	c.Stdout, c.Stderr = out, out
	return c.Run()
}

// shellEnv is the environment a new terminal of the user gets: what their
// login shell sets up (an API key a wrapper reads, added since this process
// started). A launcher runs in such a terminal when a session spawns, so its
// plugin commands get the same. Read once; nil where it cannot be read.
var shellEnv = sync.OnceValue(readShellEnv)

func readShellEnv() []string {
	sh := os.Getenv("SHELL")
	if sh == "" || runtime.GOOS == "windows" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	b, err := exec.CommandContext(ctx, sh, "-l", "-i", "-c", "env -0").Output()
	if err != nil {
		return nil
	}
	var out []string
	for _, kv := range strings.Split(string(b), "\x00") {
		if k, _, ok := strings.Cut(kv, "="); ok && k != "" && !strings.ContainsAny(k, "\n ") {
			out = append(out, kv)
		}
	}
	return out
}

// withShellEnv adds to env the variables the user's shell sets that env
// lacks. It changes none env already has, and never adds CLAUDE_CONFIG_DIR,
// which the launcher's wrapper or env picks.
func withShellEnv(env []string) []string {
	have := map[string]bool{}
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		have[k] = true
	}
	for _, kv := range shellEnv() {
		k, _, _ := strings.Cut(kv, "=")
		if !have[k] && k != "CLAUDE_CONFIG_DIR" {
			env = append(env, kv)
			have[k] = true
		}
	}
	return env
}

// UpdateCodex refreshes the marketplace snapshot and reinstalls the plugin.
func UpdateCodex(out io.Writer) error {
	if err := run(out, "codex", "plugin", "marketplace", "upgrade", Marketplace); err != nil {
		return err
	}
	return run(out, "codex", "plugin", "add", Plugin)
}

// UninstallClaude removes the plugin and the marketplace.
func UninstallClaude(out io.Writer) error {
	e1 := run(out, "claude", "plugin", "uninstall", Plugin)
	e2 := run(out, "claude", "plugin", "marketplace", "remove", Marketplace)
	if e1 != nil {
		return e1
	}
	return e2
}

// UninstallCodex removes the plugin and the marketplace.
func UninstallCodex(out io.Writer) error {
	e1 := run(out, "codex", "plugin", "remove", Plugin)
	e2 := run(out, "codex", "plugin", "marketplace", "remove", Marketplace)
	if e1 != nil {
		return e1
	}
	return e2
}
