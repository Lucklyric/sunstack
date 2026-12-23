// Headless check: draws the app on a screen of its own, drives it and prints it.
// Run: node check.ts
// It uses stand-in `tmux` and `sunstack` commands, a copy of the sample's folders and its own
// order file, all in `.check/`. It never reaches a real tmux pane or a real session.
import { execFileSync, spawnSync } from "node:child_process"
import { appendFileSync, chmodSync, copyFileSync, existsSync, linkSync, mkdirSync, readFileSync, renameSync, rmSync, writeFileSync } from "node:fs"
import { join } from "node:path"
import { createTestApp, widthOf } from "tui"

const here = import.meta.dirname
const scratch = join(here, ".check")
const bin = join(scratch, "bin")
const orderFile = join(scratch, "order.json")
const tmuxLog = join(scratch, "tmux.log")
const readLog = join(scratch, "capture.log")
const tileLog = join(scratch, "tiles.log")
const sunLog = join(scratch, "sunstack.log")
// Two more runs of this file, each a new process: after the reorders, and with no current folder.
const again = process.argv.includes("--again")
const nodir = process.argv.includes("--nodir")
// A third run: the same screen with `--no-motion`, to read a still mark back.
const still = process.argv.includes("--still")
// The second part, in a run of its own: what rounds 9 and 10 added. Both parts draw the one look.
const lookRun = process.argv.includes("--look")
// The launcher badges alone, with their colors, to compare two runs.
const badgeRun = process.argv.includes("--badges")
// The main run starts from nothing: a run that failed may have left order files and markers.
if (process.argv.length === 2) {
  rmSync(scratch, { recursive: true, force: true })
}
const made = !existsSync(join(here, ".check", "bin"))
// The sample's folders are made under `.check/`, so commands have a folder to run in and the
// boards a file to be read from. With HOME there too, the screen shows them as `~/work/...`.
// Each session of this host gets a process ID. The stand-in \`ps\` says what runs it: the plain CLI,
// under a shell, for all but meeting-notes, which runs under \`cc-mux kimi-k3.1-pro\`.
const psFiles: Record<string, string> = {}
const pidOf: Record<string, number> = {}
const sample = withPids(readFileSync(join(here, "sample.json"), "utf8").replaceAll('"/home/demo/', `"${scratch}/`))
function withPids(raw: string) {
  type One = { pid?: number; tool: string; label?: string; name?: string }
  const data = JSON.parse(raw) as { teams: { agents?: { sessions?: One[] }[]; free?: One[] }[]; free?: { sessions?: One[] }[] }
  let pid = 5001
  const give = (one: One) => {
    one.pid = pid
    pidOf[one.name ?? one.label ?? ""] = pid
    psFiles[`ps-${pid}`] = `1 ${one.tool} --resume`
    if ((one.name ?? one.label) === "meeting-notes") {
      psFiles[`ps-${pid}`] = `6001 ${one.tool} --resume`
      psFiles["ps-6001"] = "6002 node /opt/tools/bin/cc-mux kimi-k3.1-pro -- claude --resume"
      psFiles["ps-6002"] = "1 -zsh"
    }
    pid++
  }
  for (const team of data.teams) {
    for (const agent of team.agents ?? []) {
      ;(agent.sessions ?? []).forEach(give)
    }
    ;(team.free ?? []).forEach(give)
  }
  for (const group of data.free ?? []) {
    ;(group.sessions ?? []).forEach(give)
  }
  return JSON.stringify(data, null, 2)
}
process.env.HOME = scratch
// The app reads Sunstack's state folder from $SUNSTACK_HOME: never the real one.
process.env.SUNSTACK_HOME = join(scratch, ".sunstack")

const TMUX = `#!/bin/sh
# Stand-in tmux: a pane is a text file here, and every call but a read is written down. The pane
# is 70 columns by 12 rows with 40 rows of history, and its text has colors. A pane with a
# \`wide-\` file is 110 columns. The reads for the neighbors' tiles go to a log of their own.
dir="${scratch}"
pane=""
back=0
prev=""
for one in "$@"; do
  if [ "$prev" = "-t" ]; then pane="$one"; fi
  if [ "$prev" = "-S" ]; then back="\${one#-}"; fi
  prev="$one"
done
case "$1" in
capture-pane)
  case "$*" in
  *" INFO") echo "$*" >> "$dir/tiles.log" ;;
  *)
    echo "$*" >> "$dir/capture.log"
    # With a \`hold-read\` file the read of the shown pane ends only once the file is gone.
    while [ -e "$dir/hold-read" ]; do sleep 0.02; done
    ;;
  esac
  width=70
  if [ -e "$dir/wide-$pane" ]; then width=110; fi
  if [ -e "$dir/width-$pane" ]; then width=$(cat "$dir/width-$pane"); fi
  if [ -e "$dir/gone-$pane" ]; then
    echo "can't find pane: $pane" >&2
    exit 1
  fi
  # The read before a send only asks whether the pane is there.
  case "$*" in *display-message*) ;; *) exit 0 ;; esac
  if [ "$back" -gt 40 ]; then back=40; fi
  i=$((41 - back))
  while [ $i -le 40 ]; do
    echo "history line $i"
    i=$((i + 1))
  done
  printf '\\033[1m\\033[36mstand-in pane %s\\033[0m\\n' "$pane"
  printf '\\033[32mok\\033[0m step 23 of the run\\n'
  printf '\\033[32mok\\033[0m step 24 of the run\\n'
  printf '\\033[38;5;208mwarning\\033[39m a line wider than the peek, to show where it is cut off >> END\\n'
  printf '\\033[1mDo you want to apply this change?\\033[0m\\n'
  printf '\\033[7m 1 \\033[0m Yes\\n'
  printf '  2. Yes, and do not ask again \\033]8;;https://example.com\\033\\\\(a link)\\033]8;;\\033\\\\\\n'
  printf '  3. \\033[38;2;255;123;114mNo\\033[0m\\n'
  n=0
  if [ -e "$dir/pane-$pane.txt" ]; then
    tail -3 "$dir/pane-$pane.txt"
    n=$(tail -3 "$dir/pane-$pane.txt" | wc -l | tr -d ' ')
  fi
  printf '\\033[44m>\\033[49m \\n'
  i=$((9 + n))
  while [ $i -lt 12 ]; do
    echo
    i=$((i + 1))
  done
  echo "INFO 2 $((8 + n)) $width 12 40"
  ;;
send-keys)
  if [ -e "$dir/gone-$pane" ]; then
    echo "can't find pane: $pane" >&2
    exit 1
  fi
  printf '%s\\n' "tmux $*" >> "$dir/tmux.log"
  if [ "$4" = "-l" ]; then
    printf '%s\\n' "> typed: $6" >> "$dir/pane-$pane.txt"
  else
    printf '%s\\n' "> key: $4" >> "$dir/pane-$pane.txt"
  fi
  ;;
display-message)
  # What a pane runs: a shell where a \`shell-\` file says so, else a program. Its own log.
  case "$*" in
  *pane_current_command*)
    echo "$*" >> "$dir/shell.log"
    if [ -e "$dir/gone-$pane" ]; then
      echo "can't find pane: $pane" >&2
      exit 1
    fi
    if [ -e "$dir/shell-$pane" ]; then echo "zsh $(cat "$dir/shell-$pane")"; else echo "node $dir"; fi
    exit 0
    ;;
  esac
  echo "$*" >> "$dir/tmux.log"
  ;;
show-options)
  # The prefix keys a popup reads: C-b, and no prefix2.
  case "$*" in
  *prefix2*) echo "prefix2 None" ;;
  *prefix*) echo "prefix C-b" ;;
  esac
  ;;
list-panes)
  # The panes with their terminals: the \`panes\` file, or none. A log of its own.
  echo "$*" >> "$dir/panes.log"
  if [ -e "$dir/panes" ]; then cat "$dir/panes"; fi
  ;;
*)
  echo "$*" >> "$dir/tmux.log"
  # With a \`hold-<command>\` file the command ends only once the file is gone: a step still running.
  while [ -e "$dir/hold-$1" ]; do sleep 0.02; done
  ;;
esac
`

const SUNSTACK = `#!/bin/sh
# Stand-in sunstack: it closes nothing. Every call is written down with the folder it ran in.
dir="${scratch}"
echo "(in ~\${PWD#$dir}) sunstack $*" >> "$dir/sunstack.log"
case "$1" in
org)
  # With an \`org-fail\` file it fails, as a scan that could not run.
  if [ -e "$dir/org-fail" ]; then echo "sunstack: error: the scan failed" >&2; exit 1; fi
  cat "$dir/org.json"
  ;;
sessions)
  # Another host's sessions that do not run (sessions --host NAME ...), when a file gives them.
  if [ -e "$dir/sessions-$3.json" ]; then cat "$dir/sessions-$3.json"; else echo '{"schema":1,"sessions":[]}'; fi
  ;;
launch)
  [ "$3" = "--json" ] || exit 2
  echo '{"schema":1,"defaults":{"claude":"claude","codex":"codex"},"launchers":[{"name":"account2","tool":"claude","command":"cswap run 2 --","models":["opus","sonnet","haiku","fable"]},{"name":"deepseek","tool":"claude","command":"cc-mux ocgo-deepseek --","models":["deepseek-v4.1-flash","deepseek-v4-pro"]},{"name":"kimi","tool":"claude","command":"cc-mux kimi-k3.1-pro --","model":"kimi-k3.1-pro"}]}'
  ;;
reopen)
  # It "reopens" by putting the session back in the data. With a \`silent-reopen\` file it fails
  # and prints nothing; with a \`pane-busy\` file a --pane is refused as the CLI refuses it.
  if [ -e "$dir/silent-reopen" ]; then exit 3; fi
  case "$*" in
  *--pane*)
    if [ -e "$dir/pane-busy" ]; then
      echo "sunstack: error: pane $4 is not at its shell with nothing else running (it runs vim)" >&2
      exit 1
    fi
    ;;
  esac
  if [ -e "$dir/org-reopened.json" ]; then cp "$dir/org-reopened.json" "$dir/org.json"; fi
  echo "reopened $2 in a pane"
  ;;
spawn)
  # It starts nothing. With a \`spawn-fail\` file it fails as the CLI does, printing that file;
  # else it puts the new session in the data when an \`org-spawned.json\` is there.
  echo "TMUX_PANE=$TMUX_PANE" >> "$dir/spawn-env.log"
  if [ -e "$dir/spawn-fail" ]; then cat "$dir/spawn-fail" >&2; exit 4; fi
  if [ -e "$dir/org-spawned.json" ]; then cp "$dir/org-spawned.json" "$dir/org.json"; fi
  echo "sunstack: started (a stand-in: nothing was started)"
  ;;
peek)
  case "$*" in
  *--chat*)
    if [ -e "$dir/chat-$2.json" ]; then cat "$dir/chat-$2.json"; else echo '{"schema":1,"turns":[]}'; fi
    exit 0
    ;;
  esac
  echo "stand-in peek of $2"
  echo "$ yarn test"
  echo "42 passed"
  ;;
tasks)
  # As sunstack tasks --json gives them.
  case "$PWD" in
  */lantern)
    echo '{"schema":1,"tasks":[],"sent":[{"id":"20261008T225332Z-user-ffb60a","type":"task","host":"assistant","to":"quarry/pm.lead","status":"delivered"}]}'
    exit 0
    ;;
  esac
  echo '{"schema":1,"tasks":['
  echo '{"id":"20261201T101500Z-user-a1b2c3","type":"task","from":"user","to":"builder.core_picker-rewrite","state":"taken","since":"2026-12-01","goal":"Goal: make the picker load its rows lazily and keep the keyboard order"},'
  echo '{"id":"20261203T143000Z-pm.lead-d4e5f6","type":"task","from":"pm.lead","to":"builder.core","state":"pending","since":"2026-12-03","goal":"Find why import.test fails one run in ten"},'
  echo '{"id":"20261204T090000Z-pm.lead-0718aa","type":"question","from":"pm.lead","to":"reviewer.core","state":"pending","since":"2026-12-04","goal":"Question: is the export format final?"}'
  echo '],"sent":[]}'
  ;;
kill)
  if [ "$3" != "--yes" ]; then
    echo "close $2? run it with --yes" >&2
    exit 2
  fi
  echo "closed $2"
  ;;
clean)
  if [ "$2" = "--json" ]; then
    case "$PWD" in
      */lantern) echo '{"schema":1,"items":[],"plan":""}'; exit 0 ;;
    esac
    if [ -e "$dir/malformed" ]; then
      echo '{"schema":1,"items":["unverified"]}'
    elif [ -e "$dir/new-plan" ]; then
      echo '{"schema":1,"items":["scratch-notes"],"plan":"d4e5f607"}'
    else
      echo '{"schema":1,"items":["builder.core_csv-export","scratch-notes"],"plan":"a1b2c304"}'
    fi
    exit 0
  fi
  if [ "$2" != "--yes" ] || [ "$3" != "--plan" ] || [ -z "$4" ]; then exit 2; fi
  if [ -e "$dir/changed" ]; then
    mv "$dir/changed" "$dir/new-plan"
    echo "changed: the list changed"
    exit 4
  fi
  echo "closed scratch-notes"
  if [ "$4" = "a1b2c304" ]; then echo "closed builder.core_csv-export"; fi
  ;;
*)
  exit 1
  ;;
esac
`

const PS = `#!/bin/sh
# Stand-in ps: only \`ps -o ppid=,command= -p <pid>\`, from a file per process. No file: no such process.
# And \`ps -ax -o tty=,pid=,pgid=,tpgid=,stat=,command=\`: the \`ps-ax\` file, or nothing; those calls have a log of their own.
dir="${scratch}"
if [ "$1" = "-ax" ]; then
  echo "$*" >> "$dir/ps-ax.log"
  if [ -e "$dir/ps-ax" ]; then cat "$dir/ps-ax"; fi
  exit 0
fi
for one in "$@"; do pid="$one"; done
echo "$pid" >> "$dir/ps.log"
if [ -e "$dir/ps-$pid" ]; then cat "$dir/ps-$pid"; else exit 1; fi
`

// Stand-in claude: Stop and Remove run claude stop and claude rm. It stops and removes nothing:
// every call is written down. With an \`rm-refuse\` file, rm refuses as Claude Code does when it
// is not safe, and names the flags that would force it.
const CLAUDE = `#!/bin/sh
dir="${scratch}"
echo "(in ~\${PWD#$dir}) claude $*" >> "$dir/claude.log"
printf '%s|%s\\n' "$CLAUDE_CONFIG_DIR" "$*" >> "$dir/claude-env.log"
if [ "$1" = rm ] && [ -e "$dir/rm-refuse" ]; then
  echo "claude rm: $2 has unpushed commits in its worktree; pass --discard-unpushed or --force-remove-worktree to remove it anyway" >&2
  exit 1
fi
echo "claude $1: done ($2)"
`

if (!again && !nodir && !still && !badgeRun && (!lookRun || made)) {
  rmSync(scratch, { recursive: true, force: true })
  mkdirSync(bin, { recursive: true })
  writeFileSync(join(bin, "tmux"), TMUX)
  writeFileSync(join(bin, "sunstack"), SUNSTACK)
  writeFileSync(join(bin, "ps"), PS)
  writeFileSync(join(bin, "claude"), CLAUDE)
  chmodSync(join(bin, "claude"), 0o755)
  chmodSync(join(bin, "tmux"), 0o755)
  chmodSync(join(bin, "sunstack"), 0o755)
  chmodSync(join(bin, "ps"), 0o755)
  for (const [name, text] of Object.entries(psFiles)) {
    writeFileSync(join(scratch, name), text)
  }
  mkdirSync(join(scratch, "personal", "notes"), { recursive: true })
  for (const folder of ["orchard/notes", "orchard/prototype", "orchard/src", "lantern", "harbor", "atlas", "notes", "cellar", "attic"]) {
    mkdirSync(join(scratch, "work", folder), { recursive: true })
  }
  mkdirSync(join(scratch, "sandbox", "kite"), { recursive: true })
  // The boards the Board tab reads, at the paths a team keeps them.
  mkdirSync(join(scratch, "work", "orchard", "sunstack", "builder.core"), { recursive: true })
  copyFileSync(join(here, "sample-board.md"), join(scratch, "work", "orchard", "sunstack", "builder.core", "board.md"))
  copyFileSync(join(here, "sample-team-board.md"), join(scratch, "work", "orchard", "sunstack", "BOARD.md"))
  // What the stand-in prints for `sunstack org --json`, when the app reads its data again.
  writeFileSync(join(scratch, "org.json"), sample)
  // The first run of a new script is slow on macOS: run each once, then forget those calls.
  execFileSync(join(bin, "tmux"), ["capture-pane", "-e", "-p", "-S", "-3", "-t", "%0", ";", "display-message", "-p"])
  execFileSync(join(bin, "sunstack"), ["peek", "warm-up"])
  rmSync(readLog)
  rmSync(sunLog)
}
process.env.PATH = `${bin}:${process.env.PATH}`
process.env.TMUX = "stand-in"
// The app must find the stand-ins first, or a key could reach the real tmux or a real session.
for (const name of ["tmux", "sunstack", "ps", "claude"]) {
  const found = execFileSync("/bin/sh", ["-c", `command -v ${name}`], { encoding: "utf8" }).trim()
  if (found !== join(bin, name)) {
    console.error(`stopping: ${name} would be ${found}, not the stand-in`)
    process.exit(1)
  }
}

// The sample's data is from one moment. The clock starts 20 seconds after it, so the age of the
// data reads the same on every run.
const realNow = Date.now
let skew = Date.parse("2026-12-08T19:30:20Z") - realNow()
Date.now = () => realNow() + skew
// Cross a clock boundary (a new animation frame, a poll, a separate click)
// without sleeping. Async work still has to finish through until().
function advance(ms: number) {
  skew += ms
}

// The app reads its options from the command line when it is loaded.
process.argv.push("--order", nodir ? join(scratch, "none.json") : badgeRun ? join(scratch, "none-yet.json") : lookRun ? join(scratch, "look-order.json") : orderFile)
if (process.argv.includes("--nerd")) {
  process.argv.push("--icons")
}
if (!nodir) {
  // Opened from the pane of picker-rewrite, in a folder of the Orchard team.
  process.argv.push("--dir", join(scratch, "work", "orchard", "src"), "--pane", "%9002")
}
if (still) {
  process.argv.push("--no-motion")
}
const { apply, keys, load, loadOrder, probe, redraw, theme, tick, view } = await import("./app.ts")
apply(sample)
const app = createTestApp({ view, keys, theme, mouse: true, columns: 100, rows: 31 })
app.settle()
// The launchers are read in the background at the start: the screens below come after that.
for (let tries = 0; tries < 200 && !lines(sunLog).some((line) => line.includes("sunstack launch list")); tries++) {
  app.settle()
  await new Promise((done) => setTimeout(done, 25))
}

function show(name: string, from = 0, to = 999) {
  console.log(`\n--- ${name}`)
  console.log(app.screen().slice(from, to).join("\n"))
}
function sgr(code: number, x: number, y: number, end: string) {
  app.input(`\x1b[<${code};${x + 1};${y + 1}${end}`)
}
const down = (x: number, y: number) => sgr(0, x, y, "M")
const move = (x: number, y: number) => sgr(32, x, y, "M")
const up = (x: number, y: number) => sgr(0, x, y, "m")
const rightClick = (x: number, y: number) => {
  sgr(2, x, y, "M")
  sgr(2, x, y, "m")
}
const wait = (ms: number) => new Promise((done) => setTimeout(done, ms))
/** The divider's column. */
function divider() {
  // Dotted at rest, a heavier line under the pointer or while it is dragged.
  const lines = app.screen()
  for (const sign of ["┊", "┃"]) {
    const x = (lines[2] ?? "").indexOf(sign)
    if (x >= 0 && (lines[3] ?? "")[x] === sign) {
      return x
    }
  }
  return -1
}
/** Where a row's name is in the tree: `find` alone could match the details first. */
function row(name: string) {
  const lines = app.screen()
  const edge = divider()
  for (let y = 2; y < lines.length - 2; y++) {
    const x = (edge < 0 ? (lines[y] ?? "") : (lines[y] ?? "").slice(0, edge)).indexOf(name)
    if (x >= 0) {
      return { x, y }
    }
  }
  throw new Error(`no row ${name}`)
}
/** The name on the highlighted row of the tree. */
function lit() {
  const lines = app.screen()
  for (let y = 2; y < lines.length - 2; y++) {
    // Bright while the tree has the focus, gray while the right side does.
    if (app.cell(1, y).bg === "#1f4b8f" || app.cell(1, y).bg === "#30363d") {
      const line = (lines[y] ?? "").slice(0, divider() < 0 ? 999 : divider()).replace(/^[ │├└─▾▸]+/, "")
      // A session's row: its mark and its launcher's badge come before the name.
      return (/^[·●◆■○\u2800-\u28ff]/.test(line) ? line.replace(/^\S+ \S+ /, "") : line).split("  ")[0]
    }
  }
  return "(none)"
}
function log() {
  return existsSync(tmuxLog) ? readFileSync(tmuxLog, "utf8").trim().split("\n").join(" | ") : "(nothing)"
}
/** The lines of a stand-in's log from line `from` on. */
function lines(file: string, from = 0) {
  return existsSync(file) ? readFileSync(file, "utf8").trim().split("\n").slice(from) : []
}
function count(file: string) {
  return lines(file).length
}
/** A check that must hold: the run ends with an error when it does not. */
function must(ok: boolean, what: string) {
  console.log(`   ${ok ? "ok" : "FAILED"}: ${what}`)
  if (!ok) {
    throw new Error(`check failed: ${what}`)
  }
}
/** Waits until `done` holds, drawing as it goes: the stand-in commands take a moment. */
async function until(done: () => boolean, what: string) {
  for (let tries = 0; tries < 200; tries++) {
    app.settle()
    if (done()) {
      return
    }
    await wait(25)
  }
  throw new Error(`check failed: waited 5 s and it did not happen: ${what}`)
}
/** Waits for the shown pane to be read. */
async function read() {
  await until(() => app.find("reading the pane…") === null, "the pane is read")
}
const readsDone = () => until(() => !probe().reading, "the pane, tiles and data finish reading")
const saved = () => until(() => !probe().saving, "the order file finishes saving")
const waitForConfirm = () => until(() => probe().confirmReady, "the confirm button accepts a click")
const dialogClosed = () => until(() => app.find("  Cancel  ") === null && app.find("  Done  ") === null && !probe().loading, "the dialog closes and any reload finishes")
/** Watch for unwanted input or commands over a fixed interval. */
async function observe(ms = 250) {
  await wait(ms)
  app.settle()
}
function printed(title: string, rows: string[]) {
  console.log(title)
  for (const row of rows.length > 0 ? rows : ["(nothing)"]) {
    console.log(`      ${row}`)
  }
}
/** The stand-in sunstack's calls that would close something. */
function closing(from = 0) {
  return lines(sunLog, from).filter((line) => line.includes(" kill ") || line.includes("--yes"))
}

if (still) {
  const at = app.find("picker-rewrite")
  const first = at ? app.cell(at.x - 4, at.y).text : "?"
  await new Promise((done) => setTimeout(done, 250))
  redraw()
  app.settle()
  const later = at ? app.cell(at.x - 4, at.y).text : "?"
  must(at !== null && first === later, `with --no-motion the busy mark is ${first}, and 250 ms later ${later}`)
  pick("Orchard")
  app.press("left")
  app.settle()
  const orchardLine = (app.screen()[treeRow("Orchard").y] ?? "").slice(0, divider()).trimEnd()
  // The running mark is a spinner of braille cells; the counts stay.
  must(orchardLine.includes("▸ Orchard") && !/[\u2800-\u28ff]/.test(orchardLine) && /\d/.test(orchardLine), `with --no-motion closed Orchard has its counts and no running mark: "${orchardLine}"`)
  process.exit(0)
}
if (again) {
  show("started again in a new process: the order is kept", 0, 20)
  // The first run moved pm.lead above builder.core in Orchard and saved it in the order file.
  const saved = readFileSync(orderFile, "utf8")
  const roles = (JSON.parse(saved) as { roles?: Record<string, string[]> }).roles ?? {}
  const orchard = Object.entries(roles).find(([key]) => key.endsWith("/work/orchard"))?.[1] ?? []
  must(orchard.indexOf("pm.lead") >= 0 && orchard.indexOf("pm.lead") < orchard.indexOf("builder.core") && treeRow("pm.lead").y < treeRow("builder.core").y, `the order file puts pm.lead before builder.core in Orchard (${orchard.join(", ")}), and the new process shows them so`)
  process.exit(0)
}
if (nodir) {
  show("with no current folder: only the folders with a busy or waiting session are open", 0, 24)
  // Orchard has busy sessions; Lantern's only session is blocked. With no order file the roles
  // are in the data's order.
  const mark = (name: string) => app.cell(treeRow(name).x - 2, treeRow(name).y).text
  must(mark("Orchard") === "▾" && mark("Lantern") === "▸" && treeRow("builder.core").y < treeRow("pm.lead").y, `Orchard is open (${mark("Orchard")}), Lantern is closed (${mark("Lantern")}), and Orchard's roles are in the data's order`)
  process.exit(0)
}
/** The tree's and the details' widths, from where the divider is on a 100 column screen. */
function widths() {
  return `the tree has ${divider() - 1} columns and the details ${98 - divider()}`
}

/** Moves the pointer with no button held. */
const hoverAt = (x: number, y: number) => sgr(35, x, y, "M")
/** Selects a row with the keys, so nothing opens or closes as it would on a click. */
function pick(name: string) {
  app.focus("tree")
  app.press("home")
  app.settle()
  // A narrow tree cuts a long name with an ellipsis.
  const on = () => {
    const got = lit()
    return got.startsWith(name) || (got.endsWith("…") && got.length > 4 && name.startsWith(got.slice(0, -1)))
  }
  for (let tries = 0; tries < 80 && !on(); tries++) {
    app.press("down")
    app.settle()
  }
  if (!on()) {
    throw new Error(`no row ${name} to pick`)
  }
}
/** Whether a row of the tree is open, from its triangle. */
function open(name: string) {
  const at = row(name)
  return app.cell(at.x - 2, at.y).text === "▾"
}
/** The message line, the row above the footer: where the app says what it did. */
function message() {
  return (app.screen()[app.screen().length - 2] ?? "").trim()
}
const said = message
/** The footer: the last row. */
function footerLine() {
  return (app.screen()[app.screen().length - 1] ?? "").trim().replace(/ {4,}/g, "  …  ")
}
/** The title of the dialog that is open, from its top border. */
function dialogTitle() {
  return /╭  (.*?)  ─/.exec(app.screen().join("\n"))?.[1] ?? "(no dialog)"
}
/** Prints the message line under a title. */
function showMessage(name: string) {
  console.log(`\n--- ${name}`)
  console.log(`   the message line: "${message()}"`)
}
/** The pane's title row on the right, from its corner on. */
function paneTitle() {
  const from = divider() + 1
  const line = app.screen().find((one) => "╭┏".includes(one[from] ?? " ") && !one.includes("╭ Information")) ?? "(no pane box)"
  let to = from + 1
  while (to < line.length && !"╮┓".includes(line[to] ?? " ")) {
    to++
  }
  return line.slice(from, to + 1)
}
/** The row of the pane box's bottom border. */
function paneBottom() {
  const lines = app.screen()
  const from = divider() + 1
  let y = lines.findIndex((one) => "╭┏".includes(one[from] ?? " ") && !one.includes("╭ Information")) + 1
  while (y < lines.length && !"╰┗".includes((lines[y] ?? "")[from] ?? " ")) {
    y++
  }
  return y
}
/** Whether anything of the old "Send to" bar is on the screen. */
function barParts() {
  return ["Send to", "type a reply", " Esc ", " Live ", "last sent", "nothing sent yet"].filter((part) => app.find(part) !== null)
}
/** How a cell looks: its colors and what else is set. */
function look(x: number, y: number) {
  const cell = app.cell(x, y)
  const more = [cell.bold ? "bold" : "", cell.dim ? "dim" : "", cell.underline ? "underlined" : "", cell.inverse ? "reverse" : ""]
  return `fg ${cell.fg} bg ${cell.bg} ${more.filter(Boolean).join(" ")}`.trim()
}
/** The look of some text on the screen, from its first cell. */
function lookOf(value: string) {
  const at = app.find(value)
  return at ? look(at.x, at.y) : "(not on the screen)"
}
/** The top left corner of the pane's box on the right, or of the card: its shape and color. */
function border() {
  const lines = app.screen()
  const edge = divider()
  const y = lines.findIndex((line) => "╭┏".includes(line[edge + 1] ?? " ") && !line.includes("╭ Information"))
  const at = y >= 0 ? y : 3
  const cell = app.cell(edge + 1, at)
  return `${cell.text} ${cell.fg}`
}
/** The rows where a scrollbar's thumb is, in a column: the thumb is the brighter part of a thin line. */
function thumbRows(x: number) {
  const rows: number[] = []
  for (let y = 1; y < app.screen().length - 2; y++) {
    const cell = app.cell(x, y)
    if (cell.text === "│" && (cell.fg === "#8b949e" || cell.fg === "#58a6ff" || cell.fg === "#f0f6fc")) {
      rows.push(y)
    }
  }
  return rows
}
/** Whether a menu is open: its box holds a row with the mark of the item the keys are on. */
const menuOpen = () => app.screen().some((line) => line.includes("│ › "))
/** Whether live mode is on: the pane's title says so, and nothing else does. */
interface Row9 { session_id?: string; status: string; pane?: string; where?: string }
const isLive = () => app.find("LIVE · ") !== null
/** How often the word "live" is on the screen, in any case. */
const liveWords = () => (app.screen().join("\n").match(/live/gi) ?? []).length
/** The rows where the tree's scrollbar thumb is: the heavy cells of the divider's line. */
function lineThumb() {
  const x = divider()
  const rows: number[] = []
  for (let y = 1; y < app.screen().length - 2; y++) {
    if (app.cell(x, y).text === "┃") {
      rows.push(y)
    }
  }
  return rows
}
/** The pane's box on the right: its columns and rows, from its corners. Heavy in live mode. */
function paneBox() {
  const lines = app.screen()
  const from = divider() + 1
  const top = lines.findIndex((line) => "╭┏".includes(line[from] ?? " ") && !line.includes("╭ Information"))
  if (top < 0) {
    return "(no pane box)"
  }
  let to = from + 1
  while (to < (lines[top] ?? "").length && !"╮┓".includes((lines[top] ?? "")[to] ?? " ")) {
    to++
  }
  let bottom = top + 1
  while (bottom < lines.length && !"╰┗".includes((lines[bottom] ?? "")[from] ?? " ")) {
    bottom++
  }
  return `${to - from + 1}x${bottom - top + 1}`
}
/** The column before the side panel: empty, and a divider while the pointer is on it or it is dragged. */
function second() {
  return probe().divider2
}
/**
 * The rows at the first indent under this host's title line ("demo-host (n)"): its folders and
 * its "No sessions" group, up to another host's title. Each with its line's index.
 */
function hostFolders(lines: readonly string[]) {
  const found: { name: string; index: number }[] = []
  const top = lines.findIndex((line) => line.includes("demo-host ("))
  for (let index = top + 1; top >= 0 && index < lines.length; index++) {
    const line = lines[index] ?? ""
    if (line.includes(" · data ") || line.trim() === "") {
      break
    }
    // A folder's arrow (or none) in the first column, then its name: not a guide of a deeper row.
    if (/^ [▾▸ ] [^\s├└│─]/.test(line)) {
      found.push({ name: line.slice(3).trim().split(/\s{2,}/)[0] ?? "", index })
    }
  }
  return found
}
/** Where a row's name is in the tree itself, not in the lists over it. */
function treeRow(name: string) {
  const lines = app.screen()
  const edge = divider()
  for (let y = probe().tree.y; y < lines.length - 2; y++) {
    const x = (edge < 0 ? (lines[y] ?? "") : (lines[y] ?? "").slice(0, edge)).indexOf(name)
    if (x >= 0) {
      return { x, y }
    }
  }
  throw new Error(`no row ${name} in the tree`)
}
/** The tree as text, without the right side: to see that nothing in it changed. */
function tree() {
  const edge = divider()
  // A busy mark runs: every frame of it reads as the same mark here.
  return app
    .screen()
    .slice(2, -2)
    .map((line) => line.slice(0, edge < 0 ? 999 : edge).replace(/[\u2800-\u28ff]/g, "●"))
    .join("\n")
}

