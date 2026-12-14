package core

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const tmuxPosition = "#{session_name}:#{window_index}.#{pane_index}"
const sidecarSuffix = ".sunstack.json"

type savedPane struct {
	pane      string // live ID only for the current recovery pass
	Position  string `json:"position"`
	Cwd       string `json:"cwd"`
	Tool      string `json:"tool"`
	SessionID string `json:"session_id"`
	Launcher  string `json:"launcher,omitempty"`
	Agent     string `json:"agent,omitempty"`
}

type layoutPane struct {
	id, cwd, command string
}

func layoutPanes(socket string) (map[string]layoutPane, error) {
	b, err := quickTmux(socket, "list-panes", "-a", "-F", tmuxPosition+"\t#{pane_id}\t#{pane_current_path}\t#{pane_current_command}")
	if err != nil {
		return nil, fail(ExitFail, "tmux", "cannot list panes: %v", err)
	}
	panes := map[string]layoutPane{}
	for _, line := range strings.Split(string(b), "\n") {
		if f := strings.Split(line, "\t"); len(f) == 4 {
			panes[f[0]] = layoutPane{f[1], f[2], f[3]}
		}
	}
	return panes, nil
}

// A wrapper may still be waiting for its CLI. Match a unique configured
// command in that process's ancestry, never words in a prompt or a sibling.
func wrapperLauncher(s *HostSession, cfg *LaunchConfig) string {
	cmd, done := quick("ps", "-ww", "-o", "pid=,ppid=,args=", "-t", s.TTY)
	defer done()
	b, err := cmd.Output()
	if err != nil {
		return ""
	}
	procs := map[string][]string{}
	for _, line := range strings.Split(string(b), "\n") {
		if f := strings.Fields(line); len(f) >= 3 {
			procs[f[0]] = f[1:]
		}
	}
	found := ""
	for pid := strconv.Itoa(s.PID); len(procs[pid]) > 0; {
		p := procs[pid]
		delete(procs, pid)
		pid = p[0]
		args := p[1:]
		if len(args) > 1 && interpreter.MatchString(filepath.Base(args[0])) {
			args = args[1:]
		}
		for name, l := range cfg.Launchers {
			if l.Tool != s.Tool || len(l.Cmd) == 0 || len(l.Cmd) > len(args) || filepath.Base(args[0]) == s.Tool {
				continue
			}
			program := args[0]
			if !strings.Contains(l.Cmd[0], "/") {
				program = filepath.Base(program)
			}
			if program == expandHome(l.Cmd[0]) && slices.Equal(args[1:len(l.Cmd)], l.Cmd[1:]) {
				// A wrapper alone cannot establish environment overrides.
				if len(l.Env) > 0 {
					return ""
				}
				if found != "" && found != name {
					return ""
				}
				found = name
			}
		}
	}
	return found
}

// The fork compares the layout to "last" *after* the hook. Identical
// command lines (e.g. claude -c) can now refer to different sessions.
// An ignored line makes that change visible to cmp and binds both files.
var layoutStamp = regexp.MustCompile(`(?m)^# sunstack [0-9a-f]{64}\n\z`)

func stamp(layout, side []byte) []byte {
	h := sha256.New()
	h.Write(layout)
	h.Write(side)
	return fmt.Appendf(nil, "# sunstack %x\n", h.Sum(nil))
}

var claimArg = regexp.MustCompile(`(--token(?:[ \t]+|=)["']?)[a-zA-Z0-9_-]+`)

// Include non-default Codex accounts in both identification and duplicate checks.
func (cfg *LaunchConfig) codexHomes() []string {
	homes := []string{codexHome()}
	for _, l := range cfg.Launchers {
		if d := expandHome(l.Env["CODEX_HOME"]); l.Tool == "codex" && d != "" && !slices.ContainsFunc(homes, func(h string) bool { return SamePath(h, d) }) {
			homes = append(homes, d)
		}
	}
	return homes
}

