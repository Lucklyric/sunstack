---
name: save
description: Save the current Sunstack agent's work and lessons into its board and context, archive what is outdated, and ask the user to approve rule or objective changes. Use for "save" in a session holding a Sunstack identity, "sunstack save", "/sunstack:save", changing a pillar or agent rule, or before ending or switching identity.
---

# Sunstack: save

Skill only: `/sunstack:save` in Claude Code, `$sunstack:save` in Codex. It runs `sunstack snapshot`, `commit`, `tidy` and `amend`.

Asked to get ready for a compaction, `/clear` or the end of the session? Use the wrap skill
instead: it runs this one for the agent's part. Sent here by another skill, go on.

Two kinds of change, handled differently:

- **Plan and experience** (`board.md`, `context.md`, threads, archive) are written
  automatically, through a snapshot and a checked commit so a concurrent writer (another
  session working as the same agent, or another tool) is never overwritten.
- **Rules and objectives** (pillars, `role.md`, objectives and the user's key results in
  `BOARD.md`) change only with the user's approval, every time. This is how the agent improves
  itself, and the user must see each step.

Every entry you write starts with today's date: `- <YYYY-MM-DD> ...`.

## 0. Who am I, and the rules

- You need the root, id and token from the `session state` block that `sunstack as` printed in
  this session. If you do not have them (for example after compaction or `/clear`),
  recover them as the as skill says (Recover this session's identity). Never guess.
- Run every `sunstack` command on its own, with nothing chained after it, so the user's
  permission rule for `sunstack` matches.
- When a step fails in a way this skill does not cover, or you had to work around Sunstack, leave a note: `sunstack issue "<what happened, at which step>"`, never message or brief text. Failed commands are already recorded.
- If a `sunstack` command exits non-zero in a way not handled below, show the error and stop.
  Do not go on to release or to removing a thread.

## 1. Decide what to write

- **board**: which key results this session moved. Update their line and date, move finished
  ones to Done with today's date, add new ones under Now or Next, each tagged with the team
  objective it serves (`[O<n>]`) and its `needs:`. If a directive newer than `aligned:` is
  addressed to this agent, make the board follow it and set `aligned:` to the last one checked.
  Each Now entry this session owns ends with `(by: <session_name>@<host>)`, using the
  `session_name` from session state and this host's short name (`hostname -s`), so sessions on other hosts can tell
  whose it is. Leave other sessions' Now entries as they are. A key result that fits no objective goes to
  Open questions in context, for the user.
  - **Done needs proof**: an entry moving to Done ends with `(verified: <how> [@ <commit>])`,
    naming checks this session actually ran (`go test ./...`, `ran the backtest on 2026-09`,
    `user reviewed`, `reviewed by codex`), with the short commit when there is one. With nothing to run, write
    `(verified: none, <reason>)`. Never write a check you did not run.
  - **Asks**: a decision only the user can make goes under `## Asks`:
    `- <date> Q<n> <question> (options: <a> | <b>) (default: <a> after <date>) (by: <session>@<host>)`.
    The default is required; pick the safer choice and a date a few days out. Key results that
    wait on it carry `needs: user#Q<n>`. An `answer` message, or the user's answer in this
    session, moves it to Done with `(answered: <answer>)` and a Decision. An ask past its
    date with no answer: take the default, move it to Done with `(answered: default)`, add
    `- <date> Took the default for Q<n>: <answer>` under Decisions, and tell the user. Never
    make an ask of something that needs explicit approval (step 2, hires, fires, anything
    irreversible).
  - **Labels**: a decision or finding written to context says whether it was measured (with
    its evidence), inferred, or a guess.
  - **Before an ask**: if running something would answer it (behavior, timing, output, a quick
    prototype), run it instead. Asks are for product or preference calls only.
  - **Leave it resumable**: each Now entry this session owns says where it stands and the next
    step, so a fresh session can continue from the board alone.
- **context**: new decisions with reasons, pitfalls, open questions, and processed messages
  that had real effects. If a thread is finished, its conclusion goes in here too, so it is
  committed before the thread is removed (end of step 5). Not a log of steps, not what git or the code already shows. Write
  these without asking, unless an entry reverses an earlier decision, changes or removes
  someone else's entry, or would drop content: then ask first.
- **archive**: entries in context that are no longer true or useful (superseded decisions,
  fixed pitfalls, answered questions) move to `archive/<YYYY-MM>.md` of the month they were
  written. Move, never just delete.
- **objectives**: if the work shows a team objective or one of the user's key results is
  wrong or missing, that is a proposal to the user: step 2, with the team `BOARD.md`.
- **pillars**: did this work show a pillar is outdated, conflicting, or missing? That is a rule
  change: go to step 2.
- **role.md**: should this agent's way of working change for this project? Also a rule
  change: step 2.
- **repeats**: compare this session's new Pitfalls with the ones already in context, and look
  for a correction the user gave twice in this session. Each repeat gets one proposal, the
  strongest that works, in this order: a check that catches it (a test, lint or script in the
  project, or a `health` check when it is about Sunstack itself), then a pillar line, then a
  line in `role.md`. A check is ordinary project work: offer it to the user. A pillar or
  `role.md` line goes through step 2. Record a declined proposal under Proposals with
  `declined` and the date, and do not propose that repeat again.

The user can also ask directly to change a pillar or this agent's `role.md`; handle it in
step 2 the same way. If nothing is worth keeping, say so and stop.

## 2. Rule changes: ask the user now

For each rule change, and for any still-pending line under `## Proposals` in context.md:

1. Snapshot the target (no token needed):
   `sunstack snapshot --root "<root>" "<id>" pillars.md`, or `role.md`, or
   `sunstack snapshot --root "<root>" --team` for the team `PILLARS.md`, or
   `sunstack snapshot --root "<root>" --team BOARD.md` for objectives and the user's key results.
2. Write the complete new file directly into `candidate_dir` under a name used only for this
   proposal (for example `pillars-<time>.md`), changing only what is proposed. Pillars stay one
   dated, checkable line each. `role.md` keeps its frontmatter. Use that exact file for amend,
   and do not rewrite it after the user has seen it; an edit means a new file and a new showing.
3. Show the user the change: the file, the lines before and after, and why. Do this even when
   the user asked for the change: a request is not approval of your exact wording.
4. Ask: approve / edit / reject / later (with AskUserQuestion if you have it, otherwise as
   numbered options), end your turn, and wait for the user's reply. Run amend only after an
   explicit approve in that reply. Claude Code or Codex may then show their own prompt for the
   command, or an automatic reviewer may decide it; either way, the user's reply to your
   question is the approval that counts.

   ```sh
   sunstack amend --root "<root>" "<id>" pillars.md "<candidate file>" "<checksum>" --summary "<one line: what changes>"
   ```

   For the team files: `sunstack amend --root "<root>" --team "<candidate file>" "<checksum>" --summary "..."`
   (PILLARS.md), or `sunstack amend --root "<root>" --team BOARD.md "<candidate file>" "<checksum>" --summary "..."`.
5. Record the outcome in context (step 3 writes it):
   - **approved** (exit 0): remove it from `## Proposals`, add under `## Decisions`:
     `- <date> User approved: <change>`
   - **rejected**: remove it from `## Proposals`, add under `## Decisions`:
     `- <date> User rejected: <change> — <reason if given>`. Never propose the same change again.
   - **later**, or no answer: keep it under `## Proposals`; it is asked again at the next save or as.
   - **edit**: rewrite the candidate with the user's wording and show it again.
   - **exit 3 `mismatch`**: the file changed; snapshot again, redo the candidate, ask again.

Never run amend without first showing the change. Change another agent's rules only when the
user asks for it, or approves a change you showed them (the hire skill's role extension).

## 3. Snapshot each file you will write

```sh
sunstack snapshot --root "<root>" "<id>" board.md --token "<token>"
```

Then the same for `context.md`, and for `threads/<topic>.md` or `archive/<YYYY-MM>.md` when
you write them. Each output gives `checksum`, `candidate_dir` (this session's own folder), and
the current content. A `board.md` snapshot also prints `next keys: KR<n> Q<n>` on stderr: the
next free key of each kind, counting the archive. Number new entries from it. When moving entries to the archive, commit the archive first, then the
file they left, so an entry is never lost in between.

## 4. Write the candidate

Write the complete new file directly into `candidate_dir`, with no subfolder: for example
`<candidate_dir>/board.md`, `<candidate_dir>/context.md`, or `<candidate_dir>/<topic>.md` for
a thread. Start from the snapshot content: keep everyone else's lines exactly as they are, keep
the fixed sections, one dated line per entry. Your own intended edits (updating your key
results, recording step 2 outcomes, moving entries to the archive) are allowed.

Write it with your file-editing tool, not a script: a script runner (`uv`, `python`, `node`)
may be blocked by a sandbox (a cache outside the workspace), and the commit then finds no
candidate. If a script is the only way, point its cache inside the workspace first (for uv,
`UV_CACHE_DIR` under `sunstack/_local/`).

## 5. Commit

```sh
sunstack commit --root "<root>" "<id>" board.md "<candidate file>" "<checksum>" --token "<token>"
```

Commit each other file you snapshotted the same way; when entries move to the archive, the
archive goes first.

- **0**: done. Tell the user in one line what was saved (key results moved, entries archived),
  and what rule changes were approved, rejected or postponed.
- **3 `mismatch`**: someone changed the file, often another session working as this agent.
  The output has the fresh content and checksum. Merge your changes onto it: keep every other
  entry as it is and add or update only yours. If your entry contradicts one written by
  someone else, do not pick one: keep both, add an Open question in context, and tell the
  user. Rewrite the candidate and commit again with the new checksum. Give up after three
  rounds and tell the user.
- **1 `duplicate_key`**: a key you added is already used, often by another session that added
  one at the same time, or it is in the archive. Give your entry the new key the error suggests
  (`give the newer entry <key>`),
  update your own references to it, and commit again.
- **4 `busy`**: retry once. If it persists, tell the user (a leftover lock).
- **4 `token`**: this session no longer holds the ID. Stop and tell the user.
- **1 / 2**: show the error. Do not work around it.

A thread is finished: snapshot it, commit its conclusion into `context.md`, then remove it with
the checksum of that same snapshot:
`sunstack commit --root "<root>" "<id>" threads/<topic>.md --delete "<checksum>" --token "<token>"`.
If this says `mismatch`, the thread changed after you summarized it: fold the new content into
context first, then delete against the new checksum.

## 6. Tidy

Run `sunstack tidy "<id>" --root "<root>"`: it moves to the archive Done entries older than a
week or past the 10 newest, and processed messages older than a week whose message is no longer
in the inbox. If it says the context or board is over budget, archive superseded decisions and
fixed pitfalls (step 1's archive rule) or shorten Next, then save again.

## 7. Before a stop

When this save comes before `release`, a pause, or the end of the session: finish or back out
of the current step and start nothing new. Run `git status --short` in the project folder; if
there are uncommitted files, list them and ask the user whether to commit them as one `wip:`
commit. Never commit without that yes, and record the answer in the Now entry.

## 8. Doing

If what this session is doing has changed, update its line:
`sunstack doing --root "<root>" "<id>" "<one line>" --token "<token>"` (`""` clears it).
