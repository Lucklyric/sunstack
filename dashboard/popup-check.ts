// The popup against a real tmux: `sunstack tmux popup` on a private server, in a client of the
// sizes that give it 100x30 and 60x25. Run: node popup-check.ts [folder for its screens]
// The rows and questions are made up, and the stand-in `sunstack` starts nothing. It needs tmux,
// Go and the native build (scripts/build-dashboard.sh).
import { execFileSync, spawnSync } from "node:child_process"
import { chmodSync, existsSync, mkdirSync, readFileSync, rmSync, statSync, writeFileSync } from "node:fs"
import { join } from "node:path"

const here = import.meta.dirname
const scratch = join(here, ".check-popup")
const bin = join(scratch, "bin")
const home = join(scratch, "home")
const keep = process.argv[2] ?? ""
const real = execFileSync("/bin/sh", ["-c", "command -v tmux"], { encoding: "utf8" }).trim()
const wait = (ms: number) => new Promise((done) => setTimeout(done, ms))
let failed = 0
function must(ok: boolean, what: string) {
  failed += ok ? 0 : 1
  console.log(`${ok ? "  ok" : "FAIL"}: ${what}`)
}

rmSync(scratch, { recursive: true, force: true })
mkdirSync(bin, { recursive: true })
mkdirSync(join(home, "cache"), { recursive: true })
execFileSync("go", ["build", "-o", join(bin, "sunstack-real"), "./cmd/sunstack"], { cwd: join(here, ".."), stdio: "inherit" })
writeFileSync(
  join(bin, "sunstack"),
  `#!/bin/sh
echo "$*" >> "${scratch}/sunstack.log"
case "$1 $2 $3" in
"tmux popup"*) exec "${bin}/sunstack-real" "$@" ;;
"tmux activity --asks")
  if [ -e "${scratch}/asks-$4.json" ]; then cat "${scratch}/asks-$4.json"; else echo "sunstack: error: $4 does not let studio read its panes" >&2; exit 1; fi ;;
"tmux activity --options") cat "${scratch}/options.json" ;;
"tmux option "*) "${bin}/sunstack-real" "$@" 2>> "${scratch}/real-option.log"
  if [ -e "${scratch}/option-fail" ]; then echo "sunstack: draft: Its input box already has text" >&2; exit 4; fi ;;
"tmux activity"*) sleep 1; cat "${scratch}/look.json" ;;
"org --json"*) cat "${scratch}/org.json" ;;
"attach "*) if [ -e "${scratch}/attach-fail" ]; then echo "sunstack: error: kite is not connected" >&2; exit 1; fi ;;
*) exit 1 ;;
esac
`,
)
chmodSync(join(bin, "sunstack"), 0o755)

const servers = ["sunstack-popup-check", "sunstack-popup-check-client"]
const env: Record<string, string> = { PATH: `${bin}:${process.env.PATH}`, HOME: home, SUNSTACK_HOME: home, SUNSTACK_HOST_NAME: "studio", SUNSTACK_DASHBOARD: join(here, "sunstack-dashboard"), TERM: "xterm-256color", LANG: "en_US.UTF-8", LC_ALL: "en_US.UTF-8" }
const run = (server: string, ...args: string[]) => spawnSync(real, ["-u", "-L", server, ...args], { encoding: "utf8", env })
const tm = (...args: string[]) => (run(servers[0] ?? "", ...args).stdout ?? "").trim()
const outer = (...args: string[]) => (run(servers[1] ?? "", ...args).stdout ?? "").replace(/\n$/, "")
const calls = () => (existsSync(join(scratch, "sunstack.log")) ? readFileSync(join(scratch, "sunstack.log"), "utf8").trim().split("\n") : [])

const start = Date.now()
const ago = (seconds: number) => new Date(start - seconds * 1000).toISOString().replace(/\.\d+Z/, "Z")
const id = (n: number) => `00000000-0000-4000-8000-${String(n).padStart(12, "0")}`
interface One {
  host: string
  you?: boolean
  session: string
  pane?: string
  tool: string
  state: string
  name: string
  title?: string
  sub: string
  place?: string
  last_active?: string
  since?: string
}
let list: One[] = []
/** As the connector orders them: the longest wait first, what works by place, and else the latest first. */
const RANK = ["pending", "active", "idle"]
const sorted = () => [...list].sort((a, b) => RANK.indexOf(a.state) - RANK.indexOf(b.state) || (a.state === "pending" ? (a.since ?? "").localeCompare(b.since ?? "") : a.state === "active" ? 0 : (b.last_active ?? "").localeCompare(a.last_active ?? "")))
const rows = (more: object = {}) => JSON.stringify({ schema: 1, at: ago((start - Date.now()) / 1000), connector: true, rows: sorted(), away: [{ name: "attic", seen_at: ago(3 * 3600), sessions: 1 }], ...more })
const file = join(home, "cache", "activity.json")
const put = () => writeFileSync(file, rows())
// As the connector does: a word at least every 10 seconds.
let runs = true
const beat = setInterval(() => runs && put(), 5000)
const popupText = () => outer("capture-pane", "-p", "-t", "c")

