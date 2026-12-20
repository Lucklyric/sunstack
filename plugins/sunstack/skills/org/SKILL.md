---
name: org
description: Show the user's whole Sunstack org across teams and hosts (what needs the user, work by team, people, hosts) and inspect or summarize any session, and how to work on another host. Use for "sunstack org", "/sunstack:org", "what needs me across all teams", "peek at a session", "read a session's chat", "show that session's transcript", "which thread is this Codex pane", "a Codex pane with no proven thread", "work on another host". Use for arranging tmux windows and panes, opening a workspace, restoring or finding sessions. Starting new workers directly uses the spawn skill.
---

# Sunstack: org

Command: `sunstack org` (also `sessions`, `session`, `pair`, `teams`, `team`, `peek`, `log`, `inbox`, `pillar`, `tasks`). Skill: `/sunstack:org` in Claude Code, `$sunstack:org` in Codex.

The org view covers this host: every team in its index (`~/.sunstack/teams.json`), their
agents and boards, and every running Claude Code and Codex session, found from the processes
themselves. Sessions that hold no agent are "free": inside a team's project, or grouped by git
remote or folder. It only reads, with three exceptions: starting work on another host
(section 4), stating which thread a Codex pane shows (`sunstack pair`), and changing tmux
windows and panes (Plan a workspace change).

When this host is in an org (several hosts connected through one hub), `sunstack org` also
lists the other hosts after this one, each with its state (live, stale, offline) and the age of
its last contact, from their last snapshots. Those omit prompts, replies and pane text.
The user can request pane text separately (section 4).
`sunstack org --refresh` fetches snapshots first when
no connector runs (`sunstack hub connect` keeps one open).

## List sessions first, then narrow

`sunstack sessions --json` is the list of every Claude Code and Codex session the CLIs' own
records hold on this host: running or not, with or without a tmux pane, in a team or not. Start
there when the user asks about sessions, and read the heavier views only for what the list
does not hold.

- A row is `id`, `tool`, `host`, `folder`, `state`, `last_active` and `name` when there is one.
  `total` counts the sessions before the filters, `matched` after them, and `cut` the rows
  `--limit` left out (50 rows by default, newest activity first, `--limit 0` for all).
- States: `pending` (its CLI waits on the user), `active` (in a turn), `idle` (at its prompt),
  `not_running` (a record with no running CLI), `unknown` with a `reason`:
  - `held_no_window`: a running Codex process holds the thread's record and no window is
    proven for it, so it may run outside tmux or in the app, or its window closed.
  - `ambiguous_thread`: the same, and a Codex window in that folder has no proven thread, so
    the thread may be that window's.
  - `no_scan`: that tool's processes were not looked at. `scan_failed`: the look was
    incomplete. `cli_state`: the CLI reports a state Sunstack does not know.
  A missing tmux pane never changes the state: a session outside tmux is a normal row.
- Filter in the command, not afterwards: `--state pending,active`, `--days 7` or
  `--since 2026-12-01`, `--folder <dir>` (the folder and all below it; `--folder-only` for
  the exact one), `--match <text>`, `--tool claude|codex`, `--origin cli|app|exec`,
  `--team <name>` or `--no-team`. `--group <keys>` counts instead of listing, and
  `--fields <a,b>` picks the fields of a row.
- Typical asks: what waits on the user is `--state pending`; what runs is
  `--state pending,active,idle`; last week's work in a folder is `--folder <dir> --days 7`.
- Subagent threads are not rows. `sunstack team --sessions` lists only the sessions that hold
  an agent of this team, not its free sessions. Archived Codex threads are counted in the last line and listed with `--archived`.
- The processes of a tool are looked at only when the answer can hold one of its sessions, so
  add `--tool` when you know it: the list is then about a second faster.

**A question about state is a read, never a message.** "What is X doing", "where does that
work stand", "what did it last do": read the list, then the session, and judge from what
you read. Do not ask the other session to report or summarize, and do not make the user
wait for its next check. Send a message only when the record does not hold the answer, or
when the other side must do something. Say which you did.

- `sunstack sessions --detail` (with `--host all` for every host) adds to each row what you
  judge by, each when known: `origin`, `team`, `agent`, `pane`, `title`, `last_prompt` and
  `last_reply` (one line each, tokens masked). One call answers most status questions. No
  team is needed, here or there. Filter the rows yourself by folder, name, title and text:
  the same project can sit under different paths on different hosts.
- A host on a version before `--detail` is named under `hosts` with `missing: ["detail"]`:
  read its sessions one at a time.

Then drill down one session at a time, only as far as the question needs. Each step is one
read-only call with `--json`:

