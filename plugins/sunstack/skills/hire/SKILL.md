---
name: hire
description: Add an agent to this project's Sunstack team from a short description, after checking whether an existing agent, another session of it, or a small role change covers the work, by hiring from a template, copying a teammate's role, or drafting a new role for the user to approve. Use for "sunstack hire", "/sunstack:hire", "recruit an agent", "hire a Sunstack agent that ...", "add another researcher". Needs a Sunstack team here; the health skill sets one up.
---

# Sunstack: hire

Command: `sunstack hire` (also `library`). Skill: `/sunstack:hire` in Claude Code, `$sunstack:hire` in Codex.

Turn the user's description into a new agent. A new agent's `role.md` (`AGENT.md` in agents hired before v0.19.17) is its prompt, so the
user approves it before it exists.

Every agent's ID is `<title>.<name>`: the title is the role (`researcher`), the name is this
one agent (`macro`). A role can have many agents, each with its own prompt copy, pillars and
context.

An agent is one person, not one session or one model: it runs several sessions at once, on any
CLI, launcher and model, picked per session (spawn skill). More of the same work is another
session of the existing agent (a `builder` for all development work); hire another agent only
when the work is really different or the user wants it kept apart.

## Rules

- Run every `sunstack` command on its own, with nothing chained after it, so the user's
  permission rule for `sunstack` matches.
- Act only on this folder's team. Work for another team goes to it as a task, and then you stop;
  acting in it yourself needs the user's explicit yes (`sunstack/PROTOCOL.md`, "Work only in
  your own team").
- If the shell says `sunstack` is not found, tell the user to install it
  (`curl -fsSL https://raw.githubusercontent.com/Lucklyric/sunstack/main/install.sh | sh`,
  then `sunstack install`) and stop. If there is no Sunstack team here (no `sunstack/PROTOCOL.md` in this folder or above), say so in one line and stop; the health skill sets one up.
- Ask with AskUserQuestion if you have it, otherwise as numbered options in the conversation;
  then end your turn and wait. No answer, a cancel, or the user moving on is not approval.

## 1. Look at what exists

```sh
sunstack library
```

```sh
sunstack team
```

```sh
sunstack hr
```

### Does the team need a new agent?

Run this whenever a hire comes up: the user asked for one, or you or another skill think one
is needed. It is not a routine team review (that is the hr skill). An agent can run several
sessions at once, each on its own task, kept apart on its board by
`(by: <session>@<host>)`. So hire last. Read the candidate's own `role.md` and pillars, not
only its line in `sunstack team`, before you judge:

- **An agent's role already covers the work**: no hire. On the user's yes, give it the task
  (send skill) or start another session of it (spawn skill), and stop here.
- **An agent's role almost covers it**: propose the one or two `role.md` lines that would
  extend it, instead of a new agent. Run `sunstack snapshot "<id>" role.md`, write the whole
  file with its frontmatter unchanged as a new file directly in the `candidate_dir` it prints,
  show its ID and the exact before and after, and on the user's yes
  run `sunstack amend "<id>" role.md "<candidate>" "<checksum>" --summary "<one line>"` with
  that unchanged candidate. On a mismatch, snapshot again and show the change again. Do not
  work as that agent for this. Then send its live sessions an `fyi` with `--nudge` to reread it (send
  skill; this approval covers it), and stop here.
