package core

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// tmux CHANGES: array hooks in 3.0, join-pane -f in 3.1, popups
// in 3.2, display-popup -T in 3.3, mirrored main layouts in 3.5.
const MinTmux = "3.5"

// Supported adapter baselines. Claude's background id/state fields arrived
// in 2.1.169. Codex 0.155 is the project's tested terminal baseline.
var adapterMinimum = map[string]string{"claude": "2.1.169", "codex": "0.155.0"}

type VersionInfo struct {
	Name        string `json:"name"`
	Tool        string `json:"tool"`
	Version     string `json:"version,omitempty"`
	Minimum     string `json:"minimum,omitempty"`
	Warning     string `json:"warning,omitempty"`
	Wrapper     bool   `json:"wrapper,omitempty"`
	PathVersion string `json:"path_version,omitempty"`
}

var versionNumber = regexp.MustCompile(`^(?:next-)?([0-9]+)\.([0-9]+)(?:\.([0-9]+))?([a-z]?)(?:[-+][a-zA-Z0-9.-]+)?$`)

func parseVersion(v string) ([3]int, bool) {
	var nums [3]int
	m := versionNumber.FindStringSubmatch(v)
	if m == nil {
		return nums, false
	}
	for i, s := range m[1:4] {
		if s != "" {
			v, err := strconv.Atoi(s)
			if err != nil {
				return nums, false
			}
			nums[i] = v
		}
	}
	return nums, true
}
func meetsVersion(v, min string) bool {
	a, ok := parseVersion(v)
	b, valid := parseVersion(min)
	return ok && valid && slices.Compare(a[:], b[:]) >= 0
}

// Keep neither arbitrary banners nor stderr. A probe must never inherit
// launcher arguments, a task prompt or a login/credential switching prefix.
type versionOutput []byte

func (b *versionOutput) Write(data []byte) (int, error) {
	if len(*b) < 512 {
		*b = append(*b, data[:min(len(data), 512-len(*b))]...)
	}
	return len(data), nil
}
func probeVersion(program, flag string) (string, string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, flag)
	cmd.WaitDelay = 200 * time.Millisecond
	var output versionOutput
	cmd.Stdout = &output
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", "version probe timed out"
		}
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, exec.ErrDot) {
			return "", "executable missing from PATH"
		}
		return "", "version probe failed"
	}
	for _, word := range strings.Fields(string(output)) {
		if word == "master" {
			return word, "unversioned development build"
		}
		if _, ok := parseVersion(word); ok {
			return word, ""
		}
	}
	return "", "unknown version"
}

var TmuxVersion = sync.OnceValue(func() VersionInfo {
	v, warn := probeVersion("tmux", "-V")
	info := VersionInfo{Name: "tmux", Tool: "tmux", Version: v, Minimum: MinTmux, Warning: warn}
	if warn == "" && !meetsVersion(v, MinTmux) {
		info.Warning = "main-right requires tmux " + MinTmux
		if !meetsVersion(v, "3.3") {
			info.Warning += ", titled popups require 3.3"
		}
		if !meetsVersion(v, "3.2") {
			info.Warning += ", workspace and recovery support requires 3.2"
		}
	}
	return info
})

func RequireTmux(action string) error {
	info := TmuxVersion()
	minimum := "3.2"
	switch action {
	case "main-right":
		minimum = MinTmux
	case "popup", "install":
		minimum = "3.3"
	}
	if _, ok := parseVersion(info.Version); !ok {
		return fail(ExitFail, "tmux_version_unknown", "cannot check tmux for %s: %s", action, info.Warning)
	}
	if !meetsVersion(info.Version, minimum) {
		return fail(ExitFail, "tmux_too_old", "%s needs tmux %s or later, found %s", action, minimum, info.Version)
	}
	return nil
}

// LauncherVersions reads this host's definitions. A direct executable is
// probed once even when several aliases use it. Wrappers are never executed.
func (c *LaunchConfig) LauncherVersions() []VersionInfo {
	all := map[string]Launcher{}
	for name := range adapterMinimum {
		all[name] = Launcher{Tool: name}
	}
	for name, l := range c.Launchers {
		all[name] = l
	}
	var names []string
	for name := range all {
		names = append(names, name)
	}
	slices.Sort(names)
	cache := map[string]VersionInfo{}
	probe := func(program string) VersionInfo {
		if v, ok := cache[program]; ok {
			return v
		}
		version, warning := probeVersion(program, "--version")
		v := VersionInfo{Version: version, Warning: warning}
		cache[program] = v
		return v
	}
	var result []VersionInfo
	for _, name := range names {
		l := all[name]
		v := VersionInfo{Name: name, Tool: l.Tool, Minimum: adapterMinimum[l.Tool]}
		program := l.Program()
		if len(l.Cmd) > 1 || !launcherProgramOK(program) || filepath.Base(program) != l.Tool || !ValidLauncherName(l.Tool) {
			v.Wrapper = true
			if _, err := exec.LookPath(program); err != nil || !launcherProgramOK(program) {
				v.Warning = "wrapper executable missing or unavailable"
			} else if len(l.Cmd) > 1 && ValidLauncherName(l.Tool) {
				// A trailing CLI executable can be identified without running
				// the wrapper. Its PATH version is only a reference.
				end := expandHome(l.Cmd[len(l.Cmd)-1])
				if path, err := exec.LookPath(l.Tool); err == nil && (end == l.Tool || (filepath.IsAbs(end) && SamePath(path, end))) {
					v.PathVersion = probe(l.Tool).Version
				}
			}
		} else {
			direct := probe(program)
			v.Version, v.Warning = direct.Version, direct.Warning
		}
		if v.Minimum == "" {
			v.Warning = strings.TrimSuffix("unknown tool ("+VisibleControls(program)+"), "+v.Warning, ", ")
		} else if !v.Wrapper && v.Warning == "" && !meetsVersion(v.Version, v.Minimum) {
			v.Warning = fmt.Sprintf("older than supported %s %s", v.Tool, v.Minimum)
		}
		result = append(result, v)
	}
	return result
}

func (v VersionInfo) String() string {
	version := v.Version
	if version == "" {
		version = "unknown"
	}
	s := fmt.Sprintf("%s (%s) version %s", v.Name, v.Tool, version)
	if v.Wrapper {
		s = fmt.Sprintf("%s runs %s through a wrapper, version not probed", v.Name, v.Tool)
		if v.PathVersion != "" {
			s += " (the CLI on PATH is " + v.PathVersion + ")"
		}
	}
	if v.Warning != "" {
		s += " — " + v.Warning
	}
	return s
}
