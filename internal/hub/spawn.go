package hub

import (
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
)

// SpawnArgs is a spawn on another host (§20.4): an agent of a team, or a
// free session in a team or beside a session.
type SpawnArgs struct {
	Team   string `json:"team,omitempty"`
	Agent  string `json:"agent,omitempty"`
	Free   bool   `json:"free,omitempty"`
	Beside string `json:"beside,omitempty"` // a session ID
	Dir    string `json:"dir,omitempty"`    // a subfolder of the team
	Tool   string `json:"tool,omitempty"`
	Task   string `json:"task,omitempty"`
	Name   string `json:"name,omitempty"`
	Note   string `json:"note,omitempty"`
	Brief  string `json:"brief,omitempty"`
	// Resume: a session ID of that host that does not run. It is started
	// again in its folder's home and given Note. A host before this field
	// reads the request as a spawn with no team and refuses it.
	Resume string `json:"resume,omitempty"`
	// Temp, with Resume: this host closes the pane it opened once the reply
	// is in and the input box is empty. A host before the field leaves the
	// pane open, and its reply does not say temp.
	Temp bool `json:"temp,omitempty"`
	// Close: a session ID of that host whose pane it closes (core.CloseSession).
	// A host before this field refuses it as a spawn with no team.
	Close string `json:"close,omitempty"`
	// By: the asking session, as it said, for this host's log.
	By string `json:"by,omitempty"`
}

// SpawnResult is what a remote spawn reports: never the claim token.
type SpawnResult struct {
	Label   string `json:"label"`
	Place   string `json:"place"`
	Pane    string `json:"pane"`
	Running bool   `json:"running"`
	// Temp: this host closes the pane after the reply (a resume with Temp).
	Temp bool `json:"temp,omitempty"`
}

// tempWait is how long a temporary resume's turn is waited for before its
// pane is left open.
var tempWait = 30 * time.Minute

// logClose writes one close asked by another host to this host's log of
// what other hosts did here: the asking host, its session, and the result.
func logClose(from, by, session, result string, err error) {
	var e *core.Error
	if errors.As(err, &e) {
		result = e.Reason
	} else if err != nil {
		result = "error"
	}
	core.RecordRead(core.ReadEntry{From: from, By: by, Kind: "close", Session: session, Result: result})
}

var teamRe = regexp.MustCompile(`^[A-Za-z0-9._ -]{1,80}$`)

