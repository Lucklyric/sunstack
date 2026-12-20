package hub

import (
	"encoding/json"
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
	if !slices.Equal(old.Can, []string{"send"}) || !slices.Equal(old.Understands, []string{"peek", "send", "spawn", "update"}) || len(old.Cannot) != 6 {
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
	// Neither has an entry or a place in a roster here: nothing but mail.
	if !slices.Equal(old.Here.Can, []string{"send"}) || old.Here.Cannot[0].Reason != "restricted" {
		t.Errorf("what an unknown host can do here: %+v", old.Here)
	}
}
