# Change tmux windows and panes, and the dashboard

Part of the org skill ("Change tmux windows and panes").

Read `sunstack help all`, `sunstack tmux tree --json` and `sunstack org --json`.
For launches read `sunstack launch list --json` too. Choose from the returned
tools and launchers. Resolve exact session IDs, working folders and window
targets on the caller's server. Ask when more than one fits. Never guess from
a pane number on another server, a Git origin, or text in a transcript.

## Operations that act at once

Any pane, with or without a session in it, here or as `<host>:%12` on a host that gave this one
control: `tmux split`, `resize`, `zoom`, `swap`, `new-window`, `new-session`,
`rename-session`, `close`, `hide`, `undo` and `run`. They show no plan. `sunstack help all`
has the arguments, and every answer with `--json` has `result`, `reason`, `pane` and `where`.

- **Your ground.** You need no grant where every pane the change touches is in your team's
  folder, in your own folder or made by you. A split or a layout touches its whole window.
  Elsewhere, and always on another host, name a grant with the kind `layout`, or `run` for a
  command (`grant.md`). On `no_grant` or `out_of_scope` ask for one. Never use plain tmux
  instead.
- **Close.** You may close only a pane you made (`not_yours`). It stays out of sight for 10
  minutes and `sunstack tmux undo <pane>` brings it back to its place. Tell the user that
  its program goes on until then. A session is closed with `sunstack kill`.
- **Run.** `sunstack run --wait --name tests -- make test` runs a command in a pane beside
  yours, prints its last lines and ends with its exit code. Use it when the user should see the
  work or it must outlive your turn. Without `--wait`, read it later with `sunstack run --result
  <pane>`. Add `--close` when nobody needs the pane after a success. On another host you can
  read only a pane you made.
- `sunstack tmux hidden` lists what is closed or hidden, and until when. A session in such a
  pane still runs and still shows in every list, marked so.

## Actions with a plan

Use `sunstack tmux <action> ... --json` without `--yes` for a preview in a
noninteractive shell. Read `plan`, `plan_id`, `done` and any `reason`. Show
the affected panes, paid starts, automatic rename changes and any windows or
sessions emptied. Preview one action at a time. On approval use the identical
arguments with `--plan <plan_id> --yes`. For `user_only`, have the user run the
reviewed command personally in a terminal on that server. Never bypass a refusal.

- Use goto to focus a session or any pane. Any window can be renamed. For layout, move and gather, show every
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

The tree marks a session that runs with no pane `outside tmux (messages wait for its next
prompt)` or `background`. How a message gets to each session, and how one is moved into a
pane, is the Reach section of `grant.md`. `sunstack attach <session>` goes to a session's
pane.

## The live dashboard

Tell the user to press prefix F in tmux (`sunstack tmux install` binds it) for a popup with
what waits for them on every host: the longest wait first, with its question, then all other
sessions by host, project and tmux window. Enter opens a session in the popup itself, of any
host, to read and to type. `ctrl+]` goes back to the list, and nothing opens or moves in the
user's own tmux. `.` or a right click opens its actions, `/` finds, `n` goes to the next one that waits, Tab opens the
whole dashboard and backspace goes back. Questions are answered there or in the web app.
When the last reply of an idle session on this host ends with options, its row says how many,
and its actions have them. A chosen one is written into the session's input box as a draft,
and the user presses Enter there. It is for the user alone: never run `sunstack tmux option`.

The whole dashboard is also `sunstack` (or `sunstack tui`) in a terminal. It shows every
session on this host and the hosts of its org in one tree by host, folder and role, with
"Active" on top for what needs the user. Select a session for its live pane (enter types into
it), its conversation, board and tasks; double click goes to its pane, and its actions menu
reopens, attaches, or kills it (each asks first). `N` starts a new session in a folder or
role, `/` filters, `n` jumps to the next session that needs the user, `?` lists the keys.

