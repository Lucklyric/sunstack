---
name: drive
description: Hand a prompt to a free CLI co-worker in tmux, wait for the turn and read the reply. Use when the user names Codex to do work with any verb, including "use codex", "ask codex", "run codex", "call codex", "have codex review this", "let codex fix it", "tell codex", "get codex to", "delegate this to codex", "with codex", "via codex", "codex cli", "continue with codex", or "resume the codex session" (one that runs; else the send skill's `--resume`). Also for "have GPT review this", "ask the high-reasoning model", "a second claude", "another claude", "drive claude in a pane", "sunstack drive", "/sunstack:drive", a slash command there (`--command`), stopping its turn (`--cancel`), parallel co-workers or checking if a driven session is idle, busy or blocked. A free co-worker is this skill; a Sunstack agent's session is started by spawn and messaged by send. Exclude mentions only about a tool or this session. For requests addressed to Sunstack first, let the ask skill route them.
---

# Sunstack: drive

Command: `sunstack drive` (with `spawn --free`, `name`, `peek`, `kill`). Skill: `/sunstack:drive` in Claude Code, `$sunstack:drive` in Codex.

The other session is a co-worker in a tmux pane. The user sees it work, and it keeps its conversation from one prompt to the next. You hand it a prompt, wait, and read its reply.

## Rules

- Run every `sunstack` command on its own, with nothing chained after it, so the user's
  permission rule for `sunstack` matches.
- Typing into another session's pane goes through this command only. Never type into a pane with tmux keys (Sunstack logs that as `direct_tmux`), and never get a command run in a shell pane to be taken for the user (the org skill's rule "Never get a command run as the user").
- One co-worker per tool in this conversation, reused for every prompt. Start a second one only when the user asks for work in parallel or a fresh context.
- Drive only a session that works as no agent. An agent session gets its work through its inbox (send skill); `drive` refuses it (`agent_session`).
- Never drive a session you did not start or the user did not name: other panes belong to other work.
- Read first. To learn what a session did or where it stands, read its record (`sunstack session <id> --chat`; the org skill, "Read first: start wide, then narrow"). Drive it only for work it must do.
- A session outside your own folder and team that you did not start needs the user's grant, asked once per task in this conversation (`sunstack grant --ask`; the org skill's `references/grant.md`).
- Starting a session starts a paid model session. When the user named the tool ("ask codex ..."), that is the yes. Otherwise ask first.
- The reply is the other session's claim, not a checked fact. Check what matters before you pass it on.
- When a step fails in a way this skill does not cover, leave a note: `sunstack issue "<what happened, at which step>"`.

## 1. Find or start the co-worker

Reuse the co-worker you started earlier in this conversation: you know its name. When you reuse it for work its name no longer fits (it was `review`, now it fixes the login), rename it first and use the new name from then on:

```sh
sunstack name <old name> <new name>
```

The pane title follows (`<project>/<new name>`). If it prints that the CLI title is unchanged, the session was busy or held a draft: go on, it is only the title. Keep the name when the new work is a follow-up of the same task.

If there is none, read `sunstack launch list --json`. Match the requested tool to `versions[].tool` and any requested launcher to `launchers[].name`. Check version warnings and the launcher's model settings. Tell the user which folder it will work in.

```sh
sunstack spawn --free --tool <tool> --name <name> --dir "$PWD" [--read-only | --full-auto] [--model <model>] [--effort <effort>] [--launcher <name>]
```

Choose the co-worker's sandbox. Codex inherits the approval policy in both modes.

- `--read-only` passes `-s read-only` to Codex without enabling network access. Use it for a review, an analysis or a second opinion. Claude Code gets only the tools that read: it cannot write or run any command, so pick Codex when the review needs `git` or tests.
- `--full-auto` passes `-s workspace-write -c sandbox_workspace_write.network_access=true` to Codex, requesting workspace writes and network access. Claude Code accepts edits. Use it only when the user asked the co-worker to change files.
- Neither: the user's own CLI settings. Use this when unsure.
- `--tool agy` (Antigravity CLI), when the user names it: `--full-auto` accepts edits, and `--read-only` is refused, because no mode of it holds. It is driven, waited for and stopped as the others are. It gets no Sunstack messages yet, so use drive, never send. A long prompt goes in as a file, and agy may ask the user before it reads one outside its folder.

Which model, and how hard it thinks:

- The user named a model or an effort ("with opus", "codex on high"): pass it as they said it.
- Otherwise judge from the task, and say your choice in the line that announces the co-worker:
  - Mechanical or narrow work (run the tests, rename, collect facts, a first-pass scan): leave the model, `--effort low`. For Claude Code a smaller model from the selected launcher also fits.
  - Ordinary coding and a routine review: pass neither. The user's own setting is their choice for daily work.
  - Hard work where a miss is costly (a design, a subtle bug, a security or concurrency review, a second opinion on a decision): `--effort high`, and for Claude Code the strongest model available through the selected launcher.
