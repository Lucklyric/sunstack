package setup

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Lucklyric/sunstack/internal/core"
)

// Codex: its plugin, and its rule file.

func newCodex() *cliSetup {
	return &cliSetup{
		name:      "codex",
		install:   codexInstallSteps,
		update:    codexUpdateSteps,
		uninstall: codexUninstallSteps,
		checks:    codexChecks,
		through:   [][]string{{"plugin", "marketplace", "add", Repo}, {"plugin", "marketplace", "upgrade", Marketplace}, {"plugin", "add", Plugin}},
	}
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

// UpdateCodex refreshes the marketplace snapshot and reinstalls the plugin.
func UpdateCodex(out io.Writer) error {
	if err := run(out, "codex", "plugin", "marketplace", "upgrade", Marketplace); err != nil {
		return err
	}
	return run(out, "codex", "plugin", "add", Plugin)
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

// codexRules lets Codex run sunstack without asking (outside the sandbox, so
// it can reach tmux), but always ask before amend, hire, rename, fire, kill,
// direct, answer and halt: when several rules match, Codex uses the strictest.
const codexRules = `# Managed by sunstack install. Codex runs sunstack without asking, except
# before any change to an agent's pillars, AGENT.md or the team objectives,
# before an agent is created, renamed or deleted, before a session is closed,
# before a directive or an answer is given in the user's name, before the
# team is halted or resumed, and before this host joins, leaves or changes an org.
prefix_rule(
    pattern = ["sunstack"],
    decision = "allow",
    justification = "Sunstack's everyday commands (as, save, check, send, board and the rest) are safe to run.",
)
prefix_rule(
    pattern = ["sunstack", "amend"],
    decision = "prompt",
    justification = "Sunstack amend changes pillars, an AGENT.md or the team objectives; the user must approve it.",
)
prefix_rule(
    pattern = ["sunstack", "hire"],
    decision = "prompt",
    justification = "Sunstack hire creates an agent and its prompt; the user must approve it.",
)
prefix_rule(
    pattern = ["sunstack", "rename"],
    decision = "prompt",
    justification = "Sunstack rename changes an agent's ID; the user must approve it.",
)
prefix_rule(
    pattern = ["sunstack", "fire"],
    decision = "prompt",
    justification = "Sunstack fire deletes an agent; the user must approve it.",
)
prefix_rule(
    pattern = ["sunstack", "kill"],
    decision = "prompt",
    justification = "Sunstack kill closes a session's pane; the user must approve it.",
)
prefix_rule(
    pattern = ["sunstack", "clean"],
    decision = "prompt",
    justification = "Sunstack clean closes every idle session and leftover pane; the user must approve it.",
)
prefix_rule(
    pattern = ["sunstack", "direct"],
    decision = "prompt",
    justification = "Sunstack direct adds a directive in the user's name; only the user may do that.",
)
prefix_rule(
    pattern = ["sunstack", "answer"],
    decision = "prompt",
    justification = "Sunstack answer settles an agent's ask in the user's name; only the user may do that.",
)
prefix_rule(
    pattern = ["sunstack", "halt"],
    decision = "prompt",
    justification = "Sunstack halt pauses or resumes the whole team; only the user may do that.",
)
prefix_rule(
    pattern = ["sunstack", "hub", "init"],
    decision = "prompt",
    justification = "Sunstack hub init makes this host the hub of an org; only the user may do that.",
)
prefix_rule(
    pattern = ["sunstack", "hub", "invite"],
    decision = "prompt",
    justification = "Sunstack hub invite makes a code that lets another host into the org; only the user may do that.",
)
prefix_rule(
    pattern = ["sunstack", "hub", "revoke"],
    decision = "prompt",
    justification = "Sunstack hub revoke removes a host from the org; only the user may do that.",
)
prefix_rule(
    pattern = ["sunstack", "org", "join"],
    decision = "prompt",
    justification = "Sunstack org join joins this host to an org; only the user may do that.",
)
prefix_rule(
    pattern = ["sunstack", "org", "leave"],
    decision = "prompt",
    justification = "Sunstack org leave takes this host out of its org; only the user may do that.",
)
prefix_rule(
    pattern = ["sunstack", "org", "trust"],
    decision = "prompt",
    justification = "Sunstack org trust accepts another host's changed key; only the user may do that, after comparing fingerprints.",
)
prefix_rule(
    pattern = ["sunstack", "prompts"],
    decision = "prompt",
    justification = "Sunstack prompts lets started sessions pass Codex's hook review or Claude Code's folder trust check; only the user may choose that.",
)
prefix_rule(
    pattern = ["sunstack", "launch", "set"],
    decision = "prompt",
    justification = "Sunstack launch changes how this host starts Claude Code or Codex sessions (command, environment, options); only the user may choose that.",
)
prefix_rule(
    pattern = ["sunstack", "launch", "unset"],
    decision = "prompt",
    justification = "Sunstack launch changes how this host starts Claude Code or Codex sessions (command, environment, options); only the user may choose that.",
)
prefix_rule(
    pattern = ["sunstack", "launch", "default"],
    decision = "prompt",
    justification = "Sunstack launch changes how this host starts Claude Code or Codex sessions (command, environment, options); only the user may choose that.",
)
prefix_rule(
    pattern = ["sunstack", "launch", "use"],
    decision = "prompt",
    justification = "Sunstack launch changes how this host starts Claude Code or Codex sessions (command, environment, options); only the user may choose that.",
)
`

// CodexRulesPath is where the Codex exec-policy rule lives.
func CodexRulesPath() string {
	home := os.Getenv("CODEX_HOME")
	if home == "" {
		h, _ := os.UserHomeDir()
		home = filepath.Join(h, ".codex")
	}
	return filepath.Join(home, "rules", "sunstack.rules")
}

const codexRulesHeader = "# Managed by sunstack install."

// CodexRulesState says whether the Codex rule file is missing, ours and
// current, ours but outdated, or someone else's.
func CodexRulesState() string { return CodexRulesStateAt(CodexRulesPath()) }

// CodexRulesStateAt checks a launcher home without changing the caller's environment.
func CodexRulesStateAt(path string) string {
	st, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return "missing"
	}
	if err != nil || st.Mode()&os.ModeSymlink != 0 {
		return "foreign"
	}
	b, err := os.ReadFile(path)
	switch {
	case err != nil || !strings.HasPrefix(string(b), codexRulesHeader):
		return "foreign"
	case string(b) == codexRules:
		return "current"
	}
	return "outdated"
}

// SetCodexRules writes or removes the Codex rule file. It only ever replaces
// or deletes a file it wrote itself.
func SetCodexRules(add bool) error {
	path := CodexRulesPath()
	state := CodexRulesState()
	if state == "foreign" {
		return fmt.Errorf("%s exists and was not written by sunstack; merge the sunstack rules by hand", path)
	}
	if !add {
		if state == "missing" {
			return nil
		}
		return os.Remove(path)
	}
	if state == "current" {
		return nil
	}
	cur, _ := os.ReadFile(path)
	return replaceIfUnchanged(path, cur, []byte(codexRules), 0o644)
}

// CodexAutoReviewsApprovals reports whether Codex sends approval prompts to an
// automatic reviewer instead of the user, which makes the amend rule advisory.
func CodexAutoReviewsApprovals() bool {
	b, err := os.ReadFile(filepath.Join(filepath.Dir(filepath.Dir(CodexRulesPath())), "config.toml"))
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(b), "\n") {
		k, v, ok := strings.Cut(line, "=")
		if ok && strings.TrimSpace(k) == "approvals_reviewer" && !strings.Contains(v, "user") {
			return true
		}
	}
	return false
}
func codexInstallSteps(s *Steps) {
	s.Step("codex plugin", InstallCodex(s.Out))
	for _, n := range UpdateLaunchers(s.Out, "codex") {
		s.Failed("codex plugin through launcher " + n)
	}
	err := SetCodexRules(true)
	s.Step("codex rule", err)
	if err == nil {
		fmt.Fprintf(s.Out, "wrote %s: Codex may ask or route an automatic review before sunstack amend, hire, rename, fire, kill, direct, answer and halt\n", CodexRulesPath())
	}
	if CodexAutoReviewsApprovals() {
		fmt.Fprintln(s.Out, "note: your Codex config sets approvals_reviewer, so Codex approval prompts go to an automatic reviewer, not to you. The rule then cannot guarantee you see each amend; the skill still asks you before every rule change.")
	}
}

