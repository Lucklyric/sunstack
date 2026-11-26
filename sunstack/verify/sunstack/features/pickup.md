# pickup and the wrap note

`pickup` prints where a folder's work stands: the last wrap note, git, the team's open work and what is next. It works with or without a team. `pickup --save` stores a wrap note for the session, and after a compaction the SessionStart hook points the session at it.

## Sub-features

- `pickup-report` prints the report with no note.
- `pickup-save` stores the session's wrap note.
- `pickup-since` shows the note and only the commits made after it.
- `pickup-other` shows another session's note, marked as such.
- `pickup-team` shows the team's Now and Done entries.
- `pickup-hook` names the note at SessionStart.
- `pickup-alias` keeps `checkpoint` working.
- `pickup-plain` works outside git and outside a team.

## How to get to it

- `sunstack pickup` in the folder.
- `sunstack pickup --save <file>` from a session (the wrap skill runs it).
- `sunstack checkpoint`, the v0.19.9 name.
- `sunstack hook` with a SessionStart event on stdin (the plugin's hook runs it).
- Skills `/sunstack:pickup` and `/sunstack:wrap`: no scenario yet, they need a live CLI session.
- A folder with checked-out submodules (one block per submodule): no scenario yet.
- Codex (`CODEX_THREAD_ID`): no scenario yet.

## Driving it

Preconditions:

- the baseline team (`"$RUN/seed"`, then `cd "$RUN/proj"`)
- no wrap note for the folder: `ls "$RUN/home/wrap"` fails
- a note body: `printf 'Read first: plan.md\nOpen: finish hello.txt, next step write the file\n' > "$RUN/evidence/note.md"`
- for S5 only, the key results of `board-next.md`'s preconditions

- **S1 Report with no note.** (session 1) Run `"$RUN/s1" pickup`. Result: `== wrap note` with `none for this folder`, then `== git .` with `last commits:`, the `seed` commit and `uncommitted: none`. Exit 0.
- **S2 Save a note.** (session 1) Run `"$RUN/s1" pickup --save "$RUN/evidence/note.md"`. Result: `saved the wrap note <path>` with the path under `$RUN/home/wrap/proj-<hash>/` and named after the session ID. Second view: `stat -f '%Sp' <path>` (Linux: `stat -c '%A'`) prints `-rw-------`, and the file starts with `saved:`, `folder:`, `session:` and `commit .:` lines, then `---`, then the body.
- **S3 Report after more work.** (session 1) After S2, run `echo second > second.txt && git add -A && git -c user.name=verify -c user.email=verify@example.com commit -q -m "second change" && echo wip > draft.txt`, then `"$RUN/s1" pickup`. Result: `saved 0m ago by this session`, the note's lines, `commits since the note (<rev>):` listing `second change` and not `seed`, and `uncommitted (1):` with `draft.txt`.
- **S4 Another session sees it.** (session 2) After S2, run `"$RUN/s2" pickup`. Result: the wrap note line reads `by another session` and the note's body follows.
- **S5 Team work.** (session 1) With the key results arranged, run `"$RUN/s1" pickup`. Result: `== team proj: in progress` with `builder.alice KR1 hello.txt says hello`, and a `done` block with `KR2 Scaffold the repo (verified: ls @ abc1234)`.
- **S6 The hook after a compaction.** (session 1) After S2, run `printf '{"session_id":"1a1b2c3d-4e5f-4a6b-8c7d-8e9f0a1b2c3d","cwd":"%s","hook_event_name":"SessionStart","source":"compact"}' "$RUN/proj" | "$RUN/s" hook`. Result: one JSON object with `"hookEventName":"SessionStart"` whose `additionalContext` says a wrap note for this folder was saved and to run `sunstack pickup`.
- **S7 Save without a session.** (user) Run `"$RUN/s" pickup --save "$RUN/evidence/note.md"`. Result: `no_session`, exit 2, and no new file under `$RUN/home/wrap`.
- **S8 The old name.** (session 1) Run `"$RUN/s1" checkpoint`. Result: the same report as `pickup`, exit 0.
- **S9 wrap is a skill.** (user) Run `"$RUN/s" wrap`. Result: `unknown command: wrap is a skill, not a command`, naming `/sunstack:wrap`, exit 2.
- **S10 Outside git and a team.** (user) Run `mkdir "$RUN/plain" && cd "$RUN/plain" && "$RUN/s" pickup`. Result: `none for this folder`, then `== git` with `not a git repository`. Exit 0.

## Gotchas

- `"$RUN/s"` removes the session ID on purpose. Use `s1` or `s2` for anything that saves or reads a session's own note.
- The team name in the headers is the project folder's name (`proj` here).
- The `== next` block is `sunstack next` for this session, so its count differs from `next --team`.
- "Since the note" comes from the note's `commit .:` line. A note saved on a branch that was later rebased falls back to "commits since <time>" and says the note may be out of date: no scenario yet.
- The hook prints nothing when the folder has no note, or only another session's note older than 7 days.
