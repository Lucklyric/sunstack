package core

import (
	"reflect"
	"testing"
)

func TestMissingBriefBlocks(t *testing.T) {
	head := "Goal: fix it\nScope: core\nVerify: go test\nReport: summary\n"
	for body, want := range map[string][]string{
		head + "Done when: tests pass\n":                    nil,
		head + "Done when:\n- tests pass\n- docs updated\n": nil,
		head + "Done when:\n\n1. tests pass\n":              nil,
		head + "Done when:\n  tests pass\n":                 nil,
		head + "Done when:\nnot a list item\n":              nil,
		head + "Done when:\n\ntests pass\n":                 nil,
		head + "Done when:\n":                               {"Done when"},
		head + "Done when:\nContext: none\n":                {"Done when"},
		head + "Done when:\n## Notes\nx\n":                  {"Done when"},
		"Goal:\n- a\nScope: s\nDone when: d\nVerify: v\n":   {"Report"},
		// Markdown headings and bold labels (v0.19.17).
		"## Goal\nfix it\n## Scope\ncore\n## Done when\n- tests pass\n## Verify\ngo test\n## Report\nsummary\n": nil,
		"# Goal:\n\nfix it\n### Scope: core\n**Done when:** tests pass\n**Verify**: go test\n## Report\n":       {"Report"},
		"Goal setting matters\nScope: s\nDone when: d\nVerify: v\nReport: r\n":                                  {"Goal"},
	} {
		if got := MissingBrief(body); !reflect.DeepEqual(got, want) {
			t.Errorf("MissingBrief(%q) = %v, want %v", body, got, want)
		}
	}
}
