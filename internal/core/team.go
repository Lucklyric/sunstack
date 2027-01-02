package core

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Lucklyric/sunstack/internal/assets"
)

// Init creates sunstack/ in dir and maintains the AGENTS.md routing block and
// the .gitignore line. Re-running only fills in what is missing (design §6);
// with refresh it also replaces PROTOCOL.md and README.md, which Sunstack owns,
// with this version's text. PILLARS.md and BOARD.md are never replaced.
func Init(dir string, refresh bool) ([]string, error) {
	root, err := filepath.Abs(dir)
	if err != nil {
		return nil, fail(ExitFail, "fs", "%v", err)
	}
	var done []string
	agentsPath := filepath.Join(root, "AGENTS.md")
	agents, hasAgents, err := readMaybe(agentsPath)
	if err != nil {
		return nil, fail(ExitFail, "fs", "%v", err)
	}
	hadBlock := strings.Contains(string(agents), assets.RouteBegin)
	newAgents, changed, err := routeBlock(agents)
	if err != nil {
		return nil, err
	}
	ss := filepath.Join(root, "sunstack")
	// The team lives in a real folder here, never through a link that could
	// carry its files outside the project (FindProject refuses one too).
	if fi, err := os.Lstat(ss); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		return nil, fail(ExitFail, "not_a_team", "%s is a link; nothing was written. Make it a real folder, or run init in another folder", ss)
	} else if err != nil && !os.IsNotExist(err) {
		return nil, fail(ExitFail, "fs", "%v", err)
	}
	// Skill data alone may become a team.
	if entries, err := os.ReadDir(ss); err == nil && !onlySkillData(entries) {
		if _, err := os.Stat(filepath.Join(ss, "PROTOCOL.md")); err != nil {
			return nil, fail(ExitFail, "not_a_team", "%s already exists and is not a Sunstack team (no PROTOCOL.md); nothing was written. Run init in another folder, or move that folder", ss)
		}
	}
	for _, f := range []struct {
		name string
		data []byte
	}{
		{"README.md", assets.Readme()},
		{"PROTOCOL.md", assets.Protocol()},
		{"PILLARS.md", []byte(assets.PillarsTemplate)},
		{"BOARD.md", []byte(assets.TeamBoardTemplate)},
	} {
		path := filepath.Join(ss, f.name)
		cur, exists, _ := readMaybe(path)
		if exists && (!refresh || f.name == "PILLARS.md" || f.name == "BOARD.md" || bytes.Equal(cur, f.data)) {
			continue
		}
		if err := writeAtomic(path, f.data); err != nil {
			return nil, fail(ExitFail, "fs", "%v", err)
		}
		if exists {
			done = append(done, "refreshed sunstack/"+f.name+" (review the change with git diff)")
		} else {
			done = append(done, "created sunstack/"+f.name)
		}
	}
	if made, err := ensureTeamFile(ss); err != nil {
		return nil, fail(ExitFail, "fs", "%v", err)
	} else if made {
		done = append(done, "created sunstack/TEAM (the team's ID on every host; commit it)")
	}
	if changed {
		if err := writeAtomic(agentsPath, newAgents); err != nil {
			return nil, fail(ExitFail, "fs", "%v", err)
		}
		switch {
		case hadBlock:
			done = append(done, "refreshed the sunstack block in AGENTS.md")
		case hasAgents:
			done = append(done, "added the sunstack block to AGENTS.md")
		default:
			done = append(done, "created AGENTS.md with the sunstack block")
		}
	}
	gi := filepath.Join(root, ".gitignore")
	b, _, gerr := readMaybe(gi)
	if gerr != nil {
		return done, fail(ExitFail, "fs", "cannot read %s, left as it is: %v", gi, gerr)
	}
	if !hasLine(b, "sunstack/_local/") {
		if len(b) > 0 && b[len(b)-1] != '\n' {
			b = append(b, '\n')
		}
		b = append(b, "sunstack/_local/\n"...)
		if err := writeAtomic(gi, b); err != nil {
			return nil, fail(ExitFail, "fs", "%v", err)
		}
		done = append(done, "added sunstack/_local/ to .gitignore")
	}
	return done, nil
}

