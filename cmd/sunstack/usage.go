package main

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
)

func usageCommand(rest []string, out io.Writer) (err error) {
	if slices.Contains(rest, "--json") {
		defer func() {
			if err != nil {
				reason := "usage"
				if e, ok := err.(*core.Error); ok {
					reason = e.Reason
				}
				_ = json.NewEncoder(out).Encode(map[string]string{"reason": reason})
			}
		}()
	}
	a, err := parse(rest, "since", "json")
	if err != nil {
		return err
	}
	if err = a.atMost(0, "usage"); err != nil {
		return err
	}
	now := time.Now().UTC()
	since := now.AddDate(0, 0, -7)
	if a.has("since") {
		raw := a.flags["since"]
		if strings.HasSuffix(raw, "d") {
			days, e := strconv.Atoi(strings.TrimSuffix(raw, "d"))
			if e != nil || days < 1 || days > 36500 {
				return workError("usage", "--since takes a positive number of days like 7d")
			}
			since = now.AddDate(0, 0, -days)
		} else {
			since, err = time.Parse(time.RFC3339, raw)
			if err != nil {
				since, err = time.Parse("2006-01-02", raw)
			}
			if err != nil || since.After(now) {
				return workError("usage", "--since takes 7d, a UTC date or a past RFC3339 time")
			}
		}
	}
	r, err := core.Usage(since, now)
	if err != nil {
		return err
	}
	if a.has("json") {
		return json.NewEncoder(out).Encode(r)
	}
	value := func(n *int64) string {
		if n == nil {
			return "unknown"
		}
		return strconv.FormatInt(*n, 10)
	}
	var b strings.Builder
	show := func(m core.UsageTotals) string {
		extra := ""
		if m.Partial {
			extra = " (partial)"
		}
		return fmt.Sprintf("%d sessions, %s turns, %s in, %s out, last %s%s", m.Sessions, value(m.Turns), value(m.Input), value(m.Output), stampOrUnknown(m.Last), extra)
	}
	fmt.Fprintf(&b, "Since %s UTC: %s\n", r.Since.Format(time.DateTime), show(r.Total))
	for _, s := range r.Sessions {
		fmt.Fprintf(&b, "%s %s %s/%s [%s] — %s, first %s, context %s of %s\n", s.ID, s.Folder, s.Tool, s.Launcher, strings.Join(s.Models, ", "), show(s.UsageTotals), stampOrUnknown(s.First), value(s.Context), value(s.Window))
	}
	for _, group := range []struct {
		name string
		data map[string]*core.UsageTotals
	}{
		{"project", r.Projects}, {"tool", r.Tools}, {"launcher", r.Launchers}, {"model", r.Models}, {"day", r.Days},
	} {
		keys := make([]string, 0, len(group.data))
		for k := range group.data {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(&b, "%s %s: %s\n", group.name, k, show(*group.data[k]))
		}
	}
	if t := r.Tmux; t != nil {
		fmt.Fprintf(&b, "tmux now: %d sessions, %d windows, %d panes, %d agent panes\n", t.Sessions, t.Windows, t.Panes, t.Agents)
	}
	fmt.Fprintf(&b, "Sunstack logs: %d sessions started, %d messages sent, %d drives\n", r.Sunstack.Starts, r.Sunstack.Sends, r.Sunstack.Drives)
	for _, note := range r.Notes {
		fmt.Fprintln(&b, note)
	}
	fmt.Fprint(out, core.VisibleControls(b.String()))
	return nil
}
func stampOrUnknown(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}
