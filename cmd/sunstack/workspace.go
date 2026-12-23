package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/Lucklyric/sunstack/internal/core"
	"github.com/Lucklyric/sunstack/internal/hub"
	"github.com/Lucklyric/sunstack/internal/setup"
)

type workPlan struct {
	OtherPanes []string              `json:"other_panes,omitempty"`
	Launch     *core.WorkspaceLaunch `json:"launch,omitempty"`
	Action     string                `json:"action"`
	Socket     string                `json:"socket"`
	Server     string                `json:"server_pid"`
	Target     string                `json:"target"`
	Value      string                `json:"value,omitempty"`
	Panes      []core.WorkspacePane  `json:"panes"`
	Moves      []paneMove            `json:"moves,omitempty"`
	Steps      []string              `json:"steps"`
	UserOnly   bool                  `json:"user_only"`
}
type workReport struct {
	*core.PaneResult                     // the fields every operation on a pane has
	Pane             string              `json:"pane,omitempty"`
	Where            string              `json:"where,omitempty"`
	NextCommand      string              `json:"next_command,omitempty"`
	Matches          []core.RestoreMatch `json:"matches,omitempty"`
	Plan             *workPlan           `json:"plan"`
	Key              string              `json:"plan_id,omitempty"`
	Done             []string            `json:"done"`
	Reason           string              `json:"reason,omitempty"`
	Message          string              `json:"message,omitempty"`
}

func planID(p *workPlan) string {
	b, _ := json.Marshal(p)
	return fmt.Sprintf("%x", sha256.Sum256(b))[:24]
}
func workError(reason, msg string) error {
	return &core.Error{Code: core.ExitUsage, Reason: reason, Msg: msg}
}

