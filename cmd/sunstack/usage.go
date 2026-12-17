package main

import (
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
)

// Release builds keep the original reporting boundary across upgrades.
var driveSince string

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
	a, err := parse(rest, "since", "json sessions")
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
	release := driveSince
	if release == "" {
		release = version
	}
	if release == "" || release == "dev" {
		r.Notes = append(r.Notes, "Drives were not recorded before this feature. No release version is stamped on this development build.")
	} else {
		r.Notes = append(r.Notes, "Drives were not recorded before v"+strings.TrimPrefix(release, "v")+".")
	}
	if a.has("json") {
		return json.NewEncoder(out).Encode(r)
	}
	fmt.Fprint(out, core.VisibleControls(usageText(r, a.has("sessions"))))
	return nil
}

func usageNumber(n int64) string {
	for _, scale := range []struct {
		factor int64
		unit   string
	}{{1000000000, "B"}, {1000000, "M"}, {1000, "k"}} {
		if n >= scale.factor {
			return fmt.Sprintf("%.2f%s", float64(n)/float64(scale.factor), scale.unit)
		}
	}
	return strconv.FormatInt(n, 10)
}

func usageText(r *core.UsageReport, details bool) string {
	value := func(n *int64) string {
		if n == nil {
			return "-"
		}
		return usageNumber(*n)
	}
	stamp := func(at string) string {
		t, err := time.Parse(time.RFC3339Nano, at)
		if err != nil {
			return "-"
		}
		return t.UTC().Format("Jan 02 15:04")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Usage since %s UTC  (- unknown, * partial)\n", r.Since.Format("2006-01-02 15:04"))
	tw := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
	header := func(label string) {
		fmt.Fprintf(tw, "%s\tSessions\tTurns\tInput\tUncached\tCache read\tCache made\tOutput\tLast UTC\n", label)
	}
	row := func(label string, v *core.UsageTotals) {
		if v.Partial {
			label += " *"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", label, usageNumber(int64(v.Sessions)), value(v.Turns), value(v.Input), value(v.Uncached), value(v.CacheRead), value(v.CacheCreate), value(v.Output), stamp(v.Last))
	}
	header("Overall")
	row("Work", &r.Total)
	row("Auto-review", &r.ReviewerTotal)
	tw.Flush()
	for _, note := range r.Notes {
		fmt.Fprintln(&b, note)
	}
	for _, group := range []struct {
		name string
		data map[string]*core.UsageTotals
	}{
		{"Project", r.Projects}, {"Tool", r.Tools}, {"Launcher", r.Launchers}, {"Model", r.Models}, {"Day", r.Days},
	} {
		if len(group.data) == 0 {
			continue
		}
		keys := make([]string, 0, len(group.data))
		for key := range group.data {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		if group.name == "Project" {
			sort.SliceStable(keys, func(i, j int) bool { return group.data[keys[i]].Last > group.data[keys[j]].Last })
		}
		fmt.Fprintln(&b)
		header(group.name)
		for _, key := range keys {
			label := key
			if group.name == "Project" {
				label = filepath.Base(key)
			}
			row(label, group.data[key])
		}
		tw.Flush()
	}
	if t := r.Tmux; t != nil {
		fmt.Fprintf(&b, "\ntmux now: %d sessions, %d windows, %d panes, %d agent panes\n", t.Sessions, t.Windows, t.Panes, t.Agents)
	}
	fmt.Fprintf(&b, "Sunstack logs: %d sessions started, %d messages sent, drives %s\n", r.Sunstack.Starts, r.Sunstack.Sends, value(r.Sunstack.Drives))
	if details {
		fmt.Fprintln(&b, "\nWork sessions")
		for _, s := range r.Sessions {
			name := s.Name
			if name == "" || filepath.IsAbs(name) || core.IsSessionID(name) {
				name = "(unnamed)"
			}
			fmt.Fprintf(tw, "%s\t%s\t%s/%s\t%s turns\t%s in\t%s out\tcontext %s of %s\t%s UTC\n", name, s.Project, s.Tool, s.Launcher, value(s.Turns), value(s.Input), value(s.Output), value(s.Context), value(s.Window), stamp(s.Last))
		}
		tw.Flush()
	}
	return b.String()
}
