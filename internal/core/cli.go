package core

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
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

	// readOnly: Sunstack lists and reads its sessions, and knows it as a
	// caller, so that it does not pass for the user. It cannot start one,
	// resume one or type into one yet.
	readOnly bool
	// limits say what is not told of its sessions, or not proven.
	limits []string
	// sessionUntold: a running process may not tell which session it has. While
	// such a one runs, a record of this CLI may be its session.
	sessionUntold bool

	minimum      string // the oldest version Sunstack is tested with
	homeVar      string // the variable that selects its folder with the login and the records
	paneName     func(cmd string) bool
	launcherHome bool // a launcher that sets homeVar has records of its own, which the default place does not show

	// Start and resume.
	access      map[string]string                         // the options for each access level it has
	effortWords bool                                      // its models name effort levels of their own
	modelFlags  func(model, effort string) string         // options for both, each empty when not asked for
	titleFlag   func(name string) string                  // starts it with a title; "" when this version cannot
	nameStarted func(socket, pane, title string)          // titles it once it has started, for one that cannot at its start
	envWords    func(env map[string]string) []string      // options that carry a launcher's variables to the commands it runs
	resumeWord  string                                    // between the program and the session's ID
	promptWord  string                                    // before a first prompt, for one that takes it with an option
	skillMark   string                                    // before a skill's name in a prompt; none: it gets no messages and no agent
	readFile    func(path string) string                  // the prompt that has it read a file and follow it
	withImages  func(path string, images []string) string // the same, with pictures that the file names; none: not known to read them
	commandRan  func(socket, pane, word string)           // after a slash command of its own ran

	// Records.
	record         func(sid string) string                                      // the file of a session
	origin         func(sid, home string) (cwd string, ok bool)                 // the folder a session ran in
	recordID       func(path string) string                                     // the session a file is of
	turns          func(part []byte) []ChatTurn                                 // prompts and replies
	activity       func(path string) Activity                                   // its last ones
	modelNamed     func(e *modelRecord) string                                  // the model a record names
	subagents      func(s *Session, add func(id, path string))                  // the records of its subagents
	title          *cliTitle                                                    // where it keeps a session's title
	turnLine       func(t *transcript, e *turnRecord, held bool)                // what a record says of the last turn
	turnState      func(path string) (state, id string)                         // the last turn, when only its record tells: idle, busy or unknown
	reported       func(pid int) *HostSession                                   // what the CLI itself says of its process
	stopped        func(screen string) bool                                     // the screen says that the last turn was stopped, for one whose record does not
	recordOf       func(socket, pane string, pid int, started time.Time) string // the file of a running process
	recordByPrompt func(socket, pane string, tr *transcript) *transcript        // or found by the prompt just typed
	usage          *cliUsage                                                    // its tokens

	// Running sessions.
	scanned         func() bool                                                    // a scan can list them on this host
	scan            func(in *scanInput) ([]*HostSession, error)                    // from the processes
	records         func(dirs []string, archived bool) (rows []*Session, left int) // every record; left: archived ones not asked for
	recordElsewhere func(sid string) string                                        // the file of a session in another home
	foundDirs       func() []string                                                // its other config folders, looked for now
	keptDirs        func() []string                                                // or as found before
	home            func() string                                                  // the default folder that homeVar replaces
	running         func(p paneInfo, pid int) *HostSession                         // the session of one process
	stateNow        func(s *liveSession, p *followedPane)                          // its state, with no look at other processes
	waitsOnScreen   bool                                                           // it reports no waiting state: its pane is read
	screenState     func(screen string) string                                     // its state, for one that only its screen tells
	attach          func(job, dir string) string                                   // the command that shows a background session

	// For a CLI whose windows do not tell their session.
	held          *heldStore                                                                             // what the last scan proved of its records
	heldElsewhere func(sid string, issues []ScanIssue) (unheld bool, err error)                          // may a session be resumed
	launched      func(o ReopenOptions, pane string, pid int, started time.Time, ss []*HostSession) bool // a resume runs that session

	// Its commands can run away from its pane's terminal, without the tmux
	// variables, so the pane of a caller is found another way.
	commandsApart bool
	callerPlace   func(id, socket, server string) launchTarget
	sandboxed     func() bool // this command runs in its sandbox, which hides tmux and ps

	named    *regexp.Regexp // a prompt that names it as a co-worker
	coworker string         // which the hint then calls so

	// The screen in a tmux pane.
	screen     *cliScreen
	trust      []trustScreen                    // its trust screens (prompts.go)
	lateScreen func(socket, pane string) string // what to say of one that may still come

	asks     *cliAsks     // its approval prompts and questions (asks.go)
	question *cliQuestion // its question tool, whose pick may give a grant
}

