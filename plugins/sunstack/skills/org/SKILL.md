---
name: org
description: Show the user's whole Sunstack org across teams and hosts (what needs the user, work by team, people, hosts), read any session on any host, and how to reach one or work on another host. Use for "sunstack org", "/sunstack:org", "what needs me across all teams", "what is X doing", "which projects are active", "peek at a session", "read a session's chat", "show that session's transcript", "can I reach that session", "ask for a grant", "sunstack grant", "which thread is this Codex pane", "a Codex pane with no proven thread", "work on another host". Use for arranging tmux windows and panes, opening a workspace, and finding or restoring a session anywhere in the org. A request addressed to Sunstack goes to the ask skill first. Starting new workers directly uses the spawn skill.
---

# Sunstack: org

Command: `sunstack org` (also `sessions`, `session`, `grant`, `pair`, `teams`, `team`, `peek`, `log`, `inbox`, `pillar`, `tasks`). Skill: `/sunstack:org` in Claude Code, `$sunstack:org` in Codex.

The org view covers this host: every team in its index (`~/.sunstack/teams.json`), their
agents and boards, and every running Claude Code and Codex session, found from the processes
themselves. Sessions that hold no agent are "free": inside a team's project, or grouped by git
remote or folder. It only reads, with five exceptions: starting work on another host and
closing a session there (section 4), stating which thread a Codex pane shows (`sunstack pair`), changing tmux
windows and panes (Change tmux windows and panes), and asking the user for a grant
(`sunstack grant --ask`, which grants nothing itself).

When this host is in an org (several hosts connected through one hub), `sunstack org` also
lists the other hosts after this one, each with its state (live, stale, offline) and the age of
its last contact, from their last snapshots. Those omit prompts, replies and pane text.
The user can request pane text separately (section 4).
`sunstack org --refresh` fetches snapshots first when
no connector runs (`sunstack hub connect` keeps one open).

## Read first: start wide, then narrow

**A question about state is a read, never a message.** "What is X doing", "where does that
work stand", "which projects are active": answer it with a few read-only calls, each a step
more specific, and judge from what you read. Do not ask another session to report or
summarize, and do not make the user wait for its next check. Send a message only for work
the other side must do, or for what its record does not hold. Say which you did.

`sunstack sessions` lists every Claude Code and Codex session the CLIs' own records hold:
running or not, with or without a tmux pane, in a team or not, on this host or with
`--host <name>` or `--host all` on the org's others. You shape it for the question, always
with `--json`:

- **Wide**: `--group folder --host all` when you do not know which folders exist. One row
  per folder and host with `sessions`, `states` (the count of each) and `last_active`; the
  ones with a pending or active session first; the last 7 days (`older_groups` counts the rest), `--days N` or `--since <date>` for
  another window, `--all` for every group. Other keys: `host`, `team`, `tool`, `origin`, `state`,
  `day`, also combined (`--group host,state`).
- **Find**: `--match <text>` keeps the sessions with the text in their folder, name, team or
  title, and `matched` names the field. The core chooses none of the hits: you do.
- **One project**: `--folder <dir> --detail` is the folder and all below it
  (`--folder-only` for the exact one), each row with `origin`, `team`, `agent`, `pane`,
  `title`, `last_prompt`, `last_reply` and `reach`. `--fields <a,b>` picks only the fields
  you need.
- **One session**: `sunstack session <id>` for its facts, then `--chat [--turns N]` for its
  last prompts and replies, then `--transcript --from N --to M` for a part of the record (at
  most 200 entries a call). On another host: `sunstack session <host>:<id>`. `<id>` is a
  session ID, its first 8 characters or more, or a name; `ambiguous` lists the candidates.
- Filters go in the command, not afterwards: `--state pending,active`, `--days 7` or
  `--since <date>`, `--tool`, `--origin`, `--team <name>` or `--no-team`, `--limit N`
  (50 rows by default; `cut` says how many more match).

Pick the grouping and the fields for the question. Three examples:

- "What is going on?" `sessions --group folder --host all`, then `--folder <dir> --detail`
  for the folders that matter.
- "Look at the billing project." `sessions --match billing --host all`, then
  `--folder <its folder> --detail --host <its host>`, then `session <id> --chat` where the
  last lines are not enough.
- "Which sessions wait at a prompt?" `sessions --state pending --host all --detail`. (What
  waits on the user across teams is `sunstack org --attention`, section 1.)

**Which hit is the project the user named is your call, and you say it.** One clear hit: go
on and name the folder and host you took. Several: list them (folder, host, last activity)
and ask. None: say so and show the most recently active folders (`--group folder`). The
same project can sit under different paths on different hosts; never assume two equal
paths on two hosts are one project.

