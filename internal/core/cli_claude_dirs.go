package core

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Claude Code keeps one login, its live sessions and its plugins per config
// folder (CLAUDE_CONFIG_DIR, default ~/.claude). A host that runs several
// accounts side by side runs several folders, whatever tool made them. Sunstack
// finds them from the environment of running Claude processes and remembers
// them in a host-only list, so it lists every session and updates every
// folder's plugin.

// DefaultClaudeDir is ~/.claude.
func DefaultClaudeDir() string {
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".claude")
}

func claudeDirsFile() string { return filepath.Join(Home(), "claude-config-dirs.json") }

// ClaudeConfigDirs lists this host's Claude config folders other than the
// default: those named by running Claude processes and those seen before.
// Folders that no longer exist drop out; a newly seen one is remembered.
func ClaudeConfigDirs() []string { return claudeConfigDirs(true, &processTable{}) }

func claudeConfigDirs(remember bool, procs *processTable) []string {
	known := readClaudeDirs()
	seen := map[string]bool{realPath(DefaultClaudeDir()): true}
	out := []string{}
	add := func(d string) {
		if d == "" {
			return
		}
		if st, err := os.Stat(d); err != nil || !st.IsDir() {
			return
		}
		r := realPath(d)
		if seen[r] {
			return
		}
		seen[r] = true
		out = append(out, d)
	}
	for _, d := range known {
		add(d)
	}
	for _, d := range launcherConfigDirs() {
		add(d)
	}
	if os.Getenv("SUNSTACK_CLAUDE_AGENTS") == "" { // tests list their own folders
		for _, d := range runningClaudeDirs(procs) {
			if looksLikeClaudeDir(d) {
				add(d)
			}
		}
	}
	sort.Strings(out)
	if remember && !sameStrings(out, known) {
		if b, err := json.MarshalIndent(out, "", "  "); err == nil {
			_ = os.MkdirAll(Home(), 0o755)
			_ = writeAtomic(claudeDirsFile(), append(b, '\n'))
		}
	}
	return out
}

func readClaudeDirs() []string {
	var list []string
	if b, err := os.ReadFile(claudeDirsFile()); err == nil {
		_ = json.Unmarshal(b, &list)
	}
	sort.Strings(list)
	return list
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// claudeEnvs keeps the folders of the claude processes that this process has
// seen, by pid and start: the environment a process shows does not change, and
// ps takes long to print them all.
var claudeEnvs struct {
	sync.Mutex
	of map[string][]string
}

// runningClaudeDirs reads CLAUDE_CONFIG_DIR from the environment of each
// running claude process of this user.
func runningClaudeDirs(procs *processTable) []string {
	switch runtime.GOOS {
	case "windows":
		return nil
	case "linux":
		var out []string
		procs, _ := filepath.Glob("/proc/[0-9]*/environ")
		for _, p := range procs {
			comm, err := os.ReadFile(filepath.Join(filepath.Dir(p), "comm"))
			if err != nil || strings.TrimSpace(string(comm)) != "claude" {
				continue
			}
			env, err := os.ReadFile(p)
			if err != nil {
				continue
			}
			for _, kv := range bytes.Split(env, []byte{0}) {
				if v, ok := strings.CutPrefix(string(kv), "CLAUDE_CONFIG_DIR="); ok {
					out = append(out, v)
				}
			}
		}
		return out
	}
	// macOS: find the claude processes by their full name, then read their
	// environment, which ps prints after the command line.
	lines, err := procs.all()
	if err != nil {
		return nil
	}
	running := claudeProcs(lines) // pid -> pid and start
	if len(running) == 0 {
		return nil
	}
	claudeEnvs.Lock()
	defer claudeEnvs.Unlock()
	known := map[string][]string{} // only of those that run
	for _, key := range running {
		if dirs, ok := claudeEnvs.of[key]; ok {
			known[key] = dirs
		}
	}
	defer func() { claudeEnvs.of = known }()
	all := func() (dirs []string) {
		for _, d := range known {
			dirs = append(dirs, d...)
		}
		return dirs
	}
	for pid, key := range running {
		n, _ := strconv.Atoi(pid)
		if _, ok := known[key]; ok {
			continue
		}
		if env, ok := kernelEnv(n); ok {
			known[key] = claudeDirsFromEnv(env)
		}
	}
	if len(known) == len(running) {
		return all()
	}
	ec, edone := quick("ps", "axeww", "-o", "pid=,command=") // with a list of processes it is five times as slow (psTTY)
	defer edone()
	env, err := ec.Output()
	if err != nil {
		return all()
	}
	for _, l := range strings.Split(string(env), "\n") {
		if pid, _, _ := strings.Cut(strings.TrimSpace(l), " "); running[pid] != "" {
			known[running[pid]] = claudeDirsFromPS(l)
		}
	}
	return all()
}

// claudeProcs picks the claude processes from the lines of a processTable,
// each pid with what tells it from a later process of that number.
func claudeProcs(lines []string) map[string]string {
	out := map[string]string{}
	for _, l := range lines {
		if f := strings.Fields(l); len(f) > 7 && filepath.Base(strings.Join(f[7:], " ")) == "claude" {
			out[f[0]] = f[0] + " " + strings.Join(f[2:7], " ")
		}
	}
	return out
}

func claudeDirsFromEnv(env []string) []string {
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "CLAUDE_CONFIG_DIR="); ok && v != "" {
			return []string{v}
		}
	}
	return nil
}

