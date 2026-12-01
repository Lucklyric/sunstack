---
name: verify
description: Have a Sunstack agent check the active task against everything the user asked for, the way the user would before accepting it. It gathers the task's requirements and the standing ones from the team's history, settles open points with the user in a short Q&A, picks or hires a verifier (preferably on the other CLI; without a team, a free session it starts), and sends it a task; the verifier drives the real app and answers per requirement with evidence. On request, with or without a team, it also agrees a feature's expected results with the user before work starts and freezes them in the run map, or writes the verification document (the run map, with conditions and scenarios per feature) on its own. Use for "sunstack verify", "/sunstack:verify", "verify this", "check it does what I asked", "acceptance check", "write the expected results first", "agree the results before we build", "write the verification document", "write the scenarios for this feature", "write the run map", "is the verification document still true", "keep checking deliveries", "does the verifier need an update". A verifier that received such a task follows the Verifier's procedure (`references/verifier.md`). Any session, with or without a team, may also use it to run, launch or drive this project's app from its run map in `sunstack/verify/<app>/run.md`, or to write that document.
---

# Sunstack: verify

Skill only: `/sunstack:verify` in Claude Code, `$sunstack:verify` in Codex. It has no command of its own.

The user checks deliveries by hand: does it run, and is it what they asked for, given
everything they said before. This skill hands that check to an agent. The requester (this
session) collects the requirements, because it heard the conversation. The verifier, a
different agent and preferably on the other CLI, checks the delivery against them by the
Verifier's procedure (`references/verifier.md` in this skill's folder), using the project's run map
(`sunstack/verify/<app>/`). This skill owns that map: it creates it, keeps it true and reads it;
the project holds only the data.

Three uses, in this order when a task has all three, and each works without the one before it:
expected results first (opt-in, the user agrees them), the verification document (conditions and
scenarios), checking a delivery (steps 1 to 6). A check with no document writes it as it goes.

**Project data folder.** Sunstack skills keep a project's data in `sunstack/` at the top of the project (beside the team files, when there is a team), or in the folder that `sunstack.json` there names (`{"data": "<path inside the project>"}`). Paths in this skill that start with `sunstack/verify/` or `sunstack/formal-verify/` mean that folder. It holds only what is committed, never run output. Before a skill creates it for the first time, settle the place with the user in a short Q&A (AskUserQuestion in Claude Code, a numbered question in Codex), showing what will go in it: `sunstack/` (recommended: one folder for skill data and any later team), `.sunstack/` (hidden), `docs/sunstack/`, or create nothing (check only, leave nothing behind); the user may name another folder. For any folder other than `sunstack/`, write `sunstack.json` with its path and commit both. When the folder already exists, use it without asking.

## Rules

- **Just running the app** (no verification asked), with or without a team: follow `sunstack/verify/<app>/run.md`, Launch to Cleanup. If Launch or Doctor fails because the map no longer matches the repo, fix the map from the repo (`references/verifier.md`, step 2) and run it once more. No map yet: say so and offer to write one; do not guess a launch command into it. Evidence goes to `sunstack/_local/verify/run-<UTC time>/` in a team (a `sunstack/PROTOCOL.md` here or above, which also keeps `_local/` out of git), else to this session's scratch folder.
- **Just writing the verification document, or checking it is still true** (no delivery to check), with or without a team: follow `references/document.md`. No verifier, no brief and no verdicts.
- **Expected results first**, with or without a team: follow `references/expected-results.md`.
- **Checking a delivery** (and a scope round) with no Sunstack team here (no `sunstack/PROTOCOL.md` in this folder or above): steps 1 to 6 with the changes in "Without a team" below.
- Act only on this folder's team. Work for another team goes to it as a task, and then you stop;
  acting in it yourself needs the user's explicit yes (`sunstack/PROTOCOL.md`, "Work only in
  your own team").
- Run every `sunstack` command on its own, with nothing chained after it.
- The verifier is never the task's owner. Prefer one on the other CLI: Codex for work done in
  Claude Code, and the other way round.
