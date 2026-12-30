package main

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
	"github.com/Lucklyric/sunstack/internal/hub"
	"github.com/Lucklyric/sunstack/internal/web"
)

// sample is a made-up org: two hosts that are connected and one that is not.
type sample struct {
	mu      sync.Mutex
	state   *web.State
	panes   map[string][]*core.TmuxPane
	bell    chan struct{} // closed at each change
	replied bool
	given   []int // the answers
	terms   []*echo
	said    []core.ChatTurn
	seen    int64
	tables  bool // the screen of billing is a table
	old     bool
	refused bool // kite gives no windows
	offers  bool // shop-ui ends its reply with options
	unread  bool // billing's question can only be answered on its screen
}

func ago(d time.Duration) string { return time.Now().Add(-d).UTC().Format(time.RFC3339) }

// newSample has a few windows, or with many about as many as a full day has.
func newSample(many bool) *sample {
	d := &sample{panes: map[string][]*core.TmuxPane{}, bell: make(chan struct{}), seen: 4}
	d.state = &web.State{Schema: 1, Host: "studio", News: 7, Tools: map[string]string{}}
	for _, c := range core.ListCLIs() {
		if d.state.Tools[c.Name] = c.Label; c.Supported {
			d.state.Starts = append(d.state.Starts, c.Name)
			if core.TakesImages(c.Name) {
				d.state.Images = append(d.state.Images, c.Name)
			}
		}
	}
	clis := core.ListCLIs()
	tool := func(i int) string { return clis[i%len(clis)].Name }
	host := func(name string, you bool) *web.Host {
		h := &web.Host{Name: name, You: you, State: "live", Version: "0.0.0", Sessions: []web.Session{}, Panes: []core.SeenPane{}}
		d.state.Hosts = append(d.state.Hosts, h)
		return h
	}
	n := 0
	// add puts a pane into a window; with a state, a session is in it.
	add := func(h *web.Host, tmux string, win int, window, id string, box [4]int, program string, s *web.Session) string {
		pane := fmt.Sprintf("%%%d", len(h.Panes))
		index := 0
		for _, p := range d.panes[h.Name] {
			if p.WindowI == id {
				index++
			}
		}
		where := fmt.Sprintf("%s:%d.%d", tmux, win, index)
		seen := core.SeenPane{Pane: pane, Server: "a", Where: where, Window: id, Command: program, Folder: "/work/" + window}
		p := &core.TmuxPane{Pane: pane, Where: where, Session: tmux, Window: window, WindowI: id, Program: program, Folder: "/work/" + window,
			Left: box[0], Top: box[1], Width: box[2], Height: box[3], Active: index == 0}
		if s != nil {
			n++
			s.ID, s.Pane, s.Where, s.Folder = fmt.Sprintf("00000000-0000-4000-8000-%012d", n), pane, where, "/work/"+window
			seen.Session, seen.Tool = s.ID, s.Tool
			h.Sessions = append(h.Sessions, *s)
		}
		h.Panes, d.panes[h.Name] = append(h.Panes, seen), append(d.panes[h.Name], p)
		return pane
	}
	studio := host("studio", true)
	add(studio, "billing", 0, "invoice work", "@0", [4]int{0, 0, 100, 50}, "node", &web.Session{Tool: tool(0), Name: "billing", Title: "Invoice status column", State: "pending", Active: ago(2 * time.Minute)})
	add(studio, "billing", 0, "invoice work", "@0", [4]int{101, 0, 79, 24}, "node", &web.Session{Tool: tool(1), Name: "review", Title: "Review of the invoice change", State: "active", Active: ago(20 * time.Second)})
	add(studio, "billing", 0, "invoice work", "@0", [4]int{101, 25, 79, 25}, "npm", nil)
	add(studio, "billing", 1, "docs", "@1", [4]int{0, 0, 180, 50}, "node", &web.Session{Tool: tool(0), Name: "docs", Title: "Setup page", State: "idle", Background: true, Active: ago(3 * time.Hour)})
	add(studio, "shop", 0, "cart", "@2", [4]int{0, 0, 180, 25}, "node", &web.Session{Tool: tool(2), Name: "shop-ui", Title: "Cart on small screens <b>not bold</b>", State: "idle", Active: ago(14 * time.Minute)})
	add(studio, "shop", 0, "cart", "@2", [4]int{0, 26, 180, 24}, "npm", nil)
	add(studio, core.HiddenSession, 1, "old notes", "@3", [4]int{0, 0, 90, 30}, "nvim", nil)
	d.panes["studio"][6].Hidden = &core.HiddenPane{Kind: "closed", By: "user", At: ago(time.Minute), Until: time.Now().Add(9 * time.Minute).UTC().Format(time.RFC3339), From: "shop:1.0"}
	kite := host("kite", false)
	add(kite, "office", 0, "weekly report", "@0", [4]int{0, 0, 90, 50}, "node", &web.Session{Tool: tool(0), Name: "report", Title: "Weekly report", State: "active", Active: ago(time.Minute)})
	add(kite, "office", 0, "weekly report", "@0", [4]int{91, 0, 89, 50}, "nvim", nil)
	add(kite, "office", 1, "export", "@1", [4]int{0, 0, 180, 50}, "node", &web.Session{Tool: tool(1), Name: "data", Title: "Monthly export", State: "pending", Active: ago(9 * time.Minute)})
	kite.Sessions = append(kite.Sessions, web.Session{ID: "00000000-0000-4000-8000-000000000900", Tool: tool(0), Name: "research", Title: "Payment providers", State: "active", Folder: "/work/research", Active: ago(5 * time.Minute)})
	attic := host("attic", false)
	add(attic, "backup", 0, "nightly copy", "@0", [4]int{0, 0, 180, 50}, "node", &web.Session{Tool: tool(0), Name: "copy", State: "active", Active: ago(3 * time.Hour)})
	attic.State, attic.SeenAt = "offline", ago(3*time.Hour)
	if many {
		full := [4]int{0, 0, 180, 50}
		one := func(h *web.Host, tmux string, win int, window string, cli int, state string, active time.Duration) {
			add(h, tmux, win, window, fmt.Sprintf("@%d", len(h.Panes)+10), full, "node", &web.Session{Tool: tool(cli), Name: window, State: state, Active: ago(active)})
		}
		one(studio, "billing", 2, "main", 0, "idle", 40*time.Minute)
		one(studio, "billing", 3, "tax rates", 1, "idle", 50*time.Hour)
		one(studio, "billing", 4, "reminders", 0, "idle", 5*time.Hour)
		one(studio, "shop", 1, "main", 0, "active", 10*time.Second)
		one(studio, "shop", 2, "search", 1, "idle", 30*time.Hour)
		one(studio, "shop", 3, "gift cards", 0, "idle", 74*time.Hour)
		one(studio, "shop", 4, "checkout", 0, "idle", 2*time.Hour)
		one(studio, "shop", 5, "photos", 2, "idle", 9*24*time.Hour)
		one(kite, "office", 2, "meeting notes", 0, "idle", 28*time.Hour)
		one(kite, "office", 3, "newsletter", 1, "idle", 7*time.Hour)
		one(kite, "office", 4, "slides", 0, "unknown", 6*time.Hour)
		one(kite, "demo", 0, "main", 0, "idle", 25*time.Minute)
		one(kite, "demo", 1, "load test", 1, "active", 3*time.Minute)
		one(kite, "demo", 2, "sign-up page", 0, "idle", 4*24*time.Hour)
	}
	d.state.Waiting = []web.Waiting{{Host: "kite", Session: kite.Sessions[1].ID, Since: ago(9 * time.Minute)}, {Host: "studio", Session: studio.Sessions[0].ID, Since: ago(2 * time.Minute)}}
	return d
}

