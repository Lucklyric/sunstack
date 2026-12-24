package hub

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/Lucklyric/sunstack/internal/core"
)

// Asking whether a connector runs never keeps one from starting, however
// often it is asked. The answer is yes while one runs, and no when none does
// or the last one was killed.
func TestAskingStopsNoConnector(t *testing.T) {
	t.Setenv("SUNSTACK_HOME", t.TempDir())
	if ConnectorRunning() {
		t.Fatal("one runs in a new home")
	}
	stop := make(chan struct{})
	var asking sync.WaitGroup
	for range 4 {
		asking.Add(1)
		go func() {
			defer asking.Done()
			for {
				select {
				case <-stop:
					return
				default:
					ConnectorRunning()
				}
			}
		}()
	}
	refused := 0
	for range 300 {
		unlock, err := core.LockDirOnce(connectLock()) // as Connect starts
		if err != nil {
			refused++
			continue
		}
		if !ConnectorRunning() {
			t.Error("one runs, and the answer is no")
		}
		unlock()
	}
	close(stop)
	asking.Wait()
	if refused > 0 {
		t.Errorf("%d of 300 starts were refused because someone asked", refused)
	}
	if ConnectorRunning() {
		t.Error("it ended, and the answer is yes")
	}
	if err := os.MkdirAll(connectLock(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(connectLock(), "owner"), []byte("2026-12-01T10:00:00Z pid 99999999\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if ConnectorRunning() {
		t.Error("the last one was killed, and the answer is yes")
	}
}
