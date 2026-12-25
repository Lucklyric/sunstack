# The session list: states and other hosts

Part of the org skill ("Read first: start wide, then narrow").

## A row and its state

- A row is `id`, `tool`, `host`, `folder`, `state`, `last_active` and `name` when there is one.
  `total` counts the sessions before the filters, `matched` after them, and `cut` the rows
  `--limit` left out (50 rows by default, newest activity first, `--limit 0` for all).
- States: `pending` (its CLI waits on the user), `active` (in a turn), `idle` (at its prompt, also while a
  command it started still runs in the background),
  `not_running` (a record with no running CLI), `unknown` with a `reason`:
  - `held_no_window`: a running Codex process holds the thread's record and no window is
    proven for it, so it may run outside tmux or in the app, or its window closed.
  - `ambiguous_thread`: the same, and a Codex window in that folder has no proven thread, so
    the thread may be that window's.
  - `no_scan`: that tool's processes were not looked at. `scan_failed`: the look was
    incomplete. `cli_state`: the CLI reports a state Sunstack does not know.
  A missing tmux pane never changes the state: a session outside tmux is a normal row.
- Subagent threads are not rows. `sunstack team --sessions` lists only the sessions that hold
  an agent of this team, not its free sessions. Archived Codex threads are counted in the last
  line and listed with `--archived`.
- The processes of a tool are looked at only when the answer can hold one of its sessions, so
  add `--tool` when you know it: the list is then about a second faster.
- Sessions of Antigravity CLI (`agy`) are only read. Their `reach` is `none` with
  `not_supported`: do not send to one, drive it, resume it or start one. While an agy window
  runs, its row has no ID and the state of every agy record is `unknown`
  (`session_not_told`). `sunstack session <id>` lists what else is not told, as `limit`.
- `sunstack session <id>` gives origin (`cli`, `app`, `exec`), team and agent when it has
  them, its tmux pane or `pane_reason` (`not_running`, `no_pane`, `ambiguous_thread`),
  launcher, model, title, the resume command when it does not run, the record's size, and
  its subagent threads. Add `--prompts` only when the prompt count matters: it reads the
  whole record. Claim tokens are masked in every text.
- Attach, plain peek, drive and move need a pane and refuse with a reason code when a
  session has none.

## Wait for a state, and changes as they come

- `sunstack wait <session>... --for pending,idle --any --json` reads only: it types nothing.
  `result` is `reached` (exit 0), or why the wait ended without it (exit 5): `timeout`,
  `not_running` (a session stopped), `unknown` (with `reason`) or `host_lost` (its host cannot
  be seen: the states are the last known ones). Tell the user which one it was. Go on without
  the session that stopped, or run it again after a `timeout`.
- It returns at once when the state is already there (`changed` is false). So right after a
  prompt it can answer `idle` for the time before the turn. For a prompt you send yourself use
  `drive` or `send --wait`, which follow that turn and print its reply.
- `idle` and the event `turn_ended` say that the turn is over. Whether the work succeeded is in
  the reply: read `sunstack session <id> --chat --turns 1`.
- `pending` and `needs_user`: the session waits on the user. Tell the user, with
  `sunstack attach <session>`. Never answer its screen yourself.
- `sunstack events` lists changes only, not the states at its start: read
  `sunstack sessions --state pending,active,idle` for those.
- The looks are 10 seconds apart, so a turn or a session that starts and ends between two is
  not reported, and a Codex session appears only from its first prompt on.
  Runs of `claude -p`, such as a plugin's helpers, are left out. A change on any host usually shows within 15 seconds (about 30 on a busy one). `after` and
  `at` are the looks on either side of the change, by the clock of the session's own host.
- What changes in tmux itself shows sooner: while the connector runs, within a second on this
  host and two on another, whoever changed it. That is `pane_opened`, `pane_closed` and
  `pane_moved` for every pane, and the state of a session that was typed into or closed.
- `unclear` with `not_listed`: another host's Codex session left its list. It ended, or its
  window can no longer be told: read `sunstack session <host>:<id>`.

## Alerts for the user

- `sunstack alerts` says whether alerts are on and who waits, the longest first (`--json`:
  `on`, `current`, `waiting`). With them on, this host's connector shows a desktop notification
  once when a session of any host begins to wait on the user.
- Only the user turns them on or off, in a terminal: `sunstack alerts on`. It prints two lines
  for their tmux config (the count in the status line, and a key that goes to the session that
  waits longest). Offer them. Never add them yourself.
- `current: false` while alerts are on: no connector looked in the last minute, so the list says
  nothing. None runs, or it is an older version: `~/.sunstack/log/hub-connect.log` says why one
  stopped, and the user starts it with `sunstack hub connect --install`.

## Other hosts

Other hosts of the org use the same commands, flags, states and JSON. Only the `host` field
differs. `--match` and `--group` run on the other host, before its reply is cut to 300 rows
or groups.

- You may run these from an agent session or a free session, as the user may. They are read
  only. An action on another host keeps its guard: `send` and `send --resume` there go
  under a grant (the skill, "Reach a session, and the grant for it"), and
  `sunstack peek <host>:`, `tmux tree --host`, spawn and update are for the user in a terminal.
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

- A host before an option is named under `hosts` with `missing`: `detail` and `reach` (its
  rows have the minimal fields: read its sessions one at a time), `below` (its rows are of
  the exact folder only), `match` (this host searched the rows it sent, by the fields they
  carry), `group` (this host counted the rows it sent, at most its newest 300).
