package core

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Lucklyric/sunstack/internal/assets"
)

// Check is one line of `sunstack health`.
type Check struct {
	Level string // ok | warn | fail
	Area  string
	Msg   string
	Fix   string
}

func ok(area, msg string) Check          { return Check{"ok", area, msg, ""} }
func warn(area, msg, fix string) Check   { return Check{"warn", area, msg, fix} }
func failed(area, msg, fix string) Check { return Check{"fail", area, msg, fix} }

// Health runs the read-only project, file and runtime checks (design §6
// health). It never changes anything.
func (p *Project) Health() []Check {
	var cs []Check
	// Project.
	// Checks in the "migrate" area are what an older project needs to match
	// this version; the health skill offers them together.
	if b, err := os.ReadFile(filepath.Join(p.Dir, "PROTOCOL.md")); err != nil {
		cs = append(cs, failed("project", "sunstack/PROTOCOL.md is missing", "sunstack init"))
	} else if protocolRefreshable(filepath.Join(p.Dir, "PROTOCOL.md")) {
		cs = append(cs, warn("migrate", "sunstack/PROTOCOL.md is an unedited older version; it refreshes at the next update or as", "sunstack migrate --apply safe"))
	} else if !bytes.Equal(b, assets.Protocol()) {
		cs = append(cs, warn("migrate", "sunstack/PROTOCOL.md differs from this sunstack version's and was edited", "sunstack init --refresh, then review the git diff"))
	} else {
		cs = append(cs, ok("project", "sunstack/ with a current PROTOCOL.md at "+p.Root))
	}
	if b, err := os.ReadFile(filepath.Join(p.Dir, "README.md")); err == nil && !bytes.Equal(b, assets.Readme()) {
		cs = append(cs, warn("migrate", "sunstack/README.md differs from this sunstack version's", "sunstack init --refresh, then review the git diff"))
	}
	agents, _, _ := readMaybe(filepath.Join(p.Root, "AGENTS.md"))
	// Codex reads one instruction file per directory, from the repository
	// root down to the working directory. Its default budget is shared.
	top := gitTop(p.Root)
	dir := p.Root
	if cwd, err := os.Getwd(); err == nil && (cwd == p.Root || strings.HasPrefix(cwd, p.Root+string(filepath.Separator))) {
		dir = cwd
	}
	total := 0
	for ; ; dir = filepath.Dir(dir) {
		b, _, _ := readMaybe(filepath.Join(dir, "AGENTS.override.md"))
		if len(bytes.TrimSpace(b)) == 0 {
			b, _, _ = readMaybe(filepath.Join(dir, "AGENTS.md"))
		} else if dir == p.Root {
			cs = append(cs, warn("project", "AGENTS.override.md shadows AGENTS.md in Codex", "include the Sunstack guidance in the active instructions"))
		}
		total += len(b)
		if dir == top || top == "" && dir == p.Root || dir == filepath.Dir(dir) {
			break
		}
	}
	if total > 32<<10 {
		cs = append(cs, warn("project", "project instructions exceed Codex's default 32 KiB budget, so the Sunstack block may not load", "shorten the instructions or check project_doc_max_bytes"))
	}
	nb := strings.Count(string(agents), assets.RouteBegin)
	updated, changed, err := routeBlock(agents)
	switch {
	case err != nil:
		cs = append(cs, failed("project", "AGENTS.md sunstack block is malformed", "fix AGENTS.md by hand, then sunstack init"))
	case nb == 0:
		cs = append(cs, failed("project", "AGENTS.md has no sunstack block, so agents are not routed to sunstack/", "sunstack init"))
	case changed && len(updated) > 0:
		cs = append(cs, warn("migrate", "AGENTS.md sunstack block is from an older version", "sunstack init"))
	default:
		cs = append(cs, ok("project", "AGENTS.md has one current sunstack block"))
	}
	if _, ok := p.Team(); !ok {
		cs = append(cs, warn("migrate", "sunstack/TEAM is missing (the team's ID, so every host recognizes it)", "sunstack init"))
	}
	if _, err := os.Stat(p.teamBoardPath()); err != nil {
		cs = append(cs, warn("migrate", "sunstack/BOARD.md is missing (the team's objectives and directives)", "sunstack init"))
	}
	gi, _, _ := readMaybe(filepath.Join(p.Root, ".gitignore"))
	if hasLine(gi, "sunstack/_local/") {
		cs = append(cs, ok("project", ".gitignore keeps sunstack/_local/ out of git"))
	} else {
		cs = append(cs, warn("project", ".gitignore does not list sunstack/_local/", "sunstack init"))
	}

	// Files.
	for _, id := range p.Agents() {
		role := filepath.Base(p.RolePath(id))
		agent, _ := os.ReadFile(p.RolePath(id))
		if !ValidID(id) {
			cs = append(cs, failed("files", id+" is not a valid ID", "rename the folder to <title> or <title>.<name>"))
		}
		if m := titleRe.FindSubmatch(agent); !strings.HasPrefix(string(agent), "---") || m == nil || string(m[1]) != strings.SplitN(id, ".", 2)[0] {
			cs = append(cs, failed("files", id+"/"+role+" frontmatter is missing or its title does not match the ID", "fix the frontmatter"))
		}
		for _, f := range []string{role, "pillars.md", "context.md"} {
			if fileHasConflict(filepath.Join(p.AgentDir(id), f)) {
				cs = append(cs, failed("files", id+"/"+f+" has merge conflict markers", "resolve the conflict"))
			}
		}
		// A conflicted archive stops tidy, so saves stop archiving (§34.2).
		archives, _ := filepath.Glob(filepath.Join(p.archiveDir(id), "*.md"))
		for _, f := range archives {
			if fileHasConflict(f) {
				cs = append(cs, warn("files", id+"/archive/"+filepath.Base(f)+" has merge conflict markers; tidy skips it until resolved", "resolve the conflict"))
			}
		}
		if over := p.OverBudget(id); over != "" {
			cs = append(cs, warn("files", over, "save as "+id+" (sunstack tidy "+id+" first)"))
		}
	}
	if fileHasConflict(filepath.Join(p.Dir, "PILLARS.md")) {
		cs = append(cs, failed("files", "PILLARS.md has merge conflict markers", "resolve the conflict"))
	}
	if u, _ := p.uncommitted("sunstack"); len(u) > 0 {
		cs = append(cs, warn("files", fmt.Sprintf("%d uncommitted change(s) under sunstack/", len(u)), "review and commit them"))
	}

	// Runtime.
	locks, _ := os.ReadDir(p.local("locks"))
	for _, l := range locks {
		if strings.HasPrefix(l.Name(), ".") {
			continue // being prepared, not a lock yet
		}
		info, err := l.Info()
		age := "unknown age"
		if err == nil {
			age = time.Since(info.ModTime()).Round(time.Second).String()
		}
		owner, _ := os.ReadFile(p.local("locks", l.Name(), "owner"))
		cs = append(cs, warn("runtime", fmt.Sprintf("lock %s held %s (%s)", l.Name(), age, trimNL(owner)),
			"if no sunstack command is running, remove "+p.local("locks", l.Name())))
	}
	for _, s := range p.Status() {
		if s.ClaimErr != nil {
			cs = append(cs, failed("runtime", s.ClaimErr.Error(), "inspect the file, then delete it to free "+s.ID))
		}
		for i, c := range s.Claims {
			if s.Where[i] == "pane closed" {
				cs = append(cs, warn("runtime", fmt.Sprintf("session %s is claimed from pane %s, which is gone", c.Label(s.ID), c.TmuxPane),
					"sunstack release "+c.Label(s.ID)+" --stale"))
			}
		}
	}
	inboxes, _ := os.ReadDir(p.local("inbox"))
	for _, d := range inboxes {
		if !p.HasAgent(d.Name()) {
			cs = append(cs, warn("runtime", "inbox for "+d.Name()+", which is not hired", "remove "+p.local("inbox", d.Name())))
		}
		entries, _ := os.ReadDir(p.local("inbox", d.Name()))
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".tmp") {
				cs = append(cs, warn("runtime", "unfinished message "+d.Name()+"/"+e.Name(), "remove it"))
			}
		}
	}
	if st, err := os.Stat(p.EventsPath()); err == nil && st.Size() > 5<<20 {
		cs = append(cs, warn("runtime", fmt.Sprintf("events.log is %d MB", st.Size()>>20), "archive or truncate it"))
	}
	cs = append(cs, p.leftoverTmp()...)

	// Boards.
	boards := p.LoadBoards()
	for _, id := range boards.Missing {
		cs = append(cs, warn("migrate", id+" has no board.md", "sunstack tidy "+id))
	}
	for _, s := range p.Status() {
		if !strings.Contains(s.ID, ".") {
			cs = append(cs, warn("migrate", s.ID+" has no name; every agent is now <title>.<name>",
				"sunstack rename "+s.ID+" "+s.ID+".<name>"))
		}
	}
	return cs
}

// leftoverTmp reports staging files that no running session owns: a folder
// under _local/tmp/ for an agent that is not claimed, or for a shared owner
// (_team, _hire) untouched for an hour.
func (p *Project) leftoverTmp() []Check {
	var cs []Check
	dirs, _ := os.ReadDir(p.local("tmp"))
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		owner := d.Name()
		if strings.HasPrefix(owner, "_") {
			if newestMod(p.local("tmp", owner)).After(time.Now().Add(-time.Hour)) {
				continue
			}
		} else if cs, _ := p.Claims(owner); len(cs) > 0 {
			continue
		}
		if files, _ := os.ReadDir(p.local("tmp", owner)); len(files) > 0 {
			cs = append(cs, warn("runtime", fmt.Sprintf("%d leftover staging file(s) in tmp/%s", len(files), owner),
				"remove "+p.local("tmp", owner)))
		}
	}
	return cs
}

func newestMod(dir string) time.Time {
	var t time.Time
	files, _ := os.ReadDir(dir)
	for _, f := range files {
		if info, err := f.Info(); err == nil && info.ModTime().After(t) {
			t = info.ModTime()
		}
	}
	return t
}
