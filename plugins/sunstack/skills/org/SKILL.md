---
name: org
description: Show the user's whole Sunstack org across teams and hosts (what needs the user, work by team, people, hosts) and inspect or summarize any session, and how to work on another host. Use for "sunstack org", "/sunstack:org", "what needs me across all teams", "show all my sessions", "peek at a session", "work on another host". Use for arranging tmux windows and panes, opening a workspace, restoring or finding sessions. Starting new workers directly uses the spawn skill.
---

# Sunstack: org

Command: `sunstack org` (also `sessions`, `teams`, `team`, `peek`, `log`, `inbox`, `pillar`, `tasks`). Skill: `/sunstack:org` in Claude Code, `$sunstack:org` in Codex.

The org view covers this host: every team in its index (`~/.sunstack/teams.json`), their
agents and boards, and every running Claude Code and Codex session, found from the processes
themselves. Sessions that hold no agent are "free": inside a team's project, or grouped by git
remote or folder. It only reads, except for starting work on another host (section 4).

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
  `not_running` (a record with no running CLI), `unknown` with a `reason`. `held_no_window`: a
  running Codex process holds the thread's record and no window is proven for it, so it may
  run outside tmux or in the app, or its window closed. `ambiguous_thread`: the same, and a
  Codex window in that folder has no proven thread, so the thread may be that window's. A missing tmux pane
  never changes the state: a session outside tmux is a normal row.
- Filter in the command, not afterwards: `--state pending,active`, `--days 7` or
  `--since 2026-12-01`, `--folder <dir>`, `--tool claude|codex`, `--origin cli|app|exec`,
  `--team <name>` or `--no-team`.
- Typical asks: what waits on the user is `--state pending`; what runs is
  `--state pending,active,idle`; last week's work in a folder is `--folder <dir> --days 7`.
- Subagent threads are not rows. `sunstack team --sessions` lists only this team's claimed
  sessions. Archived Codex threads are counted in the last line and listed with `--archived`.
- The processes of a tool are looked at only when the answer can hold one of its sessions, so
  add `--tool` when you know it: the list is then about a second faster.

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
- A refused command gives the same reason and fix. Never work around one: not over SSH, not by
  a pane peek, not by asking a session there to paste the text.

## A Codex pane whose thread is not proven

Several Codex windows in one folder share one writer, so no process evidence ties a window to
its thread. Sunstack compares what each pane shows with what each candidate thread records, on
every scan, and pairs them only when a pane shows prompts of one thread and no other pane shows
that thread's prompts. A prompt counts from 20 characters. What it cannot decide stays
unlisted with reason `ambiguous_thread`, and the session keeps state `unknown`. The core gives
facts only. Deciding is your job:

1. Read the facts: `sunstack tmux tree --json`, under `unlisted`. Each entry has the `pane`,
   its place (`where`), the `folder`, `visible_prompts`, `compare` (`no_visible_prompt`,
   `no_match`, `several_match`, `shared_match`, `no_pane`) and `candidates`, each with its
   thread `id`, `record`, `last_active` and `matched` (how many visible prompts it records).
2. Read the pane: `sunstack peek <pane> --lines 80`. Never type into it.
3. Read each candidate's end: `sunstack session <thread id> --chat --turns 5`.
4. Decide only on clear evidence: the pane's last replies or shorter prompts are in exactly one
   candidate and in no other. Then state it: `sunstack pair <pane> <thread id>`. It is refused
   with `held`, `other_folder`, `proven`, `no_cli` or `not_found` when it cannot hold.
5. Otherwise state nothing and tell the user which panes are open and why (an empty or new
   pane, a cleared screen, the same text in two panes). The user can send a prompt with
   `sunstack drive <pane>`, which proves the thread, or say which thread it is.