async function until(what: string, ok: () => boolean, most = 5000) {
  const from = performance.now()
  while (!ok()) {
    if (performance.now() - from > most) {
      must(false, `${what}: not within ${most} ms\n${popupText()}`)
      return -1
    }
    await wait(10)
  }
  return performance.now() - from
}
/** Closes the popup, if one is open, and opens a new one as prefix F does. */
async function open(first: string) {
  tm("display-popup", "-C")
  await until("no popup", () => !popupText().includes(" sunstack "))
  tm("run-shell", "-b", `sunstack tmux popup --pane ${homePane} --client "$(tmux list-clients -F '#{client_name}' | head -1)"`)
  return until(`the popup shows ${first}`, () => popupText().includes(first))
}
const press = (...keys: string[]) => outer("send-keys", "-t", "c", ...keys)
const type = (text: string) => outer("send-keys", "-t", "c", "-l", text)
/** What is inside the popup's frame. */
function inside() {
  const lines = popupText().split("\n")
  const top = lines.findIndex((line) => line.includes(" sunstack "))
  const from = (lines[top] ?? "").search(/[┌╭l]/)
  const end = lines.findIndex((line, at) => at > top && /[└╰]/.test(line.charAt(from)))
  const wide = (lines[top] ?? "").search(/[┐╮]/) - from - 1
  return lines.slice(top + 1, end).map((line) => line.slice(from + 1, from + 1 + wide).trimEnd())
}
const selected = () => inside().filter((line) => line.startsWith("▌"))
const at = (text: string) => inside().findIndex((line) => line.includes(text))
const closed = () => !popupText().includes(" sunstack ")
let homePane = ""