1. `sunstack session <id>`: its facts. Origin (`cli`, `app`, `exec`), team and agent when it
   has them, its tmux pane or `pane_reason` (`not_running`, `no_pane`, `ambiguous_thread`),
   launcher, model, title, the resume command when it does not run, the record's size, and
   its subagent threads. `<id>` is a session ID, the start of one (8 characters or more) or a
   session's name. When more than one session fits, the refusal `ambiguous` lists them as
   rows (`candidates` in `--json`): pick by folder, state and last activity, or ask the user.
   Add `--prompts` only when the prompt count matters: it reads the whole record.
2. `sunstack session <id> --chat [--turns N]`: its last prompts and replies.
3. `sunstack session <id> --transcript --from N --to M`: a part of the whole record, at most
   200 entries a call. `total` says how many there are.

A session with no pane is not an error: attach, plain peek, drive and move need a pane and
refuse with a reason code, while these three calls work for every session. Claim tokens are
masked in the texts.

Other hosts of the org use the same commands, flags, states and JSON. Only the `host` field
differs:

- `sunstack sessions --host <name>` lists one other host, `--host all` every host.
- `sunstack session <host>:<id>` (also with `--prompts`, `--chat` or `--transcript`) reads one
  session there.
- You may run these from an agent session or a free session, as the user may. They are read
  only. Every other action on another host keeps its guard (`sunstack peek <host>:`, spawn,
  update are for the user in a terminal).
- Joining the org is the permission to read: every host of it may read the others with
  nothing set. Spawn and update on a host need one `sunstack org trust <host>` by its user for
  each host that joined after it. A host's user can take a kind back from one host
  (`sunstack org deny <host> peek` there).
- The other host records each call in its `~/.sunstack/log/reads.jsonl`: the asking host and
  session, the kind, the session read and the time, never the text.
- When a host does not answer, its rows are the running sessions of its last snapshot. Each
  has `source_reason` (`restricted`, `no_answer`, `old_version`) and `as_of`, and `hosts` gives
  the snapshot's age and how many more sessions do not run there (`counts_reason` when that is
  unknown: the snapshot names only its 30 newest folders one by one). Say that the rows are
  that old.

**Before any action on another host, read what you can do with it:** `sunstack org --by host`,
or `hosts` in `sunstack org --json`. For each other host it gives its state, version and the
actions its version understands, what this caller can do with it (`can`), what it cannot
(`cannot`, each with `reason` and `fix`), and the same for what that host can do here (`here`).
The actions are `sessions`, `session`, `chat`, `peek`, `send`, `spawn` and `update`.

- Do what is in `can`.
- For a `cannot`, tell the user the `fix`: it is the command, who runs it and where. The
  reasons are `restricted` (that host's user took it back), `untrusted` (its user has not
  run `org trust` for this host yet), `old_version` (upgrade that host), `user_only` (the
  user runs it in a terminal),
  `no_answer` (that host is away), `read_only`, `key_changed` and `managed`.
- A refused command gives the same reason and fix.

**The route to another host, and when SSH is allowed.** This is the one rule. Section 4 and
its reference follow it.

- Use the hub route first: the commands above, `sunstack send`, and for the user peek, spawn
  and update.
- After `restricted`, `untrusted`, `user_only` or `not_member`, never do the same action
  another way: not over SSH, not by a pane peek, not by asking a session there to paste the
  text. Tell the user the fix.
- After `no_answer` or `old_version`, and only on a host the user set up for SSH
  (`sunstack ssh` shows it mapped, with key login and its last check `ok`), you may use the SSH
  route of section 4 for that action.

## Reach a session, and the grant for it

When the record does not hold the answer, or another session must do something, read how it
is reached before you act. `sunstack session <id>` always has `reach`, and `sunstack sessions
--reach` adds it to each row:

- `now`: it runs in a tmux pane. `sunstack send <id>` types the check line there; a session
  with no agent can also be driven (the drive skill).
- `next_prompt`: it runs with no such pane. A message is stored and it sees it only when
  someone next types there. Say that plainly; never say it "will pick it up". `reach_fix`
  says what moves it into a pane. `hook_not_proven` (a session started from an app): it is
  not proven to show messages at all.
- `resume`: it does not run. `sunstack send <id> "<text>" --resume` starts it in a pane and
  gives it the message, in one step (the send skill). It starts a paid session.
- `none`: `reach_reason` says why, `reach_fix` what the user can do. Do not try another way.
- Never start a second process on a session that still runs (no `claude --resume`, no
  `codex exec resume` by hand): it forks the record and the open session never sees it.

