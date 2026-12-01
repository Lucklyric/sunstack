// docsgen writes docs/index.html, Sunstack's docs page, from the sources that
// ship: the CLI's full help, each skill's SKILL.md and the README. Nothing in
// the page is written by hand, so it is only as old as the code. CI and
// release.sh run it and fail when the committed page differs.
//
//	go run ./scripts/docsgen [-out docs/index.html]
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"html"
	"html/template"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
)

type entry struct {
	ID   string
	Cmd  string
	Sig  string
	Desc string
	Text string // lowercase, for the search box
}

type group struct {
	ID      string
	Title   string // before any "(...)"
	Note    string // what the parentheses said
	Entries []entry
}

type skill struct {
	Name    string
	Summary string
	Body    template.HTML
	Text    string
}

type page struct {
	Version  string
	Intro    template.HTML
	Overview template.HTML
	Groups   []group
	Skills   []skill
	Footer   string
}

func main() {
	out := flag.String("out", "docs/index.html", "where to write the page")
	flag.Parse()
	if err := run(*out); err != nil {
		fmt.Fprintln(os.Stderr, "docsgen:", err)
		os.Exit(1)
	}
}

func run(out string) error {
	help, err := exec.Command("go", "run", "./cmd/sunstack", "help", "all").Output()
	if err != nil {
		return fmt.Errorf("sunstack help all: %v", err)
	}
	var p page
	if p.Version, err = version(); err != nil {
		return err
	}
	intro, groups, footer := parseHelp(string(help))
	p.Intro = template.HTML("<p>" + html.EscapeString(intro) + "</p>")
	p.Groups, p.Footer = groups, footer
	readme, err := os.ReadFile("README.md")
	if err != nil {
		return err
	}
	p.Overview = markdown(dropSection(dropTitle(string(readme)), "Commands and skills"))
	if p.Skills, err = skills("plugins/sunstack/skills"); err != nil {
		return err
	}
	var b bytes.Buffer
	if err := tmpl.Execute(&b, p); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	return os.WriteFile(out, b.Bytes(), 0o644)
}

func version() (string, error) {
	b, err := os.ReadFile("plugins/sunstack/.claude-plugin/plugin.json")
	if err != nil {
		return "", err
	}
	var m struct{ Version string }
	if err := json.Unmarshal(b, &m); err != nil {
		return "", err
	}
	return m.Version, nil
}

var gap = regexp.MustCompile(` {2,}`)

// parseHelp splits `sunstack help all` into its intro, its groups of
// commands and the closing line. A command starts at "  sunstack "; its
// signature may wrap onto lines indented less than the description column,
// and its description is what follows a run of two or more spaces.
func parseHelp(help string) (string, []group, string) {
	var intro, footer []string
	var groups []group
	var cur *entry
	flush := func() {
		if cur != nil && len(groups) > 0 {
			g := &groups[len(groups)-1]
			cur.Sig, cur.Desc = strings.TrimSpace(cur.Sig), strings.TrimSpace(cur.Desc)
			cur.Text = strings.ToLower(cur.Sig + " " + cur.Desc)
			g.Entries = append(g.Entries, *cur)
		}
		cur = nil
	}
	seen := map[string]int{}
	for _, l := range strings.Split(strings.TrimRight(help, "\n"), "\n") {
		indent := len(l) - len(strings.TrimLeft(l, " "))
		t := strings.TrimSpace(l)
		switch {
		case t == "":
			flush()
		case indent == 0 && strings.HasSuffix(t, ":"):
			flush()
			title, note, _ := strings.Cut(strings.TrimSuffix(t, ":"), " (")
			title = strings.TrimSpace(title)
			groups = append(groups, group{ID: "g-" + slug(title), Title: title, Note: strings.TrimSuffix(note, ")")})
		case indent == 0:
			flush()
			if len(groups) == 0 {
				if !strings.HasPrefix(t, "sunstack —") {
					intro = append(intro, t)
				}
			} else {
				footer = append(footer, t)
			}
		case strings.HasPrefix(l, "  sunstack "):
			flush()
			sig, desc := split(t)
			cmd := strings.Fields(sig)[1]
			if i := strings.IndexAny(cmd, "|["); i > 0 {
				cmd = cmd[:i]
			}
			seen[cmd]++
			id := "c-" + slug(cmd)
			if seen[cmd] > 1 {
				id = fmt.Sprintf("%s-%d", id, seen[cmd])
			}
			cur = &entry{ID: id, Cmd: cmd, Sig: sig, Desc: desc}
		case cur != nil && indent >= 40:
			cur.Desc += " " + t
		case cur != nil:
			sig, desc := split(t)
			cur.Sig += "\n" + sig
			cur.Desc += " " + desc
		}
	}
	flush()
	return strings.Join(intro, " "), groups, strings.Join(footer, " ")
}

