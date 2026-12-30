// The lists. Each answers its own question: Activity, which agent needs me;
// Projects, how the work in a folder stands on every host; Machines, what is
// open in tmux, by host, tmux session and window.
import { h, STATES, ago, clock, link, overviewLink, plural, sessionLink, stateTag } from './ui.js'
import { icon, logo, sign, tool } from './icons.js'
import { tail } from './screen.js'
import { bell, question } from './asks.js'
import { can, newTmux, startMenu, tmuxMenu } from './do.js'
import { folderName, found, hasAgent, hosts, inside, model, panesOf, parts, projects as byProject, rows, sessionFound, summary, toolName, waiting, windowFound, windowOf, windows } from './model.js'

// map draws a window as its real split layout. It is a picture: the words
// beside it say the same.
export function map(w, chosen) {
  return h('span.map', { 'aria-hidden': 'true' }, w.panes.map((p) => h(`i.${p.state}${p.id === chosen ? '.on' : ''}`, { style: place(p, w) }, STATES[p.state] && sign(p.state))))
}

export function place(p, w) {
  const pc = (n, of) => `${(100 * n) / of}%`
  return { left: pc(p.box[0], w.width), top: pc(p.box[1], w.height), width: pc(p.box[2], w.width), height: pc(p.box[3], w.height) }
}

// mark stands for an agent session, as the map does for a window: its CLI,
// and its state in the corner. The words beside it say the same.
export const mark = (s) => h(`span.mark.${s.tool}.${s.host?.state === 'live' ? s.state : 'then'}`, { 'aria-hidden': 'true' }, tool(s.tool, toolName(s.tool)), h('i', {}, sign(s.state)))

export const goTo = (s) => (s.pane ? link(s.host.name, s.pane) : sessionLink(s.host.name, s.id))

const on = (s) => (hosts().length > 1 ? `${toolName(s.tool)} on ${s.host.name}` : toolName(s.tool))
const age = (iso) => iso && h('span.age', {}, ago(iso))

// where says in which window a session is.
function where(s) {
  if (!s.pane) return panesOf(s.host) && s.state !== 'unknown' ? ', no tmux pane' : ', tmux pane not known'
  if (s.hidden) return ', hidden'
  const w = windowOf(s.host, s.pane)
  return w && `, ${w.name}`
}

// row is one agent session.
function row(s, withState, among) {
  return h('a.row', { href: goTo(s), 'data-k': `${s.host.name} ${s.id} ${s.pane}` }, mark(s),
    h('span.words', {}, h('b', {}, s.pinned && !among && h('span.pinned', { role: 'img', 'aria-label': 'Pinned' }, icon('pin')), s.label), s.detail && h('span.title', { title: s.detail }, s.detail), h('span.sub', {}, s.sub ?? on(s), where(s))),
    h('span.end', {}, withState && stateTag(s.state, s.host.state !== 'live' && s.host.seen_at), age(s.last_active)))
}

const nothing = () => model.find && h('p.soft', {}, `Nothing here has “${model.find}” in it.`)

// askCard is a session that waits: its question with the choices, or the end
// of its screen when only its window can answer it.
export function askCard(s) {
  const q = question(s)
  return h('article.ask', {},
    h('div.who', {}, mark(s), h('span', {}, h('b', {}, s.label), h('span.sub', {}, on(s))), s.since && h('span.chip', {}, ago(s.since) === 'now' ? 'just now' : ago(s.since))),
    h('p.title', {}, s.detail || folderName(s)),
    q.el ?? (s.pane && tail(s.host.name, s.pane)),
    q.why && h('p.sub.only', {}, `Answer it in its window: ${q.why}.`), q.left && h('p.sub.only', {}, q.left),
    h(q.el ? 'a.btn.second' : 'a.btn', { href: goTo(s), 'data-k': `ask ${s.host.name} ${s.id}` }, 'Open'))
}

// ---- Activity ----