- Requirements are quoted accurately, with their source and who said it. Never invent one, and
  never turn your own reading into a requirement.
- Authority follows the protocol: pillars, then directives, then the agent's role, then boards
  and context. A later explicit instruction from the user replaces an earlier one of theirs. An
  agent's note (a Decision, a board line, a relayed message) never overrides a pillar,
  directive or user instruction; a real conflict goes to the user. Agreed expected results are
  the exception: a later instruction that contradicts one is a change to it (`references/expected-results.md`,
  Change), recorded with the user's yes before anything is checked against it.
- Leave secrets and unrelated work out of the brief.
- Ask with AskUserQuestion if you have it, otherwise as numbered options in the conversation;
  then end your turn and wait. No answer, a cancel, or the user moving on is not approval.

## Expected results first (opt-in)

Not the default. Use it only when the user asks for it, or a task's `Done when` names expected
results that do not exist yet; the user decides. It agrees a feature's results with the user
before work starts and freezes them in the feature's run-map file. Follow
`references/expected-results.md` in this skill's folder for the section's shape, the hash,
writing and agreeing it, changes, and checking later deliveries against it.

## The verification document

The run map (`run.md`, `features/README.md`, one file per feature) is the project's
verification document. Its shapes (baseline conditions, preconditions, scenarios), writing it
on its own and checking it is still true are in `references/document.md` in this skill's
folder.

## Without a team

Steps 1 to 6 hold, with these changes:

- **Step 1:** the task is the work the user and this session are doing in this conversation,
  or a task taken from this session's host inbox. Its owner is the session that did the work.
- **Step 2:** the standing layer is the project's own docs (`AGENTS.md`, `CLAUDE.md`, and a spec
  or plan the conversation names); there is no board, pillar, context or message log. Say so
  under Sources.
- **Step 4:** no `sunstack team`, hire or freshness check. The verifier is a free session on the
  other CLI, started as the drive skill's step 1 does (`--name verifier`), or the one this
  conversation already started. Only when the other CLI is not installed, use this CLI and say
  so. The verifier writes its run map and evidence, so start it without `--read-only`. The
  brief says `Verifier freshness: none (no team)`.
- **Step 5:** the evidence folder in Scope is a new temp folder outside the project
  (`mktemp -d`), named in the brief, since nothing keeps `_local/` out of git without a team.
  Drop "your own Sunstack state". Add to Report: "Give the report as your final reply, and
  write it to `report.md` in the evidence folder". Hand it over as the drive skill's step 2
  does: `sunstack drive <the verifier's name> --file "<brief>" --no-wait`, then
  `sunstack drive <the verifier's name> --wait --timeout 3600` (again on `timeout`); the reply
  it prints is the report. If `report.md` is missing (a verifier that could not write files),
  save that reply there yourself.
- **Step 6:** a failed requirement goes to the user, and the fix is the owner's in this
  conversation; there is no fix task to send. Nothing is recorded on a board: say the outcome
  in the conversation. Close the verifier only when the user agrees (drive skill, step 4).

## 1. The active task

Verify one task, the one being worked on now, never the team's backlog:

- **This session holds an agent** (`sunstack whoami` when unsure): the task it has taken
  (`sunstack check <id> --token <token>` lists it under taken) and this session's Now entries
  for it.
- **This session works as no agent**: a task taken from its host inbox
  (`sunstack check --session`), or else the work the user and this session are doing in this
  conversation.
- **The user names another session's task**: ask that session for its task ID, brief and the
  user's requirements with a `question` message (send skill), or ask the user. Never ask for
  its token. When this session never heard that task's conversation, it is the wrong requester:
  send the verification as a task to the session that set the task, or else to the team's lead
  (`pm` role), with whatever the user settled here, and stop.

Note the task's message ID (a conversation-only task has none), its owner, and the delivery's
identity: the commit, plus, when the tree is dirty, the uncommitted files and a fingerprint of
them. `git diff HEAD` misses untracked files, so hash both, the same way each time:
`{ git diff HEAD -- <files>; git ls-files --others --exclude-standard -- <files>; git ls-files -z --others --exclude-standard -- <files> | xargs -0 git hash-object --; } | shasum`
(the untracked names, then one hash per untracked file, so adding, removing or editing one changes it). When several tasks could be meant, or none, ask once; do not
fall back to old Done entries.

