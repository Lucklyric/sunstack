package assets

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// Codex parses skill frontmatter as YAML and skips a skill it cannot read:
// an unquoted value must not hold ": " or " #".
func TestSkillFrontmatterIsYAML(t *testing.T) {
	files, _ := filepath.Glob("../../plugins/*/skills/*/SKILL.md")
	if len(files) == 0 {
		t.Fatal("no skills found")
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		parts := strings.SplitN(string(b), "---", 3)
		if len(parts) < 3 {
			t.Errorf("%s: no frontmatter", f)
			continue
		}
		for _, line := range strings.Split(parts[1], "\n") {
			_, v, ok := strings.Cut(line, ": ")
			if !ok || strings.HasPrefix(v, "'") || strings.HasPrefix(v, "\"") || strings.HasPrefix(v, "|") || strings.HasPrefix(v, ">") {
				continue
			}
			if strings.Contains(v, ": ") || strings.Contains(v, " #") {
				t.Errorf("%s: quote this value: %.60s", f, line)
			}
		}
	}
}

// The rules of Codex's own skill check (quick_validate.py): the name, the
// allowed keys, and a description of at most 1024 characters with no angle
// brackets.
func TestSkillsKeepCodexRules(t *testing.T) {
	files, _ := filepath.Glob("../../plugins/*/skills/*/SKILL.md")
	if len(files) == 0 {
		t.Fatal("no skills found")
	}
	allowed := map[string]bool{"name": true, "description": true, "license": true, "allowed-tools": true, "metadata": true}
	name := regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		head, _, ok := strings.Cut(strings.TrimPrefix(string(b), "---\n"), "\n---\n")
		if !ok || !strings.HasPrefix(string(b), "---\n") {
			t.Errorf("%s: no frontmatter", f)
			continue
		}
		front := map[string]string{}
		for _, line := range strings.Split(head, "\n") {
			// Every skill keeps each value on its key's own line.
			k, v, _ := strings.Cut(line, ":")
			if !allowed[k] {
				t.Errorf("%s: not a key Codex allows, or a value over several lines: %.60s", f, line)
			}
			front[k] = strings.Trim(strings.TrimSpace(v), `'"`)
		}
		if n := front["name"]; !name.MatchString(n) || len(n) > 64 {
			t.Errorf("%s: name %q", f, n)
		}
		d := front["description"]
		if n := len([]rune(d)); n == 0 || n > 1024 || strings.ContainsAny(d, "<>") || strings.HasPrefix(d, "|") {
			t.Errorf("%s: the description needs 1 to 1024 characters (%d) on one line, with no angle brackets", f, n)
		}
	}
}

// Codex reads the portable plugin.json, older Codex the one in .codex-plugin
// and Claude Code the one in .claude-plugin: the same plugin, with only the
// OpenAI settings, or Claude Code's own hooks, added.
func TestPluginManifestsAgree(t *testing.T) {
	read := func(f string) map[string]any {
		t.Helper()
		b, err := os.ReadFile(filepath.Join("../../plugins/sunstack", f))
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		return m
	}
	portable, codex, claude := read("plugin.json"), read(".codex-plugin/plugin.json"), read(".claude-plugin/plugin.json")
	if portable["$schema"] != "https://agent-plugins.org/schemas/1.0.0/plugin.schema.json" || portable["extensions"] == nil {
		t.Errorf("plugin.json is not the portable manifest: %v", portable)
	}
	delete(portable, "$schema")
	delete(portable, "extensions")
	if claude["hooks"] != "./hooks/claude.json" {
		t.Errorf("Claude Code's own hooks are not declared: %v", claude["hooks"])
	}
	delete(claude, "hooks")
	if !reflect.DeepEqual(portable, claude) || !reflect.DeepEqual(portable, codex) {
		t.Errorf("the manifests differ:\n%v\n%v\n%v", portable, claude, codex)
	}
}

// The verify skill hires from the verifier template when no agent fits.
func TestVerifierTemplate(t *testing.T) {
	b, ok := Template("verifier")
	if !ok {
		t.Fatal("no verifier template")
	}
	for _, want := range []string{"title: verifier", "from: verifier@" + LibraryVersion, "## Role", "## How I work", "## Context policy"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("verifier template lacks %q", want)
		}
	}
}