// change is one of the test hooks.
func (d *sample) change(name string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	s := *d.state
	s.Hosts = append([]*web.Host{}, s.Hosts...)
	studio := *s.Hosts[0]
	studio.Sessions = append([]web.Session{}, studio.Sessions...)
	s.Hosts[0] = &studio
	switch name {
	case "drop": // the terminals lose their connection
		for _, e := range d.terms {
			e.End(nil)
		}
	case "answered": // billing goes on
		studio.Sessions[0].State, studio.Sessions[0].Active, s.Waiting = "active", ago(0), s.Waiting[:1]
		d.replied, s.News = true, 8
	case "unknown", "refused": // kite's snapshot has no panes, and it may not give them either
		kite := *s.Hosts[1]
		kite.Panes, s.Hosts[1], d.refused = nil, &kite, name == "refused"
	case "finished": // the turn of research ends
		kite := *s.Hosts[1]
		kite.Sessions = append([]web.Session{}, kite.Sessions...)
		kite.Sessions[2].State, kite.Sessions[2].Active, s.Hosts[1] = "idle", ago(0), &kite
	case "offers": // shop-ui ends its reply with options
		d.offers = true
		studio.Sessions[3].Active = ago(0)
	case "works", "rests": // shop-ui
		studio.Sessions[3].State, studio.Sessions[3].Active = map[string]string{"works": "active", "rests": "idle"}[name], ago(0)
	case "old": // studio runs an older version
		d.old = true
	case "unread", "tables":
		d.unread, d.tables = true, name == "tables"
	case "closed": // the pane of docs is gone
		studio.Sessions = append(studio.Sessions[:2:2], studio.Sessions[3:]...)
		studio.Panes = append(studio.Panes[:3:3], studio.Panes[4:]...)
	}
	d.state = &s
	close(d.bell)
	d.bell = make(chan struct{})
}

