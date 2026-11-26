# Sunstack verification map

Read `../run.md` first, then the file for the feature. Each feature file has four parts: Sub-features, How to get to it, Driving it, Gotchas.

## Baseline conditions

`"$RUN/seed"` (see Launch) makes all of these true. Each line names the look that confirms it, from `$RUN/proj`.

- The binary is this checkout's build: `"$RUN/s" --version` prints `sunstack dev`.
- The Sunstack home is the run's own: `ls "$RUN/home"` shows `teams.json`, and no command names another home.
- A team with two free agents: `"$RUN/s" team` lists `builder.alice` and `reviewer.bob`, both `free`.
- No objectives, directives or key results: `"$RUN/s" board` prints `(none yet; the user sets them in BOARD.md)` and `(none)`.
- Empty inboxes: `team` shows `inbox 0` for both agents.
- A git repository with one commit and a clean tree: `git log --oneline` shows `seed`, and `git status --short` prints nothing.
- No wrap note: `ls "$RUN/home/wrap"` fails.

## Driving conventions

- Each feature starts from the baseline: run `"$RUN/seed"` before its first scenario. It is also the restore step after a feature that changed data.
- Scenarios in one file run in order. A later one may use what an earlier one left, and says so in its text.
- Every command is literal. `<id>` marks a value read from an earlier output.
- The proof and skip rules are the verify skill's (`references/verifier.md`, steps 3 and 4).

## Features

- [Team setup](./team-setup.md): `init`, `hire`, `team`, `as`, `release`, `health`.
- [Messages](./messages.md): `send`, `check`, `take`, `ack`, `tasks` between two agents.
- [Board and next](./board-next.md): `board`, `direct`, `next`.
- [pickup and the wrap note](./pickup.md): `pickup`, `pickup --save`, the `checkpoint` alias, the SessionStart hook line.
