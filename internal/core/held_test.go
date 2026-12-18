package core

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHeldTypedWhitespace(t *testing.T) {
	for _, tool := range []string{"claude", "codex"} {
		screen := "› one two\n\n  model · ~/test"
		if tool == "claude" {
			screen = "──────\n❯ one two\n──────"
		}
		h := held{Line: "one two", Box: composerText(tool, screen)}
		if !unchangedBox(tool, screen, &h) || unchangedBox(tool, strings.Replace(screen, "one two", "one  two", 1), &h) {
			t.Errorf("%s: changed whitespace bypassed Enter guard", tool)
		}
	}
}

func TestExactWrappedLine(t *testing.T) {
	// Replays of the two composers at 60 columns, including preserved
	// terminal padding, a path boundary, and a hard break inside a token.
	const prompt = "Review the billing workflow and list every scenario that checks how the demo wraps a long instruction across several rows in a narrow terminal window."
	border := strings.Repeat("─", 60)
	for _, tc := range []struct{ tool, body string }{
		{"codex", "› Review the billing workflow and list every scenario that\n  checks how the demo wraps a long instruction across\n  several rows in a narrow terminal window."},
		{"claude", "❯\u00a0Review the billing workflow and list every scenario that\n  checks how the demo wraps a long instruction across       \n  several rows in a narrow terminal window."},
	} {
		screen := border + "\n" + tc.body + "\n" + border + "\n  demo · billing"
		if !exactLine(tc.tool, screen, prompt) {
			t.Errorf("%s rejected word wraps", tc.tool)
		}
		for _, edit := range []string{
			strings.Replace(screen, "Review the", "Review  the", 1),
			strings.Replace(screen, "Review the", " Review the", 1),
			strings.Replace(screen, "checks", "check", 1),
			strings.Replace(screen, "checks", "checksx", 1),
			strings.Replace(screen, "window.", "window.\t", 1),
			strings.Replace(screen, "  checks", "   checks", 1),
			strings.Replace(screen, "  checks", "  \n  checks", 1),
		} {
			if exactLine(tc.tool, edit, prompt) {
				t.Errorf("%s accepted edited input %q", tc.tool, edit)
			}
		}
		for _, line := range []string{strings.Replace(prompt, "that checks", "that  checks", 1), strings.Replace(prompt, "that checks", "that\tchecks", 1)} {
			if exactLine(tc.tool, screen, line) {
				t.Errorf("%s accepted a hidden tab or multiple spaces", tc.tool)
			}
		}
	}
	for _, tool := range []string{"claude", "codex"} {
		mark := "› "
		if tool == "claude" {
			mark = "❯\u00a0"
		}
		screen := border + "\n" + mark + "Read demo/\n  bill\n  ing.md\n" + border + "\n  demo · billing"
		if !exactLine(tool, screen, "Read demo/billing.md") || exactLine(tool, screen, "Read demo/billxng.md") {
			t.Errorf("%s token wrap", tool)
		}
	}
}

func TestPendingLineExact(t *testing.T) {
	h := held{Stage: "pending", Line: "review billing"}
	for _, tc := range []struct {
		body string
		want bool
	}{
		{"review billing", true}, {"review billin", false}, {"review  billing", false}, {"review billing ", true},
		{"review billing\t", false}, {"reviewbilling", false}, {"review billingx", false}, {"review bill\n  ing", true}, {"review billing\n  x", false},
	} {
		screen := "──────\n› " + tc.body + "\n──────\n  demo persistent · ~/billing\n  file instructions"
		if unchangedBox("codex", screen, &h) != tc.want {
			t.Errorf("unexpected match for %q", tc.body)
		}
	}
}

func TestHeldWriteFailure(t *testing.T) {
	t.Setenv("SUNSTACK_HOME", t.TempDir())
	if err := os.WriteFile(filepath.Join(Home(), "drive"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := saveHeld("test", "%1", held{Stage: "held", Text: "draft"}); err == nil {
		t.Fatal("ignored hold file failure")
	}
}

func TestPaddedComposer(t *testing.T) {
	for _, width := range []int{60, 80, 100} {
		border := strings.Repeat("─", width)
		for _, tool := range []string{"codex", "claude"} {
			mark := "› "
			if tool == "claude" {
				mark = "❯\u00a0"
			}
			for _, sep := range []string{" ", ""} {
				part := strings.Repeat("k", width-3)
				last := "billing.md"
				line := part + sep + last
				box := mark + part + " \n" + fmt.Sprintf("%-*s", width, "  "+last)
				screen := border + "\n" + box + "\n" + border + "\n  demo · billing"
				if !exactLine(tool, screen, line) || tool == "codex" && !exactLine(tool, box+"\n\n  demo · billing", line) {
					t.Errorf("%s width %d, separator %q: padded prompt refused", tool, width, sep)
				}
				partial := strings.Replace(screen, fmt.Sprintf("%-*s", width, "  "+last), "  "+last+"     ", 1)
				if !exactLine(tool, partial, line) || exactLine(tool, partial, line+" ") {
					t.Errorf("%s width %d: partial repaint or trailing space in recorded line", tool, width)
				}
				for _, edit := range []string{
					strings.Replace(screen, "billing", "billinx", 1),
					strings.Replace(screen, "billing", "bi lling", 1),
					strings.Replace(screen, ".md ", ".mdx", 1),
					strings.Replace(screen, ".md ", ".md\t", 1),
				} {
					if exactLine(tool, edit, line) {
						t.Errorf("%s width %d: accepted changed input", tool, width)
					}
				}
			}
		}
	}
}
