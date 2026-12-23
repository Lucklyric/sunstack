package hub

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
)

// The operation logs of two hosts compared (sunstack review --host).

// ReviewSource says where one other host's part comes from.
type ReviewSource struct {
	Host   string `json:"host"`
	Source string `json:"source"` // answer, or none with the reason
	Reason string `json:"reason,omitempty"`
	// NotComparable counts the operations between this host and that one
	// that one log lacks and that prove nothing, by why: not_finished (no
	// result yet, or it did not go through), old_version (the asking host
	// wrote no log) or log_starts_later.
	NotComparable map[string]int `json:"not_comparable,omitempty"`
	Matched       int            `json:"matched"` // on both sides
}

// reviewFor is this host's part for the host called from: its findings, and
// the lines of the operations between the two, as many as one frame holds.
func reviewFor(from string, since time.Time) *core.Review {
	r := core.ReviewHere(since)
	size := 0
	kept := []core.OpLine{}
	for i := len(r.Ops.Lines) - 1; i >= 0; i-- {
		l := r.Ops.Lines[i]
		if !strings.EqualFold(l.FromHost, from) && !strings.EqualFold(l.Host, from) {
			continue
		}
		b, _ := json.Marshal(l)
		if size += len(b); size > remoteBytes {
			r.Ops.Starts = l.At // whole from after this line on
			break
		}
		kept = append([]core.OpLine{l}, kept...)
	}
	r.Ops.Lines = kept
	return r
}

// ReviewHost asks another host for its part and compares the operations
// between it and this host. mine gets the findings of this host's log.
func ReviewHost(hostName string, mine *core.Review, since time.Time) (*core.Review, ReviewSource) {
	src := ReviewSource{Host: hostName, Source: "none"}
	var other core.Review
	if err := askHost(hostName, "review", sessionAsk{Since: since}, &other); err != nil {
		src.Reason = AskReason(err)
		return nil, src
	}
	src.Source, src.NotComparable = "answer", map[string]int{}
	other.Host = hostName
	compare(mine, &other, &src)
	compare(&other, mine, &src)
	return &other, src
}

// compare looks for the operations between two hosts that a has and b lacks.
func compare(a, b *core.Review, src *ReviewSource) {
	has := map[string]bool{}
	for _, l := range b.Ops.Lines {
		has[l.OpID] = true
	}
	done := map[string]bool{}
	for _, l := range a.Ops.Lines {
		if l.Event == "end" && l.Result == "ok" {
			done[l.OpID] = true
		}
	}
	starts, _ := parseStamp(b.Ops.Starts)
	for _, l := range a.Ops.Lines {
		between := l.Side == "asked" && strings.EqualFold(l.Host, b.Host) || l.Side == "ran" && strings.EqualFold(l.FromHost, b.Host)
		if l.Event != "begin" || !between || l.Path == "ssh" { // the other host knows of no SSH terminal
			continue
		}
		at, _ := parseStamp(l.At)
		switch {
		case has[l.OpID]:
			if l.Side == "asked" {
				src.Matched++
			}
		case !done[l.OpID]:
			src.NotComparable["not_finished"]++
		case l.By == "not_told":
			src.NotComparable["old_version"]++ // that host does not write the log
		case b.Ops.Reason != "" || b.Ops.Bad > 0 || starts.IsZero() || at.Before(starts.Add(skew)):
			src.NotComparable["log_starts_later"]++ // or it has a part that cannot be read
		default:
			a.OneSided(l, b.Host)
		}
	}
}
