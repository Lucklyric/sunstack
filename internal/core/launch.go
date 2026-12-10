package core

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// A launcher is a named way to start Claude Code or Codex on this host: a
// command prefix (a wrapper such as an account switcher), environment
// variables and options. Definitions are host-only (~/.sunstack/launch.json);
// projects and agents carry only a launcher's name, so they run on any host,
// falling back to the plain CLI where the name is not defined.

// Launcher is one definition.
type Launcher struct {
	Tool string            `json:"tool"`
	Cmd  []string          `json:"cmd,omitempty"`
	Env  map[string]string `json:"env,omitempty"`
	Args []string          `json:"args,omitempty"`
	// Model is the model the launcher's own command already runs (a
	// wrapper that picks it, such as a model router): a session on it gets
	// no --model. Models are the models it runs when given --model. Both
	// empty: any model. They describe the launcher for the skills that pick
	// one; sunstack never parses them out of the command.
	Model  string   `json:"model,omitempty"`
	Models []string `json:"models,omitempty"`
}

// ModelArg is the --model a session on l gets when model is asked: none
// when l runs its own model. It refuses a model the launcher's own
// command cannot run, and notes one outside its models list.
func (l Launcher) ModelArg(name, model string) (arg, note string, err error) {
	switch {
	case model == "":
		return "", "", nil
	case l.Model != "" && strings.EqualFold(l.Model, model):
		return "", "", nil
	case l.Model != "":
		return "", "", fail(ExitUsage, "model_fixed", "launcher %s runs %s itself; pick a launcher that runs %s (sunstack launch list shows each one's models)", name, l.Model, model)
	}
	for _, m := range l.Models {
		if strings.EqualFold(m, model) {
			return model, "", nil
		}
	}
	if len(l.Models) > 0 {
		note = fmt.Sprintf("launcher %s lists the models %s, not %s; passing --model %s anyway", name, strings.Join(l.Models, ", "), model, model)
	}
	return model, note, nil
}

// Describe is the launcher's models in words, for sunstack launch list.
func (l Launcher) Describe() string {
	switch {
	case l.Model != "":
		return "runs " + l.Model + " itself"
	case len(l.Models) > 0:
		return "models " + strings.Join(l.Models, ", ") + " (passed as --model)"
	}
	return "any model (--model)"
}

// ParseNames reads a list of names from a frontmatter value or a flag:
// "[a, b]", "a, b" or "a b".
func ParseNames(v string) []string {
	v = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(v), "["), "]"))
	var out []string
	for _, s := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' }) {
		if s = strings.Trim(s, `"'`); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// AgentLaunchers is the launchers: list of an agent's role file: the only
// launchers its sessions may start with. Empty: any launcher.
func AgentLaunchers(p *Project, id string) []string {
	v, _ := frontmatterValue(p.RolePath(id), "launchers")
	return ParseNames(v)
}

// LauncherWord is the launcher name or model of this host that an agent
// name repeats ("builder.opus", "builder.kimi"), or "". An agent runs on
// any launcher and model, so its name says its role or work instead.
func LauncherWord(name string) string {
	c, err := LoadLaunch()
	if err != nil {
		return ""
	}
	split := func(s string) []string {
		var out []string
		for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return strings.ContainsRune("-_.:/[] ", r) }) {
			if len(w) >= 3 && strings.Trim(w, "0123456789") != "" {
				out = append(out, w)
			}
		}
		return out
	}
	words := map[string]bool{}
	for n, l := range c.Launchers {
		words[n] = true
		for _, s := range append([]string{n, l.Model}, l.Models...) {
			for _, w := range split(s) {
				words[w] = true
			}
		}
	}
	name = strings.ToLower(name)
	if words[name] {
		return name
	}
	for _, w := range split(name) {
		if words[w] {
			return w
		}
	}
	return ""
}

// LaunchConfig is ~/.sunstack/launch.json.
type LaunchConfig struct {
	Launchers map[string]Launcher `json:"launchers,omitempty"`
	Default   map[string]string   `json:"default,omitempty"` // tool -> launcher name
}

var launcherNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
var envNameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// ValidLauncherName reports whether name may name a launcher.
func ValidLauncherName(name string) bool { return launcherNameRe.MatchString(name) }

