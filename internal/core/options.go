package core

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ReplyOption is one of the things that a reply lets the user choose from.
// Text is all that is shown of it, and the draft it becomes.
type ReplyOption struct {
	Text        string `json:"text"`
	Recommended bool   `json:"recommended,omitempty"`
}

// A wrong option is worse than none: each rule here says no when in doubt. The
// reply has to end with one short list, and one of these has to be so:
//   - the line before the list asks the user to choose;
//   - the line after it does nothing but that, and the list has numbers or
//     follows a line that names choices ("Two ways:");
//   - one item of a list with numbers is marked as recommended, and a question
//     is right before or after the list.
//
// A question alone is none of them, since a plan ends with one too ("Shall I
// go ahead?"), and so is a list of facts before "I can do X or Y. Which one?".
const (
	mostOptions = 5   // a longer list is a report more often than a choice
	longOption  = 160 // characters
	askLine     = 300 // characters of a line that asks
)

var (
	// An item: 1. or A) or (1), Option A: in English or Chinese, or a dash.
	markRe = regexp.MustCompile(`^ *(?:[-*+] +)?(?:\*\*)?(?:[(\x{ff08}]([1-9A-E])[)\x{ff09}]|([1-9A-E])(?:\*\*)?(?:[.):](?:\*\*)? |[\x{3001}\x{ff0e}\x{ff1a}])|((?i:option) [1-9A-E]|(?:\x{65b9}\x{6848}|\x{9009}\x{9879}) ?[1-9A-E\x{4e00}\x{4e8c}\x{4e09}\x{56db}\x{4e94}])(?:\*\*)? ?[.):\x{ff1a}\x{3001}](?:\*\*)?) *(\S.*)$`)
	dashRe = regexp.MustCompile(`^ *[-*+] +(\S.*)$`)

	// The name of an item is its bold start, or what stands before a dash.
	boldRe  = regexp.MustCompile(`^\*\*([^*]+)(?:[:\x{ff1a}]\*\*|\*\*\s*(?:$|[:\x{ff1a},\x{ff0c}.\x{3002};(\x{ff08}–—-]))`)
	asideRe = regexp.MustCompile(` +[–—] +|——`)
	linkRe  = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	inkRe   = regexp.MustCompile("\\*\\*|`")

	// (recommended) in or after an item, and a sentence that names one.
	bestRe   = regexp.MustCompile(`(?i) *[*_]*[(\[\x{ff08}\x{3010}](?:recommended|my recommendation|\x{63a8}\x{8350}|\x{5efa}\x{8bae})[)\]\x{ff09}\x{3011}][*_]*| *(?:[–—,\x{ff0c}-]|<-|←) *[*_]*(?:recommended|\x{63a8}\x{8350})[*_]*[.\x{3002}]?$`)
	adviceRe = regexp.MustCompile(`(?i)^(?:i(?:'d| would)? (?:recommend|suggest|go with|pick|start with)|my (?:recommendation|suggestion|pick)(?: is|:)|recommend(?:ed|ation):|\x{6211}?(?:\x{63a8}\x{8350}|\x{5efa}\x{8bae})[:\x{ff1a}]?\x{5148}?(?:\x{9009}\x{62e9}?|\x{7528}|\x{505a}|\x{8d70})?) *(?:option |number |#|\x{65b9}\x{6848}|\x{9009}\x{9879}|\x{7b2c})? *\(?([1-9A-E\x{4e00}\x{4e8c}\x{4e09}\x{56db}\x{4e94}])\)?(?: *[\x{4e2a}\x{79cd}\x{9879}])?(?:$|[ ]*[.,;:!()–—\x{3002}\x{ff0c}\x{ff1b}\x{ff1a}\x{ff01}\x{ff08}\x{ff09}]| +(?:because|since|as|for|first)\b)`)

	// grantRe is the answer to a grant request: only the user types that.
	grantRe = regexp.MustCompile(`(?i)(?:\b(?:reply|answer|type|say)\b|\x{56de}\x{590d}|\x{8f93}\x{5165}).*\bgrant\b`)

	sentenceRe = regexp.MustCompile(`([.?!]) +|([\x{3002}\x{ff1f}\x{ff01}]) *`)

	// askRe is a sentence before a list that asks the user to choose from it.
	askRe = regexp.MustCompile(`(?i)^(?:(?:so|ok|okay|and|now|then|or|please|just|you can)[, ]+)*(?:` + strings.Join([]string{
		`(?:which|what|how)\b.*\b(?:should i|(?:would|do) you (?:like|want|prefer|rather)|you'd (?:like|prefer|rather))\b.*[?:]`,
		`which\b.*\bshould we\b.*[?:]`,
		`which (?:one|option|way|direction|path|approach)[?:]`,
		`(?:would you like|do you want|want) me to:`,
		`(?:if you(?:'d)? (?:want|like|prefer)|next),? (?:next,? )?i (?:can|could)(?: do)?(?: (?:one|any) of (?:these|the following))?(?: next)?:`,
		`(?:do you want|would you like|want|should i|shall i)\b.*\b(?:one|any) of (?:these|them)\b.*[?:]`,
		`(?:choose|pick|select)(?: (?:one|an option|a number|between|from (?:these|the following))\b.*)?[:.]`,
		`(?:tell me|let me know|say) which(?: (?:one|option))?(?: you(?:'d| would)? (?:want|like|prefer))?(?:,? and i(?:'ll| will)\b.*)?[:.]`,
		`(?:reply|answer) with (?:a|the) (?:number|letter)\b.*[:.]`,
		`your (?:options|choices)(?: are| now| from here)?:`,
	}, "|") + `)$`)
	// The same in Chinese: please choose; which one do you want, or shall I
	// take; which is to be chosen; which is better; what shall I do next;
	// shall I (or: you can choose, or: next I can), with a colon.
	askZhRe = regexp.MustCompile(strings.Join([]string{
		`^\x{8bf7}[\x{60a8}\x{4f60}]?(?:\x{9009}\x{62e9}|\x{9009}|\x{6311})(?:\x{4e00}[\x{4e2a}\x{79cd}\x{9879}\x{6761}])?[:\x{ff1a}\x{3002}]$`,
		`(?:[\x{4f60}\x{60a8}\x{8981}\x{9009}\x{6311}\x{60f3}]|\x{5e0c}\x{671b}|\x{503e}\x{5411}|\x{559c}\x{6b22}|\x{8ba9}\x{6211}|\x{6211}[\x{5148}\x{8be5}\x{6765}\x{505a}\x{8d70}\x{9009}\x{7528}\x{6309}]|\x{5e94}\x{8be5})[^\x{3002}\x{ff1f}?]{0,12}\x{54ea}\x{4e00}?[\x{4e2a}\x{79cd}\x{9879}\x{6761}\x{8fb9}\x{6b65}].*[\x{ff1f}?\x{ff1a}:]$`,
		`^\x{54ea}\x{4e00}?[\x{4e2a}\x{79cd}\x{9879}\x{6761}](?:\x{65b9}\x{6848}|\x{9009}\x{9879}|\x{65b9}\x{5411})?[\x{66f4}\x{6bd4}\x{8f83}]*(?:\x{597d}|\x{5408}\x{9002})[\x{ff1f}?]$`,
		`(?:[\x{4f60}\x{60a8}\x{60f3}]|\x{8ba9}\x{6211}|\x{8981}\x{6211}|\x{6211}\x{8be5})[^\x{3002}\x{ff1f}?]{0,8}[\x{505a}\x{5e72}]\x{4ec0}\x{4e48}[\x{ff1f}?]$`,
		`(?:\x{8981}\x{4e0d}\x{8981}|\x{9700}\x{8981}|\x{60f3}\x{8ba9}|\x{53ef}\x{4ee5}\x{8ba9}|\x{63a5}\x{4e0b}\x{6765}|\x{4e0b}\x{4e00}\x{6b65})\x{6211}(?:\x{53ef}\x{4ee5}|\x{80fd})?[:\x{ff1a}]$`,
		`[\x{4f60}\x{60a8}]\x{53ef}\x{4ee5}\x{9009}\x{62e9}?[:\x{ff1a}]$`,
	}, "|"))
	// notRe is a question about the list, and no choice from it: which of these
	// to change, to skip or to remove, or which one failed.
	notRe = regexp.MustCompile(`(?i)\b(?:changed?|skip|remove|drop|wrong|missing|fail(?:ed|s)?|each)\b|\x{6bcf}[\x{4e00}\x{4e2a}\x{9879}]|\x{77e5}\x{9053}|\x{6539}|\x{8df3}\x{8fc7}|\x{5220}|\x{53bb}\x{6389}|\x{4e0d}\x{5bf9}|\x{6f0f}`)

	// pickRe is a sentence after a list that does nothing but ask which one.
	// With a word more it can ask for something else ("which service?"), or
	// for the first step of a plan ("which first?").
	pickRe = regexp.MustCompile(`(?i)^(?:(?:so|ok|okay|and|now|then|please|just)[, ]+)*(?:` + strings.Join([]string{
		`which(?: of (?:these|them|the two))?(?: (?:one|option|way|direction|path|approach))?(?: (?:do|would) you (?:want|like|prefer|rather)(?: to (?:go|take|do))?| (?:do|would) you (?:want|like) me to (?:do|take|use|apply|go with)| should i (?:do|take|use|apply|pick|go with))?\?`,
		`(?:do you want|would you (?:like|prefer)|shall i|should i)(?: (?:to )?(?:go with|take|do|use))? (?:option )?[1-9A-E],? or (?:option )?[1-9A-E]\?`,
		`(?:choose|pick|select) (?:one|an option|a number)\.?`,
		`(?:tell me|let me know|say) which(?: (?:one|option))?(?: you(?:'d| would)? (?:want|like|prefer))?(?:,? and i(?:'ll| will)\b.*)?\.?`,
		`(?:reply|answer) with (?:a|the) (?:number|letter)\.?`,
	}, "|") + `)$`)
	pickZhRe = regexp.MustCompile(`^(?:\x{8bf7}?\x{544a}\x{8bc9}\x{6211})?[\x{4f60}\x{60a8}]?(?:\x{66f4}?\x{503e}\x{5411}\x{4e8e}?|\x{66f4}?\x{559c}\x{6b22}|\x{60f3}\x{8981}?|\x{8981}|\x{5e0c}\x{671b})?(?:\x{8ba9}?\x{6211})?[\x{9009}\x{505a}\x{7528}\x{8d70}\x{6311}\x{8981}]?\x{54ea}\x{4e00}?[\x{4e2a}\x{79cd}\x{9879}\x{6761}](?:\x{65b9}\x{6848}|\x{9009}\x{9879}|\x{529e}\x{6cd5}|\x{65b9}\x{5f0f})?(?:\x{5c31}\x{884c}|\x{5373}\x{53ef}|\x{5462})?[\x{ff1f}?\x{3002}]?$|^\x{8bf7}[\x{60a8}\x{4f60}]?\x{9009}\x{62e9}?(?:\x{4e00}[\x{4e2a}\x{79cd}\x{9879}])?[\x{3002}]?$|^(?:\x{8bf7})?\x{56de}\x{590d}(?:\x{6570}\x{5b57}|\x{7f16}\x{53f7}|\x{5e8f}\x{53f7}|\x{5b57}\x{6bcd})(?:\x{5c31}\x{884c}|\x{5373}\x{53ef})?[\x{3002}]?$`)

	// choicesRe is a line before a list that names it as choices.
	choicesRe = regexp.MustCompile(`(?i)\b(?:options|choices|ways|alternatives)\b[^.?!]*:$|(?:\x{9009}\x{62e9}|\x{9009}\x{9879}|\x{65b9}\x{6848}|\x{529e}\x{6cd5}|\x{65b9}\x{5f0f}|\x{505a}\x{6cd5})[^\x{3002}\x{ff1f}\x{ff01}]*[\x{ff1a}:]$|\x{53ef}\x{4ee5}\x{9009}[\x{ff1a}:]$`)
)

