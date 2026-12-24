package main

// v0.9: hosts connected through an org hub (design §18).

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
	"github.com/Lucklyric/sunstack/internal/hub"
	"github.com/Lucklyric/sunstack/internal/setup"
	"github.com/Lucklyric/sunstack/internal/web"
)

const hubUsage = `sunstack hub init <org name>                    make this host the hub of a new org (user only)
sunstack hub invite [--read-only]               a one-time join code for another host (user only, on the hub)
sunstack hub revoke <name>                      remove a host and end its connection (user only, on the hub)
sunstack hub manage <name> --ssh <alias>        add a managed host the hub pulls over SSH (user only, on the hub)
sunstack hub held [--release <id>|--drop <id>]  mail held from managed hosts (user only, on the hub)
sunstack hub hosts [--json]                     the roster, on the hub
sunstack hub connect [--install|--uninstall]    keep one connection to the hub open; on the hub, also listen`

func hubCommand(rest []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if len(rest) == 0 {
		return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "sunstack hub init|invite|revoke|manage|held|hosts|connect\n" + hubUsage}
	}
	sub, rest := rest[0], rest[1:]
	switch sub {
	case "init", "invite", "revoke", "manage", "held":
		if err := core.UserOnly("sunstack hub " + sub); err != nil {
			return err
		}
	}
	switch sub {
	case "init":
		a, err := parse(rest, "", "")
		if err == nil {
			err = a.atMost(1, "hub init")
		}
		if err != nil {
			return err
		}
		if len(a.pos) < 1 {
			return missing("org name")
		}
		c, err := hub.Init(a.pos[0])
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "sunstack: this host is the hub of org %s (id %s)\nnext: sunstack hub connect --install, then sunstack hub invite for each other host\n", c.OrgName, c.OrgID)
		return nil

	case "invite":
		a, err := parse(rest, "", "read-only")
		if err == nil {
			err = a.atMost(0, "hub invite")
		}
		if err != nil {
			return err
		}
		code, err := hub.Invite(a.has("read-only"))
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "join code: %s  (valid 10 minutes, once)\non the other host: sunstack org join <this host's Tailscale name> --code %s\n", code, code)
		return nil

	case "revoke":
		a, err := parse(rest, "", "")
		if err == nil {
			err = a.atMost(1, "hub revoke")
		}
		if err != nil {
			return err
		}
		if len(a.pos) < 1 {
			return missing("host name")
		}
		gone, err := hub.Revoke(a.pos[0])
		if err != nil {
			return err
		}
		if gone.Managed {
			fmt.Fprintf(stdout, "sunstack: %s revoked; the hub no longer pulls it. On %s, sunstack org leave removes the hub's key line (the one ending in sunstack-managed:%s) from ~/.ssh/authorized_keys\n", gone.Name, gone.Name, hub.OrgID())
			return nil
		}
		fmt.Fprintf(stdout, "sunstack: %s revoked; its token, snapshot and mail are gone\n", a.pos[0])
		return nil

	case "manage":
		a, err := parse(rest, "ssh", "")
		if err == nil {
			err = a.atMost(1, "hub manage")
		}
		if err != nil {
			return err
		}
		if len(a.pos) < 1 || a.flags["ssh"] == "" {
			return missing("the host's name and --ssh <alias>")
		}
		r, err := hub.Manage(a.pos[0], a.flags["ssh"])
		if err != nil {
			return err
		}
		if r.Setup != "" {
			why := r.Why
			if why == "" {
				why = "no answer"
			}
			fmt.Fprintf(stdout, "sunstack: %s is not set up yet (%s).\nOn %s, run:\n  %s\nThen run sunstack hub manage %s --ssh %s here again.\nThe pull checks %s's host key, so confirm it once first: ssh %s true\n",
				r.Name, why, r.Name, r.Setup, r.Name, r.Alias, r.Alias, r.Alias)
			return nil
		}
		fmt.Fprintf(stdout, "sunstack: %s is managed (host %s, sunstack %s); the hub pulls it over SSH every 30 seconds\n", r.Name, r.Hello.HostID, r.Hello.Version)
		return nil

	case "held":
		a, err := parse(rest, "release drop", "")
		if err == nil {
			err = a.atMost(0, "hub held")
		}
		if err != nil {
			return err
		}
		switch {
		case a.has("release") && a.has("drop"):
			return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "--release or --drop, not both"}
		case a.has("release"), a.has("drop"):
			id := a.flags["release"] + a.flags["drop"]
			if err := hub.SettleHeld(id, a.has("release")); err != nil {
				return err
			}
			what := "dropped"
			if a.has("release") {
				what = "released to its host"
			}
			fmt.Fprintf(stdout, "sunstack: %s %s\n", id, what)
			return nil
		}
		list, err := hub.Held()
		if err != nil {
			return err
		}
		if len(list) == 0 {
			fmt.Fprintln(stdout, "sunstack: nothing held")
			return nil
		}
		fmt.Fprintln(stdout, "Held mail from managed hosts (sealed; release delivers it, drop deletes it)")
		for _, h := range list {
			fmt.Fprintf(stdout, "  %s  %s -> %s  %d bytes  %s\n", h.ID, h.From, h.To, h.Size, h.At)
		}
		return nil

	case "hosts":
		a, err := parse(rest, "", "json")
		if err == nil {
			err = a.atMost(0, "hub hosts")
		}
		if err != nil {
			return err
		}
		r, err := hub.Hosts()
		if err != nil {
			return err
		}
		if a.has("json") {
			b, _ := json.MarshalIndent(r, "", "  ")
			fmt.Fprintln(stdout, string(b))
			return nil
		}
		fmt.Fprintf(stdout, "Org %s\n", r.OrgName)
		for _, h := range r.Hosts {
			role := ""
			if h.Hub {
				role = " (hub)"
			}
			if h.Managed {
				role = " (managed)"
			}
			send := "read only"
			if h.CanSend {
				send = "can send"
			}
			if h.Managed {
				send = "replies only"
			}
			send += ", key " + h.Keys.Fingerprint()
			contact := h.Contact
			if contact == "" {
				contact = "never"
			}
			ver := h.Version
			if ver == "" {
				ver = "version unknown"
			}
			if h.Machine != "" && !strings.EqualFold(h.Machine, h.Name) {
				role += " (machine " + h.Machine + ")"
			}
			fmt.Fprintf(stdout, "  %s%s  %s, %s, last contact %s, %d waiting\n", h.Name, role, send, ver, contact, h.Waiting)
		}
		return nil

	case "connect":
		a, err := parse(rest, "", "install uninstall")
		if err == nil {
			err = a.atMost(0, "hub connect")
		}
		if err != nil {
			return err
		}
		switch {
		case a.has("install"):
			return hub.Install(stdout)
		case a.has("uninstall"):
			return hub.Uninstall(stdout)
		}
		go sweepHookReviews(stderr)
		go hub.WatchAlerts(stderr)
		go hub.FollowTmux()
		go web.Run(stderr)
		go web.KeepRows(stderr)
		core.StartOpLog()
		core.ReleaseAllSizes() // before a viewer can come back
		err = hub.Connect(stderr)
		if errors.Is(err, hub.ErrRevoked) {
			// The service manager would start it again every 10 seconds, to
			// be refused each time. As after org leave, the service goes.
			hub.RetireService()
		}
		return err

	}
	return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "unknown hub command " + sub + "\n" + hubUsage}
}

