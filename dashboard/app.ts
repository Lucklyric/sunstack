// The Sunstack dashboard: this host's sessions by host, folder and role, on the tui library.
// Run: node app.ts [--file saved.json] [--dir folder] [--pane %id] [--order dashboard.json] [--popup]
// Build: scripts/build-dashboard.sh (scriptc, for this platform)
import { type ChildProcess, execFile } from "node:child_process"
import { closeSync, existsSync, mkdir, openSync, readdir, readFile, readFileSync, readSync, rename, statSync, unlink, writeFile, writeFileSync } from "node:fs"
import { dirname, join } from "node:path"
import {
  type Color,
  createMarkdown,
  createTypeahead,
  defaultTheme,
  definePrimitive,
  Dialog,
  drawBox,
  drawLines,
  flattenTree,
  type Frame,
  type Key,
  type ListboxItem,
  matchesShortcut,
  paint,
  type PrimitiveContext,
  type Rect,
  type RootProps,
  runApp,
  scrollIntoView,
  type StyleInput,
  Tabs,
  text,
  type Theme,
  type TreeItem,
  type TreeRow,
  truncate,
  wheelOffset,
  widthOf,
  wrap,
} from "tui"
import { arrange, askKey, type Choice, cut, INK, type Kept, keyOf as rowKey, lay, type Offer, type Question, RAISE, REST, type Row, settle, SOFT, tally, WAIT } from "./activity.ts"

// Only the fields the screen reads. A field that is missing in some sessions is optional:
// the native build checks parsed JSON against these types and throws on a mismatch.
interface Activity {
  /** Claude Code's title for it: on this host only, the CLI does not send it to others. */
  title?: string
  last_prompt?: string
  last_reply?: string
  last_active?: string
}
interface Session {
  tool: string
  /** The Sunstack launcher it was started with; absent for a session Sunstack did not start. */
  launcher?: string
  pid?: number
  status: string
  session_id?: string
  pane?: string
  /** The terminal it runs in, for a session outside tmux. */
  tty?: string
  /** interactive or background (a Claude Code background session), and how a message reaches it. */
  kind?: string
  reach?: string
  /** A background session's Claude Code job ID, which `claude attach` takes. */
  job?: string
  /** The tmux panes where `claude attach <job>` shows a background session, in tmux order. */
  attached?: { pane: string; where: string }[] | null
  /** When a closed session last wrote its transcript (the `closed` list). */
  ended_at?: string
  /** The agent whose claim it held: a closed session's role. */
  agent?: string
  /** Set here, not by the data: its pane is the first of `attached`. */
  viewed?: boolean
  /** Set here too: every pane of `attached`, the first being `pane`. */
  views?: string[]
  where?: string
  /** Its pane was closed with an undo, or hidden: from where, and until when. */
  hidden?: { kind: string; until?: string; from: string } | null
  label?: string
  name?: string
  cwd?: string
  doing?: string
  doing_at?: string
  activity?: Activity
}
interface Agent {
  id: string
  /** The tool its sessions start with, when the data gives it. */
  tool?: string
  duty?: string
  pending?: number
  sessions?: Session[] | null
}
interface Team {
  id: string
  name: string
  root?: string
  agents?: Agent[] | null
  free?: Session[] | null
}
interface Group {
  group: string
  kind?: string
  sessions?: Session[] | null
}
/** What one host reports: the shape of `sunstack org --json`. */
interface Snapshot {
  host: { id?: string; name: string }
  at: string
  teams?: Team[] | null
  free?: Group[] | null
  /** Sessions that ended lately, newest first: a Sunstack that has the list gives it. */
  closed?: Session[] | null
}
/** This host's data. A saved file may carry other hosts' snapshots in `others`. */
interface Org {
  /** Only the local org response carries Claude account folders, by session ID. */
  background_configs?: Record<string, string>
  host: { id?: string; name: string }
  at: string
  teams?: Team[] | null
  free?: Group[] | null
  closed?: Session[] | null
  others?: Snapshot[] | null
}
/** A file the sunstack connector keeps for each other host of the org. */
interface Cache {
  snapshot?: Snapshot
}
interface Roster {
  roster?: { hosts?: { id: string; name: string }[] | null }
}
/** The order the user dragged folders and roles into, by host and by folder. */
interface Order {
  folders: Record<string, string[]>
  roles: Record<string, string[]>
  /** The pinned sessions, by host, in the order of the "Pinned" area. */
  pins: Record<string, Pin[]>
  /** The main box's width the user dragged it to, by host. */
  main: Record<string, number>
  /** Whether the side panel of the wide layout is open. */
  panel: boolean
  /** The rows hidden by hand, and the settings. */
  hidden: Hidden[]
  settings: Settings
}
interface SavedOrder {
  folders?: Record<string, string[]>
  roles?: Record<string, string[]>
  pins?: Record<string, Pin[]>
  main?: Record<string, number>
  panel?: boolean
  hidden?: Hidden[]
  settings?: SavedSettings
}
/**
 * A row hidden by hand, in this dashboard only: by its session ID, or for a closed row with none,
 * by the key the closed list uses (folder, role and name). `active` is the session's newest time
 * when it was hidden: a newer one unhides it. `seen` is the last day it was in the data.
 */
interface Hidden {
  id: string
  key: string
  active: string
  seen: string
}
/** What the settings dialog sets. A new setting is a field here and an entry in SETTINGS. */
interface Settings {
  /** Rows with no activity for this many days are hidden; 0: never. */
  hideDays: number
  showHidden: boolean
  /** The closed list: how many days back and how many rows (sunstack org --closed-days, --closed-max). */
  closedDays: number
  closedMax: number
  /** Seconds between two reads of the data. */
  refresh: number
  /** The New session dialog's tool and launcher; "": as the host's defaults. */
  tool: string
  launcher: string
}
interface SavedSettings {
  hideDays?: number
  showHidden?: boolean
  closedDays?: number
  closedMax?: number
  refresh?: number
  tool?: string
  launcher?: string
}
/**
 * A pinned session: by its folder, its role and its name, so a new session of that name is the
 * pinned one too. Its ID, pane and launcher are the last seen, to resume it once it has closed.
 */
interface Pin {
  folder: string
  role: string
  name: string
  id: string
  pane: string
  tool: string
  launcher: string
}
/**
 * A session this run saw on this host. When it leaves the data it stays as a dim "closed" row
 * while tmux still has its pane at a shell (`shell` is "checking", then "open" or "gone"), or for
 * as long as it is pinned.
 */
interface Seen {
  folder: string
  role: string
  name: string
  session: Session
  shell: string
}

interface Host {
  id: string
  name: string
  at: string
  local: boolean
}
/** What a tree row stands for. `kind` is host, folder, role, free or session. */
interface Node {
  kind: string
  value: string
  parent: string
  label: string
  host: Host
  /** The folder it is in, or is. */
  path: string
  /** What the order file calls it: a folder's path or a role's ID. */
  sortKey: string
  team: Team | null
  agent: Agent | null
  session: Session | null
  /** Every session under it. */
  sessions: Session[]
  /** Whether it is the current folder, or inside it. */
  current: boolean
  /** Said dim beside the name: the parent folder, when two folders of a host share a name. */
  note?: string
  /** A session row shown while "show hidden rows" is on: hidden by hand or by age. */
  hidden?: string
}
interface Folder {
  path: string
  name: string
  note: string
  team: Team | null
  roles: Agent[]
  free: Session[]
  current: boolean
}
interface MenuItem {
  action: string
  label: string
  enabled: boolean
  /** It ends sessions: drawn apart in the warning color, and it only opens a dialog. */
  danger: boolean
  /** Why it does not apply, for the message line when it is chosen anyway. */
  why?: string
}
/** A line of the details: a name in its style, then a value in its own. */
interface Line {
  name: string
  value: string
  nameStyle: StyleInput
  style: StyleInput
  /** Drawn from the left edge, with no room kept for a name: a command's output. */
  flat: boolean
  /** A row of a table: each cell's column, text and style, in place of the name and value. */
  cells?: { at: number; text: string; style: StyleInput }[]
  /** The row of the tree a click on this line selects. */
  pick?: string
}
/** One command a closing action runs, and the folder it runs in. */
interface Step {
  args: string[]
  cwd: string
  /** What runs: sunstack, or tmux for the attached view of a background session. */
  program?: string
  /** For a kill among several: the session, to read its status again before the command runs. */
  id?: string
  name?: string
  checked?: boolean
}
/** What a tab reads without holding the screen: a board file, or a command's output. */
interface Doc {
  /** loading, ready, missing or failed. */
  state: string
  text: string
  /** The refresh it was last read in. */
  round: number
  busy: boolean
}
/** A run of a pane's text in one style, as tmux reported it. */
interface Span {
  text: string
  style: StyleInput
}
/** A key on its way to a pane: literal text, or a key by its tmux name. */
interface Stroke {
  id: string
  text: string
  name: string
}
/** Something drawn in one row that the pointer can be on: a tab, a button. */
/** A neighbor's pane as it was last read for its tile. */
interface Tile {
  id: string
  rows: Span[][]
  at: number
  busy: boolean
  gone: boolean
}
/** A turn of a conversation: a prompt of the user's, or the text of a reply. */
interface Turn {
  user: boolean
  text: string
}
/** A session's conversation from the end of its transcript, for a session with no pane to show. */
interface Chat {
  path: string
  size: number
  at: number
  /** When the file was last looked at. */
  checked: number
  turns: Turn[]
}
/** A line of a Claude Code transcript: only what the conversation needs. */
interface Block {
  type: string
  text?: string
}
interface Entry {
  type: string
  isMeta?: boolean
  isSidechain?: boolean
  isCompactSummary?: boolean
  message?: { content?: string | Block[] }
}

interface Spot {
  key: string
  from: number
  to: number
}
/** A scrollbar as it was last drawn: where, how long its thumb is and where, and what it scrolls. */
interface Bar {
  x: number
  y: number
  rows: number
  size: number
  at: number
  total: number
  view: number
}
/** A dialog that asks before sessions are closed, then shows what the commands printed. */
interface Ask {
  kind: string
  title: string
  lines: Line[]
  /** The commands the confirm button runs, fixed when the dialog opened. */
  steps: Step[]
  /** The confirm button's label, or "" when there is nothing to confirm. */
  confirm: string
  /** loading, ask, running or done. */
  phase: string
  offset: number
  /** What it is about, for the title of the result: a session, a role or a folder. */
  subject: string
  /** The commands that ended well and badly, and the sessions left alone. */
  ok: number
  bad: number
  skipped: string[]
  /** The New session dialog's choices: the dialog is a form while it has them. */
  form?: Form
}
/** What `sunstack spawn` is given from the New session dialog. */
interface Form {
  /** The folder's row, and the row it was opened from: the folder, a role or "Free Sessions". */
  folder: string
  from: string
  /** What can be started: each role's agent ID, and "" for a free session. */
  kinds: string[]
  kind: string
  name: string
  /** "" for a role: its own default, and no --tool. */
  tool: string
  /** Whether the user chose the tool: a role chosen after keeps it. */
  picked: boolean
  launcher: string
  /** The field the keys are on: kind, name, tool, launcher or buttons. */
  field: string
}
/** A piece of a row of the New session dialog: where it starts, what it says, and what a click on it picks. */
interface Seg {
  at: number
  text: string
  style: StyleInput
  key?: string
}
/** A hand-drawn part of the screen that takes the focus, keys and the mouse as a component does. */
interface AreaProps extends RootProps {
  onKey: (key: Key) => boolean
  onMouse: (key: Key) => boolean
  /** Takes Tab and shift+Tab as keys of its own, where Tab would move the focus: live mode. */
  takesTab?: boolean
}
interface Hint {
  action: string
  keys: string
  description: string
  from: number
  to: number
}

const REFRESH = 10_000
// A shown pane is read again this often, and this often in live mode.
const POLL = 1000
const LIVE_POLL = 300
const NARROW = 72
// From this width on there are three columns: the tree, the main view, and a side panel of details.
const WIDE = 150
const DOUBLE = 400
const LABEL = 13
const STATUSES = ["busy", "waiting", "blocked", "idle", "not seen", "stale"]
// A session that has ended but is remembered: pinned, or with its pane still open at a shell.
const CLOSED = "closed"
const BUFFER = 8 * 1024 * 1024

// The palette: every color of the app is here. `ink` is text on a filled pill.
const ink: Color = "#0d1117"
const busy: Color = "#3fb950"
const waiting: Color = "#e3b341"
const blocked: Color = "#ff7b72"
const quiet: Color = "#8b949e"
const faint: Color = "#6e7681"
const accent: Color = "#58a6ff"
const bright: Color = "#f0f6fc"
const plain: Color = "#c9d1d9"
const bar: Color = "#1f4b8f"
const moving: Color = "#6e40c9"
const raised: Color = "#21262d"
// The highlight while the other side has the focus, and a closing action.
const resting: Color = "#30363d"
// Under the pointer: weaker than the highlight. A button's face, and a scrollbar's parts.
const hovered: Color = "#1c2128"
const pushed: Color = "#1f6feb"
const liveColor: Color = "#3fb950"
const face: Color = "#30363d"
const faceOver: Color = "#484f58"
const track: Color = "#21262d"
const thumb: Color = "#8b949e"
const danger: Color = "#ff7b72"
const alarm: Color = "#8e1519"

const theme: Theme = {
  ...defaultTheme,
  primary: { fg: accent, bold: true },
  heading: { fg: bright, bold: true },
  muted: { fg: quiet },
  highlight: { bg: bar, fg: bright },
  active: { fg: bright, bold: true, underline: true },
  code: { fg: "#79c0ff" },
  link: { fg: accent, underline: true },
  border: { fg: waiting },
}

/** The tree and the right side's text are drawn by hand: this makes each a part with the focus. */
const Area = definePrimitive({
  name: "area",
  state: (_context: PrimitiveContext<AreaProps>) => ({}),
  api: () => ({}),
  slots: (slot, Root) => ({
    Root,
    /** Takes the focus, the keys while it has it, and the mouse over it. */
    Body: slot("body", {
      focusable: true,
      acceptsTab: (part) => part.props.takesTab === true,
      keys: (key, part) => part.props.onKey(key),
      mouse: (key, part) => part.props.onMouse(key),
    }),
    /** Takes the mouse over it and no focus: the text of a dialog. */
    Text: slot("text", { mouse: (key, part) => part.props.onMouse(key) }),
  }),
})

function arg(name: string) {
  const at = process.argv.indexOf(name)
  return at >= 0 ? (process.argv[at + 1] ?? "") : ""
}

/**
 * A status in the content: a small filled pill in its color, with dark text. No pill has the
 * face of a button, so nothing that cannot be clicked looks like one.
 */
function pill(status: string): { text: string; style: StyleInput } {
  return { text: ` ${status} `, style: { bg: statusColor(status), fg: ink, bold: true } }
}

const file = arg("--file")
// Sunstack's state folder on this host, as the CLI finds it: $SUNSTACK_HOME, else ~/.sunstack.
const stateDir = process.env.SUNSTACK_HOME || join(process.env.HOME ?? "", ".sunstack")
// The order, pins and widths the user chose, kept between runs.
const orderPath = arg("--order") || join(stateDir, "dashboard.json")
// Opened by `sunstack tmux popup`: going to a pane closes it.
const popup = process.argv.includes("--popup")
// In a popup tmux gives every key to it, so the prefix and F close it, as they opened it: the
// prefix keys (prefix, prefix2) read from the tmux server at the start, as ctrl and a letter.
let prefixKeys: string[] = popup ? ["b"] : []
let prefixArmed = false
const typeahead = createTypeahead()
// Activity, the popup's first page: the file with its rows, which sunstack names. Without it, and
// after Tab, the page is the whole dashboard.
const rowsPath = arg("--rows")
let showing = rowsPath ? "activity" : "all"
/** The connector writes the rows at least every 10 seconds. An older file is not what is now. */
const ROWS_HOLD = 30_000
const ASK_EVERY = 5000
/** The order changes only when no key was pressed for this long. */
const CALM = 2000
let rows: Row[] = []
let kept: Kept | null = null
let rowsAt = 0
let rowsRead = false
let rowsBusy = false
let rowsAsked = 0
let rowsWhy = ""
let rowOn = arg("--row")
/** The hosts and projects in the order in which the page shows them. */
let rowPlaces: string[] = []
/** The names of the tmux windows, by host and pane, and the places they were read for. */
let windowNames = new Map<string, string>()
const windowsFor = new Map<string, string>()
/** Where `sunstack tmux popup` reads which pane to open in the popup, in place of the dashboard. */
const openPath = process.env.SUNSTACK_POPUP_OPEN ?? ""
let rowIndexOn = 0
let rowsTop = 0
/** The screen line the selected row was drawn on, to keep it there when rows come and go. */
let rowLine = -1
let rowEnd = 0
let rowMoved = false
let rowsRect: Rect = { x: 0, y: 0, columns: 0, rows: 0 }
let rowLines: string[] = []
let rowFind = ""
let rowTyping = false
let keyAt = 0
let drawnAt = 0
let waitsFor = ""
const asked = new Map<string, Question>()
const askErrors = new Map<string, string>()
/** The options that sessions of this host offer, by row, and the rows they were read for. */
let offers = new Map<string, readonly Choice[]>()
let offersFor = ""
let offersBusy = false
/** Those of the open menu: they stay while it is open, so that no item moves under the keys. */
let menuChoices: readonly Choice[] = []
const asking = new Set<string>()
let askedLast = 0
const none: Rect = { x: 0, y: 0, columns: 0, rows: 0 }

// The data: this host, the other hosts by ID, and the names the org gives them.
let local: Org | null = null
let others = new Map<string, Snapshot>()
let hostNames = new Map<string, string>()
// Another host's stopped sessions, by host ID. Its snapshot counts them and lists none, so the
// rows are asked for (`sunstack sessions --host`), at most once a minute a host.
const STOPPED_EVERY = 60_000
const stopped = new Map<string, Session[]>()
const stoppedAsked = new Map<string, { at: number; args: string; open: boolean }>()
/** A row of `sunstack sessions --json`, as far as the closed list reads it. */
interface StoppedRow {
  id: string
  tool: string
  folder?: string
  last_active?: string
  name?: string
  title?: string
  agent?: string
}
// The folder of the pane the dashboard was opened from, or "" when there is none.
let currentDir = arg("--dir")
// The pane it was opened from: its session is selected at the start and tagged "you are here".
const currentPane = arg("--pane") || (process.env.TMUX_PANE ?? "")
// Moving marks: a spinner on busy sessions, a slow pulse on waiting and blocked ones.
const motion = !process.argv.includes("--no-motion") && process.env.NO_MOTION !== "1"
// Nerd Font icons in the launcher badges, for a terminal whose font has them.
const icons = process.argv.includes("--icons")
const SPIN = ["⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"]
const FLASH = 2000
// "Active", the left side's list over the tree: the sessions that wait on the user (blocked or
// waiting, the longest first), then the busy ones by name. `activeNeeds` is how many wait.
let active: Node[] = []
let activeNeeds = 0
// Which of the left side's areas are open, and how far the list is scrolled.
const areaOpen: Record<string, boolean> = { pinned: true, active: true, all: true }
const areaOffset: Record<string, number> = { pinned: 0, active: 0 }
const AREAS = ["pinned", "active", "all"]
// The filter of the left side: its text, and whether it is being typed. With a text, the tree and
// "Active" hold only the sessions whose name, role or folder contains it.
let filter = ""
let filtering = false
let filterAt = -1
// The launchers of the sessions in the data, by name: each one's badge.
let badges = new Map<string, { text: string; color: Color }>()
// The area the keys are in, and the rows the areas were last drawn in.
let areaOn = "all"
let areaRects: Record<string, Rect> = {}
let areaTitles: Record<string, number> = {}
// When each row's status last changed, and what it was: a change is shown for a moment.
const statusOf = new Map<string, string>()
const flashAt = new Map<string, number>()
let motionTimer: ReturnType<typeof setInterval> | null = null
let running = false
const DEFAULTS: Settings = { hideDays: 30, showHidden: false, closedDays: 7, closedMax: 20, refresh: 10, tool: "", launcher: "" }
let order: Order = { folders: {}, roles: {}, pins: {}, main: {}, panel: true, hidden: [], settings: { ...DEFAULTS } }
// How many rows are hidden now, by hand and by age, and why each shown hidden session is.
let hiddenCount = { hand: 0, age: 0 }
let hiddenWhy = new Map<Session, string>()
const seen = new Map<string, Seen>()
let shellReads = 0
// The commands a pane runs at its prompt: a session that exited left its pane at one of them.
const SHELLS = ["zsh", "bash", "sh", "fish", "dash", "ksh", "tcsh", "nu"]
// Whether the user opened or closed the details. Until then they are open wherever the screen
// has a side panel, from 150 columns on.
let panelChosen = false
// The details' default until the user chooses: decided once for each width of the screen, from the
// pane last shown (80 columns before any), open only when that pane's box keeps its full width
// beside them. Moving the selection never changes it.
let panelDefault = { columns: 0, open: true }
// Under 150 columns there is no side panel: the details then take the main view's place while
// this is set. It is not kept, and the side panel's own choice is not touched by it.
let inline = false

// The tree: its rows, what each stands for, and each row's children in their order.
let items: TreeItem[] = []
let nodes = new Map<string, Node>()
let children = new Map<string, string[]>()
let expanded: string[] = []
let highlighted = ""
let opened = false
let treeOffset = 0
let reveal = false
let shown: readonly TreeRow[] = []

// What the last frame drew and where, for the mouse.
let treeRect: Rect = none
let detailRect: Rect = none
let cardRect: Rect = none
let detailRows = 0
let detailTotal = 0
let detailOffset = 0
// Which side has the focus, as the last frame drew it.
let treeFocus = true
let dividerAt = -1
let footerAt = -1
let hints: Hint[] = []
let screen: Rect = none
let menuRect: Rect = none
// The tree's width when the divider was dragged, 0 while it is fitted to its content, and the
// column the divider is being dragged to, or -1.
let treeSet = 0
let dividerTo = -1
// The layout by width (narrow, medium or wide), and the wide one's side panel: where it is, the
// divider before it, its width, and the edge that opens it again when it is closed.
let layout = "medium"
let leftRect: Rect = none
let sideRect: Rect = none
let sideWidth = 44
let divider2At = -1
let divider2To = -1
// The side column of the wide layout: the details (`sideRect`), then for a session with a role
// the board of the role and the open tasks of its team. Each box scrolls on its own.
let columnRect: Rect = none
let boardRect: Rect = none
let boardOffset = 0
let tasksRect: Rect = none
let tasksOffset = 0
// The lines the details hold, for a test: their box is as tall as these and its border.
let sideLines = 0
// The neighbors: copies of other sessions' panes in the columns the boxes leave, a tile each.
// A tile is read again at most every two seconds, and only while it is on the screen.
const TILE_POLL = 2000
const tiles = new Map<string, Tile>()
let tileRect: Rect = none
let tileSpots: { value: string; rect: Rect }[] = []
// Every slot of the grid, filled or not: for a test.
let tileBoxes: Rect[] = []
// The sessions in the tiles' slots, in order, and the selection they were made for. They are made
// again only when the selection changes from outside the tiles; a click on a tile swaps.
let tileOrder: string[] = []
// After a click on a tile: the zone under the pointer, which now holds the former selection.
let swapHover = ""
let tileFor = ""
// The conversations of sessions with no pane to show, by row, read again on the tiles' timer.
// Only the end of a transcript is read: they reach tens of megabytes.
const CHAT_TAIL = 256 * 1024
const chats = new Map<string, Chat>()
// The rows whose conversation the last frame drew: only these are looked at on the timer.
let chatsShown: string[] = []
// Conversations kept after they leave the screen, the last shown first to go last, so one that
// comes back (as the arrows walk the tree) is not read again unless its file changed.
const CHATS_KEPT = 16
// How many lines up from its end the conversation is scrolled, and for which row; and how many
// times a transcript was read, for a test.
let chatBack = 0
let chatFor = ""
// Its lines as last drawn: lines that come while it is scrolled back leave the view where it is.
let chatTotal = 0
let chatReads = 0
// What waits for the next read of the data, told whether it was read: the check before an
// attached view is closed.
let afterLoad: ((read: boolean) => void)[] = []
// The host whose title line is held at the top of the tree while its rows scroll, as an index of
// the shown rows, or -1.
let stickyHost = -1
// How wide the left side may get: 48 columns, and up to 60 out of columns the pane does not need.
let leftCap = 48
// The buttons in the title row of the main box, as they were last drawn.
let toolSpots: Spot[] = []
let toolAt = -1
let sideOffset = 0
let sideBar: Bar = { x: -1, y: 0, rows: 0, size: 0, at: 0, total: 0, view: 0 }
let boardBar: Bar = sideBar
let tasksBar: Bar = sideBar
// The lines of the main view that select a session when clicked, by their row on the screen.
let viewPicks = new Map<number, string>()

let loading = false
let failure = ""
// What the app last did, or why it could not: shown on a line of its own above the footer for a
// few seconds. One that goes with a drag stays while the drag does.
let notice = ""
let noticeAt = 0
let noticeTimer: ReturnType<typeof setTimeout> | null = null
const NOTICE = 4000
let current: Frame | null = null
let timer: ReturnType<typeof setInterval> | null = null
// The sunstack command while it runs, so a quit doesn't wait for it.
let child: ChildProcess | null = null
let stop: () => void = () => {}

// The menu of actions on a session: the row it is for, where it is, and the item the keys are on.
let menu: { value: string; x: number; y: number; index: number } | null = null
// The mouse: a press on a row that may become a drag, the drag itself, and the last click.
let pressed: { value: string; y: number; twice: boolean } | null = null
// The press was on a row of "Pinned": a drag from it reorders the pins.
let pressedPin = false
// A drag: of the divider, of a folder or role row (with where it would land: before or after the
// sibling `over`, and the order that gives), or of a scrollbar's thumb (`grab` rows into it).
let drag: { kind: string; value: string; over: string; after: boolean; keys: string[]; grab: number } | null =
  null
let lastClick = { value: "", time: 0 }
// What the pointer is over, and the button-like thing a left press went down on: a click on one
// acts when the button comes up over it again. Both are names such as `row:<value>` or `hint:2:menu`.
let hover = ""
let pressedOn = ""
const noBar: Bar = { x: -1, y: 0, rows: 0, size: 0, at: 0, total: 0, view: 0 }
let treeBar: Bar = noBar
// A press on the thumb of the divider's line, until the first move says which it is: up or
// down scrolls the tree, sideways moves the divider.
let lineGrab: { x: number; y: number } | null = null
let viewBar: Bar = noBar
let tabSpots: Spot[] = []
let tabsAt = -1
let askSpots: Spot[] = []
let askAt = -1
// The dialog button the keys are on: cancel, confirm or close.
let askOn = "cancel"

// The right side's tab, remembered for each kind of row.
const tabOf: Record<string, string> = { folder: "board" }
// The pane the Overview shows, read again while it is shown: its rows with their styles (some of
// its history first, then its screen), its cursor, its size and how much history it has.
let pane: {
  value: string
  id: string
  name: string
  rows: Span[][]
  state: string
  why: string
  cursorX: number
  cursorY: number
  width: number
  height: number
  history: number
} | null = null
// How many rows the peek is scrolled back from the pane's end, and columns from its left edge.
let paneBack = 0
let paneLeft = 0
// Where the peek was last drawn, and the end of the pane's rows worth showing.
let peekRect: Rect = none
// The size of the pane last read, and the least width of its box: room for its title.
let paneSize = { columns: 0, rows: 0 }
const PANE_LEAST = 56
// The main box on a screen with room for neighbors: 100 columns of pane and its border, until the
// user drags its divider (62 at least). The zones depend on the screen and on what the user opened
// or dragged, never on the selected pane.
const BOX = 102
const BOX_LEAST = 62
// The press before, on the divider of the main box: a second one at once is a double click.
let dividerPressed = 0
// A drag of that divider moved it: the width is saved when it ends.
let boxMoved = false

/** The main box's width on this host: the one the user dragged it to, else the default. */
function boxWidth() {
  const host = local ? local.host.id || local.host.name : ""
  return order.main[host] || BOX
}
let peekBottom = 0
let lastRead = 0
// Live mode: every key goes to this pane until ctrl+] or a click outside the peek.
let live: { value: string; id: string; name: string } | null = null
let strokes: Stroke[] = []
let pumping = false
let capturing = false
let captureAgain = false
let poller: ReturnType<typeof setInterval> | null = null
// Board files and task lists by what they were read from, and the count of refreshes.
const docs = new Map<string, Doc>()
let round = 0
// The tasks of a team are read once for a selection: again only when the selection changes or the
// user asks for a refresh, not at every refresh of the data.
let tasksRound = 0
let tasksFor = ""
// The session a Resume was asked for: once it runs again it is selected.
let resumeKey = ""
let resumeWanted = ""
let markdown: ReturnType<typeof createMarkdown> | null = null
let ask: Ask | null = null
let askRows = 0
// Where the New session dialog's choices were drawn: a click on one picks it.
let formSpots: { y: number; from: number; to: number; key: string }[] = []
// A session started from the dashboard: once the data shows a new session in its folder, it is selected.
let spawnWatch: { folder: string; before: Set<string>; until: number } | null = null
// The sessions that need the user, blocked first, then waiting, the longest wait first; how many
// there were at the last read (-1 before the first); when that count last rose; the one `n` chose
// last; and where the header's button is.
let needOrder: string[] = []
let needCount = -1
let needUpAt = 0
let needLast = ""
let needSpot = { from: 0, to: 0 }
let settingsSpot = { from: 0, to: 0 }
// The settings dialog's row the keys are on: an entry of SETTINGS, or its length for "restore".
let settingsAt = 0
// The hosts whose data the last count covered: a host read for the first time is no rise.
let needHosts = ""
// When the keys reached the dialog's buttons: Enter there takes no press right after.
let buttonsAt = 0
// The pulse of the header's button when more sessions need the user.
const NEED_PULSE = 2000
// A task label or a free session's name, as Sunstack takes it.
const NAME_RULE = /^[a-z0-9][a-z0-9-]{0,19}$/
// When the dialog last began to ask: the confirm button takes no click right after.
let askedAt = 0

/** Sets the message line. It goes away after `NOTICE` milliseconds. */
function say(line: string) {
  notice = line
  noticeAt = Date.now()
  if (noticeTimer !== null) {
    clearTimeout(noticeTimer)
    noticeTimer = null
  }
  if (line && running) {
    // A draw after its time takes it off the screen: nothing else may draw until then.
    noticeTimer = setTimeout(() => {
      noticeTimer = null
      current?.redraw()
    }, NOTICE + 50)
  }
}

function statusColor(status: string): Color {
  return status === "busy"
    ? busy
    : status === "waiting"
      ? waiting
      : status === "blocked"
        ? blocked
        : status === "idle"
          ? quiet
          : faint
}

/** The busy mark now: a spinner's frame, or the plain mark when nothing may move. */
function spinner() {
  return motion ? (SPIN[Math.floor(Date.now() / 110) % SPIN.length] ?? "●") : "●"
}

/** A session's mark as it is drawn now: busy spins, waiting and blocked pulse, the rest stand still. */
function liveMark(status: string) {
  return status === "busy" ? spinner() : statusMark(status)
}

/** Whether a waiting or blocked mark is in the dim half of its slow pulse now. */
function pulsed(status: string) {
  return motion && (status === "waiting" || status === "blocked") && Math.floor(Date.now() / 700) % 2 === 1
}

/** Whether a row's status changed in the last two seconds. */
function flashing(value: string) {
  return Date.now() - (flashAt.get(value) ?? 0) < FLASH
}

/** Starts or stops the one timer that moves the marks: it runs only while something can move. */
function syncMotion() {
  let wanted = false
  if (motion && running) {
    wanted = (showing === "all" && active.length > 0) || Date.now() - needUpAt < NEED_PULSE + 100
    for (const at of flashAt.values()) {
      wanted = wanted || Date.now() - at < FLASH
    }
  }
  if (wanted && motionTimer === null) {
    motionTimer = setInterval(() => {
      current?.redraw()
      syncMotion()
    }, 110)
  } else if (!wanted && motionTimer !== null) {
    clearInterval(motionTimer)
    motionTimer = null
  }
}

function statusMark(status: string) {
  return status === "busy"
    ? "●"
    : status === "waiting"
      ? "◆"
      : status === "blocked"
        ? "■"
        : status === "idle"
          ? "○"
          : status === CLOSED
            ? "×"
            : "·"
}

/** The launcher Sunstack started a session with, as the data names it, or "" when it is not known. */
function launcherOf(session: Session) {
  return session.launcher ?? ""
}

/** A launcher as `sunstack launch list` gives it: its tool, its command, the model it runs or takes. */
interface LaunchDef {
  name: string
  tool: string
  command: string
  model: string
}
let launchDefs: LaunchDef[] = []
// Each tool's default launcher on this host.
let launchDefaults: Record<string, string> = {}
let launchAsked = false

/** Reads the launchers of this host, read only: at the start and on a refresh the user asks for. */
function readLaunchers() {
  launchAsked = true
  setTimeout(() => {
    try {
      execFile("sunstack", ["launch", "list", "--json"], { maxBuffer: BUFFER }, (error, stdout) => {
        if (!error) {
          parseLaunchers(stdout)
        }
        rebuild()
        current?.redraw()
      })
    } catch {
      // No list: the dialogs offer the built-in launchers only.
    }
  }, 0)
}

function parseLaunchers(text: string) {
  try {
    const data = JSON.parse(text) as { schema: number; defaults?: Record<string, string> | null; launchers: { name: string; tool: string; command: string; model?: string; models?: string[] }[] }
    if (data.schema !== 1 || !Array.isArray(data.launchers)) return
    launchDefs = data.launchers.map((l) => ({
      name: l.name,
      tool: l.tool,
      command: l.command,
      model: l.model ? `${l.model} (its own)` : l.models?.length ? `one of ${l.models.join(", ")}` : "any model (--model)",
    }))
    launchDefaults = data.defaults ?? {}
  } catch {
    say("could not read launcher definitions")
  }
}

// The colors of the projects: a lime, a mint, a peach, a pale lime and a rose. Each is at least 29
// apart in Lab from every status color, every badge color and the other four, reads at 4.5:1 or
// more on #0d1117 (the dark terminal background this look assumes) and at 3:1 on the selected
// row's fill. No other hue is that far from them all, so two of six projects share a color.
const PROJECT_COLORS: Color[] = ["#d0f53d", "#3df5c4", "#f9bd94", "#d4fbb1", "#fbb1c0"]

/** The folder a row is in, or is. */
function folderOf(node: Node | undefined) {
  let folder = node
  while (folder && folder.kind !== "folder") {
    folder = nodes.get(folder.parent)
  }
  return folder
}

/** A row's project: its folder's name as the tree shows it, with the parent folder that tells two apart. */
function projectOf(node: Node | undefined) {
  const folder = folderOf(node)
  return folder ? (folder.note ? `${folder.label} (${folder.note})` : folder.label) : ""
}

/** A project's color, from its name: the same in every run. */
function projectColor(name: string): Color {
  let sum = 0
  for (const char of name) {
    sum = (sum * 31 + (char.codePointAt(0) ?? 0)) % 1000003
  }
  return PROJECT_COLORS[sum % PROJECT_COLORS.length] ?? accent
}

/**
 * Where a session is, for a pane's title: its host when that is another one, its project, its
 * role, then its name, as `host › project › role › name`. Cut to `room`: the name first, then the
 * role, the project last. `from` and `wide` say where the project is in the text, for its color.
 */
function placeTitle(node: Node, room: number) {
  const head = node.host.local ? "" : `${node.host.name} › `
  const role = nodes.get(node.parent)?.agent?.id ?? ""
  const parts = [projectOf(node), role, node.label].filter((part) => part !== "")
  const wide = () => widthOf(head) + parts.reduce((sum, part) => sum + widthOf(part), 0) + 3 * (parts.length - 1)
  for (let index = parts.length - 1; index >= 0 && wide() > room; index--) {
    parts[index] = truncate(parts[index] ?? "", Math.max(index === 0 ? 3 : 2, widthOf(parts[index] ?? "") - (wide() - room)))
  }
  return { text: head + parts.join(" › "), from: widthOf(head), wide: widthOf(parts[0] ?? ""), project: projectOf(node) }
}

// The colors of the launchers' badges: purples, pinks and blues only, so none is near a status
// color (green, yellow, red, gray). The fifth and the seventh were an orange and a tan, too close
// to the yellow of "waiting". Each is light enough to read on the selected row's fill.
const BADGE_COLORS: Color[] = ["#bc8cff", "#f778ba", "#39c5cf", "#79c0ff", "#f0abfc", "#8c96ff", "#d2a8ff", "#e275d8"]
// With `--icons`: a Nerd Font icon for the tool before the letter. Each must be one cell wide.
const ICONS: Record<string, string> = { claude: "\u{f06a9}", codex: "\u{f121}" }

/**
 * A badge for each launcher: its first letter (`X` for codex, since `C` is claude) and a color.
 * The color comes from the launcher's name alone, so it is the same in every run and whatever
 * other launchers there are. Two launchers can get the same color.
 */
function badgesFor(names: readonly string[]) {
  const made = new Map<string, { text: string; color: Color }>()
  for (const name of [...names].sort(compare)) {
    let sum = 0
    for (let index = 0; index < name.length; index++) {
      sum = (sum * 31 + name.charCodeAt(index)) % 9973
    }
    made.set(name, { text: name === "codex" ? "X" : name.slice(0, 1).toUpperCase(), color: BADGE_COLORS[sum % BADGE_COLORS.length] ?? accent })
  }
  return made
}

/** A session's badge as it is drawn: its letter, and with `--icons` its tool's icon first. */
function badgeOf(session: Session) {
  // A launcher that is not known: the tool's own letter and color, `?` only for a tool not known either.
  const name = launcherOf(session)
  const tool = session.tool === "claude" || session.tool === "codex" ? session.tool : ""
  const found = name ? badges.get(name) : tool ? badgesFor([tool]).get(tool) : undefined
  const icon = icons ? (ICONS[session.tool] ?? "") : ""
  return { text: `${icon && widthOf(icon) === 1 ? icon : ""}${found?.text ?? "?"}`, color: found?.color ?? quiet }
}

/** The widest badge on the screen: the room every session row keeps for its own. */
function badgeRoom() {
  let wide = 1
  for (const node of nodes.values()) {
    if (node.session) {
      wide = Math.max(wide, widthOf(badgeOf(node.session).text))
    }
  }
  return wide
}

function compare(left: string, right: string) {
  return left < right ? -1 : left > right ? 1 : 0
}

function withoutHost(value: string) {
  const at = value.indexOf("@")
  return at < 0 ? value : value.slice(0, at)
}

/**
 * A session's name on its row: the task after the agent's ID in its label, else its name,
 * else its tool.
 */
function taskName(session: Session, agent: string) {
  const label = withoutHost(session.label ?? "")
  if (agent && label.startsWith(`${agent}_`) && label.length > agent.length + 1) {
    return label.slice(agent.length + 1)
  }
  return withoutHost(session.name ?? "") || (agent ? "" : label) || session.tool
}

function shortPath(path: string) {
  const home = process.env.HOME ?? ""
  return home && path.startsWith(home) ? `~${path.slice(home.length)}` : path
}

function baseName(path: string) {
  const trimmed = path.endsWith("/") && path.length > 1 ? path.slice(0, -1) : path
  return trimmed.slice(trimmed.lastIndexOf("/") + 1) || trimmed
}

/** Whether `path` is `folder` or inside it, by whole path segments. */
function within(folder: string, path: string) {
  if (!folder || !path) {
    return false
  }
  const root = folder.endsWith("/") ? folder : `${folder}/`
  return path === folder || path.startsWith(root)
}

/** The deepest of `folders` that holds `path`, or "". */
function innermost(folders: readonly string[], path: string) {
  let found = ""
  for (const folder of folders) {
    if (within(folder, path) && folder.length > found.length) {
      found = folder
    }
  }
  return found
}

function pad(value: number) {
  return value < 10 ? `0${value}` : `${value}`
}

/** An ISO time as local `HH:MM:SS`, or the text itself when it isn't a time. */
function clock(iso: string) {
  const at = new Date(iso)
  if (Number.isNaN(at.getTime())) {
    return iso
  }
  return `${pad(at.getHours())}:${pad(at.getMinutes())}:${pad(at.getSeconds())}`
}

/** How old a host's data is by the clock, said the same way for every host: `data 20s ago`. */
function dataAge(at: string) {
  return `data ${ago(at, new Date(Date.now()).toISOString())}`
}

/** How long before `now` an ISO time was, both as ISO times. */
function ago(iso: string, now: string) {
  const then = Date.parse(iso)
  const from = Date.parse(now)
  if (Number.isNaN(then) || Number.isNaN(from)) {
    return iso
  }
  const seconds = Math.max(0, Math.floor((from - then) / 1000))
  if (seconds < 60) {
    return seconds < 5 ? "just now" : `${seconds}s ago`
  }
  const minutes = Math.floor(seconds / 60)
  if (minutes < 60) {
    return `${minutes}m ago`
  }
  if (minutes < 60 * 48) {
    return `${Math.floor(minutes / 60)}h ago`
  }
  return `${Math.floor(minutes / 1440)}d ago`
}

function count(sessions: readonly Session[], status: string) {
  let found = 0
  for (const session of sessions) {
    if (session.status === status) {
      found++
    }
  }
  return found
}

function counts(sessions: readonly Session[]) {
  const parts: string[] = []
  for (const status of STATUSES) {
    const found = count(sessions, status)
    if (found > 0) {
      parts.push(`${found} ${status}`)
    }
  }
  return parts.length > 0 ? `${sessions.length} (${parts.join(", ")})` : "none"
}

/** Where `key` is in the user's order, or past its end when it isn't there. */
function rank(listed: readonly string[], key: string) {
  const at = listed.indexOf(key)
  return at < 0 ? listed.length : at
}

/** The current folder keeps its place: it is never dragged, and nothing goes above it. */
function pinned(node: Node) {
  return node.kind === "folder" && node.current
}

/** The end of a session's ID (random in both CLIs' IDs), else its pane. */
function shortId(session: Session) {
  const id = (session.session_id ?? "").replace(/-/g, "")
  return id ? id.slice(-6) : (session.pane ?? "")
}

/** What a pin or a remembered session is matched by: its folder, its role and its name. */
function pinKey(folder: string, role: string, name: string) {
  return `${folder}|${role}|${name}`
}

/** A session row's name without the short ID that tells same-named rows apart. */
function plainName(node: Node, map: Map<string, Node> = nodes) {
  return node.session ? taskName(node.session, map.get(node.parent)?.agent?.id ?? "") : node.label
}

/** A session row's pin key, or "" for any other row. */
function keyOf(node: Node | undefined) {
  return node?.session ? pinKey(node.path, nodes.get(node.parent)?.agent?.id ?? "", plainName(node)) : ""
}

// The session IDs of this host's rows, open and closed: a pin whose session is one of them is
// that row's, whatever the row is called now.
let localIds = new Set<string>()

/**
 * The pin of a session row on this host, if it is pinned: the pin with its session ID, else one
 * with its folder, role and name whose session is in no row.
 */
function pinOf(node: Node | undefined) {
  if (!node?.session || !node.host.local) {
    return undefined
  }
  const pins = order.pins[node.host.id] ?? []
  const id = node.session.session_id ?? ""
  const key = keyOf(node)
  return pins.find((pin) => !!id && pin.id === id) ?? pins.find((pin) => pinKey(pin.folder, pin.role, pin.name) === key && !(pin.id && localIds.has(pin.id)))
}

/**
 * Puts a host's closed sessions into its folders, dim: those its data lists as ended lately, and
 * this host's pinned ones that are not running. Each is where it would be now (its folder, and
 * its role if it has one), with the name it had while this run saw it. A pane this run saw it in
 * is kept while tmux has that pane at a shell: Resume reopens the session there.
 */
function addClosed(host: Host, data: Snapshot, folders: Map<string, Folder>, folderAt: (path: string) => Folder) {
  const ids = new Set<string>()
  const keys = new Set<string>()
  for (const folder of folders.values()) {
    for (const agent of folder.roles) {
      for (const session of agent.sessions ?? []) {
        ids.add(session.session_id ?? "")
        keys.add(pinKey(folder.path, agent.id, taskName(session, agent.id)))
      }
    }
    for (const session of folder.free) {
      ids.add(session.session_id ?? "")
      keys.add(pinKey(folder.path, "", taskName(session, "")))
    }
  }
  const add = (folder: string, role: string, session: Session) => {
    const at = folderAt(folder)
    const closed: Session = { ...session, status: CLOSED }
    if (!role) {
      at.free.push(closed)
      return
    }
    const index = at.roles.findIndex((agent) => agent.id === role)
    const agent = at.roles[index]
    if (agent) {
      at.roles[index] = { ...agent, sessions: [...(agent.sessions ?? []), closed] }
    } else {
      at.roles.push({ id: role, sessions: [closed] })
    }
  }
  // What this run saw of a session while it ran, and what the pins kept, by its ID: where it
  // was, its name, its pane, its launcher.
  const memory = new Map<string, Seen>()
  if (host.local) {
    for (const pin of order.pins[host.id] ?? []) {
      if (pin.id && !ids.has(pin.id) && !seen.has(`pin:${pin.id}`)) {
        seen.set(`pin:${pin.id}`, pinSeen(pin))
      }
    }
    for (const one of seen.values()) {
      if (one.session.session_id) {
        memory.set(one.session.session_id, one)
      }
    }
  }
  const paneOf = (one: Seen | undefined) => {
    if (!one) {
      return ""
    }
    checkShell(one)
    return one.shell === "gone" ? "" : (one.session.pane ?? "")
  }
  for (const ended of data.closed ?? (host.local ? [] : (stopped.get(host.id) ?? []))) {
    const id = ended.session_id ?? ""
    if (!id) {
      continue
    }
    if (ids.has(id)) {
      // Under its agent as not seen (its claim stands): the data says it ended, so it is closed,
      // with Resume, in its pane while that is at a shell.
      for (const folder of folders.values()) {
        for (const agent of folder.roles) {
          for (const one of agent.sessions ?? []) {
            if (one.session_id === id && one.status === "not seen") {
              one.status = CLOSED
              one.ended_at = ended.ended_at
              one.pane = paneOf(memory.get(id))
              one.launcher = one.launcher || memory.get(id)?.session.launcher
            }
          }
        }
      }
      continue
    }
    // Each closed session is a row of its own, by its ID, whatever it is called. Where this run
    // saw it, or else what the data recorded: its name, the pane it ran in, its launcher.
    let one = memory.get(id)
    if (!one && host.local && ended.pane) {
      one = seen.get(`closed:${id}`)
      if (!one) {
        one = { folder: ended.cwd || "(no folder)", role: ended.agent ?? "", name: taskName(ended, ended.agent ?? ""), session: ended, shell: "" }
        seen.set(`closed:${id}`, one)
      }
    }
    const folder = one?.folder ?? (ended.cwd || "(no folder)")
    const role = one?.role ?? ended.agent ?? ""
    const name = one?.name ?? taskName(ended, role)
    ids.add(id)
    keys.add(pinKey(folderAt(folder).path, role, name))
    // Another host's pane is not one this host's tmux can check: its row has none.
    const pane = host.local ? paneOf(one) : ""
    add(folder, role, { ...ended, name: role ? "" : name, label: role ? `${role}_${name}` : ended.label, pane, where: pane ? one?.session.where : "", launcher: ended.launcher || one?.session.launcher })
  }
  if (!host.local) {
    return
  }
  // A pin that is not running and not in the list: from what the order file kept. Its pane is
  // checked like the others.
  for (const pin of order.pins[host.id] ?? []) {
    const key = pinKey(pin.folder, pin.role, pin.name)
    if (pin.id ? !ids.has(pin.id) : !keys.has(key)) {
      let one = seen.get(`pin:${pin.id || key}`)
      if (!one) {
        one = pinSeen(pin)
        seen.set(`pin:${pin.id || key}`, one)
      }
      if (pin.id) {
        ids.add(pin.id)
      }
      checkShell(one)
      add(pin.folder, pin.role, one.shell === "gone" ? { ...one.session, pane: "" } : one.session)
      keys.add(key)
    }
  }
}

/** What a pin kept of its session, as this run's memory of it. */
function pinSeen(pin: Pin): Seen {
  const session: Session = { tool: pin.tool, launcher: pin.launcher || undefined, status: CLOSED, session_id: pin.id, pane: pin.pane, label: pin.role ? `${pin.role}_${pin.name}` : "", name: pin.role ? "" : pin.name }
  return { folder: pin.folder, role: pin.role, name: pin.name, session, shell: "" }
}

/**
 * Asks tmux whether a closed session's pane is still there at a shell, once. Until it answers the
 * pane counts as there, so the row does not jump; then the rows are made again.
 */
function checkShell(one: Seen) {
  if (one.shell !== "") {
    return
  }
  const id = one.session.pane ?? ""
  if (!id) {
    one.shell = "gone"
    return
  }
  one.shell = "checking"
  askShell(one)
}

/** Asks tmux, after this turn (it is often called while the data is being applied), what a closed session's pane runs. */
function askShell(one: Seen) {
  shellReads++
  const id = one.session.pane ?? ""
  setTimeout(() => {
    try {
      execFile("tmux", ["display-message", "-p", "-t", id, "#{pane_current_command} #{pane_current_path}"], (error, stdout) => {
        shellReads--
        // A shell in the session's folder: a pane ID from an older tmux server could be any pane.
        const said = firstLine(stdout)
        const command = said.split(" ")[0] ?? ""
        const path = said.slice(command.length + 1)
        const was = one.shell
        one.shell = !error && SHELLS.indexOf(command) >= 0 && (path === one.folder || path.startsWith(`${one.folder}/`)) ? "open" : "gone"
        if (one.shell !== was) {
          rebuild()
          current?.redraw()
        }
      })
    } catch {
      shellReads--
      // tmux could not be started: the pane counts as gone.
      one.shell = "gone"
      rebuild()
      current?.redraw()
    }
  }, 0)
}

/** Remembers this host's running sessions, notices the ones that left, and keeps the pins' IDs current. */
function remember(map: Map<string, Node>) {
  freshPins()
  const running = new Set<string>()
  const runningIds = new Set<string>()
  let changed = false
  localIds = new Set<string>()
  for (const node of map.values()) {
    if (node.session?.session_id && node.host.local) {
      localIds.add(node.session.session_id)
    }
  }
  for (const node of map.values()) {
    const session = node.session
    if (!session || !node.host.local || session.status === CLOSED) {
      continue
    }
    const role = map.get(node.parent)?.agent?.id ?? ""
    const name = plainName(node, map)
    const key = pinKey(node.path, role, name)
    const id = session.session_id ?? ""
    running.add(key)
    runningIds.add(id)
    seen.set(node.value, { folder: node.path, role, name, session, shell: "" })
    for (const pin of order.pins[node.host.id] ?? []) {
      // A pin is its session's: it follows another with the same name only when its own is in
      // no row, open or closed.
      const mine = pin.id ? pin.id === id : false
      const follows = !mine && pinKey(pin.folder, pin.role, pin.name) === key && !(pin.id && localIds.has(pin.id))
      if ((mine || follows) && (pin.id !== id || pin.pane !== (session.pane ?? "") || pin.tool !== session.tool)) {
        pin.id = session.session_id ?? ""
        pin.pane = session.pane ?? ""
        pin.tool = session.tool
        pin.launcher = session.launcher ?? ""
        changed = true
      }
    }
  }
  for (const [value, one] of seen) {
    const id = one.session.session_id ?? ""
    if (id ? runningIds.has(id) : running.has(pinKey(one.folder, one.role, one.name))) {
      if (value.startsWith("pin:") || value.startsWith("closed:")) {
        seen.delete(value)
      }
      continue
    }
    // A closed session the data recorded keeps its answer: asked again, tmux would say the same.
    if (one.shell === "gone" && !value.startsWith("closed:") && !isPinnedSeen(one)) {
      seen.delete(value)
    }
  }
  if (changed) {
    saveOrder(true)
  }
}

/** Whether a remembered session is pinned on this host: by its ID, or its folder, role and name. */
function isPinnedSeen(one: Seen) {
  const host = local ? local.host.id || local.host.name : ""
  const id = one.session.session_id ?? ""
  const key = pinKey(one.folder, one.role, one.name)
  return (order.pins[host] ?? []).some((pin) => (!!id && pin.id === id) || pinKey(pin.folder, pin.role, pin.name) === key)
}

// What "Pinned" says while nothing is pinned.
const PIN_HINT = "nothing pinned: click ⚑ on a session, or press p"

/** Pins or unpins a session row of this host. */
function togglePin(node: Node | undefined, anyHost = false) {
  if (!node?.session || (!node.host.local && !anyHost)) {
    say(node?.session ? "only a session on this host can be pinned" : "only a session can be pinned")
    return
  }
  freshPins()
  const list = order.pins[node.host.id] ?? []
  const was = node.host.local ? pinOf(node) : list.find((pin) => !!pin.id && pin.id === node.session?.session_id)
  if (was) {
    order.pins[node.host.id] = list.filter((pin) => pin !== was)
    if (order.pins[node.host.id]?.length === 0) {
      delete order.pins[node.host.id]
    }
    say(`unpinned ${node.label}`)
  } else {
    const session = node.session
    list.push({ folder: node.path, role: nodes.get(node.parent)?.agent?.id ?? "", name: plainName(node), id: session.session_id ?? "", pane: session.pane ?? "", tool: session.tool, launcher: session.launcher ?? "" })
    order.pins[node.host.id] = list
    say(`pinned ${node.label}`)
  }
  saveOrder(true)
  pinRow(node, was ? 0 : list.length)
  rebuild()
}

/** The rows of "Pinned": each pin's session row, in the pins' order. Typed as "Active"'s rows are. */
function pinRows() {
  const rows: (Node | null)[] = []
  const host = local ? local.host.id || local.host.name : ""
  for (const pin of order.pins[host] ?? []) {
    for (const node of nodes.values()) {
      if (node.session && node.host.local && pinOf(node) === pin && rows.indexOf(node) < 0 && (!filter || matches(node))) {
        rows.push(node)
        break
      }
    }
  }
  return rows
}

/** Adds one host's rows: its folders, each folder's roles, then its free sessions. */
/** The newest time the data gives for a session: its last activity, what it did, or when it ended. "" for none. */
function newestOf(session: Session) {
  let best = ""
  for (const at of [session.activity?.last_active, session.doing_at, session.ended_at]) {
    if (at && (Date.parse(at) || 0) > (Date.parse(best) || 0)) {
      best = at
    }
  }
  return best
}

/** The key a hidden row with no session ID is known by: the closed list's (folder, role, name). */
function hiddenKey(folder: string, role: string, session: Session) {
  return session.session_id ? "" : pinKey(folder, role, taskName(session, role))
}

/**
 * Whether a session's row is hidden here: "hand" (Hide), "age" (no activity for the days the
 * settings say), or "". A pinned row, the dashboard's own session and a busy or waiting one never
 * are. A row hidden by hand comes back by itself once the session is active again.
 */
function hiddenOf(host: Host, folder: string, role: string, session: Session) {
  const status = session.status
  if (status === "busy" || status === "waiting") {
    unhide(session, folder, role)
    return ""
  }
  if (host.local && currentPane && session.pane === currentPane && status !== CLOSED) {
    return ""
  }
  const name = taskName(session, role)
  for (const pin of host.local ? (order.pins[host.id] ?? []) : []) {
    if ((pin.id && pin.id === session.session_id) || (!pin.id && pinKey(pin.folder, pin.role, pin.name) === pinKey(folder, role, name))) {
      return ""
    }
  }
  const newest = newestOf(session)
  const entry = hiddenEntry(session, folder, role)
  if (entry) {
    // Once a day at most, so the file is not written on every read of the data.
    if (entry.seen !== today()) {
      entry.seen = today()
      hiddenChanged = true
    }
    if (newest && (Date.parse(newest) || 0) > (Date.parse(entry.active) || 0)) {
      // A new prompt since it was hidden: it may need the user again.
      unhide(session, folder, role)
    } else {
      return "hand"
    }
  }
  const days = order.settings.hideDays
  // With no time in the data its age is not known: it is never hidden by age.
  if (status !== "stale" && days > 0 && newest && (Date.parse(host.at) || Date.now()) - (Date.parse(newest) || 0) > days * DAY) {
    return "age"
  }
  return ""
}

const DAY = 24 * 60 * 60 * 1000

/** The day, as the hidden list keeps when a row was last in the data. */
function today() {
  return new Date(Date.now()).toISOString().slice(0, 10)
}

function hiddenEntry(session: Session, folder: string, role: string) {
  const id = session.session_id ?? ""
  const key = hiddenKey(folder, role, session)
  return order.hidden.find((one) => (id ? one.id === id : one.key === key)) ?? null
}

/** Takes a row off the hidden list, and saves it after this turn. */
function unhide(session: Session, folder: string, role: string) {
  const entry = hiddenEntry(session, folder, role)
  if (entry) {
    order.hidden = order.hidden.filter((one) => one !== entry)
    hiddenChanged = true
  }
}
let hiddenChanged = false

/**
 * Hides a session's row in this dashboard, or shows it again. A pinned row is unpinned first:
 * "Pinned" is for what the user keeps at hand.
 */
function toggleHidden(node: Node | undefined) {
  const session = node?.session
  if (!node || !session) {
    say("only a session's row can be hidden")
    return
  }
  const role = nodes.get(node.parent)?.agent?.id ?? ""
  if (hiddenEntry(session, node.path, role) || node.hidden) {
    unhide(session, node.path, role)
    if (node.hidden === "age") {
      say(`${node.label} is hidden by age: set "Hide rows inactive for" in the settings (,) to change that`)
      return
    }
    say(`${node.label} is shown again`)
  } else {
    let unpinned = ""
    if (pinOf(node)) {
      togglePin(node)
      unpinned = " and unpinned"
    }
    order.hidden.push({ id: session.session_id ?? "", key: hiddenKey(node.path, role, session), active: newestOf(session), seen: today() })
    say(`hid ${node.label}${unpinned} in this dashboard: the session itself is untouched (show hidden rows in the settings, ,)`)
  }
  saveOrder()
  rebuild()
}

/** Drops from the hidden list the rows not in the data for 7 days. */
function pruneHidden() {
  const since = new Date(Date.now() - 7 * DAY).toISOString().slice(0, 10)
  const kept = order.hidden.filter((one) => one.seen >= since)
  if (kept.length !== order.hidden.length) {
    order.hidden = kept
    hiddenChanged = true
  }
}

function buildHost(host: Host, data: Snapshot, made: TreeItem[], map: Map<string, Node>) {
  const hostValue = `host:${host.id}`
  const folders = new Map<string, Folder>()
  const folderAt = (path: string) => {
    let folder = folders.get(path)
    if (!folder) {
      folder = { path, name: baseName(path), note: "", team: null, roles: [], free: [], current: false }
      folders.set(path, folder)
    }
    return folder
  }
  for (const team of data.teams ?? []) {
    const folder = folderAt(team.root || team.name)
    if (!folder.team) {
      folder.team = team
      folder.name = team.name
    }
    for (const agent of team.agents ?? []) {
      folder.roles.push(agent)
    }
    for (const session of team.free ?? []) {
      folder.free.push(session)
    }
  }
  // The current folder is the team root around it, or the path itself.
  if (host.local && currentDir) {
    folderAt(innermost([...folders.keys()], currentDir) || currentDir).current = true
  }
  // A session with no team goes to the team root or current folder around it, else to its own.
  const anchors = [...folders.keys()]
  for (const group of data.free ?? []) {
    for (const session of group.sessions ?? []) {
      const cwd = session.cwd || (group.kind === "folder" ? group.group : "") || "(no folder)"
      folderAt(innermost(anchors, cwd) || cwd).free.push(session)
    }
  }
  addClosed(host, data, folders, (cwd) => folderAt(innermost(anchors, cwd) || cwd))
  // Rows hidden by hand or by age leave every list: the tree, "Active", "Pinned", the counts.
  // While "show hidden rows" is on they stay, marked.
  for (const folder of folders.values()) {
    const keep = (role: string, session: Session) => {
      const why = hiddenOf(host, folder.path, role, session)
      if (why) {
        hiddenCount[why === "hand" ? "hand" : "age"]++
        hiddenWhy.set(session, why)
      }
      return !why || order.settings.showHidden
    }
    folder.free = folder.free.filter((session) => keep("", session))
    folder.roles = folder.roles.map((agent): Agent => ({ id: agent.id, tool: agent.tool, duty: agent.duty, pending: agent.pending, sessions: (agent.sessions ?? []).filter((session) => keep(agent.id, session)) }))
  }
  const listed = order.folders[host.id] ?? []
  // The order of a host's folders: the current one first, then the order the user dragged them
  // into. Folders the user has not placed follow, those that need a look (blocked or waiting)
  // first, then those with a busy session, the others with sessions, then those with none.
  const sessionsIn = (folder: Folder) => {
    const found: Session[] = [...folder.free]
    for (const agent of folder.roles) {
      for (const session of agent.sessions ?? []) {
        found.push(session)
      }
    }
    return found
  }
  const tier = (folder: Folder) => {
    const found = sessionsIn(folder)
    return folder.current
      ? 0
      : count(found, "blocked") + count(found, "waiting") > 0
        ? 1
        : count(found, "busy") > 0
          ? 2
          : found.length > 0
            ? 3
            : 4
  }
  // Two folders of one host with the same name are told apart by their parent folder.
  const named = new Map<string, number>()
  for (const folder of folders.values()) {
    named.set(folder.name.toLowerCase(), (named.get(folder.name.toLowerCase()) ?? 0) + 1)
  }
  for (const folder of folders.values()) {
    if ((named.get(folder.name.toLowerCase()) ?? 0) > 1) {
      folder.note = baseName(dirname(folder.path))
    }
  }
  const emptyRows: TreeItem[] = []
  const emptyValues: string[] = []
  const noneValue = `${hostValue}|none`
  const sorted = [...folders.values()].sort(
    (left, right) =>
      (left.current ? 0 : 1) - (right.current ? 0 : 1) ||
      rank(listed, left.path) - rank(listed, right.path) ||
      tier(left) - tier(right) ||
      rank(listed, left.path) - rank(listed, right.path) ||
      compare(left.name.toLowerCase(), right.name.toLowerCase()) ||
      compare(left.path, right.path),
  )
  const all: Session[] = []
  const folderRows: TreeItem[] = []
  const folderValues: string[] = []
  for (const folder of sorted) {
    const folderValue = `${hostValue}|folder:${folder.path}`
    const inFolder: Session[] = []
    const under: TreeItem[] = []
    const levels: string[] = []
    // Session rows under a role or under Free Sessions, sorted by name.
    const sessionRows = (parent: string, sessions: readonly Session[], agent: string) => {
      const named = sessions.map((session, index) => ({ session, index, name: taskName(session, agent) }))
      named.sort((left, right) => compare(left.name.toLowerCase(), right.name.toLowerCase()))
      const rows: TreeItem[] = []
      const values: string[] = []
      for (const { session, index, name: plain } of named) {
        // Rows with the same name here end in their session's short ID, so each can be told apart.
        const name = named.filter((other) => other.name === plain).length > 1 ? `${plain} ·${shortId(session)}` : plain
        const value = `${parent}|session:${session.session_id || index}`
        rows.push({ value, label: name })
        values.push(value)
        inFolder.push(session)
        map.set(value, {
          kind: "session",
          value,
          parent,
          label: name,
          host,
          path: folder.path,
          sortKey: "",
          team: folder.team,
          agent: null,
          session,
          sessions: [session],
          current: folder.current,
          hidden: hiddenWhy.get(session) ?? "",
        })
      }
      children.set(parent, values)
      return rows
    }
    const wanted = order.roles[`${host.id}|${folder.path}`] ?? []
    const roles = [...folder.roles].sort(
      (left, right) => rank(wanted, left.id) - rank(wanted, right.id) || compare(left.id, right.id),
    )
    for (const agent of roles) {
      const value = `${folderValue}|role:${agent.id}`
      const sessions = agent.sessions ?? []
      const rows = sessionRows(value, sessions, agent.id)
      under.push(rows.length > 0 ? { value, label: agent.id, children: rows } : { value, label: agent.id })
      levels.push(value)
      map.set(value, {
        kind: "role",
        value,
        parent: folderValue,
        label: agent.id,
        host,
        path: folder.path,
        sortKey: agent.id,
        team: folder.team,
        agent,
        session: null,
        sessions: [...sessions],
        current: folder.current,
      })
    }
    if (folder.free.length > 0 && folder.roles.length === 0) {
      // A folder with no roles: its sessions right under it, with no "Free Sessions" level.
      for (const row of sessionRows(folderValue, folder.free, "")) {
        under.push(row)
        levels.push(row.value)
      }
    } else if (folder.free.length > 0) {
      const value = `${folderValue}|free`
      const rows = sessionRows(value, folder.free, "")
      under.push({ value, label: "Free Sessions", children: rows })
      levels.push(value)
      map.set(value, {
        kind: "free",
        value,
        parent: folderValue,
        label: "Free Sessions",
        host,
        path: folder.path,
        sortKey: "",
        team: folder.team,
        agent: null,
        session: null,
        sessions: [...folder.free],
        current: folder.current,
      })
    }
    children.set(folderValue, levels)
    // A folder with no session goes into one closed group at the end of its host.
    const lone = tier(folder) === 4
    const item: TreeItem =
      under.length > 0
        ? { value: folderValue, label: folder.name, children: under }
        : { value: folderValue, label: folder.name }
    if (lone) {
      emptyRows.push(item)
      emptyValues.push(folderValue)
    } else {
      folderRows.push(item)
      folderValues.push(folderValue)
    }
    map.set(folderValue, {
      kind: "folder",
      value: folderValue,
      note: folder.note,
      parent: lone ? noneValue : hostValue,
      label: folder.name,
      host,
      path: folder.path,
      sortKey: folder.path,
      team: folder.team,
      agent: null,
      session: null,
      sessions: inFolder,
      current: folder.current,
    })
    for (const session of inFolder) {
      all.push(session)
    }
  }
  if (emptyRows.length > 0) {
    folderRows.push({ value: noneValue, label: `No sessions (${emptyRows.length})`, children: emptyRows })
    folderValues.push(noneValue)
    children.set(noneValue, emptyValues)
    map.set(noneValue, {
      kind: "group",
      value: noneValue,
      parent: hostValue,
      label: `No sessions (${emptyRows.length})`,
      host,
      path: "",
      sortKey: "",
      team: null,
      agent: null,
      session: null,
      sessions: [],
      current: false,
    })
  }
  children.set(hostValue, folderValues)
  made.push(
    folderRows.length > 0
      ? { value: hostValue, label: host.name, children: folderRows }
      : { value: hostValue, label: host.name },
  )
  map.set(hostValue, {
    kind: "host",
    value: hostValue,
    parent: "",
    label: host.name,
    host,
    path: "",
    sortKey: "",
    team: null,
    agent: null,
    session: null,
    sessions: all,
    current: false,
  })
}

/**
 * Selects a session and makes the tree show it: its host and its whole folder open, the row
 * comes into view and is lit for a moment.
 */
function locate(node: Node) {
  const open = new Set(expanded)
  let at = nodes.get(node.parent)
  while (at) {
    open.add(at.value)
    if (at.kind === "folder") {
      // The whole folder, not only the path to the row.
      for (const level of children.get(at.value) ?? []) {
        open.add(level)
      }
    }
    at = nodes.get(at.parent)
  }
  expanded = [...open]
  if (filter && !matches(node)) {
    filter = ""
    filtering = false
  }
  highlighted = node.value
  areaOn = "all"
  areaOpen.all = true
  detailOffset = 0
  reveal = true
  flashAt.set(node.value, Date.now())
  syncMotion()
}

/** What starts open: every host, then the current folder, or the folders that need a look. */
function startOpen() {
  const open: string[] = []
  let here = false
  for (const node of nodes.values()) {
    if (pinned(node)) {
      here = true
    }
  }
  for (const node of nodes.values()) {
    if (node.kind === "host" || pinned(node)) {
      open.push(node.value)
    } else if (node.kind !== "session") {
      const active = count(node.sessions, "busy") + count(node.sessions, "waiting") > 0
      if (here ? node.current && node.sessions.length > 0 : active) {
        open.push(node.value)
      }
    }
  }
  return open
}

/** Builds the tree's rows from the data: this host first, then the others by name. */
function rebuild() {
  if (!local) {
    return
  }
  const made: TreeItem[] = []
  const map = new Map<string, Node>()
  children = new Map<string, string[]>()
  hiddenCount = { hand: 0, age: 0 }
  hiddenWhy = new Map<Session, string>()
  const localId = local.host.id || local.host.name
  buildHost({ id: localId, name: local.host.name, at: local.at, local: true }, local, made, map)
  const hosts: Host[] = []
  for (const [id, data] of others) {
    if (id !== localId) {
      hosts.push({ id, name: hostNames.get(id) ?? data.host.name, at: data.at, local: false })
    }
  }
  hosts.sort((left, right) => compare(left.name.toLowerCase(), right.name.toLowerCase()))
  for (const host of hosts) {
    const data = others.get(host.id)
    if (data) {
      buildHost(host, data, made, map)
    }
  }
  items = made
  nodes = map
  if (!launchAsked) {
    readLaunchers()
  }
  remember(map)
  if (resumeKey) {
    for (const node of map.values()) {
      if (node.session?.session_id === resumeKey && node.session?.status !== CLOSED) {
        resumeKey = ""
        locate(node)
        break
      }
    }
  }
  if (spawnWatch) {
    // A session started from the New session dialog: the first new one in its folder.
    if (Date.now() > spawnWatch.until) {
      spawnWatch = null
    }
    for (const node of spawnWatch ? map.values() : []) {
      if (spawnWatch && node.session && folderOf(node)?.value === spawnWatch.folder && !spawnWatch.before.has(node.value)) {
        spawnWatch = null
        locate(node)
        break
      }
    }
  }
  // The list over the tree.
  const since = (node: Node) => Date.parse(node.session?.activity?.last_active ?? "") || 0
  const needs: Node[] = []
  const working: Node[] = []
  const launchers: string[] = []
  for (const node of map.values()) {
    if (node.session && launcherOf(node.session) && launchers.indexOf(launcherOf(node.session)) < 0) {
      launchers.push(launcherOf(node.session))
    }
    const status = node.hidden ? "" : (node.session?.status ?? "")
    if (status === "blocked" || status === "waiting") {
      needs.push(node)
    } else if (status === "busy") {
      working.push(node)
    }
    if (node.session) {
      const was = statusOf.get(node.value)
      if (was !== undefined && was !== status) {
        flashAt.set(node.value, Date.now())
        // The shown session has just closed: its pane is read again at once.
        if (status === CLOSED && pane?.value === node.value) {
          capture()
        }
      }
      statusOf.set(node.value, status)
    }
  }
  // Those that wait on the user: the longest wait first, and a session with no known time last.
  const waited = (node: Node) => since(node) || Number.MAX_SAFE_INTEGER
  needs.sort((left, right) => waited(left) - waited(right) || compare(left.label, right.label))
  // The busy ones are by name, so its rows stay where they are from one refresh to the next.
  working.sort(
    (left, right) => compare(left.label.toLowerCase(), right.label.toLowerCase()) || compare(left.value, right.value),
  )
  active = [...needs, ...working]
  activeNeeds = needs.length
  // The header's reminder: blocked first, then waiting, each the longest wait first. Its pulse
  // only when the count rises after the first read.
  needOrder = [...needs]
    .sort((left, right) => Number(left.session?.status !== "blocked") - Number(right.session?.status !== "blocked"))
    .map((node) => node.value)
  if (local) {
    const read = [local.host.id || local.host.name, ...others.keys()].sort().join(" ")
    if (needCount >= 0 && needs.length > needCount && read === needHosts) {
      needUpAt = Date.now()
    }
    needCount = needs.length
    needHosts = read
  }
  badges = badgesFor(launchers)
  if (!opened) {
    opened = true
    expanded = startOpen()
    // Open where the user is: the session of the pane the dashboard was started from.
    for (const node of map.values()) {
      if (currentPane && node.host.local && node.session?.pane === currentPane) {
        locate(node)
      }
    }
  }
  syncMotion()
  if (!map.has(highlighted)) {
    let first = made[0]?.value ?? ""
    for (const node of map.values()) {
      if (pinned(node)) {
        first = node.value
      }
    }
    highlighted = first
    reveal = true
  }
  if (menu && !map.has(menu.value)) {
    menu = null
  }
  pruneHidden()
  if (hiddenChanged) {
    hiddenChanged = false
    saveOrder()
  }
}

/** Takes the JSON text of `sunstack org --json`. Bad data keeps what was on the screen. */
function apply(raw: string) {
  try {
    const next = JSON.parse(raw) as Org
    // The native build checks the types at the parse. Node does not, so check the top here.
    if (typeof next?.host?.name !== "string" || typeof next.at !== "string") {
      throw new Error("not the output of sunstack org --json")
    }
    local = next
    attachKnown()
    // A closed session is asked about again with each load of the data: its pane may run
    // something else now, be gone, or (for a pin read from the order file) be back.
    for (const one of seen.values()) {
      if (one.shell === "open") {
        one.shell = ""
      } else if (one.shell === "gone" && one.session.pane) {
        // It stays gone until tmux says otherwise.
        askShell(one)
      }
    }
    if (next.others) {
      others = new Map<string, Snapshot>()
      for (const other of next.others) {
        others.set(other.host.id || other.host.name, other)
      }
    }
    loadStopped()
    rebuild()
    failure = ""
  } catch (error) {
    failure = `bad data: ${error instanceof Error ? error.message : String(error)}`
  }
}

/** Every session in one host's data. */
function sessionsOf(org: Org | null) {
  const list: Session[] = []
  for (const team of org?.teams ?? []) {
    for (const agent of team.agents ?? []) {
      list.push(...(agent.sessions ?? []))
    }
    list.push(...(team.free ?? []))
  }
  for (const group of org?.free ?? []) {
    list.push(...(group.sessions ?? []))
  }
  return list
}

/**
 * Gives each background session of this host the first pane where the data says `claude attach`
 * shows it: its picture and live typing use that pane.
 */
function attachKnown() {
  for (const session of sessionsOf(local)) {
    const views = session.reach === "background" && !session.pane ? (session.attached ?? []) : []
    const first = views[0]
    if (first) {
      session.pane = first.pane
      session.where = first.where
      session.viewed = true
      session.views = views.map((view) => view.pane)
    }
  }
}

/** The panes the data says show a background session of this host, by its session ID. */
function viewsOf(id: string) {
  for (const session of sessionsOf(local)) {
    if (session.session_id === id) {
      return (session.attached ?? []).map((view) => view.pane)
    }
  }
  return []
}

/** Whether a background session of this host can be opened in a pane with `claude attach`. */
function canAttach(node: Node | undefined) {
  const session = node?.session
  return !!node && !!session && node.host.local && !session.pane && session.reach === "background" && session.tool === "claude" && session.status !== CLOSED && !!session.job
}

function firstLine(value: string) {
  const end = value.indexOf("\n")
  return (end < 0 ? value : value.slice(0, end)).trim()
}

/**
 * Reads the other hosts of the org. The CLI prints them as text only, so this reads the files
 * its connector keeps: one snapshot per host, and the roster for the names the org gives them.
 */
function loadOthers() {
  const folder = join(stateDir, "remote")
  readFile(join(folder, "roster.json"), "utf8", (error, raw) => {
    if (!error) {
      try {
        const names = new Map<string, string>()
        for (const host of (JSON.parse(raw) as Roster).roster?.hosts ?? []) {
          names.set(host.id, host.name)
        }
        hostNames = names
      } catch {
        // The names are a nicety: a host keeps the name its own snapshot gives.
      }
    }
    readdir(folder, (failed, names) => {
      if (failed) {
        return
      }
      for (const name of names ?? []) {
        if (!name.endsWith(".json") || name === "roster.json" || name === "pins.json") {
          continue
        }
        readFile(join(folder, name), "utf8", (unread, text) => {
          if (unread) {
            return
          }
          // The other host may run another version, so each file is checked on its own.
          try {
            const snapshot = (JSON.parse(text) as Cache).snapshot
            if (snapshot && typeof snapshot.host?.name === "string" && typeof snapshot.at === "string") {
              others.set(snapshot.host.id || name.slice(0, -5), snapshot)
              loadStopped()
              rebuild()
              current?.redraw()
            }
          } catch {
            // A file in another shape is not a host's snapshot.
          }
        })
      }
    })
  })
}

/**
 * Asks each other host for its sessions that do not run, for its closed rows. Read only: the
 * CLI answers from its cache or asks that host through the hub, and a host that does not
 * answer keeps the rows it had.
 */
function loadStopped() {
  if (file) {
    return
  }
  for (const [id, snapshot] of others) {
    const name = hostNames.get(id) ?? snapshot.host.name
    const args = ["sessions", "--host", name, "--state", "not_running", "--days", String(order.settings.closedDays), "--limit", String(order.settings.closedMax), "--detail", "--json"]
    const key = args.join(" ")
    const last = stoppedAsked.get(id)
    // One ask of a host at a time, so an older answer never comes in after a newer one.
    if (last && (last.open || (last.args === key && Date.now() - last.at < STOPPED_EVERY))) {
      continue
    }
    const asked = { at: Date.now(), args: key, open: true }
    stoppedAsked.set(id, asked)
    // scriptc wants the options written here, as an object literal.
    execFile("sunstack", args, { maxBuffer: BUFFER }, (error, stdout) => {
      asked.open = false
      if (error) {
        return
      }
      try {
        const rows = (JSON.parse(stdout) as { sessions?: StoppedRow[] | null }).sessions ?? []
        stopped.set(
          id,
          rows
            .filter((row) => typeof row.id === "string" && typeof row.tool === "string")
            .map((row) => ({
              tool: row.tool,
              status: CLOSED,
              session_id: row.id,
              cwd: row.folder,
              ended_at: row.last_active,
              agent: row.agent,
              name: row.name || row.title,
            })),
        )
        rebuild()
        current?.redraw()
      } catch {
        // An answer in another shape: the host keeps the rows it had.
      }
    })
  }
}

/** Reads the data without holding the screen: from the saved file, or from sunstack. */
function load() {
  if (loading) {
    return
  }
  loading = true
  // A board or a task list on the screen is read again with the data.
  round++
  const done = (error: string, raw: string) => {
    loading = false
    if (error) {
      failure = error
    } else {
      apply(raw)
      nowAt = nowAt && -1 // the look took seconds: what changed meanwhile is newer
    }
    const waiting = afterLoad
    afterLoad = []
    for (const one of waiting) {
      one(!error && !failure)
    }
    current?.redraw()
  }
  if (file) {
    readFile(file, "utf8", (error, data) => {
      done(error ? firstLine(error.message) : "", error ? "" : data)
    })
  } else {
    // scriptc wants the options written here, as an object literal.
    child = execFile(
      "sunstack",
      orgArgs(),
      { maxBuffer: 64 * 1024 * 1024 },
      (error, stdout, stderr) => {
        child = null
        const why = error ? firstLine(stderr) || firstLine(error.message) : ""
        done(why ? `sunstack: ${why}` : "", error ? "" : stdout)
      },
    )
    loadOthers()
  }
  current?.redraw()
}

/** The timer's load: Activity has its rows from elsewhere. */
function reload() {
  if (showing === "all") {
    load()
  }
}

/** The file the connector writes when it hears of a change, and the time of the one last read. */
const nowPath = join(stateDir, "cache", "now.json")
let nowAt = 0

interface Now {
  sessions?: { session_id: string; status: string; pane: string; where: string }[] | null
}

/**
 * Follows the connector: it hears of every change in tmux at once and writes the sessions as they
 * are. The rows take that at once. A session that is not in the data yet needs a whole load.
 */
function followNow() {
  if (file) {
    return
  }
  let at = 0
  try {
    at = statSync(nowPath).mtimeMs
  } catch {
    return // no connector: the timer loads the data
  }
  if (at === nowAt) {
    return
  }
  const first = nowAt === 0
  nowAt = at
  if (first) {
    return
  }
  readFile(nowPath, "utf8", (error, raw) => {
    if (error || !local) {
      return
    }
    try {
      takeNow((JSON.parse(raw) as Now).sessions ?? [])
    } catch {
      // Half written, or another version's: the next change or the timer brings it.
    }
  })
  loadOthers()
}

function takeNow(rows: NonNullable<Now["sessions"]>) {
  const now = new Map(rows.filter((row) => row.session_id).map((row) => [row.session_id, row]))
  const keep = (list: Session[] | null | undefined) =>
    (list ?? []).filter((session) => {
      const key = session.session_id ?? ""
      if (!key || session.kind === "background" || session.status === "not seen") {
        now.delete(key)
        return true
      }
      const row = now.get(key)
      now.delete(key)
      if (!row) {
        return false
      }
      session.status = row.status
      session.pane = row.pane
      session.where = row.where
      return true
    })
  for (const team of local?.teams ?? []) {
    team.free = keep(team.free)
    for (const agent of team.agents ?? []) {
      agent.sessions = keep(agent.sessions)
    }
  }
  for (const group of local?.free ?? []) {
    group.sessions = keep(group.sessions)
  }
  rebuild()
  current?.redraw()
  if (now.size > 0) {
    load()
  }
}

/**
 * The pins as the file has them now: the web app writes them too, and what this run read when it
 * began is written back whole. While a save of its own is under way, this run has the newest.
 */
function freshPins() {
  if (saving) {
    return
  }
  try {
    order.pins = (JSON.parse(readFileSync(orderPath, "utf8")) as SavedOrder).pins ?? {}
  } catch {
    // No file, or none that can be read: what this run has stays.
  }
}

/** The connector tells of a pin some seconds later: until then the rows of Activity have it from here. */
function pinRow(node: Node, place: number) {
  for (const row of [...rows, ...(kept?.rows ?? [])]) {
    if (row.host === node.host.name && row.session && row.session === node.session?.session_id) {
      row.pinned = place
    }
  }
}

function loadOrder() {
  try {
    const saved = JSON.parse(readFileSync(orderPath, "utf8")) as SavedOrder
    const set = saved.settings ?? {}
    order = {
      folders: saved.folders ?? {},
      roles: saved.roles ?? {},
      pins: saved.pins ?? {},
      main: saved.main ?? {},
      panel: saved.panel ?? true,
      hidden: saved.hidden ?? [],
      settings: {
        hideDays: set.hideDays ?? DEFAULTS.hideDays,
        showHidden: set.showHidden ?? DEFAULTS.showHidden,
        closedDays: set.closedDays ?? DEFAULTS.closedDays,
        closedMax: set.closedMax ?? DEFAULTS.closedMax,
        refresh: set.refresh ?? DEFAULTS.refresh,
        tool: set.tool ?? DEFAULTS.tool,
        launcher: set.launcher ?? DEFAULTS.launcher,
      },
    }
    panelChosen = saved.panel !== undefined
  } catch {
    // No file yet: folders sort by name and roles by ID.
  }
}

// One save at a time: two writes of the file at once could leave the end of the longer one
// behind the shorter. A save asked for meanwhile runs after it, with what is current then.
let saving = false
let saveAgain = false

/** `pinsToo`: this run changed the pins, after freshPins. */
function saveOrder(pinsToo = false) {
  if (saving) {
    saveAgain = true
    return
  }
  if (!pinsToo) {
    freshPins()
  }
  saving = true
  // Only what differs from the defaults: an old file and a new one read the same. Each object is
  // made in one literal, so its keys come in one order (JSON.stringify leaves out the undefined).
  const now = order.settings
  const set: SavedSettings = {
    hideDays: now.hideDays !== DEFAULTS.hideDays ? now.hideDays : undefined,
    showHidden: now.showHidden !== DEFAULTS.showHidden ? now.showHidden : undefined,
    closedDays: now.closedDays !== DEFAULTS.closedDays ? now.closedDays : undefined,
    closedMax: now.closedMax !== DEFAULTS.closedMax ? now.closedMax : undefined,
    refresh: now.refresh !== DEFAULTS.refresh ? now.refresh : undefined,
    tool: now.tool !== DEFAULTS.tool ? now.tool : undefined,
    launcher: now.launcher !== DEFAULTS.launcher ? now.launcher : undefined,
  }
  const anySet = Object.values(set).some((value) => value !== undefined)
  const saved: SavedOrder = {
    folders: order.folders,
    roles: order.roles,
    pins: Object.keys(order.pins).length > 0 ? order.pins : undefined,
    main: Object.keys(order.main).length > 0 ? order.main : undefined,
    panel: panelChosen ? order.panel : undefined,
    hidden: order.hidden.length > 0 ? order.hidden : undefined,
    settings: anySet ? set : undefined,
  }
  // The state folder may not be there yet on a new host.
  const done = (error: Error | null) => {
    if (error) {
      say(`order not saved: ${firstLine(error.message)}`)
      current?.redraw()
    }
    saving = false
    if (saveAgain) {
      saveAgain = false
      saveOrder(true) // the newest pins are this run's
    }
  }
  const data = `${JSON.stringify(saved, null, 2)}\n`
  mkdir(dirname(orderPath), { recursive: true }, (error) => {
    if (error) return done(error)
    const tmp = `${orderPath}.${process.pid}.${Date.now()}.tmp`
    writeFile(tmp, data, { flag: "wx", mode: 0o600 }, (writeError) => {
      if (writeError) {
        if (writeError.code === "EEXIST") return done(writeError)
        return unlink(tmp, () => done(writeError))
      }
      rename(tmp, orderPath, (renameError) => {
        if (renameError) return unlink(tmp, () => done(renameError))
        done(null)
      })
    })
  })
}

/** Ends what would keep the process alive: the refresh timer and a running load. */
function stopWork() {
  if (timer !== null) {
    clearInterval(timer)
    timer = null
  }
  if (poller !== null) {
    clearInterval(poller)
    poller = null
  }
  if (motionTimer !== null) {
    clearInterval(motionTimer)
    motionTimer = null
  }
  if (noticeTimer !== null) {
    clearTimeout(noticeTimer)
    noticeTimer = null
  }
  child?.kill()
  child = null
}

function quit() {
  stopWork()
  stop()
}

/** Whether a session of another host has a pane there, which `sunstack attach` opens here. */
function opensThere(node: Node | undefined) {
  return !!node && !node.host.local && !!node.session?.pane
}

/**
 * Goes to a session's tmux pane. The dashboard stays open over it. In a popup the pane opens in the
 * popup itself, of every host, and nothing moves in the user's own tmux.
 * For another host `sunstack attach` opens that host's tmux in a new window here, and that window
 * says why when it cannot.
 */
function go(node: Node) {
  const pane = node.session?.pane ?? ""
  const none = node.host.local ? noPaneWhy(node, "there is no pane to go to") : `${node.label} is on ${node.host.name} and has no tmux pane there: there is nothing to open`
  goPane(node.label, node.host.name, node.host.local, node.session?.session_id ?? "", pane, none)
}

/** Goes to a pane, in a popup inside it. `none` is why there is none. */
function goPane(label: string, name: string, here: boolean, session: string, pane: string, none: string) {
  const host = here ? "" : name
  if (!pane) {
    say(none)
  } else if (popup && openPath) {
    try {
      writeFileSync(openPath, JSON.stringify({ host: name, pane, row: `${name} ${session} ${pane}` }), { mode: 0o600 })
      quit()
    } catch (error) {
      say(`It cannot be opened: ${error instanceof Error ? error.message : "no file for it"}`)
    }
  } else if (!process.env.TMUX) {
    say("not inside tmux: nothing to switch")
  } else if (host) {
    execFile("sunstack", ["attach", `${host}:${session || pane}`], (error, _stdout, stderr) => {
      if (!error && popup) {
        quit()
        return
      }
      say(error ? firstLine(stderr) || firstLine(error.message) : `opened ${label} on ${host} in a new window`)
      current?.redraw()
    })
  } else {
    execFile("tmux", ["switch-client", "-t", pane], (error, _stdout, stderr) => {
      if (!error && popup) {
        quit()
        return
      }
      say(error ? `tmux: ${firstLine(stderr) || firstLine(error.message)}` : `went to ${label}`)
      current?.redraw()
    })
  }
}

/** Reads the rows the connector keeps. False when there are none that are of now. */
function readRows() {
  let at = 0
  try {
    at = statSync(rowsPath).mtimeMs
    if (at !== rowsAt) {
      const next = JSON.parse(readFileSync(rowsPath, "utf8")) as Kept
      if (!Array.isArray(next.rows) || !Array.isArray(next.away)) {
        return false
      }
      rowsAt = at
      if (Date.now() - Date.parse(next.at) < ROWS_HOLD) {
        takeRows(next)
      }
    }
  } catch {
    return false // none, or not whole: the next look has it
  }
  return kept !== null && kept.connector && Date.now() - Date.parse(kept.at) < ROWS_HOLD
}

/** With no connector: a look of sunstack's own, which takes seconds. */
function lookRows() {
  if (rowsBusy) {
    return
  }
  rowsBusy = true
  rowsAsked = Date.now()
  execFile("sunstack", ["tmux", "activity"], { maxBuffer: 16 * 1024 * 1024 }, (error, stdout, stderr) => {
    rowsBusy = false
    rowsWhy = error ? `sunstack: ${firstLine(stderr) || firstLine(error.message)}` : ""
    if (!error) {
      try {
        takeRows(JSON.parse(stdout) as Kept)
      } catch {
        rowsWhy = "sunstack tmux activity gave no rows"
      }
    }
    current?.redraw()
  })
}

function takeRows(next: Kept) {
  kept = next
  rowsRead = true
  placeRows()
  readAsks(false)
  readOffers()
  readWindows()
  current?.redraw()
}

/** Puts the rows on the page, unless the user is moving through it right now. */
function placeRows() {
  if (!kept || (rows.length > 0 && Date.now() - keyAt < CALM)) {
    return
  }
  rows = settle(rows, kept.rows)
}

/** The questions are read from the screens now, and kept nowhere. Each host answers for itself. */
function readAsks(again: boolean) {
  const waits = (kept?.rows ?? []).filter((row) => row.state === "pending")
  const names = waits.map((row) => rowKey(row)).sort().join("\n")
  if (!again && names === waitsFor) {
    return
  }
  waitsFor = names
  askedLast = Date.now()
  for (const host of new Set(waits.map((row) => row.host))) {
    if (asking.has(host)) {
      continue
    }
    asking.add(host)
    execFile("sunstack", ["tmux", "activity", "--asks", host], { maxBuffer: 16 * 1024 * 1024 }, (error, stdout, stderr) => {
      asking.delete(host)
      let list: Question[] = []
      let why = error ? firstLine(stderr) || firstLine(error.message) : ""
      if (!error) {
        try {
          list = JSON.parse(stdout) as Question[]
        } catch {
          why = "the answer was not whole"
        }
      }
      askErrors.set(host, why.replace(/^sunstack: (error: )?/, ""))
      for (const key of [...asked.keys()]) {
        if (key.startsWith(`${host} `)) {
          asked.delete(key)
        }
      }
      for (const one of list) {
        asked.set(askKey(host, one.session ?? "", one.pane ?? ""), one)
      }
      current?.redraw()
    })
  }
}

/** The names of the tmux windows, read again when a session of the host has another place. */
function readWindows() {
  for (const host of new Set(rows.map((row) => row.host))) {
    const now = rows.filter((row) => row.host === host && row.pane).map((row) => `${row.pane} ${row.where ?? ""}`).sort().join("\n")
    if (now === "" || windowsFor.get(host) === now) {
      continue
    }
    windowsFor.set(host, now)
    execFile("sunstack", ["tmux", "activity", "--windows", host], { maxBuffer: 16 * 1024 * 1024 }, (error, stdout) => {
      if (error) {
        return // the page has their numbers
      }
      try {
        const names = JSON.parse(stdout) as Record<string, string>
        windowNames = new Map([...[...windowNames].filter(([key]) => !key.startsWith(`${host} `)), ...Object.entries(names).map(([pane, name]): [string, string] => [`${host} ${pane}`, name])])
      } catch {
        // not whole: the numbers stay
      }
      current?.redraw()
    })
  }
}

/** What the idle sessions of this host offer in their last reply: read again when one of them did something. */
function readOffers() {
  const idle = (kept?.rows ?? []).filter((row) => row.you && row.state === "idle" && row.pane && row.session)
  const now = idle.map((row) => `${rowKey(row)} ${row.last_active ?? ""}`).sort().join("\n")
  if (now === offersFor || offersBusy) {
    return
  }
  offersFor = now
  offers = new Map([...offers].filter(([key]) => idle.some((row) => rowKey(row) === key)))
  if (idle.length === 0) {
    return
  }
  offersBusy = true
  execFile("sunstack", ["tmux", "activity", "--options"], { maxBuffer: 16 * 1024 * 1024 }, (error, stdout) => {
    offersBusy = false
    const next = new Map<string, readonly Choice[]>()
    try {
      for (const one of error ? [] : (JSON.parse(stdout) as Offer[])) {
        const row = idle.find((row) => row.session === one.session && row.pane === one.pane)
        if (row) {
          next.set(rowKey(row), one.options)
        }
      }
    } catch {
      // not whole: none are shown
    }
    offers = next
    current?.redraw()
  })
}

/** The options of a row on Activity whose menu opens. */
function menuOffers(node: Node) {
  const row = showing === "activity" ? rowNow() : undefined
  return row && row.session === node.session?.session_id && row.pane === node.session?.pane && row.state === "idle" ? (offers.get(rowKey(row)) ?? []) : []
}

/** Writes an option into the session's input box and goes there. It is not sent: that is Enter, in the pane. */
function writeOffer(node: Node, id: string) {
  const session = node.session
  if (!session?.pane || !session.session_id) {
    return
  }
  say(`Writing it into ${node.label}`)
  execFile("sunstack", ["tmux", "option", session.pane, "--session", session.session_id, "--pick", id], (error, _stdout, stderr) => {
    if (error) {
      say(`Not written. ${(firstLine(stderr) || firstLine(error.message)).replace(/^sunstack: (error: )?([a-z_]+: )?/, "")}`)
      offersFor = ""
      current?.redraw()
      return
    }
    go(node)
  })
}

/** Every tick of the page: the connector's news, the questions again, and the ages. */
function tickRows() {
  const now = Date.now()
  if (!readRows() && now - rowsAsked >= order.settings.refresh * 1000) {
    lookRows()
    current?.redraw()
  }
  if (rows.length === 0 || (keyAt > 0 && now - keyAt >= CALM)) {
    keyAt = 0
    placeRows()
    current?.redraw()
  }
  readOffers()
  if (now - askedLast >= ASK_EVERY) {
    readAsks(true)
  }
  if (now - drawnAt >= 20_000) {
    current?.redraw()
  }
}

/** Whether the user hid this row in the dashboard. One that waits or works is shown all the same. */
function rowHidden(row: Row) {
  if (order.settings.showHidden || row.pinned || row.state === "pending" || row.state === "active" || !row.session) {
    return false
  }
  const entry = order.hidden.find((one) => one.id === row.session)
  return !!entry && !((Date.parse(row.last_active ?? "") || 0) > (Date.parse(entry.active) || 0))
}

/** The rows on the page: those not hidden, and with words to find those that have all of them. */
function pageRows() {
  const words = rowFind.toLowerCase().split(/\s+/)
  return arrange(rows, rowPlaces).filter((row) => {
    const told = `${row.name} ${row.title ?? ""} ${row.sub} ${windowNames.get(`${row.host} ${row.pane ?? ""}`) ?? ""}`.toLowerCase()
    return !rowHidden(row) && words.every((word) => told.includes(word))
  })
}

/** The selected row. When its session is gone, the one that is in its place now. */
function rowNow() {
  const list = pageRows()
  let index = list.findIndex((row) => rowKey(row) === rowOn)
  if (index < 0) {
    index = Math.max(0, Math.min(rowIndexOn, list.length - 1))
  }
  rowIndexOn = index
  rowOn = list[index] ? rowKey(list[index]) : ""
  return list[index]
}

function pickRow(key: string) {
  rowOn = key
  rowMoved = true
  rowIndexOn = Math.max(0, pageRows().findIndex((row) => rowKey(row) === key))
}

function stepRow(step: number) {
  const list = pageRows()
  rowNow()
  const next = list[Math.max(0, Math.min(list.length - 1, rowIndexOn + step))]
  if (next) {
    pickRow(rowKey(next))
  }
}

function goRow(row: Row | undefined) {
  if (row) {
    const none = row.place === "no tmux pane" ? `${row.name} runs in no tmux pane: there is nothing to go to` : `The tmux pane of ${row.name} is not known: there is nothing to go to`
    goPane(row.name, row.host, row.you === true, row.session ?? "", row.pane ?? "", none)
  }
}

/** Calls `then` with a row as the dashboard knows it, once its data is read. */
function withNode(row: Row | undefined, then: (node: Node) => void) {
  if (!row) {
    return
  }
  const find = () => {
    for (const node of nodes.values()) {
      const session = node.session
      if (session && node.host.name === row.host && (row.session ? session.session_id === row.session : session.pane === row.pane)) {
        return node
      }
    }
    return undefined
  }
  const node = find()
  if (node) {
    then(node)
    return
  }
  say(`Reading more about ${row.name}`)
  afterLoad.push((read) => {
    const later = showing === "activity" ? find() : undefined
    if (later) {
      say("")
      then(later)
    } else if (showing === "activity") {
      say(read ? `The dashboard does not list ${row.name}` : failure)
    }
  })
  load()
}

/** Tab: the whole dashboard, with the same session selected. */
function openAll() {
  const row = rowNow()
  showing = "all"
  rowTyping = false
  say("backspace goes back to Activity")
  const select = () => {
    for (const node of nodes.values()) {
      if (row && node.session && node.host.name === row.host && row.session && node.session.session_id === row.session) {
        locate(node)
        return
      }
    }
  }
  select()
  // Activity does not read the dashboard's data again and again.
  afterLoad.push(select)
  load()
}

function rowMenu(row: Row | undefined, x: number, y: number) {
  withNode(row, (node) => openMenu(node, x, y))
}

function actRow(action: string) {
  const row = rowNow()
  if (action === "go") {
    goRow(row)
  } else if (action === "all") {
    openAll()
  } else if (action === "menu") {
    rowMenu(row, rowsRect.x + 6, rowsRect.y + rowEnd + 1) // under its question
  } else if (action === "find") {
    rowTyping = true
  } else if (action === "next") {
    const waits = pageRows().filter((one) => one.state === "pending")
    const next = waits[(waits.findIndex((one) => rowKey(one) === rowOn) + 1) % Math.max(1, waits.length)]
    if (next) {
      pickRow(rowKey(next))
    } else {
      say("Nothing waits for you")
    }
  }
}

/** The keys of Activity. It takes them all but those that work everywhere. */
function rowKeys(key: Key) {
  keyAt = Date.now()
  const plainChar = key.name === "char" && !key.ctrl && !key.alt
  if (rowTyping && (key.name === "paste" || plainChar)) {
    rowFind += firstLine(printable(key.text))
    rowOn = ""
    rowIndexOn = 0
    rowMoved = true
  } else if (rowTyping && key.name === "backspace") {
    rowFind = rowFind.slice(0, -1)
  } else if (rowTyping && key.name === "enter") {
    rowTyping = false
  } else if (key.name === "escape") {
    if (rowTyping || rowFind) {
      rowTyping = false
      rowFind = ""
    } else if (popup) {
      quit()
    }
    say("")
  } else if (key.name === "up" || key.name === "down") {
    stepRow(key.name === "up" ? -1 : 1)
  } else if (key.name === "home" || key.name === "end") {
    stepRow(key.name === "home" ? -100_000 : 100_000)
  } else if (key.name === "pageup" || key.name === "pagedown") {
    stepRow(Math.max(1, Math.floor(rowsRect.rows / 3)) * (key.name === "pageup" ? -1 : 1))
  } else if (key.name === "enter" && key.alone) {
    actRow("go")
  } else if (key.name === "tab") {
    openAll()
  } else if (matchesShortcut(key, "ctrl+r")) {
    rows = []
    rowPlaces = []
    windowsFor.clear()
    lookAgain()
    load()
  } else if (!plainChar) {
    return false
  } else if (key.text === "." || key.text === "n" || key.text === "/") {
    actRow(key.text === "." ? "menu" : key.text === "n" ? "next" : "find")
  } else if (key.text === "p") {
    withNode(rowNow(), (node) => togglePin(node, true))
  } else if (key.text === "-") {
    withNode(rowNow(), toggleHidden)
  } else if (key.text === "N") {
    withNode(rowNow(), (node) => {
      let at: Node | undefined = node
      while (at && !canSpawn(at)) {
        at = nodes.get(at.parent)
      }
      startHere(at)
    })
  } else if (key.text === "?" || key.text === ",") {
    return false
  } else {
    // A letter goes to the next row that starts with it.
    const list = pageRows()
    const found = typeahead.find(list.map((row) => rowKey(row)), (value) => list.find((row) => rowKey(row) === value)?.name ?? "", rowOn, key)
    if (found !== null) {
      pickRow(found)
    }
  }
  return true
}

/** ctrl+r: the rows, in the order they have now, and the questions. */
function lookAgain() {
  keyAt = 0
  rowsAt = 0
  if (!readRows()) {
    lookRows()
  }
  readAsks(true)
}

/** The mouse on Activity: the wheel scrolls, a click selects, a second one goes there, the right button opens the menu. */
function rowMouse(key: Key, frame: Frame) {
  const at = key.mouse
  if (!at) {
    return false
  }
  if (at.action === "move") {
    const zone = zoneAt(at.x, at.y)
    const same = zone === hover
    hover = zone
    return !same
  }
  if (at.action === "scroll-up" || at.action === "scroll-down") {
    rowsTop = Math.max(0, rowsTop + (at.action === "scroll-up" ? -3 : 3))
    rowLine = -1
    return true
  }
  const zone = zoneAt(at.x, at.y)
  if (at.action === "release") {
    if (pressedOn && zone === pressedOn) {
      clicked(zone, frame)
    }
    pressedOn = ""
    return true
  }
  if (at.action !== "press") {
    return false
  }
  keyAt = Date.now()
  if (zone.startsWith("hint:")) {
    pressedOn = zone
  } else if (zone.startsWith("act:")) {
    const value = zone.slice(4)
    rowOn = value
    const row = rowNow()
    if (at.button === "right") {
      rowMenu(row, at.x, at.y + 1)
    } else if (at.button === "left") {
      const twice = lastClick.value === value && Date.now() - lastClick.time < DOUBLE
      lastClick = { value: twice ? "" : value, time: Date.now() }
      if (twice) {
        goRow(row)
      }
    }
  }
  return true
}

function drawActivity(frame: Frame, wide: { x: number; y: number; columns: number; rows: number }) {
  drawnAt = Date.now()
  footerAt = wide.rows - 1
  const row = rowNow()
  const list = pageRows()
  const waits = rows.filter((one) => one.state === "pending").length
  const line = { x: wide.x, y: 0, columns: wide.columns, rows: 1 }
  const head = !rowsRead ? "Reading the sessions" : waits > 0 ? `${waits} waiting for you` : "Nothing waits for you"
  const after = text(frame, line.x + 1, 0, head, { fg: waits > 0 ? WAIT : INK, bold: true }, line)
  const hosts = cut(tally(rows.filter((one) => one.state !== "pending")), wide.columns - (after - line.x) - 4)
  text(frame, line.x + line.columns - widthOf(hosts) - 1, 0, hosts, { fg: REST }, line)
  if (rowTyping || rowFind) {
    text(frame, wide.x + 1, 1, cut(`/ ${rowFind}`, wide.columns - 3) + (rowTyping ? "▏" : ""), { fg: INK }, { ...line, y: 1 })
  }
  const rect = { x: wide.x, y: 2, columns: wide.columns, rows: Math.max(1, wide.rows - 4) }
  rowsRect = rect
  const lines = rowsRead
    ? lay({ rows: list, away: rowFind ? [] : (kept?.away ?? []), asked, errors: askErrors, offers, windows: windowNames, hidden: rowFind ? 0 : rows.filter(rowHidden).length, find: rowFind, icons, now: Date.now() }, rect.columns, rect.rows)
    : []
  // The selected row stays on its line of the screen when others come and go over it. At the top
  // the page stays at the top, so that a new question is seen.
  const from = lines.findIndex((one) => one.key !== "" && one.key === rowOn)
  let to = from
  while (to >= 0 && lines[to + 1]?.key === rowOn) {
    to++
  }
  if (from >= 0) {
    if (rowMoved) {
      const first = lines[from - 1]?.key === "" && (lines[from - 1]?.parts.length ?? 0) > 0 ? from - 1 : from
      rowsTop = Math.min(from <= 1 ? 0 : first, Math.max(rowsTop, to - rect.rows + 1))
    } else if (rowLine >= 0 && rowsTop > 0) {
      rowsTop = from - rowLine
    } else if (rowLine >= 0 && from >= rect.rows) {
      rowsTop = to - rect.rows + 1
    }
  }
  rowMoved = false
  rowsTop = Math.max(0, Math.min(rowsTop, lines.length - rect.rows))
  rowLine = from >= rowsTop && from < rowsTop + rect.rows ? from - rowsTop : -1
  rowEnd = Math.max(0, to - rowsTop)
  rowLines = lines.map((one) => one.key)
  for (let at = 0; at < rect.rows; at++) {
    const one = lines[rowsTop + at]
    if (!one) {
      break
    }
    const y = rect.y + at
    const on = one.key !== "" && one.key === rowOn
    if (on) {
      paint(frame, { x: rect.x, y, columns: rect.columns, rows: 1 }, { bg: RAISE })
      text(frame, rect.x, y, "▌", { fg: WAIT, bg: RAISE }, rect)
    }
    for (const part of one.parts) {
      const x = part.x < 0 ? rect.x + rect.columns - widthOf(part.text) - 1 : rect.x + part.x
      text(frame, x, y, part.text, on ? { fg: part.fg, bold: part.bold, bg: RAISE } : { fg: part.fg, bold: part.bold }, rect)
    }
  }
  const starts = rowLines.map((key, at) => (key !== "" && key !== rowLines[at - 1] ? at : -1)).filter((at) => at >= 0)
  const over = starts.filter((at) => at < rowsTop).length
  const under = starts.filter((at) => at >= rowsTop + rect.rows).length
  const more = [over > 0 ? `${over} more ↑` : "", under > 0 ? `${under} more ↓` : ""].filter((one) => one !== "").join("  ")
  const low = { x: wide.x, y: footerAt - 1, columns: wide.columns, rows: 1 }
  text(frame, low.x + low.columns - widthOf(more) - 1, low.y, more, { fg: SOFT }, low)
  const alone = !(kept?.connector && Date.now() - Date.parse(kept.at) < ROWS_HOLD)
  const note = notice || rowsWhy || (alone ? "The connector does not run here: this takes seconds, and other hosts are as last heard from" : "")
  text(frame, low.x + 1, low.y, cut(note, low.columns - widthOf(more) - 4), { fg: notice ? WAIT : rowsWhy ? blocked : REST }, low)
  Area.Root(
    frame,
    { id: "tree", label: "Activity", takesTab: true, onKey: (key) => handle("tree", key, frame), onMouse: (key) => mouse(key, frame) },
    (root) => {
      Area.Body(root, wide, () => {})
    },
  )
  drawFooter(frame, { x: wide.x, y: footerAt, columns: wide.columns, rows: 1 })
  if (menu && row) {
    drawMenu(frame)
  }
  drawAsk(frame)
}

/** Text with its escape sequences and control characters taken out. */
function printable(value: string) {
  let out = ""
  for (const char of value.replace(/\x1b\[[0-9;?]*[A-Za-z]/g, "")) {
    out += char === "\t" ? "  " : char < " " ? "" : char
  }
  return out
}

/** Where a session is, in words: a hidden pane says that it is, and until when. */
function placeText(session: Session) {
  const hidden = session.hidden
  if (!hidden) {
    return session.where || "no pane"
  }
  return hidden.until ? `closed, hidden until ${clock(hidden.until)}, was ${hidden.from}` : `hidden, was ${hidden.from}`
}

/** A session's tmux target, such as `orchard:1.0`, or "" when `where` is not one. */
function target(session: Session | null) {
  const where = session?.where ?? ""
  return where.indexOf(":") > 0 && where.indexOf(" ") < 0 ? where : ""
}

/** What `sunstack kill` calls a session: its label, else its name, without the host. */
function killName(session: Session | null) {
  return withoutHost(session?.label ?? "") || withoutHost(session?.name ?? "")
}

/** Whether a row has actions of its own: a session, a role, a team's folder. A right click shows them. */
function hasMenu(node: Node) {
  return node.session !== null || canSpawn(node)
}

/** Whether a row can start a session: a folder, a role or "Free Sessions". */
function canSpawn(node: Node | undefined) {
  return !!node && (node.kind === "folder" || node.kind === "role" || node.kind === "free")
}

/**
 * The actions on a row: only what does something to it. Escape or a click outside closes the
 * menu, and a click or the arrows fold a row. The ones that end sessions come last, each behind
 * a dialog.
 */
function menuItems(node: Node): MenuItem[] {
  const here = node.host.local
  const session = node.session
  if (session) {
    // With no pane, what needs one says so, and says why when it is chosen.
    const none = here && !session.pane ? " (no tmux pane)" : ""
    // A background session opens in a pane beside the dashboard's own, which must be known.
    const attach: MenuItem[] = canAttach(node)
      ? [{ action: "attach", label: "Attach in a pane…", enabled: !!currentPane, danger: false, why: currentPane ? "" : "the dashboard's own tmux pane is not known, so there is no pane to open it beside" }]
      : []
    // Closing the pane of an attached view ends only the view: the background session runs on.
    const close: MenuItem = session.viewed
      ? { action: "detach", label: "Close attached view…", enabled: here, danger: true }
      : {
          action: "kill",
          label: `Kill session…${none}`,
          enabled: here && !!killName(session) && !!session.pane && !!session.session_id,
          danger: true,
          why: noPaneWhy(node, "sunstack kill closes a pane, so end it where it runs"),
        }
    // A background session (it has a job) can be stopped or taken off Claude Code's list, with
    // or without an attached view: after the view's own Close, as they end more than a view.
    const job: MenuItem[] =
      session.job && session.status !== CLOSED
        ? [
            { action: "stop", label: "Stop…", enabled: here, danger: true, why: here ? "" : "only a session on this host can be stopped from here" },
            { action: "remove", label: "Remove…", enabled: here, danger: true, why: here ? "" : "only a session on this host can be removed from here" },
          ]
        : []
    const shown = node.hidden || hiddenEntry(session, node.path, nodes.get(node.parent)?.agent?.id ?? "")
    return [
      ...attach,
      { action: "go", label: `${popup && openPath ? "Open here" : "Go to pane"}${none}`, enabled: !!session.pane, danger: false, why: noPaneWhy(node, "there is no pane to go to") },
      ...menuChoices.map((one): MenuItem => ({ action: `option:${one.id}`, label: `Write "${cut(printable(one.text), 48)}"${one.recommended ? " (recommended)" : ""}`, enabled: !one.why, danger: false, why: one.why })),
      { action: "copy", label: `Copy tmux target${none}`, enabled: !!target(session), danger: false, why: noPaneWhy(node, "there is no tmux target to copy") },
      { action: "pin", label: pinOf(node) ? "Unpin" : "Pin", enabled: here, danger: false },
      { action: "hide", label: shown ? "Unhide" : "Hide (this dashboard only)", enabled: true, danger: false },
      close,
      ...job,
    ]
  }
  // A folder, a role or "Free Sessions": a new session there, from this host only.
  const start: MenuItem = {
    action: "spawn",
    label: here ? "New session…" : "New session… (another host)",
    enabled: here,
    danger: false,
  }
  if (node.kind === "free" || node.kind === "role") {
    return [start]
  }
  return node.team ? [start, { action: "clean", label: "Clean up…", enabled: here, danger: true }] : [start]
}

/** The menu's rows: its items by index, with -1 for the rule before the closing actions. */
function menuRows(list: readonly MenuItem[]) {
  const rows: number[] = []
  for (let index = 0; index < list.length; index++) {
    if (index > 0 && list[index]?.danger && !list[index - 1]?.danger) {
      rows.push(-1)
    }
    rows.push(index)
  }
  return rows
}

function openMenu(node: Node, x: number, y: number) {
  menuChoices = menuOffers(node)
  const list = menuItems(node)
  // The keys start on the first safe action that applies, when there is one.
  let index = 0
  while (index < list.length - 1 && (!list[index]?.enabled || list[index]?.danger)) {
    index++
  }
  menu = { value: node.value, x, y, index }
  // The menu's keys are the tree's.
  current?.focus("tree")
}

function runMenu(action: string, frame: Frame) {
  const node = menu ? nodes.get(menu.value) : undefined
  menu = null
  if (!node) {
    return
  }
  if (action === "go") {
    go(node)
  } else if (action === "pin") {
    togglePin(node)
  } else if (action === "hide") {
    toggleHidden(node)
  } else if (action === "copy") {
    const where = target(node.session)
    frame.copy(where)
    say(`copied ${where}`)
  } else if (action === "kill" || action === "clean" || action === "attach" || action === "detach" || action === "stop" || action === "remove") {
    openAsk(action, node)
  } else if (action === "spawn") {
    openSpawn(node)
  } else if (action.startsWith("option:")) {
    writeOffer(node, action.slice(7))
  }
}

function menuKeys(key: Key, frame: Frame) {
  const node = menu ? nodes.get(menu.value) : undefined
  if (!menu || !node) {
    menu = null
    return true
  }
  const list = menuItems(node)
  if (key.name === "escape") {
    menu = null
  } else if (key.name === "up" || key.name === "down") {
    // No wrap: Up on the first action must not land on a closing one.
    const step = key.name === "up" ? -1 : 1
    for (let index = menu.index + step; index >= 0 && index < list.length; index += step) {
      if (list[index]?.enabled || list[index]?.why) {
        menu.index = index
        break
      }
    }
  } else if (key.name === "enter" && key.alone) {
    const item = list[menu.index]
    if (item?.enabled) {
      runMenu(item.action, frame)
    } else if (item?.why) {
      menu = null
      say(item.why)
    }
  } else if (matchesShortcut(key, "ctrl+q")) {
    quit()
  }
  // While it is open the menu takes every key.
  return true
}

/** Whether a row is a session whose pane can be shown: one on this host, with a pane that is there. */
function hasLive(node: Node | undefined) {
  return livePane(node) !== "" && !(pane !== null && pane.value === node?.value && pane.state === "gone")
}

/** Whether the details are open: as the user left them, else as decided for the screen's width. */
function panelOpen() {
  return panelChosen ? order.panel : panelDefault.open
}

/** Whether the details are shown now: in the side panel, or under 150 columns in the main view. */
function detailsOn() {
  return layout === "wide" ? panelOpen() : inline
}

/** The tabs of a row: only where it has two real views, `Board` and `Tasks` for a team's folder. */
function tabsFor(node: Node | undefined): ListboxItem[] {
  if (node?.kind === "folder" && node.team) {
    return [{ value: "board", label: "Board" }, { value: "tasks", label: "Tasks" }]
  }
  return []
}

/**
 * What the main view shows for a row: a session's pane (`overview`), or its details while they
 * are open and there is no side panel for them. A team's folder shows the tab last chosen, and
 * every other row its sessions and board (`board`).
 */
function tabNow(node: Node | undefined) {
  if (node?.session) {
    return layout !== "wide" && inline ? "details" : "overview"
  }
  const wanted = node ? (tabOf[node.kind] ?? "") : ""
  for (const item of tabsFor(node)) {
    if (item.value === wanted) {
      return wanted
    }
  }
  return "board"
}

function setTab(value: string) {
  const node = nodes.get(highlighted)
  if (node && value !== tabNow(node)) {
    tabOf[node.kind] = value
    detailOffset = 0
  }
}

function stepTab(step: number) {
  const node = nodes.get(highlighted)
  const list = tabsFor(node)
  if (list.length < 2) {
    return
  }
  const now = tabNow(node)
  let at = 0
  for (let index = 0; index < list.length; index++) {
    if (list[index]?.value === now) {
      at = index
    }
  }
  setTab(list[(at + step + list.length) % list.length]?.value ?? now)
}

/** A session's tmux pane when it is on this host, or "". */
function livePane(node: Node | undefined) {
  return node?.session && node.host.local ? (node.session.pane ?? "") : ""
}

/** Whether the right side shows a pane's text now: only then can keys be sent to it. */
function paneLive() {
  return pane !== null && pane.value === highlighted && pane.state === "shown"
}

function hex(value: number) {
  const digits = Math.max(0, Math.min(255, value | 0)).toString(16)
  return digits.length < 2 ? `0${digits}` : digits
}

/**
 * Turns what `tmux capture-pane -e` prints into rows of styled runs. It reads the SGR sequences
 * (colors, bold, dim, italic, underline, reverse, strikethrough) and drops every other escape
 * sequence and control character: links, character sets, cursor moves.
 */
function styledRows(lines: readonly string[]) {
  const rows: Span[][] = []
  let fg: Color = "default"
  let bg: Color = "default"
  let bold = false
  let dim = false
  let italic = false
  let underline = false
  let inverse = false
  let strikethrough = false
  const apply = (params: string) => {
    const codes: number[] = []
    for (const part of params.split(/[;:]/)) {
      if (part !== "") {
        codes.push(Number(part) || 0)
      }
    }
    if (codes.length === 0) {
      codes.push(0)
    }
    for (let index = 0; index < codes.length; index++) {
      const code = codes[index] ?? 0
      if (code === 0) {
        fg = "default"
        bg = "default"
        bold = dim = italic = underline = inverse = strikethrough = false
      } else if (code === 1) {
        bold = true
      } else if (code === 2) {
        dim = true
      } else if (code === 3) {
        italic = true
      } else if (code === 4) {
        underline = true
      } else if (code === 7) {
        inverse = true
      } else if (code === 9) {
        strikethrough = true
      } else if (code === 21 || code === 22) {
        bold = dim = false
      } else if (code === 23) {
        italic = false
      } else if (code === 24) {
        underline = false
      } else if (code === 27) {
        inverse = false
      } else if (code === 29) {
        strikethrough = false
      } else if (code === 38 || code === 48) {
        // A color from the 256 (`5;n`) or by its red, green and blue (`2;r;g;b`).
        let color: Color = "default"
        if (codes[index + 1] === 5) {
          color = codes[index + 2] ?? 0
          index += 2
        } else if (codes[index + 1] === 2) {
          color = `#${hex(codes[index + 2] ?? 0)}${hex(codes[index + 3] ?? 0)}${hex(codes[index + 4] ?? 0)}`
          index += 4
        }
        if (code === 38) {
          fg = color
        } else {
          bg = color
        }
      } else if (code >= 30 && code <= 37) {
        fg = code - 30
      } else if (code === 39) {
        fg = "default"
      } else if (code >= 40 && code <= 47) {
        bg = code - 40
      } else if (code === 49) {
        bg = "default"
      } else if (code >= 90 && code <= 97) {
        fg = code - 82
      } else if (code >= 100 && code <= 107) {
        bg = code - 92
      }
    }
  }
  for (const line of lines) {
    const row: Span[] = []
    let run = ""
    const flush = () => {
      if (run) {
        row.push({ text: run, style: { fg, bg, bold, dim, italic, underline, inverse, strikethrough } })
        run = ""
      }
    }
    let at = 0
    while (at < line.length) {
      const code = line.charCodeAt(at)
      if (code === 0x1b) {
        const next = line[at + 1] ?? ""
        if (next === "[") {
          // A CSI sequence runs to its final byte. Only `m`, the styles, is kept.
          let end = at + 2
          while (end < line.length && (line.charCodeAt(end) < 0x40 || line.charCodeAt(end) > 0x7e)) {
            end++
          }
          if (line[end] === "m") {
            flush()
            apply(line.slice(at + 2, end))
          }
          at = end + 1
        } else if (next === "]") {
          // An OSC sequence, such as a link, runs to BEL or to ESC and a backslash.
          let end = at + 2
          while (end < line.length && line.charCodeAt(end) !== 0x07 && line.charCodeAt(end) !== 0x1b) {
            end++
          }
          at = line.charCodeAt(end) === 0x07 ? end + 1 : end + 2
        } else if (next === "(" || next === ")") {
          at += 3
        } else {
          at += 2
        }
      } else if (code < 0x20 || code === 0x7f) {
        run += code === 0x09 ? "  " : ""
        at++
      } else {
        const point = line.codePointAt(at) ?? code
        run += String.fromCodePoint(point)
        at += point > 0xffff ? 2 : 1
      }
    }
    flush()
    rows.push(row)
  }
  return rows
}

/** Whether a row of a pane shows nothing. */
function blank(row: readonly Span[] | undefined) {
  for (const span of row ?? []) {
    if (span.text.trim() || span.style.bg !== "default" || span.style.inverse) {
      return false
    }
  }
  return true
}

function widthOfRow(row: readonly Span[] | undefined) {
  let wide = 0
  for (const span of row ?? []) {
    wide += widthOf(span.text)
  }
  return wide
}

/**
 * Reads the shown pane again: its text with styles, and with it the cursor, the size and the
 * history's length, in one tmux call. One read runs at a time, and a result for another pane is
 * dropped. It reads as far back as the peek is scrolled.
 */
function capture() {
  const now = pane
  if (!now) {
    return
  }
  if (capturing) {
    captureAgain = true
    return
  }
  capturing = true
  lastRead = Date.now()
  const back = paneBack + Math.max(1, peekRect.rows) + 4
  execFile(
    "tmux",
    [
      "capture-pane",
      "-e",
      "-p",
      "-S",
      `-${back}`,
      "-t",
      now.id,
      ";",
      "display-message",
      "-p",
      "-t",
      now.id,
      "INFO #{cursor_x} #{cursor_y} #{pane_width} #{pane_height} #{history_size}",
    ],
    { maxBuffer: BUFFER },
    (error, stdout, stderr) => {
      capturing = false
      if (pane && pane.value === now.value && pane.id === now.id) {
        if (error) {
          pane.state = "gone"
          pane.why = firstLine(stderr) || firstLine(error.message)
          if (live && live.id === now.id) {
            leaveLive(`live mode ended: the pane of ${now.name} is gone`)
          }
        } else {
          const lines = stdout.split("\n")
          if (lines[lines.length - 1] === "") {
            lines.pop()
          }
          // The last line is the one `display-message` printed.
          const info = (lines[lines.length - 1] ?? "").startsWith("INFO ") ? (lines.pop() ?? "").split(" ") : []
          pane.state = "shown"
          pane.why = ""
          pane.rows = styledRows(lines)
          pane.cursorX = info.length > 1 ? Number(info[1]) || 0 : -1
          pane.cursorY = info.length > 2 ? Number(info[2]) || 0 : -1
          pane.width = Number(info[3] ?? "") || 0
          pane.height = Number(info[4] ?? "") || lines.length
          pane.history = Number(info[5] ?? "") || 0
        }
        current?.redraw()
      }
      if (captureAgain || (pane && pane.state === "reading")) {
        // Something was sent, the peek was scrolled, or the row changed, while this read ran.
        captureAgain = false
        capture()
      }
    },
  )
}

/**
 * Reads the panes of the tiles on the screen again, each at most every two seconds: the end of
 * the pane, as many rows as the tile is tall. It only reads: nothing is ever sent to a tile's pane.
 */
function readTiles() {
  for (const spot of tileSpots) {
    const id = livePane(nodes.get(spot.value))
    let tile = tiles.get(spot.value)
    if (!tile || tile.id !== id) {
      tile = { id, rows: [], at: 0, busy: false, gone: false }
      tiles.set(spot.value, tile)
    }
    if (!id || tile.busy || Date.now() - tile.at < TILE_POLL - 50) {
      continue
    }
    const mine = tile
    mine.busy = true
    mine.at = Date.now()
    // A session closed at a shell: its pane's screen only, not the history of what ran there.
    const back = nodes.get(spot.value)?.session?.status === CLOSED ? [] : ["-S", `-${spot.rect.rows}`]
    execFile(
      "tmux",
      ["capture-pane", "-e", "-p", ...back, "-t", id, ";", "display-message", "-p", "-t", id, "INFO"],
      { maxBuffer: BUFFER },
      (error, stdout) => {
        mine.busy = false
        mine.gone = !!error
        if (!error) {
          const lines = stdout.split("\n")
          // The line `display-message` printed, and the empty rows under the pane's text.
          while (lines.length > 0 && ((lines[lines.length - 1] ?? "") === "" || (lines[lines.length - 1] ?? "").startsWith("INFO"))) {
            lines.pop()
          }
          mine.rows = styledRows(lines)
        }
        current?.redraw()
      },
    )
  }
}

/** The timer's turn: reads the shown pane when its last read is old enough, and the tiles that are due. */
function tick() {
  if (showing === "activity") {
    tickRows()
    return
  }
  followNow()
  readTiles()
  readChats()
  if (pane && !capturing && (live !== null || Date.now() - lastRead >= POLL - 50)) {
    capture()
  }
}

/** Starts or stops reading a pane, by what the right side shows now. */
function watchPane(wide: boolean) {
  const node = nodes.get(highlighted)
  const id = wide && tabNow(node) === "overview" ? livePane(node) : ""
  if (live && (!node || id !== live.id || node.value !== live.value)) {
    // The row went away in a refresh, or shows another pane now.
    leaveLive(`live mode ended: ${live.name} is no longer shown`)
  }
  if (!node || !id) {
    pane = null
    return
  }
  if (pane && pane.value === node.value && pane.id === id) {
    return
  }
  pane = {
    value: node.value,
    id,
    name: node.label,
    rows: [],
    state: "reading",
    why: "",
    cursorX: -1,
    cursorY: -1,
    width: 0,
    height: 0,
    history: 0,
  }
  paneBack = 0
  paneLeft = 0
  capture()
}

/** Text for `send-keys -l`. tmux takes a `;` that ends an argument as the end of the command. */
function literal(value: string) {
  return value.endsWith(";") ? `${value.slice(0, -1)}\\;` : value
}

/** Enters live mode on the shown pane: from then on every key goes to it. */
function enterLive(frame: Frame) {
  const node = nodes.get(highlighted)
  const now = pane
  if (!node?.session) {
    return
  }
  // A pane whose first read still runs takes live mode too: its picture comes with the read, and
  // a read that fails ends live mode.
  const reading = now !== null && now.value === highlighted && now.state === "reading"
  if (!now || !(paneLive() || reading) || tabNow(node) !== "overview") {
    // Another host's session, one with no pane, or one whose pane cannot be read.
    say(
      !node.host.local
        ? `live mode needs a pane on this host: ${node.label} is on ${node.host.name}`
        : noPaneWhy(node, "nothing can be typed into it, its conversation is read-only") || `live mode needs a pane that can be read: ${node.label} has none now`,
    )
    return
  }
  live = { value: now.value, id: now.id, name: now.name }
  paneBack = 0
  say("")
  frame.focus("view")
  capture()
}

function leaveLive(why: string) {
  if (live) {
    const name = live.name
    live = null
    say(why || `left live mode on ${name}`)
    current?.redraw()
  }
}

/** Sends the keys typed in live mode, one tmux call after another, in the order they came. */
function pump() {
  if (pumping) {
    return
  }
  const next = strokes.shift()
  if (!next) {
    // The pane is read again right after what was typed is there.
    capture()
    return
  }
  // Letters typed one after another go as one text.
  while (next.text && strokes[0] && strokes[0].id === next.id && strokes[0].text) {
    next.text += strokes.shift()?.text ?? ""
  }
  pumping = true
  const keys = next.text ? ["-l", "--", literal(next.text)] : [next.name]
  // The mark says that these keys are Sunstack's own, as in the CLI (tmuxsync.go).
  const mark = [";", "set-option", "-pF", "-t", next.id, "@sunstack_own", "#{e|+:0#{@sunstack_own},1}"]
  execFile("tmux", ["send-keys", "-t", next.id, ...keys, ...mark], (error) => {
    pumping = false
    if (error) {
      // The pane is gone: what was typed for it goes nowhere else.
      strokes = strokes.filter((stroke) => stroke.id !== next.id)
      // The same words as the read that finds the pane gone: either may come first.
      if (live && live.id === next.id) {
        leaveLive(`live mode ended: the pane of ${live.name} is gone`)
      }
      capture()
    }
    pump()
  })
}

const TMUX_KEYS: Record<string, string> = {
  enter: "Enter",
  tab: "Tab",
  backspace: "BSpace",
  delete: "DC",
  insert: "IC",
  escape: "Escape",
  up: "Up",
  down: "Down",
  left: "Left",
  right: "Right",
  home: "Home",
  end: "End",
  pageup: "PPage",
  pagedown: "NPage",
}

/**
 * One key in live mode. It leaves on ctrl+], and sends everything else to the pane: text as
 * text, the other keys by the names tmux has for them. It takes every key, so none of the
 * dashboard's own keys act, ctrl+c and ctrl+q included.
 */
function liveKey(key: Key) {
  const now = live
  if (!now) {
    return true
  }
  // A terminal sends ctrl+] as the byte 0x1d, which the library reads as ctrl and "}".
  if (key.ctrl && !key.alt && (key.text === "]" || key.text === "}")) {
    leaveLive("")
    return true
  }
  let text = ""
  let name = ""
  if (key.name === "paste") {
    // A paste goes as one text. tmux types it, so a line break in it is an Enter.
    text = key.text
  } else if (key.name === "char" && key.ctrl) {
    const base = key.text === "|" ? "\\" : key.text === "~" ? "^" : key.text === "\x7f" ? "_" : key.text
    name = `${key.alt ? "M-" : ""}C-${base === " " ? "Space" : base}`
  } else if (key.name === "char" && key.alt) {
    name = `M-${key.text === " " ? "Space" : key.text}`
  } else if (key.name === "char") {
    text = key.text
  } else if (key.name === "tab" && key.shift) {
    name = "BTab"
  } else if (key.name === "newline") {
    name = key.alt ? "M-Enter" : "C-j"
  } else {
    const known = TMUX_KEYS[key.name] ?? (/^f[0-9]+$/.test(key.name) ? `F${key.name.slice(1)}` : "")
    if (known) {
      name = `${key.ctrl ? "C-" : ""}${key.alt ? "M-" : ""}${key.shift ? "S-" : ""}${known}`
    }
  }
  if (text || name) {
    // A key's name can end in `;` too, as alt and `;` does.
    strokes.push({ id: now.id, text, name: literal(name) })
    pump()
  }
  return true
}

/**
 * What a tab reads: a board file by its path, or `tasks:` and the folder `sunstack tasks` runs
 * in. It is read when first asked for and again after each refresh, and keeps its old text
 * until the new one is here.
 */
function doc(key: string) {
  let found = docs.get(key)
  if (!found) {
    found = { state: "loading", text: "", round: -1, busy: false }
    docs.set(key, found)
  }
  if (highlighted !== tasksFor) {
    tasksFor = highlighted
    tasksRound++
  }
  const wanted = key.startsWith("tasks:") ? tasksRound : round
  if (found.round < wanted && !found.busy) {
    const entry = found
    const asked = wanted
    entry.busy = true
    const done = (state: string, value: string) => {
      entry.busy = false
      entry.round = asked
      entry.state = state
      entry.text = value
      current?.redraw()
    }
    const gone = key.startsWith("tasks:") ? noFolder(key.slice(6)) : ""
    if (gone) {
      done("failed", gone)
    } else if (key.startsWith("tasks:")) {
      // Read only: the team's open tasks and the messages sent to other hosts, as JSON.
      execFile(
        "sunstack",
        ["tasks", "--json"],
        { cwd: key.slice(6), maxBuffer: BUFFER },
        (error, stdout, stderr) => {
          if (error) {
            done("failed", firstLine(stderr) || firstLine(error.message))
            return
          }
          try {
            done("ready", tasksText(JSON.parse(stdout) as TaskList))
          } catch {
            done("failed", "not the output of sunstack tasks --json")
          }
        },
      )
    } else {
      readFile(key, "utf8", (error, data) => {
        const absent = error ? error.message.indexOf("ENOENT") >= 0 : false
        done(error ? (absent ? "missing" : "failed") : "ready", error ? firstLine(error.message) : data)
      })
    }
  }
  return found
}

/** `sunstack tasks --json`: the open tasks and questions, and what was sent to other hosts. */
interface TaskList {
  tasks?: { id: string; type: string; from: string; to: string; state: string; since: string; goal?: string; follows?: string; replies?: { id: string; status: string }[] | null }[] | null
  sent?: { id: string; type: string; host: string; to: string; status: string; reason?: string }[] | null
}

/** The rows as lines: each task with its goal and replies, then what was sent to other hosts. */
function tasksText(list: TaskList) {
  const lines: string[] = []
  for (const task of list.tasks ?? []) {
    lines.push(`${task.id}  ${task.type === "question" ? "question  " : ""}${task.from} -> ${task.to}  ${task.state}  since ${task.since}`)
    if (task.goal) {
      lines.push(`    ${task.goal}`)
    }
    if (task.follows) {
      lines.push(`    follows ${task.follows}`)
    }
    for (const reply of task.replies ?? []) {
      lines.push(`    reply ${reply.id}: ${reply.status}`)
    }
  }
  if (lines.length === 0) {
    lines.push("no open tasks")
  }
  const sent = list.sent ?? []
  if (sent.length > 0) {
    lines.push("", "Sent to other hosts")
    for (const one of sent) {
      lines.push(`  ${one.id}  ${one.type} -> ${one.host}:${one.to}  ${one.status}${one.reason ? ` (${one.reason})` : ""}`)
    }
  }
  return `${lines.join("\n")}\n`
}

/** A role's board, or the team's for a folder. */
function boardPath(node: Node) {
  return node.kind === "role" && node.agent
    ? join(node.path, "sunstack", node.agent.id, "board.md")
    : join(node.path, "sunstack", "BOARD.md")
}

function note(lines: Line[], value: string, fg: Color = plain) {
  lines.push({ name: "", value, nameStyle: {}, style: { fg }, flat: true })
}

/** Adds a command's output to a dialog, one line for each of its lines. */
function output(lines: Line[], raw: string, fg: Color = plain) {
  const all = raw.split("\n").map(printable)
  while (all.length > 0 && !(all[all.length - 1] ?? "").trim()) {
    all.pop()
  }
  // Long lines wrap to the dialog's width: a path in them must stay readable.
  const width = Math.max(20, Math.min(76, screen.columns - 4) - 4)
  for (const line of all) {
    for (const part of line.trim() ? wrap(line, width) : [""]) {
      note(lines, part, fg)
    }
  }
}


/**
 * Why nothing can run in a folder: it is not on this machine. Empty when it is there. Without
 * this check the failure reads as `spawn sunstack ENOENT`, as if the CLI were missing.
 */
function noFolder(path: string) {
  return existsSync(path) ? "" : `the folder ${shortPath(path)} is not on this machine`
}

/** Adds a sentence to a dialog in the color of a failure, wrapped to the dialog's width. */
function warn(lines: Line[], value: string) {
  for (const part of wrap(value, 70)) {
    note(lines, part, danger)
  }
}

const HELP_KEYS: [string, string][] = [
  ["↑ ↓", "Move the selection through \"Active\" and the tree. On the right side: scroll."],
  ["← →", "Fold and unfold a row of the tree. On the pane: scroll sideways."],
  ["enter", "On a session: its actions. On another row: fold or unfold. In \"Active\": show the session in the tree. On the pane: type into it (live mode)."],
  ["/", "Filter the left side: the sessions whose name, role or folder contains what is typed. Enter keeps the filter, Esc clears it."],
  ["tab", "Between the left side and the right side."],
  ["esc", "Back to the left side. It closes a menu or a dialog and cancels a drag."],
  ["{ }", "Jump between \"Active\" and the tree."],
  ["[ ]", "The tab before or after."],
  ["\\", "Show or hide the details: a panel at the side from 150 columns on, else in place of the main view."],
  ["home end", "The first and the last row."],
  ["pgup pgdn", "A page up or down."],
  ["shift+↑ ↓", "Move a folder or a role among its siblings."],
  ["p", "Pin a session, or unpin it: \"Pinned\", over \"Active\", keeps it at hand, and keeps it after it closes. The ⚑ Pin button of a session and the ⚑ at the right end of its row do the same."],
  ["-", "Hide a session's row in this dashboard, or show it again. The session itself is untouched. A row comes back by itself when the session is active again."],
  [",", "Settings: hiding by age, hidden rows, the closed list, the details panel, the data refresh, the New session dialog's tool and launcher. The Settings button in the header does the same."],
  ["n", "The next session that needs you: blocked first, then waiting, the longest wait first. The button in the header does the same."],
  ["N", "On a folder, a role or \"Free Sessions\": start a new session there. A dialog shows the command first."],
  ["a letter", "The next row that starts with it (n and N and p are taken)."],
  ["ctrl+r", "Read the data again."],
  ["ctrl+q", "Quit. So does ctrl+c."],
  ["?", "This help."],
]
const HELP_ACTIVITY: [string, string][] = [
  ["↑ ↓", "Move through the sessions. The list keeps its order while you do."],
  ["enter", "Open the session in the popup, of any host, and type there. ctrl+] goes back to the list. So does a double click. Your own tmux stays as it is."],
  [".", "Its actions: open here, the options of its last reply, copy tmux target, pin, hide, kill. So does a right click."],
  ["n", "The next session that waits for you."],
  ["/", "Find sessions by name, title, folder, tool or host. Enter keeps what is found, Esc shows all again."],
  ["tab", "The whole dashboard, with the same session. Backspace there goes back."],
  ["N p -", "Start a session in the same place, pin this one, hide it."],
  ["a letter", "The next session that starts with it (n, N and p are taken)."],
  ["ctrl+r", "Read all again, and put the busiest projects first: they keep their places while the popup is open."],
  ["esc", "Close the popup. So does the tmux prefix, then F."],
]
const HELP_LIVE: [string, string][] = [
  ["any key", "Goes to the session: ctrl+c, ctrl+q and ? too."],
  ["ctrl+]", "Leaves live mode. So does a click outside the pane."],
]
const HELP_MOUSE: [string, string][] = [
  ["click", "A row: select it. A folder, role or host also folds or unfolds. In the pane: live mode. A row of \"Active\" or of a sessions table, or a neighbor's tile: show that session. A button in a box's title row, a tab, an area's title, the filter field and its ×, a hint in the footer: what it says."],
  ["double click", "A session: go to its pane. The tmux client switches to it."],
  ["right click", "A row's actions, as the ⋯ button shows them for a session. A session: go to pane, copy tmux target, pin, hide, kill; a background session also stop and remove. A folder, a role or \"Free Sessions\": a new session. A team's folder: clean up."],
  ["drag", "A folder or a role: reorder it. A divider: resize. A scrollbar's thumb: scroll."],
  ["wheel", "Scrolls what is under the pointer. With shift over the pane: sideways."],
]

/** The help box: every key and every mouse action, in the dialog that also asks before a kill. */
function openHelp() {
  const lines: Line[] = []
  const parts: [string, [string, string][]][] = [
    ...(rowsPath ? ([["On Activity", HELP_ACTIVITY]] as [string, [string, string][]][]) : []),
    [rowsPath ? "In the whole dashboard" : "Keys", HELP_KEYS],
    ["In live mode", HELP_LIVE],
    ["Mouse", HELP_MOUSE],
  ]
  for (const [title, list] of parts) {
    if (lines.length > 0) {
      note(lines, "")
    }
    note(lines, title, bright)
    for (const [keys, what] of list) {
      field(lines, 72, keys, what, plain)
    }
  }
  // The launchers of the sessions on the screen, each with its badge.
  let named = false
  for (const node of nodes.values()) {
    named = named || !!node.session?.launcher
  }
  note(lines, "")
  note(lines, "Launchers", bright)
  for (const [name, badge] of badges) {
    lines.push({ name: badge.text, value: name, nameStyle: { fg: badge.color, bold: true }, style: { fg: plain }, flat: false })
  }
  if (!named) {
    field(lines, 72, "", "The data names no launcher, so these are the tools.", quiet)
  }
  hover = ""
  pressedOn = ""
  menu = null
  ask = { kind: "help", title: "Keys and mouse", lines, steps: [], confirm: "", phase: "done", offset: 0, subject: "", ok: 0, bad: 0, skipped: [] }
}


/**
 * One setting of the settings dialog: what it is called, its values in order (Enter, space and
 * → take the next, ← the one before), its default, and how a value reads. A new setting is one
 * entry here and a field of Settings.
 */
interface Setting {
  label: string
  def: string
  values: () => string[]
  get: () => string
  set: (value: string) => void
  show: (value: string) => string
}

/** A number setting of Settings, bounded by its list of values. */
function numberSetting(label: string, values: number[], get: () => number, set: (value: number) => void, def: number, show: (value: number) => string): Setting {
  return {
    label,
    def: String(def),
    values: () => values.map(String),
    get: () => String(get()),
    set: (value) => set(Number(value)),
    show: (value) => show(Number(value)),
  }
}

const SETTINGS: Setting[] = [
  numberSetting("Hide rows inactive for", [0, 7, 14, 30, 60, 90, 180, 365], () => order.settings.hideDays, (value) => {
    order.settings.hideDays = value
  }, DEFAULTS.hideDays, (value) => (value === 0 ? "never" : `${value} days`)),
  {
    label: "Show hidden rows",
    def: "off",
    values: () => ["off", "on"],
    get: () => (order.settings.showHidden ? "on" : "off"),
    set: (value) => {
      order.settings.showHidden = value === "on"
    },
    show: (value) => (value === "on" ? "on, dimmed" : "off"),
  },
  numberSetting("Closed list keeps", [1, 3, 7, 14, 30, 60, 90], () => order.settings.closedDays, (value) => {
    order.settings.closedDays = value
  }, DEFAULTS.closedDays, (value) => `${value} ${value === 1 ? "day" : "days"}`),
  numberSetting("Closed list rows", [5, 10, 20, 50, 100, 200], () => order.settings.closedMax, (value) => {
    order.settings.closedMax = value
  }, DEFAULTS.closedMax, (value) => `at most ${value}`),
  {
    label: "Details panel at start",
    def: "by width",
    values: () => ["by width", "open", "closed"],
    get: () => (panelChosen ? (order.panel ? "open" : "closed") : "by width"),
    set: (value) => {
      panelChosen = value !== "by width"
      order.panel = value !== "closed"
    },
    show: (value) => value,
  },
  numberSetting("Data refresh", [5, 10, 15, 30, 60, 120], () => order.settings.refresh, (value) => {
    order.settings.refresh = value
  }, DEFAULTS.refresh, (value) => `every ${value} s`),
  {
    label: "New session tool",
    def: "",
    values: () => ["", "claude", "codex"],
    get: () => order.settings.tool,
    set: (value) => {
      order.settings.tool = value
      // A launcher of another tool no longer fits.
      if (value && launchDefs.some((one) => one.name === order.settings.launcher && one.tool !== value)) {
        order.settings.launcher = ""
      }
    },
    show: (value) => value || "as today",
  },
  {
    label: "New session launcher",
    def: "",
    values: () => ["", ...launchDefs.filter((one) => !order.settings.tool || one.tool === order.settings.tool).map((one) => one.name)],
    get: () => order.settings.launcher,
    set: (value) => {
      order.settings.launcher = value
    },
    show: (value) => value || "host default",
  },
]

/** The launcher a new session of a tool starts with in the New session dialog: the one the settings name, else the host's default. */
function preferredLauncher(tool: string) {
  const wanted = order.settings.launcher
  return wanted && launchDefs.some((one) => one.name === wanted && one.tool === tool) ? wanted : ""
}

function openSettings() {
  hover = ""
  pressedOn = ""
  menu = null
  settingsAt = 0
  ask = { kind: "settings", title: "Settings", lines: [], steps: [], confirm: "", phase: "done", offset: 0, subject: "", ok: 0, bad: 0, skipped: [] }
}

/** The settings dialog's rows: each setting with its value and its default, then "restore", then the launchers, read only. */
function settingsRows(columns: number): Seg[][] {
  const rows: Seg[][] = []
  const valueAt = 26
  SETTINGS.forEach((one, index) => {
    const on = settingsAt === index
    const value = one.get()
    const changed = value !== one.def
    // The value, then the default in a column of its own where it fits.
    const shown = truncate(one.show(value), Math.max(4, columns - valueAt))
    const defaultAt = valueAt + 22
    const row: Seg[] = [
      { at: 0, text: `${on ? "›" : " "} ${one.label}`, style: { fg: on ? bright : plain, bold: on }, key: `set:${index}` },
      { at: valueAt, text: shown, style: { fg: changed ? accent : plain, bold: on }, key: `set:${index}` },
    ]
    const said = `default: ${one.show(one.def)}`
    if (valueAt + widthOf(shown) + 2 <= defaultAt && defaultAt + widthOf(said) <= columns) {
      row.push({ at: defaultAt, text: said, style: { fg: faint }, key: `set:${index}` })
      rows.push(row)
    } else {
      rows.push(row)
      rows.push([{ at: valueAt, text: truncate(said, Math.max(4, columns - valueAt)), style: { fg: faint }, key: `set:${index}` }])
    }
  })
  rows.push([])
  const on = settingsAt === SETTINGS.length
  rows.push([{ at: 0, text: `${on ? "›" : " "} Restore all defaults`, style: { fg: on ? bright : plain, bold: on }, key: "set:reset" }])
  rows.push([])
  rows.push([{ at: 0, text: "Launchers on this host", style: { fg: bright } }])
  for (const def of launchDefs) {
    rows.push([{ at: 2, text: truncate(`${def.name} (${def.tool}): ${def.command}`, Math.max(4, columns - 2)), style: { fg: quiet } }])
  }
  if (launchDefs.length === 0) {
    rows.push([{ at: 2, text: "only the built-in claude and codex", style: { fg: quiet } }])
  }
  rows.push([{ at: 2, text: truncate("They are changed with sunstack launch set, in a terminal.", Math.max(4, columns - 2)), style: { fg: faint } }])
  rows.push([])
  rows.push([{ at: 0, text: truncate("↑↓ moves, enter, space or → changes, ← back, esc closes. Saved at once.", Math.max(4, columns)), style: { fg: faint } }])
  return rows
}

/** Moves a setting to its next value (step 1) or the one before (-1), or restores every default. */
function changeSetting(index: number, step: number) {
  const one = SETTINGS[index]
  if (!one) {
    for (const each of SETTINGS) {
      each.set(each.def)
    }
    say("every setting is back to its default")
  } else {
    const list = one.values()
    const at = Math.max(0, list.indexOf(one.get()))
    one.set(list[(at + step + list.length) % list.length] ?? one.def)
  }
  settingsApply()
}

/** What a changed setting does at once: the rows, the data's next read, the timer. Then it is saved. */
function settingsApply() {
  saveOrder()
  if (running && timer !== null) {
    clearInterval(timer)
    timer = setInterval(reload, order.settings.refresh * 1000)
  }
  rebuild()
  // The closed list's limits are the CLI's: the data is read again with them.
  load()
  current?.redraw()
}

function settingsKeys(key: Key) {
  if (key.name === "up" || key.name === "down") {
    settingsAt = Math.max(0, Math.min(SETTINGS.length, settingsAt + (key.name === "up" ? -1 : 1)))
  } else if ((key.name === "enter" && key.alone) || (key.name === "char" && key.text === " ") || key.name === "right") {
    changeSetting(settingsAt, 1)
  } else if (key.name === "left") {
    changeSetting(settingsAt, -1)
  } else {
    return false
  }
  return true
}

/** A click on a setting's row: it is chosen and moves to its next value. */
function settingsClick(name: string) {
  const which = name.slice(name.indexOf(":") + 1)
  settingsAt = which === "reset" ? SETTINGS.length : Number(which)
  changeSetting(settingsAt, 1)
}

/** The arguments of `sunstack org --json`: the closed list's limits only when they are not the defaults, so any CLI reads a default setup. */
function orgArgs() {
  const args = ["org", "--json"]
  if (order.settings.closedDays !== DEFAULTS.closedDays) {
    args.push("--closed-days", String(order.settings.closedDays))
  }
  if (order.settings.closedMax !== DEFAULTS.closedMax) {
    args.push("--closed-max", String(order.settings.closedMax))
  }
  return args
}


/** The title of a dialog once its commands have run: what happened, not the question again. */
function resultTitle(mine: Ask) {
  if (mine.kind === "resume") {
    return mine.ok > 0 ? `Resumed ${mine.subject}` : `Could not resume ${mine.subject}`
  }
  if (mine.kind === "kill") {
    return mine.ok > 0 ? `Killed ${mine.subject}` : `Could not kill ${mine.subject}`
  }
  if (mine.kind === "attach") {
    return mine.ok > 0 ? `Attached ${mine.subject}` : `Could not attach ${mine.subject}`
  }
  if (mine.kind === "detach") {
    return mine.ok > 0 ? `Closed the attached view of ${mine.subject}` : `Did not close the view of ${mine.subject}`
  }
  if (mine.kind === "stop") {
    return mine.ok > 0 ? `Stopped ${mine.subject}` : `Could not stop ${mine.subject}`
  }
  if (mine.kind === "remove") {
    return mine.ok > 0 ? `Removed ${mine.subject}` : `Did not remove ${mine.subject}`
  }
  return mine.bad > 0 ? `Could not clean up ${mine.subject}` : `Cleaned up ${mine.subject}`
}

/** The CLI supplies both the exact reviewed list and its confirmation code. */
function planClean(mine: Ask, cwd: string) {
  mine.steps = []
  mine.confirm = ""
  mine.phase = "loading"
  const dry = execFile("sunstack", ["clean", "--json"], { cwd, maxBuffer: BUFFER }, (error, stdout, stderr) => {
    if (ask !== mine) return
    mine.phase = "done"
    try {
      if (error) throw error
      const preview = JSON.parse(stdout) as { schema: number; items: string[]; plan: string }
      if (preview.schema !== 1 || !Array.isArray(preview.items) || !preview.items.every((v) => typeof v === "string" && v.length > 0)) throw new Error("invalid items")
      if (preview.items.length === 0) {
        mine.title = `Nothing to clean up in ${mine.subject}`
      } else {
        if (typeof preview.plan !== "string" || !/^[0-9a-f]{8}$/.test(preview.plan)) throw new Error("missing plan")
        for (const item of preview.items) note(mine.lines, item)
        mine.steps = [{ args: ["clean", "--yes", "--plan", preview.plan], cwd }]
        mine.confirm = "Clean up"
        mine.phase = "ask"
        askedAt = Date.now()
        askOn = "cancel"
        field(mine.lines, 60, "on confirm", `sunstack clean --yes --plan ${preview.plan}`, waiting)
      }
    } catch {
      mine.title = "Cannot verify cleanup list"
      warn(mine.lines, firstLine(stderr) || "The CLI did not return a usable cleanup plan. Nothing was closed.")
    }
    current?.redraw()
  })
  dry.stdin?.end()
}

/**
 * Opens the dialog before a closing action. What it would close is fixed here: a refresh behind
 * the dialog adds nothing to it.
 */
/** The session that needs the user after the one `n` chose last: blocked first, then waiting. */
function nextNeed() {
  const list = needOrder.filter((value) => nodes.has(value))
  if (list.length === 0) {
    say("nothing needs you")
    return
  }
  const at = (list.indexOf(needLast) + 1) % list.length
  needLast = list[at] ?? ""
  const node = nodes.get(needLast)
  if (node) {
    locate(node)
  }
  say(`${at + 1} of ${list.length} need you`)
}

/** `N` on a row: the New session dialog where it can start one, else why not. */
function startHere(node: Node | undefined) {
  if (!node || !canSpawn(node)) {
    say('N starts a session from a folder, a role or "Free Sessions"')
  } else if (!node.host.local) {
    say(`New session: ${node.host.name} is another host`)
  } else {
    openSpawn(node)
  }
}

/** A tool's launcher when none is named: this host's default for it, else the built-in one. */
function launchDefault(tool: string) {
  return launchDefaults[tool] || tool
}

/** The launchers a session of a tool can start with: the default first, then the built-in one and those of `sunstack launch list`. */
function launchChoices(tool: string) {
  const list: LaunchDef[] = [{ name: tool, tool, command: "built-in", model: "" }]
  for (const def of launchDefs) {
    if (def.tool === tool && def.name !== tool) {
      list.push(def)
    }
  }
  const first = launchDefault(tool)
  return [{ name: "", tool, command: "use project defaults", model: "" }, ...list.filter((def) => def.name === first), ...list.filter((def) => def.name !== first)]
}

/** The tool a role's sessions start with, when the data gives it; else "". */
function roleTool(form: Form) {
  for (const value of children.get(form.folder) ?? []) {
    const agent = nodes.get(value)?.agent
    if (form.kind && agent?.id === form.kind && (agent.tool === "claude" || agent.tool === "codex")) {
      return agent.tool
    }
  }
  return ""
}

/** The New session dialog, from a folder, a role or "Free Sessions" of this host. Nothing runs before Start session. */
function openSpawn(node: Node) {
  const folder = folderOf(node)
  if (!folder || !node.host.local) {
    return
  }
  const roles: string[] = []
  for (const value of children.get(folder.value) ?? []) {
    const one = nodes.get(value)
    if (one?.kind === "role" && one.agent) {
      roles.push(one.agent.id)
    }
  }
  const kinds = node.kind === "role" && node.agent ? [node.agent.id] : node.kind === "free" ? [""] : [...roles, ""]
  // A role starts with its own tool: no --tool until one is picked. A free session needs one.
  const kind = kinds[0] ?? ""
  const tool = kind ? "" : order.settings.tool || "claude"
  const form: Form = { folder: folder.value, from: node.value, kinds, kind, name: "", tool, picked: false, launcher: tool ? preferredLauncher(tool) : "", field: kinds.length > 1 ? "kind" : "name" }
  askedAt = Date.now()
  askOn = "confirm"
  hover = ""
  pressedOn = ""
  menu = null
  ask = {
    kind: "spawn",
    title: `New session in ${folder.label}`,
    lines: [],
    steps: [],
    confirm: "Start session",
    phase: "ask",
    offset: 0,
    subject: folder.label,
    ok: 0,
    bad: 0,
    skipped: [],
    form,
  }
}

/** The command the New session dialog runs, and the folder it runs in. */
function spawnStep(form: Form): Step {
  const path = nodes.get(form.folder)?.path ?? ""
  const args = ["spawn"]
  if (form.kind) {
    args.push(form.kind)
    if (form.name) {
      args.push("--task", form.name)
    }
  } else {
    args.push("--free")
    if (form.name) {
      args.push("--name", form.name)
    }
  }
  if (form.tool) {
    args.push("--tool", form.tool)
  }
  // The default is left to Sunstack, which may pick the agent's or the project's own launcher.
  if (form.tool && form.launcher) {
    args.push("--launcher", form.launcher)
  }
  if (!form.kind) {
    args.push("--dir", path)
  }
  args.push("--place", "here")
  // An agent's session starts from its team's folder.
  return { args, cwd: form.kind ? nodes.get(form.folder)?.team?.root || path : path }
}

/** A word of a command as a shell takes it: quoted when it holds more than plain characters. */
function quoted(word: string) {
  return /^[\w@%+=:,./-]+$/.test(word) ? word : `'${word.replace(/'/g, "'\\''")}'`
}

/** The rows of the New session dialog, laid out for its width: where, kind, name, tool, launcher, where it opens, the command. */
function formRows(form: Form, width: number): Seg[][] {
  const rows: Seg[][] = []
  const folder = nodes.get(form.folder)
  const from = nodes.get(form.from)
  const room = Math.max(8, width - LABEL)
  // A field's name: lit while the keys are on it.
  const label = (name: string, field: string): Seg => ({ at: 0, text: name, style: form.field === field ? { fg: accent, bold: true } : { fg: quiet } })
  // A row of choices, each a button, wrapped to the width.
  const choices = (name: string, field: string, list: { value: string; text: string }[], chosen: string) => {
    let row: Seg[] = [label(name, field)]
    let x = LABEL
    for (const one of list) {
      const wide = widthOf(one.text) + 2
      if (x > LABEL && x + wide > width) {
        rows.push(row)
        row = []
        x = LABEL
      }
      const key = `${field}:${one.value}`
      row.push({ at: x, text: ` ${one.text} `, style: buttonStyle(`form:${key}`, one.value === chosen), key })
      x += wide + 1
    }
    rows.push(row)
  }
  rows.push([label("where", ""), { at: LABEL, text: truncate(from?.kind === "role" ? `${folder?.label ?? ""} › ${from.label}` : (folder?.label ?? ""), room), style: { fg: bright, bold: true } }])
  rows.push([{ at: LABEL, text: truncate(shortPath(folder?.path ?? ""), room), style: { fg: quiet } }])
  if (form.kinds.length > 1) {
    choices("kind", "kind", form.kinds.map((kind) => ({ value: kind, text: kind || "free session" })), form.kind)
  } else {
    rows.push([label("kind", ""), { at: LABEL, text: form.kind ? `${form.kind}, a session as that agent` : "free session, with no agent", style: { fg: plain } }])
  }
  const bad = form.name !== "" && !NAME_RULE.test(form.name)
  const box = 22
  const typed = form.field === "name" ? `${form.name}▏` : form.name
  rows.push([
    label(form.kind ? "task label" : "name", "name"),
    { at: LABEL, text: ` ${typed.length > box - 2 ? `…${typed.slice(typed.length - box + 3)}` : typed}`.padEnd(box), style: { bg: form.field === "name" ? bar : face, fg: bright }, key: "name" },
  ])
  rows.push([{ at: LABEL, text: truncate(bad ? "not allowed: lowercase letters, digits and -, up to 20, not - first" : "optional: lowercase letters, digits and -, up to 20", room), style: { fg: bad ? danger : faint } }])
  choices("tool", "tool", toolChoices(form).map((tool) => ({ value: tool, text: tool || (roleTool(form) ? `role default (${roleTool(form)})` : "role default") })), form.tool)
  if (!form.tool) {
    rows.push([label("launcher", ""), { at: LABEL, text: truncate("the role's own, as Sunstack picks it: choose a tool to pick one", room), style: { fg: quiet } }])
  }
  const list = form.tool ? launchChoices(form.tool) : []
  let names = 0
  for (const def of list) {
    names = Math.max(names, widthOf(def.name))
  }
  for (let index = 0; index < list.length; index++) {
    const def = list[index]
    if (!def) {
      continue
    }
    const on = def.name === form.launcher
    const key = `launcher:${def.name}`
    const look: StyleInput = on && form.field === "launcher" ? { bg: bar, fg: bright } : hover === `form:${key}` ? { bg: faceOver, fg: bright } : { fg: on ? bright : plain }
    const badge = def.name ? badgesFor([def.name]).get(def.name) ?? { text: "?", color: quiet } : { text: "–", color: quiet }
    const tag = def.name === launchDefault(form.tool) ? "  host default" : ""
    const row: Seg[] = index === 0 ? [label("launcher", "launcher")] : []
    row.push({ at: LABEL, text: " ".repeat(room), style: look, key })
    row.push({ at: LABEL, text: on ? "●" : "○", style: { ...look, fg: on ? accent : quiet } })
    row.push({ at: LABEL + 2, text: badge.text, style: { ...look, fg: badge.color, bold: true } })
    row.push({ at: LABEL + 4, text: truncate(`${def.name.padEnd(names)}  ${def.command}${tag}`, room - 4), style: look })
    rows.push(row)
  }
  rows.push([label("opens", ""), { at: LABEL, text: truncate(currentPane ? `near ${currentPane} or in a matching project window before a new one` : "where Sunstack puts it: the dashboard's tmux pane is not known", room), style: { fg: plain } }])
  const step = spawnStep(form)
  const parts = wrap(`sunstack ${step.args.map(quoted).join(" ")}`, room)
  for (let index = 0; index < parts.length; index++) {
    rows.push([...(index === 0 ? [label("command", "")] : []), { at: LABEL, text: parts[index] ?? "", style: { fg: accent } }])
  }
  rows.push([{ at: LABEL, text: truncate(`in ${shortPath(step.cwd)}`, room), style: { fg: quiet } }])
  rows.push([])
  rows.push([{ at: 0, text: "This starts a paid session.", style: { fg: waiting } }])
  return rows
}

/** The tools the form offers: for a role first its own default (""), which passes no --tool. */
function toolChoices(form: Form) {
  return form.kind ? ["", "claude", "codex"] : ["claude", "codex"]
}

/** Sets a choice of the form. A tool brings its default launcher with it. */
function setChoice(form: Form, field: string, value: string) {
  if (field === "kind") {
    form.kind = value
    // A tool the user picked stays. Else a role goes back to its own, and a free session takes claude.
    if (!value && !form.tool) {
      form.tool = order.settings.tool || "claude"
      form.launcher = preferredLauncher(form.tool)
    } else if (value && !form.picked) {
      form.tool = ""
      form.launcher = ""
    }
  } else if (field === "tool") {
    form.tool = value
    form.picked = value !== ""
    form.launcher = value ? preferredLauncher(value) : ""
  } else if (field === "launcher") {
    form.launcher = value
  }
}

/** A click in the form: on a field it takes the keys, on a choice it picks it. */
function formClick(name: string) {
  if (ask?.kind === "settings") {
    settingsClick(name)
    return
  }
  const form = ask?.form
  if (!form || ask?.phase !== "ask") {
    return
  }
  const cut = name.indexOf(":")
  form.field = cut < 0 ? name : name.slice(0, cut)
  if (cut >= 0) {
    setChoice(form, form.field, name.slice(cut + 1))
  }
}

/**
 * The form's keys: it takes every one while it is open, so nothing typed reaches the tree. Tab
 * and the arrows move between the fields, left and right pick, Enter goes to the buttons and
 * only there starts the session.
 */
function formKeys(key: Key, mine: Ask, form: Form) {
  if (mine.phase !== "ask") {
    // While it starts: nothing, not even Escape.
    return true
  }
  const fields = [...(form.kinds.length > 1 ? ["kind"] : []), "name", "tool", ...(form.tool ? ["launcher"] : []), "buttons"]
  const move = (by: number) => {
    const at = fields.indexOf(form.field)
    const was = form.field
    form.field = fields[Math.max(0, Math.min(fields.length - 1, at + by))] ?? form.field
    if (form.field === "buttons" && was !== "buttons") {
      askOn = "confirm"
      buttonsAt = Date.now()
    }
  }
  const choices = form.field === "kind" ? form.kinds : form.field === "tool" ? toolChoices(form) : form.field === "launcher" ? launchChoices(form.tool).map((def) => def.name) : []
  const chosen = choices.indexOf(form.field === "kind" ? form.kind : form.field === "tool" ? form.tool : form.launcher)
  const pick = (by: number) => setChoice(form, form.field, choices[(chosen + by + choices.length) % choices.length] ?? "")
  const press = () => {
    // A second Enter right after the one that reached the buttons, or a held one, starts nothing.
    if (askOn === "confirm" && Date.now() - buttonsAt < DOUBLE + 200) {
      return
    }
    if (askOn === "confirm") {
      startSpawn(mine, form)
    } else {
      closeAsk()
    }
  }
  if (key.name === "escape") {
    closeAsk()
  } else if (key.name === "tab") {
    move(key.shift ? -1 : 1)
  } else if (key.name === "up" || key.name === "down") {
    const by = key.name === "up" ? -1 : 1
    // In the launcher list the arrows go through it first.
    if (form.field === "launcher" && chosen + by >= 0 && chosen + by < choices.length) {
      pick(by)
    } else {
      move(by)
    }
  } else if (key.name === "left" || key.name === "right") {
    if (form.field === "buttons") {
      askOn = askOn === "cancel" ? "confirm" : "cancel"
    } else if (choices.length > 0) {
      pick(key.name === "left" ? -1 : 1)
    }
  } else if (key.name === "enter" && key.alone) {
    if (form.field === "buttons") {
      press()
    } else {
      form.field = "buttons"
      askOn = "confirm"
      buttonsAt = Date.now()
    }
  } else if (form.field === "buttons" && key.name === "char" && key.text === " ") {
    press()
  } else if (form.field === "name" && key.name === "backspace") {
    form.name = form.name.slice(0, -1)
  } else if (form.field === "name" && (key.name === "char" || key.name === "paste") && !key.ctrl && !key.alt) {
    form.name = (form.name + firstLine(printable(key.text))).slice(0, 40)
  }
  return true
}

/**
 * Start session: the name is checked first, and nothing runs with a bad one. On success the data is
 * read again and the new session is selected once it is there; on failure the CLI's own words go to
 * the message line and the form stays as it was.
 */
function startSpawn(mine: Ask, form: Form) {
  if (form.name && !NAME_RULE.test(form.name)) {
    say(`not started: "${form.name}" is not a ${form.kind ? "task label" : "name"}: lowercase letters, digits and -, up to 20, not - first`)
    form.field = "name"
    return
  }
  const step = spawnStep(form)
  const gone = noFolder(step.cwd)
  if (gone) {
    say(`not started: ${gone}`)
    return
  }
  const before = new Set<string>()
  for (const node of nodes.values()) {
    if (node.session && folderOf(node)?.value === form.folder) {
      before.add(node.value)
    }
  }
  mine.phase = "running"
  // Anchor placement at the pane the dialog names.
  const env = currentPane ? { ...process.env, TMUX_PANE: currentPane } : process.env
  const run = execFile("sunstack", step.args, { cwd: step.cwd, env, maxBuffer: BUFFER }, (error, stdout, stderr) => {
    if (error) {
      mine.phase = "ask"
      const said = firstLine(stderr) || firstLine(stdout) || (run.exitCode === null ? firstLine(error.message) : `sunstack spawn failed (exit ${run.exitCode})`)
      say(said.startsWith("sunstack") ? said : `sunstack: ${said}`)
    } else {
      if (ask === mine) {
        closeAsk()
      }
      say(firstLine(stdout) || "the session started")
      spawnWatch = { folder: form.folder, before, until: Date.now() + 15_000 }
      load()
      // It may take a moment to show in the data.
      setTimeout(() => {
        if (spawnWatch) {
          load()
        }
      }, 2000)
    }
    current?.redraw()
  })
  run.stdin?.end()
  current?.redraw()
}

function openAsk(kind: string, node: Node) {
  const lines: Line[] = []
  const steps: Step[] = []
  const width = 60
  askedAt = Date.now()
  askOn = "cancel"
  // What the pointer was over is behind the dialog now.
  hover = ""
  pressedOn = ""
  if (kind === "resume" && node.session) {
    // `sunstack reopen` starts the session again from its ID. In its own pane while that is at a
    // shell (`--pane`: the CLI checks it again), else in a new pane beside this one.
    const session = node.session
    const id = session.session_id ?? ""
    const previous = session.reach === "lost" || session.reach === "previous"
    const inPane = !previous && livePane(node) !== ""
    const args = previous ? ["reopen", id] : inPane ? ["reopen", id, "--pane", session.pane ?? ""] : ["reopen", id, "--place", "here"]
    // The launcher it ran on, when known: it comes back on the same account or mode.
    if (session.launcher) {
      args.push("--launcher", session.launcher)
    }
    const cwd = node.path
    field(lines, width, "session", node.label)
    field(lines, width, "project", projectOf(node))
    field(lines, width, "folder", shortPath(cwd))
    field(lines, width, "opens in", previous ? `previous location if available: ${session.where || "team home"}` : inPane ? `its own pane ${session.pane ?? ""}${target(session) ? ` (${target(session)})` : ""}, at the shell there` : "a new pane beside the dashboard's pane, in the session's own folder")
    note(lines, "")
    const gone = noFolder(cwd)
    if (gone) {
      warn(lines, `It cannot be resumed from here: ${gone}.`)
    } else {
      field(lines, width, "on confirm", `sunstack ${args.join(" ")}`, accent)
      note(lines, "")
      note(lines, session.launcher ? `It starts the session again, on launcher ${session.launcher}, the one it ran on.` : "It starts the session again, on the launcher Sunstack picks for it.", quiet)
      steps.push({ args, cwd })
    }
    ask = {
      kind,
      title: gone ? `Cannot resume ${node.label}` : `Resume ${node.label}?`,
      lines,
      steps,
      confirm: gone ? "" : "Resume",
      phase: "ask",
      offset: 0,
      subject: node.label,
      ok: 0,
      bad: 0,
      skipped: [],
    }
    resumeWanted = node.session?.session_id ?? ""
  } else if (kind === "attach" && node.session) {
    // A view of a running background session by its job ID, in a new pane beside the dashboard's own.
    const session = node.session
    const cwd = session.cwd || node.path
    const config = local?.background_configs?.[session.session_id ?? ""]
    const args = ["split-window", "-h", "-t", currentPane, "-c", cwd]
    if (config) {
      args.push("-e", `CLAUDE_CONFIG_DIR=${config}`)
    }
    args.push(`claude attach ${quoted(session.job ?? "")}`)
    field(lines, width, "session", node.label)
    field(lines, width, "project", projectOf(node))
    field(lines, width, "folder", shortPath(cwd))
    field(lines, width, "opens in", `a new pane beside pane ${currentPane} (the dashboard's pane), in the session's own folder`)
    note(lines, "")
    const gone = noFolder(cwd)
    if (gone) {
      warn(lines, `It cannot be attached from here: ${gone}.`)
    } else {
      // The folder as the tree shows it: the shell reads ~ the same way.
      field(lines, width, "on confirm", `tmux ${args.map((arg) => (arg === cwd ? shortPath(cwd) : quoted(arg))).join(" ")}`, accent)
      note(lines, "")
      note(lines, "It opens a view of the session, which keeps running in the background.", quiet)
      steps.push({ program: "tmux", args, cwd })
    }
    ask = {
      kind,
      title: gone ? `Cannot attach ${node.label}` : `Attach ${node.label}?`,
      lines,
      steps,
      confirm: gone ? "" : "Attach",
      phase: "ask",
      offset: 0,
      subject: node.label,
      ok: 0,
      bad: 0,
      skipped: [],
    }
  } else if ((kind === "stop" || kind === "remove") && node.session) {
    // Claude Code's own commands for its background sessions, by the job ID, as Attach runs claude.
    const session = node.session
    const cwd = session.cwd || node.path
    const config = local?.background_configs?.[session.session_id ?? ""]
    const program = config ? "env" : "claude"
    const args = config ? [`CLAUDE_CONFIG_DIR=${config}`, "claude"] : []
    args.push(kind === "stop" ? "stop" : "rm", session.job ?? "")
    field(lines, width, "session", node.label)
    field(lines, width, "project", projectOf(node))
    field(lines, width, "job", session.job ?? "")
    note(lines, "")
    const gone = noFolder(cwd)
    if (gone) {
      warn(lines, `It cannot be ${kind === "stop" ? "stopped" : "removed"} from here: ${gone}.`)
    } else {
      field(lines, width, "on confirm", `${program} ${args.map(quoted).join(" ")}`, waiting)
      note(lines, "")
      const said =
        kind === "stop"
          ? "It stops the background session. Its conversation is kept: claude attach resumes it later."
          : "If it is safe, it takes the session off Claude Code's list and deletes its worktree. Its conversation is kept: claude --resume lists it. Where it is not safe, claude says why and nothing is removed."
      for (const part of wrap(said, Math.max(8, width))) {
        note(lines, part, quiet)
      }
      steps.push({ program, args, cwd })
    }
    const verb = kind === "stop" ? "Stop" : "Remove"
    ask = {
      kind,
      title: gone ? `Cannot ${verb.toLowerCase()} ${node.label}` : `${verb} ${node.label}?`,
      lines,
      steps,
      confirm: gone ? "" : verb,
      phase: "ask",
      offset: 0,
      subject: node.label,
      ok: 0,
      bad: 0,
      skipped: [],
    }
  } else if (kind === "detach" && node.session) {
    // The pane runs `claude attach`: closing it ends that view only.
    const session = node.session
    const paneId = session.pane ?? ""
    field(lines, width, "session", node.label)
    field(lines, width, "pane", `${paneId} (attached view of a background session)`)
    field(lines, width, "tmux", session.where ?? "")
    const views = session.views ?? []
    // More than one view: the dialog names the one it closes.
    field(lines, width, "views", views.length > 1 ? `${views.length} attached views: ${views.join(", ")}` : "")
    note(lines, "")
    field(lines, width, "on confirm", `tmux kill-pane -t ${paneId}`, waiting)
    note(lines, "")
    for (const part of wrap(views.length > 1 ? `Only pane ${paneId} closes: ${views.length === 2 ? "the other view" : "the other views"} and the background session keep running.` : "Only this view closes: the background session keeps running.", Math.max(8, width))) {
      note(lines, part, quiet)
    }
    steps.push({ program: "tmux", args: ["kill-pane", "-t", paneId], cwd: session.cwd || node.path, id: session.session_id ?? "", checked: false })
    ask = {
      kind,
      title: `Close the attached view of ${node.label}?`,
      lines,
      steps,
      confirm: "Close view",
      phase: "ask",
      offset: 0,
      subject: node.label,
      ok: 0,
      bad: 0,
      skipped: [],
    }
  } else if (kind === "kill" && node.session) {
    const session = node.session
    const name = killName(session)
    // An agent's session closes from its team's folder, a free session from its own.
    const free = nodes.get(node.parent)?.kind !== "role"
    const cwd = free ? session.cwd || node.path : node.team?.root || session.cwd || node.path
    field(lines, width, "session", name)
    const said = pill(session.status)
    lines.push({ name: "status", value: said.text, nameStyle: { fg: quiet }, style: said.style, flat: false })
    field(lines, width, "doing", session.doing || "nothing recorded")
    field(lines, width, "folder", shortPath(cwd))
    note(lines, "")
    const gone = noFolder(cwd)
    if (gone) {
      warn(lines, `It cannot be killed from here: ${gone}.`)
    } else {
      if (session.status === "busy" || session.status === "waiting" || session.status === "blocked") {
        // Not at rest: say what a kill costs, in the warning color.
        note(lines, `${session.status}: work in progress will be lost`, waiting)
      }
      field(lines, width, "on confirm", `sunstack kill ${name} --yes --expect ${session.session_id}`, waiting)
      note(lines, "")
      note(lines, "Its tmux pane closes at once.", quiet)
      steps.push({ args: ["kill", name, "--yes", "--expect", session.session_id ?? ""], cwd })
    }
    ask = {
      kind,
      title: gone ? `Cannot kill ${node.label}` : `Kill ${node.label}?`,
      lines,
      steps,
      confirm: gone ? "" : "Kill session",
      phase: "ask",
      offset: 0,
      subject: node.label,
      ok: 0,
      bad: 0,
      skipped: [],
    }
  } else if (kind === "clean") {
    const cwd = node.team?.root || node.path
    note(lines, `$ sunstack clean --json   (in ${shortPath(cwd)}: it only lists)`, accent)
    const mine: Ask = {
      kind,
      title: `Clean up ${node.label}?`,
      lines,
      steps,
      confirm: "",
      phase: "loading",
      offset: 0,
      subject: node.label,
      ok: 0,
      bad: 0,
      skipped: [],
    }
    ask = mine
    const gone = noFolder(cwd)
    if (gone) {
      mine.phase = "done"
      mine.title = `Cannot clean up ${node.label}`
      warn(lines, `It cannot run: ${gone}.`)
      return
    }
    planClean(mine, cwd)
  }
}

/** Runs a dialog's commands one after another and adds what each printed. */
function runAsk(mine: Ask, index: number) {
  const step = mine.steps[index]
  if (!step) {
    mine.phase = "done"
    mine.title = resultTitle(mine)
    note(mine.lines, "")
    note(mine.lines, "Done. The data is being read again.", quiet)
    mine.offset = 1_000_000
    load()
    current?.redraw()
    return
  }
  if (mine.kind === "detach" && !step.checked) {
    // The pane may show something else by now: the data is read again, and the pane closes only
    // while it still says the pane is this view.
    afterLoad.push((read) => {
      if (ask !== mine) {
        return
      }
      if (!read) {
        note(mine.lines, `skipped: the data could not be read again, so pane ${step.args[2] ?? ""} was not closed`, waiting)
        mine.skipped.push(step.args[2] ?? "")
        mine.offset = 1_000_000
        runAsk(mine, index + 1)
      } else if (viewsOf(step.id ?? "").includes(step.args[2] ?? "")) {
        step.checked = true
        runAsk(mine, index)
      } else {
        note(mine.lines, `skipped: pane ${step.args[2] ?? ""} no longer shows this session, so nothing was closed`, waiting)
        mine.skipped.push(step.args[2] ?? "")
        mine.offset = 1_000_000
        runAsk(mine, index + 1)
      }
      current?.redraw()
    })
    if (!loading) {
      load()
    }
    return
  }
  const program = step.program ?? "sunstack"
  note(mine.lines, `$ ${program} ${step.args.map(quoted).join(" ")}`, accent)
  mine.offset = 1_000_000
  const gone = noFolder(step.cwd)
  if (gone) {
    // The folder went away after the dialog opened.
    warn(mine.lines, `It cannot run: ${gone}.`)
    mine.bad++
    runAsk(mine, index + 1)
    return
  }
  const run = execFile(
    program,
    step.args,
    { cwd: step.cwd, maxBuffer: BUFFER },
    (error, stdout, stderr) => {
      const printed = `${stdout}${stderr}`
      output(mine.lines, printed)
      if (mine.kind === "clean" && run.exitCode === 4) {
        // The list changed since it was shown: nothing was closed. Ask again with the new list.
        note(mine.lines, "The list changed and nothing was closed. This is the new list.", waiting)
        planClean(mine, step.cwd)
        mine.offset = 1_000_000
        current?.redraw()
        return
      }
      if (error) {
        mine.bad++
        // Its output is printed above: the line says only how it ended.
        note(mine.lines, mine.kind === "resume" ? `sunstack reopen failed (exit ${run.exitCode ?? "?"})` : `exit ${run.exitCode ?? "?"}: ${firstLine(error.message)}`, danger)
        if (mine.kind === "resume") {
          // What the CLI said goes to the message line too.
          // The CLI's own words when it printed any, else its exit code.
          // With no exit code it did not start at all: node's reason is the one there is.
          const said = firstLine(stderr) || firstLine(stdout) || (run.exitCode === null ? firstLine(error.message) : `sunstack reopen failed (exit ${run.exitCode})`)
          say(said.startsWith("sunstack") ? said : `sunstack: ${said}`)
        }
      } else {
        if (mine.kind === "resume") {
          resumeKey = resumeWanted
        }
        mine.ok++
      }
      runAsk(mine, index + 1)
    },
  )
  run.stdin?.end()
  current?.redraw()
}

function confirmAsk() {
  const mine = ask
  if (mine?.form && mine.phase === "ask") {
    startSpawn(mine, mine.form)
    return
  }
  if (!mine || mine.phase !== "ask" || mine.steps.length === 0) {
    return
  }
  mine.phase = "running"
  mine.confirm = ""
  note(mine.lines, "")
  runAsk(mine, 0)
}

function closeAsk() {
  ask = null
  hover = ""
  pressedOn = ""
  current?.redraw()
}

/** The dialog's own keys, before its buttons: the arrows move between them and scroll. */
function askKeys(key: Key) {
  const mine = ask
  if (popupKey(key)) {
    return true
  }
  if (matchesShortcut(key, "ctrl+q")) {
    quit()
    return true
  }
  if (!mine) {
    return false
  }
  if (mine.form) {
    return formKeys(key, mine, mine.form)
  }
  if (mine.kind === "settings" && settingsKeys(key)) {
    return true
  }
  if (mine.kind === "help" && key.name === "char" && key.text === "?") {
    closeAsk()
    return true
  }
  const page = Math.max(1, askRows - 1)
  const two = mine.phase === "ask" && mine.confirm !== ""
  if (key.name === "left" || key.name === "right" || key.name === "tab") {
    // The keys start on Cancel. A yes needs a move to the other button first.
    if (two) {
      askOn = askOn === "cancel" ? "confirm" : "cancel"
    }
  } else if ((key.name === "enter" && key.alone) || (key.name === "char" && key.text === " ")) {
    if (two && askOn === "confirm") {
      confirmAsk()
    } else if (mine.phase !== "loading" && mine.phase !== "running") {
      closeAsk()
    }
  } else if (key.name === "up" || key.name === "down") {
    mine.offset += key.name === "up" ? -1 : 1
  } else if (key.name === "pageup" || key.name === "pagedown") {
    mine.offset += key.name === "pageup" ? -page : page
  } else {
    return false
  }
  return true
}

/** Whether a session's row passes the filter: its name, its role or its folder contains the text. */
function matches(node: Node) {
  const parent = nodes.get(node.parent)
  let folder = parent
  while (folder && folder.kind !== "folder") {
    folder = nodes.get(folder.parent)
  }
  const told = `${node.label}\n${parent?.agent?.id ?? ""}\n${folder?.label ?? ""}`.toLowerCase()
  return told.indexOf(filter.toLowerCase()) >= 0
}

/** The items of `list` that are in `keep`, with their children cut the same way. */
function prune(list: readonly TreeItem[], keep: Set<string>): TreeItem[] {
  const out: TreeItem[] = []
  for (const item of list) {
    if (keep.has(item.value)) {
      out.push(item.children ? { value: item.value, label: item.label, children: prune(item.children, keep) } : item)
    }
  }
  return out
}

/**
 * The tree's rows now: by what is open, or with a filter the sessions that pass it and the rows
 * above them, all open. The rows the user opened and closed are as they were once it is cleared.
 */
function treeRows() {
  if (!filter) {
    return flattenTree(items, expanded)
  }
  const keep = new Set<string>()
  for (const node of nodes.values()) {
    if (node.session && matches(node)) {
      let at: Node | undefined = node
      while (at) {
        keep.add(at.value)
        at = nodes.get(at.parent)
      }
    }
  }
  return flattenTree(prune(items, keep), [...keep])
}

/** The rows of "Active" as they are drawn: those that wait, a gap, then the busy ones. `null` is the gap. */
function activeRows() {
  const rows: (Node | null)[] = []
  let waits = 0
  for (let index = 0; index < active.length; index++) {
    const node = active[index]
    // A pinned session is in "Pinned", not here too.
    if (!node || (filter && !matches(node)) || pinOf(node)) {
      continue
    }
    if (index >= activeNeeds && waits > 0 && rows.length === waits) {
      rows.push(null)
    }
    rows.push(node)
    if (index < activeNeeds) {
      waits++
    }
  }
  return rows
}

/** Sets the filter's text. The selection goes to the first session that passes, when it is on none. */
function setFilter(value: string) {
  filter = value
  shown = treeRows()
  treeOffset = 0
  areaOffset.active = 0
  if (filter && (rowIndex(highlighted) < 0 || !nodes.get(highlighted)?.session)) {
    for (const row of shown) {
      if (nodes.get(row.value)?.session) {
        areaOn = "all"
        setHighlight(row.value)
        break
      }
    }
  }
  reveal = true
}

function setHighlight(value: string) {
  if (value !== highlighted) {
    highlighted = value
    detailOffset = 0
    // A conversation opens at its end again.
    chatBack = 0
  }
  reveal = true
}

function toggle(value: string) {
  if (filter) {
    // A filter shows every row it keeps open: nothing folds until it is cleared.
    return
  }
  expanded = expanded.indexOf(value) < 0 ? [...expanded, value] : expanded.filter((item) => item !== value)
}

function rowIndex(value: string) {
  for (let index = 0; index < shown.length; index++) {
    if (shown[index]?.value === value) {
      return index
    }
  }
  return -1
}

/** What a key does, by name: the footer's hints run the same actions when clicked. */
function act(action: string) {
  if (action.startsWith("act-")) {
    actRow(action.slice(4))
    return
  }
  const at = Math.max(0, rowIndex(highlighted))
  const row = shown[at]
  if (action === "refresh") {
    tasksRound++
    readLaunchers()
    load()
  } else if (action === "quit") {
    quit()
  } else if (action === "tree" || action === "view") {
    current?.focus(action)
  } else if (action === "live") {
    if (current) {
      enterLive(current)
    }
  } else if (action === "leave") {
    leaveLive("")
  } else if (action === "help") {
    openHelp()
  } else if (action === "filter") {
    filtering = true
    current?.focus("tree")
  } else if (action === "locate") {
    const node = nodes.get(highlighted)
    if (node) {
      locate(node)
    }
  } else if (action === "tab") {
    stepTab(1)
  } else if (action === "scroll-up" || action === "scroll-down") {
    scrollView(action === "scroll-up" ? -3 : 3)
  } else if (action === "up" || action === "down") {
    moveCursor(action === "up" ? -1 : 1)
  } else if (!row) {
    return
  } else if (action === "open") {
    if (row.hasChildren && !row.expanded) {
      toggle(row.value)
    } else if (row.hasChildren && shown[at + 1]) {
      setHighlight(shown[at + 1]?.value ?? row.value)
    }
  } else if (action === "close") {
    if (row.hasChildren && row.expanded && !filter) {
      toggle(row.value)
    } else if (row.parent) {
      setHighlight(row.parent)
    }
  } else if (action === "menu") {
    // Enter: a session has several actions, so its menu opens. Any other row folds or unfolds:
    // its one action, if it has one, is on the right click.
    const node = nodes.get(row.value)
    if (node?.session) {
      reveal = true
      openMenu(node, treeRect.x + Math.max(0, shownDepth(row)) * 2 + 4, treeRect.y + at - treeOffset + 1)
    } else if (row.hasChildren) {
      toggle(row.value)
    }
  }
}

function inside(rect: Rect, x: number, y: number) {
  return x >= rect.x && x < rect.x + rect.columns && y >= rect.y && y < rect.y + rect.rows
}

/** The sibling of `value` that the row at `index` is, or is under. */
function siblingAt(index: number, value: string) {
  const parent = nodes.get(value)?.parent ?? ""
  let at = nodes.get(shown[index]?.value ?? "")
  while (at && at.parent !== parent) {
    at = nodes.get(at.parent)
  }
  return at
}

/**
 * The siblings of a folder or role that can be reordered, itself included, by what the order
 * file calls them. It names every one, so the order holds whatever comes and goes later.
 */
function movable(moved: Node) {
  const keys: string[] = []
  for (const value of children.get(moved.parent) ?? []) {
    const node = nodes.get(value)
    if (node && node.kind === moved.kind && !pinned(node)) {
      keys.push(node.sortKey)
    }
  }
  return keys
}

function setOrder(moved: Node, keys: string[]) {
  if (moved.kind === "folder") {
    // The folders with no session are ordered apart: the others keep their places in the file.
    const rest = (order.folders[moved.host.id] ?? []).filter((key) => keys.indexOf(key) < 0)
    order.folders[moved.host.id] = [...keys, ...rest]
  } else {
    order.roles[`${moved.host.id}|${moved.path}`] = keys
  }
}

/** Whether the right side shows a pane's own text, the peek, rather than a tab's lines. */
function peeking() {
  return paneLive() && tabNow(nodes.get(highlighted)) === "overview"
}

/** Scrolls the right side by rows: back through a pane's history, or down a tab's lines. */
function scrollView(rows: number) {
  if (peeking()) {
    const most = Math.max(0, (pane?.history ?? 0) + peekBottom - peekRect.rows)
    paneBack = Math.max(0, Math.min(most, paneBack - rows))
    // The history is read as far back as the peek shows.
    capture()
  } else if (chatShown()) {
    // A conversation is held at its end: rows count up from there.
    chatBack = Math.max(0, chatBack - rows)
  } else {
    detailOffset = Math.max(0, detailOffset + rows)
  }
}

/** Scrolls the peek sideways by columns, as far as the pane is wide. */
function scrollSide(columns: number) {
  const most = Math.max(0, (pane?.width ?? 0) - peekRect.columns)
  paneLeft = Math.max(0, Math.min(most, paneLeft + columns))
}

/**
 * Finds where the dragged folder or role would land for the pointer, among its siblings only:
 * before a sibling above its place, after one below it, and on the current folder right after
 * it. Outside the tree, or over a row that is no sibling, it lands nowhere: a release there
 * cancels. Nothing moves until the release.
 */
function dragRow(x: number, y: number) {
  const dragged = drag ? nodes.get(drag.value) : undefined
  if (!drag || !dragged) {
    return
  }
  drag.over = ""
  drag.keys = []
  const inTree = y >= treeRect.y && y < treeRect.y + treeRect.rows && (dividerAt < 0 || x < dividerAt)
  const index = treeIndex(y - treeRect.y)
  let over = inTree && index < shown.length ? siblingAt(index, dragged.value) : undefined
  let after = !!over && rowIndex(over.value) > rowIndex(dragged.value)
  if (over && pinned(over)) {
    // The current folder stays first: a row dropped on it lands just under it.
    over = undefined
    for (const value of children.get(dragged.parent) ?? []) {
      const next = nodes.get(value)
      if (!over && next && fits(dragged, next)) {
        over = next
      }
    }
    after = false
  }
  if (!over || over.value === dragged.value || !fits(dragged, over)) {
    say(`moving ${dragged.label}: release on a row of its kind to drop, esc to cancel`)
    return
  }
  const keys = movable(dragged).filter((key) => key !== dragged.sortKey)
  keys.splice(keys.indexOf(over.sortKey) + (after ? 1 : 0), 0, dragged.sortKey)
  drag.over = over.value
  drag.after = after
  drag.keys = keys
  say(`moving ${dragged.label}: release to drop it ${after ? "after" : "before"} ${over.label}, esc to cancel`)
}

/** Where a dragged pin would land for the pointer: before or after another pin, or nowhere. */
function dragPin(x: number, y: number) {
  const dragged = drag ? nodes.get(drag.value) : undefined
  if (!drag || !dragged) {
    return
  }
  drag.over = ""
  const rect = areaRects.pinned
  const rows = pinRows()
  const index = rect ? (areaOffset.pinned ?? 0) + y - rect.y : -1
  const over = rect && inside(rect, x, y) ? rows[index] : undefined
  const at = rows.findIndex((node) => node?.value === dragged.value)
  if (!over || over.value === dragged.value || at < 0) {
    say(`moving ${dragged.label}: release on another pin to drop, esc to cancel`)
    return
  }
  drag.over = over.value
  drag.after = index > at
  say(`moving ${dragged.label}: release to drop it ${drag.after ? "after" : "before"} ${over.label}, esc to cancel`)
}

/** The row of "Pinned" the insertion line is under while a pin is dragged: -1 is under the title. */
function pinLine() {
  const first = pinRows().findIndex((node) => node?.value === drag?.over)
  return first < 0 ? -2 : drag?.after ? first : first - 1
}

/** Whether `over` is a place for the dragged row: a sibling of its kind, other than the current folder. */
function fits(dragged: Node, over: Node | undefined) {
  return !!over && over.kind === dragged.kind && over.parent === dragged.parent && !pinned(over)
}

/** Whether a row is a place the dragged row can go: one of its siblings, or a row under one. */
function landing(index: number) {
  const dragged = drag ? nodes.get(drag.value) : undefined
  return !!dragged && fits(dragged, siblingAt(index, dragged.value))
}

/** Moves the highlighted folder or role one place among its siblings: shift+up and shift+down. */
function shiftRow(step: number) {
  const node = nodes.get(highlighted)
  if (!node || (node.kind !== "folder" && node.kind !== "role")) {
    say("only folders and roles can be moved")
    return
  }
  if (pinned(node)) {
    say("the current folder stays first")
    return
  }
  const keys = movable(node)
  const at = keys.indexOf(node.sortKey)
  const to = at + step
  if (at < 0 || to < 0 || to >= keys.length) {
    return
  }
  keys.splice(at, 1)
  keys.splice(to, 0, node.sortKey)
  setOrder(node, keys)
  saveOrder()
  rebuild()
  reveal = true
}

/** Ends a drag. A row lands where the line showed, or with `keep` false stays where it was. */
function endDrag(keep: boolean) {
  const moved = drag?.kind === "pin" ? nodes.get(drag.value) : undefined
  const onto = drag?.kind === "pin" ? nodes.get(drag.over) : undefined
  if (drag && moved && keep && onto) {
    // A pin lands before or after the pin it was released on.
    freshPins()
    const list = order.pins[moved.host.id] ?? []
    const mine = pinOf(moved)
    const rest = list.filter((pin) => pin !== mine)
    const there = pinOf(onto)
    if (mine && there) {
      rest.splice(rest.indexOf(there) + (drag.after ? 1 : 0), 0, mine)
      order.pins[moved.host.id] = rest
      saveOrder(true)
    }
  }
  if (drag?.kind === "pin") {
    say("")
  }
  pressedPin = false
  const dragged = drag?.kind === "row" ? nodes.get(drag.value) : undefined
  if (drag && dragged) {
    if (keep && drag.keys.length > 0) {
      setOrder(dragged, drag.keys)
      saveOrder()
      rebuild()
    }
    say("")
  }
  drag = null
  lineGrab = null
  pressed = null
  pressedOn = ""
}

/** Draws a scrollbar in one column when there is more than fits, and says where it drew it. */
function drawBar(
  frame: Frame,
  name: string,
  x: number,
  y: number,
  rows: number,
  offset: number,
  total: number,
  view: number,
  onLine = false,
) {
  if (total <= view || rows < 2 || view < 1) {
    return noBar
  }
  const size = Math.max(1, Math.min(rows - 1, Math.round((rows * view) / total)))
  const at = Math.max(0, Math.min(rows - size, Math.round(((rows - size) * offset) / (total - view))))
  const held = drag?.kind === "thumb" && drag.value === name
  const fg: Color = held ? accent : hover === `bar:${name}` ? bright : thumb
  for (let row = 0; row < rows; row++) {
    const on = row >= at && row < at + size
    if (onLine) {
      // On a divider: the divider is the track, and its cells are heavy where the thumb is.
      if (on) {
        text(frame, x, y + row, "┃", { fg: held || hover === `bar:${name}` ? fg : hover === "divider" ? bright : thumb })
      }
      continue
    }
    // One thin line: a dim track and a brighter thumb, so it does not read as data.
    text(frame, x, y + row, "│", { fg: on ? fg : track })
  }
  return { x, y, rows, size, at, total, view }
}

/** The first row a scrollbar's thumb shows when the thumb's top is `row` rows down its track. */
function barOffset(bar: Bar, row: number) {
  const room = Math.max(1, bar.rows - bar.size)
  const most = bar.total - bar.view
  return Math.max(0, Math.min(most, Math.round((Math.max(0, Math.min(room, row)) * most) / room)))
}

/** Scrolls the tree or the right side to a first row: what a scrollbar asks for. */
function scrollTo(name: string, offset: number) {
  if (name === "tree") {
    treeOffset = offset
  } else if (name === "side") {
    sideOffset = offset
  } else if (name === "board") {
    boardOffset = offset
  } else if (name === "tasks") {
    tasksOffset = offset
  } else if (peeking()) {
    paneBack = Math.max(0, viewBar.total - viewBar.view - offset)
    capture()
  } else if (chatShown()) {
    chatBack = Math.max(0, viewBar.total - viewBar.view - offset)
  } else {
    detailOffset = offset
  }
}

/** A scrollbar by its name: the tree's, one of the side column's boxes', else the main view's. */
function barOf(name: string) {
  return name === "tree" ? treeBar : name === "side" ? sideBar : name === "board" ? boardBar : name === "tasks" ? tasksBar : viewBar
}

/** What the pointer is over at a cell, as a name: `row:<value>`, `tab:<value>`, `divider`... */
function zoneAt(x: number, y: number) {
  if (ask) {
    for (const spot of askSpots) {
      if (y === askAt && x >= spot.from && x < spot.to) {
        return `ask:${spot.key}`
      }
    }
    // The New session form's choices, and the settings dialog's rows.
    for (const spot of ask.form || ask.kind === "settings" ? formSpots : []) {
      if (y === spot.y && x >= spot.from && x < spot.to) {
        return `form:${spot.key}`
      }
    }
    return ""
  }
  if (menu) {
    if (inside(menuRect, x, y)) {
      const node = nodes.get(menu.value)
      const list = node ? menuItems(node) : []
      const index = menuRows(list)[y - menuRect.y - 1] ?? -1
      return index >= 0 && x > menuRect.x && x < menuRect.x + menuRect.columns - 1 ? `menu:${index}` : ""
    }
    return ""
  }
  if (showing === "activity") {
    const key = inside(rowsRect, x, y) ? (rowLines[rowsTop + y - rowsRect.y] ?? "") : ""
    if (key) {
      return `act:${key}`
    }
    return y === footerAt ? hintAt(x) : ""
  }
  // The header's "need you" button, and its settings button.
  if (y === 0 && x >= needSpot.from && x < needSpot.to) {
    return "need"
  }
  if (y === 0 && x >= settingsSpot.from && x < settingsSpot.to) {
    return "settings"
  }
  const rows = y >= 1 && y < footerAt - 1
  if (treeBar.size > 0 && x === treeBar.x && y >= treeBar.y && y < treeBar.y + treeBar.rows) {
    // On the divider only the thumb is the scrollbar: the rest of the line moves the divider.
    const on = y - treeBar.y
    if (treeBar.x !== dividerAt || (on >= treeBar.at && on < treeBar.at + treeBar.size)) {
      return "bar:tree"
    }
  }
  for (const name of ["side", "board", "tasks"]) {
    const bar = barOf(name)
    if (bar.size > 0 && x === bar.x && y >= bar.y && y < bar.y + bar.rows) {
      return `bar:${name}`
    }
  }
  // A divider is grabbed on its line or one column to either side.
  if (dividerAt >= 0 && rows && Math.abs(x - dividerAt) <= 1) {
    return "divider"
  }
  // The column before the details and the details' own edge: not the column before it, which
  // is the main box's edge and holds its scrollbar.
  if (divider2At >= 0 && rows && x >= divider2At && x <= divider2At + 1) {
    return "divider2"
  }
  if (y === toolAt) {
    for (const spot of toolSpots) {
      if (x >= spot.from && x < spot.to) {
        return `tool:${spot.key}`
      }
    }
  }
  if (y === filterAt && x >= leftRect.x && x < leftRect.x + leftRect.columns) {
    // The filter line: its × at the right end clears it, the rest of it takes the typing.
    return filter && x >= leftRect.x + leftRect.columns - 3 ? "filter:clear" : "filter"
  }
  // The left side's titles and the rows of "Active".
  for (const name of AREAS) {
    if (y === areaTitles[name] && x >= leftRect.x && x < leftRect.x + leftRect.columns) {
      return `title:${name}`
    }
    const rect = areaRects[name]
    if (name !== "all" && rect && inside(rect, x, y)) {
      const index = (areaOffset[name] ?? 0) + y - rect.y
      return (name === "pinned" ? pinRows() : activeRows())[index] ? `${name}:${index}` : ""
    }
  }
  // A tile of the neighbors: all of its box selects its session.
  for (const spot of tileSpots) {
    if (inside(spot.rect, x, y)) {
      return `tile:${spot.value}`
    }
  }
  if (inside(detailRect, x, y) && viewPicks.has(y)) {
    return `pick:${viewPicks.get(y) ?? ""}`
  }
  if (viewBar.size > 0 && x === viewBar.x && y >= viewBar.y && y < viewBar.y + viewBar.rows) {
    return "bar:view"
  }
  if (inside(treeRect, x, y)) {
    const row = shown[treeIndex(y - treeRect.y)]
    const node = row ? nodes.get(row.value) : undefined
    // The flag at a session row's right end pins or unpins it.
    if (row && node?.session && node.host.local && x === treeRect.x + treeRect.columns - 1) {
      return `pinflag:${row.value}`
    }
    return row ? `row:${row.value}` : ""
  }
  if (inside(peekRect, x, y)) {
    return "peek"
  }
  if (y === tabsAt) {
    for (const spot of tabSpots) {
      if (x >= spot.from && x < spot.to) {
        return `tab:${spot.key}`
      }
    }
  }
  return y === footerAt ? hintAt(x) : ""
}

/** The hint of the footer at a column that does something. */
function hintAt(x: number) {
  for (let index = 0; index < hints.length; index++) {
    const one = hints[index]
    if (one && one.action && x >= one.from && x < one.to) {
      // By its place and by what it does: the footer changes with the focus.
      return `hint:${index}:${one.action}`
    }
  }
  return ""
}

/** What a click on a button-like thing does: the press and the release were both on it. */
function clicked(zone: string, frame: Frame) {
  const name = zone.slice(zone.indexOf(":") + 1)
  if (zone.startsWith("hint:")) {
    act(name.slice(name.indexOf(":") + 1))
  } else if (zone === "ask:confirm") {
    confirmAsk()
  } else if (zone.startsWith("ask:")) {
    closeAsk()
  } else if (zone.startsWith("form:")) {
    formClick(name)
  } else if (zone === "need") {
    nextNeed()
  } else if (zone === "settings") {
    openSettings()
  } else if (zone === "peek") {
    enterLive(frame)
  } else if (zone.startsWith("title:")) {
    areaOpen[name] = !areaOpen[name]
    if (!areaOpen[areaOn]) {
      areaOn = "all"
    }
  } else if (zone.startsWith("pinflag:")) {
    // The flag at a session row's right end.
    togglePin(nodes.get(name))
  } else if (zone.startsWith("pick:") || zone.startsWith("tile:")) {
    // A line of a table, or a neighbor's tile: its session is selected and the tree shows it.
    const node = nodes.get(name)
    if (node) {
      // A tile is a swap: the session that was selected takes its slot, and no other tile moves.
      const swap = zone.startsWith("tile:")
      if (swap) {
        tileOrder = tileOrder.map((value) => (value === name ? highlighted : value))
        // The pointer is still on that slot, which shows the former selection now: it is lit at once.
        swapHover = `tile:${highlighted}`
      }
      locate(node)
      if (swap) {
        tileFor = highlighted
      }
    }
  } else if (zone.startsWith("tool:")) {
    // A button of the toolbar in the main box's title row.
    const node = nodes.get(highlighted)
    if (name === "details") {
      togglePanel()
    } else if (name === "type") {
      enterLive(frame)
    } else if (node && (name === "resume" || name === "attach")) {
      openAsk(name, node)
    } else if (node && name === "pin") {
      togglePin(node)
    } else if (node && name === "go") {
      go(node)
    } else if (node && name === "more") {
      let x = 0
      for (const spot of toolSpots) {
        x = spot.key === "more" ? spot.from : x
      }
      openMenu(node, x, toolAt + 1)
    } else if (node && name === "clean") {
      openAsk(name, node)
    } else if (node && name === "spawn") {
      openSpawn(node)
    }
  } else if (zone === "filter:clear") {
    filtering = false
    setFilter("")
  } else if (zone === "filter") {
    filtering = true
    frame.focus("tree")
  }
  frame.redraw()
}

/** A click on a row of the tree: a host, folder, role or Free Sessions row opens or closes. */
function clickRow(value: string) {
  const node = nodes.get(value)
  if (node && !node.session && (children.get(value) ?? []).length > 0) {
    toggle(value)
  }
}

function mouse(key: Key, frame: Frame) {
  const at = key.mouse
  if (!at) {
    return false
  }
  if (showing === "activity" && !ask && !menu) {
    return rowMouse(key, frame)
  }
  if (at.action === "move") {
    // The pointer moved with no button held: only what is under it changes, never the selection.
    const next = zoneAt(at.x, at.y)
    // No button is held now: a press whose release never arrived, outside a dialog, is over.
    const stuck = pressedOn !== ""
    pressedOn = ""
    if (next === hover && !stuck) {
      return false
    }
    hover = next
    if (menu && next.startsWith("menu:")) {
      const node = nodes.get(menu.value)
      const index = Number(next.slice(5))
      if (node && (menuItems(node)[index]?.enabled || menuItems(node)[index]?.why)) {
        menu.index = index
      }
    }
    return true
  }
  if (at.action.startsWith("scroll-")) {
    // The wheel scrolls what is under the pointer and leaves the highlight.
    const ticks = at.action === "scroll-up" ? -1 : 1
    if (ask) {
      ask.offset += ticks * 3
    } else if (menu) {
      return true
    } else if (at.action === "scroll-left" || at.action === "scroll-right") {
      if (inside(peekRect, at.x, at.y)) {
        scrollSide(at.action === "scroll-left" ? -6 : 6)
      }
    } else if (key.shift && inside(peekRect, at.x, at.y)) {
      // Shift and the wheel scroll the peek sideways, for a mouse with one wheel.
      scrollSide(ticks * 6)
    } else if (areaRects.active && inside(areaRects.active, at.x, at.y)) {
      areaOffset.active = Math.max(0, (areaOffset.active ?? 0) + ticks)
    } else if (at.x < dividerAt || dividerAt < 0) {
      treeOffset = wheelOffset(treeOffset, ticks, treeRect.rows, shown.length)
    } else if (inside(sideRect, at.x, at.y)) {
      sideOffset = Math.max(0, sideOffset + ticks * 3)
    } else if (inside(boardRect, at.x, at.y)) {
      boardOffset = Math.max(0, boardOffset + ticks * 3)
    } else if (inside(tasksRect, at.x, at.y)) {
      tasksOffset = Math.max(0, tasksOffset + ticks * 3)
    } else if (inside(detailRect, at.x, at.y)) {
      scrollView(ticks * 3)
    }
    return true
  }
  if (at.action === "drag") {
    hover = ""
    if (lineGrab) {
      if (drag?.kind === "thumb" && at.y === lineGrab.y && at.x !== lineGrab.x) {
        drag = { kind: "divider", value: "tree", over: "", after: false, keys: [], grab: 0 }
      }
      lineGrab = null
    }
    if (drag?.kind === "divider") {
      // A press that moved is a drag: the next press is no double click.
      dividerPressed = 0
      drag.grab = 1
      if (drag.value === "side") {
        divider2To = at.x
      } else {
        dividerTo = at.x
      }
    } else if (drag?.kind === "thumb") {
      const bar = barOf(drag.value)
      scrollTo(drag.value, barOffset(bar, at.y - bar.y - drag.grab))
    } else if (drag?.kind === "row") {
      dragRow(at.x, at.y)
    } else if (drag?.kind === "pin") {
      dragPin(at.x, at.y)
    } else if (pressed && pressedPin && at.y !== pressed.y) {
      drag = { kind: "pin", value: pressed.value, over: "", after: false, keys: [], grab: 0 }
      dragPin(at.x, at.y)
    } else if (pressed && at.y !== pressed.y) {
      // A row drag starts once the pointer has left the row it went down on.
      const node = nodes.get(pressed.value)
      if (node && pinned(node)) {
        say("the current folder stays first")
        pressed = null
      } else if (node && (node.kind === "folder" || node.kind === "role")) {
        drag = { kind: "row", value: node.value, over: "", after: false, keys: [], grab: 0 }
        dragRow(at.x, at.y)
      } else {
        pressed = null
      }
    }
    return true
  }
  if (at.action === "release") {
    if (at.button !== "left") {
      return true
    }
    const zone = zoneAt(at.x, at.y)
    if (drag) {
      endDrag(true)
    } else if (pressedOn && zone === pressedOn) {
      pressedOn = ""
      clicked(zone, frame)
    } else if (pressed && !pressed.twice && zone === `row:${pressed.value}`) {
      clickRow(pressed.value)
    }
    pressed = null
    pressedPin = false
    pressedOn = ""
    hover = swapHover || zone
    swapHover = ""
    return true
  }
  if (at.action !== "press") {
    return false
  }
  const zone = zoneAt(at.x, at.y)
  pressedOn = ""
  if (ask) {
    // The second press of a double click on the menu must not be a yes: the dialog opened
    // under the pointer a moment ago.
    if (at.button === "left" && (zone !== "ask:confirm" || Date.now() - askedAt > DOUBLE + 200)) {
      pressedOn = zone
    }
    return true
  }
  if (menu) {
    // A click on an item runs it. A click anywhere else closes the menu and does nothing else.
    const node = nodes.get(menu.value)
    const item = node && zone.startsWith("menu:") ? menuItems(node)[Number(zone.slice(5))] : undefined
    if (at.button === "left" && item?.enabled) {
      runMenu(item.action, frame)
    } else {
      menu = null
      if (at.button === "left" && item?.why) {
        say(item.why)
      }
    }
    return true
  }
  // A press outside the peek leaves live mode. It may still select a row, but it arms no
  // button: what was under the pointer in live mode is not what is drawn there after it.
  const wasLive = live !== null
  if (live && zone !== "peek") {
    leaveLive("")
  }
  const row = zone.startsWith("row:") ? nodes.get(zone.slice(4)) : undefined
  if (at.button === "right") {
    // The row under the pointer is selected first, then its menu opens there.
    if (row) {
      setHighlight(row.value)
      reveal = false
      if (hasMenu(row)) {
        openMenu(row, at.x, at.y + 1)
      }
    }
    return true
  }
  if (at.button !== "left") {
    return false
  }
  if (zone === "divider2" && tileRect.columns > 0 && Date.now() - dividerPressed < DOUBLE) {
    // A double click on the main box's divider: back to the default width.
    const host = local ? local.host.id || local.host.name : ""
    delete order.main[host]
    saveOrder()
    dividerPressed = 0
    say("the main box is back to its default width")
    return true
  }
  if (zone === "divider" || zone === "divider2") {
    dividerPressed = zone === "divider2" ? Date.now() : 0
    drag = { kind: "divider", value: zone === "divider" ? "tree" : "side", over: "", after: false, keys: [], grab: 0 }
    return true
  }
  if (zone.startsWith("active:") || zone.startsWith("pinned:")) {
    // A row of "Active" or "Pinned": the session is selected and the tree shows it. A second
    // click at once goes to its pane. A press on a pin may start a drag that reorders the pins.
    const pin = zone.startsWith("pinned:")
    const node = (pin ? pinRows() : activeRows())[Number(zone.slice(zone.indexOf(":") + 1))]
    if (node) {
      const now = Date.now()
      const twice = lastClick.value === node.value && now - lastClick.time < DOUBLE
      lastClick = { value: twice ? "" : node.value, time: now }
      locate(node)
      if (twice) {
        go(node)
      }
      if (pin) {
        pressed = { value: node.value, y: at.y, twice: true }
        pressedPin = true
      }
    }
    return true
  }
  if (zone.startsWith("bar:")) {
    // On the thumb: drag it. Above or below it: a page that way.
    const name = zone.slice(4)
    const bar = barOf(name)
    const on = at.y - bar.y
    if (on >= bar.at && on < bar.at + bar.size) {
      drag = { kind: "thumb", value: name, over: "", after: false, keys: [], grab: on - bar.at }
      lineGrab = name === "tree" && bar.x === dividerAt ? { x: at.x, y: at.y } : null
    } else if (name === "tree") {
      const page = Math.max(1, bar.view - 1) * (on < bar.at ? -1 : 1)
      treeOffset = Math.max(0, Math.min(bar.total - bar.view, treeOffset + page))
    } else if (name !== "view") {
      // A box of the side column: each has its own first row.
      const now = name === "side" ? sideOffset : name === "board" ? boardOffset : tasksOffset
      scrollTo(name, Math.max(0, now + Math.max(1, bar.view - 1) * (on < bar.at ? -1 : 1)))
    } else {
      scrollView(Math.max(1, bar.view - 1) * (on < bar.at ? -1 : 1))
    }
    return true
  }
  if (zone.startsWith("hint:") || zone === "peek" || zone.startsWith("title:") || zone.startsWith("pick:") || zone.startsWith("tile:") || zone.startsWith("tool:") || zone.startsWith("filter") || zone.startsWith("pinflag:") || zone === "need" || zone === "settings") {
    // A click in the peek enters live mode, when the button comes up there too.
    pressedOn = wasLive ? "" : zone
    return true
  }
  if (!row) {
    return true
  }
  // A press selects the row at once. What a click does more waits for the release, since the
  // press may be the start of a drag. The second press of a double click opens or closes nothing.
  const now = Date.now()
  const twice = lastClick.value === row.value && now - lastClick.time < DOUBLE
  lastClick = { value: twice ? "" : row.value, time: now }
  setHighlight(row.value)
  areaOn = "all"
  reveal = false
  if (twice && row.session) {
    go(row)
  }
  pressed = { value: row.value, y: at.y, twice }
  return true
}

/** The rows of one of the left side's areas, when it is open: the sessions of "Active", or the tree's rows. */
function areaRows(name: string) {
  if (!areaOpen[name]) {
    return []
  }
  if (name === "all") {
    return shown.map((row) => row.value)
  }
  const values: string[] = []
  for (const node of name === "pinned" ? pinRows() : activeRows()) {
    if (node) {
      values.push(node.value)
    }
  }
  return values
}

/** Moves the selection one row up or down, through "Active" and then the tree. */
function moveCursor(step: number) {
  const rows = areaRows(areaOn)
  const at = rows.indexOf(highlighted)
  let next = at + step
  let area = areaOn
  if (at < 0) {
    next = 0
  }
  while (next < 0 || next >= areaRows(area).length) {
    // Past an end: on to the nearest area that way with a row in it.
    const index = AREAS.indexOf(area) + (next < 0 ? -1 : 1)
    if (index < 0 || index >= AREAS.length) {
      return
    }
    area = AREAS[index] ?? "all"
    next = step < 0 ? areaRows(area).length - 1 : 0
    if (areaRows(area).length === 0) {
      next = step < 0 ? -1 : 0
    }
  }
  areaOn = area
  setHighlight(areaRows(area)[next] ?? highlighted)
}

/** Jumps to the first row of the area before or after the one the keys are in. */
function jumpArea(step: number) {
  for (let index = AREAS.indexOf(areaOn) + step; index >= 0 && index < AREAS.length; index += step) {
    const rows = areaRows(AREAS[index] ?? "")
    if (rows.length > 0) {
      areaOn = AREAS[index] ?? "all"
      setHighlight(rows[0] ?? highlighted)
      return
    }
  }
}

/** The left side's keys, while it has the focus. */
function treeKeys(key: Key) {
  if (filtering) {
    // The filter line takes what is typed. The arrows still move the selection.
    if (key.name === "escape") {
      filtering = false
      setFilter("")
      return true
    }
    if (key.name === "enter") {
      filtering = false
      return true
    }
    if (key.name === "backspace") {
      setFilter(filter.slice(0, -1))
      return true
    }
    if (key.name === "paste" || (key.name === "char" && !key.ctrl && !key.alt)) {
      setFilter(filter + firstLine(printable(key.text)))
      return true
    }
  }
  if ((key.name === "up" || key.name === "down") && key.shift) {
    shiftRow(key.name === "up" ? -1 : 1)
  } else if (key.name === "up" || key.name === "down") {
    moveCursor(key.name === "up" ? -1 : 1)
  } else if (key.name === "char" && (key.text === "{" || key.text === "}")) {
    jumpArea(key.text === "{" ? -1 : 1)
  } else if (key.name === "char" && key.text === "p" && !key.ctrl && !key.alt) {
    togglePin(nodes.get(highlighted))
  } else if (key.name === "char" && key.text === "n" && !key.ctrl && !key.alt) {
    nextNeed()
  } else if (key.name === "char" && key.text === "N" && !key.ctrl && !key.alt) {
    startHere(nodes.get(highlighted))
  } else if (areaOn !== "all" && key.name === "enter" && key.alone) {
    // Enter on a row of a list: the tree shows that session.
    act("locate")
  } else if (areaOn !== "all" && (key.name === "left" || key.name === "right")) {
    return true
  } else if (key.name === "right") {
    act("open")
  } else if (key.name === "left") {
    act("close")
  } else if (key.name === "enter" && key.alone) {
    act("menu")
  } else if (key.name === "escape") {
    // Escape clears the filter, from the list too. With nothing to clear, it closes a popup.
    if (filter) {
      setFilter("")
    } else if (popup) {
      quit()
    }
    say("")
  } else if (key.name === "home" || key.name === "end") {
    areaOn = "all"
    setHighlight(shown[key.name === "home" ? 0 : shown.length - 1]?.value ?? highlighted)
  } else if (key.name === "pageup" || key.name === "pagedown") {
    areaOn = "all"
    const step = Math.max(1, treeRect.rows - 1) * (key.name === "pageup" ? -1 : 1)
    const next = Math.max(0, Math.min(shown.length - 1, rowIndex(highlighted) + step))
    setHighlight(shown[next]?.value ?? highlighted)
  } else if (key.name === "char" && key.text === "-" && !key.ctrl && !key.alt) {
    toggleHidden(nodes.get(highlighted))
  } else if (key.name === "char" && !key.ctrl && !key.alt && "[]{}\\?/,-".indexOf(key.text) < 0) {
    // A letter goes to the next row that starts with it.
    const values = shown.map((row) => row.value)
    const found = typeahead.find(values, (value) => nodes.get(value)?.label ?? value, highlighted, key)
    if (found === null) {
      return false
    }
    areaOn = "all"
    setHighlight(found)
  } else {
    return false
  }
  return true
}

/**
 * The right side's keys, while its text has the focus: they scroll it, and Enter on a pane's
 * peek enters live mode. No key here is sent to a session: only live mode sends anything.
 */
function viewKeys(key: Key, frame: Frame) {
  const page = Math.max(1, detailRows - 1)
  if (key.name === "up" || key.name === "down") {
    scrollView(key.name === "up" ? -1 : 1)
  } else if (key.name === "pageup" || key.name === "pagedown") {
    scrollView(key.name === "pageup" ? -page : page)
  } else if (key.name === "home" || key.name === "end") {
    scrollView(key.name === "home" ? -1_000_000 : 1_000_000)
  } else if (peeking() && (key.name === "left" || key.name === "right")) {
    scrollSide(key.name === "left" ? -8 : 8)
  } else if (key.name === "enter" && key.alone && tabNow(nodes.get(highlighted)) === "overview") {
    enterLive(frame)
  } else {
    return false
  }
  return true
}

/** The keys that work wherever the focus is. */
function globalKeys(key: Key, frame: Frame) {
  if (matchesShortcut(key, "ctrl+r")) {
    act("refresh")
  } else if (matchesShortcut(key, "ctrl+q")) {
    act("quit")
  } else if (key.name === "char" && !key.ctrl && !key.alt && (key.text === "[" || key.text === "]")) {
    stepTab(key.text === "[" ? -1 : 1)
  } else if (key.name === "char" && !key.ctrl && !key.alt && key.text === "\\") {
    togglePanel()
  } else if (key.name === "char" && !key.ctrl && !key.alt && key.text === "?") {
    openHelp()
  } else if (key.name === "char" && !key.ctrl && !key.alt && key.text === ",") {
    openSettings()
  } else if (key.name === "char" && !key.ctrl && !key.alt && key.text === "n") {
    nextNeed()
  } else if (key.name === "char" && !key.ctrl && !key.alt && key.text === "/") {
    // The filter line opens at the top of the left side and takes the typing.
    filtering = true
    frame.focus("tree")
  } else if (key.name === "escape" && !frame.focused.startsWith("tree/")) {
    frame.focus("tree")
  } else {
    return false
  }
  return true
}

/** Reads the tmux prefix keys for a popup: `C-b` is ctrl and b. Others (C-Space, none) do not close it. */
function readPrefix() {
  execFile("tmux", ["show-options", "-g", "prefix"], (error, stdout) => {
    execFile("tmux", ["show-options", "-g", "prefix2"], (failed, more) => {
      const keys: string[] = []
      for (const line of `${error ? "" : stdout}\n${failed ? "" : more}`.split("\n")) {
        const found = /^prefix2? C-([a-z])$/.exec(line.trim())
        if (found) {
          keys.push(found[1] ?? "")
        }
      }
      // No answer from tmux: its default, C-b.
      prefixKeys = error ? ["b"] : keys
    })
  })
}

/** In a popup: the prefix, then F, closes it. The prefix alone is taken; any other key after it is as it is. */
function popupKey(key: Key) {
  if (!popup || key.mouse) {
    return false
  }
  if (prefixArmed && key.name === "char" && key.text === "F" && !key.ctrl && !key.alt) {
    quit()
    return true
  }
  prefixArmed = key.name === "char" && key.ctrl && !key.alt && prefixKeys.includes(key.text.toLowerCase())
  return prefixArmed
}

/** One key or mouse report, from the part that has the focus (`where`) or from the app. */
function handle(where: string, key: Key, frame: Frame) {
  if (key.mouse) {
    return mouse(key, frame)
  }
  if (popupKey(key)) {
    return true
  }
  if (live) {
    if (where === "view") {
      return liveKey(key)
    }
    // The focus is not on the peek any more: no key may go to the pane.
    leaveLive("")
  }
  // A key between two clicks: they are not a double click.
  lastClick.value = ""
  if (filtering && where === "view") {
    // The focus left the left side: what is typed now is not for the filter.
    filtering = false
  }
  if (drag) {
    if (key.name === "escape") {
      endDrag(false)
    }
    return true
  }
  if (menu) {
    return menuKeys(key, frame)
  }
  if (showing === "activity") {
    return rowKeys(key) || ((key.text === "?" || key.text === "," || key.ctrl) && globalKeys(key, frame))
  }
  if (rowsPath && key.name === "backspace" && !filtering) {
    showing = "activity"
    say("")
    return true
  }
  if ((where === "tree" && treeKeys(key)) || (where === "view" && viewKeys(key, frame))) {
    return true
  }
  if (globalKeys(key, frame)) {
    return true
  }
  if (where === "view" && (key.name === "char" || key.name === "paste") && !key.ctrl && !key.alt && chatShown()) {
    // Typed on a conversation: it goes nowhere, and the message line says why.
    say(noPaneWhy(nodes.get(highlighted), "nothing can be typed into it, its conversation is read-only") || "nothing can be typed here: this pane cannot be read")
    return true
  }
  return false
}

/** What no part took: the mouse outside them, and the keys a part passed on. */
function keys(key: Key, frame: Frame) {
  return handle("app", key, frame)
}

/**
 * The host whose title line is held at the top of the tree for a first row: when that row is one
 * of its rows and its own title line is scrolled off. Its index in the shown rows, or -1.
 */
function hostOver(offset: number) {
  if (offset <= 0 || nodes.get(shown[offset]?.value ?? "")?.kind === "host") {
    return -1
  }
  for (let index = offset - 1; index >= 0; index--) {
    if (nodes.get(shown[index]?.value ?? "")?.kind === "host") {
      return index
    }
  }
  return -1
}

/** The shown row at a line of the tree: the first line is the held host title, when there is one. */
function treeIndex(line: number) {
  return line === 0 && stickyHost >= 0 ? stickyHost : treeOffset + line
}

/** The guide lines before each row: a bar where a branch goes on below, a corner at its end. */
/** How deep a row of the tree is drawn: a host is a title line (-1), the rows under it one level up. */
function shownDepth(row: TreeRow) {
  return nodes.get(row.value)?.kind === "host" ? -1 : Math.max(0, row.depth - 1)
}

/**
 * A host's title line, in the style of "Pinned" and "Active": its name in its color, its sessions,
 * for another host the age of its data, a rule, and on this host's line the count columns' heads.
 * A click folds it as a row does.
 */
function drawHostTitle(frame: Frame, rect: Rect, y: number, node: Node, row: TreeRow, base: StyleInput, lit: boolean) {
  const x = text(frame, rect.x, y, row.expanded ? "▾ " : "▸ ", { ...base, fg: lit ? bright : quiet }, rect)
  let after = text(frame, x, y, node.label, { ...base, fg: lit ? bright : accent, bold: true }, rect)
  after = text(frame, after, y, ` (${node.sessions.length - count(node.sessions, CLOSED)})`, { ...base, fg: quiet }, rect)
  if (!node.host.local) {
    after = text(frame, after, y, ` · ${dataAge(node.host.at)}`, { ...base, fg: quiet }, rect)
  }
  const columns = node.host.local ? countColumns(rect) : []
  const end = (columns[0]?.from ?? rect.x + rect.columns) - (columns.length > 0 ? 2 : 0)
  if (end - after - 1 > 0) {
    text(frame, after + 1, y, "─".repeat(end - after - 1), { ...base, fg: faint }, rect)
  }
  for (const column of columns) {
    const label = column.key === "all" ? "all" : statusMark(column.key)
    text(frame, column.to - widthOf(label), y, label, { ...base, fg: column.key === "all" ? quiet : statusColor(column.key), dim: true }, rect)
  }
}

function guides(rows: readonly TreeRow[]) {
  const out: string[] = []
  const open: boolean[] = []
  for (let index = rows.length - 1; index >= 0; index--) {
    const depth = rows[index]?.depth ?? 0
    if (depth < 0) {
      // A host's title line: the guides of the rows under it end there.
      out[index] = ""
      open.length = 0
      continue
    }
    let line = ""
    for (let level = 1; level < depth; level++) {
      line += open[level] ? "│ " : "  "
    }
    if (depth > 0) {
      line += open[depth] ? "├─" : "└─"
    }
    out[index] = line
    open[depth] = true
    for (let level = depth + 1; level < open.length; level++) {
      open[level] = false
    }
  }
  return out
}

/** A column of counts at the tree's right edge: what it counts, and the cells it is drawn in. */
interface Column {
  key: string
  from: number
  to: number
}
// The least room a row's name keeps before a count column is given up.
const NAME_ROOM = 18
// The time column of the two lists: room for "59m" or "47h" and a space before it.
const TIME_COLUMN = 4

/**
 * The count columns for a tree this wide: blocked, waiting, busy and all, each right-aligned with
 * two spaces before it. When the names would get less than `NAME_ROOM`, busy is dropped first,
 * then the total. Blocked and waiting stay: they are what needs a look.
 */
function countColumns(rect: Rect) {
  let most = 0
  for (const node of nodes.values()) {
    if (node.kind === "host") {
      most = Math.max(most, node.sessions.length)
    }
  }
  const digits = Math.max(2, `${most}`.length)
  let keys = ["blocked", "waiting", "busy", "all"]
  const wide = (list: readonly string[]) => {
    let sum = 0
    for (const key of list) {
      sum += 2 + (key === "all" ? Math.max(3, digits) : digits)
    }
    return sum
  }
  if (rect.columns - wide(keys) < NAME_ROOM) {
    keys = ["blocked", "waiting", "all"]
  }
  if (rect.columns - wide(keys) < NAME_ROOM) {
    keys = ["blocked", "waiting"]
  }
  const columns: Column[] = []
  let x = rect.x + rect.columns - wide(keys)
  for (const key of keys) {
    const size = key === "all" ? Math.max(3, digits) : digits
    columns.push({ key, from: x + 2, to: x + 2 + size })
    x += 2 + size
  }
  return columns
}

/** The title of one of the left side's areas: a triangle, its name and its count. A click opens or closes it. */
function drawTitle(frame: Frame, rect: Rect, y: number, name: string, label: string, found: number, fg: Color, end: number, under = false) {
  const zone = `title:${name}`
  // `under`: a dragged pin would land first, so the insertion line is under this title.
  const base: StyleInput = { ...(hover === zone ? { bg: hovered } : {}), underline: under }
  if (hover === zone || under) {
    text(frame, rect.x, y, " ".repeat(rect.columns), { ...base, fg: accent }, rect)
  }
  const x = text(frame, rect.x, y, areaOpen[name] ? "▾ " : "▸ ", { ...base, fg: hover === zone ? bright : quiet }, rect)
  let after = text(frame, x, y, label, { ...base, fg: found > 0 ? fg : quiet, bold: true }, rect)
  after = text(frame, after, y, ` (${found})`, { ...base, fg: quiet }, rect)
  // A thin rule after the name sets the area apart, as far as `end`.
  if (end - after - 1 > 0) {
    text(frame, after + 1, y, "─".repeat(end - after - 1), { ...base, fg: faint }, rect)
  }
}

/** "Active", the list over the tree: a row for each session that waits or is busy, a gap between the two. */
function drawList(frame: Frame, rect: Rect, list: readonly (Node | null)[], name: string) {
  if (list.length === 0) {
    text(frame, rect.x + 2, rect.y, filter ? "none passes the filter" : "nothing is active", { fg: faint }, rect)
    return
  }
  const on = list.findIndex((node) => node?.value === highlighted)
  let offset = Math.max(0, Math.min(areaOffset[name] ?? 0, list.length - rect.rows))
  if (areaOn === name && on >= 0) {
    offset = on < offset ? on : on >= offset + rect.rows ? on - rect.rows + 1 : offset
  }
  areaOffset[name] = offset
  const room = badgeRoom()
  for (let row = 0; row < rect.rows && offset + row < list.length; row++) {
    const node = list[offset + row]
    const session = node?.session
    if (!node || !session) {
      continue
    }
    const y = rect.y + row
    const lit = areaOn === name && node.value === highlighted
    // A pin that is dragged, and the line it would land under.
    const carried = drag?.kind === "pin" && drag.value === node.value
    const landing = drag?.kind === "pin" && drag.over !== "" && offset + row === pinLine()
    // A closed session is dim: its mark, its badge, its name.
    const closed = session.status === CLOSED
    let base: StyleInput = carried
      ? { bg: moving }
      : lit
        ? { bg: treeFocus ? bar : resting }
        : hover === `${name}:${offset + row}`
          ? { bg: hovered }
          : flashing(node.value)
            ? { bg: "#3b2f0b" }
            : {}
    if (base.bg) {
      text(frame, rect.x, y, " ".repeat(rect.columns), base, rect)
    }
    if (landing) {
      base = { ...base, underline: true }
      text(frame, rect.x, y, " ".repeat(rect.columns), { ...base, fg: accent }, rect)
    }
    text(frame, rect.x + 2, y, liveMark(session.status), { ...base, fg: statusColor(session.status), dim: pulsed(session.status) }, rect)
    const badge = badgeOf(session)
    text(frame, rect.x + 4, y, badge.text, { ...base, fg: closed ? faint : badge.color, bold: !closed }, rect)
    const from = rect.x + 4 + room + 1
    // How long: since the session was last active, in a column that is always there. A dash
    // when the data has no time. The data has no time of the status change.
    const active = session.activity?.last_active ?? ""
    const known = active !== "" && !Number.isNaN(Date.parse(active))
    const since = known ? ago(active, node.host.at).replace(" ago", "").replace("just now", "now") : ""
    // Anything that does not fit the column, such as a time the host's own clock cannot place.
    const age = closed ? (session.reach === "lost" ? "Lost" : CLOSED) : since && widthOf(since) <= TIME_COLUMN ? since : "–"
    const end = rect.x + rect.columns - Math.max(TIME_COLUMN, widthOf(age))
    text(frame, rect.x + rect.columns - widthOf(age), y, age, { ...base, fg: lit ? bright : age === "–" || closed ? faint : quiet }, rect)
    // Where it is: its project in its color, then its role, and its host when that is another one.
    const project = projectOf(node)
    const role = nodes.get(node.parent)?.agent?.id ?? ""
    const where = `${project}${role ? ` › ${role}` : ""}${node.host.local ? "" : ` @${node.host.name}`}`
    // The name is the tree row's, cut with an ellipsis. It leaves room for some of the place.
    const space = Math.max(4, end - 1 - from)
    const kept = space >= 26 ? Math.min(widthOf(where), 16) + 2 : 0
    const after = text(frame, from, y, truncate(node.label, space - kept), { ...base, fg: lit ? bright : closed ? faint : plain }, rect)
    if (after + 2 + 4 <= end - 1) {
      const shownWhere = truncate(where, end - 1 - (after + 2))
      text(frame, after + 2, y, shownWhere, { ...base, fg: lit ? plain : quiet }, rect)
      text(frame, after + 2, y, shownWhere.slice(0, Math.min(project.length, shownWhere.length - (shownWhere.endsWith("…") && shownWhere.length <= project.length ? 1 : 0))), { ...base, fg: projectColor(project), bold: true, dim: closed }, rect)
    }
  }
  if (list.length > rect.rows) {
    const more = offset + rect.rows < list.length ? "▼" : "▲"
    text(frame, rect.x, rect.y + rect.rows - 1, more, { fg: quiet }, rect)
  }
}

/**
 * The filter field, always at the top of the left side: an underlined input with a dim
 * placeholder. With a text it says how many sessions pass, and an × at its end clears it.
 */
function drawFilter(frame: Frame, rect: Rect, y: number) {
  let total = 0
  let found = 0
  for (const node of nodes.values()) {
    if (node.session) {
      total++
      found += !filter || matches(node) ? 1 : 0
    }
  }
  const over = hover === "filter" || hover === "filter:clear"
  const line: Color = filtering ? accent : over ? bright : faint
  const tail = filter ? ` ${found} of ${total}` : ""
  const end = rect.x + rect.columns - (filter ? 3 : 0) - widthOf(tail)
  let x = text(frame, rect.x, y, "/ ", { fg: filtering ? accent : quiet, bold: true }, rect)
  const room = Math.max(1, end - x - 1)
  const typed = widthOf(filter) > room ? `…${filter.slice(1 - room)}` : filter
  x = text(frame, x, y, typed, { fg: bright, underline: true }, rect)
  if (filtering) {
    // Where the next letter goes.
    x = text(frame, x, y, " ", { inverse: true }, rect)
  }
  const hint = filter || filtering ? "" : truncate("filter by name, role or folder", Math.max(1, end - x))
  x = text(frame, x, y, hint, { fg: faint, underline: true }, rect)
  if (end > x) {
    text(frame, x, y, " ".repeat(end - x), { fg: line, underline: true }, rect)
  }
  if (filter) {
    text(frame, end, y, tail, { fg: quiet }, rect)
    const zone = hover === "filter:clear"
    text(frame, rect.x + rect.columns - 3, y, " × ", { bg: pressedOn === "filter:clear" ? pushed : zone ? faceOver : face, fg: zone ? bright : plain }, rect)
  }
}

/**
 * The left side, top to bottom: the filter line while there is a filter, then two areas, each
 * under a title that opens and closes it, with one empty row between them. "Active" lists the
 * sessions that wait on the user and the busy ones, as tall as it needs up to a limit. "All
 * sessions" is the tree, with the count columns named in its title row.
 */
function drawLeft(frame: Frame, rect: Rect) {
  let y = rect.y
  areaRects = {}
  areaTitles = {}
  filterAt = y
  drawFilter(frame, rect, y)
  y++
  const list = activeRows()
  let waits = 0
  let found = 0
  for (const node of list) {
    found += node ? 1 : 0
    waits += node && node.session?.status !== "busy" ? 1 : 0
  }
  const limit = Math.max(2, Math.min(12, Math.floor((rect.rows - 6) / 2)))
  // "Pinned", over "Active": there only while a session is pinned.
  // "Pinned" is always there: with nothing pinned it says how to pin.
  const pins = pinRows()
  areaTitles.pinned = y
  drawTitle(frame, rect, y, "pinned", "Pinned", pins.length, accent, rect.x + rect.columns, drag?.kind === "pin" && drag.over !== "" && pinLine() === -1)
  y++
  // The hint is one line where it fits, else two, so "or press p" is never cut off.
  const hint = widthOf(PIN_HINT) <= rect.columns - 2 ? [PIN_HINT] : wrap(PIN_HINT, Math.max(8, rect.columns - 2))
  const kept = areaOpen.pinned ? (pins.length > 0 ? Math.min(pins.length, limit) : hint.length) : 0
  areaRects.pinned = { x: rect.x, y, columns: rect.columns, rows: kept }
  if (kept > 0 && pins.length > 0) {
    drawList(frame, areaRects.pinned, pins, "pinned")
  } else if (kept > 0) {
    for (let line = 0; line < hint.length; line++) {
      text(frame, rect.x + 2, y + line, hint[line] ?? "", { fg: faint }, rect)
    }
  }
  y += kept + 1
  areaTitles.active = y
  drawTitle(frame, rect, y, "active", "Active", found, waits > 0 ? waiting : busy, rect.x + rect.columns)
  y++
  const rows = areaOpen.active ? Math.min(Math.max(1, list.length), limit) : 0
  areaRects.active = { x: rect.x, y, columns: rect.columns, rows }
  if (rows > 0) {
    drawList(frame, areaRects.active, list, "active")
  }
  // One empty row between the two areas.
  y += rows + 1
  // How many rows are hidden, on the left side's last line: none, no line.
  const hiddenRows = hiddenCount.hand + hiddenCount.age
  const bottom = hiddenRows > 0 ? 1 : 0
  if (bottom > 0) {
    const parts = [hiddenCount.hand > 0 ? `${hiddenCount.hand} by hand` : "", hiddenCount.age > 0 ? `${hiddenCount.age} by age` : ""].filter((one) => one)
    // The settings key is always kept: on a narrow side only the counts are cut.
    const key = " · , settings"
    const said = `${hiddenRows} hidden (${parts.join(", ")})${order.settings.showHidden ? ", dimmed" : ""}`
    text(frame, rect.x + 1, rect.y + rect.rows - 1, truncate(said, Math.max(1, rect.columns - 1 - widthOf(key))) + key, { fg: faint }, rect)
  }
  // No title over the tree: each host's row is a title line of its own.
  treeRect = { x: rect.x, y, columns: rect.columns, rows: areaOpen.all ? Math.max(0, rect.y + rect.rows - y - bottom) : 0 }
  areaRects.all = treeRect
  drawTree(frame, treeRect)
  // The tree's scrollbar is on the divider itself. With no divider it has a column of its own.
  const onLine = dividerAt >= 0
  treeBar = drawBar(
    frame,
    "tree",
    onLine ? dividerAt : rect.x + rect.columns + 1,
    treeRect.y,
    treeRect.rows,
    treeOffset,
    shown.length,
    treeRect.rows,
    onLine,
  )
}

/** The width the left side wants: its longest row and the count columns, from 28 to 48 columns. */
function fitted() {
  let longest = 0
  const room = badgeRoom()
  // Every row as if all were open: the width does not change with what is opened, selected or
  // typed in the filter, so the zones right of it stay where they are.
  for (const row of flattenTree(items, [...nodes.keys()])) {
    // What is beside the name counts too: the parent folder, "you are here", another host's data age.
    const node = nodes.get(row.value)
    const here = node?.session && currentPane && node.host.local && node.session.pane === currentPane
    const extra =
      (node?.session ? room + 1 : 0) +
      (node?.note ? widthOf(node.note) + 2 : here ? 13 : node?.kind === "host" && !node.host.local ? widthOf(dataAge(node.host.at)) + 1 : 0)
    longest = Math.max(longest, Math.max(0, shownDepth(row)) * 2 + 2 + widthOf(row.label) + extra)
  }
  const columns = countColumns({ x: 0, y: 0, columns: 200, rows: 1 })
  const counts = 200 - (columns[0]?.from ?? 200) + 2
  // One cell of padding on each side of a row.
  // The hint of an empty "Pinned" counts too, where the cap leaves it room: two cells before it
  // and the empty column before the divider.
  return Math.max(28, Math.min(leftCap, Math.max(longest + counts + 2, widthOf(PIN_HINT) + 3)))
}

function drawTree(frame: Frame, rect: Rect) {
  shown = treeRows()
  const badgeWide = badgeRoom()
  const at = rowIndex(highlighted)
  const revealed = reveal && at >= 0
  if (revealed) {
    treeOffset = scrollIntoView(treeOffset, at, rect.rows, shown.length)
  }
  reveal = false
  treeOffset = Math.max(0, Math.min(treeOffset, shown.length - rect.rows))
  stickyHost = hostOver(treeOffset)
  if (revealed && stickyHost >= 0 && at === treeOffset) {
    // The row the keys moved to must not be under the host's held title: one row up shows it.
    treeOffset--
    stickyHost = hostOver(treeOffset)
  }
  // A host is a title line, and the rows under it start one level up: its folders at the first
  // indent, with no guide coming down from the host.
  const lines = guides(shown.map((row) => ({ ...row, depth: shownDepth(row) })))
  const end = rect.x + rect.columns
  const columns = countColumns(rect)
  // While a row is dragged: the row the insertion line is drawn under, or -1.
  const dragging = drag?.kind === "row"
  let under = -1
  if (drag && dragging && drag.over) {
    const first = rowIndex(drag.over)
    let last = first
    while ((shown[last + 1]?.depth ?? 0) > (shown[first]?.depth ?? 0)) {
      last++
    }
    under = first < 0 ? -1 : drag.after ? last : first - 1
  }
  for (let line = 0; line < rect.rows && treeOffset + line < shown.length; line++) {
    // The first line is the host's title while its rows scroll under it.
    const index = treeIndex(line)
    const row = shown[index]
    const node = row ? nodes.get(row.value) : undefined
    if (!row || !node) {
      continue
    }
    const y = rect.y + line
    const carried = drag?.kind === "row" && drag.value === row.value
    const lit = carried || row.value === highlighted
    const over = !lit && !dragging && (hover === `row:${row.value}` || hover === `pinflag:${row.value}`)
    const changed = !lit && !over && !dragging && flashing(row.value)
    // A row the dragged one cannot go to is dimmed.
    const off = dragging && !carried && !landing(index)
    // The highlight is bright while the tree has the focus and gray while the right side does.
    // The row under the pointer gets a weaker background than either.
    let base: StyleInput = carried
      ? { bg: moving }
      : lit
        ? { bg: treeFocus && areaOn === "all" ? bar : resting }
        : over
          ? { bg: hovered }
          : changed
            ? { bg: "#3b2f0b" }
            : {}
    if (lit || over || changed) {
      text(frame, rect.x, y, " ".repeat(rect.columns), base, rect)
    }
    if (index === under) {
      // The insertion line: the dragged row lands under this row.
      base = { ...base, underline: true }
      text(frame, rect.x, y, " ".repeat(rect.columns), { ...base, fg: accent }, rect)
    }
    text(frame, rect.x, y, lines[index] ?? "", { ...base, fg: faint }, rect)
    if (node.kind === "host") {
      drawHostTitle(frame, rect, y, node, row, base, lit)
      continue
    }
    const x = rect.x + shownDepth(row) * 2
    let look: StyleInput = { ...base, fg: lit ? bright : plain }
    if (node.session) {
      const fg = off ? faint : statusColor(node.session.status)
      // A busy session's mark runs, a waiting or blocked one pulses.
      text(frame, x, y, liveMark(node.session.status), { ...base, fg, dim: pulsed(node.session.status) }, rect)
      // The launcher's badge, in a column of its own before the name.
      const badge = badgeOf(node.session)
      text(frame, x + 2, y, badge.text, { ...base, fg: off ? faint : badge.color, bold: true }, rect)
      if (!lit && (node.session.status === CLOSED || node.hidden)) {
        look = { ...base, fg: faint }
      } else if (!lit && node.session.status === "not seen") {
        look = { ...base, fg: quiet }
      }
    } else {
      const arrow = row.hasChildren ? (row.expanded ? "▾" : "▸") : " "
      text(frame, x, y, arrow, { ...base, fg: row.hasChildren && !off ? (over ? bright : quiet) : faint }, rect)
      if (node.kind === "host") {
        look = { ...base, fg: lit ? bright : accent, bold: true }
      } else if (node.kind === "folder") {
        look = { ...base, fg: bright, bold: true }
      } else if (node.kind === "free" || node.kind === "group") {
        look = { ...base, fg: lit ? bright : quiet, italic: true }
      } else if (node.sessions.length === 0 && !lit) {
        look = { ...base, fg: quiet }
      }
    }
    if (off) {
      look = { ...base, fg: faint }
    }
    // The counts, each in its column: a row's own sessions by status, then all of them. A count
    // of none is left blank. A session row has its mark in the column of its status.
    const first = columns[0]?.from ?? end
    for (const column of columns) {
      let value = ""
      let fg: Color = column.key === "all" ? (lit ? bright : quiet) : statusColor(column.key)
      if (carried) {
        value = column === columns[columns.length - 1] ? "↕" : ""
        fg = bright
      } else if (node.session) {
        // A session's own mark is at the start of its row: a second one here would only be noise.
        value = ""
      } else {
        const found = column.key === "all" ? node.sessions.length - count(node.sessions, CLOSED) : count(node.sessions, column.key)
        value = found > 0 ? `${found}` : ""
        if (motion && column.key === "busy" && found > 0 && row.hasChildren && !row.expanded && !off) {
          // Closed, with a busy session inside: the running mark, dim, in the gap before the count.
          text(frame, column.to - widthOf(value) - 1, y, spinner(), { ...base, fg: busy, dim: true }, rect)
        }
      }
      if (value) {
        text(frame, column.to - widthOf(value), y, value, { ...base, fg: off ? faint : fg }, rect)
      }
    }
    // The name ends two cells before the first column, cut with an ellipsis when it is longer.
    // A session row has no counts, so its name and its tag may run on under the columns.
    // A session row has no counts: its name may run on under the columns, up to its flag.
    const limit = node.session ? end - 2 : first - 2
    const from = node.session ? x + 2 + badgeWide + 1 : x + 2
    // Stale jobs stay discoverable even after the normal age cutoff.
    const updated = node.session?.activity?.last_active
    const stale = node.session?.status === "stale" && updated ? `stale ${ago(updated, node.host.at).replace(" ago", "")}` : ""
    const room = Math.max(1, limit - from - (stale ? widthOf(stale) + 3 : 0))
    const after = text(frame, from, y, truncate(row.label, room), look, rect)
    if (off) {
      continue
    }
    // Beside the name, when there is room: the parent folder where two folders of this host
    // have one name, the one mark of the session the dashboard was opened from, and how old
    // another host's data is.
    let note = ""
    let fg: Color = lit ? bright : quiet
    if (node.note) {
      text(frame, after + 2, y, truncate(node.note, Math.max(1, first - 2 - (after + 2))), { ...base, fg: lit ? plain : quiet }, rect)
      continue
    }
    if (node.session && currentPane && node.host.local && node.session.pane === currentPane && node.session.status !== CLOSED) {
      note = "you are here"
      fg = lit ? bright : accent
    } else if (node.hidden) {
      // Shown while "show hidden rows" is on: why it is hidden.
      note = node.hidden === "hand" ? "◌ hidden" : "◌ hidden by age"
      fg = faint
    } else if (stale) {
      note = stale
    } else if (node.session?.status === CLOSED) {
      note = node.session.reach === "lost" ? "Lost" : CLOSED
      fg = faint
    } else if (node.kind === "host" && !node.host.local) {
      note = dataAge(node.host.at)
    }
    if (note && after + 1 + widthOf(note) <= limit - 2) {
      text(frame, after + 1, y, note, { ...base, fg, dim: !lit }, rect)
    }
    // A session of this host has a flag at the right end of its row: lit while it is pinned, dim
    // under the pointer otherwise. A click on it pins or unpins.
    if (node.session && node.host.local) {
      const flagOn = hover === `pinflag:${row.value}`
      // The pointer on the row, selected or not.
      const pointed = !dragging && (flagOn || hover === `row:${row.value}`)
      if (pinOf(node)) {
        text(frame, end - 1, y, "⚑", { ...base, fg: lit || flagOn ? bright : accent }, rect)
      } else if (pointed) {
        text(frame, end - 1, y, "⚑", { ...base, fg: flagOn ? bright : faint }, rect)
      }
    }
  }
  if (shown.length === 0) {
    text(frame, rect.x + 2, rect.y, filter ? "no session passes the filter" : failure ? "No data." : "Loading…", { fg: faint }, rect)
  }
}

/** Adds one field to the details: its name, then its value wrapped to the card's width. */
function field(lines: Line[], width: number, name: string, value: string, fg: Color = plain) {
  if (!value) {
    return
  }
  const wrapped = wrap(value, Math.max(8, width - LABEL))
  for (let index = 0; index < wrapped.length; index++) {
    lines.push({
      name: index === 0 ? name : "",
      value: wrapped[index] ?? "",
      nameStyle: { fg: quiet },
      style: { fg },
      flat: false,
    })
  }
}

function gap(lines: Line[]) {
  lines.push({ name: "", value: "", nameStyle: {}, style: {}, flat: false })
}

/**
 * The "Launcher" group of a session's details, under a thin title line: its name with its badge,
 * its tool, its command ("built-in" for the plain CLI), the model, and whether it is this host's
 * default. Unknown on another host or when its process cannot be read.
 */
function launcherLines(lines: Line[], width: number, node: Node, session: Session) {
  gap(lines)
  lines.push({
    name: "",
    value: "",
    nameStyle: {},
    style: {},
    flat: true,
    cells: [
      { at: 0, text: "Launcher", style: { fg: quiet, bold: true } },
      { at: 9, text: "─".repeat(Math.max(0, width - 9)), style: { fg: faint } },
    ],
  })
  const name = launcherOf(session)
  if (!name) {
    field(lines, width, "name", "not known", quiet)
    if (session.kind === "background" || session.reach === "background") {
      field(lines, width, "", "started by Claude Code in the background", quiet)
    }
    field(lines, width, "tool", session.tool)
    return
  }
  const badge = badgeOf(session)
  lines.push({
    name: "",
    value: "",
    nameStyle: {},
    style: {},
    flat: true,
    cells: [
      { at: 0, text: "name", style: { fg: quiet } },
      { at: LABEL, text: badge.text, style: { fg: badge.color, bold: true } },
      { at: LABEL + widthOf(badge.text) + 1, text: name, style: { fg: plain } },
    ],
  })
  // What a launcher is, only from this host's own list: another host may define it otherwise.
  const def = node.host.local ? launchDefs.find((one) => one.name === name) : undefined
  const builtIn = node.host.local && !def && name === session.tool
  field(lines, width, "tool", def?.tool ?? session.tool)
  field(lines, width, "command", def ? def.command : builtIn ? "built-in" : "")
  field(lines, width, "model", def?.model ?? "")
  field(lines, width, "default", node.host.local && launchDefaults[def?.tool ?? session.tool] === name ? `here, for ${def?.tool ?? session.tool}` : "")
  if (!node.host.local) {
    field(lines, width, "defined", `on ${node.host.name}`, quiet)
  }
}

/** The details of the highlighted row, as lines for the card. */
function detailLines(node: Node, width: number) {
  const lines: Line[] = []
  const session = node.session
  const here = node.host.local
  if (session) {
    const said = pill(session.status)
    lines.push({ name: "status", value: said.text, nameStyle: { fg: quiet }, style: said.style, flat: false })
    const parent = nodes.get(node.parent)
    field(lines, width, "role", parent?.agent ? parent.agent.id : "none (free session)")
    field(lines, width, "host", here ? `${node.host.name} (this host)` : node.host.name)
    field(lines, width, "folder", shortPath(session.cwd || node.path))
    const pane = session.pane ? ` (${session.pane})` : ""
    field(lines, width, "tmux", session.viewed ? `pane ${session.pane ?? ""} (attached view of a background session)` : `${placeText(session)}${pane}`)
    if ((session.views ?? []).length > 1) {
      field(lines, width, "views", `${(session.views ?? []).length} attached views: ${(session.views ?? []).join(", ")}`)
    }
    const active = session.activity?.last_active ?? ""
    field(lines, width, "last active", active ? `${ago(active, node.host.at)}, ${clock(active)}` : "")
    launcherLines(lines, width, node, session)
    if (!here) {
      gap(lines)
      field(lines, width, "note", opensThere(node) ? "On another host: Go to pane opens its tmux here." : "On another host, with no tmux pane: it cannot be opened from here.", waiting)
    }
    if (session.doing) {
      gap(lines)
      const since = session.doing_at ? ` (${ago(session.doing_at, node.host.at)})` : ""
      field(lines, width, "doing", `${session.doing}${since}`)
    }
    // Beside a live pane the last prompt and reply would say what the pane shows.
    if (session.activity?.last_prompt && !hasLive(node)) {
      gap(lines)
      field(lines, width, "last prompt", session.activity.last_prompt)
    }
    if (session.activity?.last_reply && !hasLive(node)) {
      gap(lines)
      field(lines, width, "last reply", session.activity.last_reply)
    }
  } else if (node.kind === "role" && node.agent) {
    field(lines, width, "role", node.agent.id)
    field(lines, width, "team", node.team?.name ?? "")
    field(lines, width, "folder", shortPath(node.path))
    field(lines, width, "pending", `${node.agent.pending ?? 0} messages`)
    field(lines, width, "sessions", counts(node.sessions))
    if (node.agent.duty) {
      gap(lines)
      field(lines, width, "duty", node.agent.duty)
    }
  } else if (node.kind === "group") {
    field(lines, width, "group", "folders of this host with no session")
    field(lines, width, "folders", `${(children.get(node.value) ?? []).length}`)
  } else if (node.kind === "host") {
    field(lines, width, "host", here ? `${node.host.name} (this host)` : `${node.host.name} (another host)`)
    field(lines, width, "data", `${ago(node.host.at, new Date(Date.now()).toISOString())}, ${clock(node.host.at)}`)
    field(lines, width, "folders", `${(children.get(node.value) ?? []).length}`)
    field(lines, width, "sessions", counts(node.sessions))
    if (!here) {
      gap(lines)
      field(lines, width, "note", "Its sessions can be read here, not opened.", waiting)
    }
  } else {
    if (node.kind === "free") {
      field(lines, width, "level", "sessions with no role in this folder")
    }
    field(lines, width, "folder", shortPath(node.path))
    field(lines, width, "team", node.team?.name ?? (node.kind === "folder" ? "none" : ""))
    if (node.kind === "folder") {
      field(lines, width, "current", node.current ? "yes: the dashboard was opened from here" : "")
      field(lines, width, "roles", `${node.team?.agents?.length ?? 0}`)
    }
    field(lines, width, "sessions", counts(node.sessions))
  }
  return lines
}

/** Draws lines from `detailOffset` and remembers their count, for the scroll and its marks. */
function drawLine(frame: Frame, rect: Rect, y: number, line: Line, side: boolean) {
  if (line.pick && !side) {
    // A line that selects a session: lit under the pointer, and remembered for the click.
    viewPicks.set(y, line.pick)
    if (hover === `pick:${line.pick}`) {
      text(frame, rect.x, y, " ".repeat(rect.columns), { bg: hovered }, rect)
    }
  }
  const base: StyleInput = line.pick && !side && hover === `pick:${line.pick}` ? { bg: hovered } : {}
  if (line.cells) {
    for (const cell of line.cells) {
      text(frame, rect.x + cell.at, y, cell.text, { ...base, ...cell.style }, rect)
    }
  } else if (line.flat) {
    text(frame, rect.x, y, line.value, line.style, rect)
  } else {
    text(frame, rect.x, y, line.name, line.nameStyle, rect)
    text(frame, rect.x + LABEL, y, line.value, line.style, rect)
  }
}

/** Draws lines from the scroll position of the main view, or with `side` of the side panel. */
function drawText(frame: Frame, rect: Rect, lines: readonly Line[], side = false) {
  let offset = side ? sideOffset : detailOffset
  offset = Math.max(0, Math.min(offset, lines.length - rect.rows))
  if (side) {
    sideOffset = offset
  } else {
    detailRows = rect.rows
    detailTotal = lines.length
    detailOffset = offset
  }
  for (let row = 0; row < rect.rows && offset + row < lines.length; row++) {
    const line = lines[offset + row]
    if (line) {
      drawLine(frame, rect, rect.y + row, line, side)
    }
  }
}

/** A column's text, cut or padded to its width. */
function cellText(value: string, width: number) {
  return truncate(value, Math.max(1, width)).padEnd(Math.max(1, width))
}

/**
 * The sessions under a row as a table: name, role, status, what each is doing, and when it was
 * last active. A click on a row selects that session in the tree.
 */
function sessionTable(lines: Line[], width: number, under: Node) {
  const rows: Node[] = []
  for (const node of nodes.values()) {
    if (node.session && node.value.startsWith(`${under.value}|`)) {
      rows.push(node)
    }
  }
  if (rows.length === 0) {
    note(lines, under.kind === "role" ? "No session works as this role now." : "No sessions here.", quiet)
    return
  }
  const name = Math.max(10, Math.min(24, Math.floor(width * 0.24)))
  // Under a role every row would say that role.
  const role = width >= 70 && under.kind !== "role" ? 15 : 0
  const status = 10
  const last = 9
  const doing = Math.max(0, width - name - role - status - last - 4)
  const at = [0, name + 1, name + 1 + (role ? role + 1 : 0), name + 1 + (role ? role + 1 : 0) + status + 1]
  const head: StyleInput = { fg: quiet, underline: true }
  const cells = [
    { at: at[0] ?? 0, text: cellText("session", name), style: head },
    { at: at[2] ?? 0, text: cellText("status", status), style: head },
    { at: at[3] ?? 0, text: cellText("doing", doing), style: head },
    { at: (at[3] ?? 0) + doing + 1, text: cellText("active", last), style: head },
  ]
  if (role) {
    cells.push({ at: at[1] ?? 0, text: cellText("role", role), style: head })
  }
  lines.push({ name: "", value: "", nameStyle: {}, style: {}, flat: true, cells })
  for (const node of rows) {
    const session = node.session
    if (!session) {
      continue
    }
    const active = session.activity?.last_active ?? ""
    const row = [
      { at: at[0] ?? 0, text: cellText(node.label, name), style: { fg: bright } },
      { at: at[2] ?? 0, text: pill(session.status).text, style: pill(session.status).style },
      { at: at[3] ?? 0, text: cellText(session.doing || "", doing), style: { fg: plain } },
      { at: (at[3] ?? 0) + doing + 1, text: cellText(active ? ago(active, node.host.at) : "", last), style: { fg: quiet } },
    ]
    if (role) {
      const parent = nodes.get(node.parent)
      row.push({ at: at[1] ?? 0, text: cellText(parent?.agent ? parent.agent.id : "free", role), style: { fg: plain } })
    }
    lines.push({ name: "", value: "", nameStyle: {}, style: {}, flat: true, cells: row, pick: node.value })
  }
}

/**
 * The main view of a role, folder, host or group: with `fields` its details first, then its
 * sessions as a table, then the board of a role or of a team's folder as Markdown. All of it
 * scrolls as one.
 */
function drawMain(frame: Frame, rect: Rect, node: Node, fields: boolean) {
  const lines: Line[] = fields ? detailLines(node, rect.columns) : []
  if (fields) {
    gap(lines)
  }
  note(lines, "Sessions", bright)
  sessionTable(lines, rect.columns, node)
  let laid: ReturnType<ReturnType<typeof createMarkdown>["lines"]> = []
  if (node.kind === "role" || (node.kind === "folder" && node.team)) {
    gap(lines)
    const path = boardPath(node)
    note(lines, `Board   ${shortPath(path)}`, bright)
    if (!node.host.local) {
      note(lines, `The board is a file on ${node.host.name}: it cannot be read from here.`, waiting)
    } else {
      const found = doc(path)
      if (found.state === "ready") {
        laid = boardLines(frame, found.text, rect.columns)
      } else {
        const state =
          found.state === "loading"
            ? "Reading the board…"
            : found.state === "missing"
              ? "There is no board file here."
              : `The board could not be read: ${found.text}`
        note(lines, state, found.state === "loading" ? quiet : waiting)
      }
    }
  }
  detailRows = rect.rows
  detailTotal = lines.length + laid.length
  detailOffset = Math.max(0, Math.min(detailOffset, detailTotal - rect.rows))
  for (let row = 0; row < rect.rows && detailOffset + row < lines.length; row++) {
    const line = lines[detailOffset + row]
    if (line) {
      drawLine(frame, rect, rect.y + row, line, false)
    }
  }
  const from = Math.max(0, lines.length - detailOffset)
  if (laid.length > 0 && from < rect.rows) {
    drawLines(frame, { x: rect.x, y: rect.y + from, columns: rect.columns, rows: rect.rows - from }, laid, Math.max(0, detailOffset - lines.length))
  }
}

/** Text of a board outside its code, with every link's address taken out: `[text](#)` and `[address](#)`. */
function unlinked(part: string) {
  let out = ""
  let at = 0
  for (let label = part.indexOf("](", at); label >= 0; label = part.indexOf("](", at)) {
    const end = part.indexOf(")", label + 2)
    if (end < 0) {
      break
    }
    out += `${part.slice(at, label)}](#)`
    at = end + 1
  }
  out += part.slice(at)
  let done = ""
  at = 0
  for (let open = out.indexOf("<", at); open >= 0; open = out.indexOf("<", at)) {
    const close = out.indexOf(">", open + 1)
    if (close < 0) {
      break
    }
    const address = out.slice(open + 1, close)
    done += /^[a-z][a-z0-9+.-]*:[^\s<>]+$/i.test(address) ? `${out.slice(at, open)}[${address}](#)` : out.slice(at, close + 1)
    at = close + 1
  }
  return done + out.slice(at)
}

/**
 * A board's Markdown as rows for a width. A link shows as its text alone, underlined. Its
 * address is taken out before the layout, since the library would write it as a link escape
 * (OSC 8), which a tmux popup shows as raw text, and print it again after the text.
 */
function boardLines(frame: Frame, source: string, columns: number) {
  markdown ??= createMarkdown(frame.styles, frame.theme)
  const lines: string[] = []
  let fenced = false
  for (const line of source.split("\n")) {
    if (line.trimStart().startsWith("```") || line.trimStart().startsWith("~~~")) {
      fenced = !fenced
      lines.push(line)
    } else if (fenced) {
      lines.push(line)
    } else {
      // Every second part is inside backticks: code, which stays as it is.
      const parts = line.split("`")
      for (let index = 0; index < parts.length; index += 2) {
        parts[index] = unlinked(parts[index] ?? "")
      }
      lines.push(parts.join("`"))
    }
  }
  return markdown.lines(lines.join("\n"), columns)
}

/**
 * The open tasks `sunstack tasks` printed for a team: empty while it is read, when it failed and
 * when it says there are none. What was sent to other hosts is listed after them and is not the team's.
 */
function openTasks(path: string) {
  const found = doc(`tasks:${path}`)
  const own = found.state === "ready" ? (found.text.split("\nSent to other hosts")[0] ?? "").trim() : ""
  return own.startsWith("no open tasks") ? "" : own
}

/**
 * The side column of the wide layout. With `open` the details come first, as tall as what they
 * say. Under them, for a session with a role, the board of the role and the open tasks of its
 * team: each as tall as its content, and the last one takes the rest of the column. Each box
 * scrolls on its own.
 */
function drawSide(frame: Frame, rect: Rect, open: boolean) {
  const node = nodes.get(highlighted)
  const owner = boardOwner(node)
  const tasks = owner ? openTasks(owner.path) : ""
  const taskLines: Line[] = []
  if (tasks) {
    wrapped(taskLines, rect.columns - 4, tasks)
  }
  const edge = rect.x + rect.columns - 1
  let y = rect.y
  let left = rect.rows
  if (open) {
    const lines = node ? detailLines(node, rect.columns - 4) : []
    sideLines = lines.length
    // Each box under the details keeps six rows.
    const rows = Math.max(3, Math.min(lines.length + 2, left - ((owner ? 1 : 0) + (tasks ? 1 : 0)) * 6))
    sideRect = { x: rect.x, y, columns: rect.columns, rows }
    const inner = drawArea(frame, sideRect, "Details", faint, false, [])
    drawText(frame, inner, lines, true)
    sideBar = drawBar(frame, "side", edge, inner.y, inner.rows, sideOffset, lines.length, inner.rows)
    y += rows
    left -= rows
  }
  if (owner && left >= 4) {
    const found = doc(boardPath(owner))
    const laid = found.state === "ready" ? boardLines(frame, found.text, rect.columns - 4) : []
    // With both, the tasks keep the rows they need, up to half of what is left, and the board
    // has the rest, up to its own length.
    const rows = tasks ? Math.max(4, Math.min(laid.length + 2, left - Math.min(taskLines.length + 2, Math.floor(left / 2)))) : left
    boardRect = { x: rect.x, y, columns: rect.columns, rows }
    const inner = drawArea(frame, boardRect, `Board · ${owner.label}`, faint, false, [])
    if (found.state === "ready") {
      boardOffset = Math.max(0, Math.min(boardOffset, laid.length - inner.rows))
      drawLines(frame, inner, laid, boardOffset)
      boardBar = drawBar(frame, "board", edge, inner.y, inner.rows, boardOffset, laid.length, inner.rows)
    } else {
      const state = found.state === "loading" ? "Reading the board…" : found.state === "missing" ? "There is no board file here." : `The board could not be read: ${found.text}`
      text(frame, inner.x, inner.y, truncate(state, inner.columns), { fg: found.state === "loading" ? quiet : waiting }, inner)
    }
    y += rows
    left -= rows
  }
  if (tasks && left >= 4) {
    tasksRect = { x: rect.x, y, columns: rect.columns, rows: left }
    const inner = drawArea(frame, tasksRect, "Tasks", faint, false, [])
    const lines = taskLines
    tasksOffset = Math.max(0, Math.min(tasksOffset, lines.length - inner.rows))
    for (let row = 0; row < inner.rows && tasksOffset + row < lines.length; row++) {
      const line = lines[tasksOffset + row]
      if (line) {
        drawLine(frame, inner, inner.y + row, line, true)
      }
    }
    tasksBar = drawBar(frame, "tasks", edge, inner.y, inner.rows, tasksOffset, lines.length, inner.rows)
  }
}

/**
 * The sessions a tile may show for the highlighted row: the others of its folder on this host,
 * with a pane or not, then those of "Active", those of one project together. The highlighted
 * session is never one of them.
 */
function neighbors(node: Node | undefined) {
  const list: Node[] = []
  const seen = new Set<string>([node?.value ?? ""])
  let folder = node
  while (folder && folder.kind !== "folder") {
    folder = nodes.get(folder.parent)
  }
  // A session with no pane has a tile too: its conversation.
  const add = (one: Node) => {
    if (one.session && one.host.local && !seen.has(one.value)) {
      seen.add(one.value)
      list.push(one)
    }
  }
  // The pinned sessions come first.
  for (const one of pinRows()) {
    if (one) {
      add(one)
    }
  }
  const pinnedCount = list.length
  if (folder) {
    for (const one of nodes.values()) {
      if (one.value.startsWith(`${folder.value}|`)) {
        add(one)
      }
    }
  }
  for (const one of active) {
    add(nodes.get(one.value) ?? one)
  }
  // The sessions of one project sit together, the projects in the order they first come.
  const groups: string[] = []
  const rest = list.slice(pinnedCount)
  for (const one of rest) {
    const group = folderOf(one)?.value ?? ""
    if (groups.indexOf(group) < 0) {
      groups.push(group)
    }
  }
  const grouped: Node[] = list.slice(0, pinnedCount)
  for (const group of groups) {
    for (const one of rest) {
      if ((folderOf(one)?.value ?? "") === group) {
        grouped.push(one)
      }
    }
  }
  return grouped
}

/**
 * The neighbors, in the columns the boxes leave: read-only copies of other sessions' panes, a
 * tile each, under a title line. The width is split into columns of at least 60 and the height
 * into rows of at least 20, and as many tiles as fit are drawn. A tile shows the end of its pane
 * from the left, cut to the tile. A click on one selects its session.
 */
function drawTiles(frame: Frame, rect: Rect, candidates: readonly Node[]) {
  // The grid comes from the area's size only: columns of at least 60, rows of at least 20.
  const across = Math.max(1, Math.floor((rect.columns + 1) / 61))
  const down = Math.max(1, Math.floor(rect.rows / 20))
  const room = across * down
  // The slots keep their sessions until the selection changes from outside the tiles. A session
  // that is gone leaves its slot to the next candidate not shown, or empty when there is none, so
  // no later tile moves. A change in the number of slots adds or drops at the end.
  const kept = tileFor === highlighted ? tileOrder.slice(0, room) : []
  tileFor = highlighted
  const shown = (value: string) => {
    const one = nodes.get(value)
    return one !== undefined && value !== highlighted && !!one.session && one.host.local
  }
  const rest = candidates.filter((one) => !kept.includes(one.value))
  const slots: string[] = []
  for (const value of kept) {
    slots.push(shown(value) && !slots.includes(value) ? value : (rest.shift()?.value ?? ""))
  }
  while (slots.length < room && rest.length > 0) {
    slots.push(rest.shift()?.value ?? "")
  }
  tileOrder = slots
  const list = slots.map((value) => nodes.get(value))
  const count = slots.filter((value) => value !== "").length
  const all = count + rest.length
  if (count === 0) {
    return
  }
  // The title is on the row over the boxes, so the tiles line up with the other boxes.
  const title = text(frame, rect.x, rect.y - 1, "Neighbors", { fg: quiet, bold: true })
  const told = text(frame, title, rect.y - 1, ` (${count}${count < all ? ` of ${all}` : ""})  a click selects one`, { fg: quiet })
  text(frame, told + 1, rect.y - 1, "─".repeat(Math.max(0, rect.x + rect.columns - told - 1)), { fg: faint })
  const wide = Math.floor((rect.columns + 1) / across) - 1
  const high = Math.floor(rect.rows / down)
  for (let index = 0; index < room; index++) {
    const x = rect.x + (index % across) * (wide + 1)
    const y = rect.y + Math.floor(index / across) * high
    tileBoxes.push({ x, y, columns: index % across === across - 1 ? rect.x + rect.columns - x : wide, rows: Math.floor(index / across) === down - 1 ? rect.y + rect.rows - y : high })
  }
  for (let index = 0; index < slots.length; index++) {
    // The last column and the last line take what is left, so the edges line up.
    const line = Math.floor(index / across)
    const place = index % across
    const x = rect.x + place * (wide + 1)
    const y = rect.y + line * high
    const box = {
      x,
      y,
      columns: place === across - 1 ? rect.x + rect.columns - x : wide,
      rows: line === down - 1 ? rect.y + rect.rows - y : high,
    }
    const node = list[index]
    const session = node?.session
    if (!node || !session) {
      // An empty slot: a dim box, so the tiles after it stay where they are.
      drawArea(frame, box, "", resting, false, [])
      continue
    }
    // The title of the main pane's box: the mark, the launcher's badge, where it is (project,
    // role, name), then the status. The project is in its color.
    const zone = `tile:${node.value}`
    const mark = liveMark(session.status)
    const badge = badgeOf(session)
    const lead = `${mark} ${badge.text} `
    // A session with no pane: a dim mark after the status says so, and the tile has its conversation.
    const bare = !session.pane ? " · no pane" : ""
    const spot = placeTitle(node, Math.max(4, box.columns - 9 - widthOf(lead) - widthOf(session.status) - widthOf(bare)))
    const said = `${lead}${spot.text} · ${session.status}`
    const inner = drawArea(frame, box, `${said}${bare}`, pressedOn === zone ? accent : hover === zone ? bright : faint, false, [])
    text(frame, box.x + 2 + widthOf(mark) + 1, box.y, badge.text, { fg: badge.color, bold: true }, box)
    text(frame, box.x + 2 + widthOf(lead) + spot.from, box.y, spot.text.slice(spot.from, spot.from + spot.wide), { fg: projectColor(spot.project), bold: true }, box)
    text(frame, box.x + 2 + widthOf(`${lead}${spot.text} · `), box.y, session.status, { fg: statusColor(session.status), bold: true }, box)
    if (bare) {
      text(frame, box.x + 2 + widthOf(said), box.y, bare, { fg: quiet }, { x: box.x, y: box.y, columns: box.columns - 2, rows: 1 })
    }
    const tile = tiles.get(node.value)
    const chat = !session.pane ? chatLines(turnsFor(node).turns, inner.columns) : []
    if (chat.length > 0) {
      // No pane: the end of its conversation.
      const from = Math.max(0, chat.length - inner.rows)
      for (let row = 0; from + row < chat.length; row++) {
        const line = chat[from + row]
        if (line) {
          drawLine(frame, inner, inner.y + row, line, false)
        }
      }
    } else if (!session.pane) {
      // No pane and no conversation either: one dim line.
      text(frame, inner.x, inner.y, truncate("no conversation recorded", inner.columns), { fg: faint }, inner)
    } else if (!tile || tile.gone || tile.rows.length === 0) {
      // A pane that tmux no longer has: one dim line, until a data refresh gives the slot to another.
      text(frame, inner.x, inner.y, truncate(tile?.gone ? "pane closed" : "reading the pane…", inner.columns), { fg: tile?.gone ? faint : quiet }, inner)
    } else {
      let bottom = tile.rows.length
      while (bottom > 1 && blank(tile.rows[bottom - 1])) {
        bottom--
      }
      const from = Math.max(0, bottom - inner.rows)
      for (let row = 0; from + row < bottom; row++) {
        drawSpans(frame, inner, inner.y + row, tile.rows[from + row] ?? [], 0, false)
      }
    }
    tileSpots.push({ value: node.value, rect: box })
  }
}

/** Adds text as it is, wrapped to the width with each line's indent kept. */
function wrapped(lines: Line[], width: number, raw: string) {
  for (const whole of raw.split("\n")) {
    const line = printable(whole).trimEnd()
    const indent = line.slice(0, line.length - line.trimStart().length)
    const parts = line.trim() ? wrap(line.trim(), Math.max(8, width - indent.length)) : [""]
    for (const part of parts) {
      note(lines, `${indent}${part}`)
    }
  }
}

/** The text of `value` from column `skip` on: for a row scrolled sideways. */
function fromColumn(value: string, skip: number) {
  let column = 0
  let at = 0
  while (at < value.length && column < skip) {
    const point = value.codePointAt(at) ?? 0
    const one = String.fromCodePoint(point)
    column += widthOf(one)
    at += one.length
  }
  // A wide character cut in half leaves a space where its right half was.
  return (column > skip ? " " : "") + value.slice(at)
}

/** Draws one row of a pane from column `left`, with a mark at an edge the row goes on past: a tile has no marks. */
function drawSpans(frame: Frame, rect: Rect, y: number, row: readonly Span[], left: number, marks = true) {
  let column = 0
  for (const span of row) {
    const wide = widthOf(span.text)
    if (column + wide > left && column - left < rect.columns) {
      const value = column < left ? fromColumn(span.text, left - column) : span.text
      text(frame, rect.x + Math.max(0, column - left), y, value, span.style, rect)
    }
    column += wide
  }
  if (marks && left > 0 && column > 0) {
    text(frame, rect.x, y, "‹", { fg: accent, bold: true }, rect)
  }
  if (marks && column - left > rect.columns) {
    text(frame, rect.x + rect.columns - 1, y, "›", { fg: accent, bold: true }, rect)
  }
}

/** The character a pane's row shows at a column, for the cursor drawn over it. */
function charAt(row: readonly Span[] | undefined, column: number) {
  let at = 0
  for (const span of row ?? []) {
    for (const one of span.text) {
      const wide = widthOf(one)
      if (column >= at && column < at + wide) {
        return one
      }
      at += wide
    }
  }
  return " "
}

/**
 * The peek: the pane's own rows with their colors, not wrapped again. It shows the end of the
 * pane, as far down as the cursor or the last row with text. A pane wider than the peek is cut
 * at the right edge with a mark and scrolls sideways. `edge` is the column of its scrollbar.
 */
function drawPeek(frame: Frame, rect: Rect, edge: number) {
  const now = pane
  if (!now) {
    return
  }
  const rows = now.rows
  const height = now.height || rows.length
  // The rows read are some history, then the pane's screen.
  const top = Math.max(0, rows.length - height)
  const cursorRow = now.cursorY >= 0 ? top + now.cursorY : -1
  let bottom = rows.length
  while (bottom > Math.max(top + 1, cursorRow + 1) && blank(rows[bottom - 1])) {
    bottom--
  }
  peekBottom = bottom - top
  const total = now.history + peekBottom
  paneBack = Math.max(0, Math.min(paneBack, total - rect.rows))
  // A session that closed at a shell: its pane's screen as it is now, with no history over it,
  // which would show the program that has exited. Scrolling back still reaches the history.
  const closedShell = nodes.get(now.value)?.session?.status === CLOSED && paneBack === 0
  const from = Math.max(closedShell ? top : 0, bottom - rect.rows - paneBack)
  let widest = now.width
  if (widest === 0) {
    for (const row of rows) {
      widest = Math.max(widest, widthOfRow(row))
    }
  }
  if (live && now.cursorX >= 0) {
    // In live mode the view follows the cursor's column.
    if (now.cursorX < paneLeft) {
      paneLeft = now.cursorX
    } else if (now.cursorX >= paneLeft + rect.columns) {
      paneLeft = now.cursorX - rect.columns + 1
    }
  }
  paneLeft = Math.max(0, Math.min(paneLeft, widest - rect.columns))
  detailRows = rect.rows
  for (let line = 0; line < rect.rows && from + line < bottom; line++) {
    drawSpans(frame, rect, rect.y + line, rows[from + line] ?? [], paneLeft)
  }
  // The pane's cursor: the terminal's own in live mode, a reversed cell otherwise.
  const x = rect.x + now.cursorX - paneLeft
  const y = rect.y + cursorRow - from
  if (cursorRow >= from && y < rect.y + rect.rows && now.cursorX >= paneLeft && x < rect.x + rect.columns) {
    if (live) {
      frame.cursor = { x, y }
    } else {
      text(frame, x, y, charAt(rows[cursorRow], now.cursorX), { inverse: true }, rect)
    }
  }
  viewBar = drawBar(frame, "view", edge, rect.y, rect.rows, total - rect.rows - paneBack, total, rect.rows)
}

/** A session's information at the top of the Overview: short pairs, then what it is doing. */
function drawInfo(frame: Frame, rect: Rect, node: Node) {
  const session = node.session
  if (!session) {
    return
  }
  const parent = nodes.get(node.parent)
  const active = session.activity?.last_active ?? ""
  // A pane that shows a background session through `claude attach` says so, in short.
  const where = `${placeText(session)}${session.pane ? ` (${session.pane}${session.viewed ? ", attached view" : ""})` : ""}`
  const pairs: [string, string, Color][] = [
    ["status", pill(session.status).text, statusColor(session.status)],
    ["role", parent?.agent ? parent.agent.id : "free", plain],
    ["launch", launcherOf(session) || "not known", plain],
    ["tmux", where, plain],
    ["folder", shortPath(session.cwd || node.path), plain],
    ["active", active ? ago(active, node.host.at) : "not known", plain],
  ]
  // Two pairs to a row when the card is wide enough.
  const each = rect.columns >= 44 ? 2 : 1
  const half = Math.floor(rect.columns / each)
  const label = 7
  let row = 0
  for (let index = 0; index < pairs.length && row < rect.rows; index++) {
    const [name, value, fg] = pairs[index] ?? ["", "", plain]
    const x = rect.x + (index % each) * half
    const cell = { x, y: rect.y + row, columns: half - 1, rows: 1 }
    text(frame, x, cell.y, truncate(name, label - 1), { fg: quiet }, cell)
    let from = x + label
    if (index === 2) {
      // The launcher's badge before its name.
      const badge = badgeOf(session)
      from = text(frame, from, cell.y, badge.text, { fg: badge.color, bold: true }, cell) + 1
    }
    text(frame, from, cell.y, truncate(value, Math.max(1, x + half - 1 - from)), index === 0 ? pill(session.status).style : { fg }, cell)
    if (index % each === each - 1) {
      row++
    }
  }
  if (pairs.length % each !== 0) {
    row++
  }
  if (row < rect.rows) {
    const since = session.doing && session.doing_at ? ` (${ago(session.doing_at, node.host.at)})` : ""
    const doing = wrap(`${session.doing || "nothing recorded"}${since}`, Math.max(8, rect.columns - label))
    text(frame, rect.x, rect.y + row, "doing", { fg: quiet }, rect)
    for (let line = 0; line < doing.length && row < rect.rows; line++, row++) {
      const last = row === rect.rows - 1 && line < doing.length - 1
      text(frame, rect.x + label, rect.y + row, `${doing[line] ?? ""}${last ? "…" : ""}`, { fg: plain }, rect)
    }
  }
}

/** Where Claude Code keeps a session's transcript; "" for another host's session or another tool's. */
function transcriptPath(node: Node) {
  const session = node.session
  const cwd = session?.cwd || node.path
  if (!session?.session_id || session.tool !== "claude" || !node.host.local || !cwd) {
    return ""
  }
  return join(process.env.HOME ?? "", ".claude", "projects", cwd.replace(/[^a-zA-Z0-9]/g, "-"), `${session.session_id}.jsonl`)
}

/** The user's prompts and the replies' text in a transcript's lines, links as their text. */
function turnsOf(lines: readonly string[]) {
  const turns: Turn[] = []
  for (const raw of lines) {
    if (raw.indexOf('"type":"user"') < 0 && raw.indexOf('"type":"assistant"') < 0) {
      continue
    }
    let entry: Entry
    try {
      entry = JSON.parse(raw) as Entry
    } catch {
      continue
    }
    if ((entry.type !== "user" && entry.type !== "assistant") || entry.isMeta || entry.isSidechain || entry.isCompactSummary) {
      continue
    }
    const content = entry.message?.content
    const texts: string[] = []
    if (typeof content === "string") {
      texts.push(content)
    } else if (Array.isArray(content)) {
      // Thinking, tool calls and tool results are left out.
      for (const block of content) {
        if (block.type === "text" && block.text) {
          texts.push(block.text)
        }
      }
    }
    for (const one of texts) {
      // What Claude Code adds as the user's: reminders, commands and their output.
      if (!one.trim() || (entry.type === "user" && /^\s*<[a-z-]+>/.test(one))) {
        continue
      }
      turns.push({ user: entry.type === "user", text: linkText(one) })
    }
  }
  return turns
}

/** Markdown links as their text. */
function linkText(value: string) {
  return value.replace(/\[([^\]\n]+)\]\(([^)\s]+)\)/g, "$1")
}

/** Reads the end of a transcript again when its size or time changed, never the whole file. True when it was read. */
function readChat(chat: Chat) {
  chat.checked = Date.now()
  try {
    const info = statSync(chat.path)
    if (info.size === chat.size && info.mtimeMs === chat.at) {
      return false
    }
    const want = Math.min(info.size, CHAT_TAIL)
    const buffer = Buffer.alloc(want)
    const fd = openSync(chat.path, "r")
    try {
      readSync(fd, buffer, 0, want, info.size - want)
    } finally {
      closeSync(fd)
    }
    chatReads++
    const lines = buffer.toString("utf8").split("\n")
    // A read that starts inside the file starts inside a line: that one is left out.
    chat.turns = turnsOf(want < info.size ? lines.slice(1) : lines)
    chat.size = info.size
    chat.at = info.mtimeMs
    return true
  } catch {
    const had = chat.size >= 0
    chat.size = -1
    chat.turns = []
    return had
  }
}

// A Codex session's conversation, from `sunstack peek <id> --chat --json`, by session ID: read
// again with each read of the data, not on the tiles' timer, since each read starts a process.
const peeks = new Map<string, { round: number; busy: boolean; turns: Turn[] }>()

/** A Codex session's recent turns as the CLI reads them from its rollout, or none yet. */
function peekTurns(node: Node) {
  const id = node.session?.session_id ?? ""
  if (node.session?.tool !== "codex" || !node.host.local || !id || file) {
    return []
  }
  let entry = peeks.get(id)
  if (!entry) {
    entry = { round: -1, busy: false, turns: [] }
    peeks.set(id, entry)
  }
  if (entry.round < round && !entry.busy) {
    const mine = entry
    mine.busy = true
    mine.round = round
    execFile("sunstack", ["peek", id, "--chat", "--json", "--turns", "20"], { maxBuffer: BUFFER }, (error, stdout) => {
      mine.busy = false
      if (!error) {
        try {
          const said = JSON.parse(stdout) as { turns?: { role: string; text: string }[] | null }
          mine.turns = (said.turns ?? []).map((turn) => ({ user: turn.role === "user", text: linkText(turn.text) }))
        } catch {
          mine.turns = []
        }
      }
      current?.redraw()
    })
  }
  return entry.turns
}

/**
 * A session's conversation: the end of its transcript, read the first time it is drawn and then
 * on the tiles' timer, or for Codex what `sunstack peek --chat` gives. With neither, its last
 * prompt and its last reply.
 */
function turnsFor(node: Node) {
  const peeked = peekTurns(node)
  if (peeked.length > 0) {
    return { turns: peeked, whole: true }
  }
  const path = transcriptPath(node)
  let chat = chats.get(node.value)
  if (!chat || chat.path !== path) {
    chat = { path, size: -1, at: 0, checked: 0, turns: [] }
    chats.set(node.value, chat)
    if (path) {
      readChat(chat)
    }
  } else if (!chatsShown.includes(node.value)) {
    // Last in the order: the latest shown is the last forgotten.
    chats.delete(node.value)
    chats.set(node.value, chat)
  }
  chatsShown.push(node.value)
  if (chat.turns.length > 0) {
    return { turns: chat.turns, whole: true }
  }
  const turns: Turn[] = []
  const activity = node.session?.activity
  if (activity?.last_prompt) {
    turns.push({ user: true, text: linkText(activity.last_prompt) })
  }
  if (activity?.last_reply) {
    turns.push({ user: false, text: linkText(activity.last_reply) })
  }
  return { turns, whole: false }
}

/** The tiles' timer: the conversations on the screen are read again when their files changed. */
function readChats() {
  for (const value of chatsShown) {
    const chat = chats.get(value)
    if (chat && chat.path && Date.now() - chat.checked >= TILE_POLL - 50 && readChat(chat)) {
      current?.redraw()
    }
  }
}

/** A conversation as lines for a width: a prompt dim after a `›`, a reply as it is, a blank line between. */
function chatLines(turns: readonly Turn[], width: number) {
  const lines: Line[] = []
  for (const turn of turns) {
    if (lines.length > 0) {
      note(lines, "")
    }
    if (!turn.user) {
      wrapped(lines, width, turn.text.trim())
      continue
    }
    let first = true
    for (const whole of turn.text.trim().split("\n")) {
      const line = printable(whole).trim()
      for (const part of line ? wrap(line, Math.max(8, width - 2)) : [""]) {
        note(lines, `${first ? "›" : " "} ${part}`, quiet)
        first = false
      }
    }
  }
  return lines
}

/** Why a key or an action that needs a pane does nothing for a session with none, or "". */
function noPaneWhy(node: Node | undefined, what: string) {
  const session = node?.session
  if (!node || !session || !node.host.local || session.pane) {
    return ""
  }
  if (session.reach === "background") {
    return `${node.label} is a background session with no attached pane${canAttach(node) && currentPane ? " (Attach opens one)" : ""}: ${what}`
  }
  return `${node.label} has no tmux pane${session.tty ? ` (it runs outside tmux on ${session.tty})` : ""}: ${what}`
}

/** Whether the main box shows a conversation now: its keys and the wheel scroll it. */
function chatShown() {
  return chatFor === highlighted && !peeking() && tabNow(nodes.get(highlighted)) === "overview"
}

/**
 * In place of the peek when no pane can be read: one dim line that says why, and under it the
 * session's conversation, read-only, newest at the bottom. Another host's session says only why.
 */
function drawNoPane(frame: Frame, rect: Rect, node: Node) {
  const session = node.session
  const shownPane = pane && pane.value === node.value ? pane : null
  const lines: Line[] = []
  if (shownPane && shownPane.state === "reading") {
    note(lines, "reading the pane…", quiet)
    drawText(frame, rect, lines)
    return
  }
  if (!node.host.local || !session) {
    for (const part of wrap(`A live pane is not available: this session is on ${node.host.name}, another host.`, Math.max(8, rect.columns))) {
      note(lines, part, waiting)
    }
    note(lines, "")
    for (const part of wrap(session?.activity?.last_reply || "No last reply is recorded.", Math.max(8, rect.columns))) {
      note(lines, part)
    }
    drawText(frame, rect, lines)
    return
  }
  const view = "read-only view of its conversation"
  const notice = session.status === CLOSED
    ? `closed: ${view}`
    : !session.pane
      ? session.reach === "background"
        ? `no tmux pane: background session, not attached, ${view}`
        : `no tmux pane: ${session.tty ? `runs outside tmux on ${session.tty}, ` : ""}${view}`
      : `its pane ${session.pane} cannot be read (${shownPane?.why || session.where || "it is gone"}): ${view}`
  const { turns, whole } = turnsFor(node)
  const head = [notice]
  if (!whole) {
    head.push(turns.length > 0 ? (transcriptPath(node) ? "its transcript is not found here: the last prompt and reply" : "the last prompt and reply") : "No conversation is recorded.")
  }
  for (let row = 0; row < head.length && row < rect.rows; row++) {
    text(frame, rect.x, rect.y + row, truncate(head[row] ?? "", rect.columns), { fg: quiet }, rect)
  }
  // The conversation under the notice, from its end; scrolled back, it stays where it is.
  const top = Math.min(rect.rows, head.length + 1)
  const body = { x: rect.x, y: rect.y + top, columns: rect.columns, rows: rect.rows - top }
  const all = chatLines(turns, body.columns)
  if (chatFor !== node.value) {
    chatFor = node.value
    chatBack = 0
  } else if (chatBack > 0 && all.length > chatTotal) {
    chatBack += all.length - chatTotal
  }
  chatTotal = all.length
  chatBack = Math.max(0, Math.min(chatBack, all.length - body.rows))
  const from = Math.max(0, all.length - body.rows - chatBack)
  for (let row = 0; row < body.rows && from + row < all.length; row++) {
    const line = all[from + row]
    if (line) {
      drawLine(frame, body, body.y + row, line, false)
    }
  }
  // The scrollbar counts the notice's rows in.
  detailRows = rect.rows
  detailTotal = all.length + top
  detailOffset = from
}

/** A button's look: its face, lighter under the pointer, and pushed in while the button is down. */
function buttonStyle(zone: string, on: boolean): StyleInput {
  if (pressedOn === zone) {
    return { bg: pushed, fg: bright, bold: true }
  }
  if (hover === zone) {
    return { bg: faceOver, fg: bright }
  }
  return on ? { bg: bar, fg: bright } : { bg: face, fg: plain }
}

/** The Tasks tab of a team's folder: what `sunstack tasks` prints there. */
function drawTasks(frame: Frame, rect: Rect, node: Node) {
  const lines: Line[] = []
  if (!node.host.local) {
    note(lines, `The tasks are on ${node.host.name}: they cannot be read from here.`, waiting)
    drawText(frame, rect, lines)
    return
  }
  const found = doc(`tasks:${node.path}`)
  note(lines, `$ sunstack tasks --json   (in ${shortPath(node.path)})`, accent)
  for (const part of wrap("The team's open tasks and questions, with their replies.", Math.max(8, rect.columns))) {
    note(lines, part, quiet)
  }
  note(lines, "")
  if (found.state === "ready") {
    wrapped(lines, rect.columns, found.text.trimEnd())
  } else if (found.state === "loading") {
    note(lines, "Reading the tasks…", quiet)
  } else {
    for (const part of wrap(`It could not run: ${found.text}`, Math.max(8, rect.columns))) {
      note(lines, part, waiting)
    }
  }
  drawText(frame, rect, lines)
}

/** A button of a title row: what a click on it does, its label, and whether it shows as on. */
interface Tool {
  action: string
  label: string
  on: boolean
  danger: boolean
  /** The first to go when the row is too narrow has the highest. */
  rank: number
}

/** The buttons for a row, in the title of its box: what can be done with it by a click. */
function toolsFor(node: Node | undefined): Tool[] {
  const details: Tool = { action: "details", label: "Details", on: detailsOn(), danger: false, rank: 1 }
  if (!node || live) {
    // In live mode every click outside the pane leaves it: the row has no buttons then.
    return []
  }
  const here = node.host.local
  if (node.session) {
    const list: Tool[] = []
    if (node.session.status === CLOSED && here && node.session.session_id) {
      // A closed session can be started again: in its pane when that is still at a shell.
      list.push({ action: "resume", label: "Resume", on: true, danger: false, rank: 0 })
    }
    if (paneLive() && tabNow(node) === "overview" && node.session.status !== CLOSED) {
      list.push({ action: "type", label: "Type", on: false, danger: false, rank: 0 })
    }
    if (canAttach(node) && currentPane && here) {
      // A background session with no pane: a view of it opens beside the dashboard.
      list.push({ action: "attach", label: "Attach", on: false, danger: false, rank: 0 })
    }
    if (livePane(node) || opensThere(node)) {
      // The first to go when the row is narrow: it is in the ⋯ menu too.
      list.push({ action: "go", label: "Go to pane", on: false, danger: false, rank: 4 })
    }
    if (node.host.local) {
      // Pin or unpin, with the "on" fill while it is pinned.
      const pinnedNow = !!pinOf(node)
      list.push({ action: "pin", label: pinnedNow ? "⚑ Unpin" : "⚑ Pin", on: pinnedNow, danger: false, rank: 3 })
    }
    list.push(details, { action: "more", label: "⋯", on: false, danger: false, rank: 2 })
    return list
  }
  // A folder or a role: a new session there. The first button to go when the row is narrow.
  const spawn: Tool[] = here && (node.kind === "folder" || node.kind === "role") ? [{ action: "spawn", label: "＋ New session", on: false, danger: false, rank: 2 }] : []
  const more: Tool[] = hasMenu(node) ? [{ action: "more", label: "⋯", on: false, danger: false, rank: 2 }] : []
  if (node.kind === "folder" && node.team && here) {
    return [...spawn, { action: "clean", label: "Clean up…", on: false, danger: true, rank: 3 }, details, ...more]
  }
  return [...spawn, details, ...more]
}

/** The cells a row of buttons takes: each padded by a cell, one cell between two, one before the first. */
function toolsWide(tools: readonly Tool[]) {
  let wide = 0
  for (const tool of tools) {
    wide += widthOf(tool.label) + 3
  }
  return wide
}

/** A button that ends sessions: its faces are red. */
function dangerStyle(zone: string, on: boolean): StyleInput {
  return pressedOn === zone
    ? { bg: danger, fg: ink, bold: true }
    : hover === zone
      ? { bg: "#b62324", fg: bright, bold: true }
      : on
        ? { bg: alarm, fg: bright, bold: true }
        : { bg: "#3d1f22", fg: danger }
}

/** The buttons that fit a title row of `columns` and leave its title `least` cells: the highest rank goes first. */
function fitTools(tools: readonly Tool[], columns: number, least: number) {
  let fit = [...tools]
  while (fit.length > 0 && columns - 6 - toolsWide(fit) < least) {
    let last = 0
    for (let index = 0; index < fit.length; index++) {
      last = (fit[index]?.rank ?? 0) >= (fit[last]?.rank ?? 0) ? index : last
    }
    fit = fit.filter((_tool, index) => index !== last)
  }
  return fit
}

/**
 * A box of the right side, with what it holds named in its border. `fit` are the buttons at the
 * right of its title row: filled blocks, the only fills that are controls.
 */
function drawArea(frame: Frame, rect: Rect, title: string, fg: Color, heavy: boolean, fit: readonly Tool[]) {
  drawBox(frame.cells, rect, {
    border: heavy ? "heavy" : "rounded",
    style: frame.styles.style({ fg }),
    title: truncate(title, Math.max(4, rect.columns - 6 - toolsWide(fit))),
    titleStyle: frame.styles.style({ fg: heavy ? fg : bright, bold: true }),
  })
  if (fit.length > 0) {
    toolSpots = []
    toolAt = rect.y
    let x = rect.x + rect.columns - 1 - toolsWide(fit)
    for (const tool of fit) {
      const zone = `tool:${tool.action}`
      const from = x
      x = text(frame, x, rect.y, ` ${tool.label} `, tool.danger ? dangerStyle(zone, false) : buttonStyle(zone, tool.on), rect)
      toolSpots.push({ key: tool.action, from, to: x })
      x++
    }
  }
  return { x: rect.x + 2, y: rect.y + 1, columns: Math.max(0, rect.columns - 4), rows: Math.max(0, rect.rows - 2) }
}

/** The role whose board a session's side column shows: a free session has none. */
function boardOwner(node: Node | undefined) {
  const parent = node?.session && node.host.local ? nodes.get(node.parent) : undefined
  return parent?.kind === "role" && parent.agent ? parent : undefined
}

/**
 * The columns the main view takes of `avail`: a session's pane box is as wide as the pane needs,
 * and every other view at most 120, so that on a very wide screen the details stay beside it.
 * Until a pane's size is known the box keeps the last size.
 */
function mainColumns(avail: number) {
  const node = nodes.get(highlighted)
  const reading = pane !== null && pane.value === highlighted && pane.state === "reading"
  if (paneLive() && pane && pane.width > 0) {
    paneSize = { columns: pane.width, rows: pane.height }
  }
  const sized = !!node?.session && tabNow(node) === "overview" && (paneLive() || reading) && paneSize.columns > 0
  return Math.min(avail, sized ? Math.max(paneSize.columns + 4, PANE_LEAST) : 120)
}

/**
 * The right side's main box for the highlighted row, under a row of tabs where the row has two
 * views. A session's is its pane, with its information in a box over it under 150 columns. Every
 * other row has one box. `off` is true while a menu or a drag is over it.
 */
function drawRight(frame: Frame, rect: Rect, off: boolean) {
  const node = nodes.get(highlighted)
  const tab = tabNow(node)
  const focused = frame.focused
  const here = focused.startsWith("view/") || focused.startsWith("tabs/")
  const items = tabsFor(node)
  viewPicks = new Map<number, string>()
  const strip = { x: rect.x + 1, y: rect.y, columns: Math.max(0, rect.columns - 10), rows: 1 }
  tabsAt = rect.y
  tabSpots = []
  toolSpots = []
  toolAt = -1
  const columns = rect.columns
  // Only a row with two views has the row of tabs: an empty one would take the clicks meant for
  // the buttons of the title row under it.
  if (items.length > 1) {
    Tabs.Root(
      frame,
      {
        id: "tabs",
        label: "Right side",
        // A click opens a tab and [ and ] step through them: Tab keeps to the tree and the card.
        tabIndex: -1,
        disabled: off,
        items,
        value: tab,
        onValueChange: (value) => {
          setTab(value)
          frame.focus("view")
        },
      },
      (root) =>
        Tabs.List(root, strip, (list) => {
          // Each tab is drawn here, so the open one is a filled chip and the pointer shows on the others.
          let x = strip.x
          for (const item of items) {
            const label = ` ${item.label} `
            const wide = widthOf(label)
            if (x + wide > strip.x + strip.columns) {
              break
            }
            const from = x
            const open = item.value === tab
            const style: StyleInput = open
              ? { bg: here ? pushed : face, fg: bright, bold: true }
              : hover === `tab:${item.value}`
                ? { bg: hovered, fg: bright }
                : { fg: quiet }
            Tabs.Item(list, { x: from, y: strip.y, columns: wide, rows: 1 }, () => text(frame, from, strip.y, label, style), item)
            tabSpots.push({ key: item.value, from, to: from + wide })
            x += wide + 1
          }
        }),
    )
  }
  // A row with one view has no tabs, and no row is kept for them. The keys for the tabs are in
  // the footer, once.
  const strip1 = items.length > 1 ? 1 : 0
  const card = { x: rect.x, y: rect.y + strip1, columns: rect.columns, rows: Math.max(0, rect.rows - strip1) }
  cardRect = card
  peekRect = none
  viewBar = noBar
  const session = tab === "overview" ? (node?.session ?? null) : null
  if (node && session) {
    // The Overview: the information, then the pane. On a short screen the information is one
    // line with no box, so the pane keeps some rows.
    // In the wide layout the side panel has the information, so the pane gets its rows.
    const infoRows = layout === "wide" ? -1 : card.rows >= 22 ? 4 : card.rows >= 14 ? 2 : 0
    const infoBox = infoRows > 0 ? infoRows + 2 : infoRows < 0 ? 0 : 1
    const room = Math.max(0, card.rows - infoBox)
    const infoRect = { x: card.x, y: card.y, columns, rows: infoBox }
    const reading = pane !== null && pane.value === highlighted && pane.state === "reading"
    const sized = (paneLive() || reading) && paneSize.columns > 0
    // The box runs the full height of the content zone, so the boxes line up at the top and the
    // bottom: a pane that is shorter shows more of its history over its screen.
    const paneRect = { x: card.x, y: card.y + infoBox, columns, rows: room }
    const edge = paneRect.x + paneRect.columns - 1
    const onView = focused === "view/body"
    // The title names the target in full, in and out of live mode: the launcher's badge, where
    // the session is (host, project, role, name), its tmux target, and the launcher's name when
    // there is room. The buttons are at its right. The name is cut first, the project last.
    const has = paneLive()
    const place = target(session) || session.where || session.pane || "no pane"
    // This host's session has its status mark, with a pane or not; another host's has none.
    const lead = live ? "LIVE · " : has || node.host.local ? `${liveMark(session.status)} ` : ""
    // A pane wider than the box is cut at its right: a small mark says so, and it scrolls sideways.
    const cut = has && pane !== null && pane.width > paneRect.columns - 2 ? " ↔" : ""
    const tail = `${cut}${live ? " · ctrl+] leaves" : ""}`
    const badge = badgeOf(session)
    const chip = `${badge.text} `
    const said = launcherOf(session) ? ` · ${launcherOf(session)}` : ""
    const full = placeTitle(node, 999)
    // The buttons leave room for the target and some of the name.
    // The cut mark is not kept room for: the buttons come first.
    const tools = fitTools(toolsFor(node), paneRect.columns, widthOf(lead) + widthOf(chip) + widthOf(place) + widthOf(tail) - widthOf(cut) + 12)
    let nameRoom = paneRect.columns - 6 - toolsWide(tools) - widthOf(lead) - widthOf(chip) - widthOf(tail)
    // Where the session is comes before its tmux target, which the details show too: the target
    // is left out when both do not fit, then the launcher's name is added when there is room.
    const target0 = nameRoom - widthOf(place) - 3 >= widthOf(full.text) ? ` · ${place}` : ""
    nameRoom -= widthOf(target0)
    const launcher = nameRoom - widthOf(said) >= widthOf(full.text) ? said : ""
    nameRoom -= widthOf(launcher)
    const where = placeTitle(node, Math.max(4, nameRoom))
    const info =
      infoRows > 0
        ? drawArea(frame, infoRect, "Information", faint, false, [])
        : { x: card.x + 2, y: card.y, columns: card.columns - 4, rows: 1 }
    const view = drawArea(frame, paneRect, `${lead}${chip}${where.text}${target0}${launcher}${tail}`, live ? liveColor : onView ? accent : faint, live !== null, tools)
    // The badge and the project in their own colors, over the title's cells.
    text(frame, paneRect.x + 2 + widthOf(lead), paneRect.y, badge.text, { fg: badge.color, bold: true }, paneRect)
    text(frame, paneRect.x + 2 + widthOf(lead) + widthOf(chip) + where.from, paneRect.y, where.text.slice(where.from, where.from + where.wide), { fg: projectColor(where.project), bold: true }, paneRect)
    peekRect = has ? view : none

    Area.Root(
      frame,
      {
        id: "view",
        label: "Pane",
        // A click that closes a menu must not give the pane's text the focus.
        disabled: off,
        takesTab: live !== null,
        onKey: (key) => handle("view", key, frame),
        onMouse: (key) => mouse(key, frame),
      },
      (root) =>
        Area.Body(root, { x: card.x, y: card.y, columns, rows: infoBox + paneRect.rows }, () => {
          if (infoBox > 0) {
            drawInfo(frame, info, node)
          }
          if (has) {
            drawPeek(frame, view, edge)
          } else {
            drawNoPane(frame, view, node)
            viewBar = drawBar(frame, "view", edge, view.y, view.rows, detailOffset, detailTotal, detailRows)
          }
        }),
    )
    return
  }
  const named = node?.label ?? ""
  const body = drawArea(frame, card, named, here ? accent : faint, false, fitTools(toolsFor(node), card.columns, Math.min(widthOf(named), 20) + 2))
  Area.Root(
    frame,
    {
      id: "view",
      label: "Tab",
      disabled: off,
      onKey: (key) => handle("view", key, frame),
      onMouse: (key) => mouse(key, frame),
    },
    (root) =>
      Area.Body(root, body, () => {
        const lines: Line[] = []
        if (!node) {
          note(lines, local ? "Nothing highlighted." : "Loading…", quiet)
          drawText(frame, body, lines)
        } else if (tab === "tasks") {
          drawTasks(frame, body, node)
        } else if (node.session) {
          // A session's details in place of its pane, under 150 columns.
          drawText(frame, body, detailLines(node, body.columns))
        } else {
          // With the details open and no side panel for them, the fields come first.
          drawMain(frame, body, node, layout !== "wide" && inline)
        }
        viewBar = drawBar(frame, "view", card.x + card.columns - 1, body.y, body.rows, detailOffset, detailTotal, detailRows)
      }),
  )
}

/** The menu of actions, over everything else. An action that does not apply is dimmed. */
function drawMenu(frame: Frame) {
  const node = menu ? nodes.get(menu.value) : undefined
  if (!menu || !node) {
    menuRect = none
    return
  }
  const list = menuItems(node)
  const lines = menuRows(list)
  let wide = 0
  for (const item of list) {
    wide = Math.max(wide, widthOf(item.label))
  }
  const columns = wide + 6
  const rows = lines.length + 2
  // Under the row or the pointer when there is room, else above it.
  const x = Math.max(screen.x, Math.min(menu.x, screen.x + screen.columns - columns))
  const y = menu.y + rows <= screen.y + screen.rows ? menu.y : Math.max(screen.y, menu.y - rows - 1)
  menuRect = { x, y, columns, rows }
  paint(frame, menuRect, { bg: raised })
  drawBox(frame.cells, menuRect, {
    border: "rounded",
    style: frame.styles.style({ fg: accent, bg: raised }),
  })
  for (let line = 0; line < lines.length; line++) {
    const index = lines[line] ?? -1
    const item = list[index]
    if (!item) {
      // The rule that sets the closing actions apart.
      text(frame, x + 1, y + 1 + line, "─".repeat(columns - 2), { bg: raised, fg: faint }, menuRect)
      continue
    }
    const on = index === menu.index
    // An action that does not apply stays dim under the keys: Enter only says why.
    const style: StyleInput = on && !item.enabled
      ? { bg: resting, fg: quiet }
      : item.danger
      ? on
        ? { bg: alarm, fg: bright, bold: true }
        : { bg: raised, fg: item.enabled ? danger : faint }
      : on
        ? { bg: bar, fg: bright, bold: true }
        : { bg: raised, fg: item.enabled ? plain : faint }
    const label = ` ${on ? "›" : " "} ${item.label}`
    text(frame, x + 1, y + 1 + line, label.padEnd(columns - 2), style, menuRect)
  }
}

/**
 * The dialog before a closing action: what would close, Cancel first, then what was printed. Its
 * buttons are drawn here, since the library's `Button` acts on the press and shows neither the
 * pointer over it nor a press.
 */
function drawAsk(frame: Frame) {
  const now = ask
  const columns = Math.max(20, Math.min(76, screen.columns - 4))
  const filled = now?.form ? formRows(now.form, columns - 4).length : now?.kind === "settings" ? settingsRows(columns - 4).length : (now?.lines.length ?? 0)
  const rows = Math.max(7, Math.min(screen.rows - 2, filled + 5))
  const rect = {
    x: screen.x + Math.floor((screen.columns - columns) / 2),
    y: screen.y + Math.max(0, Math.floor((screen.rows - rows) / 2)),
    columns,
    rows,
  }
  askSpots = []
  formSpots = []
  askAt = -1
  Dialog.Root(
    frame,
    {
      id: "ask",
      open: now !== null,
      title: now ? ` ${truncate(now.title, columns - 8)} ` : "",
      style: { bg: raised },
      // While its commands run it stays: what they print is the point.
      dismissible: now?.phase !== "running",
      keys: (key) => askKeys(key),
      onOpenChange: (open) => {
        if (!open) {
          closeAsk()
        }
      },
    },
    (root) =>
      Dialog.Content(root, rect, (content) => {
        if (!now) {
          return
        }
        const inner = content.rect
        const body = { x: inner.x + 1, y: inner.y, columns: inner.columns - 2, rows: Math.max(1, inner.rows - 2) }
        askRows = body.rows
        now.offset = Math.max(0, Math.min(now.offset, now.lines.length - body.rows))
        Area.Root(
          frame,
          { id: "ask-text", onKey: () => false, onMouse: (key) => mouse(key, frame) },
          (area) =>
            // The whole dialog takes the pointer: its wheel, and the press and release on a button.
            Area.Text(area, inner, () => {
              // The New session form: its rows are laid out again on each draw, from its choices.
              const form = now.form ? formRows(now.form, body.columns) : now.kind === "settings" ? settingsRows(body.columns) : []
              for (let row = 0; row < body.rows && row < form.length; row++) {
                for (const seg of form[row] ?? []) {
                  const from = body.x + seg.at
                  const to = text(frame, from, body.y + row, seg.text, { bg: raised, ...seg.style }, body)
                  if (seg.key) {
                    formSpots.push({ y: body.y + row, from, to, key: seg.key })
                  }
                }
              }
              for (let row = 0; !now.form && now.kind !== "settings" && row < body.rows && now.offset + row < now.lines.length; row++) {
                const line = now.lines[now.offset + row]
                if (!line) {
                  continue
                }
                const y = body.y + row
                const base: StyleInput = { bg: raised }
                if (line.flat) {
                  text(frame, body.x, y, line.value, { ...base, ...line.style }, body)
                } else {
                  text(frame, body.x, y, line.name, { ...base, ...line.nameStyle }, body)
                  text(frame, body.x + LABEL, y, line.value, { ...base, ...line.style }, body)
                }
              }
              if (!now.form && now.offset > 0) {
                text(frame, inner.x + inner.columns - 1, body.y, "▲", { bg: raised, fg: accent })
              }
              if (!now.form && now.offset + body.rows < now.lines.length) {
                text(frame, inner.x + inner.columns - 1, body.y + body.rows - 1, "▼", { bg: raised, fg: accent })
              }
              const y = inner.y + inner.rows - 1
              askAt = y
              let x = body.x
              // A button: padded, on a face of its own. The one the keys are on is lit.
              const button = (key: string, label: string, warn: boolean) => {
                const zone = `ask:${key}`
                // In the form the buttons are lit only while the keys are on them.
                const on = (askOn === key && (!now.form || now.form.field === "buttons")) || key === "close"
                let style = buttonStyle(zone, on)
                if (warn) {
                  style = dangerStyle(zone, on)
                }
                const from = x
                x = text(frame, x, y, `  ${label}  `, style, inner)
                askSpots.push({ key, from, to: x })
                x += 2
              }
              if (now.phase === "ask" && now.confirm) {
                // Cancel has the keys when the dialog opens: Enter there closes nothing.
                button("cancel", "Cancel", false)
                // Only a closing action is in the warning color: Resume and Attach end nothing.
                button("confirm", now.confirm, now.kind !== "resume" && now.kind !== "spawn" && now.kind !== "attach")
                const hint = now.form ? "tab or ↑↓ moves, ← → chooses, esc cancels" : "← → or tab to choose, esc cancels"
                if (x + widthOf(hint) <= body.x + body.columns) {
                  text(frame, body.x + body.columns - widthOf(hint), y, hint, { bg: raised, fg: faint })
                }
              } else if (now.phase === "loading" || now.phase === "running") {
                const doing = now.phase === "loading" ? "reading what would close…" : now.form ? "starting the session…" : "running…"
                text(frame, body.x, y, doing, { bg: raised, fg: waiting })
              } else {
                // What ran is shown, or there was nothing to run: one button puts it away.
                button("close", "Done", false)
              }
            }),
        )
      }),
  )
}

function drawHeader(frame: Frame, rect: Rect) {
  const x = text(frame, rect.x, rect.y, "Sunstack", { fg: bright, bold: true }, rect)
  // The right end holds how old this host's data is, after the settings button. Messages have a line of their own.
  const shownState = local ? dataAge(local.at) : "loading…"
  const settingsLabel = " Settings "
  const gear = rect.x + rect.columns - widthOf(shownState) - widthOf(settingsLabel) - 2
  settingsSpot = { from: gear, to: text(frame, gear, rect.y, settingsLabel, buttonStyle("settings", false), rect) }
  const right = gear - 1
  text(frame, rect.x + rect.columns - widthOf(shownState), rect.y, shownState, { fg: loading ? accent : quiet }, rect)
  let after = x
  if (local && x + 2 + widthOf(local.host.name) < right - 1) {
    after = text(frame, x + 2, rect.y, local.host.name, { fg: quiet }, rect)
  }
  // What needs the user, on every host: a button that goes to the next one, or a dim line.
  needSpot = { from: 0, to: 0 }
  const count = needOrder.length
  if (!local) {
    return
  }
  if (count === 0) {
    const said = "nothing needs you"
    if (after + 3 + widthOf(said) < right - 1) {
      text(frame, after + 3, rect.y, said, { fg: faint }, rect)
    }
    return
  }
  const status = needOrder.some((value) => nodes.get(value)?.session?.status === "blocked") ? "blocked" : "waiting"
  const label = ` ${statusMark(status)} ${count} ${count === 1 ? "needs" : "need"} you `
  const from = after + 3
  if (from + widthOf(label) >= right - 1) {
    return
  }
  // A rise in the count: the button flashes in the mark's color for about two seconds.
  const since = Date.now() - needUpAt
  const pulse = motion && since < NEED_PULSE && Math.floor(since / 250) % 2 === 0
  const style: StyleInput = pulse ? { bg: statusColor(status), fg: ink, bold: true } : buttonStyle("need", false)
  needSpot = { from, to: text(frame, from, rect.y, label, style, rect) }
  if (!pulse) {
    text(frame, from + 1, rect.y, statusMark(status), { ...style, fg: statusColor(status) }, rect)
  }
}

function hint(action: string, shortcut: string, description: string): Hint {
  return { action, keys: shortcut, description, from: 0, to: 0 }
}

/** The message line, above the footer: what the app last did, else why the data is not there. */
function drawMessage(frame: Frame, rect: Rect) {
  const line = notice || failure
  if (line) {
    text(frame, rect.x, rect.y, truncate(line, rect.columns), { fg: notice ? waiting : blocked }, rect)
  }
}

/**
 * The key hints: only those that apply to the part with the focus and to the selected row. Each
 * that does something on a click is a button, and remembers where it was drawn. `? help` is laid
 * out first, at the right end, so it never falls off. One that does not fit is in the help box.
 */
function drawFooter(frame: Frame, rect: Rect) {
  const focused = frame.focused
  const node = nodes.get(highlighted)
  const row = shown[rowIndex(highlighted)]
  // The tabs are on the right side: with the tree alone there are none to step through.
  const tabs = layout !== "narrow" && tabsFor(node).length > 1 ? [hint("tab", "[ ]", "tabs")] : []
  let list: Hint[] = []
  let help: Hint | null = hint("help", "?", "help")
  if (live) {
    // The pane's title says the mode. Here is only the way out: `?` too goes to the session.
    list = [hint("leave", "ctrl+]", "leave")]
    help = null
  } else if (ask) {
    // A dialog names its own keys on its last row.
    help = null
  } else if (menu) {
    list = [hint("", "↑↓", "choose"), hint("", "enter", "run"), hint("", "esc", "close the menu")]
    help = null
  } else if (showing === "activity" && rowTyping) {
    list = [hint("", "type", "to find"), hint("", "↑↓", "move"), hint("", "enter", "keep"), hint("", "esc", "clear")]
  } else if (showing === "activity") {
    list = [hint("act-go", "enter", rect.columns < 80 ? "open" : "open and type"), hint("act-find", "/", "find"), hint("act-all", "tab", "all"), hint("act-menu", ".", "actions"), hint("act-next", "n", "next that waits")]
  } else if (focused.startsWith("view/") || focused.startsWith("tabs/")) {
    // Enter for live mode is said in the pane's title.
    list = peeking() ? [hint("live", "enter", "type"), hint("", "↑↓", "history"), hint("", "←→", "sideways")] : [hint("", "↑↓", "scroll")]
    list.push(hint("tree", "tab", "tree"), ...tabs, hint("quit", "ctrl+q", "quit"))
  } else if (filtering) {
    list = [hint("", "type", "to filter"), hint("", "↑↓", "move"), hint("", "enter", "keep"), hint("", "esc", "clear")]
  } else {
    list = [hint("", "↑↓", "move")]
    if (popup && !filter) {
      list.push(hint("quit", "esc", "close"))
    }
    if (areaOn !== "all") {
      list.push(hint("locate", "enter", "show in the tree"))
    } else {
      if (!filter) {
        list.push(hint("", "←→", "fold"))
      }
      if (node?.session) {
        list.push(hint("menu", "enter", "actions"))
      } else if (row?.hasChildren && !filter) {
        list.push(hint("menu", "enter", row.expanded ? "fold" : "unfold"))
      }
    }
    if (layout !== "narrow") {
      list.push(hint("view", "tab", node?.session ? "pane" : "right side"))
    }
    list.push(hint("filter", "/", filter ? "change the filter" : "filter"))
  }
  // Five at most: the tabs, the panel, the areas and quitting are in the help box.
  list = list.slice(0, 5)
  hints = help ? [...list, help] : list
  // Each key is a small cap, a cell of padding on each side: flatter than a button.
  const helpWide = help ? widthOf(help.keys) + 3 + widthOf(help.description) : 0
  const end = rect.x + rect.columns - (help ? helpWide + 2 : 0)
  let x = rect.x
  for (let index = 0; index < hints.length; index++) {
    const one = hints[index]
    if (!one) {
      continue
    }
    const last = one === help
    const wide = widthOf(one.keys) + 3 + widthOf(one.description)
    if (!last && x + wide > end) {
      one.from = -1
      one.to = -1
      continue
    }
    // Under the pointer a hint that does something is lit, and darker while pressed.
    const zone = `hint:${index}:${one.action}`
    let at = last ? rect.x + rect.columns - helpWide : x
    one.from = at
    const cap: Color = pressedOn === zone ? pushed : hover === zone ? face : raised
    at = text(frame, at, rect.y, ` ${one.keys} `, { bg: cap, fg: live ? liveColor : plain, bold: true }, rect)
    at = text(frame, at, rect.y, ` ${one.description}`, { fg: hover === zone ? bright : quiet }, rect)
    one.to = at
    if (!last) {
      x = at + 2
    }
  }
}

/** Opens or closes the wide layout's side panel, and remembers the choice in the order file. */
function togglePanel() {
  if (layout !== "wide") {
    inline = !inline
    detailOffset = 0
    return
  }
  order.panel = !panelOpen()
  panelChosen = true
  saveOrder()
}

function view(frame: Frame) {
  current = frame
  screen = frame.rect
  // Three columns from `WIDE` on, two from `NARROW` on, else the tree alone. Nothing of the
  // state depends on the layout, so a resize keeps the selection, the scroll and what is typed.
  layout = frame.rect.columns >= WIDE ? "wide" : frame.rect.columns >= NARROW ? "medium" : "narrow"
  const wide = layout !== "narrow"
  if (notice && !drag && Date.now() - noticeAt > NOTICE) {
    notice = ""
  }
  if (live && frame.focused !== "view/body") {
    // Live mode holds only while the peek has the focus.
    leaveLive("")
  }
  if (showing === "activity") {
    watchPane(false)
    chatsShown = []
    drawActivity(frame, { x: 0, y: 0, columns: frame.rect.columns, rows: frame.rect.rows })
    return
  }
  watchPane(wide)
  // A menu or a drag is over the components: they take no clicks until it is gone.
  const off = menu !== null || drag !== null
  const page = { x: 1, y: 0, columns: frame.rect.columns - 2, rows: frame.rect.rows }
  const body = { x: page.x, y: 2, columns: page.columns, rows: Math.max(0, page.rows - 4) }
  // The left side starts one row higher: its first title is on the row under the header.
  const rows = Math.max(0, page.rows - 3)
  footerAt = page.rows - 1
  drawHeader(frame, { x: page.x, y: 0, columns: page.columns, rows: 1 })
  shown = treeRows()
  divider2At = -1
  sideRect = none
  sideBar = noBar
  columnRect = none
  boardRect = none
  boardBar = noBar
  tasksRect = none
  tasksBar = noBar
  tileRect = none
  tileSpots = []
  tileBoxes = []
  chatsShown = []
  if (wide) {
    const end = body.x + body.columns
    // On a wide screen the left side may grow past 48 columns to its content, up to 60, but only
    // out of the columns that are left over once the pane and the side column have what they need.
    // The details' default for this width of the screen: open where an 80-column pane keeps its
    // full width beside them.
    if (layout === "wide" && panelDefault.columns !== body.columns) {
      const total0 = body.columns - Math.min(48, fitted()) - 1
      const side0 = Math.max(30, Math.min(sideWidth, 70, total0 - 60))
      panelDefault = { columns: body.columns, open: total0 - side0 - 1 >= 84 }
    }
    const kept = layout === "wide" && panelOpen() ? sideWidth + 1 : 0
    const spare = body.columns - 49 - boxWidth() - kept
    leftCap = layout === "wide" ? 48 + Math.max(0, Math.min(12, spare)) : 48
    // The left side is as wide as its content needs, until its divider is dragged. In two
    // columns the fitted width also stays under 44% of the screen, for the right side's sake.
    const most = Math.max(24, end - body.x - 35 - kept)
    const fit = layout === "wide" ? fitted() : Math.max(28, Math.min(fitted(), Math.floor(body.columns * 0.44)))
    const wanted = dividerTo >= 0 ? dividerTo - body.x : treeSet > 0 ? treeSet : fit
    const columns = Math.max(24, Math.min(most, wanted))
    if (dividerTo >= 0) {
      treeSet = columns
      dividerTo = -1
    }
    // The rows, an empty column, then the divider, which is the tree's scrollbar too.
    leftRect = { x: body.x, y: 1, columns: columns - 1, rows }
    dividerAt = body.x + columns
    // The content zone, and how its boxes share it: the main box, the side column beside it,
    // then the neighbors in what is left. The pane's box is never stretched.
    const from = dividerAt + 1
    const total = end - from
    const open = layout === "wide" && panelOpen()
    const side = Math.max(30, Math.min(sideWidth, 70, total - 60))
    // Where the screen also holds a 60-column tile beside the side column, the main box is as wide
    // as the user set it (102 at first) and the side column is always there: with the details
    // closed it holds the board and tasks of a session's role, or stays empty, so no selection
    // moves the tiles. On a narrower screen the side column is there while the details are open,
    // and the main box takes the rest.
    mainColumns(total)
    // A width wider than the default gives way down to the default where the screen is narrower
    // than the one it was set on, so the tiles stay; at or under the default it is kept as set.
    const widest = total - (side + 1) - 61
    const box = Math.min(boxWidth(), widest)
    const roomy = layout === "wide" && box >= Math.min(boxWidth(), BOX) && box >= BOX_LEAST
    if (divider2To >= 0) {
      if (roomy) {
        // Its divider sets the main box's width, from 62 to what leaves the side column and a tile.
        const host = local ? local.host.id || local.host.name : ""
        order.main[host] = Math.max(BOX_LEAST, Math.min(widest, divider2To - from))
        boxMoved = true
      } else {
        sideWidth = end - divider2To - 1
      }
      divider2To = -1
    }
    // The width is saved once the drag is over, after its last step has been applied.
    if (boxMoved && drag === null) {
      boxMoved = false
      saveOrder()
    }
    const column = roomy || open
    const main = roomy ? Math.min(boxWidth(), widest) : column ? total - side - 1 : total
    detailRect = { x: from, y: body.y, columns: main, rows: body.rows }
    let after = from + main + 1
    if (column) {
      columnRect = { x: after, y: body.y, columns: side, rows: body.rows }
      // The empty column before it can be dragged: beside the neighbors it sets the main box's
      // width; where the side column ends at the screen's edge, the side column's.
      divider2At = after - 1
      after += side + 1
    }
    if (roomy) {
      tileRect = { x: after, y: body.y, columns: end - after, rows: body.rows }
    }
    // The line between the two sides: heavier while it is dragged, and brighter while the
    // pointer is on it or beside it. The column before the details is empty until then.
    for (const which of ["tree", "side"]) {
      const at = which === "tree" ? dividerAt : divider2At
      const held = drag?.kind === "divider" && drag.value === which
      const near = hover === (which === "tree" ? "divider" : "divider2")
      // Beside the neighbors the main box's divider is always drawn, as the left side's is.
      for (let row = 0; at >= 0 && row < (which === "tree" ? rows : body.rows) && (which === "tree" || held || near || roomy); row++) {
        text(frame, at, (which === "tree" ? 1 : body.y) + row, held || near ? "┃" : "┊", { fg: held ? accent : near ? quiet : faint })
      }
    }
  } else {
    leftRect = { x: body.x, y: 1, columns: body.columns - 2, rows }
    detailRect = none
    cardRect = none
    peekRect = none
    viewBar = noBar
    tabSpots = []
    toolSpots = []
    toolAt = -1
    viewPicks = new Map<number, string>()
    dividerAt = -1
  }
  const left = leftRect
  // The part takes the pointer up to the divider's line: the areas are drawn in `left`.
  const whole = { x: left.x, y: left.y, columns: wide ? dividerAt - left.x : body.columns, rows }
  Area.Root(
    frame,
    {
      id: "tree",
      label: "Sessions",
      onKey: (key) => handle("tree", key, frame),
      onMouse: (key) => mouse(key, frame),
    },
    (root) => {
      treeFocus = root.focusWithin || frame.focused === ""
      Area.Body(root, whole, () => drawLeft(frame, left))
    },
  )
  if (wide) {
    drawRight(frame, detailRect, off)
  }
  if (columnRect.columns > 0) {
    drawSide(frame, columnRect, layout === "wide" && panelOpen())
  }
  if (tileRect.columns > 0) {
    drawTiles(frame, tileRect, neighbors(nodes.get(highlighted)))
  }
  // A conversation that left the screen is kept a while, the oldest forgotten first.
  let hidden = [...chats.keys()].filter((value) => !chatsShown.includes(value))
  while (hidden.length > CHATS_KEPT) {
    chats.delete(hidden[0] ?? "")
    hidden = hidden.slice(1)
  }
  // A tile that left the screen is forgotten, and a new one is read at once.
  for (const value of [...tiles.keys()]) {
    let on = false
    for (const spot of tileSpots) {
      on = on || spot.value === value
    }
    if (!on) {
      tiles.delete(value)
    }
  }
  readTiles()
  drawMessage(frame, { x: page.x, y: footerAt - 1, columns: page.columns, rows: 1 })
  drawFooter(frame, { x: page.x, y: footerAt, columns: page.columns, rows: 1 })
  drawMenu(frame)
  drawAsk(frame)
}

/** Finds the folder of the pane the dashboard was opened from, then calls `then`. */
function findCurrent(then: () => void) {
  const pane = currentPane
  if (currentDir || !pane) {
    then()
    return
  }
  execFile("tmux", ["display-message", "-p", "-t", pane, "#{pane_current_path}"], (error, stdout) => {
    if (!error) {
      currentDir = firstLine(stdout)
    }
    then()
  })
}

function main() {
  if (process.argv.includes("--version")) {
    // The build script sets it from the plugin manifest, so both binaries of a release agree.
    console.log(`sunstack-dashboard ${process.env.SUNSTACK_DASHBOARD_VERSION || "dev"}`)
    return
  }
  // With no terminal there is no screen to draw and no key to quit with. The native build gets
  // no end of input from /dev/null either, so it would run until killed.
  if (popup) {
    readPrefix()
  }
  if (process.stdin.isTTY !== true || process.stdout.isTTY !== true) {
    console.error("sunstack dashboard: it needs a terminal for its input and its output")
    process.exit(1)
  }
  if (showing === "activity" && !readRows()) {
    lookRows()
  }
  const app = runApp({ view, keys, theme, mouse: true, onSignal: stopWork })
  // `exit` puts the terminal back and ends the process, whatever is still running.
  stop = () => app.exit(0)
  running = true
  if (arg("--say")) {
    say(arg("--say"))
  }
  // A terminal that goes away, such as a closed popup or a tmux server that exits, ends the app:
  // on Node the timers would keep it running with no screen.
  process.stdin.on("end", quit)
  // The current folder first: it decides which rows start open.
  findCurrent(() => {
    // For the menu of a row and for Tab. With no connector the rows have the scan first.
    if (showing === "all" || (kept !== null && kept.connector)) {
      load()
    }
    timer = setInterval(reload, order.settings.refresh * 1000)
    poller = setInterval(tick, LIVE_POLL)
  })
}

loadOrder()

// check.ts imports this file for `view`, `keys` and `apply`, and must not start the terminal app.
if (import.meta.main) {
  main()
}

/** Draws again: for a test, which has no timer to move the marks. */
function redraw() {
  current?.redraw()
}

/** Where things were last drawn and what is selected: for a test, which cannot tell by the glyphs in the default look. */
function probe() {
  return {
    selected: nodes.get(highlighted)?.label ?? "",
    // The message line, and the New session dialog's command and the field its keys are on.
    notice,
    spawn: ask?.form ? `sunstack ${spawnStep(ask.form).args.join(" ")}` : "",
    field: ask?.form?.field ?? "",
    area: areaOn,
    divider: dividerAt,
    left: leftRect,
    tree: treeRect,
    card: cardRect,
    peek: peekRect,
    side: sideRect,
    divider2: divider2At,
    board: boardRect,
    tasks: tasksRect,
    column: columnRect,
    details: sideLines,
    tiles: tileSpots.map((spot) => ({ name: nodes.get(spot.value)?.label ?? "", ...spot.rect })),
    tileGrid: tileBoxes.map((box) => `${box.x},${box.y} ${box.columns}x${box.rows}`).join("; "),
    badgeColors: BADGE_COLORS.map((color) => String(color)),
    projectColors: PROJECT_COLORS.map((color) => String(color)),
    statusColors: STATUSES.map((status) => String(statusColor(status))),
    tools: toolSpots.map((spot) => spot.key).join(" "),
    toolRow: toolAt,
    live: live !== null,
    // A read of the data is running: what it brings is not on the screen yet.
    loading,
    saving,
    reading: loading || capturing || shellReads > 0 || [...docs.values(), ...tiles.values(), ...peeks.values()].some((entry) => entry.busy),
    pumping,
    confirmReady: Date.now() - askedAt > DOUBLE + 200,
    enterReady: Date.now() - buttonsAt >= DOUBLE + 200,
    hidden: { ...hiddenCount },
    refreshMs: order.settings.refresh * 1000,
    settingsAt,
    filter,
    filtering,
    chatReads,
    chatBack,
  }
}

export { apply, keys, load, loadOrder, probe, redraw, theme, tick, view }