/** The screen at a size, for a row selected with the keys. */
async function screenAt(columns: number, rows: number, name: string, title: string) {
  app.resize(columns, rows)
  pick(name)
  await read()
  await readsDone()
  show(title)
}
// ---- Round 9, in runs of their own: the launcher badges (`--badges`) and the default look (`--look`)
if (badgeRun) {
  if (process.argv.includes("--panel")) {
    // A new process with an order file of its own: the details before the user chose anything.
    // The pane of csv-export is 110 columns wide here, the others 70.
    writeFileSync(join(scratch, "wide-%9003"), "")
    const state = () => (probe().side.columns > 0 ? "open" : "closed")
    const across = async (columns: number) => {
      const told: string[] = []
      const states = new Set<string>()
      for (const name of ["picker-rewrite", "csv-export", "scratch-notes"]) {
        pick(name)
        await read()
        await readsDone()
        states.add(state())
        told.push(`${name} (pane's box ${probe().card.columns}) ${state()}`)
      }
      if (states.size !== 1) {
        throw new Error(`check failed: at ${columns} columns the details changed with the selection: ${told.join(", ")}`)
      }
      return told.join(", ")
    }
    for (const [columns, rows] of [[190, 48], [160, 44], [150, 40], [120, 36]] as const) {
      app.resize(columns, rows)
      const told = await across(columns)
      console.log(`   with no choice made, ${columns} columns: ${told}`)
      // Since round 12b they start open only where a 70-column pane keeps its full width beside them.
      if ((state() === "open") !== columns >= 175) {
        throw new Error(`check failed: at ${columns} columns the details are ${state()}`)
      }
    }
    // After a click on the button they stay as the click left them, on every row.
    app.resize(190, 48)
    pick("picker-rewrite")
    await read()
    for (const turn of ["closes", "opens"]) {
      const line = app.screen()[probe().toolRow] ?? ""
      app.click(line.indexOf(" Details ") + 3, probe().toolRow)
      app.settle()
      console.log(`   a click on Details ${turn} them, 190 columns: ${await across(190)}`)
      if ((state() === "open") !== (turn === "opens")) {
        throw new Error(`check failed: a click on Details that ${turn} them left them ${state()}`)
      }
    }
    await saved()
    rmSync(join(scratch, "wide-%9003"), { force: true })
    rmSync(join(scratch, "none-yet.json"), { force: true })
    process.exit(0)
  }
  if (process.argv.includes("--tools")) {
    // The data as the CLI gives it today: no session names a launcher.
    apply(sample.replace(/"launcher": "[a-z0-9]+",/g, ""))
    app.settle()
  }
  if (process.argv.includes("--nerd")) {
    // With icons: a session's row, its mark, its tool's icon and its letter by their code points.
    const told: string[] = []
    for (const name of ["picker-rewrite", "csv-export"]) {
      const at = app.find(name)
      const cellsOf = at ? [app.cell(at.x - 3, at.y).text, app.cell(at.x - 2, at.y).text] : []
      told.push(`${name}: ${cellsOf.map((one) => `U+${(one.codePointAt(0) ?? 0).toString(16).toUpperCase()}`).join(" then ")} before the name, one cell each`)
    }
    console.log(told.join("; "))
    process.exit(0)
  }
  // The legend at the end of the help box names every launcher in the data with its badge.
  app.resize(120, 60)
  app.press("?")
  for (let turns = 0; turns < 4; turns++) {
    app.press("pagedown")
  }
  app.settle()
  const top = app.screen().findIndex((line) => line.includes("Launchers"))
  const found: string[] = []
  for (const line of app.screen().slice(top + 1)) {
    const name = /^\W*(\S+)\s+([a-z0-9]+)\s*$/.exec(line.replace(/[│]/g, " "))
    if (name) {
      const x = line.indexOf(name[1] ?? "")
      const y = app.screen().indexOf(line)
      found.push(`${name[2]} ${line.slice(x, line.indexOf(name[2] ?? "")).trim()} ${app.cell(x, y).fg}`)
    }
  }
  console.log(found.join(", "))
  process.exit(0)
}
if (lookRun) {
  const P = () => probe()
  const footRow = () => app.screen().length - 1
  /** Where some text is: on the whole screen, or with `inLeft` on the left side only, from row `from` on. */
  const spot = (value: string, inLeft = false, from = 0) => {
    const rows = app.screen()
    const edge = inLeft && P().divider >= 0 ? P().divider : 9999
    for (let y = from; y < rows.length; y++) {
      // The screen's lines come without the spaces at their ends.
      const x = (rows[y] ?? "").padEnd(400).slice(0, edge).indexOf(value)
      if (x >= 0) {
        return { x, y }
      }
    }
    throw new Error(`"${value}" is not on the screen`)
  }
  const treeSpot = (value: string) => spot(value, true, P().tree.y)
  /** Selects a row of the tree with the keys. */
  const choose = (name: string) => {
    app.focus("tree")
    app.press("home")
    app.settle()
    for (let tries = 0; tries < 90 && !P().selected.startsWith(name); tries++) {
      app.press("down")
      app.settle()
    }
    if (!P().selected.startsWith(name)) {
      throw new Error(`no row ${name} to choose`)
    }
  }
  /** The left side as text. */
  const leftSide = (from = 1, to = 999) =>
    app
      .screen()
      .slice(from, Math.min(to, app.screen().length - 2))
      .map((line) => line.slice(0, P().divider < 0 ? 999 : P().divider).trimEnd().replace(/[⠀-⣿]/g, "●"))
      .join("\n")
  const cellLook = (x: number, y: number) => {
    const cell = app.cell(x, y)
    return `"${cell.text}" fg ${cell.fg} bg ${cell.bg}${cell.bold ? " bold" : ""}${cell.dim ? " dim" : ""}${cell.underline ? " underlined" : ""}`
  }
  const box = (rect: { x: number; columns: number }) => (rect.columns > 0 ? `columns ${rect.x} to ${rect.x + rect.columns - 1}` : "none")
  /** The boxes of the screen, from where they were drawn. */
  const rowsOf = (rect: { y: number; rows: number; columns: number }) => (rect.columns > 0 ? `rows ${rect.y} to ${rect.y + rect.rows - 1}` : "none")
  const boxes = () =>
    `left side ${P().left.columns} columns; main box ${box(P().card)}; side column ${box(P().column)} (details ${rowsOf(P().side)}, board ${rowsOf(P().board)}, tasks ${rowsOf(P().tasks)}); neighbors: ${P().tiles.length} tiles; buttons: ${P().tools || "none"}`
  /** The cells of the screen that are part of a link: the renderer writes a link escape (OSC 8) for each run of them. */
  const links = () => {
    let found = 0
    const rows = app.screen()
    for (let y = 0; y < rows.length; y++) {
      for (let x = 0; x < (rows[y] ?? "").length; x++) {
        found += app.cell(x, y).link ? 1 : 0
      }
    }
    return found
  }
  const tileNames = () => P().tiles.map((tile) => tile.name).join(", ") || "none"
  const tilesRead = async () => {
    await until(() => app.find("reading the pane…") === null, "the tiles are read")
    await readsDone()
  }
  /** How far apart two colors are to the eye (CIE76, in Lab). */
  const lab = (color: string) => {
    const part = (at: number) => {
      const value = Number.parseInt(color.slice(at, at + 2), 16) / 255
      return value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4
    }
    const [r, g, b] = [part(1), part(3), part(5)]
    const f = (value: number) => (value > 0.008856 ? Math.cbrt(value) : 7.787 * value + 16 / 116)
    const [x, y, z] = [f((0.4124 * r + 0.3576 * g + 0.1805 * b) / 0.95047), f(0.2126 * r + 0.7152 * g + 0.0722 * b), f((0.0193 * r + 0.1192 * g + 0.9505 * b) / 1.08883)]
    return [116 * y - 16, 500 * (x - y), 200 * (y - z)]
  }
  const apart = (one: string, other: string) => Math.hypot(...lab(one).map((value, index) => value - (lab(other)[index] ?? 0)))
  const footer9 = () => (app.screen()[footRow()] ?? "").trim().replace(/ {4,}/g, "  …  ")
  /** The title row of the main box, from its corner on. */
  const titleRow = () => (app.screen()[P().toolRow] ?? "").slice(P().card.x, P().card.x + P().card.columns)
  /** The row over the main box, where a row of tabs would be. */
  const tabRow = () => (app.screen()[P().card.y - 1] ?? "").slice(P().divider + 1, P().card.x + P().card.columns).trim().replace(/ {2,}/g, " | ") || "none"
  /** Every background on the screen that is not the terminal's own, with something drawn on it. */
  const fills = () => {
    const found = new Map<string, string>()
    const rows = app.screen()
    for (let y = 0; y < rows.length; y++) {
      for (let x = 0; x < (rows[y] ?? "").length; x++) {
        const bg = String(app.cell(x, y).bg)
        if (bg !== "default" && !found.has(bg)) {
          found.set(bg, (rows[y] ?? "").slice(x).trim().split("  ")[0]?.slice(0, 16) ?? "")
        }
      }
    }
    return [...found.entries()].map(([bg, word]) => `${bg} "${word}"`).join(", ") || "none"
  }

  console.log("\n=== Part 2: what rounds 9 to 11 added, in the one look")
  for (const [columns, rows, shownRows] of [[340, 95, 30], [190, 48, 48], [120, 36, 36], [80, 28, 28]] as const) {
    for (const [name, kind] of [["picker-rewrite", "a session"], ["builder.core", "a role"], ["Orchard", "a team's folder"]] as const) {
      app.resize(columns, rows)
      choose(name)
      await read()
      await until(() => app.find("Reading the board…") === null, "the board")
      await tilesRead()
      show(`R10a. ${columns}x${rows}, ${kind} (${name})${shownRows < rows ? `, its first ${kind === "a session" ? shownRows : 16} rows` : ""}`, 0, kind === "a session" ? shownRows : Math.min(shownRows, rows === 95 ? 16 : 24))
      console.log(`   ${boxes()}; tab row: ${tabRow()}`)
      console.log(`   backgrounds that are not the terminal's own: ${fills()}`)
    }
  }
  // ---- Round 11b: the four fixes
  console.log(`\n--- R11a. the four fixes`)
  app.resize(190, 48)
  choose("picker-rewrite")
  await read()
  await until(() => app.find("Reading the board…") === null, "the board")
  must(P().card.y === 2 && P().card.rows === 44 && P().peek.rows === 42, `the pane's box runs the full height of the content zone, rows ${P().card.y} to ${P().card.y + P().card.rows - 1} of the 48, for a pane of 12 rows: over its screen it shows its history ("${(app.screen()[P().peek.y] ?? "").slice(P().peek.x, P().peek.x + 16).trim()}" first)`)
  app.resize(340, 95)
  await until(() => app.find("the plan") !== null, "the board's last line in the side column")
  const sideLink = spot("the plan", false, P().board.y)
  must(links() === 0 && app.find("example.com") === null, `340x95, the board in the side column: no cell of the screen is part of a link (${links()}), the link shows as its text alone, ${cellLook(sideLink.x, sideLink.y)}, and its address is not on the screen`)
  app.resize(190, 48)
  choose("builder.core")
  await until(() => app.find("the plan") !== null, "the board in the main box")
  const mainLink = spot("the plan", false, 2)
  must(links() === 0 && app.find("example.com") === null && !app.screen().join("\n").includes("]8;;"), `a role's board in the main box: no cell is part of a link (${links()}) and no "]8;;" is in the text: "${(app.screen()[mainLink.y] ?? "").slice(P().card.x + 2, P().card.x + 60).trim()}", ${cellLook(mainLink.x, mainLink.y)}`)
  const nearest: string[] = []
  let least = 999
  for (const color of P().badgeColors) {
    let near = 999
    for (const status of P().statusColors) {
      near = Math.min(near, apart(color, status))
    }
    least = Math.min(least, near)
    nearest.push(`${color} ${Math.round(near)}`)
  }
  const fromYellow = Math.min(...P().badgeColors.map((color) => apart(color, "#e3b341")))
  must(P().badgeColors.length === 8 && least >= 34 && fromYellow >= 60, `the eight badge colors, each with its distance in Lab from the nearest status color: ${nearest.join(", ")}. The nearest to the yellow of "waiting" is ${Math.round(fromYellow)} away (the orange was 30 and the tan 31)`)
  must(!P().badgeColors.includes("#f0883e") && !P().badgeColors.includes("#d4a373"), `the orange #f0883e and the tan #d4a373 are gone`)
  // A badge is drawn on the selected row's fill too: it must stay readable there.
  const light = (color: string) => {
    const part = (at: number) => {
      const value = Number.parseInt(color.slice(at, at + 2), 16) / 255
      return value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4
    }
    return 0.2126 * part(1) + 0.7152 * part(3) + 0.0722 * part(5)
  }
  const onBar = P().badgeColors.map((color) => (Math.max(light(color), light("#1f4b8f")) + 0.05) / (Math.min(light(color), light("#1f4b8f")) + 0.05))
  must(Math.min(...onBar) >= 3, `each badge color on the selected row's fill #1f4b8f, as a contrast ratio: ${onBar.map((ratio) => ratio.toFixed(1)).join(", ")}`)
  console.log(`   the details stay as they are when the selection moves between panes of different widths:`)
  console.log(execFileSync(process.execPath, [join(here, "check.ts"), "--badges", "--panel"], { encoding: "utf8" }).trimEnd())

  // ---- Round 11b: the side column
  console.log(`\n--- R11b. the side column: the details as tall as what they say, then the board and the tasks`)
  app.resize(340, 95)
  choose("picker-rewrite")
  await read()
  await until(() => app.find("Reading the board…") === null && P().tasks.columns > 0, "the board and the tasks")
  await tilesRead()
  console.log(`   340x95, a session with a role: ${boxes()}`)
  const titleOf = (rect: { x: number; y: number; columns: number }) => (app.screen()[rect.y] ?? "").slice(rect.x, rect.x + rect.columns).replace(/─{6,}/, "─ … ─")
  must(P().side.rows === P().details + 2 && P().side.rows < 91, `the details box is as tall as its content: ${P().details} lines and the border, ${P().side.rows} rows of the 91 (${titleOf(P().side)})`)
  must(P().board.columns > 0 && P().board.x === P().side.x && P().board.y === P().side.y + P().side.rows, `the board of its role is under it, in the same column: ${titleOf(P().board)}, ${rowsOf(P().board)}`)
  must(P().tasks.y === P().board.y + P().board.rows && P().tasks.y + P().tasks.rows === 93, `the tasks of its team are under the board and take the rest of the column: ${titleOf(P().tasks)}, ${rowsOf(P().tasks)}, first line "${(app.screen()[P().tasks.y + 1] ?? "").slice(P().tasks.x + 2, P().tasks.x + P().tasks.columns - 2).trim()}"`)
  // Round 12b: the tasks are read once for a selection, not at every refresh of the data.
  const taskCalls = () => lines(sunLog).filter((line) => line.includes(" tasks")).length
  const calls0 = taskCalls()
  for (let turns = 0; turns < 3; turns++) {
    load()
    await until(() => app.find("Reading the board…") === null, "the data and the board")
    await readsDone()
  }
  const calls1 = taskCalls()
  app.press("ctrl+r")
  await until(() => taskCalls() > calls1, "the tasks after ctrl+r")
  await readsDone()
  const calls2 = taskCalls()
  must(calls1 === calls0 && calls2 === calls1 + 1, `three refreshes of the data ran \`sunstack tasks\` ${calls1 - calls0} times; ctrl+r, a refresh the user asked for, ran it ${calls2 - calls1} time`)
  app.resize(340, 20)
  app.settle()
  const firstBoard = (app.screen()[P().board.y + 1] ?? "").slice(P().board.x, P().board.x + P().board.columns).trim()
  app.wheel(P().board.x + 10, P().board.y + 2, "down")
  app.settle()
  const nextBoard = (app.screen()[P().board.y + 1] ?? "").slice(P().board.x, P().board.x + P().board.columns).trim()
  must(firstBoard !== nextBoard, `on a screen of 20 rows the board is longer than its box, and the wheel over it scrolls it: its first line went from "${firstBoard}" to "${nextBoard}"`)
  app.resize(340, 95)
  const lantern = spot("schema-migration", true)
  app.click(lantern.x + 2, lantern.y)
  await read()
  await until(() => app.find("Reading the board…") === null, "the board")
  await readsDone()
  must(P().board.columns > 0 && P().tasks.columns === 0 && P().board.y + P().board.rows === 93, `a session whose team has no open tasks (schema-migration, Lantern): no Tasks box, and the board is the last box and takes the rest: ${boxes()}`)
  choose("scratch-notes")
  await read()
  await readsDone()
  must(P().side.rows === P().details + 2 && P().board.columns === 0 && P().tasks.columns === 0, `a free session (scratch-notes): the column holds only the details, ${rowsOf(P().side)}, and under them it is empty: "${(app.screen()[P().side.y + P().side.rows + 2] ?? "").slice(P().side.x, P().side.x + P().side.columns).trim()}"`)
  for (const name of ["builder.core", "Orchard"]) {
    choose(name)
    await until(() => app.find("Reading the board…") === null, "the board")
    must(P().side.rows === P().details + 2 && P().board.columns === 0, `${name}, whose board is in the main box: the column holds only the details, ${rowsOf(P().side)}`)
  }

  // ---- Round 11b: the neighbors
  console.log(`\n--- R11c. the neighbors: other sessions' panes as tiles, in the columns the boxes leave`)
  choose("picker-rewrite")
  await read()
  await tilesRead()
  const spare11 = 339 - (P().column.x + P().column.columns + 1)
  console.log(`   340x95, picker-rewrite: ${spare11} columns are spare right of the side column`)
  show("       its first 30 rows", 0, 30)
  // Since round 14 the main box is 102 columns here by default: two columns of tiles.
  must(P().tiles.length === 7 && tileNames() === "csv-export, flaky-test, release-plan, scratch-notes, tui-proto, schema-migration, kite-experiments" && app.find("Neighbors (7)") !== null, `the tiles: the other sessions of its folder that have a pane here, then those of "Active", and never the selected one: ${tileNames()}`)
  must(links() === 0 && !app.screen().join("\n").includes("]8;;") && app.find("(a link)") !== null, `the stand-in panes print a link escape around "(a link)": with the tiles on the screen no cell is part of a link (${links()}) and no "]8;;" is in the text`)
  must(P().tiles.every((tile) => tile.columns >= 60 && tile.rows >= 20), `each is at least 60 columns by 20 rows: ${P().tiles.map((tile) => `${tile.name} ${tile.columns}x${tile.rows} at ${tile.x},${tile.y}`).join("; ")}`)
  const tile0 = P().tiles[0] ?? { name: "", x: 0, y: 0, columns: 0, rows: 0 }
  console.log(`   a tile's title, as the main pane's: "${(app.screen()[tile0.y] ?? "").slice(tile0.x, tile0.x + 40)}", its badge ${cellLook(tile0.x + 4, tile0.y)}, its last row with text "${(app.screen()[tile0.y + tile0.rows - 2] ?? "").slice(tile0.x + 2, tile0.x + 30).trim()}"`)
  must(app.find(">> END") !== null && (app.screen()[tile0.y + 16] ?? "").slice(tile0.x, tile0.x + tile0.columns).endsWith("│"), `a row of a pane is cut to its tile, not wrapped`)
  // The rate: each tile is read again every two seconds, while it is on the screen.
  let tileReads = count(tileLog)
  for (let turns = 0; turns < 23; turns++) {
    tick()
    await wait(100)
  }
  must(count(tileLog) - tileReads >= 7 && count(tileLog) - tileReads <= 14, `in 2.3 seconds of the timer's turns, every 100 ms, the 7 tiles were read ${count(tileLog) - tileReads} times: once each every two seconds`)
  printed("   a tile's read", lines(tileLog).slice(-1))
  // The pointer over a tile, then a click on it.
  const tile2 = P().tiles[2] ?? tile0
  const rim = cellLook(tile2.x, tile2.y)
  hoverAt(tile2.x + 20, tile2.y + 5)
  app.settle()
  must(cellLook(tile2.x, tile2.y) !== rim, `the pointer over the tile of ${tile2.name}: its border goes from ${rim} to ${cellLook(tile2.x, tile2.y)}`)
  const sent11 = count(tmuxLog)
  app.click(tile2.x + 20, tile2.y + 5)
  await read()
  await tilesRead()
  const lit9 = treeSpot("release-plan")
  must(P().selected === "release-plan" && String(app.cell(1, lit9.y).bg) !== "default" && !P().live && count(tmuxLog) === sent11, `a click on it selects that session: the selection is on ${P().selected}, its row in the tree is highlighted (${app.cell(1, lit9.y).bg}), live mode is off, and tmux got no call but reads (${count(tmuxLog) - sent11} more)`)
  must(!tileNames().includes("release-plan") && tileNames().includes("picker-rewrite"), `its tiles now: ${tileNames()}`)
  // Keys with the pointer on a tile go nowhere.
  hoverAt(tile0.x + 20, tile0.y + 5)
  app.type("y1")
  await observe(300)
  must(count(tmuxLog) === sent11, `"y" and "1" typed with the pointer on a tile: tmux got ${count(tmuxLog) - sent11} calls`)
  app.press("escape")
  app.focus("tree")
  for (const [name, kind] of [["scratch-notes", "a free session"], ["builder.core", "a role"], ["Orchard", "a team's folder"]] as const) {
    choose(name)
    await read()
    await tilesRead()
    must(P().tiles.length > 0, `${kind} (${name}): ${boxes()}; tiles: ${tileNames()}`)
  }

  // ---- Round 12: the tiles keep their place after a click
  console.log(`\n--- R12. the tiles keep their slots: a click on one is a swap`)
  // A wider screen, for eight slots: 340 columns hold four since round 13.
  app.resize(420, 95)
  choose("picker-rewrite")
  await read()
  await tilesRead()
  const slots = () => P().tiles.map((tile) => tile.name)
  const first12 = slots()
  console.log(`   420x95, picker-rewrite selected, the slots: ${first12.join(", ")}`)
  // A tile of another folder: there a list built again for the new selection would differ.
  const slot12 = P().tiles[5] ?? tile0
  app.click(slot12.x + 20, slot12.y + 5)
  await read()
  await tilesRead()
  const after12 = slots()
  const moved12 = first12.map((name, index) => (after12[index] === name ? "" : `slot ${index} ${name} → ${after12[index]}`)).filter(Boolean)
  must(P().selected === first12[5] && after12.length === first12.length && moved12.length === 1 && after12[5] === "picker-rewrite", `a click on slot 5 (${first12[5]}, of another folder) selects it, and only that slot changed: ${moved12.join("; ") || "none"}. The slots now: ${after12.join(", ")}`)
  const again12 = P().tiles[5] ?? tile0
  must(again12.x === slot12.x && again12.y === slot12.y, `slot 5 is where it was, at ${again12.x},${again12.y} (the stand-in panes are all as wide, so the main box keeps its width)`)
  app.click(again12.x + 20, again12.y + 5)
  await read()
  await tilesRead()
  must(P().selected === "picker-rewrite" && slots().join(", ") === first12.join(", "), `a second click on the same slot returns to the first session: the selection is on ${P().selected}, the slots ${slots().join(", ")}`)
  // A data refresh where the order of "Active" changes: kite-experiments now needs the user and
  // schema-migration works. The slots stay as they are.
  const refreshed = JSON.parse(sample) as unknown
  const statusOf: Record<string, string> = { "%9005": "busy", "%9007": "blocked" }
  const setStatus = (value: unknown) => {
    if (Array.isArray(value)) {
      value.forEach(setStatus)
    } else if (value && typeof value === "object") {
      const one = value as Record<string, unknown>
      const to = typeof one.pane === "string" ? statusOf[one.pane] : undefined
      if (to && typeof one.status === "string") {
        one.status = to
        delete statusOf[one.pane as string]
      }
      Object.values(one).forEach(setStatus)
    }
  }
  setStatus(refreshed)
  if (Object.keys(statusOf).length > 0) {
    throw new Error(`the sample has no session in pane ${Object.keys(statusOf).join(", ")}`)
  }
  const reordered = JSON.stringify(refreshed)
  const slot2 = P().tiles[2] ?? tile0
  app.click(slot2.x + 20, slot2.y + 5)
  await read()
  await tilesRead()
  const swapped12 = slots()
  apply(reordered)
  redraw()
  app.settle()
  await tilesRead()
  must(P().selected === first12[2] && slots().join(", ") === swapped12.join(", "), `after a swap, a data refresh keeps every slot: ${slots().join(", ")}`)
  // A selection from the tree builds the list again, in the order of the refreshed data.
  const sent12 = treeSpot("picker-rewrite")
  app.click(sent12.x + 6, sent12.y)
  await read()
  await tilesRead()
  const fresh12 = slots()
  must(P().selected === "picker-rewrite" && fresh12.join(", ") !== first12.join(", ") && fresh12.indexOf("kite-experiments") < fresh12.indexOf("schema-migration"), `a click in the tree on picker-rewrite builds the list again from scratch, its folder first, then "Active" as it is now: ${fresh12.join(", ")}`)
  apply(sample)
  redraw()
  app.settle()
  choose("picker-rewrite")
  await read()
  await tilesRead()
  must(slots().join(", ") === first12.join(", "), `with the data as before, a key in the tree builds it again: ${slots().join(", ")}`)
  // Fewer slots: the first ones stay and the end is dropped.
  app.resize(420, 50)
  await tilesRead()
  const few12 = slots()
  must(few12.length > 0 && few12.length < first12.length && few12.join(", ") === first12.slice(0, few12.length).join(", "), `420x50: ${few12.length} slots, the first ${few12.length} of before: ${few12.join(", ")}`)
  // A tile whose pane tmux no longer has, while the data still lists it: one dim line.
  writeFileSync(join(scratch, "gone-%9003"), "")
  for (let turns = 0; turns < 30 && app.find("pane closed") === null; turns++) {
    tick()
    await wait(100)
    app.settle()
  }
  const closed12 = app.find("pane closed")
  const closedTile = P().tiles.find((tile) => closed12 !== null && closed12.x >= tile.x && closed12.x < tile.x + tile.columns && closed12.y >= tile.y && closed12.y < tile.y + tile.rows)
  must(closed12 !== null && closedTile?.name === "csv-export" && String(app.cell(closed12.x, closed12.y).fg) === "#6e7681" && (app.screen()[closed12.y + 1] ?? "").slice(closedTile.x + 1, closedTile.x + closedTile.columns - 1).trim() === "", `tmux no longer has csv-export's pane: its tile shows one dim line, "pane closed" in ${closed12 ? app.cell(closed12.x, closed12.y).fg : "?"}, and nothing under it`)
  rmSync(join(scratch, "gone-%9003"))
  // A session that is gone leaves its slot to the next candidate not shown. Since round 17 a session
  // with no pane keeps a tile (its conversation), so it leaves the data here.
  const noCsv = JSON.parse(sample) as { teams: { agents?: { sessions?: { pane?: string }[] }[] }[] }
  for (const team of noCsv.teams) {
    for (const agent of team.agents ?? []) {
      agent.sessions = (agent.sessions ?? []).filter((one) => one.pane !== "%9003")
    }
  }
  apply(JSON.stringify(noCsv))
  redraw()
  app.settle()
  await tilesRead()
  const gone12 = slots()
  must(gone12[0] === first12[few12.length] && gone12.slice(1).join(", ") === few12.slice(1).join(", "), `csv-export's pane is gone: its slot 0 now holds ${gone12[0]}, the next candidate not shown, and the others stay: ${gone12.join(", ")}`)
  apply(sample)
  redraw()
  app.settle()
  app.resize(340, 95)
  app.settle()

  // ---- Round 12b: which project each pane belongs to
  console.log(`\n--- R12b. each pane's title starts with its project, in the project's color`)
  app.resize(420, 95)
  choose("picker-rewrite")
  await read()
  await tilesRead()
  const activeOrder = () => {
    const rows = app.screen()
    const top = rows.findIndex((line) => line.slice(0, P().divider).includes("Active ("))
    const end = P().tree.y
    return rows.slice(top + 1, end).map((line) => (line.slice(4, P().divider).trim().split(/\s{2,}/)[0] ?? "").replace(/^\S+ /, "")).filter((name) => name !== "").join(", ")
  }
  const projectOfName: Record<string, string> = { "csv-export": "Orchard", "flaky-test": "Orchard", "release-plan": "Orchard", "scratch-notes": "Orchard", "tui-proto": "Orchard", "schema-migration": "Lantern", "kite-experiments": "kite", "picker-rewrite": "Orchard" }
  // A title's text after the status mark and the launcher's badge, and the color of its first cell.
  const titleAfter = (rect: { x: number; y: number; columns: number }) => {
    const line = (app.screen()[rect.y] ?? "").slice(rect.x + 2, rect.x + rect.columns)
    const words = line.split(" ")
    const lead = (words[0] ?? "").length + 1 + (words[1] ?? "").length + 1
    return { text: line.slice(lead), fg: String(app.cell(rect.x + 2 + lead, rect.y).fg), bold: app.cell(rect.x + 2 + lead, rect.y).bold }
  }
  const told12: string[] = []
  let starts = true
  for (const tile of P().tiles) {
    const after = titleAfter(tile)
    starts = starts && after.text.startsWith(`${projectOfName[tile.name] ?? "?"} › `) && after.bold
    told12.push(`"${after.text.split(" · ")[0]}" (${after.fg})`)
  }
  const main12 = titleAfter(P().card)
  starts = starts && main12.text.startsWith("Orchard › builder.core › ")
  must(P().tiles.length === 7 && starts, `the main box's title, after its mark and badge: "${main12.text.split(" ─")[0]}" (${main12.fg}); the tiles': ${told12.join("; ")}`)
  const colorOf = (name: string) => titleAfter(P().tiles.find((tile) => tile.name === name) ?? P().card).fg
  must(colorOf("csv-export") === colorOf("tui-proto") && colorOf("csv-export") === main12.fg && new Set([colorOf("csv-export"), colorOf("schema-migration"), colorOf("kite-experiments")]).size === 3, `two sessions of one project share a color (Orchard: csv-export ${colorOf("csv-export")}, tui-proto ${colorOf("tui-proto")}, the main box ${main12.fg}), and three projects have three (Lantern ${colorOf("schema-migration")}, kite ${colorOf("kite-experiments")})`)
  const lanternRow = spot("schema-migration", true)
  const lanternWord = spot("Lantern", true, lanternRow.y)
  const orchardWord = spot("Orchard", true, spot("tui-proto", true).y)
  must(lanternWord.y === lanternRow.y && String(app.cell(lanternWord.x, lanternWord.y).fg) === colorOf("schema-migration") && String(app.cell(orchardWord.x, orchardWord.y).fg) === colorOf("csv-export"), `the "Active" rows name the project in the same color: "${(app.screen()[lanternRow.y] ?? "").slice(0, P().divider).trim()}", Lantern in ${app.cell(lanternWord.x, lanternWord.y).fg}; tui-proto's Orchard in ${app.cell(orchardWord.x, orchardWord.y).fg}`)
  const sorted12 = P().projectColors.map((color) => {
    let near = 999
    for (const other of [...P().statusColors, ...P().badgeColors, ...P().projectColors.filter((one) => one !== color)]) {
      near = Math.min(near, apart(color, other))
    }
    const onDark = (Math.max(light(color), light("#0d1117")) + 0.05) / (Math.min(light(color), light("#0d1117")) + 0.05)
    return { color, near, onDark }
  })
  must(sorted12.every((one) => one.near >= 28 && one.onDark >= 4.5), `the project colors, each with its nearest status, badge or project color in Lab and its contrast on #0d1117: ${sorted12.map((one) => `${one.color} ${Math.round(one.near)} ${one.onDark.toFixed(1)}:1`).join(", ")}`)
  const statusNames = ["busy", "waiting", "blocked", "idle", "not seen"]
  console.log(`   each project color's distance in Lab from each status color (busy, waiting, blocked, idle, not seen): ${P().projectColors.map((color) => `${color} ${P().statusColors.map((status) => Math.round(apart(color, status))).join("/")}`).join("; ")}. Round 11b's rejected orange and tan were 30 and 31 from waiting (${statusNames[1]})`)
  const nightly = spot("nightly-import", true)
  app.click(nightly.x + 2, nightly.y)
  app.settle()
  // No pane here, so no status mark: the badge, then the host and the project.
  const remote12 = (app.screen()[P().card.y] ?? "").slice(P().card.x + 2, P().card.x + P().card.columns)
  const quarry = remote12.indexOf("Quarry")
  must(/^\S+ studio-mini › Quarry › builder\.data › nightly-import/.test(remote12) && String(app.cell(P().card.x + 2 + quarry, P().card.y).fg) !== String(app.cell(P().card.x + 4, P().card.y).fg), `a session on another host: its host comes first, then the project in its color (${app.cell(P().card.x + 2 + quarry, P().card.y).fg}): "${remote12.split(" ─")[0]}"`)

  // Another host's snapshot lists no session that does not run: the app asks for them with
  // sunstack sessions --host, and shows each as a closed row in its folder, with no Resume.
  const asks12 = () => lines(sunLog).filter((line) => line.includes("sunstack sessions --host studio-mini --state not_running")).length
  const asked12 = asks12()
  writeFileSync(join(scratch, "sessions-studio-mini.json"), JSON.stringify({ schema: 1, host: "studio-mini", sessions: [{ id: "s-quarry-old", tool: "codex", host: "studio-mini", folder: "/Users/demo/quarry", state: "not_running", last_active: "2026-12-08T18:00:00Z", name: "old-export" }] }))
  advance(61_000)
  apply(sample)
  // The row is in the folder's Free Sessions group, which an earlier run may have left closed.
  const group12 = () => {
    const rows = app.screen()
    const host = rows.findIndex((line) => line.includes("studio-mini ("))
    for (let y = host < 0 ? rows.length : host; y < rows.length; y++) {
      const x = (rows[y] ?? "").slice(0, P().divider < 0 ? 999 : P().divider).indexOf("Free Sessions")
      if (x >= 0) {
        return { x, y }
      }
    }
    return null
  }
  await until(() => asks12() > asked12 && group12() !== null, "the other host's stopped session is in its folder")
  // The group is new: Quarry had no session outside its roles. Open, it shows the row by name.
  const row12 = (app.screen()[group12()?.y ?? 0] ?? "").slice(0, P().divider < 0 ? 999 : P().divider)
  const named12 = app.find("old-export") !== null
  must(asks12() > asked12 && (group12()?.y ?? 0) > nightly.y && (row12.includes("▸") || named12), `studio-mini's stopped session is asked for with sunstack sessions --host studio-mini --state not_running and listed under Quarry, in "${row12.trim()}"${named12 ? ", as old-export closed" : " (the group is folded)"}`)
  // Back to the data as it was, for the rounds below.
  rmSync(join(scratch, "sessions-studio-mini.json"))
  advance(61_000)
  apply(sample)
  await until(() => group12() === null, "the stopped session leaves with the data")
  app.click(nightly.x + 2, nightly.y)
  app.settle()

  // ---- Round 12b: the Pinned area
  // The first build of the tiles puts each project's sessions together. For schema-migration
  // (Lantern), "Active" goes Orchard, kite, Orchard, Orchard.
  app.resize(420, 95)
  const schemaRow = spot("schema-migration", true)
  app.click(schemaRow.x + 2, schemaRow.y)
  await read()
  await tilesRead()
  const grouped12 = P().tiles.map((tile) => projectOfName[tile.name] ?? (tile.name === "researcher.docs" ? "Lantern" : "?"))
  const runs = grouped12.filter((project, index) => index === 0 || project !== grouped12[index - 1])
  must(new Set(runs).size === runs.length && grouped12.indexOf("kite") > grouped12.lastIndexOf("Orchard"), `schema-migration selected: its tiles, each project together: ${P().tiles.map((tile) => `${tile.name} (${projectOfName[tile.name] ?? "Lantern"})`).join(", ")}; "Active" lists them as ${activeOrder()}`)

  console.log(`\n--- R12b. "Pinned": p, the menu, a drag, and closed sessions`)
  app.resize(190, 48)
  const pinOrder = () => {
    const file = join(scratch, "look-order.json")
    const saved = existsSync(file) ? (JSON.parse(readFileSync(file, "utf8")) as { pins?: Record<string, { name: string; role: string; folder: string; id: string; pane: string }[]> }) : {}
    return Object.values(saved.pins ?? {}).flat()
  }
  const pinnedNames = () => {
    const rows = app.screen()
    const top = rows.findIndex((line) => line.slice(0, P().divider).includes("Pinned ("))
    const found: string[] = []
    for (let y = top + 1; top >= 0 && y < rows.length && (rows[y] ?? "").slice(0, P().divider).trim() !== "" && !(rows[y] ?? "").includes("nothing pinned"); y++) {
      found.push(((rows[y] ?? "").slice(4, P().divider).trim().split(/\s{2,}/)[0] ?? "").replace(/^\S+ /, ""))
    }
    return found
  }
  const activeNames = () => {
    const rows = app.screen()
    const top = rows.findIndex((line) => line.slice(0, P().divider).includes("Active ("))
    const end = P().tree.y
    return rows.slice(top + 1, end).map((line) => (line.slice(4, P().divider).trim().split(/\s{2,}/)[0] ?? "").replace(/^\S+ /, "")).filter((name) => name !== "")
  }
  choose("csv-export")
  app.settle()
  // Since round 15 the area is always there, and says how to pin.
  // One line where it fits, else two: "or press p" is never cut off.
  const hint15 = app.find("nothing pinned: click ⚑ on a session")
  const pressP: string[] = []
  for (const [columns, rows] of [[340, 95], [190, 48], [120, 40]] as const) {
    app.resize(columns, rows)
    app.settle()
    pressP.push(`${columns}x${rows}: ${app.find("press p") !== null ? "whole" : "CUT"}, left side ${P().left.columns}`)
  }
  app.resize(190, 48)
  app.settle()
  must(pressP.every((one) => one.includes("whole")), `the hint is whole at each size: ${pressP.join("; ")}`)
  must(app.find("Pinned (0)") !== null && hint15 !== null && String(app.cell(hint15.x, hint15.y).fg) === "#6e7681", `nothing pinned: the "Pinned" area is there, with one dim line: "${(app.screen()[hint15?.y ?? 0] ?? "").slice(0, P().divider).trim()}"`)
  app.press("p")
  await saved()
  const csvRow = treeSpot("csv-export")
  const markAt = (app.screen()[csvRow.y] ?? "").indexOf("⚑")
  must(pinnedNames().join(", ") === "csv-export" && markAt > csvRow.x && pinOrder().some((pin) => pin.name === "csv-export" && pin.role === "builder.core" && pin.folder.endsWith("/work/orchard") && pin.id !== "" && pin.pane === "%9003"), `p on csv-export pins it: "Pinned" over "Active" holds ${pinnedNames().join(", ")}, its tree row has the mark (${app.cell(markAt, csvRow.y).fg}), and the order file keeps its folder, role, name, ID and pane: ${JSON.stringify(pinOrder()[0])}`)
  show("   the left side with a pin", 1, 14)
  // The ⋯ menu of a busy session: Pin.
  choose("tui-proto")
  app.settle()
  const beforeActive = activeNames()
  app.click(spot(" ⋯ ").x + 1, P().toolRow)
  app.settle()
  // The menu's item, under the title row: the toolbar has a "⚑ Pin" button too since round 15.
  const pinItem = spot(" Pin ", false, P().toolRow + 1)
  const previousOrder = join(scratch, "previous-order.json")
  const orderBefore = readFileSync(join(scratch, "look-order.json"), "utf8")
  linkSync(join(scratch, "look-order.json"), previousOrder)
  app.click(pinItem.x + 2, pinItem.y)
  await saved()
  must(readFileSync(previousOrder, "utf8") === orderBefore, "a reader of the previous order keeps the whole file")
  rmSync(previousOrder)
  must(pinnedNames().join(", ") === "csv-export, tui-proto" && beforeActive.includes("tui-proto") && !activeNames().includes("tui-proto"), `"Pin" in the ⋯ menu of tui-proto, a busy session: "Pinned" holds ${pinnedNames().join(", ")}, and "Active" no longer lists it (before: ${beforeActive.join(", ")}; now: ${activeNames().join(", ")})`)
  // A drag reorders the pins.
  const firstPin = spot("csv-export", true)
  const secondPin = spot("tui-proto", true)
  down(secondPin.x + 2, secondPin.y)
  move(secondPin.x + 2, firstPin.y)
  app.settle()
  const pinLineOn = app.cell(firstPin.x + 25, firstPin.y - 1).underline === true
  const said12 = message()
  up(secondPin.x + 2, firstPin.y)
  await saved()
  must(pinLineOn && pinnedNames().join(", ") === "tui-proto, csv-export" && pinOrder().map((pin) => pin.name).join(", ") === "tui-proto, csv-export", `tui-proto dragged onto csv-export: the line is under the title (${pinLineOn}), "${said12}"; after the release "Pinned" holds ${pinnedNames().join(", ")}, and so does the file`)
  // The neighbors: the pins come first.
  app.resize(340, 95)
  choose("picker-rewrite")
  await read()
  await tilesRead()
  must(tileNames().startsWith("tui-proto, csv-export, "), `at 340x95 the pinned sessions are the first tiles: ${tileNames()}`)
  const runningTools = P().tools
  must(!runningTools.includes("resume"), `a running session has no Resume button: ${runningTools}`)
  // A pinned session whose pane is gone: dim, "closed", and Resume runs reopen --place here.
  // The sessions that leave the data go to its "closed" list, as the CLI lists them: no pane.
  const without = (...panes: string[]) => {
    type One = { pane?: string; where?: string; status?: string; ended_at?: string }
    const data = JSON.parse(sample) as { teams: { agents?: { sessions?: One[] }[]; free?: One[] }[]; free?: { sessions?: One[] }[]; closed?: One[] }
    const closed: One[] = []
    const keep = (list: One[] | undefined) =>
      (list ?? []).filter((one) => {
        if (panes.includes(one.pane ?? "")) {
          closed.push({ ...one, pane: undefined, where: undefined, status: "closed", ended_at: "2026-12-08T18:00:00Z" })
          return false
        }
        return true
      })
    for (const team of data.teams) {
      for (const agent of team.agents ?? []) {
        agent.sessions = keep(agent.sessions)
      }
      team.free = keep(team.free)
    }
    for (const group of data.free ?? []) {
      group.sessions = keep(group.sessions)
    }
    data.closed = closed
    return JSON.stringify(data)
  }
  // Gone from the data and not in its closed list: an older CLI, or a session it does not list.
  const dropped = (...panes: string[]) => JSON.stringify({ ...(JSON.parse(without(...panes)) as object), closed: [] })
  // A pane that was closed with an undo: the session stays, and its place says until when.
  app.resize(190, 48)
  const hidden = JSON.parse(sample) as { teams: { agents?: { sessions?: object[] }[]; free?: object[] }[] }
  const hiddenUntil = "2026-12-08T18:10:00Z"
  for (const team of hidden.teams) {
    for (const list of [...(team.agents ?? []).map((agent) => agent.sessions), team.free]) {
      for (const one of list ?? []) {
        Object.assign(one, { where: "_sunstack_hidden:1.0", hidden: { kind: "closed", until: hiddenUntil, from: "orchard:1.0" } })
      }
    }
  }
  apply(JSON.stringify(hidden))
  choose("picker-rewrite")
  await read()
  must(app.screen().join("\n").includes("closed, hidden until ") && !app.screen().join("\n").includes("_sunstack_hidden"), `a hidden session's place: ${app.screen().find((line) => line.includes("hidden until"))?.trim()}`)
  writeFileSync(join(scratch, "gone-%9003"), "")
  apply(without("%9003"))
  redraw()
  app.settle()
  await until(() => app.find("closed") !== null, "the closed row")
  await readsDone()
  const closedPin = spot("csv-export", true)
  const pinLine12 = (app.screen()[closedPin.y] ?? "").slice(0, P().divider)
  must(pinnedNames().includes("csv-export") && pinLine12.trimEnd().endsWith("closed") && String(app.cell(closedPin.x, closedPin.y).fg) === "#6e7681", `csv-export left the data and its pane is gone: it stays in "Pinned", dim, "${pinLine12.trim()}" (${app.cell(closedPin.x, closedPin.y).fg})`)
  app.click(closedPin.x + 2, closedPin.y)
  app.settle()
  await readsDone()
  const closedBody = (app.screen()[P().card.y + 1] ?? "").slice(P().card.x + 2, P().card.x + P().card.columns - 1).trim()
  // Since round 17 a closed session shows its conversation under one dim line.
  must(P().selected === "csv-export" && closedBody === "closed: read-only view of its conversation" && P().tools.startsWith("resume"), `selected: the main box says "${closedBody}", and its buttons are ${P().tools}: ${titleRow()}`)
  const sun0 = count(sunLog)
  app.click(spot(" Resume ").x + 2, P().toolRow)
  app.settle()
  show("   Resume: the dialog shows the command and where it opens", 8, 30)
  must(app.find("sunstack reopen s-orchard-b2 --place here") !== null && app.find("a new pane beside the dashboard's pane") !== null && count(sunLog) === sun0, `the dialog names the command and where the session opens, and nothing ran yet (${count(sunLog) - sun0} calls)`)
  writeFileSync(join(scratch, "org-reopened.json"), sample)
  rmSync(join(scratch, "gone-%9003"))
  // A yes right after the dialog opened is taken for the second press of a double click.
  await waitForConfirm()
  /** The dialog's confirm button: on the row of its Cancel. */
  const confirmButton = () => {
    const y = app.screen().findIndex((line) => line.includes(" Cancel ") && line.includes(" Resume "))
    const line = app.screen()[y] ?? ""
    return { x: line.indexOf(" Resume ", line.indexOf(" Cancel ")), y }
  }
  const yes = confirmButton()
  app.click(yes.x + 2, yes.y)
  await until(() => lines(sunLog, sun0).some((line) => line.includes("reopen")), "the reopen")
  await until(() => P().selected === "csv-export" && app.find("This session is closed") === null && !pinnedNames().some(() => app.find("closed") !== null), "the reopened session")
  await readsDone()
  printed("   on yes, the stand-in sunstack got", lines(sunLog, sun0).filter((line) => !line.includes(" org")))
  must(lines(sunLog, sun0).some((line) => line.includes("sunstack reopen s-orchard-b2 --place here")) && P().selected === "csv-export" && !P().tools.includes("resume"), `it ran in the session's folder, the data was read again, and csv-export, running again, is selected: ${P().tools}`)
  app.press("escape")
  app.settle()
  rmSync(join(scratch, "org-reopened.json"))
  // A session that exited while its pane stays open at a shell: the row stays, the pane shows,
  // and Resume reopens it in its own pane, which the CLI checks again.
  choose("flaky-test")
  await read()
  // The pane is at a shell, in the session's folder.
  writeFileSync(join(scratch, "shell-%9009"), join(scratch, "work", "orchard"))
  const shellReads = count(join(scratch, "shell.log"))
  // The data the stand-in gives says the same, for the reloads that come after each dialog.
  writeFileSync(join(scratch, "org.json"), without("%9009"))
  apply(without("%9009"))
  redraw()
  app.settle()
  await until(() => count(join(scratch, "shell.log")) > shellReads, "the pane's command is asked")
  await readsDone()
  app.settle()
  must(P().selected === "flaky-test" && P().tools.startsWith("resume") && app.find("closed") !== null, `flaky-test left the data while tmux has its pane at a shell: the selection stays on it, its row says closed, and its buttons are ${P().tools}: ${titleRow()}`)
  // Round 14: the pane's screen as it is now, with no history over it.
  const firstRow14 = (app.screen()[P().peek.y] ?? "").slice(P().peek.x, P().peek.x + 40).trim()
  must(P().peek.rows > 0 && !firstRow14.startsWith("history line"), `its pane is shown from the top of its screen, not with the history of what ran there: the first row reads "${firstRow14}"`)
  app.click(spot(" Resume ").x + 2, P().toolRow)
  app.settle()
  const sun1 = count(sunLog)
  must(app.find("sunstack reopen s-builder-flaky --pane %9009") !== null && app.find("its own pane %9009") !== null, `the dialog: reopen in its own pane, --pane %9009`)
  await waitForConfirm()
  const yes2 = confirmButton()
  app.click(yes2.x + 2, yes2.y)
  await until(() => app.find("Resumed flaky-test") !== null, "the resume")
  must(lines(sunLog, sun1).some((line) => line.includes("reopen s-builder-flaky --pane %9009")) && app.find("needs a newer Sunstack") === null, `confirmed: the CLI ran "sunstack reopen s-builder-flaky --pane %9009" and the dialog says "Resumed flaky-test"`)
  app.press("escape")
  app.settle()
  // The data again without it: a pane the CLI finds busy is refused, and its reason is the message line.
  writeFileSync(join(scratch, "org.json"), without("%9009"))
  apply(without("%9009"))
  redraw()
  app.settle()
  await readsDone()
  writeFileSync(join(scratch, "pane-busy"), "")
  choose("flaky-test")
  app.click(spot(" Resume ").x + 2, P().toolRow)
  app.settle()
  await waitForConfirm()
  const yesBusy = confirmButton()
  app.click(yesBusy.x + 2, yesBusy.y)
  await until(() => message().includes("not at its shell"), "the refusal")
  show("   the CLI refuses a pane that runs something else: its reason is the message line", 8, 32)
  must(message() === "sunstack: error: pane %9009 is not at its shell with nothing else running (it runs vim)", `the message line: "${message()}"`)
  rmSync(join(scratch, "pane-busy"))
  app.press("escape")
  app.settle()
  // A CLI that fails and prints nothing: the exit code, not node's "Command failed".
  writeFileSync(join(scratch, "silent-reopen"), "")
  app.click(spot(" Resume ").x + 2, P().toolRow)
  app.settle()
  await waitForConfirm()
  const yes3 = confirmButton()
  app.click(yes3.x + 2, yes3.y)
  await until(() => message().includes("failed"), "the failure")
  must(message() === "sunstack reopen failed (exit 3)" && app.find("Command failed") === null, `a reopen that fails with no output: the message line says "${message()}", and the dialog's last line "${(app.screen().find((line) => line.includes("reopen failed (exit")) ?? "").replace(/[│┃]/g, "").trim()}"`)
  rmSync(join(scratch, "silent-reopen"))
  app.press("escape")
  app.settle()
  // The dialog's reload of the data, and the question to tmux it starts, end first.
  await readsDone()
  // With the next load of the data its pane is asked about again: it runs a program now, so the row goes.
  rmSync(join(scratch, "shell-%9009"))
  const asked = count(join(scratch, "shell.log"))
  // The dialog's own reload of the data may still come: the stand-in's data says the same.
  writeFileSync(join(scratch, "org.json"), without("%9009"))
  apply(without("%9009"))
  redraw()
  app.settle()
  await until(() => count(join(scratch, "shell.log")) > asked, "the pane's command is asked again")
  await readsDone()
  app.settle()
  choose("flaky-test")
  app.click(spot(" Resume ").x + 2, P().toolRow)
  app.settle()
  const placeHere = app.find("sunstack reopen s-builder-flaky --place here") !== null
  app.press("escape")
  app.settle()
  must(tree().includes("flaky-test") && placeHere, `the next load asks tmux again (${count(join(scratch, "shell.log")) - asked} time); its pane runs a program now: flaky-test stays, closed, as the data lists it, and Resume opens it in a new pane (--place here)`)
  // A session that exited with its pane gone, not pinned: its row goes.
  writeFileSync(join(scratch, "gone-%9001"), "")
  writeFileSync(join(scratch, "org.json"), without("%9009", "%9001"))
  apply(without("%9009", "%9001"))
  redraw()
  app.settle()
  await until(() => count(join(scratch, "shell.log")) > shellReads + 1, "the pane's command is asked")
  await readsDone()
  app.settle()
  must(tree().includes("release-plan") && app.find("closed") !== null, `release-plan left the data and tmux has no pane for it: the data's closed list keeps its row, closed`)
  rmSync(join(scratch, "gone-%9001"))
  // Unpin: p on a closed pin, then "Unpin" in a running one's menu.
  writeFileSync(join(scratch, "gone-%9003"), "")
  apply(without("%9003"))
  redraw()
  app.settle()
  await until(() => pinnedNames().length === 2 && app.find("closed") !== null, "csv-export closed")
  const closedAgain = spot("csv-export", true)
  app.click(closedAgain.x + 2, closedAgain.y)
  app.settle()
  app.focus("tree")
  app.press("p")
  await saved()
  must(pinnedNames().join(", ") === "tui-proto" && tree().includes("csv-export"), `p on csv-export, closed with no pane: it is unpinned, and the data's closed list keeps its row in the tree: "Pinned" holds ${pinnedNames().join(", ")}`)
  rmSync(join(scratch, "gone-%9003"))
  writeFileSync(join(scratch, "org.json"), sample)
  apply(sample)
  redraw()
  app.settle()
  choose("tui-proto")
  app.settle()
  app.click(spot(" ⋯ ").x + 1, P().toolRow)
  app.settle()
  const unpinItem = spot(" Unpin ", false, P().toolRow + 1)
  app.click(unpinItem.x + 2, unpinItem.y)
  await saved()
  must(app.find("Pinned (0)") !== null && pinOrder().length === 0 && activeNames().includes("tui-proto"), `"Unpin" in tui-proto's menu: "Pinned" is empty again, no pin in the file, and "Active" lists tui-proto again`)
  redraw()
  app.settle()

  // ---- Round 13: zones that do not move with the selected pane
  console.log(`\n--- R13. the zones depend on the screen, not on the selected pane: panes of 70, 100, 120 and 140 columns`)
  const widths13: Record<string, string> = { "%9003": "100", "%9009": "120", "%9001": "140" }
  for (const [pane13, columns] of Object.entries(widths13)) {
    writeFileSync(join(scratch, `width-${pane13}`), columns)
  }
  app.resize(340, 95)
  choose("picker-rewrite")
  await read()
  await tilesRead()
  // The main box's columns: a team's folder has a row of tabs over it, which only lowers its top.
  const zones = () => `main box columns ${P().card.x} to ${P().card.x + P().card.columns - 1}; side column at ${P().column.x}, ${P().column.columns} wide; tile grid ${P().tileGrid}`
  const inGrid = () => P().tiles.every((tile) => P().tileGrid.split("; ").includes(`${tile.x},${tile.y} ${tile.columns}x${tile.rows}`))
  const zones13 = zones()
  must(P().card.columns === 102 && P().column.columns > 0 && P().tiles.length > 0 && inGrid() && P().divider2 === P().card.x + P().card.columns, `340x95, picker-rewrite (a 70-column pane): ${zones13}; the divider after the main box is at column ${P().divider2}`)
  const pane70 = (app.screen()[P().peek.y + 3] ?? "").slice(P().peek.x, P().peek.x + P().peek.columns)
  console.log(`   its pane is narrower than the box: the rest of the box is empty, a row reads "${pane70.trimEnd()}" and then ${pane70.length - pane70.trimEnd().length} blank cells`)
  // A click on a tile: nothing moves, and the tile under the pointer is lit at once.
  const slot13 = P().tiles[1] ?? { x: 0, y: 0, columns: 0, rows: 0, name: "" }
  app.click(slot13.x + 20, slot13.y + 5)
  app.settle()
  const rects13 = () => P().tiles.map((tile) => `${tile.x},${tile.y} ${tile.columns}x${tile.rows}`).join("; ")
  must(zones() === zones13 && inGrid() && String(app.cell(slot13.x, slot13.y).fg) === "#f0f6fc", `a click on the tile of ${slot13.name}: the same zones and grid, and with no move of the pointer that tile's border is lit (${app.cell(slot13.x, slot13.y).fg}): it now shows ${P().tiles[1]?.name}`)
  const rectsBefore = rects13()
  await read()
  await tilesRead()
  must(zones() === zones13 && rects13() === rectsBefore, `once ${P().selected}'s pane (120 columns) is read: every tile's box is where it was: ${rects13()}`)
  // Every width, and the other kinds of row, selected in the tree.
  const told13: string[] = []
  let same13 = true
  for (const name of ["csv-export", "flaky-test", "release-plan", "picker-rewrite", "scratch-notes", "builder.core", "Orchard"]) {
    choose(name)
    await read()
    await tilesRead()
    const ok = zones() === zones13 && inGrid()
    same13 = same13 && ok
    told13.push(`${name}${P().peek.columns > 0 ? ` (pane ${name === "csv-export" ? 100 : name === "flaky-test" ? 120 : name === "release-plan" ? 140 : 70})` : ""} ${ok ? "same" : `MOVED: ${zones()}`}`)
  }
  must(same13, `selected in the tree, one after another: ${told13.join("; ")}`)
  choose("release-plan")
  await read()
  const wideTitle = titleRow()
  choose("csv-export")
  await read()
  must(wideTitle.includes("↔") && !titleRow().includes("↔"), `a pane wider than the box is cut, and its title has a mark: "${wideTitle.replace(/─{6,}/, "─ … ─")}"; csv-export's 100 columns fit: "${titleRow().replace(/─{6,}/, "─ … ─")}"`)
  // A free session with the details closed: its side column stays, empty, so nothing moves.
  choose("picker-rewrite")
  await read()
  app.click(spot(" Details ").x + 3, P().toolRow)
  await saved()
  choose("scratch-notes")
  await read()
  await tilesRead()
  must(zones() === zones13 && P().side.columns === 0 && P().board.columns === 0, `with the details closed, a free session: no box in the side column, which stays empty: ${zones()}`)
  show("   340x95, a free session with the details closed", 0, 12)
  choose("picker-rewrite")
  await read()
  app.click(spot(" Details ").x + 3, P().toolRow)
  await saved()
  // A session that is gone with no other to take its slot: an empty dim box, and no tile moves.
  app.resize(420, 95)
  choose("picker-rewrite")
  await read()
  await tilesRead()
  const before13 = P().tiles.map((tile) => `${tile.name} ${tile.x},${tile.y}`)
  const gone13 = P().tiles[0] ?? slot13
  // Gone from the data, and not in its closed list: its tile goes.
  apply(dropped("%9003"))
  redraw()
  app.settle()
  await tilesRead()
  const after13 = P().tiles.map((tile) => `${tile.name} ${tile.x},${tile.y}`)
  must(gone13.name === "csv-export" && !after13.some((one) => one.startsWith("csv-export")) && after13.join("; ") === before13.slice(1).join("; ") && String(app.cell(gone13.x, gone13.y).fg) === "#30363d" && (app.screen()[gone13.y + 1] ?? "").slice(gone13.x + 1, gone13.x + gone13.columns - 1).trim() === "", `420x95, csv-export's pane is gone and no other session is left for its slot: an empty dim box (${app.cell(gone13.x, gone13.y).fg}) where it was, and the others stay: ${after13.join("; ")}`)
  apply(sample)
  redraw()
  app.settle()
  for (const pane13 of Object.keys(widths13)) {
    rmSync(join(scratch, `width-${pane13}`))
  }

  // ---- Round 14: the main box's width, set by its divider
  console.log(`\n--- R14. the main box: 102 columns at first, then as wide as the user drags its divider`)
  for (const [pane14, columns] of Object.entries(widths13)) {
    writeFileSync(join(scratch, `width-${pane14}`), columns)
  }
  app.resize(340, 95)
  choose("picker-rewrite")
  await read()
  await tilesRead()
  const columns14 = () => new Set(P().tileGrid.split("; ").map((box14) => box14.split(",")[0])).size
  must(P().card.columns === 102 && columns14() === 2 && P().tiles.length === 7, `340x95 by default: the main box is ${P().card.columns} columns, and the neighbors have ${columns14()} columns of tiles: ${P().tileGrid}`)
  const handle = P().divider2
  const rest14 = `${app.cell(handle, 20).text} ${app.cell(handle, 20).fg}`
  const restLeft = `${app.cell(P().divider, 20).text} ${app.cell(P().divider, 20).fg}`
  must(rest14 === restLeft, `at rest its divider looks as the left side's: "${rest14}" and "${restLeft}"`)
  hoverAt(handle, 20)
  app.settle()
  const lit14 = `${app.cell(handle, 20).text} ${app.cell(handle, 20).fg}`
  down(handle, 20)
  move(handle - 12, 20)
  move(handle - 22, 20)
  app.settle()
  const held14 = `${app.cell(handle - 22, 20).text} ${app.cell(handle - 22, 20).fg}`
  up(handle - 22, 20)
  await saved()
  const saved14 = JSON.parse(readFileSync(join(scratch, "look-order.json"), "utf8")) as { main?: Record<string, number> }
  const narrow14 = P().card.columns
  must(narrow14 === 80 && Object.values(saved14.main ?? {})[0] === 80 && columns14() === 2, `its divider (under the pointer "${lit14}", while dragged "${held14}") dragged 22 columns left: the main box is ${narrow14} columns, the order file keeps ${JSON.stringify(saved14.main)}, and the tiles take the rest: ${P().tileGrid}`)
  // Panes of 70, 100, 120 and 140 columns after the drag: no tile moves.
  const zones14 = zones()
  const told14: string[] = []
  let same14 = true
  for (const name of ["csv-export", "flaky-test", "release-plan", "picker-rewrite"]) {
    choose(name)
    await read()
    await tilesRead()
    same14 = same14 && zones() === zones14 && inGrid()
    told14.push(`${name} ${zones() === zones14 && inGrid() ? "same" : `MOVED: ${zones()}`}`)
  }
  must(same14, `after the drag, selected one after another: ${told14.join("; ")}`)
  // The width is read from the order file at the start: a new start with that file has it.
  const host14 = Object.keys(saved14.main ?? {})[0] ?? ""
  writeFileSync(join(scratch, "look-order.json"), JSON.stringify({ main: { [host14]: 90 }, panel: true }))
  loadOrder()
  apply(sample)
  redraw()
  app.settle()
  must(P().card.columns === 90, `an order file that says 90, read as at a start: the main box is ${P().card.columns} columns`)
  // The narrowest and the widest it can be dragged to.
  down(P().divider2, 20)
  move(10, 20)
  up(10, 20)
  await saved()
  const least14 = P().card.columns
  down(P().divider2, 20)
  move(335, 20)
  up(335, 20)
  await saved()
  must(least14 === 62 && P().tiles.length > 0 && P().tileGrid.split("; ").every((box14) => Number(box14.split(" ")[1]?.split("x")[0]) >= 60), `dragged to the left edge it stops at ${least14} columns; to the right edge at ${P().card.columns}, which leaves the side column and one tile column: ${P().tileGrid}`)
  // That width on a narrower screen gives way, down to the default, so the tiles stay.
  const widest14 = P().card.columns
  const told14b: string[] = []
  for (const columns of [300, 290, 340]) {
    app.resize(columns, 95)
    app.settle()
    told14b.push(`${columns}: main box ${P().card.columns}, ${P().tiles.length} tiles`)
  }
  must(P().card.columns === widest14 && told14b[0]?.includes(" 0 tiles") === false, `the widest width on narrower screens, then 340 again: ${told14b.join("; ")}`)

  // A double click on the divider: back to 102.
  const handle14 = P().divider2
  down(handle14, 20)
  up(handle14, 20)
  down(handle14, 20)
  up(handle14, 20)
  await saved()
  must(P().card.columns === 102 && !readFileSync(join(scratch, "look-order.json"), "utf8").includes('"main"'), `a double click on it: the main box is ${P().card.columns} columns again, and the order file no longer names a width`)
  // Where the tiles start with the default width.
  let first14 = 0
  for (let columns = 240; columns <= 300 && first14 === 0; columns += 2) {
    app.resize(columns, 60)
    app.settle()
    first14 = P().tiles.length > 0 ? columns : 0
  }
  console.log(`   with the default width the tiles start at ${first14} columns (left side ${P().left.columns}, side column ${P().column.columns})`)
  app.resize(340, 95)
  app.settle()
  for (const pane14 of Object.keys(widths13)) {
    rmSync(join(scratch, `width-${pane14}`))
  }

  // ---- Round 17: sessions with no tmux pane show their conversation
  console.log(`\n--- R17. a session with no tmux pane: its conversation, read-only`)
  app.resize(190, 48)
  const orchardRoot = join(scratch, "work", "orchard")
  // Claude Code's folder for a session's transcripts, under the check's own HOME.
  const chatFile = (cwd: string, id: string) => join(scratch, ".claude", "projects", cwd.replace(/[^a-zA-Z0-9]/g, "-"), `${id}.jsonl`)
  const auditFile = chatFile(orchardRoot, "s-bg-audit")
  mkdirSync(join(auditFile, ".."), { recursive: true })
  copyFileSync(join(here, "sample-transcript.jsonl"), auditFile)
  /**
   * The data with a session of Orchard that has no pane: a CLI outside tmux, or with `background`
   * a Claude Code background session. `flaky` makes flaky-test a Claude session too.
   */
  // more.attached: the panes the data says show it through claude attach, as the CLI finds them.
  const withAudit = (tty: string, flaky = false, background = false, more: { pid?: number; twin?: boolean; tool?: string; attached?: { pane: string; where: string }[]; job?: string } = {}) => {
    const data = JSON.parse(sample) as { teams: { name: string; free?: unknown[]; agents?: { sessions?: { session_id?: string; tool: string }[] }[] }[] }
    const orchard = data.teams.find((team) => team.name === "Orchard")
    orchard?.free?.push({ tool: more.tool ?? "claude", kind: background ? "background" : "interactive", reach: background ? "background" : "next prompt", session_id: "s-bg-audit", name: "nightly-audit", cwd: orchardRoot, status: "idle", ...(tty ? { tty } : {}), ...(more.pid ? { pid: more.pid } : {}), ...(background ? { job: more.job ?? "s-bg-aud" } : {}), ...(more.attached ? { attached: more.attached } : {}), activity: { last_prompt: "Good. Watch tonight's run.", last_reply: "LAST REPLY in the data", last_active: "2026-12-08T19:20:00Z" } })
    if (more.twin) {
      // Another background session whose ID starts with the same 8 characters.
      orchard?.free?.push({ tool: "claude", kind: "background", reach: "background", session_id: "s-bg-audit-twin", job: "s-bg-twi", name: "nightly-twin", cwd: orchardRoot, status: "idle", activity: { last_prompt: "Twin prompt.", last_reply: "Twin reply.", last_active: "2026-12-08T19:10:00Z" } })
    }
    for (const agent of orchard?.agents ?? []) {
      for (const one of agent.sessions ?? []) {
        if (flaky && one.session_id === "s-builder-flaky") {
          one.tool = "claude"
        }
      }
    }
    return JSON.stringify(data)
  }
  const use17 = (raw: string) => {
    writeFileSync(join(scratch, "org.json"), raw)
    apply(raw)
    redraw()
    app.settle()
  }
  /**
   * Closes a dialog whose commands ran: Escape is taken only after its Done, and the data it reads
   * again then must be in before the next data is put in, or it would replace it.
   */
  const closeDone = async (what: string) => {
    await until(() => app.find("  Done  ") !== null, `${what}: Done`)
    await until(() => !P().loading, `${what}: the data read again`)
    app.press("escape")
    app.settle()
    must(app.find("  Done  ") === null, `${what}: after its Done and the data read again, Escape closes the dialog`)
  }
  use17(withAudit("ttys035"))
  choose("nightly-audit")
  app.settle()
  /** The main box's text, between its borders. */
  const box17 = () =>
    app
      .screen()
      .slice(P().card.y, P().card.y + P().card.rows)
      .map((line) => line.slice(P().card.x + 1, P().card.x + P().card.columns - 1).trimEnd())
  const inBox = (value: string) => box17().some((line) => line.includes(value))
  show("   nightly-audit, a CLI outside tmux, at 190x48: the main box", P().card.y, P().card.y + P().card.rows)
  const notice17 = spot("no tmux pane: runs outside tmux on ttys035, read-only view of its conversation")
  const prompt17 = spot("› Good. Watch tonight's run and tell me when it ends.")
  const reply17 = spot("LAST REPLY: I am watching the run.")
  const noticeFg = String(app.cell(notice17.x, notice17.y).fg)
  const promptFg = String(app.cell(prompt17.x + 2, prompt17.y).fg)
  const replyFg = String(app.cell(reply17.x, reply17.y).fg)
  const textRows = box17().filter((line) => line.trim() !== "" && !/^[─╰╯]+$/.test(line.trim()))
  must(app.find("A live pane is not available") === null && notice17.y === P().card.y + 1 && noticeFg === promptFg && noticeFg !== replyFg, `the notice on the first row of the box, dim (${noticeFg}), the user's prompts dim after › (${promptFg}), the replies in the normal color (${replyFg}); no yellow warning`)
  must((textRows.at(-1) ?? "").includes("upload step now.") && inBox("› FIRST PROMPT: audit the nightly export job") && inBox("The details are in the run notes and the job file.") && inBox("See the ticket."), `the whole conversation fits, newest at the bottom ("${(textRows.at(-1) ?? "").trim()}"), links as their text`)
  const hidden17 = ["THINKING", "TOOL RESULT", "REMINDER", "COMPACT SUMMARY", "SIDECHAIN", "ATTACHMENT", "/compact", "](", "LAST REPLY in the data"].filter((value) => inBox(value))
  must(hidden17.length === 0, `no thinking, tool call or result, reminder, command, compact summary, side chain, attachment or raw link, and not the data's last reply (the Details panel has that one) in the box: ${hidden17.join(", ") || "none shown"}`)
  must(!P().tools.includes("type") && !P().tools.includes("go") && !P().tools.includes("attach") && P().tools.includes("pin") && P().tools.includes("details") && P().tools.includes("more"), `its buttons: ${P().tools} (no Type, no Go to pane)`)

  console.log(`\n--- R17. read again on the 2 s timer, only when the file changed; only its last 256 KB`)
  const reads17 = P().chatReads
  advance(2100)
  tick()
  app.settle()
  const same17 = P().chatReads
  appendFileSync(auditFile, `${JSON.stringify({ type: "assistant", message: { role: "assistant", content: [{ type: "text", text: "APPENDED REPLY: the run ended at 02:41, both uploads closed." }] } })}\n`)
  tick()
  app.settle()
  const early17 = P().chatReads
  advance(2100)
  tick()
  app.settle()
  const rows17 = box17().filter((line) => line.trim() !== "" && !/^[─╰╯]+$/.test(line.trim()))
  must(same17 === reads17 && early17 === reads17 && P().chatReads === reads17 + 1 && (rows17.at(-1) ?? "").includes("both uploads closed."), `unchanged after 2 s: ${same17 - reads17} reads; a line added: not read before the 2 s are up (${early17 - reads17}), then read once (${P().chatReads - reads17}) and shown at the bottom: "${(rows17.at(-1) ?? "").trim()}"`)
  // A transcript of more than 256 KB: its start is not read.
  const pad = JSON.stringify({ type: "user", message: { role: "user", content: [{ tool_use_id: "t", type: "tool_result", content: "x".repeat(400) }] } })
  writeFileSync(auditFile, `${JSON.stringify({ type: "user", message: { role: "user", content: "OLD MARKER: a prompt from long ago" } })}\n${`${pad}\n`.repeat(700)}${readFileSync(join(here, "sample-transcript.jsonl"), "utf8")}`)
  const big17 = readFileSync(auditFile).length
  advance(2100)
  tick()
  app.settle()
  must(big17 > 300_000 && app.find("OLD MARKER") === null && inBox("LAST REPLY: I am watching the run.") && inBox("› FIRST PROMPT"), `a transcript of ${big17} bytes: the old prompt at its start is not read, the last 256 KB are`)
  copyFileSync(join(here, "sample-transcript.jsonl"), auditFile)

  console.log(`\n--- R17. scrolling back: the wheel, PageUp and PageDown, Home and End`)
  app.resize(120, 30)
  choose("nightly-audit")
  advance(2100)
  tick()
  app.settle()
  const bottom17 = inBox("upload step now.") && !inBox("FIRST PROMPT")
  app.focus("view")
  app.press("pageup")
  app.settle()
  const paged17 = P().chatBack
  app.press("home")
  app.settle()
  const top17 = inBox("› FIRST PROMPT") && !inBox("upload step now.")
  app.press("end")
  app.settle()
  const end17 = P().chatBack
  app.wheel(P().card.x + 10, P().card.y + 5, "up")
  app.settle()
  const wheel17 = P().chatBack
  // A line that comes while it is scrolled back leaves the view where it is.
  const firstRow17 = box17()[3] ?? ""
  appendFileSync(auditFile, `${JSON.stringify({ type: "assistant", message: { role: "assistant", content: [{ type: "text", text: "ANOTHER REPLY while scrolled back." }] } })}\n`)
  advance(2100)
  tick()
  app.settle()
  const kept17 = (box17()[3] ?? "") === firstRow17
  app.wheel(P().card.x + 10, P().card.y + 5, "down")
  app.wheel(P().card.x + 10, P().card.y + 5, "down")
  app.settle()
  show("   120x30, back at the end", P().card.y, P().card.y + P().card.rows)
  must(bottom17 && paged17 > 0 && top17 && end17 === 0 && wheel17 === 3 && kept17 && P().chatBack === 0 && inBox("ANOTHER REPLY while scrolled back."), `opens at the end; PageUp goes ${paged17} lines back, Home to the first prompt, End to the end; a wheel turn 3 lines back (${wheel17}); a new line leaves a scrolled view where it is (${kept17}); the wheel down returns to the end`)
  copyFileSync(join(here, "sample-transcript.jsonl"), auditFile)
  advance(2100)
  tick()
  app.settle()
  // A quiet screen: no frame for 7 seconds and the file unchanged, so it is not read again.
  const quiet17 = P().chatReads
  for (let turn = 0; turn < 4; turn++) {
    await wait(1800)
    tick()
  }
  app.settle()
  const still17 = P().chatReads
  // Scrolled back, another row, then back again: it opens at the end.
  app.focus("view")
  app.press("pageup")
  app.settle()
  const backAway = P().chatBack
  choose("csv-export")
  await read()
  choose("nightly-audit")
  app.settle()
  must(still17 === quiet17 && backAway > 0 && P().chatBack === 0 && inBox("upload step now."), `7 s with no frame, the file unchanged: ${still17 - quiet17} reads; scrolled back ${backAway} lines, csv-export shown, then nightly-audit again: at its end (${P().chatBack})`)

  console.log(`\n--- R17. what needs a pane says why: Enter, typing, the menu, a double click`)
  app.resize(190, 48)
  choose("nightly-audit")
  const why17 = "nightly-audit has no tmux pane (it runs outside tmux on ttys035)"
  app.focus("view")
  app.press("enter")
  app.settle()
  const enter17 = P().notice
  app.focus("tree")
  app.press("escape")
  app.focus("view")
  app.type("x")
  app.settle()
  const typed17 = P().notice
  must(enter17 === `${why17}: nothing can be typed into it, its conversation is read-only` && typed17 === enter17 && !P().live, `Enter on the box: "${enter17}"; a letter typed there says the same`)
  const kills17 = lines(sunLog).filter((line) => line.includes(" kill ")).length
  const audit17 = treeSpot("nightly-audit")
  rightClick(audit17.x + 2, audit17.y)
  app.settle()
  const menu17 = app.screen().map((line) => (line.match(/[›\s] ((Go to pane|Copy tmux target|Pin|Unpin|Kill session…)[^│]*?)\s*│/) ?? [])[1]).filter((one) => one)
  const startOn = app.screen().find((line) => line.includes("› Pin")) !== undefined
  app.press("up")
  app.press("enter")
  app.settle()
  const copy17 = P().notice
  rightClick(audit17.x + 2, audit17.y)
  app.settle()
  const go17 = spot("Go to pane (no tmux pane)")
  app.click(go17.x + 2, go17.y)
  app.settle()
  const goWhy = P().notice
  rightClick(audit17.x + 2, audit17.y)
  app.settle()
  const kill17 = spot("Kill session… (no tmux pane)")
  app.click(kill17.x + 2, kill17.y)
  app.settle()
  const killWhy = P().notice
  const asked17 = app.find("Cancel") !== null
  must(menu17.join(", ") === "Go to pane (no tmux pane), Copy tmux target (no tmux pane), Pin, Kill session… (no tmux pane)" && startOn, `the menu: ${menu17.join(", ")}; the keys start on Pin`)
  must(copy17 === `${why17}: there is no tmux target to copy` && goWhy === `${why17}: there is no pane to go to` && killWhy === `${why17}: sunstack kill closes a pane, so end it where it runs` && !asked17 && lines(sunLog).filter((line) => line.includes(" kill ")).length === kills17, `↑ and Enter on Copy: "${copy17}"; a click on Go to pane: "${goWhy}"; a click on Kill: "${killWhy}", no dialog, nothing run`)
  app.press("escape")
  app.click(audit17.x + 2, audit17.y)
  app.click(audit17.x + 2, audit17.y)
  app.settle()
  must(P().notice === `${why17}: there is no pane to go to`, `a double click on its row: "${P().notice}"`)
  advance(500)
  use17(withAudit(""))
  choose("nightly-audit")
  app.settle()
  must(app.find("no tmux pane: read-only view of its conversation") !== null, `with no tty in the data: "no tmux pane: read-only view of its conversation"`)

  console.log(`\n--- R17. Codex, a pane that is gone, a closed session`)
  // atlas is folded: open it and step down to its one session.
  choose("atlas")
  app.press("right")
  app.press("down")
  app.settle()
  const atlasName = P().selected
  const atlas17 = box17().filter((line) => line.trim()).slice(1, 3).map((line) => line.trim())
  writeFileSync(join(scratch, "gone-%9009"), "")
  choose("flaky-test")
  await read()
  const flaky17 = box17().filter((line) => line.trim()).slice(1, 6).map((line) => line.trim())
  must(atlasName === "atlas-cleanup" && atlas17[0] === "no tmux pane: read-only view of its conversation" && atlas17[1] === "No conversation is recorded.", `atlas-cleanup, Codex, no pane, no activity: ${atlas17.join(" / ")}`)
  must((flaky17[0] ?? "").startsWith("its pane %9009 cannot be read") && flaky17[1] === "the last prompt and reply" && flaky17[2] === "› Find why the import test fails one run in ten." && flaky17[3] === "The test shares a temp folder with another one.", `flaky-test, Codex, its pane gone: its last prompt and reply in full: ${flaky17.slice(0, 4).join(" / ")}`)
  // The same session as a Claude one, with no folder in the data: its team's folder finds its transcript.
  copyFileSync(join(here, "sample-transcript.jsonl"), chatFile(orchardRoot, "s-builder-flaky"))
  use17(withAudit("", true))
  choose("flaky-test")
  await read()
  must(inBox("its pane %9009 cannot be read") && inBox("upload step now.") && app.find("the last prompt and reply") === null, `as a Claude session: its conversation from the transcript under its team's folder`)
  rmSync(join(scratch, "gone-%9009"))
  // Pinned, then gone from the data: a closed row, with its conversation.
  choose("nightly-audit")
  app.press("p")
  use17(sample)
  choose("nightly-audit")
  app.settle()
  const closed17 = inBox("closed: read-only view of its conversation") && inBox("upload step now.")
  app.press("p")
  app.settle()
  must(closed17 && pinnedNames().length === 0, `pinned, then gone from the data: "closed: read-only view of its conversation" over its conversation; unpinned again`)

  console.log(`\n--- R17. a neighbor's tile shows the conversation of a session with no pane`)
  use17(withAudit("ttys035"))
  // The reads before the tiles first show (round 18 item 1).
  const firstReads0 = P().chatReads
  app.resize(340, 95)
  choose("picker-rewrite")
  await read()
  await tilesRead()
  const firstFrom = P().chatReads - firstReads0
  // The transcript was put back as it was: the tile has it after the next read.
  advance(2100)
  tick()
  app.settle()
  const tile17 = P().tiles.find((tile) => tile.name === "nightly-audit")
  const tileText = tile17
    ? app
        .screen()
        .slice(tile17.y + 1, tile17.y + tile17.rows - 1)
        .map((line) => line.slice(tile17.x + 1, tile17.x + tile17.columns - 1).trimEnd())
        .filter((line) => line.trim())
    : []
  console.log(`   the tiles: ${tileNames()}`)
  printed("   nightly-audit's tile, its last lines:", tileText.slice(-4))
  must(!!tile17 && (tileText.at(-1) ?? "").includes("upload step now.") && tileText.some((line) => line.trim().startsWith("› ")) && !tileText.some((line) => line.includes("reading the pane") || line.includes("no tmux pane")), `nightly-audit has a tile with the end of its conversation`)

  console.log(`\n--- R18 item 1. a tile of a session with no pane: a dim mark in its title, its conversation, read as the main box reads it`)
  /** A tile's title and its text, between its borders. */
  const tileOf = (name: string) => {
    const one = P().tiles.find((tile) => tile.name === name)
    const title = one ? (app.screen()[one.y] ?? "").slice(one.x, one.x + one.columns) : ""
    const body = one
      ? app
          .screen()
          .slice(one.y + 1, one.y + one.rows - 1)
          .map((line) => line.slice(one.x + 1, one.x + one.columns - 1).trimEnd())
          .filter((line) => line.trim())
      : []
    return { one, title, body }
  }
  // When the tiles first showed: no more reads than tiles of sessions with no pane.
  const bareTiles = P().tiles.filter((tile) => (app.screen()[tile.y] ?? "").slice(tile.x, tile.x + tile.columns).includes("· no pane")).map((tile) => tile.name)
  must(firstFrom >= 0 && firstFrom <= bareTiles.length, `the tiles' first draw: ${firstFrom} transcript read(s), for ${bareTiles.length} tile(s) of sessions with no pane (${bareTiles.join(", ")})`)
  const audit18 = tileOf("nightly-audit")
  const noPaneAt = audit18.one ? audit18.one.x + audit18.title.indexOf(" · no pane") + 3 : -1
  const noPaneFg = audit18.one ? String(app.cell(noPaneAt, audit18.one.y).fg) : ""
  const idleAt = audit18.one ? audit18.one.x + audit18.title.indexOf(" · idle") + 3 : -1
  console.log(`   nightly-audit's tile title: "${audit18.title.replace(/─{3,}.*$/, "").trim()}", "no pane" in ${noPaneFg}`)
  must(/^╭ ○ C .*nightly-audit · idle · no pane ─/.test(audit18.title) && noPaneFg === "#8b949e" && !app.cell(noPaneAt, audit18.one?.y ?? 0).bold && app.cell(idleAt, audit18.one?.y ?? 0).bold && !audit18.body.some((line) => line.includes("no tmux pane") || line.includes("read-only view")), `its title: status mark, the tool's letter, where it is, its status, then a dim "no pane" (${noPaneFg}): "${audit18.title.replace(/─{3,}.*$/, "").trim()}"; no notice line in the tile`)
  // The reads: none while the file stays as it is, one when it changes, never more than the tiles shown.
  const bare18 = () => P().tiles.filter((tile) => ["nightly-audit", "atlas-cleanup", "flaky-test"].includes(tile.name)).length
  const tileReads0 = P().chatReads
  for (let turns = 0; turns < 23; turns++) {
    tick()
    await wait(100)
  }
  const tileReads1 = P().chatReads
  appendFileSync(auditFile, `${JSON.stringify({ type: "assistant", message: { role: "assistant", content: [{ type: "text", text: "TILE APPENDED: one more reply." }] } })}\n`)
  advance(2100)
  tick()
  app.settle()
  const tileReads2 = P().chatReads
  must(tileReads1 === tileReads0 && tileReads2 - tileReads1 === 1 && (tileOf("nightly-audit").body.at(-1) ?? "").includes("TILE APPENDED: one more reply.") && bare18() >= 1, `2.3 s of ticks with the file as it was: ${tileReads1 - tileReads0} reads; one line appended: ${tileReads2 - tileReads1} read, and the tile ends with it (${bare18()} tile(s) of sessions with no pane on the screen)`)
  // Put the transcript back as the later checks expect it.
  copyFileSync(join(here, "sample-transcript.jsonl"), auditFile)
  // With no transcript: the last prompt and reply. With neither: one dim line.
  use17(withAudit("ttys035", false, false, { tool: "codex" }))
  choose("picker-rewrite")
  await read()
  await tilesRead()
  const codex18 = tileOf("nightly-audit")
  printed("   nightly-audit as a Codex session (no transcript read): its tile", codex18.body)
  must(codex18.body.length === 2 && codex18.body[0]?.trim() === "› Good. Watch tonight's run." && codex18.body[1]?.trim() === "LAST REPLY in the data" && /^╭ ○ X /.test(codex18.title), `with no transcript: its last prompt and reply from the data, and the X of codex in its title`)
  const none18 = JSON.parse(withAudit("ttys035", false, false, { tool: "codex" })) as { teams: { name: string; free?: { name?: string; activity?: unknown }[] }[] }
  for (const team of none18.teams) {
    for (const one of team.free ?? []) {
      if (one.name === "nightly-audit") {
        delete one.activity
      }
    }
  }
  use17(JSON.stringify(none18))
  await readsDone()
  const empty18 = tileOf("nightly-audit")
  const emptyFg = empty18.one ? String(app.cell(empty18.one.x + 2, empty18.one.y + 1).fg) : ""
  must(empty18.body.length === 1 && empty18.body[0]?.trim() === "no conversation recorded" && emptyFg === "#6e7681", `with neither: one dim line, "${empty18.body[0]?.trim() ?? ""}" (${emptyFg})`)
  use17(withAudit("ttys035"))

  console.log(`\n--- R17 item 0b. a background session with no attached pane: Attach opens a view of it`)
  app.resize(190, 48)
  use17(withAudit("", false, true))
  choose("nightly-audit")
  await readsDone()
  const bgTools = P().tools
  must(inBox("no tmux pane: background session, not attached, read-only view of its conversation") && inBox("upload step now.") && bgTools.startsWith("attach") && !bgTools.includes("type") && !bgTools.includes("go"), `nightly-audit as a background session with no attached pane: that notice over its conversation; its buttons: ${bgTools}`)
  const bgWhy = "nightly-audit is a background session with no attached pane (Attach opens one)"
  app.focus("view")
  app.press("enter")
  app.settle()
  const bgEnter = P().notice
  app.focus("tree")
  const auditRow = treeSpot("nightly-audit")
  rightClick(auditRow.x + 2, auditRow.y)
  app.settle()
  const menuOf = () => app.screen().map((line) => (line.match(/[›\s] ((Attach in a pane…|Go to pane|Copy tmux target|Pin|Unpin|Kill session…|Close attached view…)[^│]*?)\s*│/) ?? [])[1]).filter((one) => one)
  const bgMenu = menuOf()
  app.press("escape")
  app.settle()
  must(bgEnter === `${bgWhy}: nothing can be typed into it, its conversation is read-only` && bgMenu.join(", ") === "Attach in a pane…, Go to pane (no tmux pane), Copy tmux target (no tmux pane), Pin, Kill session… (no tmux pane)", `Enter on the box: "${bgEnter}"; its menu: ${bgMenu.join(", ")}`)
  /** The confirm button of the dialog that is open: on the row of its Cancel. */
  const confirmOn = (label: string) => {
    const y = app.screen().findIndex((line) => line.includes(" Cancel ") && line.includes(` ${label} `))
    const line = app.screen()[y] ?? ""
    return { x: line.indexOf(` ${label} `, line.indexOf(" Cancel ")), y }
  }
  const tmux0 = count(tmuxLog)
  app.click(spot(" Attach ").x + 2, P().toolRow)
  app.settle()
  show("   Attach: the dialog shows the command and where the view opens", 8, 30)
  const dialog0 = app.screen().join("\n")
  must(dialog0.includes("tmux split-window -h -t %9002 -c ~/work/orchard") && dialog0.includes("'claude attach s-bg-aud'") && dialog0.includes("beside pane %9002 (the dashboard's") && !dialog0.includes("paid") && count(tmuxLog) === tmux0, `the dialog names the command and where it opens, has no "paid session" line, and nothing ran yet (${count(tmuxLog) - tmux0} calls)`)
  await waitForConfirm()
  const yes0 = confirmOn("Attach")
  // The split is held running past the Escape, as a slow machine runs it: while a dialog's
  // commands run, Escape leaves it open. Left open, it would take the Enter of item 0.
  writeFileSync(join(scratch, "hold-split-window"), "")
  app.click(yes0.x + 2, yes0.y)
  await until(() => lines(tmuxLog, tmux0).some((line) => line.includes("split-window")), "the split")
  printed("   on yes, the stand-in tmux got", lines(tmuxLog, tmux0))
  must(lines(tmuxLog, tmux0).includes(`split-window -h -t %9002 -c ${orchardRoot} claude attach s-bg-aud`), `it ran tmux split-window beside the dashboard's pane, in the session's folder, with the job ID (the first 8 characters of the session ID)`)
  app.press("escape")
  app.settle()
  const runningOpen = app.find("$ tmux split-window") !== null
  // The data read again after the split names the view it opened.
  const view9100 = [{ pane: "%9100", where: "orchard:1.1" }]
  writeFileSync(join(scratch, "org.json"), withAudit("", false, true, { attached: view9100 }))
  rmSync(join(scratch, "hold-split-window"))
  await until(() => app.find("  Done  ") !== null, "the split ends")
  await until(() => P().tools.includes("go"), "the data read after the split")
  app.press("escape")
  app.settle()
  must(runningOpen && app.find("$ tmux split-window") === null, `Escape while the split runs leaves the dialog open (${runningOpen}); after its Done, Escape closes it`)

  console.log(`\n--- R17 item 0. a pane that runs \`claude attach\` is the background session's pane`)
  // Since stage B the CLI finds the views (sunstack org --json, attached) and the app looks for
  // none itself: the stand-in ps must not be asked. The rules for what counts (a foreground
  // \`claude attach <id>\` and nothing else, 8 characters, an ID two sessions share) are Go's tests.
  const looks0 = count(join(scratch, "ps-ax.log"))
  use17(withAudit("", false, true, { attached: view9100 }))
  await until(() => P().tools.includes("go"), "the attached pane from the data")
  await read()
  app.settle()
  const attachedTools = P().tools
  const looked0 = count(join(scratch, "ps-ax.log")) - looks0
  show("   nightly-audit with its attached pane %9100", P().card.y, P().card.y + P().card.rows)
  must(looked0 === 0 && inBox("stand-in pane %9100") && attachedTools.startsWith("type go") && !attachedTools.includes("attach") && !inBox("read-only view"), `the data names pane %9100; no ps call (${looked0}); its picture is pane %9100's; its buttons: ${attachedTools}`)
  // At this width the Details panel wraps the line after "view".
  must(app.find("pane %9100 (attached view") !== null && app.find("of a background session)") !== null && app.find("orchard:1.1") !== null && app.find("attached views") === null, `Details: "pane %9100 (attached view of a background session)", and its tmux target orchard:1.1 in the title; no "attached views" line: %9100 is the one view`)
  app.focus("view")
  app.press("enter")
  app.settle()
  const live0 = P().live
  app.press("x")
  // A slow machine takes longer than a fixed rest to run the stand-in tmux.
  await until(() => lines(tmuxLog, tmux0).some((line) => line.includes("send-keys") && line.includes("%9100")), "the key reaches %9100")
  app.press("ctrl+]")
  app.settle()
  must(live0 && lines(tmuxLog, tmux0).some((line) => line.includes("send-keys") && line.includes("%9100")), `Enter on the box: live mode (${live0}), and a key typed goes to %9100`)
  // Enter while a pane's first read still runs (its row was just selected): live mode starts on
  // that pane, and its picture comes with the read. An ordinary session, then the attached view.
  writeFileSync(join(scratch, "hold-read"), "")
  choose("csv-export")
  app.focus("view")
  app.press("enter")
  app.settle()
  const liveCsv = P().live
  app.press("ctrl+]")
  app.settle()
  const sent0 = count(tmuxLog)
  choose("nightly-audit")
  app.focus("view")
  const readingShown = inBox("reading the pane…")
  app.press("enter")
  app.settle()
  const liveAudit = P().live
  app.press("y")
  await until(() => lines(tmuxLog, sent0).some((line) => line.includes("send-keys") && line.includes("%9100")), "the key reaches %9100 during the read")
  rmSync(join(scratch, "hold-read"))
  await read()
  const liveAfter = P().live && inBox("stand-in pane %9100")
  app.press("ctrl+]")
  app.settle()
  const typedAudit = lines(tmuxLog, sent0).some((line) => line.includes("send-keys") && line.includes("%9100"))
  must(liveCsv && readingShown && liveAudit && typedAudit && liveAfter, `Enter while the first read runs: live mode on csv-export (${liveCsv}) and on nightly-audit's view (${liveAudit}; its box said "reading the pane…": ${readingShown}); the key typed went to %9100 (${typedAudit}), and with the read the picture came, still live (${liveAfter})`)
  // A refusal for an attached view does not say it has none: its pane cannot be read here.
  writeFileSync(join(scratch, "gone-%9100"), "")
  for (let turns = 0; turns < 30 && !inBox("can't find pane"); turns++) {
    tick()
    await wait(100)
    app.settle()
  }
  app.focus("view")
  app.press("enter")
  app.settle()
  const goneWhy = P().notice
  const goneLive = P().live
  rmSync(join(scratch, "gone-%9100"))
  for (let turns = 0; turns < 30 && !inBox("stand-in pane %9100"); turns++) {
    tick()
    await wait(100)
    app.settle()
  }
  must(!goneLive && goneWhy !== "" && !goneWhy.includes("no attached pane") && inBox("stand-in pane %9100"), `Enter when the view's pane cannot be read: no live mode, and the message line says "${goneWhy}"; the picture is back once tmux has the pane`)
  app.focus("tree")
  rightClick(auditRow.x + 2, auditRow.y)
  app.settle()
  const attachedMenu = menuOf()
  must(attachedMenu.join(", ") === "Go to pane, Copy tmux target, Pin, Close attached view…", `its menu: ${attachedMenu.join(", ")}`)
  const closeItem = spot("Close attached view…")
  app.click(closeItem.x + 2, closeItem.y)
  app.settle()
  show("   Close attached view: what it closes and what keeps running", 8, 30)
  const dialog1 = app.screen().join("\n")
  must(dialog1.includes("tmux kill-pane -t %9100") && dialog1.includes("Only this view closes: the background session keeps running") && !dialog1.includes("sunstack kill") && !dialog1.includes("Kill session"), `the dialog says only the view closes, with the command tmux kill-pane -t %9100; no sunstack kill`)
  // Before the pane closes, the dashboard reads the data again. A read that fails closes nothing.
  writeFileSync(join(scratch, "org-fail"), "")
  const tmux1 = count(tmuxLog)
  await waitForConfirm()
  const yesFail = confirmOn("Close view")
  app.click(yesFail.x + 2, yesFail.y)
  await until(() => app.find("could not be read again") !== null, "the failed read")
  must(!lines(tmuxLog, tmux1).some((line) => line.includes("kill-pane")), `the data could not be read again before the yes: "skipped: the data could not be read again, so pane %9100 was not closed", and no kill-pane ran`)
  rmSync(join(scratch, "org-fail"))
  await closeDone("the failed read")
  use17(withAudit("", false, true, { attached: view9100 }))
  await until(() => P().tools.includes("go"), "the attached pane again")
  rightClick(auditRow.x + 2, auditRow.y)
  app.settle()
  const closeOnce = spot("Close attached view…")
  app.click(closeOnce.x + 2, closeOnce.y)
  app.settle()
  // Here the view has gone by the next read, so nothing closes.
  writeFileSync(join(scratch, "org.json"), withAudit("", false, true))
  await waitForConfirm()
  const yes1 = confirmOn("Close view")
  app.click(yes1.x + 2, yes1.y)
  await until(() => app.find("no longer shows this session") !== null, "the second look")
  must(!lines(tmuxLog, tmux1).some((line) => line.includes("kill-pane")), `the view went away before the yes: "skipped: pane %9100 no longer shows this session", and no kill-pane ran`)
  await closeDone("the second look")
  await until(() => P().tools.includes("attach"), "back to no attached pane")
  must(inBox("no tmux pane: background session, not attached"), `the session is back to its conversation and its Attach button: ${P().tools}`)
  // With the view there: the yes closes it.
  use17(withAudit("", false, true, { attached: view9100 }))
  await until(() => P().tools.includes("go"), "the attached pane is found again")
  rightClick(auditRow.x + 2, auditRow.y)
  app.settle()
  const closeAgain = spot("Close attached view…")
  app.click(closeAgain.x + 2, closeAgain.y)
  app.settle()
  await waitForConfirm()
  const yes2b = confirmOn("Close view")
  app.click(yes2b.x + 2, yes2b.y)
  await until(() => lines(tmuxLog, tmux1).some((line) => line.includes("kill-pane")), "the kill-pane")
  await until(() => app.find("  Done  ") !== null, "the close ends")
  const title1 = app.screen().find((line) => line.includes("Closed the attached view")) ?? ""
  printed("   on yes, the stand-in tmux got", lines(tmuxLog, tmux1).filter((line) => !line.startsWith("tmux send-keys")))
  must(lines(tmuxLog, tmux1).includes("kill-pane -t %9100") && title1 !== "" && lines(sunLog).filter((line) => line.includes(" kill ")).length === kills17, `it ran tmux kill-pane -t %9100 and no sunstack kill; the dialog: "${title1.replace(/[│╭╮─]/g, "").trim()}"`)
  await closeDone("the close")
  // A neighbor's tile: the attached pane's picture.
  app.resize(340, 95)
  choose("picker-rewrite")
  await read()
  await tilesRead()
  const tileAt0 = P().tiles.find((tile) => tile.name === "nightly-audit")
  const tile0Text = tileAt0 ? app.screen().slice(tileAt0.y + 1, tileAt0.y + tileAt0.rows - 1).map((line) => line.slice(tileAt0.x + 1, tileAt0.x + tileAt0.columns - 1)).join("\n") : ""
  must(!!tileAt0 && tile0Text.includes("stand-in pane %9100"), `nightly-audit's tile shows its attached pane %9100`)

  console.log(`\n--- R18 item 3. two attached views of one session, and an ID that two sessions share`)
  app.resize(190, 48)
  /** A box's text in one line: borders out, runs of spaces as one, so a wrapped line reads whole. */
  const flat = (rect: { x: number; y: number; columns: number; rows: number }) =>
    app
      .screen()
      .slice(rect.y, rect.y + rect.rows)
      .map((line) => line.slice(rect.x + 1, rect.x + rect.columns - 1))
      .join(" ")
      .replace(/[│╭╮╰╯─]/g, " ")
      .replace(/\s+/g, " ")
  // Two views of nightly-audit, in tmux order as the data gives them: %9108 first, so that one is
  // the session's pane.
  const views18 = [{ pane: "%9108", where: "orchard:1.8" }, ...view9100]
  use17(withAudit("", false, true, { attached: views18 }))
  choose("nightly-audit")
  await until(() => flat(P().side).includes("2 attached views"), "the two views")
  await read()
  app.settle()
  const side18 = flat(P().side)
  must(side18.includes("views 2 attached views: %9108, %9100") && side18.includes("pane %9108 (attached view of a background session)") && inBox("stand-in pane %9108"), `Details: "2 attached views: %9108, %9100"; the session's pane is %9108, the first in tmux order, and the picture is its`)
  // With two views, live mode types into the session's pane, the first view.
  app.focus("view")
  app.press("enter")
  app.settle()
  const live18 = P().live
  const sent18 = count(tmuxLog)
  app.press("z")
  await until(() => lines(tmuxLog, sent18).some((line) => line.includes("send-keys")), "the key reaches a pane")
  app.press("ctrl+]")
  app.settle()
  const keys18 = lines(tmuxLog, sent18).filter((line) => line.includes("send-keys"))
  must(live18 && keys18.length > 0 && keys18.every((line) => line.includes("%9108")), `two views: one Enter starts live mode (${live18}), and the key goes to %9108: ${keys18.join(" | ")}`)
  const audit18Row = treeSpot("nightly-audit")
  rightClick(audit18Row.x + 2, audit18Row.y)
  app.settle()
  const close18 = spot("Close attached view…")
  app.click(close18.x + 2, close18.y)
  app.settle()
  show("   Close attached view with two views: the dialog names the one it closes", 8, 30)
  // The dialog's rows that name the views: a long value wraps, so the line is matched in two parts.
  const dialog18 = app.screen().map((line) => line.replace(/[│╭╮╰╯]/g, " ").replace(/\s+/g, " ").trim()).filter((line) => line.includes("views") || line.includes("%9108") || line.includes("keep running")).join(" / ")
  const kills18 = count(tmuxLog)
  must(dialog18.includes("views 2 attached views: %9108, %9100") && dialog18.includes("Only pane %9108 closes") && dialog18.includes("tmux kill-pane -t %9108") && !lines(tmuxLog, kills18).some((line) => line.includes("kill-pane")), `the dialog: "views 2 attached views: %9108, %9100", on confirm "tmux kill-pane -t %9108", "Only pane %9108 closes: the other view and the background session keep running."; nothing ran yet`)
  // The yes: the look again finds %9108 still one of the views, and only it closes.
  await waitForConfirm()
  const yes18 = confirmOn("Close view")
  app.click(yes18.x + 2, yes18.y)
  await until(() => lines(tmuxLog, kills18).some((line) => line.includes("kill-pane")), "the kill-pane of %9108")
  const killed18 = lines(tmuxLog, kills18).filter((line) => line.includes("kill-pane"))
  await closeDone("the close of %9108")
  must(killed18.join(" | ") === "kill-pane -t %9108", `on yes, the stand-in tmux got: ${killed18.join(" | ")} (nothing for %9100)`)
  // A view whose ID two background sessions share: the CLI gives it to neither (Go's tests), so the
  // data names no view for either, and each keeps its own Attach, with its own job ID.
  use17(withAudit("", false, true, { twin: true }))
  choose("nightly-audit")
  await readsDone()
  const auditTools = P().tools
  const auditBox = inBox("no tmux pane: background session, not attached")
  choose("nightly-twin")
  await readsDone()
  const twinTools = P().tools
  app.click(spot(" Attach ").x + 2, P().toolRow)
  app.settle()
  const twinAttach = app.find("claude attach s-bg-twi") !== null
  app.press("escape")
  app.settle()
  must(auditTools.startsWith("attach") && auditBox && twinTools.startsWith("attach") && twinAttach, `neither has a pane: nightly-audit ${auditTools}, nightly-twin ${twinTools}; nightly-twin's Attach names its own job ID, s-bg-twi`)
  // No job ID in the data (an older CLI): no Attach, never a guess from the session ID.
  const noJob = JSON.parse(withAudit("", false, true)) as { teams: { name: string; free?: { job?: string }[] }[] }
  for (const one of noJob.teams.find((team) => team.name === "Orchard")?.free ?? []) {
    delete one.job
  }
  use17(JSON.stringify(noJob))
  choose("nightly-audit")
  await readsDone()
  must(!P().tools.includes("attach"), `with no job ID in the data, nightly-audit has no Attach: ${P().tools}`)
  use17(withAudit("ttys035"))
  await readsDone()

  console.log(`\n--- R18 item 2. a launcher that is not known: the tool's letter and color, "not known" once in Details`)
  /** The Launcher group of the Details panel, its lines joined with " | ". */
  const launcher18 = () => {
    const rows = app.screen().slice(P().side.y + 1, P().side.y + P().side.rows - 1).map((line) => line.slice(P().side.x + 2, P().side.x + P().side.columns - 2).trimEnd())
    const top = rows.findIndex((line) => line.startsWith("Launcher"))
    const found: string[] = []
    for (let index = top + 1; top >= 0 && index < rows.length && (rows[index] ?? "").trim() !== ""; index++) {
      found.push((rows[index] ?? "").trim().replace(/ {2,}/g, ": "))
    }
    return found.join(" | ")
  }
  // nightly-audit as a background session with a process and no launcher in the data: Sunstack did
  // not start it. The app reads no process to guess one.
  const psAsked18 = count(join(scratch, "ps.log"))
  use17(withAudit("", false, true, { pid: 7001 }))
  choose("nightly-audit")
  await until(() => launcher18().includes("not known"), "the launcher of nightly-audit")
  const row18 = treeSpot("nightly-audit")
  const pickerRow = treeSpot("picker-rewrite")
  const badge18 = app.cell(row18.x - 2, row18.y)
  const claudeBadge = app.cell(pickerRow.x - 2, pickerRow.y)
  const title18 = (app.screen()[P().card.y] ?? "").slice(P().card.x + 2, P().card.x + P().card.columns)
  // At this width the line after "in" wraps.
  const group18 = launcher18().replace(" in | the background", " in the background")
  must(badge18.text === "C" && String(badge18.fg) === String(claudeBadge.fg) && claudeBadge.text === "C", `its badge in the tree: "${badge18.text}" in ${badge18.fg}, as picker-rewrite's built-in claude (${claudeBadge.text} ${claudeBadge.fg})`)
  must(/^○ C Orchard › nightly-audit/.test(title18) && !title18.includes("launcher unknown") && !title18.includes("· claude"), `the main box's title, with its status mark back and no launcher: "${title18.replace(/─{3,}.*$/, "").trim()}"`)
  must(group18 === "name: not known | started by Claude Code in the background | tool: claude", `Details: ${group18}`)
  must(count(join(scratch, "ps.log")) === psAsked18, `the stand-in ps was not asked about nightly-audit's process`)
  // The same session as a CLI outside tmux with no process in the data, then with a tool not known.
  use17(withAudit("ttys035"))
  choose("nightly-audit")
  await readsDone()
  const cli18 = launcher18()
  const cliBadge = app.cell(treeSpot("nightly-audit").x - 2, treeSpot("nightly-audit").y).text
  use17(withAudit("ttys035", false, false, { tool: "gemini" }))
  choose("nightly-audit")
  await readsDone()
  const odd18 = app.cell(treeSpot("nightly-audit").x - 2, treeSpot("nightly-audit").y)
  must(cli18 === "name: not known | tool: claude" && cliBadge === "C" && odd18.text === "?" && String(odd18.fg) === "#8b949e", `a CLI outside tmux, no pid: "${cli18}", badge ${cliBadge}; a tool not known: "${odd18.text}" in ${odd18.fg}`)
  use17(withAudit("ttys035"))
  await readsDone()

  console.log(`\n--- Stage B. the data the CLI gives: closed sessions, a Codex conversation, the tasks as JSON`)
  app.resize(190, 48)
  // A session the data lists as closed, which this run never saw: in its folder, dim, with Resume
  // in a new pane (the data names no pane).
  const closedB = JSON.parse(withAudit("ttys035")) as { closed?: unknown[] }
  closedB.closed = [{ tool: "claude", session_id: "s-closed-export", name: "old-export", cwd: orchardRoot, status: "closed", reach: "", ended_at: "2026-12-08T17:00:00Z", activity: { last_prompt: "Export the March orders.", last_reply: "Done: 412 rows.", last_active: "2026-12-08T17:00:00Z" } }]
  use17(JSON.stringify(closedB))
  choose("old-export")
  await readsDone()
  const closedRowB = (app.screen()[treeSpot("old-export").y] ?? "").slice(0, P().divider)
  app.click(spot(" Resume ").x + 2, P().toolRow)
  app.settle()
  const resumeB = app.find("sunstack reopen s-closed-export --place here") !== null
  app.press("escape")
  app.settle()
  must(closedRowB.trimEnd().endsWith("closed") && P().tools.startsWith("resume") && resumeB && inBox("Done: 412 rows."), `old-export, in the data's closed list: "${closedRowB.trim()}", its buttons ${P().tools}, Resume runs reopen --place here, and the box shows its last prompt and reply`)
  // A lost claim has a saved destination. Never force the dashboard pane.
  const lostB = JSON.parse(JSON.stringify(closedB))
  Object.assign(lostB.closed[0], { reach: "lost", where: "desk:3.1 (work)" })
  use17(JSON.stringify(lostB))
  choose("old-export")
  await readsDone()
  app.click(spot(" Resume ").x + 2, P().toolRow)
  app.settle()
  must(app.find("previous location") !== null && app.find("sunstack reopen s-closed-export") !== null && app.find("--place here") === null, "a lost session uses its previous location")
  app.press("escape")
  app.settle()
  // A closed session that names the launcher it ran on: Resume asks for the same one.
  const launchedB = JSON.parse(JSON.stringify(closedB)) as { closed: { launcher?: string }[] }
  for (const one of launchedB.closed) {
    one.launcher = "account2"
  }
  use17(JSON.stringify(launchedB))
  choose("old-export")
  await readsDone()
  app.click(spot(" Resume ").x + 2, P().toolRow)
  app.settle()
  const withLauncherB = app.find("--launcher account2") !== null && app.find("--place here") !== null && app.find("on launcher account2") !== null
  app.press("escape")
  app.settle()
  must(withLauncherB, `its data names launcher account2: Resume runs "sunstack reopen s-closed-export --place here --launcher account2"`)
  // An agent session whose claim stands, as the CLI gives it: not seen under its agent, and in the
  // closed list with its agent. It is closed, under its role, with Resume.
  const agentB = JSON.parse(withAudit("ttys035")) as { closed?: unknown[] }
  agentB.closed = [{ tool: "claude", session_id: "s-builder-flaky", agent: "builder.core", label: "builder.core_flaky-test@demo-host", pane: "%9009", cwd: orchardRoot, status: "closed", reach: "", ended_at: "2026-12-08T18:30:00Z", activity: {} }]
  use17(JSON.stringify(agentB))
  choose("flaky-test")
  await readsDone()
  const flakyRowB = (app.screen()[treeSpot("flaky-test").y] ?? "").slice(0, P().divider)
  const flakyTools = P().tools
  must(flakyRowB.trimEnd().endsWith("closed") && flakyTools.startsWith("resume") && P().selected === "flaky-test", `flaky-test, not seen under builder.core and in the closed list: "${flakyRowB.trim()}", its buttons ${flakyTools}`)

  console.log("--- Stage B2: closed sessions by session ID")
  // Three closed sessions in one folder, as org --json lists them: two started by hand with no
  // name, and pear, which spawn --free named and started on acct2 in pane %9301 (now at its shell).
  // An open session with no name is there too. Each is a row of its own; the three called claude
  // end in their short IDs.
  const sameB = JSON.parse(withAudit("ttys035")) as { teams: { name: string; free?: unknown[] }[]; closed?: unknown[] }
  sameB.teams.find((team) => team.name === "Orchard")?.free?.push({ tool: "claude", kind: "interactive", session_id: "e2e00000-0000-4000-8000-000000ccccc3", cwd: orchardRoot, status: "idle", reach: "nudge", pane: "%9302", where: "orchard:1.2", team_root: orchardRoot, activity: {} })
  const endedB = (id: string, more: Record<string, string>) => ({ tool: "claude", session_id: id, cwd: orchardRoot, status: "closed", reach: "", ended_at: "2026-12-09T08:00:00Z", team_root: orchardRoot, activity: { last_prompt: `prompt of ${id.slice(-6)}`, last_active: "2026-12-09T08:00:00Z" }, ...more })
  sameB.closed = [
    endedB("e2e00000-0000-4000-8000-000000aaaaa1", { pane: "%9303" }),
    endedB("e2e00000-0000-4000-8000-000000bbbbb2", {}),
    endedB("e2e00000-0000-4000-8000-000000ddddd4", { name: "pear", pane: "%9301", launcher: "acct2" }),
  ]
  writeFileSync(join(scratch, "shell-%9301"), orchardRoot)
  use17(JSON.stringify(sameB))
  await readsDone()
  use17(JSON.stringify(sameB))
  const rowsB2 = ["claude ·aaaaa1", "claude ·bbbbb2", "claude ·ccccc3", "pear"].map((name) => (app.screen()[treeSpot(name).y] ?? "").slice(0, P().divider).trimEnd())
  must(rowsB2[0]!.endsWith("closed") && rowsB2[1]!.endsWith("closed") && !rowsB2[2]!.endsWith("closed") && rowsB2[3]!.endsWith("closed"), `four rows, three closed: ${rowsB2.map((row) => `"${row.trim()}"`).join(", ")}`)
  const resumedB2: string[] = []
  for (const [name, id] of [["claude ·aaaaa1", "aaaaa1"], ["claude ·bbbbb2", "bbbbb2"], ["pear", "ddddd4"]] as const) {
    choose(name)
    await readsDone()
    app.click(spot(" Resume ").x + 2, P().toolRow)
    app.settle()
    // The dialog wraps its command: its words are looked for one by one.
    const dialog = app.screen().join("\n")
    resumedB2.push(`${name}: ${dialog.includes(`000000${id}`) ? "own ID" : "WRONG ID"}${dialog.includes("--pane") && dialog.includes("%9301 --launcher") ? ", --pane %9301" : ""}${dialog.includes("--launcher acct2") ? ", --launcher acct2" : ""}${dialog.includes("--place") ? ", --place here" : ""}`)
    app.press("escape")
    app.settle()
  }
  must(resumedB2.join("; ") === "claude ·aaaaa1: own ID, --place here; claude ·bbbbb2: own ID, --place here; pear: own ID, --pane %9301, --launcher acct2", `each closed row resumes its own session: ${resumedB2.join("; ")}`)
  // Pinned one of the two closed claude rows: the pin stays on that session, not the other one
  // or the open one with the same name.
  choose("claude ·bbbbb2")
  app.press("p")
  app.settle()
  use17(JSON.stringify(sameB))
  await saved()
  const orderB2 = process.argv[process.argv.indexOf("--order") + 1] ?? orderFile
  const pinsB2 = (JSON.parse(readFileSync(orderB2, "utf8")) as { pins?: Record<string, { id: string; name: string }[]> }).pins ?? {}
  const pinnedB2 = Object.values(pinsB2).flat().filter((pin) => pin.name === "claude")
  const pinRowB2 = app.screen().slice(0, 12).join("\n")
  must(pinnedB2.length === 1 && pinnedB2[0]!.id.endsWith("bbbbb2") && pinRowB2.includes("claude ·bbbbb2") && !pinRowB2.includes("claude ·aaaaa1") && !pinRowB2.includes("claude ·ccccc3"), `the pin is on bbbbb2 alone: ${JSON.stringify(pinnedB2)}, Pinned shows it`)
  choose("claude ·bbbbb2")
  app.press("p")
  app.settle()
  rmSync(join(scratch, "shell-%9301"))
  // A Codex session with no pane: its conversation from sunstack peek --chat --json.
  const codexB = JSON.parse(withAudit("ttys035")) as { teams: { name: string; free?: unknown[] }[] }
  codexB.teams.find((team) => team.name === "Orchard")?.free?.push({ tool: "codex", kind: "interactive", reach: "next prompt", session_id: "s-codex-trainer", name: "trainer", cwd: orchardRoot, status: "idle", tty: "ttys036", activity: { last_prompt: "data prompt", last_reply: "data reply" } })
  writeFileSync(join(scratch, "chat-s-codex-trainer.json"), JSON.stringify({ schema: 1, session_id: "s-codex-trainer", tool: "codex", turns: [{ role: "user", text: "Train the model on the [new data](https://example.com/d)." }, { role: "assistant", text: "Training: epoch 3 of 10." }] }))
  const peeksB = lines(sunLog).length
  use17(JSON.stringify(codexB))
  choose("trainer")
  await until(() => inBox("Training: epoch 3 of 10."), "the Codex conversation")
  must(inBox("› Train the model on the new data.") && !inBox("data reply") && lines(sunLog, peeksB).some((line) => line.endsWith("sunstack peek s-codex-trainer --chat --json --turns 20")), `trainer, a Codex session with no pane: its turns come from "sunstack peek s-codex-trainer --chat --json --turns 20", links as their text`)
  // The tasks of a team, read as JSON.
  choose("Orchard")
  app.focus("view")
  app.press("]")
  app.settle()
  await until(() => app.find("Find why import.test fails one run in ten") !== null, "the tasks")
  must(lines(sunLog).some((line) => line.endsWith("sunstack tasks --json")) && app.find("question  pm.lead -> reviewer.core  pending") !== null, `the Tasks tab runs sunstack tasks --json and shows its rows: "question  pm.lead -> reviewer.core  pending"`)
  app.press("[")
  app.focus("tree")
  use17(withAudit("ttys035"))
  await readsDone()

  console.log(`\n--- R17. the New session dialog: a role passes no --tool until one is picked`)
  app.resize(190, 48)
  choose("pm.lead")
  app.press("N")
  app.settle()
  const role17 = P().spawn
  const roleShown = app.find("role default") !== null && app.find("the role's own, as Sunstack picks it") !== null && app.find("default here") === null
  app.press("tab")
  app.press("right")
  app.settle()
  const claude17 = P().spawn
  const listed17 = app.find("use project defaults") !== null
  app.press("left")
  app.settle()
  const back17 = P().spawn
  app.press("escape")
  must(role17 === "sunstack spawn pm.lead --place here" && roleShown && claude17 === "sunstack spawn pm.lead --tool claude --place here" && listed17 && back17 === role17, `pm.lead: "${role17}", "role default" chosen and no launcher list; claude picked: "${claude17}" with its launchers; back to role default: "${back17}"`)
  choose("Orchard")
  app.press("N")
  app.settle()
  const first17 = P().spawn
  app.press("left")
  app.settle()
  const free17 = P().spawn.replace(scratch, "…")
  app.press("right")
  app.settle()
  const again17 = P().spawn
  app.press("escape")
  app.settle()
  must(first17 === "sunstack spawn builder.core --place here" && free17 === "sunstack spawn --free --tool claude --dir …/work/orchard --place here" && again17 === first17, `Orchard: "${first17}"; to a free session, claude: "${free17}"; back to the role, its own tool again: "${again17}"`)

  console.log(`\n--- R17. the host's title line stays at the top of the tree while its rows scroll`)
  use17(sample)
  app.resize(120, 30)
  choose("csv-export")
  app.settle()
  const tree17 = () => P().tree
  const topLine = () => (app.screen()[tree17().y] ?? "").slice(0, P().divider)
  for (let turn = 0; turn < 3; turn++) {
    app.wheel(tree17().x + 4, tree17().y + 3, "down")
  }
  app.settle()
  const held17 = topLine()
  const under17 = (app.screen()[tree17().y + 1] ?? "").slice(0, P().divider).trim()
  console.log(`   the tree's first two lines: "${held17.trimEnd()}" / "${under17}"`)
  must(held17.includes("demo-host (") && ["■", "◆", "●", "all"].every((head) => held17.includes(head)), `scrolled down: the host's title and its heads ■ ◆ ● all stay on the first line`)
  // The keys up through the rows: the selection never hides under the held line.
  for (let turn = 0; turn < 12; turn++) {
    app.press("down")
  }
  const hiddenAt: string[] = []
  for (let turn = 0; turn < 30 && P().selected !== "demo-host"; turn++) {
    app.press("up")
    app.settle()
    const shownLit = lit()
    if (shownLit === "(none)" && P().selected !== "") {
      hiddenAt.push(P().selected)
    }
  }
  must(hiddenAt.length === 0 && P().selected === "demo-host", `↑ from 12 rows down to the host: the selected row is always on the screen (hidden under the title: ${hiddenAt.join(", ") || "never"})`)
  // A click on the held line acts on the host, not on the row under it.
  for (let turn = 0; turn < 3; turn++) {
    app.wheel(tree17().x + 4, tree17().y + 3, "down")
  }
  app.settle()
  app.click(tree17().x + 6, tree17().y)
  app.settle()
  const folded17 = P().selected === "demo-host" && topLine().includes("▸ demo-host")
  // Apart from the first click, or it is a double click, which unfolds nothing.
  advance(600)
  app.click(tree17().x + 6, tree17().y)
  app.settle()
  must(folded17, `a click on the held title selects demo-host and folds it, as a click on its row does`)
  // Another host's title, when its rows scroll: a short screen, so they are more than the tree shows.
  app.resize(120, 20)
  app.settle()
  for (let turn = 0; turn < 20; turn++) {
    app.wheel(tree17().x + 4, tree17().y + 3, "down")
  }
  app.settle()
  const other17 = topLine()
  console.log(`   120x20, at the end of the tree (${tree17().rows} rows): "${other17.trimEnd()}" / "${(app.screen()[tree17().y + 1] ?? "").slice(0, P().divider).trim()}"`)
  const otherUnder = (app.screen()[tree17().y + 1] ?? "").slice(0, P().divider)
  must(other17.includes("studio-mini (") && !otherUnder.includes("Quarry") && !otherUnder.includes(" (") && P().tree.rows < 6, `studio-mini's title is held over its own rows, its folder Quarry scrolled off under it`)
  writeFileSync(join(scratch, "org.json"), sample)
  apply(sample)
  redraw()
  app.settle()

  // ---- Round 16: what needs the user, and a new session from the dashboard
  console.log(`\n--- R16. the header's reminder: blocked first, n cycles`)
  app.resize(190, 48)
  choose("csv-export")
  await read()
  // The data with some statuses and times changed, each by its session ID.
  const restatus = (changes: Record<string, [string, string]>) => {
    const data = JSON.parse(sample) as { teams: { agents?: { sessions?: { session_id?: string; status: string; activity?: { last_active?: string } }[] }[] }[] }
    for (const team of data.teams) {
      for (const agent of team.agents ?? []) {
        for (const one of agent.sessions ?? []) {
          const change = changes[one.session_id ?? ""]
          if (change) {
            one.status = change[0]
            one.activity = { ...(one.activity ?? {}), last_active: change[1] }
          }
        }
      }
    }
    return JSON.stringify(data)
  }
  const header16 = () => (app.screen()[0] ?? "").trimEnd()
  const needAt = () => (app.screen()[0] ?? "").indexOf(" need")
  const mark16 = () => app.cell(needAt() - 3, 0)
  // The blocked mark of "Active", under the header (which has one too).
  const blockedFg = String(app.cell(spot("■ ", true, 2).x, spot("■ ", true, 2).y).fg)
  must(header16().includes("■ 2 need you") && String(mark16().fg) === blockedFg, `the header with one blocked and one waiting session: "${header16().replace(/\s{3,}/g, "   …   ")}", its mark ${mark16().text} in the blocked color ${String(mark16().fg)}`)
  // csv-export waits longer than schema-migration has been blocked: blocked still comes first.
  const three = restatus({ "s-orchard-b2": ["waiting", "2026-12-08T10:00:00Z"] })
  writeFileSync(join(scratch, "org.json"), three)
  apply(three)
  redraw()
  app.settle()
  const turns16: string[] = []
  app.focus("tree")
  for (let turn = 0; turn < 4; turn++) {
    app.press("n")
    app.settle()
    turns16.push(`${P().selected} (${P().notice})`)
  }
  must(turns16.join(", ") === "schema-migration (1 of 3 need you), csv-export (2 of 3 need you), release-plan (3 of 3 need you), schema-migration (1 of 3 need you)", `n four times, blocked first, then the longest wait: ${turns16.join(", ")}; "Active" keeps the longest wait first: ${activeNames().slice(0, 3).join(", ")}`)
  // A filter that hides the next one: it is cleared to show it.
  app.press("/")
  app.type("kite")
  app.press("enter")
  app.settle()
  app.press("n")
  app.settle()
  must(P().selected === "csv-export" && app.find("kite") !== null && (app.screen()[1] ?? "").includes("filter by name"), `n while the filter "kite" hides csv-export: it is selected and the filter is cleared (${P().notice})`)
  // A click on the button does the same.
  const button16 = needAt()
  app.click(button16, 0)
  app.settle()
  must(P().selected === "release-plan" && P().notice === "3 of 3 need you", `a click on the header's button: ${P().selected} (${P().notice})`)
  // Only waiting ones: the waiting mark. None: a dim line, not a button.
  const waitingOnly = restatus({ "s-lantern-api": ["idle", "2026-12-08T18:50:00Z"] })
  writeFileSync(join(scratch, "org.json"), waitingOnly)
  apply(waitingOnly)
  // Past the flash of the rise to three.
  advance(2100)
  redraw()
  app.settle()
  const waitingFg = String(app.cell(spot("◆ ", true, 2).x, spot("◆ ", true, 2).y).fg)
  must(header16().includes("◆ 1 needs you") && String(mark16().fg) === waitingFg, `with only release-plan waiting: "${(header16().match(/[■◆] \d+ needs? you/) ?? [""])[0]}", its mark in the waiting color ${String(mark16().fg)}`)
  const none16 = restatus({ "s-lantern-api": ["idle", "2026-12-08T18:50:00Z"], "s-orchard-pm": ["idle", "2026-12-08T19:05:00Z"] })
  writeFileSync(join(scratch, "org.json"), none16)
  apply(none16)
  redraw()
  app.settle()
  const quiet16 = app.find("nothing needs you")
  must(quiet16 !== null && quiet16.y === 0 && String(app.cell(quiet16.x, 0).fg) === "#6e7681" && String(app.cell(quiet16.x, 0).bg) === "default", `with nothing waiting: "nothing needs you" in the header, dim and with no face (${cellLook(quiet16?.x ?? 0, 0)})`)
  app.press("n")
  app.settle()
  must(P().notice === "nothing needs you", `n then says: "${P().notice}"`)
  // A rise in the count while it is open: the button flashes in the mark's color at once.
  writeFileSync(join(scratch, "org.json"), sample)
  apply(sample)
  redraw()
  app.settle()
  const flash16 = cellLook(needAt() - 3, 0)
  advance(2300)
  redraw()
  app.settle()
  const after16 = cellLook(needAt() - 3, 0)
  console.log(`   the count rose from 0 to 2: the button at once ${flash16}; 2.3 seconds later ${after16}`)
  if (!still) {
    must(flash16.includes(`bg ${blockedFg}`) && !after16.includes(`bg ${blockedFg}`), `the button flashes on the blocked color when the count rises, and stops after about two seconds`)
  }

  // Another host read for the first time, with a waiting session: counted, and no flash.
  const newHost = JSON.parse(sample) as { others: { host: { id: string; name: string }; teams: { agents?: { sessions?: { status: string; session_id?: string }[] }[] }[] }[] }
  const copied = JSON.parse(JSON.stringify(newHost.others[0])) as (typeof newHost.others)[number]
  copied.host = { id: "host-new", name: "new-mini" }
  for (const team of copied.teams) {
    for (const agent of team.agents ?? []) {
      for (const one of agent.sessions ?? []) {
        one.status = "waiting"
        one.session_id = `${one.session_id ?? ""}-new`
      }
    }
  }
  newHost.others.push(copied)
  advance(2200)
  writeFileSync(join(scratch, "org.json"), JSON.stringify(newHost))
  apply(JSON.stringify(newHost))
  redraw()
  app.settle()
  const firstRead16 = cellLook(needAt() - 3, 0)
  must(header16().includes("■ 3 need you") && !firstRead16.includes(`bg ${blockedFg}`), `a host read for the first time with a waiting session: "${(header16().match(/[■◆] \d+ needs? you/) ?? [""])[0]}" (all hosts), and no flash (${firstRead16})`)
  writeFileSync(join(scratch, "org.json"), sample)
  apply(sample)
  redraw()
  app.settle()

  console.log(`\n--- R16. a new session from a role row: the dialog builds the command, Cancel and Esc run nothing`)
  const spawns = () => lines(sunLog).filter((line) => / sunstack spawn /.test(line))
  const role16 = treeRow("├─▾ pm.lead")
  app.click(role16.x + 5, role16.y)
  app.settle()
  must(P().tools.startsWith("spawn"), `pm.lead's buttons: ${P().tools}; "${titleRow().replace(/─{6,}/, "─ … ─")}"`)
  app.press("N")
  app.settle()
  show("   N on pm.lead", 13, 34)
  // Round 17: a role starts with its own tool, and the command has no --tool.
  must(P().spawn === "sunstack spawn pm.lead --place here" && P().field === "name" && app.find("This starts a paid session.") !== null && app.find("near %9002 or in a matching project window") !== null, `the dialog's command: "${P().spawn}", the keys on the task label`)
  app.type("ship-notes")
  app.settle()
  must(P().spawn === "sunstack spawn pm.lead --task ship-notes --place here" && app.find("sunstack spawn pm.lead --task ship-notes") !== null, `with "ship-notes" typed: "${P().spawn}", on the screen as well`)
  app.press("escape")
  app.settle()
  must(app.find("New session in Orchard") === null && spawns().length === 0, `Esc closes it and nothing ran: ${spawns().length} spawn calls in the log`)
  // The toolbar's button opens it too; Cancel runs nothing.
  const plus16 = spot(" ＋ New session ")
  app.click(plus16.x + 3, plus16.y)
  app.settle()
  const cancel16 = spot("  Cancel  ")
  app.click(cancel16.x + 3, cancel16.y)
  app.settle()
  must(app.find("New session in Orchard") === null && spawns().length === 0, `"＋ New session" opens it, Cancel closes it, and nothing ran: ${spawns().length} spawn calls`)
  // Start session: the stand-in puts a new session in the data, and it is selected.
  const spawned = JSON.parse(sample) as { teams: { name: string; agents?: { id: string; sessions?: unknown[] }[] }[] }
  const pmLead = spawned.teams.find((team) => team.name === "Orchard")?.agents?.find((agent) => agent.id === "pm.lead")
  pmLead?.sessions?.push({ tool: "claude", session_id: "s-orchard-new", status: "idle", reach: "nudge", pane: "%9077", where: "orchard:4.0", label: "pm.lead_ship-notes@demo-host", cwd: join(scratch, "work", "orchard"), activity: { last_active: "2026-12-08T19:30:00Z" } })
  writeFileSync(join(scratch, "org-spawned.json"), JSON.stringify(spawned))
  app.press("N")
  app.type("ship-notes")
  app.press("enter")
  app.settle()
  const lit16 = P().field
  // A second Enter at once, or a held one, starts nothing: the first only reached the buttons.
  app.press("enter")
  app.press("enter")
  await observe(200)
  const held16 = spawns().length
  await until(() => P().enterReady, "Enter is accepted on the buttons")
  app.press("enter")
  // The new session comes with the data read after the spawn; the next data goes in after it.
  await until(() => P().selected === "ship-notes" && !P().loading, "the new session in the data read after the spawn")
  const ran16 = spawns().at(-1) ?? ""
  const paneEnv = lines(join(scratch, "spawn-env.log")).at(-1) ?? ""
  must(held16 === 0, `Enter twice at once after the one that reached the buttons: ${held16} spawn calls`)
  must(paneEnv === "TMUX_PANE=%9002", `sunstack spawn ran with ${paneEnv}, the pane the dialog names`)
  must(lit16 === "buttons" && ran16 === "(in ~/work/orchard) sunstack spawn pm.lead --task ship-notes --place here" && P().selected === "ship-notes" && app.find("New session in Orchard") === null, `Enter goes to the buttons, Enter on "Start session" a moment later runs: ${ran16}; the dialog is closed, the new session is selected (${P().selected}); the message line: "${P().notice}"`)
  rmSync(join(scratch, "org-spawned.json"))
  writeFileSync(join(scratch, "org.json"), sample)
  apply(sample)
  redraw()
  app.settle()

  console.log(`\n--- R16. a free session from a folder with no roles: launchers, a bad name, a failure`)
  pick("kite")
  app.press("N")
  app.settle()
  const kiteDir = join(scratch, "sandbox", "kite")
  show("   N on kite", 13, 34)
  must(P().spawn === `sunstack spawn --free --tool claude --dir ${kiteDir} --place here` && app.find("free session, with no agent") !== null, `kite, a folder with no roles: "${P().spawn.replace(scratch, "…")}"`)
  // The project choice and the explicit built-in CLI have different effects.
  app.press("down")
  app.press("down")
  app.press("down")
  app.settle()
  must(P().spawn.includes("--launcher claude"), "explicit host default passes the named launcher")
  app.press("down")
  app.press("down")
  app.press("down")
  app.settle()
  must(P().field === "launcher" && P().spawn === `sunstack spawn --free --tool claude --launcher kimi --dir ${kiteDir} --place here`, `the keys on the launchers, kimi chosen: "${P().spawn.replace(scratch, "…")}"`)
  const codex16 = spot(" codex ", false, 14)
  app.click(codex16.x + 2, codex16.y)
  app.settle()
  must(P().spawn === `sunstack spawn --free --tool codex --dir ${kiteDir} --place here` && app.find("cc-mux kimi") === null, `codex clicked: its own launchers only, its default chosen: "${P().spawn.replace(scratch, "…")}"`)
  const claude16 = spot(" claude ", false, 14)
  app.click(claude16.x + 2, claude16.y)
  const account16 = spot("account2", false, 14)
  app.click(account16.x, account16.y)
  app.settle()
  must(P().spawn === `sunstack spawn --free --tool claude --launcher account2 --dir ${kiteDir} --place here`, `account2 clicked in the list: "${P().spawn.replace(scratch, "…")}"`)
  // A bad name is refused before anything runs.
  const field16 = spot("name  ", false, 14)
  app.click(field16.x + 16, field16.y)
  app.type("Bad_Name")
  app.settle()
  const refusedHint = app.find("not allowed: lowercase letters") !== null
  const start16 = spot("  Start session  ")
  await waitForConfirm()
  app.click(start16.x + 3, start16.y)
  await until(() => P().notice.startsWith("not started:"), "the invalid name refusal")
  must(refusedHint && spawns().length === 1 && P().notice.startsWith('not started: "Bad_Name" is not a name') && P().field === "name" && app.find("New session in kite") !== null, `"Bad_Name": the hint turns red, Start session runs nothing (${spawns().length} spawn call in all), the message line says "${P().notice}", the dialog stays`)
  // The CLI fails: its own words in the message line, the form as it was.
  for (let index = 0; index < 8; index++) {
    app.press("backspace")
  }
  app.type("try-2")
  writeFileSync(join(scratch, "spawn-fail"), "sunstack: max_sessions reached (6): sunstack clean closes idle ones\n")
  app.click(start16.x + 3, start16.y)
  await until(() => P().notice.includes("max_sessions"), "the session limit refusal")
  must(spawns().length === 2 && P().notice === "sunstack: max_sessions reached (6): sunstack clean closes idle ones" && app.find("New session in kite") !== null && P().spawn.includes("--name try-2 --tool claude --launcher account2"), `the stand-in fails: "${P().notice}"; the dialog stays with "${P().spawn.replace(scratch, "…")}"`)
  rmSync(join(scratch, "spawn-fail"))
  writeFileSync(join(scratch, "spawn-fail"), "")
  app.click(start16.x + 3, start16.y)
  await until(() => P().notice.includes("exit 4"), "the silent spawn failure")
  must(P().notice === "sunstack spawn failed (exit 4)", `a failure that prints nothing: "${P().notice}"`)
  rmSync(join(scratch, "spawn-fail"))
  app.click(start16.x + 3, start16.y)
  await until(() => app.find("New session in kite") === null && !P().loading, "the successful spawn and reload")
  must(spawns().at(-1) === `(in ~/sandbox/kite) sunstack spawn --free --name try-2 --tool claude --launcher account2 --dir ${kiteDir} --place here` && app.find("New session in kite") === null, `then it runs: ${(spawns().at(-1) ?? "").replace(scratch, "…")}`)
  writeFileSync(join(scratch, "org.json"), sample)
  apply(sample)
  redraw()
  app.settle()

  console.log(`\n--- R16. a folder with roles, "Free Sessions", menus, another host`)
  pick("Orchard")
  app.press("N")
  app.settle()
  // The roles in the tree's order (builder.core was dragged first above), then "free session".
  const kindRow = app.screen().findIndex((line) => line.includes("│ kind "))
  const kindAt = (app.screen()[kindRow] ?? "").indexOf("│ kind ") + 2
  const kinds16 = app.screen().slice(kindRow, kindRow + 2).map((line) => line.slice(kindAt, kindAt + 72).replace(/^kind/, "").trim()).join(" ").replace(/\s+/g, " ")
  must(P().field === "kind" && kinds16 === "builder.core pm.lead reviewer.core verifier.app free session" && P().spawn === "sunstack spawn builder.core --place here", `Orchard: the kinds "${kinds16}", the first chosen: "${P().spawn}"`)
  app.press("left")
  app.settle()
  must(P().spawn === `sunstack spawn --free --tool claude --dir ${join(scratch, "work", "orchard")} --place here`, `left to "free session": "${P().spawn.replace(scratch, "…")}"`)
  const codexKind = spot(" codex ", false, 14)
  app.click(codexKind.x + 2, codexKind.y)
  const pmKind = spot(" pm.lead ", false, 14)
  app.click(pmKind.x + 2, pmKind.y)
  app.settle()
  must(P().spawn === "sunstack spawn pm.lead --tool codex --place here", `codex, then the kind pm.lead: the tool stays codex: "${P().spawn}"`)
  app.press("p")
  app.press("?")
  app.press("n")
  app.settle()
  must(app.find("New session in Orchard") !== null && pinnedNames().length === 0 && P().spawn === "sunstack spawn pm.lead --tool codex --place here", `p, ? and n typed in the dialog stay in it: nothing pinned, no help box, no jump`)
  app.press("escape")
  app.settle()
  const free16 = treeRow("Free Sessions")
  rightClick(free16.x + 4, free16.y)
  app.settle()
  const menu16 = app.screen().filter((line) => line.includes("New session…") || line.includes("Clean up…")).length
  app.press("enter")
  app.settle()
  must(menu16 === 1 && P().spawn === `sunstack spawn --free --tool claude --dir ${join(scratch, "work", "orchard")} --place here`, `right click on "Free Sessions": "New session…", Enter opens it as a free session: "${P().spawn.replace(scratch, "…")}"`)
  app.press("escape")
  pick("Orchard")
  const orchard16 = treeRow("▾ Orchard")
  rightClick(orchard16.x + 3, orchard16.y)
  app.settle()
  const items16 = app.screen().map((line) => (line.match(/[›\s] (New session…|Clean up…)/) ?? [])[1]).filter((one) => one)
  app.press("escape")
  app.settle()
  pick("Quarry")
  app.settle()
  const quarry16 = treeRow("Quarry")
  rightClick(quarry16.x + 3, quarry16.y)
  app.settle()
  const other16 = app.find("New session… (another host)")
  const otherLook = other16 ? cellLook(other16.x, other16.y) : ""
  app.press("escape")
  app.press("N")
  app.settle()
  must(items16.join(", ") === "New session…, Clean up…" && otherLook.includes("fg #6e7681") && !P().tools.includes("spawn") && P().notice === "New session: studio-mini is another host", `Orchard's menu: ${items16.join(", ")}; Quarry, on studio-mini: "New session… (another host)" dim (${otherLook}), no "＋ New session" button (${P().tools}), and N says "${P().notice}"`)
  app.press("escape")
  app.settle()

  // An empty role, a folder of "No sessions", and ⋯ on a folder.
  pick("reviewer.core")
  app.press("N")
  app.settle()
  const empty16 = P().spawn
  app.press("escape")
  pick("No sessions (2)")
  app.press("right")
  app.press("down")
  app.settle()
  const lone16 = P().selected
  app.press("N")
  app.settle()
  const loneCmd = P().spawn
  app.press("escape")
  pick("atlas")
  app.settle()
  const more16 = spot(" ⋯ ")
  app.click(more16.x + 1, more16.y)
  app.settle()
  app.press("enter")
  app.settle()
  const atlasCmd = P().spawn
  app.press("escape")
  app.settle()
  must(empty16 === "sunstack spawn reviewer.core --place here" && /^sunstack spawn (--free|\S+) /.test(loneCmd) && atlasCmd.startsWith("sunstack spawn --free --tool claude --dir ") && atlasCmd.includes("atlas"), `reviewer.core, a role with no session: "${empty16}"; ${lone16}, under "No sessions": "${loneCmd.replace(scratch, "…")}"; atlas through ⋯ → New session…: "${atlasCmd.replace(scratch, "…")}"`)
  // The toolbar keeps "＋ New session" longer than the closing action, which is in ⋯ too.
  const widths16: string[] = []
  for (const [columns, rows] of [[150, 40], [120, 40], [100, 31]] as const) {
    app.resize(columns, rows)
    pick("Orchard")
    app.settle()
    widths16.push(`${columns}x${rows}: ${P().tools}`)
  }
  app.resize(190, 48)
  app.settle()
  console.log(`   Orchard's buttons: ${widths16.join("; ")}`)
  // A small screen keeps the command and the buttons in view.
  app.resize(100, 31)
  pick("Orchard")
  app.press("N")
  app.settle()
  const small16 = app.find("sunstack spawn builder.core") !== null && app.find("Start session") !== null && app.find("This starts a paid session.") !== null
  show("   100x31, N on Orchard", 0, 30)
  app.press("escape")
  app.resize(190, 48)
  app.settle()
  must(small16, `at 100x31 the dialog shows its command, the paid-session note and its buttons`)

  // ---- Round 15: fewer levels in the tree, and pins that can be found
  const local15 = () => "host-demo"
  console.log(`\n--- R15. the host is the area: no "All sessions" title, folders at the first indent`)
  app.resize(190, 48)
  choose("picker-rewrite")
  await read()
  const left15 = () => app.screen().map((line) => line.slice(0, P().divider))
  const hostLine = left15().find((line) => line.includes("demo-host (")) ?? ""
  const otherLine = left15().find((line) => line.includes("studio-mini (")) ?? ""
  must(app.find("All sessions") === null && /^ ▾ demo-host \(\d+\) ─+ +■ +◆ +● +all$/.test(hostLine.trimEnd()) && /^ ▾ studio-mini \(\d+\) · data .* ago ─+$/.test(otherLine.trimEnd()), `no "All sessions" row; this host's title: "${hostLine.trimEnd()}"; another host's: "${otherLine.trimEnd()}"`)
  const hostY = left15().findIndex((line) => line.includes("demo-host ("))
  must(/^ ▾ Orchard/.test(left15()[hostY + 1] ?? ""), `the first folder is right under its host's title, at the first indent with no guide: "${(left15()[hostY + 1] ?? "").trimEnd()}"`)
  // kite has no roles: its session is right under it. Orchard has roles: "Free Sessions" stays.
  pick("kite")
  app.press("right")
  app.settle()
  const kiteY = left15().findIndex((line) => /^ ▾ kite/.test(line))
  const underKite = (left15()[kiteY + 1] ?? "").trimEnd()
  must(/^ └─. \S kite-experiments/.test(underKite) && !left15().slice(kiteY, kiteY + 3).some((line) => line.includes("Free Sessions")), `kite, a folder with no roles: its session is one level under it, "${underKite}"`)
  must(left15().some((line) => /^ └─▾ Free Sessions/.test(line)), `Orchard, a folder with roles, still has "Free Sessions" last: "${(left15().find((line) => line.includes("Free Sessions")) ?? "").trimEnd()}"`)
  show("   190x48, the left side", 0, 34)
  // Locate from "Active", and the filter, on the new shape.
  pick("kite")
  app.press("left")
  app.settle()
  const kiteActive = spot("kite-experiments", true)
  app.click(kiteActive.x + 2, kiteActive.y)
  app.settle()
  const located = treeRow("kite-experiments")
  must(P().selected === "kite-experiments" && /^ └─/.test(left15()[located.y] ?? ""), `a click on kite-experiments in "Active" opens kite and selects it in the tree: "${(left15()[located.y] ?? "").trimEnd()}"`)
  app.focus("tree")
  app.press("/")
  app.type("kite-exp")
  app.settle()
  const filtered = left15().slice(P().tree.y, P().tree.y + P().tree.rows).filter((line) => line.trim() !== "").map((line) => line.trimEnd())
  must(filtered.length === 3 && filtered[0]?.includes("demo-host (") === true && /^ ▾ kite/.test(filtered[1] ?? "") && /kite-experiments/.test(filtered[2] ?? ""), `the filter "kite-exp": ${filtered.join(" | ")}`)
  app.press("escape")
  app.settle()
  // The toolbar's pin button.
  console.log(`\n--- R15. pins that can be found: the toolbar's button and the flag at a row's end`)
  choose("csv-export")
  await read()
  const pinButton = spot(" ⚑ Pin ")
  must(P().tools.includes("pin") && pinButton.y === P().toolRow, `a session's buttons: ${P().tools}; "${titleRow().replace(/─{6,}/, "─ … ─")}"`)
  app.click(pinButton.x + 2, pinButton.y)
  await saved()
  hoverAt(2, 2)
  app.settle()
  const unpinButton = spot(" ⚑ Unpin ")
  const fill15 = String(app.cell(unpinButton.x + 2, unpinButton.y).bg)
  must(pinnedNames().join(", ") === "csv-export" && fill15 === String(app.cell(spot(" Details ").x + 2, P().toolRow).bg), `a click on it pins csv-export: "Pinned" holds ${pinnedNames().join(", ")}, and the button reads "⚑ Unpin" on the "on" fill (${fill15}, as Details while open)`)
  app.click(unpinButton.x + 2, unpinButton.y)
  await saved()
  must(pinnedNames().length === 0 && spot(" ⚑ Pin ").y === P().toolRow, `a click on "⚑ Unpin" unpins it: "Pinned" is empty, the button reads "⚑ Pin" again`)
  // The flag at the right end of a session's row in the tree.
  const flagRow = treeRow("flaky-test")
  const flagX = P().tree.x + P().tree.columns - 1
  const before15 = app.cell(flagX, flagRow.y).text
  hoverAt(flagRow.x + 4, flagRow.y)
  app.settle()
  const dim15 = cellLook(flagX, flagRow.y)
  hoverAt(flagX, flagRow.y)
  app.settle()
  const onFlag15 = cellLook(flagX, flagRow.y)
  app.click(flagX, flagRow.y)
  await saved()
  hoverAt(2, 2)
  app.settle()
  const lit15 = cellLook(flagX, treeRow("flaky-test").y)
  must(before15 === " " && dim15.startsWith('"⚑" fg #6e7681') && onFlag15.startsWith('"⚑" fg #f0f6fc') && pinnedNames().includes("flaky-test") && lit15.startsWith('"⚑" fg #58a6ff'), `flaky-test's row: no flag at rest; with the pointer on the row a dim one at its end (${dim15}), on the flag itself ${onFlag15}; a click on it pins flaky-test ("Pinned": ${pinnedNames().join(", ")}), and the flag stays lit (${lit15})`)
  const flagAgain = treeRow("flaky-test")
  app.click(flagX, flagAgain.y)
  await saved()
  must(pinnedNames().length === 0, `a click on the lit flag unpins it: "Pinned" holds ${pinnedNames().length} rows`)
  // The selected row shows its flag under the pointer too.
  const selected15 = treeRow("csv-export")
  app.click(selected15.x + 4, selected15.y)
  app.settle()
  hoverAt(selected15.x + 6, selected15.y)
  app.settle()
  must(P().selected === "csv-export" && app.cell(flagX, selected15.y).text === "⚑", `csv-export just clicked, so selected, with the pointer on its row: its flag is there (${cellLook(flagX, selected15.y)})`)
  hoverAt(2, 2)
  app.settle()
  // The button outlasts "Go to pane" on a narrow title row.
  const buttons15: string[] = []
  for (const [columns, rows] of [[120, 40], [100, 31]] as const) {
    app.resize(columns, rows)
    choose("csv-export")
    await read()
    buttons15.push(`${columns}x${rows}: ${P().tools}`)
  }
  app.resize(340, 95)
  choose("csv-export")
  await read()
  for (const width of [80, 62]) {
    const host15 = local15()
    writeFileSync(join(scratch, "look-order.json"), JSON.stringify({ main: { [host15]: width }, panel: true }))
    loadOrder()
    apply(sample)
    redraw()
    app.settle()
    buttons15.push(`340x95, a ${P().card.columns}-column main box: ${P().tools}`)
  }
  writeFileSync(join(scratch, "look-order.json"), JSON.stringify({ panel: true }))
  loadOrder()
  apply(sample)
  redraw()
  app.settle()
  // At 100x31 the main box is about 50 columns: there it goes too, and "Pin" is in the ⋯ menu.
  must(buttons15.filter((one) => !one.startsWith("100x31")).every((one) => one.includes("pin")), `the ⚑ Pin button is kept where room is short, Go to pane goes first: ${buttons15.join("; ")}`)
  app.press("?")
  app.settle()
  must(app.find("⚑ Pin button") !== null || app.find("The ⚑ Pin") !== null, `the help box names pinning: "${(app.screen().find((line) => line.includes("Pin a session")) ?? "").replace(/[│]/g, "").trim().slice(0, 90)}"`)
  app.press("escape")
  app.settle()

  // ---- Round 13: the launcher in the details
  console.log(`\n--- R13. the launcher in the details: from the data only (stage B), else "not known"`)
  app.resize(340, 95)
  const launcherGroup = () => {
    const rows = app.screen().slice(P().side.y + 1, P().side.y + P().side.rows - 1).map((line) => line.slice(P().side.x + 2, P().side.x + P().side.columns - 2).trimEnd())
    const top = rows.findIndex((line) => line.startsWith("Launcher"))
    const found: string[] = []
    for (let index = top + 1; top >= 0 && index < rows.length && (rows[index] ?? "").trim() !== ""; index++) {
      found.push((rows[index] ?? "").replace(/ {2,}/g, ": ").trim())
    }
    return found.join(" | ")
  }
  const psAsked13 = count(join(scratch, "ps.log"))
  choose("picker-rewrite")
  await read()
  await until(() => launcherGroup() !== "", "the launcher group of picker-rewrite")
  const pickerGroup = launcherGroup()
  app.press("/")
  app.type("meeting")
  app.press("enter")
  app.settle()
  await until(() => P().selected === "meeting-notes" && launcherGroup() !== "", "the launcher group of meeting-notes")
  const meetingGroup = launcherGroup()
  const meetingTitle = titleRow()
  // reading-list's data names kimi.
  app.press("escape")
  app.press("/")
  app.type("reading")
  app.press("enter")
  app.settle()
  await until(() => launcherGroup().includes("cc-mux"), "the launcher details")
  must(launcherGroup().includes("kimi | tool: claude | command: cc-mux kimi-k3.1-pro -- | model: kimi-k3.1-pro (its own)"), `reading-list, whose data names kimi: the details come from \`sunstack launch list\`: ${launcherGroup()}`)
  must(pickerGroup === "name: not known | tool: claude" && meetingGroup === "name: not known | tool: claude" && !meetingTitle.includes("· kimi"), `picker-rewrite and meeting-notes, whose data names no launcher: "${pickerGroup}", "${meetingGroup}"; no launcher in the title`)
  must(count(join(scratch, "ps.log")) === psAsked13, `the stand-in ps was asked about no process: the launcher is never guessed from a process chain`)
  app.press("escape")
  app.settle()
  const remote13 = spot("nightly-import", true)
  app.click(remote13.x + 2, remote13.y)
  app.settle()
  await readsDone()
  must(launcherGroup() === "name: not known | tool: claude", `nightly-import, on another host: ${launcherGroup()}`)
  printed("   the stand-in sunstack was asked for the launchers", lines(sunLog).filter((line) => line.includes("launch list")))

  // Not enough columns: no tiles, and no reads for them.
  for (const [columns, rows] of [[190, 48], [150, 40]] as const) {
    app.resize(columns, rows)
    choose("picker-rewrite")
    await read()
    await readsDone()
    tileReads = count(tileLog)
    for (let turns = 0; turns < 23; turns++) {
      tick()
      await wait(100)
    }
    must(P().tiles.length === 0 && app.find("Neighbors") === null && count(tileLog) === tileReads, `${columns}x${rows}: ${boxes()}; no tile, no "Neighbors" title, and ${count(tileLog) - tileReads} reads for tiles in 2.3 seconds`)
  }
  // With no other session here, nothing is drawn. Since round 17 a session with no pane has a
  // tile too, so the others leave the data.
  app.resize(340, 95)
  const alone = JSON.parse(sample) as { teams: { agents?: { sessions?: { pane?: string }[] }[]; free?: { pane?: string }[] }[]; free?: { sessions?: { pane?: string }[] }[] }
  for (const team of alone.teams) {
    for (const agent of team.agents ?? []) {
      agent.sessions = (agent.sessions ?? []).filter((one) => one.pane === "%9002")
    }
    team.free = []
  }
  alone.free = []
  apply(JSON.stringify(alone))
  app.settle()
  choose("picker-rewrite")
  await read()
  await readsDone()
  must(P().tiles.length === 0 && app.find("Neighbors") === null, `340x95 with no other session on this host: no tile and no empty box, the rest of row 5 is "${(app.screen()[5] ?? "").slice(P().column.x + P().column.columns).trim()}"`)
  apply(sample)
  redraw()
  app.settle()

  // ---- The toolbar
  app.resize(190, 48)
  choose("picker-rewrite")
  await read()
  console.log(`\n--- R10c. the buttons in the title row of the main box`)
  console.log(`   a session, 190 columns: ${titleRow()}`)
  choose("builder.core")
  console.log(`   a role:                 ${titleRow().replace(/─{20,}/, "─ … ─")}`)
  choose("Orchard")
  console.log(`   a team's folder:        ${titleRow().replace(/─{20,}/, "─ … ─")}`)
  choose("atlas")
  console.log(`   a folder with no team:  ${titleRow().replace(/─{20,}/, "─ … ─")}`)
  app.resize(80, 28)
  choose("picker-rewrite")
  await read()
  console.log(`   a session at 80 columns, where not all fit: ${titleRow()} (the ⋯ menu has the rest)`)
  app.resize(190, 48)
  choose("picker-rewrite")
  await read()
  const go9 = spot(" Go to pane ")
  console.log(`   a button, as it is: ${cellLook(go9.x + 1, go9.y)}, padded by a cell each side (${app.cell(go9.x, go9.y).bg}, ${app.cell(go9.x + 11, go9.y).bg}); the border between two buttons: "${app.cell(go9.x + 12, go9.y).text}" bg ${app.cell(go9.x + 12, go9.y).bg}`)
  hoverAt(go9.x + 3, go9.y)
  app.settle()
  console.log(`   under the pointer: ${cellLook(go9.x + 1, go9.y)}`)
  down(go9.x + 3, go9.y)
  app.settle()
  console.log(`   while the button is down on it: ${cellLook(go9.x + 1, go9.y)}`)
  const calls9 = count(tmuxLog)
  move(go9.x + 3, go9.y + 4)
  up(go9.x + 3, go9.y + 4)
  await observe()
  console.log(`   dragged off it and released: nothing happens (tmux calls: ${count(tmuxLog) - calls9}, live: ${P().live})`)
  app.click(go9.x + 3, go9.y)
  await until(() => count(tmuxLog) > calls9, "tmux is called")
  printed("   a click on it: the stand-in tmux got", lines(tmuxLog, calls9))
  // Another host's session opens the same way: sunstack attach has the host and the session.
  choose("nightly-import")
  await observe()
  const there9 = spot(" Go to pane ")
  const asked9 = count(sunLog)
  app.click(there9.x + 3, there9.y)
  await until(() => lines(sunLog, asked9).some((one) => one.includes("attach")), "sunstack attach runs")
  const attach9 = lines(sunLog, asked9).filter((one) => one.includes("attach"))
  must(attach9.length === 1 && attach9[0].includes("attach studio-mini:s-quarry-b1"), `"Go to pane" on another host's session runs: ${attach9.join("; ")}`)
  // The connector hears of a change in tmux at once and writes the sessions as they are: the rows
  // follow without a new load of the data.
  const stateNow = (moved: boolean) => {
    const org = JSON.parse(sample) as { teams: { free?: Row9[]; agents: { sessions?: Row9[] }[] }[]; free?: { sessions?: Row9[] }[] }
    const all = [...org.teams.flatMap((team) => [...(team.free ?? []), ...team.agents.flatMap((agent) => agent.sessions ?? [])]), ...(org.free ?? []).flatMap((group) => group.sessions ?? [])]
    const rows = all.map((one) => ({ session_id: one.session_id, status: moved && one.session_id === "s-orchard-b2" ? "waiting" : one.status, pane: one.pane ?? "", where: moved && one.session_id === "s-orchard-b2" ? "orchard:7.3" : (one.where ?? "") }))
    mkdirSync(join(scratch, ".sunstack", "cache"), { recursive: true })
    writeFileSync(join(scratch, ".sunstack", "cache", "now.json"), JSON.stringify({ schema: 1, sessions: rows }))
  }
  stateNow(false)
  tick()
  choose("csv-export")
  await observe()
  const loads9 = lines(sunLog).filter((one) => one.includes("sunstack org")).length
  await wait(20)
  stateNow(true)
  tick()
  await until(() => app.find("orchard:7.3") !== null, "the moved pane")
  must(lines(sunLog).filter((one) => one.includes("sunstack org")).length === loads9, `a pane that moved shows its new place, with no load of the data: ${titleRow()}`)
  await wait(20)
  stateNow(false)
  tick()
  await until(() => app.find("orchard:7.3") === null, "the pane is back")
  rmSync(join(scratch, ".sunstack", "cache"), { recursive: true })
  choose("builder.core")
  const seen9 = spot(" not seen ")
  // Under the title row: its button "Kill idle sessions…" has the word too.
  const idle9 = spot(" idle ", false, P().card.y + 2)
  console.log(`   a status pill is not a button: "not seen" is ${cellLook(seen9.x + 1, seen9.y)}, "idle" is ${cellLook(idle9.x + 1, idle9.y)}, and a button's face is ${app.cell(spot(" Details ").x + 1, P().toolRow).bg === "#1f4b8f" ? "#30363d, or #1f4b8f while on" : app.cell(spot(" Details ").x + 1, P().toolRow).bg}`)
  choose("picker-rewrite")
  await read()
  const det9 = spot(" Details ")
  console.log(`   Details while the panel is open shows as on: ${cellLook(det9.x + 1, det9.y)}`)
  app.click(det9.x + 3, det9.y)
  await saved()
  console.log(`   a click on Details closes the side panel: details ${box(P().side)}; the button is now ${cellLook(spot(" Details ").x + 1, det9.y)}; the order file holds the choice: ${readFileSync(join(scratch, "look-order.json"), "utf8").includes('"panel": false')}`)
  // Since round 13: with no room for neighbors, the side column is there only while the details
  // are open, and the main box takes the rest. No selection changes that.
  const closedMain = P().card.columns
  must(P().column.columns === 0 && P().card.columns === 189 - P().card.x && P().tiles.length === 0, `with the details closed at 190 columns there is no side column and the main box takes the rest: ${boxes()}`)
  choose("scratch-notes")
  await read()
  await tilesRead()
  must(P().column.columns === 0 && P().tiles.length === 0 && P().card.columns === closedMain, `a free session there: the same boxes, ${boxes()}`)
  // Round 12b: a title that does not fit is cut the name first, then the role; the project last.
  // Tiles are at least 60 columns now, so this is the main box's title on narrower screens.
  const cuts: string[] = []
  let cutOk = true
  for (const columns of [120, 100, 90, 80]) {
    app.resize(columns, 40)
    choose("csv-export")
    await read()
    const line = titleRow().slice(2)
    const words = line.split(" ")
    // Without the mark of a cut pane.
    const place = (line.slice((words[0] ?? "").length + (words[1] ?? "").length + 2).split(/ · | ─/)[0] ?? "").replace(/ ↔$/, "")
    const [project, role, name] = place.split(" › ")
    // The project is whole; a role is cut only once the name is down to a letter and the ellipsis.
    cutOk = cutOk && project === "Orchard" && (!role?.endsWith("…") || (name ?? "").length <= 2)
    cuts.push(`${columns} columns: "${place}"`)
  }
  app.resize(190, 48)
  app.settle()
  must(cutOk && cuts.some((one) => /› [^›]*… › /.test(one)), `the main box's title keeps the project whole and cuts the name before the role: ${cuts.join("; ")}`)
  choose("picker-rewrite")
  await read()
  app.click(spot(" Details ").x + 3, det9.y)
  await saved()
  console.log(`   a second click opens it: details ${box(P().side)} (in the file: ${readFileSync(join(scratch, "look-order.json"), "utf8").includes('"panel": true')})`)
  const more9 = spot(" ⋯ ")
  app.click(more9.x + 1, more9.y)
  app.settle()
  show("       a click on ⋯: the menu with the rest, under the button", more9.y, more9.y + 7)
  app.press("escape")
  app.settle()
  const sent9 = count(tmuxLog)
  const type9 = spot(" Type ")
  app.click(type9.x + 2, type9.y)
  app.settle()
  console.log(`   a click on Type: live mode ${P().live}; the title: ${titleRow()}; no buttons in live mode: ${P().tools === ""}; the footer: ${footer9()}`)
  app.type("ok")
  await until(() => count(tmuxLog) >= sent9 + 2, "the live keys")
  printed("   ok typed: the stand-in tmux got", lines(tmuxLog, sent9))
  app.press("ctrl+]")
  app.settle()
  console.log(`   ctrl+]: live ${P().live}; the message line: "${message()}"; the buttons are back: ${P().tools}`)
  rmSync(join(scratch, "pane-%9002.txt"), { force: true })
  app.resize(120, 36)
  choose("picker-rewrite")
  await read()
  const wasFile = readFileSync(join(scratch, "look-order.json"), "utf8")
  app.click(spot(" Details ").x + 3, P().toolRow)
  app.settle()
  show("       120 columns, a click on Details: no room for a side panel, so the details take the pane's place", 0, 14)
  console.log(`   the button shows as on: ${cellLook(spot(" Details ").x + 1, P().toolRow)}; the pane is not drawn (${P().peek.columns === 0}); the order file is untouched: ${readFileSync(join(scratch, "look-order.json"), "utf8") === wasFile}`)
  app.click(spot(" Details ").x + 3, P().toolRow)
  await read()
  console.log(`   a second click: the pane is back: ${P().peek.columns > 0}`)
  app.resize(190, 48)
  choose("builder.core")
  const closedWas = closing().length
  must(!app.find(" Kill idle sessions… "), "only Go plans bulk cleanup")
  app.resize(120, 36)
  choose("Orchard")
  app.click(spot(" Clean up… ").x + 3, P().card.y)
  await until(() => app.find("  Cancel  ") !== null, "the list")
  console.log(`   a team folder's button "Clean up…" opens its dialog: "${dialogTitle()}"; calls with --yes: ${closing().length - closedWas}`)
  app.press("escape")
  await dialogClosed()

  // ---- No tab row but for two real views
  choose("picker-rewrite")
  await read()
  console.log(`\n--- R10d. tabs only where there are two real views`)
  console.log(`   a session with a live pane: tab row ${tabRow()}`)
  choose("builder.core")
  console.log(`   a role: tab row ${tabRow()}`)
  choose("Orchard")
  console.log(`   a team's folder: tab row ${tabRow()}`)
  app.press("]")
  await until(() => app.find("Reading the tasks…") === null && app.find("$ sunstack tasks") !== null, "the tasks")
  show("       ] on Orchard: its Tasks tab", 0, 12)
  app.press("[")
  app.settle()

  // ---- The filter field
  app.resize(120, 36)
  choose("picker-rewrite")
  await read()
  console.log(`\n--- R10e. the filter field, at the top of the left side with no key pressed`)
  console.log(leftSide(1, 4))
  const hintAt = spot("filter by name", true)
  console.log(`   its placeholder: ${cellLook(hintAt.x, hintAt.y)}; the field's empty cells: ${cellLook(hintAt.x + 36, hintAt.y)}`)
  hoverAt(hintAt.x + 5, hintAt.y)
  app.settle()
  console.log(`   under the pointer its line is ${app.cell(hintAt.x + 36, hintAt.y).fg}`)
  const whole = leftSide()
  app.click(hintAt.x + 5, hintAt.y)
  app.settle()
  console.log(`   a click on it takes the typing (${P().filtering}), as / does; its line is ${app.cell(hintAt.x + 36, hintAt.y).fg}; the footer: ${footer9()}`)
  app.type("CORE")
  app.settle()
  console.log(`\n---    "CORE" typed: the sessions whose name, role or folder contains it, whatever the case, under their folders, all open`)
  console.log(leftSide())
  console.log(`   the selection went to the first of them: ${P().selected}`)
  app.press("enter")
  app.settle()
  console.log(`   Enter: the typing is over (${!P().filtering}), the filter is kept ("${P().filter}"): "${(app.screen()[1] ?? "").slice(0, P().divider).trim()}"; the footer: ${footer9()}`)
  const narrowed = leftSide()
  app.press("left")
  app.press("left")
  app.settle()
  const folder9 = treeSpot("Orchard")
  app.click(folder9.x + 2, folder9.y)
  app.press("enter")
  app.settle()
  console.log(`   Left twice, a click on Orchard and Enter on it fold nothing while the filter is on: ${leftSide() === narrowed}, selected ${P().selected}`)
  app.press("escape")
  app.settle()
  console.log(`   Escape clears it: filter "${P().filter}", and the tree is as it was, with the rows that were closed closed again: ${leftSide() === whole}`)
  app.press("/")
  app.type("lantern")
  app.settle()
  console.log(`\n---    / and "lantern", a folder's name: its sessions, and Lantern opened`)
  console.log(leftSide(1, 12))
  const cross = spot(" × ", true)
  console.log(`   the × is a button: ${cellLook(cross.x + 1, cross.y)}`)
  app.click(cross.x + 1, cross.y)
  app.settle()
  console.log(`   a click on it: filter "${P().filter}", typing ${P().filtering}, the placeholder is back: ${app.find("filter by name") !== null}`)

  // ---- Active, and the details
  choose("picker-rewrite")
  await read()
  console.log(`\n--- R9c. "Active": the sessions that wait first (the longest wait first), a gap, then the busy ones by name; a title line with a rule for each area, an empty row between them`)
  console.log(leftSide(1, P().tree.y + 2))
  const bar9 = spot("Active", true)
  hoverAt(bar9.x + 3, bar9.y)
  app.settle()
  console.log(`   the pointer on the title of "Active": ${cellLook(bar9.x, bar9.y)}`)
  app.click(bar9.x + 3, bar9.y)
  app.settle()
  console.log(`   a click on it folds it: its mark is "${app.cell(bar9.x - 2, bar9.y).text}"`)
  app.click(bar9.x + 3, bar9.y)
  app.settle()
  console.log(`   a second click opens it again: "${app.cell(bar9.x - 2, bar9.y).text}"`)
  app.resize(190, 48)
  choose("picker-rewrite")
  await read()
  console.log(`\n--- R9e. the details`)
  console.log(`   190 columns, picker-rewrite: ${boxes()}`)
  console.log(`   beside a live pane they hold no "last prompt" (${app.find("last prompt") === null}) and no "last reply" (${app.find("last reply") === null})`)
  const busyOther = spot("nightly-import", true)
  app.click(busyOther.x + 2, busyOther.y)
  await readsDone()
  console.log(`   nightly-import, on another host, so with no live pane: "last prompt" shown: ${app.find("last prompt") !== null}, "last reply" shown: ${app.find("last reply") !== null}`)

  // ---- Launcher badges
  app.resize(120, 36)
  choose("picker-rewrite")
  await read()
  console.log(`\n--- R9g. launcher badges: a letter in the launcher's color before each session's name`)
  for (const [name, launcher] of [["picker-rewrite", "claude"], ["csv-export", "codex"], ["scratch-notes", "account2"]] as const) {
    const at = treeSpot(name)
    console.log(`   ${name.padEnd(17)} ${launcher.padEnd(9)} ${cellLook(at.x - 2, at.y)}`)
  }
  for (const [name, launcher] of [["kite-experiments", "deepseek"], ["schema-migration", "codex"]] as const) {
    const at = spot(name, true)
    console.log(`   ${name.padEnd(17)} ${launcher.padEnd(9)} ${cellLook(at.x - 2, at.y)} (in "Active")`)
  }
  console.log(`   the pane's title has the badge: ${titleRow()}`)
  app.press("?")
  for (let turns = 0; turns < 4; turns++) {
    app.press("pagedown")
  }
  app.settle()
  const legend = app.screen().findIndex((line) => line.includes("Launchers"))
  console.log(`   the legend is in the help box:`)
  console.log(app.screen().slice(legend, legend + 6).map((line) => `      ${line.slice(spot("Launchers").x - 1, spot("Launchers").x + 30).trimEnd()}`).join("\n"))
  app.press("escape")
  app.settle()
  const run = (...more: string[]) => execFileSync(process.execPath, [join(here, "check.ts"), "--badges", ...more], { encoding: "utf8" }).trim()
  console.log(`   a new process reads the legend's letters and colors:\n      ${run()}`)
  console.log(`   with no launcher in the data, as the CLI gives it today, a color is the same, since it comes from the name alone: ${run("--tools")}`)
  console.log(`   with --icons (Nerd Font): ${run("--nerd")}`)
  console.log(`   the width of each icon used, as the library counts it: claude U+F06A9 ${widthOf("\u{f06a9}")}, codex U+F121 ${widthOf("\u{f121}")}`)

  // ---- A kill, by the mouse
  app.resize(120, 36)
  choose("Orchard")
  console.log(`\n--- R9h. a kill by the mouse`)
  const closedBefore = closing().length
  const at9 = treeSpot("csv-export")
  rightClick(at9.x + 3, at9.y)
  app.settle()
  show("       a right click on csv-export: its menu", at9.y, at9.y + 7)
  const item9 = spot("Kill session…")
  app.click(item9.x + 2, item9.y)
  app.settle()
  show("       a click on \"Kill session…\": the dialog", 10, 26)
  const yes9 = spot("  Kill session  ")
  await waitForConfirm()
  app.click(yes9.x + 4, yes9.y)
  await until(() => app.find("  Done  ") !== null, "the result")
  console.log(`   a click on the confirm button: the title is now "${dialogTitle()}"`)
  printed("   the stand-in sunstack got", closing().slice(closedBefore))
  const done9 = spot("  Done  ")
  app.click(done9.x + 3, done9.y)
  await dialogClosed()
  const help9 = spot(" ? ", false, footRow())
  console.log(`   a key cap in the footer, flatter than a button: ${cellLook(help9.x + 1, help9.y)}`)
  app.click(help9.x + 1, help9.y)
  app.settle()
  console.log(`   a click on the ? key cap opens the help box: ${app.find("Keys and mouse") !== null}`)
  app.press("escape")
  app.settle()

  // ---- Stop and Remove, Hide, hiding by age, and the settings dialog
  console.log(`\n--- S1. a background session: Stop… and Remove… run claude stop and claude rm, after a yes`)
  app.resize(190, 48)
  const lookOrder = join(scratch, "look-order.json")
  const claudeLog = join(scratch, "claude.log")
  const savedOrder = () => (existsSync(lookOrder) ? (JSON.parse(readFileSync(lookOrder, "utf8")) as { hidden?: { id: string; key: string; active: string; seen: string }[]; settings?: Record<string, unknown>; pins?: Record<string, unknown[]> }) : {})
  /** A menu's labels, as its rows show them. */
  const menuLabels = () => app.screen().map((line) => (line.match(/[›\s] ((Attach in a pane…|Go to pane|Copy tmux target|Pin|Unpin|Hide \(this dashboard only\)|Unhide|Kill session…|Close attached view…|Stop…|Remove…)[^│]*?)\s*│/) ?? [])[1]).filter((one) => one)
  /** The confirm button of the open dialog, once a click on it counts: the app takes none in its first 600 ms. */
  const confirmReady = async (label: string) => {
    await until(() => app.screen().some((line) => line.includes(" Cancel ") && line.includes(` ${label} `)) && P().confirmReady, `the ${label} button`)
    return confirmOn(label)
  }
  // Go sets the status. Even past the normal hide-by-age cutoff, a stale
  // job stays in the tree with the same actions as a fresh background job.
  const jobs = JSON.parse(withAudit("", false, true)) as { teams: { free?: { name?: string; status: string; activity: { last_active?: string } }[] }[] }
  const audit = jobs.teams.flatMap((team) => team.free ?? []).find((one) => one.name === "nightly-audit")!
  audit.status = "blocked"
  for (const activity of [{}, { last_active: "2026-12-08T19:20:00Z" }]) {
    audit.activity = activity
    use17(JSON.stringify(jobs))
    must(activeNames().includes("nightly-audit"), "fresh and undated blocked jobs stay in Active")
  }
  audit.status = "stale"
  audit.activity = { last_active: "2026-10-30T19:30:00Z" }
  use17(JSON.stringify(jobs))
  choose("nightly-audit")
  const bgRow = treeSpot("nightly-audit")
  const staleRow = app.screen()[bgRow.y]?.slice(0, P().divider) ?? ""
  must(!activeNames().includes("nightly-audit") && staleRow.includes("stale 39d"), `stale job stays in the tree only: ${staleRow.trim()}`)
  rightClick(bgRow.x + 2, bgRow.y)
  app.settle()
  const bgItems = menuLabels()
  must(bgItems.join(", ") === "Attach in a pane…, Go to pane (no tmux pane), Copy tmux target (no tmux pane), Pin, Hide (this dashboard only), Kill session… (no tmux pane), Stop…, Remove…", `its menu: ${bgItems.join(", ")}`)
  app.click(spot("Stop…").x + 2, spot("Stop…").y)
  app.settle()
  show("   Stop…: what it does and the command", 8, 30)
  const stopText = app.screen().join("\n")
  const claude0 = count(claudeLog)
  must(dialogTitle().includes("Stop nightly-audit?") && stopText.includes("claude stop s-bg-aud") && stopText.includes("Its conversation is kept") && count(claudeLog) === claude0, `the dialog: "${dialogTitle().trim()}", on confirm claude stop s-bg-aud; nothing ran yet`)
  const stopYes = await confirmReady("Stop")
  app.click(stopYes.x + 2, stopYes.y)
  await until(() => app.find("  Done  ") !== null, "the stop")
  const stopRan = lines(claudeLog, claude0)
  must(stopRan.join(" | ") === "(in ~/work/orchard) claude stop s-bg-aud" && dialogTitle().includes("Stopped nightly-audit"), `the stand-in claude got: ${stopRan.join(" | ")}; the title: "${dialogTitle().trim()}"`)
  await closeDone("the stop")
  // claude rm refuses where it is not safe: what it said is shown, and no flag is ever added.
  writeFileSync(join(scratch, "rm-refuse"), "")
  rightClick(bgRow.x + 2, bgRow.y)
  app.settle()
  app.click(spot("Remove…").x + 2, spot("Remove…").y)
  app.settle()
  const removeText = app.screen().join("\n")
  must(dialogTitle().includes("Remove nightly-audit?") && removeText.includes("claude rm s-bg-aud") && removeText.includes("deletes its worktree") && count(claudeLog) === claude0 + 1, `the dialog: "${dialogTitle().trim()}", on confirm claude rm s-bg-aud; nothing ran yet`)
  const removeYes = await confirmReady("Remove")
  app.click(removeYes.x + 2, removeYes.y)
  await until(() => app.find("  Done  ") !== null, "the refused remove")
  show("   Remove… where claude rm refuses: its words, and nothing more", 8, 30)
  const refused = app.screen().join("\n")
  must(lines(claudeLog, claude0 + 1).join(" | ") === "(in ~/work/orchard) claude rm s-bg-aud" && refused.includes("--discard-unpushed") && dialogTitle().includes("Did not remove nightly-audit"), `the stand-in claude got: ${lines(claudeLog, claude0 + 1).join(" | ")}, no flag added; the dialog shows its refusal; the title: "${dialogTitle().trim()}"`)
  await closeDone("the refused remove")
  rmSync(join(scratch, "rm-refuse"))

  // A background job discovered in another local config folder.
  const account = "second profile"
  const scoped = JSON.stringify({ ...JSON.parse(withAudit("", false, true)), background_configs: { "s-bg-audit": account } })
  const envLog = join(scratch, "claude-env.log")
  must(lines(envLog).join("|") === "|stop s-bg-aud||rm s-bg-aud", "default jobs leave the Claude config unset")
  const outcomes: string[] = []
  for (const [label, item, action] of [["Attach", "Attach in a pane…", "attach"], ["Stop", "Stop…", "stop"], ["Remove", "Remove…", "rm"]] as const) {
    use17(scoped)
    choose("nightly-audit")
    const row = treeSpot("nightly-audit")
    rightClick(row.x + 2, row.y)
    app.settle()
    const choice = spot(item)
    app.click(choice.x + 2, choice.y)
    app.settle()
    const text = app.screen().join("\n")
    const seen = text.includes("CLAUDE_CONFIG_DIR=") && text.includes(account)
    const before = count(tmuxLog)
    const yes = await confirmReady(label)
    app.click(yes.x + 2, yes.y)
    await closeDone(label)
    const ran = action === "attach"
      ? lines(tmuxLog, before).includes(`split-window -h -t %9002 -c ${orchardRoot} -e CLAUDE_CONFIG_DIR=${account} claude attach s-bg-aud`)
      : lines(envLog).at(-1) === `${account}|${action} s-bg-aud`
    if (!seen || !ran) outcomes.push(`${action} shown=${seen} ran=${ran}`)
  }
  must(outcomes.length === 0, `the alternate config is shown and used by Attach, Stop and Remove: ${outcomes.join(", ") || "all three"}`)

  console.log(`\n--- S2. Hide: the row leaves every list, in this dashboard only; - and the menu`)
  use17(withAudit("ttys035"))
  /** The number at the end of a folder's row in the tree: all its sessions. */
  const allOf = (name: string) => Number(((app.screen()[treeSpot(name).y] ?? "").slice(0, P().divider).trim().split(/\s+/).pop() ?? "").replace(/\D/g, "")) || 0
  /** Whether a row is in the tree's own rows, not the message line under it. */
  const inTree = (name: string) => app.screen().slice(P().tree.y, P().tree.y + P().tree.rows).some((line) => line.slice(0, P().divider).includes(name))
  const hiddenLine = () => app.screen().find((line) => line.slice(0, P().divider).includes("hidden (")) ?? ""
  const orchard0 = allOf("Orchard")
  choose("scratch-notes")
  app.press("-")
  app.settle()
  await until(() => (savedOrder().hidden ?? []).length === 1, "the hidden row saved")
  const hid = savedOrder().hidden?.[0]
  must(!inTree("scratch-notes") && allOf("Orchard") === orchard0 - 1 && hiddenLine().includes("1 hidden (1 by hand) · , settings") && hid?.id === "s-orchard-free" && hid.active === "2026-12-08T15:10:00Z" && P().notice.includes("the session itself is untouched"), `- on scratch-notes: gone from the tree, Orchard ${orchard0} → ${allOf("Orchard")}, the line "${hiddenLine().trim()}", saved ${JSON.stringify(hid)}; "${P().notice}"`)
  // A pinned row is unpinned when it is hidden: "Pinned" is for what is kept at hand.
  choose("csv-export")
  app.press("p")
  app.settle()
  const csvRowS = treeSpot("csv-export")
  rightClick(csvRowS.x + 2, csvRowS.y)
  app.settle()
  app.click(spot("Hide (this dashboard only)").x + 2, spot("Hide (this dashboard only)").y)
  app.settle()
  await until(() => (savedOrder().hidden ?? []).length === 2, "the second hidden row saved")
  must(!inTree("csv-export") && Object.keys(savedOrder().pins ?? {}).length === 0 && hiddenLine().includes("2 hidden (2 by hand)"), `Hide in the menu of a pinned csv-export: unpinned and hidden; the line "${hiddenLine().trim()}"`)
  // Show hidden rows: dimmed and marked, with Unhide in their menu.
  app.press(",")
  app.settle()
  app.press("down")
  app.press("enter")
  app.settle()
  await until(() => savedOrder().settings?.showHidden === true, "show hidden rows saved")
  app.press("escape")
  app.settle()
  const shownHidden = (app.screen()[treeSpot("scratch-notes").y] ?? "").slice(0, P().divider)
  const scratchRow = treeSpot("scratch-notes")
  // Read before the right click, which selects the row.
  const hiddenFg = String(app.cell(scratchRow.x, scratchRow.y).fg)
  rightClick(scratchRow.x + 2, scratchRow.y)
  app.settle()
  const hiddenMenu = menuLabels()
  app.press("escape")
  app.settle()
  must(shownHidden.includes("◌ hidden") && hiddenFg === "#6e7681" && hiddenMenu.includes("Unhide") && hiddenLine().includes(", dimmed · , settings"), `with "show hidden rows" on: "${shownHidden.trim()}" in ${hiddenFg}, its menu: ${hiddenMenu.join(", ")}`)
  choose("csv-export")
  app.press("-")
  app.settle()
  await until(() => (savedOrder().hidden ?? []).length === 1, "csv-export unhidden")
  must(!(app.screen()[treeSpot("csv-export").y] ?? "").includes("◌ hidden"), `- on the shown hidden csv-export: it is back`)
  app.press(",")
  app.press("down")
  app.press("enter")
  app.press("escape")
  app.settle()
  await until(() => savedOrder().settings === undefined, "show hidden rows off again")
  // A new prompt in a hidden session brings it back by itself.
  const prompted = JSON.parse(withAudit("ttys035")) as { teams: { name: string; free?: { name?: string; activity?: { last_active?: string } }[] }[] }
  for (const one of prompted.teams.find((team) => team.name === "Orchard")?.free ?? []) {
    if (one.name === "scratch-notes" && one.activity) {
      one.activity.last_active = "2026-12-08T19:29:00Z"
    }
  }
  use17(JSON.stringify(prompted))
  await until(() => savedOrder().hidden === undefined, "the hidden list emptied")
  must(inTree("scratch-notes") && hiddenLine() === "", `scratch-notes has a prompt newer than when it was hidden: it is back, the list is empty, and there is no hidden line`)
  // A hidden row whose session left the data is dropped from the list after 7 days.
  use17(withAudit("ttys035"))
  choose("scratch-notes")
  app.press("-")
  app.settle()
  await until(() => (savedOrder().hidden ?? []).length === 1, "hidden again")
  const noScratch = JSON.parse(withAudit("ttys035")) as { teams: { name: string; free?: { name?: string }[] }[] }
  const orchardTeam = noScratch.teams.find((team) => team.name === "Orchard")
  if (orchardTeam) {
    orchardTeam.free = (orchardTeam.free ?? []).filter((one) => one.name !== "scratch-notes")
  }
  use17(JSON.stringify(noScratch))
  const kept6 = (savedOrder().hidden ?? []).length
  const clockWas = Date.now
  Date.now = () => clockWas() + 8 * 24 * 60 * 60 * 1000
  use17(JSON.stringify(noScratch))
  Date.now = clockWas
  await until(() => savedOrder().hidden === undefined, "the old entry dropped")
  must(kept6 === 1, `out of the data, the entry stays (${kept6}); 8 days on, it is dropped from the file`)

  console.log(`\n--- S3. hiding by age: no activity for the days the settings say`)
  const aged = JSON.parse(withAudit("ttys035")) as { teams: { name: string; free?: { name?: string; status?: string; activity?: { last_active?: string } }[]; agents?: { sessions?: { label?: string; status?: string; activity?: { last_active?: string }; doing_at?: string }[] }[] }[] }
  for (const team of aged.teams) {
    for (const one of team.free ?? []) {
      if (one.name === "scratch-notes" && one.activity) {
        one.activity.last_active = "2026-10-01T10:00:00Z"
      }
    }
    for (const agent of team.agents ?? []) {
      for (const one of agent.sessions ?? []) {
        // A busy session is never hidden, however old its last prompt.
        if ((one.label ?? "").startsWith("builder.core_picker-rewrite") && one.activity) {
          one.activity.last_active = "2026-10-01T10:00:00Z"
          one.doing_at = "2026-10-01T10:00:00Z"
        }
      }
    }
  }
  use17(JSON.stringify(aged))
  must(!inTree("scratch-notes") && inTree("picker-rewrite") && hiddenLine().includes("1 hidden (1 by age)") && savedOrder().hidden === undefined, `scratch-notes idle since 2026-10-01 is hidden by age, picker-rewrite busy is not; "${hiddenLine().trim()}"; nothing written to the hidden list`)
  // researcher.docs has no time in the data: its age is not known, so it is not hidden. Only scratch-notes is.
  must(P().hidden.age === 1 && P().hidden.hand === 0, `hidden by age: ${P().hidden.age} (scratch-notes); researcher.docs, with no time in the data, is not`)
  // Both counts on the line: whole at this width, and at the narrowest left side only the counts are cut.
  must(inTree("csv-export"), `csv-export is in the tree`)
  choose("csv-export")
  app.press("-")
  app.settle()
  await until(() => (savedOrder().hidden ?? []).length === 1, "csv-export hidden")
  const bothLine = hiddenLine().slice(0, divider()).trim()
  const dividerWas = divider()
  down(dividerWas, 8)
  move(2, 8)
  up(2, 8)
  app.settle()
  const narrowLine = (app.screen().find((line) => line.slice(0, divider()).includes("· , settings")) ?? "").slice(0, divider()).trim()
  const narrowAt = divider()
  down(narrowAt, 8)
  move(dividerWas, 8)
  up(dividerWas, 8)
  app.settle()
  must(bothLine.startsWith("2 hidden (1 by hand, 1 by age) · , settings") && narrowLine.endsWith("· , settings") && narrowLine.startsWith("2 hidden") && divider() === dividerWas, `the hidden line "${bothLine}"; with the left side at its narrowest (divider at ${narrowAt}): "${narrowLine}"`)
  // csv-export back: shown dimmed, - on it, then hidden rows not shown again.
  app.press(",")
  app.press("down")
  app.press("enter")
  app.press("escape")
  app.settle()
  choose("csv-export")
  app.press("-")
  app.press(",")
  app.press("down")
  app.press("enter")
  app.press("escape")
  app.settle()
  await until(() => savedOrder().hidden === undefined && savedOrder().settings === undefined, "csv-export unhidden, show hidden off")
  // 0 days: never. The setting is the dialog's first entry.
  app.press(",")
  app.settle()
  // From 30 days, three steps back: 14, 7, never.
  for (let turns = 0; turns < 3; turns++) {
    app.press("left")
  }
  app.settle()
  await until(() => savedOrder().settings?.hideDays === 0, "hide days 0 saved")
  app.press("escape")
  app.settle()
  must(inTree("scratch-notes") && hiddenLine() === "", `"Hide rows inactive for" set to never: scratch-notes is back`)

  console.log(`\n--- S4. the settings dialog: , and the header's Settings button`)
  const gearAt = spot(" Settings ")
  app.click(gearAt.x + 2, gearAt.y)
  app.settle()
  show("   the settings dialog", 4, 44)
  const dialogS = app.screen().join("\n")
  const listed = ["Hide rows inactive for", "Show hidden rows", "Closed list keeps", "Closed list rows", "Details panel at start", "Data refresh", "New session tool", "New session launcher", "Restore all defaults", "Launchers on this host", "sunstack launch set"]
  must(dialogTitle().includes("Settings") && listed.every((one) => dialogS.includes(one)) && dialogS.includes("default: 30 days") && dialogS.includes("default: every 10 s"), `a click on Settings opens it: every setting with its default, restore, and the launchers read only (missing: ${listed.filter((one) => !dialogS.includes(one)).join(", ") || "none"}; title "${dialogTitle().trim()}")`)
  // Data refresh: the sixth entry, one step on.
  for (let turns = 0; turns < 5; turns++) {
    app.press("down")
  }
  app.press("enter")
  app.settle()
  await until(() => savedOrder().settings?.refresh === 15, "refresh saved")
  must(P().refreshMs === 15000, `Data refresh: every 15 s (${P().refreshMs} ms), saved`)
  // The closed list: its days go to sunstack org --json.
  const sunS0 = count(sunLog)
  app.press("up")
  app.press("up")
  app.press("up")
  app.press("enter")
  app.settle()
  await until(() => lines(sunLog, sunS0).some((line) => line.includes("org --json --closed-days 14")), "the read with --closed-days")
  await until(() => savedOrder().settings?.closedDays === 14, "closedDays saved")
  must(savedOrder().settings?.closedDays === 14, `Closed list keeps 14 days: the data is read with ${lines(sunLog, sunS0).filter((line) => line.includes("org")).pop()}`)
  // New session tool (the seventh entry): codex, as the dialog then preselects it for a free session.
  for (let turns = 0; turns < 4; turns++) {
    app.press("down")
  }
  app.press("enter")
  app.press("enter")
  app.settle()
  await until(() => savedOrder().settings?.tool === "codex", "the tool saved")
  app.press("escape")
  app.settle()
  choose("Free Sessions")
  app.press("N")
  app.settle()
  const spawnCodex = P().spawn
  app.press("escape")
  app.settle()
  must(spawnCodex.includes("--tool codex"), `New session on Free Sessions with the tool setting codex: ${spawnCodex}`)
  // Restore all defaults: the file has no settings left.
  app.press(",")
  app.settle()
  for (let turns = 0; turns < 9; turns++) {
    app.press("down")
  }
  app.press("enter")
  app.settle()
  await until(() => savedOrder().settings === undefined, "the defaults")
  app.press("escape")
  app.settle()
  must(P().refreshMs === 10000 && app.find("Settings ") !== null, `Restore all defaults: nothing left in the file, every 10 s again`)
  // The same by mouse: a click on a row moves the cursor there and takes the next value.
  app.press(",")
  app.settle()
  const refreshAt = app.find("Data refresh")
  must(refreshAt !== null && P().settingsAt === 0, `the settings dialog opens on its first row (${P().settingsAt})`)
  app.click((refreshAt?.x ?? 0) + 2, refreshAt?.y ?? 0)
  app.settle()
  await until(() => savedOrder().settings?.refresh === 15, "the refresh saved by a click")
  must(P().settingsAt === 5 && P().refreshMs === 15000 && app.screen().some((row) => row.includes("› Data refresh") && row.includes("every 15 s")), `a click on "Data refresh": its row has the cursor, every 15 s, saved`)
  const resetAt = app.find("Restore all defaults")
  app.click((resetAt?.x ?? 0) + 2, resetAt?.y ?? 0)
  app.settle()
  await until(() => savedOrder().settings === undefined, "the defaults by a click")
  must(P().settingsAt === 8 && app.find("› Restore all defaults") !== null && P().refreshMs === 10000, `a click on "Restore all defaults": nothing left in the file, every 10 s again`)
  // At this width the default goes on a second line of the same setting.
  app.resize(60, 36)
  app.settle()
  const wrapped = spot("default: every 10 s")
  must(wrapped.y === spot("Data refresh").y + 1, "the refresh default wraps below its label")
  app.click(wrapped.x + 2, wrapped.y)
  app.settle()
  must(P().settingsAt === 5 && P().refreshMs === 15000, "clicking the wrapped default changes Data refresh to 15 s")
  await until(() => savedOrder().settings?.refresh === 15, "the wrapped row's change is saved")
  app.press("escape")
  app.settle()
  if (made) {
    rmSync(scratch, { recursive: true, force: true })
  }
  process.exit(0)
}
show("1. started from the pane of picker-rewrite (--pane %9002): its row is selected, in view and tagged, 100x31")
console.log(`   the selection is on ${lit()}; the header holds the product, the host and the data's age: ${(app.screen()[0] ?? "").trim().replace(/ {3,}/, "  …  ")}`)

