package hub

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Lucklyric/sunstack/internal/core"
)

// bigOrg is a snapshot whose board text alone passes MaxFrame: done entries
// of doneKB and objective key results of krKB, in lines of 256 bytes (four
// per KB), short enough that no line is cut.
func bigOrg(doneKB, krKB int) *core.Org {
	line := strings.Repeat("x", 256)
	a := &core.OrgAgent{ID: "builder.a", Now: []string{"KR1 work"}, Sessions: []*core.HostSession{{Tool: "claude", SessionID: "s1"}}}
	for i := 0; i < 4*doneKB; i++ {
		a.Done = append(a.Done, line)
	}
	ob := core.OrgObjective{Key: "O1", Text: "ship"}
	for i := 0; i < 4*krKB; i++ {
		ob.KRs = append(ob.KRs, line)
	}
	return &core.Org{Schema: core.OrgSchema, Teams: []*core.OrgTeam{{Name: "t", Agents: []*core.OrgAgent{a}, Objectives: []core.OrgObjective{ob}}}}
}

func decodeSnap(t *testing.T, b []byte) *core.Org {
	t.Helper()
	if len(b) > MaxFrame {
		t.Fatalf("snapshot is %d bytes, over %d", len(b), MaxFrame)
	}
	var o core.Org
	if err := json.Unmarshal(b, &o); err != nil || o.Schema < 1 {
		t.Fatalf("not a snapshot: %v", err)
	}
	return &o
}

func TestSnapshotTrimsDoneToFit(t *testing.T) {
	t.Setenv("SUNSTACK_HOME", t.TempDir()) // a trim is recorded in the issue log
	b, err := snapshotOf(bigOrg(400, 10))
	if err != nil {
		t.Fatal(err)
	}
	o := decodeSnap(t, b)
	a := o.Teams[0].Agents[0]
	if len(a.Done) == 0 || len(a.Done) >= 1600 || len(a.Sessions) != 1 || len(o.Teams[0].Objectives[0].KRs) != 40 {
		t.Fatalf("want some done entries, sessions and key results kept, got %d done", len(a.Done))
	}
	if !strings.Contains(o.Trimmed, fmt.Sprintf("%d done entries", 1600-len(a.Done))) || strings.Contains(o.Trimmed, "key result") {
		t.Fatalf("trimmed note: %q", o.Trimmed)
	}
	a.Done = append(a.Done, a.Done[0])
	if larger, _ := json.Marshal(o); len(larger) <= MaxFrame {
		t.Error("one more done entry would fit")
	}
}

// Over the limit with no done entry left, key results are shortened and
// every one of them stays.
func TestSnapshotShortensKeyResultsBeforeDroppingAny(t *testing.T) {
	t.Setenv("SUNSTACK_HOME", t.TempDir()) // a trim is recorded in the issue log
	b, err := snapshotOf(bigOrg(100, 300))
	if err != nil {
		t.Fatal(err)
	}
	o := decodeSnap(t, b)
	krs := o.Teams[0].Objectives[0].KRs
	if len(krs) != 1200 || len(o.Teams[0].Agents[0].Now) != 1 || len([]rune(krs[0])) != doneCut {
		t.Fatalf("want all 1200 key results at %d characters, now kept: %d key results", doneCut, len(krs))
	}
	if o.Trimmed != "snapshot cut to fit 256 KB: 400 done entries not shown" {
		t.Fatalf("trimmed note: %q", o.Trimmed)
	}
}

