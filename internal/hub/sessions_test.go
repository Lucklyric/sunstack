package hub

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Lucklyric/sunstack/internal/core"
)

// A host that does not know the session ops answers such a request as a
// malformed pane peek. The asking host reads that as an older version and
// falls back to the snapshot.
func TestAskReason(t *testing.T) {
	raw, _ := json.Marshal(struct {
		Op  string          `json:"op"`
		Ask json.RawMessage `json:"ask"`
	}{"sessions", json.RawMessage(`{}`)})
	var old struct { // the request as a host before the ops reads it
		Target string `json:"target"`
		Lines  int    `json:"lines"`
	}
	if err := json.Unmarshal(raw, &old); err != nil || old.Lines != 0 {
		t.Fatalf("an older host cannot read the request: %v %+v", err, old)
	}
	_, err := peekHandler("", "", json.RawMessage(`{"target":"","lines":0}`))
	if err == nil {
		t.Fatal("a pane peek of 0 lines was answered")
	}
	for msg, want := range map[string]string{
		"laptop: " + err.Error():        "old_version",
		"laptop: not_found: no session": "refused",
	} {
		if got := AskReason(failErr("refused", "%s", msg)); got != want {
			t.Errorf("%q: %s, want %s", msg, got, want)
		}
	}
	if got := AskReason(failErr("restricted", "laptop: restricted: kite does not let laptop peek")); got != "restricted" {
		t.Errorf("a restriction: %s", got)
	}
	if got := AskReason(failErr("timeout", "no reply")); got != "no_answer" {
		t.Errorf("timeout: %s", got)
	}
}

// The view never shows yes for a host it cannot know about: one that sent
// no snapshot, and one whose version publishes no permits and answers only
// what its user allowed by hand.
func TestHostsAbilitiesOldAndSilent(t *testing.T) {
	t.Setenv("SUNSTACK_HOME", t.TempDir())
	t.Setenv("SUNSTACK_HOST_NAME", "demo")
	v := &OrgView{Hosts: []*HostView{
		{ID: "aaaaaaaaaaaaaaaa", Name: "demo", You: true, CanSend: true, State: "live"},
		{ID: "bbbbbbbbbbbbbbbb", Name: "kite", CanSend: true, State: "live", Version: "0.22.1", Org: &core.Org{}},
		{ID: "cccccccccccccccc", Name: "billing", CanSend: true, State: "not synced yet"},
	}}
	got := HostsAbilities(v, false)
	if len(got) != 2 {
		t.Fatalf("hosts: %+v", got)
	}
	old, silent := got[0], got[1]
	if !slices.Equal(old.Can, []string{"send"}) || !slices.Equal(old.Understands, []string{"peek", "send", "spawn", "update"}) || len(old.Cannot) != 9 {
		t.Errorf("an older host: %+v", old)
	}
	for _, no := range old.Cannot {
		if no.Reason != "old_version" || !strings.Contains(no.Fix, "upgrade kite: on kite, sunstack update") {
			t.Errorf("an older host, %s: %s %s", no.Kind, no.Reason, no.Fix)
		}
	}
	if !slices.Equal(silent.Can, []string{"send"}) || len(silent.Understands) != 0 || silent.Cannot[0].Reason != "no_answer" {
		t.Errorf("a host never heard from: %+v", silent)
	}
	// Neither has a place in a roster here: nothing but mail.
	if !slices.Equal(old.Here.Can, []string{"send"}) || old.Here.Cannot[0].Reason != "not_member" {
		t.Errorf("what an unknown host can do here: %+v", old.Here)
	}
}

// One check answers a request: a member reads with nothing set, spawn and
// update wait for the user's org trust of a host pinned at first sight, a
// host pinned before that rule is trusted, and a host outside the roster, a
// read-only one and a managed one get nothing by membership.
func TestTrustOnce(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	key := func() PublicKeys { // each home makes its own keys
		t.Setenv("SUNSTACK_HOME", t.TempDir())
		k, err := LoadKeys()
		must(err)
		return k.Public()
	}
	keys := []PublicKeys{key(), key(), key(), key(), key()}
	key = func() PublicKeys { k := keys[0]; keys = keys[1:]; return k }
	t.Setenv("SUNSTACK_HOME", t.TempDir())
	const known, fresh, quiet, pulled, outside = "aaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbb", "cccccccccccccccc", "dddddddddddddddd", "eeeeeeeeeeeeeeee"
	r := &Roster{Hosts: []*Host{
		{ID: known, Name: "desk", CanSend: true, Keys: key()},
		{ID: fresh, Name: "kite", CanSend: true, Keys: key()},
		{ID: quiet, Name: "reader", Keys: key()},
		{ID: pulled, Name: "cloud", CanSend: true, Managed: true, Keys: key()},
	}}
	must(saveRoster(r, ""))
	// desk was pinned by a version before the rule: its pin has no mark.
	must(writeJSON(pinsPath(), map[string]*Pin{known: {Name: "desk", Keys: r.Hosts[0].Keys}}, 0o600))
	must(pinRoster(r))
	want := func(when, id string, peek, spawn string) {
		t.Helper()
		if p, s, u := permit(id, "peek"), permit(id, "spawn"), permit(id, "update"); p != peek || s != spawn || u != spawn {
			t.Errorf("%s: peek %q spawn %q update %q, want %q %q", when, p, s, u, peek, spawn)
		}
	}
	want("a host known before", known, "", "")
	want("a host pinned at first sight", fresh, "", "untrusted")
	want("a read-only host", quiet, "not_member", "not_member")
	want("a managed host", pulled, "not_member", "not_member")
	want("a host outside the org", outside, "not_member", "not_member")
	if got := Permits().Hosts[fresh]; got["peek"] != "" || got["spawn"] != "untrusted" || got["close"] != "untrusted" || got["control"] != "untrusted" || got["tmux"] != "untrusted" || len(got) != 6 {
		t.Errorf("what the snapshot says of kite: %v", got)
	}
	if note := MemberNote(); !strings.Contains(note, "as hosts this one already knew: desk.") || strings.Contains(note, "kite") || MemberNote() != "" {
		t.Errorf("the note names the hosts trusted at the upgrade, once: %s", note)
	}
	_, err := Trust("kite")
	must(err)
	want("after org trust", fresh, "", "")
	if _, err := Trust("kite"); err == nil {
		t.Error("a second org trust of an unchanged, trusted key was accepted")
	}
	// Taking spawn back sets the host apart: exactly what is left.
	must(Deny("kite", []string{"spawn"}))
	if p, s, u := permit(fresh, "peek"), permit(fresh, "spawn"), permit(fresh, "update"); p != "" || s != "restricted" || u != "" {
		t.Errorf("after deny spawn: peek %q spawn %q update %q", p, s, u)
	}
	// A changed key voids membership and the entry until the user trusts it.
	r.Hosts[1].Keys = key()
	must(saveRoster(r, ""))
	must(pinRoster(r))
	want("a changed key", fresh, "restricted", "restricted")
}

