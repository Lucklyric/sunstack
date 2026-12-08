---
name: next
description: Rank the best next actions for this Sunstack team across setup, what waits on the user, blocked work, board drift and this session's work, then hand the top one to its skill; or take any request typed after it and route it to the Sunstack skill that does it. Use for "sunstack next", "/sunstack:next", "$sunstack:next" with or without a request, "what should I do next", "what needs doing on the team", "what needs me". By default it covers this session, then its team when it is in one. This whole host is `--host`; "across all teams" or "everything that needs me" is `sunstack org --attention`.
---

# Sunstack: next

Command: `sunstack next`. Skill: `/sunstack:next` in Claude Code, `$sunstack:next` in Codex.

## What the user typed

- Nothing after `/sunstack:next` (or `$sunstack:next`), or only a scope ("for the team", "on
  this host", "everything that needs me"), or a question about what to do ("what needs me"):
  rank, steps 1 to 3 below.
- Any other request ("have codex review the diff", "ask the builder whether the export is
  done", "close the review session"): route it, the next section. The user need not know which
  skill does it.

## Route a request

1. Pick the one route that does what the request asks:
   - message, hand off or ask an agent or another session: the send skill
   - have Codex or another Claude Code do something, a co-worker pane: the drive skill
   - start, list, name, dismiss or close a session: the spawn skill (idle sessions and exited
     panes in bulk: the clean skill)
   - check a delivery, agree expected results, write the run map: the verify skill (a property
     that must always hold: the formal-verify skill)
   - objectives, key results, asks: the board skill; a directive for the whole team: the
     direct skill
   - every team, other hosts, attach to a session, open tasks across teams: the org skill
   - add, change or remove an agent: the hire, hr or fire skill
   - take on, recover or hand over an identity: the as, pickup or release skill
   - save an agent's progress: the save skill; before a compaction or `/clear`: the wrap skill
   - messages waiting: the check skill
   - setup, upgrade, migrate, Sunstack broken: the health skill; what keeps failing: the issues
     skill
2. Plain project work with no Sunstack side (edit a file, explain code, run the tests): do it
   in this session, without a skill.
3. When two routes fit about equally, ask once, with them as the options.
4. Say the route in one line ("Routing to the drive skill: Codex reviews the release diff"),
   load that skill and follow it with the request as its input. Its rules all hold: its
   confirmations, approval-gated commands, and one item per yes.
5. When the routed work ends, run `sunstack next` once. Mention only its `[broken]` and
   `[user]` items, in one line, and the `This session:` line if any; no full list unless asked.

## Rules

- Plain `sunstack next` is about this session. Choose the scope by what the user asked, not by
  guess:
  - Default, in a team (`sunstack/PROTOCOL.md` in this folder or above): this session's own
    items first (a session holding an agent: the team's broken checks, then that agent's next
    board entry and its other items; a free session: its own inbox and open tasks), then the
    rest of its team's.
  - `--team`: the whole team's list. A plain terminal with no session gets it too.
  - Default, outside a team: only this session's own items (messages in its inbox, tasks it
    sent that have no reply yet). No board is read, since the session holds no agent.
  - `--root "<dir>"`: that team's list, from anywhere.
  - `--host`: adds this host's own items (its install, the issue log, duplicate sessions, a
    newer release, mail held on the hub) to the default list. Only when the user asks about
    this host or this machine.
  - `sunstack org --attention`: what waits on the user in every team on this host and the
    org's other hosts. Use it only when the user asks about all teams or everything.
  - `--all`: every item instead of the top five, for any of the above.
- The default never widens on its own: this host and the org show only with `--host` or
  `sunstack org --attention`, when the user asked for them.
- Run every `sunstack` command on its own, with nothing chained after it.
- Act on one item per yes. Never run an approval-gated command (`amend`, `hire`, `rename`,
  `fire`, `kill`, `direct`, `answer`, `halt`) without the user's explicit choice for that item.

## 1. Look

```sh
sunstack next
```

It prints the top five for the scope above, ranked, each with a `do:` line:

- `[broken]`: a failed check, a halted team, or this host's missing permission rules
- `[user]`: waits on the user: asks, approvals, migration, decisions, sessions at a prompt,
  agent and free sessions idle over 24h and panes whose CLI exited (in a team), a newer
  release, mail held on the hub
- `[blocked]`: work waiting on another agent, late key results, tasks open too long, and
  outside a team the tasks this session sent that have no reply yet
