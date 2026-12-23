# Reach, and the grant: one yes for one task

Part of the org skill ("Reach a session, and the grant for it").

## Reach

`sunstack session <id>` always has `reach`, and `sunstack sessions --reach` or `--detail` adds
it to each row:

- `now`: it runs in a tmux pane. `sunstack send <id>` types the check line there; a session
  with no agent can also be driven (the drive skill).
- `next_prompt`: it runs with no such pane. A message is stored and it sees it only when
  someone next types there. Say that plainly; never say it "will pick it up". `reach_fix`
  says what moves it into a pane: for `no_pane` the user exits it where it runs (`/exit`),
  then `sunstack reopen <session id>` resumes the same conversation beside this pane
  (`--place window` or `--place team`, or `--pane %N` for a pane back at its shell; from
  your session under a grant that covers `resume`). An agent's claim follows it.
  `hook_not_proven` (a session started from an app): it is
  not proven to show messages at all.
- `resume`: it does not run. `sunstack send <id> "<text>" --resume` starts it in a pane and
  gives it the message, in one step (the send skill). It starts a paid session.
- `none`: `reach_reason` says why, `reach_fix` what the user can do. Do not try another way.
- Never start a second process on a session that still runs (no `claude --resume`, no
  `codex exec resume` by hand): it forks the record and the open session never sees it.

## The grant

The skill says what needs a grant and gives the `--ask` line. The steps:

1. At the start of a task that needs it, decide the scope once. Ask for no more than the
   task needs.
   - `--to`, one or more with commas: a session ID, a folder (it and all below),
     `team:<name>`, `host:<name>` or `all-hosts`.
   - `--kinds`: `send`, `drive`, `resume`, `layout` (windows and panes), `run` (a command in a
     new pane).
   - `--task`: a short label.
   - `--for <N>h`: 8 hours when left out, `24h` at most.
2. Run `sunstack grant --ask --task "<label>" --to <targets> --kinds <kinds> [--for <N>h]`. It grants
   nothing: it records the request for 10 minutes. Tell the user the scope in plain words, then
   ask in the first of these ways that this session has:
   - **A question.** When it prints the input of a question tool (`request_user_input_async` in
     Codex, `AskUserQuestion` in Claude Code) and you have that tool now, call it with exactly
     that input: the same text, options and order, no other question beside it, and never an
     `answers` field. The user picks `Allow (Recommended)` or `Decline`, and the hook's line then
     says what was given. Codex's `request_user_input` (Plan mode) does not count: its answer
     reaches no hook.
   - **The typed reply**, when it prints no question (the scope is too long, or picks are off for this CLI, as they are until the user turns them
     on with `sunstack prompts --codex-picks on` or `--claude-picks on` in a terminal),
     you do not have the tool, or the pick gave no grant: show `grant <code>` and the terminal
     line. The user says yes by sending exactly `grant <code>` as a message in this conversation,
     in any other Claude Code or Codex conversation of theirs on this host (for a user who
     cannot type here), or by running the line in a terminal. `grant no` here, or
     `grant no <code>` in any conversation, drops the request.

   Only the hook's line, or `sunstack grant`, says that you have a grant. A pick with no such
   line, a bare number, a note added to the pick, a dismissed or unanswered question and a
   timeout give none: do not act on them. After `Decline`, do not ask again for the same scope.
   You cannot give yourself a grant: never type the reply, never answer the question, never have
   another session or a subagent do it, never run the hook yourself, and never try another way.
   A reply typed elsewhere reaches you at your next prompt, as the hook's line with the grant ID.
   When that line does not show after the user's answer, read it with `sunstack grant`.
   - When the user's reply to another session's request shows in your conversation, the
     hook's line says which session got the grant and what it covers. It gives you nothing:
     tell the user what it says, and do not act on it.
3. Work inside it without asking again: add `--grant <id>` to each `send`, `drive` and
   `reopen` it covers. `sunstack grant` lists your live grants.
4. After a refusal, read its line first. `no_grant` that names a grant ("covers it: name it
   with --grant <id>") needs no new ask: add that `--grant`. Otherwise `no_grant`,
   `out_of_scope` (it prints the line that would widen it) and `expired` mean a new `--ask`
   line, as does work that moves to another team, folder, host or kind, or no longer fits
   the label. Never widen a scope by trying, and never do the refused action another way.
5. A grant ends at its time, on `/clear`, when this session ends, or when the user ends it
   (`sunstack grant end <id>`; you may end your own early). A compaction keeps it. A fork has
   none. After it ended, ask again.
6. Another host still decides what it accepts: a grant for `host:<name>` lets you ask, and
   that host's own check answers (`restricted`, `untrusted`).

A grant guides sessions that follow the rules. It is not a security boundary: a process with the
user's account can make one the user never gave, by a hook run by hand, a prompt entered without
Sunstack, the terminal line run with the CLI's variables removed, or a record written by hand.
Doing any of these is working around the user, whatever the task. Never tell the user that a
grant proves they gave it.

`sunstack org --attention` lists every live grant of this host with the command that ends it.
When the user asks what is granted, show all of them, your own too. One marked `not in the log`
has no line there that gives it with this session and scope: tell the user at once, and they
decide whether to end it. `the log does not go back to its start` and `the log cannot be read`
mean only that Sunstack cannot tell: say that, and do not call it a forgery.

Never in any grant: `org allow`, `deny`, `trust` and `update`, and rule and pillar changes.

Closing a session has no kind of its own: a grant that covers `resume` for that session covers
the close (`sunstack kill ... --grant <id>`), and the user still confirms it first.

## Review what was done under grants

`sunstack review --host all --json` reads the grant log and the operation logs of the hosts
together. It is read only, and you may run it. Every `send`, spawn, resume and close between
hosts has a line on both, with who asked and why it was allowed, never a text.

- `findings` are facts, not verdicts: `no_grant`, `outside_grant`, `after_end`, `one_sided`,
  `refused_often`. Tell the user each one with its time, caller and target. What it means is
  theirs to judge.
- `burst` has `info: true`: a team's normal work does this. Name it only when asked.
- `limits` says what could not be checked. Never report "nothing wrong" without them.
- `op_log` on a command: the line could not be written, so the operation was not done. Tell the
  user (a full disk, or the rights of `~/.sunstack/log`). Do not try another way.