// cliScreen is how a CLI draws its input box. Whether Sunstack may type
// into a pane is decided by these.
type cliScreen struct {
	mark      func(line string) string                       // the prompt mark at the start of a line of the box
	line      func(tail []string) (text string, ok bool)     // the input line, and what is typed in it
	area      func(tail []string) []string                   // the box and what is under it, the whole tail with none
	box       func(lines []string) (start, end int, ok bool) // the rows of the box
	started   func(tail []string) bool                       // it is done starting; nil: once the box is there
	insert    func(line string) bool                         // a line that shows vim's insert mode
	typed     func(rows []string, at int) bool               // the row, which looks like a menu's chosen option, is surely the input line; nil: none looks so
	hintNoise string                                         // what it draws around the hint of an empty box
	hardSpace bool                                           // a no-break space can follow the mark
}

// cliTitle is how a CLI keeps the title of a session.
type cliTitle struct {
	where          func(sid string) (path string, mark []byte) // the file, and what a line with the title has
	read           func(line []byte, sid string) (title string, ok bool)
	noneIsUntitled bool // with no such line it was never named
}

// cliUsage is how a CLI's records tell of tokens (usage.go).
type cliUsage struct {
	places   func(cfg *LaunchConfig) [][2]string   // each home, and the folder in it
	id       func(path string) string              // the session a file is of, "" for another file
	skip     func(dir string) bool                 // a folder that holds none
	names    func(root *os.Root) map[string]string // session names kept apart
	meta     func(u *usageRead, e *usageRecord) (skip bool)
	event    func(u *usageRead, e *usageRecord, p *usagePoint) (keep bool)
	reviewer string // the model of its automatic reviews
}

// cliQuestion is a CLI's own tool to ask the user, for grants (grantpick.go).
type cliQuestion struct {
	tool     string
	on       func(Prompts) bool // the user's switch for it
	input    func(question string) map[string]any
	shown    bool                                                   // its hooks say which call showed the question
	inPrompt func(prompt string) (question, answer string, ok bool) // the pick comes back as a prompt
}

// cliModules is the registry, in the order of every list.
var (
	cliModules                  []*cliModule
	claudeCLI, codexCLI, agyCLI *cliModule
)

// The modules use the rest of the package, which asks the registry, so it is
// filled here and not at its declaration.
func init() {
	claudeCLI, codexCLI, agyCLI = newClaude(), newCodex(), newAgy()
	cliModules = []*cliModule{claudeCLI, codexCLI, agyCLI}
	codexHookReview.reply = answerHookReview
	codexCLI.trust = []trustScreen{codexHookReview}
	for _, name := range cliInFront() {
		trustScreens = append(trustScreens, cliNamed(name).trust...)
	}
}

// cliNamed is the module of a name, nil when there is none.
func cliNamed(name string) *cliModule {
	for _, c := range cliModules {
		if c.name == name {
			return c
		}
	}
	return nil
}

// cliOf is the module of a session's tool. For a tool that is not in the
// registry it is a module that has nothing.
func cliOf(tool string) *cliModule {
	if c := cliNamed(tool); c != nil {
		return c
	}
	return &cliModule{name: tool, label: tool}
}

// readCLIs are the CLIs whose sessions Sunstack can read, in order.
func readCLIs() (names []string) {
	for _, c := range cliModules {
		names = append(names, c.name)
	}
	return names
}

// CLINames are the CLIs Sunstack can work with: start, resume, type.
func CLINames() (names []string) {
	for _, c := range cliModules {
		if !c.readOnly {
			names = append(names, c.name)
		}
	}
	return names
}

// CLISupported reports whether Sunstack can work with that CLI.
func CLISupported(tool string) bool { return slices.Contains(CLINames(), tool) }

// MessageCLIs are the CLIs that show a waiting message and can work as an
// agent: Sunstack's hooks and skills are in them.
func MessageCLIs() (names []string) {
	for _, name := range CLINames() {
		if cliOf(name).skillMark != "" {
			names = append(names, name)
		}
	}
	return names
}

func takesMessages(tool string) bool { return slices.Contains(MessageCLIs(), tool) }

// checkMessages refuses a CLI that gets no messages, nil for any other.
func checkMessages(tool string) error {
	if c := cliNamed(tool); c != nil && !takesMessages(tool) {
		return fail(ExitUsage, "not_supported", "%s (%s) shows no Sunstack messages and works as no agent yet: hand it a prompt with sunstack drive", c.name, c.label)
	}
	return nil
}

// DefaultCLI starts when nothing says which one.
func DefaultCLI() string { return cliModules[0].name }

// cliLabels is the list as the user reads it.
func cliLabels() string {
	var n []string
	for _, name := range CLINames() {
		n = append(n, cliOf(name).label)
	}
	return choice(n)
}

// CLIChoice is the list for a message: "claude or codex".
func CLIChoice() string { return choice(CLINames()) }