// SaveTmux joins the plugin's tab-separated layout to the live session
// scan. Only the position survives a restart, never the old pane ID.
func SaveTmux(path, socket string, out io.Writer) error {
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	lines := strings.Split(string(b), "\n")
	var records [][]string
	for i, line := range lines {
		f := strings.SplitN(line, "\t", 11)
		if len(f) != 11 || f[0] != "pane" {
			continue
		}
		f[10] = claimArg.ReplaceAllString(f[10], "${1}****")
		lines[i] = strings.Join(f, "\t")
		records = append(records, f)
	}
	if len(records) == 0 {
		return fail(ExitFail, "layout", "no pane records in tmux-resurrect file")
	}
	// Redact even if a later session scan or sidecar write fails.
	layout := []byte(strings.Join(lines, "\n"))
	if !bytes.Equal(layout, b) {
		if err := writeAtomic(path, layout); err != nil {
			return err
		}
		fmt.Fprintln(out, "redacted claim tokens in tmux-resurrect commands")
	}
	layout = layoutStamp.ReplaceAll(layout, nil)
	if !bytes.HasSuffix(layout, []byte("\n")) {
		layout = append(layout, '\n')
	}
	panes, err := layoutPanes(socket)
	if err != nil {
		return err
	}
	cfg, err := LoadLaunch()
	if err != nil {
		return err
	}
	sessions, notes := scanSessionsIn(cfg.codexHomes()...)
	for _, note := range notes {
		fmt.Fprintln(out, note)
	}
	byPane := map[string][]*HostSession{}
	for _, s := range sessions {
		if s.Kind != "background" && s.Pane != "" && s.socket == socket {
			byPane[s.Pane] = append(byPane[s.Pane], s)
		}
	}
	dup := DuplicateSessions(sessions)
	saved := []savedPane{}
	for _, f := range records {
		pos := f[1] + ":" + f[2] + "." + f[5]
		p := panes[pos]
		matches := byPane[p.id]
		if len(matches) == 0 && f[9] != "claude" && f[9] != "codex" && !strings.Contains(f[10], "claude") && !strings.Contains(f[10], "codex") {
			continue
		}
		cwd := strings.Replace(strings.TrimPrefix(f[7], ":"), `\ `, " ", 1)
		if len(matches) != 1 || !IsSessionID(matches[0].SessionID) || dup[matches[0].SessionID] != nil {
			fmt.Fprintln(out, pos, "skipped: no unique live session ID")
			continue
		}
		s := matches[0]
		pid, _, ok := paneToolProc(socket, p.id, s.Tool)
		if !ok || pid != s.PID || !SamePath(p.cwd, cwd) || f[9] != p.command {
			fmt.Fprintln(out, pos, "skipped: foreground process or folder changed")
			continue
		}
		entry := savedPane{Position: pos, Cwd: p.cwd, Tool: s.Tool, SessionID: s.SessionID, Launcher: s.Launcher}
		if entry.Launcher == "" {
			entry.Launcher = readRan(s.SessionID).Launcher
		}
		if entry.Launcher == "" {
			entry.Launcher = wrapperLauncher(s, cfg)
		}
		if team, err := FindProject(p.cwd); err == nil {
			for _, h := range team.HeldBy(s.SessionID, "", "") {
				entry.Agent = h.L.Label(h.ID)
			}
		}
		saved = append(saved, entry)
		name := entry.Launcher
		if name == "" {
			name = "unknown (will use host default)"
		}
		fmt.Fprintln(out, pos, "saved", s.Tool, s.SessionID, "launcher", name)
	}
	data, err := json.MarshalIndent(saved, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := publishFile(path+sidecarSuffix, data, 0o600, true); err != nil {
		return err
	}
	return writeAtomic(path, append(layout, stamp(layout, data)...))
}

func readLayout(path string) ([]savedPane, error) {
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	layout, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path + sidecarSuffix)
	if err != nil {
		return nil, err
	}
	mark := layoutStamp.Find(layout)
	if mark == nil || !bytes.Equal(mark, stamp(bytes.TrimSuffix(layout, mark), data)) {
		return nil, fail(ExitFail, "layout", "sidecar does not match the tmux-resurrect file")
	}
	var saved []savedPane
	if err := json.Unmarshal(data, &saved); err != nil {
		return nil, err
	}
	return saved, nil
}

// RestoreTmux resumes the sessions in an explicitly restored layout. On
// automatic startup the parent process owns the entire recovery pass.
func RestoreTmux(path, socket string, out io.Writer) error {
	if os.Getenv("SUNSTACK_LAYOUT_ONLY") == "1" {
		return nil
	}
	saved, err := readLayout(path)
	if err != nil {
		return err
	}
	cfg, err := LoadLaunch()
	if err != nil {
		return err
	}
	panes, err := layoutPanes(socket)
	if err != nil {
		return err
	}
	var stop error
	for i, p := range saved {
		target := panes[p.Position]
		if stop != nil {
			fmt.Fprintln(out, p.Position, "skipped: restore stopped")
			continue
		}
		if target.id == "" || !SamePath(target.cwd, p.Cwd) {
			fmt.Fprintln(out, p.Position, "skipped: missing pane or different folder")
			continue
		}
		name, note := p.Launcher, ""
		if name == "" {
			name, note = cfg.Default[p.Tool], " (unknown launcher, host default)"
			if name == "" {
				name = p.Tool
			}
		}
		r, err := Reopen(ReopenOptions{SessionID: p.SessionID, Socket: socket, Pane: target.id, Launcher: name, restore: &p})
		if err != nil {
			fmt.Fprintln(out, p.Position, "skipped:", err, note)
			if e, ok := err.(*Error); ok && (e.Reason == "scan_failed" || e.Reason == "tmux" || e.Reason == "launch_config") {
				stop = err
			}
			continue
		}
		fmt.Fprintf(out, "%s resumed %s %s in %s with %s%s\n", p.Position, r.Tool, p.SessionID, r.Pane, name, note)
		if i+1 < len(saved) {
			time.Sleep(200 * time.Millisecond)
		}
	}
	return stop
}
