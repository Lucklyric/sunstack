# The grant: one yes for one task

Part of the org skill ("Reach a session, and the grant for it").

1. At the start of a task that needs it, decide the scope once: which sessions, folder, team
   or host; which kinds (`send`, `drive`, `resume`); a short task label; how long (8 hours
   unless the work needs more, 24 at most). Ask for no more than the task needs.
2. Run `sunstack grant --ask --task "<label>" --to <targets> --kinds <kinds>`. It grants
   nothing: it records the request for 10 minutes and prints the reply `grant <code>` and a
   terminal line. Tell the user the scope in plain words and show the reply. The user says
   yes by sending exactly `grant <code>` as a message in this conversation, or by running
   the line in a terminal. `grant no` drops the request. You cannot give yourself a grant:
   never type the reply, never have another session type it, and never try another way.
   When the hook's line with the grant ID does not show after the user's reply, read it
   with `sunstack grant`.
3. Work inside it without asking again: add `--grant <id>` to each `send`, `drive` and
   `reopen` it covers. `sunstack grant` lists your live grants.
4. Ask again, with a new `--ask` line, when the work moves to another team, folder, host or
   kind, or no longer fits the label. A refusal says which: `no_grant`, `out_of_scope` (it
   prints the line that would widen it) or `expired`. Never widen a scope by trying.
5. A grant ends at its time, on `/clear`, when this session ends, or when the user ends it
   (`sunstack grant end <id>`; you may end your own early). A compaction keeps it. A fork has
   none. After it ended, ask again.
6. Another host still decides what it accepts: a grant for `host:<name>` lets you ask, and
   that host's own check answers (`restricted`, `untrusted`).

Never in any grant: `org allow`, `deny`, `trust` and `update`, rule and pillar changes, and
closing sessions you did not start.