// ---- The left side's areas and the moving marks
const spin = app.find("picker-rewrite")
if (spin) {
  const one = app.cell(spin.x - 4, spin.y).text
  advance(130)
  redraw()
  app.settle()
  const two = app.cell(spin.x - 4, spin.y).text
  advance(130)
  redraw()
  app.settle()
  console.log(`\n--- 1a. the busy mark of picker-rewrite in "Active", read from one cell 130 ms apart: ${one} ${two} ${app.cell(spin.x - 4, spin.y).text}`)
  const waitingAt = app.find("release-plan")
  if (waitingAt) {
    const looks = new Set<string>()
    for (let tries = 0; tries < 8; tries++) {
      looks.add(app.cell(waitingAt.x - 4, waitingAt.y).dim ? "dim" : "full")
      advance(200)
      redraw()
      app.settle()
    }
    console.log(`   the waiting mark of release-plan pulses between: ${[...looks].join(" and ")}`)
  }
  console.log(execFileSync(process.execPath, [join(here, "check.ts"), "--still"], { encoding: "utf8" }).trimEnd())
}
pick("Lantern")
app.press("left")
app.settle()
console.log(`   Lantern closed, with a blocked session inside (open: ${open("Lantern")})`)
const blockedAt = app.find("schema-migration")
if (blockedAt) {
  app.click(blockedAt.x + 2, blockedAt.y)
  app.settle()
  show("1b. a click on schema-migration in \"Active\": Lantern and its role open, and the row is selected in the tree")
  console.log(`   the selection is on ${lit()}, Lantern open: ${open("Lantern")}, and the right side shows it: ${app.find("builder.api") !== null}`)
  advance(450)
}
app.press("{")
app.settle()
console.log(`   {: the keys are in "Active", on ${lit()}; then Down five times walks through it, past the gap, and on into the tree:`)
for (let turns = 0; turns < 6; turns++) {
  app.press("down")
  app.settle()
  console.log(`      ${lit()}`)
}
app.press("{")
app.press("}")
app.settle()
console.log(`   { then }: the first row of the tree: ${lit()}`)
let title = app.find("Active (")
if (title) {
  app.click(title.x + 2, title.y)
  app.settle()
  show("   a click on the title \"Active\" closes that area", 0, 6)
  app.click(title.x + 2, title.y)
  app.settle()
}