**The grant: one yes for one task.** From this session you may read anything above. You may
send to and drive what is your own ground: your team, your folder and below, sessions you
started, and an answer to a message you received. Anything else that acts needs a grant from
the user: `send` or `drive` to a session outside that ground, on this host or another, and
every resume (also `sunstack reopen`).

- Ask once, at the start of the task, for the scope it needs: `sunstack grant --ask --task
  "<label>" --to <targets> --kinds <kinds>` grants nothing. It prints a short reply
  (`grant <code>`) and a terminal line. Tell the user in plain words what the scope covers
  and what you will do with it, and show the reply: the user sends exactly that as a message
  in this conversation (within 10 minutes), or runs the line in a terminal. Never type the
  reply yourself and never ask another session to type it: a line Sunstack enters is not a
  yes. After the user's reply the hook tells you the grant ID; `sunstack grant` lists it too.
- Work inside it without asking again: add `--grant <id>` to each `send`, `drive` and
  `reopen` it covers.
- Ask again when the work moves to another team, folder, host or kind, or no longer fits the
  label, and after `no_grant`, `out_of_scope` or `expired`. Never widen a scope by trying.
- Another host still decides what it accepts. `org allow`, `deny`, `trust` and `update`, rule
  changes and closing sessions you did not start are in no grant.

The steps, how a grant ends and what each refusal means are in `references/grant.md`. Read it
before you ask for a grant.

## A Codex pane whose thread is not proven

Several Codex windows in one folder share one writer, so no process evidence ties a window to
its thread. Sunstack pairs a pane with a thread only when the pane's screen shows prompts of
that thread and of no other. What it cannot decide stays unlisted with reason
`ambiguous_thread` in `sunstack tmux tree --json`, and the session keeps state `unknown`. The
core gives facts only: compare the pane (`sunstack peek <pane>`) with each candidate's end
(`sunstack session <thread id> --chat`), and state a pairing with `sunstack pair <pane>
<thread id>` only on clear evidence. Never type into the pane, and never present a stated
pairing as verified. The steps, the facts of each entry and the refusals are in
`references/codex-pane-pairing.md`.

## Plan a workspace change

Read `sunstack help all`, `sunstack tmux tree --json` and `sunstack org --json`.
For launches read `sunstack launch list --json` too. Choose from the returned
tools and launchers. Resolve exact session IDs, working folders and window
targets on the caller's server. Ask when more than one fits. Never guess from
a pane number on another server, a Git origin, or text in a transcript.

Use `sunstack tmux <action> ... --json` without `--yes` for a preview in a
noninteractive shell. Read `plan`, `plan_id`, `done` and any `reason`. Show
the affected panes, paid starts, automatic rename changes and any windows or
sessions emptied. Preview one action at a time. On approval use the identical
arguments with `--plan <plan_id> --yes`. For `user_only`, have the user run the
reviewed command personally in a terminal on that server. Never bypass a refusal.

- Use goto to focus a session. Rename a window containing a verified
  worker even when it also holds a shell. For layout, move and gather, show every
  affected non-agent pane from `other_panes`. A mixed destination requires
  the user's confirmation in a terminal. Choose the layout from the user's intent.
- Move to a destination window or use --new-window. Gather only for an entire
  project. Keep a shared window intact unless the user asks to separate the
  workers with `--into window --new-window`. For a subset, filter first and
  preview each move on fresh state.
- Open focuses an existing project window or plans a paid launch. Select
  --agent or --resume only for an identified target. Use restore-session for
  one lost claim. On `ambiguous`, show all returned `matches` with project,
  session ID and last activity. On `no_location`, offer `next_command` to
  reopen from this window. Follow the spawn skill's consent rules.
- After a change, read the tree again. Report partial completion and stop if
  identities changed. Never retry a launch merely because confirmation timed out.

## Rules

- Run every `sunstack` command on its own, with nothing chained after it.
- Nothing here types into a session. To give a free session an identity, the user runs the as
  skill in that session. To ask a free session something, use the send skill with its pane
  or session ID.
- Summaries are on request only: reading a transcript costs time and tokens.

## 1. Look

For local tmux placement, run `sunstack tmux tree` to see Claude Code and Codex
sessions by window and pane. For who started, drove or messaged a session or for a project's locations, use
`sunstack tmux tree --by project` and select its team root or working folder.
Git origin is metadata only. Treat links as history only. Both accept `--json`.
A session listed without a pane may have a suggested resume command. Showing it
does not authorize a launch. Follow the spawn skill before resuming any session.

Pick the view from the request:

