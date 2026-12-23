package core

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
)

// The agent CLIs Sunstack works with. Each has a module: a file set of its
// own (cli_<name>*.go) that fills in one cliModule. The rest of Sunstack
// names no CLI: it asks the module of the session's tool, and a CLI that is
// not in the registry is an error, never taken for one that is.
//
// A module says what its CLI has. What it lacks is nil or empty, and only
// the feature that needs it is off.

// cliModule is what Sunstack knows of one CLI.
type cliModule struct {
	name    string // as --tool, records and grants have it
	label   string // as the user reads it
	program string // the name its process has

	// The variables it sets for the commands it runs: with its session's ID,
	// or only to say that it runs them. callerPrefix is for the ones of its
	// own that change between versions. None of them reach a new pane.
	sessionVars, markVars []string
	callerPrefix          []string

	// identityOnly: it is known as a caller, so that it does not pass for the
	// user. Everything else is not supported yet.
	identityOnly bool

	minimum  string // the oldest version Sunstack is tested with
	homeVar  string // the variable that selects its folder with the login and the records
	paneName func(cmd string) bool
}

// cliModules is the registry, in the order of every list.
var cliModules = []*cliModule{claudeCLI, codexCLI, agyCLI}

// cliNamed is the module of a name, nil when there is none.
func cliNamed(name string) *cliModule {
	for _, c := range cliModules {
		if c.name == name {
			return c
		}
	}
	return nil
}

// cliOf is the module of a session's tool when Sunstack can work with it.
// For any other it is a module that has nothing.
func cliOf(tool string) *cliModule {
	if c := cliNamed(tool); c != nil && !c.identityOnly {
		return c
	}
	return &cliModule{name: tool, label: tool}
}

// CLINames are the CLIs Sunstack can work with.
func CLINames() (names []string) {
	for _, c := range cliModules {
		if !c.identityOnly {
			names = append(names, c.name)
		}
	}
	return names
}

// CLISupported reports whether Sunstack can work with that CLI.
func CLISupported(tool string) bool { return slices.Contains(CLINames(), tool) }

// DefaultCLI starts when nothing says which one.
func DefaultCLI() string { return cliModules[0].name }

// CLIChoice is the list for a message: "claude or codex".
func CLIChoice() string {
	n := CLINames()
	if len(n) < 2 {
		return strings.Join(n, "")
	}
	return strings.Join(n[:len(n)-1], ", ") + " or " + n[len(n)-1]
}

// CheckCLI refuses a tool Sunstack cannot work with. what is the start of
// the message for one it does not know, such as "--tool must be".
func CheckCLI(tool, what string) error {
	if c := cliNamed(tool); c != nil && c.identityOnly {
		return fail(ExitUsage, "not_supported", "%s (%s) is not supported yet", c.name, c.label)
	}
	if !CLISupported(tool) {
		return fail(ExitUsage, "usage", "%s %s", what, CLIChoice())
	}
	return nil
}

// cliInFront are the names in the order to look for one in the foreground of
// a pane: a CLI that another one runs is there beside it.
func cliInFront() []string {
	n := CLINames()
	slices.Reverse(n)
	return n
}

// CLIAbilities is what one CLI has, for a client that offers actions by it.
type CLIAbilities struct {
	Name      string   `json:"name"`
	Label     string   `json:"label"`
	Supported bool     `json:"supported"`
	Can       []string `json:"can"`
}

// ListCLIs is the registry with each CLI's abilities. No command prints it
// yet.
func ListCLIs() []CLIAbilities {
	out := []CLIAbilities{}
	for _, c := range cliModules {
		out = append(out, CLIAbilities{c.name, c.label, !c.identityOnly, c.can()})
	}
	return out
}

// can names the optional abilities the module has.
func (c *cliModule) can() []string {
	can := []string{}
	for _, a := range []struct {
		name string
		has  bool
	}{} {
		if a.has {
			can = append(can, a.name)
		}
	}
	return can
}

// CLIsJSON is ListCLIs as JSON.
func CLIsJSON() ([]byte, error) { return json.Marshal(ListCLIs()) }

// callerVar reports whether a variable names a CLI session: a pane started
// from one must not inherit it.
func callerVar(name string) bool {
	for _, c := range cliModules {
		if slices.Contains(c.sessionVars, name) || slices.Contains(c.markVars, name) ||
			slices.ContainsFunc(c.callerPrefix, func(p string) bool { return strings.HasPrefix(name, p) }) {
			return true
		}
	}
	return false
}

// cliProcess is the CLI whose process has that name, nil for another program.
func cliProcess(comm string) *cliModule {
	for _, c := range cliModules {
		if filepath.Base(strings.TrimSpace(comm)) == c.program {
			return c
		}
	}
	return nil
}