func runWorkspace(sub string, rest []string, in io.Reader, out, stderr io.Writer) (err error) {
	report := workReport{Done: []string{}}
	asJSON := slices.Contains(rest, "--json")
	report.PaneResult = &core.PaneResult{Schema: 1, Op: sub, Host: core.LocalHostName(), Result: "preview"}
	defer func() {
		if err != nil {
			report.Result = "refused"
			var advice *core.RestoreAdvice
			if errors.As(err, &advice) {
				report.NextCommand, report.Matches = advice.NextCommand, advice.Matches
			}
			var ce *core.Error
			if errors.As(err, &ce) {
				report.Reason, report.Message = ce.Reason, ce.Msg
			} else {
				report.Reason, report.Message = "error", err.Error()
			}
		}
		if asJSON {
			_ = json.NewEncoder(out).Encode(report)
		} else {
			if err == nil && report.Message != "" {
				fmt.Fprintln(out, report.Message)
			}
			for _, done := range report.Done {
				fmt.Fprintln(out, "done:", core.VisibleControls(done))
			}
		}
	}()
	values, switches, n := "plan", "yes json", 1
	switch sub {
	case "rename-window":
		n = 2
	case "open":
		values += " agent resume tool launcher"
	case "move":
		values += " to"
		switches += " new-window"
	case "gather":
		values += " into"
		switches += " new-window"
	case "layout":
		values += " layout"
	}
	a, err := parse(rest, values+" grant", switches)
	if err != nil {
		return err
	}
	if len(a.pos) != n || a.pos[0] == "" {
		return workError("usage", "wrong arguments for tmux "+sub)
	}
	feature := sub
	if sub == "layout" {
		feature = a.flags["layout"]
	}
	if err := core.RequireTmux(feature); err != nil {
		return err
	}
	if host, target := paneHost(a.pos[0]); host != "" && slices.Contains([]string{"goto", "move", "layout", "rename-window"}, sub) {
		return plainWork(sub, a, host, target, "", "", nil, &report, in, out, stderr, asJSON)
	}
	socket := tmuxSocket()
	if socket == "" {
		socket, _ = core.DefaultSocket()
	}
	w, err := core.InspectWorkspace(socket)
	if err != nil {
		return err
	}
	plan, err := planWork(w, sub, a)
	if err != nil {
		var ce *core.Error
		// Not a session's window: any other pane can be moved and so on too.
		if errors.As(err, &ce) && ce.Reason == "no_session" && slices.Contains([]string{"goto", "move", "layout", "rename-window"}, sub) {
			return plainWork(sub, a, "", a.pos[0], socket, w.Server, err, &report, in, out, stderr, asJSON)
		}
		return err
	}
	report.Plan, report.Key = plan, planID(plan)
	if plan.Launch != nil {
		report.Reason = plan.Launch.Reason
	}
	if a.has("plan") && a.flags["plan"] != report.Key {
		return workError("changed", "the reviewed plan changed, preview again")
	}
	printPlan := func(dst io.Writer) {
		fmt.Fprintln(dst, "Plan", report.Key)
		for _, s := range plan.Steps {
			fmt.Fprintln(dst, " ", core.VisibleControls(s))
		}
		for _, p := range plan.Panes {
			fmt.Fprintln(dst, " ", core.VisibleControls(p.String()))
		}
		if plan.UserOnly {
			fmt.Fprintln(dst, "  Requires personal approval in a user terminal.")
		}
	}
	if !asJSON {
		printPlan(out)
	}
	if sub == "gather" && len(plan.Moves) == 0 {
		return nil
	}
	if !a.has("yes") {
		if !setup.IsTerminal(os.Stdin) {
			return nil
		}
		if asJSON {
			printPlan(stderr)
		}
		if !setup.Confirm(in, stderr, "Apply this plan?", false) {
			return nil
		}
	}
	if who, _ := asker(); plan.UserOnly && who != "" && a.has("grant") && plan.Launch == nil {
		// The user's yes for windows outside this agent's own ground.
		if err := core.GroundGrant(socket, planWindows(w, plan), paneCaller(a.flags["grant"])); err != nil {
			return err
		}
	} else if plan.UserOnly {
		if len(plan.OtherPanes) > 0 && !setup.IsTerminal(os.Stdin) {
			return workError("user_only", "confirm this mixed-window change in your own terminal")
		}
		if err := core.UserOnly("sunstack tmux " + sub); err != nil {
			return err
		}
	}
	// Resolve again after any delay for consent, including exact session IDs.
	fresh, err := core.InspectWorkspace(socket)
	if err != nil {
		return err
	}
	checked, err := planWork(fresh, sub, a)
	if err != nil || planID(checked) != report.Key {
		return workError("changed", "the target or its session changed, preview again")
	}
	if err := fresh.Verify(plan.Panes); err != nil {
		return err
	}
	if err := applyWork(fresh, plan, &report); err != nil {
		return err
	}
	report.Result, report.Server = "done", socket
	if len(plan.Panes) > 0 {
		report.at(socket, plan.Panes[0].Pane)
	}
	return nil
}

// at fills in where a pane is now.
func (r *workReport) at(socket, pane string) {
	if p := core.PaneFacts(socket, pane); p != nil {
		r.PaneResult.Session, r.WindowID, r.Window = p.Session, p.WindowI, p.Window
		r.Pane, r.Where = p.Pane, p.Where
	}
}

// planWindows are the windows a plan changes.
func planWindows(w *core.Workspace, p *workPlan) (ids []string) {
	named := append([]string{}, p.OtherPanes...)
	for _, x := range p.Panes {
		named = append(named, x.Pane)
	}
	for _, m := range p.Moves {
		named = append(named, m.Source, m.Destination)
	}
	for _, x := range w.Panes {
		if slices.Contains(named, x.Pane) && !slices.Contains(ids, x.Window) {
			ids = append(ids, x.Window)
		}
	}
	return ids
}

