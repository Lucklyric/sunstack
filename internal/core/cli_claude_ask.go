package core

import (
	"bytes"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// How Claude Code asks, as version 2.1.355 draws it.

var claudeAsks = &cliAsks{read: claudeAskShown, waits: claudeCallsWaiting}

var (
	claudeAskHead   = map[string]string{"Bash command": "command", "Create file": "create", "Edit file": "edit"}
	claudeAskTitles = map[string]*regexp.Regexp{
		"command": regexp.MustCompile(`^Do you want to proceed\?$`),
		"create":  regexp.MustCompile(`^Do you want to create .+\?$`),
		"edit":    regexp.MustCompile(`^Do you want to make this edit to .+\?$`),
	}
	// Which keys it names depends on the choice that is selected.
	claudeAskFooter  = regexp.MustCompile(`^(tab to amend · )?(ctrl\+x r to report unwanted prompt · )?esc to cancel$`)
	claudePickFooter = "↑/↓ to navigate · enter to select · esc to cancel"
	claudePickText   = "Type something else"
)

func claudeChoiceKind(s string) string {
	switch {
	case s == "Yes":
		return "yes"
	case strings.HasPrefix(s, "Yes, and "):
		return "keeps"
	case s == "No":
		return "no"
	}
	return ""
}

func ruleOf(l, r string) bool {
	t := strings.TrimSpace(l)
	return len(t) > 3*len(r) && strings.Trim(t, r) == ""
}

func claudeAskShown(lines []string) (a *Ask, shown askCall, ok bool) {
	start, end, texts, selected, ok := readChoices(lines, "❯")
	if !ok {
		return nil, shown, false
	}
	top := start - 1
	for top >= 0 && !ruleOf(lines[top], "─") {
		top--
	}
	if top < 0 {
		return nil, shown, false
	}
	block, footer := lines[top+1:start], after(lines[end:])
	if footer == claudePickFooter {
		return claudePickShown(block, texts, selected)
	}
	if !claudeAskFooter.MatchString(footer) {
		return nil, shown, false
	}
	// Its head and what is beside it, the call between two dashed rules, and
	// the question.
	var rules []int
	for i, l := range block {
		if ruleOf(l, "╌") {
			rules = append(rules, i)
		}
	}
	if len(rules) != 2 {
		return nil, shown, false
	}
	var head, tail []string
	for _, l := range block[:rules[0]] {
		if t := strings.TrimSpace(l); t != "" {
			head = append(head, t)
		}
	}
	for _, l := range block[rules[1]+1:] {
		if t := strings.TrimSpace(l); t != "" {
			tail = append(tail, t)
		}
	}
	asks := slices.IndexFunc(tail, func(l string) bool { return strings.HasPrefix(l, "Do you want to ") })
	if len(head) == 0 || asks < 0 {
		return nil, shown, false
	}
	kind := claudeAskHead[head[0]]
	a = &Ask{Kind: kind, Title: strings.Join(tail[asks:], " "), Notes: tail[:asks:asks], selected: selected}
	if kind == "" || !claudeAskTitles[kind].MatchString(a.Title) {
		return nil, shown, false
	}
	if a.Choices, ok = kinds(texts, claudeChoiceKind); !ok {
		return nil, shown, false
	}
	shown.kind = kind
	body := block[rules[0]+1 : rules[1]]
	if kind == "command" {
		a.Notes = append(append([]string{}, head[1:]...), a.Notes...)
		for _, l := range body {
			shown.about += strings.TrimPrefix(strings.TrimSpace(l), "│") + "\n"
		}
		return a, shown, true
	}
	shown.file = strings.Join(head[1:], "")
	shown.added, shown.removed = numberedLines(body, kind == "create")
	return a, shown, true
}

var claudeFileLine = regexp.MustCompile(`^\s*(\d+) (.?)(.*)$`)

// numberedLines reads a file or a change: each line has its number, and in a
// change a sign. A line of the file that wraps goes on without them. The
// lines around a change belong to both sides.
func numberedLines(lines []string, whole bool) (added, removed string) {
	last, sign := 0, " "
	for _, l := range lines {
		text := strings.TrimSpace(l)
		if m := claudeFileLine.FindStringSubmatch(l); m != nil {
			if n, _ := strconv.Atoi(m[1]); last == 0 || n == last+1 || !whole && n >= 1 && n <= last+1 {
				last, text = n, m[2]+m[3]
				if sign = " "; !whole && (m[2] == "+" || m[2] == "-") {
					sign, text = m[2], m[3]
				}
			}
		}
		if sign != "-" {
			added += text + "\n"
		}
		if sign != "+" && !whole {
			removed += text + "\n"
		}
	}
	return added, removed
}

func claudePickShown(block []string, texts [][]string, selected int) (a *Ask, shown askCall, ok bool) {
	var said []string
	for _, l := range block {
		if t := strings.TrimSpace(l); t != "" {
			said = append(said, t)
		}
	}
	if len(said) < 2 || !strings.HasPrefix(said[0], "Ask · ") {
		return nil, shown, false
	}
	a = &Ask{Kind: "choice", Title: strings.Join(said[1:], " "), selected: selected}
	shown.kind, shown.question = "choice", a.Title
	for i, t := range texts {
		if i == len(texts)-1 {
			if len(t) != 1 || t[0] != claudePickText {
				return nil, shown, false
			}
			a.Choices = append(a.Choices, AskChoice{Text: t[0], Kind: "text"})
			break
		}
		a.Choices = append(a.Choices, AskChoice{Text: t[0], Note: strings.Join(t[1:], " "), Kind: "pick"})
		shown.labels = append(shown.labels, t[0])
	}
	return a, shown, true
}

func claudeCallsWaiting(record []byte) (calls []askCall, sure bool) {
	for l := range bytes.Lines(record) {
		if !bytes.Contains(l, []byte(`"tool_use`)) && !bytes.Contains(l, []byte(`"tool_result"`)) {
			continue
		}
		var e struct {
			Message struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		var parts []struct {
			Type, ID, Name string
			Of             string `json:"tool_use_id"`
			Input          struct {
				Command string `json:"command"`
				File    string `json:"file_path"`
				Content string `json:"content"`
				Old     string `json:"old_string"`
				New     string `json:"new_string"`
				All     bool   `json:"replace_all"`
				Outside bool   `json:"dangerouslyDisableSandbox"`
				Ask     []struct {
					Question string `json:"question"`
					Many     bool   `json:"multiSelect"`
					Options  []struct{ Label string }
				} `json:"questions"`
			}
		}
		if json.Unmarshal(l, &e) != nil || json.Unmarshal(e.Message.Content, &parts) != nil {
			continue // a line of another kind: the call is then not found
		}
		for _, p := range parts {
			if p.Type == "tool_result" {
				calls = slices.DeleteFunc(calls, func(c askCall) bool { return c.id == p.Of })
			}
			if p.Type != "tool_use" || p.ID == "" {
				continue
			}
			c, in := askCall{id: p.ID}, p.Input
			switch {
			case p.Name == "Bash" && !in.Outside:
				c.kind, c.about = "command", in.Command
			case p.Name == "Write":
				c.kind, c.about, c.file, c.added = "create", in.File, in.File, in.Content
			case p.Name == "Edit" && !in.All:
				c.kind, c.about, c.file, c.added, c.removed, c.context = "edit", in.File, in.File, in.New, in.Old, true
			case p.Name == "AskUserQuestion" && len(in.Ask) == 1 && !in.Ask[0].Many:
				c.kind, c.question = "choice", in.Ask[0].Question
				for _, o := range in.Ask[0].Options {
					c.labels = append(c.labels, o.Label)
				}
			}
			calls = append(calls, c)
		}
	}
	return calls, true
}