// A board that cannot fit even then loses the key results listed last in
// each objective, not all of them, and says how many.
func TestSnapshotDropsLastKeyResultsOnly(t *testing.T) {
	t.Setenv("SUNSTACK_HOME", t.TempDir())
	big := bigOrg(100, 500)
	small := core.OrgObjective{Key: "O2", Text: "keep", KRs: []string{"KR1 first", "KR2 second"}}
	big.Teams[0].Objectives = append(big.Teams[0].Objectives, small)
	for i := range big.Teams[0].Objectives[0].KRs {
		big.Teams[0].Objectives[0].KRs[i] = fmt.Sprintf("KR%04d %s", i, strings.Repeat("x", 250))
	}
	b, err := snapshotOf(big)
	if err != nil {
		t.Fatal(err)
	}
	o := decodeSnap(t, b)
	krs := o.Teams[0].Objectives[0].KRs
	if len(krs) < 1000 || len(krs) >= 2000 || len(b) < MaxFrame-512 {
		t.Fatalf("kept %d of 2000 key results in %d bytes", len(krs), len(b))
	}
	for i, kr := range krs {
		if !strings.HasPrefix(kr, fmt.Sprintf("KR%04d ", i)) {
			t.Fatalf("key result %d is %q: not the first ones in board order", i, kr[:8])
		}
	}
	if len(o.Teams[0].Objectives[1].KRs) != 2 || len(o.Teams[0].Agents[0].Now) != 1 {
		t.Fatalf("the short objective or current work was cut: %+v", o.Teams[0].Objectives[1])
	}
	if want := fmt.Sprintf("400 done entries and %d key results not shown", 2000-len(krs)); !strings.Contains(o.Trimmed, want) {
		t.Fatalf("trimmed note %q, want %q", o.Trimmed, want)
	}
}

func TestSnapshotUnderLimitUnchanged(t *testing.T) {
	t.Setenv("SUNSTACK_HOME", t.TempDir()) // a trim is recorded in the issue log
	o := bigOrg(5, 5)
	want, _ := json.Marshal(o)
	b, err := snapshotOf(bigOrg(5, 5))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(b, want) || strings.Contains(string(b), "trimmed") {
		t.Fatal("a snapshot under the limit must go as it is")
	}
}

// The other hosts' view says what a trimmed snapshot left out.
func TestTrimmedSnapshotShown(t *testing.T) {
	t.Setenv("SUNSTACK_HOME", t.TempDir()) // a trim is recorded in the issue log
	b, _ := snapshotOf(bigOrg(400, 10))
	o := decodeSnap(t, b)
	v := &OrgView{OrgName: "personal", HubName: "server", Hosts: []*HostView{{ID: "x1", Name: "server", State: "live", Org: o, HasSnap: true}}}
	kept := len(o.Teams[0].Agents[0].Done)
	if kept == 0 || !strings.Contains(v.Text("", nil), fmt.Sprintf("snapshot cut to fit 256 KB: %d done entries not shown", 1600-kept)) {
		t.Errorf("missing or incorrect trim note for %d kept entries", kept)
	}
}

// A host's issue counts show in the other hosts' view, counts only (§26).
func TestIssueCountsShown(t *testing.T) {
	t.Setenv("SUNSTACK_HOME", t.TempDir()) // a trim is recorded in the issue log
	o := bigOrg(1, 1)
	o.Issues = map[string]int{"usage": 2, "taken": 3}
	b, _ := snapshotOf(o)
	if strings.Contains(string(b), `"msg"`) {
		t.Fatal("snapshot carries issue details")
	}
	v := &OrgView{OrgName: "personal", HubName: "server", Hosts: []*HostView{{ID: "x1", Name: "server", State: "live", Org: decodeSnap(t, b), HasSnap: true}}}
	if text := v.Text("", nil); !strings.Contains(text, "issues (7 days): taken 3, usage 2") {
		t.Errorf("org text:\n%s", text)
	}
}