// plainWork is goto, move and layout for a pane or window with no session in
// it, or on another host: with a plan and a question first, as for one that
// has.
func plainWork(sub string, a *args, host, target, socket, server string, was error, report *workReport, in io.Reader, out, stderr io.Writer, asJSON bool) error {
	r := core.PaneRequest{Op: sub, Target: target, To: onHost(host, a.flags["to"]), New: a.has("new-window"), Layout: a.flags["layout"]}
	if sub == "rename-window" {
		r.Name = a.pos[1]
	}
	c := paneCaller(a.flags["grant"])
	c.Socket = socket
	var res *core.PaneResult
	key, who, err := "", "", error(nil)
	if host != "" {
		report.PaneResult.Host = host
		if who, err = paneGrant(host, a.flags["grant"], "layout"); err != nil {
			return err
		}
		if a.has("yes") && !a.has("plan") {
			// In one call: the other host checks it all as it acts.
			res, err = hub.PaneDo(host, r, who, core.OpBasis(who, a.flags["grant"]))
			if err != nil {
				return err
			}
			report.PaneResult, report.Pane, report.Where = res, res.Pane, res.Where
			report.Done = []string{sub + " " + at(host, res.Pane) + " at " + res.Where}
			return nil
		}
		p, err := hub.PaneLook(host, r, who)
		if err != nil {
			return err
		}
		res, key = p.PaneResult, p.Key
		res.Host, server = host, host
	} else {
		res, key, err = core.PanePreview(r, c)
	}
	if err != nil {
		var ce *core.Error
		if was != nil && errors.As(err, &ce) && (ce.Reason == "not_found" || ce.Reason == "no_pane" || ce.Reason == "no_window") {
			return was
		}
		return err
	}
	step := map[string]string{"goto": "select " + res.Pane, "layout": "apply " + r.Layout + " to " + res.WindowID, "rename-window": "rename " + res.WindowID + " to " + r.Name, "move": "move " + res.Pane + " to " + orDefault(r.To, "a new window")}[sub]
	report.PaneResult, report.Key, report.Pane, report.Where = res, key, res.Pane, res.Where
	report.Plan = &workPlan{Action: sub, Socket: socket, Server: server, Target: a.pos[0], Value: r.Layout, Panes: []core.WorkspacePane{}, Steps: []string{step}}
	if a.has("plan") && a.flags["plan"] != key {
		return workError("changed", "the reviewed plan changed, preview again")
	}
	if !asJSON {
		fmt.Fprintln(out, "Plan", key)
		fmt.Fprintln(out, " ", core.VisibleControls(step))
	}
	if !a.has("yes") && (!setup.IsTerminal(os.Stdin) || !setup.Confirm(in, stderr, "Apply this plan?", false)) {
		return nil
	}
	if host != "" {
		if res, err = hub.PaneDo(host, r, who, core.OpBasis(who, a.flags["grant"])); err != nil {
			return err
		}
	} else if sub == "goto" {
		if err := attach(&core.AttachPlace{Label: res.Pane, Session: res.Session, Socket: socket, Pane: res.Pane}, io.Discard); err != nil {
			return err
		}
		res.Result = "done"
	} else if res, err = core.PaneAct(r, c); err != nil {
		return err
	}
	report.PaneResult, report.Done, report.Pane, report.Where = res, []string{step}, res.Pane, res.Where
	return nil
}

func planWork(w *core.Workspace, sub string, a *args) (*workPlan, error) {
	target := a.pos[0]
	p := &workPlan{Action: sub, Target: target, Socket: w.Socket, Server: w.Server, Panes: []core.WorkspacePane{}}
	switch sub {
	case "open", "restore-session":
		return planOpen(w, p, a)
	case "move", "gather":
		return planMoves(w, p, a)
	case "goto":
		pane, err := w.Target(target)
		if err != nil {
			return nil, err
		}
		p.Panes = []core.WorkspacePane{pane}
		p.Steps = []string{"select " + pane.String()}
	case "rename-window", "layout":
		members, others, err := w.WindowMembers(target)
		if err != nil {
			return nil, err
		}
		p.Panes, p.OtherPanes = members, others
		if sub == "layout" {
			p.Value = a.flags["layout"]
			if core.PaneLayouts[p.Value] == "" {
				return nil, workError("usage", "--layout must be tiled, rows, columns, main-left, main-right, main-top or main-bottom")
			}
			p.Steps = []string{"apply " + p.Value + " to " + members[0].Window}
			if len(others) > 0 {
				p.Steps = append(p.Steps, "resize or reposition non-agent panes "+strings.Join(others, ", "))
				p.UserOnly = true
			}
		} else {
			p.Value = a.pos[1]
			if !safeWindowName(p.Value) {
				return nil, workError("invalid_name", "use a nonempty single-line window name without a leading dash or semicolon")
			}
			p.Steps = []string{fmt.Sprintf("rename %s from %q to %q", members[0].Window, members[0].WindowName, p.Value)}
			if members[0].Auto {
				p.Steps = append(p.Steps, "disable automatic-rename on this window only")
			}
			p.UserOnly = otherTeam(members)
		}
	}
	return p, nil
}

