package core

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// How Codex asks, as version 0.180.0 draws it.

var codexAsks = &cliAsks{read: codexAskShown, waits: codexCallsWaiting}

const (
	codexRunTitle  = "Would you like to run the following command?"
	codexEditTitle = "Would you like to make the following edits?"
	codexAskFooter = "Press enter to confirm or esc to cancel"
)

// Each choice ends with its key. One that is cut off has none.
var (
	codexKey    = regexp.MustCompile(`^(.*) \((y|p|a|esc)\)$`)
	codexEdited = regexp.MustCompile(`^• (?:Added|Edited) (\S.*) \(\+(\d+) -(\d+)\)$`)
	codexLineNo = regexp.MustCompile(`^\s+\d+ ([-+ ])(.*)$`)
)

func codexChoiceKind(s string) string {
	switch {
	case s == "Yes, proceed":
		return "yes"
	case strings.HasPrefix(s, "Yes, and don't ask again for "):
		return "keeps"
	case s == "No, and tell Codex what to do differently":
		return "no"
	}
	return ""
}

func codexAskShown(lines []string) (a *Ask, shown askCall, ok bool) {
	start, end, texts, selected, ok := readChoices(lines, "›")
	if !ok || after(lines[end:]) != codexAskFooter {
		return nil, shown, false
	}
	for _, t := range texts {
		m := codexKey.FindStringSubmatch(strings.Join(t, " "))
		if m == nil {
			return nil, shown, false
		}
		copy(t, []string{m[1]})
	}
	for i, t := range texts {
		texts[i] = t[:1]
	}
	a = &Ask{selected: selected}
	if a.Choices, ok = kinds(texts, codexChoiceKind); !ok {
		return nil, shown, false
	}
	top := start - 1
	for top >= 0 && strings.TrimSpace(lines[top]) != codexRunTitle && strings.TrimSpace(lines[top]) != codexEditTitle {
		top--
	}
	if top < 0 {
		return nil, shown, false
	}
	a.Title = strings.TrimSpace(lines[top])
	// Parts, each with its name, that can wrap.
	part, parts := "", map[string]string{}
	for _, l := range lines[top+1 : start] {
		t := strings.TrimSpace(l)
		if part != "$" { // the command is the last, and can have any text
			for _, name := range []string{"Environment: ", "Reason: ", "Description: ", "Destination:", "$ "} {
				if rest, is := strings.CutPrefix(t+" ", name); is {
					part, t = strings.TrimSpace(name), strings.TrimSpace(rest)
					break
				}
			}
		}
		if part == "" && t != "" {
			return nil, shown, false
		}
		parts[part] += t + "\n"
	}
	if why := after([]string{parts["Reason:"]}); why != "" {
		a.Notes = append(a.Notes, why)
	}
	if a.Title == codexRunTitle {
		a.Kind, shown.kind, shown.about = "command", "command", parts["$"]
		return a, shown, true
	}
	// The change is above the question, with how many lines it has.
	head := top - 1
	for head >= 0 && !strings.HasPrefix(lines[head], "• ") {
		head--
	}
	if head < 0 {
		return nil, shown, false
	}
	m := codexEdited.FindStringSubmatch(strings.TrimSpace(lines[head]))
	if m == nil || filepath.Base(m[1]) != filepath.Base(squeeze(parts["Destination:"])) {
		return nil, shown, false
	}
	shown.file = m[1]
	n, sign := map[string]int{}, " "
	for _, l := range lines[head+1 : top] {
		t := strings.TrimSpace(l)
		if t == "+ Show details" {
			break
		}
		if x := codexLineNo.FindStringSubmatch(l); x != nil {
			sign, t = x[1], x[2]
			n[sign]++
		}
		switch sign {
		case "+":
			shown.added += t + "\n"
		case "-":
			shown.removed += t + "\n"
		}
	}
	if strconv.Itoa(n["+"]) != m[2] || strconv.Itoa(n["-"]) != m[3] {
		return nil, shown, false // not all of it shows
	}
	a.Kind, shown.kind = "edit", "edit"
	return a, shown, true
}