func hasLine(b []byte, line string) bool {
	for _, l := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(l) == line {
			return true
		}
	}
	return false
}

// routeBlock inserts or refreshes the routing block; a malformed block is an
// error and nothing is written.
func routeBlock(src []byte) ([]byte, bool, error) {
	s := string(src)
	nb, ne := strings.Count(s, assets.RouteBegin), strings.Count(s, assets.RouteEnd)
	switch {
	case nb == 0 && ne == 0:
		if s != "" && !strings.HasSuffix(s, "\n") {
			s += "\n"
		}
		if s != "" {
			s += "\n"
		}
		return []byte(s + assets.RoutingBlock), true, nil
	case nb == 1 && ne == 1 && strings.Index(s, assets.RouteBegin) < strings.Index(s, assets.RouteEnd):
		i := strings.Index(s, assets.RouteBegin)
		j := strings.Index(s, assets.RouteEnd) + len(assets.RouteEnd)
		if j < len(s) && s[j] == '\n' {
			j++
		}
		out := s[:i] + assets.RoutingBlock + s[j:]
		return []byte(out), out != s, nil
	}
	return nil, false, fail(ExitFail, "malformed_block", "AGENTS.md has an incomplete or repeated sunstack block (%d begin, %d end markers); fix it by hand, nothing was written", nb, ne)
}

// PersonalLibrary is ~/.sunstack/library, or $SUNSTACK_HOME/library.
func PersonalLibrary() string { return filepath.Join(Home(), "library") }

// Template finds a role template: personal library first, then built-in.
func Template(title string) ([]byte, string, bool) {
	if b, err := os.ReadFile(roleIn(filepath.Join(PersonalLibrary(), title))); err == nil {
		return b, "personal", true
	}
	if b, ok := assets.Template(title); ok {
		return b, "built-in", true
	}
	return nil, "", false
}

// LibraryEntry is one available template.
type LibraryEntry struct{ Title, Source, Summary string }

// Library lists personal and built-in templates; personal ones shadow built-in.
func Library() []LibraryEntry {
	seen := map[string]bool{}
	var out []LibraryEntry
	entries, _ := os.ReadDir(PersonalLibrary())
	for _, e := range entries {
		if b, err := os.ReadFile(roleIn(filepath.Join(PersonalLibrary(), e.Name()))); err == nil && e.IsDir() {
			out = append(out, LibraryEntry{e.Name(), "personal", Duty(b)})
			seen[e.Name()] = true
		}
	}
	for _, t := range assets.Titles() {
		if !seen[t] {
			b, _ := assets.Template(t)
			out = append(out, LibraryEntry{t, "built-in", Duty(b)})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Title < out[j].Title })
	return out
}

// Duty is the first line under "## Role" (or, failing that, under the first
// heading), for one-line summaries.
func Duty(agentMD []byte) string {
	lines := strings.Split(string(agentMD), "\n")
	if d := dutyUnder(lines, func(h string) bool { return h == "## Role" }); d != "" {
		return d
	}
	return dutyUnder(lines, func(h string) bool { return strings.HasPrefix(h, "## ") })
}

func dutyUnder(lines []string, match func(string) bool) string {
	for i, l := range lines {
		if match(strings.TrimSpace(l)) {
			for _, m := range lines[i+1:] {
				m = strings.TrimSpace(m)
				if strings.HasPrefix(m, "## ") {
					return ""
				}
				if m != "" {
					return strings.TrimPrefix(m, "- ")
				}
			}
		}
	}
	return ""
}