// orgMembership is org join, leave, keys and trust.
func orgMembership(rest []string, stdin io.Reader, stdout io.Writer) error {
	switch rest[0] {
	case "join", "leave", "trust", "managed":
		if err := core.UserOnly("sunstack org " + rest[0]); err != nil {
			return err
		}
	}
	switch rest[0] {
	case "managed-serve":
		// The forced command of the hub's key (§25.4): no arguments are read.
		return hub.ManagedServe(stdin, stdout)
	case "managed":
		a, err := parse(rest[1:], "org org-name hub hub-key", "")
		if err == nil {
			err = a.atMost(0, "org managed")
		}
		if err != nil {
			return err
		}
		if err := hub.ManagedSetup(a.flags["org"], a.flags["org-name"], a.flags["hub"], a.flags["hub-key"]); err != nil {
			return err
		}
		fmt.Fprintln(stdout, "sunstack: this host is managed; the hub pulls it over SSH with its own key, limited to sunstack org managed-serve. Next: sunstack hub manage on the hub again")
		return nil
	case "leave":
		a, err := parse(rest[1:], "", "")
		if err == nil {
			err = a.atMost(0, "org leave")
		}
		if err != nil {
			return err
		}
		if err := hub.Leave(); err != nil {
			return err
		}
		fmt.Fprintln(stdout, "sunstack: this host left its org; on the hub, sunstack hub revoke <name> removes it there")
		return nil
	case "keys":
		a, err := parse(rest[1:], "", "")
		if err == nil {
			err = a.atMost(0, "org keys")
		}
		if err != nil {
			return err
		}
		t, err := hub.KeysText()
		if err != nil {
			return err
		}
		fmt.Fprint(stdout, t)
		return nil
	case "update":
		a, err := parse(rest[1:], "", "all yes")
		if err == nil {
			err = a.atMost(1, "org update")
		}
		if err != nil {
			return err
		}
		if err := hub.CanAsk("", "update"); err != nil {
			return err
		}
		if err := hub.RefuseManaged("updates no other host"); err != nil {
			return err
		}
		setup.RefreshLatest()
		target := setup.CachedLatest()
		if target == "" || setup.Older(target, version) {
			target = version
		}
		var names []string
		switch {
		case a.has("all") && len(a.pos) == 0:
			v := hub.LoadView(time.Now())
			if v == nil {
				return &core.Error{Code: core.ExitFail, Reason: "no_org", Msg: "this host is in no org"}
			}
			for _, h := range v.Hosts {
				switch {
				case h.You || (h.Version != "" && !setup.Older(h.Version, target)):
				case h.State == "not synced yet" || h.State == "offline":
					fmt.Fprintf(stdout, "sunstack: skipping %s (%s)\n", h.Name, h.State)
				default:
					names = append(names, h.Name)
				}
			}
			if len(names) == 0 {
				fmt.Fprintf(stdout, "sunstack: every host runs %s or newer\n", target)
				return nil
			}
		case len(a.pos) == 1 && !a.has("all"):
			names = a.pos
		default:
			return missing("a host name, or --all")
		}
		if !a.has("yes") {
			what := "update sunstack to " + target + " on " + strings.Join(names, ", ") + " and restart its connector"
			if !setup.IsTerminal(os.Stdin) {
				return &core.Error{Code: core.ExitUsage, Reason: "confirm", Msg: "this will " + what + "; rerun with --yes once the user has confirmed"}
			}
			if !setup.Confirm(stdin, stdout, "This will "+what+". Continue?", false) {
				fmt.Fprintln(stdout, "sunstack: nothing updated")
				return nil
			}
		}
		failed := 0
		for _, n := range names {
			r, err := hub.Update(n, target)
			if err != nil {
				failed++
				fmt.Fprintf(stdout, "sunstack: %s: %v\n", n, err)
				continue
			}
			fmt.Fprintf(stdout, "sunstack: %s updated %s -> %s; its connector restarts\n", n, r.From, r.To)
		}
		if failed > 0 {
			return &core.Error{Code: core.ExitFail, Reason: "update_failed", Msg: fmt.Sprintf("%d host(s) not updated", failed)}
		}
		return nil
	case "allow", "deny":
		a, err := parse(rest[1:], "teams max", "agents")
		if err != nil {
			return err
		}
		if err := core.UserOnly("sunstack org " + rest[0]); err != nil {
			return err
		}
		if !a.has("agents") && (a.has("teams") || a.has("max")) {
			return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "--teams and --max require --agents"}
		}
		if a.has("agents") {
			if err := a.atMost(2, "org "+rest[0]+" --agents"); err != nil {
				return err
			}
			if len(a.pos) < 2 {
				return missing("host name, then spawn or peek --agents")
			}
			name, kind := a.pos[0], a.pos[1]
			if rest[0] == "deny" {
				if a.has("teams") || a.has("max") {
					return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "org deny --agents takes no --teams or --max"}
				}
				if err := hub.DenyAgents(name, kind); err != nil {
					return err
				}
				fmt.Fprintf(stdout, "sunstack: agents of %s may no longer %s here\n", name, kind)
				return nil
			}
			max := 2
			if a.has("max") {
				if kind != "spawn" {
					return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "--max is only for spawn --agents"}
				}
				max, err = strconv.Atoi(a.flags["max"])
				if err != nil || max < 1 || max > 10 {
					return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "--max must be 1 to 10"}
				}
			}
			var teams []string
			if a.has("teams") {
				teams = strings.Split(a.flags["teams"], ",")
			}
			g, err := hub.AllowAgents(name, kind, teams, max)
			if err != nil {
				return err
			}
			fmt.Fprintf(stdout, "sunstack: recorded an agent grant for %s (key %s): %s here, teams %s, max %d. Agent requests are not built yet, so it has no effect for now; that host's user requests work through sunstack org allow without --agents. Check the key on %s with sunstack org keys. Once agent requests exist, it allows:\n%s",
				g.Name, g.Fingerprint, strings.Join(g.Kinds, ", "), strings.Join(g.Teams, ", "), g.Max, g.Name, hub.GrantWarning(g.Kinds))
			return nil
		}
		if rest[0] == "allow" && len(a.pos) == 0 {
			fmt.Fprint(stdout, hub.GrantsText())
			return nil
		}
		if len(a.pos) < 2 {
			return missing("host name, then peek, spawn or update")
		}
		if rest[0] == "deny" {
			if err := hub.Deny(a.pos[0], a.pos[1:]); err != nil {
				return err
			}
			fmt.Fprintf(stdout, "sunstack: %s may no longer %s here\n", a.pos[0], strings.Join(a.pos[1:], " or "))
			return nil
		}
		g, err := hub.Allow(a.pos[0], a.pos[1:])
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "sunstack: %s (key %s) may now %s here. Check the key on %s with sunstack org keys. This allows:\n%s",
			g.Name, g.Fingerprint, strings.Join(g.Kinds, ", "), g.Name, hub.GrantWarning(g.Kinds))
		return nil
	case "trust":
		a, err := parse(rest[1:], "", "control no-control")
		if err == nil {
			err = a.atMost(1, "org trust")
		}
		if err != nil {
			return err
		}
		if len(a.pos) < 1 {
			return missing("host name")
		}
		name := a.pos[0]
		if a.has("control") && a.has("no-control") {
			return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "--control and --no-control do not go together"}
		}
		if a.has("no-control") {
			if _, err := hub.SetControl(name, false); err != nil {
				return err
			}
			fmt.Fprintf(stdout, "sunstack: %s may no longer open a terminal here; one that is open ends now\n", name)
			return nil
		}
		fp, err := hub.Trust(name)
		if a.has("control") {
			var e *core.Error
			if err != nil && !(errors.As(err, &e) && e.Reason == "unchanged") {
				return err
			}
			if fp, err = hub.SetControl(name, true); err != nil {
				return err
			}
			fmt.Fprintf(stdout, "sunstack: %s (key %s) is trusted and may now open a terminal here. Check the key on %s with sunstack org keys. This allows:\n%s"+
				"sunstack org trust %s --no-control takes it back\n", name, fp, name, hub.ControlWarning, name)
			return nil
		}
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "sunstack: %s's key is trusted (%s): it may spawn and update here, unless sunstack org allow lists it apart\n", a.pos[0], fp)
		return nil
	}
	a, err := parse(rest[1:], "code", "")
	if err == nil {
		err = a.atMost(1, "org join")
	}
	if err != nil {
		return err
	}
	if len(a.pos) < 1 || a.flags["code"] == "" {
		return missing("the hub's Tailscale name and --code (sunstack hub invite on the hub)")
	}
	c, err := hub.Join(a.pos[0], a.flags["code"])
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "sunstack: joined org %s through %s\nnext: sunstack hub connect --install\n", c.OrgName, c.HubURL)
	return nil
}