func choice(n []string) string {
	if len(n) < 2 {
		return strings.Join(n, "")
	}
	return strings.Join(n[:len(n)-1], ", ") + " or " + n[len(n)-1]
}

// CheckCLI refuses a tool Sunstack cannot work with. what is the start of
// the message for one it does not know, such as "--tool must be".
func CheckCLI(tool, what string) error {
	if c := cliNamed(tool); c != nil && c.readOnly {
		return fail(ExitUsage, "not_supported", "%s (%s) is not supported yet: Sunstack only reads its sessions", c.name, c.label)
	}
	if !CLISupported(tool) {
		return fail(ExitUsage, "usage", "%s %s", what, CLIChoice())
	}
	return nil
}

// homedCLI is the CLI whose records are where its launcher says, else one
// with none.
func homedCLI() *cliModule {
	for _, c := range cliModules {
		if c.launcherHome {
			return c
		}
	}
	return &cliModule{home: func() string { return "" }}
}

// callerSession is the session ID this CLI gave the command, and whether all
// its variables agree on it.
func (c *cliModule) callerSession() (id string, same bool) {
	same = true
	for _, k := range c.sessionVars {
		v := os.Getenv(k)
		if id == "" {
			id = v
		}
		same = same && (v == "" || v == id)
	}
	return id, same
}

// sandboxedIn is the label of the CLI whose sandbox this command runs in,
// which hides tmux and ps, empty for none.
func sandboxedIn() string {
	for _, c := range cliModules {
		if c.sandboxed != nil && c.sandboxed() {
			return c.label
		}
	}
	return ""
}

// CLISandboxed reports whether this command runs in that CLI's sandbox, so
// that it cannot find its own pane.
func CLISandboxed(tool string) bool {
	f := cliOf(tool).sandboxed
	return f != nil && f()
}

// CLICommandsApart reports whether that CLI can run a command away from its
// pane's terminal.
func CLICommandsApart(tool string) bool { return cliOf(tool).commandsApart }

// CLILabel is the CLI as the user reads it.
func CLILabel(tool string) string { return toolName(tool) }

// AttachCommand shows a background session of that CLI, empty for a CLI with
// none. dir is its config folder when that is not the default one.
func AttachCommand(tool, job, dir string) string {
	if f := cliOf(tool).attach; f != nil {
		return f(job, dir)
	}
	return ""
}

// cliOfPane is the CLI that tmux's name of a pane's command tells, or "".
func cliOfPane(cmd string) string {
	for _, c := range cliModules {
		if c.paneName != nil && c.paneName(cmd) {
			return c.name
		}
	}
	return ""
}

// CheckReadCLI refuses a tool whose sessions Sunstack cannot read.
func CheckReadCLI(tool, what string) error {
	if cliNamed(tool) == nil {
		return fail(ExitUsage, "usage", "%s %s", what, choice(readCLIs()))
	}
	return nil
}

// readOnlyPane is the refusal for an action on a pane that runs a CLI whose
// sessions Sunstack only reads, nil for any other pane.
func readOnlyPane(socket, pane string) error {
	for _, c := range cliModules {
		if c.readOnly && paneRunsTool(socket, pane, c.name) {
			return CheckCLI(c.name, "")
		}
	}
	return nil
}

// readOnlySession is that refusal for a session with a record on this host.
func readOnlySession(sid string) error {
	if !IsSessionID(sid) {
		return nil
	}
	if _, tool := findTranscript(sid); cliOf(tool).readOnly {
		return CheckCLI(tool, "")
	}
	return nil
}

// CLIResumes reports whether Sunstack can resume a session of that CLI.
func CLIResumes(tool string) bool { return cliOf(tool).resumeWord != "" }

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
	Supported bool     `json:"supported"` // Sunstack starts, resumes and types into its sessions
	Can       []string `json:"can"`
	Limits    []string `json:"limits,omitempty"`
}

// ListCLIs is the registry with each CLI's abilities, in the form for JSON. No
// command prints it yet.
func ListCLIs() []CLIAbilities {
	out := []CLIAbilities{}
	for _, c := range cliModules {
		out = append(out, CLIAbilities{c.name, c.label, !c.readOnly, c.can(), c.limits})
	}
	return out
}

// can names the optional abilities the module has.
func (c *cliModule) can() []string {
	can := []string{}
	for _, a := range []struct {
		name string
		has  bool
	}{
		{"start", c.modelFlags != nil},
		{"read_only", c.access["read-only"] != ""},
		{"resume", c.resumeWord != ""},
		{"question", c.question != nil},
		{"chat", c.turns != nil},
		{"title", c.title != nil},
		{"usage", c.usage != nil},
		{"type", c.screen != nil},
		{"images", c.withImages != nil},
		{"sessions", c.scan != nil},
		{"background", c.attach != nil},
	} {
		if a.has {
			can = append(can, a.name)
		}
	}
	return can
}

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