// setFrontmatter sets (or with val "" removes) keys in the leading --- block.
func setFrontmatter(doc []byte, kv [][2]string) ([]byte, error) {
	s := strings.ReplaceAll(string(doc), "\r\n", "\n")
	if !strings.HasPrefix(s, "---\n") {
		return nil, fail(ExitFail, "invalid_agent", "the role file must start with a --- frontmatter block")
	}
	end := strings.Index(s[4:], "\n---")
	if end < 0 {
		return nil, fail(ExitFail, "invalid_agent", "the role file's frontmatter is not closed with ---")
	}
	head, body := s[4:4+end], s[4+end:]
	lines := strings.Split(head, "\n")
	for _, p := range kv {
		idx := -1
		for i, l := range lines {
			if k, _, ok := strings.Cut(l, ":"); ok && strings.TrimSpace(k) == p[0] {
				idx = i
			}
		}
		switch {
		case p[1] == "" && idx >= 0:
			lines = append(lines[:idx], lines[idx+1:]...)
		case p[1] != "" && idx >= 0:
			lines[idx] = p[0] + ": " + p[1]
		case p[1] != "":
			lines = append(lines, p[0]+": "+p[1])
		}
	}
	return []byte("---\n" + strings.Join(lines, "\n") + body), nil
}

// instances lists hired IDs of a title.
func (p *Project) instances(title string) []string {
	var out []string
	for _, id := range p.Agents() {
		if id == title || strings.HasPrefix(id, title+".") {
			out = append(out, id)
		}
	}
	return out
}

// HireOptions are the inputs of `sunstack hire`.
type HireOptions struct {
	Title, Name string
	File        string // an approved role file draft (recruit)
	From        string // copy the role from this agent in the project
}

// Hire creates sunstack/<id>/ from a template or an approved draft.
func (p *Project) Hire(o HireOptions) (string, error) {
	if o.Title == "" {
		var b strings.Builder
		b.WriteString("missing_arguments: title\n")
		for _, e := range Library() {
			fmt.Fprintf(&b, "%s\t%s\t%s\n", e.Title, e.Source, e.Summary)
		}
		return "", &Error{Code: ExitUsage, Reason: "missing_arguments", Msg: "choose a template, or use the hire skill for a new role", Stdout: b.String()}
	}
	if !ValidPart(o.Title) || o.Title == "review" {
		return "", fail(ExitUsage, "usage", "invalid title: %s", o.Title)
	}
	if o.Name != "" && !ValidPart(o.Name) {
		return "", fail(ExitUsage, "usage", "invalid name: %s", o.Name)
	}
	if err := launcherNameCheck(o.Name); err != nil {
		return "", err
	}
	if o.File != "" && o.From != "" {
		return "", fail(ExitUsage, "usage", "use --file or --from, not both")
	}
	var doc []byte
	from := ""
	colleagues := p.instances(o.Title)
	if o.From == "" && o.File == "" && len(colleagues) > 0 {
		if _, _, ok := Template(o.Title); !ok {
			o.From = colleagues[0]
		}
	}
	switch {
	case o.From != "":
		if strings.SplitN(o.From, ".", 2)[0] != o.Title || !p.HasAgent(o.From) {
			return "", fail(ExitFail, "not_found", "no %s agent %s to copy the role from", o.Title, o.From)
		}
		b, err := os.ReadFile(p.RolePath(o.From))
		if err != nil {
			return "", fail(ExitFail, "fs", "%v", err)
		}
		doc, from = b, o.From
	case o.File != "":
		b, err := os.ReadFile(o.File)
		if err != nil {
			return "", fail(ExitFail, "no_candidate", "draft not found: %s", o.File)
		}
		if m := titleRe.FindSubmatch(b); m == nil || string(m[1]) != o.Title {
			return "", fail(ExitFail, "invalid_agent", "the draft's frontmatter must have title: %s", o.Title)
		}
		doc, from = b, "custom"
	default:
		b, _, ok := Template(o.Title)
		if !ok {
			return "", fail(ExitFail, "not_found", "no template %s; see sunstack library, or create a new role with the hire skill", o.Title)
		}
		doc = b
	}
	if o.Name == "" {
		return "", &Error{Code: ExitUsage, Reason: "missing_arguments", Msg: "every agent needs a name: sunstack hire " + o.Title + " <name>",
			Stdout: "missing_arguments: name\n" + strings.Join(colleagues, "\n") + "\n"}
	}
	id := o.Title + "." + o.Name
	if err := p.noSymlink(p.AgentDir(id)); err != nil {
		return "", err
	}
	unlock, err := p.lock(id)
	if err != nil {
		return "", err
	}
	defer unlock()
	if _, err := os.Lstat(p.AgentDir(id)); err == nil {
		return "", fail(ExitFail, "exists", "%s already exists", id)
	}
	kv := [][2]string{{"name", o.Name}, {"hired", time.Now().Format("2006-01-02")}}
	if from != "" {
		kv = append(kv, [2]string{"from", from})
	}
	doc, err = setFrontmatter(doc, kv)
	if err != nil {
		return "", err
	}
	// The role file is written last: an agent exists only once it is complete.
	if err := writeAtomic(filepath.Join(p.AgentDir(id), "context.md"), []byte(assets.ContextTemplate)); err != nil {
		return "", fail(ExitFail, "fs", "%v", err)
	}
	if err := writeAtomic(p.boardPath(id), []byte(assets.BoardTemplate)); err != nil {
		return "", fail(ExitFail, "fs", "%v", err)
	}
	if err := writeAtomic(filepath.Join(p.AgentDir(id), writeRoleFile), doc); err != nil {
		return "", fail(ExitFail, "fs", "%v", err)
	}
	src := "template=" + o.Title
	switch {
	case from == "custom":
		src = "custom"
		p.removeDraft(o.File)
	case from != "":
		src = "from=" + from
	}
	p.LogEvent("hire", id, src)
	return id, nil
}

