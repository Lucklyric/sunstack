#!/usr/bin/env bash
# ci-green.sh <commit> [--branch name] [--wait]
#
# Exits 0 only when the "ci" workflow run for <commit> on the branch (default main) has finished
# and every OS job (ubuntu, macos) passed. Anything else exits 1 and
# says why: no run yet, still running, a failed or missing job.
# --wait waits for the run to appear (up to 10 minutes) and finish (up to 30
# minutes) first, polling its status rather than trusting gh run watch.
set -euo pipefail

usage() { echo "usage: scripts/ci-green.sh <commit> [--branch name] [--wait]" >&2; exit 2; }
[ $# -ge 1 ] || usage
sha=$(git rev-parse --verify "$1^{commit}" 2>/dev/null) || { echo "ci-green: unknown commit $1" >&2; exit 2; }
wait=0
branch=main
shift
while [ $# -gt 0 ]; do
  case "$1" in
    --wait) wait=1 ;;
    --branch) [ -n "${2:-}" ] || usage; branch=$2; shift ;;
    *) usage ;;
  esac
  shift
done
repo=${SUNSTACK_REPO:-Lucklyric/sunstack}
want=(ubuntu-latest macos-latest)

run=""
for _ in $(seq 1 60); do
  run=$(gh run list -R "$repo" --workflow ci --event push --branch "$branch" --commit "$sha" --limit 1 --json databaseId -q '.[0].databaseId' 2>/dev/null || true)
  if [ -n "$run" ] || [ $wait -eq 0 ]; then
    break
  fi
  sleep 10
done
if [ -z "$run" ]; then
  echo "ci-green: no ci run for ${sha:0:7} yet (push $branch first)" >&2
  exit 1
fi
status=$(gh run view "$run" -R "$repo" --json status -q .status 2>/dev/null || echo unknown)
if [ $wait -eq 1 ]; then
  for _ in $(seq 1 180); do
    [ "$status" = "completed" ] && break
    sleep 10
    status=$(gh run view "$run" -R "$repo" --json status -q .status 2>/dev/null || echo unknown)
  done
fi
if [ "$status" != "completed" ]; then
  echo "ci-green: run $run for ${sha:0:7} is $status, not finished" >&2
  exit 1
fi
jobs=$(gh run view "$run" -R "$repo" --json jobs -q '.jobs[] | .name + "\t" + .conclusion')
ok=1
for os in "${want[@]}"; do
  line=$(printf '%s\n' "$jobs" | grep -F "($os)" || true)
  conclusion=${line##*$'\t'}
  if [ -z "$line" ]; then
    echo "ci-green: no $os job in run $run" >&2
    ok=0
  elif [ "$conclusion" != "success" ]; then
    echo "ci-green: $os $conclusion in run $run" >&2
    ok=0
  else
    echo "ci-green: $os success"
  fi
done
if [ $ok -ne 1 ]; then
  echo "ci-green: ${sha:0:7} is not green; do not tag it" >&2
  exit 1
fi
echo "ci-green: ${sha:0:7} passed on macOS and Linux (run $run)"
