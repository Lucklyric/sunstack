package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/term"
)

// agyPlays is agy as version 1.6.3 was seen to behave: an input box between
// two rules, a last line that says whether it works, a conversation that
// begins with the first prompt or /rename, whose lock it holds open, and a
// record with no line for the end of a turn or for a stopped one. A prompt
// "slow ..." runs until Esc. The files ask-agy-<n> of the events folder are
// its questions, as for the other stand-ins.
type agyPlays struct {
	sync.Mutex
	home, id, title string
	lock            *os.File
	step            int
	draft           []rune
	busy            bool
	said            []string // the conversation as drawn
	stop            chan struct{}
	ask             *shownAsk
	asked           int
}

func agyInteractive(args []string) {
	old, err := term.MakeRaw(int(os.Stdin.Fd()))
	if err != nil {
		panic(err)
	}
	defer term.Restore(int(os.Stdin.Fd()), old)
	h, _ := os.UserHomeDir()
	p := &agyPlays{home: filepath.Join(h, ".gemini", "antigravity-cli")}
	events := os.Getenv("SUNSTACK_TEST_EVENTS")
	cwd, _ := os.Getwd()
	launch, _ := json.Marshal(map[string]any{"PID": os.Getpid(), "Cwd": cwd, "Args": args})
	os.WriteFile(filepath.Join(events, "launch-"+strconv.Itoa(os.Getpid())+".json"), launch, 0o600)
	first := ""
	for i, a := range args {
		if i+1 < len(args) && a == "--conversation" {
			p.open(args[i+1])
		}
		if i+1 < len(args) && a == "--prompt-interactive" {
			first = args[i+1]
		}
	}
	p.Lock()
	if first != "" {
		p.submit(first)
	}
	p.draw()
	p.Unlock()
	buf := make([]byte, 4096)
	for {
		n, err := os.Stdin.Read(buf)
		if err != nil {
			return
		}
		p.Lock()
		p.keys(string(buf[:n]))
		p.draw()
		p.Unlock()
	}
}

// agyListed prints the stand-ins that run, as ps lists the real ones.
func agyListed() {
	fmt.Println("1 ?? Sat Oct 24 14:58:22 2026 /usr/bin/agy") // no terminal: a server
	files, _ := filepath.Glob(filepath.Join(os.Getenv("SUNSTACK_TEST_EVENTS"), "launch-*.json"))
	for _, f := range files {
		pid := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(f), "launch-"), ".json")
		out, err := exec.Command(os.Getenv("SUNSTACK_TEST_REAL_PS"), "-o", "tty=", "-p", pid).Output()
		if tty := strings.TrimSpace(string(out)); err == nil && tty != "" {
			fmt.Println(pid, tty, "Sat Oct 24 14:58:22 2026 /usr/bin/agy")
		}
	}
}

func (p *agyPlays) open(id string) {
	if p.lock != nil {
		p.lock.Close()
	}
	p.id = id
	path := filepath.Join(p.home, "presence", id+".lock")
	os.MkdirAll(filepath.Dir(path), 0o755)
	p.lock, _ = os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	b, _ := os.ReadFile(p.record())
	p.step = strings.Count(string(b), "\n")
	os.WriteFile(filepath.Join(os.Getenv("SUNSTACK_TEST_EVENTS"), "held-"+strconv.Itoa(os.Getpid())), []byte(path), 0o600)
}

func (p *agyPlays) begin() {
	if p.id == "" {
		p.open(fmt.Sprintf("00000000-0000-4000-8000-%012d", os.Getpid()))
	}
}

func (p *agyPlays) record() string {
	return filepath.Join(p.home, "brain", p.id, ".system_generated", "logs", "transcript.jsonl")
}

