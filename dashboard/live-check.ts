// Live mode against a real tmux: a private server of its own, killed at the end.
// Run: node live-check.ts
// It never reaches a pane of your tmux: every tmux call of the app goes through a wrapper that
// adds `-L sunstack-dashboard-live`. The pane runs a small script that prints each key it receives.
import { execFileSync } from "node:child_process"
import { chmodSync, existsSync, mkdirSync, readFileSync, rmSync, writeFileSync } from "node:fs"
import { join } from "node:path"
import { createTestApp } from "tui"

const here = import.meta.dirname
const scratch = join(here, ".check-live")
const bin = join(scratch, "bin")
const server = "sunstack-dashboard-live"
const real = execFileSync("/bin/sh", ["-c", "command -v tmux"], { encoding: "utf8" }).trim()
const tmux = (...args: string[]) =>
  execFileSync(real, ["-L", server, ...args], { encoding: "utf8", stdio: ["ignore", "pipe", "ignore"] })

rmSync(scratch, { recursive: true, force: true })
mkdirSync(bin, { recursive: true })
mkdirSync(join(scratch, "work"), { recursive: true })
writeFileSync(join(bin, "tmux"), `#!/bin/sh\nexec "${real}" -L ${server} "$@"\n`)
// The stand-in sunstack gives the data the test writes, as \`sunstack org --json\` would.
writeFileSync(join(bin, "sunstack"), `#!/bin/sh\ncase "$1" in org) cat "${join(scratch, "org.json")}" ;; *) exit 1 ;; esac\n`)
chmodSync(join(bin, "tmux"), 0o755)
chmodSync(join(bin, "sunstack"), 0o755)
// A stand-in \`claude\` for \`claude attach <id>\`: it notes that it ran, then prints the keys it
// gets, as a view would. The real ps sees it as ".../bin/claude attach <id>".
writeFileSync(
  join(bin, "claude"),
  [
    "#!/usr/bin/env python3",
    "import os, sys, tty",
    `open(${JSON.stringify(join(scratch, "attach-ran"))}, "w").write(" ".join(sys.argv[1:]))`,
    "tty.setraw(0)",
    "sys.stdout.write('attached view of %s\\r\\n' % sys.argv[2])",
    "sys.stdout.flush()",
    "while True:",
    "    data = os.read(0, 256)",
    "    if not data:",
    "        break",
    "    sys.stdout.write('view got %s\\r\\n' % repr(data)[2:-1])",
    "    sys.stdout.flush()",
    "",
  ].join("\n"),
)
chmodSync(join(bin, "claude"), 0o755)
// The pane's program: it prints every key it gets, in color, as the bytes that arrived.
writeFileSync(
  join(scratch, "echo.py"),
  [
    "import os, sys, termios, tty",
    "tty.setraw(0)",
    "sys.stdout.write('\\x1b[1;35mecho ready\\x1b[0m, a line wider than the peek so that it is cut at its right edge ->|\\r\\n')",
    "sys.stdout.flush()",
    "count = 0",
    "while True:",
    "    data = os.read(0, 256)",
    "    if not data:",
    "        break",
    "    count += 1",
    "    sys.stdout.write('\\x1b[36m%02d\\x1b[0m got \\x1b[1;33m%s\\x1b[0m\\r\\n' % (count, repr(data)[2:-1]))",
    "    sys.stdout.flush()",
    "",
  ].join("\n"),
)
process.env.PATH = `${bin}:${process.env.PATH}`
for (const name of ["tmux", "sunstack", "claude"]) {
  const found = execFileSync("/bin/sh", ["-c", `command -v ${name}`], { encoding: "utf8" }).trim()
  if (found !== join(bin, name)) {
    console.error(`stopping: ${name} would be ${found}, not the wrapper`)
    process.exit(1)
  }
}
try {
  tmux("kill-server")
} catch {
  // No server of that name is running: the usual case.
}
tmux("-f", "/dev/null", "new-session", "-d", "-s", "t", "-x", "72", "-y", "16", `python3 ${join(scratch, "echo.py")}`)
const paneId = tmux("list-panes", "-a", "-F", "#{pane_id}").trim()
console.log(`a private tmux server "${server}" with one pane ${paneId}, 72x16, running the key printer`)
// The dashboard's own pane, for Attach to open a view beside: a second window. The panes of a new
// server are numbered from %0, so the second server below has the same two.
const dashPane = tmux("new-window", "-d", "-P", "-F", "#{pane_id}", "-t", "t:", "sleep 3600").trim()
process.argv.push("--pane", dashPane)

