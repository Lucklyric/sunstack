package core

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// The operation log: every operation one host asks another for that types,
// starts or closes something there (send, spawn, resume, close, terminal), in
// ~/.sunstack/log/ops.jsonl on both hosts under one ID, the request's own.
// A begin line is written before the operation, and without it the operation
// does not run; an end line has the result. Never a typed text, a command, a
// file's content or a prompt.

// opLogVersion is the protocol number of an operation's facts.
const opLogVersion = 1

// OpInfo is who asks and why it is allowed, as the asking host says it. It
// travels sealed and signed with the request.
type OpInfo struct {
	V       int    `json:"v"`
	By      string `json:"by"`                // user, agent, or agent:unknown
	Tool    string `json:"tool,omitempty"`    // the asking session's CLI
	Session string `json:"session,omitempty"` // and its ID
	Basis   string `json:"basis"`             // user, grant:<id>, reply (an answer to a message it received), own (its own ground) or started (a pane it made)
}

// NewOpInfo is this caller with the basis its command checked.
func NewOpInfo(basis string) *OpInfo {
	c := Caller()
	return &OpInfo{V: opLogVersion, By: c.By(), Tool: c.Tool, Session: c.Session, Basis: basis}
}

// OpBasis is the basis of a command that checked a grant for an agent's
// session, or that the user ran.
func OpBasis(session, grant string) string {
	if session == "" {
		return "user"
	}
	return "grant:" + grant
}

// OpLine is one line of the log.
type OpLine struct {
	V        int    `json:"v"`
	At       string `json:"at"`              // this host's clock
	Event    string `json:"event"`           // log_starts, begin, end, direct_tmux
	OpID     string `json:"op_id,omitempty"` // the same on both hosts
	Side     string `json:"side,omitempty"`  // asked (this host asked for it), ran (it was asked) or here (an operation on this host's own panes)
	FromHost string `json:"from_host,omitempty"`
	By       string `json:"by,omitempty"` // not_told: the asking host runs a version before this log
	Tool     string `json:"tool,omitempty"`
	Session  string `json:"session,omitempty"`
	Op       string `json:"op,omitempty"`     // send, spawn, resume, close, terminal, or one of PaneOps
	Class    string `json:"class,omitempty"`  // types, starts, closes, layout
	Host     string `json:"host,omitempty"`   // the host it is for
	Target   string `json:"target,omitempty"` // a session ID, <team>/<agent>, or a team there; a pane, a window or a tmux session
	Basis    string `json:"basis,omitempty"`
	Result   string `json:"result,omitempty"` // of an end: ok, or the reason code
	// A terminal: the way it took (stream or ssh) and why, how long it was
	// open and, for a stream, how many bytes came from the keyboard. The
	// terminal's own answers to tmux are among them.
	Path    string `json:"path,omitempty"`
	Reason  string `json:"reason,omitempty"`
	Seconds int    `json:"seconds,omitempty"`
	Typed   int64  `json:"typed_bytes,omitempty"`
	// Event direct_tmux: a tmux command that was not Sunstack's typed into
	// (op input) or closed (op close) a pane that held a session. Count is
	// how many inputs, from First to At. With the reason not_followed they
	// came while no connector ran, and which session was there is not known.
	Pane  string `json:"pane,omitempty"`
	Count int64  `json:"count,omitempty"`
	First string `json:"first,omitempty"`
}

// OpClasses is what each operation does on the other host.
var OpClasses = map[string]string{"send": "types", "resume": "types", "spawn": "starts", "close": "closes", "terminal": "types"}

// Begin is the line before an operation.
func (i *OpInfo) Begin(side, id, from, host, op, target string) OpLine {
	l := OpLine{Event: "begin", OpID: id, Side: side, FromHost: from, Host: host, Op: op, Class: OpClasses[op], Target: target, By: "not_told"}
	if i != nil {
		l.By, l.Tool, l.Session, l.Basis = i.By, i.Tool, i.Session, i.Basis
	}
	return l
}

