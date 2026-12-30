// What the pages show, from the state and the hosts' windows.

const HIDDEN = '_sunstack_hidden:'

export const model = {
  state: null,
  me: null, // the login, and whether the app is for reading only
  trees: new Map(), // host -> { panes, error }
  list: 'now', // the list that was open last: the way back from a window
  shells: false, // whether Machines shows the windows with no agent
  find: '', // what the user looks for in the lists
}

// found says whether every word the user typed is in one of the texts.
export function found(...texts) {
  const all = texts.flat().filter(Boolean).join(' ').toLowerCase()
  return model.find.toLowerCase().split(/\s+/).every((word) => all.includes(word))
}

export const folderName = (s) => s.folder?.split('/').filter(Boolean).pop() ?? ''
// labels are the words for a session, as the host that serves the page gives them.
export const labels = (s) => ({ name: s.label, title: s.detail })

export const sessionFound = (s) => found(s.name, s.title, s.folder, s.team, s.host.name, toolName(s.tool))
export const windowFound = (w) => found(w.name, w.tmux, w.host.name, w.panes.map((p) => [p.name, p.program, p.session?.title]))

export const hosts = () => model.state?.hosts ?? []
export const hostOf = (name) => hosts().find((x) => x.name === name)
export const toolName = (tool) => model.state?.tools?.[tool] ?? tool
export const sessionAt = (host, pane) => host?.sessions.find((s) => s.pane === pane)

// sessions are those of every host, each with its host and, when it waits,
// since when.
export function sessions() {
  return once('sessions', allSessions)
}

// once keeps what was made of a state until the next one: a page asks for the
// same lists many times while it is drawn.
let made = new Map(), madeOf
function once(what, make) {
  if (madeOf !== model.state) { made = new Map(); madeOf = model.state }
  if (!made.has(what)) made.set(what, make())
  return made.get(what)
}

function allSessions() {
  const since = new Map((model.state?.waiting ?? []).map((w) => [`${w.host} ${w.session}`, w.since]))
  return hosts().flatMap((host) => host.sessions.map((s) => ({ ...s, host, since: since.get(`${host.name} ${s.id}`) })))
}

// rows are the sessions of the connected hosts in the order of Activity, which
// is the host's: the tmux popup has the same.
export const rows = () => once('rows', allRows)

function allRows() {
  const at = new Map(sessions().map((s) => [`${s.host.name} ${s.id} ${s.pane}`, s]))
  return (model.state?.rows ?? []).map((r) => ({ ...at.get(`${r.host} ${r.session} ${r.pane}`), sub: r.sub }))
}

export const waiting = () => rows().filter((s) => s.state === 'pending')

// panesOf are a host's panes. A state without them says that they are not
// known, not that there are none: then the host's own answer has them. It is
// undefined when neither does.
export const panesOf = (host) => host.panes ?? model.trees.get(host.name)?.panes?.map((p) => ({ ...p, window: p.window_id, command: p.program }))

// noWindow says why a session has no window to show.
export const noWindow = (host, s) => (s.pane && !panesOf(host) ? 'Its window is not known' : s.pane ? 'Its window is not listed' : 'No tmux pane')

// missing says why a pane or session is not shown: it is gone, or nothing is
// known of the host's panes.
export function missing(host, route) {
  if (!host || route.page === 's' || panesOf(host)) return ['It is no longer there', 'The pane or session was closed.']
  return ['Its window is not known', model.trees.get(host.name)?.error ?? (host.state === 'live' ? `Asking ${host.name} for its windows.` : `${host.name} is not connected.`)]
}

// windows groups a host's panes by tmux session and window. Names, sizes and
// places come from the host's own answer. Until it is there, or when the
// host does not give it, the panes of a window stand side by side.
export function windows(host) {
  const panes = model.trees.get(host.name)?.panes, had = grouped.get(host)
  if (had && had.panes === panes) return had.windows
  const all = group(host)
  grouped.set(host, { panes, windows: all })
  return all
}

const grouped = new WeakMap() // a host of a state -> its windows, with the answer they come from

