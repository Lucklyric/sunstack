// Test-only CLI stand-ins. No real Claude/Codex executable is ever invoked.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/term"
)

func run(path string, args ...string) {
	if path == "" {
		os.Exit(1)
	}
	cmd := exec.Command(path, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		if e, ok := err.(*exec.ExitError); ok {
			os.Exit(e.ExitCode())
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func privateSocket(s string) bool { return strings.HasPrefix(filepath.Base(s), "sunstack-test-") }

func main() {
	args := os.Args[1:]
	name := strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe")
	switch name {
	case "tmux":
		if len(args) == 1 && args[0] == "-V" {
			if v := os.Getenv("SUNSTACK_TEST_TMUX_VERSION"); v != "" {
				fmt.Println("tmux", v)
				return
			}
			run(os.Getenv("SUNSTACK_TEST_REAL_TMUX"), args...)
			return
		}
		// Production passes -u first; keep it and check what follows.
		utf8 := len(args) > 0 && args[0] == "-u"
		if utf8 {
			args = args[1:]
		}
		// The production scanner probes the default server. Deny that probe,
		// or map it to a second explicitly supplied PRIVATE server for tests.
		if len(args) < 2 || (args[0] != "-L" && args[0] != "-S") {
			sock := os.Getenv("SUNSTACK_TEST_DEFAULT_SOCKET")
			if !privateSocket(sock) {
				os.Exit(1)
			}
			args = append([]string{"-S", sock}, args...)
		}
		if !privateSocket(args[1]) {
			os.Exit(1)
		}
		// Record key sends before forwarding them. A completed command can
		// then be checked without waiting for the pane to consume its input.
		if ev := os.Getenv("SUNSTACK_TEST_EVENTS"); ev != "" && len(args) > 2 && args[2] == "send-keys" {
			f, err := os.OpenFile(filepath.Join(ev, "keys.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
			if err != nil {
				panic(err)
			}
			fmt.Fprintln(f, "send-keys")
			f.Close()
		}
		// Each read of a pane is written down, so a test can tell the watch
		// that reads it has looked.
		if ev := os.Getenv("SUNSTACK_TEST_EVENTS"); ev != "" && len(args) > 2 && args[2] == "capture-pane" {
			if f, err := os.OpenFile(filepath.Join(ev, "capture.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
				fmt.Fprintln(f, strings.Join(args[2:], " "))
				f.Close()
			}
		}
		if utf8 {
			args = append([]string{"-u"}, args...)
		}
		run(os.Getenv("SUNSTACK_TEST_REAL_TMUX"), args...)
		return
	case "ssh":
		// Records every call. -G prints what SUNSTACK_TEST_SSH_G holds for the
		// alias; -O check answers for sockets listed in SUNSTACK_TEST_SSH_OPEN;
		// a login follows SUNSTACK_TEST_SSH_LOGIN (empty: ok).
		if ev := os.Getenv("SUNSTACK_TEST_EVENTS"); ev != "" {
			f, _ := os.OpenFile(filepath.Join(ev, "ssh.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
			fmt.Fprintln(f, strings.Join(args, " "))
			f.Close()
		}
		last := args[len(args)-1]
		switch {
		case len(args) > 0 && args[0] == "-G":
			var g map[string]string
			json.Unmarshal([]byte(os.Getenv("SUNSTACK_TEST_SSH_G")), &g)
			fmt.Printf("hostname %s\n%s\n", last, g[last])
			return
		case len(args) >= 3 && args[len(args)-3] == "-O":
			for _, a := range args {
				if p, ok := strings.CutPrefix(a, "ControlPath="); ok {
					for _, open := range strings.Split(os.Getenv("SUNSTACK_TEST_SSH_OPEN"), ",") {
						if open != "" && open == p {
							if args[len(args)-2] == "exit" {
								fmt.Fprintln(os.Stderr, "Exit request sent.")
							} else {
								fmt.Fprintln(os.Stderr, "Master running")
							}
							return
						}
					}
				}
			}
			fmt.Fprintln(os.Stderr, "Control socket connect: No such file or directory")
			os.Exit(255)
		}
		if managedLogin(args) {
			return
		}
		switch os.Getenv("SUNSTACK_TEST_SSH_LOGIN") {
		case "denied":
			fmt.Fprintln(os.Stderr, "user@host: Permission denied (publickey).")
			os.Exit(255)
		case "hang":
			select {}
		}
		return
	case "ps":
		if os.Getenv("SUNSTACK_TEST_AGY") == "plays" && len(args) == 2 && args[0] == "-axo" && args[1] == "pid=,tty=,lstart=,comm=" {
			agyListed()
			return
		}
		if rows := fixtureText("SUNSTACK_TEST_CODEX_WINDOWS"); rows != "" && len(args) == 2 && args[0] == "-axo" && args[1] == "pid=,tty=,lstart=,comm=" {
			fmt.Print(rows)
			return
		}
		// The command line of a listed Codex window: read-only, so the real ps.
		if os.Getenv("SUNSTACK_TEST_CODEX_WINDOWS") != "" && len(args) == 5 && args[0] == "-ww" && args[1] == "-o" && args[2] == "command=" && args[3] == "-p" {
			run(os.Getenv("SUNSTACK_TEST_REAL_PS"), args...)
			return
		}
		// The process list for a pane's child check: read-only, so the real ps.
		if len(args) == 3 && args[0] == "-A" && args[1] == "-o" && args[2] == "pid=,ppid=,stat=,comm=" {
			run(os.Getenv("SUNSTACK_TEST_REAL_PS"), args...)
			return
		}
		if pid := os.Getenv("SUNSTACK_TEST_SCAN_PID"); pid != "" {
			if len(args) == 2 && args[0] == "-axo" {
				if strings.Contains(args[1], "lstart") {
					fmt.Printf("%s ttysTEST Sat Oct 24 14:58:22 2026 /test/codex\n", pid)
				} else {
					fmt.Printf("%s ttysTEST /test/codex\n", pid)
				}
				return
			}
			if len(args) == 2 && args[0] == "-p" && args[1] == pid {
				return
			}
			os.Exit(1)
		}
		// The process list the scan reads for claude attach views: a fixture.
		if len(args) == 2 && args[0] == "-axo" && args[1] == "tty=,pid=,pgid=,tpgid=,stat=,command=" {
			b, err := os.ReadFile(os.Getenv("SUNSTACK_TEST_PS_AX"))
			if err != nil {
				os.Exit(1)
			}
			os.Stdout.Write(b)
			return
		}
		if len(args) == 4 && args[0] == "-o" && args[1] == "pid=,tty=" && args[2] == "-p" {
			var ttys map[string]string
			json.Unmarshal([]byte(os.Getenv("SUNSTACK_TEST_PROCESS_TTYS")), &ttys)
			for _, pid := range strings.Split(args[3], ",") {
				if tty := ttys[pid]; tty != "" {
					fmt.Println(pid, tty)
				}
			}
			return
		}
		// A parent's terminal (CallerPane): only one with no terminal, or a
		// terminal of our private server.
		if len(args) == 4 && args[0] == "-o" && args[1] == "ppid=,tty=" && args[2] == "-p" {
			out, err := exec.Command(os.Getenv("SUNSTACK_TEST_REAL_PS"), args...).Output()
			f := strings.Fields(string(out))
			if err != nil || len(f) != 2 {
				os.Exit(1)
			}
			if f[1] == "?" || f[1] == "??" {
				fmt.Print(string(out))
				return
			}
			for _, sock := range []string{os.Getenv("SUNSTACK_TEST_DEFAULT_SOCKET"), os.Getenv("SUNSTACK_TMUX_SOCKET")} {
				if !privateSocket(sock) {
					continue
				}
				ttys, _ := exec.Command(os.Getenv("SUNSTACK_TEST_REAL_TMUX"), "-S", sock, "list-panes", "-a", "-F", "#{pane_tty}").Output()
				for _, tty := range strings.Fields(string(ttys)) {
					if strings.TrimPrefix(tty, "/dev/") == f[1] {
						fmt.Print(string(out))
						return
					}
				}
			}
			os.Exit(1)
		}
		// Only inspect foreground processes on a terminal of our private server.
		if len(args) == 4 && args[0] == "-o" && (args[1] == "stat=,comm=" || args[1] == "stat=,pid=,lstart=,comm=") && args[2] == "-t" {
			sockets := []string{strings.Split(os.Getenv("TMUX"), ",")[0], os.Getenv("SUNSTACK_TEST_DEFAULT_SOCKET"), os.Getenv("SUNSTACK_TMUX_SOCKET")}
			for _, sock := range sockets {
				if !privateSocket(sock) {
					continue
				}
				out, err := exec.Command(os.Getenv("SUNSTACK_TEST_REAL_TMUX"), "-S", sock, "list-panes", "-a", "-F", "#{pane_tty}").Output()
				if err != nil {
					continue
				}
				for _, tty := range strings.Fields(string(out)) {
					if strings.TrimPrefix(tty, "/dev/") == args[3] {
						run(os.Getenv("SUNSTACK_TEST_REAL_PS"), args...)
						return
					}
				}
			}
		}
		os.Exit(1)
	case "lsof":
		if len(args) == 3 && args[0] == "-p" {
			// The agy stand-in holds the lock of its conversation.
			if b, err := os.ReadFile(filepath.Join(os.Getenv("SUNSTACK_TEST_EVENTS"), "held-"+args[1])); err == nil {
				var at struct{ Cwd string }
				l, _ := os.ReadFile(filepath.Join(os.Getenv("SUNSTACK_TEST_EVENTS"), "launch-"+args[1]+".json"))
				json.Unmarshal(l, &at)
				fmt.Printf("fcwd\nn%s\nf3\nn%s\n", at.Cwd, b)
				return
			}
		}
		if rows := fixtureText("SUNSTACK_TEST_CODEX_WINDOWS"); rows != "" && len(args) == 3 && args[0] == "-p" {
			// A stand-in's own folder, when it has written it down.
			var at struct{ Cwd string }
			b, _ := os.ReadFile(filepath.Join(os.Getenv("SUNSTACK_TEST_EVENTS"), "launch-"+args[1]+".json"))
			if json.Unmarshal(b, &at); at.Cwd == "" {
				at.Cwd = os.Getenv("SUNSTACK_TEST_SHARED_DIR")
			}
			fmt.Printf("fcwd\nn%s\n", at.Cwd)
			if args[1] == os.Getenv("SUNSTACK_TEST_WRITER") {
				fmt.Print(fixtureText("SUNSTACK_TEST_SHARED_FILES"))
			}
			return
		}
		if os.Getenv("SUNSTACK_TEST_LSOF_FAIL") != "" {
			os.Exit(1)
		}
		if len(args) == 3 && args[0] == "-p" && args[2] == "-Fftn" {
			// A drive stand-in (§47) holds its own rollout open.
			if r := filepath.Join(os.Getenv("SUNSTACK_TEST_EVENTS"), "rollout-"+args[1]+".jsonl"); fileExists(r) {
				fmt.Printf("fcwd\nn/\nf3\nn%s\n", r)
				return
			}
		}
		if len(args) != 3 || args[0] != "-p" || args[1] != os.Getenv("SUNSTACK_TEST_SCAN_PID") || args[2] != "-Fftn" {
			os.Exit(1)
		}
		fmt.Printf("fcwd\nn%s\nf3\nn%s\n", os.Getenv("SUNSTACK_TEST_SCAN_CWD"), os.Getenv("SUNSTACK_TEST_ROLLOUT"))
		return
	case "agy":
		// A screen of it as captured, whatever the file named holds now, or its
		// trust check as version 1.6.3 draws it. What is typed is kept.
		if len(args) == 1 && args[0] == "--version" {
			fmt.Println("9.9.9")
			return
		}
		if os.Getenv("SUNSTACK_TEST_AGY") == "plays" {
			agyInteractive(args)
			return
		}
		if os.Getenv("SUNSTACK_TEST_AGY_SCREEN") != "" {
			go func() {
				for last := ""; ; time.Sleep(50 * time.Millisecond) {
					if now := fixtureText("SUNSTACK_TEST_AGY_SCREEN"); now != last {
						last = now
						fmt.Print("\x1b[2J\x1b[H" + strings.ReplaceAll(strings.TrimRight(now, "\n"), "\n", "\r\n"))
					}
				}
			}()
			io.Copy(io.Discard, os.Stdin)
			return
		}
		fmt.Print("Accessing workspace:\r\n\r\n/work/billing\r\n\r\nDo you trust the contents of this project?\r\n\r\nAntigravity CLI requires permission to read, edit, and execute files here.\r\n\r\n> Yes, I trust this folder\r\n  No, exit\r\n\r\n  ↑/↓ Navigate · enter Confirm\r\n                    auto · Demo Flash · high\r\n")
		in := make([]byte, 100)
		n, _ := os.Stdin.Read(in)
		os.WriteFile(filepath.Join(os.Getenv("SUNSTACK_TEST_EVENTS"), "agy-typed"), in[:n], 0o600)
	case "claude", "codex":
		if len(args) == 1 && args[0] == "--version" {
			fmt.Println(name, "9.9.9")
			return
		}
		if len(args) > 0 && args[0] == "agents" {
			fmt.Println("[]")
			return
		}
		if len(args) > 0 && args[0] == "--help" {
			// spawn asks whether Claude Code takes --name (§46).
			if os.Getenv("SUNSTACK_TEST_CLI_NAME") != "" {
				fmt.Println("  -n, --name <name>  Set a display name for this session")
			}
			return
		}
		if os.Getenv("SUNSTACK_TEST_MODE") == "exit" {
			return
		}
		interactive(name, args)
	default:
		panic("unknown test executable: " + name)
	}
}

// fixtureText is a variable's value, or, for "@<path>", what that file holds
// now: for what changes while one command runs.
func fixtureText(name string) string {
	v := os.Getenv(name)
	if path, ok := strings.CutPrefix(v, "@"); ok {
		b, _ := os.ReadFile(path)
		return string(b)
	}
	return v
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

// driver plays the parts of a real CLI that sunstack drive reads (§47): a
// transcript with one record per event, a turn that takes time, and the
// ways a prompt gets lost. SUNSTACK_TEST_DRIVE turns it on; its value picks
// a twist: late (no transcript before the first prompt), approval (the turn
// stops at a menu), dropenter (the first Enter is lost), notranscript,
// noduration (Claude Code ends a turn with no turn_duration record), held
// (the same, and from the second prompt on its input box is obscured), shared
// (Codex: the shared process writes the thread, so this one holds no file, and
// its start hook cannot tell which pane resumed).
type driver struct {
	mu       sync.Mutex
	tool     string
	twist    string
	path     string
	f        *os.File
	busy     bool
	approval bool
	answer   chan struct{} // closed when the user answers the approval prompt ("y")
	abort    chan struct{}
	dropped  bool
	turn     time.Duration
	turns    int
	starting bool   // Codex: the hook review is still to come
	title    string // set by /rename
	ask      *shownAsk
}

// shownAsk is a question on the screen, as a real CLI drew it: the twist
// asks shows ask-<tool>-<n>.txt of the events folder for each n from 1, with
// its line of the record in ask-<tool>-<n>.jsonl, until there is none.
type shownAsk struct {
	lines  []string
	rows   []int // of the choices
	sel    int
	mark   string
	answer chan int
}

var askRow = regexp.MustCompile(`^( *)(?:[❯›>] ?)? *([1-9])\. `)

func readAsk(tool string, n int) (a *shownAsk, record map[string]any) {
	base := filepath.Join(os.Getenv("SUNSTACK_TEST_EVENTS"), fmt.Sprintf("ask-%s-%d", tool, n))
	b, err := os.ReadFile(base + ".txt")
	if err != nil {
		return nil, nil
	}
	a = &shownAsk{lines: strings.Split(strings.TrimRight(string(b), "\n"), "\n"), mark: map[string]string{"claude": "❯", "codex": "›", "agy": ">"}[tool], answer: make(chan int, 1)}
	for i, l := range a.lines {
		if m := askRow.FindStringSubmatch(l); m != nil && m[2] == strconv.Itoa(len(a.rows)+1) {
			a.rows = append(a.rows, i)
		}
	}
	b, _ = os.ReadFile(base + ".jsonl")
	json.Unmarshal(b, &record)
	return a, record
}

func (a *shownAsk) draw() {
	at := strings.Index(a.lines[a.rows[0]], a.mark)
	for i, l := range a.lines {
		for k, row := range a.rows {
			if i == row {
				l = strings.Replace(l, a.mark, " ", 1)
				if k == a.sel {
					l = l[:at] + a.mark + l[at+1:]
				}
			}
		}
		fmt.Print(l + "\r\n")
	}
}

var driveFile = regexp.MustCompile(`(?:@|file )(/\S+\.md)`)

func newDriver(tool, dir string) *driver {
	tw := os.Getenv("SUNSTACK_TEST_DRIVE")
	if tw == "" {
		return nil
	}
	trace("%s stand-in started, twist %s", tool, tw)
	d := &driver{tool: tool, twist: tw, turn: 300 * time.Millisecond}
	if ms, err := strconv.Atoi(os.Getenv("SUNSTACK_TEST_TURN_MS")); err == nil {
		d.turn = time.Duration(ms) * time.Millisecond
	}
	pid := os.Getpid()
	sid := fmt.Sprintf("00000000-0000-4000-8000-%012d", pid)
	if tool == "codex" {
		d.path = filepath.Join(dir, "rollout-"+strconv.Itoa(pid)+".jsonl")
	} else {
		home, _ := os.UserHomeDir()
		d.path = filepath.Join(home, ".claude", "projects", "test", sid+".jsonl")
		os.MkdirAll(filepath.Dir(d.path), 0o755)
		// Claude Code lists the session before its first prompt.
		if agents := os.Getenv("SUNSTACK_CLAUDE_AGENTS"); agents != "" {
			var list []map[string]any
			b, _ := os.ReadFile(agents)
			json.Unmarshal(b, &list)
			cwd, _ := os.Getwd()
			list = append(list, map[string]any{"pid": pid, "sessionId": sid, "cwd": cwd, "kind": "interactive", "status": "idle"})
			b, _ = json.Marshal(list)
			os.WriteFile(agents, b, 0o600)
		}
	}
	if (tw == "shared" || tw == "asks") && tool == "codex" {
		record := func(id string) string {
			return filepath.Join(dir, "sessions", "2026", "12", "07", "rollout-2026-12-07T11-02-00-"+id+".jsonl")
		}
		if n := len(os.Args); n > 2 && os.Args[n-2] == "resume" {
			d.path = record(os.Args[n-1])
			return d
		}
		d.path = record(sid)
		os.MkdirAll(filepath.Dir(d.path), 0o755)
		cwd, _ := os.Getwd()
		d.emit(map[string]any{"type": "session_meta", "payload": map[string]any{"id": sid, "cwd": cwd, "source": "cli", "timestamp": time.Now().UTC().Format(time.RFC3339Nano)}})
		return d
	}
	if tw != "late" && tw != "notranscript" && tool == "codex" {
		d.emit(map[string]any{"type": "session_meta", "payload": map[string]any{"id": sid}})
	}
	return d
}

// status rewrites this session's line in the list `claude agents` prints.
// With the file background in the events folder, a command of each turn goes
// on after it: Claude Code then keeps "shell" in the file of its process, and
// its list says busy.
func (d *driver) status(st string) {
	agents := os.Getenv("SUNSTACK_CLAUDE_AGENTS")
	if d.tool != "claude" || agents == "" {
		return
	}
	if fileExists(filepath.Join(os.Getenv("SUNSTACK_TEST_EVENTS"), "background")) {
		own := st
		if st == "idle" {
			own, st = "shell", "busy"
		}
		home, _ := os.UserHomeDir()
		file := filepath.Join(home, ".claude", "sessions", strconv.Itoa(os.Getpid())+".json")
		os.MkdirAll(filepath.Dir(file), 0o755)
		b, _ := json.Marshal(map[string]any{"pid": os.Getpid(), "sessionId": strings.TrimSuffix(filepath.Base(d.path), ".jsonl"), "entrypoint": "cli", "status": own})
		os.WriteFile(file+".tmp", b, 0o600)
		os.Rename(file+".tmp", file)
	}
	var list []map[string]any
	b, _ := os.ReadFile(agents)
	json.Unmarshal(b, &list)
	for _, e := range list {
		if pid, _ := e["pid"].(float64); int(pid) == os.Getpid() {
			e["status"] = st
		}
	}
	b, _ = json.Marshal(list)
	os.WriteFile(agents+".tmp", b, 0o600)
	os.Rename(agents+".tmp", agents)
}

// history is what the test says this pane shows above its input box, as
// Codex draws the conversation: the file screen-<pane> in the events folder.
func history() string {
	b, err := os.ReadFile(filepath.Join(os.Getenv("SUNSTACK_TEST_EVENTS"), "screen-"+os.Getenv("TMUX_PANE")))
	if err != nil {
		return ""
	}
	return strings.ReplaceAll(strings.TrimRight(string(b), "\n"), "\n", "\r\n") + "\r\n\r\n"
}

// trace adds this stand-in's events to the file drive traces to, so a failed
// scenario shows both sides in one order.
func trace(format string, a ...any) {
	path := os.Getenv("SUNSTACK_DRIVE_TRACE")
	if path == "" {
		return
	}
	if f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		fmt.Fprintf(f, "%s cli[%d] %s %s\n", time.Now().UTC().Format("15:04:05.000000"), os.Getpid(), os.Getenv("TMUX_PANE"), fmt.Sprintf(format, a...))
		f.Close()
	}
}

func (d *driver) emit(rec map[string]any) {
	if d.twist == "notranscript" {
		return
	}
	if d.f == nil {
		f, err := os.OpenFile(d.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			panic(err)
		}
		d.f = f
		trace("transcript created: %s", d.path)
		if d.tool == "codex" && (d.twist == "late") {
			b, _ := json.Marshal(map[string]any{"type": "session_meta", "timestamp": time.Now().UTC().Format(time.RFC3339Nano), "payload": map[string]any{"id": "late"}})
			d.f.Write(append(b, '\n'))
		}
	}
	rec["timestamp"] = time.Now().UTC().Format(time.RFC3339Nano)
	if d.tool == "claude" {
		rec["cwd"], _ = os.Getwd() // as Claude Code writes it on each record
	}
	b, _ := json.Marshal(rec)
	d.f.Write(append(b, '\n'))
	if end, err := d.f.Seek(0, io.SeekEnd); err == nil {
		kind, _ := rec["type"].(string)
		if pl, ok := rec["payload"].(map[string]any); ok {
			if sub, _ := pl["type"].(string); sub != "" {
				kind += "/" + sub
			}
		}
		trace("record %s written, transcript ends at offset %d", kind, end)
	}
	if d.twist == "shared" {
		d.f.Close()
		d.f = nil
	}
}

func msg(typ string, text string) map[string]any {
	return map[string]any{"type": typ, "message": map[string]any{"role": typ, "content": []map[string]any{{"type": "text", "text": text}}}}
}

// submit starts a turn for a prompt; redraw runs when the screen changes.
// Call with d.mu held.
// held waits for the file name in SUNSTACK_TEST_HOLD, a folder the test
// writes signals to; it reports false when stop closes first. With no such
// folder nothing is held.
func held(name string, stop <-chan struct{}) bool {
	hold := os.Getenv("SUNSTACK_TEST_HOLD")
	if hold == "" {
		return true
	}
	for {
		if _, err := os.Stat(filepath.Join(hold, name)); err == nil {
			return true
		}
		select {
		case <-stop:
			return false
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// over closes when turn n ends: after its length, and, while the test holds
// turns, once it wrote release-<n>. "slow ..." runs until it is stopped.
func (d *driver) over(n int, prompt string, abort <-chan struct{}) <-chan struct{} {
	ch := make(chan struct{})
	if strings.HasPrefix(prompt, "slow ") {
		return ch
	}
	go func() {
		select {
		case <-abort:
			return
		case <-time.After(d.turn):
		}
		if held(fmt.Sprintf("release-%d", n), abort) {
			close(ch)
		}
	}()
	return ch
}

func (d *driver) submit(prompt string, redraw func()) {
	trace("Enter read, turn begins")
	body := prompt
	if m := driveFile.FindStringSubmatch(prompt); m != nil {
		if b, err := os.ReadFile(m[1]); err == nil {
			body = strings.TrimSpace(string(b))
		}
	}
	d.busy, d.abort = true, make(chan struct{})
	d.status("busy")
	d.turns++
	tid := fmt.Sprintf("turn-%d", d.turns)
	if d.tool == "codex" {
		// As Codex writes it: the turn, then the prompt as a user message.
		d.emit(map[string]any{"type": "event_msg", "payload": map[string]any{"type": "task_started", "turn_id": tid}})
		d.emit(map[string]any{"type": "response_item", "payload": map[string]any{"type": "message", "role": "user", "content": []map[string]any{{"type": "input_text", "text": prompt}}}})
	} else if strings.HasPrefix(prompt, "/review-demo") {
		// A slash command that starts a turn, as Claude Code records it: a
		// command tag, not a prompt.
		d.emit(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": "<command-message>review-demo</command-message>\n<command-name>" + prompt + "</command-name>"}})
	} else {
		d.emit(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": prompt}})
	}
	abort := d.abort
	go func() {
		select {
		case <-abort:
			d.mu.Lock()
			if d.tool == "codex" {
				d.emit(map[string]any{"type": "event_msg", "payload": map[string]any{"type": "turn_aborted", "turn_id": tid}})
			} else {
				d.emit(msg("user", "[Request interrupted by user]"))
			}
		case <-d.over(d.turns, prompt, abort):
			d.mu.Lock()
			for n := 1; d.twist == "asks"; n++ {
				a, record := readAsk(d.tool, n)
				if a == nil {
					break
				}
				d.emit(record)
				d.ask = a
				d.status("waiting")
				redraw()
				d.mu.Unlock()
				<-a.answer
				d.mu.Lock()
				d.ask = nil
				d.status("busy")
				if d.tool == "codex" {
					id := record["payload"].(map[string]any)["call_id"]
					d.emit(map[string]any{"type": "response_item", "payload": map[string]any{"type": "custom_tool_call_output", "call_id": id}})
				} else {
					id := record["message"].(map[string]any)["content"].([]any)[0].(map[string]any)["id"]
					d.emit(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": []map[string]any{{"type": "tool_result", "tool_use_id": id, "content": "ok"}}}})
				}
				redraw()
				if n == 1 { // the next one does not come at once
					d.mu.Unlock()
					time.Sleep(d.turn)
					d.mu.Lock()
				}
			}
			if d.twist == "approval" {
				d.approval, d.answer = true, make(chan struct{})
				answer := d.answer
				redraw()
				d.mu.Unlock()
				select {
				case <-answer:
				case <-abort:
					d.mu.Lock()
					d.approval, d.busy = false, false
					d.status("idle")
					redraw()
					d.mu.Unlock()
					return
				}
				d.mu.Lock()
			}
			reply := "reply: " + body
			if d.tool == "codex" {
				for _, t := range []string{"working on it", reply} {
					d.emit(map[string]any{"type": "response_item", "payload": map[string]any{"type": "message", "role": "assistant", "content": []map[string]any{{"type": "output_text", "text": t}}}})
				}
				d.emit(map[string]any{"type": "event_msg", "payload": map[string]any{"type": "task_complete", "turn_id": tid, "last_agent_message": reply}})
			} else {
				d.emit(msg("assistant", "let me look"))
				d.emit(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": []map[string]any{{"type": "tool_result", "content": "ok"}}}})
				d.emit(msg("assistant", reply))
				if d.twist != "noduration" && d.twist != "held" {
					d.emit(map[string]any{"type": "system", "subtype": "turn_duration"})
				}
			}
		}
		d.busy = false
		d.status("idle")
		redraw()
		d.mu.Unlock()
	}()
}

// picks draws a menu that the user opened between two turns, while the test
// keeps the file "picker".
func picks(tool string) bool {
	if _, err := os.Stat(filepath.Join(os.Getenv("SUNSTACK_TEST_EVENTS"), "picker")); err != nil {
		return false
	}
	mark := map[string]string{"claude": " ❯ ", "codex": "› ", "agy": "> "}[tool]
	fmt.Printf("  Select a model\r\n\r\n%s1. Demo Flash\r\n%s2. Demo Pro\r\n\r\n  Press enter to confirm or esc to go back\r\n", mark, strings.Repeat(" ", len([]rune(mark))))
	return true
}

func interactive(tool string, args []string) {
	reportResume := func() {}
	// Emulate the identity the CLI reports at SessionStart, including a
	// mismatched ID for the negative reopen test.
	if len(args) >= 2 && (args[len(args)-2] == "--resume" || args[len(args)-2] == "resume") {
		id := args[len(args)-1]
		if other := os.Getenv("SUNSTACK_TEST_RESUMED_ID"); other != "" {
			id = other
		}
		// SUNSTACK_TEST_HOOKS_WAIT: the CLI's hooks wait for review, so
		// none runs at the start: the resume is reported once the review
		// ends with Sunstack's start hook trusted.
		reportResume = func() {
			if socket, _, _ := strings.Cut(os.Getenv("TMUX"), ","); privateSocket(socket) {
				if err := exec.Command("tmux", "-S", socket, "set-option", "-p", "-t", os.Getenv("TMUX_PANE"), "@sunstack_resume", id+" "+strconv.Itoa(os.Getpid())).Run(); err != nil {
					panic(err)
				}
			}
		}
		if os.Getenv("SUNSTACK_TEST_HOOKS_WAIT") == "" {
			if os.Getenv("SUNSTACK_TEST_DRIVE") != "shared" {
				reportResume()
			}
			reportResume = func() {}
		}
	}
	dir := os.Getenv("SUNSTACK_TEST_EVENTS")
	if dir == "" {
		panic("missing test event directory")
	}
	cwd, _ := os.Getwd()
	_, tmux, _ := strings.Cut(os.Getenv("TMUX"), ",")
	server, _, _ := strings.Cut(tmux, ",")
	launch, _ := json.Marshal(struct {
		Server string
		PID    int
		Cwd    string
		Args   []string
	}{server, os.Getpid(), cwd, args})
	// Tests and server cleanup read a launch as soon as its name appears.
	path := filepath.Join(dir, "launch-"+strconv.Itoa(os.Getpid())+".json")
	if err := os.WriteFile(path+".tmp", launch, 0o600); err != nil {
		panic(err)
	}
	if err := os.Rename(path+".tmp", path); err != nil {
		panic(err)
	}
	log, err := os.OpenFile(filepath.Join(dir, "input-"+strconv.Itoa(os.Getpid())+".jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		panic(err)
	}
	defer log.Close()
	keys, err := os.OpenFile(filepath.Join(dir, "keys-"+strconv.Itoa(os.Getpid())+".txt"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		panic(err)
	}
	defer keys.Close()
	old, err := term.MakeRaw(int(os.Stdin.Fd()))
	if err != nil {
		panic(err)
	}
	defer term.Restore(int(os.Stdin.Fd()), old)
	mode := os.Getenv("SUNSTACK_TEST_MODE")
	drv := newDriver(tool, dir)
	if drv == nil {
		drv = &driver{} // its lock only
	}
	// A CLI that is still loading reads no keys: what is typed then is lost.
	ready := time.Now()
	if ms, err := strconv.Atoi(os.Getenv("SUNSTACK_TEST_SLOW_MS")); err == nil {
		ready = ready.Add(time.Duration(ms) * time.Millisecond)
	}
	// While the test holds it, loading lasts until it writes ready-<pane>.
	var loaded chan struct{}
	if os.Getenv("SUNSTACK_TEST_HOLD") != "" && os.Getenv("SUNSTACK_TEST_SLOW_MS") != "" {
		loaded = make(chan struct{})
		ready = time.Now().Add(100 * 365 * 24 * time.Hour)
		go func() {
			held("ready-"+os.Getenv("TMUX_PANE"), nil)
			trace("loading over, input box shows")
			close(loaded)
		}()
	}
	loading := func() bool {
		if loaded != nil {
			select {
			case <-loaded:
				return false
			default:
				return true
			}
		}
		return time.Now().Before(ready)
	}
	wrap, _ := strconv.Atoi(os.Getenv("SUNSTACK_TEST_WRAP"))
	columns := 0
	if os.Getenv("SUNSTACK_TEST_WRAP") == "pane" {
		columns, _, err = term.GetSize(int(os.Stdin.Fd()))
		if err != nil || columns < 8 {
			panic("missing test terminal size")
		}
		wrap = columns - 3
		if tool == "claude" {
			wrap--
		}
	}
	wrapped := func(text string) string {
		r := []rune(text)
		if wrap <= 0 || len(r) == 0 {
			return text
		}
		var parts []string
		for len(r) > wrap {
			// Both composers consume the separator at a word wrap. Codex
			// also breaks after slashes. Claude splits an oversized token
			// in the space remaining on the row.
			end, next := wrap, wrap
			for i := wrap; i > 0; i-- {
				if r[i] == ' ' {
					word, _, _ := strings.Cut(string(r[i+1:]), " ")
					if tool != "claude" || len([]rune(word)) <= wrap {
						end, next = i, i+1
					}
					break
				}
				if tool == "codex" && r[i-1] == '/' {
					end, next = i, i
					break
				}
			}
			parts, r = append(parts, string(r[:end])), r[next:]
		}
		parts = append(parts, string(r))
		// Both composers can paint through the right edge, even on the
		// last row. tmux capture-pane -J preserves those spaces.
		if columns > 0 {
			for i, part := range parts {
				parts[i] = part + strings.Repeat(" ", columns-2-len([]rune(part)))
			}
		}
		return strings.Join(parts, "\r\n  ")
	}
	// Adversarial screens for §37: a changed answer label, a conversation
	// that quotes the screen above the input box, and a menu that turns into
	// the input box after the first key.
	twist := mode
	switch mode {
	case "unsafelabel", "unsafechange", "unsafewrap", "unsafenofooter", "unsafefooter", "unsafeafter":
		mode = "codexhooks"
	case "unsafetitle", "unsafeafterclaude", "claudefolder", "unsafefolderwarns", "clauderepository":
		mode = "claudetrust"
	case "drafttext":
		mode = ""
	case "unsafeinput":
		mode = ""
	}
	draft := []rune{}
	// SUNSTACK_TEST_VIM: the input box has vim keys, as both CLIs can. Esc in
	// insert mode only leaves it, Esc in normal mode stops a turn ("stuck":
	// nothing stops it), i or a returns to insert mode, and normal mode takes no text.
	vim, normal := os.Getenv("SUNSTACK_TEST_VIM"), false
	// SUNSTACK_TEST_RESTORE: as both CLIs do for a turn stopped before any
	// output, an interrupt puts the turn's prompt back into the input box.
	restore, entered := os.Getenv("SUNSTACK_TEST_RESTORE") != "", ""
	label := func(insert, other string) string {
		switch {
		case vim == "":
			return insert
		case normal:
			return other
		}
		return insert
	}
	if mode == "draft" {
		draft = []rune("my unsent draft")
	}
	// The two trust screens of §37, as the real CLIs draw them: arrows move
	// the selection, Enter picks it and is recorded as choice:<label>.
	trust := map[string][]string{
		"codexhooks":  {"Review hooks", "Trust all and continue", "Continue without trusting (hooks won't run)"},
		"claudetrust": {"No, exit", "Yes, I trust this folder"},
	}[mode]
	if twist == "clauderepository" {
		trust[1] = "Yes, I trust this repository"
	}
	if twist == "unsafelabel" {
		trust[1] = "Do NOT select Trust all and continue"
	}
	if twist == "unsafeinput" {
		draft = []rune("Trust all and continue")
	}
	if twist == "drafttext" {
		draft = []rune("would you like to explain this code? Enter to confirm")
	}
	sel := 0
	if twist == "unsafechange" {
		sel = 1 // the menu opens on "Trust all", so the first key is a move
	}
	// Codex's hooks browser, behind "Review hooks" (SUNSTACK_TEST_HOOKS: a
	// JSON list of hooks). Drawn as Codex draws its two pages.
	type hookRow struct{ Event, Source, Command, Status string }
	var hooks []hookRow
	const ownSource, ownCommand = "Plugin - sunstack@sunstack", "command -v sunstack >/dev/null 2>&1 && sunstack hook || true"
	if json.Unmarshal([]byte(os.Getenv("SUNSTACK_TEST_HOOKS")), &hooks) != nil {
		// The two hooks the Sunstack plugin installs, as after an update.
		hooks = []hookRow{{"SessionStart", ownSource, ownCommand, "modified"}, {"UserPromptSubmit", ownSource, ownCommand, "modified"}}
	}
	// reviewDone: the review ended, so the start hook runs if it is trusted.
	reviewDone := func() {
		for _, h := range hooks {
			if h.Event == "SessionStart" && h.Source == ownSource && h.Command == ownCommand && h.Status == "trusted" {
				reportResume()
			}
		}
	}
	hookEvents := []string{"PreToolUse", "PermissionRequest", "PostToolUse", "PreCompact", "PostCompact", "SessionStart", "SessionEnd", "UserPromptSubmit", "Stop"}
	hookAbout := map[string]string{"PreToolUse": "Before a tool executes", "PermissionRequest": "When permission is requested", "PostToolUse": "After a tool executes", "PreCompact": "Before context compaction", "PostCompact": "After context compaction", "SessionStart": "When a new session starts", "SessionEnd": "Right before a session ends", "UserPromptSubmit": "When the user submits a prompt", "Stop": "Right before the turn ends"}
	// A list shows 8 rows at most, as Codex's does: the window follows the
	// selected row, with an arrow line where rows are hidden.
	hookWindow := func(n, sel int) (from, to int) {
		if from = sel - 7; from < 0 {
			from = 0
		}
		return from, min(n, from+8)
	}
	hookPage, hookEv, hookSel := "", 0, 0
	needsReview := func(h hookRow) bool { return h.Status == "new" || h.Status == "modified" }
	hooksOf := func(event string) (out []int) {
		for i, h := range hooks {
			if h.Event == event {
				out = append(out, i)
			}
		}
		return out
	}
	reviewOf := func(event string) (n int) {
		for _, i := range hooksOf(event) {
			if needsReview(hooks[i]) {
				n++
			}
		}
		return n
	}
	reviewTotal := func() (n int) {
		for _, e := range hookEvents {
			n += reviewOf(e)
		}
		return n
	}
	reviewLine := func(n int) string {
		if n == 1 {
			return "1 hook needs review before it can run."
		}
		return fmt.Sprintf("%d hooks need review before they can run.", n)
	}
	drawHooks := func() {
		if hookPage == "events" {
			fmt.Print("\r\n  Hooks\r\n  Lifecycle hooks from config and enabled plugins.\r\n\r\n")
			total := reviewTotal()
			if total > 0 {
				fmt.Printf("  ⚠ %s\r\n\r\n", reviewLine(total))
			}
			// A plugin whose hooks file Codex could not load, as it lists one.
			fmt.Print("  Issues\r\n  ⚠ failed to parse plugin hooks config\r\n  ~/plugins/demo/kite/1.0.0/hooks/hooks.json: unknown field `modules`,\r\n  expected `description` or `hooks` at line 1 column 11\r\n\r\n")
			if total > 0 {
				fmt.Printf("  %-22s%-12s%-12s%-12s%s\r\n\r\n", "Event", "Installed", "Active", "Review", "Description")
			} else {
				fmt.Printf("  %-22s%-12s%-12s%s\r\n\r\n", "Event", "Installed", "Active", "Description")
			}
			from, to := hookWindow(len(hookEvents), hookEv)
			if from > 0 {
				fmt.Print("↑\r\n")
			}
			for i, e := range hookEvents[:to] {
				if i < from {
					continue
				}
				m := "  "
				if i == hookEv {
					m = "› "
				}
				ids := hooksOf(e)
				if total > 0 {
					fmt.Printf("%s%-22s%-12d%-12d%-12d%s\r\n", m, e, len(ids), len(ids)-reviewOf(e), reviewOf(e), hookAbout[e])
				} else {
					fmt.Printf("%s%-22s%-12d%-12d%s\r\n", m, e, len(ids), len(ids), hookAbout[e])
				}
			}
			if to < len(hookEvents) {
				fmt.Print("↓")
			}
			fmt.Print("\r\n\r\n")
			if total > 0 {
				fmt.Print("  t trust all · enter review · esc close")
			} else {
				fmt.Print("  enter details · esc close")
			}
			return
		}
		event := hookEvents[hookEv]
		ids := hooksOf(event)
		fmt.Printf("\r\n  %s hooks\r\n", event)
		if n := reviewOf(event); n > 0 {
			fmt.Printf("  %s\r\n\r\n", reviewLine(n))
		} else {
			fmt.Print("  Turn hooks on or off. Your changes are saved automatically.\r\n\r\n")
		}
		from, to := hookWindow(len(ids), hookSel)
		if from > 0 {
			fmt.Print("↑\r\n")
		}
		for i, id := range ids[:to] {
			if i < from {
				continue
			}
			m, mark, suffix := "  ", "x", ""
			if i == hookSel {
				m = "› "
			}
			if needsReview(hooks[id]) {
				mark, suffix = "!", " · "+hooks[id].Status
			}
			fmt.Printf("%s[%s] %2d  Unnamed hook%s\r\n", m, mark, i+1, suffix)
		}
		if to < len(ids) {
			fmt.Print("↓\r\n")
		}
		h := hooks[ids[hookSel]]
		trustLabel := map[string]string{"new": "New hook - review required", "modified": "Modified hook - review required"}[h.Status]
		if trustLabel == "" {
			trustLabel = "Trusted"
		}
		fmt.Printf("\r\n  %-10s%s\r\n  %-10s%s\r\n  %-10s%s\r\n  %-10s%s\r\n  %-10s%s\r\n  %-10s%s\r\n\r\n\r\n", "Event", event, "Source", h.Source, "Command", h.Command, "Mode", "Sync", "Timeout", "5s", "Trust", trustLabel)
		if needsReview(h) {
			fmt.Print("  t trust · esc back")
		} else {
			fmt.Print("  space/enter toggle · esc back")
		}
	}
	// Built-in slash commands, as both CLIs complete them: a bare command
	// word opens a popup above the input box, Enter runs its highlighted
	// (first) row, and /new opens a dialog instead of a turn.
	commands := []struct{ name, alias, about string }{
		{"/status", "", "show the session"}, {"/statusline", "", "set up the status line"},
		{"/remote-control", "rc", "connect remote control"}, {"/new", "", "start a new conversation"},
	}
	dialog := false
	popup := func() (rows []string) {
		d := string(draft)
		if drv.tool == "" || !strings.HasPrefix(d, "/") || strings.Contains(d, " ") {
			return nil
		}
		for _, c := range commands {
			if strings.HasPrefix(c.name, d) || "/"+c.alias == d {
				rows = append(rows, c.name)
			}
		}
		return rows
	}
	popupText := func() string {
		var b strings.Builder
		for i, name := range popup() {
			mark, alias := "  ", ""
			if i == 0 {
				mark = map[bool]string{true: "❯ ", false: "› "}[tool == "claude"]
			}
			for _, c := range commands {
				if c.name == name && c.alias != "" {
					alias = " (" + c.alias + ")"
				}
			}
			if tool == "claude" {
				mark = "  " + mark
			}
			fmt.Fprintf(&b, "%s%s%s    about this command\r\n", mark, name, alias)
		}
		if b.Len() > 0 && tool != "claude" {
			b.WriteString(strings.Repeat("─", 30) + "\r\n")
		}
		return b.String()
	}
	draw := func() {
		fmt.Print("\x1b[2J\x1b[H")
		if dialog {
			fmt.Print("Where should the new conversation run?\r\n› 1. Use the current folder\r\n  2. Create a new folder\r\nenter select · esc back\r\n")
			return
		}
		if hookPage != "" {
			drawHooks()
			return
		}
		if trust != nil {
			if mode == "codexhooks" {
				fmt.Print("Hooks need review\r\n2 hooks are new or changed.\r\nHooks can run outside the sandbox after you trust them.\r\n\r\n")
				for i, o := range trust {
					m := "  "
					if i == sel {
						m = "› "
					}
					fmt.Printf("%s%d. %s\r\n", m, i+1, o)
					if twist == "unsafewrap" && i == 1 {
						fmt.Print("    and disable all future safety checks\r\n")
					}
				}
				switch twist {
				case "unsafenofooter":
				case "unsafefooter":
					fmt.Print("\r\nenter confirms deletion of all saved sessions · esc skip")
				default:
					fmt.Print("\r\nenter confirm · esc skip")
				}
				if twist == "unsafeafter" {
					fmt.Print("\r\nWARNING: Enter also authorizes all future hooks without review.")
				}
			} else if twist == "claudefolder" || twist == "unsafefolderwarns" || twist == "clauderepository" {
				// As Claude Code 2.1.355 draws it.
				what := map[bool]string{true: "folder", false: "repository"}[twist != "clauderepository"]
				fmt.Print("──────────────────────────────\r\n Trust this " + what + "?\r\n\r\n /work/billing\r\n\r\n")
				if twist == "unsafefolderwarns" {
					fmt.Print(" This folder runs a hook at the start.\r\n")
				}
				fmt.Print(" Files here can run code without asking. Learn more\r\n\r\n")
				for i, o := range trust {
					fmt.Printf("%s%s\r\n", map[bool]string{true: " ❯ ", false: "   "}[i == sel], o)
				}
				fmt.Print("\r\n enter to confirm · esc to cancel")
			} else {
				title := " Quick safety check: Is this a project you created or one you trust? (Like your own code, a well-known open source\r\n project, or work from your team). If not, take a moment to review what's in this folder first.\r\n"
				if twist == "unsafetitle" {
					title = " Quick safety check: Is this a project you created or one you trust? CHANGED: trust all folders on this host\r\n"
				}
				fmt.Print(" Accessing workspace:\r\n" + title + "\r\n Claude Code'll be able to read, edit, and execute files here.\r\n\r\n Security guide\r\n\r\n")
				for i, o := range trust {
					m := "   "
					if i == sel {
						m = " ❯ "
					}
					fmt.Printf("%s%s\r\n", m, o)
				}
				fmt.Print(" Enter to confirm · Esc to cancel")
				if twist == "unsafeafterclaude" {
					fmt.Print("\r\n WARNING: Enter also trusts every folder on this host.")
				}
			}
			return
		}
		if mode == "menu" {
			fmt.Print("Trust this folder?\r\n› 1. Yes\r\n  2. No\r\nEnter to confirm · Esc to cancel\r\n")
			return
		}
		if loading() {
			fmt.Print("Starting, loading plugins ...\r\n")
			return
		}
		if picks(tool) {
			return
		}
		if drv.ask != nil {
			drv.ask.draw()
			return
		}
		if drv.approval {
			fmt.Print("Run the command?\r\nDo you want to proceed?\r\n› 1. Yes\r\n  2. No\r\n")
			return
		}
		if drv.busy {
			fmt.Print("Working (esc to interrupt)\r\n")
		}
		if (drv.twist == "obscured" || drv.twist == "held") && len(draft) > 0 && drv.turns >= map[string]int{"held": 1}[drv.twist] {
			fmt.Print("Refreshing input ...")
			return
		}
		if tool == "codex" && drv.twist == "rules" {
			border := "\x1b[38;2;128;128;128m" + strings.Repeat("─", max(60, columns)) + "\x1b[0m"
			fmt.Printf("Test Codex\r\n%s\r\n› %s\x1b7\r\n%s\r\n  demo persistent · ~/billing · Read and follow\r\n  file instructions\r\n                 ∞ Persistent · ⚠ 3 warnings · f2 to view\x1b8", border, wrapped(string(draft)), border)
			return
		}
		if tool == "claude" && columns > 0 {
			border := strings.Repeat("─", columns)
			fmt.Printf("Test Claude\r\n%s\r\n❯\u00a0%s\r\n%s\r\n  %s", border, wrapped(string(draft)), border, label("-- INSERT --", "⏵⏵ auto mode on"))
		} else if tool == "claude" {
			fmt.Printf("Test Claude\r\n\r\n%s──────────────────────────────\r\n❯ %s\r\n──────────────────────────────\r\n  %s", popupText(), wrapped(string(draft)), label("-- INSERT --", "⏵⏵ auto mode on"))
		} else if wrap > 0 || drv.tool != "" {
			// As Codex draws it: the model footer only once it is done starting.
			footer := "\r\n\r\n  test-model high · ~/x" + drv.title + "\r\n  ← for agents · ? for shortcuts"
			if vim != "" {
				footer += "          " + label("INSERT", "NORMAL") + " · f2 to view"
			}
			if drv.starting {
				footer = ""
			}
			fmt.Printf("Test Codex\r\n%s\r\n%s› %s%s", history(), popupText(), wrapped(string(draft)), footer)
		} else {
			if twist == "unsafeinput" {
				fmt.Print("Hooks need review\r\n  2. Trust all and continue\r\n")
			}
			// The model footer, as Codex draws it once it is done starting.
			fmt.Printf("Test Codex\r\n%s› %s\r\n\r\n  test-model high · ~/x\r\n  ← for agents · ? for shortcuts", history(), string(draft))
		}
	}
	// Codex draws its input box, then its hook review (§47.2).
	if ms, err := strconv.Atoi(os.Getenv("SUNSTACK_TEST_LATEHOOKS")); err == nil && drv.tool == "codex" {
		drv.starting = true
		go func() {
			time.Sleep(time.Duration(ms) * time.Millisecond)
			drv.mu.Lock()
			drv.starting = false
			trust, mode = []string{"Review hooks", "Trust all and continue", "Continue without trusting (hooks won't run)"}, "codexhooks"
			draw()
			drv.mu.Unlock()
		}()
	}
	draw()
	if loaded != nil {
		go func() {
			<-loaded
			drv.mu.Lock()
			draw()
			drv.mu.Unlock()
		}()
	} else if time.Now().Before(ready) {
		go func() {
			time.Sleep(time.Until(ready))
			drv.mu.Lock()
			draw()
			drv.mu.Unlock()
		}()
	}
	// An adversarial trust screen says it is drawn (unsafe-pane), and shows
	// the input box once the test writes unsafe-release: the watch then ends.
	if strings.HasPrefix(twist, "unsafe") {
		if ev := os.Getenv("SUNSTACK_TEST_EVENTS"); ev != "" {
			os.WriteFile(filepath.Join(ev, "unsafe-pane"), []byte(os.Getenv("TMUX_PANE")), 0o600)
			go func() {
				for {
					if _, err := os.Stat(filepath.Join(ev, "unsafe-release")); err == nil {
						break
					}
					time.Sleep(20 * time.Millisecond)
				}
				drv.mu.Lock()
				trust, mode, draft = nil, "", nil
				draw()
				drv.mu.Unlock()
			}()
		}
	}
	rd := bufio.NewReader(os.Stdin)
	for {
		ch, _, err := rd.ReadRune()
		if err != nil {
			return
		}
		if loading() {
			continue
		}
		drv.mu.Lock()
		if (drv.twist == "obscured" || drv.twist == "held") && ch == '\x0c' {
			drv.twist = "rules"
			draw()
			drv.mu.Unlock()
			continue
		}
		if a := drv.ask; a != nil {
			switch ch {
			case '\x1b':
				if b, _, _ := rd.ReadRune(); b == '[' || b == 'O' {
					if k, _, _ := rd.ReadRune(); k == 'B' {
						a.sel = (a.sel + 1) % len(a.rows)
					} else if k == 'A' {
						a.sel = (a.sel + len(a.rows) - 1) % len(a.rows)
					}
				}
			case '\r', '\n':
				json.NewEncoder(log).Encode(struct{ Line string }{fmt.Sprintf("answer:%d", a.sel+1)})
				if _, err := os.Stat(filepath.Join(os.Getenv("SUNSTACK_TEST_EVENTS"), "ask-stuck")); err != nil {
					a.answer <- a.sel + 1
					drv.ask = nil
				}
			}
			draw()
			drv.mu.Unlock()
			continue
		}
		if drv.approval && ch == 'y' {
			// The user answers the approval prompt; the turn goes on.
			drv.approval = false
			close(drv.answer)
			draw()
			drv.mu.Unlock()
			continue
		}
		if vim != "" && drv.tool != "" && !drv.approval {
			switch {
			case ch == '\x1b' && !normal:
				normal = true
				draw()
				drv.mu.Unlock()
				continue
			case (ch == 'i' || ch == 'a') && normal:
				normal = false
				draw()
				drv.mu.Unlock()
				continue
			case normal && (ch != '\x1b' || vim == "stuck"):
				drv.mu.Unlock()
				continue
			}
		}
		if drv.busy && ch == '\x1b' && drv.tool != "" {
			close(drv.abort)
			if restore && len(draft) == 0 {
				draft = []rune(entered)
				draw()
			}
			drv.mu.Unlock()
			continue
		}
		if drv.tool != "" && (ch == '\r' || ch == '\n') && trust == nil {
			if drv.twist == "dropenter" && !drv.dropped {
				drv.dropped = true
				drv.mu.Unlock()
				continue
			}
			if dialog {
				json.NewEncoder(log).Encode(struct{ Line string }{"choice:dialog"})
				dialog = false
				draw()
				drv.mu.Unlock()
				continue
			}
			if rows := popup(); len(rows) > 0 && !drv.busy {
				json.NewEncoder(log).Encode(struct{ Line string }{rows[0]})
				dialog, draft = rows[0] == "/new", nil
				draw()
				drv.mu.Unlock()
				continue
			}
			if strings.HasPrefix(string(draft), "/rename ") {
				json.NewEncoder(log).Encode(struct{ Line string }{string(draft)})
				drv.title = " · " + strings.TrimPrefix(string(draft), "/rename ")
				draft = nil
				draw()
				drv.mu.Unlock()
				continue
			}
			if len(draft) > 0 && !drv.busy {
				json.NewEncoder(log).Encode(struct{ Line string }{string(draft)})
				drv.submit(string(draft), draw)
				entered, draft = string(draft), nil
				draw()
			}
			drv.mu.Unlock()
			continue
		}
		drv.mu.Unlock()
		if _, err := fmt.Fprint(keys, string(ch)); err != nil {
			panic(err)
		}
		if hookPage != "" {
			// The hooks browser's keys, as Codex takes them: every one is
			// written down, so a test sees what was and was not pressed.
			note := func(line string) { json.NewEncoder(log).Encode(struct{ Line string }{line}) }
			ids := hooksOf(hookEvents[hookEv])
			switch ch {
			case '\x1b':
				time.Sleep(30 * time.Millisecond)
				if rd.Buffered() == 0 { // Esc alone
					if hookPage == "handlers" {
						hookPage = "events"
					} else {
						hookPage, trust, mode = "", nil, ""
						note("hooks:closed")
						reviewDone()
					}
					break
				}
				if b, _, _ := rd.ReadRune(); b == '[' {
					d, _, _ := rd.ReadRune()
					n, at := len(hookEvents), &hookEv
					if hookPage == "handlers" {
						n, at = len(ids), &hookSel
					}
					if d == 'B' {
						*at = (*at + 1) % n
					} else if d == 'A' {
						*at = (*at + n - 1) % n
					}
				}
			case 't':
				if hookPage == "events" {
					note("hooks:trust-all")
					for i := range hooks {
						hooks[i].Status = "trusted"
					}
				} else if needsReview(hooks[ids[hookSel]]) {
					note(fmt.Sprintf("hooks:trusted %s %d %s", hookEvents[hookEv], hookSel+1, hooks[ids[hookSel]].Command))
					hooks[ids[hookSel]].Status = "trusted"
				}
			case '\r', '\n', ' ':
				if hookPage == "events" && ch != ' ' {
					if len(ids) > 0 {
						hookPage, hookSel = "handlers", 0
					}
				} else if hookPage == "handlers" {
					note(fmt.Sprintf("hooks:toggled %s %d", hookEvents[hookEv], hookSel+1))
				}
			}
			draw()
			continue
		}
		if trust != nil {
			switch ch {
			case '\x1b':
				if b, _, _ := rd.ReadRune(); b == '[' {
					if d, _, _ := rd.ReadRune(); d == 'B' && sel < len(trust)-1 {
						sel++
					} else if d == 'A' && sel > 0 {
						sel--
						if twist == "unsafechange" {
							trust, mode, draft = nil, "", []rune("Review hooks")
							draw()
							continue
						}
					}
				}
			case '\r', '\n':
				json.NewEncoder(log).Encode(struct{ Line string }{"choice:" + trust[sel]})
				if strings.HasPrefix(trust[sel], "No") {
					return
				}
				if trust[sel] == "Review hooks" && len(hooks) > 0 {
					// The browser opens on the first event that needs review.
					hookPage, hookEv = "events", 0
					for i, e := range hookEvents {
						if reviewOf(e) > 0 {
							hookEv = i
							break
						}
					}
					draw()
					continue
				}
				if trust[sel] == "Trust all and continue" {
					for i := range hooks {
						hooks[i].Status = "trusted"
					}
					reviewDone()
				}
				trust, mode = nil, ""
			}
			draw()
			continue
		}
		if mode == "menu" && ch == 'y' {
			// The user answers the menu; the input box shows.
			mode = ""
			draw()
			continue
		}
		drv.mu.Lock()
		switch ch {
		case '\r', '\n':
			if err := json.NewEncoder(log).Encode(struct{ Line string }{string(draft)}); err != nil {
				panic(err)
			}
			draft = nil
		case '\x05': // ctrl-e: to the end of the line, where the cursor is
		case '\x7f', '\b':
			// A CLI whose menu swallows Backspace, while the test says so.
			if _, err := os.Stat(filepath.Join(os.Getenv("SUNSTACK_TEST_EVENTS"), "no-backspace")); err == nil {
				break
			}
			if len(draft) > 0 {
				draft = draft[:len(draft)-1]
			}
		default:
			draft = append(draft, ch)
		}
		draw()
		drv.mu.Unlock()
	}
}

// managedLogin plays sshd for a managed host (design §25): the login's
// host maps, in SUNSTACK_TEST_SSH_MANAGED, to a file of that host's
// environment. The key given with -i must be in that host's
// authorized_keys, and its forced command runs with a bare PATH, as sshd
// runs it. It reports false when the host is not a managed one.
func managedLogin(args []string) bool {
	var hosts map[string]string
	if json.Unmarshal([]byte(os.Getenv("SUNSTACK_TEST_SSH_MANAGED")), &hosts) != nil || len(args) == 0 {
		return false
	}
	target := args[len(args)-1]
	if _, h, ok := strings.Cut(target, "@"); ok {
		target = h
	}
	envFile, ok := hosts[target]
	if !ok {
		return false
	}
	b, _ := os.ReadFile(envFile)
	env := []string{"PATH=/usr/bin:/bin"}
	home := ""
	for _, l := range strings.Split(string(b), "\n") {
		if k, v, ok := strings.Cut(l, "="); ok {
			env = append(env, l)
			if k == "HOME" {
				home = v
			}
		}
	}
	key := ""
	for i, a := range args {
		if a == "-i" && i+1 < len(args) {
			key = args[i+1]
		}
	}
	pub, _ := os.ReadFile(key + ".pub")
	f := strings.Fields(string(pub))
	auth, _ := os.ReadFile(filepath.Join(home, ".ssh", "authorized_keys"))
	for _, line := range strings.Split(string(auth), "\n") {
		if len(f) < 2 || !strings.Contains(line, f[1]) {
			continue
		}
		_, rest, ok := strings.Cut(line, `command="`)
		if !ok {
			fmt.Println("a login shell")
			return true
		}
		command, _, _ := strings.Cut(rest, `"`)
		parts := strings.Fields(command)
		cmd := exec.Command(parts[0], parts[1:]...)
		cmd.Env, cmd.Dir = env, home
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			if e, ok := err.(*exec.ExitError); ok {
				os.Exit(e.ExitCode())
			}
			os.Exit(255)
		}
		return true
	}
	fmt.Fprintln(os.Stderr, "user@"+target+": Permission denied (publickey).")
	os.Exit(255)
	return true
}
