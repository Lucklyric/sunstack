# Sunstack

Sunstack is a plugin for Claude Code and Codex that manages the agent layer of a project. It lets you hire a team of role agents (builder, reviewer, and others), give the team and each agent project-level constraints called pillars, and align everyone, you included, on dated objectives and key results. Each agent keeps a board of what it is doing and a persistent context of what it has learned.

> **Status:** early. Team, identity, boards, self-improvement, messaging and the dashboard work.

Docs: [lucklyric.github.io/sunstack](https://lucklyric.github.io/sunstack/), every command and skill, generated from this repo at each release.

## Principles

- **A CLI does the deterministic work, the model does the judgment.** One `sunstack` binary handles claims, commits, locks and installs. The plugin holds only thin skills that call it.
- **Team files live in the project.** `sunstack/` holds the team pillars, the team board (`BOARD.md`: your objectives, your own key results, your directives) and one folder per agent (`role.md`, optional `pillars.md`, `board.md`, `context.md`, `threads/`, `archive/`), committed with git. Sunstack still reads `AGENT.md` for older agents without `role.md`.
- **Everything is dated.** Every board, context and archive entry starts with a date, so staleness shows and old entries move to a monthly archive that is never loaded, only consulted.
- **Host-local state stays out of git.** Claims, inboxes, locks, snapshots and the event log live in `sunstack/_local/`.
- **The user approves every self-improvement.** Agents write their own context automatically. A change to an agent's pillars or `role.md` is only a proposal until the user approves it, and both Claude Code and Codex prompt before `sunstack amend` runs.
- **Agents are like people.** Several sessions can work as one agent at once, each on its own key result and named `<id>_<task>`; shared files merge through checked commits, and contradictions go to you.

## Install

```sh
curl -fsSL https://raw.githubusercontent.com/Lucklyric/sunstack/main/install.sh | sh
sunstack install
```

The first line puts the `sunstack` and `sunstack-dashboard` binaries in `~/.local/bin`. The second adds the plugin to Claude Code and Codex (whichever are on your PATH, or pick one with `--claude` / `--codex`). For Claude Code it also offers permission rules: allow `Bash(sunstack *)`, so you are not asked before every call, and ask before `sunstack amend`, `hire`, `rename`, `fire`, `kill`, `clean --yes`, `direct`, `answer` and `halt`, and before a host joins or leaves an org (`org join`, `org leave`, `org trust`, `hub init`, `hub invite`, `hub revoke`). For Codex it writes `~/.codex/rules/sunstack.rules` with the same asks.

Keep it current with `sunstack update`. Remove it with `sunstack uninstall`.

## Quick start

```sh
cd your-project
sunstack init                 # sunstack/, the AGENTS.md block, the .gitignore line
sunstack hire builder alice   # or ask an agent to recruit one from a description
sunstack                      # the dashboard: every session on this host
sunstack tmux tree            # every tmux pane by window, with the session in it
sunstack next                 # what to do now, ranked, each with its command
```

Then, in Claude Code, `/sunstack:as builder.alice` (in Codex, `$sunstack:as builder.alice`).

## Commands and skills

Skills run as `/sunstack:<name>` in Claude Code and `$sunstack:<name>` in Codex. Each skill has the name of the command it runs and drives it with the right questions (`ask`, `save`, `wrap`, `verify`, `formal-verify` and `no-shortcuts` are skills only). Naming the skill is the sure way to get it: since 0.176, Codex first shows the model only the names of the skills, not what each is for, so it may choose another one for a request in plain words:

- **Ask in plain words** — Try “ask Sunstack which sessions are open” or “let Sunstack start a Codex review”. The `ask` skill answers state questions and routes actions to the existing skills. An agent’s question on the board still goes through `board`.
- **Set up and health:** `init`, `health`, `update`, `migrate` → skill `health` (also migrates an older project and suggests which agent fits the session)
- **Work as an agent:** `as` (`--join`, `--task`) → skill `as`; `snapshot`, `commit`, `tidy` → skill `save`; `release` → skill `release`
- **What to do next:** `next` (one ranked list: broken, waiting on you, blocked, drift, then your own next step; in a team that team, outside a team this session only; every team: `org --attention`) → skill `next`. `board`, `health` and `org` only count what needs you and point here
- **Where the work stands:** `pickup` → skill `pickup` (works with or without a team, read-only): a short report of what is done, in progress, next and waiting on you, from the last wrap note, git in the folder and its submodules, the team's board, `next` and this session's messages. Skill `wrap` (no command of its own) writes the session's progress back into the project's docs before a compaction and leaves a host-local wrap note (`pickup --save`); after the compaction the SessionStart hook says to run `pickup`
- **Objectives and alignment:** `board`, `amend --team BOARD.md` → skill `board`; `direct` → skill `direct`; `answer` (answer an agent's ask) → skill `board`; `halt` (pause the whole team) → skill `direct`
- **Self-improvement:** `amend` → skill `save` (you approve every change)
- **Team members:** `hire`, `library` → skill `hire`; `fire` → skill `fire`; `rename` → skill `health`
- **Messages:** `send` → skill `send` (a `task` carries a brief: Goal, Scope, Done when, Verify, Report; to an agent, `<team>/<id>` in another team, or any Claude Code or Codex session by pane or session ID); `check`, `take`, `ack` → skill `check` (with `--session` for a session without an agent). `send --wait` hands the message to the agent's live session the way drive hands a prompt and prints that turn's reply; an agent that stops at a prompt on work you sent shows in your `check` and `next` with its pane and `sunstack attach`
- **Sessions:** `spawn` (`--brief` for a first task, the agent's own `tool:`, refused at the team's `max_sessions` and while halted), `dismiss`, `kill` → skill `spawn`; `clean` (agent and free sessions at their prompt over 24h, spawned sessions that released their agent, panes whose CLI exited, and claims whose pane is closed; outside a team, the folder's idle or exited free sessions; one confirmation, bound to the list shown by `--plan`) → skill `clean`
- **A co-worker in a pane:** `drive` → skill `drive` (works with or without a team): hands a prompt to a Claude Code or Codex session that works as no agent, waits for its turn to end and prints the reply from its transcript; a prompt is reported as sent only once the session took it, and a session that is still starting is waited for. `--no-wait`, `--wait`, `--reply`, `--cancel`. A session that stops at a menu, an approval prompt or a trust screen is reported at once and the prompt is kept; `--resume` waits for your answer and goes on without sending it twice, and `sunstack wait` waits for a session that has no prompt from the caller. `spawn --free` takes `--read-only` or `--full-auto` for what the co-worker may do without asking and `--model`, `--effort` for its model, picked from the task when the user names none, and the prompt hook names the skill when a prompt names Codex or a Claude Code co-worker
- **Antigravity CLI (`agy`):** Sunstack lists its sessions with their state, title, folder and tokens, and starts, drives, stops, closes and resumes them, also in the web app. It gets no Sunstack messages and works as no agent yet, and it cannot be started read-only.
- **Launchers:** `launch` → skill `spawn`: named ways this host starts Claude Code or Codex (a command such as an account switcher, environment variables, options), kept only on this host in `~/.sunstack/launch.json`. Spawn picks one by name: `--launcher`, else the agent's `launcher:` in `role.md`, else the project's `sunstack.json`, else the host default, else the plain CLI; an unavailable explicit choice is refused, while an unavailable inherited default is skipped with a note. A launcher records the model its command runs (`--model`) or the models it takes (`--models`); `spawn --model` and `--effort` pass them to the CLI through it, for agent and free sessions alike. An agent's `launchers:` list limits the launchers it may use (none: any), and agent names never repeat a launcher or model, since one agent works on all of them. Sessions run under another Claude config folder (`CLAUDE_CONFIG_DIR`, a second account) are listed like any other, and `update` updates the plugin in every such folder that has it
- **Acceptance checks:** skill `verify` (no command of its own): checks the active task against your requirements, the task's own and the standing ones from the team's history, after a short Q&A with you; a verifier agent on the other CLI drives the real app and answers per requirement with evidence. The run map is the project's verification document: conditions and numbered scenarios per feature. On request the skill writes it on its own, or checks that it is still true, with or without a team
- **Formal checks:** skill `formal-verify` (no command of its own, works with or without a team): checks one promise of code, a project design or writing against every case in a stated scope, after the check has caught a deliberate break; it can leave a check in the project's `sunstack/formal-verify/` folder to rerun on each change
- **No shortcuts:** skill `no-shortcuts` (no command of its own, works with or without a team): fixes the root cause instead of hiding it behind a cache, a timeout, a limit or a cap, and on hot paths computes what the hardware allows and works toward it, keeping only measured gains. A cold bug gets a simple fix
- **Delegation:** `tasks` (tasks and questions sent and not yet answered; a verified reply that names its commit shows the commits since), `send --follows` (a follow-up round that quotes the earlier one) → skills `org` and `send`
- **Staffing:** `hr` → skill `hr` (suggests, from the project and the boards, more sessions of an agent or a wider role before a new hire, and retirements)
- **Your org on this machine:** `org` (work by team, people, hosts), `sessions` and `session` (every session, then one in steps), `wait --for` and `events` (state changes), `alerts` (a notification when a session waits for you), `web` (all of it on your phone), `review` (what does not fit in the grant and operation logs), `pair`, `teams`, `peek` (a pane, or `--chat` a session's recent conversation), `team`, `log`, `inbox`, `pillar` → skill `org`; `tui` (also a bare `sunstack`) opens the dashboard, `sunstack-dashboard`, installed beside `sunstack`: every session on this host and the hosts of its org, in one tree by host, folder and role, under "Active" (what needs you, blocked first) and "Pinned". Each session shows its state (● busy, ◆ waiting, ■ blocked, ○ idle), its launcher and project; the main box shows its live pane, which you can type into, with its neighbors' panes or conversations as tiles beside it, and the details panel its conversation, board and tasks. Sessions that ended in the last week stay in their folder, dim. Double click or the actions menu goes to its pane; the menu also reopens a closed session (in its old pane when that is back at its shell), attaches to a background one in a pane beside yours, stops or removes a background one (`claude stop`, `claude rm`), copies its tmux target or kills it, and `N` starts a new session in a folder or role (each dialog shows the command first). `/` filters, `n` jumps to the next session that needs you, `p` pins, `-` hides a row in the dashboard only (it comes back when the session is active again), `,` or the Settings button opens the settings (hiding rows inactive for 30 days, the closed list's days and rows, the data refresh, the New session dialog's tool and launcher), `?` lists the keys. Folders and roles reorder by drag or shift+↑↓, and the order, pins, widths, hidden rows and settings are kept in `~/.sunstack/dashboard.json`
- **In tmux:** `tmux popup` opens Activity in a floating window: the sessions of all hosts that wait for you, with their questions, then those you pinned (`p` pins and unpins), then all others by host, project and tmux window, a line each. Enter opens a session in the popup itself, to read and to type, and `ctrl+]` goes back: nothing opens or moves in your own tmux. `.` opens its actions (with the options its last reply ends with: one is written into its input box, and you press Enter there), Tab opens the whole dashboard, and Esc or prefix F again closes it; `tmux install` binds it to prefix F (`--icons` for Nerd Font signs)
- **What went wrong:** `issues` (this host's issue log, grouped by code: every failed command, connector failures and notes; `health` flags a code that repeats, and `org` shows each host's counts), `issue "<text>"` (a note from an agent or skill) → skills `as`, `check`, `send`, `spawn` and `save` say when; skill `issues` triages the log: it sorts each code as agent misuse, a Sunstack bug, environment or expected, proposes a fix for each, and `issues --triaged` marks it read (`next` reminds you after 7 days)
- **Who am I:** `whoami` → skill `as`; `doing` (one line on what a session works on) → skills `as` and `save`

Older scripts can still use `checkpoint` for `pickup` and `kill --idle` for `clean`. A bare `tmux restore` is a no-op for legacy panel hooks. Supply the layout file to restore a saved layout.

## Recover sessions

Use `sunstack reopen <session-id>` to return to a conversation in its previous tmux session and window when possible. Sunstack remembers the folder, window, pane and launcher in a private record on this host. It can recreate a missing window. Pane order and split sizes are best effort. Use `--place here` to override the previous destination.

`sunstack reopen --lost` previews lost agent claims on this server. Use `sunstack reopen --lost --yes` to retry them. The dashboard also shows Lost rows. Sunstack checks the conversation ID before moving the claim. If it cannot confirm the ID, inspect the pane before retrying.

Use `sunstack sessions` for every Claude Code and Codex session the CLIs' own records hold on this host, grouped by working folder: running or not, with or without a tmux pane or a team. A row carries the ID, tool, host, folder, state, last activity and a name when there is one. The states are `pending`, `active`, `idle`, `not_running` and `unknown` with a reason. Filter with `--state`, `--days` or `--since`, `--folder`, `--tool`, `--origin`, `--team` or `--no-team`, and `--limit` (50 rows by default, newest first). `--json` returns a flat list with the count before filtering. `unknown` carries a reason: `held_no_window` means a running Codex process holds the thread's record and no window is proven for it. Archived Codex threads are counted and listed only with `--archived`. `sunstack team --sessions` lists one team's claimed sessions.

Use `sunstack session <id>` for one session's facts: origin, team, agent, its tmux pane or the reason it has none, launcher, model, resume command and subagent threads. Add `--chat` for its last prompts and replies, or `--transcript --from N --to M` for a part of the whole record. All three are read-only, take `--json` and work for a session with no pane.

The same commands read other hosts of the org: `sunstack sessions --host <name>` or `--host all`, and `sunstack session <host>:<id>`. The other host answers through the hub, to the user and to a Claude or Codex session alike, and records each call, with no text, in `~/.sunstack/log/reads.jsonl`. When it does not answer, its running sessions come from its last snapshot, each row with `source_reason` and `as_of`. A snapshot carries a count for each of the 30 working folders with the newest sessions that do not run and one total for the rest, not a row for each.

Use `sunstack wait <session>... --for pending,idle` to wait until sessions reach a state (`--any` for the first one, `<host>:<session>` for another host), and `sunstack events` for one line per state change on every host until you stop it. tmux is the truth about windows and panes, whoever changes them: while the connector runs, a split, a close, a move or typed input shows within a second here and within two on your other hosts, with nothing to add to your tmux config. Both only read. An ended turn is reported as `turn_ended`: it does not say that the work succeeded. A session that stops or a host that cannot be reached is a result of its own. Changes come from a look every 10 seconds, so they usually show within 15 seconds (about 30 on a busy host), and a turn that fits between two looks is not reported. No event carries a prompt, a reply or a title.

Run `sunstack alerts on` to get a desktop notification when a session on any of your hosts begins to wait for you (macOS, or Linux with `notify-send`). It is off by default. It comes once each time, names the session and host only, and stays quiet for a pane you are looking at. The command prints two lines for your tmux config: a count of waiting sessions for the status line, and a key that goes to the one that has waited longest on this host. It changes no config file.

Every message, start, resume and close that one host asks another for is written to `~/.sunstack/log/ops.jsonl` on both hosts, with who asked, why it was allowed and the result, never its text. An operation that cannot be logged is not done. `sunstack review` reads that log and the grant log together and lists what does not fit, such as an operation with no grant behind it, and with `--host all` compares the logs of the hosts. It reads only. A program that runs as you can change these logs, as it could over SSH.

Run `sunstack attach <host>:<session>` to open another host's tmux in your terminal, at that session's pane, as if you sat there. `sunstack peek <host>:<session> --follow` is a live view that takes no keys. Any pane works, whatever runs in it. Both are for you only, never for an agent. A terminal needs your permission on the host it opens on, once for each host: `sunstack org trust <host> --control` there. It is off by default and allows everything you can do at that tmux. The connection goes through the hub and is encrypted from host to host. SSH is the fallback when that cannot open, never after a refusal, and the command shows which way it took and why.

Use `sunstack tmux tree` to see every tmux pane by session and window, with the Claude Code or Codex session in it. `--sessions` leaves out the other panes, and `--host <host>` shows another host. Use `sunstack tmux tree --by project` to see placements by team or folder. Both accept `--json` and include sessions without panes in a separate list. Resume commands are suggestions only. A closed session may still appear in recent history even if it held no claim. Two Codex windows in one folder share a writer, so no process evidence ties a window to its thread. Sunstack compares the prompts each pane shows with the prompts each candidate thread records, on every scan, and pairs them when a pane shows prompts of one thread only and no other pane shows that thread's prompts (`pane_proof: screen`). A prompt counts from 20 characters. A window it cannot pair stays unlisted: the note names its pane and `--json` lists it under `unlisted` with the reason `ambiguous_thread`, how the comparison ended and the candidate threads with what matched. A prompt sent with `sunstack drive <pane>` ties that pane to its thread. `sunstack pair <pane> <thread id>` states a pairing, which is shown as stated, not verified, and is dropped when that CLI exits or a screen contradicts it. Local `org --json` adds `project` and, when known, `window_name` (the last saved window for a closed session).

The project view groups sessions by team root or, outside a team, by working folder. Sessions in separate folders stay separate even within one Git repository. A live child in the same project or a teamless subfolder nests under its unique starter. Each row keeps its own `cwd` and `project`. The tree's JSON includes `remote` when known for a teamless project. The optional `started_by`, `last_driven_by` and `last_messaged_by` links each contain `session_id`, `name` and UTC `at`. Links describe local activity and grant no permissions. A shared inbox delivery with no identifiable session leaves the link unchanged.

The existing local session records keep these links without copying prompts or messages. Recent history normally lists up to 20 closed sessions from the last seven days with a transcript and prompt history. The org history scan prunes unclaimed records older than the requested history period, with a minimum of seven days since the last record update. The tree never prunes records. Only claimed sessions qualify for automatic recovery.

### Change any pane

These work on every pane, whatever runs in it. Put `<host>:` before the pane for another host of your org that gave this one control (`sunstack org trust <host> --control` there).

```sh
sunstack tmux split %12 --right --size 40%
sunstack tmux resize %12 --width 80
sunstack tmux zoom %12
sunstack tmux swap %12 %14
sunstack tmux new-window billing --name logs
sunstack tmux close %12          # undo is possible for 10 minutes
sunstack tmux undo               # back in its old place
sunstack tmux hide %12           # out of sight with no limit
sunstack tmux hidden             # what is closed or hidden, and until when
sunstack run --wait --name tests -- make test
```

A closed pane's program goes on until its time is over. It is in a tmux session called `_sunstack_hidden`, and the time limit is kept by tmux itself, so a restart of Sunstack changes nothing. A session in it still shows in every list and can still alert you. `sunstack run` starts a command in a new pane. With `--wait` it prints the last lines and ends with the command's exit code.

An agent may do this where every pane it changes is in its team, in its folder or made by it. Elsewhere it needs a grant with the kind `layout` or `run`, and it closes only panes it made. Each operation is a line in `log/ops.jsonl`, without the command.

If you use tmux-resurrect, add the `sunstack tmux save` hook (`sunstack help all`). It leaves hidden panes out of the saved layout. Without the hook, tmux-resurrect saves them too, and after a restore they are plain shells in `_sunstack_hidden`, with no time limit and no undo.

### Arrange, open and find

Run these commands inside tmux. Use an exact working folder, a session ID or unique name, and a window target from `tmux tree` (session:index, @ID, an exact name or a pane in it).

```sh
sunstack tmux goto <session>
sunstack tmux rename-window <window> <name>
sunstack tmux layout <window> --layout main-right
sunstack tmux move <session> --to <window>
sunstack tmux move <session> --new-window
sunstack tmux gather <folder> --into window
sunstack tmux open <folder>
sunstack tmux restore-session <session>
```

For `open` and `gather`, a bare name matches known projects first, then a local folder. Use `./name` to choose a local folder explicitly. If several projects match, provide the path.

Every action previews in a noninteractive shell and asks on a terminal. With `--json`, inspect `plan`, `plan_id`, `done` and the refusal `reason` if any. Apply a reviewed plan with the same arguments and `--plan <plan_id> --yes`. Paid launches, emptied windows or sessions and cross-team moves or renames require the user to run the command personally. A changed target invalidates the plan. Multi-pane operations stop on a failure and report completed steps.

The layouts are `tiled`, `rows`, `columns`, `main-left`, `main-right`, `main-top` and `main-bottom`. Rename disables automatic naming only on the target window. Layout, move and gather previews list non-agent panes that may be resized in the destination window. Confirm changes to mixed destinations personally in a terminal. Gather leaves workers together when they already share a window, even with a shell. Otherwise it prefers a project-only window and can tile workers alongside shells with approval. To separate workers from other panes explicitly, use `sunstack tmux gather <folder> --into window --new-window`. Use `--into session` for a dedicated tmux session. Existing workers keep their pane IDs. Open focuses a single open window, restores a unique lost claim or plans one new worker. Choose `--agent ID`, `--tool TOOL`, `--launcher NAME` or `--resume SESSION_ID` explicitly when needed. Use the tree again between actions.

### Versions and usage

`sunstack health` checks the tmux version. The [tmux changelog](https://github.com/tmux/tmux/blob/master/CHANGES) places indexed hooks before 3.2, popups in 3.2, titled popups in 3.3 and mirrored layouts in 3.5. Use tmux 3.5 or later for the full workspace command set. Earlier versions receive a warning and unsupported actions stop before changing panes.

`sunstack launch list --json` includes `versions` for the installed CLI adapters and this host's launcher definitions. Health reports the same checks. The supported baselines are [Claude Code 2.1.169](https://github.com/anthropics/claude-code/blob/main/CHANGELOG.md) for background job IDs and states, and [Codex 0.155.0](https://github.com/openai/codex/releases/tag/rust-v0.155.0) as the tested terminal baseline. Direct commands receive only their version flag with a two-second timeout. Wrappers and account switchers are checked for availability without running them. When a wrapper ends in a known CLI on PATH, `path_version` identifies that binary separately from the unprobed wrapper.

`sunstack usage --since 7d --json` reads local session transcripts, current tmux counts and Sunstack event logs on demand. Omit `--json` for totals first and use `--sessions` to append named work sessions. JSON keeps exact integers, session IDs and folders. Codex automatic reviews have their own `reviewer_sessions` and `reviewer_total` outside work totals. Use a day count, UTC date or RFC 3339 start time. The default is seven days. This command sends nothing and includes no prompts, replies or message bodies.

- Session totals include distinct user turns, reported input and output tokens and the first and last activity within the requested period. A missing measure is null. Partial totals contain only known values. A session that spans days or models counts once in each relevant group.
- The `input_tokens` total includes cache. Claude input combines the native uncached count, cache reads and cache creation when all three are recorded. Codex input already includes cached tokens. The `uncached_input_tokens`, `cache_read_input_tokens` and `cache_creation_input_tokens` breakdowns are separate from `output_tokens`. The Claude context value uses the last complete input breakdown. Codex uses differences of cumulative token counts and the [last active context total](https://github.com/openai/codex/blob/main/codex-rs/tui/src/token_usage.rs). Check `context_at` for freshness. These are transcript observations, not live estimates or billing data.
- Projects are team roots or working folders. Launcher names come from local session records and models from transcripts. For manual starts without a launcher record, an explicit CLI source counts under the plain tool. Unknown means no reliable attribution. The scan includes additional configured account homes and omits nested subagent transcripts.
- Tmux counts cover the default and caller's servers. Sunstack counts are recorded spawn, send and accepted drive events. Earlier logs may lack free launches and host inbox deliveries. The usage report names the first release that recorded drives. Earlier drive counts are unknown. Those actions now append a time and event type locally when they occur. No background collector is installed.

### Automatic recovery

To enable automatic recovery, preview `sunstack tmux install --recover`, then apply with `--yes`. On first attach after the server restarts, Sunstack tries to resume claimed agent sessions once. Unknown launchers, missing transcripts and incomplete scans require attention. Release a claim before intentionally closing its pane. No layout plugin is required.

Reusing an existing pane requires a recognized empty shell prompt. A custom prompt can prevent reuse. Leave that pane alone and use `reopen <session-id> --place here` for a fresh pane.

## Resume sessions with tmux-resurrect

To resume Claude Code and Codex sessions when you restore a layout, put these two lines in your tmux config. Make sure `sunstack` is on the tmux server's PATH. Leave the CLIs out of `@resurrect-processes` so the plugin won't replay their first prompts.

```tmux
set -g @resurrect-hook-post-save-layout 'sunstack tmux save'
set -g @resurrect-hook-post-restore-all 'sunstack tmux restore "$(last_resurrect_file)"'
```

Save once with the hooks enabled. Sunstack masks claim tokens in the saved commands and writes a private `.sunstack.json` file beside the layout. Keep the pair together. The restore hook uses the plugin's `last` link and skips unidentified sessions, missing transcripts, sessions already open and panes without an idle shell in the saved folder.

For optional layout-first startup with `--recover`, set `@sunstack-layout-first` and `@resurrect-never-overwrite` to `on`, give `@resurrect-dir` an absolute path and leave `@resurrect-processes` unset or `false`. Load the plugin before the first attach. Use one startup restorer only. Automatic recovery uses newly restored slots for claimed agents and native placement for sessions newer than the save. A manual layout restore also resumes identified free sessions. Saves remain manual.

Each session resumes by ID with `claude --resume` or `codex resume`. Sunstack uses the recorded launcher and its current options, including any Codex sandbox and model settings. It doesn't replay one-time command flags. If the launcher is unknown, the output marks the host default. An existing agent claim follows the session to its new pane.

## How agents reach each other

Sunstack stores agent messages in `sunstack/_local/inbox/<id>/` and messages for free sessions in the host inbox. Cross-host mail stays queued until the hub takes it. A delivery receipt confirms arrival in an inbox. Getting the recipient to look at it depends on where it runs:

- **A live Claude Code or Codex session in tmux:** `send` types a one-line nudge (`/sunstack:check …` or `$sunstack:check …`) into its pane. It only types into a pane whose foreground program is that CLI, never into a shell.
- **A Claude Code or Codex session outside tmux:** the message is delivered, and the plugin's prompt hook tells it at its next prompt. `sunstack org` marks such sessions; `sunstack reopen <session-id>` moves a closed one into a tmux pane so it can be woken, a new one or, with `--pane`, one back at its shell.
- **No live session:** the message waits; `sunstack spawn` starts a session for the agent with your approval and reports its actual tmux location. If the caller pane is unknown, it opens a new window in the verified caller session or uses the team or folder home. `--json` reports `where` and the fallback reason `caller_unknown`.

Several sessions of one agent share its inbox; a session takes a message before working on it, so only one handles it.

A nudge is typed only while the CLI shows its normal input box, never while it shows a menu, a question or an approval prompt, and it carries no digits or names that could pick an option. Before Enter the input line must hold exactly the nudge: if you were typing a draft there, the nudge is erased and your draft stays unsent. Otherwise the message waits for the hook or the next check.

On a draft refusal, Sunstack can keep the five latest composer captures in `$SUNSTACK_HOME/log/draft-*.json` (up to 2,048 bytes of styled text each, private to your account). Longer prompts and prompts with special characters are stored in private files in `$SUNSTACK_HOME/drive/`. A later file-backed drive removes prompt files older than seven days.

Codex can ask for hook review after installation or a change. With `sunstack prompts --codex-hooks on`, the connector can trust all pending hooks in any Codex pane it watches, including sessions started outside Sunstack. Claude folder trust has a separate setting and requires a team folder. `sunstack wait` sends no work prompt. It can answer a recognized trust screen under these settings.

## Several hosts

Hosts of one org connect through one always-on host, the hub, over Tailscale. The hub stores files and passes traffic; each host stays in charge of its own sessions and inboxes.

- On the hub: `sunstack hub init <org>`, then `sunstack hub connect --install`, which keeps it listening on its Tailscale address only. For each other host, `sunstack hub invite` prints a one-time code (10 minutes). On that host: `sunstack org join <hub's Tailscale name> --code <code>`, then `sunstack hub connect --install`. No accounts and no SSH keys: each host gets its own token, tied to its Tailscale address.
- Message bodies are sealed to the receiving host and signed by the sender, so the hub carries mail it cannot read or change. Each host remembers the keys it first sees; a key that changes stops that host's mail until you compare fingerprints (`sunstack org keys` on both machines) and run `sunstack org trust <host>`.
- `sunstack org` and the dashboard show host status and the age of each snapshot. Routine snapshots omit prompts, replies and pane text. Joining an org is the permission: after `sunstack hub invite` on the hub and `sunstack org join` on a host, every host of the org can list and read the sessions of the others (a pane's end, facts, prompts and replies) and message them, in both directions, with nothing else to set up. Starting sessions and updating sunstack on another host need one `sunstack org trust <host>` there for each host that joined after it; the hosts an org already had are trusted. To restrict one host, run `sunstack org deny <host> peek` on the host it should not read; `sunstack hub revoke <host>` on the hub removes it from the org. `sunstack org --by host` shows, per host, what you can do with it and what it can do here, with the command that changes each no.
- `sunstack send <host>:<team>/<agent> "..."` reaches an agent on another host within seconds. A message from another host is a request: the receiving session asks you before anything consequential, and user-only commands never run from another host.
- `sunstack hub revoke <host>` cuts a host off at once.
- A machine that must never reach your home network (a cloud server, say) can be a managed host instead. It runs no connector and no Tailscale: the hub pulls it over SSH every 30 seconds with its own key, which the machine limits to one sunstack command. On the hub: `sunstack hub manage <name> --ssh <alias>` prints a line to run on that machine, then run it once more. Other hosts see it, message it, peek and spawn there under its own grants. What it sends goes out only as replies to what it got; anything else waits on the hub (`sunstack hub held`).

### Open it on your phone

`sunstack web` serves a small web app from the connector that already runs. Activity shows what waits for you on every host, Projects the sessions of each folder, and Machines each host's tmux windows. From there you open any pane live, every screen of a tmux session at once, or the conversation of a session. Find looks through all of it. The bell counts what waits and what is new.

**Answer with one tap.** When Claude Code, Codex or Antigravity CLI asks for an approval, or Claude Code or Antigravity CLI asks you to choose, the app shows the whole command, change or question with a button for each answer, as the CLI words it. A choice that allows more than this once asks you a second time. Just before it answers, the host with the pane reads the question again: if it changed or was answered meanwhile, nothing happens and the app says so. A question that is not known in full can only be opened: a pane too small to show all of it, a trust screen, a Sunstack grant, or a CLI version that words it differently.

**Write and arrange.** The box under a conversation sends a message the way `sunstack drive` types it: never over a draft and never into a question. The button beside it stops the turn. While the session waits for you, its question stands there instead, with its choices or the end of its screen and the terminal. The menu on a pane splits, moves, resizes, renames, hides and closes, as `sunstack tmux` does, with an undo for 10 minutes after a close. Start a session with + on a project, and resume one that ended from the notifications. `sunstack web on --read-only` leaves all of this out, and the terminal too.

**Pin what matters.** Pin a session with the button in its head (on a phone, in its menu), and it stays on top of Activity and of the list beside it, right below what waits for you. The dashboard and the popup have the same pins (`p` there). A pin follows its session by folder and name, so it stays after `/clear`.

**Send pictures.** The picture button in the message box takes photos and screenshots (up to 6 with a message). On a computer you can paste them or drop them in too. A picture over 1 MB or 2000 pixels is made smaller first. It goes to the host that runs the session, is kept there in `~/.sunstack/images` (one older than 7 days is deleted when the next arrives), and Claude Code and Codex read it with the message.

**Type into a pane.** "Type here" opens the pane's own tmux as a terminal in the page, on every host. On a phone the pane fills its window and the window takes the size of the phone, with a bar for Esc, Tab, Ctrl and the arrows. Everyone who looks at that window sees it small meanwhile. It is as before when you leave, and 30 seconds after the phone sleeps or loses the connection. Keys typed without a connection are dropped, never sent later. The app draws the terminal with [xterm.js](https://xtermjs.org), which is part of the binary.

1. On the host that is always on, usually the hub, run `sunstack web on`. A single machine needs an org of its own first: `sunstack hub init <name>`, then `sunstack hub connect --install`.
2. Open the address that it prints, on a phone or computer that is signed in to your Tailscale. On a phone, add it to the home screen.

- **Where it listens.** On the machine's Tailscale addresses only, port 7732 (`--port` changes it). Tailscale encrypts the traffic between your devices, so the address starts with `http`. When Tailscale is down, `sunstack web` says so and the app opens by itself once it is up.
- **Who gets in.** Only the Tailscale account that the machine is signed in with, or those you name with `--login`. The app asks Tailscale who each connection comes from and believes nothing that the browser says of itself. Everyone on the list can read every conversation and every screen and do there what you can, so name only yourself unless you mean it. `sunstack web on --also <login>` adds one. Tagged devices have no account and never get in.
- **The secret in the address.** It keeps other programs and websites on your own devices out, since those are signed in as you too. A program that runs as you on that machine can still read it, as it can read everything else of yours. `sunstack web off` and on again makes a new one.
- **A firewall on that machine** has to let `sunstack` take connections. If the page never loads although `sunstack web` shows no error, look there first.
- **HTTPS, through Tailscale Serve.** `sunstack web on --serve` prints one `tailscale serve` command, for you to run once, and the app then listens on 127.0.0.1 only. Tailscale asks you to turn certificates on, and the names of the machine and of your tailnet then appear in a public list of certificates. A setup made with v0.30.0 stays like this until you run `sunstack web on`, which gives a new address. Sunstack never changes your Tailscale settings.
- **Another host** shows its panes and conversations when it allows `peek`, as for the commands. To answer, write or change something there, that host needs `sunstack org trust <this host> --control`.

`sunstack web off` closes it at once, for open pages too.

## Keeping work honest

- **Briefs.** A `task` message must say what to achieve, what it may touch, when it is done, how to check it and what to report, or it is refused.
- **Proof of done.** A finished key result says how it was checked (`verified: go test ./... @ f51abe4`, or `verified: none` with a reason); `sunstack next` flags the ones that do not.
- **Asks.** Questions only you can answer go on the agent's board with a default and a date. Work goes on around them, `sunstack next` lists them all in one place, `sunstack answer` replies, and an unanswered ask takes its default.
- **Rules after compaction.** The `SessionStart` hook gives a compacted session its pillars and unaligned directives back, not just its identity.
- **Resumes.** `as` starts with what changed since the agent last saved (commits, other agents' needs, new messages), so a resumed session continues instead of redoing work.
- **A ledger of tasks.** A task from a team member stays open until the recipient replies `done`. For tasks from outside the team, acknowledgment also closes the recipient’s local entry. Check the linked reply for evidence of completion. `sunstack tasks` lists them (`--json` too), `next` flags one open for 3 days, and a task that failed twice becomes a question for you instead of a third try.
- **A halt.** `sunstack halt "<reason>"` pauses the team: work in progress saves and stops, nothing new starts, until `sunstack halt --off`.
- **Acceptance checks.** The `verify` skill hands your manual check of a delivery to an agent: it quotes what you asked for, in the conversation and in the boards, pillars and earlier corrections, and a verifier answers met, partly, not met, changed, pending or unverifiable for each, with evidence from driving the real app through the project's run map in `sunstack/verify/<app>/`, which it creates the first time. Adapted from pstack's verification skills.
- **Formal checks.** The `formal-verify` skill checks one promise against every case in a stated scope, not a sample: every order of steps or every input up to a bound in code, every state and event in a design, every requirement, claim and term in a document. The check counts only after it has failed on a deliberate break, and the report names the bound and what it leaves out. Requirements shaped like properties ("always", "never", "every") go through it during acceptance checks. Adapted from pstack's formal verification skills.
- **Review on the other CLI.** `tool: codex` (or `claude`) in an agent's `role.md` sets the CLI `spawn` starts it on, so a reviewer can run on a different model from the builders.
- **A session cap.** `spawn` stops at `max_sessions` live sessions per team (`sunstack/TEAM`, default 6) unless you agree to more.

## What needs your approval

Agents update their own boards and context on their own. Changing a pillar, an agent's `role.md` or the team objectives, and creating, renaming or deleting an agent, always waits for you: `sunstack install` sets Claude Code and Codex to ask before `sunstack amend`, `hire`, `rename`, `fire`, `kill`, `clean --yes`, `direct`, `answer` and `halt`, and before a host joins or leaves an org (`org join`, `org leave`, `org trust`, `hub init`, `hub invite`, `hub revoke`). If your Codex config sets `approvals_reviewer`, Codex sends those prompts to its automatic reviewer instead, and the skills' own questions are what keep you in the loop.

Every agent is `<title>.<name>`: the title is the role, the name is one agent in it, so a project can have `researcher.macro` and `researcher.equities`. One agent can work on several tasks at once, one session each, so different tasks usually share an agent; a second agent of a role is for work that needs its own lasting context or pillars. Each has its own `role.md` copy, pillars and context. A new agent's role comes from `~/.sunstack/library/` (your own, saved with `sunstack library save`), then the built-in `builder`, `reviewer` and `verifier`, then another agent of the same role in the project.

## Development

```sh
go test -race ./...
go build -o dist/sunstack ./cmd/sunstack
scripts/build-dashboard.sh dist/sunstack-dashboard   # Node 24 and yarn; see dashboard/README.md
```

The tests build the binary and run it in separate processes, so the claim and commit races are real. Tagging `v*` publishes both binaries for macOS and Linux through goreleaser; the dashboard is built on one runner per platform. Windows is not supported.

Release only with the script, after bumping the version in both plugin manifests and committing:

```sh
scripts/release.sh vX.Y.Z --update-local
```

It checks the tree, the manifests and the docs page, runs `go vet`, pushes `main`, and waits for CI, which runs the tests. It tags only when `scripts/ci-green.sh` reports that the macOS and Linux jobs passed, then waits for the release build, and updates this machine (`--update-local`) only after that succeeds. `scripts/ci-green.sh <commit>` alone says whether a commit is safe to tag.

To look at the web app with made-up data, run `go run ./scripts/webdemo` and open the address it prints. Its browser check is `yarn install && node check.mjs` in `internal/web/browser`.

## Credits

Several of Sunstack's working rules are adapted from [pstack](https://github.com/backnotprop/pstack), the standalone mirror of Cursor's [pstack plugin](https://github.com/cursor/plugins/tree/main/pstack) (MIT): task briefs and proof of done, rules that return after compaction, asks with a default, the delegation ledger, halt, follow-up rounds with the whole scope, review on another model, acceptance checks through a project run map (whose section names follow pstack's), triage of the issue log, and formal checks that must catch a deliberate break (from pstack's formal verification skills). Sunstack adapts the ideas to its own CLI and skills; no pstack code or text is included.

## License

Apache-2.0