- Pass a Codex model name only when the user gave it or it is one you saw in this session: do not guess names. Support for each effort level depends on the model.

Which account or launcher: when the user names one ("on account 2", "with my work launcher"), add `--launcher <name>` as the spawn skill's "Discover launchers on this host" section says; otherwise leave it out, and the project's or this host's default applies. Spawn prints the launcher it used: say it in the line that announces the co-worker.

Access, model, effort and launcher are fixed for the life of that session: for other ones, start another co-worker.

Report the actual `session:window.pane` and pane ID from the spawn result. Say plainly when it opened outside the current window. On `caller_unknown`, explain the fallback and show the suggested move command. Never assume it opened beside you or move it automatically. If the location could not be verified, say so.

Pick a short name for the work (`review`, `fix-auth`; lowercase letters, digits and `-`, up to 20 characters), not the tool's name: other sessions have co-workers too. The name is how every later command finds it. Codex `/rename` is best effort. Titles and the rest of the naming standard are in the spawn skill ("Name a session").

- **4, "a session called ... is already open here"**: the name is taken. If you started that session, reuse it. If not, pick another name.
- A `sunstack: answered ...` line: a trust screen was answered as the user chose. Say so in one line.
- A `sunstack: waiting at ...` line: the session stopped at a trust screen. Tell the user right away, in your reply, to answer it in that pane. What `sunstack prompts` can answer from now on, and what to tell the user about it, is in the spawn skill ("Start a session", step 4). Then run `sunstack wait <name>` (in the background if you can) before the first prompt; it returns once the screen is answered (see Waiting through a block).
- After compaction or `/clear`, `sunstack org` lists this host's sessions with their names.

The user may also name a session they started themselves ("drive the codex in pane %12"): use the pane ID as `<name>` below.

## 2. Hand it a prompt

```sh
sunstack drive <name> "<prompt>"
sunstack drive <name> --file <brief file>
```

It waits for the session's input box (a session that is still starting is waited for), sends the prompt, waits for the turn to end and prints the reply, read from the session's transcript. A short one-line prompt is typed as it is. Anything longer, or with more than one line, goes in with `--file`: write the brief to a file first.

Write the prompt as a brief the other session can act on alone: the goal, the files or the diff to read, what to leave alone, and what to report. It does not see this conversation.

- A long task: add `--no-wait`. The command returns once the session took the prompt. Carry on with other work, then collect the reply with `sunstack drive <name> --wait`.
- The wait is 600 seconds by default; `--timeout <seconds>` changes it.

### A built-in slash command

```sh
sunstack drive <name> --command "/rename demo"
```