// OptionsOf are the options that a conversation ends with, for every CLI.
func OptionsOf(turns []ChatTurn) []ReplyOption {
	if len(turns) == 0 || turns[len(turns)-1].Role != "assistant" {
		return nil
	}
	var lines []string
	fences := 0
	for _, l := range strings.Split(turns[len(turns)-1].Text, "\n") {
		if l = strings.TrimRight(visible(l), " "); l == "" {
			continue
		}
		if t := strings.TrimSpace(l); strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			fences++
		}
		lines = append(lines, l)
	}
	if fences%2 == 1 { // it ends in a block of code
		return nil
	}

	// After the list: at most two lines.
	inList := func(l string) bool { return l[0] == ' ' || markRe.MatchString(l) || dashRe.MatchString(l) }
	end := len(lines)
	for end > 0 && !inList(lines[end-1]) {
		end--
	}
	start := end
	for start > 0 && inList(lines[start-1]) {
		start--
	}
	if start == end || len(lines)-end > 2 {
		return nil
	}
	before := said{best: -1}
	if start > 0 {
		before = read(lines[start-1])
	}
	after := said{best: -1, only: true}
	for _, l := range lines[end:] {
		s := read(l)
		after.pick, after.asks, after.only = after.pick || s.pick, s.asks && s.clear, after.only && s.only
		after.best = max(after.best, s.best)
	}

	var out []ReplyOption
	first, marked := "", 0
	deep := indentOf(lines[start])
	for _, l := range lines[start:end] {
		if indentOf(l) > deep+1 { // it explains the option above
			continue
		}
		label, mark, text := itemOf(l)
		if len(out) == 0 {
			first = mark
		}
		text, yes := nameOf(text)
		switch {
		case text == "", len(out) == mostOptions,
			(mark == "") != (first == ""), mark != "" && place(mark) != len(out),
			grantRe.MatchString(l),
			strings.HasSuffix(text, "?"), strings.HasSuffix(text, "\uff1f"), // questions to answer
			mark == "" && strings.ContainsRune("/!#@&$", rune(text[0])): // a CLI takes it as a command
			return nil
		}
		if yes {
			marked++
		}
		out = append(out, ReplyOption{strings.TrimSpace(label + " " + text), yes})
	}
	numbers := first != ""
	switch {
	case len(out) < 2:
		return nil
	case numbers && marked == 1 && (after.asks || after.only && before.asks):
	case !after.only:
		return nil
	case before.choose:
	case after.pick && (numbers || before.choices):
	default:
		return nil
	}
	if best := max(before.best, after.best); best >= 0 && best < len(out) && !out[best].Recommended {
		out[best].Recommended = true
		marked++
	}
	if marked > 1 { // it does not say which
		for i := range out {
			out[i].Recommended = false
		}
	}
	return out
}