- `[drift]`: boards to fix at the owner's next save: unaligned, unverified, stale, untidy;
  and tmux windows of the team's sessions that are named after their program (`zsh`, a
  Claude version), named for one task, or whose folder is gone. A window holds several
  sessions, so its name says the context (the project or area), not one task: show the
  suggested `tmux rename-window` and run it only on the user's yes. `sunstack org --attention`
  lists the same for every window on this host, including Claude Code panes the scan does not
  list as sessions ("an unlisted claude (pane %1)").
- `[yours]`: this session's own next board entry when it holds an agent; outside a team, a
  message waiting in this session's inbox (`sunstack check --session`)

After the list, a `This session:` line may name a step for this session's name:

- It has a Sunstack name (its agent's `<project>/<id>:<task>`, or a free session's title) and
  its Claude Code or Codex title differs: `do: /rename <title>`. Only the user types it; you
  cannot rename the session yourself.
- It has no Sunstack name, in tmux: `do: sunstack name <label>`, with the CLI title as the
  label when it can be one, else `<label>` for you to pick (step 2).
- It has no name anywhere, outside tmux: `do: /rename <name>`, with the name for you to pick.
- Nothing to do: the line has no `do:` and only names the session (`named <name> (the CLI
  title matches)`, or `titled "<title>"` outside tmux or in the Codex sandbox). Step 2 still
  checks that name.

## 2. Report

Lead with this conversation. In one line, name the next step for what this conversation is
doing in this project, and the Sunstack skill that fits it, with its arguments: for example
the as skill for a free session doing an agent's work, the save skill for an agent session
with progress not saved yet, the send skill for work another agent owns. Skip the line when
the conversation has no work in progress, and when the team is halted: then lead with the
halt and offer no new work until the user lifts it.

Then give the list in plain words, one line each, in its order. Group several asks from the
same agent into one line. Say what the user gains by doing the first one. Mention items
outside the scope only when the user asks.

Then the session's name:

- **The naming standard**: a short label for the work, not the tool (`release-v0-19`,
  `fix-auth`): lowercase letters, digits and `-`, up to 20 characters. The CLI title is
  `<project>/<label>`; an agent session's is `<project>/<id>:<task label>`.
- A `<label>` or `<name>` placeholder: pick a name by the standard for what this conversation
  is doing and show the line with it filled in.
- Every other name the line shows, check against the standard and against what the last few
  turns of this conversation work on (not how it started). Suggest a new name when:
  - it breaks the standard: a tool or filler word (`claude`, `codex`, `worker`, `session`,
    `test`, `tmp`, `new`, a bare number or `<word>-2`), a sentence or an auto-generated title,
    or a label that says nothing about the work;
  - it no longer fits: the work moved on (a session named `review` that now fixes the login).
    Keep it when the new work follows on from the same task.
- How the new name is set: in tmux, `sunstack name <new label>` (for an agent session, its task
  label), then `/rename` as below. Outside tmux, only the user's `/rename <new name>`.
- Offer one rename per conversation: if the user declines it, do not suggest it again until the
  work changes. Only you judge the standard and the fit; the CLI never does.
- `sunstack name` for this session runs on the user's yes, like any offered item. It titles
  the pane `<project>/<label>` (the project or folder name in front), but this session is busy
  running it, so its Claude Code or Codex title stays: say that the user then runs
  `/rename <project>/<label>` as `sunstack name` prints it, which the next `sunstack next` shows
  too. Never tell the user the titles will match without it.
- In Codex, the sandbox blocks tmux: run `sunstack next` and `sunstack name` outside the
  sandbox (with escalated permissions), or the session's pane cannot be found. A
  `This session:` line about the sandbox means exactly that.

## 3. Offer the first item

Offer this conversation's next step first when the report led with one, else the list's first
item. Ask: do it / pick another / stop. On yes, hand over to the skill that owns it, by its `do:`:

- `sunstack answer ...`, asks, approvals of rule changes: the board skill (asks) or the save
  skill (Proposals, run by the agent that owns them)
- migration, install, health fixes, `sunstack update`: the health skill
- `sunstack clean` (sessions idle over 24h, exited panes): the clean skill
- `sunstack attach ...`, `sunstack hub held`, another host: the org skill
- `sunstack tasks`, blocked work, a session to reach: the org skill, or the send skill for
  a question to the owner
- drift on boards (one line in the short list; `--all` lists them): the board skill's align step
- a halt: tell the user what the halt says; only the user runs `sunstack halt --off`
- `[yours]`: carry on with that entry as this agent and save when it moves; for a waiting
  message, the check skill

After the item is done, run `sunstack next` again and offer the new first item.
