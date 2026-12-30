// Activity, the first page of the tmux popup: what waits for the user, with its question, then all
// other sessions by host, project and tmux window, a line each. The rows come from sunstack (internal/web/rows.go), so the web app has the same ones.
import { type Color, widthOf } from "tui"

export interface Row {
  host: string
  you?: boolean
  session?: string
  pane?: string
  tool: string
  state: string
  name: string
  title?: string
  sub: string
  place?: string
  folder?: string
  where?: string
  last_active?: string
  since?: string
  /** The user keeps it on top: its place among those of its host, from 1. */
  pinned?: number
}
export interface Away {
  name: string
  seen_at?: string
  sessions: number
}
/** The file the connector keeps, and the output of `sunstack tmux activity`. */
export interface Kept {
  at: string
  connector: boolean
  rows: Row[]
  away: Away[]
}
/** What a session waits with: its question, or the end of its screen when that cannot be read. */
export interface Question {
  session?: string
  pane?: string
  title?: string
  about?: string
  choices?: string[]
  end?: string[]
  why?: string
}
/** An option of a session's last reply. `why` says why it cannot be written for the user. */
export interface Choice {
  id: string
  text: string
  recommended?: boolean
  why?: string
}
/** The options that a session on this host offers. */
export interface Offer {
  session: string
  pane: string
  options: Choice[]
}
export interface Part {
  /** Its column, or -1 for the right end. */
  x: number
  text: string
  fg: Color
  bold: boolean
}
export interface Shown {
  /** The key of its row, or "" for a title, a note or a gap. */
  key: string
  parts: Part[]
}

// The web app's colors (internal/web/app/app.css): color is for states alone.
export const INK: Color = "#f4f4f5"
export const SOFT: Color = "#a0a0a8"
export const REST: Color = "#6f6f78"
export const WAIT: Color = "#ffb224"
export const WORK: Color = "#6bb3ff"
export const RAISE: Color = "#1f1f22"

const STATES = ["pending", "active", "idle", "unknown"]
const PLAIN: Record<string, string> = { pending: "!", active: "▶", idle: "‖", unknown: "?", claude: "✳", codex: "❯", agy: "∧" }
const NERD: Record<string, string> = { pending: "\u{f12a}", active: "\u{f04b}", idle: "\u{f04c}", unknown: "\u{f128}", claude: "\u{f06a9}", codex: "\u{f121}", agy: "\u{f077}" }

export function keyOf(row: Row) {
  return `${row.host} ${row.session ?? ""} ${row.pane ?? ""}`
}

/** The question's key: a host reads the questions of all its sessions at once. */
export function askKey(host: string, session: string, pane: string) {
  return `${host} ${session || pane}`
}

function stateOf(row: Row) {
  return STATES.includes(row.state) ? row.state : "unknown"
}

/**
 * The rows of `next` for a screen that shows `shown`: a row stays where it is among those of its
 * state, however often its session does something. One that comes to a state goes to the end of
 * those that wait, since it waits the shortest, and to the top of those that are idle, since it is
 * the latest. What works is by place in `next`, and that does not change by itself.
 */
export function settle(shown: readonly Row[], next: readonly Row[]) {
  const out: Row[] = []
  for (const state of STATES) {
    if (state === "active") {
      out.push(...next.filter((row) => row.state === state))
      continue
    }
    const now = new Map<string, Row>()
    for (const row of next) {
      if (stateOf(row) === state) {
        now.set(keyOf(row), row)
      }
    }
    const stay: Row[] = []
    for (const row of shown) {
      const same = stateOf(row) === state ? now.get(keyOf(row)) : undefined
      if (same) {
        stay.push(same)
        now.delete(keyOf(row))
      }
    }
    out.push(...(state === "pending" ? [...stay, ...now.values()] : [...now.values(), ...stay]))
  }
  return out
}

/** Whether it is in the part of the pinned ones. One that waits is with those that wait. */
function onTop(row: Row) {
  return (row.pinned ?? 0) > 0 && row.state !== "pending"
}

/** What the row's session works on: its folder. */
export function projectOf(row: Row) {
  return (row.folder ?? "").replace(/\/+$/, "").split("/").pop() ?? ""
}

/** Its tmux session, window and pane, to compare. One with no pane is after them. */
function placeKey(row: Row) {
  const at = /^(.*):(\d+)\.(\d+)$/.exec(row.where ?? "")
  return at && row.pane ? `0 ${at[1] ?? ""} ${(at[2] ?? "").padStart(6)} ${(at[3] ?? "").padStart(6)}` : "1"
}

/**
 * The rows as they are on the page: those that wait first, as they are, then the pinned ones as the
 * user pinned them, then this host and the others, each by project and place. `seen` keeps the hosts and projects in the order in which they
 * came, the busiest first, so that none moves while the page is open.
 */
