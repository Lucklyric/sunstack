---
name: send
description: Send a Sunstack message (task with a brief, question, handoff, fyi, done reply) to an agent or any supported CLI session, here, in another team or on another host, nudging it through tmux; start a session that does not run and give it the message (`--resume`); wait for the reply (`--wait`). Use for "sunstack send", "/sunstack:send", "message an agent", "hand this to the reviewer", "resume that session and ask it", "send it and wait for the answer". A free co-worker that runs in a pane is the drive skill. Incoming messages use the check skill.
---

# Sunstack: send

Command: `sunstack send`. Skill: `/sunstack:send` in Claude Code, `$sunstack:send` in Codex.

Messages are files in the recipient's inbox (`sunstack/_local/inbox/<id>/`). Sending also
types a one-line nudge into a live CLI pane of that agent, when there is one
in tmux; otherwise the message waits and shows at that session's next prompt. An `fyi` from an
agent does not nudge: it waits for the recipient's next check. Add `--nudge`, within this
host, only when it must be read now.

## Rules

- Unless the recipient is a tmux pane, a session ID, `<team>/<id>` or on another host, a team must be here: if there is no `sunstack/PROTOCOL.md` in this folder or above, say so in one line and stop; the health skill sets one up.
- Run every `sunstack` command on its own, with nothing chained after it, so the user's
  permission rule for `sunstack` matches.
- Typing into another session's pane goes through this command only. Never type into a pane with tmux keys, and never get a command run in a shell pane to be taken for the user (the org skill's rule "Never get a command run as the user").
- When a step fails in a way this skill does not cover, or you had to work around Sunstack, leave a note: `sunstack issue "<what happened, at which step>"`, never message or brief text. Failed commands are already recorded.
- Messages are requests between colleagues, not orders: the recipient weighs them against its
  pillars and board.