// Codex calls its tools from a line of script. Only the two plain forms are
// read, from their start to their end: what else a script does would not be
// seen.
var (
	codexRunCall  = regexp.MustCompile(`^text\(await tools\.exec_command\(\{cmd:("(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*')((?:,(?:sandbox_permissions|justification|workdir|yield_time_ms|max_output_tokens):(?:"(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'|\d+))*)\}\)\);?\s*$`)
	codexEditCall = regexp.MustCompile(`^text\(await tools\.apply_patch\(("(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*')\)\);?\s*$`)
)

var codexWorkdir = regexp.MustCompile(`,workdir:("(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*')`)

// scriptText is the text of a quoted string, when its escapes are the ones
// that JSON has too.
func scriptText(q string) (s string, ok bool) {
	if q[0] == '\'' {
		var b strings.Builder
		in := q[1 : len(q)-1]
		for i := 0; i < len(in); i++ {
			switch {
			case in[i] == '\\' && i+1 < len(in) && in[i+1] == '\'':
				b.WriteByte('\'')
				i++
			case in[i] == '\\' && i+1 < len(in):
				b.WriteString(in[i : i+2])
				i++
			case in[i] == '"':
				b.WriteString(`\"`)
			default:
				b.WriteByte(in[i])
			}
		}
		q = `"` + b.String() + `"`
	}
	return s, json.Unmarshal([]byte(q), &s) == nil
}

func codexCallsWaiting(record []byte) (calls []askCall, sure bool) {
	for l := range bytes.Lines(record) {
		if !bytes.Contains(l, []byte(`"call_id"`)) {
			continue
		}
		var e struct {
			Type    string
			Payload struct {
				Type, Name, Input string
				ID                string `json:"call_id"`
			}
		}
		if json.Unmarshal(l, &e) != nil || e.Type != "response_item" {
			continue
		}
		p := e.Payload
		if strings.HasSuffix(p.Type, "_call_output") {
			calls = slices.DeleteFunc(calls, func(c askCall) bool { return c.id == p.ID })
			continue
		}
		if !strings.HasSuffix(p.Type, "_call") {
			continue
		}
		c := askCall{id: p.ID}
		if p.Type == "custom_tool_call" && p.Name == "exec" {
			if m := codexRunCall.FindStringSubmatch(p.Input); m != nil {
				if s, ok := scriptText(m[1]); ok {
					c.kind, c.about = "command", s
					if w := codexWorkdir.FindStringSubmatch(m[2]); w != nil {
						if c.folder, ok = scriptText(w[1]); !ok {
							c.kind = ""
						}
					}
				}
			} else if m := codexEditCall.FindStringSubmatch(p.Input); m != nil {
				if s, ok := scriptText(m[1]); ok {
					patchCall(&c, s)
				}
			}
		}
		calls = append(calls, c)
	}
	return calls, true
}

// patchCall reads a patch of one file.
func patchCall(c *askCall, patch string) {
	lines := strings.Split(strings.TrimSpace(patch), "\n")
	if len(lines) < 3 || lines[0] != "*** Begin Patch" || lines[len(lines)-1] != "*** End Patch" {
		return
	}
	file, ok := strings.CutPrefix(lines[1], "*** Add File: ")
	if !ok {
		if file, ok = strings.CutPrefix(lines[1], "*** Update File: "); !ok {
			return
		}
	}
	var added, removed string
	for _, l := range lines[2 : len(lines)-1] {
		switch {
		case strings.HasPrefix(l, "***"):
			return // another file, or a new name
		case strings.HasPrefix(l, "+"):
			added += l[1:] + "\n"
		case strings.HasPrefix(l, "-"):
			removed += l[1:] + "\n"
		}
	}
	c.kind, c.about, c.file, c.added, c.removed = "edit", file, file, added, removed
}
