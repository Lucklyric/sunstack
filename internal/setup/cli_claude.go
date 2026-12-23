package setup

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/Lucklyric/sunstack/internal/core"
)

// Claude Code: its plugin, and its permission rules in settings.json.

func newClaude() *cliSetup {
	return &cliSetup{
		name:      "claude",
		install:   claudeInstallSteps,
		update:    claudeUpdateSteps,
		uninstall: claudeUninstallSteps,
		checks:    claudeChecks,
		through:   [][]string{{"plugin", "marketplace", "add", Repo}, {"plugin", "marketplace", "update", Marketplace}, {"plugin", "install", Plugin}, {"plugin", "update", Plugin}},
		dirVar:    "CLAUDE_CONFIG_DIR", // UpdateClaudeDirs covers the folders
	}
}

// runClaudeIn is run on config folder dir ("" the caller's: its
// CLAUDE_CONFIG_DIR, else ~/.claude, as for ClaudeSettingsPath).
func runClaudeIn(out io.Writer, dir string, args ...string) error {
	if dir == "" {
		return run(out, "claude", args...)
	}
	fmt.Fprintf(out, "$ CLAUDE_CONFIG_DIR=%s claude %s\n", dir, strings.Join(args, " "))
	cmd := exec.Command("claude", args...)
	cmd.Env = core.ClaudeEnv(dir)
	cmd.Stdout, cmd.Stderr = out, out
	return cmd.Run()
}

// The permission rules of Claude Code.
const (
	AllowRule = "Bash(sunstack *)"
	AskRule   = "Bash(sunstack amend *)"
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

// UpdateClaude refreshes the marketplace and updates the plugin.
func UpdateClaude(out io.Writer) error { return updateClaudeIn(out, "") }

func updateClaudeIn(out io.Writer, dir string) error {
	if err := runClaudeIn(out, dir, "plugin", "marketplace", "update", Marketplace); err != nil {
		return err
	}
	return runClaudeIn(out, dir, "plugin", "update", Plugin)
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

// UninstallClaude removes the plugin and the marketplace.
func UninstallClaude(out io.Writer) error {
	e1 := run(out, "claude", "plugin", "uninstall", Plugin)
	e2 := run(out, "claude", "plugin", "marketplace", "remove", Marketplace)
	if e1 != nil {
		return e1
	}
	return e2
}

// ClaudeSettingsPath is the user-level Claude Code settings file.
func ClaudeSettingsPath() string {
	if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
		return filepath.Join(d, "settings.json")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude", "settings.json")
}

// claudeRules are the two Claude Code permission rules Sunstack manages:
// run sunstack without asking, but always ask before amend (design §6, §10).
var claudeRules = func() [][2]string {
	r := [][2]string{{"allow", AllowRule}}
	for _, a := range AskRules {
		r = append(r, [2]string{"ask", a})
	}
	return r
}()

// HasClaudeRules reports whether the Claude Code settings hold both rules.
func HasClaudeRules() bool { return hasClaudeRulesAt(ClaudeSettingsPath()) }

func hasClaudeRulesAt(path string) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	for _, r := range claudeRules {
		if _, changed, err := editRule(b, r[0], r[1], true); err != nil || changed {
			return false
		}
	}
	for _, a := range RetiredAskRules {
		if _, changed, err := editRule(b, "ask", a, false); err != nil || changed {
			return false
		}
	}
	return true
}

// HasAllowRule reports whether the user already allowed sunstack, which is
// the consent update relies on to add newer ask rules.
func HasAllowRule() bool { return hasAllowRuleAt(ClaudeSettingsPath()) }

func hasAllowRuleAt(path string) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	_, changed, err := editRule(b, "allow", AllowRule, true)
	return err == nil && !changed
}

// SetClaudeRules adds or removes the rules, keeping a .bak copy of the old
// file. The new file is written beside the old one and renamed over it, and
// only if nothing else changed the file in the meantime.
func SetClaudeRules(add bool) (bool, error) { return setClaudeRulesAt(ClaudeSettingsPath(), add) }