// ---- Three layouts: 190, 120 and 80 columns, for a session, a role and a folder
await screenAt(190, 40, "picker-rewrite", "1c. wide, 190x40, a session: the tree, the pane's box as wide as the pane, and the details beside it (the screen has 50 columns to spare, so they are open until the user closes them)")
await screenAt(190, 40, "builder.core", "    wide, a role: its sessions as a table and its board in the middle, details at the side")
const cells = app.screen().map((line, y) => (line.indexOf("csv-export", divider() + 2) >= 0 ? y : -1)).filter((y) => y >= 0)
if (cells.length > 0) {
  app.click(divider() + 6, cells[0] ?? 0)
  await read()
  console.log(`   a click on the table's row csv-export selects that session: ${lit()}`)
}
await screenAt(190, 40, "Orchard", "    wide, a team's folder: its sessions and the team's board in the middle, Board and Tasks as its tabs")
app.press("\\")
app.settle()
show("    \\ closes the side panel: the middle takes its room", 0, 8)
await saved()
console.log(`   the order file remembers the closed panel: ${readFileSync(orderFile, "utf8").includes('"panel": false')}`)
app.press("\\")
await saved()
console.log(`   \\ again: the panel is back: ${app.find("╭ Details") !== null}; in the order file: ${readFileSync(orderFile, "utf8").includes('"panel": true')}`)
const was2 = second()
hoverAt(was2, 10)
app.settle()
console.log(`   the column before the panel is empty at rest and a line under the pointer: "${app.cell(was2, 10).text}"`)
down(was2, 10)
move(was2 - 12, 10)
up(was2 - 12, 10)
app.settle()
console.log(`   that column dragged 12 columns left: it moved from column ${was2} to ${second()}`)
// ---- Round 8: no "Send to" bar, the pane's title, the message line, the footer and the help
const footerAt8: string[] = []
for (const [columns, rows] of [[190, 40], [120, 34], [80, 24]] as const) {
  app.resize(columns, rows)
  pick("picker-rewrite")
  await read()
  await readsDone()
  console.log(`\n--- R8a. ${columns}x${rows}, a session: parts of the "Send to" bar on the screen: ${barParts().length === 0 ? "none" : barParts().join(", ")}; the focus stops are the tree and the pane (Tab from the tree: ${(app.press("tab"), app.settle(), app.focused())}, Tab again: ${(app.press("tab"), app.settle(), app.focused())})`)
  console.log(`   the pane's title, with the tmux target and the buttons: ${paneTitle()}`)
  console.log(`   the pane's box is ${paneBox()}; the word "live" is on the screen ${liveWords()} time(s); the buttons: ${probe().tools}`)
  footerAt8.push(`${columns} columns, a session selected: ${footerLine()}`)
  app.focus("view")
  app.settle()
  footerAt8.push(`${columns} columns, the focus on the pane: ${footerLine()}`)
  app.focus("tree")
  pick("builder.core")
  app.settle()
  footerAt8.push(`${columns} columns, a role selected:    ${footerLine()}`)
  pick("picker-rewrite")
}
app.resize(190, 40)
await read()
console.log("\n--- R8b. the footer by width and by what is selected. `? help` is always its last hint:")
for (const line of footerAt8) {
  console.log(`   ${line}`)
}
app.press("{")
app.settle()
console.log(`   190 columns, the keys in "Active":   ${footerLine()}`)
app.press("}")
pick("picker-rewrite")
app.resize(60, 20)
app.settle()
console.log(`   60 columns, the tree alone:        ${footerLine()}`)
app.resize(190, 40)
await read()