A prompt that starts with `/` goes into a file, so the session would read a file instead of running the command. `--command` types one slash command line as it is and presses Enter once. Nothing is waited for and no reply is printed; the result says whether the command started a turn (Results). Give the command by its full name or its alias, with single spaces and none of `@ $ \`.

- **0**: the line left the input box and the box is back.
- **5 `blocked`** has two cases, and the message says which:
  - "the command was sent": it ran, and a menu or dialog (or no input box) shows now. The screen's last lines are on stdout, and `--json` has `"status":"blocked"`. Tell the user to answer it there. Never send the command again, and there is nothing to `--resume`.
  - "nothing was sent": a menu, an approval prompt or a trust screen was in the way before Enter. `--json` has an empty status. Send the command again once the user has answered. When the message names `--resume`, the line waits in the input box: use `sunstack drive <name> --resume`, never type it again.
- **4 `not_exact`**: the completion menu would run another command. Enter was not pressed. With "nothing was left in the input box", drive removed its own line and the box is empty: send the full command name. With "the line stays in the input box" or "could not confirm the input box is empty", the line is recorded as drive's own: look with `sunstack peek <name>`, and while the line still shows run `sunstack drive <name> --resume`, which tries the removal again and never presses Enter on it. Until then every Sunstack command that types into the pane reports `held_prompt`, not `draft`. Then send the full command name.
- **5 `unconfirmed`**: the line still shows in the input box after Enter. Never send it again; look with `sunstack peek <name>`.
- `draft`, `busy`, `held_prompt`, `not_accepted` and `agent_session` mean the same as for a prompt.

A command may change a Codex window's thread (`/new`, `/resume`). After any command but `/rename`, Sunstack drops the thread it had tied to that pane by a prompt. Where several Codex windows share a folder, `sunstack tmux tree` may then leave them unlisted (`ambiguous_thread`) until the next prompt sent with `sunstack drive`.

## 3. Results

- **0**: the reply is on stdout. `sunstack drive <name> --reply` prints the last reply again.
- **5 `timeout`**: the turn is still running. Wait again with `sunstack drive <name> --wait`, or look at its pane with `sunstack peek <name>`.
- **5 `blocked`**: the session waits at a menu, an approval prompt or a trust screen; the screen's last lines are on stdout. Sunstack keeps the prompt where it stopped. Never send it again yourself: see Waiting through a block.
- **5 `interrupted`**: someone stopped the turn. Ask the user before sending the prompt again.
- **4 `no_grant`, `out_of_scope`, `expired`**: the session is outside your own folder and team and you did not start it. Driving it needs the user's grant: the org skill, "Reach a session, and the grant for it". Show the user the line the refusal prints; add `--grant <id>` once you have one.
- **2 `grant_reply`**: the prompt is a reply to a grant request (`grant <code>`, `grant no`), and only the user types that. Nothing was entered. Do not try another way.
- **1 `no_pane`**: it runs outside tmux, so nothing can be typed into it. A message waits for its next prompt (`sunstack send`). **1 `not_found`** for a session that does not run: `sunstack send <id> "<text>" --resume` starts it and gives it the prompt (the send skill).
- **4 `busy`**: the session is in a turn. Wait for it (`--wait`) or, if the user wants it stopped, `sunstack drive <name> --cancel`.
- `--command`: its result says whether the command started a turn (`turn: started`). Then wait for it with `--wait` before the next prompt, or stop it with `--cancel`; a prompt during it is refused `busy`.
- After `--cancel`: a CLI may put the stopped turn's prompt back into its input box. Drive takes its own prompt out and says so, and the next prompt goes through. When it says the box holds text that was left as it was, the user typed there: tell the user. When it names `--resume`, run that to take the line out. Exit 5 `running`: the turn did not stop; the user stops it in the pane (`sunstack attach <name>`), or wait for it.
- **4 `read_only_viewer`**: someone looks at that tmux read-only (`tmux attach -r`), and a newer tmux then takes no keys from anyone. Tell the user to detach that viewer, then send the prompt again, or use `--resume` when the message says the prompt waits in the input box. A nudge is refused the same way: its message waits in the inbox.
- **4 `draft`**: the user has text (or blank space) in that session's input box. Nothing was sent and their text is as it was. Tell them.
- **5 `unconfirmed`**: Sunstack could not confirm that the session took the prompt. Never send it again. Look with `sunstack peek <name> --lines 80`: if it is still in the input box, tell the user (they press Enter there, or clear it); if it is running, `sunstack drive <name> --wait`.
- **1 `not_accepted`** means Enter was not pressed. Check `sunstack peek <name>`. If drive recorded the line, use `sunstack drive <name> --resume` once the box is visible, or retry the identical prompt once. Drive requires an exact match. Never clear the box or press Enter yourself.
- **4 `held_prompt`** means the pane holds another line from drive that was typed and not entered. Leave it in place and tell the user. For a prompt, only resume when the user wants that original prompt. For a refused command line, `sunstack drive <name> --resume` takes it out and never enters it.
- **1 `exited`**: the CLI in that pane has exited. Start a new co-worker (step 1).
- **1 `no_transcript`** (with `--wait`, `--reply`, `--cancel`): the session has had no prompt yet, or Sunstack cannot find its transcript. Read the pane with `sunstack peek <name> --lines 80`.
- **2 `agent_session`**: the session works as an agent; use the send skill.

## Waiting through a block

A command cannot show you anything while it runs, so a block takes two steps:

1. **Tell the user at once**, in your reply: the pane, what the screen asks (from the lines on stdout), and `sunstack attach <name>` to go there. Never answer a menu or an approval prompt yourself, and never press keys in that pane.
2. **Then wait for their answer**: `sunstack drive <name> --resume` (in the background if your CLI can run commands there). It waits up to 300 seconds (`--timeout` changes it) until the screen is answered, then sends the held prompt, presses Enter on it, or follows its turn, whichever is left, and prints the reply like any drive.
   - **5 `still_blocked`**: nobody has answered yet. Remind the user once, in one line, then run `--resume` again. After two reminders (about 10 minutes), stop and tell the user the prompt waits until they answer.
   - Any other result reads as in Results.

`sunstack wait <name>` waits for the input box without sending a work prompt. It can answer a recognized trust screen under the user's existing `sunstack prompts` settings. When the user asks you in this conversation to get one pane past Codex's hook review, `sunstack prompts trust-own <pane>` trusts only Sunstack's own hooks there (the spawn skill has the rule): never run it on your own.

To wait for several co-workers at once, use `sunstack wait <name> <name> --for idle,pending` (`--any` for the first of them). It only reads states: `idle` says a turn ended, not how, so read each reply with `sunstack drive <name> --reply`. The org skill's `references/sessions.md` has its results.

## 4. When the work is done

Leave the co-worker open while the user may want more from it. Close it when the user says so, or when the work it was started for is finished and the user agrees:

```sh
sunstack kill <name> --yes
```

A session you resumed on another host is closed with `sunstack kill "<host>:<session id>" --yes`
(the spawn skill, Close a session now): it closes at once, as here, so read its reply first.

## Reviews

For "have codex review this": write the brief to a file (what changed and why, the commit range or the files, what kind of findings to report and where to write them), send it with `--file`, and ask for the findings in a file when they may be long. Read that file, check each finding against the code, and report what holds.