func setClaudeRulesAt(path string, add bool) (bool, error) {
	if st, err := os.Lstat(path); err == nil && st.Mode()&os.ModeSymlink != 0 {
		return false, fmt.Errorf("%s is a symlink; edit it by hand", path)
	}
	src, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return false, err
	}
	out, changedAny := src, false
	rules := claudeRules
	for _, a := range RetiredAskRules {
		rules = append(rules[:len(rules):len(rules)], [2]string{"ask", a})
	}
	for i, r := range rules {
		var changed bool
		if out, changed, err = editRule(out, r[0], r[1], add && i < len(claudeRules)); err != nil {
			return false, err
		}
		changedAny = changedAny || changed
	}
	if !changedAny {
		return false, nil
	}
	if len(src) > 0 {
		if err := os.WriteFile(path+".bak", src, 0o600); err != nil {
			return false, err
		}
	}
	mode := os.FileMode(0o600)
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}
	return true, replaceIfUnchanged(path, src, out, mode)
}

func claudeInstallSteps(s *Steps) {
	s.Step("claude plugin", InstallClaude(s.Out))
	for _, d := range UpdateClaudeDirs(s.Out) {
		s.Failed("claude plugin in " + d)
	}
	for _, n := range UpdateLaunchers(s.Out, "claude") {
		s.Failed("claude plugin through launcher " + n)
	}
	if HasClaudeRules() {
		fmt.Fprintf(s.Out, "Claude Code already has the sunstack permission rules\n")
	} else if s.Yes || Confirm(s.In, s.Out, fmt.Sprintf("Update %s: allow %q (no prompt before each call), and ask before sunstack amend, hire, rename, fire, kill, direct, answer and halt (you approve every rule change and every new or deleted agent)?", ClaudeSettingsPath(), AllowRule), false) {
		_, err := SetClaudeRules(true)
		s.Step("permission rules", err)
		if err == nil {
			fmt.Fprintf(s.Out, "added allow %s and ask %s (previous file kept as settings.json.bak)\n", AllowRule, strings.Join(AskRules, ", "))
		}
	} else {
		fmt.Fprintf(s.Out, "skipped the permission rules; rerun with --yes, or add allow %q and ask %s yourself\n", AllowRule, strings.Join(AskRules, ", "))
	}
}

func claudeUpdateSteps(s *Steps) {
	s.Step("claude plugin", UpdateClaude(s.Out))
	for _, d := range UpdateClaudeDirs(s.Out) {
		s.Failed("claude plugin in " + d)
	}
	for _, n := range UpdateLaunchers(s.Out, "claude") {
		s.Failed("claude plugin through launcher " + n)
	}
	// The user allowed sunstack before; add any ask rules a newer version needs.
	if HasAllowRule() && !HasClaudeRules() {
		_, err := SetClaudeRules(true)
		s.Step("permission rules", err)
		if err == nil {
			fmt.Fprintf(s.Out, "updated the ask rules: %s\n", strings.Join(AskRules, ", "))
		}
	}
}

func claudeUninstallSteps(s *Steps) {
	s.Step("claude plugin", UninstallClaude(s.Out))
	if s.Yes || Confirm(s.In, s.Out, fmt.Sprintf("Remove the sunstack permission rules from %s?", ClaudeSettingsPath()), false) {
		_, err := SetClaudeRules(false)
		s.Step("permission rules", err)
	}
}

func claudeChecks() (cs []core.Check) {
	if HasClaudeRules() {
		cs = append(cs, core.Check{Level: "ok", Area: "install", Msg: "Claude Code allows sunstack and asks before amend, hire, rename, fire, kill, direct, answer and halt"})
	} else {
		if HasAllowRule() {
			cs = append(cs, core.Check{Level: "warn", Area: "migrate", Msg: "Claude Code permission rules are from an older sunstack", Fix: "sunstack update"})
		} else {
			cs = append(cs, core.Check{Level: "warn", Area: "install", Msg: "Claude Code permission rules are missing", Fix: "sunstack install --claude"})
		}
	}
	return cs
}