// sendRemote queues a message for another host and, when no connector runs,
// hands it to the hub at once (§18.8).
func sendRemote(p *core.Project, o core.SendOptions, basis string, asJSON bool, stdout io.Writer) error {
	from := "user"
	if o.From != "" {
		if p == nil {
			return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "--from needs a team folder"}
		}
		if err := p.VerifySender(o.From, o.Token); err != nil {
			return err
		}
		from = p.TeamLabel(o.From)
	}
	if o.Follows != "" {
		return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "--follows is for tasks within this host's teams"}
	}
	if o.Op != "" {
		return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: "--op is for messages within this host"}
	}
	s, err := hub.Queue(o.To, from, o.Type, o.Body, o.ReplyTo, o.FromSession, core.NewOpInfo(basis))
	if err != nil {
		return err
	}
	// Another host says how it reached the session only in its own inbox:
	// here the message is queued or at the hub, and sunstack tasks follows it.
	delivery := "queued"
	where := "queued; the connector takes it to the hub"
	if hub.IsManagedHost() {
		where = "queued; the hub collects it at its next pull"
	} else if !hub.ConnectorRunning() {
		if err := hub.FlushOnce(); err != nil {
			where = "queued; " + err.Error() + "; it goes at the next sunstack hub connect or send"
		} else {
			where, delivery = "at the hub", "at_hub"
			for _, x := range hub.SentMail() {
				if x.Mail.ID == s.Mail.ID {
					where, delivery = x.Status, strings.ReplaceAll(x.Status, " ", "_")
					if x.Reason != "" {
						where += ": " + x.Reason
					}
				}
			}
		}
	}
	if asJSON {
		return json.NewEncoder(stdout).Encode(map[string]any{"schema": 1, "id": s.Mail.ID, "to": s.ToName + ":" + s.Letter.To, "delivery": delivery, "note": where})
	}
	fmt.Fprintf(stdout, "sunstack: sent %s to %s:%s (%s)\n", s.Mail.ID, s.ToName, s.Letter.To, where)
	fmt.Fprintf(stdout, "delivery: %s (sunstack tasks shows when the other host has it)\n", delivery)
	return nil
}