A stated pairing shows as `pane_proof: stated` (the text view says "pane stated, not
verified"). Sunstack drops it when that CLI exits or a screen contradicts it.
`sunstack pair <pane> --clear` removes it. Never present a stated pairing as verified.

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
- `sunstack org --by host`: every session on this host, with its team or group.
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
- **Summarize a session**: `sunstack org --json` gives its transcript-free facts (title, last
  prompt, last reply, last active, the launcher Sunstack started it with), and under `closed`
  the sessions that ended in the last 7 days. For a fuller summary,
  `sunstack peek <session> --chat --turns 20` prints its last 20 prompts, each with its replies,
  from its transcript, open or closed; report in a few lines: the goal, what was done, where it stands,
  and what it waits on.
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

## 4. Work on another host: sunstack first, SSH for host admin and for starting work there

Before acting on another host, read its state from sunstack: `sunstack org --by host` for its
teams and sessions, `sunstack hub hosts` on the hub for its version and machine name, and
`sunstack ssh` for which SSH aliases share a connection that is open now and can be reused
(`ssh <alias>` then logs in without a new sign-in). Then pick the channel from the task:

- **Sunstack** for everything it covers: seeing the host's teams and sessions, and messaging an
  agent or session there, and listing and reading its sessions. The user also runs peek on
  that host, and spawn and update once its user trusted this host (`sunstack org trust`
  there). These need no SSH, stay within what the other host set, and leave a record.
- **SSH** only for host administration sunstack does not do, such as installing or updating
  other tools, configuration, checking out a repo, copying files, services or debugging. Use it
  when the user asks for that work or approves it, through the user's own SSH host alias.
- **Starting work there, also while the user is away.** On a host the user set up for SSH
  (`sunstack ssh` shows it mapped, with key login and its last check `ok`), you may SSH there
  through the user's alias and run that host's own `sunstack` from the team's folder there:
  `sunstack spawn` (an agent session with `--brief`, or `--free` with `--note`) or `sunstack send`
  a task to an agent there. Do it only when the user's request or your board calls for that work on that host.
  - Use `ssh -o BatchMode=yes <alias> ...`, so it fails instead of waiting for a password.
  - Record it here first: when you work as an agent, a Now entry in your `board.md` that names
    the host, the session or message, and the goal. Otherwise tell the user in your reply. Report
    the session's label and how to attach to it.
  - The brief or note says the work came from an agent on another host and asks the session to check
    with the user before anything consequential. The session runs as the user there, under that
    host's permission rules.
  - A session started this way does not start more sessions on other hosts.
  - If that host's tmux server was not running, the new session may read as signed out (the
    keychain note below). Check it with `sunstack team --sessions` there and tell the user.
- **Never route around sunstack otherwise.** Apart from spawn and send above, when sunstack
  refuses an action (`user_only`, `restricted`, `untrusted`, a read-only host), tell the user the fix it
  names and let them run it or allow it. Do not do the same thing over SSH. `sunstack ssh check`, `start` and
  `stop`, `org allow` and `deny`, and `org update` stay the user's to run, here and over SSH.
- **A managed host** (`(managed, …)` in `sunstack org --by host`) is pulled by the hub over
  SSH and never connects out. Sunstack work there (messages, and the user's peek, spawn and
  update under its grants) goes through the hub, never over the user's own SSH, even where the
  start-work rule above would allow it. Host administration over SSH stays as above, when the
  user asks for it or approves it. On a managed host itself, `send` to another host takes only
  replies (`--reply-to` a message from that host); anything else is refused with `managed_host`.
- Over SSH, run that host's own `sunstack` for its view instead of reading its files directly.
  Never print secrets. Copy secret files only with the user's approval, and never show their
  contents.
- An SSH login cannot read the macOS login keychain, so sign-in checks (Claude, Codex, MCP
  servers) can read as signed out over SSH. Confirm them from a tmux session on that host, or
  peek a session's screen.
- **That host is not in the org yet:** the user creates the org on one host with `sunstack hub
  init`, makes a join code there with `sunstack hub invite`, and runs `sunstack org join <hub>
  --code <code>` on the new host. All three are the user's to run.
- **No SSH to that host yet, or a check fails:** run `sunstack ssh setup <host>` and show the
  user the steps it prints. Setting up SSH, checking it (`sunstack ssh check`) and opening or
  closing a shared connection (`sunstack ssh start` and `stop`) are the user's to run.