func (d *sample) Pin(host, session string, on bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	s := *d.state
	s.Hosts = append([]*web.Host{}, s.Hosts...)
	for i, h := range s.Hosts {
		x, last := *h, 0
		x.Sessions = append([]web.Session{}, h.Sessions...)
		for _, one := range x.Sessions {
			last = max(last, one.Pinned)
		}
		for j := range x.Sessions {
			if one := &x.Sessions[j]; h.Name == host && one.ID == session {
				if one.Pinned = 0; on {
					one.Pinned = last + 1
				}
			}
		}
		s.Hosts[i] = &x
	}
	d.state = &s
	close(d.bell)
	d.bell = make(chan struct{})
	return nil
}

func (d *sample) States(stop <-chan struct{}, show func(*web.State)) {
	for {
		d.mu.Lock()
		s, bell := *d.state, d.bell
		d.mu.Unlock()
		s.At = ago(0)
		show(&s)
		select {
		case <-stop:
			return
		case <-bell:
		}
	}
}

var talk = []core.ChatTurn{
	{Role: "user", Text: "Add an invoice status column and fill it for old invoices."},
	{Role: "assistant", Text: "I read the invoice table and its two readers. The column can have three values: `open`, `paid` and `void`.\n\nThis is the migration:\n\n```sql\nALTER TABLE invoices ADD COLUMN status text NOT NULL DEFAULT 'open';\nUPDATE invoices SET status = 'paid' WHERE paid_at IS NOT NULL AND voided_at IS NULL AND amount_due_cents = 0;\n```\n\nIt fills 1,204 old rows."},
	{Role: "user", Text: "Good. Run it on the staging copy.\n\nThen show me the counts. <script>alert(1)</script>"},
	{Role: "assistant", Text: "The migration is ready. I am waiting for your yes to run it on the staging copy."},
}

