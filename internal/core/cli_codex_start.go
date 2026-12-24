package core

import (
	"encoding/json"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// How Codex is started, resumed, named and asked.

const (
	replyOpen  = "<send_user_message_question_reply>\n"
	replyClose = "\n</send_user_message_question_reply>"
)

// codexAccess: Codex runs in its read-only sandbox, or writes inside its
// folder and reaches the network.
var codexAccess = map[string]string{
	"read-only": " -s read-only",
	"full-auto": " -s workspace-write -c sandbox_workspace_write.network_access=true",
}

func codexModelFlags(model, effort string) string {
	out := ""
	if model != "" {
		out += " -m '" + model + "'"
	}
	if effort != "" {
		out += " -c model_reasoning_effort=" + effort
	}
	return out
}

// codexEnvWords: Codex runs its commands in a shared background process with
// its own environment, so env alone reaches Codex but not the commands it
// runs: the same values go in as shell_environment_policy.set as well.
func codexEnvWords(env map[string]string) (words []string) {
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		words = append(words, "-c", ShellQuote("shell_environment_policy.set."+k+"="+strconv.Quote(expandHome(env[k]))))
	}
	return words
}

// codexReadFile: Codex reads a path in any sandbox.
func codexReadFile(path string) string {
	return "Read the file " + path + " and follow the instructions in it."
}

// codexCommandRan: a command may have changed the window's thread (/new,
// /resume), so the thread a prompt proved is no longer evidence. /rename,
// which Sunstack types itself, keeps the thread.
func codexCommandRan(socket, pane, word string) {
	if word != "/rename" {
		os.Remove(threadBindPath(socket, pane))
	}
}

var codexQuestion = &cliQuestion{
	tool: "request_user_input_async",
	on:   func(p Prompts) bool { return p.CodexPicks == "on" },
	input: func(question string) map[string]any {
		return map[string]any{"questions": []any{map[string]any{"title": question, "options": []any{grantAllow, grantDecline}}}}
	},
	inPrompt: codexPick,
}

// codexPick reads a submitted prompt as Codex's report of one answered
// question. Codex writes it on three lines; drive types one line only.
func codexPick(prompt string) (question, answer string, ok bool) {
	body, open := strings.CutPrefix(prompt, replyOpen)
	body, closed := strings.CutSuffix(body, replyClose)
	var got []struct {
		Answer, Question string
		QuestionItemID   string `json:"questionItemId"`
	}
	if !open || !closed || json.Unmarshal([]byte(body), &got) != nil || len(got) != 1 || got[0].QuestionItemID == "" {
		return "", "", false
	}
	return got[0].Question, got[0].Answer, true
}

// renameCodex titles a new Codex session (§47, §48): Codex has no
// option for it at launch, and takes /rename before the first prompt. It
// waits for Codex to finish starting, and gives up quietly: the title is a
// convenience, and sunstack next says when one is missing.
func renameCodex(socket, pane, title string) {
	renameStarted(socket, pane, "codex", title, 10*time.Second)
}

func renameStarted(socket, pane, tool, title string, wait time.Duration) {
	for end := time.Now().Add(wait); time.Now().Before(end); time.Sleep(300 * time.Millisecond) {
		screen := paneScreen(socket, pane)
		if CLIReady(tool, screen) {
			// typeInto types only into an empty box and presses Enter only
			// on exactly this line.
			typeInto(socket, pane, tool, "/rename "+title)
			return
		}
		if !ReadyForInput(tool, screen) && (hasDialog(screen) || hasMenu(screen)) {
			return // a screen for the user
		}
	}
}