// A key outside live mode sends nothing, whatever has the focus.
const sent8 = count(tmuxLog)
for (const where of ["tree", "view"]) {
  app.focus(where)
  for (const key of ["1", "2", "y", "n", "x", "escape", "space", "backspace"]) {
    app.press(key)
  }
  app.settle()
}
await observe()
pick("picker-rewrite")
await read()
console.log(`\n--- R8c. 1, 2, y, n, x, Esc, space and Backspace pressed with the focus on the tree, then on the pane: calls the stand-in tmux got: ${count(tmuxLog) - sent8}`)

const inPeek = app.find("stand-in pane")
if (inPeek) {
  app.click(inPeek.x + 10, inPeek.y + 2)
}
app.settle()
show("R8d. a click in the pane at 190x40: live mode. The title names the session and its tmux target", 0, 20)
console.log(`   ${(app.screen()[app.screen().length - 1] ?? "").trimEnd()}`)
console.log(`   the title: ${paneTitle()}`)
console.log(`   the word "live" on the whole screen, in any case: ${liveWords()}; the footer is only: "${footerLine()}"; the pane's frame is ${border()}`)
app.type("ok")
await until(() => count(tmuxLog) >= sent8 + 2, "the live keys")
printed("   ok typed in live mode: the stand-in got", lines(tmuxLog, sent8))
app.resize(80, 24)
await read()
console.log(`   resized to 80x24 in live mode, the title keeps the target and the way out: ${paneTitle()}`)
app.resize(190, 40)
await read()
app.press("ctrl+]")
app.settle()
showMessage("R8e. ctrl+]: live mode is left, and the message line says so for a few seconds")
console.log(`   the header is as it was: ${(app.screen()[0] ?? "").trim().replace(/ {3,}/, "  …  ")}`)
advance(4200)
redraw()
app.settle()
console.log(`   4.2 seconds later the message line is: "${message()}"`)
// The typed text is in the stand-in pane's file: the later steps start from a clean pane.
rmSync(join(scratch, "pane-%9002.txt"), { force: true })
rmSync(tmuxLog, { force: true })
tick()
await readsDone()