// Long board lines are cut to 400 characters in the snapshot first, so a
// host over the limit only because of them keeps every entry (§29.2).
func TestSnapshotCutsLongLinesFirst(t *testing.T) {
	home := t.TempDir()
	t.Setenv("SUNSTACK_HOME", home)
	long := strings.Repeat("y", 3000)
	a := &core.OrgAgent{ID: "builder.a", Now: []string{long}, Sessions: []*core.HostSession{{Tool: "claude", SessionID: "s1"}}}
	ob := core.OrgObjective{Key: "O1", Text: "ship"}
	for i := 0; i < 100; i++ {
		a.Done = append(a.Done, long)
		ob.KRs = append(ob.KRs, long)
	}
	o := &core.Org{Schema: core.OrgSchema, Teams: []*core.OrgTeam{{Name: "t", Agents: []*core.OrgAgent{a}, Objectives: []core.OrgObjective{ob}}}}
	b, err := snapshotOf(o)
	if err != nil {
		t.Fatal(err)
	}
	got := decodeSnap(t, b)
	ga := got.Teams[0].Agents[0]
	if got.Trimmed != "" || len(ga.Done) != 100 || len(got.Teams[0].Objectives[0].KRs) != 100 {
		t.Fatalf("want every entry kept and no trim note: %q, %d done", got.Trimmed, len(ga.Done))
	}
	for _, x := range []string{ga.Now[0], ga.Done[0], got.Teams[0].Objectives[0].KRs[0]} {
		if n := len([]rune(x)); n != 400 || !strings.HasSuffix(x, "…") {
			t.Fatalf("line not cut to 400 characters: %d", n)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(home, "log", "issues.jsonl")); len(b) != 0 {
		t.Fatalf("cutting lines is not an issue:\n%s", b)
	}
	// Keep short lines intact and cut repeated three-byte UTF-8 runes only at character boundaries.
	if cutLine("short") != "short" || !utf8.ValidString(cutLine(strings.Repeat("\u7898", 500))) {
		t.Fatal("cutLine")
	}
}

func TestSnapshotNewestDone(t *testing.T) {
	t.Setenv("SUNSTACK_HOME", t.TempDir())
	o := bigOrg(300, 10)
	a := o.Teams[0].Agents[0]
	a.DoneDates = make([]string, len(a.Done))
	a.DoneDates[len(a.Done)-1] = "2026-01-01"
	a.Done[len(a.Done)-1] = "recent"
	b := &core.OrgAgent{ID: "builder.b", DoneDates: []string{"2026-01-02"}, Done: []string{"newest <é>"}}
	o.Teams[0].Agents = append(o.Teams[0].Agents, b)
	data, err := snapshotOf(o)
	if err != nil {
		t.Fatal(err)
	}
	got := decodeSnap(t, data).Teams[0].Agents
	if !slices.Contains(got[0].Done, "recent") || !slices.Contains(got[1].Done, "newest <é>") || bytes.Contains(data, []byte("2026-01-02")) {
		t.Error("did not keep the newest entries across agents or leaked date metadata")
	}
	t.Logf("kept %d of 1201, %d bytes", len(got[0].Done)+len(got[1].Done), len(data))
}

// manyTeams is a host with many teams: per agent, current work, done entries
// with dates (the newest first), a live session and key results; and items
// that wait on the user. Every board line is longer than another host shows.
func manyTeams(teams, agents, done int) *core.Org {
	o := &core.Org{Schema: core.OrgSchema}
	text := func(kind string, n int) string {
		return fmt.Sprintf("%s %d %s", kind, n, strings.Repeat("the billing export and its checks ", 16))
	}
	for t := 0; t < teams; t++ {
		team := &core.OrgTeam{ID: fmt.Sprintf("team-%02d", t), Name: fmt.Sprintf("demo-%02d", t), Root: fmt.Sprintf("/work/demo-%02d", t)}
		ob := core.OrgObjective{Key: "O1", Text: "ship the export"}
		for a := 0; a < agents; a++ {
			agent := &core.OrgAgent{ID: fmt.Sprintf("builder.kite%d", a), Duty: "builds", Now: []string{text("KR now", a)},
				Sessions: []*core.HostSession{{Tool: "claude", SessionID: fmt.Sprintf("s-%d-%d", t, a), Status: "busy"}}}
			for d := 0; d < done; d++ {
				agent.Done = append(agent.Done, text("KR done", d))
				agent.DoneDates = append(agent.DoneDates, fmt.Sprintf("2026-%02d-%02d", 12-d/28, 28-d%28))
			}
			team.Agents = append(team.Agents, agent)
			ob.KRs = append(ob.KRs, text("KR open", a))
		}
		team.Objectives = []core.OrgObjective{ob}
		team.Issues = []string{"Q1 waits on the user"}
		o.Teams = append(o.Teams, team)
		o.Attention = append(o.Attention, fmt.Sprintf("demo-%02d: Q1 waits on the user", t))
	}
	return o
}

func boardCounts(o *core.Org) (sessions, now, done, krs, issues int) {
	for _, t := range o.Teams {
		issues += len(t.Issues)
		for _, ob := range t.Objectives {
			krs += len(ob.KRs)
		}
		for _, a := range t.Agents {
			sessions, now, done = sessions+len(a.Sessions), now+len(a.Now), done+len(a.Done)
		}
	}
	return
}

// A host with many teams sends every done entry, shortened, instead of
// leaving some out: nothing is cut and no issue is written.
func TestSnapshotManyTeamsKeepsEveryDoneEntry(t *testing.T) {
	t.Setenv("SUNSTACK_HOME", t.TempDir())
	raw, _ := json.Marshal(manyTeams(16, 3, 12))
	lines := manyTeams(16, 3, 12)
	for _, team := range lines.Teams {
		for _, a := range team.Agents {
			for i := range a.Done {
				a.Done[i] = cutLine(a.Done[i])
			}
			a.Now[0] = cutLine(a.Now[0])
		}
		for i := range team.Objectives[0].KRs {
			team.Objectives[0].KRs[i] = cutLine(team.Objectives[0].KRs[i])
		}
	}
	cut, _ := json.Marshal(lines)
	b, err := snapshotOf(manyTeams(16, 3, 12))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("16 teams, 48 agents, 576 done entries: %d bytes as built, %d with lines cut to %d characters, %d sent (limit %d)", len(raw), len(cut), lineCut, len(b), MaxFrame)
	if len(cut) <= MaxFrame {
		t.Fatal("the fixture fits without shortening done entries")
	}
	o := decodeSnap(t, b)
	sessions, now, done, krs, issues := boardCounts(o)
	if o.Trimmed != "" || sessions != 48 || now != 48 || done != 576 || krs != 48 || issues != 16 || len(o.Attention) != 16 {
		t.Fatalf("trimmed %q; %d sessions, %d now, %d done, %d key results, %d issues", o.Trimmed, sessions, now, done, krs, issues)
	}
	for _, d := range o.Teams[0].Agents[0].Done {
		if utf8.RuneCountInString(d) > doneCut || !strings.HasPrefix(d, "KR done ") {
			t.Fatalf("done entry not shortened to its start: %q", d)
		}
	}
	if got := core.ReadIssues(time.Time{}); len(got) != 0 {
		t.Fatalf("an issue for a snapshot that left nothing out: %+v", got)
	}
}

// Still over the limit, the oldest done entries go first. Live sessions,
// current work, open key results and what waits on the user all stay, and
// the reader is told how many entries are not shown.
func TestSnapshotTrimsOldestDoneOnly(t *testing.T) {
	t.Setenv("SUNSTACK_HOME", t.TempDir())
	b, err := snapshotOf(manyTeams(16, 3, 40))
	if err != nil {
		t.Fatal(err)
	}
	o := decodeSnap(t, b)
	sessions, now, done, krs, issues := boardCounts(o)
	if sessions != 48 || now != 48 || krs != 48 || issues != 16 || len(o.Attention) != 16 {
		t.Fatalf("%d sessions, %d now, %d key results, %d issues, %d attention", sessions, now, krs, issues, len(o.Attention))
	}
	if done == 0 || done >= 1920 || o.Trimmed != fmt.Sprintf("snapshot cut to fit 256 KB: %d done entries not shown", 1920-done) {
		t.Fatalf("%d done entries kept, note %q", done, o.Trimmed)
	}
	// Each agent keeps a newest-first prefix of its entries, and no agent
	// keeps an entry older than one another agent lost.
	short, long := 40, 0
	for _, team := range o.Teams {
		for _, a := range team.Agents {
			for i, d := range a.Done {
				if !strings.HasPrefix(d, fmt.Sprintf("KR done %d ", i)) {
					t.Fatalf("entry %d of %s is not its %d newest: %q", i, a.ID, i+1, d)
				}
			}
			short, long = min(short, len(a.Done)), max(long, len(a.Done))
		}
	}
	if long-short > 1 {
		t.Errorf("agents keep %d to %d entries: older entries outlived newer ones", short, long)
	}
	v := &OrgView{OrgName: "personal", HubName: "server", Hosts: []*HostView{{ID: "x1", Name: "server", State: "live", Org: o, HasSnap: true}}}
	if !strings.Contains(v.Text("", nil), o.Trimmed) {
		t.Error("the other hosts' view does not say how many entries are not shown")
	}
}