## 2. Gather the requirements

Two layers, each requirement a quoted line with its source and speaker:

- **The task's own**: its brief (Goal, Done when, Scope, Not) and earlier rounds (`--follows`),
  and every user requirement or correction about it in this conversation, verbatim, with just
  enough around it to read it right. Not the whole conversation.
- **The standing ones** that the task touches: objectives, key results and directives it serves
  (`sunstack/BOARD.md`; `sunstack board` to orient), `sunstack/PILLARS.md`, the owner's
  `sunstack/<owner>/pillars.md` and the Decisions in `sunstack/<owner>/context.md` (and its
  archive when the topic is older), and the user's corrections and answers on this topic in
  messages: grep `sunstack/_local/log/messages/` and the owner's pending or taken inbox.

List any source you could not reach (another session's conversation, another host, compacted
history). The list is a bounded reconstruction, not proof that nothing was missed; the user
confirms it next.

When the feature has agreed expected results, check its hash (`references/expected-results.md`,
Checking later), then take each result as a requirement, quoted with the source
`<feature file> R<n> (agreed <date>)`; step 3 then asks only about what the file does not
answer, and anything new goes into the file as a change.

Mark the requirements shaped like properties ("always", "never", "every", "at the same time"):
the verifier can check them with the formal-verify skill instead of a few sample runs.

## 3. Confirm with the user

Show the list, then settle what would turn a verdict into a guess, in a short Q&A: at most
three questions per round, each with 2 to 4 concrete suggestions, and only what the sources
do not answer:

- a requirement that is vague or untestable as written: what would show it is met?
- a conflict the authority rule does not settle: which holds?
- must-have or nice-to-have, when the task cannot meet everything in its Timebox
- something the user expects but never said (a platform, a dataset, a style): add it?

Add the answers as requirements, sourced "user, <date>". Stop as soon as every requirement is
checkable.

## 4. Pick the verifier

```sh
sunstack team
```

Leave out the task's owner and agents of its role (the same title). Rank the rest: role fit first (`verifier`, then `reviewer` or
`qa`), then the other CLI from the work's, then idle (`sunstack org --by agent`). When none
fits, check whether an agent's role could take it with a small `AGENT.md` change (offer that
first, as the hire skill does it); otherwise offer to hire one with the hire skill
(`sunstack hire verifier <name>`); the hire skill shows the template it will use. When the verifier needs a new session, plan it on the other CLI
(`--tool codex` or `--tool claude`) if that CLI is installed; if not, say so. A new session
counts against the team's `max_sessions` (`sunstack team --sessions`); when the team is full, put the
choice (finish an idle session, or `--over-cap`) into the step 5 question.

### Is the verifier up to date?

Check the chosen verifier before sending, and put the result in the brief. When the user only
asks whether a verifier needs an update, run this alone and report it; send nothing. It finds
candidates to look at, not proof: git history does not record what the verifier read.

Run every `git` here from the team root (`git -C "<team root>" ...`), with paths relative to it.

- **Directives**: `sunstack board` lists the verifier after `not aligned yet:` on each directive
  it has not aligned with. This one is exact.
- **Rules and objectives that may be new to it**: with `C` the last commit of its context
  (`git log -1 --format=%h -- sunstack/<verifier>/context.md`), list
  `git log --oneline C..HEAD -- sunstack/BOARD.md sunstack/PILLARS.md sunstack/<verifier>/pillars.md sunstack/<verifier>/AGENT.md`,
  plus uncommitted changes to those files (`git status --short -- <files>`).
- **Code that may have outrun the run map**: for each feature file the task touches in
  `sunstack/verify/<app>/features/`, with `F` its last commit, `git log --oneline F..HEAD -- <the task's files>`
  and uncommitted changes to them. Changed code means "check this feature's instructions", not
  that they are wrong.

