package main

// sunstack tmux (§40): Activity in a floating tmux popup, and the key
// binding that opens it.

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/Lucklyric/sunstack/internal/core"
	"github.com/Lucklyric/sunstack/internal/web"
)

// tmuxOut runs tmux and returns its output without the final newline.
func tmuxOut(args ...string) (string, error) {
	out, err := exec.Command("tmux", args...).Output()
	return strings.TrimRight(string(out), "\n"), err
}

const panelRemoved = "the side panel was removed: use prefix F (sunstack tmux popup)"

func runTmux(rest []string, stdin io.Reader, stdout, stderr io.Writer) error {
	sub := ""
	if len(rest) > 0 {
		sub, rest = rest[0], rest[1:]
	}
	switch sub {
	case "goto", "rename-window", "layout", "move", "gather", "open", "restore-session":
		return runWorkspace(sub, rest, stdin, stdout, stderr)
	}
	if _, ok := paneFlags[sub]; ok {
		return paneCommand(sub, rest, stdin, stdout, stderr)
	}
	if sub == "tree" {
		return tmuxTree(rest, stdout)
	}
	if sub == "activity" {
		return activity(rest, stdout)
	}
	if sub == "popup-run" { // what the popup starts: the dashboard's command
		return popupLoop(rest, stderr)
	}
	if sub == "popup-pane" { // a pane in the popup, for the user alone
		a, err := parse(rest, "host", "")
		if err == nil {
			err = a.atMost(1, "tmux popup-pane")
		}
		if err == nil && len(a.pos) == 0 {
			err = missing("tmux pane")
		}
		if err != nil {
			return err
		}
		closes, err := popupPane(a.flags["host"], a.pos[0])
		if closes {
			os.Exit(leftPopup)
		}
		return err
	}
	if sub == "option" { // of the popup's menu, for the user alone
		a, err := parse(rest, "session pick", "")
		if err == nil {
			err = a.atMost(1, "tmux option")
		}
		if err == nil && len(a.pos) == 0 {
			err = missing("tmux pane")
		}
		if err != nil {
			return err
		}
		return core.WriteOption(a.pos[0], a.flags["session"], a.flags["pick"])
	}
	a, err := parse(rest, "pane client window", "yes if-attached recover icons")
	if err != nil {
		return err
	}
	n := 0
	if sub == "side" || sub == "scope" || sub == "resurrect" || sub == "save" || sub == "restore" {
		n = 1
	}
	if err := a.atMost(n, "tmux "+sub); err != nil {
		return err
	}
	if a.has("recover") && sub != "install" {
		return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "--recover needs tmux install"}
	}
	if a.has("icons") && sub != "install" && sub != "popup" {
		return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "--icons needs tmux popup or tmux install"}
	}
	switch sub {
	case "recover", "remember":
		if err := needTmux(); err != nil {
			return err
		}
		if sub == "remember" {
			return core.RememberPanes(tmuxSocket(), false)
		}
		if err := core.RequireTmux(sub); err != nil {
			return err
		}
		return core.RecoverLost(tmuxSocket(), true, true, stdout)
	case "popup":
		return popup(a.flags["pane"], a.flags["client"], a.has("icons"))
	case "install":
		if err := core.RequireTmux(sub); err != nil {
			return err
		}
		return tmuxInstall(a.has("yes"), a.has("recover"), a.has("icons"), stdout)
	case "save", "restore":
		if len(a.pos) == 0 {
			if sub == "restore" {
				return nil // legacy panel hook
			}
			return missing("tmux-resurrect file")
		}
		if err := needTmux(); err != nil {
			return err
		}
		if sub == "save" {
			return core.SaveTmux(a.pos[0], tmuxSocket(), stdout)
		}
		return core.RestoreTmux(a.pos[0], tmuxSocket(), stdout)
	case "resurrect", "follow":
		// The side panel's hooks: tmux configs and tmux-resurrect written by
		// an older install still run them.
		return nil
	case "panel", "side", "scope":
		return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: panelRemoved}
	}
	return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "usage: sunstack tmux tree [--by project] [--json], popup|install [--yes] or tmux save|restore <file>"}
}

