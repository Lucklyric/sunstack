# The verification document

Part of the verify skill (`SKILL.md` in the folder above). Read it to write the run map, extend it while checking a delivery, or check it is still true.

The run map is the project's verification document: `run.md` for the app, `features/README.md`
for what every feature shares, and one file per feature. A verifier writes and extends it while
it checks a delivery (`verifier.md` in this folder, step 2). Any session may also write it on its own,
when the user asks for the document for an app or a feature and there is no delivery to check.

**`features/README.md`** holds, before the index of features:

- **Baseline conditions:** what is true before any feature is driven: the instance and its own
  data dir, seed records by name, accounts and roles, flags, services. Each line is a state one
  read-only look can confirm.
- **Driving conventions:** each feature starts from the baseline state unless its preconditions
  say otherwise, and restores the seeded data after it changes any.

**A feature's "Driving it"** opens with its preconditions and then lists its scenarios:

```markdown
## Driving it

Preconditions:
- a member and a viewer exist in the seed team (Members screen as admin)
- no pending invitation for new@example.com (`GET /api/invitations`)

- **S1 Invite by email.** (member) Open Members, press "Invite", enter new@example.com, press "Send invite". Result: an "Invited" row for that email. Second view: `GET /api/invitations` lists one pending invitation. Proves R1, R3.
- **S2 Viewer cannot invite.** (viewer) Open Members. Result: no "Invite" button. Proves R2.
```

- **Preconditions** list only what the feature needs beyond the baseline. Each names the
  read-only look that confirms it. A condition may be arranged (seed data, a fixture, a role);
  the result under test is never injected. One that only some scenarios need names them
  (`for S5 only`).
- **A scenario** is one journey: the role, the user's action, the exact command or control, and
  the state a user can then observe. One that changes stored data adds `Second view:`, a
  read-only look at the stored value from somewhere else. `Proves R<n>` only when the feature
  has expected results. Keep the labels `Preconditions:`, `Result:` and `Second view:` and the
  role in parentheses as the example writes them, so every feature file reads the same way.
- **`S<n>` is stable** and never reused. A scenario may be made more exact. It is never loosened
  to pass, and one that is removed or reworded is listed in the reply under run-map changes.
- **Coverage:** every entry point in "How to get to it" has a scenario, or a line saying why it
  has none.
- Scenarios never go into `## Expected results`, and this use never writes that section.

**Writing it on its own:**

1. Read the repo and the existing map. Ask the user only what the code does not show.
2. Write or update `run.md` (its five sections are in `verifier.md` in this folder, step 2), the
   `features/README.md` parts above, and the feature files asked for. Add to existing files,
   never recreate them. No map folder yet: the project data folder Q&A first.
3. Prove it: one run from Launch to Cleanup on an instance you own, confirming the baseline
   conditions and driving at least one scenario of each feature file you wrote. Evidence goes
   to `sunstack/_local/verify/run-<UTC time>/` in a team, else to this session's scratch folder.
   Fix what the run shows is wrong. A document that never ran is a draft: say so.
4. Report what was written, what ran and what did not, and offer to commit the map. It gives no
   verdicts. A delivery of this session's own work is still checked by a verifier (`SKILL.md` steps 1 to 6).

**Checking it is still true** (only when the user asks, for example "is the verification
document still true"; never on a schedule of its own):

1. Tidy the index: every feature file is listed in `features/README.md` once, with no dead entry.
2. One run from Launch to Cleanup on an instance you own, driving every feature at least once,
   even when the code looks unchanged. Doctor again after any drive that fails.
3. Sort what differs: the document describes the app wrongly, fix the document; the app can
   no longer be driven as written, fix the Drive section and drive it again; the app is broken,
   report it and leave the document as it is. Edit only the run map, never product code and never
   `## Expected results`.
4. Report one outcome: `clean` (every feature driven, nothing to change), `changed` (the
   corrections, each proven by a drive) or `blocked` (what stopped it, and the features not
   driven with the prerequisite each lacked).