// removeDraft deletes an approved draft once it is hired, if it was staged
// under _local/tmp/; drafts anywhere else belong to the user.
func (p *Project) removeDraft(file string) {
	abs, err := filepath.Abs(file)
	if err != nil {
		return
	}
	dir, err1 := filepath.EvalSymlinks(filepath.Dir(abs))
	tmp, err2 := filepath.EvalSymlinks(p.local("tmp"))
	if err1 != nil || err2 != nil {
		return
	}
	if rel, err := filepath.Rel(tmp, dir); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		os.Remove(filepath.Join(dir, filepath.Base(abs)))
		os.Remove(dir) // only succeeds when the folder is now empty
	}
}

// launcherNameCheck refuses an agent name that repeats one of this host's
// launchers or models: an agent is one person who works on any of them.
func launcherNameCheck(name string) error {
	if w := LauncherWord(name); name != "" && w != "" {
		return fail(ExitUsage, "launcher_name", "%q names this host's launcher or model %s, but an agent runs on any launcher and model; name it for its role or work, and pick the launcher or model per session (spawn --launcher, --model)", name, w)
	}
	return nil
}

// Rename gives an agent a new name within its title, keeping its files,
// context and pending messages. The agent must not be claimed.
func (p *Project) Rename(id, to string) error {
	if !ValidID(id) {
		return fail(ExitUsage, "usage", "invalid id: %s", id)
	}
	title := strings.SplitN(id, ".", 2)[0]
	parts := strings.Split(to, ".")
	if len(parts) != 2 || !ValidID(to) || parts[0] != title {
		return fail(ExitUsage, "usage", "the new id must be %s.<name>; a rename keeps the title", title)
	}
	if err := launcherNameCheck(parts[1]); err != nil {
		return err
	}
	if !p.HasAgent(id) {
		return fail(ExitFail, "not_found", "no agent %s", id)
	}
	first, second := id, to
	if second < first {
		first, second = second, first
	}
	unlock1, err := p.lock(first)
	if err != nil {
		return err
	}
	defer unlock1()
	unlock2, err := p.lock(second)
	if err != nil {
		return err
	}
	defer unlock2()
	if !p.HasAgent(id) {
		return fail(ExitFail, "not_found", "%s was removed while waiting", id)
	}
	if _, err := os.Lstat(p.AgentDir(to)); err == nil {
		return fail(ExitFail, "exists", "%s already exists", to)
	}
	if err := p.noSymlink(p.AgentDir(to)); err != nil {
		return err
	}
	claims, err := p.Claims(id)
	if err != nil {
		return err
	}
	if len(claims) > 0 {
		e := fail(ExitClaim, "occupied", "%s has %d active session(s); release them before renaming", id, len(claims))
		e.Stdout = claimLines(claims)
		return e
	}
	agentPath := p.RolePath(id)
	doc, err := os.ReadFile(agentPath)
	if err != nil {
		return fail(ExitFail, "fs", "%v", err)
	}
	doc, err = setFrontmatter(doc, [][2]string{{"name", parts[1]}})
	if err != nil {
		return err
	}
	if err := writeAtomic(agentPath, doc); err != nil {
		return fail(ExitFail, "fs", "%v", err)
	}
	if err := os.Rename(p.AgentDir(id), p.AgentDir(to)); err != nil {
		return fail(ExitFail, "fs", "%v", err)
	}
	for _, sub := range []string{"inbox", "tmp"} {
		if _, err := os.Stat(p.local(sub, id)); err == nil {
			os.Rename(p.local(sub, id), p.local(sub, to))
		}
	}
	// Its waiting and taken mail now names the new ID, so a reply from it
	// still closes the task it answers.
	mail, _ := filepath.Glob(filepath.Join(p.local("inbox", to), "*.md"))
	taken, _ := filepath.Glob(filepath.Join(p.local("inbox", to), ".taken", "*", "*.md"))
	for _, f := range append(mail, taken...) {
		if m, err := parseMessage(f); err == nil && m.To == id {
			p.setHeader(f, "to", to)
		}
	}
	p.LogEvent("rename", id, "to="+to)
	return nil
}