// The help box.
app.focus("tree")
app.press("?")
app.settle()
show("R8f. ? opens the help box: every key and every mouse action")
app.press("pagedown")
app.press("pagedown")
app.settle()
show("    Page Down twice in it: the rest", 2, 38)
app.press("?")
app.settle()
console.log(`   ? again closes it: ${app.find("Keys and mouse") === null}; the selection is still on ${lit()}`)
app.resize(80, 24)
app.settle()
const helpAt = { x: (app.screen()[23] ?? "").lastIndexOf("? help"), y: 23 }
console.log(`   at 80x24 the footer is "${footerLine()}"; hints that did not fit are in the box only`)
hoverAt(helpAt.x + 1, helpAt.y)
app.settle()
console.log(`   the pointer on "? help": ${look(helpAt.x, helpAt.y)}`)
down(helpAt.x + 1, helpAt.y)
app.settle()
console.log(`   while the button is down on it: ${look(helpAt.x, helpAt.y)}`)
move(helpAt.x + 1, helpAt.y - 4)
up(helpAt.x + 1, helpAt.y - 4)
app.settle()
console.log(`   dragged off it and released: the help box did not open: ${app.find("Keys and mouse") === null}`)
app.click(helpAt.x + 1, helpAt.y)
app.settle()
console.log(`   a click on it opens the box: ${app.find("Keys and mouse") !== null}`)
app.press("escape")
app.resize(190, 40)
app.focus("tree")
app.settle()

