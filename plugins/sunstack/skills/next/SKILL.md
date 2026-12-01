---
name: next
description: Rank the best next actions for this Sunstack team across setup, what waits on the user, blocked work, board drift and this session's work, then hand the top one to its skill. Use for "sunstack next", "/sunstack:next", "what should I do next", "what needs doing on the team", "what needs me". By default it covers this session, then its team when it is in one. This whole host is `--host`; "across all teams" or "everything that needs me" is `sunstack org --attention`.
---

# Sunstack: next

Command: `sunstack next`. Skill: `/sunstack:next` in Claude Code, `$sunstack:next` in Codex.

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
- `[drift]`: boards to fix at the owner's next save: unaligned, unverified, stale, untidy
- `[yours]`: this session's own next board entry when it holds an agent; outside a team, a
  message waiting in this session's inbox (`sunstack check --session`)

After the list, a `This session:` line appears when this session has a Sunstack name (its
agent's `<project>/<id>:<task>`, or a free session's title) and its title differs. Its `do:`
is for the user: `/rename <title>`, in Claude Code or Codex. You cannot rename
the session yourself.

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

Then the `This session:` line, if any, as the step the user takes.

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