// uncommitted lists changed, untracked and ignored files under rel. known is
// false when git cannot tell (no git, not a repository, or an error).
func (p *Project) uncommitted(rel string) (lines []string, known bool) {
	out, err := exec.Command("git", "-C", p.Root, "status", "--porcelain", "--ignored", "--", rel).Output()
	if err != nil {
		return nil, false
	}
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if l != "" {
			lines = append(lines, l)
		}
	}
	return lines, true
}

// Fire deletes an agent that nobody holds, after checking for uncommitted
// content and pending messages (design §6).
func (p *Project) Fire(id string, discard bool) error {
	if !ValidID(id) {
		return fail(ExitUsage, "usage", "invalid id: %s", id)
	}
	if !p.HasAgent(id) {
		return fail(ExitFail, "not_found", "no agent %s", id)
	}
	unlock, err := p.lock(id)
	if err != nil {
		return err
	}
	defer unlock()
	if !p.HasAgent(id) {
		return fail(ExitFail, "not_found", "%s was removed while waiting", id)
	}
	claims, err := p.Claims(id)
	if err != nil {
		return err
	}
	if len(claims) > 0 {
		e := fail(ExitClaim, "occupied", "%s has %d active session(s); release them (or take it over) before firing", id, len(claims))
		e.Stdout = claimLines(claims)
		return e
	}
	if !discard {
		var problems []string
		u, known := p.uncommitted(filepath.Join("sunstack", id))
		switch {
		case !known:
			problems = append(problems, "git cannot confirm its files are committed, so deleting them may be permanent")
		case len(u) > 0:
			problems = append(problems, fmt.Sprintf("%d uncommitted, untracked or ignored file(s) under sunstack/%s", len(u), id))
		}
		if n := len(listNames(p.local("inbox", id), ".md")); n > 0 {
			problems = append(problems, fmt.Sprintf("%d pending message(s)", n))
		}
		if len(problems) > 0 {
			return fail(ExitFail, "would_lose_work", "%s: %s; rerun with --discard to delete anyway", id, strings.Join(problems, ", "))
		}
	}
	if err := os.RemoveAll(p.AgentDir(id)); err != nil {
		return fail(ExitFail, "fs", "%v", err)
	}
	os.RemoveAll(p.local("inbox", id))
	os.RemoveAll(p.local("tmp", id))
	p.LogEvent("fire", id)
	return nil
}

