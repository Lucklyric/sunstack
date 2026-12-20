# Work on another host: Sunstack first, SSH for host admin and for starting work there

Part of the org skill (section 4). The route rule in the skill ("The route to another host,
and when SSH is allowed") decides when SSH is allowed for an action Sunstack covers. It is
written there once: read it before any SSH for such an action.

Before acting on another host, read its state from sunstack: `sunstack org --by host` for its
teams and sessions, `sunstack hub hosts` on the hub for its version and machine name, and
`sunstack ssh` for which SSH aliases share a connection that is open now and can be reused
(`ssh <alias>` then logs in without a new sign-in). Then pick the channel from the task:

- **Sunstack** for everything it covers: seeing the host's teams and sessions, and messaging an
  agent or session there, and listing and reading its sessions. The user also runs peek on
  that host, and spawn and update once its user trusted this host (`sunstack org trust`
  there). These need no SSH, stay within what the other host set, and leave a record.
- **SSH** only for host administration sunstack does not do, such as installing or updating
  other tools, configuration, checking out a repo, copying files, services or debugging. Use it
  when the user asks for that work or approves it, through the user's own SSH host alias.
- **Starting work there, also while the user is away.** Only when the route rule allows it:
  the hub route answered `no_answer` or `old_version`, the user set the host up for SSH, and
  you hold a live grant for `host:<name>` with the kind the action needs. That host cannot
  check the grant: over SSH its `sunstack` sees no calling session and takes the caller for
  the user, so the rule is yours to keep. Check your grant with `sunstack grant` and say
  which one you act under. Then you may SSH there through the user's alias and run that
  host's own `sunstack` from the team's folder there: `sunstack spawn` (an agent session with
  `--brief`, or `--free` with `--note`), `sunstack send` a task to an agent there, or
  `sunstack send <id> --resume`. Do it only when the user's request or your board calls for
  that work on that host.
  - Use `ssh -o BatchMode=yes <alias> ...`, so it fails instead of waiting for a password.
  - Record it here first: when you work as an agent, a Now entry in your `board.md` that names
    the host, the session or message, and the goal. Otherwise tell the user in your reply. Report
    the session's label and how to attach to it.
  - The brief or note says the work came from an agent on another host and asks the session to check
    with the user before anything consequential. The session runs as the user there, under that
    host's permission rules.
  - A session started this way does not start more sessions on other hosts.
  - If that host's tmux server was not running, the new session may read as signed out (the
    keychain note below). Check it with `sunstack team --sessions` there and tell the user.
- **Never route around Sunstack otherwise.** The route rule in the skill holds here: after a
  refusal the rule lists (`restricted`, `untrusted`, `user_only`, `not_member`, `no_grant`,
  `out_of_scope`, `expired`), or on a read-only host,
  tell the user the fix it names and let them run it or allow it. `sunstack ssh check`,
  `start` and `stop`, `org allow`, `deny` and `trust`, and `org update` stay the user's to
  run, here and over SSH.
- **A managed host** (`(managed, …)` in `sunstack org --by host`) is pulled by the hub over
  SSH and never connects out. Sunstack work there (messages, and the user's peek, spawn and
  update under its grants) goes through the hub, never over the user's own SSH, even where the
  start-work rule above would allow it. Host administration over SSH stays as above, when the
  user asks for it or approves it. On a managed host itself, `send` to another host takes only
  replies (`--reply-to` a message from that host); anything else is refused with `managed_host`.
- Over SSH, run that host's own `sunstack` for its view instead of reading its files directly.
  Never print secrets. Copy secret files only with the user's approval, and never show their
  contents.
- An SSH login cannot read the macOS login keychain, so sign-in checks (Claude, Codex, MCP
  servers) can read as signed out over SSH. Confirm them from a tmux session on that host, or
  peek a session's screen.
- **That host is not in the org yet:** the user creates the org on one host with `sunstack hub
  init`, makes a join code there with `sunstack hub invite`, and runs `sunstack org join <hub>
  --code <code>` on the new host. All three are the user's to run.
- **No SSH to that host yet, or a check fails:** run `sunstack ssh setup <host>` and show the
  user the steps it prints. Setting up SSH, checking it (`sunstack ssh check`) and opening or
  closing a shared connection (`sunstack ssh start` and `stop`) are the user's to run.
