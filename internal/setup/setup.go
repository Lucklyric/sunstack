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
	"runtime"
	"slices"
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
)

// run shows and runs one command, streaming its output.
func run(out io.Writer, name string, args ...string) error {
	fmt.Fprintf(out, "$ %s %s\n", name, strings.Join(args, " "))
	cmd := exec.Command(name, args...)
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

// UpdateLaunchers brings the plugin up to date through every launcher of
// this host whose command or environment differs from the plain CLI (a
// wrapper such as an account switcher, or a CODEX_HOME), for the CLI tool. The launcher's own command runs the plugin commands, so the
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
	var steps [][]string
	each([]string{tool}, func(c *cliSetup) { steps = c.through })
	for _, n := range names {
		l := c.Launchers[n]
		if l.Tool != tool || ((len(l.Cmd) == 0 || (len(l.Cmd) == 1 && l.Cmd[0] == tool)) && len(l.Env) == 0) {
			continue // the plain CLI, updated already
		}
		if len(l.Cmd) == 0 && len(l.Env) == 1 && slices.ContainsFunc(clis, func(c *cliSetup) bool { return l.Env[c.dirVar] != "" }) {
			continue // a config folder that is updated already
		}
		key := l.Program() + "\x00" + strings.Join(l.Cmd, "\x00") + "\x00" + fmt.Sprint(l.Env)
		if seen[key] {
			continue
		}
		seen[key] = true
		fmt.Fprintf(out, "updating the plugin through launcher %s\n", n)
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
	env := withShellEnv(core.PlainEnv()) // the wrapper or the launcher's env picks the folder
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
// lacks. It changes none env already has, and never adds the one of a CLI's config
// folder, which the launcher's wrapper or env picks.
func withShellEnv(env []string) []string {
	have := map[string]bool{}
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		have[k] = true
	}
	for _, kv := range shellEnv() {
		k, _, _ := strings.Cut(kv, "=")
		if !have[k] && !slices.ContainsFunc(clis, func(c *cliSetup) bool { return c.dirVar == k }) {
			env = append(env, kv)
			have[k] = true
		}
	}
	return env
}
