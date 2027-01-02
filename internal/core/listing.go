package core

import (
	"os"
	"slices"
	"sync"
	"time"
)

// The CLIs keep their records in thousands of folders that hardly change,
// and a connector looks at all of them every few seconds. Reading a folder
// again costs much more than asking when it last changed.

type listing struct {
	dir     os.FileInfo
	read    time.Time
	names   []string
	folders map[string]bool // the names that are folders
}

var (
	listingsMu sync.Mutex
	listings   = map[string]listing{}
)

// listingSettles is how long after a folder's last change its list is read
// each time: another change within one tick of the file system's clock would
// leave the same time on it.
const listingSettles = 2 * time.Second

// dirNames is the sorted names in a folder, nil when it is none. The folder
// is read again only when its time says that a name was added, removed or
// changed. The caller does not change the list.
func dirNames(dir string) []string { return dirListing(dir).names }

func dirListing(dir string) (l listing) {
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		return listing{}
	}
	listingsMu.Lock()
	kept, ok := listings[dir]
	listingsMu.Unlock()
	if ok && os.SameFile(kept.dir, st) && kept.dir.ModTime().Equal(st.ModTime()) && kept.read.Sub(st.ModTime()) > listingSettles {
		return kept
	}
	l = listing{dir: st, read: time.Now()}
	f, err := os.Open(dir)
	if err != nil {
		return listing{}
	}
	defer f.Close()
	entries, err := f.ReadDir(-1)
	for _, e := range entries {
		l.names = append(l.names, e.Name())
		if e.IsDir() {
			if l.folders == nil {
				l.folders = map[string]bool{}
			}
			l.folders[e.Name()] = true
		}
	}
	if err != nil {
		return l // a part of it: not kept
	}
	slices.Sort(l.names)
	listingsMu.Lock()
	listings[dir] = l
	listingsMu.Unlock()
	return l
}
