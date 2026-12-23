package core

import (
	"bufio"
	"bytes"
	"io"
	"os"
)

// SessionTitle reads the title the user sees for a session (§38), from the
// last record its CLI keeps of one. known is false when the file is missing,
// so the title cannot be told; "" with known true means never named.
func SessionTitle(tool, sid string) (title string, known bool) {
	if !IsSessionID(sid) {
		return "", false
	}
	t := cliOf(tool).title
	if t == nil {
		return "", false
	}
	path, mark := t.where(sid)
	if path == "" {
		return "", false
	}
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer f.Close()
	// A title record is a short line; any line longer than the buffer is
	// skipped a piece at a time, so memory stays bounded however large a
	// transcript line is. Only lines holding the record's key unescaped are
	// parsed (inside a quoted tool result its quotes are escaped), and only
	// a top-level record counts.
	r := bufio.NewReaderSize(f, 1<<20)
	found, long := false, false
	for {
		line, err := r.ReadSlice('\n')
		if err == bufio.ErrBufferFull {
			long = true
			continue
		}
		if !long && bytes.Contains(line, mark) {
			if got, ok := t.read(line, sid); ok {
				title, found = got, true
			}
		}
		long = false
		if err == io.EOF {
			return title, found || t.noneIsUntitled
		}
		if err != nil {
			return "", false
		}
	}
}
