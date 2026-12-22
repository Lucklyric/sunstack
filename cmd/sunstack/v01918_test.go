package main

// v0.19.18: next always names the session, so the skill can check the name
// against the work and the naming standard.

import (
	"strings"
	"testing"
)

func TestNextNamesSessionWhenTitleMatches(t *testing.T) {
	p := fixture(t)
	s := privateTmux(t, p, isolatedEnv(t))
	sid := "00000000-0000-4000-8000-000000001918"
	cenv := append(append([]string{}, s.env...), "CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID="+sid)
	outside := t.TempDir()
	claudeTitle176(t, s.env, sid, titleLine176(sid, "review"))
	expect(t, sh(t, outside, cenv, "name", "review"), 0, "name")
	r := sh(t, outside, cenv, "next")
	expect(t, r, 0, "next")
	// The Sunstack name is <folder>/review; once the CLI title is the same,
	// the line names it with nothing to do.
	i := strings.Index(r.out, "/rename ")
	if i < 0 {
		t.Fatalf("no /rename line:\n%s", r.out)
	}
	name := strings.TrimSpace(strings.SplitN(r.out[i+len("/rename "):], "\n", 2)[0])
	claudeTitle176(t, s.env, sid, titleLine176(sid, name))
	r = sh(t, outside, cenv, "next")
	expect(t, r, 0, "next")
	requireContains(t, r.out, "This session: named "+name+" (the CLI title matches)\n")
	if strings.Contains(r.out, "do: /rename") || strings.Contains(r.out, "do: sunstack name") {
		t.Errorf("a matching name still asks for a step:\n%s", r.out)
	}
}
