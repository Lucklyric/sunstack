# Expected results first (opt-in)

Part of the verify skill (`SKILL.md` in the folder above). Read it when the user asks to agree a feature's results before work, or a feature already has a `## Expected results` section.

Not the default. Use it only when the user asks for it, or a task's `Done when` names expected
results that do not exist yet. A lead may suggest it for a feature the user can see; the user
decides. Without that ask, steps 1 to 6 run as they always have and no file is created.

The expected results live in the feature's run-map file,
`sunstack/verify/<app>/features/<feature>.md`, as its first section:

```markdown
## Expected results

Status: agreed <date> by user, results <hash>

- R1 (feature) A member can invite a teammate by email.
- R2 (UI) At 390 px and 1280 px the invite dialog shows the email field and one primary button "Send invite", with no horizontal scroll.
- R3 (data) After an invite, one pending invitation exists with the email and role, and the Members screen lists it as "Invited".
- R4 (code) The invite endpoint refuses a viewer's request on the server. Checked by: test TestInviteNeedsMemberRole.

Changes:
- <date> R2 reworded from "<old>": results <old hash> to <new hash>, user agreed (<message id or this session>)
```

- **One level per result** (feature, UI, data or code), since the level decides the evidence. A
  code result names its check (`Checked by: test ...` or `Checked by: formal-verify ...`).
- **IDs are stable.** `R<n>` is never reused. A dropped result stays, marked
  `dropped: <date>, user agreed`.
- **Results only:** no implementation plan, no verdicts and no run output.
- **The hash** is the first 8 hex digits of SHA-256 over the section's result lines (the lines
  starting `- R<digit>`), always computed with:
  `awk '/^## Expected results/{f=1;next} /^## /{f=0} f && /^- R[0-9]/' <file> | shasum -a 256 | cut -c1-8`

**Write and agree** (the requester, at the start of the task, never the builder):

1. Skip the delivery identity in `SKILL.md` step 1: there is no delivery yet. Note the feature and the task.
2. Run `SKILL.md` steps 2 and 3, level by level: what each role can and cannot do; what the screen shows,
   its text and layout at the widths that matter (390 px and 1280 px unless the result names
   others); what is stored and which other screens show it; which rules the server must enforce
   and how each is checked. For each level, results or a deliberate "none for this feature".
   Ask once which of the empty, loading and error states matter for this feature. Without a
   team, the sources in step 2 are this conversation and the project's docs only.
3. Write the section into the feature file (create the file, and the `<app>` folder after the
   data folder Q&A, when missing; add to an existing file, never recreate it). Show it and ask
   the user to agree. Only the user agrees: an agent's yes, or a relayed `user (via ...)`, needs
   the user's confirmation in this session.
4. On yes, write the Status line with the date and the hash, and commit the file.

**Keep it frozen.** The builder treats the section as read-only: a result that looks wrong is a
`question` to the requester or the user, never a rewording. The verifier never edits it.

**Change.** Only the user changes an agreed result: the old and new wording, the user's yes, the
result line edited, a new hash on the Status line and a `Changes:` line with the old and new
hash. Results checked under the old wording are checked again.

**Checking later.** Once a feature has agreed results, every later verification of a delivery on
it is checked against them, not only the task that wrote them. A task checks every agreed
result of its feature unless its `Done when` names fewer. The section is checked only when the
recomputed hash equals the Status hash and the "to" hash of the last `Changes:` line (when there
is one). A mismatch means a result changed without agreement: show it to the user before
anything else.

**Unit tests: fewer, not none.** Expected results are the measure, not a test count. Existing
tests keep passing, and a session still adds a test where the project's conventions or its own
judgment call for it: a rule a walk-through cannot reach (a server refusal, a migration on old
rows, a race), a bug it pins, a refactor it protects.