// A host before close requests reads one as a spawn with no team: the
// caller says old_version with the fix. A refusal the other host decided
// keeps its reason code. The view shows close only for a host whose permits
// name it, and old_version for one that publishes permits without it.
func TestCloseOldVersion(t *testing.T) {
	t.Setenv("SUNSTACK_HOME", t.TempDir())
	t.Setenv("SUNSTACK_HOST_NAME", "demo")
	raw, _ := json.Marshal(SpawnArgs{Close: "00000000-0000-4000-8000-0000000000d1", By: "claude session x"})
	var old struct { // the request as a host before the field reads it
		Team, Agent, Resume string
		Free                bool
	}
	if err := json.Unmarshal(raw, &old); err != nil || old.Team != "" || old.Agent != "" || old.Resume != "" || old.Free {
		t.Fatalf("an older host reads the request as something to start: %v %+v", err, old)
	}
	for msg, want := range map[string]string{
		"kite: name a team and an agent":                             "old_version",
		"kite: no_pane: session x is in no tmux pane sunstack knows": "no_pane",
		"kite: not_running: session x does not run on kite":          "not_running",
		"kite: agent_session: session x works as builder.alice":      "agent_session",
		"kite: this host is busy with other requests; try again":     "refused",
		"kite: something: that is not a reason a close answers with": "refused",
	} {
		err := closeRefusal("kite", failErr("refused", "%s", msg))
		var e *core.Error
		if !errors.As(err, &e) || e.Reason != want {
			t.Errorf("%q: %v, want %s", msg, err, want)
		}
		if want == "old_version" && !strings.Contains(e.Msg, "on kite, sunstack update") {
			t.Errorf("the fix for an older host: %s", e.Msg)
		}
	}
	permits := func(kinds ...string) *core.Org {
		m := map[string]string{}
		for _, k := range kinds {
			m[k] = ""
		}
		return &core.Org{Permits: &core.Permits{Hosts: map[string]map[string]string{"aaaaaaaaaaaaaaaa": m}}}
	}
	v := &OrgView{Hosts: []*HostView{
		{ID: "aaaaaaaaaaaaaaaa", Name: "demo", You: true, CanSend: true, State: "live"},
		{ID: "bbbbbbbbbbbbbbbb", Name: "billing", CanSend: true, State: "live", Org: permits("peek", "spawn", "update", "close")},
		{ID: "cccccccccccccccc", Name: "kite", CanSend: true, State: "live", Org: permits("peek", "spawn", "update")},
	}}
	got := HostsAbilities(v, true)
	if len(got) != 2 {
		t.Fatalf("hosts: %+v", got)
	}
	if now := got[0]; !slices.Contains(now.Can, "close") || !slices.Contains(now.Understands, "close") {
		t.Errorf("a host that names close: %+v", now)
	}
	before := got[1]
	if slices.Contains(before.Can, "close") || slices.Contains(before.Understands, "close") {
		t.Errorf("a host before close: %+v", before)
	}
	found := false
	for _, no := range before.Cannot {
		if no.Kind == "close" {
			found = no.Reason == "old_version" && strings.Contains(no.Fix, "upgrade kite: on kite, sunstack update")
		}
	}
	if !found {
		t.Errorf("a host before close, its reason: %+v", before.Cannot)
	}
}

// A host whose snapshot names its permissions without the one for panes runs
// an older version. One that says nothing yet is asked.
func TestBeforePanes(t *testing.T) {
	const self, kite = "aaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbb"
	view := func(said map[string]string) *OrgView {
		return &OrgView{Hosts: []*HostView{{ID: self, Name: "demo", You: true}, {ID: kite, Name: "kite",
			Org: &core.Org{Permits: &core.Permits{Hosts: map[string]map[string]string{self: said}}}}}}
	}
	for _, c := range []struct {
		said map[string]string
		old  bool
	}{{map[string]string{"peek": "", "control": ""}, true}, {map[string]string{"peek": "", panesKind: "no_control"}, false}, {nil, false}} {
		if got := beforePanes(view(c.said), "kite"); got != c.old {
			t.Errorf("%v: %v", c.said, got)
		}
	}
}
