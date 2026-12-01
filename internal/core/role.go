package core

import (
	"os"
	"path/filepath"
)

// An agent's role file is sunstack/<id>/AGENT.md. It is being renamed to
// role.md in two steps, so hosts of one team on different versions keep
// seeing every agent: this version reads role.md when an agent has one and
// still writes AGENT.md; a later version writes role.md once every host reads
// it.
const (
	RoleFile       = "role.md"
	LegacyRoleFile = "AGENT.md"
	// writeRoleFile is the name new agents get in this version.
	writeRoleFile = LegacyRoleFile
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