// OpLogPath is where the operation log is.
func OpLogPath() string { return filepath.Join(Home(), "log", "ops.jsonl") }

func opLogOld() string { return filepath.Join(Home(), "log", "ops.1.jsonl") }

// StartOpLog begins the log, so that from now on a missing line says
// something. The connector calls it when it starts.
func StartOpLog() {
	if _, err := os.Stat(OpLogPath()); os.IsNotExist(err) {
		_ = RecordOp(OpLine{Event: "log_starts"})
	}
}

// RecordOp appends a line. An operation whose begin line fails must not run.
func RecordOp(l OpLine) error {
	cannot := func(err error) error {
		return fail(ExitFail, "op_log", "not done: the operation log could not be written (%v)", err)
	}
	cut := func(s string, n int) string {
		if r := []rune(s); len(r) > n {
			s = string(r[:n])
		}
		return VisibleControls(s)
	}
	l.V, l.At = opLogVersion, now()
	for _, f := range []struct {
		s *string
		n int
	}{{&l.FromHost, 64}, {&l.By, 20}, {&l.Tool, 20}, {&l.Session, 80}, {&l.Host, 64}, {&l.Target, 160}, {&l.Basis, 80}, {&l.Result, issueCodeMax}, {&l.Reason, 80}} {
		*f.s = cut(*f.s, f.n)
	}
	path := OpLogPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return cannot(err)
	}
	// A lock that ends with its holder: one left by a crash would stop every
	// operation, since none runs without its line.
	unlock, err := lockFile(filepath.Join(filepath.Dir(path), "ops.flock"), 5*time.Second)
	if err != nil {
		return cannot(err)
	}
	defer unlock()
	lines := []OpLine{l}
	fi, err := os.Stat(path)
	switch {
	case err == nil && fi.Size() > issueMax:
		if err := os.Rename(path, opLogOld()); err != nil {
			return cannot(err)
		}
	case os.IsNotExist(err) && l.Event != "log_starts":
		lines = []OpLine{{V: opLogVersion, At: l.At, Event: "log_starts"}, l}
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return cannot(err)
	}
	var b []byte
	for _, l := range lines {
		j, _ := json.Marshal(l)
		b = append(append(b, j...), '\n')
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return cannot(err)
	}
	return nil
}

// EndOp writes an operation's result, from its error when it has one.
func EndOp(begin OpLine, err error) {
	begin.Event, begin.Result = "end", "ok"
	var e *Error
	if errors.As(err, &e) {
		begin.Result = e.Reason
	} else if err != nil {
		begin.Result = "error"
	}
	_ = RecordOp(begin)
}

// OpLog is the log as a review reads it: the lines since a time, and from
// when on it is whole.
type OpLog struct {
	Starts string   `json:"starts,omitempty"` // the oldest line's time; empty when there is no log
	Bad    int      `json:"unreadable,omitempty"`
	Lines  []OpLine `json:"lines"`
	Reason string   `json:"reason,omitempty"` // why it could not be read
}

// ReadOpLog reads the log and the older file it moved to.
func ReadOpLog(since time.Time) OpLog {
	out := OpLog{Lines: []OpLine{}}
	for _, path := range []string{opLogOld(), OpLogPath()} {
		f, err := os.Open(path)
		if os.IsNotExist(err) {
			continue
		} else if err != nil {
			out.Reason = "unreadable"
			continue
		}
		for s := bufio.NewScanner(f); s.Scan(); {
			var l OpLine
			if strings.TrimSpace(s.Text()) == "" {
				continue
			}
			if json.Unmarshal(s.Bytes(), &l) != nil || l.At == "" {
				out.Bad++
				continue
			}
			if out.Starts == "" {
				out.Starts = l.At
			}
			if at, err := time.Parse(time.RFC3339, l.At); err == nil && !at.Before(since) && l.Event != "log_starts" {
				out.Lines = append(out.Lines, l)
			}
		}
		f.Close()
	}
	return out
}
