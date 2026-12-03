package core

import (
	"os"
	"path/filepath"
)

// An agent's role file is sunstack/<id>/role.md. It was AGENT.md before:
// v0.19.15 learned to read role.md, and since v0.19.17, when every host of
// the user ran v0.19.15 or newer, new agents get role.md. An agent that still
// has AGENT.md keeps it, and it is read as before.
const (
	RoleFile       = "role.md"
	LegacyRoleFile = "AGENT.md"
	// writeRoleFile is the name new agents get.
	writeRoleFile = RoleFile
)

// roleIn is the role file in dir: role.md, else AGENT.md, else the name a
// new agent gets.
func roleIn(dir string) string {
	for _, n := range []string{RoleFile, LegacyRoleFile} {
		if st, err := os.Lstat(filepath.Join(dir, n)); err == nil && st.Mode().IsRegular() {
			return filepath.Join(dir, n)
		}
	}
	return filepath.Join(dir, writeRoleFile)
}

// RolePath is agent id's role file (roleIn).
func (p *Project) RolePath(id string) string { return roleIn(p.AgentDir(id)) }

// IsRoleRel reports whether rel names an agent's role file, by either name.
func IsRoleRel(rel string) bool { return rel == RoleFile || rel == LegacyRoleFile }
