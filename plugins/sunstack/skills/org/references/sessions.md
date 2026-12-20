# The session list: states, other hosts, what a no means

Part of the org skill ("Read first: start wide, then narrow").

## A row and its state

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
- Subagent threads are not rows. `sunstack team --sessions` lists only the sessions that hold
  an agent of this team, not its free sessions. Archived Codex threads are counted in the last
  line and listed with `--archived`.
- The processes of a tool are looked at only when the answer can hold one of its sessions, so
  add `--tool` when you know it: the list is then about a second faster.
- `sunstack session <id>` gives origin (`cli`, `app`, `exec`), team and agent when it has
  them, its tmux pane or `pane_reason` (`not_running`, `no_pane`, `ambiguous_thread`),
  launcher, model, title, the resume command when it does not run, the record's size, and
  its subagent threads. Add `--prompts` only when the prompt count matters: it reads the
  whole record. Claim tokens are masked in every text.
- Attach, plain peek, drive and move need a pane and refuse with a reason code when a
  session has none.

## Other hosts

Other hosts of the org use the same commands, flags, states and JSON. Only the `host` field
differs. `--match` and `--group` run on the other host, before its reply is cut to 300 rows
or groups.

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

- A host before an option is named under `hosts` with `missing`: `detail` and `reach` (its
  rows have the minimal fields: read its sessions one at a time), `below` (its rows are of
  the exact folder only), `match` (this host searched the rows it sent, by the fields they
  carry), `group` (this host counted the rows it sent, at most its newest 300).

## What you can do with a host, and what a no means

`sunstack org --by host`, or `hosts` in `sunstack org --json`, gives for each other host its
state, version, `can`, `cannot` (each with `reason` and `fix`) and `here` (what that host can
do on this one). The reasons: `restricted` (that host's user took it back), `untrusted` (its
user has not run `org trust` for this host yet), `old_version` (upgrade that host),
`user_only` (the user runs it in a terminal), `no_answer` (that host is away), `read_only`,
`key_changed` and `managed`. A refused command gives the same reason and fix.
