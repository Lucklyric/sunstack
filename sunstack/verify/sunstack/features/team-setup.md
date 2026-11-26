# Team setup

A user creates a Sunstack team in a folder, adds agents to it, and a session takes on one agent and gives it back.

## Sub-features

- `setup-init` creates the team files in the current folder.
- `setup-hire` adds an agent from a template.
- `setup-team` lists the agents and who holds them.
- `setup-as` claims an agent for a session and prints its token.
- `setup-release` gives the claim back.
- `setup-health` checks the project and the install.

## How to get to it

- `sunstack init` in the project folder.
- `sunstack hire <title> <name>`.
- `sunstack team`.
- `sunstack as <id>` and `sunstack release <id> --token <token>`.
- `sunstack health`.
- Skills `/sunstack:health`, `/sunstack:hire`, `/sunstack:as`, `/sunstack:release` in Claude Code or Codex: no scenario yet, they need a live CLI session.
- `sunstack rename`, `fire`, `library`, `migrate`: no scenario yet.

## Driving it

Preconditions:

- an empty folder outside any team: `mkdir "$RUN/fresh" && cd "$RUN/fresh"`, and `"$RUN/s" team` there exits 1 with `no_root` (S1 only)
- the baseline team for S2 to S5 (`"$RUN/seed"`, then `cd "$RUN/proj"`)

- **S1 Create a team.** (user) In `$RUN/fresh`, run `"$RUN/s" init`. Result: lines `created sunstack/PROTOCOL.md`, `created sunstack/PILLARS.md`, `created sunstack/BOARD.md`, `created sunstack/TEAM`, `created AGENTS.md with the sunstack block` and `added sunstack/_local/ to .gitignore`, exit 0. Second view: `ls sunstack` shows those files, and `cat .gitignore` shows `sunstack/_local/`.
- **S2 Hire an agent.** (user) In `$RUN/fresh`, run `"$RUN/s" hire builder carol`. Result: `sunstack: hired builder.carol (sunstack/builder.carol/)`. Second view: `"$RUN/s" team` lists `builder.carol` as `free`, and `ls sunstack/builder.carol` shows `AGENT.md`, `board.md` and `context.md`.
- **S3 Take on an agent.** (session) In `$RUN/proj`, run `"$RUN/s" as builder.alice --tool claude`. Result: the first line is `sunstack: claimed builder.alice`, and the output ends with a `===== session state =====` block that has `id: builder.alice` and a `token:` line. Second view: `"$RUN/s" team` shows `builder.alice` with `1 session(s)`.
- **S4 Give it back.** (session) After S3, run `"$RUN/s" release builder.alice --token <token>`. Result: `sunstack: released builder.alice`. Second view: `"$RUN/s" team` shows `builder.alice` as `free`.
- **S5 Check health.** (user) In `$RUN/proj`, run `"$RUN/s" health`. Result: three lines that start `ok   project`, the first naming `$RUN/proj`, and exit 0.

## Gotchas

- `health` also prints `install` lines. They read the host's real Claude Code and Codex settings (read-only), so they differ per machine and may be `warn`. Judge only the `project` lines.
- `hire`, `fire`, `rename` and `amend` are ask-first for an agent session. From `"$RUN/s"` (no session) they run directly.
- `as` prints the whole protocol and the agent's files before the session state. Read the token from the end of the output, not the start.