const sample = {
  schema: 1,
  host: { id: "host-test", name: "test-host" },
  at: "2026-12-08T19:30:00Z",
  teams: [],
  free: [
    {
      group: join(scratch, "work"),
      kind: "folder",
      sessions: [
        {
          tool: "claude",
          session_id: "s-keys",
          name: "key-printer",
          cwd: join(scratch, "work"),
          status: "waiting",
          pane: paneId,
          where: "t:0.0",
          activity: { last_reply: "echo ready" },
        },
      ],
    },
  ],
}
process.on("uncaughtException", (error) => {
  // A failure on the way must not leave the private server running.
  try {
    tmux("kill-server")
  } catch {
    // It is gone already.
  }
  console.error(error)
  process.exit(1)
})
process.argv.push("--order", join(scratch, "order.json"))
// A session whose pane cannot be read shows its transcript from HOME: never the real ~/.claude.
process.env.HOME = scratch
// The app reads Sunstack's state folder from $SUNSTACK_HOME: never the real one.
process.env.SUNSTACK_HOME = join(scratch, ".sunstack")
const { apply, keys, probe, redraw, theme, tick, view } = await import("./app.ts")
apply(JSON.stringify(sample))
const app = createTestApp({ view, keys, theme, mouse: true, columns: 100, rows: 30 })
app.settle()

const wait = (ms: number) => new Promise((done) => setTimeout(done, ms))
/** Draws until `text` is on the screen, and says how long that took. */
async function seen(text: string) {
  const from = performance.now()
  // The headless app has no pane poller. A capture can finish before the
  // program in the pane prints its first line or answers the last key.
  let nextRead = from + 300
  for (let tries = 0; tries < 2000; tries++) {
    if (performance.now() >= nextRead) {
      tick()
      nextRead = performance.now() + 300
    }
    app.settle()
    if (app.find(text)) {
      return performance.now() - from
    }
    await wait(2)
  }
  return -1
}
/**
 * Closes a dialog whose command ran: Escape is taken only after its Done, and the data it reads
 * again must be in before the next data is put in. Says whether it closed.
 */
async function closeDone() {
  for (let tries = 0; tries < 400 && (app.find("  Done  ") === null || probe().loading); tries++) {
    await wait(25)
    app.settle()
  }
  // At the limit: no Done, or its read of the data still running, is a failure.
  const ready = app.find("  Done  ") !== null && !probe().loading
  app.press("escape")
  app.settle()
  return ready && app.find("  Done  ") === null
}
/**
 * Where to click the open dialog's confirm button, on the row of its Cancel. The app takes a click
 * on it only 600 ms after the dialog opened (a sooner one is the second press of a double click),
 * so this waits for the button and for that time. -1 when the button never shows.
 */
async function confirmAt(label: string) {
  const opened = performance.now()
  let y = -1
  for (let tries = 0; tries < 200 && (y < 0 || performance.now() - opened < 650); tries++) {
    await wait(25)
    app.settle()
    y = app.screen().findIndex((line) => line.includes(" Cancel ") && line.includes(` ${label} `))
  }
  const line = app.screen()[y] ?? ""
  return { x: line.indexOf(` ${label} `, line.indexOf(" Cancel ")) + 2, y }
}
function look(value: string) {
  const at = app.find(value)
  if (!at) {
    return "(not on the screen)"
  }
  const cell = app.cell(at.x, at.y)
  return `fg ${cell.fg} bg ${cell.bg}${cell.bold ? " bold" : ""}${cell.inverse ? " reverse" : ""}`
}
const pane = () => tmux("capture-pane", "-p", "-t", paneId).trimEnd().split("\n")

