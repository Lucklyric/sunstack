package main

import (
	"fmt"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
	"github.com/Lucklyric/sunstack/internal/web"
)

// counted is a sample with as many sessions as asked for, to see how the
// lists fill a window.
type counted struct{ *sample }

func newCounted(waiting, working, idle int) counted {
	d := newSample(false)
	hosts := []*web.Host{
		{Name: "studio", You: true, State: "live", Version: "0.0.0", Sessions: []web.Session{}, Panes: []core.SeenPane{}},
		{Name: "kite", State: "live", Version: "0.0.0", Sessions: []web.Session{}, Panes: []core.SeenPane{}},
	}
	d.state.Hosts, d.state.Waiting, d.state.News = hosts, nil, 0
	d.panes = map[string][]*core.TmuxPane{}
	// A few projects have many sessions, and most have one or two.
	projects := []string{"billing", "shop", "billing", "docs", "billing", "photos", "shop", "newsletter", "billing", "recipes", "garden", "slides", "billing", "shop", "export", "billing", "shop", "tax-rates"}
	names := []string{"pm.lead_docs", "review", "load-test", "invoice-status", "pm.lead_sign-up-page", "search"}
	titles := []string{"pm.lead:docs", "", "Checkout under load", "", "kite/pm.lead:sign-up-page", "Search that finds an order by its number, its customer or its date"}
	for i := range waiting + working + idle {
		h, state, active := hosts[0], "idle", time.Duration(3+7*i)*time.Minute
		if i%4 == 3 {
			h = hosts[1]
		}
		if i < waiting {
			state = "pending"
		} else if i < waiting+working {
			state, active = "active", 10*time.Second
		}
		project, tool := projects[i%len(projects)], core.ListCLIs()[i%len(core.ListCLIs())].Name
		s := web.Session{ID: fmt.Sprintf("00000000-0000-4000-8000-%012d", i+1), Tool: tool, Name: names[i%len(names)], Title: titles[i%len(names)], State: state,
			Folder: "/work/" + project, Team: "kite", Pane: fmt.Sprintf("%%%d", len(h.Panes)), Where: fmt.Sprintf("%s:%d.0", project, i), Active: ago(active)}
		if titles[i%len(names)] == "" {
			s.Name = fmt.Sprintf("%s-%d", s.Name, i+1)
		}
		window := fmt.Sprintf("@%d", i)
		h.Sessions = append(h.Sessions, s)
		h.Panes = append(h.Panes, core.SeenPane{Pane: s.Pane, Server: "a", Where: s.Where, Window: window, Command: "node", Folder: s.Folder, Session: s.ID, Tool: tool})
		d.panes[h.Name] = append(d.panes[h.Name], &core.TmuxPane{Pane: s.Pane, Where: s.Where, Session: project, Window: s.Name, WindowI: window, Program: "node", Folder: s.Folder, Width: 180, Height: 50, Active: true})
		if state == "pending" {
			d.state.Waiting = append(d.state.Waiting, web.Waiting{Host: h.Name, Session: s.ID, Since: ago(time.Duration(9-i) * time.Minute)})
		}
	}
	d.state.News = int64(len(d.news()))
	return counted{d}
}

func (d *sample) news() []web.News {
	events := []string{"turn_ended", "needs_user", "appeared", "gone"}
	var list []web.News
	for _, h := range d.state.Hosts {
		for i, s := range h.Sessions {
			list = append([]web.News{{N: int64(len(list) + 1), At: ago(time.Duration(60-len(list)) * time.Minute), Event: events[i%len(events)], Host: h.Name, Session: s.ID, Tool: s.Tool, Name: s.Name}}, list...)
		}
	}
	return list
}

func (c counted) News(before int64) []web.News {
	if before > 0 {
		return nil
	}
	return c.news()
}

func (c counted) Asks(host string) ([]core.PaneAsked, error) {
	var all []core.PaneAsked
	for _, h := range c.state.Hosts {
		for i, s := range h.Sessions {
			if h.Name == host && s.State == "pending" {
				all = append(all, core.PaneAsked{Session: s.ID, Pane: s.Pane, Ask: &core.Ask{ID: s.ID, Kind: "command", Title: "Do you want to proceed?", About: "npm test" + map[bool]string{true: " -- --watch=false --reporter=verbose src/invoice"}[i == 0],
					Choices: []core.AskChoice{{Text: "Yes", Kind: "yes"}, {Text: "No", Kind: "no"}}}})
			}
		}
	}
	return all, nil
}
