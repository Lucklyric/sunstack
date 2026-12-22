#!/usr/bin/env bash
# release.sh vX.Y.Z [--update-local]
#
# The only way to release Sunstack:
#   1. checks: on main, clean tree, the plugin manifests say X.Y.Z, the tag is new
#   2. the docs page matches the sources (scripts/docsgen); nothing local
#      (home folder, host name, session trailer) is in what
#      goes out; then go vet locally (the full go test runs in CI, step 3,
#      and again in the release build)
#   3. pushes main and waits for CI; stops unless the macOS and Linux jobs pass
#      (scripts/ci-green.sh)
#   4. tags and pushes vX.Y.Z, and waits for the release build to succeed
#   5. with --update-local, runs sunstack update on this machine
# Nothing is tagged, and nothing local is updated, after a failed step.
set -euo pipefail
cd "$(dirname "$0")/.."

usage() { echo "usage: scripts/release.sh vX.Y.Z [--update-local]" >&2; exit 2; }
[ $# -ge 1 ] || usage
tag=$1
update=0
[ "${2:-}" = "--update-local" ] && update=1
[[ "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || usage
version=${tag#v}
repo=${SUNSTACK_REPO:-Lucklyric/sunstack}
step() { printf '\n== %s\n' "$*"; }
stop() { echo "release: $*; stopped, nothing tagged" >&2; exit 1; }

step "checks"
[ "$(git rev-parse --abbrev-ref HEAD)" = "main" ] || stop "not on main"
sha=$(git rev-parse --verify 'HEAD^{commit}') || stop "cannot identify release commit"
check_main() {
  [ "$(git symbolic-ref -q HEAD)" = refs/heads/main ] && [ "$(git rev-parse HEAD)" = "$sha" ] || stop "main moved during release"
}
[ -z "$(git status --porcelain)" ] || stop "the tree has uncommitted changes"
for f in plugins/sunstack/plugin.json plugins/sunstack/.claude-plugin/plugin.json plugins/sunstack/.codex-plugin/plugin.json .claude-plugin/marketplace.json; do
  grep -q "\"version\": \"$version\"" "$f" || stop "$f does not say version $version"
done
if git rev-parse -q --verify "refs/tags/$tag" >/dev/null || git ls-remote --tags origin "$tag" | grep -q .; then
  stop "tag $tag already exists"
fi

step "docs page"
# docs/index.html is generated from the help, the skills and the README;
# GitHub Pages serves it from main, so each release updates the site.
go run ./scripts/docsgen || stop "could not generate the docs page"
[ -z "$(git status --porcelain docs/)" ] || stop "docs/index.html is out of date: run go run ./scripts/docsgen and commit it"

step "nothing local in what goes out"
# The repo is public. What is about to be pushed (added lines and commit
# messages) must not name this machine: its home folder, its host name, a
# temp path, or a tool's session trailer. The patterns come from this
# machine at run time, so the script itself names nothing. The temp path
# counts only at the start of a path, so a folder named tmp inside the repo
# (sunstack/_local/tmp) does not stop a release.
base=$(git rev-parse -q --verify refs/remotes/origin/main || git hash-object -t tree /dev/null)
pat="$(printf '%s' "$HOME" | sed 's/[.[\*^$/]/\\&/g')|/private/""tmp/|/var/""folders/|(^|[^[:alnum:]_.-])/tm""p/|Claude-""Session:|Co-Authored""-By:|Generated ""with"
host=$(hostname -s 2>/dev/null || true)
[ ${#host} -ge 4 ] && pat="$pat|$host"
# docs/index.html is left out: it is generated from the help, the skills and
# the README, which are scanned as they change, and it repeats their text.
outgoing=$(git diff "$base" "$sha" -- . ':(exclude)docs/index.html' | awk '/^[+]/ && !/^[+][+][+]/' && git log --format='%s%n%b' "$base..$sha") || stop "could not read what would be pushed"
# grep exits 1 for no match; anything else is a failed scan, which stops too.
if leaks=$(printf '%s\n' "$outgoing" | grep -nE -- "$pat"); then
  printf '%s\n' "$leaks" | head -5 >&2 || true # head may close the pipe early
  stop "local paths, a host name or a session trailer are in what would be pushed"
elif [ $? -gt 1 ]; then
  stop "the scan for local paths failed"
fi

step "go vet"
go vet ./... || stop "go vet failed"

step "push main"
check_main
if ! git push -q origin "$sha:refs/heads/main" 2>/dev/null; then
  # Some hosts reach GitHub only over HTTPS.
  git push -q "https://github.com/$repo.git" "$sha:refs/heads/main" || stop "could not push main"
  git update-ref refs/remotes/origin/main "$sha"
fi

step "CI on macOS and Linux"
scripts/ci-green.sh "$sha" --wait || stop "CI is not green"

step "tag $tag"
check_main
git tag -a "$tag" -m "$tag" "$sha"
if ! git push -q origin "$tag" 2>/dev/null; then
  git push -q "https://github.com/$repo.git" "$tag" || { git tag -d "$tag" >/dev/null; stop "could not push the tag"; }
fi

step "release build"
run=""
for _ in $(seq 1 60); do
  run=$(gh run list -R "$repo" --workflow release --branch "$tag" --limit 1 --json databaseId -q '.[0].databaseId' 2>/dev/null || true)
  [ -n "$run" ] && break
  sleep 10
done
[ -n "$run" ] || { echo "release: no release run for $tag; check GitHub Actions" >&2; exit 1; }
# Poll the run's status (as ci-green.sh does): gh run watch can report a
# failure for a run that succeeded.
result=""
for _ in $(seq 1 180); do
  state=$(gh run view "$run" -R "$repo" --json status,conclusion -q '.status + " " + .conclusion' 2>/dev/null || true)
  case "$state" in
    "completed success") result=ok; break ;;
    completed\ *) result="${state#completed }"; break ;;
  esac
  sleep 10
done
if [ "$result" != ok ]; then
  echo "release: the release build for $tag did not succeed (run $run: ${result:-still running after 30 minutes}); local install not updated" >&2
  exit 1
fi
echo "release: $tag published"

if [ $update -eq 1 ]; then
  step "update this machine"
  sunstack update </dev/null
  sunstack --version | head -1
fi