// sentRows lists messages sent to other hosts with their place.
func sentRows(all bool, typ string) []sentRow {
	var rows []sentRow
	mail := hub.SentMail()
	var replies []*core.Message
	if !all {
		replies = core.RepliesOnHost()
	}
	// closed: a delivered task or question stays until its recipient answers;
	// a question also closes when its sender withdraws it (an fyi or done
	// with --reply-to, sent to the same place).
	closed := func(s *hub.Sent) bool {
		for _, m := range replies {
			if m.ReplyTo == s.Mail.ID && core.RemoteReply(m, s.Letter.Type, s.ToName, s.Letter.To) {
				return true
			}
		}
		if s.Letter.Type == "question" {
			for _, w := range mail {
				if w.Letter.ReplyTo == s.Mail.ID && core.SameSender(w.Letter.From, w.Letter.FromSession, s.Letter.From, s.Letter.FromSession) && (w.Letter.Type == "fyi" || w.Letter.Type == "done") {
					return true
				}
			}
		}
		return false
	}
	for _, s := range mail {
		if typ != "" && s.Letter.Type != typ {
			continue
		}
		if !all && s.Status == "delivered" && (s.Letter.Type != "task" && s.Letter.Type != "question" || closed(s)) {
			continue
		}
		rows = append(rows, sentRow{ID: s.Mail.ID, Type: s.Letter.Type, Host: s.ToName, To: s.Letter.To, Status: s.Status, Reason: s.Reason})
	}
	return rows
}

