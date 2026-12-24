package core

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
)

// How agy asks, as version 1.6.3 draws it.

var agyAsks = &cliAsks{read: agyAskShown, waits: agyCallsWaiting}

var (
	agyAskHead   = map[string]string{"Command": "command", "Create file": "create", "Pending edit": "edit", "Question": "choice"}
	agyAskTitles = map[string]string{"command": "Run this command?", "create": "Allow creation of this file?", "edit": "Accept this file edit?"}
	agyAskFooter = map[string]*regexp.Regexp{
		"command": regexp.MustCompile(`^↑/↓ Navigate · tab Amend · ctrl\+g edit/expand command esc to cancel( |$)`),
		"create":  regexp.MustCompile(`^↑/↓ Navigate · f full diff esc to cancel( |$)`),
		"edit":    regexp.MustCompile(`^↑/↓ Navigate · f full diff esc to cancel( |$)`),
		"choice":  regexp.MustCompile(`^↑/↓ Navigate · enter Select · esc Skip esc to cancel( |$)`),
	}
	agyFileHead = regexp.MustCompile(`^(/.*?)(?:  \+\d+(?: -\d+)?| {2}-\d+)?$`)
	agyFileLine = regexp.MustCompile(`^\s*\d+  ([-+ ])  (.*)$`)
)

const (
	agyRunLead  = "Requesting permission for:"
	agyEditHint = "shift+tab to auto-approve file edits"
	agyOneOfOne = "Question 1/1: " // with more, the screen shows one at a time
	agyPickText = "Write-in..."
)

func agyChoiceKind(s string) string {
	switch {
	case s == "Yes, run command", s == "Yes, allow creation", s == "Yes, accept this change":
		return "yes"
	case strings.HasPrefix(s, "Yes, and always allow "):
		return "keeps"
	case s == "No, cancel", s == "No, deny creation", s == "No, reject this change":
		return "no"
	}
	return ""
}

func agyAskShown(lines []string) (a *Ask, shown askCall, ok bool) {
	// A choice that wraps goes on at the start of the next line.
	lines = append([]string{}, lines...)
	for i, in := 0, false; i < len(lines); i++ {
		switch {
		case askOption.MatchString(strings.Replace(lines[i], ">", "›", 1)):
			in = true
		case strings.TrimSpace(lines[i]) == "":
			in = false
		case in:
			lines[i] = "     " + strings.TrimSpace(lines[i])
		}
		if strings.HasPrefix(lines[i], "> ") {
			lines[i] = "›" + lines[i][1:]
		}
	}
	start, end, texts, selected, ok := readChoices(lines, "›")
	if !ok {
		return nil, shown, false
	}
	top := start - 1
	for top >= 0 && !agyRule(lines[top]) {
		top--
	}
	if top < 1 {
		return nil, shown, false
	}
	kind := agyAskHead[strings.TrimSpace(lines[top-1])]
	if kind == "" || !agyAskFooter[kind].MatchString(after(lines[end:])) {
		return nil, shown, false
	}
	var body []string
	for _, l := range lines[top+1 : start] {
		if strings.TrimSpace(l) != "" {
			body = append(body, l)
		}
	}
	a, shown.kind = &Ask{Kind: kind, selected: selected}, kind
	if kind == "choice" {
		title := after(body)
		if !strings.HasPrefix(title, agyOneOfOne) {
			return nil, shown, false
		}
		a.Title = strings.TrimPrefix(title, agyOneOfOne)
		shown.question = a.Title
		for i, t := range texts {
			c := AskChoice{Text: strings.Join(t, " "), Kind: "pick"}
			if i == len(texts)-1 {
				if c.Text != agyPickText {
					return nil, shown, false
				}
				c.Kind = "text"
			} else {
				shown.labels = append(shown.labels, c.Text)
			}
			a.Choices = append(a.Choices, c)
		}
		return a, shown, true
	}
	if a.Choices, ok = kinds(texts, agyChoiceKind); !ok || len(body) < 3 || strings.TrimSpace(body[len(body)-1]) != agyAskTitles[kind] {
		return nil, shown, false
	}
	a.Title, body = agyAskTitles[kind], body[:len(body)-1]
	if kind == "command" {
		if strings.TrimSpace(body[0]) != agyRunLead {
			return nil, shown, false
		}
		shown.about = strings.Join(body[1:], "\n")
		return a, shown, true
	}
	m := agyFileHead.FindStringSubmatch(strings.TrimRight(body[0], " "))
	if m == nil {
		return nil, shown, false
	}
	// A path that is as long as the row is cut off there.
	shown.file, shown.fileCut = m[1], len([]rune(m[1])) >= len([]rune(strings.TrimSpace(lines[top])))
	sign := ""
	for _, l := range body[1:] {
		t := strings.TrimSpace(l)
		if x := agyFileLine.FindStringSubmatch(l); x != nil {
			sign, t = x[1], x[2]
		} else if strings.HasPrefix(l, "Reason: ") {
			a.Notes, sign = append(a.Notes, strings.TrimPrefix(t, "Reason: ")), "note"
			continue
		} else if t == agyEditHint {
			continue
		}
		switch sign {
		case "note":
			a.Notes[0] += " " + t
		case "+":
			shown.added += t + "\n"
		case "-":
			shown.removed += t + "\n"
		case " ":
			shown.added += t + "\n"
			shown.removed += t + "\n"
		default:
			return nil, shown, false
		}
	}
	return a, shown, true
}