func launchFile() string { return filepath.Join(Home(), "launch.json") }

// LoadLaunch reads this host's launchers; a missing file is an empty config.
func LoadLaunch() (*LaunchConfig, error) {
	c := &LaunchConfig{}
	b, err := os.ReadFile(launchFile())
	if os.IsNotExist(err) {
		return c, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, c); err != nil {
		return nil, fail(ExitFail, "launch_config", "%s is not valid JSON: %v", launchFile(), err)
	}
	return c, nil
}

// SaveLaunch writes this host's launchers.
func SaveLaunch(c *LaunchConfig) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(Home(), 0o755); err != nil {
		return err
	}
	return writeAtomic(launchFile(), append(b, '\n'))
}

// CheckLauncher validates a definition before it is saved.
func CheckLauncher(name string, l Launcher) error {
	switch {
	case !ValidLauncherName(name):
		return fail(ExitUsage, "usage", "launcher name %q: lowercase letters, digits and -, at most 32 characters", name)
	case name == "claude" || name == "codex":
		return fail(ExitUsage, "usage", "%s is the plain CLI and cannot be redefined; define another name and make it this host's default (sunstack launch default %s <name>)", name, name)
	case l.Tool != "claude" && l.Tool != "codex":
		return fail(ExitUsage, "usage", "a launcher's tool must be claude or codex")
	}
	if len(l.Cmd) > 0 && !launcherProgramOK(l.Cmd[0]) {
		return fail(ExitUsage, "usage", "a launcher's command must be an absolute path (or ~/...) or a command name found on PATH, not %q: a relative path would run something else in each project", l.Cmd[0])
	}
	for k := range l.Env {
		if !envNameRe.MatchString(k) {
			return fail(ExitUsage, "usage", "environment variable name %q is not valid", k)
		}
	}
	for _, s := range append(append([]string{}, l.Cmd...), l.Args...) {
		if strings.ContainsAny(s, "\n\r\x00") {
			return fail(ExitUsage, "usage", "keep line breaks out of a launcher's command and options")
		}
	}
	if l.Model != "" && len(l.Models) > 0 {
		return fail(ExitUsage, "usage", "use --model (the launcher runs that model itself) or --models (the models it runs with --model), not both")
	}
	for _, m := range append([]string{l.Model}, l.Models...) {
		if m != "" && !modelRe.MatchString(m) {
			return fail(ExitUsage, "usage", "invalid model %q: a model name or alias, like sonnet or gpt-5", m)
		}
	}
	return nil
}

// LaunchChoice is the launcher a new session uses and why.
type LaunchChoice struct {
	Name     string
	Launcher Launcher
	Why      string   // ask, agent, project, host default, built-in
	Notes    []string // names skipped on the way
}

// LaunchAsks are the places a launcher name may come from, most specific first.
type LaunchAsks struct {
	Ask, Agent, Project string
	// Allowed is the agent's launchers: list (empty: any), and Who the
	// agent, for the messages.
	Allowed []string
	Who     string
}

func (a LaunchAsks) allows(name string) bool {
	if len(a.Allowed) == 0 {
		return true
	}
	for _, n := range a.Allowed {
		if n == name {
			return true
		}
	}
	return false
}

func (a LaunchAsks) notAllowed(name string) error {
	return fail(ExitUsage, "not_allowed", "launcher %s is not in %s's launchers: %s; add it to its role.md (the save skill asks the user first) or pick one of those", name, a.Who, strings.Join(a.Allowed, ", "))
}