func (p *agyPlays) emit(rec map[string]any) {
	os.MkdirAll(filepath.Dir(p.record()), 0o755)
	f, err := os.OpenFile(p.record(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		panic(err)
	}
	defer f.Close()
	rec["step_index"], rec["created_at"], rec["status"] = p.step, time.Now().UTC().Format("2006-01-02T15:04:05Z"), "DONE"
	p.step++
	b, _ := json.Marshal(rec)
	f.Write(append(b, '\n'))
}

func (p *agyPlays) keys(in string) {
	for in != "" {
		switch {
		case strings.HasPrefix(in, "\x1b[A"), strings.HasPrefix(in, "\x1b[B"), strings.HasPrefix(in, "\x1bOA"), strings.HasPrefix(in, "\x1bOB"):
			if a := p.ask; a != nil && in[2] == 'A' {
				a.sel = max(a.sel-1, 0)
			} else if a != nil {
				a.sel = min(a.sel+1, len(a.rows)-1)
			}
			in = in[3:]
			continue
		case in[0] == '\x1b':
			if p.busy && p.ask == nil {
				close(p.stop)
			}
		case in[0] == '\r' && p.ask != nil:
			p.note(fmt.Sprintf("answer:%d", p.ask.sel+1))
			p.ask.answer <- p.ask.sel
		case in[0] == '\r' && len(p.draft) > 0 && !p.busy:
			line := string(p.draft)
			p.draft = nil
			if title, ok := strings.CutPrefix(line, "/rename "); ok {
				p.begin()
				os.MkdirAll(filepath.Join(p.home, "annotations"), 0o755)
				os.WriteFile(filepath.Join(p.home, "annotations", p.id+".pbtxt"), []byte("title:"+strconv.Quote(title)), 0o600)
				p.said = append(p.said, "> /rename", "  ⎿  Conversation renamed to: "+title)
			} else {
				p.submit(line)
			}
		case in[0] == 0x15:
			p.draft = nil
		case in[0] == 0x7f && len(p.draft) > 0:
			p.draft = p.draft[:len(p.draft)-1]
		case in[0] >= ' ' && p.ask == nil:
			r := []rune(in)[0]
			p.draft = append(p.draft, r)
			in = in[len(string(r)):]
			continue
		}
		in = in[1:]
	}
}

// note keeps what was entered, for the test to read.
func (p *agyPlays) note(line string) {
	f, err := os.OpenFile(filepath.Join(os.Getenv("SUNSTACK_TEST_EVENTS"), "input-"+strconv.Itoa(os.Getpid())+".jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		panic(err)
	}
	defer f.Close()
	json.NewEncoder(f).Encode(struct{ Line string }{line})
}

func (p *agyPlays) submit(prompt string) {
	p.note(prompt)
	p.begin()
	cwd, _ := os.Getwd()
	line, _ := json.Marshal(map[string]string{"display": prompt, "workspace": cwd, "conversationId": p.id})
	if f, err := os.OpenFile(filepath.Join(p.home, "history.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
		f.Write(append(line, '\n'))
		f.Close()
	}
	p.emit(map[string]any{"source": "USER_EXPLICIT", "type": "USER_INPUT", "content": "<USER_REQUEST>\n" + prompt + "\n</USER_REQUEST>\n<ADDITIONAL_METADATA>\nThe current local time is noon.\n</ADDITIONAL_METADATA>"})
	p.said = append(p.said, strings.Repeat("─", 60), "> "+prompt)
	p.busy, p.stop = true, make(chan struct{})
	stop, body := p.stop, prompt
	if m := driveFile.FindStringSubmatch(prompt); m != nil {
		b, _ := os.ReadFile(m[1])
		body = strings.TrimSpace(string(b))
	}
	go func() {
		wait := 300 * time.Millisecond
		if strings.HasPrefix(body, "slow") {
			wait = time.Hour
		}
		select {
		case <-stop:
			p.Lock()
			p.said = append(p.said, "  ⎿  Interrupted · What should Antigravity CLI do instead?")
		case <-time.After(wait):
			p.Lock()
			p.emit(map[string]any{"source": "MODEL", "type": "PLANNER_RESPONSE", "content": "let me look", "tool_calls": []any{map[string]any{"name": "list_dir", "args": map[string]string{}}}})
			p.emit(map[string]any{"source": "MODEL", "type": "GENERIC", "content": "ok"})
			for {
				a, record := readAsk("agy", p.asked+1)
				if a == nil {
					break
				}
				p.asked++
				delete(record, "step_index")
				p.emit(record)
				p.ask = a
				p.draw()
				p.Unlock()
				<-a.answer
				p.Lock()
				p.ask = nil
				p.emit(map[string]any{"source": "MODEL", "type": "GENERIC", "content": "ok"})
			}
			p.emit(map[string]any{"source": "MODEL", "type": "PLANNER_RESPONSE", "content": "reply: " + body})
			p.said = append(p.said, "  reply: "+strings.ReplaceAll(body, "\n", "\r\n  "))
		}
		p.busy = false
		p.draw()
		p.Unlock()
	}()
}

func (p *agyPlays) draw() {
	fmt.Print("\x1b[2J\x1b[H")
	if picks("agy") {
		return
	}
	if p.ask != nil {
		p.ask.draw()
		return
	}
	w, _, err := term.GetSize(int(os.Stdin.Fd()))
	if err != nil || w < 10 {
		w = 80
	}
	rule := strings.Repeat("─", w)
	fmt.Print("Antigravity CLI 1.6.3\r\n\r\n" + strings.Join(p.said, "\r\n") + "\r\n" + rule + "\r\n")
	text, row, col := string(p.draft), 0, 0
	if text == "" {
		fmt.Print("\x1b[94m>\x1b[39m \x1b7\x1b[90mAuto mode: edits & safe commands auto-approved (shift+tab to cycle)\x1b[39m")
	} else {
		fmt.Print("\x1b[94m>\x1b[39m ")
		for _, word := range strings.SplitAfter(text, " ") {
			if n := len([]rune(word)); col > 0 && col+n > w-4 {
				fmt.Print("\r\n  ")
				row, col = row+1, 0
			}
			fmt.Print(word)
			col += len([]rune(word))
		}
		fmt.Print("\x1b7")
	}
	foot := "? for shortcuts"
	switch {
	case p.busy:
		foot = "esc to cancel"
	case text != "":
		foot = ""
	}
	fmt.Printf("\r\n%s\r\n%-20sauto · Demo Flash · high\x1b8", rule, foot)
}
