package core

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

// A nil count is unknown. Partial totals include only recorded values.
type UsageTotals struct {
	Sessions    int    `json:"sessions"`
	Turns       *int64 `json:"turns"`
	Input       *int64 `json:"input_tokens"` // inclusive of cache
	Uncached    *int64 `json:"uncached_input_tokens"`
	CacheRead   *int64 `json:"cache_read_input_tokens"`
	CacheCreate *int64 `json:"cache_creation_input_tokens"`
	Output      *int64 `json:"output_tokens"`
	First       string `json:"first_active,omitempty"`
	Last        string `json:"last_active,omitempty"`
	Partial     bool   `json:"partial,omitempty"`
}

type SessionUsage struct {
	UsageTotals
	ID        string   `json:"session_id"`
	Name      string   `json:"name,omitempty"`
	Tool      string   `json:"tool"`
	Launcher  string   `json:"launcher"`
	Project   string   `json:"project"`
	Folder    string   `json:"folder"`
	Models    []string `json:"models"`
	Context   *int64   `json:"context_tokens"`
	ContextAt string   `json:"context_at,omitempty"`
	Window    *int64   `json:"context_window"`
}

type TmuxCounts struct {
	Sessions int `json:"sessions"`
	Windows  int `json:"windows"`
	Panes    int `json:"panes"`
	Agents   int `json:"agent_panes"`
}
type EventCounts struct {
	Starts int    `json:"sessions_started"`
	Sends  int    `json:"messages_sent"`
	Drives *int64 `json:"drives"`
}
type UsageReport struct {
	Schema        int                     `json:"schema"`
	Since         time.Time               `json:"since"`
	Until         time.Time               `json:"until"`
	Sessions      []SessionUsage          `json:"sessions"`
	Total         UsageTotals             `json:"total"`
	Reviewers     []SessionUsage          `json:"reviewer_sessions"`
	ReviewerTotal UsageTotals             `json:"reviewer_total"`
	Projects      map[string]*UsageTotals `json:"by_project"`
	Tools         map[string]*UsageTotals `json:"by_tool"`
	Launchers     map[string]*UsageTotals `json:"by_launcher"`
	Models        map[string]*UsageTotals `json:"by_model"`
	Days          map[string]*UsageTotals `json:"by_day"`
	Tmux          *TmuxCounts             `json:"tmux"`
	Sunstack      EventCounts             `json:"sunstack"`
	Skipped       int                     `json:"skipped_records"`
	Notes         []string                `json:"notes"`
}

func addCount(dst **int64, n *int64) {
	if n == nil || *n < 0 {
		return
	}
	if *dst == nil {
		*dst = new(int64)
	}
	**dst += *n
}
func (u *UsageTotals) add(v UsageTotals) {
	if u.Sessions > 0 && (u.Input == nil || u.Output == nil || u.Turns == nil) {
		u.Partial = true
	}
	u.Sessions += v.Sessions
	addCount(&u.Turns, v.Turns)
	addCount(&u.Input, v.Input)
	addCount(&u.Uncached, v.Uncached)
	addCount(&u.CacheRead, v.CacheRead)
	addCount(&u.CacheCreate, v.CacheCreate)
	addCount(&u.Output, v.Output)
	if u.First == "" || v.First < u.First {
		u.First = v.First
	}
	if v.Last > u.Last {
		u.Last = v.Last
	}
	u.Partial = u.Partial || v.Partial || v.Input == nil || v.Output == nil || v.Turns == nil
}
func bucket(m map[string]*UsageTotals, key string) *UsageTotals {
	if m[key] == nil {
		m[key] = &UsageTotals{}
	}
	return m[key]
}
func (u *UsageTotals) observe(at string, p usagePoint) {
	u.Sessions = 1
	if u.First == "" || at < u.First {
		u.First = at
	}
	if at > u.Last {
		u.Last = at
	}
	if p.turn {
		one := int64(1)
		addCount(&u.Turns, &one)
	}
	addCount(&u.Input, p.input)
	addCount(&u.Uncached, p.uncached)
	addCount(&u.CacheRead, p.cacheRead)
	addCount(&u.CacheCreate, p.cacheCreate)
	addCount(&u.Output, p.output)
	if p.input == nil && (p.uncached != nil || p.output != nil || p.cacheRead != nil || p.cacheCreate != nil) {
		u.Partial = true
	}
}