func needTmux() error {
	if os.Getenv("TMUX") == "" {
		return &core.Error{Code: core.ExitUsage, Reason: "no_tmux", Msg: "run this inside tmux"}
	}
	return nil
}

// selfCmd is this binary with arguments, quoted for the shell tmux runs.
func selfCmd(args ...string) string {
	return shellJoin(append([]string{selfPath()}, args...))
}

func selfPath() string {
	exe, err := os.Executable()
	if err != nil {
		return "sunstack"
	}
	return exe
}

func shellJoin(words []string) string {
	parts := make([]string, len(words))
	for i, w := range words {
		parts[i] = core.ShellQuote(w)
	}
	return strings.Join(parts, " ")
}

// tmuxDQ quotes a value in tmux's double quotes, as a config file and a
// hook command parse them.
func tmuxDQ(v string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `\$`).Replace(v) + `"`
}

// activity gives the popup what its connector does not: the rows, when none
// keeps them, the questions of a host's waiting sessions, the names of its
// tmux windows, and the options that this host's idle ones offer.
func activity(rest []string, stdout io.Writer) error {
	a, err := parse(rest, "asks windows", "options")
	if err == nil {
		err = a.atMost(0, "tmux activity")
	}
	if err != nil {
		return err
	}
	var v any
	switch asks, windows := a.flags["asks"], a.flags["windows"]; {
	case a.has("options"):
		v = web.Offers()
	case windows != "":
		v, err = windowNames(windows)
	case asks != "":
		v, err = web.Questions(asks)
	default:
		v = web.RowsNow()
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(stdout).Encode(v)
}

// popup opens Activity in a floating window over the client, from pane
// (default: this pane). A session opens in it too (popup.go).
func popup(pane, client string, icons bool) error {
	if err := needTmux(); err != nil {
		return err
	}
	if pane == "" {
		pane = os.Getenv("TMUX_PANE")
	}
	dash, err := dashboardPath()
	if err != nil {
		return err
	}
	if err := core.RequireTmux("popup"); err != nil {
		return err
	}
	args := []string{"display-popup", "-E", "-w", "90%", "-h", "85%", "-T", " sunstack  ctrl+] back to the list "}
	if client != "" {
		args = append(args, "-c", client)
	}
	run := []string{selfPath(), "tmux", "popup-run", dash, "--popup"}
	if pane != "" {
		run = append(run, "--pane", pane)
		if dir, _ := tmuxOut("display-message", "-p", "-t", pane, "#{pane_current_path}"); dir != "" {
			args = append(args, "-d", dir)
		}
	}
	run = append(run, "--rows", web.RowsPath())
	if icons {
		run = append(run, "--icons")
	}
	if _, err := tmuxOut(append(args, shellJoin(run))...); err != nil {
		return &core.Error{Code: core.ExitFail, Reason: "tmux", Msg: "tmux could not open the popup (tmux 3.2 or newer has popups)"}
	}
	return nil
}

// tmuxConf is the user's tmux config: ~/.tmux.conf, or the XDG one when only
// that exists.
func tmuxConf(home string) string {
	dot := filepath.Join(home, ".tmux.conf")
	if _, err := os.Stat(dot); err == nil {
		return dot
	}
	if x := filepath.Join(home, ".config", "tmux", "tmux.conf"); fileExists(x) {
		return x
	}
	return dot
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

func tmuxFile(home string) string { return filepath.Join(home, ".config", "sunstack", "sunstack.tmux") }

// tmuxBody is what sunstack tmux install writes: the prefix F binding.
func tmuxBody(icons bool) string {
	more := ""
	if icons {
		more = " --icons"
	}
	return "# Sunstack popup, written by sunstack tmux install (§40).\n" +
		"bind-key F run-shell -b " + tmuxDQ(selfCmd("tmux", "popup")+" --pane '#{pane_id}' --client '#{client_name}'"+more) + "\n"
}

// tmuxInstall writes the key binding file and sources it from the user's
// tmux config, after --yes.
func tmuxInstall(yes, recoverAgents, icons bool, stdout io.Writer) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return &core.Error{Code: core.ExitFail, Reason: "fs", Msg: err.Error()}
	}
	file := tmuxFile(home)
	conf := tmuxConf(home)
	// tmux expands ~ in the path, so the line is the same on every host
	// whose config comes from one dotfiles repo (§41.3); an older install's
	// absolute line is replaced.
	source := "source-file -q ~/.config/sunstack/sunstack.tmux"
	absolute := "source-file -q " + core.ShellQuote(file)
	old, _ := os.ReadFile(conf)
	// Whole lines only: a comment or a longer path is not the source line.
	lines := strings.SplitAfter(string(old), "\n")
	sourced, staleAt := false, -1
	for i, l := range lines {
		switch strings.TrimSpace(l) {
		case source:
			sourced = true
		case absolute:
			staleAt = i
		}
	}
	stale := !sourced && staleAt >= 0
	if !yes {
		fmt.Fprintf(stdout, "sunstack tmux install will:\n  write %s (prefix F: popup)\n", file)
		switch {
		case sourced:
			fmt.Fprintf(stdout, "  keep %s, which already sources it\n", conf)
		case stale:
			fmt.Fprintf(stdout, "  replace in %s: %s\n  with: %s\n", conf, absolute, source)
		default:
			fmt.Fprintf(stdout, "  add to %s: %s\n", conf, source)
		}
		if l, err := os.Readlink(conf); err == nil {
			fmt.Fprintf(stdout, "  (%s links to %s)\n", conf, l)
		}
		more := ""
		if recoverAgents {
			fmt.Fprintln(stdout, "  remember session locations and resume lost agents on first attach after a restart")
			more = "--recover "
		}
		if icons {
			more += "--icons "
		}
		fmt.Fprintf(stdout, "Run sunstack tmux install %s--yes to do it.\n", more)
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return &core.Error{Code: core.ExitFail, Reason: "fs", Msg: err.Error()}
	}
	body := tmuxBody(icons)
	if recoverAgents {
		remember := tmuxDQ("run-shell -b " + core.ShellQuote(selfCmd("tmux", "remember")))
		body += "set-hook -g client-attached[1042] " + tmuxDQ("run-shell -b "+core.ShellQuote(selfCmd("tmux", "recover"))) + "\n"
		body += "set-hook -g after-rename-session[1042] " + remember + "\n"
		body += "set-hook -gw window-layout-changed[1042] " + remember + "\n"
		body += "set-hook -gw window-renamed[1042] " + remember + "\n"
	}
	if err := os.WriteFile(file, []byte(body), 0o644); err != nil {
		return &core.Error{Code: core.ExitFail, Reason: "fs", Msg: err.Error()}
	}
	fmt.Fprintf(stdout, "wrote %s\n", file)
	if stale {
		lines[staleAt] = strings.Replace(lines[staleAt], absolute, source, 1)
		if err := os.WriteFile(conf, []byte(strings.Join(lines, "")), 0o644); err != nil {
			return &core.Error{Code: core.ExitFail, Reason: "fs", Msg: err.Error()}
		}
		fmt.Fprintf(stdout, "replaced in %s: %s\n", conf, source)
	} else if !sourced {
		f, err := os.OpenFile(conf, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return &core.Error{Code: core.ExitFail, Reason: "fs", Msg: err.Error()}
		}
		sep := ""
		if len(old) > 0 && !strings.HasSuffix(string(old), "\n") {
			sep = "\n"
		}
		_, err = fmt.Fprintf(f, "%s\n# Sunstack popup (sunstack tmux install)\n%s\n", sep, source)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return &core.Error{Code: core.ExitFail, Reason: "fs", Msg: err.Error()}
		}
		fmt.Fprintf(stdout, "added to %s: %s\n", conf, source)
	}
	if os.Getenv("TMUX") != "" {
		if _, err := tmuxOut(core.TmuxArgs(tmuxSocket(), "source-file", file)...); err == nil {
			fmt.Fprintln(stdout, "loaded into this tmux: prefix F opens the popup")
			if recoverAgents {
				if err := core.RememberPanes(tmuxSocket(), true); err != nil {
					return err
				}
			}
		} else if recoverAgents {
			return &core.Error{Code: core.ExitFail, Reason: "tmux", Msg: "could not load the recovery hooks: " + err.Error()}
		}
	}
	return nil
}