// Select the session with the keys, then click inside the peek.
for (let tries = 0; tries < 6 && probe().selected !== "key-printer"; tries++) {
  app.press("down")
  app.settle()
}
await seen("echo ready")
console.log(`\n--- the Overview of the session: the real pane's text, with its colors`)
console.log(app.screen().join("\n"))
console.log(`   "echo ready" (the pane printed it bold magenta, SGR 1;35): ${look("echo ready")}`)
const where = app.find("echo ready")
if (!where) {
  throw new Error("key-printer did not appear in the peek before the live-mode click")
}
app.click(where.x + 20, where.y + 1)
app.settle()
const liveOnClick = app.find("LIVE · ") !== null
console.log(`   after a click inside the peek: ${liveOnClick ? "live mode" : "not live"}, focus on ${app.focused()}`)

const delays: number[] = []
/** Types one key in live mode and waits for the pane's answer to show in the peek. */
async function key(name: string, press: () => void, expect: string) {
  press()
  const took = await seen(expect)
  delays.push(took)
  console.log(`   ${name.padEnd(22)} the pane printed ${expect.padEnd(22)} shown after ${took < 0 ? "never" : `${took.toFixed(0)} ms`}`)
}
console.log(`\n--- keys typed in live mode, what the pane's program received, and the time from the key to the picture`)
await key("a", () => app.press("a"), "01 got a")
await key("Enter", () => app.press("enter"), "02 got \\r")
await key("ctrl+c", () => app.press("ctrl+c"), "03 got \\x03")
await key("Tab", () => app.press("tab"), "04 got \\t")
await key("shift+Tab", () => app.press("shift+tab"), "05 got \\x1b[Z")
await key("Up", () => app.press("up"), "06 got \\x1b[A")
await key("Backspace", () => app.press("backspace"), "07 got \\x7f")
await key("Escape", () => app.press("escape"), "08 got \\x1b")
await key("ctrl+q", () => app.press("ctrl+q"), "09 got \\x11")
await key("alt+b", () => app.press("alt+b"), "10 got \\x1bb")
await key("F5", () => app.press("f5"), "11 got \\x1b[15~")
await key("x", () => app.press("x"), "12 got x")
await key("; (tmux's own separator)", () => app.press(";"), "13 got ;")
await key("a paste of two lines", () => app.input("\x1b[200~one\ntwo\x1b[201~"), "one\\ntwo")
// Keys tmux knows by name. An unknown name would be typed as its letters, so each must arrive as
// an escape sequence or a control byte, not as text.
let at = 14
for (const name of ["home", "end", "pageup", "pagedown", "delete", "insert", "ctrl+left", "shift+up", "alt+enter", "ctrl+space", "alt+;"]) {
  at++
  await key(name, () => app.press(name), `${at} got \\x`)
  const line = app.screen().find((row) => row.includes(`${at} got `)) ?? ""
  console.log(`      ${line.slice(line.indexOf(`${at} got `)).trim()}`)
}
const keysLive = app.find("LIVE · ") !== null
const keysShown = delays.every((took) => took >= 0)
console.log(`   still live: ${keysLive}, and the dashboard did not quit on ctrl+c or ctrl+q; every key's answer shown: ${keysShown}`)
const sorted = delays.filter((took) => took >= 0).sort((left, right) => left - right)
console.log(`   key to picture over ${sorted.length} keys: median ${sorted[Math.floor(sorted.length / 2)]?.toFixed(0)} ms, fastest ${sorted[0]?.toFixed(0)} ms, slowest ${sorted[sorted.length - 1]?.toFixed(0)} ms (headless, Node, each key is one tmux call to send and one to read)`)
console.log(`\n--- the peek after them`)
console.log(app.screen().slice(8, 28).join("\n"))
console.log(`   the count column (cyan, 36): ${look("12 got").replace("12", "")}; the bytes (bold yellow, 1;33): ${look("\\x03")}`)
console.log(`\n--- the real pane, read directly with tmux`)
console.log(pane().slice(-8).join("\n"))

// Wait for each numbered line so the history used to clamp the wheel
// offset includes the last one. An earlier "got z" can still be visible.
for (let index = 0; index < 12; index++) {
  app.press("z")
  const expected = `${at + index + 1} got z`
  if (await seen(expected) < 0) throw new Error(`missing ${expected} before scrolling`)
}
const top = app.find("echo ready")
for (let turns = 0; turns < 14; turns++) {
  app.wheel(70, 16, "up")
}
const back = await seen("echo ready")
const scrolled = top === null && back >= 0 && app.find("LIVE · ") !== null
console.log(`\n--- after 12 more keys the first line had scrolled off the pane (on the screen: ${top !== null}). The wheel up in live mode: it is back from the history (${back >= 0}), still live: ${app.find("LIVE · ") !== null}`)

