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

// labels are the words for a session. One that has no name of its own is
// called after its folder: then its title says more.
export const folderName = (s) => s.folder?.split('/').filter(Boolean).pop() ?? ''
export function labels(s) {
  const folder = folderName(s)
  const title = s.title?.startsWith(`${folder}/`) ? s.title.slice(folder.length + 1) : s.title
  return title && s.name === folder ? { name: title, folder } : { name: s.name, title: title === s.name ? '' : title }
}

export const sessionFound = (s) => found(s.name, s.title, s.folder, s.team, s.host.name, toolName(s.tool))
export const windowFound = (w) => found(w.name, w.tmux, w.host.name, w.panes.map((p) => [p.name, p.program, p.session?.title]))

export const hosts = () => model.state?.hosts ?? []
export const hostOf = (name) => hosts().find((x) => x.name === name)
export const toolName = (tool) => model.state?.tools?.[tool] ?? tool
export const sessionAt = (host, pane) => host?.sessions.find((s) => s.pane === pane)

// sessions are those of every host, each with its host and, when it waits,
// since when.
export function sessions() {
  const since = new Map((model.state?.waiting ?? []).map((w) => [`${w.host} ${w.session}`, w.since]))
  return hosts().flatMap((host) => host.sessions.map((s) => ({ ...s, host, since: since.get(`${host.name} ${s.id}`) })))
}

export function waiting() {
  return sessions()
    .filter((s) => s.state === 'pending' && s.host.state === 'live')
    .sort((a, b) => (a.since ?? '9').localeCompare(b.since ?? '9'))
}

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
      name: (session && labels(session).name) ?? more?.name ?? more?.program ?? p.command ?? 'shell',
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

// projects groups the sessions of all hosts by their folder. The same
// project can be below another home on each host, so the last two parts of
// the folder name it.
const URGENT = ['pending', 'active', 'idle', 'unknown']
export function projects() {
  const out = new Map()
  const at = (folder) => {
    const parts = (folder ?? '').split('/').filter(Boolean)
    const key = parts.slice(-2).join('/')
    if (!out.has(key)) out.set(key, { key, name: parts.at(-1) ?? 'No folder', sessions: [], panes: [] })
    return out.get(key)
  }
  for (const s of sessions()) at(s.folder).sessions.push(s)
  for (const host of hosts()) for (const w of windows(host)) for (const p of w.panes) if (!p.session && p.folder) at(p.folder).panes.push({ ...p, window: w })
  const rank = (x) => Math.min(9, ...x.sessions.filter((s) => s.host.state === 'live').map((s) => URGENT.indexOf(s.state)))
  const last = (x) => x.sessions.map((s) => s.last_active ?? '').sort().at(-1) ?? ''
  const list = [...out.values()].filter((x) => x.sessions.length)
  for (const x of list) x.sessions.sort((a, b) => URGENT.indexOf(a.state) - URGENT.indexOf(b.state) || (b.last_active ?? '').localeCompare(a.last_active ?? ''))
  return list.sort((a, b) => rank(a) - rank(b) || last(b).localeCompare(last(a)))
}

export const hasAgent = (w) => w.panes.some((p) => p.session)

// inside names the panes of a window. Those with the same name are counted.
export function inside(w) {
  const n = new Map()
  for (const p of w.panes) n.set(p.name, (n.get(p.name) ?? 0) + 1)
  return [...n].map(([name, k]) => (k > 1 ? `${k} ${name}` : name)).join(', ')
}
