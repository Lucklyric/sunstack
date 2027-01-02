---
name: no-shortcuts
description: "Do the hard, right thing: fix the root cause instead of working around it, and push hot paths toward the limits of the hardware, keeping only measured gains. Works in any session, with or without a Sunstack team. Use for \"sunstack no-shortcuts\", \"/sunstack:no-shortcuts\", \"no shortcuts\", \"no workarounds\", \"do the hard, right thing\", \"fix the root cause, not the symptom\", \"push it to the limits of physics\", \"as fast as the hardware allows\", \"how close is this to the hardware limit\", or when a fix would add a cache, a timeout, a limit, a cap or a retry to hide slow or wrong code. A cold bug gets its root cause fixed simply, with no performance work."
---

# Sunstack: no-shortcuts

Skill only: `/sunstack:no-shortcuts` in Claude Code, `$sunstack:no-shortcuts` in Codex. It has no command of its own.

Do the hard, right thing. Reject workarounds, embrace the pain, and fix root causes. Caching, timeouts, limits and caps are a crutch until the code is fast.

Push to the limits of physics. On hot paths and at scale, never accept the first working result. Compute the hardware limit, iterate hard until near it, and keep only measured gains. Leave cold bugfixes simple.

## Which part applies

- **A bug, or a cold path:** fix the root cause, with the smallest change that removes it. Stop there.
- **A hot path, or work that grows with scale:** fix the root cause, then push to the limit.
- **Not sure:** measure how often it runs and what share of the time it takes. Do not guess that a path is hot.

## Fix the root cause

1. **Reproduce it.** See the failure or the slowness yourself before you change anything.
2. **Follow the cause down** until you reach the line, the design or the assumption that is wrong. Prove it: predict what changes when the cause is removed, then check the prediction. A cause you did not prove is a guess, so call it one.
3. **Fix it there,** even when that is the harder place: another module, a data layout, an interface. When the right fix goes beyond what the user asked for, or changes a public interface or stored data, say what it needs and ask first. Do not ship the workaround silently in its place.
4. **Take out the crutches** that the cause made necessary, once you know who added them and why.

These are workarounds when they hide the cause: a cache over slow code, a longer timeout, a retry, a sleep, a limit or a cap on the work, a swallowed error, a special case for the one failing input, a skipped or loosened test.

They are right when the world outside needs them: a deadline on a peer that may never answer, a bound on input you do not trust, a cache for work that is already near its limit. Say which reason holds.

## Push to the limit

1. **Measure the baseline** on a real workload, on a named machine, often enough to know the noise. Profile to see where the time goes.
2. **Compute the limit.** Name the resource that bounds the work and do the arithmetic: bytes over bandwidth (memory, disk, network), operations over cycles and cores, round trips times latency, or the frame time. Measure or look up this machine's numbers, and say where each came from.
3. **State the gap:** now, the limit, and the factor between them. The factor says what to look for. At 100 times, the algorithm, the data layout or repeated work is wrong. At 2 times, it is the details.
4. **Close the biggest gap first:** do not do the work, do it once, do it in one batch, keep the data close, then use all cores and wide instructions.
5. **Change one thing, measure again.** Keep it only when the gain is larger than the noise and the results are still right. Undo everything else, also the clever parts.
6. **Repeat** until the result is near the limit, or the next step costs more than it gives. The first version that works is a starting point, not the end. When you stop short, name what holds the rest.

Never trade away correct results, safety or data to get a number. Keep the load of a measurement off machines and services that other people use.

## Report

- **Cause:** what was wrong, and the evidence.
- **Fix:** what changed, and which crutches went.
- **Numbers, for a hot path:** before, after and the limit, with the machine, the workload and the command that measures it.
- **Dropped:** what you tried that gained nothing.
- **Left:** any workaround still in place, with its reason, and the gap that remains.