// ResolveLauncher picks the launcher for tool: the session's ask, the agent,
// the project, this host's default, then the plain CLI. A name this host does
// not define, or one for the other tool, is skipped with a note.
func ResolveLauncher(tool string, asks LaunchAsks) (*LaunchChoice, error) {
	c, err := LoadLaunch()
	if err != nil {
		return nil, err
	}
	out := &LaunchChoice{}
	try := func(name, why string) bool {
		if name == "" {
			return false
		}
		if !asks.allows(name) {
			out.Notes = append(out.Notes, "launcher "+name+" ("+why+") is not in "+asks.Who+"'s launchers; skipped")
			return false
		}
		if name == tool {
			out.Name, out.Launcher, out.Why = name, Launcher{Tool: tool}, why
			return true
		}
		l, ok := c.Launchers[name]
		switch {
		case name == "claude" || name == "codex":
			out.Notes = append(out.Notes, "launcher "+name+" ("+why+") is for "+name+", not "+tool+"; skipped")
		case !ok:
			out.Notes = append(out.Notes, "launcher "+name+" ("+why+") is not defined on this host; skipped")
		case l.Tool != tool:
			out.Notes = append(out.Notes, "launcher "+name+" ("+why+") is for "+l.Tool+", not "+tool+"; skipped")
		case len(l.Cmd) > 0 && !launcherProgramOK(l.Cmd[0]):
			out.Notes = append(out.Notes, "launcher "+name+" ("+why+") runs a relative path; skipped")
		default:
			out.Name, out.Launcher, out.Why = name, l, why
			return true
		}
		return false
	}
	if asks.Ask != "" {
		// A launcher the user named now must exist: starting on another
		// account or mode instead would be a surprise.
		if !asks.allows(asks.Ask) {
			return nil, asks.notAllowed(asks.Ask)
		}
		if try(asks.Ask, "asked") {
			return out, nil
		}
		return nil, fail(ExitUsage, "not_found", "%s; sunstack launch list shows this host's launchers", strings.TrimSuffix(out.Notes[len(out.Notes)-1], "; skipped"))
	}
	if try(asks.Agent, "agent") || try(asks.Project, "project") || try(c.Default[tool], "host default") {
		return out, nil
	}
	if !asks.allows(tool) {
		// Restricted: the first of the agent's launchers this host can use.
		for _, n := range asks.Allowed {
			if try(n, "agent's launchers") {
				return out, nil
			}
		}
		return nil, fail(ExitUsage, "not_allowed", "none of %s's launchers (%s) starts %s on this host; sunstack launch list shows this host's launchers", asks.Who, strings.Join(asks.Allowed, ", "), tool)
	}
	out.Name, out.Launcher, out.Why = tool, Launcher{Tool: tool}, "built-in"
	return out, nil
}

// ProjectLauncher is the launcher name in the nearest sunstack.json at or
// above dir (the project's data folder setting file), or "".
func ProjectLauncher(dir string) string {
	home, _ := os.UserHomeDir()
	for d := dir; ; d = filepath.Dir(d) {
		var c struct {
			Launcher string `json:"launcher"`
		}
		if b, err := os.ReadFile(filepath.Join(d, "sunstack.json")); err == nil && json.Unmarshal(b, &c) == nil {
			return c.Launcher
		}
		if filepath.Dir(d) == d || d == home {
			return ""
		}
	}
}

