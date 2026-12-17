//go:build !windows

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
)

func TestUsageCommand(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := workspaceFixture(t, dir)
	s.tmux(t, "split-window", "-d", "-t", s.pane, "/bin/sh")
	home := envValue(s.env, "HOME")
	at := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339Nano)
	project := filepath.Join(dir, "orchard")
	must(t, os.MkdirAll(project, 0700))
	folder, _ := json.Marshal(project)
	workers, review := standInSID(812), standInSID(813)
	for _, job := range []struct {
		id, model string
		input     int64
	}{{workers, "worker-model", 1264200869}, {review, "codex-auto-review", 1719}} {
		body := fmt.Sprintf(`{"timestamp":%q,"type":"session_meta","payload":{"id":%q,"cwd":%s,"source":"cli"}}
{"timestamp":%q,"type":"turn_context","payload":{"model":%q}}
{"timestamp":%q,"type":"event_msg","payload":{"type":"task_started","turn_id":"turn-1"}}
{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":%d,"cached_input_tokens":101,"output_tokens":25}}}}`, at, job.id, folder, at, job.model, at, at, job.input)
		d := filepath.Join(home, ".codex", "sessions")
		must(t, os.MkdirAll(d, 0700))
		must(t, os.WriteFile(filepath.Join(d, "rollout-"+job.id+".jsonl"), []byte(body), 0600))
	}
	must(t, os.WriteFile(filepath.Join(home, ".codex", "session_index.jsonl"), []byte(fmt.Sprintf(`{"id":%q,"thread_name":"fruit audit"}`, workers)), 0600))
	claudeDir := filepath.Join(home, ".claude", "projects", "orchard")
	must(t, os.MkdirAll(claudeDir, 0700))
	data := fmt.Sprintf(`{"timestamp":%q,"type":"user","cwd":%s,"entrypoint":"cli","message":{"content":"sensitive phrase"}}
{"timestamp":%q,"type":"assistant","message":{"model":"fruit-model","usage":{"input_tokens":100,"cache_read_input_tokens":3000,"cache_creation_input_tokens":400,"output_tokens":90}}}`, at, folder, at)
	must(t, os.WriteFile(filepath.Join(claudeDir, standInSID(814)+".jsonl"), []byte(data), 0600))
	r := sh(t, dir, s.env, "usage", "--since", "7d", "--json")
	expect(t, r, 0, "usage")
	var u core.UsageReport
	must(t, json.Unmarshal([]byte(r.out), &u))
	if u.Tmux == nil || u.Tmux.Sessions != 1 || u.Tmux.Windows != 1 || u.Tmux.Panes != 2 || u.Tmux.Agents != 1 {
		t.Fatalf("tmux: %+v", u.Tmux)
	}
	if len(u.Sessions) != 2 || u.Total.Sessions != 2 || len(u.Reviewers) != 1 || u.Reviewers[0].ID != review || u.ReviewerTotal.Input == nil || *u.ReviewerTotal.Input != 1719 || u.Total.Input == nil || *u.Total.Input != 1264204369 || u.Models["codex-auto-review"] != nil || u.Sunstack.Drives != nil || u.Launchers["codex"].Sessions != 1 || u.Launchers["claude"].Sessions != 1 {
		t.Fatal(r.out)
	}
	for _, args := range [][]string{{"usage"}, {"usage", "--sessions"}} {
		text := sh(t, dir, s.env, args...)
		expect(t, text, 0, "readable usage")
		requireContains(t, text.out, "Overall", "Auto-review", "orchard", "1.26B", "3.50k", "not recorded before")
		if strings.Contains(text.out, project) || strings.Contains(text.out, workers) || strings.Contains(text.out, "sensitive phrase") || strings.Contains(text.out, "fruit audit") != (len(args) > 1) {
			t.Fatal(text.out)
		}
		if len(args) > 1 && strings.Index(text.out, "fruit audit") < strings.Index(text.out, "Day ") {
			t.Fatal("session details preceded totals")
		}
	}
	r = sh(t, dir, s.env, "usage", "--since", "-2d", "--json")
	expect(t, r, 2, "bad period")
	requireContains(t, r.out, `"reason":"usage"`)
}
