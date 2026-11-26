# Running Sunstack for verification

The app is the `sunstack` CLI. A run builds the binary from this checkout and drives it in a scratch project with its own Sunstack home, so it never reads or writes the user's teams. All commands are POSIX `sh`, run from the top of this repo unless a line says otherwise.

## Launch

```sh
RUN="${RUN:-$(mktemp -d)}"
mkdir -p "$RUN/bin" "$RUN/evidence"
go build -o "$RUN/bin/sunstack" ./cmd/sunstack

# s: the binary as a terminal user, with no session and no tmux pane.
cat > "$RUN/s" <<EOS
#!/bin/sh
exec env -u CLAUDECODE -u CLAUDE_CODE_SESSION_ID -u CODEX_THREAD_ID -u TMUX -u TMUX_PANE \
  SUNSTACK_HOME="$RUN/home" SUNSTACK_NO_UPDATE_CHECK=1 "$RUN/bin/sunstack" "\$@"
EOS

# s1 and s2: the binary as two Claude Code sessions, each with its own session ID.
for n in 1 2; do
cat > "$RUN/s$n" <<EOS
#!/bin/sh
exec env -u CODEX_THREAD_ID -u TMUX -u TMUX_PANE CLAUDECODE=1 \
  CLAUDE_CODE_SESSION_ID="${n}a1b2c3d-4e5f-4a6b-8c7d-8e9f0a1b2c3d" \
  SUNSTACK_HOME="$RUN/home" SUNSTACK_NO_UPDATE_CHECK=1 "$RUN/bin/sunstack" "\$@"
EOS
done

# seed: the baseline state. It removes the scratch project and home, and creates them again.
cat > "$RUN/seed" <<EOS
#!/bin/sh
set -e
rm -rf "${RUN:?}/proj" "${RUN:?}/home"
mkdir -p "$RUN/proj" "$RUN/home"
cd "$RUN/proj"
git init -q .
"$RUN/s" init >/dev/null
"$RUN/s" hire builder alice >/dev/null 2>&1
"$RUN/s" hire reviewer bob >/dev/null 2>&1
git add -A
git -c user.name=verify -c user.email=verify@example.com commit -q -m "seed"
EOS
chmod +x "$RUN/s" "$RUN/s1" "$RUN/s2" "$RUN/seed"
"$RUN/seed"
```

Ready: from `$RUN/proj`, `"$RUN/s" team` lists `builder.alice` and `reviewer.bob`, both `free`.

There is no server to stop. Teardown is Cleanup.

## Doctor

One read-only check, from `$RUN/proj`:

```sh
"$RUN/s" --version && "$RUN/s" health | grep '^ok   project'
```

It is worth driving when the version line reads `sunstack dev` (a build from this checkout, not the installed release), and the first `project` line names a path under `$RUN`. If the path is anywhere else, stop: the run would touch a real team.

## Drive

- Drive only through `"$RUN/s"`, `"$RUN/s1"` and `"$RUN/s2"`, from `$RUN/proj` unless a scenario names another folder.
- An agent's token comes from `as`: `"$RUN/s" as builder.alice --tool claude > "$RUN/evidence/as-alice.txt"`, then `TA=$(awk '/^token:/{print $2}' "$RUN/evidence/as-alice.txt")`. The same for `reviewer.bob`, into `as-bob.txt` and `TB`.
- A message ID comes from the output: `M=$("$RUN/s" check builder.alice --token "$TA" | sed -n 's/^===== \(.*\) (pending) =====$/\1/p')`.
- Never run these in a verification run. They change the host outside `$RUN`: `install`, `update`, `uninstall`, `migrate --host`, `spawn`, `drive`, `kill`, `clean`, `prompts`, `hub`, and any `send` to a pane ID, a session ID or a `<host>:` address.

## Evidence

Keep, per scenario, the command, its output and its exit code, in `$RUN/evidence/<feature>-S<n>.txt`:

```sh
( cd "$RUN/proj" && "$RUN/s" team; echo "exit $?" ) > "$RUN/evidence/team-setup-S2.txt" 2>&1
```

For a scenario that changes stored data, the same file also holds its second view. In a project with a Sunstack team, copy the folder to `sunstack/_local/verify/<task message ID>/` when the run ends; with no team, to the session's scratch folder.

## Cleanup

```sh
for d in proj home bin fresh plain s s1 s2 seed; do rm -rf "${RUN:?}/$d"; done
```

`${RUN:?}` stops the shell when `RUN` is not set, so the line can never reach a top-level folder. `$RUN/fresh` and `$RUN/plain` are the scratch folders two scenarios create. `$RUN/evidence` stays. The run starts no process, so there is nothing to stop.
