package hub

import (
	"encoding/json"
	"testing"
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
		"laptop: " + err.Error():                "old_version",
		"laptop: not allowed: the user on this": "not_allowed",
		"laptop: not_found: no session":         "refused",
	} {
		if got := AskReason(failErr("refused", "%s", msg)); got != want {
			t.Errorf("%q: %s, want %s", msg, got, want)
		}
	}
	if got := AskReason(failErr("timeout", "no reply")); got != "no_answer" {
		t.Errorf("timeout: %s", got)
	}
}
