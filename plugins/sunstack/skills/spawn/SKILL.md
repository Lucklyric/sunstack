---
name: spawn
description: Start a Claude Code or Codex session as a Sunstack agent, or a free session, beside this pane or in a new tmux window; list this project's live sessions; name, dismiss or kill one. Agent sessions need a team; a free session outside a team is the drive skill. Use for "sunstack spawn", "sunstack launch", "start it on account 2", "use my work launcher", "which account do sessions start on", "sunstack name", "rename this session", "give this session a name", "/sunstack:spawn", "start a session for builder.alice", "sunstack team --sessions", "close the session for builder.alice", or a message waiting for an agent with no live session.
---

# Sunstack: spawn

Command: `sunstack spawn` (also `team --sessions`, `name`, `dismiss`, `kill`). Closing everything idle at once is the clean skill. Skill: `/sunstack:spawn` in Claude Code, `$sunstack:spawn` in Codex.

## Rules

- If there is no Sunstack team here (no `sunstack/PROTOCOL.md` in this folder or above), starting,
  naming or closing a free session is the drive skill's, and needs no team. An agent session
  needs one: say so in one line and stop; the health skill sets one up.
- Act only on this folder's team. Work for another team goes to it as a task, and then you stop;
  acting in it yourself needs the user's explicit yes (`sunstack/PROTOCOL.md`, "Work only in
  your own team").
- Run every `sunstack` command on its own, with nothing chained after it.
- When a step fails in a way this skill does not cover, or you had to work around Sunstack, leave a note: `sunstack issue "<what happened, at which step>"`, never message or brief text. Failed commands are already recorded.
- Starting a session starts a paid model session: confirm with the user every time (agent,
  tool, task label, first instruction). Closing one needs a confirm too. Two exceptions: a
  free co-worker for the drive skill when the user named the tool ("ask codex ..."), and
  starting work on another host over SSH when the user's request or your board calls for it
  (the org skill, section 4).
- `spawn` needs tmux installed. Prefer a verified caller pane. If the caller's pane is
  unknown, Sunstack opens a new window in its verified tmux session or uses the team
  or folder home. Without tmux
  (`no_tmux`), give the user the steps to start it themselves: open a terminal in the project,
  run `claude` or `codex`, then `/sunstack:as <id>` (Codex: `$sunstack:as <id>`).

## Where things are

```sh
sunstack team --sessions
```

Lists every live session: name (`<id>_<task>`), tool, host, tmux place, and the command to
resume it. `sunstack team` shows the same per agent.

## Discover launchers on this host

Read `sunstack help all` and `sunstack launch list --json` before choosing.
Use the returned tools, launcher names, model constraints and version warnings.
Ask if the choice is unclear. Never run a switcher to discover its version.

A launcher is a named way this host starts Claude Code or Codex: a command (for example an
account switcher such as `cswap run 2 --`), environment variables and options (model,
permission mode). Definitions live only on this host (`~/.sunstack/launch.json`); projects and
agents carry only a launcher's name.

- Spawn picks one by name: `--launcher <name>` (the user named it now), else the agent's
  `launcher:` in its `role.md`, else the project's `sunstack.json` (`"launcher"`), else this
  host's default, else the plain CLI. An undefined explicit choice is refused. An undefined
  inherited default is skipped with a note.
  Spawn prints the launcher it used and why: tell the user in one line.
- When the user names an account or a way to start, match it against the
  current definitions. If none fits, show the proposed command and ask before
  changing configuration. Never put secrets in a definition.
- After that spawn, ask once whether to keep it: only this time (nothing to write), this agent
  (`launcher: <name>` in its `role.md`, through the save skill's approval step), this project
  (`sunstack launch use <name> --project`, then commit `sunstack.json`), or every session on
  this host (`sunstack launch default <tool> <name>`).

### A model for the session

The user may name a model ("with opus", "use kimi", "codex on high"). The launcher stays the
account or wrapper; the model is either set by the launcher itself or passed to the CLI:

- `sunstack launch` shows each launcher's models: `runs <model> itself` (its command picks the
  model, so a session on it gets no `--model`), `models a, b (passed as --model)`, or
  `any model (--model)`. Match the user's words to it yourself: "kimi" fits a launcher that runs
  `kimi-k3.1-pro`, "opus" one that lists `opus` or takes any model on the account the user means.
- Spawn with `--launcher <name>` and, unless that launcher runs its own model, `--model <name>`;
  `--effort <level>` goes to the CLI either way. Agent sessions take them as free sessions do.
- A launcher that runs another model refuses (`model_fixed`): pick a launcher that runs the asked
  one. A model outside a launcher's list is passed with a note: say it in one line.
