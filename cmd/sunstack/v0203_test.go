package main

// v0.20.3: a free session outside any team is named for the folder it starts
// in when that is a subfolder of a repository, and for the repository in its
// top folder. The scope stays the repository's either way.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// freeNames spawns a free session in dir, once in a window of its own and
// once in the tmux home, and returns the window's name, the pane's title, the
// home session's name and the scope of each pane.
func freeNames(t *testing.T, repo, dir string) (window, title, home string, scopes []string) {
	t.Helper()
	s := privateTmux(t, repo, isolatedEnv(t))
	opt := func(pane, name string) string {
		return s.tmux(t, "display-message", "-p", "-t", pane, "#{"+name+"}")
	}
	// Outside a team, spawn --free takes its folder from --dir.
	r := sh(t, dir, s.env, "spawn", "--free", "--tool", "claude", "--dir", dir, "--place", "window")
	if r.code != 0 {
		t.Fatalf("free session in a window: exit %d: %s", r.code, r.stderr)
	}
	pane := field(paneRe, r.out)
	window, title = opt(pane, "window_name"), opt(pane, "pane_title")
	scopes = append(scopes, opt(pane, "@sunstack_scope"))
	r = sh(t, dir, s.env, "spawn", "--free", "--tool", "claude", "--dir", dir, "--place", "team")
	if r.code != 0 {
		t.Fatalf("free session in the tmux home: exit %d: %s", r.code, r.stderr)
	}
	pane = field(paneRe, r.out)
	home = opt(pane, "session_name")
	scopes = append(scopes, opt(pane, "@sunstack_scope"))
	return window, title, home, scopes
}

func freeRepo(t *testing.T) (repo, sub string) {
	t.Helper()
	repo = t.TempDir()
	gitRepo(t, repo, "https://example.com/me/bigrepo.git")
	sub = filepath.Join(repo, "tools", "lab")
	must(t, os.MkdirAll(sub, 0o755))
	return repo, sub
}

func TestFreeNameSubfolder(t *testing.T) {
	t.Parallel()
	repo, sub := freeRepo(t)
	window, title, home, scopes := freeNames(t, repo, sub)
	if window != "lab" || title != "lab/claude-1" || !strings.HasPrefix(home, "ss-lab-") {
		t.Errorf("in a subfolder: window %q, title %q, home %q; want lab, lab/claude-1, ss-lab-*", window, title, home)
	}
	for _, sc := range scopes {
		if sc != "group:https://example.com/me/bigrepo.git" {
			t.Errorf("scope %q, want the repository's", sc)
		}
	}
}

func TestFreeNameTopFolder(t *testing.T) {
	t.Parallel()
	repo, _ := freeRepo(t)
	window, title, home, scopes := freeNames(t, repo, repo)
	if window != "bigrepo" || title != "bigrepo/claude-1" || !strings.HasPrefix(home, "ss-bigrepo-") {
		t.Errorf("in the top folder: window %q, title %q, home %q; want bigrepo, bigrepo/claude-1, ss-bigrepo-*", window, title, home)
	}
	for _, sc := range scopes {
		if sc != "group:https://example.com/me/bigrepo.git" {
			t.Errorf("scope %q, want the repository's", sc)
		}
	}
}

func TestReopenWindowName(t *testing.T) {
	t.Parallel()
	repo, sub := freeRepo(t)
	s := privateTmux(t, repo, isolatedEnv(t))
	for i, tc := range []struct{ dir, want string }{{sub, "lab"}, {repo, "bigrepo"}} {
		sid := standInSID(i + 1)
		transcript(t, s.env, "claude", sid, tc.dir)
		r := sh(t, repo, s.env, "reopen", sid, "--place", "window")
		expect(t, r, 0, "reopen in a window")
		pane := field(paneRe, r.out)
		if pane == "" {
			t.Fatalf("no reopened pane: %s", r.out)
		}
		if got := s.tmux(t, "display-message", "-p", "-t", pane, "#{window_name}"); got != tc.want {
			t.Errorf("window %q, want %q", got, tc.want)
		}
	}
}

// A rename keeps the project of the session's own folder, whoever runs it:
// a caller in no team, or a caller in another team.
func TestNameKeepsSubfolderProject(t *testing.T) {
	t.Parallel()
	repo, sub := freeRepo(t)
	s := privateTmux(t, repo, isolatedEnv(t))
	r := sh(t, sub, s.env, "spawn", "--free", "--tool", "claude", "--dir", sub, "--place", "window", "--name", "demo")
	expect(t, r, 0, "spawn in the subfolder")
	pane := field(paneRe, r.out)
	title := func() string { return s.tmux(t, "display-message", "-p", "-t", pane, "#{pane_title}") }
	if title() != "lab/demo" {
		t.Fatalf("first title %q, want lab/demo", title())
	}
	expect(t, sh(t, repo, s.env, "name", "demo", "kite"), 0, "rename from the repository's top folder")
	if title() != "lab/kite" {
		t.Errorf("after a rename: title %q, want lab/kite", title())
	}
	expect(t, sh(t, fixture(t), s.env, "name", "kite", "billing"), 0, "rename from another team")
	if title() != "lab/billing" {
		t.Errorf("after a rename from another team: title %q, want lab/billing", title())
	}
}
