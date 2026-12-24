// Now and Machines: what there is, on every host.
import { h, STATES, ago, clock, link, plural, sessionLink, stateTag } from './ui.js'
import { tail } from './screen.js'
import { hosts, model, sessions, summary, toolName, waiting, windowOf, windows } from './model.js'

// map draws a window as its real split layout. It is a picture: the words
// beside it say the same.
export function map(w, chosen) {
  return h('span.map', { 'aria-hidden': 'true' }, w.panes.map((p) => h(`i.${p.state}${p.id === chosen ? '.on' : ''}`, { style: place(p, w) }, STATES[p.state]?.sign ?? '')))
}

export function place(p, w) {
  const pc = (n, of) => `${(100 * n) / of}%`
  return { left: pc(p.box[0], w.width), top: pc(p.box[1], w.height), width: pc(p.box[2], w.width), height: pc(p.box[3], w.height) }
}

// noMap stands where a session has no window to draw.
const noMap = (s) => h(`span.nomap.${s.state}`, { 'aria-hidden': 'true' }, (STATES[s.state] ?? STATES.unknown).sign)

export const goTo = (s) => (s.pane ? link(s.host.name, s.pane) : sessionLink(s.host.name, s.id))

const on = (s) => `${toolName(s.tool)} on ${s.host.name}`

function row(s) {
  const w = s.pane && windowOf(s.host, s.pane)
  return h('a.row', { href: goTo(s), 'data-k': `${s.host.name} ${s.id} ${s.pane}` },
    w ? map(w, s.pane) : noMap(s),
    h('span', {}, h('b', {}, s.name), s.title && h('span.title', {}, s.title), h('span.soft.small', {}, on(s), !s.pane && ', no tmux pane', s.hidden && ', hidden')),
    h('span.soft.small', {}, s.last_active && ago(s.last_active)))
}

export function now() {
  const wait = waiting()
  const live = sessions().filter((s) => s.host.state === 'live')
  const newest = (a, b) => (b.last_active ?? '').localeCompare(a.last_active ?? '')
  const group = (state) => {
    const list = live.filter((s) => s.state === state).sort(newest)
    return list.length > 0 && h('section.group', {}, h('h2', {}, stateTag(state)), list.map(row))
  }
  const away = hosts().filter((x) => x.state !== 'live')
  return h('div.now', {},
    h('div.top', {}, h('h1', {}, wait.length ? `${wait.length} waiting for you` : 'Nothing waits for you')),
    wait.length > 0 && h('div.asks', {}, wait.map((s) => h('article.ask', {},
      h('p.where', {}, h('span.sign', { 'aria-hidden': 'true' }, STATES.pending.sign), ' ', h('b', {}, s.name), `, ${on(s)}`, s.since && `, ${ago(s.since) === 'now' ? 'since just now' : `for ${ago(s.since)}`}`),
      h('p.title', {}, s.title || s.folder?.split('/').pop()),
      s.pane && tail(s.host.name, s.pane),
      h('a.btn', { href: goTo(s), 'data-k': `ask ${s.host.name} ${s.id}` }, 'Open')))),
    group('active'), group('idle'), group('unknown'),
    live.length === 0 && h('p.soft', {}, 'No agent session runs on a connected host.'),
    away.map((x) => h('section.group', {}, h('h2', {}, `${x.name} is not connected`),
      h('p.soft.small', {}, x.seen_at ? `Last heard from at ${clock(x.seen_at)}, ${ago(x.seen_at)} ago. It had ${plural(x.sessions.length, 'session', 'sessions')} then.` : 'Nothing is known of it yet.'))))
}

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
  for (const w of windows(host)) {
    if (out.at(-1)?.title !== tmuxTitle(w)) out.push({ title: tmuxTitle(w), wins: [] })
    out.at(-1).wins.push(w)
  }
  return out
}

const first = (w) => (w.panes.find((p) => p.state === 'pending') ?? w.panes.find((p) => p.active) ?? w.panes[0]).id

export function machines() {
  return h('div', {}, h('div.top', {}, h('h1', {}, 'Machines')), hosts().map((x) => {
    const outside = x.sessions.filter((s) => !s.pane)
    const error = model.trees.get(x.name)?.error
    return h(`section.machine${x.state === 'live' ? '' : '.old'}`, {},
      h('header', {}, h('h2', {}, x.name), h('span.soft.small', {}, hostLine(x))),
      error && x.state === 'live' && h('p.note', {}, `The names and sizes of its windows are missing: ${error}`),
      bySession(x).map((t) => h('div.tsess', {}, h('h3.soft', {}, t.title), h('div.wins', {}, t.wins.map((w) => {
        const [state, words] = summary(w)
        return h('a.win', { href: link(x.name, first(w)), 'data-k': w.id }, map(w), h('b', {}, w.name), h('span.soft.small', {}, STATES[state] && `${STATES[state].sign} `, words, until(w)))
      })))),
      outside.length > 0 && h('div.tsess', {}, h('h3.soft', {}, 'Outside tmux'), outside.map((s) => row({ ...s, host: x }))),
      x.panes.length + outside.length === 0 && h('p.soft', {}, 'No tmux pane and no session.'))
  }))
}

// side is the list that a wide window always shows.
export function side(route) {
  const n = waiting().length
  const nav = (page, text) => h('a.nav', { href: `#${page}`, 'data-k': page, 'aria-current': route.page === page && 'page' }, text)
  return [
    h('div.brand', {}, 'Sunstack'),
    nav('now', ['Now', n > 0 && h('span.count', {}, `${n} waiting`)]), nav('machines', 'Machines'),
    hosts().map((x) => [
      h('h2', {}, x.name, x.state !== 'live' && h('span.soft.small', {}, 'not connected')),
      windows(x).map((w) => {
        const [state, words] = summary(w)
        const here = route.page === 'p' && route.host === x.name && w.panes.some((p) => p.id === route.id)
        return h(`a.row${x.state === 'live' ? '' : '.old'}`, { href: link(x.name, first(w)), 'data-k': w.id, 'aria-current': here && 'page' }, map(w),
          h('span', {}, h('b', {}, w.name), h('span.soft.small', {}, STATES[state] && `${STATES[state].sign} `, words, w.hidden && ', hidden')))
      }),
      x.sessions.filter((s) => !s.pane).map((s) => h('a.row', { href: sessionLink(x.name, s.id), 'data-k': s.id, 'aria-current': route.page === 's' && route.id === s.id && 'page' }, noMap(s),
        h('span', {}, h('b', {}, s.name), h('span.soft.small', {}, `${(STATES[s.state] ?? STATES.unknown).sign} ${(STATES[s.state] ?? STATES.unknown).word}, no pane`)))),
    ]),
  ]
}

export function tabs(route) {
  const n = waiting().length
  const tab = (page, text, here) => h('a', { href: `#${page}`, 'data-k': page, 'aria-current': here && 'page' }, text)
  return [tab('now', ['Now', n > 0 && h('span.count', { 'aria-label': `${n} waiting` }, n)], route.page === 'now'), tab('machines', 'Machines', route.page !== 'now')]
}