export function arrange(rows: readonly Row[], seen: string[]) {
  const top = rows.filter(onTop).sort((a, b) => Number(b.you === true) - Number(a.you === true) || (a.host < b.host ? -1 : a.host > b.host ? 1 : 0) || (a.pinned ?? 0) - (b.pinned ?? 0))
  const rest = rows.filter((row) => row.state !== "pending" && !onTop(row))
  for (const mine of [true, false]) {
    for (const row of rows) {
      for (const one of [row.host, `${row.host} ${projectOf(row)}`]) {
        if ((row.you === true) === mine && !seen.includes(one)) {
          seen.push(one)
        }
      }
    }
  }
  const at = new Map(rest.map((row) => [row, { host: seen.indexOf(row.host), project: seen.indexOf(`${row.host} ${projectOf(row)}`), place: placeKey(row) }]))
  rest.sort((a, b) => {
    const one = at.get(a)
    const two = at.get(b)
    return !one || !two ? 0 : one.host - two.host || one.project - two.project || (one.place < two.place ? -1 : one.place > two.place ? 1 : 0)
  })
  return [...rows.filter((row) => row.state === "pending"), ...top, ...rest]
}

/** What the sessions do, in words: "2 working, 5 idle". */
export function tally(rows: readonly Row[]) {
  const count = (state: string) => rows.filter((row) => stateOf(row) === state).length
  return [[count("pending"), "waiting"], [count("active"), "working"], [count("idle"), "idle"], [count("unknown"), "not known"]]
    .filter(([n]) => n !== 0)
    .map(([n, word]) => `${n} ${word}`)
    .join(", ")
}

/** How long ago, in the web app's words. */
export function age(iso: string | undefined, now: number) {
  const at = Date.parse(iso ?? "")
  if (!iso || Number.isNaN(at)) {
    return ""
  }
  const seconds = Math.max(0, (now - at) / 1000)
  return seconds < 60
    ? "now"
    : seconds < 3600
      ? `${Math.floor(seconds / 60)} min`
      : seconds < 86400
        ? `${Math.floor(seconds / 3600)} h`
        : `${Math.floor(seconds / 86400)} d`
}