No repository, no commit for `C` or `F`, no run map or no file for a feature: say
`unknown` for that line. Each finding is one line under `Verifier freshness:` in the brief's
Context; `fresh` only when every check ran and found nothing.

## 5. Send the task

Write the brief to a file in this session's scratch or temporary folder:

```text
Goal: Check <the product task: its message ID, or a one-line description> against the user's requirements below, the way the user would before accepting it.
Scope: Verify <the task's files and behavior; the features, and the scenarios when fewer than all> at <commit> plus <uncommitted files and diff fingerprint, if any>. You may write the project's run map (`sunstack/verify/<app>/`), your evidence folder (`sunstack/_local/verify/<this task's message ID>/`), and your own Sunstack state. Product code, other agents' state and the user's live data stay read-only.
Done when:
  - every requirement below has a verdict: met, partly, not met, changed, pending or unverifiable
  - each verdict says how it was checked (live, tests or read) and where its evidence is
  - <when the task changes something a user runs:> the run map ran from launch to cleanup on an instance you own, and its evidence survived
  - <when the task changes something a user runs:> each verdict names the scenarios (S<n>) that prove it, and every entry point of the features in scope was driven or is reported as skipped with the reason
Verify: Follow the Verifier's procedure of the sunstack verify skill: `references/verifier.md` in the skill's folder. Do not run the skill's numbered steps.
Report: One line per requirement (quote, source, verdict, how checked, scenarios, evidence), then findings, then run-map changes, then the identity you tested, then verified: <counts> by <your id>.
Context:
  The task's requirements (newest first):
    - "<quote>" (<source>, <speaker>)
  Standing requirements that apply:
    - "<quote>" (<source>, <speaker>)
  Sources: <paths read; sources that could not be reached>
  Verifier freshness: <fresh, or one line per finding>
  Expected results: <feature file> R<a>-R<b>, results <hash> (only when the feature has them)
Not: Fixing what you find. Real sends from the app (mail, posts, payments), deployments, spending or destructive actions. Sunstack messages to the requester are fine.
```

Show the requirements, the recipient (and a hire or spawn, if any) and the brief together, and
ask once (send / edit / cancel). Print the brief's full text in the conversation before the
question: a question dialog shows only its own text. That approval covers the send in the send or spawn skill.
Send with `sunstack send "<verifier>" --type task --file "<brief>"` (add `--from` and `--token`
when this session holds an agent), or start the verifier with the spawn skill and
`--brief "<brief>"`.

## 6. Use the verdicts

The verifier replies `done`. Read every line, not the counts.

- **Accepted** only when every requirement is `met`, or `changed` with the user's agreement
  cited, nothing is `pending`, and the delivery's identity still matches what was tested. If
  files changed since (a new commit or a different diff fingerprint), the affected verdicts are
  stale: verify those again. Compute the fingerprint with the same command as in step 1.
- **Accepted**: the owner records it at its next save, `(verified: <counts> by <verifier> @ <commit>)`
  on the Done entry (with expected results: `(verified: <counts> by <verifier>, <feature file> R<a>-R<b> @ <commit>)`), and may then send its own `done` reply for the task.
- **Not met, partly or unasked changes**: show them to the user. The fix goes to the owner as a
  task, with `--follows <the product task's message ID>` when it has one, otherwise carrying the
  original scope and context; it quotes the failed requirements and the verifier's lines. Verify again after it. After two failed rounds, stop and ask the user.
- **Skipped, not in scope, or scenarios removed or reworded**: show these lines to the user
  as they are. None of them counts as checked.
- **Pending or unverifiable**: tell the user which answer or prerequisite is missing, with the
  ask's owner (`<agent>#Q<n>`).

## Keep checking

When the user wants every task checked, not one, offer a standing objective through the board
skill, for example: "Every task is checked against the user's requirements before it is
reported done". The owner of each task then runs this skill before its `done` reply. A
verification task itself is not verified again.

## Verifier's procedure

For the agent that received a verification task: follow `references/verifier.md` in this
skill's folder, with `references/document.md` and `references/expected-results.md` for the
shapes it names. Do not run the numbered steps above.