func indentOf(l string) int { return len(l) - len(strings.TrimLeft(l, " ")) }

// itemOf gives an item's label as it is written, its number or letter, and
// its text.
func itemOf(l string) (label, mark, text string) {
	if m := markRe.FindStringSubmatch(l); m != nil {
		text = m[4]
		if strings.Count(l[:len(l)-len(text)], "**")%2 == 1 { // "**1. Release** now"
			text = "**" + text
		}
		if m[3] != "" {
			r, _ := utf8.DecodeLastRuneInString(m[3])
			return m[3] + ":", string(r), text
		}
		return m[1] + m[2] + ".", m[1] + m[2], text
	}
	if m := dashRe.FindStringSubmatch(l); m != nil {
		return "", "", m[1]
	}
	return "", "", ""
}

// place is where a number or a letter stands: 0 for 1, for A and for a
// Chinese one.
func place(mark string) int {
	for _, all := range []string{"12345", "ABCDE", "\u4e00\u4e8c\u4e09\u56db\u4e94"} {
		if i := slices.Index([]rune(all), []rune(strings.ToUpper(mark))[0]); i >= 0 {
			return i
		}
	}
	return -1
}

// said is what a line beside a list says.
type said struct {
	choose  bool // before the list: choose from it
	choices bool // before it: these are choices
	asks    bool // it ends with a question
	clear   bool // that is all it says, or it asks which one
	pick    bool // after the list: which one?
	only    bool // it says nothing but that, or which one is best
	best    int  // the place of the one it recommends, or -1
}

