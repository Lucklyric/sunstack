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
	"github.com/Lucklyric/sunstack/internal/hub"
)

// reviewCommand is sunstack review: what in the grant log and the operation
// log does not fit. Read only, and exit 0 with findings too: they are facts.
func reviewCommand(rest []string, stdout io.Writer) error {
	a, err := parse(rest, "days host", "json")
	if err == nil {
		err = a.atMost(0, "review")
	}
	if err != nil {
		return err
	}
	days := 7
	if a.has("days") {
		if days, err = strconv.Atoi(a.flags["days"]); err != nil || days < 1 || days > 36500 {
			return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "--days takes a positive number of days"}
		}
	}
	since := time.Now().UTC().AddDate(0, 0, -days)
	var others []string
	switch h := a.flags["host"]; {
	case h == "all":
		others = hub.OtherHosts()
	case a.has("host") && h != core.LocalHostName():
		if err := knownHost(h); err != nil {
			return err
		}
		others = []string{h}
	}
	mine := core.ReviewHere(since)
	parts, sources := []*core.Review{mine}, []hub.ReviewSource{}
	for _, name := range others {
		r, src := hub.ReviewHost(name, mine, since)
		sources = append(sources, src)
		if r != nil {
			parts = append(parts, r)
		}
	}
	findings := []core.Finding{}
	for _, r := range parts {
		findings = append(findings, r.Findings...)
	}
	sort.SliceStable(findings, func(i, j int) bool { return findings[i].At < findings[j].At })
	limits := reviewLimits(parts, sources, since, len(others) > 0)
	if a.has("json") {
		type part struct {
			Host        string `json:"host"`
			Operations  int    `json:"operations"`
			LogStarts   string `json:"log_starts,omitempty"`
			GrantStarts string `json:"grant_log_starts,omitempty"`
		}
		ps := []part{}
		for _, r := range parts {
			ps = append(ps, part{r.Host, operations(r), r.Ops.Starts, r.GrantStarts})
		}
		return json.NewEncoder(stdout).Encode(map[string]any{"schema": 1, "since": since.Format(time.RFC3339), "hosts": ps, "compared": sources, "findings": findings, "limits": limits})
	}
	n := 0
	for _, f := range findings {
		if !f.Info {
			n++
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "sunstack: %d finding(s) in the last %d day(s), %d operation(s) between hosts\n", n, days, operations(mine))
	for _, f := range findings {
		line := fmt.Sprintf("  %s  %s", f.At, f.Rule)
		if f.Info {
			line += " (information)"
		}
		line += "  by " + f.By
		if f.Op != "" {
			line += "  " + f.Op + " " + f.Target
		}
		line += "  " + f.Message + " (log of " + f.Host + ")"
		fmt.Fprintln(&b, line)
	}
	for _, l := range limits {
		fmt.Fprintln(&b, "not checked: "+l)
	}
	_, err = io.WriteString(stdout, core.VisibleControls(b.String()))
	return err
}

func operations(r *core.Review) (n int) {
	for _, l := range r.Ops.Lines {
		if l.Event == "begin" {
			n++
		}
	}
	return n
}

// reviewLimits says what could not be checked, so that no finding does not
// read as nothing happened.
func reviewLimits(parts []*core.Review, sources []hub.ReviewSource, since time.Time, compared bool) []string {
	out := []string{}
	for _, r := range parts {
		switch at, err := time.Parse(time.RFC3339, r.Ops.Starts); {
		case r.Ops.Reason != "":
			out = append(out, "the operation log of "+r.Host+" cannot be read")
		case err != nil:
			out = append(out, r.Host+" has no operation log yet")
		case at.After(since):
			out = append(out, "the operation log of "+r.Host+" starts later, at "+r.Ops.Starts)
		}
		if r.Ops.Bad > 0 {
			out = append(out, fmt.Sprintf("%d line(s) of the operation log of %s cannot be read", r.Ops.Bad, r.Host))
		}
		if r.GrantReason != "" {
			out = append(out, "the grant log of "+r.Host+" cannot be read, so its grants were not checked")
		}
		if r.Unchecked > 0 {
			out = append(out, fmt.Sprintf("log_starts_later: %d operation(s) of %s are older than its grant log", r.Unchecked, r.Host))
		}
	}
	if !compared {
		out = append(out, "one_sided: this host's log was not compared with another's (--host all)")
	}
	for _, s := range sources {
		if s.Source == "none" {
			out = append(out, "one_sided: "+s.Host+" gave no log ("+s.Reason+")")
		}
		var why []string
		for k := range s.NotComparable {
			why = append(why, k)
		}
		slices.Sort(why)
		for _, k := range why {
			out = append(out, fmt.Sprintf("one_sided: not_comparable, %d operation(s) with %s: %s", s.NotComparable[k], s.Host, k))
		}
	}
	return out
}
