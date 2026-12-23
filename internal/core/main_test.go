package core

import (
	"os"
	"testing"
)

// No test sees the agy sessions of the host it runs on.
func TestMain(m *testing.M) {
	os.Setenv("SUNSTACK_AGY_SCAN", "off")
	os.Exit(m.Run())
}
