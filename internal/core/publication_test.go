package core

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRecoveryPublication(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "record")
	if err := os.WriteFile(path, []byte("before"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := publishFile(path, []byte("after"), 0600, true); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(path)
	if err != nil || st.Mode().Perm() != 0600 {
		t.Fatalf("private record: %v %v", st, err)
	}
	if err := publishFile(dir, []byte("bad"), 0600, true); err == nil {
		t.Fatal("replaced a directory")
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "after" {
		t.Fatalf("record: %q %v", b, err)
	}
}
