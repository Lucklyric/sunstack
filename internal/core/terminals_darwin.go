package core

import (
	"fmt"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// terminals are the names in /dev by their numbers, as ps prints them.
func terminals() map[string]string {
	of := map[string]string{}
	names, _ := os.ReadDir("/dev")
	for _, n := range names {
		if n.Type()&os.ModeCharDevice == 0 {
			continue
		}
		if st, err := n.Info(); err == nil {
			if s, ok := st.Sys().(*syscall.Stat_t); ok {
				dev := uint64(uint32(s.Rdev))
				of[fmt.Sprintf("%d/%d", unix.Major(dev), unix.Minor(dev))] = n.Name()
			}
		}
	}
	return of
}