export function now() {
  const every = waiting(), wait = every.filter(sessionFound)
  const live = rows()
  const shown = live.filter(sessionFound)
  const top = shown.filter((s) => s.pinned && s.state !== 'pending')
  const group = (state) => {
    const list = shown.filter((s) => s.state === state && !s.pinned)
    return list.length > 0 && h('section.group', {}, h('h2', {}, STATES[state].word, h('span.num', {}, list.length)), h('div.card', {}, list.map((s) => row(s))))
  }
  const away = hosts().filter((x) => x.state !== 'live' && found(x.name))
  return h('div.now', {},
    h('div.top', {}, h('h1', {}, every.length ? `${every.length} waiting for you` : 'Nothing waits for you')),
    wait.length > 0 && h('div.asks', {}, wait.map(askCard)),
    top.length > 0 && h('section.group', {}, h('h2', {}, 'Pinned', h('span.num', {}, top.length)), h('div.card', {}, top.map((s) => row(s, true, true)))),
    group('active'), group('idle'), group('unknown'),
    live.length === 0 && h('p.soft', {}, 'No agent session runs on a connected host.'),
    shown.length === 0 && nothing(),
    away.map((x) => h('section.group', {}, h('h2', {}, `${x.name} is not connected`),
      h('p.soft.small', {}, x.seen_at ? `Last heard from at ${clock(x.seen_at)}, ${ago(x.seen_at)} ago. It had ${plural(x.sessions.length, 'session', 'sessions')} then.` : 'Nothing is known of it yet.'))))
}

// room says how many columns of a wide page a group with n rows takes.
const room = (n) => (n > 8 ? '.all' : n > 3 ? '.two' : '')

// ---- Projects ----

const SHELLS = ['zsh', 'bash', 'fish', 'sh']

// places are where the project is, on the hosts that are connected.
function places(x) {
  const out = new Map()
  for (const p of [...x.sessions, ...x.panes]) if (p.folder && p.host.state === 'live') out.set(`${p.host.name} ${p.folder}`, { host: p.host.name, folder: p.folder })
  return [...out.values()]
}

export function projects() {
  const list = byProject().map((x) => ({ ...x, sessions: found(x.key) ? x.sessions : x.sessions.filter(sessionFound) })).filter((x) => x.sessions.length)
  return h('div', {}, h('div.top', {}, h('h1', {}, 'Projects')),
    h('div.groups', {}, list.map((x) => {
      const other = x.panes.filter((p) => !SHELLS.includes(p.name)), shells = x.panes.length - other.length
      const on = [...new Set(x.sessions.map((s) => s.host.name))]
      return h(`section.group${room(x.sessions.length)}`, {},
        h('div.line', {}, h('h2', {}, x.name, hosts().length > 1 && h('span.sub', {}, on.join(', '))), can() && places(x).length > 0 && h('button.round.small-round', { 'aria-label': `Start a session in ${x.name}`, 'data-k': `start ${x.key}`, onclick: () => startMenu(x.name, places(x)) }, icon('plus'))),
        h('div.card', {}, x.sessions.map((s) => row(s, true)),
          x.panes.length > 0 && h('p.more', {}, 'Also open here: ', other.map((p, i) => [i > 0 && ', ', h('a', { href: link(p.host.name, p.id), 'data-k': `also ${p.host.name} ${p.id}` }, p.name)]), shells > 0 && `${other.length ? ' and ' : ''}${plural(shells, 'plain shell', 'plain shells')}`)))
    })),
    list.length === 0 && (nothing() || h('p.soft', {}, 'No agent session yet.')))
}

// ---- Machines ----

function hostLine(x) {
  if (x.state === 'live') return x.you ? 'Connected, serves this page' : 'Connected'
  return x.seen_at ? `Not connected. This is from ${clock(x.seen_at)}, ${ago(x.seen_at)} ago` : 'Not connected'
}

// until says when a closed pane ends. One that was only hidden stays.
function until(w) {
  const end = w.panes.find((p) => p.hidden?.until)?.hidden.until
  return end && `, ends at ${clock(end)}`
}

const tmuxTitle = (w) => (w.hidden ? 'Hidden panes' : w.tmux)