// LibrarySave stores an agent's role file as a personal template.
func (p *Project) LibrarySave(id, as string, force bool) (string, error) {
	if !p.HasAgent(id) {
		return "", fail(ExitFail, "not_found", "no agent %s", id)
	}
	title := strings.SplitN(id, ".", 2)[0]
	if as != "" {
		title = as
	}
	if !ValidPart(title) {
		return "", fail(ExitUsage, "usage", "invalid title: %s", title)
	}
	b, err := os.ReadFile(p.RolePath(id))
	if err != nil {
		return "", fail(ExitFail, "fs", "%v", err)
	}
	if b, err = setFrontmatter(b, [][2]string{{"title", title}, {"name", ""}, {"hired", ""}, {"from", title + "@personal"}}); err != nil {
		return "", err
	}
	dest := filepath.Join(PersonalLibrary(), title, writeRoleFile)
	if _, err := os.Stat(dest); err == nil && !force {
		return "", fail(ExitFail, "exists", "personal template %s exists; rerun with --force to replace it", title)
	}
	if err := writeAtomic(dest, b); err != nil {
		return "", fail(ExitFail, "fs", "%v", err)
	}
	return dest, nil
}

// section returns the "- " lines under a "## name" heading.
func section(doc []byte, name string) []string {
	var out []string
	in := false
	for _, l := range strings.Split(string(doc), "\n") {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "## ") {
			in = t == "## "+name
			continue
		}
		if in && strings.HasPrefix(t, "- ") {
			out = append(out, t)
		}
	}
	return out
}

// pillarLines returns the "- " lines of a pillars file, skipping comments.
func pillarLines(doc []byte) []string {
	var out []string
	inComment := false
	for _, l := range strings.Split(string(doc), "\n") {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "<!--") {
			inComment = !strings.Contains(t, "-->")
			continue
		}
		if inComment {
			inComment = !strings.Contains(t, "-->")
			continue
		}
		if strings.HasPrefix(t, "- ") {
			out = append(out, t)
		}
	}
	return out
}

// Pillars shows the effective pillars of id (team + its own), or the team's
// when id is TeamID, each labeled with its source.
func (p *Project) Pillars(id string) (string, error) {
	team, _, _ := readMaybe(filepath.Join(p.Dir, "PILLARS.md"))
	var b strings.Builder
	for _, l := range pillarLines(team) {
		fmt.Fprintf(&b, "[team] %s\n", strings.TrimPrefix(l, "- "))
	}
	if id != TeamID {
		if !p.HasAgent(id) {
			return "", fail(ExitFail, "not_found", "no agent %s (pillar matches exact IDs only)", id)
		}
		own, _, _ := readMaybe(filepath.Join(p.AgentDir(id), "pillars.md"))
		for _, l := range pillarLines(own) {
			fmt.Fprintf(&b, "[%s] %s\n", id, strings.TrimPrefix(l, "- "))
		}
	}
	if b.Len() == 0 {
		b.WriteString("(no pillars)\n")
	}
	return b.String(), nil
}

// AgentStatus is one row of the team view.
type AgentStatus struct {
	ID, Title, Duty string
	Claims          []*Live  // sessions working as this agent, oldest first
	ClaimErr        error    // a claim file exists but cannot be read
	Where           []string // per claim: tmux session:window.pane, "pane closed", "tmux unavailable", or ""
	Inbox           int
	Proposals       []string
	Threads         []string
	OverBudget      string // what makes its loaded files too large (§27), or ""
	Conflict        bool
}

// TmuxArgs targets the tmux server a claim was made on.
func TmuxArgs(socket string, args ...string) []string {
	// -u: without a UTF-8 locale (a connector under launchd) tmux prints
	// the tabs in formats as "_".
	if len(args) > 0 && tmuxChanges[args[0]] {
		liveChanged() // a kept look at the processes is older than this
	}
	out := []string{"-u"}
	if socket != "" {
		out = append(out, "-S", socket)
	}
	out = append(out, args...)
	if len(args) > 0 {
		out = append(out, ownMark(args)...)
	}
	return out
}

