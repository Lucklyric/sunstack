package core

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Code outside the modules (cli_*.go here and in internal/setup) names no
// CLI: neither as a value nor by calling a part of one module. Help texts and
// messages may, and so may the saved settings and fields listed here.
func TestOnlyModulesNameACLI(t *testing.T) {
	value := regexp.MustCompile(`(?i)^(claude|codex|agy|claude code|antigravity cli)$|^(CLAUDE|CODEX|ANTIGRAVITY)[A-Z_]*=?$|^\.(claude|codex)\b|^(claude|codex|agy) (agents|attach|resume|exec|--?[a-z]+)\b|^[/$]sunstack:$`)
	name := regexp.MustCompile(`^(claude|codex|agy)([A-Z]|$)|(Claude|Codex|Agy)([A-Z]|$)`)
	saved := map[string]bool{
		"CodexHooks": true, "ClaudeFolders": true, "ClaudePicks": true, "CodexPicks": true, // sunstack prompts
		"CodexBlind": true, "CodexOpen": true, "CodexLoose": true, "Codex": true, // the look and the facts of records on disk
	}
	files := 0
	for _, dir := range []string{"../../cmd", "../../internal"} {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			base := filepath.Base(path)
			if err != nil || d.IsDir() || !strings.HasSuffix(base, ".go") || strings.HasSuffix(base, "_test.go") || strings.Contains(path, "testdata") {
				return err
			}
			if in := filepath.Base(filepath.Dir(path)); strings.HasPrefix(base, "cli_") && (in == "core" || in == "setup") {
				return nil
			}
			files++
			registry := base == "cli.go"
			set := token.NewFileSet()
			f, err := parser.ParseFile(set, path, nil, 0)
			if err != nil {
				return err
			}
			ast.Inspect(f, func(n ast.Node) bool {
				found := ""
				switch n := n.(type) {
				case *ast.BasicLit:
					if s, err := strconv.Unquote(n.Value); n.Kind == token.STRING && err == nil && value.MatchString(strings.TrimSpace(s)) {
						found = fmt.Sprintf("%q", s)
					}
				case *ast.Ident:
					// The registry itself lists the modules.
					if name.MatchString(n.Name) && !saved[n.Name] && !registry {
						found = n.Name
					}
				}
				if found != "" {
					t.Errorf("%s: %s belongs in a module (see internal/core/cli.go)", set.Position(n.Pos()), found)
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if files < 50 {
		t.Fatalf("only %d files were read", files)
	}
}

// A failed scan of a CLI that Sunstack only reads keeps no session of another
// one from being started or claimed.
func TestReadOnlyCLIBlocksNothing(t *testing.T) {
	if ambiguousOnly([]string{agyCLI.label + notListed + ": no ps"}, nil) {
		t.Error("a failed scan of agy was overlooked")
	}
	agyCLI.readOnly = true
	defer func() { agyCLI.readOnly = false }()
	failed := agyCLI.label + notListed + ": no ps"
	if !ambiguousOnly([]string{failed}, nil) {
		t.Error("a failed scan of agy blocks the others")
	}
	if ambiguousOnly([]string{failed, claudeCLI.label + notListed + ": no list"}, nil) {
		t.Error("a failed scan of Claude Code was overlooked")
	}
}