try {
  for (const server of servers) {
    run(server, "kill-server")
  }
  tm("-f", "/dev/null", "new-session", "-d", "-s", "work", "-n", "home", "-x", "114", "-y", "38", "cat")
  homePane = tm("list-panes", "-F", "#{pane_id}")
  const billing = tm("new-window", "-d", "-P", "-F", "#{pane_id}", "-n", "invoice-work", "cat")
  tm("new-session", "-d", "-s", "shop", "-x", "114", "-y", "38", "cat")
  const shop = tm("list-panes", "-t", "shop", "-F", "#{pane_id}")
  const choices = [{ id: "of-1", text: "1. Release now", recommended: true }, { id: "of-2", text: "2. Wait for the review" }, { id: "of-3", text: "3. Mail it to $TEAM", why: "This option has characters or words that the CLI could take as its own: type the answer there" }]
  writeFileSync(join(scratch, "options.json"), JSON.stringify([{ session: id(3), pane: shop, options: choices }]))
  outer("-f", "/dev/null", "new-session", "-d", "-s", "c", "-x", "114", "-y", "38", `TMUX= ${real} -u -L ${servers[0]} attach -t work`)
  outer("set-option", "-g", "status", "off")
  await until("a client", () => tm("list-clients") !== "")
  const here_ = () => tm("list-clients", "-F", "#{pane_id}")

  list = [
    { host: "kite", session: id(5), pane: "%1", tool: "codex", state: "pending", name: "data", title: "Monthly export", sub: "export, Codex on kite", last_active: ago(540), since: ago(540) },
    { host: "studio", you: true, session: id(1), pane: billing, tool: "claude", state: "pending", name: "billing", title: "Invoice status column", sub: "invoice-work, Claude Code on studio", last_active: ago(120), since: ago(120) },
    { host: "studio", you: true, session: id(2), pane: homePane, tool: "codex", state: "active", name: "review", title: "Review of the invoice change", sub: "invoice-work, Codex on studio", last_active: ago(5) },
    { host: "kite", session: id(4), pane: "%0", tool: "claude", state: "active", name: "report", title: "Weekly report", sub: "weekly-report, Claude Code on kite", last_active: ago(60) },
    { host: "kite", session: id(6), tool: "claude", state: "active", name: "Payment providers", sub: "research, Claude Code on kite", place: "tmux pane not known", last_active: ago(300) },
    { host: "studio", you: true, session: id(3), pane: shop, tool: "agy", state: "idle", name: "shop-ui", title: "Cart on small screens", sub: "cart, Antigravity CLI on studio", last_active: ago(840) },
    { host: "studio", you: true, session: id(7), tool: "claude", state: "idle", name: "Setup page", sub: "docs, Claude Code on studio", place: "no tmux pane", last_active: ago(3 * 3600) },
  ]
  writeFileSync(join(scratch, "asks-studio.json"), JSON.stringify([{ session: id(1), pane: billing, title: "Do you want to proceed?", about: 'npm run migrate -- --env staging && psql staging -c "SELECT status, count(*) FROM invoices"', choices: ["Yes", "Yes, and always allow access to /work/invoices", "No"] }]))
  writeFileSync(join(scratch, "asks-kite.json"), JSON.stringify([{ session: id(5), pane: "%1", title: "Which currency should the export use?", choices: ["CAD", "USD", "Type something else"] }]))
  const status: Record<string, string> = { pending: "waiting", active: "busy", idle: "idle" }
  const data = (host: string) => ({ host: { id: host, name: host }, at: ago(0), teams: [], free: [{ group: "/work", kind: "folder", sessions: list.filter((one) => one.host === host).map((one) => ({ tool: one.tool, session_id: one.session, pane: one.pane ?? "", where: one.pane ? "work:1.0" : "", name: one.name, cwd: "/work", status: status[one.state] ?? "idle", reach: "nudge", activity: { last_active: one.last_active } })) }] })
  writeFileSync(join(scratch, "org.json"), JSON.stringify({ ...data("studio"), others: [data("kite")] }))
  put()

  console.log("--- 100x30")
  const took = await open("Which currency")
  const first = await open("waiting for you")
  must(took >= 0 && first >= 0 && first < 1000, `prefix F to the first rows: ${first.toFixed(0)} ms`)
  await until("the questions", () => at("Which currency") > 0 && at("Do you want") > 0)
  let page = inside()
  must(page.length === 30 && page.every((line) => line.length <= 100), `it is ${page.length} rows`)
  const order = ["2 waiting for you", "data ", "billing ", "Working", "review ", "report ", "Payment providers", "Idle", "shop-ui "].map((text) => at(text))
  must(order.every((row, index) => row >= 0 && row > (order[index - 1] ?? -1)), `the longest wait first, then Working, then Idle: ${order.join(" ")}`)
  must(at("CAD / USD / Type something else") > 0 && at("Yes / Yes, and always allow access to /work/invoices / No") > 0 && at("npm run migrate") > 0, "both questions with the command and the choices")
  must(at("research, Claude Code on kite, tmux pane not known") > 0 && at("Payment providers") > 0 && !page.join("\n").includes("no pane"), "a pane that is not known is said to be not known")
  must(selected()[0]?.includes("data") === true, "the first one that waits is selected")
  if (keep) {
    writeFileSync(join(keep, "popup-100x30.txt"), page.join("\n") + "\n")
    writeFileSync(join(keep, "popup-100x30.ansi"), outer("capture-pane", "-p", "-e", "-t", "c") + "\n")
  }

  // The list changes under the user: the selection stays on its session, and a session that
  // only did something more does not change its place.
  press("Down")
  await until("billing selected", () => selected()[0]?.includes("billing") === true)
  await wait(2200)
  const before = at("billing ")
  const working = [at("review "), at("report ")]
  for (const one of list) {
    if (one.name === "report") {
      one.last_active = ago(-1)
    }
  }
  put()
  await until("the news of report", () => /report .* now$/.test(inside()[at("report ")] ?? ""))
  must(at("review ") === working[0] && at("report ") === working[1], "a session that does something more stays in its place")
  const answered = list[0]
  if (answered) {
    answered.state = "active"
    answered.since = undefined
  }
  press("Down")
  press("Up") // the user is moving through the page
  put()
  await wait(700)
  must(at("2 waiting") === 0 && at("billing ") === before, "no row moves while keys are pressed")
  await until("data goes to Working", () => at("1 waiting for you") === 0 && at("data ") > at("Working"))
  must(selected()[0]?.includes("billing") === true, "the selection stays on its session")
  if (answered) {
    answered.state = "pending"
    answered.since = ago(540)
  }

  // Enter: a pane of this host.
  must(here_() === homePane, "the client is on its first window")
  press("Enter")
  await until("the popup closes", closed)
  must(here_() === billing, `Enter on a session of this host goes to its pane: ${here_()}`)
  tm("select-window", "-t", "work:home")

  // Enter: another host. sunstack attach opens it, and says so when it cannot.
  put()
  writeFileSync(join(scratch, "attach-fail"), "")
  await open("Which currency")
  press("Enter")
  await until("why it cannot be opened", () => at("kite is not connected") > 0)
  rmSync(join(scratch, "attach-fail"))
  press("Enter")
  await until("the popup closes", closed)
  must(calls().filter((line) => line === `attach kite:${id(5)}`).length === 2, "Enter on a session of another host runs sunstack attach, which opens it there")

  // Enter: no known pane.
  await open("Payment providers")
  type("/payment")
  await until("only the one", () => at("Payment providers") > 0 && at("billing ") < 0)
  press("Enter")
  press("Enter")
  await until("why not", () => at("The tmux pane of Payment providers is not known") > 0)
  must(!closed(), "Enter with no known pane says that it is not known, and the popup stays")
  press("Escape")
  await until("all rows again", () => at("billing ") > 0)
  type("/setup")
  press("Enter")
  await until("Setup page", () => selected()[0]?.includes("Setup page") === true)
  press("Enter")
  await until("why not", () => at("Setup page runs in no tmux pane") > 0)
  press("Escape")
  await until("all rows again", () => at("billing ") > 0) // else the terminal takes Esc and n for alt+n

  // n, the menu with . and with the right button, and Tab.
  type("n")
  await until("n", () => selected()[0]?.includes("data") === true)
  type("n")
  await until("n again", () => selected()[0]?.includes("billing") === true)
  type(".")
  await until("the menu", () => at("Go to pane") > 0 && at("Kill session") > 0)
  must(at("Pin") > 0 && at("Hide (this dashboard only)") > 0, "the menu opens with .")
  if (keep) {
    writeFileSync(join(keep, "popup-menu.txt"), inside().join("\n") + "\n")
  }
  press("Escape")
  await until("the menu closes", () => at("Kill session") < 0)
  const lines = popupText().split("\n")
  const y = lines.findIndex((line) => line.includes("shop-ui ")) + 1
  const x = (lines[y - 1] ?? "").indexOf("shop-ui") + 1
  type(`\x1b[<2;${x};${y}M\x1b[<2;${x};${y}m`)
  await until("the menu", () => at("Go to pane") > 0)
  must(selected()[0]?.includes("shop-ui") === true, "the right button selects its row and opens the menu")
  press("Enter")
  await until("the popup closes", closed)
  must(here_() === shop, "Go to pane in the menu")

  // The options that the last reply of shop-ui ends with.
  tm("switch-client", "-t", "work:home")
  await open("3 options")
  must(at("3 options") === at("shop-ui ") + 1 && inside().filter((line) => line.includes(" options")).length === 1, "a row says that its reply ends with options")
  press("End")
  press("Up")
  await until("shop-ui", () => selected()[0]?.includes("shop-ui") === true)
  if (keep) {
    writeFileSync(join(keep, "popup-options-row.ansi"), outer("capture-pane", "-p", "-e", "-t", "c") + "\n")
  }
  type(".")
  await until("the options", () => at('Write "1. Release now" (recommended)') > 0)
  const go = at("Go to pane")
  must(at("› Go to pane") === go && at('Write "2. Wait for the review"') === go + 2 && at("Copy tmux target") === go + 4, "the menu has them under Go to pane, which stays the first")
  if (keep) {
    writeFileSync(join(keep, "popup-options.txt"), inside().join("\n") + "\n")
    writeFileSync(join(keep, "popup-options.ansi"), outer("capture-pane", "-p", "-e", "-t", "c") + "\n")
  }
  writeFileSync(join(scratch, "option-fail"), "")
  press("Down")
  press("Enter")
  await until("why not", () => at("Not written. Its input box already has text") > 0)
  must(!closed() && here_() === homePane, "a refusal says why, and the popup stays")
  rmSync(join(scratch, "option-fail"))
  type(".")
  await until("the menu", () => at("Go to pane") > 0)
  for (let n = 0; n < 3; n++) {
    press("Down")
  }
  press("Enter")
  await until("why not", () => at("type the answer there") > 0)
  type(".")
  await until("the menu", () => at("Go to pane") > 0)
  press("Down")
  press("Down")
  press("Enter")
  await until("the popup closes", closed)
  const picked = calls().filter((line) => line.startsWith("tmux option "))
  must(picked.join() === [1, 2].map((n) => `tmux option ${shop} --session ${id(3)} --pick of-${n}`).join() && here_() === shop, "one is written into its pane, which is then shown")
  must(!readFileSync(file, "utf8").includes("Release now"), "no option is in the file")
  // The panes here run no CLI, so the real command writes nothing. It is asked by the user.
  const told = readFileSync(join(scratch, "real-option.log"), "utf8")
  must(told.includes("no longer runs in pane") && !told.includes("user_only"), "sunstack takes the popup for the user")
  tm("switch-client", "-t", "work:home")
  await open("Which currency")
  press("Down")
  press("Tab")
  await until("the whole dashboard", () => at("Active") > 0 && at("Which currency") < 0)
  await until("billing in the tree", () => inside().some((line) => line.includes("billing")))
  if (keep) {
    writeFileSync(join(keep, "popup-tab.txt"), inside().join("\n") + "\n")
  }
  press("BSpace")
  await until("Activity again", () => at("Which currency") > 0)
  must(selected()[0]?.includes("billing") === true, "Tab opens the whole dashboard, and backspace goes back to the same row")
  must(statSync(file).size > 0 && !readFileSync(file, "utf8").includes("migrate"), "no question is written to the file")

  // The tmux prefix, then F, closes it as before.
  press("C-b")
  type("F")
  await until("prefix F closes it", closed)

  // A host whose questions cannot be read, and a session that waits with none that can be read.
  rmSync(join(scratch, "asks-kite.json"))
  writeFileSync(join(scratch, "asks-studio.json"), JSON.stringify([{ session: id(1), pane: billing, why: "its question is not one that is known", end: ["Press y to run the migration", "or n to stop"] }]))
  await open("Press y to run the migration")
  await until("why", () => at("Its question is not known: kite does not let studio read its panes") > 0)
  must(true, "the end of the screen when the question is not known, and why when nothing is")

  console.log("--- the connector does not run")
  runs = false
  list = list.filter((one) => one.host === "studio")
  writeFileSync(join(scratch, "look.json"), rows({ connector: false }))
  writeFileSync(file, rows({ at: ago(3600) }))
  await open("The connector does not run here")
  must(at("Reading the sessions") === 0 && at("billing") < 0, "it says so, and shows no rows of an hour ago")
  await until("the rows", () => at("billing ") > 0)
  must(at("The connector does not run here") > 0, "its own look gives the rows, and it still says so")
  rmSync(file)
  await open("The connector does not run here")
  await until("the rows", () => at("billing ") > 0)
  must(true, "the same with no file at all")
  if (keep) {
    writeFileSync(join(keep, "popup-no-connector.txt"), inside().join("\n") + "\n")
  }

  console.log("--- 60x25")
  tm("display-popup", "-C")
  outer("resize-window", "-t", "c", "-x", "69", "-y", "32")
  await until("the size", () => tm("list-clients", "-F", "#{client_width}x#{client_height}") === "69x32")
  list = JSON.parse(JSON.stringify([...list])) as One[]
  list.unshift(answered as One)
  list.push({ host: "kite", session: id(6), tool: "claude", state: "active", name: "Payment providers", sub: "research, Claude Code on kite", place: "tmux pane not known", last_active: ago(300) })
  writeFileSync(join(scratch, "asks-kite.json"), JSON.stringify([{ session: id(5), pane: "%1", title: "Which currency should the export use?", choices: ["CAD", "USD", "Type something else"] }]))
  runs = true
  put()
  await open("Which currency")
  page = inside()
  must(page.length === 25 && page.every((line) => line.length <= 60), `it is ${page.length} rows, none too wide`)
  must(at("more ↓") > 0, `it says how many more there are: ${page[at("more ↓")]?.trim()}`)
  if (keep) {
    writeFileSync(join(keep, "popup-60x25.txt"), page.join("\n") + "\n")
    writeFileSync(join(keep, "popup-60x25.ansi"), outer("capture-pane", "-p", "-e", "-t", "c") + "\n")
  }
  press("End")
  await until("the last row", () => selected().length >= 2 && at("more ↑") > 0)
  press("Escape")
  await until("Esc closes it", closed)
} finally {
  clearInterval(beat)
  for (const server of servers) {
    run(server, "kill-server")
  }
}
rmSync(scratch, { recursive: true, force: true })
console.log(failed ? `popup check: ${failed} FAILED` : "popup check: passed")
process.exit(failed ? 1 : 0)
