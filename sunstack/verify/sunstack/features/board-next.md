# Board and next

The user sets objectives and gives directives. Agents keep key results on their boards. `board` shows how they line up, and `next` says what needs doing.

## Sub-features

- `board-show` lists objectives with the key results that serve them.
- `board-direct` adds a dated directive from the user.
- `board-align` shows which agents have not aligned with a directive.
- `next-team` ranks what needs doing for the whole team.

## How to get to it

- `sunstack board` and `sunstack board <id>`.
- `sunstack direct "<text>"`.
- `sunstack next`, `sunstack next --team`, `sunstack next --team --all`.
- `sunstack answer`, `amend`, `halt`, `tidy`: no scenario yet.
- Skills `/sunstack:board`, `/sunstack:direct`, `/sunstack:next`: no scenario yet, they need a live CLI session.

## Driving it

Preconditions:

- the baseline team (`"$RUN/seed"`, then `cd "$RUN/proj"`)
- one objective and two key results, arranged as seed data (objectives are otherwise set through an approval the run cannot give):

  ```sh
  D=$(date +%F)
  perl -pi -e "s/^## Objectives\$/## Objectives\n- $D O1 A greeting ships (due: 2099-01-01)/" sunstack/BOARD.md
  perl -pi -e "s/^## Now\$/## Now\n- $D KR1 [O1] hello.txt says hello/; s/^## Done\$/## Done\n- $D KR2 [O1] Scaffold the repo (verified: ls @ abc1234)/" sunstack/builder.alice/board.md
  ```

  Confirmed by `grep -c 'O1' sunstack/BOARD.md sunstack/builder.alice/board.md` printing `1` and `2`.

- **S1 Show the board.** (user) Run `"$RUN/s" board`. Result: under `Objectives`, the line `O1 <date> A greeting ships (due 2099-01-01)`, and under it `builder.alice#KR1  now  <date> hello.txt says hello`. `Directives` shows `(none)`.
- **S2 Give a directive.** (user) Run `"$RUN/s" direct "Keep every file ASCII"`. Result: `sunstack: added D1 to BOARD.md; agents align with it at their next as or save`. Second view: `"$RUN/s" board` shows `D1 <date> Keep every file ASCII (to all) not aligned yet: builder.alice, reviewer.bob`, and `grep D1 sunstack/BOARD.md` shows the line.
- **S3 Ask what is next.** (user) After S2, run `"$RUN/s" next --team`. Result: one `[drift]` line that counts the drifted items and points at `sunstack next --team --all`. Then `"$RUN/s" next --team --all` lists `builder.alice has not aligned with D1` and `reviewer.bob has not aligned with D1`.

## Gotchas

- Before S2, with a clean tree and no directive, `next --team` prints `Nothing needs doing`. The seed edits above leave uncommitted files under `sunstack/`, which `next --all` also counts as drift, so the count in S3 can be higher than 2. Assert the two named lines, not the count.
- `board <id>` prints the agent's board file as it is, comments included.
- `direct`, `answer`, `amend` and `halt` are ask-first for an agent session.