func codexUpdateSteps(s *Steps) {
	s.Step("codex plugin", UpdateCodex(s.Out))
	for _, n := range UpdateLaunchers(s.Out, "codex") {
		s.Failed("codex plugin through launcher " + n)
	}
	if CodexRulesState() == "outdated" {
		s.Step("codex rule", SetCodexRules(true))
	}
	// Codex binds a plugin hook's trust to the plugin's files, so a
	// new plugin version brings its hook review back.
	how := "answer it in each pane, run sunstack prompts --codex-hooks on so sunstack answers it (it trusts only Sunstack's own hooks), or ask a session for sunstack prompts trust-own <pane>"
	if core.LoadPrompts().CodexHooks == "on" {
		how = "sunstack answers it and trusts only Sunstack's own hooks (sunstack prompts --codex-hooks is on)"
	}
	fmt.Fprintf(s.Out, "Codex asks for its hook review at the next start of each session when the plugin changed. On this host: %s\n", how)
}

func codexUninstallSteps(s *Steps) {
	s.Step("codex plugin", UninstallCodex(s.Out))
	s.Step("codex rule", SetCodexRules(false))
}

func codexChecks() (cs []core.Check) {
	switch CodexRulesState() {
	case "current":
		cs = append(cs, core.Check{Level: "ok", Area: "install", Msg: "Codex may ask or route an automatic review before amend, hire, rename, fire, kill, direct, answer and halt (" + CodexRulesPath() + ")"})
	case "outdated":
		cs = append(cs, core.Check{Level: "warn", Area: "migrate", Msg: "Codex rules are from an older sunstack", Fix: "sunstack update"})
	case "foreign":
		cs = append(cs, core.Check{Level: "warn", Area: "install", Msg: CodexRulesPath() + " was not written by sunstack", Fix: "merge the sunstack rules by hand"})
	default:
		cs = append(cs, core.Check{Level: "warn", Area: "install", Msg: "Codex rules for amend, hire, rename, fire, kill, direct, answer and halt are missing", Fix: "sunstack install --codex"})
	}
	if cfg, err := core.LoadLaunch(); err == nil {
		var names []string
		for name, l := range cfg.Launchers {
			if l.Tool == "codex" && l.Env["CODEX_HOME"] != "" {
				names = append(names, name)
			}
		}
		sort.Strings(names)
		seen := map[string]bool{CodexRulesPath(): true}
		for _, name := range names {
			path := filepath.Join(core.ExpandHome(cfg.Launchers[name].Env["CODEX_HOME"]), "rules", "sunstack.rules")
			if seen[path] {
				continue
			}
			seen[path] = true
			state := CodexRulesStateAt(path)
			c := core.Check{Level: "ok", Area: "install", Msg: "Codex launcher " + name + ": rules " + state}
			if state != "current" {
				c.Level = "warn"
				c.Fix = "review the rules in that launcher's CODEX_HOME"
			}
			cs = append(cs, c)
		}
	}
	if CodexAutoReviewsApprovals() {
		cs = append(cs, core.Check{Level: "warn", Area: "install", Msg: "Codex approvals_reviewer sends approval prompts to an automatic reviewer; rule changes rely on the skill asking you"})
	}
	return cs
}
