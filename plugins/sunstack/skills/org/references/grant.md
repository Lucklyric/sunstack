# Reach, and the grant: one yes for one task

Part of the org skill ("Reach a session, and the grant for it").

## Reach

`sunstack session <id>` always has `reach`, and `sunstack sessions --reach` or `--detail` adds
it to each row:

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


## The grant

From this session you may read anything above. You may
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


The steps:

1. At the start of a task that needs it, decide the scope once: which sessions, folder, team
   or host; which kinds (`send`, `drive`, `resume`); a short task label; how long (8 hours
   unless the work needs more, 24 at most). Ask for no more than the task needs.
2. Run `sunstack grant --ask --task "<label>" --to <targets> --kinds <kinds>`. It grants
   nothing: it records the request for 10 minutes and prints the reply `grant <code>` and a
   terminal line. Tell the user the scope in plain words and show the reply. The user says
   yes by sending exactly `grant <code>` as a message in this conversation, or by running
   the line in a terminal. `grant no` drops the request. You cannot give yourself a grant:
   never type the reply, never have another session type it, and never try another way.
   When the hook's line with the grant ID does not show after the user's reply, read it
   with `sunstack grant`.
3. Work inside it without asking again: add `--grant <id>` to each `send`, `drive` and
   `reopen` it covers. `sunstack grant` lists your live grants.
4. Ask again, with a new `--ask` line, when the work moves to another team, folder, host or
   kind, or no longer fits the label. A refusal says which: `no_grant`, `out_of_scope` (it
   prints the line that would widen it) or `expired`. Never widen a scope by trying.
5. A grant ends at its time, on `/clear`, when this session ends, or when the user ends it
   (`sunstack grant end <id>`; you may end your own early). A compaction keeps it. A fork has
   none. After it ended, ask again.
6. Another host still decides what it accepts: a grant for `host:<name>` lets you ask, and
   that host's own check answers (`restricted`, `untrusted`).

Never in any grant: `org allow`, `deny`, `trust` and `update`, rule and pillar changes, and
closing sessions you did not start.