type rawTokens struct {
	Input       *int64 `json:"input_tokens"`
	Output      *int64 `json:"output_tokens"`
	CacheRead   *int64 `json:"cache_read_input_tokens"`
	CacheCreate *int64 `json:"cache_creation_input_tokens"`
	Cached      *int64 `json:"cached_input_tokens"`
	Written     *int64 `json:"cache_write_input_tokens"`
	Total       *int64 `json:"total_tokens"`
}

// Decode only structural fields. No prompt, assistant content, tool arguments,
// reasoning or command line is copied to the report or its warnings.
type usageRecord struct {
	Type             string
	Timestamp        string
	Cwd              string
	SessionID        string
	Entrypoint       string
	CustomTitle      string
	IsMeta           bool
	IsSidechain      bool
	IsCompactSummary bool
	Message          struct {
		ID, Model string
		Content   json.RawMessage
		Usage     *rawTokens
	}
	Payload struct {
		ID, Type, Cwd, Model string
		Source               json.RawMessage
		Originator           string
		Turn                 string `json:"turn_id"`
		Info                 *struct {
			Total  rawTokens `json:"total_token_usage"`
			Last   rawTokens `json:"last_token_usage"`
			Window *int64    `json:"model_context_window"`
		}
	}
}

type usagePoint struct {
	when                             time.Time
	model                            string
	turn                             bool
	input, output, context, window   *int64
	uncached, cacheRead, cacheCreate *int64
	reset                            bool
}

func delta(n, prev *int64) *int64 {
	if n == nil || *n < 0 {
		return nil
	}
	v := *n
	if prev != nil && *prev <= v {
		v -= *prev
	}
	return &v
}

// recordBase is a record's file name without its ending.
func recordBase(path string) string { return strings.TrimSuffix(filepath.Base(path), ".jsonl") }

func usageModel(name string) string {
	if modelRe.MatchString(name) {
		return name
	}
	return "unknown"
}

// usageRead is one record while it is read.
type usageRead struct {
	s        SessionUsage
	points   []usagePoint
	expected string // the ID its file name gives
	line     []byte
	model    string
	messages map[string]int
	turns    map[string]bool
	prev     rawTokens
	// Where turns began, and prompts, for a record without turn starts.
	started, users []int
}

func (r *UsageReport) transcript(in io.Reader, tool, expected string) (SessionUsage, []usagePoint) {
	u := &usageRead{expected: expected, model: "unknown", messages: map[string]int{}, turns: map[string]bool{}}
	u.s.Tool = tool
	read := cliOf(tool).usage
	if read == nil {
		return u.s, nil
	}
	scan := bufio.NewScanner(in)
	scan.Buffer(make([]byte, 64<<10), 16<<20)
	for scan.Scan() {
		var e usageRecord
		if err := json.Unmarshal(scan.Bytes(), &e); err != nil {
			u.s.Partial = true
			r.Skipped++
			continue
		}
		u.line = scan.Bytes()
		if e.IsSidechain || read.meta(u, &e) {
			continue
		}
		at, err := time.Parse(time.RFC3339Nano, e.Timestamp)
		if err != nil || at.After(r.Until) {
			continue
		}
		p := usagePoint{when: at, model: u.model}
		if read.event(u, &e, &p) {
			u.points = append(u.points, p)
		}
	}
	if scan.Err() != nil {
		u.s.Partial = true
		r.Skipped++
	}
	if len(u.started) == 0 {
		u.started = u.users
	}
	for _, i := range u.started {
		u.points[i].turn = true
	}
	return u.s, u.points
}

const usageStamp = "2006-01-02T15:04:05.000000000Z"

