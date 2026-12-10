#!/bin/sh
# build-dashboard.sh [output]
#
# Builds the dashboard (dashboard/app.ts) into a native sunstack-dashboard for
# this machine's platform; scriptc does not cross-compile it. The output
# defaults to dashboard/sunstack-dashboard. The version comes from the plugin
# manifest, so the sunstack and sunstack-dashboard of one release agree.
# Needs Node 24 or newer and yarn; dependencies install from dashboard/yarn.lock.
set -eu

root=$(cd "$(dirname "$0")/.." && pwd)
out=${1:-$root/dashboard/sunstack-dashboard}
case $out in
/*) ;;
*) out=$(pwd)/$out ;;
esac

version=$(sed -n 's/^[[:space:]]*"version":[[:space:]]*"\([^"]*\)".*/\1/p' "$root/plugins/sunstack/.claude-plugin/plugin.json" | head -n 1)
[ -n "$version" ] || { echo "build-dashboard: no version in plugins/sunstack/.claude-plugin/plugin.json" >&2; exit 1; }

cd "$root/dashboard"
[ -d node_modules/scriptc ] || yarn install --frozen-lockfile
mkdir -p "$(dirname "$out")"
node_modules/.bin/scriptc build app.ts -o "$out" --define="process.env.SUNSTACK_DASHBOARD_VERSION=\"$version\""
echo "built $out ($("$out" --version))"