app.press("ctrl+]")
app.settle()
const leftLive = app.find("LIVE · ") === null && !pane().join("\n").includes("\\x1d")
console.log(`\n--- ctrl+]: ${app.find("LIVE · ") ? "still live" : "live mode left"}; the pane got nothing for it: ${!pane().join("\n").includes("\\x1d")}`)
app.press("enter")
app.settle()
tmux("kill-server")
app.press("q")
// The next read of the pane fails: live mode ends.
for (let tries = 0; tries < 100 && app.find("LIVE · ") !== null; tries++) {
  tick()
  await wait(50)
  app.settle()
}
const endedLive = app.find("LIVE · ") === null
console.log(`--- the server is killed while live mode is on, then a key: ${app.find("LIVE · ") ? "still live" : "live mode ended"}`)
console.log(`   the message line: "${(app.screen()[app.screen().length - 2] ?? "").trim()}"`)
let gone = false
try {
  tmux("list-sessions")
} catch {
  gone = true
}
if (!gone) {
  tmux("kill-server")
}
console.log(`   the private server is gone: ${gone}`)

// ---- Round 17, items 0 and 0b: a background session, attached in a pane of the private server.
// A second server of the same name: the dashboard's pane is %1 again, the attach view comes next.
tmux("-f", "/dev/null", "new-session", "-d", "-s", "d", "-x", "100", "-y", "30", "sleep 3600")
// The view starts through the shell tmux runs commands with: a plain one, so that no profile puts
// another claude first on the PATH.
tmux("set-option", "-g", "default-shell", "/bin/sh")
const dash2 = tmux("new-window", "-d", "-P", "-F", "#{pane_id}", "-t", "d:", "sleep 3600").trim()
const background = {
  schema: 1,
  host: { id: "host-test", name: "test-host" },
  at: "2026-12-08T19:30:00Z",
  teams: [],
  free: [
    {
      group: join(scratch, "work"),
      kind: "folder",
      sessions: [
        {
          tool: "claude",
          kind: "background",
          reach: "background",
          session_id: "s-livebg-0001-aaaa",
          job: "s-livebg",
          name: "bg-view",
          cwd: join(scratch, "work"),
          status: "idle",
          activity: { last_prompt: "watch it", last_reply: "background reply" },
        },
      ],
    },
  ],
}
const data2 = JSON.stringify(background)
writeFileSync(join(scratch, "org.json"), data2)
apply(data2)
app.settle()
app.focus("tree")
for (let tries = 0; tries < 6 && probe().selected !== "bg-view"; tries++) {
  app.press("down")
  await wait(100)
  app.settle()
}
await wait(300)
app.settle()
console.log(`\n--- items 0 and 0b on a second private server: the dashboard's pane is ${dash2} (asked for ${dashPane})`)
const notAttached = app.find("no tmux pane: background session, not attached") !== null
console.log(`   bg-view, a background session: "no tmux pane: background session, not attached" ${notAttached}; its buttons: ${probe().tools}`)
const attachAt = app.find(" Attach ")
if (attachAt) {
  app.click(attachAt.x + 2, attachAt.y)
}
app.settle()
const attachYes = await confirmAt("Attach")
const shownCommand = app.screen().filter((line) => line.includes("split-window") || line.includes("claude attach")).map((line) => line.replace(/[│┊]/g, " ").trim())
console.log(`   the Attach dialog's command: ${shownCommand.join(" / ")}`)
app.click(attachYes.x, attachYes.y)
for (let tries = 0; tries < 200 && !existsSync(join(scratch, "attach-ran")); tries++) {
  await wait(25)
}
const attachClosed = await closeDone()
const ran = existsSync(join(scratch, "attach-ran")) ? readFileSync(join(scratch, "attach-ran"), "utf8") : "(did not run)"
const panes2 = tmux("list-panes", "-a", "-F", "#{pane_id} #{pane_current_path} #{window_index}").trim().split("\n")
console.log(`   on yes, the stand-in claude ran with: ${ran}; the panes of the server: ${panes2.map((line) => line.replace(scratch, "…")).join(", ")}`)
// The next read of the data names the view, as \`sunstack org --json\` does once its scan finds it.
const viewPane = (panes2.find((line) => !line.startsWith("%0 ") && !line.startsWith(`${dash2} `)) ?? "").split(" ")[0] ?? ""
const viewWhere = viewPane ? tmux("display-message", "-p", "-t", viewPane, "#{session_name}:#{window_index}.#{pane_index}").trim() : ""
const withView = JSON.parse(data2) as { free: { sessions: { attached?: { pane: string; where: string }[] }[] }[] }
for (const one of withView.free[0]?.sessions ?? []) {
  one.attached = [{ pane: viewPane, where: viewWhere }]
}
const data3 = JSON.stringify(withView)
writeFileSync(join(scratch, "org.json"), data3)
apply(data3)
redraw()
const took = await seen("attached view of s-livebg")
await wait(300)
app.settle()
console.log(`   the data names the view ${viewPane} (${viewWhere}); shown after ${took < 0 ? "never" : `${took.toFixed(0)} ms`}: the box shows the view's pane: ${app.find("attached view of s-livebg") !== null}; buttons: ${probe().tools}; the card: ${app.find(`(${viewPane}, attac`) !== null}`)
console.log(app.screen().slice(0, 14).join("\n"))
const cardSaid = app.find(`(${viewPane}, attac`) !== null
const inView = app.find("attached view of s-livebg")
if (inView) {
  app.click(inView.x + 10, inView.y + 1)
}
app.settle()
app.press("k")
const typed = await seen("view got k")
app.press("ctrl+]")
app.settle()
console.log(`   a click in the box, then k: the view printed "view got k" after ${typed < 0 ? "never" : `${typed.toFixed(0)} ms`}; live mode left with ctrl+]: ${app.find("LIVE · ") === null}`)
// Close attached view, from the ⋯ menu.
const more = app.find(" ⋯ ")
if (more) {
  app.click(more.x + 1, more.y)
}
app.settle()
const closeAt = app.find("Close attached view…")
if (closeAt) {
  app.click(closeAt.x + 2, closeAt.y)
}
app.settle()
const closeYes = await confirmAt("Close view")
app.click(closeYes.x, closeYes.y)
let closed = false
for (let tries = 0; tries < 200 && !closed; tries++) {
  await wait(25)
  closed = !tmux("list-panes", "-a", "-F", "#{pane_id}").split("\n").includes(viewPane)
}
for (let tries = 0; tries < 400 && app.find("  Done  ") === null; tries++) {
  await wait(25)
  app.settle()
}
const said = app.screen().find((line) => line.includes("Closed the attached view")) ?? ""
console.log(`   Close attached view, yes: pane ${viewPane} is gone from the server: ${closed}; the dialog: "${said.replace(/[│╭╮─┊]/g, " ").replace(/\s+/g, " ").trim().slice(-48)}"`)
const closeClosed = await closeDone()
console.log(`   Escape after each dialog's Done and its read of the data closes it: Attach ${attachClosed}, Close attached view ${closeClosed}`)
writeFileSync(join(scratch, "org.json"), data2)
apply(data2)
redraw()
await wait(600)
app.settle()
console.log(`   the next read: back to no attached pane: ${app.find("no tmux pane: background session, not attached") !== null}; buttons: ${probe().tools}`)
const first = { liveOnClick, keysShown, keysLive, scrolled, leftLive, endedLive, serverGone: gone }
console.log(`   the first server: ${JSON.stringify(first)}`)
const passed = Object.values(first).every(Boolean) && attachYes.y >= 0 && closeYes.y >= 0 && attachClosed && closeClosed && notAttached && ran === "attach s-livebg" && took >= 0 && cardSaid && typed >= 0 && closed && probe().tools.startsWith("attach")
tmux("kill-server")
let gone2 = false
try {
  tmux("list-sessions")
} catch {
  gone2 = true
}
console.log(`   the second private server is gone: ${gone2}`)
rmSync(scratch, { recursive: true, force: true })
if (!passed) {
  console.error("live check: FAILED")
  process.exit(1)
}
process.exit(0)
