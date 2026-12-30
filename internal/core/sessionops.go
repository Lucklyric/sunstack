package core

import "strings"

// What the user does to a session from the web app, here or asked by another
// host: the same code as sunstack drive, spawn --free, reopen and kill. An
// agent has those commands, with their grants, and never this way.

// SessionOps are the operations and what each does, for the log.
var SessionOps = map[string]string{"prompt": "types", "image": "types", "stop": "types", "start": "starts", "resume": "starts", "end": "closes"}

func init() {
	for op, class := range SessionOps {
		if op != "resume" { // it has its class already
			OpClasses[op] = class
		}
	}
}

// promptMost is the longest prompt, in bytes.
const promptMost = 100_000

// SessionAct does one of SessionOps.
func SessionAct(r PaneRequest, c PaneCaller) (res *PaneResult, err error) {
	if SessionOps[r.Op] == "" {
		return nil, fail(ExitUsage, "usage", "unknown operation %q", r.Op)
	}
	if c.Session != "" {
		return nil, fail(ExitClaim, "user_only", "only the user does this from another place")
	}
	res = &PaneResult{Schema: 1, Op: r.Op, Host: localHostName(), Result: "done", Pane: r.Target}
	if c.From == "" {
		here := localHostName()
		res.OpID = NewMessageID("user")
		line := NewOpInfo("user").Begin("here", res.OpID, here, here, r.Op, r.LogTarget())
		line.About(r)
		if c.By != "" {
			line.By = c.By
		}
		if err := RecordOp(line); err != nil {
			return nil, err
		}
		defer func() { EndOp(line, err) }()
	}
	switch r.Op {
	case "prompt", "stop", "image":
		return res, res.drive(r)
	case "end":
		x, err := CloseSession(r.Session)
		if err != nil {
			return nil, err
		}
		res.Pane = x.Pane
	case "resume":
		x, err := Reopen(ReopenOptions{SessionID: r.Session})
		if err != nil {
			return nil, err
		}
		res.Pane, res.Where, res.Message = x.Pane, x.Where, x.Prompt
	case "start":
		if r.Dir == "" || !strings.HasPrefix(r.Dir, "/") {
			return nil, fail(ExitUsage, "usage", "name the folder to start in")
		}
		x, err := SpawnFree(FreeOptions{Tool: r.Tool, Dir: r.Dir, Name: r.Name, Place: "team"})
		if err != nil {
			return nil, err
		}
		res.Pane, res.Where, res.Message = x.Pane, x.Where, x.Prompt
	}
	liveChanged()
	return res, nil
}

// drive types a prompt, stops the turn or keeps a picture, once the pane is proven to run the
// session that the user looked at.
func (res *PaneResult) drive(r PaneRequest) error {
	if !strings.HasPrefix(r.Target, "%") || !IsSessionID(r.Session) {
		return fail(ExitUsage, "usage", "name the pane and its session")
	}
	socket, _ := DefaultSocket()
	tool, _, err := sessionInPane(socket, r.Target, r.Session)
	if err != nil {
		return err
	}
	if (r.Op == "image" || len(r.Images) > 0) && !TakesImages(tool) {
		return fail(ExitUsage, "no_images", "%s is not known to read pictures from a message", toolName(tool))
	}
	if r.Op == "image" {
		return putImage(r.Part)
	}
	o := DriveOptions{Target: r.Target, Socket: socket, AllowAgent: true, Cancel: r.Op == "stop"}
	if r.Op == "prompt" {
		if strings.TrimSpace(r.Text) == "" && len(r.Images) == 0 || len(r.Text) > promptMost {
			return fail(ExitUsage, "usage", "write a message of at most %d characters", promptMost)
		}
		if o.Images, err = imagePaths(r.Images); err != nil {
			return err
		}
		o.Text, o.NoWait = withImages(strings.TrimSpace(r.Text), o.Images), true
	}
	x, err := Drive(nil, o)
	if err != nil {
		return err
	}
	res.Message = x.Note
	if x.Status == "idle" {
		res.Message = "No turn was running."
	}
	return nil
}

// sessionInPane proves from the running process that a pane runs a session,
// and gives its CLI and its record, "" before the first prompt.
func sessionInPane(socket, pane, sid string) (tool, path string, err error) {
	for _, name := range cliInFront() {
		if !paneRunsTool(socket, pane, name) {
			continue
		}
		proven := false
		if path = paneTranscript(socket, pane, name); path != "" {
			proven = transcriptID(name, path) == sid
		} else if d, err := SessionRead(sid, false, true); err == nil { // no record before the first prompt
			proven = d.Pane == pane && d.inPane() && d.Tool == name
		}
		if !proven {
			return "", "", fail(ExitFail, "not_proven", "it cannot be proven that pane %s runs that session: write there", pane)
		}
		tool = name
	}
	if tool == "" {
		return "", "", fail(ExitFail, "exited", "the session no longer runs in pane %s", pane)
	}
	return tool, path, nil
}

// LogTarget is what the log calls the target of an operation.
func (r PaneRequest) LogTarget() string {
	switch {
	case r.Op == "start":
		return r.Tool
	case r.Session != "":
		return r.Session
	}
	return r.Target
}