func read(l string) (s said) {
	l = strings.Trim(strings.ReplaceAll(inkRe.ReplaceAllString(l, ""), "’", "'"), "#>*_ ")
	s.best = -1
	var rest []string
	for _, x := range strings.Split(strings.TrimSpace(sentenceRe.ReplaceAllString(l, "$1$2\n")), "\n") {
		if m := adviceRe.FindStringSubmatch(x); m != nil {
			s.best = place(m[1])
		} else if x != "" {
			rest = append(rest, x)
		}
	}
	s.only = true
	for _, x := range rest {
		pick := pickRe.MatchString(x) || pickZhRe.MatchString(x)
		s.pick, s.only = s.pick || pick, s.only && pick
	}
	if len(rest) == 0 {
		return s
	}
	last := rest[len(rest)-1]
	s.asks = strings.HasSuffix(last, "?") || strings.HasSuffix(last, "\uff1f")
	s.clear = len(rest) == 1 || pickRe.MatchString(last) || pickZhRe.MatchString(last)
	if utf8.RuneCountInString(l) <= askLine {
		s.choose = (askRe.MatchString(last) || askZhRe.MatchString(last)) && !notRe.MatchString(last)
		s.choices = choicesRe.MatchString(last)
	}
	return s
}

// nameOf is what an item is called, and whether it says that it is the
// recommended one.
func nameOf(text string) (name string, best bool) {
	if m := bestRe.FindStringIndex(text); m != nil {
		best = true
		mid := ""
		if strings.Count(text[m[0]:m[1]], "**")%2 == 1 { // "**Release (recommended)** now"
			mid = "**"
		}
		text = strings.TrimSpace(text[:m[0]] + mid + text[m[1]:])
	}
	if m := boldRe.FindStringSubmatch(text); m != nil {
		text = m[1]
	} else {
		text = asideRe.Split(text, 2)[0]
	}
	text = strings.Join(strings.Fields(inkRe.ReplaceAllString(linkRe.ReplaceAllString(text, "$1"), "")), " ")
	text = strings.TrimRight(text, ":\uff1a;\uff1b,\uff0c ")
	if r := []rune(text); len(r) > longOption {
		text = strings.TrimSpace(string(r[:longOption-1])) + "…"
	}
	return text, best
}

// visible is a line without what a reader does not see: control characters,
// and marks of direction, of no width and of nothing at all.
func visible(l string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r) && r != '\r':
			return ' '
		case r == utf8.RuneError, r == '\u2800', unicode.In(r, unicode.C, unicode.Zl, unicode.Zp, unicode.Variation_Selector, unicode.Other_Default_Ignorable_Code_Point):
			return -1
		}
		return r
	}, strings.ReplaceAll(l, "\t", "    "))
}
