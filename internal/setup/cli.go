package setup

import (
	"io"
	"os/exec"
	"slices"

	"github.com/Lucklyric/sunstack/internal/core"
)

// cliSetup is how Sunstack is set up in one CLI. Each has a file of its own
// (cli_<name>.go). A CLI without one cannot be set up yet.
type cliSetup struct {
	name                       string
	install, update, uninstall func(s *Steps)
	checks                     func() []core.Check
	through                    [][]string // the plugin commands for a launcher of its own; the first may fail
	dirVar                     string     // a launcher that only sets this needs none of them
}

var clis []*cliSetup

// Filled here, not at the declaration: the steps ask it too.
func init() { clis = []*cliSetup{newClaude(), newCodex()} }

// Steps is what a run of install, update or uninstall works with.
type Steps struct {
	In     io.Reader
	Out    io.Writer
	Yes    bool
	Step   func(name string, err error) // the outcome of one step
	Failed func(what string)            // a step that said so already
}

// OnPath are the CLIs found on PATH.
func OnPath() (names []string) {
	for _, c := range clis {
		if _, err := exec.LookPath(c.name); err == nil {
			names = append(names, c.name)
		}
	}
	return names
}

// Install, Update and Uninstall run the steps of the named CLIs.
func Install(names []string, s *Steps)   { each(names, func(c *cliSetup) { c.install(s) }) }
func Update(names []string, s *Steps)    { each(names, func(c *cliSetup) { c.update(s) }) }
func Uninstall(names []string, s *Steps) { each(names, func(c *cliSetup) { c.uninstall(s) }) }

func each(names []string, f func(*cliSetup)) {
	for _, c := range clis {
		if slices.Contains(names, c.name) {
			f(c)
		}
	}
}

// Checks are the checks of the CLIs on PATH.
func Checks() (cs []core.Check) {
	each(OnPath(), func(c *cliSetup) { cs = append(cs, c.checks()...) })
	return cs
}
