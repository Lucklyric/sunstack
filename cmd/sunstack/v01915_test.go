package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// An agent whose role file is already role.md (written by a later version
// on another host) is read like one with AGENT.md, and amended in place:
// this version reads role.md and still writes AGENT.md.
func TestRoleFileReadInPlace(t *testing.T) {
	p := fixture(t)
	dir := filepath.Join(p, "sunstack", "builder.alice")
	b, err := os.ReadFile(filepath.Join(dir, "AGENT.md"))
	must(t, err)
	must(t, os.Remove(filepath.Join(dir, "AGENT.md")))
	must(t, os.WriteFile(filepath.Join(dir, "role.md"), []byte(strings.Replace(string(b), "## Role\n", "## Role\nFrom role.md\n", 1)), 0o644))

	r := sh(t, p, nil, "team")
	expect(t, r, 0, "team")
	requireContains(t, r.out, "builder.alice")
	r = sh(t, p, nil, "snapshot", "builder.alice", "AGENT.md")
	expect(t, r, 0, "snapshot by the old name")
	requireContains(t, r.out, "From role.md")
	sum := field(sumRe, r.out)
	tmp := filepath.Join(p, "sunstack", "_local", "tmp", "builder.alice")
	must(t, os.MkdirAll(tmp, 0o755))
	cand := filepath.Join(tmp, "role.md")
	must(t, os.WriteFile(cand, []byte("---\ntitle: builder\nfrom: custom\n---\n## Role\nAmended\n"), 0o644))
	expect(t, sh(t, p, nil, "amend", "builder.alice", "role.md", cand, sum, "--summary", "x"), 0, "amend by the new name")
	got, err := os.ReadFile(filepath.Join(dir, "role.md"))
	if err != nil || !strings.Contains(string(got), "Amended") {
		t.Fatalf("role.md not amended in place: %v %q", err, got)
	}
	if _, err := os.Stat(filepath.Join(dir, "AGENT.md")); !os.IsNotExist(err) {
		t.Errorf("an AGENT.md appeared next to role.md: %v", err)
	}

	// New agents get role.md since v0.19.17 (role file step 2).
	expect(t, sh(t, p, nil, "hire", "builder", "carol"), 0, "hire")
	if _, err := os.Stat(filepath.Join(p, "sunstack", "builder.carol", "role.md")); err != nil {
		t.Errorf("a new agent got no role.md: %v", err)
	}
	if _, err := os.Stat(filepath.Join(p, "sunstack", "builder.carol", "AGENT.md")); !os.IsNotExist(err) {
		t.Errorf("a new agent got an AGENT.md: %v", err)
	}
}