// split cuts a help line at its first run of two or more spaces.
func split(t string) (string, string) {
	// t is trimmed, so the first run of spaces ends the signature; cutting
	// at it never splits a character.
	if loc := gap.FindStringIndex(t); loc != nil {
		return t[:loc[0]], strings.TrimSpace(t[loc[1]:])
	}
	return t, ""
}

func slug(s string) string {
	s = strings.ToLower(s)
	s = regexp.MustCompile(`[^a-z0-9]+`).ReplaceAllString(s, "-")
	return strings.Trim(s, "-")
}

func skills(dir string) ([]skill, error) {
	names, err := filepath.Glob(filepath.Join(dir, "*", "SKILL.md"))
	if err != nil {
		return nil, err
	}
	sort.Strings(names)
	var out []skill
	for _, n := range names {
		b, err := os.ReadFile(n)
		if err != nil {
			return nil, err
		}
		front, body := frontmatter(string(b))
		desc := front["description"]
		summary := desc
		if i := strings.Index(desc, " Use "); i > 0 {
			summary = desc[:i]
		}
		name := filepath.Base(filepath.Dir(n))
		body = dropTitle(body)
		out = append(out, skill{
			Name:    name,
			Summary: summary,
			Body:    markdown(body),
			Text:    strings.ToLower(name + " " + desc),
		})
	}
	return out, nil
}

// frontmatter reads the simple key: value lines between the --- fences.
func frontmatter(s string) (map[string]string, string) {
	m := map[string]string{}
	if !strings.HasPrefix(s, "---\n") {
		return m, s
	}
	end := strings.Index(s[4:], "\n---\n")
	if end < 0 {
		return m, s
	}
	for _, l := range strings.Split(s[4:4+end], "\n") {
		k, v, ok := strings.Cut(l, ":")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		switch {
		case len(v) > 1 && v[0] == '"' && v[len(v)-1] == '"':
			var u string
			if json.Unmarshal([]byte(v), &u) == nil {
				v = u
			}
		case len(v) > 1 && v[0] == '\'' && v[len(v)-1] == '\'':
			v = strings.ReplaceAll(v[1:len(v)-1], "''", "'")
		}
		m[strings.TrimSpace(k)] = v
	}
	return m, s[4+end+5:]
}

func dropTitle(s string) string {
	s = strings.TrimLeft(s, "\n")
	if strings.HasPrefix(s, "# ") {
		if i := strings.Index(s, "\n"); i >= 0 {
			return s[i+1:]
		}
	}
	return s
}

// dropSection removes a "## title" section; the page lists the commands and
// skills from their own sources instead.
func dropSection(s, title string) string {
	start := strings.Index(s, "\n## "+title+"\n")
	if start < 0 {
		return s
	}
	rest := s[start+1:]
	if end := strings.Index(rest[3:], "\n## "); end >= 0 {
		return s[:start+1] + rest[3+end+1:]
	}
	return s[:start+1]
}

var md = goldmark.New(goldmark.WithExtensions(extension.GFM))

func markdown(s string) template.HTML {
	var b bytes.Buffer
	if err := md.Convert([]byte(s), &b); err != nil {
		return template.HTML("<pre>" + html.EscapeString(s) + "</pre>")
	}
	return template.HTML(b.String())
}

var tmpl = template.Must(template.New("page").Parse(pageHTML))