// long is a longer conversation, with progress notes and all of Markdown
// that an agent writes.
var long = func() []core.ChatTurn {
	turns := []core.ChatTurn{
		{Role: "user", Text: "Compare the three payment providers for the shop.\n\nWhat matters: fees in Canada, refunds and how long the setup takes."},
		{Role: "assistant", Text: "I start with the current checkout code."},
		{Role: "assistant", Text: "The checkout has one adapter, `src/pay/adapter.ts`. Next I read the fee pages."},
		{Role: "assistant", Text: "Two of the three publish their fees. The third gives them on request only."},
		{Role: "assistant", Text: "## Result\n\n**Kitepay** fits best. The reasons, in order:\n\n1. Its fee is the lowest for Canadian cards.\n2. Refunds are free:\n   - full refunds within 90 days\n   - partial refunds at any time\n     - also for gift cards\n3. The setup takes *one day*.\n\n| Provider | Fee in Canada | Refund | Setup |\n|---|---:|---|---|\n| Kitepay | 2.4 % | free | 1 day |\n| Demopay | 2.9 % | 0.30 $ | 3 days<br>with a call |\n| Orchard Pay | on request | free | not known |\n\nThe adapter needs one more method:\n\n```ts\nexport async function refund(payment: string, cents?: number): Promise<Refund> {\n  return post(`/payments/${payment}/refunds`, cents === undefined ? {} : { amount: cents, currency: 'CAD' })\n}\n```\n\nIts [guide for refunds](https://example.com/kitepay/refunds) has the details, see also https://example.com/kitepay/fees.\n\n> Fees are from the public pages of today.<br>They can change.\n\nWhat this is not: <img src=x onerror=alert(1)> [a trap](javascript:alert(1))"},
		{Role: "user", Text: "Good. Add the method, with a test."},
		{Role: "assistant", Text: "I add `refund` to the adapter."},
		{Role: "assistant", Text: "The first run of the test failed: the amount was sent in dollars. I fix that."},
		{Role: "assistant", Text: "Done. `refund` is in the adapter, and both tests pass:\n\n- a full refund\n- a refund of 12.50 $"},
	}
	for i := range turns {
		turns[i].At = ago(time.Duration(len(turns)-i) * 7 * time.Minute)
	}
	turns[0].At = ago(26 * time.Hour)
	return turns
}()

func (d *sample) Chat(host, session string, turns int) (*core.SessionTurns, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	c := &core.SessionTurns{Schema: 1, SessionID: session, Host: host, Turns: talk}
	if strings.HasSuffix(session, "4") { // shop-ui
		c.Turns = append(slices.Clone(talk), core.ChatTurn{Role: "assistant", Text: "The pages so far:\n\n```\n" + mixed + "\n```"})
		if d.offers {
			c.Turns = append(slices.Clone(talk[:3]), core.ChatTurn{Role: "assistant", Text: offered})
		}
	}
	if session == d.state.Hosts[1].Sessions[2].ID || strings.HasSuffix(session, "3") { // research and docs
		c.Turns = long
		if turns <= 20 {
			return c, nil
		}
	}
	if d.replied {
		c.Turns = append(c.Turns[:len(talk):len(talk)], core.ChatTurn{Role: "assistant", Text: "Done: 1,204 rows, 963 paid."})
	}
	c.Turns = append(c.Turns[:len(c.Turns):len(c.Turns)], d.said...)
	if host == "kite" && session == d.state.Hosts[1].Sessions[1].ID {
		return nil, &core.Error{Reason: "restricted", Msg: "kite does not let studio peek: on kite, in a terminal: sunstack org allow studio peek"}
	}
	for i := 0; turns > 20 && i < 40; i++ { // older ones
		c.Turns = append([]core.ChatTurn{{Role: "user", Text: fmt.Sprintf("Earlier question %d", 40-i)}, {Role: "assistant", Text: "Earlier answer."}}, c.Turns...)
	}
	return c, nil
}

// offered ends with options. Its marks of no width are not to be seen.
const offered = "The cart fits a small screen now, and both tests pass.\n\nWhat would you like to do next?\n\n1. **Release now** (recommended): tag it and push\n2. **Wait for the re\u200bview** <b>of review</b>\n3. \u5148\u770b\u7ed3\u8d26\u9875\u9762"

const esc = "\x1b["