var envStart = regexp.MustCompile(` [A-Za-z_][A-Za-z0-9_]*=`)

// claudeDirsFromPS takes CLAUDE_CONFIG_DIR from ps lines of a pid, then the
// command line with the environment after it.
func claudeDirsFromPS(ps string) []string {
	var out []string
	for _, l := range strings.Split(ps, "\n") {
		// The environment comes after the command line: the last match is
		// the environment's, not an argument that mentions the name.
		i := strings.LastIndex(l, " CLAUDE_CONFIG_DIR=")
		if i < 0 {
			continue
		}
		v := l[i+len(" CLAUDE_CONFIG_DIR="):]
		if j := envStart.FindStringIndex(v); j != nil {
			v = v[:j[0]]
		}
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// claudeEnv is the environment for a claude command on config folder dir
// ("" for the default), whatever folder the caller itself runs on.
func claudeEnv(dir string) []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "CLAUDE_CONFIG_DIR=") {
			env = append(env, kv)
		}
	}
	if dir != "" {
		env = append(env, "CLAUDE_CONFIG_DIR="+dir)
	}
	return env
}

// ClaudeEnv is claudeEnv for other packages (sunstack update).
func ClaudeEnv(dir string) []string { return claudeEnv(dir) }

// PlainEnv is this environment without the variable that a launcher or a
// wrapper sets to choose the config folder.
func PlainEnv() []string { return claudeEnv("") }

// claudeTranscriptIn finds session sid's transcript: first in config folder
// dir, then in every known folder.
func claudeTranscriptIn(dir, sid string) string {
	if sid == "" || filepath.Base(sid) != sid {
		return ""
	}
	dirs := []string{}
	if dir != "" {
		dirs = append(dirs, dir)
	}
	dirs = append(dirs, DefaultClaudeDir())
	dirs = append(dirs, readClaudeDirs()...)
	for _, d := range dirs {
		// Not a Glob: it reads each of the folders, which can be thousands.
		root := filepath.Join(d, "projects") + string(filepath.Separator)
		for _, p := range dirNames(root) {
			path := root + p + string(filepath.Separator) + sid + ".jsonl"
			if _, err := os.Lstat(path); err == nil {
				return path
			}
		}
	}
	return ""
}

// ClaudeHasSunstack reports whether config folder dir has the Sunstack
// plugin installed.
func ClaudeHasSunstack(dir string) bool {
	b, err := os.ReadFile(filepath.Join(dir, "plugins", "installed_plugins.json"))
	if err != nil {
		return false
	}
	var m struct {
		Plugins map[string]json.RawMessage `json:"plugins"`
	}
	if json.Unmarshal(b, &m) != nil {
		return false
	}
	_, ok := m.Plugins["sunstack@sunstack"]
	return ok
}

// claudeSessionsOf lists only the session of Claude process pid, from the
// config folder it runs on, so a lookup for one pane does not scan them all.
func claudeSessionsOf(pid int) ([]*HostSession, error) {
	if os.Getenv("SUNSTACK_CLAUDE_AGENTS") != "" {
		return claudeSessionsFrom(nil, pid) // tests list their folders in files
	}
	return claudeSessionsIn(processClaudeDir(pid), pid)
}

// processClaudeDir is the CLAUDE_CONFIG_DIR process pid runs with, or "".
func processClaudeDir(pid int) string {
	switch runtime.GOOS {
	case "windows":
		return ""
	case "linux":
		env, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/environ")
		if err != nil {
			return ""
		}
		for _, kv := range bytes.Split(env, []byte{0}) {
			if v, ok := strings.CutPrefix(string(kv), "CLAUDE_CONFIG_DIR="); ok {
				return v
			}
		}
		return ""
	}
	if env, ok := kernelEnv(pid); ok {
		return strings.Join(claudeDirsFromEnv(env), "")
	}
	cmd, done := quick("ps", "eww", "-o", "pid=,command=", "-p", strconv.Itoa(pid))
	defer done()
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	if d := claudeDirsFromPS(string(out)); len(d) > 0 {
		return d[0]
	}
	return ""
}

// looksLikeClaudeDir reports whether dir holds what Claude Code writes into
// its config folder, so a folder named only in a command line is not taken.
func looksLikeClaudeDir(dir string) bool {
	for _, n := range []string{".claude.json", "sessions", "projects", "settings.json"} {
		if _, err := os.Lstat(filepath.Join(dir, n)); err == nil {
			return true
		}
	}
	return false
}