function bySession(host) {
  const out = []
  for (const w of windows(host).filter((x) => windowFound(x) && (model.shells || model.find || x.hidden || host.state !== 'live' || hasAgent(x)))) {
    if (out.at(-1)?.title !== tmuxTitle(w)) out.push({ title: tmuxTitle(w), wins: [] })
    out.at(-1).wins.push(w)
  }
  return out
}

const first = (w) => (w.panes.find((p) => p.state === 'pending') ?? w.panes.find((p) => p.active) ?? w.panes[0]).id

// win is one tmux window: its layout, its name and the panes in it.
function win(x, w) {
  const [state, words] = summary(w)
  return h('a.row.win', { href: link(x.name, first(w)), 'data-k': w.id }, map(w),
    h('span', {}, h('b', {}, w.name), h('span.sub', {}, inside(w), until(w))),
    h('span.end', {}, STATES[state] && h(`span.state.${x.state === 'live' ? state : 'then'}`, {}, sign(state), ` ${words}`)))
}

export function machines() {
  const list = hosts().map((x) => {
    const own = x.sessions.map((s) => ({ ...s, host: x })).filter(sessionFound)
    return { x, tmux: bySession(x), outside: own.filter((s) => !s.pane), unknown: panesOf(x) ? [] : own.filter((s) => s.pane) }
  })
  const shells = model.find ? 0 : hosts().filter((x) => x.state === 'live').flatMap(windows).filter((w) => !w.hidden && !hasAgent(w)).length
  const shown = model.find ? list.filter((m) => m.tmux.length + m.outside.length + m.unknown.length) : list
  return h('div', {}, h('div.top', {}, h('h1', {}, 'Machines')), shown.map(({ x, tmux, outside, unknown }) => {
    const error = model.trees.get(x.name)?.error
    return h(`section.machine${x.state === 'live' ? '' : '.old'}`, {},
      h('header.line', {}, h('div', {}, h('h2', {}, x.name), h('span.sub', {}, hostLine(x))), can() && x.state === 'live' && h('button.round.small-round', { 'aria-label': `New tmux session on ${x.name}`, 'data-k': `new ${x.name}`, onclick: () => newTmux(x) }, icon('plus'))),
      error && x.state === 'live' && h('p.note', {}, `${panesOf(x) ? 'The names and sizes of its windows are missing' : 'Its windows are not known'}: ${error}`),
      h('div.groups', {}, tmux.map((t) => h(`div.group${room(t.wins.length)}`, {},
        h('h3', {}, t.title, !t.wins[0].hidden && x.state === 'live' && h('a.quiet', { href: overviewLink(x.name, first(t.wins[0])), 'data-k': `all ${x.name} ${t.title}`, 'aria-label': `Show the screens of ${t.title}` }, icon('screens'), 'Screens'), can() && !t.wins[0].hidden && x.state === 'live' && h('button.quiet', { 'aria-label': `More for ${t.title}`, 'data-k': `tmux ${x.name} ${t.title}`, onclick: () => tmuxMenu(x, t.title) }, icon('more'))),
        h('div.card', {}, t.wins.map((w) => win(x, w))))),
      unknown.length > 0 && h(`div.group${room(unknown.length)}`, {}, h('h3', {}, 'Window not known'), h('div.card', {}, unknown.map((s) => row(s, true)))),
      outside.length > 0 && h(`div.group${room(outside.length)}`, {}, h('h3', {}, 'Outside tmux'), h('div.card', {}, outside.map((s) => row(s, true))))),
      x.sessions.length === 0 && !panesOf(x)?.length && h('p.soft', {}, panesOf(x) ? 'No tmux pane and no session.' : 'No session. Its tmux panes are not known.'))
  }), shown.length === 0 && nothing(),
  shells > 0 && h('button.wide', { 'data-k': 'shells', onclick: () => { model.shells = !model.shells; dispatchEvent(new Event('redraw')) } }, model.shells ? 'Hide the windows with no agent' : `Show ${plural(shells, 'window', 'windows')} with no agent`))
}

// ---- the ways between them ----

const PAGES = [['now', 'Activity'], ['projects', 'Projects'], ['machines', 'Machines']]