var screens = map[string]string{
	"studio:%0": esc + "2m❯ add the invoice status column" + esc + "0m\n\nThe migration adds one column and fills it for\n1,204 rows.\n\n  npm run migrate -- --env staging\n\n" + esc + "1;33mDo you want to proceed?" + esc + "0m\n" + esc + "36m❯ 1. Yes" + esc + "0m\n  2. No\n\n" + esc + "2mEsc to cancel" + esc + "0m\n\n" + esc + "30;44m \ue0a0 main " + esc + "0;34m\ue0b0" + esc + "0m \uf07b invoices \U000f0954 14:20",
	"studio:%1": esc + "2m› review the invoice change" + esc + "0m\n\n" + esc + "32m•" + esc + "0m Reading src/invoice/status.ts\n" + esc + "32m•" + esc + "0m Reading src/invoice/status.test.ts\n\n" + esc + "7m Working " + esc + "0m (6m 12s)",
	"studio:%2": "$ npm test -- --watch\n\n " + esc + "38;5;42m48 passed" + esc + "0m " + esc + "44m BLUE " + esc + "0m\n  0 failed\n\n" + esc + "38;2;150;170;200mWatching for changes <i>everywhere</i>" + esc + "0m",
	"studio:%3": "Setup page\n\n" + esc + "1mPages \u9875\u9762" + esc + "0m\n" + mixed + "\n\n" + esc + "4;44m \u5df2\u4fdd\u5b58 saved " + esc + "0m",
	"kite:%2":   "› build the monthly export\n\nThe export is ready except for one choice.\n\nWhich currency should the export use?\n› 1. CAD\n  2. USD",
}

// mixed is a table drawn with lines, with text of every width in it (Chinese,
// Japanese and Korean as escapes: tracked text is English). small fits
// a phone.
const (
	mixed = "┌──────────┬──────────────────────────────────────────┬───────────┐\n│ Page     │ \u5185\u5bb9                                     │ State     │\n├──────────┼──────────────────────────────────────────┼───────────┤\n│ install  │ \u5b89\u88c5\u8bf4\u660e\uff1a\u5148\u4e0b\u8f7d\uff0c\u518d\u8fd0\u884c\u4e00\u6b21\u300c\u8bbe\u7f6e\u300d\u3002   │ ✅ done   │\n│ billing  │ Invoice \u53d1\u7968\u7684\u72b6\u6001 “open” / “paid”       │ ⚠\ufe0f check  │\n│ kana     │ \u306f\u3058\u3081\u306b\u3001\uff83\uff7d\uff84 \u3068 \ud55c\uad6d\uc5b4 \uc548\ub0b4             │ ⏺ now     │\n│ marks    │ cafe\u0301 … naïve → 100\uff05                     │ \ue0a0 main    │\n│ demo     │ plain ASCII row                          │ 🚀 next   │\n└──────────┴──────────────────────────────────────────┴───────────┘"
	small = "┌──────────────┬────────────┐\n│ \u540d\u79f0         │ State      │\n├──────────────┼────────────┤\n│ \u53d1\u7968\uff0c\u5df2\u4ed8   │ paid \u5df2\u4ed8  │\n│ demo         │ ✅ ok      │\n└──────────────┴────────────┘"
)

func (d *sample) View(stop <-chan struct{}, host, pane string, show func(string) error) error {
	text, ok := screens[host+":"+pane]
	d.mu.Lock()
	if d.tables && host == "studio" && pane == "%0" {
		text = small
	}
	d.mu.Unlock()
	if !ok {
		text = "$ " + host + " " + pane + strings.Repeat("\n", 20) + "the last line of a pane that is 180 cells wide " + strings.Repeat("-", 120) + " end"
	}
	for n := 0; ; {
		if err := show(text); err != nil {
			return err
		}
		d.mu.Lock()
		bell := d.bell
		d.mu.Unlock()
		select {
		case <-stop:
			return nil
		case <-bell:
			n++
			text += fmt.Sprintf("\nchange %d", n)
		}
	}
}