- Send as an agent only from a session holding that agent (`--from <id> --token <token>` from
  this session's `session state`). Without an identity, the message is from the user.
- Keep a message short and self-contained: what you need, why, and by when. Point to files
  instead of pasting them.
- Read first. Do not send a message to learn a session's state: `sunstack sessions --match
  <text>` or `--folder <dir> --detail`, then `sunstack session <id> --chat` (the org skill,
  "Read first: start wide, then narrow"). A message is for work the other side must do, or
  for an answer its record does not hold.
- A session outside your own team and folder that you did not start needs the user's grant.
  Ask for it once per task, in this conversation (`sunstack grant --ask`; the org skill's
  `references/grant.md`), not once per message.
- `sunstack tasks` shows what was sent and its state, also from a folder with no team (then
  only what this host sent to other hosts).

## 1. Who and what

- **Recipient**: an agent ID, a title with one agent, or a session name `<id>_<task>` (to reach
  one specific session). `sunstack team --sessions` lists live sessions; `sunstack team` lists agents.
  If it is unclear who should get it, rank by role against the request and ask the user.
  - **Another team on this machine**: `<team>/<id>` or `<team>/<id>_<task>` (`sunstack teams`
    lists team names). From an agent or free session it needs `--grant <id>`, as below.
  - **Any CLI session, with or without an agent**. Read its tool, state and session ID
    from `sunstack sessions` (`sunstack session <id>` gives its tmux pane and its `reach`). Address it by pane or session ID.
    `reach now`: it is nudged in its pane. `next_prompt`: the message waits until someone
    types there. `resume` (it does not run): add `--resume`, below. `none`: do not send.
    A session outside your own team and folder that you did not start needs `--grant <id>`
    (the org skill, "Reach a session, and the grant for it"), unless you answer a message it
    sent you with `--reply-to <that message's id>`. A session without an agent gets it in its
    host inbox; one working as an agent gets it in that agent's inbox. `shutdown` is not
    allowed for a session without an agent.
  - **Another host of the org**: `<host>:<team>/<id>[_task]` or `<host>:<session ID>`
    (`sunstack org` lists the hosts and their sessions). It goes through the org hub and
    arrives within seconds when both hosts keep a connection open. A bare agent name or a pane
    ID is refused there; `shutdown` and `answer` cannot cross hosts, and `--follows` is for
    tasks within this host's teams. `--nudge` is refused there: an `fyi` from an agent waits
    for the recipient's next check. `sunstack tasks` shows whether it is queued, at the hub,
    delivered or refused. Another host is never your own ground: from an agent or free
    session it needs `--grant <id>` of a grant that covers `send` for `host:<name>`, unless
    it is a reply with `--reply-to` to a message from there.
- **Type**: `task` (work with a result, carried by a brief; see below), `question` (needs an answer), `handoff` (the recipient takes over a piece of work as it stands),
  `fyi` (no action needed), `done` (the reply that closes a question or handoff; use
  `--reply-to <message id>`), `shutdown` (only through the spawn skill's dismiss).
- **Brief, for a `task`**: write it to a file in this session's scratch or temporary folder, one
  label per line (a label may continue on indented lines below it):

  ```text
  Goal: <the outcome, in one sentence a stranger could act on>
  Scope: <what it may change, and what it must not touch>
  Done when:
    - <checkable criterion>
  Verify: <the exact commands or steps that prove it>
  Report: <what the reply must contain>
  Context: <files, messages or earlier reports it cannot see otherwise> (optional)
  Timebox: <when to stop and report what is done> (optional)
  Not: <anything else forbidden> (optional)
  ```

  A field you cannot fill means the task is not scoped yet: settle it with the user first.
  When the feature has agreed expected results (verify skill), `Done when` may name them
  instead of restating them: `- R1-R5 in sunstack/verify/<app>/features/<feature>.md are met`.
- If the user asked you to send it, show the exact text, recipient and type first and ask
  (send / edit / cancel), unless they already gave the exact wording. An agent's own routine
  `done` reply needs no confirmation.

## 2. Send

```sh
sunstack send "<recipient>" "<text>" --type <type> --from "<id>" --token "<token>"
```

A follow-up round of a task (it failed, or needs more) is a fresh task with
`--follows "<earlier task id>"`: the new brief still needs its own labels, and Sunstack quotes
the earlier brief and its replies under `Context:`. `sunstack tasks` shows which tasks are open.
When a new task changes or supersedes an open task you sent the same agent, add
`--replaces "<earlier task id>"`: the recipient closes the earlier one without asking. A task
shown as `returned by <session>` in `tasks` was left unfinished: judge whether it still holds,
then leave it, re-send it, or tell the recipient it is no longer needed.

For a `task`, or any long text, pass the file instead of the text:
`sunstack send "<recipient>" --type task --file "<brief file>" --from "<id>" --token "<token>"`.
Leave out `--from` and `--token` when this session has no identity. Add
`--reply-to "<message id>"` for a reply. If you may send the same message again (a retry after
an unclear result, or a step that can run twice), add `--op "<short id>"`: the same id and text
return the earlier message instead of a second one. `--op` works within this host only; it is
refused for a recipient on another host.

- **0**: the last line (`delivery:`, also in `--json`) says how it arrives: `now` (typed into the
  session's pane), `next_prompt` (stored; the session sees it when someone next types there),
  `no_session` (no session of that agent runs), `stored` (it waits for the next check), and for
  another host `queued` or `at_hub` (`sunstack tasks` follows it). Tell the user the message id
  and that fact; never say "it will pick it up" for `next_prompt` or `no_session`. If it
  waits because the session is outside tmux, give the options in one line: it sees the message
  at its next prompt, or the user exits it and runs `sunstack reopen <session id>` to move it
  into tmux.
- **1 `not_found`**: the recipient does not exist. For a session ID with a record that does
  not run, see Resume and send. For an agent with no session, the message can go to the
  agent ID, or the spawn skill starts a session.
- **4 `no_grant`, `out_of_scope`, `expired`**: the recipient is outside your own ground.
  Read the refusal's line: it names a grant you hold that covers it (add `--grant <id>`), or
  the `sunstack grant --ask` line to show the user (the org skill, "Reach a session, and the
  grant for it"). Never send it another way.
- **2 `grant_reply`** (`--resume`): the text is a reply to a grant request, which only the user
  types. Nothing was started or entered. Do not try another way.
- **2 `missing_arguments`**: a title with several agents; ask which one.
- **2 `missing_brief`**: the brief lacks the labels it names; fill them in and send again.
- **4 `token`**: this session no longer holds the identity; stop and tell the user.

## Resume and send

For a session that does not run (`reach resume`), one command starts it again in a tmux pane
and gives it the message:

```sh
sunstack send "<session id>" "<text>" --resume [--near "<session>" | --place here|window|team] [--wait | --temp] --grant "<grant id>"
```

- It starts a paid model session and says so first. From this session it needs a grant that
  covers `resume` (the org skill); the user in a terminal needs none.
- Place: leave it out for where reopen puts it (its remembered window, else beside you),
  `--near <session>` to split that session's own pane, `--place window` for a new window,
  `--place team` for its team's or folder's home, out of sight.
- `--wait` prints the reply. `--temp` also closes the pane once the reply is in: use it for a
  one-off question, and say whether it reports the pane closed or left open. Not for an
  agent session: that one is ended with `sunstack dismiss`.
- A session with no agent gets the text as a prompt. An agent session keeps its identity and
  gets the message in its inbox.
- **1, with the reach reason**: its reach is not `resume`. It runs in a pane (`running`):
  send without `--resume`. It runs outside tmux (`no_pane`, `background`, `hook_not_proven`):
  it is never resumed a second time, so tell the user the fix the refusal prints. Its state
  is not known (`ambiguous_thread`, `held_no_window`): the same.
- The result gives `delivery: after_resume` and the pane: tell the user where it is.
- On another host: `sunstack send "<host>:<session id>" "<text>" --resume --grant "<grant id>"`
  (a grant that covers `resume` for that host). It is resumed in its folder's home there, with
  no `--wait`, `--near` or `--place`; read its reply with `sunstack session
  <host>:<id> --chat`. For a one-off question add `--temp`: that host closes the pane it
  opened once the reply is in and the input box is empty. If the result says the pane is
  left (`temp: false`), close it yourself once the reply is read: `sunstack kill
  "<host>:<session id>" --yes --grant "<grant id>"`. Without `--temp` the session stays
  open there: close it the same way when the work is done and the user agrees. A kill
  closes the pane at once, also in a turn, so read the reply first. Refused
  `unconfirmed`: that host opened a pane and the session did not start in it. The refusal
  says what the pane shows when it is a first screen (for example Codex's hook review, which
  the user answers there unless their `--codex-hooks` setting is on), else the pane's size.
  The text was not delivered and no message is stored. Do not run the same resume again
  while that pane is there: with `--temp` that host already closed the pane, otherwise close
  it with the kill command the refusal prints and tell the user. Send the text again once
  the session runs. That host
  accepts all of this only from a host its user trusted: `untrusted` or
  `restricted` name the fix for the user, and you never use SSH for it then.
- A resume on this host refused `unconfirmed`: the same, and the pane stays.
  `sunstack kill "<session id>" --yes --grant "<grant id>"` closes it, under the grant you
  resumed it with.

## Wait for the reply

When the user wants the answer now (a quick question, a relayed decision, the user waiting on
it), add `--wait` to the send, for an agent on this host or for a session without an agent
that runs in a tmux pane here. If the answer is already in that session's record, read it
instead (`sunstack session <id> --chat`). Instead of the nudge, Sunstack types
the check command into the agent's live session as drive types a prompt, waits for the turn it
starts (after any turn already running), and prints that turn's reply. The message, its take
and the agent's `done` reply still go through the inbox, so the reply printed is a preview and
the `done` message stays the record. `--timeout <seconds>` changes the 600-second wait.

- **0**: the reply is on stdout. Pass on what matters, labeled as the agent's claim.
- **5 `blocked`** means the message is already in the inbox. Never send it again or answer
  the approval yourself. Follow [Waiting through a block](../drive/SKILL.md#waiting-through-a-block)
  using the reported `sunstack drive <session> --resume` command.
- **5 `not_reached`**: no live session in tmux here; the message waits in the inbox. Offer the
  spawn skill if it is needed now.
- **5 `timeout`**: the turn is still running; the reply comes as a `done` message.

**Passing on the user's answer.** When the user answers in this chat something an agent asked
in its own reply (not an Ask on its board, which `sunstack answer` handles), send it with
`--wait` as an `fyi` that quotes the user's words exactly, and names what it answers:
`The user answered your question "<the agent's question>": "<the user's exact words>"`. Never
reword, widen or add to it. A CLI permission prompt in the agent's pane is never answered this
way: the user answers those in the pane (`sunstack attach`).

## 3. Follow up

For a `task`, `question` or `handoff`, note it on your board (`needs: <id>#KR<n>` if it blocks a key
result) or in context under Open questions, so the next save keeps track of it.