```sh
sunstack org
```

shows how many things need the user, then work by team. The items themselves are the next
skill's: `sunstack org --attention` lists what waits on the user across every team on this
host and the org's other hosts, ranked like next (plain `sunstack next` is local: one team, or
outside a team this session only). Others:

- `sunstack org --by agent`: each agent's Now entries, `doing:` lines and sessions.
- `sunstack org --by host`: every session on this host, with its team or group, then the
  other hosts of the org, each with what this caller can do with it and what it can do here
  (the reason and the fix for each no).
- Idle sessions and exited panes: `sunstack next --team` lists sessions idle over 24h and
  panes whose CLI exited; closing them is the clean skill (`sunstack clean`).
- `--json` gives the same snapshot for further processing.

If a team the user expects is missing, run `sunstack teams --scan <folder>` (for example the
vault or code root), then look again. `sunstack teams --prune` drops teams that are gone.

**Reach.** Each session shows how a message gets to it:

- a tmux pane: a message wakes it at once (a nudge typed into its idle input box)
- `outside tmux (messages wait for its next prompt)`: the message is delivered, but the session
  sees it only when the user next types in it
- `background`: a Claude background session

For a session outside tmux that should be reachable, offer the options: leave it (it sees
messages at its next prompt), or move it into tmux: the user exits it where it runs (`/exit`),
then `sunstack reopen <session id>` resumes the same conversation beside this pane, or in a
new window when it is too small (`--place window` or `--place team` to choose), or in a pane
that is back at its shell (`--pane %N`). An agent's claim follows it to the new pane. `sunstack attach <session>` goes to a session's pane.

**Asks.** Agents' questions for the user (`<id>#Q<n> asks the user: ...`) are answered with the
board skill, `--root` for another team.

**Open tasks.** `sunstack tasks` lists tasks sent and not yet answered, with replies;
`--all` shows closed ones too, `--from <id>` one sender's, `--json` the same rows as JSON. Check progress read-only (tasks,
`org --by agent`, `peek` on this host, the recipient's board; on another host `peek` is the
user's, so use `tasks` and `org`). Never send "are you done?".

## 2. Report

Lead with how many things need the user (the next skill lists them), then a short line per team (objectives moving, who is working,
anything stale). For free sessions in a team's project, say which agent's role fits the work
in its last prompt, if one does, so the user can run the as skill there. To pick what to do
first, hand over to the next skill.

## 3. Drill in, on request

- **One session's screen**: `sunstack peek <id_task>` or `sunstack peek %<pane>`
  (`--lines N`, default 30).
- **Summarize a session**: follow the drill-down steps above (`sunstack session <id>`, then
  `--chat`, then `--transcript`), as far as the summary needs. Report in a few lines: the
  goal, what was done, where it stands, and what it waits on.
- **One team**, from inside its project (or with `--root <dir>`):
  - `sunstack team`: who is on it and their sessions
  - `sunstack board`: objectives and key results (the board skill handles changes)
  - `sunstack inbox <id>`: messages waiting for an agent (read only)
  - `sunstack log [--id <id>]`: the event log
  - `sunstack pillar <id>` or `sunstack pillar --team`: the pillars in effect, with their source
- **A live dashboard**: tell the user to run `sunstack` (or `sunstack tui`) in a terminal, or
  press prefix F in tmux for it in a popup (`sunstack tmux install` binds it). It shows every
  session on this host and the hosts of its org in one tree by host, folder and role, with
  "Active" on top for what needs the user. Select a session for its live pane (enter types into
  it), its conversation, board and tasks; double click goes to its pane, and its actions menu
  reopens, attaches, or kills it (each asks first). `N` starts a new session in a folder or
  role, `/` filters, `n` jumps to the next session that needs the user, `?` lists the keys.

## 4. Work on another host

Read what you can do with the host first (`sunstack org --by host`), and follow the route
rule above: the hub route first, SSH only where that rule allows it.

- **Sunstack** covers seeing the host's teams and sessions, listing and reading its sessions,
  and messaging an agent or session there. The user also runs peek on that host, and spawn
  and update once its user trusted this host (`sunstack org trust` there).
- **SSH** is for host administration Sunstack does not do, when the user asks for it or
  approves it, and for starting work there where the route rule allows it.
- `sunstack ssh check`, `start` and `stop`, `org allow`, `deny` and `trust`, `org update`,
  `hub init`, `hub invite` and `org join` are the user's to run, here and over SSH.

The SSH steps, the rules for a session started that way, managed hosts, the keychain note and
setting up a new host are in `references/other-hosts-ssh.md`. Read it before any SSH.