// Asks: billing's command can be answered, and kite's question is refused.
func (d *sample) Asks(host string) ([]core.PaneAsked, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if host == "kite" {
		return []core.PaneAsked{{Session: d.state.Hosts[1].Sessions[1].ID, Pane: "%2", Ask: &core.Ask{ID: "q2", Kind: "choice", Title: "Which currency should the export use?",
			Choices: []core.AskChoice{{Text: "CAD", Note: "Canadian dollars", Kind: "pick"}, {Text: "USD", Note: "US dollars", Kind: "pick"}, {Text: "Type something else", Kind: "text"}}}}}, nil
	}
	if d.replied || host != "studio" {
		return nil, nil
	}
	if d.unread {
		return []core.PaneAsked{{Session: d.state.Hosts[0].Sessions[0].ID, Pane: "%0", Why: "it is not a question that can be answered from here"}}, nil
	}
	return []core.PaneAsked{{Session: d.state.Hosts[0].Sessions[0].ID, Pane: "%0", Ask: &core.Ask{ID: "q1", Kind: "command", Title: "Do you want to proceed?",
		About: "npm run migrate -- --env staging && psql staging -c \"SELECT status, count(*) FROM invoices GROUP BY status\"", Notes: []string{"Run the migration on the staging copy <b>now</b>"},
		Choices: []core.AskChoice{{Text: "Yes", Kind: "yes"}, {Text: "Yes, and always allow access to /work/invoices from this project", Kind: "keeps"}, {Text: "No", Kind: "no"}}}}}, nil
}

// refusals are what a host says to a message with these words, as
// sunstack drive words it.
var refusals = map[string][2]string{
	"over a draft":  {"draft", "the input box of pane PANE holds a draft; it was left as it was and nothing was sent"},
	"in its turn":   {"busy", "the session in pane PANE is in a turn; wait for it (sunstack drive PANE --wait) or stop it (--cancel)"},
	"at a menu":     {"blocked", "the session in pane PANE shows no empty input box (a menu, an approval prompt, or it is still starting); nothing was sent"},
	"held before":   {"held_prompt", "pane PANE holds a different prompt typed by drive. Nothing changed. Use sunstack drive PANE --resume for that prompt"},
	"not confirmed": {"unconfirmed", "the prompt left the input box of pane PANE, but its transcript shows no turn with it after 20s; it was probably sent, so do not send it again: sunstack peek PANE shows the pane"},
}