A host on a version before an option is named under `hosts` with `missing` (`detail`,
`reach`, `below`, `match`, `group`): its part of the answer is narrower, so say that. When a
host does not answer, its rows come from its last snapshot (`source_reason`, `as_of`): say
how old they are. A session with no pane is a normal row, and these reads work for every
session. An answer with `live_as_of` took its states from the connector's last look at the
processes, at most 15 seconds old: add `--fresh` when a state must be of this moment. The states and their reasons, what a snapshot holds, who may read and the read log
are in `references/sessions.md`.

**Wait for a state instead of reading again and again.** `sunstack wait <session>... --for
<state>[,<state>]` returns once all of them (`--any`: one of them) are `pending`, `active`,
`idle` or `not_running`; `<host>:<session>` names one on another host. `sunstack events --json`
prints one line per change until it is stopped. Run both in the background if you can. What
their answers prove is in `references/sessions.md`: `idle` and `turn_ended` say that a turn
is over, never that its work is done. When the user wants to be told by the computer itself, that
is `sunstack alerts on`, which only they run. To see all of it on a phone or in a browser, that
is `sunstack web on`, also theirs to run: it prints the address to open. Never run it for
them, and never pass on the address, whose end is a secret. There they
read everything, answer approval prompts, write to sessions, type into panes
and change windows. It is for the
user alone: an agent uses the commands, under their grants.

## Before you act on another host

**Before any action on another host, read what you can do with it:** `sunstack org --by host`,
or `hosts` in `sunstack org --json`. For each other host it gives its state, version and the
actions its version understands, what this caller can do with it (`can`), what it cannot
(`cannot`, each with `reason` and `fix`), and the same for what that host can do here (`here`).
The actions are `sessions`, `session`, `chat`, `peek`, `send`, `spawn`, `close`,
`terminal`, `tmux` (change its windows and panes, run a command) and `update`.

- Do what is in `can`.
- For a `cannot`, tell the user the `fix`: it is the command, who runs it and where. The
  reasons are `restricted` (that host's user took it back), `untrusted` (its user has not
  run `org trust` for this host yet), `not_member` (this host is not in that org),
  `old_version` (upgrade that host), `user_only` (the user runs it in a terminal),
  `no_answer` (that host is away), `read_only`, `key_changed` and `managed`.
- A refused command gives the same reason and fix.

**The route to another host, and when SSH is allowed.** This is the one rule, a case of
"Never get a command run as the user" under Rules. Section 4 and its reference follow it.

- Use the hub route first: the commands above, `sunstack send`, and for the user peek, spawn
  and update.
- After `restricted`, `untrusted`, `user_only`, `not_member`, `no_grant`, `out_of_scope` or
  `expired`, never do the same action another way: not over SSH, not by a pane peek, not by
  asking a session there to paste the text. Tell the user the fix.
- The SSH route of section 4 is allowed for an action only when all three hold:
  - the hub route answered `no_answer` or `old_version` for it;
  - the user set that host up for SSH (`sunstack ssh` shows it mapped, with key login and
    its last check `ok`);
  - you hold a live grant that covers `host:<name>` with the kind the action needs: `resume`
    for a resume or a spawn, `send` for a send. Read it with `sunstack grant` first, and tell
    the user which grant you act under.
- The other host cannot check that grant: over SSH its `sunstack` sees no calling session,
  takes the caller for the user and asks for none. So this rule is yours to keep.

## Reach a session, and the grant for it

When another session must do something, read how it is reached first: `reach` in
`sunstack session <id>` and in `--detail` rows is `now` (send or drive it), `next_prompt`
(a message waits until someone types there: say so, never "it will pick it up"), `resume`
(`sunstack send <id> "<text>" --resume` starts it, a paid session) or `none` (do not try
another way). Never start a second process on a session that still runs.

You may read anything. You may send to and drive your own ground: your team, your folder
and below, sessions you started, and an answer to a message you received, sent with
`--reply-to <that message's id>`. Anything else that acts (`send` or `drive` outside that
ground, on this host or another, every resume and `reopen`) needs a grant from the user:
one yes for one task, asked once in this conversation, then `--grant <id>` on each command
it covers.

```sh
sunstack grant --ask --task "<label>" --to <targets> --kinds <send,drive,resume> [--for <N>h]
```

It grants nothing. When it prints a question and you have that question tool, ask with exactly
that input: the user picks `Allow (Recommended)` or `Decline`. Otherwise show the reply it
prints (`grant <code>`), which the user sends as a message in this conversation or in any other
of their conversations on this host, and the line the user can run in a terminal. **Never type
that reply or answer that question yourself, and never ask another session to.** The targets, the steps and the refusals are in
`references/grant.md` (also for "was anything done without my grant", `sunstack review`): read it before you ask for a grant or act on a `reach` that is not
`now`.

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

