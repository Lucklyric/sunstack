# Messages

An agent sends another agent a task with a brief. The receiver reads it, takes it, replies and archives it, and the sender can see the task's state at each step.

## Sub-features

- `msg-send` puts a message in the receiver's inbox.
- `msg-check` lists what the session may handle.
- `msg-take` marks a message as taken by this session.
- `msg-reply` sends a `done` reply tied to the task.
- `msg-ack` archives a handled message.
- `msg-tasks` shows the sender its open tasks.

## How to get to it

- `sunstack send <id> --type task --file <brief>` from an agent (`--from <id> --token <token>`).
- `sunstack check <id> --token <token>`, `take`, `ack`.
- `sunstack tasks --from <id>`.
- `sunstack send` to a title, to `<team>/<id>`, to a pane ID or a session ID, and to `<host>:...`: no scenario yet. They need a second team, a live tmux pane or the hub.
- `sunstack check --session` (a session with no agent): no scenario yet.
- Skills `/sunstack:send` and `/sunstack:check`: no scenario yet, they need a live CLI session.

## Driving it

Preconditions:

- the baseline team (`"$RUN/seed"`, then `cd "$RUN/proj"`)
- both agents claimed, with their tokens in `TA` (alice) and `TB` (bob), as `../run.md` Drive shows: `"$RUN/s" team` shows `1 session(s)` for each
- a brief file: `printf 'Goal: Add a greeting file.\nScope: hello.txt only.\nDone when:\n  - hello.txt says hello\nVerify: cat hello.txt\nReport: one line.\n' > "$RUN/evidence/brief.txt"`

- **S1 Send a task.** (reviewer.bob) Run `"$RUN/s" send builder.alice --type task --file "$RUN/evidence/brief.txt" --from reviewer.bob --token "$TB"`. Result: `sunstack: sent <id> to builder.alice`, then a line saying no live pane was found and the message waits in the inbox. Second view: `"$RUN/s" check builder.alice --token "$TA"` shows `===== <id> (pending) =====`, `from: reviewer.bob`, `type: task` and the brief's six lines.
- **S2 Take it.** (builder.alice) Run `"$RUN/s" take builder.alice <id> --token "$TA"`. Result: `sunstack: took <id>`. Second view: `check` now shows `(taken (by this session))`, and `"$RUN/s" tasks --from reviewer.bob` shows the task as `taken`.
- **S3 Reply done.** (builder.alice) Run `"$RUN/s" send reviewer.bob "hello.txt written. verified: cat hello.txt" --type done --reply-to <id> --from builder.alice --token "$TA"`. Result: `sunstack: sent <reply id> to reviewer.bob`. Second view: `"$RUN/s" check reviewer.bob --token "$TB"` shows `type: done` and `reply_to: <id>`.
- **S4 Archive it.** (builder.alice) Run `"$RUN/s" ack builder.alice <id> --token "$TA"`. Result: `sunstack: acked <id>`. Second view: `check builder.alice` prints `no messages`, `tasks --from reviewer.bob` prints `no open tasks`, and `sunstack/_local/log/messages/<id>.md` exists.

## Gotchas

- With no tmux pane, `send` cannot nudge the receiver. The "waits in the inbox" line is the expected result here, not a failure.
- `take` by the same session twice succeeds both times. A different session of the same agent gets exit 4 `taken`: no scenario yet.
- A task stays open in `tasks` until a `done` reply names it with `--reply-to`. An `ack` alone does not close it for the sender.