func (d *sample) Do(host, login string, r core.PaneRequest) (*core.PaneResult, error) {
	res := &core.PaneResult{Schema: 1, Op: r.Op, Host: host, Result: "done", Pane: r.Target}
	switch {
	case host == "kite":
		return nil, &core.Error{Reason: "no_control", Msg: "kite does not let studio control: on kite, in a terminal: sunstack org trust studio --control"}
	case r.Op == "answer" && (r.Ask != "q1" || d.replied):
		return nil, &core.Error{Reason: "already_answered", Msg: "it was already answered"}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	switch r.Op {
	case "answer":
		d.given = append(d.given, r.Choice)
	case "prompt":
		for text, e := range refusals {
			if strings.Contains(r.Text, text) {
				return nil, &core.Error{Reason: e[0], Msg: strings.ReplaceAll(e[1], "PANE", r.Target)}
			}
		}
		d.said = append(d.said, core.ChatTurn{Role: "user", Text: r.Text})
		return res, nil
	case "start":
		res.Pane = "%3"
		return res, nil
	default:
		return res, nil
	}
	time.AfterFunc(700*time.Millisecond, func() { d.change("answered") })
	return res, nil
}

// echo is a terminal that says what is typed, until its connection is lost.
type echo struct {
	cols, rows int // the pane's own size
	out        chan string
	lost       chan struct{}
	once       sync.Once
}

func (e *echo) say(s string) {
	select {
	case e.out <- s:
	case <-e.lost:
	}
}

func (e *echo) Type(p []byte) error {
	e.say(strings.NewReplacer("\r", "\r\n$ ", "\x03", "^C\r\n$ ", "\x1b[A", "<up>").Replace(string(p)))
	return nil
}

func (e *echo) Paste(p []byte) error { return e.Type([]byte("<paste>" + string(p) + "</paste>")) }

func (e *echo) Resize(cols, rows int) error {
	says := "fitted"
	if cols == 0 {
		cols, rows, says = e.cols, e.rows, "its own size"
	}
	e.say(sized(cols, rows) + fmt.Sprintf("%s: %d wide\r\n$ ", says, cols))
	return nil
}

// sized is how a terminal begins, and again when the pane has another size.
func sized(cols, rows int) string {
	return fmt.Sprintf(esc[:1]+"c"+esc[:1]+"]7718;%d;%d\x07", cols, rows)
}

func (e *echo) Copy(show func([]byte, bool)) error {
	for {
		select {
		case s := <-e.out:
			show([]byte(s), true)
		case <-e.lost:
			return hub.ErrLost
		}
	}
}

func (e *echo) Leave()    {}
func (e *echo) End(error) { e.once.Do(func() { close(e.lost) }) }

func (d *sample) Terminal(host, login string, a hub.StreamAsk) (hub.Terminal, *core.ViewPane, error) {
	if host == "kite" {
		return nil, nil, &core.Error{Reason: "no_control", Msg: "kite does not let studio open a terminal there: on kite, in a terminal: sunstack org trust studio --control"}
	}
	if d.old {
		return nil, nil, &core.Error{Reason: "old_version", Msg: host + " runs a version before typing into one pane"}
	}
	e := &echo{cols: 80, rows: 24, out: make(chan string, 100), lost: make(chan struct{})}
	for _, p := range d.panes[host] {
		if p.Pane == a.Target {
			e.cols, e.rows = p.Width, p.Height
		}
	}
	d.mu.Lock()
	d.terms = append(d.terms, e)
	d.mu.Unlock()
	e.say(sized(e.cols, e.rows) + strings.Repeat("\r\n", e.rows-4) + "Terminal of " + a.Target + "\r\n" + esc + "38;2;120;200;160mtrue color" + esc + "0m \ue0a0 main <b>text</b>\r\n$ ")
	return e, &core.ViewPane{Pane: a.Target, Server: "a"}, nil
}

func (d *sample) News(before int64) []web.News {
	d.mu.Lock()
	defer d.mu.Unlock()
	s := d.state.Hosts
	list := []web.News{
		{N: 1, At: ago(26 * time.Hour), Event: "appeared", Host: "studio", Session: s[0].Sessions[0].ID, Tool: s[0].Sessions[0].Tool, Name: "billing"},
		{N: 2, At: ago(25 * time.Hour), Event: "not_watched", Since: ago(27 * time.Hour)},
		{N: 3, At: ago(3 * time.Hour), Event: "host_lost", Host: "attic", Reason: "no_contact"},
		{N: 4, At: ago(40 * time.Minute), Event: "gone", Host: "kite", Session: "00000000-0000-4000-8000-000000000800", Tool: s[1].Sessions[0].Tool, Name: "old <b>report</b>"},
		{N: 5, At: ago(14 * time.Minute), Event: "turn_ended", Host: "studio", Session: s[0].Sessions[len(s[0].Sessions)-1].ID, Tool: s[0].Sessions[len(s[0].Sessions)-1].Tool, Name: "shop-ui"},
		{N: 6, At: ago(9 * time.Minute), Event: "needs_user", Host: "kite", Session: s[1].Sessions[1].ID, Tool: s[1].Sessions[1].Tool, Name: "data"},
		{N: 7, At: ago(5 * time.Minute), Event: "pane_closed", Host: "studio", Pane: "%99", Name: "npm"},
	}
	if d.replied {
		list = append(list, web.News{N: 8, At: ago(0), Event: "answered", Host: "studio", Session: s[0].Sessions[0].ID, Tool: s[0].Sessions[0].Tool, Name: "billing"})
	}
	slices.Reverse(list)
	return slices.DeleteFunc(list, func(n web.News) bool { return before > 0 && n.N >= before })
}

func (d *sample) Seen(login string, upTo int64) (int64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.seen = max(d.seen, upTo)
	return d.seen, nil
}

func (d *sample) Panes(host string) ([]*core.TmuxPane, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if host == "kite" && d.refused {
		return nil, &core.Error{Reason: "restricted", Msg: "kite does not let studio peek: on kite, in a terminal: sunstack org allow studio peek"}
	}
	return d.panes[host], nil
}
