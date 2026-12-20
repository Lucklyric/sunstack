# A Codex pane whose thread is not proven

Part of the org skill.

Several Codex windows in one folder share one writer, so no process evidence ties a window to
its thread. Sunstack compares what each pane shows with what each candidate thread records, on
every scan, and pairs them only when a pane shows prompts of one thread and no other pane shows
that thread's prompts. A prompt counts from 20 characters. What it cannot decide stays
unlisted with reason `ambiguous_thread`, and the session keeps state `unknown`. The core gives
facts only. Deciding is your job:

1. Read the facts: `sunstack tmux tree --json`, under `unlisted`. Each entry has the `pane`,
   its place (`where`), the `folder`, `visible_prompts`, `compare` (`no_visible_prompt`,
   `no_match`, `several_match`, `shared_match`, `no_pane`) and `candidates`, each with its
   thread `id`, `record`, `last_active` and `matched` (how many visible prompts it records).
2. Read the pane: `sunstack peek <pane> --lines 80`. Never type into it.
3. Read each candidate's end: `sunstack session <thread id> --chat --turns 5`.
4. Decide only on clear evidence: the pane's last replies or shorter prompts are in exactly one
   candidate and in no other. Then state it: `sunstack pair <pane> <thread id>`. It is refused
   with `held`, `other_folder`, `proven`, `no_cli` or `not_found` when it cannot hold.
5. Otherwise state nothing and tell the user which panes are open and why (an empty or new
   pane, a cleared screen, the same text in two panes). The user can send a prompt with
   `sunstack drive <pane>`, which proves the thread, or say which thread it is.

A stated pairing shows as `pane_proof: stated` (the text view says "pane stated, not
verified"). Sunstack drops it when that CLI exits or a screen contradicts it.
`sunstack pair <pane> --clear` removes it. Never present a stated pairing as verified.