// oldTmuxMark starts the sunstack.tmux that versions with the side panel
// wrote.
const oldTmuxMark = "# Sunstack panel and popup, written by sunstack tmux install"

// tmuxMigrate brings an older install to the popup only, for sunstack
// update: it rewrites a sunstack.tmux an older version wrote, and takes the
// side panel's hooks, options and prefix S binding off the running tmux
// server where sunstack set them. The user's own hooks and keys stay.
func tmuxMigrate(out io.Writer) {
	if home, err := os.UserHomeDir(); err == nil {
		file := tmuxFile(home)
		if old, err := os.ReadFile(file); err == nil && strings.HasPrefix(string(old), oldTmuxMark) {
			if err := os.WriteFile(file, []byte(tmuxBody(false)), 0o644); err != nil {
				fmt.Fprintf(out, "! could not rewrite %s: %v\n", file, err)
			} else {
				fmt.Fprintf(out, "rewrote %s: prefix F opens the popup (the side panel was removed)\n", file)
			}
		}
	}
	// SUNSTACK_TMUX_SOCKET names another server (tests); else the one tmux
	// finds itself: this client's, or the default.
	sock := os.Getenv("SUNSTACK_TMUX_SOCKET")
	tm := func(args ...string) (string, error) {
		b, err := exec.Command("tmux", core.TmuxArgs(sock, args...)...).Output()
		return strings.TrimRight(string(b), "\n"), err
	}
	// The hooks: the install's restore hooks and the open panel's follow hooks,
	// all at index 42. No server running: nothing to take off.
	hooks, err := tm("show-hooks", "-g")
	if err != nil {
		return
	}
	removed := 0
	for _, l := range strings.Split(hooks, "\n") {
		name, val, _ := strings.Cut(l, " ")
		switch name {
		case "session-created[42]", "client-attached[42]", "session-window-changed[42]", "client-session-changed[42]":
			if strings.Contains(val, "sunstack") && (strings.Contains(val, "tmux restore") || strings.Contains(val, "tmux follow")) {
				tm("set-hook", "-gu", name)
				removed++
			}
		}
	}
	for _, opt := range []string{"@resurrect-hook-pre-restore-all", "@resurrect-hook-post-restore-all"} {
		if v, _ := tm("show-options", "-gqv", opt); strings.Contains(v, "sunstack") && strings.Contains(v, "tmux resurrect") {
			tm("set-option", "-gu", opt)
			removed++
		}
	}
	for _, opt := range []string{"@sunstack-panel", "@sunstack-restoring"} {
		if v, _ := tm("show-options", "-gqv", opt); v != "" {
			tm("set-option", "-gu", opt)
			removed++
		}
	}
	if k, _ := tm("list-keys", "-T", "prefix", "S"); strings.Contains(k, "sunstack") && strings.Contains(k, "tmux panel") {
		tm("unbind-key", "-T", "prefix", "S")
		removed++
	}
	if removed > 0 {
		fmt.Fprintln(out, "removed the side panel's hooks and prefix S from the running tmux server")
	}
}