// A session with a long name and no time, as real data has them: the name is cut, the time is a dash.
app.resize(100, 31)
app.settle()
const treeWas = tree()
const longer = JSON.parse(sample)
longer.free[0].sessions.push({
  tool: "claude",
  session_id: "sess-r7-long",
  name: "Glasshouse setup ⑂ ledger and the long tail of a raw name",
  cwd: longer.free[0].group,
  status: "blocked",
  reach: "local",
  pane: "%9050",
  where: "kite:2.1",
})
apply(JSON.stringify(longer))
redraw()
app.settle()
show("R7d. \"Active\" with a session that has a long name and no time: the name is cut with an ellipsis, and the time column holds a dash", 1, 10)
console.log(`   it is last of those that wait, after the longest wait: its time is not known`)
reach("kite", "Glasshouse")
app.settle()
console.log(`   its row in the tree has the same name, cut where that row ends: "${(app.screen()[treeRow("Glasshouse").y] ?? "").slice(0, divider()).trimEnd()}"`)
pick("kite")
app.press("left")
apply(sample)
redraw()
app.settle()

// The busy rows of "Active" are by name: other times of last activity do not move them.
/** The busy rows of "Active": the lines after its gap, up to the empty row before the tree's title. */
const busyLines = () => {
  const all = app.screen()
  const from = all.findIndex((line) => line.includes("Active ("))
  const to = probe().tree.y
  const rows = all.slice(from + 1, to - 1).map((line) => line.slice(0, divider()).trim())
  return rows.slice(rows.indexOf("") + 1)
}
const workingRows = () => busyLines().map((line) => line.replace(/^\S+ \S+ /, "").split("  ")[0] ?? "")
const wasWorking = workingRows()
const shifted = JSON.parse(sample)
let turn = 0
const shift = (value: unknown) => {
  if (Array.isArray(value)) {
    value.forEach(shift)
  } else if (value && typeof value === "object") {
    const one = value as { status?: string; activity?: { last_active?: string } }
    if (one.status === "busy" && one.activity) {
      one.activity.last_active = `2026-12-08T1${(turn++ * 3) % 9}:00:00Z`
    }
    Object.values(value).forEach(shift)
  }
}
shift(shifted)
apply(JSON.stringify(shifted))
redraw()
app.settle()
const times = () => busyLines().map((line) => line.split(" ").pop() ?? "")
const newTimes = times()
console.log(`\n--- R7e. the busy rows of "Active" are sorted by name: ${wasWorking.join(", ")}`)
console.log(`   after a refresh with other times of last activity for the ${turn} busy sessions: ${workingRows().join(", ")} (unchanged: ${workingRows().join() === wasWorking.join()}; their times now: ${newTimes.join(", ")})`)
apply(sample)
redraw()
app.settle()

// A closed folder with a busy session inside: the running mark is in the busy column.
pick("Orchard")
app.press("left")
app.settle()
{
  const all = app.screen()
  // This host's title line holds the count columns' heads now.
  const titleRow = all.findIndex((line) => line.includes("demo-host ("))
  const column = (all[titleRow] ?? "").indexOf("●")
  const y = treeRow("Orchard").y
  const marks: string[] = []
  for (let tries = 0; tries < 3; tries++) {
    marks.push(app.cell(column - 1, y).text)
    advance(130)
    redraw()
    app.settle()
  }
  console.log(`\n--- R7f. Orchard closed, with a busy session inside: "${(app.screen()[y] ?? "").slice(0, divider()).trimEnd().replace(/[⠀-⣿]/g, "S")}" (S is the running mark)`)
  console.log(`   the busy column is under the ● of the title row, at column ${column}: its count there is ${app.cell(column, y).text}, and the cell before it, read 130 ms apart: ${marks.join(" ")} (${look(column - 1, y).replace(/ bg.*$/, "")}, dim: ${app.cell(column - 1, y).dim})`)
  console.log(`   nothing runs after the name: "${(app.screen()[y] ?? "").slice(0, column - 8).trimEnd()}"`)
}
app.press("right")
app.settle()

// A closing action in a folder that is not on this machine, and with no sunstack at all.
{
  const closedWas = closing().length
  const sunWas = count(sunLog)
  rmSync(join(scratch, "sandbox", "kite"), { recursive: true })
  rmSync(join(scratch, "work", "harbor"), { recursive: true })
  reach("kite", "kite-experiments")
  menuOn("kite-experiments", 4)
  app.press("enter")
  app.settle()
  show("R7g. \"Kill session…\" on a session whose folder is not on this machine: it says so, and there is no confirm button", 8, 20)
  app.press("enter")
  await dialogClosed()
  pick("kite")
  app.press("left")
  menuOn("Harbor", 0)
  app.press("enter")
  await until(() => app.find("  Done  ") !== null, "the answer")
  show("    \"Clean up…\" on a team whose folder is not there", 9, 16)
  app.press("enter")
  await dialogClosed()
  pick("Harbor")
  app.press("]")
  await until(() => app.find("It could not run") !== null, "the tasks")
  const told = app.screen().findIndex((line) => line.includes("It could not run"))
  console.log(`   the Tasks tab of that team's folder: "${app.screen().slice(told, told + 2).map((line) => line.slice(divider() + 1).replace(/[│┃┊]/g, "").trim()).join(" ")}"`)
  app.press("[")
  console.log(`   the stand-in sunstack was not called for any of the three: ${count(sunLog) === sunWas}, calls that close: ${closing().length - closedWas}`)
  mkdirSync(join(scratch, "sandbox", "kite"), { recursive: true })
  mkdirSync(join(scratch, "work", "harbor"), { recursive: true })
  // No sunstack on the path: only the dry run of clean is tried, which closes nothing.
  const path = process.env.PATH
  process.env.PATH = `${bin}:/usr/bin:/bin`
  renameSync(join(bin, "sunstack"), join(bin, "sunstack.off"))
  const real = spawnSync("/bin/sh", ["-c", "command -v sunstack"], { encoding: "utf8" }).stdout.trim()
  if (real === "") {
    menuOn("Orchard", 0)
    app.press("enter")
    await until(() => app.find("  Done  ") !== null, "the answer")
    show("    with no sunstack on the path, the folder being there: the error names the command", 9, 16)
    app.press("enter")
    await dialogClosed()
  } else {
    console.log(`   (skipped: a sunstack is at ${real.replace(process.env.HOME ?? "", "~")} even on the short path)`)
  }
  renameSync(join(bin, "sunstack.off"), join(bin, "sunstack"))
  process.env.PATH = path
  pick("Harbor")
  app.press("left")
  pick("picker-rewrite")
  app.settle()
  console.log(`   the tree is as it was before these steps: ${tree() === treeWas}`)
  app.resize(190, 40)
  app.settle()
}

// A resize keeps the selection and, while the pane stays on the screen, live mode.
pick("picker-rewrite")
await read()
{
  app.focus("view")
  app.press("enter")
  app.settle()
  const state = () => `live: ${isLive()}, selected: ${lit().replace(" you are here", "")}`
  console.log(`\n--- Enter on the pane at 190 columns: ${state()}`)
  app.resize(120, 34)
  await read()
  console.log(`   resized to 120: ${state()}`)
  app.resize(190, 40)
  await read()
  console.log(`   back to 190: ${state()}`)
  app.resize(60, 20)
  app.settle()
  app.resize(190, 40)
  await read()
  console.log(`   to 60 and back to 190 (the pane is not drawn at 60, so live mode ends there): ${state()}; the message line: "${message()}"`)
  // The main view's scrollbar is one column away from the side panel's divider.
  pick("builder.core")
  await until(() => app.find("Reading the board…") === null, "the board")
  app.resize(190, 16)
  app.settle()
  const bars = thumbRows(second() - 1)
  if (bars.length > 0) {
    const track = (bars[bars.length - 1] ?? 0) + 2
    const line = () => (app.screen()[6] ?? "").slice(divider() + 2, divider() + 40).trim()
    const was = line()
    app.click(second() - 1, track)
    app.settle()
    console.log(`   at 190x16 a click on the track of the main view's scrollbar, in the column before the one that drags the side panel, pages the view ("${was}" became "${line()}"), and the side panel stays open: ${app.find("╭ Details") !== null}`)
  }
  app.resize(190, 40)
  pick("picker-rewrite")
  await read()
  app.focus("tree")
}
await screenAt(120, 34, "picker-rewrite", "1d. medium, 120x34, a session: two columns, its information and its pane, no tab row")
await screenAt(120, 34, "builder.core", "    medium, a role: its sessions and its board, no tab row")
await screenAt(120, 34, "Orchard", "    medium, a team's folder: Board and Tasks, its two views")
await screenAt(80, 24, "picker-rewrite", "1e. 80x24, a session")
await screenAt(80, 24, "builder.core", "    80x24, a role")
await screenAt(80, 24, "Orchard", "    80x24, a folder")
app.resize(60, 20)
app.settle()
show("    narrow, 60x20: the left side only")
app.resize(100, 34)
pick("notes")
app.settle()
show("1f. two folders named notes, told apart by their parent folder; the folders with no session in one closed group at the end", 4, 30)
pick("No sessions")
app.press("right")
app.press("down")
app.press("down")
app.settle()
const groupAt = row("No sessions").y
show("    the group opened", groupAt - 3, groupAt + 3)
console.log(`   it holds the two teams with no session: ${app.find("Attic") !== null && app.find("Cellar") !== null}`)
pick("No sessions")
app.press("left")
// The rest of the check is about the tree: "Active" is closed to leave it the room.
app.resize(100, 31)
for (const name of ["Active ("]) {
  title = app.find(name)
  if (title) {
    app.click(title.x + 2, title.y)
    app.settle()
  }
}
pick("Lantern")
app.press("left")
pick("Orchard")
app.settle()
show("2. \"Active\" closed, for the steps that follow")

app.type("l")
app.press("right")
app.settle()
show("2. keys: l jumps to Lantern, right opens it", 16, 22)
app.press("left")

// ---- Clicks
let at = row("Harbor")
app.click(at.x + 3, at.y)
app.settle()
show("3. one click on Harbor's name (not its triangle): selected and opened", at.y, at.y + 3)
advance(450)
app.click(at.x + 3, at.y)
app.settle()
console.log(`   a second click a moment later closes it: open ${open("Harbor")}`)
advance(450)
app.click(at.x + 3, at.y)
app.click(at.x + 3, at.y)
app.settle()
console.log(`   a fast double click on it toggles once, not twice: open ${open("Harbor")}`)
advance(450)
app.click(at.x + 3, at.y)
app.settle()
at = row("studio-mini")
advance(450)
app.click(at.x + 4, at.y)
app.settle()
console.log(`   a click on a host row closes it: ${!open("studio-mini")}, and it is selected: ${lit().startsWith("studio-mini")}`)
advance(450)
app.click(at.x + 4, at.y)
app.settle()

const before = divider()
hoverAt(before - 1, 8)
app.settle()
console.log(`\n--- 4. the pointer one column left of the divider: it is drawn ${app.cell(before, 8).text} in ${app.cell(before, 8).fg} (it was ┊ in #6e7681)`)
down(before - 1, 8)
move(before + 6, 9)
move(before + 13, 10)
app.settle()
show("   grabbed there and dragged: the divider follows, drawn in the accent color", 8, 10)
up(before + 13, 10)
app.settle()
console.log(`   after the drag: the divider went from column ${before} to column ${divider()}`)
down(divider() + 1, 8)
move(99, 8)
up(99, 8)
app.settle()
console.log(`   grabbed one column right of it and dragged to the right edge: it stops at column ${divider()}, ${widths()}`)
down(divider(), 8)
move(2, 8)
up(2, 8)
app.settle()
console.log(`   dragged to the left edge: it stops at column ${divider()}, ${widths()}`)
down(divider(), 8)
move(before, 8)
up(before, 8)
app.settle()

// ---- Press, click and drag on a role row
let role = row("builder.core")
const shut = tree()
down(role.x + 3, role.y)
app.settle()
console.log(`\n--- 5. a press on builder.core selects it at once: ${lit().startsWith("builder.core")}, and nothing has opened or closed yet: ${open("builder.core") && tree().split("\n").length === shut.split("\n").length}`)
up(role.x + 3, role.y)
app.settle()
console.log(`   the release on the same row is a click, not a drag: it closed (open ${open("builder.core")}), no "moving" line: ${app.find("moving") === null}`)
advance(450)
app.click(role.x + 3, role.y)
app.settle()
advance(450)
const sibling = row("release-plan")
down(role.x + 3, role.y)
for (let y = role.y + 1; y <= sibling.y; y++) {
  move(role.x + 3, y)
}
app.settle()
show("6. builder.core dragged down over pm.lead: it stays put, a line shows where it lands, other rows dim", 0, 20)
const mark = row("release-plan")
const far = row("kite")
console.log(`   the row above the gap is underlined: ${look(mark.x, mark.y)}; its empty cells: ${look(mark.x + 20, mark.y)}`)
console.log(`   the dragged row is ${app.cell(1, row("builder.core").y).bg}; a row it cannot go to (kite) is ${look(far.x, far.y)}`)
apply(sample)
app.settle()
console.log(`   after a refresh in the middle of the drag the line is still there: ${app.cell(mark.x + 20, mark.y).underline}`)
up(role.x + 3, sibling.y)
await saved()
show("   after the release: builder.core is below pm.lead", 2, 12)
role = row("reviewer.core")
down(role.x + 3, role.y)
move(role.x + 3, role.y + 1)
app.settle()
const lined = app.cell(role.x + 20, row("verifier.app").y).underline
app.press("escape")
up(role.x + 3, role.y + 1)
await saved()
console.log(`   reviewer.core dragged one row down (line shown: ${lined}), then Escape: still on row ${row("reviewer.core").y}, order file unchanged: ${!readFileSync(orderFile, "utf8").includes('"verifier.app",\n      "reviewer.core"')}`)
at = row("Orchard")
down(at.x + 3, at.y)
move(at.x + 3, at.y + 3)
up(at.x + 3, at.y + 3)
app.settle()
showMessage("   a drag of the current folder")
const folder = row("Harbor")
const above = row("atlas")
down(folder.x + 2, folder.y)
for (let y = folder.y - 1; y >= above.y; y--) {
  move(folder.x + 2, y)
}
up(folder.x + 2, above.y)
await saved()
show("   Harbor dragged above atlas, a folder of its own tier: it moved", 14, 22)
// Round 12b: the order the user gives wins over the tiers. A folder goes past folders that need a
// look, onto the current folder (it lands under it), and a release off the tree cancels.
// Since round 15 a host's folders are at the first indent under its title line, with no guide.
const tops = () => hostFolders(tree().split("\n")).map((one) => one.name).join(", ")
const tops0 = tops()
const orderStart = existsSync(orderFile) ? readFileSync(orderFile, "utf8") : ""
const kiteAt = treeRow("kite")
down(kiteAt.x + 2, kiteAt.y)
for (let y = kiteAt.y - 1; y >= treeRow("Lantern").y; y--) {
  move(kiteAt.x + 2, y)
}
app.settle()
const gap = treeRow("Lantern").y - 1
must(app.cell(kiteAt.x + 20, gap).underline === true && app.find("release to drop it before Lantern") !== null, `kite (busy) dragged up onto Lantern (blocked): the insertion line is under the row above Lantern (${look(kiteAt.x + 20, gap)}), and the message line says "${message()}"`)
show("   kite held over Lantern", gap - 2, gap + 6)
up(kiteAt.x + 2, treeRow("Lantern").y)
await saved()
must(treeRow("kite").y < treeRow("Lantern").y && readFileSync(orderFile, "utf8").indexOf('/sandbox/kite"') < readFileSync(orderFile, "utf8").indexOf('/work/lantern"'), `released: kite is above Lantern, and the order file holds it. Folders before: ${tops0}; now: ${tops()}`)
// The current folder: the first row at the first indent under this host's title.
const first15 = hostFolders(tree().split("\n"))[0]
const current12 = tree().split("\n")[first15?.index ?? 0] ?? ""
const harborAt = treeRow("Harbor")
const firstAt = 2 + (first15?.index ?? 0)
down(harborAt.x + 2, harborAt.y)
for (let y = harborAt.y - 1; y >= firstAt; y--) {
  move(harborAt.x + 2, y)
}
app.settle()
// Orchard is open: the line is under its last row, right over the folder after it.
const lineAt = (hostFolders(tree().split("\n"))[1]?.index ?? 0) + 2 - 1
must(app.cell(harborAt.x + 20, lineAt).underline === true, `Harbor dragged onto the current folder ("${current12.trim().slice(0, 30)}"): the line is under it, so Harbor lands second: "${message()}"`)
up(harborAt.x + 2, firstAt)
await saved()
must(tops().split(", ")[1] === "Harbor", `released there: ${tops()}`)
const atlasAt = treeRow("atlas")
const order0 = readFileSync(orderFile, "utf8")
const tops1 = tops()
down(atlasAt.x + 2, atlasAt.y)
move(atlasAt.x + 2, atlasAt.y - 2)
move(divider() + 20, atlasAt.y - 2)
app.settle()
const offLine = app.screen().slice(2, -2).some((line, index) => app.cell(5, index + 2).underline)
up(divider() + 20, atlasAt.y - 2)
await saved()
must(!offLine && readFileSync(orderFile, "utf8") === order0 && tops() === tops1, `atlas dragged up two rows, then off the tree to the right and released there: no line was shown off the tree (${!offLine}), the order and the file did not change: ${tops()}`)
const roleAt = treeRow("reviewer.core")
const roleRows = () => ["builder.core", "pm.lead", "reviewer.core", "verifier.app"].map((name) => `${name} ${treeRow(name).y}`).join(", ")
const roles0 = roleRows()
down(roleAt.x + 3, roleAt.y)
for (let y = roleAt.y - 1; y >= treeRow("pm.lead").y; y--) {
  move(roleAt.x + 3, y)
}
up(roleAt.x + 3, treeRow("pm.lead").y)
await saved()
must(treeRow("reviewer.core").y < treeRow("pm.lead").y, `a role: reviewer.core dragged onto pm.lead lands above it: ${roles0} became ${roleRows()}`)
// The order as it was, so what follows reads as before.
writeFileSync(orderFile, orderStart || "{}\n")
loadOrder()
apply(sample)
redraw()
app.settle()

// ---- A session: one click, the Overview
at = row("picker-rewrite")
let reads = count(readLog)
app.click(at.x + 2, at.y)
await read()
show("7. one click on a session: selected, and the Overview shows its information and its pane")
console.log(`   no menu opened: ${!menuOpen()}; focus is on ${app.focused()}; no tab row: ${app.find(" Overview ") === null}; the buttons of the pane's title: ${probe().tools}`)
printed("   the pane was read with one call", lines(readLog, reads).slice(0, 1))
console.log("   the pane's colors, read back from the screen's cells:")
console.log(`      "stand-in pane" (bold cyan, SGR 1 and 36): ${lookOf("stand-in pane")}`)
console.log(`      "ok" (green, 32): ${lookOf("ok step")}`)
console.log(`      "warning" (256 colors, 38;5;208): ${lookOf("warning")}`)
console.log(`      " 1 " (reverse, 7): ${lookOf(" 1  Yes")}`)
console.log(`      "No" (true color, 38;2;255;123;114): ${lookOf("No")}`)
console.log(`      the prompt ">" (blue background, 44): ${lookOf("> ")}`)
const prompt = app.find("> ")
if (prompt) {
  console.log(`      the pane's cursor, two columns in: ${look(prompt.x + 2, prompt.y)}`)
}
const cut = app.find("›")
console.log(`   the pane is 70 columns and the peek 50: the wide row is cut with ${cut ? `a › in ${app.cell(cut.x, cut.y).fg}` : "no mark"}, and the link's escape sequence is gone: ${app.find("(a link)") !== null && app.find("example.com") === null}`)

advance(450)
const steady = tree()
let calls = log()
app.click(at.x + 2, at.y)
advance(600)
app.click(at.x + 2, at.y)
await observe()
console.log(`\n--- 8. two slow clicks on picker-rewrite do not jump: ${log() === calls}`)
advance(450)
app.click(at.x + 2, at.y)
const between = tree()
app.click(at.x + 2, at.y)
await until(() => log().includes("switch-client -t %9002"), "tmux is called")
await until(() => app.find("went to picker-rewrite") !== null, "the went-to line")
showMessage("   a fast double click goes to its pane, and the app is still running")
console.log(`   the stand-in tmux was called with: ${log()}`)
console.log(`   the tree did not change between the two clicks or after: ${between === steady && tree() === steady}`)

// ---- The menu
pick("picker-rewrite")
app.press("enter")
await read()
show("9. the menu after Enter on picker-rewrite: three actions, the one that kills apart, under a rule", 6, 16)
apply(sample)
app.settle()
console.log(`   after a refresh the menu is still open: ${menuOpen()}`)
let item = app.find("Copy tmux target")
if (item) {
  hoverAt(item.x + 2, item.y)
  app.settle()
  console.log(`   the pointer over "Copy tmux target" moves the highlight there: ${app.screen().find((line) => line.includes("›") && line.includes("│ ›"))?.includes("Copy") ?? false}`)
  app.click(item.x + 2, item.y)
  app.settle()
  showMessage(`   a click on it picks it: copied ${JSON.stringify(app.copied())}`)
}
const selected = lit()
at = row("tui-proto")
rightClick(at.x + 3, at.y)
app.settle()
show("   a right click on tui-proto: it is selected first, and the menu opens at the pointer", 12, 22)
console.log(`   the selection went from ${selected} to ${lit()}`)
const held = lit()
at = row("csv-export")
app.click(at.x + 2, at.y)
app.settle()
console.log(`   a click on another row while the menu is open only closes it: menu ${menuOpen() ? "open" : "closed"}, still on ${lit() === held ? held : lit()}, focus on ${app.focused()}`)
app.resize(80, 14)
pick("tui-proto")
app.settle()
at = row("tui-proto")
rightClick(at.x + 12, at.y)
app.settle()
show("   at 80x14, a right click near the bottom: the menu stays inside the screen")
app.press("escape")
app.resize(100, 31)
app.settle()
const menuUp = () => (menuOpen() ? ["a menu"] : [])
console.log(`   the session's menu holds only what acts on it: no "Close menu", no "Peek at its pane" (${app.find("Close menu") === null && app.find("Peek") === null})`)
pick("pm.lead")
const wasOpen = open("pm.lead")
app.press("enter")
app.settle()
console.log(`   Enter on a role (pm.lead) folds it and opens no menu: open ${wasOpen} -> ${open("pm.lead")}, menu: ${menuUp().join() || "none"}`)
app.press("enter")
app.settle()
at = treeRow("pm.lead")
rightClick(at.x + 3, at.y)
app.settle()
show("   a right click on the role: only its real action, no Expand or Collapse", at.y, at.y + 5)
app.press("escape")
at = treeRow("Orchard")
rightClick(at.x + 3, at.y)
app.settle()
show("   a right click on a team's folder", at.y, at.y + 5)
app.press("escape")
at = treeRow("atlas")
rightClick(at.x + 3, at.y)
app.settle()
// Since round 16 a folder with no team has a menu too: a new session there.
const atlasMenu = app.screen().some((line) => line.includes("› New session…")) && !app.screen().some((line) => line.includes("Clean up…"))
console.log(`   a right click on a folder with no team (atlas) selects it and opens only "New session…": selected ${lit()}, ${atlasMenu}`)
app.press("escape")
app.settle()
pick("picker-rewrite")
app.settle()

// ---- Hover
pick("picker-rewrite")
await read()
reads = count(readLog)
at = row("Harbor")
hoverAt(at.x + 3, at.y)
app.settle()
console.log(`\n--- 10. the pointer over Harbor: its row's background is ${app.cell(at.x + 3, at.y).bg}, the selected row's is ${app.cell(1, row("picker-rewrite").y).bg}`)
console.log(`   the selection is still on ${lit()}, and no pane was read for it: ${count(readLog) === reads}`)
hoverAt(at.x + 3, at.y + 1)
app.settle()
console.log(`   the pointer one row down: Harbor's background is ${app.cell(at.x + 3, at.y).bg} again`)
let spot = app.find(" Details ")
if (spot) {
  hoverAt(spot.x + 2, spot.y)
  app.settle()
  console.log(`   over the Details button: ${look(spot.x + 2, spot.y)}`)
}
spot = { x: (app.screen()[app.screen().length - 1] ?? "").indexOf("/ filter"), y: app.screen().length - 1 }
hoverAt(spot.x + 2, spot.y)
app.settle()
console.log(`   over a footer hint: background ${app.cell(spot.x + 2, spot.y).bg}`)