func spawnHandler(from, id string, raw json.RawMessage) (any, error) {
	var a SpawnArgs
	if json.Unmarshal(raw, &a) != nil {
		return nil, errors.New("bad spawn request")
	}
	if a.Close != "" {
		if !core.IsSessionID(a.Close) || a.Resume != "" || a.Note != "" || a.Team != "" || a.Agent != "" || a.Free {
			return nil, errors.New("usage: a close names a session ID, nothing else")
		}
		r, err := core.CloseSession(a.Close)
		logClose(from, a.By, a.Close, "closed", err)
		if err != nil {
			return nil, err
		}
		return r, nil
	}
	if a.Resume != "" {
		if !core.IsSessionID(a.Resume) || a.Note == "" || a.Team != "" || a.Agent != "" || a.Free {
			return nil, errors.New("a resume names a session ID and the text for it, nothing else")
		}
		if err := core.RefuseGrantReply(a.Note); err != nil {
			return nil, err
		}
		if a.Temp {
			// Before anything starts: an agent session is never temporary.
			if d, err := core.SessionRead(a.Resume, false, true); err == nil && d.Agent != "" {
				return nil, errors.New("agent_session: session " + a.Resume + " works as " + d.Agent + ": --temp is for a session with no agent. Resume it without --temp")
			}
		}
		// No caller pane here: reopen puts it in its team's or folder's home.
		r, err := core.Reopen(core.ReopenOptions{SessionID: a.Resume})
		var ce *core.Error
		if errors.As(err, &ce) && ce.Reason == "unconfirmed" {
			ce.Msg += ". " + core.ResumeTextLost
			// The pane this request opened: closed here for --temp, else
			// the asker may close it under the grant that covered the resume.
			if !a.Temp {
				return nil, errors.New(err.Error() + ". To close the pane: sunstack kill " + core.LocalHostName() + ":" + a.Resume + " --yes")
			}
			if c, _ := core.CloseUnconfirmed(a.Resume); c != nil {
				logClose(from, a.By, a.Resume, "closed", nil)
				return nil, errors.New(err.Error() + ". The pane was closed (--temp)")
			}
		}
		if err != nil {
			return nil, err
		}
		if _, _, err := core.ResumeDeliver(r, core.SendOptions{Body: a.Note, FromHost: from}, false, 0, "", "", nil); err != nil {
			return nil, errors.New(err.Error() + "; the session was resumed in pane " + r.Pane + " and stays there")
		}
		// The pane this request opened is closed by this host once the turn
		// ends. A managed host's pull does not outlive the request, so it
		// leaves the pane and says so.
		temp := a.Temp && r.Agent == "" && !pulling()
		if temp {
			go func() {
				_, err := core.Drive(nil, core.DriveOptions{Target: r.Pane, Socket: r.Socket, Wait: true, Timeout: tempWait})
				result := "left_open"
				if err == nil {
					if closed, _ := core.CloseTempPane(r.Socket, r.Pane, r.Tool); closed {
						result = "closed"
					}
				}
				logClose(from, a.By, a.Resume, result, nil)
			}()
		}
		return SpawnResult{Label: a.Resume, Place: r.Where, Pane: r.Pane, Running: true, Temp: temp}, nil
	}
	if a.Free {
		o := core.FreeOptions{Tool: a.Tool, Name: a.Name, Note: a.Note, Dir: a.Dir, Remote: true, Request: id}
		switch {
		case a.Beside != "":
			if !core.IsSessionID(a.Beside) || a.Dir != "" {
				return nil, errors.New("beside a session is named by its session ID, with no --dir")
			}
			o.Beside = a.Beside
		case teamRe.MatchString(a.Team):
			p, err := core.ResolveTeam(a.Team)
			if err != nil {
				return nil, err
			}
			o.Root = p.Root
		default:
			return nil, errors.New("name a team, or a session to start beside")
		}
		r, err := core.SpawnFree(o)
		if err != nil {
			return nil, err
		}
		return SpawnResult{Label: r.Label, Place: r.Where, Pane: r.Pane, Running: r.Running}, nil
	}
	if !teamRe.MatchString(a.Team) || a.Agent == "" {
		return nil, errors.New("name a team and an agent")
	}
	if a.Brief != "" {
		if err := core.CheckBrief(a.Brief); err != nil {
			return nil, err
		}
	}
	p, err := core.ResolveTeam(a.Team)
	if err != nil {
		return nil, err
	}
	r, err := p.Spawn(core.SpawnOptions{Arg: a.Agent, Tool: a.Tool, Task: a.Task, Note: a.Note, Brief: a.Brief, Place: "team", FromHost: from, Request: id})
	if err != nil {
		return nil, err
	}
	return SpawnResult{Label: r.Name, Place: r.Where, Pane: r.Pane, Running: r.Running}, nil
}

// ask sends one operation as a spawn request, with its begin line in this
// host's log, and returns what writes its result there.
func ask(hostName string, a SpawnArgs, ttl time.Duration, op *core.OpInfo) (id string, end func(error), err error) {
	raw, _ := json.Marshal(a)
	name, target := opOf(raw)
	line := op.Begin("asked", "", "", hostName, name, target)
	id, err = requestOp(hostName, "spawn", a, ttl, op, &line)
	return id, func(err error) { core.EndOp(line, err) }, err
}

