package setup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func tarGz(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		tw.Write([]byte(body))
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

// An archive with the dashboard installs both binaries; an older one
// without it still updates sunstack and leaves the dashboard as it was.
func TestInstallArchiveCarriesTheDashboard(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("release archives for Windows are zips without a dashboard")
	}
	dir := t.TempDir()
	exe := filepath.Join(dir, "sunstack")
	dash := filepath.Join(dir, "sunstack-dashboard")
	os.WriteFile(exe, []byte("old sunstack"), 0o755)
	read := func(p string) string { b, _ := os.ReadFile(p); return string(b) }

	if err := installArchive(tarGz(t, map[string]string{"LICENSE": "x", "sunstack": "new sunstack", "sunstack-dashboard": "new dashboard"}), exe); err != nil {
		t.Fatal(err)
	}
	if read(exe) != "new sunstack" || read(dash) != "new dashboard" {
		t.Fatalf("after a new archive: %q, %q", read(exe), read(dash))
	}
	if st, err := os.Stat(dash); err != nil || st.Mode().Perm() != 0o755 {
		t.Errorf("the dashboard is not executable: %v %v", st.Mode(), err)
	}

	if err := installArchive(tarGz(t, map[string]string{"sunstack": "older sunstack"}), exe); err != nil {
		t.Fatalf("an archive without the dashboard: %v", err)
	}
	if read(exe) != "older sunstack" || read(dash) != "new dashboard" {
		t.Errorf("after an archive without the dashboard: %q, %q", read(exe), read(dash))
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".sunstack-new-*")); len(left) > 0 {
		t.Errorf("staging files left: %v", left)
	}
}