// The fold of what is idle for long: this device keeps whether it is open.
const FOLD = 'sunstack older'
let unfolded = false
try { unfolded = localStorage.getItem(FOLD) === 'open' } catch { /* the browser keeps nothing */ }
function fold() {
  unfolded = !unfolded
  try { localStorage.setItem(FOLD, unfolded ? 'open' : 'closed') } catch { /* until the page is closed */ }
  dispatchEvent(new Event('redraw'))
}

// sideRow is a window, or a session with no window to show.
function sideRow(x, here, twice) {
  const { host, w, s } = x
  const name = w?.name ?? s.label
  if (x.gone) return h('div.row.old', {}, w ? map(w) : mark(s), h('span', {}, h('b', {}, name), h('span.sub', {}, 'No longer listed')))
  const [state, words] = w ? summary(w) : [s.state, `${(STATES[s.state] ?? STATES.unknown).word}${host.state === 'live' ? '' : ' then'}`]
  const place = w && !w.hidden && twice.has(name) && ` in ${w.tmux}`
  const at = [hosts().length > 1 && ` on ${host.name}`, x.hidden ? ', hidden' : s && `, ${s.pane ? 'window not known' : panesOf(host) ? 'no pane' : 'pane not known'}`].filter(Boolean).join('')
  return h(`a.row${host.state === 'live' ? '' : '.old'}`, { href: w ? link(host.name, first(w)) : goTo(s), 'data-k': x.key, title: `${name}${place || ''}: ${words}${at}`, 'aria-current': here && 'page' }, w ? map(w) : mark(s),
    h('span', {}, h('b', {}, name, place && h('span.sub', {}, place)), h('span.sub', {}, STATES[state] && w && [sign(state), ' '], words, at)))
}

let out = new Set() // the rows that stand outside the closed fold

// side is the list that a wide window always shows. When it is held, no row
// changes its place.
export function side(route, held) {
  const n = waiting().length
  const list = parts(held)
  const isHere = ({ host, w, s }) => route.host === host.name && (w ? (route.page === 'p' || route.page === 'o') && w.panes.some((p) => p.id === route.id) : route.page === 's' ? route.id === s.id : route.page === 'p' && route.id === s.pane)
  const names = list.flatMap((p) => p.items).filter((x) => x.w && !x.gone).map((x) => x.w.name)
  const twice = new Set(names.filter((name, i) => names.indexOf(name) !== i))
  if (!held) out = new Set()
  for (const p of list) for (const x of p.items) if (isHere(x)) out.add(x.key)
  return [
    h('div.brand', {}, logo(), 'Sunstack'),
    PAGES.map(([page, text]) => h('a.nav', { href: `#${page}`, 'data-k': page, 'aria-current': route.page === page && 'page' }, icon(page), h('span', {}, text), page === 'now' && n > 0 && h('span.count', {}, `${n} waiting`))),
    h('a.nav', { href: '#news', 'data-k': 'news', 'aria-current': route.page === 'news' && 'page' }, icon('bell'), h('span', {}, 'Notifications'), bell().n > 0 && h('span.num', {}, bell().text)),
    list.map((p) => {
      const older = p.id === 'older'
      return h('section', { 'data-part': p.id },
        h('h2', {}, older ? h('button.fold', { 'data-k': 'older', 'aria-expanded': String(unfolded), onclick: fold }, p.name, h('span.num', {}, p.items.length), icon('open')) : p.name, p.away && hosts().some((x) => x.name === p.name && x.state !== 'live') && h('span.sub', {}, 'not connected')),
        p.items.filter((x) => !older || unfolded || out.has(x.key)).map((x) => sideRow(x, isHere(x), twice)))
    }),
  ]
}

export function tabs(route) {
  const n = waiting().length
  return PAGES.map(([page, text]) => h('a', { href: `#${page}`, 'data-k': page, 'aria-current': (route.page === page) && 'page' }, icon(page), text, page === 'now' && n > 0 && h('span.count', { 'aria-label': `${n} waiting` }, n)))
}