// agyCallsWaiting: the calls of the last answer of the model, when nothing
// came back for it yet. A call has no ID, so the step it is in names it. With
// several calls in one step it is not known which of them came back.
func agyCallsWaiting(record []byte) (calls []askCall, sure bool) {
	for l := range bytes.Lines(record) {
		var e struct {
			agyLine
			Calls []struct {
				Name string
				Args map[string]string
			} `json:"tool_calls"`
		}
		if json.Unmarshal(l, &e) != nil {
			calls = nil // a line that is not understood
			continue
		}
		if e.Source != "SYSTEM" || e.Type == "CHECKPOINT" {
			calls = nil
		}
		if e.Type != agyReply || len(e.Calls) != 1 || e.Step == nil {
			continue
		}
		c, in := askCall{id: "step " + strconv.Itoa(*e.Step)}, e.Calls[0]
		// Each argument is JSON of its own. One that is not text is not known.
		known := true
		text := func(name string) (s string) {
			known = known && json.Unmarshal([]byte(in.Args[name]), &s) == nil
			return s
		}
		only := func(names ...string) {
			for name := range in.Args {
				ok := false
				for _, n := range names {
					ok = ok || n == name
				}
				known = known && ok
			}
		}
		switch in.Name {
		case "run_command":
			c.kind, c.about = "command", text("CommandLine")
			only("CommandLine", "WaitMsBeforeAsync", "toolSummary")
		case "write_file":
			c.kind, c.file, c.added = "create", text("Path"), text("Content")
			c.about = c.file
			only("Path", "Content", "Overwrite", "toolSummary")
		case "edit_file":
			c.kind, c.file, c.added, c.removed, c.context = "edit", text("Path"), text("Replacement"), text("Target"), true
			c.about = c.file
			only("Path", "Replacement", "Target", "toolSummary")
		case "ask_question":
			var qs []struct {
				Question string
				Options  []string
				Many     bool `json:"is_multi_select"`
			}
			if json.Unmarshal([]byte(in.Args["questions"]), &qs) == nil && len(qs) == 1 && !qs[0].Many {
				c.kind, c.question, c.labels = "choice", qs[0].Question, qs[0].Options
			}
		}
		if !known {
			c.kind = ""
		}
		calls = append(calls, c)
	}
	return calls, true
}