// skillRef finds a skill named in text; names may hold hyphens (formal-verify).
var skillRef = regexp.MustCompile("(?:(?:the |use |\\()([a-z]+(?:-[a-z]+)*) skill\\b|skills `([a-z]+(?:-[a-z]+)*)` and `([a-z]+(?:-[a-z]+)*)`|skills? `([a-z]+(?:-[a-z]+)*)`|[/$]sunstack:([a-z]+(?:-[a-z]+)*)|(?:the |\\()([a-z]+(?:-[a-z]+)*) or [a-z]+(?:-[a-z]+)* skill\\b)")

// Every skill named in the skills, the READMEs and the CLI's messages exists,
// and each skill's name matches its folder.
func TestSkillReferencesExist(t *testing.T) {
	dirs, _ := filepath.Glob("../../plugins/sunstack/skills/*/SKILL.md")
	have := map[string]bool{}
	for _, f := range dirs {
		name := filepath.Base(filepath.Dir(f))
		have[name] = true
		b, _ := os.ReadFile(f)
		if !strings.Contains(string(b), "\nname: "+name+"\n") {
			t.Errorf("%s: name is not %q", f, name)
		}
	}
	// A skill is named after the CLI command it runs.
	for _, n := range []string{"health", "hire", "send"} {
		if !have[n] {
			t.Errorf("no %s skill", n)
		}
	}
	files := append(dirs, "../../README.md", "project/README.md", "project/PROTOCOL.md")
	for _, root := range []string{"../../cmd", "../../internal"} {
		filepath.WalkDir(root, func(f string, d fs.DirEntry, err error) error {
			if err == nil && strings.HasSuffix(f, ".go") && !strings.HasSuffix(f, "_test.go") && !strings.Contains(f, "testdata") {
				files = append(files, f)
			}
			return nil
		})
	}
	ref := skillRef
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		text := strings.Join(strings.Fields(string(b)), " ") // a name wrapped over two lines
		for _, m := range ref.FindAllStringSubmatch(text, -1) {
			name := m[1] + m[3] + m[4] + m[5] + m[6]
			if m[2] != "" && !have[m[2]] {
				t.Errorf("%s names a skill that does not exist: %q", f, m[0])
			}
			if !have[name] {
				t.Errorf("%s names a skill that does not exist: %q", f, m[0])
			}
		}
	}
	// Old skill names stay only as trigger words in a description.
	old := regexp.MustCompile(`\b(?:checkup|recruit(?:s|ing|ed)?)\b`)
	for _, f := range dirs {
		b, _ := os.ReadFile(f)
		parts := strings.SplitN(string(b), "---", 3)
		if len(parts) == 3 {
			if m := old.FindString(parts[2]); m != "" {
				t.Errorf("%s uses the old name %q", f, m)
			}
		}
	}
}

// Each form of skillRef captures a hyphenated name whole, on either side of a pair.
func TestSkillRefNames(t *testing.T) {
	for text, want := range map[string]string{
		"the formal-verify skill":              "formal-verify",
		"/sunstack:formal-verify":              "formal-verify",
		"skill `formal-verify`":                "formal-verify",
		"skills `formal-verify` and `no-such`": "formal-verify no-such",
		"skills `verify` and `formal-verify`":  "verify formal-verify",
		"(the formal-verify or verify skill":   "formal-verify",
	} {
		m := skillRef.FindStringSubmatch(text)
		var got []string
		for _, g := range m[1:] {
			if g != "" {
				got = append(got, g)
			}
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%q: got %q, want %q", text, got, want)
		}
	}
}

func TestSkillListingBudget(t *testing.T) {
	for name, triggers := range map[string][]string{
		"ask":    {"/sunstack:ask", "$sunstack:ask", "ask sunstack", "let sunstack", "use sunstack to", "check sunstack", "have sunstack", "sunstack,", "board ask"},
		"drive":  {"use codex", "ask codex", "run codex", "call codex", "have codex", "let codex", "tell codex", "get codex to", "delegate this to codex", "with codex", "via codex", "codex cli", "resume the codex session"},
		"verify": {"verify this", "acceptance check", "write the verification document", "run map"},
	} {
		b, err := os.ReadFile(filepath.Join("../../plugins/sunstack/skills", name, "SKILL.md"))
		if err != nil {
			t.Fatal(err)
		}
		line := strings.TrimPrefix(strings.Split(string(b), "\n")[2], "description: ")
		if len([]rune(line)) >= 1024 {
			t.Errorf("%s description too long: %d", name, len([]rune(line)))
		}
		for _, key := range triggers {
			if !strings.Contains(line, key) {
				t.Errorf("%s lost %q", name, key)
			}
		}
	}
}