func safeWindowName(name string) bool {
	return strings.TrimSpace(name) != "" && !strings.HasPrefix(name, "-") && !strings.ContainsAny(name, ";\r\n\t") && core.VisibleControls(name) == name
}
func otherTeam(panes []core.WorkspacePane) bool {
	here, _ := core.FindProject("")
	for _, p := range panes {
		if p.Team != "" && (here == nil || here.Root != p.Team) {
			return true
		}
	}
	return false
}

func applyWork(w *core.Workspace, p *workPlan, r *workReport) error {
	if p.Launch != nil {
		loc, err := p.Launch.Start(w, tmuxPane(), sessionLink())
		if err != nil {
			return err
		}
		r.Pane, r.Where, r.Reason = loc.Pane, loc.Where, loc.Reason
		r.Message = fallbackMessage(loc, loc.Pane)
		r.Done = append(r.Done, p.Steps[0]+" in "+loc.Pane+" at "+orDefault(loc.Where, "an unverified location"))
		return nil
	}
	if p.Action == "move" || p.Action == "gather" {
		return applyMoves(w, p, r)
	}
	first := p.Panes[0]
	var err error
	switch p.Action {
	case "goto", "open":
		// FindAttach can also resolve a default-server pane. Only follow the
		// session ID, and require the same server and pane as the checked plan.
		at, e := core.FindAttach(nil, first.ID)
		if e != nil {
			return e
		}
		if !core.SamePath(at.Socket, w.Socket) || at.Pane != first.Pane {
			return workError("changed", "session changed before attach")
		}
		if tmuxSocket() != "" {
			err = attach(at, io.Discard)
		} else if setup.IsTerminal(os.Stdin) && setup.IsTerminal(os.Stdout) {
			err = attach(at, io.Discard)
		} else {
			return workError("no_client", "run in tmux or a terminal to go to this session")
		}
	case "rename-window":
		// tmux rename-window turns automatic-rename off on this window.
		err = w.Run("rename-window", "-t", first.Window, p.Value)
	case "layout":
		err = w.Run("select-layout", "-t", first.Window, core.PaneLayouts[p.Value])
	}
	if err != nil {
		return err
	}
	r.Done = append(r.Done, p.Steps...)
	if p.Action != "goto" {
		w.Remember(p.Panes)
	}
	return nil
}

func planOpen(w *core.Workspace, p *workPlan, a *args) (*workPlan, error) {
	var launch *core.WorkspaceLaunch
	var err error
	if p.Action == "restore-session" {
		launch, err = w.RestorePlan(p.Target)
	} else {
		dir, e := projectFolder(w, p.Target)
		if e != nil {
			return nil, e
		}
		p.Target = dir
		if a.has("resume") && (a.has("agent") || a.has("tool") || a.has("launcher")) {
			return nil, workError("usage", "use --resume alone")
		}
		if !a.has("agent") && !a.has("resume") && !a.has("tool") && !a.has("launcher") {
			for _, x := range w.Panes {
				if x.Project == dir && x.ID != "" {
					p.Panes = append(p.Panes, x)
				}
			}
			if len(p.Panes) > 0 {
				// One workspace window is already open. Never pick between windows.
				first := p.Panes[0]
				for _, x := range p.Panes[1:] {
					if x.Window != first.Window {
						return nil, workError("ambiguous", "several windows already open, use goto or gather")
					}
				}
				// Focus only the named project. No new work is launched.
				p.Steps = []string{"focus the open workspace " + first.Window}
				return p, nil
			}
		}
		launch, err = w.OpenPlan(dir, a.flags["agent"], a.flags["resume"], a.flags["tool"], a.flags["launcher"])
	}
	if err != nil {
		return nil, err
	}
	p.Launch = launch
	p.UserOnly = true
	p.Steps = []string{fmt.Sprintf("%s %s with %s in %s (%s, paid session)", launch.Operation, launch.Target, launch.Launcher, launch.Dir, launch.Place)}
	return p, nil
}