/** `value` on one line, without control characters, cut to `room` columns. */
export function cut(value: string, room: number) {
  let out = ""
  let wide = 0
  const line = value.replace(/\x1b\[[0-9;?]*[A-Za-z]/g, "").replace(/\s*\n\s*/g, " ⏎ ").replace(/\t/g, " ").trim()
  for (const char of line) {
    if (char < " " || (char >= "\x7f" && char < "\xa0")) {
      continue
    }
    const size = widthOf(char)
    if (wide + size > room - 1 && out.length + char.length < line.length) {
      return room > 0 ? `${out}…` : ""
    }
    if (wide + size > room) {
      return out
    }
    out += char
    wide += size
  }
  return out
}

/** How many lines each question gets: the same for all, so that one that is read late moves nothing. */
export function questionLines(waits: number, rows: number) {
  return waits * 6 <= rows * 0.65 ? 3 : waits * 5 <= rows * 0.85 ? 2 : 1
}

function questionText(asked: Question | undefined, error: string, count: number): { text: string; fg: Color }[] {
  if (!asked) {
    return [{ text: error ? `Its question is not known: ${error}` : "Reading its question", fg: REST }]
  }
  const title = asked.title ?? ""
  const about = asked.about ?? ""
  if (!title && !about) {
    const end = (asked.end ?? []).slice(-count)
    return end.length > 0 ? end.map((text) => ({ text, fg: SOFT })) : [{ text: `Its question is not known: ${asked.why || "look at its pane"}`, fg: REST }]
  }
  const choices = (asked.choices ?? []).join(" / ")
  const all = [...(title ? [{ text: title, fg: INK }] : []), ...(about ? [{ text: about, fg: INK }] : []), ...(choices ? [{ text: choices, fg: SOFT }] : [])]
  // With less room the command says more than "Do you want to proceed?".
  return about && title && all.length > count ? all.slice(1) : all
}

export interface Page {
  rows: readonly Row[]
  away: readonly Away[]
  asked: Map<string, Question>
  /** Why a host's questions could not be read. */
  errors: Map<string, string>
  /** What the last reply of a session offers, by its row's key. */
  offers: ReadonlyMap<string, readonly Choice[]>
  /** The names of the tmux windows, by host and pane. */
  windows: ReadonlyMap<string, string>
  /** Rows the user hid in the dashboard. */
  hidden: number
  find: string
  icons: boolean
  now: number
}

/** The lines of the page, `wide` columns each. */
export function lay(page: Page, wide: number, high: number): Shown[] {
  const out: Shown[] = []
  const signs = page.icons ? NERD : PLAIN
  const say = (text: string) => out.push({ key: "", parts: [{ x: 1, text: cut(text, wide - 2), fg: REST, bold: false }] })
  const gap = () => out.push({ key: "", parts: [] })
  const waits = page.rows.filter((row) => row.state === "pending").length
  const count = questionLines(waits, high)
  for (const row of page.rows.slice(0, waits)) {
    const key = keyOf(row)
    const since = age(row.since, page.now)
    const room = wide - 6 - widthOf(since) - 3
    const name = cut(row.name, room)
    const parts: Part[] = [
      { x: 2, text: signs.pending ?? "!", fg: WAIT, bold: true },
      { x: 4, text: signs[row.tool] ?? row.tool.slice(0, 1), fg: SOFT, bold: false },
      { x: 6, text: name, fg: INK, bold: true },
    ]
    const left = room - widthOf(name) - 2
    if (row.title && left >= 8) {
      parts.push({ x: 8 + widthOf(name), text: cut(row.title, left), fg: SOFT, bold: false })
    }
    parts.push({ x: -1, text: since, fg: WAIT, bold: false })
    out.push({ key, parts })
    out.push({ key, parts: [{ x: 6, text: cut(row.place ? `${row.sub}, ${row.place}` : row.sub, wide - 8), fg: REST, bold: false }] })
    const text = questionText(page.asked.get(askKey(row.host, row.session ?? "", row.pane ?? "")), page.errors.get(row.host) ?? "", count)
    for (let line = 0; line < count; line++) {
      const one = text[line]
      out.push(one ? { key, parts: [{ x: 6, text: cut(one.text, wide - 8), fg: one.fg, bold: false }] } : { key: "", parts: [] })
    }
    gap()
  }
  // The columns: the project, its window, and what runs there. With little room the window goes.
  const rest = page.rows.slice(waits)
  const windowOf = (row: Row) => (row.place ? row.place.replace("tmux pane", "pane") : (page.windows.get(`${row.host} ${row.pane ?? ""}`) ?? `window ${/:(\d+)\./.exec(row.where ?? "")?.[1] ?? "?"}`))
  const fits = (all: string[], most: number) => Math.min(most, all.reduce((room, one) => Math.max(room, widthOf(one)), 0))
  const first = fits(rest.map(projectOf), Math.floor(wide * 0.22))
  const second = wide < 76 ? 0 : fits(rest.map(windowOf), Math.floor(wide * 0.2))
  const from = 2 + first + 2 + (second > 0 ? second + 2 : 0)
  const several = rest.some((row) => row.host !== rest[0]?.host)
  let host = ""
  let project = ""
  let window = ""
  for (const row of rest) {
    const part = onTop(row) ? "Pinned" : row.host
    if (`${onTop(row)} ${part}` !== host) {
      if (host !== "") {
        gap()
      }
      host = `${onTop(row)} ${part}`
      project = ""
      const all = onTop(row) ? "" : tally(rest.filter((one) => one.host === part && !onTop(one)))
      const title = cut(part, wide - widthOf(all) - 5)
      out.push({ key: "", parts: [{ x: 1, text: title, fg: INK, bold: true }, { x: widthOf(title) + 3, text: all, fg: REST, bold: false }] })
    }
    const state = stateOf(row)
    const key = keyOf(row)
    const parts: Part[] = []
    const mine = projectOf(row)
    const inside = `${/^(.*)\.\d+$/.exec(row.where ?? "")?.[1] ?? row.where ?? ""} ${row.place ?? ""}`
    if (mine !== project) {
      parts.push({ x: 2, text: cut(mine, first), fg: INK, bold: false })
    }
    if (second > 0 && (mine !== project || inside !== window)) {
      parts.push({ x: first + 4, text: cut(windowOf(row), second), fg: REST, bold: false })
    }
    project = mine
    window = inside
    const offered = state === "idle" ? (page.offers.get(key)?.length ?? 0) : 0
    const end = `${onTop(row) && several ? `${cut(row.host, 16)}  ` : ""}${offered > 0 ? `${offered} options  ` : ""}${age(row.last_active, page.now)}`
    const room = wide - from - 4 - widthOf(end) - 3
    const name = cut(row.name, room)
    parts.push({ x: from, text: signs[state] ?? "?", fg: state === "active" ? WORK : REST, bold: true })
    parts.push({ x: from + 2, text: signs[row.tool] ?? row.tool.slice(0, 1), fg: SOFT, bold: false })
    parts.push({ x: from + 4, text: name, fg: INK, bold: state === "active" })
    const left = room - widthOf(name) - 2
    if (row.title && left >= 8) {
      parts.push({ x: from + 6 + widthOf(name), text: cut(row.title, left), fg: SOFT, bold: false })
    }
    parts.push({ x: -1, text: end, fg: SOFT, bold: false })
    out.push({ key, parts })
  }
  if (page.rows.length === 0) {
    say(page.find ? `Nothing here has "${page.find}" in it.` : "No agent session runs on a connected host.")
  }
  if (page.hidden > 0 || page.away.length > 0) {
    gap()
  }
  if (page.hidden > 0) {
    say(`${page.hidden} hidden by you. The settings (,) show ${page.hidden === 1 ? "it" : "them"} again.`)
  }
  for (const host of page.away) {
    const heard = age(host.seen_at, page.now)
    say(
      heard
        ? `${host.name} is not connected. Last heard from ${heard === "now" ? "just now" : `${heard} ago`}, with ${host.sessions} ${host.sessions === 1 ? "session" : "sessions"}.`
        : `${host.name} is not connected, and nothing is known of it yet.`,
    )
  }
  return out
}
