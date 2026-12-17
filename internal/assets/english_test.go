package assets

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"
)

// Check the working copies of tracked sources, including generated docs.
// Escaped Unicode fixtures can still exercise multibyte input at runtime.
func TestTrackedTextIsEnglish(t *testing.T) {
	root := filepath.Join("..", "..")
	cmd := exec.Command("git", "ls-files", "-z")
	cmd.Dir = root
	files, err := cmd.Output()
	if err != nil || len(files) == 0 {
		t.Fatalf("cannot list tracked files: %v", err)
	}
	cjk := regexp.MustCompile(`[\p{Han}\p{Hiragana}\p{Katakana}\p{Hangul}\p{Bopomofo}\x{3000}-\x{303f}\x{ff0c}\x{ff1a}\x{ff66}-\x{ffdc}]`)
	for _, name := range strings.Split(strings.TrimSuffix(string(files), "\x00"), "\x00") {
		if strings.Contains("/"+name, "/vendor/") || strings.Contains("/"+name, "/third_party/") || strings.Contains("/"+name, "/node_modules/") {
			continue
		}
		path := filepath.Join(root, filepath.FromSlash(name))
		st, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		if !st.Mode().IsRegular() {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
			continue
		}
		if hit := cjk.FindIndex(data); hit != nil {
			t.Errorf("%s:%d: CJK character in tracked text", name, 1+bytes.Count(data[:hit[0]], []byte("\n")))
		}
	}
}