// Spawn asks another host to start a session.
func Spawn(hostName string, a SpawnArgs, op *core.OpInfo) (_ *SpawnResult, err error) {
	id, end, err := ask(hostName, a, 10*time.Minute, op)
	if err != nil {
		return nil, err
	}
	defer func() { end(err) }()
	_ = FlushOnce() // the connector moves it on when one runs
	c, err := Await(id, 60*time.Second)
	if err != nil {
		return nil, err
	}
	var r SpawnResult
	if json.Unmarshal(c.Result, &r) != nil {
		return nil, failErr("bad_reply", "the spawn reply cannot be read")
	}
	return &r, nil
}

// Resume asks another host to start one of its sessions again and give it
// text. An answer from a host before the request says so (old_version).
func Resume(hostName, session, text string, temp bool, op *core.OpInfo) (_ *SpawnResult, err error) {
	id, end, err := ask(hostName, SpawnArgs{Resume: session, Note: text, Temp: temp, By: askedBy()}, 10*time.Minute, op)
	if err != nil {
		return nil, err
	}
	defer func() { end(err) }()
	_ = FlushOnce()
	c, err := Await(id, 150*time.Second)
	if err != nil {
		var e *core.Error
		if errors.As(err, &e) && e.Reason == "refused" && strings.Contains(e.Msg, "name a team and an agent") {
			e.Reason, e.Msg = "old_version", hostName+" runs a version before resume requests: upgrade it (on "+hostName+", sunstack update)"
		}
		keepReason(e, "agent_session")
		return nil, err
	}
	var r SpawnResult
	if json.Unmarshal(c.Result, &r) != nil {
		return nil, failErr("bad_reply", "the resume reply cannot be read")
	}
	return &r, nil
}

// CloseReasons are the refusals of a close that the other host decides, each
// with its fix in the message.
var CloseReasons = []string{"not_found", "ambiguous", "no_record", "not_running", "agent_session", "no_pane", "two_panes", "pane_not_proven", "changed", "self", "tmux", "usage"}

// keepReason gives a refusal by the other host its own reason code again:
// it arrives as "<host>: <reason>: <text>" under refused.
func keepReason(e *core.Error, reasons ...string) {
	if e == nil || e.Reason != "refused" {
		return
	}
	host, text, ok := strings.Cut(e.Msg, ": ")
	if !ok {
		return
	}
	if reason, rest, ok := strings.Cut(text, ": "); ok && slices.Contains(reasons, reason) {
		e.Reason, e.Msg = reason, host+": "+rest
	}
}

// closeRefusal gives a failed close its reason code: the other host's own,
// or old_version for a host that read the request as a spawn with no team.
func closeRefusal(hostName string, err error) error {
	var e *core.Error
	if errors.As(err, &e) {
		if e.Reason == "refused" && strings.Contains(e.Msg, "name a team and an agent") {
			e.Reason, e.Msg = "old_version", hostName+" runs a version before close requests: upgrade it (on "+hostName+", sunstack update)"
		}
		keepReason(e, CloseReasons...)
	}
	return err
}

// Close asks another host to close the pane of one of its sessions. That
// host runs every check and answers closed, or the reason it closed
// nothing. A host before the request says so (old_version).
func Close(hostName, session string, op *core.OpInfo) (_ *core.CloseResult, err error) {
	id, end, err := ask(hostName, SpawnArgs{Close: session, By: askedBy()}, 2*time.Minute, op)
	if err != nil {
		return nil, err
	}
	defer func() { end(err) }()
	_ = FlushOnce()
	c, err := Await(id, 45*time.Second)
	if err != nil {
		return nil, closeRefusal(hostName, err)
	}
	var r core.CloseResult
	if json.Unmarshal(c.Result, &r) != nil || r.Result != "closed" {
		return nil, failErr("bad_reply", "the close reply from %s cannot be read", hostName)
	}
	return &r, nil
}