func (r *UsageReport) include(s SessionUsage, points []usagePoint) {
	daily, models := map[string]*UsageTotals{}, map[string]*UsageTotals{}
	for _, p := range points {
		if p.when.Before(r.Since) {
			continue
		}
		at := p.when.UTC().Format(usageStamp)
		if p.reset {
			s.Context = nil
			s.ContextAt = ""
		}
		if p.context != nil {
			s.Context = p.context
			s.ContextAt = at
		}
		if p.window != nil {
			s.Window = p.window
		}
		s.observe(at, p)
		bucket(daily, at[:10]).observe(at, p)
		bucket(models, p.model).observe(at, p)
	}
	if s.Sessions == 0 {
		return
	}
	if !filepath.IsAbs(s.Folder) {
		s.Folder = "unknown"
		s.Project = "unknown"
	} else {
		s.Folder = filepath.Clean(s.Folder)
		if team, err := FindProject(s.Folder); err == nil {
			s.Folder = team.Root
		}
		s.Project = filepath.Base(s.Folder)
	}
	rec := readRan(s.ID)
	if rec.Name != "" {
		s.Name = rec.Name
	}
	if ValidLauncherName(rec.Launcher) {
		s.Launcher = rec.Launcher
	}
	if !ValidLauncherName(s.Launcher) {
		s.Launcher = "unknown"
	}
	// A CLI's own automatic reviews are counted apart.
	auto := ""
	if u := cliOf(s.Tool).usage; u != nil {
		auto = u.reviewer
	}
	reviewer := auto != "" && models[auto] != nil
	for key := range models {
		s.Models = append(s.Models, key)
		if key != "unknown" && key != auto {
			reviewer = false
		}
	}
	slices.Sort(s.Models)
	if reviewer {
		r.ReviewerTotal.add(s.UsageTotals)
		r.Reviewers = append(r.Reviewers, s)
		return
	}
	for key, v := range daily {
		bucket(r.Days, key).add(*v)
	}
	for key, v := range models {
		bucket(r.Models, key).add(*v)
	}
	r.Total.add(s.UsageTotals)
	bucket(r.Projects, s.Folder).add(s.UsageTotals)
	bucket(r.Tools, s.Tool).add(s.UsageTotals)
	bucket(r.Launchers, s.Launcher).add(s.UsageTotals)
	r.Sessions = append(r.Sessions, s)
}

