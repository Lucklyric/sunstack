# Launchers, models and an agent's launchers

Part of the spawn skill ("Discover launchers on this host").

A launcher is a named way this host starts Claude Code or Codex: a command (for example an
account switcher such as `cswap run 2 --`), environment variables and options (model,
permission mode). Definitions live only on this host (`~/.sunstack/launch.json`); projects and
agents carry only a launcher's name.

- Spawn picks one by name: `--launcher <name>` (the user named it now), else the agent's
  `launcher:` in its `role.md`, else the project's `sunstack.json` (`"launcher"`), else this
  host's default, else the plain CLI. An undefined explicit choice is refused. An undefined
  inherited default is skipped with a note.
  Spawn prints the launcher it used and why: tell the user in one line.
- When the user names an account or a way to start, match it against the
  current definitions. If none fits, show the proposed command and ask before
  changing configuration. Never put secrets in a definition.
- After that spawn, ask once whether to keep it: only this time (nothing to write), this agent
  (`launcher: <name>` in its `role.md`, through the save skill's approval step), this project
  (`sunstack launch use <name> --project`, then commit `sunstack.json`), or every session on
  this host (`sunstack launch default <tool> <name>`).

### A model for the session

The user may name a model ("with opus", "use kimi", "codex on high"). The launcher stays the
account or wrapper; the model is either set by the launcher itself or passed to the CLI:

- `sunstack launch` shows each launcher's models: `runs <model> itself` (its command picks the
  model, so a session on it gets no `--model`), `models a, b (passed as --model)`, or
  `any model (--model)`. Match the user's words to it yourself: "kimi" fits a launcher that runs
  `kimi-k3.1-pro`, "opus" one that lists `opus` or takes any model on the account the user means.
- Spawn with `--launcher <name>` and, unless that launcher runs its own model, `--model <name>`;
  `--effort <level>` goes to the CLI either way. Agent sessions take them as free sessions do.
- A launcher that runs another model refuses (`model_fixed`): pick a launcher that runs the asked
  one. A model outside a launcher's list is passed with a note: say it in one line.
- No launcher fits, or the model information is missing: ask the user which launcher, then offer
  to record it (`sunstack launch set <name> ... --model <m>` or `--models "a,b"`).

### An agent's launchers

An agent is one person who can work on any CLI, launcher and model. Its `role.md` may limit
them with `launchers: [<name>, ...]` (tool names mean the plain CLIs); without the
line, any launcher. Spawn skips launchers outside the list, and refuses an asked one
(`not_allowed`). Then ask the user: start it on one of the listed launchers, or add the new one
to the agent's `launchers:` (through the save skill's approval step) and spawn again. Never
hire another agent of the same role just to use another launcher or model.
