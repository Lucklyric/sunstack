package core

import (
	"encoding/json"
	"os"
	"testing"
	"time"
)

func TestRanSessionLinks(t *testing.T) {
	t.Setenv("SUNSTACK_HOME", t.TempDir())
	const target = "00000000-0000-4000-8000-000000000051"
	pm := &SessionLink{SessionID: "00000000-0000-4000-8000-000000000052", Name: "pm", At: "2026-01-01T00:00:00Z"}
	peer := &SessionLink{SessionID: "00000000-0000-4000-8000-000000000053", Name: "peer", At: "2026-01-01T00:01:00Z"}
	b, err := json.Marshal(pm)
	if err != nil {
		t.Fatal(err)
	}
	mark := "101 " + string(b)
	if StarterMark(mark, "lab 102") != nil || StarterMark(mark, "") != nil {
		t.Fatal("new CLI inherited the previous starter")
	}
	RecordRan(target, Ran{StartedBy: StarterMark(mark, "lab 101"), Name: "child", Pane: "%9"})
	RecordRan(target, Ran{LastDrivenBy: peer, LastMessagedBy: peer})
	// A later hook refresh or a delayed update must not rewrite the starter
	// or replace newer work with an earlier interaction.
	RecordRan(target, Ran{Name: "renamed", Pane: "%8"})
	RecordRan(target, Ran{StartedBy: peer, LastDrivenBy: pm, LastMessagedBy: pm})
	got := readRan(target)
	if got.Name != "renamed" || got.Pane != "%8" || got.StartedBy == nil || *got.StartedBy != *pm ||
		got.LastDrivenBy == nil || *got.LastDrivenBy != *peer || got.LastMessagedBy == nil || *got.LastMessagedBy != *peer {
		t.Fatalf("partial update lost metadata: %+v", got)
	}
	for _, days := range []int{6, 8} {
		at := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
		if err := os.Chtimes(ranPath(target), at, at); err != nil {
			t.Fatal(err)
		}
		pruneRan()
		if _, err := os.Stat(ranPath(target)); (days == 6 && err != nil) || (days == 8 && !os.IsNotExist(err)) {
			t.Fatalf("age %d days: %v", days, err)
		}
	}
}