- **Hire** only when no role fits, or the work needs separate lasting context or pillars (for
  example, checking that agent's own work). Say why in the proposal.

Show this judgment to the user before step 2; go on only if they still want a new agent.
Agents that may no longer be needed are the hr skill's question, not this one.

## 2. Fill the gaps with a short Q&A

You need four things: **the role** (what the agent is for), **a name** for this agent, **how
it works** (what it must and must not do), and **what it should remember** in this project.
Take what the user already said; ask only for what is missing or too vague to write down.

- Ask at most three questions per round, each with 2 to 4 concrete suggestions drawn from the
  project and the team (the user can always type their own). Suggest names that say what sets
  this agent apart (`macro`, `equities`, `swing`), not people's names unless the user wants.
  Never suggest a CLI, launcher, account or model name. Check `sunstack launch list --json`
  for tool names, launcher names and configured models. If the user picks one, say so once and offer a name for its
  work instead. `sunstack hire` notes a CLI name, and refuses a name that repeats one of this
  host's launchers or models (`launcher_name`).
- If the description is one vague line ("a researcher"), start with the role and its focus.
- Do not ask about things with a sensible default; put the default in the draft instead.
- Stop asking as soon as you can write a specific draft.

## 3. Pick the source

- **A role with that title is already on the team** (`sunstack team` lists it): another
  session of that agent comes first (step 1). Propose another agent of the same role only when
  the user wants it kept apart. `sunstack hire <title> <name>` copies the role from a
  template if one exists, otherwise from that colleague (`--from <id>` picks which one). Show
  the `role.md` it will copy and the new ID, and ask (approve / draft a different role /
  cancel).
- **A template fits** (`sunstack library`): propose it, show it
  (`sunstack library show "<title>"`) with the new ID, and ask the same way.
- **Otherwise** draft a new role (step 4).

Only after an explicit approve, go to step 5.

## 4. Draft a new role

Pick a `title` (`[a-z][a-z0-9-]`, 2 to 32 characters, not `review`, not starting with `_`).
Write the draft to a new file for this hire only, for example
`sunstack/_local/tmp/_hire/<title>-<time>.md`, in English and in this shape:

```md
---
title: <title>
---
## Role

<one line: what this agent is for>

## How I work

- <how it works, what it must and must not do>

## Context policy

Remember:
- <what it should remember in this project>

Do not record:
- <what it should not record>
```

Keep it short and specific to what the user described. The frontmatter holds `title`, and a `tool:` or
`launcher:` line only when step 6 decided one; `sunstack hire` adds `name`, `hired` and `from`.

Show the whole draft and the ID `<title>.<name>`. Options: approve / edit / cancel. Then end
your turn and wait. On edit, write a new draft file and show it again. A description from the
user is not approval of your draft, and the command's own permission prompt is not enough on
its own: Codex may route it to an automatic reviewer.

## 5. Create it

```sh
sunstack hire "<title>" "<name>" --file "<the draft file you showed>"
```

Leave out `--file` when hiring from a template or a colleague (add `--from "<id>"` if the user
chose a specific colleague). Use exactly the file the user approved, unchanged; a draft under
`sunstack/_local/tmp/` is deleted once it is hired. Claude Code and Codex may also ask for
approval of the command itself; that prompt is expected.

- **0**: created. Tell the user the new ID and how to use it (`/sunstack:as <id>` in Claude
  Code, `$sunstack:as <id>` in Codex).
- **2 `missing_arguments: name`**: ask for a name.
- **1 `exists`**: the ID is taken; propose another name.
- **1 / 2 other**: show the error.

## 6. Optional follow-ups

- For a reviewer, check the builders' tools with `sunstack team --sessions`. Prefer a different
  available tool from `versions[].tool` in `sunstack launch list --json`, checking warnings
  and team restrictions. On yes, the `tool: <tool>` line goes into the new
  `role.md` frontmatter before step 5 creates it, or through the save skill's approval step afterwards. `spawn` then starts that agent on its own tool.
  The same way, `launcher: <name>` names how its sessions start by default (a launcher of the
  spawn skill), when the user wants this agent on a particular account or launcher. Only when
  the user wants to limit it, `launchers: [<name>, ...]` lists the only launchers its sessions
  may use. Read plain CLI names from `versions[].tool` and configured names from `launchers[].name`.
  Without this restriction, every launcher is allowed.

- Suggest one to three first key results for the new agent, each tagged with a team objective
  from `sunstack board`. They are written by the agent's first session (`/sunstack:as <id>` in Claude Code, `$sunstack:as <id>` in Codex,
  then save), not by you.
- If the user also wants rules only for this agent, propose them as pillars and follow the save
  skill's approval step (`sunstack amend "<id>" pillars.md ...`).
- For a new role, ask whether to keep it as a personal template for other projects. On yes:

  ```sh
  sunstack library save "<id>"
  ```
