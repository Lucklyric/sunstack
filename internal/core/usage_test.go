package core

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestUsageLocalOnly(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("SUNSTACK_HOME", filepath.Join(home, ".sunstack"))
	t.Setenv("SUNSTACK_CLAUDE_AGENTS", "fixture")
	t.Setenv("TMUX", "")
	t.Setenv("SUNSTACK_TMUX_SOCKET", filepath.Join(home, "none"))
	codex, claude := filepath.Join(home, "other-codex"), filepath.Join(home, "other-claude")
	cfg := &LaunchConfig{Launchers: map[string]Launcher{
		"lab":   {Tool: "claude", Env: map[string]string{"CLAUDE_CONFIG_DIR": claude}, Model: "wrong-default"},
		"work":  {Tool: "codex", Env: map[string]string{"CODEX_HOME": codex}},
		"later": {Tool: "other"},
	}}
	if err := SaveLaunch(cfg); err != nil {
		t.Fatal(err)
	}
	const a, b, c = "00000000-0000-4000-8000-000000000001", "00000000-0000-4000-8000-000000000002", "00000000-0000-4000-8000-000000000003"
	RecordRan(a, Ran{Launcher: "lab"})
	RecordRan(b, Ran{Launcher: "work"})
	write := func(name, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(body+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	folder, _ := json.Marshal(home)
	write(filepath.Join(claude, "projects", "proj", a+".jsonl"), fmt.Sprintf(`{"type":"user","timestamp":"2025-01-02T10:00:00Z","cwd":%s,"message":{"content":"sensitive question"}}
{"type":"assistant","timestamp":"2025-01-02T10:00:01Z","message":{"id":"m","model":"recorded","usage":{"input_tokens":20,"output_tokens":1}}}
{"type":"assistant","timestamp":"2025-01-02T10:00:02Z","message":{"id":"m","model":"recorded","content":"sensitive reply","usage":{"input_tokens":20,"output_tokens":7,"cache_creation_input_tokens":3,"cache_read_input_tokens":4}}}
{"type":"user","timestamp":"2025-01-02T10:00:03Z","message":{"content":[{"type":"tool_result","content":"sensitive result"}]}}`, folder))
	write(filepath.Join(codex, "sessions", "old", "rollout-test-"+b+".jsonl"), fmt.Sprintf(`{"type":"session_meta","timestamp":"2025-01-01T07:00:00Z","payload":{"id":"%s","cwd":%s}}
{"timestamp":"2025-01-01T08:00:00Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":50,"cached_input_tokens":8,"output_tokens":30}}}}
{"timestamp":"2025-01-03T08:00:00Z","type":"event_msg","payload":{"type":"task_started","turn_id":"a"}}
{"timestamp":"2025-01-03T08:00:01Z","type":"turn_context","payload":{"model":"sample"}}
{"timestamp":"2025-01-03T08:00:02Z","type":"event_msg","payload":{"type":"user_message","message":"sensitive prompt"}}
{"timestamp":"2025-01-03T08:00:03Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":80,"cached_input_tokens":20,"output_tokens":39},"last_token_usage":{"total_tokens":38},"model_context_window":1000}}}
{"timestamp":"2025-01-03T08:00:04Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":80,"cached_input_tokens":20,"output_tokens":39},"last_token_usage":{"total_tokens":38}}}}`, b, folder))
	write(filepath.Join(home, ".claude", "projects", "proj", c+".jsonl"), `{"timestamp":"2025-01-03T09:00:00Z","type":"user","message":{"content":"sensitive data"}}`)
	write(filepath.Join(Home(), "log", "events.log"), "2025-01-01T00:00:00Z spawn\n2025-01-02T01:00:00Z spawn\n2025-01-02T01:00:00Z drive\n2025-01-02T01:00:00Z send sensitive")
	hidden := filepath.Join(home, "outside")
	write(hidden, `{"timestamp":"2025-01-03T09:00:00Z","type":"user","message":{"content":"ignore"}}`)
	_ = os.Symlink(hidden, filepath.Join(claude, "projects", "proj", "00000000-0000-4000-8000-000000000099.jsonl"))
	from := time.Date(2025, 1, 2, 0, 0, 0, 0, time.UTC)
	r, err := Usage(from, from.Add(48*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "sensitive") || strings.Contains(string(data), "wrong-default") || len(r.Sessions) != 3 {
		t.Fatal(string(data))
	}
	want := func(v *int64, n int64) {
		t.Helper()
		if v == nil || *v != n {
			t.Fatalf("want %d: %s", n, data)
		}
	}
	want(r.Total.Turns, 3)
	want(r.Total.Input, 57)
	want(r.Total.CacheRead, 16)
	want(r.Total.CacheCreate, 3)
	want(r.Total.Output, 16)
	want(r.Days["2025-01-02"].Input, 27)
	want(r.Days["2025-01-02"].Uncached, 20)
	want(r.Tools["codex"].CacheRead, 12)
	want(r.Tools["codex"].Uncached, 18)
	want(r.Sunstack.Drives, 1)
	want(r.Tools["codex"].Output, 9)
	want(r.Launchers["work"].Input, 30)
	want(r.Models["recorded"].Output, 7)
	want(r.Sessions[1].Context, 38)
	want(r.Sessions[1].Window, 1000)
	want(r.Sessions[2].Context, 27)
	if r.Sessions[0].Input != nil || r.Sessions[0].Context != nil || !r.Total.Partial || len(r.Days) != 2 || r.Launchers["later"] == nil || r.Sunstack.Starts != 1 || r.Sunstack.Sends != 1 || r.Tools["codex"].CacheCreate != nil {
		t.Fatal(string(data))
	}
}