function group(host) {
  const tree = model.trees.get(host.name)?.panes
  const known = new Map((tree ?? []).map((p) => [p.pane, p]))
  const out = new Map()
  for (const p of panesOf(host) ?? []) {
    const more = known.get(p.pane)
    const place = p.where.slice(0, p.where.lastIndexOf('.'))
    const session = sessionAt(host, p.pane)
    const hidden = p.where.startsWith(HIDDEN)
    let w = out.get(place)
    if (!w) {
      const cut = place.lastIndexOf(':')
      w = { id: `${host.name} ${p.window}`, host, hidden, tmux: place.slice(0, cut), index: Number(place.slice(cut + 1)), name: more?.window ?? `Window ${place.slice(cut + 1)}`, panes: [] }
      out.set(place, w)
    }
    w.panes.push({
      id: p.pane, host, session, hidden: session?.hidden ?? more?.hidden, state: session?.state ?? 'shell',
      number: Number(p.where.slice(p.where.lastIndexOf('.') + 1)),
      name: session?.label ?? more?.name ?? more?.program ?? p.command ?? 'shell',
      program: more?.program ?? p.command, folder: p.folder, ended: more?.ended, exit: more?.exit_code, active: more?.active, zoomed: more?.zoomed,
      box: more && more.width ? [more.left, more.top, more.width, more.height] : undefined,
    })
  }
  for (const w of out.values()) {
    w.panes.sort((a, b) => a.number - b.number)
    if (!w.panes.every((p) => p.box)) w.panes.forEach((p, i) => { p.box = [i * 11, 0, 10, 10] })
    // A zoomed window gives its shown pane the whole size: the others are
    // under it. Side by side they can all be told apart.
    const over = w.panes.some((a, i) => w.panes.some((b, j) => i < j && a.box[0] < b.box[0] + b.box[2] && b.box[0] < a.box[0] + a.box[2] && a.box[1] < b.box[1] + b.box[3] && b.box[1] < a.box[1] + a.box[3]))
    if (over) w.panes.forEach((p, i) => { p.box = [i * 11, 0, 10, 10] })
    w.width = Math.max(...w.panes.map((p) => p.box[0] + p.box[2]))
    w.height = Math.max(...w.panes.map((p) => p.box[1] + p.box[3]))
  }
  return [...out.values()].sort((a, b) => a.hidden - b.hidden || a.tmux.localeCompare(b.tmux) || a.index - b.index)
}

export function windowOf(host, pane) {
  return host && windows(host).find((w) => w.panes.some((p) => p.id === pane))
}

// summary says what goes on in a window, the most urgent first. What a host
// that is not connected had is said as past.
export function summary(w) {
  const [state, words] = nowIn(w)
  return [state, w.host.state === 'live' || state === 'shell' ? words : `${words} then`]
}

function nowIn(w) {
  const n = (state) => w.panes.filter((p) => p.state === state).length
  if (n('pending')) return ['pending', `${n('pending')} needs you`]
  if (n('active')) return ['active', `${n('active')} working`]
  if (n('idle')) return ['idle', n('idle') > 1 ? `${n('idle')} idle` : 'Idle']
  if (n('unknown')) return ['unknown', 'State not known']
  return ['shell', w.panes.length > 1 ? `${w.panes.length} panes, no agent` : w.panes[0].program ?? 'No agent']
}

// sorter gives each session its place in the one order of all lists, which is
// that of the rows. One on a host that is not connected has none: Infinity.
function sorter() {
  const at = once('places', () => new Map((model.state?.rows ?? []).map((r, i) => [`${r.host} ${r.session} ${r.pane}`, i])))
  return (sessions) => Math.min(...sessions.map((s) => at.get(`${s.host.name} ${s.id} ${s.pane}`) ?? Infinity))
}
const inOrder = (a, b) => (a === b ? 0 : a - b) // two that have none are equal