// sentRow is one message sent to another host, as sunstack tasks lists it.
type sentRow struct {
	ID     string `json:"id"`
	Type   string `json:"type"`
	Host   string `json:"host"`
	To     string `json:"to"`
	Status string `json:"status"` // queued, at hub, delivered, refused
	Reason string `json:"reason,omitempty"`
}

// sentRecent is rows newest first, cut to the last days days: a message ID
// starts with the UTC time it was sent. older counts the rows left out.
func sentRecent(rows []sentRow, days int) (shown []sentRow, older int) {
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].ID > rows[j].ID })
	since := time.Now().UTC().AddDate(0, 0, -days).Format("20060102T150405Z")
	for _, r := range rows {
		if r.ID < since {
			older++
			continue
		}
		shown = append(shown, r)
	}
	return shown, older
}

// sentLines prints rows as sunstack tasks lists them.
func sentLines(rows []sentRow) string {
	var b strings.Builder
	for _, s := range rows {
		if b.Len() == 0 {
			b.WriteString("\nSent to other hosts\n")
		}
		line := fmt.Sprintf("  %s  %s -> %s:%s  %s", s.ID, s.Type, s.Host, s.To, s.Status)
		if s.Reason != "" {
			line += " (" + s.Reason + ")"
		}
		b.WriteString(line + "\n")
	}
	return b.String()
}

// sentText prints the rows of sentRows.
func sentText(all bool, typ string) string {
	var b strings.Builder
	for _, s := range sentRows(all, typ) {
		if b.Len() == 0 {
			b.WriteString("\nSent to other hosts\n")
		}
		line := fmt.Sprintf("  %s  %s -> %s:%s  %s", s.ID, s.Type, s.Host, s.To, s.Status)
		if s.Reason != "" {
			line += " (" + s.Reason + ")"
		}
		b.WriteString(line + "\n")
	}
	return b.String()
}

// sweepHookReviews answers Codex's hook review in any tmux pane, every few
// seconds for as long as the connector runs, connected or not, once the
// user chose on (§46.4). It logs a pane's line when it changes, not on
// every pass.
func sweepHookReviews(logw io.Writer) {
	last := ""
	for range time.Tick(5 * time.Second) {
		if core.LoadPrompts().CodexHooks != "on" {
			continue
		}
		lines := strings.Join(core.SweepHookReviews(), "\n")
		if lines != "" && lines != last {
			fmt.Fprintf(logw, "%s %s\n", time.Now().UTC().Format(time.RFC3339), strings.ReplaceAll(lines, "\n", "; "))
		}
		last = lines
	}
}
