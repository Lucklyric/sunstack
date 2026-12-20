# Change tmux windows and panes, and the dashboard

Part of the org skill ("Change tmux windows and panes").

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

## Reach from the tmux view

Each session shows how a message gets to it:

- a tmux pane: a message wakes it at once (a nudge typed into its idle input box)
- `outside tmux (messages wait for its next prompt)`: the message is delivered, but the session
  sees it only when the user next types in it
- `background`: a Claude background session

For a session outside tmux that should be reachable, offer the options: leave it (it sees
messages at its next prompt), or move it into tmux: the user exits it where it runs (`/exit`),
then `sunstack reopen <session id>` resumes the same conversation beside this pane, or in a
new window when it is too small (`--place window` or `--place team` to choose), or in a pane
that is back at its shell (`--pane %N`). An agent's claim follows it to the new pane. `sunstack attach <session>` goes to a session's pane.

## The live dashboard

Tell the user to run `sunstack` (or `sunstack tui`) in a terminal, or
press prefix F in tmux for it in a popup (`sunstack tmux install` binds it). It shows every
session on this host and the hosts of its org in one tree by host, folder and role, with
"Active" on top for what needs the user. Select a session for its live pane (enter types into
it), its conversation, board and tasks; double click goes to its pane, and its actions menu
reopens, attaches, or kills it (each asks first). `N` starts a new session in a folder or
role, `/` filters, `n` jumps to the next session that needs the user, `?` lists the keys.