func (r *UsageReport) readHome(home, sub, tool string, seen map[string]bool) {
	root, err := os.OpenRoot(home)
	if err != nil {
		if !os.IsNotExist(err) {
			r.Skipped++
		}
		return
	}
	defer root.Close()
	files := root.FS()
	var names map[string]string
	read := cliOf(tool).usage
	if read.names != nil {
		names = read.names(root)
	}
	_ = fs.WalkDir(files, sub, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if !os.IsNotExist(err) {
				r.Skipped++
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() {
			if d.Name() == "subagents" || read.skip != nil && read.skip(path) {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || !strings.HasSuffix(path, ".jsonl") {
			return nil
		}
		id := read.id(path)
		if id == "" {
			return nil
		}
		info, err := d.Info()
		if err != nil || !info.Mode().IsRegular() {
			r.Skipped++
			return nil
		}
		if info.ModTime().Before(r.Since) {
			return nil
		}
		f, err := root.Open(filepath.FromSlash(path))
		if err != nil {
			r.Skipped++
			return nil
		}
		s, points := r.transcript(f, tool, id)
		f.Close()
		if !IsSessionID(s.ID) {
			r.Skipped++
			return nil
		}
		if names[s.ID] != "" {
			s.Name = names[s.ID]
		}
		key := tool + ":" + s.ID
		if !seen[key] {
			seen[key] = true
			r.include(s, points)
		}
		return nil
	})
}

func Usage(since, until time.Time) (*UsageReport, error) {
	cfg, err := LoadLaunch()
	if err != nil {
		return nil, err
	}
	r := &UsageReport{Schema: 1, Since: since.UTC(), Until: until.UTC(), Sessions: []SessionUsage{}, Projects: map[string]*UsageTotals{}, Tools: map[string]*UsageTotals{}, Launchers: map[string]*UsageTotals{}, Models: map[string]*UsageTotals{}, Days: map[string]*UsageTotals{}, Reviewers: []SessionUsage{}, Notes: []string{
		"Claude input includes uncached tokens, cache reads and creation. Codex input already includes cached tokens.",
		"Cache columns are included in input. Totals exclude automatic reviews.",
		"Manual starts may lack launcher records. Explicit CLI sources use the plain tool. Other missing launchers stay unknown.",
		"Event counts cover available local logs only.",
	}}
	for _, tool := range CLINames() {
		bucket(r.Tools, tool)
		bucket(r.Launchers, tool)
	}
	for name := range cfg.Launchers {
		bucket(r.Launchers, name)
	}
	seen := map[string]bool{}
	for _, tool := range readCLIs() {
		if u := cliOf(tool).usage; u != nil {
			for _, p := range u.places(cfg) {
				r.readHome(p[0], p[1], tool, seen)
			}
			if c := cliOf(tool); c.readOnly && r.Tools[tool] != nil {
				r.Notes = append(r.Notes, c.label+" input is not counted: whether it includes cached tokens is not known. Its output and cache reads are.")
			}
		}
	}
	sort.Slice(r.Sessions, func(i, j int) bool {
		a, b := r.Sessions[i], r.Sessions[j]
		if a.Last != b.Last {
			return a.Last > b.Last
		}
		if a.Tool != b.Tool {
			return a.Tool < b.Tool
		}
		return a.ID < b.ID
	})
	r.readCounts()
	if r.Skipped > 0 {
		r.Notes = append(r.Notes, fmt.Sprintf("Unreadable or malformed records skipped: %d", r.Skipped))
	}
	return r, nil
}

func (r *UsageReport) readCounts() {
	for _, p := range IndexedProjects() {
		r.events(p.Dir, "_local/log/events.log")
	}
	r.events(Home(), "log/events.log")
	if _, err := exec.LookPath("tmux"); err != nil {
		r.Notes = append(r.Notes, "tmux unavailable")
		return
	}
	socket, _ := DefaultSocket()
	sockets := []string{socket}
	if other, _, _ := strings.Cut(os.Getenv("TMUX"), ","); other != "" && !sameSocket(socket, other) {
		sockets = append(sockets, other)
	}
	var counts TmuxCounts
	for _, sock := range sockets {
		if _, err := os.Stat(sock); os.IsNotExist(err) {
			continue
		}
		data, err := quickTmux(sock, "list-panes", "-a", "-F", "#{session_id} #{window_id} #{pane_id} #{pane_current_command}")
		if err != nil {
			r.Notes = append(r.Notes, "tmux counts unavailable")
			return
		}
		sessions, windows, panes := map[string]bool{}, map[string]bool{}, map[string]bool{}
		for _, line := range paneRows(data) {
			f := strings.Fields(line)
			if len(f) < 3 {
				continue
			}
			sessions[f[0]], windows[f[1]] = true, true
			if panes[f[2]] {
				continue
			}
			panes[f[2]] = true
			if len(f) >= 4 && CLISupported(f[3]) {
				counts.Agents++
				continue
			}
			for _, tool := range CLINames() {
				if _, _, ok := paneToolProc(sock, f[2], tool); ok {
					counts.Agents++
					break
				}
			}
		}
		counts.Sessions += len(sessions)
		counts.Windows += len(windows)
		counts.Panes += len(panes)
	}
	r.Tmux = &counts
}

func (r *UsageReport) events(dir, path string) {
	f, err := os.OpenInRoot(dir, filepath.FromSlash(path))
	if err != nil {
		if !os.IsNotExist(err) {
			r.Skipped++
		}
		return
	}
	defer f.Close()
	scan := bufio.NewScanner(f)
	for scan.Scan() {
		parts := strings.Fields(scan.Text())
		if len(parts) < 2 {
			continue
		}
		at, err := time.Parse(time.RFC3339Nano, parts[0])
		if err != nil || at.Before(r.Since) || at.After(r.Until) {
			continue
		}
		switch parts[1] {
		case "spawn":
			r.Sunstack.Starts++
		case "send":
			r.Sunstack.Sends++
		case "drive":
			one := int64(1)
			addCount(&r.Sunstack.Drives, &one)
		}
	}
	if scan.Err() != nil {
		r.Skipped++
	}
}