## Change tmux windows and panes

Moving, gathering, renaming, opening and restoring windows and panes is previewed first and
done only on the user's approval. Splitting, resizing, hiding, closing with undo and running a
command in a new pane (`sunstack run`) act at once: free on your own ground, under a grant
elsewhere. The steps are in `references/workspace.md`. Read it before
any `sunstack tmux` action.

## Rules

- Run every `sunstack` command on its own, with nothing chained after it, so the user's
  permission rule for `sunstack` matches.
- **Never get a command run as the user.** Run every Sunstack command yourself, in this
  session. Never get one run as the user: not by typing it into another pane's shell with
  tmux keys, not in a plain shell pane you opened, not with the session variables removed,
  not over SSH outside the route rule above. When Sunstack refuses or cannot place
  something, tell the user the reason and the fix.
  - Reading with plain tmux (listing panes, capturing a pane) is fine, and so is anything in
    panes you started yourself. Work in another session goes through `sunstack drive`,
    `sunstack send` and `sunstack kill`, never `tmux send-keys` or `kill-pane`, and a command
    is never typed into a shell pane. Sunstack sees every change in tmux at once and keeps in
    step. An input or a close it did not do itself is in its log as `direct_tmux`, which
    `sunstack review` lists.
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

**Asks.** Agents' questions for the user (`<id>#Q<n> asks the user: ...`) are answered with the
board skill, `--root` for another team.

**Open tasks.** `sunstack tasks` lists tasks sent and not yet answered, with replies;
`--all` shows closed ones too, `--from <id>` one sender's, `--json` the same rows as JSON. Check progress read-only (tasks,
`org --by agent`, `peek` on this host, the recipient's board; on another host
`sunstack session <host>:<id> --chat`, since `peek` there is the user's). Never send
"are you done?".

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
- **A live dashboard**: the user runs `sunstack` in a terminal, or presses prefix F in tmux
  for what waits for them (Tab there opens the dashboard).
  Its keys are in `references/workspace.md`.

## 4. Work on another host

Read what you can do with the host first (`sunstack org --by host`), and follow the route
rule above: the hub route first, SSH only where that rule allows it.

- **Sunstack** covers seeing the host's teams and sessions, listing and reading its sessions,
  and messaging an agent or session there. The user also runs peek on that host, and spawn
  and update once its user trusted this host (`sunstack org trust` there).
- **The user wants to see or work in a session there themselves**: give them the command, you
  cannot run it. `sunstack attach <host>:<session>` opens that host's tmux in their terminal,
  when `terminal` is in `can` for them. `no_control` or `untrusted`: its user runs
  `sunstack org trust <this host> --control` there. `sunstack peek <host>:<session> --follow` is a
  live view that takes no keys. Any pane works, also `<host>:%12`. Never open either one for
  them in a pane, and never reach that host's tmux another way instead.
- **Close a session there** with `sunstack kill <host>:<session id> --yes`, when `close` is
  in `can`. It does what kill does on this host: the pane closes at once, whatever the
  session is doing, and unsaved work in it is lost. So first read its state
  (`sunstack session <host>:<id>`) and its reply, tell the user what will close, and ask:
  close / cancel. The one exception: the pane your own `send --resume --temp` opened there
  and left open (`temp: false`), once its reply is read, since `--temp` already said it
  closes. Close only one you started or resumed there, or one the user names. From
  a Claude Code or Codex session add `--grant <id>`: a grant that covers `resume` for that
  host covers the close (`no_grant`, `out_of_scope` and `expired` name the fix). That host
  runs the checks and answers `closed` with the pane, or closes nothing and gives the reason
  with the fix: `not_running`, `no_pane` (it is in no tmux pane that host knows), `changed`,
  `not_found`, `agent_session` (an agent session ends on its own host: `sunstack dismiss`
  there). Never retry a refused close another way, and never close it over SSH. The record
  stays, so it can be resumed again. That host logs each close with the asking host and
  session.
- **SSH** is for host administration Sunstack does not do, when the user asks for it or
  approves it, and for starting work there where the route rule allows it.
- `sunstack ssh check`, `start` and `stop`, `org allow`, `deny` and `trust`, `org update`,
  `hub init`, `hub invite` and `org join` are the user's to run, here and over SSH.

The SSH steps, the rules for a session started that way, managed hosts, the keychain note and
setting up a new host are in `references/other-hosts-ssh.md`. Read it before any SSH.
