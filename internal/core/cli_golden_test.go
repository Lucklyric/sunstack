package core

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

// What Sunstack makes of each CLI's screens and records, and the commands it
// builds for it, as text. A change in it is a change in what is typed, or in
// what is said of a session. UPDATE_GOLDEN=1 writes it anew. With
// GOLDEN_SCREENS and GOLDEN_RECORDS (files that name one path on a line, a
// record's after its CLI) and GOLDEN_OUT it renders other files, so that two
// versions can be compared on them.
func TestCLIGolden(t *testing.T) {
	bin := t.TempDir()
	fitCommand(t, bin, "tmux", `printf '%s' "$SCREEN"`)
	home := os.Getenv("HOME")
	t.Setenv("SUNSTACK_HOME", filepath.Join(t.TempDir(), "home"))
	path := os.Getenv("PATH")
	var out strings.Builder
	say := func(f string, v ...any) { fmt.Fprintf(&out, f+"\n", v...) }
	tools := []string{"claude", "codex", "agy"}

	list := func(env, pattern string) (files []string) {
		if f := os.Getenv(env); f != "" {
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			return strings.Split(strings.TrimSpace(string(b)), "\n")
		}
		files, _ = filepath.Glob(pattern)
		sort.Strings(files)
		return files
	}
	t.Setenv("PATH", bin)
	for _, f := range list("GOLDEN_SCREENS", "testdata/screens/*.txt") {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		plain := sgrRe.ReplaceAllString(string(raw), "")
		for _, tool := range tools {
			say("screen %s as %s", filepath.Base(f), tool)
			tail := screenTail(plain, 15)
			line, ok := inputLine(tool, tail)
			text, okText := inputText(tool, plain)
			start, end, okRows := composerRows(tool, strings.Split(plain, "\n"))
			say("  input line %q %v, text %q %v, rows %d-%d %v, area %d of %d", line, ok, text, okText, start, end, okRows, len(promptArea(tool, tail)), len(tail))
			say("  ready %v, started %v, box ready %v, waits %v, blocked %v, insert %v, leading space %v, trust title %v", ReadyForInput(tool, plain), CLIReady(tool, plain), boxReady(tool, plain), paneWaits(tool, plain), blockedScreen(tool, plain), insertMode(tool, plain), leadingSpace(tool, plain), trustTitle(tool, plain))
			say("  exact %v", exactLine(tool, plain, line))
			for _, ts := range trustScreens {
				if sel, ok := parseMenu(plain, ts); ok || narrowReview(plain, ts) {
					say("  menu %s: option %d %v, narrow %v", ts.mark, sel, ok, narrowReview(plain, ts))
				}
			}
			for _, cursor := range [][2]int{{2, start}, {9, start}, {0, 0}} {
				os.Setenv("SCREEN", strings.TrimRight(string(raw), "\n")+fmt.Sprintf("\nsunstack-cursor %d %d\n", cursor[0], cursor[1]))
				b := captureBox("", "%1", tool)
				if b == nil {
					say("  no box")
					break
				}
				say("  box with the cursor at %v: start %d, empty %v, %x", cursor, b.Start, b.empty, sha256.Sum256([]byte(b.Rows)))
			}
		}
	}
	os.Unsetenv("SCREEN")
	t.Setenv("PATH", path)

	records := []string{"claude testdata/records/00000000-0000-4000-8000-0000000000a1.jsonl", "codex testdata/records/codex.jsonl", "agy testdata/records/brain/00000000-0000-4000-8000-0000000000b1/.system_generated/logs/transcript.jsonl"}
	if os.Getenv("GOLDEN_RECORDS") != "" {
		records = list("GOLDEN_RECORDS", "")
	}
	for _, r := range records {
		tool, f, _ := strings.Cut(r, " ")
		if _, err := os.Stat(f); err != nil {
			continue
		}
		say("record %s of %s", filepath.Base(f), tool)
		for i, turn := range ChatTurns(f, tool, 5) {
			say("  turn %d %s %s", i, turn.Role, short(turn.Text))
		}
		n, all := 0, sha256.New()
		eachTurn(f, tool, func(c ChatTurn) { n++; fmt.Fprint(all, c.Role, c.Text) })
		id := transcriptID(tool, f)
		title, known := SessionTitle(tool, id)
		say("  %d turns %x, id %s, model %s, title %s %v", n, all.Sum(nil), id, recordModel(f, tool), short(title), known)
		a := recordActivity(&Session{Tool: tool, path: f})
		say("  activity %s %s %s", short(a.Title), short(a.LastPrompt), short(a.LastReply))
		if tool == "codex" {
			_, status, _ := codexRollout(f)
			state, _ := codexBoundary(f)
			say("  status %s, boundary %s", status, state)
		}
		for _, expect := range []string{"", "and the totals?", NudgePrompt(tool, &Message{Type: "task"})} {
			tr := &transcript{tool: tool, path: f, expect: expect}
			err := tr.recent()
			say("  last turn, expecting %q: started %v ended %v matched %v how %q guessed %v reply %s error %v", expect, tr.started, tr.ended, tr.matched, tr.how, tr.guessed, short(strings.Join(tr.reply, "|")), err)
		}
		if in, err := os.Open(f); err == nil {
			u := &UsageReport{Until: time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)}
			s, points := u.transcript(in, tool, recordKey(f, tool))
			in.Close()
			sum := sha256.New()
			for _, p := range points {
				fmt.Fprintln(sum, p.when, p.model, p.turn, p.reset, num(p.input), num(p.uncached), num(p.cacheRead), num(p.cacheCreate), num(p.output), num(p.context))
			}
			say("  usage: id %s folder %s launcher %s name %s partial %v, %d points %x", s.ID, short(s.Folder), s.Launcher, short(s.Name), s.Partial, len(points), sum.Sum(nil))
		}
	}

	t.Setenv("HOME", "/home/demo")
	t.Setenv("CODEX_HOME", "")
	for _, tool := range append(tools, "") {
		say("commands for %q", tool)
		for _, effort := range []string{"", "low", "max", "ultra", "Odd"} {
			say("  effort %q %v:%s|%s", effort, validEffort(tool, effort), modelFlags(tool, "", effort), modelFlags(tool, "demo-1", effort))
		}
		for _, access := range []string{"", "read-only", "full-auto", "other"} {
			say("  access %q:%s", access, accessFlags(tool, access))
		}
		l := Launcher{Tool: tool, Cmd: []string{"~/bin/kite", "run"}, Args: []string{"--x y"}, Env: map[string]string{"CODEX_HOME": "~/two", "B": "it's"}}
		say("  launcher %s", l.Prefix())
		say("  nudge %q, resume %q, label %q", NudgePrompt(tool, &Message{Type: "task"}), ResumeCommand(&Live{Tool: tool, Session: "s1"}), toolName(tool))
		say("  question %v", QuestionInput(tool, "May I?"))
		say("  check nudge %v, named after %q, pane %v", checkNudge(NudgePrompt(tool, &Message{Type: "fyi"})), CLIName("builder."+tool+"-2"), claudePane(tool))
		plain, err := driveLine(tool, "count the orders")
		file, err2 := driveLine(tool, "two\nlines")
		if i := strings.Index(file, os.Getenv("SUNSTACK_HOME")); i >= 0 {
			file = file[:i] + "FILE" + file[i+strings.Index(file[i:], ".md"):]
		}
		say("  driven %q %v, %q %v", plain, err, file, err2)
		say("  launcher named so: %v; of that tool: %v", CheckLauncher(tool, Launcher{Tool: "claude"}), CheckLauncher("kite", Launcher{Tool: tool}))
	}
	t.Setenv("HOME", home)
	for _, c := range ListCLIs() {
		b, _ := json.Marshal(c)
		say("%s", b)
	}

	if f := os.Getenv("GOLDEN_OUT"); f != "" {
		if err := os.WriteFile(f, []byte(out.String()), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	const golden = "testdata/cli-golden.txt"
	if os.Getenv("UPDATE_GOLDEN") != "" {
		if err := os.WriteFile(golden, []byte(out.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, _ := os.ReadFile(golden)
	got, old := strings.Split(out.String(), "\n"), strings.Split(string(want), "\n")
	for i := range got {
		if i >= len(old) || got[i] != old[i] {
			t.Fatalf("line %d is\n%s\nand was\n%s", i+1, got[i], strings.Join(old[min(i, len(old)):min(i+1, len(old))], ""))
		}
	}
	if len(got) != len(old) {
		t.Fatalf("%d lines, and there were %d", len(got), len(old))
	}
}

func num(n *int64) string {
	if n == nil {
		return "-"
	}
	return fmt.Sprint(*n)
}

// short keeps a text comparable without showing all of it.
func short(s string) string {
	if len(s) <= 60 {
		return fmt.Sprintf("%q", s)
	}
	return fmt.Sprintf("%d bytes %x", len(s), sha256.Sum256([]byte(s)))
}

// recordKey is the ID a record's place gives, as the usage report asks for it.
func recordKey(path, tool string) string {
	if id := cliOf(tool).usage.id(path); id != "" {
		return id
	}
	return recordBase(path)
}