// TmuxWhere resolves a pane ID on the claim's tmux server to
// session:window.pane. It says "tmux unavailable" when it cannot ask, so an
// unreachable server is not mistaken for a closed pane.
func TmuxWhere(socket, pane string) string {
	if pane == "" {
		return ""
	}
	if _, err := exec.LookPath("tmux"); err != nil {
		return "tmux unavailable"
	}
	if socket != "" {
		if _, err := os.Stat(socket); err != nil {
			return "pane closed" // the server is gone
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), cmdWait)
	defer cancel()
	cmd := exec.CommandContext(ctx, "tmux", TmuxArgs(socket, "display-message", "-p", "-t", pane, "#{session_name}:#{window_index}.#{pane_index}")...)
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if ctx.Err() != nil || errors.Is(err, exec.ErrWaitDelay) {
		return "tmux unavailable" // a server that does not answer is not a closed pane
	}
	if err != nil || len(bytes.TrimSpace(out)) == 0 || bytes.HasPrefix(out, []byte(":")) {
		return "pane closed"
	}
	return strings.TrimSpace(string(out))
}

// tmuxAsk is what one look asks tmux about the claims: each server once, not
// once for each claim. It is made anew for each look.
type tmuxAsk struct {
	servers map[string]string
	panes   map[string]map[string]string // by socket, nil when it gave none
}

// onLook is what the parts of one snapshot read of a team, read once: they
// each ask for its agents and its messages.
type onLook struct {
	tm       *tmuxAsk
	status   []AgentStatus
	messages []*Message
	agents   map[string]bool // HasAgent's answers
	has      struct{ status, messages bool }
}

func newTmuxAsk() *tmuxAsk {
	return &tmuxAsk{map[string]string{}, map[string]map[string]string{}}
}

func (t *tmuxAsk) server(socket string) string {
	pid, ok := t.servers[socket]
	if !ok {
		pid, _ = serverPID(socket)
		t.servers[socket] = pid
	}
	return pid
}

// same and changed are sameServer and serverChanged.
func (t *tmuxAsk) same(c *Live) bool {
	return c.TmuxServer == "" || t.server(c.TmuxSocket) == c.TmuxServer
}

func (t *tmuxAsk) changed(c *Live) bool {
	if c.TmuxServer == "" {
		return false
	}
	pid := t.server(c.TmuxSocket)
	return pid != "" && pid != c.TmuxServer
}

// where is TmuxWhere.
func (t *tmuxAsk) where(c *Live) string {
	socket := c.TmuxSocket
	if c.TmuxPane == "" || socket == "" {
		return TmuxWhere(socket, c.TmuxPane)
	}
	panes, ok := t.panes[socket]
	if !ok {
		if out, err := quickTmux(socket, "list-panes", "-a", "-F", "#{pane_id} #{session_name}:#{window_index}.#{pane_index}"); err == nil {
			panes = map[string]string{}
			for _, l := range paneRows(out) {
				id, where, _ := strings.Cut(l, " ")
				panes[id] = where
			}
		}
		t.panes[socket] = panes
	}
	switch where := panes[c.TmuxPane]; {
	case panes == nil:
		return TmuxWhere(socket, c.TmuxPane) // it says why
	case where == "":
		return "pane closed"
	default:
		return where
	}
}

// Status collects the team view (design §6 team).
func (p *Project) Status() []AgentStatus {
	l := p.once
	if l == nil {
		return p.statusNow(newTmuxAsk())
	}
	if !l.has.status {
		l.status, l.has.status = p.statusNow(l.tm), true
	}
	return l.status
}

func (p *Project) statusNow(tm *tmuxAsk) []AgentStatus {
	var out []AgentStatus
	for _, id := range p.Agents() {
		agent, _ := os.ReadFile(p.RolePath(id))
		ctx, _ := os.ReadFile(filepath.Join(p.AgentDir(id), "context.md"))
		claims, claimErr := p.Claims(id)
		s := AgentStatus{
			ID: id, Title: strings.SplitN(id, ".", 2)[0], Duty: Duty(agent),
			Claims: claims, ClaimErr: claimErr,
			Inbox:      len(listNames(p.local("inbox", id), ".md")),
			Proposals:  section(ctx, "Proposals"),
			OverBudget: p.OverBudget(id),
			Conflict:   HasConflictMarkers(ctx) || HasConflictMarkers(agent),
		}
		for _, t := range listNames(filepath.Join(p.AgentDir(id), "threads"), ".md") {
			s.Threads = append(s.Threads, strings.TrimSuffix(t, ".md"))
		}
		for _, c := range s.Claims {
			where := tm.where(c)
			if where != "" && where != "pane closed" && tm.changed(c) {
				where = "pane closed" // tmux restarted; that pane ID now names another pane
			}
			s.Where = append(s.Where, where)
		}
		out = append(out, s)
	}
	return out
}