// ---- Scrollbars and the wheel
app.resize(100, 14)
pick("release-plan")
app.settle()
show("11. at 100x14 the tree is longer than its pane: its scrollbar is the heavy part of the divider's line")
/** The first row of the tree as text. */
function firstRow() {
  const lines = app.screen()
  const y = probe().tree.y
  return (lines[y] ?? "").slice(0, 30).trim()
}
let thumbs = lineThumb()
if (thumbs.length > 0) {
  const x = divider()
  const top = thumbs[0] ?? 0
  const below = (thumbs[thumbs.length - 1] ?? 0) + 2
  const first = firstRow()
  console.log(`   one line between the two sides, not three: the cells of a thumb row, from two columns left of it to one right: "${[x - 2, x - 1, x, x + 1].map((at) => app.cell(at, top).text).join("")}", and of a row below the thumb: "${[x - 2, x - 1, x, x + 1].map((at) => app.cell(at, below).text).join("")}"`)
  console.log(`   the thumb is ${app.cell(x, top).text} in ${app.cell(x, top).fg} on rows ${thumbs[0]} to ${thumbs[thumbs.length - 1]}; the rest of the line is ${app.cell(x, below).text} in ${app.cell(x, below).fg}`)
  down(x, top)
  move(x, top + 2)
  app.settle()
  console.log(`   the thumb dragged two rows down: the first row went from "${first}" to "${firstRow()}", and the divider stayed at column ${divider()}`)
  up(x, top + 2)
  app.wheel(5, 8, "up")
  app.wheel(5, 8, "up")
  app.settle()
  const line = divider()
  const off = (lineThumb()[lineThumb().length - 1] ?? 0) + 2
  down(line, off)
  move(line + 4, off)
  up(line + 4, off)
  app.settle()
  console.log(`   the same line grabbed below the thumb and dragged four columns right moves the divider: from column ${line} to ${divider()}, and the first row is still "${firstRow()}"`)
  down(divider(), off)
  move(line, off)
  up(line, off)
  app.settle()
  const onThumb = lineThumb()[0] ?? 0
  down(line, onThumb)
  move(line + 4, onThumb)
  up(line + 4, onThumb)
  app.settle()
  console.log(`   grabbed on the thumb and dragged sideways it moves the divider too, and does not scroll: from column ${line} to ${divider()}, the first row is still "${firstRow()}"`)
  down(divider(), onThumb)
  move(line, onThumb)
  up(line, onThumb)
  app.settle()
  console.log(`   the selection did not move: ${lit()}`)
}
app.press("\\")
app.settle()
show("   the details of a session in place of its pane (\\, or the Details button), longer than the card: a scrollbar on the card's right edge", 2, 12)
thumbs = thumbRows(98)
if (thumbs.length > 0) {
  const top = thumbs[0] ?? 0
  down(98, top)
  move(98, top + 4)
  up(98, top + 4)
  app.settle()
  show("   its thumb dragged down: the details scrolled", 2, 12)
}
app.wheel(70, 6, "up")
app.wheel(70, 6, "up")
app.wheel(5, 6, "down")
app.settle()
console.log(`   the wheel over each side scrolls that side only, and the selection is still ${lit()}`)
app.press("\\")
app.resize(80, 24)
app.press("home")
app.settle()
show("12. at 80x24")
app.resize(60, 14)
app.settle()
show("    at 60x14: the tree only")
app.resize(100, 31)
app.settle()
const wideAt = divider()
down(wideAt, 8)
move(2, 8)
up(2, 8)
app.settle()
show("    at 100x31 with the tree dragged to its least width: busy and the total are dropped, blocked and waiting stay", 0, 12)
down(divider(), 8)
move(wideAt, 8)
up(wideAt, 8)
app.settle()
app.resize(100, 30)
app.press("home")
app.settle()

// ---- The peek and its history. No key outside live mode is sent
pick("picker-rewrite")
await read()
reads = count(readLog)
tick()
advance(1100)
tick()
await until(() => count(readLog) > reads, "the pane is read again")
console.log(`\n--- 13. the pane is read again on the timer's turn, once a second: ${count(readLog) - reads} more read`)
app.wheel(70, 14, "up")
app.wheel(70, 14, "up")
await until(() => app.find("history line") !== null, "the history")
show("   the wheel up over the peek: the pane's history above its screen (capture-pane -S)", 10, 16)
printed("   the last read", lines(readLog).slice(-1))
app.wheel(70, 14, "down")
app.wheel(70, 14, "down")
await readsDone()
// The peek's scrollbar is on the card's right edge: its thumb goes back through the history too.
const edge = 98
const thumbAt = thumbRows(edge)[0] ?? -1
if (thumbAt > 0) {
  down(edge, thumbAt)
  move(edge, thumbAt - 6)
  up(edge, thumbAt - 6)
  await until(() => app.find("history line 2") !== null, "the history by the thumb")
  console.log(`   the peek's scrollbar thumb dragged up six rows: history shown ${app.find("history line 2") !== null}`)
  // The track's last row, below the thumb: each click pages down.
  const last = paneBottom() - 1
  for (let turns = 0; turns < 3; turns++) {
    app.click(edge, last)
    await readsDone()
  }
  console.log(`   clicks on its track below the thumb page back down: the pane's end is shown: ${app.find("Do you want to apply") !== null}`)
}
app.focus("view")
app.press("right")
app.settle()
show("   Right on the peek scrolls it sideways: a mark at the left edge too", 13, 15)
app.press("left")
app.focus("tree")
let sent = count(tmuxLog)
for (const key of ["1", "y", "escape"]) {
  app.press(key)
}
await observe()
printed("   1, y and Esc pressed while the tree has the focus: the stand-in got", lines(tmuxLog, sent))

app.press("tab")
app.settle()
show("14. after Tab: the focus is on the pane (its border is lit). Two areas, each in its own box: the information and the pane")
console.log(`   focus is on ${app.focused()}, the pane box's border is ${border()}, the tree's highlight is ${app.cell(1, row("picker-rewrite").y).bg}`)
// Since round 16 n goes to the next session that needs the user, wherever the focus is: it is
// pressed apart, after the others, and the selection put back.
for (const key of ["1", "2", "3", "y", "escape"]) {
  app.press(key)
}
await observe(400)
printed(`   1, 2, 3, y and Esc pressed with the focus on the pane: the stand-in got (focus now on ${app.focused()})`, lines(tmuxLog, sent))
app.press("tab")
app.press("n")
await observe(400)
printed(`   n with the focus on the pane selects ${row("schema-migration") && lit()}, and the stand-in got`, lines(tmuxLog, sent))
// Back as the steps after expect it: picker-rewrite selected, the focus on the tree.
pick("picker-rewrite")
app.settle()

// The pane vanishes between two reads.
writeFileSync(join(scratch, "gone-%9002"), "")
// The timer's turn reads the pane again once its last read is a second old.
await until(() => (tick(), app.find("its pane %9002 cannot be read") !== null), "the pane is gone")
show("16. the pane closes behind the dashboard: the Overview keeps the information and says why there is no pane, with the last reply", 2, 16)
app.focus("view")
app.press("enter")
app.settle()
showMessage("    Enter on it: live mode is refused")
console.log(`   the stand-in tmux got no send-keys: ${count(tmuxLog) === sent}`)
rmSync(join(scratch, "gone-%9002"))
// The timer's turn reads the pane once a second: a few turns, since one read may be under way.
await until(() => (tick(), app.find("stand-in pane") !== null), "the pane is back")
console.log(`   the pane is back on a later read: ${app.find("stand-in pane") !== null}, with its Type button again: ${paneTitle()}`)
app.focus("tree")
reads = count(readLog)
/** Opens a folder and its first level with the keys, then selects a row under it. */
function reach(folder: string, name: string) {
  pick(folder)
  for (let tries = 0; tries < 3; tries++) {
    app.press("right")
    app.settle()
  }
  pick(name)
}
reach("Quarry", "nightly-import")
app.settle()
show("    a session on another host: the same information, then its last reply", 2, 14)
reach("atlas", "atlas-cleanup")
app.settle()
show("    a session with no pane", 2, 12)
console.log(`   no pane was read for either: ${!lines(readLog, reads).some((line) => line.includes("%9101"))}`)

// ---- Live mode
pick("picker-rewrite")
await read()
const peekAt = app.find("stand-in pane")
sent = count(tmuxLog)
if (peekAt) {
  app.click(peekAt.x + 10, peekAt.y + 2)
}
app.settle()
show("17. a click inside the pane: live mode. The pane's frame and title say it")
console.log(`   focus is on ${app.focused()}, the pane box's border is ${border()}, its title: ${lookOf("LIVE · ")}`)
app.type("ls -la")
app.press("enter")
app.press("ctrl+c")
app.press("tab")
app.press("shift+tab")
app.press("up")
app.press("backspace")
app.press("escape")
app.press("ctrl+q")
app.press("ctrl+r")
app.press("alt+b")
app.press("f5")
app.press("]")
app.press("?")
app.input("\x1b[200~pasted; text\x1b[201~")
await until(() => lines(tmuxLog, sent).length >= 14, "the keys arrive")
await until(() => !probe().pumping, "the live keys finish sending")
await readsDone()
printed("   typed in live mode: ls -la, Enter, ctrl+c, Tab, shift+Tab, Up, Backspace, Esc, ctrl+q, ctrl+r, alt+b, F5, ], ?, a paste. The stand-in got, in order", lines(tmuxLog, sent))
console.log(`   the dashboard's own keys did nothing: still live (${isLive()}), no help box (${app.find("Keys and mouse") === null}), the selection is on ${lit()}, the pane is still shown: ${isLive()}`)
show("   the pane after them (read again after each key)", 10, 24)
reads = count(readLog)
advance(350)
tick()
await until(() => count(readLog) > reads, "the live read")
console.log(`   in live mode the timer reads every 300 ms: ${count(readLog) - reads} more read after 350 ms`)
app.wheel(70, 14, "up")
await until(() => app.find("history line") !== null, "the history")
console.log(`   the wheel in live mode scrolls the pane's history, and sends nothing: history shown ${app.find("history line") !== null}, still live ${isLive()}`)
app.wheel(70, 14, "down")
sent = count(tmuxLog)
app.press("ctrl+]")
app.settle()
showMessage("   ctrl+]: live mode is left")
console.log(`   focus is on ${app.focused()}, the pane box's border is ${border()}, and ctrl+] itself was not sent: ${count(tmuxLog) === sent}`)
app.press("enter")
app.settle()
console.log(`   Enter on the pane enters live mode again: ${isLive()}`)
// The press that leaves live mode must not also press what is drawn under it afterward.
sent = count(tmuxLog)
const footer = app.screen().length - 1
spot = (app.screen()[footer] ?? "").includes("ctrl+]") ? { x: (app.screen()[footer] ?? "").indexOf("ctrl+]"), y: footer } : null
if (spot) {
  down(spot.x + 1, spot.y)
  app.settle()
  up(spot.x + 1, spot.y)
  app.settle()
  console.log(`   a click on the footer's "ctrl+] leave": live ${isLive()} (the hint drawn there after it is "${(app.screen()[spot.y] ?? "").trim().slice(0, 10)}")`)
}
app.focus("view")
app.press("enter")
app.settle()
at = row("csv-export")
app.click(at.x + 2, at.y)
await read()
console.log(`   live again, then a click on another row leaves it and selects that row: live ${isLive()}, selected ${lit()}, sent ${count(tmuxLog) - sent}; the message line still says: "${message()}"`)
app.focus("tree")
pick("picker-rewrite")
await read()
app.press("tab")
app.press("enter")
app.settle()
writeFileSync(join(scratch, "gone-%9002"), "")
app.type("x")
console.log(`   live before the pane goes: ${isLive()}`)
await until(() => !isLive(), "live mode ends")
showMessage("   the pane disappears in live mode: it ends at once")
rmSync(join(scratch, "gone-%9002"))
pick("nightly-import")
app.press("tab")
app.press("enter")
app.settle()
showMessage("   Enter on the Overview of another host's session: refused")
console.log(`   its title names the host too: ${paneTitle()}`)
app.focus("tree")

// ---- Board and tasks
pick("builder.core")
app.focus("view")
await until(() => app.find("Reading the board…") === null && app.find("Board of the builder") !== null, "the board")
show("18. a role at 100 columns, the Board tab: its sessions as a table (no role column) and its board (sample-board.md as Markdown)")
console.log(`   a role has no tab row: ${app.find(" Tasks ") === null}; the buttons of its title: ${probe().tools}; focus is on ${app.focused()}`)
app.press("end")
app.settle()
const link = app.find("the plan")
console.log(`   End there scrolls to the board's end; a link is ${link ? look(link.x, link.y) : "?"}`)
app.press("home")
app.press("\\")
app.settle()
show("    \\ (the Details button): the role's fields come first, with no side panel at this width", 2, 12)
app.press("\\")
app.settle()
pick("reviewer.core")
await until(() => app.find("no board file") !== null, "the missing board")
show("    a role with no session and no board file", 2, 16)
pick("Orchard")
app.focus("view")
app.press("end")
await until(() => app.find("Directives") !== null, "the team's board")
show("    a team's folder: its sessions, then sunstack/BOARD.md (scrolled to its end)", 2, 16)
console.log(`   its tabs: Board ${lookOf(" Board ")}, Tasks ${lookOf(" Tasks ")}; the buttons of its title: ${probe().tools}`)
app.press("home")
app.press("]")
await until(() => app.find("Reading the tasks…") === null && app.find("$ sunstack tasks") !== null, "the tasks")
show("    its Tasks tab (]): the rows of `sunstack tasks --json`, run in the team's folder", 2, 16)
printed("   the stand-in sunstack was called with", lines(sunLog).filter((line) => line.includes(" tasks")))
app.press("[")
app.settle()
app.focus("tree")

// ---- The closing actions. Nothing may reach the stand-in before the confirm button is pressed.
function menuOn(name: string, downs: number) {
  // A right click opens the actions of any row that has some. Enter does so only for a session.
  pick(name)
  app.settle()
  const where = treeRow(name)
  rightClick(where.x + 2, where.y)
  app.settle()
  // Since round 16 a folder's or a role's menu starts on "New session…": these steps are about
  // the closing action under it.
  if (app.screen().some((line) => line.includes("› New session…"))) {
    app.press("down")
  }
  for (let index = 0; index < downs; index++) {
    app.press("down")
  }
  app.settle()
}
let closed = closing().length
menuOn("csv-export", 0)
app.press("up")
app.settle()
console.log(`\n--- 19. the menu on csv-export. Up on the first action does not wrap to the one that kills:`)
console.log(`   ${app.screen().find((line) => line.includes("│ ›")) ?? ""}`)
for (let index = 0; index < 4; index++) {
  app.press("down")
}
app.press("enter")
app.settle()
show("    Enter on \"Kill session…\" opens the dialog: the keys are on Cancel", 7, 22)
console.log(`   the buttons: Cancel ${lookOf("  Cancel  ")}, the confirm button ${lookOf("  Kill session  ")}`)
app.press("enter")
await dialogClosed()
console.log(`   Enter (on Cancel): the dialog is ${app.find("  Cancel  ") ? "open" : "closed"}, calls that close: ${closing().length - closed}, focus is back on ${app.focused()}`)
menuOn("picker-rewrite", 4)
app.press("enter")
app.settle()
show("    the same for a busy session: a line in the warning color says what is lost", 7, 20)
const lost = app.find("busy: work in progress will be lost")
console.log(`   that line is ${lost ? look(lost.x, lost.y) : "(not there)"}`)
app.press("escape")
await dialogClosed()
menuOn("csv-export", 4)
app.press("enter")
app.press("escape")
await dialogClosed()
console.log(`   opened again, then Escape: the dialog is ${app.find("  Cancel  ") ? "open" : "closed"}, calls that close: ${closing().length - closed}`)
menuOn("csv-export", 4)
app.press("enter")
app.settle()
const was = lit()
at = row("pm.lead")
app.click(at.x + 3, at.y)
app.click(60, 3)
app.press("x")
app.press("down")
await observe()
console.log(`   opened again, clicks on a row and on a tab outside it and two keys do nothing: the dialog is ${app.find("  Cancel  ") ? "open" : "closed"}, the selection is still ${lit() === was ? was : lit()}, pm.lead is still open: ${open("pm.lead")}`)
let yes = app.find("  Kill session  ")
if (yes) {
  hoverAt(yes.x + 4, yes.y)
  app.settle()
  console.log(`   the pointer over the confirm button: ${look(yes.x + 4, yes.y)}`)
  await waitForConfirm()
  down(yes.x + 4, yes.y)
  app.settle()
  console.log(`   while the button is down on it: ${look(yes.x + 4, yes.y)}, calls that close: ${closing().length - closed}`)
  move(yes.x + 4, yes.y - 3)
  up(yes.x + 4, yes.y - 3)
  await observe()
  console.log(`   dragged off it and released: nothing closes: ${closing().length - closed}`)
}
app.press("right")
app.settle()
console.log(`   Right moves the keys to the confirm button: Cancel ${lookOf("  Cancel  ")}, the confirm button ${lookOf("  Kill session  ")}`)
app.press("enter")
await until(() => app.find("  Done  ") !== null, "the result")
show("    Enter there: the command ran, its output is shown, and the title says what happened", 6, 24)
console.log(`   the dialog's title is now: "${dialogTitle()}"`)
printed("   the exact call the stand-in sunstack got", closing().slice(closed))
closed = closing().length
app.press("enter")
await dialogClosed()
console.log(`   Enter on Done: the dialog is ${app.find("  Done  ") ? "open" : "closed"}, and the data was read again: ${lines(sunLog).some((line) => line.includes("org --json"))}`)

// With the mouse: the dialog opens under the pointer, so a double click on the menu's item
// could put its second press on the confirm button.
menuOn("csv-export", 4)
app.press("enter")
app.settle()
yes = app.find("  Kill session  ")
app.press("escape")
app.settle()
at = row("csv-export")
rightClick(at.x + 3, at.y)
app.settle()
const entry = app.find("Kill session…")
if (yes && entry) {
  app.click(entry.x + 2, entry.y)
  app.click(yes.x + 4, yes.y)
  await observe()
  console.log(`   a click on the menu's "Kill session…" and at once a click where the confirm button appears: dialog ${app.find("  Cancel  ") ? "open" : "closed"}, calls that close: ${closing().length - closed}`)
  await waitForConfirm()
  app.click(yes.x + 4, yes.y)
  await until(() => app.find("  Done  ") !== null, "the result")
  printed("   a click on the confirm button after a moment confirms", closing().slice(closed))
  const done = app.find("  Done  ")
  if (done) {
    app.click(done.x + 3, done.y)
  }
  await dialogClosed()
  console.log(`   a click on Done puts it away: ${app.find("  Done  ") === null}`)
}
closed = closing().length

menuOn("scratch-notes", 4)
app.press("enter")
app.settle()
show("    a free session: it is killed from its own folder, by its name", 9, 14)
app.press("tab")
app.press("enter")
await until(() => app.find("  Done  ") !== null, "the result")
printed("   Tab then Enter: the exact call the stand-in sunstack got", closing().slice(closed))
closed = closing().length
app.press("enter")
await dialogClosed()

menuOn("builder.core", 0)
must(!app.find("Kill this role's idle sessions…"), "no role kill for idle or unseen claims")
app.press("escape")
app.settle()
writeFileSync(join(scratch, "malformed"), "")
menuOn("Orchard", 0)
app.press("enter")
await until(() => app.find("  Done  ") !== null, "unverified cleanup list")
must(!app.find("  Clean up  ") && closing().length === closed, "missing plan disables cleanup")
rmSync(join(scratch, "malformed"))
app.press("enter")
await dialogClosed()

let sun = count(sunLog)
menuOn("Orchard", 0)
show("21. the menu on a team's folder", 3, 10)
app.press("enter")
await until(() => app.find("  Cancel  ") !== null, "the list")
show("    its dialog: what `sunstack clean` printed without --yes, then the question", 7, 22)
printed("   the stand-in sunstack got", lines(sunLog, sun))
app.press("enter")
await dialogClosed()
console.log(`   Enter (on Cancel): the dialog is ${app.find("  Cancel  ") ? "open" : "closed"}, calls with --yes: ${closing().length - closed}`)
sun = count(sunLog)
menuOn("Orchard", 0)
app.press("enter")
await until(() => app.find("  Cancel  ") !== null, "the list")
app.press("right")
app.press("enter")
await until(() => app.find("  Done  ") !== null, "the result")
show("    opened again and confirmed", 5, 24)
console.log(`   the dialog's title is now: "${dialogTitle()}"`)
printed("   the stand-in sunstack got", lines(sunLog, sun).filter((line) => !line.includes("org --json")))
app.press("enter")
await dialogClosed()
// The list changes between the question and the confirm: the CLI refuses with exit 4.
writeFileSync(join(scratch, "changed"), "")
sun = count(sunLog)
menuOn("Orchard", 0)
app.press("enter")
await until(() => app.find("  Cancel  ") !== null, "the list")
app.press("right")
app.press("enter")
await until(() => app.find("The list changed") !== null && app.find("  Cancel  ") !== null, "the new question")
show("    when the list changed in between (exit 4): nothing closed, the new list, and the question again", 5, 26)
console.log(`   the keys are back on Cancel: ${lookOf("  Cancel  ")}`)
app.press("right")
app.press("enter")
await until(() => app.find("  Done  ") !== null, "the result")
printed("   after the second confirm the stand-in sunstack got", lines(sunLog, sun).filter((line) => !line.includes("org --json")))
must(closing().some((line) => line.includes("clean --yes --plan d4e5f607")), "a changed list requires a new plan")
app.press("enter")
await dialogClosed()
sun = count(sunLog)
menuOn("Lantern", 0)
app.press("enter")
await until(() => app.find("  Done  ") !== null, "the answer")
show("    a team with nothing to close (Lantern): no confirm button", 9, 18)
console.log(`   the dialog's title: "${dialogTitle()}"`)
printed("   the stand-in sunstack got", lines(sunLog, sun))
app.press("enter")
await dialogClosed()
menuOn("builder.data", 0)
must(!app.find("Kill this role's idle sessions…"), "no remote role kill")
app.press("escape")
menuOn("release-plan", 0)
await read()
spot = app.find(" Details ")
if (spot) {
  app.click(spot.x + 3, spot.y)
}
app.settle()
console.log(`   a click on a button while a menu is open only closes the menu: menu ${app.find("Copy tmux target") ? "open" : "closed"}, the pane is still shown: ${paneTitle() !== "(no pane box)"}`)

// ---- Reorder with the keys
pick("reviewer.core")
show("23. before shift+up on reviewer.core", 4, 11)
app.press("shift+up")
await saved()
show("    after shift+up: it moved above builder.core", 4, 11)
app.press("shift+down")
app.press("shift+down")
await saved()
show("    after shift+down twice: below verifier.app, the last of the roles", 4, 12)
app.press("shift+down")
await saved()
console.log(`   one more shift+down does nothing: reviewer.core is on row ${row("reviewer.core").y}`)
pick("Orchard")
app.press("shift+down")
app.settle()
showMessage("    shift+down on the current folder")
pick("Harbor")
app.press("shift+down")
await saved()
show("    shift+down on Harbor: back below atlas", 14, 22)
console.log(`\n--- the order file's roles\n${readFileSync(orderFile, "utf8").split('"roles"')[1]?.replace(/"host-demo\|[^"]*"/, '"host-demo|…/work/orchard"').trim()}`)

reach("Lantern", "schema-migration")
app.settle()
console.log("\n--- status marks")
for (const name of ["picker-rewrite", "release-plan", "schema-migration", "csv-export", "atlas-cleanup"]) {
  try {
    const where = row(name)
    const sign = app.cell(where.x - 4, where.y)
    console.log(`${name.padEnd(17)} ${sign.text} ${sign.fg}`)
  } catch {
    console.log(`${name.padEnd(17)} (its folder is closed)`)
  }
}

console.log(`\n--- every call the stand-ins got that sends keys, switches or closes`)
printed("   tmux", lines(tmuxLog))
printed("   sunstack", closing())
console.log(`   the pane was read ${count(readLog)} times`)

// With no terminal the app must say so and end, not run on with no screen.
console.log("\n--- started with no terminal: the input from /dev/null, the output to a pipe")
for (const [name, command] of [["node app.ts", ""], ["sunstack-dashboard", join(here, "sunstack-dashboard")]] as const) {
  if (command && !existsSync(command)) {
    console.log(`   ${name}: not built`)
    continue
  }
  const args = ["--file", join(here, "sample.json")]
  const run = spawnSync(command || process.execPath, command ? args : [join(here, "app.ts"), ...args], {
    stdio: ["ignore", "pipe", "pipe"],
    encoding: "utf8",
    timeout: 8000,
  })
  must(run.status === 1 && run.stdout === "" && run.stderr.includes("it needs a terminal for its input and its output"), `${name}: ${run.status === null ? "still running after 8 s, killed" : `exit ${run.status}`}, it wrote ${run.stdout.length} bytes to the output and said: ${run.stderr.trim() || "(nothing)"}`)
}

// Round 12b: the drag the user reported, in the native build, with the bytes a terminal sends.
console.log("\n--- R12b. a folder dragged in the native build, on a private tmux server, 190x50, --no-motion")
const realTmux = (process.env.PATH ?? "").split(":").filter((dir) => dir && dir !== bin).map((dir) => join(dir, "tmux")).find((file) => existsSync(file)) ?? ""
if (!existsSync(join(here, "sunstack-dashboard")) || !realTmux) {
  console.log(`   not run: ${realTmux ? "sunstack-dashboard is not built" : "no tmux"}`)
} else {
  const server = "sunstack-dashboard-drag"
  const nativeOrder = join(scratch, "native-order.json")
  const tm = (...args: string[]) => spawnSync(realTmux, ["-L", server, ...args], { encoding: "utf8", env: { ...process.env, TMUX: "" } })
  const lines12 = () => (tm("capture-pane", "-p", "-t", "d").stdout ?? "").split("\n")
  // The folders of this host, top to bottom, each with its row on the terminal (from 1).
  const folders12 = () => hostFolders(lines12()).map((one) => ({ name: one.name, row: one.index + 1 }))
  const at12 = (name: string) => folders12().find((folder) => folder.name === name)?.row ?? -1
  const sgr12 = (code: number, row: number, end: string) => {
    tm("send-keys", "-t", "d", "-l", `\x1b[<${code};8;${row}${end}`)
  }
  tm("kill-server")
  try {
    tm("-f", "/dev/null", "new-session", "-d", "-s", "d", "-x", "190", "-y", "50", `cd '${here}' && PATH='${bin}':/usr/bin:/bin ./sunstack-dashboard --file sample.json --no-motion --dir '${here}' --order '${nativeOrder}'; sleep 30`)
    for (let tries = 0; tries < 40 && at12("kite") < 0; tries++) {
      await wait(150)
    }
    const start = folders12()
    console.log(`   the folders: ${start.map((folder) => `${folder.name} (row ${folder.row})`).join(", ")}`)
    const kiteRow = at12("kite")
    const topRow = start[0]?.row ?? -1
    // The brief's steps: a press on kite, moves with button 32 a row at a time, the release on the first folder.
    sgr12(0, kiteRow, "M")
    for (let row = kiteRow - 1; row >= topRow; row--) {
      sgr12(32, row, "M")
    }
    await until(() => lines12().some((line) => line.includes("moving kite") && line.includes("before Lantern")), "the native drag reaches the top")
    const held = lines12()
    const lineAt = held.findIndex((line) => line.includes("moving kite"))
    console.log(`   held on row ${topRow}: the message line says "${(held[lineAt] ?? "").trim()}"`)
    sgr12(0, topRow, "m")
    await until(() => folders12()[1]?.name === "kite", "kite moves under the current folder")
    const after = folders12().map((folder) => folder.name)
    must(after[1] === "kite" && after.indexOf("kite") < after.indexOf("Lantern"), `kite pressed on row ${kiteRow}, moved with button 32 to row ${topRow} (${start[0]?.name ?? ""}, the current folder) and released there: it lands right under it. The folders now: ${after.join(", ")}`)
    const lanternRow = at12("Lantern")
    const lanternAt = after.indexOf("Lantern")
    sgr12(0, lanternRow, "M")
    for (let row = lanternRow + 1; row <= lanternRow + 4; row++) {
      sgr12(32, row, "M")
    }
    sgr12(0, lanternRow + 4, "m")
    await until(() => folders12()[lanternAt + 4]?.name === "Lantern", "Lantern moves down four rows")
    const later = folders12().map((folder) => folder.name)
    must(later.indexOf("Lantern") === lanternAt + 4, `Lantern dragged down four rows, from row ${lanternRow} to ${lanternRow + 4}: ${later.join(", ")}`)
    await until(() => existsSync(nativeOrder) && readFileSync(nativeOrder, "utf8").includes('/work/lantern"'), "the native order is saved")
    const saved = existsSync(nativeOrder) ? readFileSync(nativeOrder, "utf8") : ""
    must(saved.indexOf('/sandbox/kite"') >= 0 && saved.indexOf('/sandbox/kite"') < saved.indexOf('/work/lantern"'), `the native build saved the order in its file: kite before Lantern`)
    // Escape in the middle of a drag: nothing moves.
    const kiteNow = at12("kite")
    sgr12(0, kiteNow, "M")
    sgr12(32, kiteNow + 2, "M")
    await until(() => lines12().some((line) => line.includes("moving kite")), "the second native drag begins")
    tm("send-keys", "-t", "d", "Escape")
    await until(() => !lines12().some((line) => line.includes("moving kite")), "Escape cancels the drag")
    sgr12(0, kiteNow + 2, "m")
    await observe(300) // Releasing a cancelled drag must not move a row.
    must(folders12().map((folder) => folder.name).join(", ") === later.join(", "), `kite dragged two rows down, then Escape, then the release: the order is as it was`)
  } finally {
    tm("kill-server")
  }
  console.log(`   the private server is gone: ${(tm("list-sessions").stderr ?? "").includes("no server running")}`)
}

// The binary as `sunstack tui` and `sunstack tmux popup` run it: its version, the order file in
// Sunstack's state folder when no --order is given, and a popup that closes after Go to pane.
console.log("\n--- the shipped binary: --version, the default order file, --popup")
if (!existsSync(join(here, "sunstack-dashboard")) || !realTmux) {
  console.log(`   not run: ${realTmux ? "sunstack-dashboard is not built" : "no tmux"}`)
} else {
  const version = spawnSync(join(here, "sunstack-dashboard"), ["--version"], { encoding: "utf8" })
  must(version.status === 0 && /^sunstack-dashboard \S+\n$/.test(version.stdout), `--version: exit ${version.status}, "${version.stdout.trim()}"`)
  const server = "sunstack-dashboard-popup"
  const state = join(scratch, "state-popup", "not-made-yet")
  const tm = (...args: string[]) => spawnSync(realTmux, ["-L", server, ...args], { encoding: "utf8", env: { ...process.env, TMUX: "" } })
  const screen = () => (tm("capture-pane", "-p", "-t", "p").stdout ?? "").split("\n")
  const sgr = (code: number, row: number, end: string) => {
    tm("send-keys", "-t", "p", "-l", `\x1b[<${code};8;${row}${end}`)
  }
  tm("kill-server")
  const switches = count(tmuxLog)
  try {
    tm("-f", "/dev/null", "new-session", "-d", "-s", "p", "-x", "190", "-y", "50", `cd '${here}' && SUNSTACK_HOME='${state}' PATH='${bin}':/usr/bin:/bin ./sunstack-dashboard --file sample.json --no-motion --dir '${here}' --popup; echo "ENDED $?"; sleep 30`)
    const folderRow = (name: string) => (hostFolders(screen()).find((one) => one.name === name)?.index ?? -2) + 1
    for (let tries = 0; tries < 40 && folderRow("kite") < 0; tries++) {
      await wait(150)
    }
    // A drag saves the order: with no --order, into dashboard.json in $SUNSTACK_HOME, made on the way.
    const kiteRow = folderRow("kite")
    const topRow = (hostFolders(screen())[0]?.index ?? -2) + 1
    sgr(0, kiteRow, "M")
    for (let row = kiteRow - 1; row >= topRow; row--) {
      sgr(32, row, "M")
    }
    sgr(0, topRow, "m")
    const saved = join(state, "dashboard.json")
    await until(() => existsSync(saved) && readFileSync(saved, "utf8").includes('/sandbox/kite"'), "the default order file is saved")
    must(existsSync(saved) && readFileSync(saved, "utf8").includes('/sandbox/kite"'), `with no --order the order went to $SUNSTACK_HOME/dashboard.json, its folder made first: ${existsSync(saved)}`)
    // A double click on a session of this host with a pane: Go to pane. The popup then ends, exit 0.
    // The same in a second window without --popup: the app stays open.
    tm("new-window", "-d", "-t", "p", "-n", "q", `cd '${here}' && PATH='${bin}':/usr/bin:/bin ./sunstack-dashboard --file sample.json --no-motion --dir '${here}' --order '${join(scratch, "order-q.json")}'; echo "ENDED $?"; sleep 30`)
    const rowIn = (target: string, text: string) => (tm("capture-pane", "-p", "-t", target).stdout ?? "").split("\n").findIndex((line) => line.includes(text)) + 1
    const twice = (target: string, row: number) => tm("send-keys", "-t", target, "-l", `\x1b[<0;8;${row}M\x1b[<0;8;${row}m\x1b[<0;8;${row}M\x1b[<0;8;${row}m`)
    const rowP = rowIn("p", "picker-rewrite")
    twice("p", rowP)
    for (let tries = 0; tries < 30 && rowIn("p", "ENDED") === 0; tries++) {
      await wait(150)
    }
    const went = lines(tmuxLog, switches).filter((line) => line.startsWith("switch-client"))
    const ended = (screen().find((line) => line.includes("ENDED")) ?? "").trim()
    must(went.length === 1 && went[0] === "switch-client -t %9002" && ended === "ENDED 0", `--popup: a double click on picker-rewrite (row ${rowP}) ran "${went.join("; ")}" and the app ended: "${ended}"`)
    await until(() => rowIn("p:q", "picker-rewrite") > 0, "the second window shows picker-rewrite")
    const rowQ = rowIn("p:q", "picker-rewrite")
    twice("p:q", rowQ)
    await until(() => rowIn("p:q", "went to picker-rewrite") > 0, "the jump outside a popup")
    const wentQ = lines(tmuxLog, switches).filter((line) => line.startsWith("switch-client"))
    must(wentQ.length === 2 && rowIn("p:q", "ENDED") === 0 && rowIn("p:q", "went to picker-rewrite") > 0, `without --popup: the same double click ran switch-client again and the app stays open, saying "went to picker-rewrite"`)
    // In a popup every key reaches the app: the tmux prefix, then F, closes it; Esc with nothing
    // to cancel does too, while an Esc that clears the filter does not.
    const popupIn = (name: string) => tm("new-window", "-d", "-t", "p", "-n", name, `cd '${here}' && PATH='${bin}':/usr/bin:/bin ./sunstack-dashboard --file sample.json --no-motion --popup --order '${join(scratch, `order-${name}.json`)}'; echo "ENDED $?"; sleep 30`)
    const endedIn = (name: string) => (tm("capture-pane", "-p", "-t", `p:${name}`).stdout ?? "").split("\n").find((line) => line.startsWith("ENDED")) ?? ""
    for (const name of ["f", "e", "g"]) {
      popupIn(name)
    }
    await until(() => ["f", "e", "g"].every((name) => rowIn(`p:${name}`, " esc  close ") > 0), "all three popups open")
    tm("send-keys", "-t", "p:f", "C-b")
    tm("send-keys", "-t", "p:f", "j")
    await observe(300) // A different key after the prefix must leave the popup open.
    const afterOther = endedIn("f")
    tm("send-keys", "-t", "p:f", "C-b")
    tm("send-keys", "-t", "p:f", "F")
    tm("send-keys", "-t", "p:e", "Escape")
    tm("send-keys", "-t", "p:g", "/")
    await until(() => rowIn("p:g", "to filter") > 0, "the filter opens")
    tm("send-keys", "-t", "p:g", "-l", "kite")
    await until(() => rowIn("p:g", "/ kite") > 0, "the filter shows kite")
    tm("send-keys", "-t", "p:g", "Escape")
    for (let tries = 0; tries < 30 && (endedIn("f") === "" || endedIn("e") === ""); tries++) {
      await wait(150)
    }
    await until(() => rowIn("p:g", " esc  close ") > 0, "Escape clears the filter")
    const footerE = (tm("capture-pane", "-p", "-t", "p:g").stdout ?? "").includes(" esc  close ")
    const filterEsc = endedIn("g")
    tm("send-keys", "-t", "p:g", "Escape")
    for (let tries = 0; tries < 30 && endedIn("g") === ""; tries++) {
      await wait(150)
    }
    must(afterOther === "" && endedIn("f") === "ENDED 0", `--popup: C-b then j does nothing to the app ("${afterOther}"); C-b then F closes it: "${endedIn("f")}"`)
    must(endedIn("e") === "ENDED 0" && filterEsc === "" && footerE && endedIn("g") === "ENDED 0", `--popup: Esc on the tree closes it ("${endedIn("e")}"); an Esc that clears the filter does not ("${filterEsc}"), the footer then says "esc close", and the next Esc closes it ("${endedIn("g")}")`)
  } finally {
    tm("kill-server")
  }
}

// Since stage B the CLI gives the launchers and the attached views: the app never runs ps.
console.log("\n--- no ps")
must(count(join(scratch, "ps.log")) === 0 && count(join(scratch, "ps-ax.log")) === 0, `the stand-in ps was never run by the app (${count(join(scratch, "ps.log"))} process reads, ${count(join(scratch, "ps-ax.log"))} process lists)`)

// A new process reads the order file as the app does at start.
for (const mode of ["--again", "--nodir"]) {
  console.log(execFileSync(process.execPath, [join(here, "check.ts"), mode], { encoding: "utf8" }).trimEnd())
}
// The second part: what rounds 9 and 10 added.
console.log(execFileSync(process.execPath, [join(here, "check.ts"), "--look"], { encoding: "utf8", maxBuffer: 64 * 1024 * 1024 }).trimEnd())
rmSync(scratch, { recursive: true, force: true })