// Prefix is the shell text that starts the launcher's CLI, before the
// options sunstack adds: env assignments, the command, then the
// launcher's own options, each shell-quoted.
func (l Launcher) Prefix() string {
	var words []string
	if len(l.Env) > 0 {
		keys := make([]string, 0, len(l.Env))
		for k := range l.Env {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		words = append(words, "env")
		for _, k := range keys {
			words = append(words, ShellQuote(k+"="+expandHome(l.Env[k])))
		}
	}
	cmd := l.Cmd
	if len(cmd) == 0 {
		cmd = []string{l.Tool}
	}
	for i, s := range cmd {
		if i == 0 {
			s = expandHome(s)
		}
		words = append(words, ShellQuote(s))
	}
	for _, s := range l.Args {
		words = append(words, ShellQuote(s))
	}
	// Codex runs its commands in a shared background process with its own
	// environment, so env alone reaches Codex but not the commands it runs:
	// the same values go in as shell_environment_policy.set as well.
	if l.Tool == "codex" {
		keys := make([]string, 0, len(l.Env))
		for k := range l.Env {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			words = append(words, "-c", ShellQuote("shell_environment_policy.set."+k+"="+strconv.Quote(expandHome(l.Env[k]))))
		}
	}
	return strings.Join(words, " ")
}

// launcherProgramOK reports whether a launcher's program names the same file
// in every folder: an absolute path, ~/..., or a bare command name.
func launcherProgramOK(prog string) bool {
	switch {
	case prog == "":
		return false
	case filepath.IsAbs(prog), prog == "~", strings.HasPrefix(prog, "~/"):
		return true
	}
	return !strings.ContainsRune(prog, '/')
}

// Program is the executable the launcher runs first.
func (l Launcher) Program() string {
	if len(l.Cmd) == 0 {
		return l.Tool
	}
	return expandHome(l.Cmd[0])
}

// ExpandHome is expandHome for other packages (sunstack update).
func ExpandHome(s string) string { return expandHome(s) }

func expandHome(s string) string {
	if s == "~" || strings.HasPrefix(s, "~/") {
		h, _ := os.UserHomeDir()
		return filepath.Join(h, strings.TrimPrefix(s, "~"))
	}
	return s
}

// launcherConfigDirs are the Claude config folders this host's launchers set.
func launcherConfigDirs() []string {
	c, err := LoadLaunch()
	if err != nil {
		return nil
	}
	var out []string
	for _, l := range c.Launchers {
		if d := l.Env["CLAUDE_CONFIG_DIR"]; l.Tool == "claude" && d != "" {
			out = append(out, expandHome(d))
		}
	}
	return out
}

// AgentLauncher is the launcher: line of an agent's role file, or "".
func AgentLauncher(p *Project, id string) (string, bool) {
	return frontmatterValue(p.RolePath(id), "launcher")
}

// SetProjectLauncher writes the launcher name into dir's sunstack.json,
// keeping its other settings. It returns the file's path.
func SetProjectLauncher(dir, name string) (string, error) {
	if !ValidLauncherName(name) {
		return "", fail(ExitUsage, "usage", "invalid launcher name %q", name)
	}
	path := filepath.Join(dir, "sunstack.json")
	if st, err := os.Lstat(path); err == nil && !st.Mode().IsRegular() {
		// A link would copy what it points at into a file the user commits.
		return "", fail(ExitFail, "invalid", "%s is not a regular file; replace it with one first", path)
	}
	var m map[string]any
	if b, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(b, &m); err != nil || m == nil {
			return "", fail(ExitFail, "invalid", "%s is not a JSON object", path)
		}
	} else if !os.IsNotExist(err) {
		return "", err
	} else {
		m = map[string]any{}
	}
	m["launcher"] = name
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return "", err
	}
	return path, writeAtomic(path, append(b, '\n'))
}

// UpdateLaunch changes this host's launchers under a lock: it reads the
// file, applies change and writes it back, so two commands at once never
// lose each other's change.
func UpdateLaunch(change func(*LaunchConfig) error) error {
	unlock, err := LockDir(filepath.Join(Home(), "locks", "launch"), "the launcher file")
	if err != nil {
		return err
	}
	defer unlock()
	c, err := LoadLaunch()
	if err != nil {
		return err
	}
	if err := change(c); err != nil {
		return err
	}
	return SaveLaunch(c)
}

// SplitWords splits a launcher's --cmd, --args or --env value into words as
// a shell would: on spaces, except inside single or double quotes or after
// a backslash, so a value with a space ("PATH=/a b:/c") stays one word.
func SplitWords(s string) ([]string, error) {
	var out []string
	var w strings.Builder
	in, quote, esc := false, rune(0), false
	for _, r := range s {
		switch {
		case esc:
			w.WriteRune(r)
			esc, in = false, true
		case r == '\\' && quote != '\'':
			esc = true
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			w.WriteRune(r)
		case r == '\'' || r == '"':
			quote, in = r, true
		case r == ' ' || r == '\t':
			if in {
				out = append(out, w.String())
				w.Reset()
				in = false
			}
		default:
			w.WriteRune(r)
			in = true
		}
	}
	if quote != 0 || esc {
		return nil, fail(ExitUsage, "usage", "unclosed quote or a trailing backslash in %q", s)
	}
	if in {
		out = append(out, w.String())
	}
	return out, nil
}

// markLauncher records on a pane the launcher its CLI process pid started
// with, for the scan: "<name> <pid>", so a CLI started there later by hand is
// not taken for it.
func markLauncher(socket, pane, name string, pid int) {
	quickTmux(socket, "set-option", "-p", "-t", pane, "@sunstack_launcher", name+" "+strconv.Itoa(pid))
}
