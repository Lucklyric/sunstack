---
name: clean
description: Close the Sunstack team's unused sessions and leftover panes in one go (agent and free sessions idle at their prompt with nothing unfinished, spawned sessions that released their agent, panes whose Claude or Codex exited, and claims whose pane is closed), after one confirmation. Use for "sunstack clean", "/sunstack:clean", "sunstack kill --idle", or any request to clean up or close idle, unused, finished or exited sessions or panes, or when there are too many sessions. Closing one named session is the spawn skill. Outside a team, it closes this folder's idle or exited free sessions.
---

# Sunstack: clean

Command: `sunstack clean` (also `kill --idle`). Skill: `/sunstack:clean` in Claude Code, `$sunstack:clean` in Codex.

## Rules

- If there is no Sunstack team here (no `sunstack/PROTOCOL.md` in this folder or above), `sunstack clean`
  covers only this folder's free sessions ("Outside a team" below).
- Run every `sunstack` command on its own, with nothing chained after it, so the user's
  permission rule for `sunstack` matches.
- Closing sessions needs the user's yes, once for the whole list.

## What it closes

`sunstack next --team` shows a `[user]` line when there is something to close.
Read `sunstack clean --json` for the current thresholds in seconds. The CLI checks
all five kinds and decides which items qualify.

- **Idle agent sessions:** in a tmux pane, at their prompt, nothing for the `idle_after_seconds` period (no claim,
  save, `doing` line or transcript change), no taken message and no staged save.
- **Idle free sessions** of this team: in a tmux pane, at their prompt, no transcript change
  for the same idle period, no taken message in their session inbox. A free session that took an agent
  is checked as that agent's session instead.
- **Exited panes:** panes sunstack opened for this team (a spawn or a free session) where
  Claude or Codex has exited and the pane is back at its shell with nothing running (no
  background job). An agent's
  claim on such a pane is dropped too. A window or tmux home closes with its last pane.
- **Released sessions:** panes sunstack spawned for an agent whose session released it (after
  a shutdown or a finished task) and still runs, at its prompt for the `released_after_seconds` period, with no taken
  message in its session inbox. Only the session that released runs there counts: a CLI
  started in that pane later is not closed.
- **Stale claims:** claims whose tmux pane is confirmed closed, as `sunstack release
  <id_task> --stale` drops them. Nothing is closed; the claim goes and its taken messages go
  back to the inbox.

A session whose command still runs in the background (Claude Code shows "1 shell still running")
is at its prompt, but closing it would end the command. `clean` leaves it alone and says so with
`left alone <name>` and the reason, `left_alone` in `--json`. Tell the user which ones stay.

It never closes this session's own pane, and it closes an exited pane only when sunstack opened
it and it runs nothing but its shell. An idle session is closed even in a pane you opened, so
check the list. It checks only taken messages and staged saves for unfinished work: a session
with other work (a Now entry on its board, files it has not saved) should be dismissed instead
(spawn skill), so it saves first. Right before closing, it checks the list again and leaves alone
anything no longer on it.

1. Run `sunstack clean` (no `--yes`). From an agent session it changes nothing: it exits 2,
   lists exactly what would close and ends with the command to run, `sunstack clean --root
   <root> --yes --plan <code>`. Or it says there is nothing to close. (In the user's own terminal it asks
   there instead.)
2. Show the list and ask once: close all / cancel. To keep one open, dismiss or leave it and
   close the others one by one with `sunstack kill "<id_task>"` (or `sunstack kill <label>` for
   a free session) instead.
3. On yes: run that command exactly as printed in step 1. Codex may ask for approval or
   route the command to automatic review. Always get the user's yes first. Each one prints `closed <name>`, or `left
   alone <name>` when it is no longer idle. Errors name what went wrong for each (the reasons
   are as for `sunstack kill`; a pane can be closed and its claim or messages still need a fix).
   - **4 `changed`:** the list changed after the user saw it, and nothing was closed. Show the
     new list it prints and ask again. Never run the new command without a new yes.

Agents never run it for themselves; a lead or PM session runs it only on the user's yes. In a
team it covers this team only.

## Outside a team

In a folder with no team, `sunstack clean` closes the free sessions started for this folder's
group (its git remote, else the folder itself): those idle at their prompt for the same idle period with no
taken message, and those whose Claude or Codex exited. Steps 1 to 3 are the same. Free sessions
elsewhere: list them with `sunstack org --by host` and close one with `sunstack kill <label>`.