// projects groups the sessions of all hosts by their folder. The same
// project can be below another home on each host, so the last two parts of
// the folder name it.
export function projects() {
  const out = new Map()
  const group = (folder) => {
    const parts = (folder ?? '').split('/').filter(Boolean)
    const key = parts.slice(-2).join('/')
    if (!out.has(key)) out.set(key, { key, name: parts.at(-1) ?? 'No folder', sessions: [], panes: [] })
    return out.get(key)
  }
  for (const s of sessions()) group(s.folder).sessions.push(s)
  for (const host of hosts()) for (const w of windows(host)) for (const p of w.panes) if (!p.session && p.folder) group(p.folder).panes.push({ ...p, window: w })
  const at = sorter()
  const last = (x) => x.sessions.map((s) => s.last_active ?? '').sort().at(-1) ?? ''
  const list = [...out.values()].filter((x) => x.sessions.length)
  for (const x of list) x.sessions.sort((a, b) => inOrder(at([a]), at([b])) || (b.last_active ?? '').localeCompare(a.last_active ?? ''))
  return list.sort((a, b) => inOrder(at(a.sessions), at(b.sessions)) || last(b).localeCompare(last(a)))
}

export const hasAgent = (w) => w.panes.some((p) => p.session)

// parts are the one list of all machines, by how much it needs the user, in
// the order of the rows: what waits, what is pinned, what works, what is idle, what is idle
// for more than a day, and the rest, which stays by place: machine, tmux
// session, window.
const PARTS = [['pending', 'Needs you'], ['pinned', 'Pinned'], ['active', 'Working'], ['idle', 'Idle'], ['older', 'Older'], ['other', 'Other']]
const DAY = 24 * 3600 * 1000

function partOf(x) {
  if (x.state === 'pending') return 'pending'
  if (x.pinned && !x.hidden) return 'pinned'
  if (x.hidden || !['active', 'idle'].includes(x.state)) return 'other'
  return x.state === 'idle' && Date.now() - Date.parse(x.last) > DAY ? 'older' : x.state
}

function sorted() {
  const at = sorter()
  const item = (host, sessions, more) => ({ host, pinned: sessions.some((s) => s.pinned), last: sessions.map((s) => s.last_active ?? '').sort().at(-1) ?? '', at: at(sessions.map((s) => ({ ...s, host }))), ...more })
  const of = (host) => [
    ...windows(host).filter((w) => hasAgent(w) || w.hidden || host.state !== 'live').map((w) => item(host, w.panes.flatMap((p) => p.session ?? []), { key: w.id, w, state: summary(w)[0], hidden: w.hidden })),
    ...host.sessions.filter((s) => !s.pane || !panesOf(host)).map((s) => item(host, [s], { key: `${host.name} ${s.id} ${s.pane}`, s: { ...s, host }, state: s.state, hidden: s.hidden })),
  ]
  const live = hosts().filter((x) => x.state === 'live').flatMap(of)
  const out = PARTS.map(([id, name]) => ({ id, name, items: live.filter((x) => partOf(x) === id) })).filter((p) => p.items.length)
  for (const p of out) if (p.id !== 'other') p.items.sort((a, b) => inOrder(a.at, b.at))
  return [...out, ...hosts().filter((x) => x.state !== 'live').map((x) => ({ id: `away ${x.name}`, name: x.name, away: true, items: of(x) }))]
}

// While the list is held, under the pointer or the keyboard, each row stays
// where it stands and only says what is new. One that is gone keeps its place.
let stands = []
export function parts(held) {
  const now = sorted()
  if (!held || !stands.length) return (stands = now)
  const all = new Map(now.flatMap((p) => p.items).map((x) => [x.key, x]))
  return (stands = stands.map((p) => ({ ...p, items: p.items.map((x) => all.get(x.key) ?? { ...x, gone: true }) })))
}

// inside names the panes of a window. Those with the same name are counted.
export function inside(w) {
  const n = new Map()
  for (const p of w.panes) n.set(p.name, (n.get(p.name) ?? 0) + 1)
  return [...n].map(([name, k]) => (k > 1 ? `${k} ${name}` : name)).join(', ')
}
