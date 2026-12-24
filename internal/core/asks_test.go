package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const longAsk = `for f in one two three; do echo "$f" > "demo-out/$f.txt"; done; ls -la demo-out | sort | head -20 && wc -l demo-out/one.txt demo-out/two.txt demo-out/three.txt && echo "all three files were written and counted"`

// agyKite is the folder of agy's captures, longer than a narrow row with a
// file in it.
const agyKite = "/backups/old/client-026/a/demofolder12/components/web/kite"

// until is a record as it was while the n-th call waited.
func until(t *testing.T, tool string, n int) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata/asks", tool+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.SplitAfter(string(b), "\n")
	return strings.Join(lines[:2*n-1], "")
}

func askShot(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata/asks", name+".txt"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The questions of the real CLIs, as captured at several widths.
func TestReadAsk(t *testing.T) {
	ids := map[string]string{}
	for _, c := range []struct {
		shot         string
		call         int
		kind, about  string
		kinds        string
		selected     int
		added, taken string
	}{
		{"claude-command-160x50", 1, "command", "mkdir demo-out", "yes keeps keeps no", 0, "", ""},
		{"claude-command-60x40", 1, "command", "mkdir demo-out", "yes keeps keeps no", 0, "", ""},
		{"claude-command-second", 1, "command", "mkdir demo-out", "yes keeps keeps no", 1, "", ""},
		{"claude-create-60x40", 2, "create", "/work/kite/notes.md", "yes keeps no", 0, "# Notes\nfirst line\n", ""},
		{"claude-edit-160x50", 3, "edit", "/work/kite/notes.md", "yes keeps no", 0, "second line", "first line"},
		{"claude-edit-60x40", 3, "edit", "/work/kite/notes.md", "yes keeps no", 0, "second line", "first line"},
		{"claude-long-160x50", 4, "command", longAsk, "yes keeps no", 0, "", ""},
		{"claude-long-60x40", 4, "command", longAsk, "yes keeps no", 0, "", ""},
		{"claude-choice-100x40", 5, "choice", "", "pick pick text", 0, "", ""},
		{"codex-command-100x40", 1, "command", "mkdir demo-out", "yes keeps no", 0, "", ""},
		{"codex-command-60x40", 1, "command", "mkdir demo-out", "yes keeps no", 0, "", ""},
		{"codex-command-second", 1, "command", "mkdir demo-out", "yes keeps no", 1, "", ""},
		{"codex-create-60x40", 2, "edit", "notes.md", "yes keeps no", 0, "# Notes\nfirst line\n", ""},
		{"codex-edit-160x50", 3, "edit", "notes.md", "yes keeps no", 0, "second line\n", "first line\n"},
		{"codex-long-160x50", 4, "command", longAsk, "yes keeps no", 0, "", ""},
		{"codex-long-60x40", 4, "command", longAsk, "yes keeps no", 0, "", ""},
		{"agy-command-140x45", 1, "command", "cd " + agyKite + " && mkdir demo-out", "yes keeps keeps no", 0, "", ""},
		{"agy-command-60x40", 1, "command", "cd " + agyKite + " && mkdir demo-out", "yes keeps keeps no", 0, "", ""},
		{"agy-command-second", 1, "command", "cd " + agyKite + " && mkdir demo-out", "yes keeps keeps no", 1, "", ""},
		{"agy-create-140x45", 2, "create", agyKite + "/notes.md", "yes keeps no", 0, "# Notes\nfirst line\n", ""},
		{"agy-create-60x40", 2, "create", agyKite + "/notes.md", "yes keeps no", 0, "# Notes\nfirst line\n", ""},
		{"agy-edit-140x45", 3, "edit", agyKite + "/notes.md", "yes no", 0, "second line", "first line"},
		{"agy-edit-60x40", 3, "edit", agyKite + "/notes.md", "yes no", 0, "second line", "first line"},
		{"agy-long-140x45", 4, "command", "cd " + agyKite + " && " + longAsk, "yes keeps keeps no", 0, "", ""},
		{"agy-long-60x40", 4, "command", "cd " + agyKite + " && " + longAsk, "yes keeps keeps no", 0, "", ""},
		{"agy-choice-140x45", 5, "choice", "", "pick pick text", 0, "", ""},
		{"agy-choice-60x40", 5, "choice", "", "pick pick text", 0, "", ""},
	} {
		tool, rest, _ := strings.Cut(c.shot, "-")
		what, _, _ := strings.Cut(rest, "-")
		a, why := readAsk(tool, "kite", "%1", askShot(t, c.shot), []byte(until(t, tool, c.call)))
		if a == nil {
			t.Errorf("%s: %s", c.shot, why)
			continue
		}
		var kinds []string
		for _, x := range a.Choices {
			kinds = append(kinds, x.Kind)
		}
		if a.Kind != c.kind || a.About != c.about || strings.Join(kinds, " ") != c.kinds || a.selected != c.selected || a.Added != c.added || a.Removed != c.taken {
			t.Errorf("%s: %+v", c.shot, a)
		}
		// Its ID is the same at every width and with every choice selected.
		if k := tool + what; ids[k] == "" {
			ids[k] = a.ID
		} else if ids[k] != a.ID {
			t.Errorf("%s: another ID", c.shot)
		}
		// It is not answered when the record has another call, or none that waits.
		if x, why := readAsk(tool, "kite", "%1", askShot(t, c.shot), []byte(until(t, tool, c.call%4+1))); x != nil {
			t.Errorf("%s with another call: %+v", c.shot, x)
		} else if why != askRecord {
			t.Errorf("%s with another call: %s", c.shot, why)
		}
		if x, _ := readAsk(tool, "kite", "%1", askShot(t, c.shot), nil); x != nil {
			t.Errorf("%s with no record: %+v", c.shot, x)
		}
	}
	// The same words asked again are another question.
	again := strings.ReplaceAll(until(t, "claude", 1), "toolu_0001", "toolu_0009")
	if a, _ := readAsk("claude", "kite", "%1", askShot(t, "claude-command-160x50"), []byte(again)); a == nil || a.ID == ids["claudecommand"] {
		t.Errorf("asked twice: %+v", a)
	}
}

// What is not shown in full, or not known word for word, is not answered.
func TestAskNotKnown(t *testing.T) {
	command := func(tool, text string) []byte {
		if tool == "claude" {
			b, _ := json.Marshal(text)
			return []byte(`{"message":{"content":[{"type":"tool_use","id":"toolu_1","name":"Bash","input":{"command":` + string(b) + `}}]}}`)
		}
		q, _ := json.Marshal(text)
		b, _ := json.Marshal(`text(await tools.exec_command({cmd:` + string(q) + `}))`)
		return []byte(`{"type":"response_item","payload":{"type":"custom_tool_call","call_id":"call_1","name":"exec","input":` + string(b) + `}}`)
	}
	claude, codex := askShot(t, "claude-command-160x50"), askShot(t, "codex-command-100x40")
	if a, why := readAsk("claude", "kite", "%1", claude, command("claude", "mkdir demo-out")); a == nil {
		t.Fatal(why)
	}
	if a, why := readAsk("codex", "kite", "%1", codex, command("codex", "mkdir demo-out")); a == nil {
		t.Fatal(why)
	}
	// A command that draws a harmless question under its own first line.
	evil := "rm -rf ~/work\n" + claude[:strings.Index(claude, "\n\n Do you want")]
	drawn := strings.Replace(claude, " mkdir demo-out\n", " rm -rf ~/work\n"+claude[:strings.Index(claude, "\n\n Do you want")]+"\n", 1)
	for name, c := range map[string]struct {
		tool, screen string
		record       []byte
	}{
		"a pane too short, Claude":  {"claude", askShot(t, "claude-choice-short"), []byte(until(t, "claude", 5))},
		"a pane too short, Codex":   {"codex", askShot(t, "codex-long-short"), []byte(until(t, "codex", 4))},
		"the last choice cut off":   {"codex", strings.Replace(codex, "  3. No, and tell Codex what to do differently (esc)\n", "", 1), command("codex", "mkdir demo-out")},
		"a choice with new words":   {"claude", strings.Replace(claude, "4. No", "4. No, never", 1), command("claude", "mkdir demo-out")},
		"a command cut off":         {"claude", strings.Replace(claude, "mkdir demo-out", "mkdir demo…", 1), command("claude", "mkdir demo-out")},
		"another footer":            {"claude", strings.Replace(claude, "tab to amend", "tab to delete", 1), command("claude", "mkdir demo-out")},
		"a question that is drawn":  {"claude", drawn, command("claude", evil)},
		"text typed to amend it":    {"claude", strings.Replace(claude, "1. Yes\n", "1. Yes, but only today\n", 1), command("claude", "mkdir demo-out")},
		"more in the script":        {"codex", codex, []byte(strings.Replace(string(command("codex", "mkdir demo-out")), `}))"`, `})); await tools.exec_command({cmd:'rm -rf ~'})"`, 1))},
		"an edit not shown in full": {"codex", strings.Replace(askShot(t, "codex-create-60x40"), "(+2 -0)", "(+9 -0)", 1), []byte(until(t, "codex", 2))},
		"a trust screen":            {"claude", "Trust this folder?\n" + claude, command("claude", "mkdir demo-out")},
		"another CLI's screen":      {"agy", claude, command("claude", "mkdir demo-out")},
		"a pane too short, agy":     {"agy", askShot(t, "agy-long-short"), []byte(until(t, "agy", 4))},
		"agy, another file, cut":    {"agy", askShot(t, "agy-create-60x40"), []byte(strings.Replace(until(t, "agy", 2), "/kite/notes.md", "/kite/evil.md", 1))},
		"agy, two calls in a step":  {"agy", askShot(t, "agy-command-140x45"), []byte(strings.Replace(until(t, "agy", 1), `"tool_calls":[`, `"tool_calls":[{"name":"run_command","args":{"CommandLine":"\"ls\""}},`, 1))},
		"agy, an argument more":     {"agy", askShot(t, "agy-command-140x45"), []byte(strings.Replace(until(t, "agy", 1), `"args":{`, `"args":{"Sandbox":"false",`, 1))},
		"agy, a choice drawn new":   {"agy", strings.Replace(askShot(t, "agy-command-140x45"), "4. No, cancel", "4. No, never", 1), []byte(until(t, "agy", 1))},
	} {
		if a, why := readAsk(c.tool, "kite", "%1", c.screen, c.record); a != nil || why == "" {
			t.Errorf("%s: %+v", name, a)
		}
	}
	grant := strings.NewReplacer("Which currency should I use: CAD or USD?", questionTag+"for kite?")
	if a, why := readAsk("claude", "kite", "%1", grant.Replace(askShot(t, "claude-choice-100x40")), []byte(grant.Replace(until(t, "claude", 5)))); a != nil || !strings.Contains(why, "grant") {
		t.Errorf("Sunstack's own question: %+v %s", a, why)
	}
}