// TeamText renders Status for `sunstack team`.
func (p *Project) TeamText() string {
	st := p.Status()
	if len(st) == 0 {
		return "no agents hired yet; run sunstack hire <title> <name>, or use the hire skill\n"
	}
	var b strings.Builder
	title := ""
	for _, s := range st {
		if s.Title != title {
			title = s.Title
			fmt.Fprintf(&b, "%s\n", title)
		}
		state := "free"
		switch {
		case s.ClaimErr != nil:
			state = "claim file damaged (see sunstack health)"
		case len(s.Claims) > 0:
			state = fmt.Sprintf("%d session(s)", len(s.Claims))
		}
		fmt.Fprintf(&b, "  %-22s %s\n", s.ID, state)
		fmt.Fprintf(&b, "  %-22s %s\n", "", s.Duty)
		for i, c := range s.Claims {
			line := fmt.Sprintf("session %s: %s on %s", c.Label(s.ID), c.Tool, c.Host)
			if s.Where[i] != "" {
				line += " at " + s.Where[i]
			}
			fmt.Fprintf(&b, "  %-22s %s, last contact %s\n", "", line, c.LastContact)
		}
		fmt.Fprintf(&b, "  %-22s inbox %d, proposals %d, threads %d\n", "", s.Inbox, len(s.Proposals), len(s.Threads))
	}
	return b.String()
}

// Events returns event log lines, optionally for one agent.
func (p *Project) Events(id string) []string {
	b, _ := os.ReadFile(p.local("log", "events.log"))
	var out []string
	for _, l := range strings.Split(strings.TrimRight(string(b), "\n"), "\n") {
		if l == "" {
			continue
		}
		if id != "" && !strings.Contains(" "+l+" ", " "+id+" ") {
			continue
		}
		out = append(out, l)
	}
	return out
}

// EventsPath is the event log.
func (p *Project) EventsPath() string { return p.local("log", "events.log") }

// InboxEntry is one pending message.
type InboxEntry struct{ File, From, Type, At, State string }

// Inbox lists id's messages, pending and taken, without changing anything.
func (p *Project) Inbox(id string) []InboxEntry {
	var out []InboxEntry
	add := func(dir, state string) {
		for _, n := range listNames(dir, ".md") {
			m, err := parseMessage(filepath.Join(dir, n))
			if err != nil {
				continue
			}
			out = append(out, InboxEntry{File: n, From: m.From, Type: m.Type, At: m.At, State: state})
		}
	}
	add(p.inboxDir(id), "pending")
	claims, _ := p.Claims(id)
	labels := map[string]string{}
	for _, c := range claims {
		labels[c.Token] = c.Label(id)
	}
	dirs, _ := os.ReadDir(p.local("inbox", id, ".taken"))
	for _, d := range dirs {
		who := labels[d.Name()]
		if who == "" {
			who = "a released session (requeued at the next check)"
		}
		add(p.takenDir(id, d.Name()), "taken by "+who)
	}
	return out
}

// skillData are the folders Sunstack skills keep in sunstack/ without a
// team (§44): the verify skill's run maps and formal-verify's checks.
var skillData = map[string]bool{"verify": true, "formal-verify": true}

// onlySkillData reports whether a sunstack/ folder holds nothing but skill
// data, so init may turn it into a team.
func onlySkillData(entries []os.DirEntry) bool {
	for _, e := range entries {
		if !(e.IsDir() && skillData[e.Name()]) && !strings.HasPrefix(e.Name(), ".") {
			return false
		}
	}
	return true
}