- No launcher fits, or the model information is missing: ask the user which launcher, then offer
  to record it (`sunstack launch set <name> ... --model <m>` or `--models "a,b"`).

### An agent's launchers

An agent is one person who can work on any CLI, launcher and model. Its `role.md` may limit
them with `launchers: [<name>, ...]` (tool names mean the plain CLIs); without the
line, any launcher. Spawn skips launchers outside the list, and refuses an asked one
(`not_allowed`). Then ask the user: start it on one of the listed launchers, or add the new one
to the agent's `launchers:` (through the save skill's approval step) and spawn again. Never
hire another agent of the same role just to use another launcher or model.

## Start a session

1. Choose the agent (rank as in the as skill's "Pick the agent"), the tool (default: the
   agent's `tool:` in its `role.md`, else the one this session runs), the launcher and model
   when the user named one (above), a task label (up to 20 characters), and a one-line first
   instruction (no single quotes), for example "handle message <id>" or "work on KR2".
2. Prefer the caller, then the largest fitting sibling, then a matching project window in this
   tmux session before creating a window. A different project prefers its own matching window.
   Offer another place only with a reason, and say it in the
   plan:
   - `--place window`, a new window in this tmux session, when the user asked for one;
   - `--place team`, the team's home (a tmux session `ss-<team>-<id>` with one window per
     agent), when the user wants it out of sight; `sunstack attach <session>` finds it later.
   - `--near <session>` (a label, a name or a session ID), when the user wants the new pane
     next to another session's pane. It splits that session's own pane (to the right when the
     pane is wide enough, else below) and never falls back to another place: `not_found` or
     `no_pane` (no such session, or it has no live pane), `other_server` (it runs on another
     tmux server) and `no_room` (its pane is too small to split, or its window is zoomed) open
     nothing. Tell the user the reason and offer the default place. It does not go with
     `--place`, and it takes a session, not a tmux pane ID.
   If the new session is for a piece of work with a result, write a task brief (the send
   skill's template: Goal, Scope, Done when, Verify, Report) to a file and pass it with
   `--brief`; the session finds it in its inbox as its first task.
   When another live session of the same agent edits the same git checkout, decide from the
   tasks: if their files may overlap, put the new session's work in its own git worktree and
   say so in the brief's Scope (the folder and branch). Sessions that only read, or touch
   separate files, share the checkout.
3. Show the plan (agent, tool, task, first instruction, brief, place) and ask:
   start / edit / cancel.
4. On yes:

   ```sh
   sunstack spawn "<id>" --tool <tool> --task "<task>" --note "<first instruction>"
   ```

   Add `--place window`, `--place team` or `--near <session>` for another place the user chose in the plan, and then
   add `--yes`, which says the user asked for that place: without it the CLI refuses another
   place from an agent session. Add `--brief "<brief file>"` for a task brief. It opens a pane
   in the project root, reports its location, claims the agent and starts the CLI
   with a first prompt that takes on the identity. The new session may stop at its first-run
   prompts (sign-in, Codex's hook review, Claude Code's folder trust check); tell the user which
   pane to look at.
   - For every start, including free sessions, tell the user the actual `session:window.pane`
     and pane ID from the result. Say plainly when it opened outside the current window.
     On `caller_unknown`, explain the fallback and show the suggested move command.
     If the location could not be verified, say so. Never promise adjacency or move it automatically.
   - A `sunstack: answered ...` line: a trust screen was answered as the user chose
     (`sunstack prompts`); tell the user in one line. A `sunstack: waiting at ...` line names
     the pane and the screen; tell the user right away to answer it there
     (`sunstack attach <name>`), then run `sunstack wait <pane>` (in the background if you can).
     Exit 5 `still_blocked` after 300 seconds: remind the user once, then run it again; after
     two reminders, stop and say the session waits for them.
     When it suggests `sunstack prompts`, tell the user once, plainly: for Codex, "Trust all"
     trusts every pending hook in Codex's list, not only Sunstack's, and with on it is picked
     in every Codex pane in tmux that shows the review, also ones Sunstack did not start
     (the hub connector looks every few seconds; `sunstack prompts sweep` looks now and lists
     the panes that wait); for Claude, it answers
     "Yes, I trust this folder" only in a team folder, in sessions Sunstack starts. To choose, the user runs
     `sunstack prompts --codex-hooks <on|off>` or `--claude-folders <on|off>` in their own
     terminal (on: answer it from now on, off: never); it is refused from this session.
   - A window Sunstack opens is named for the project (a window holds several sessions and
     tasks, so never one task's name); the tmux session is the user's own. A `sunstack: this
     tmux window is named after its program` line means the session was split into a window
     tmux still names after `zsh` or a CLI version: use the org skill to preview a checked window rename,
     with a name for the window's context, and run it only on the user's yes.
   - A `warning:` line means the CLI was not seen running a few seconds after launch: it may
     be at a login or trust prompt, or have exited. Tell the user which pane to look at.
   - **4 `task_taken`**: another session of that agent already has this task label; pick
     another.
   - **4 `team_full`**: the team already has `max_sessions` live sessions (`sunstack/TEAM`,
     default 6); the error lists them with their `doing` lines. Offer to close the idle ones first
     (`sunstack clean`, the clean skill), to finish one (dismiss) or
     to start it anyway; only on the user's yes rerun with `--over-cap`. A lead handing out
     many tasks starts the next session when one finishes, not all at once.
   - **2 `missing_brief`**: the brief lacks the labels named; fill them in. Nothing was opened.
   - **1 `halted`**: the team is halted (the error gives the reason). Tell the user; only
     they end it with `sunstack halt --off`.
   - **1 `home_taken`**: a tmux session with the home's name exists but sunstack did not make
     it; ask the user to rename or close it, or use the default place or `--place window`.
   - **1 `no_tmux`**: tmux is not installed; give the manual steps above.
   - **1 / 2 other**: show the error.

To give it work, send a message (send skill) to the new session name.

## Start a free session

A plain Claude or Codex session that holds no agent, for work outside the team's roles:

```sh
sunstack spawn --free --tool <tool> [--name <label>] [--title "<title>"] [--note "<first prompt>"] [--dir <folder> | --beside <session>] [--near <session>] [--read-only | --full-auto]
```

For a free Codex session, `--read-only` passes `-s read-only` without enabling network access.
`--full-auto` passes `-s workspace-write -c sandbox_workspace_write.network_access=true`,
requesting workspace writes and network access. Both inherit the approval policy.
Support for each effort level depends on the model. Agent sessions inherit the user's permissions.

It follows the same placement and reporting rules as an agent session, working in the team root, in `--dir` (relative to the team root),
or in the folder of the session named by `--beside`. `--beside` takes only that session's folder; `--near <session>` puts the pane next to it. Started from a tmux server other than the
default one, it always opens in the team's home, where free sessions are found and counted. Its label (`--name`, else `<tool>-<n>`)
names it in the org view, in `sunstack attach` and in `sunstack kill`. It counts toward
`max_sessions` like any session. Confirm with the user first: it starts a paid session.

## Name a session

```sh
sunstack name "<name>"                # this session
sunstack name "<session>" "<name>"    # another one: its label or session ID
```

It works for any session in a tmux pane, in a team or not, also one Sunstack did not start.
Pick a short name for what the session works on. An agent session's name is `<id>_<label>`,
so the name is its task label (up to 20 characters) and only that session changes it; any
other session takes a label of up to 20 characters. Lowercase letters, digits and `-`. The
org view, `sunstack attach` and `sunstack kill` use the new name. The title (tmux pane,
Claude Code, Codex) says the project: `<project>/<id>:<task>` for an agent session,
`<project>/<label>` for any other session, where the project is that session's own folder (its
team, else the folder as `spawn --free` names it), never the caller's. Only when the user asks for a title of their own,
pass it with `--title "<title>"` (on `spawn --free` or `sunstack name`); it is kept as given. The
title Claude Code or Codex shows is the user's: when the command prints a `do:` line
(`/rename <title>`), pass it on. Codex `/rename` is best effort. Sunstack tries it for a free Codex session started without a first prompt.

## Ask a session to finish

```sh
sunstack dismiss "<id or id_task>"
```

This sends a `shutdown` message (and a nudge). The session saves and releases; it is done
when `sunstack team --sessions` no longer lists it. Prefer this: nothing is lost.

## Close a session now (kill)

Only when the user asks for it, or a session is stuck and the user agrees. It closes that
one session's tmux pane at once; unsaved work in it is lost.

1. Name the exact session (`sunstack team --sessions`); if the agent has several, ask which.
2. Tell the user what will close and that unsaved work is lost; ask: close / cancel.
3. On yes:

   ```sh
   sunstack kill "<id_task>" --yes
   ```

   Codex may ask for approval or route the command to automatic review. The claim is dropped and messages the
   session had taken go back to the inbox.
   - **1 `no_pane`**: the session is not in a tmux pane sunstack knows; the user closes it.
   - **1 `not_running`**: the pane no longer runs that CLI, so it is left alone; tell the user.
   - **2 `missing_arguments`**: several sessions; ask which.
   - **2 `self`**: that is this session's own pane; the user closes it.

From a terminal, the user can run `sunstack kill <id_task>` directly; it asks for
confirmation.
