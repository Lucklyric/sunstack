// The question a session waits with, and the user's answer to it. The host
// that has the pane reads the question again before it answers, so what is
// tapped here is the question that was shown, or nothing.
import { h, plural } from './ui.js'
import { model, waiting } from './model.js'

const known = new Map() // host -> { sessions: Map(session -> { ask, why, pane }) } or { error }
const taps = new Map() // question -> { sure, sending, done, error }

const redraw = () => dispatchEvent(new Event('redraw'))

// askAll reads the questions of every host that has a waiting session.
let reading, more
export async function askAll() {
  if (reading) { more = true; return }
  reading = true
  const names = new Set(waiting().map((s) => s.host.name))
  for (const name of known.keys()) if (!names.has(name)) known.delete(name)
  const before = JSON.stringify([...known].map(([k, v]) => [k, v.error, [...v.sessions ?? []]]))
  await Promise.all([...names].map(async (name) => {
    try {
      const res = await fetch(`api/asks?host=${encodeURIComponent(name)}`)
      const v = await res.json()
      known.set(name, res.ok ? { sessions: new Map(v.asks.map((x) => [x.session, x])) } : { error: v.message })
    } catch { /* the connection is lost: what is known stays */ }
  }))
  reading = false
  if (before !== JSON.stringify([...known].map(([k, v]) => [k, v.error, [...v.sessions ?? []]]))) redraw()
  if (more) { more = false; askAll() }
}
setInterval(() => { if (!document.hidden && model.state && waiting().length) askAll() }, 4000)

const asked = (s) => {
  const x = known.get(s.host.name)
  return x?.error ? { why: x.error } : x?.sessions.get(s.id)
}

async function answer(s, ask, choice) {
  const t = { sending: true }
  taps.set(ask.id, t)
  redraw()
  try {
    const res = await fetch('api/answer', {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ host: s.host.name, pane: s.pane, session: s.id, question: ask.id, choice: choice + 1, kind: ask.choices[choice].kind }),
    })
    const v = await res.json()
    if (res.ok || v.reason === 'already_answered') t.done = res.ok ? `Answered: ${ask.choices[choice].text}` : 'It was already answered.'
    else t.error = `Not answered. ${v.message}`
  } catch {
    t.error = 'The connection was lost. Whether it was answered shows when it is back.'
  }
  t.sending = false
  redraw()
  askAll()
}

const change = (text, sign) => text && text.replace(/\n$/, '').split('\n').map((l) => h(`span.${sign === '+' ? 'added' : 'removed'}`, {}, `${sign} ${l}\n`))

// question is what a session asks, with a button for each choice. It gives
// undefined when that is not known (yet), and why it is only for the pane.
export function question(s) {
  const x = asked(s), ask = x?.ask
  if (!ask) return { why: x?.why, known: known.has(s.host.name) }
  const t = taps.get(ask.id) ?? {}
  const key = (i) => `${ask.id} ${i}`
  const sure = t.sure !== undefined && ask.choices[t.sure]
  const button = (c, i) => h(`button.choice.${c.kind}`, {
    'data-k': key(i), disabled: t.sending,
    onclick: () => { if (c.kind === 'keeps') { taps.set(ask.id, { sure: i }); redraw() } else answer(s, ask, i) },
  }, h('span', {}, c.text), c.note && h('span.sub', {}, c.note), c.kind === 'keeps' && h('span.sub', {}, 'Allows more than this once'))
  return {
    el: h('div.question', {},
      h('p.asks-for', {}, ask.title),
      ask.kind === 'command' && h('pre.code', { tabindex: 0 }, ask.about),
      (ask.kind === 'create' || ask.kind === 'edit') && [h('p.file', {}, ask.about), h('pre.code', { tabindex: 0 }, change(ask.removed, '-'), change(ask.added, '+'))],
      (ask.notes ?? []).map((n) => h('p.sub', {}, n)),
      h('div', { role: 'status' }, t.done && h('p.said-so', {}, t.done), t.error && h('p.why', {}, t.error)),
      !t.done && (sure
        ? h('div.choices', {}, h('p', {}, 'This allows more than this once. Tap it again to give it:'),
          h('button.choice.keeps', { 'data-k': key('sure'), disabled: t.sending, onclick: () => answer(s, ask, t.sure) }, h('span', {}, sure.text)),
          h('button.choice.no', { 'data-k': key('back'), onclick: () => { taps.delete(ask.id); redraw() } }, 'Go back'))
        : h('div.choices', {}, ask.choices.map((c, i) => c.kind !== 'text' && button(c, i))))),
    left: ask.choices.some((c) => c.kind === 'text') ? 'To type an answer of your own, open it.' : '',
  }
}

// ---- what happened ----

export const news = { list: [], seen: 0, more: false, read: false }
let last = -1

export async function readNews() {
  if (!model.state || model.state.news === last) return
  last = model.state.news
  try {
    const v = await (await fetch('api/news')).json()
    const older = news.list.filter((n) => v.news.length && n.n < v.news.at(-1).n)
    Object.assign(news, { list: [...v.news, ...older], seen: Math.max(news.seen, v.seen), more: news.more || v.news.length === 100, read: true })
    redraw()
  } catch { last = -1 }
}

export async function olderNews() {
  const v = await (await fetch(`api/news?before=${news.list.at(-1).n}`)).json()
  news.list.push(...v.news)
  news.more = v.news.length === 100
  redraw()
}

// lookedAt keeps the mark of this login. What was new when the page opened
// stays marked until it is left.
export function lookedAt(yes) {
  if (!yes) { news.open = undefined; return }
  if (!news.read) return
  news.open ??= news.seen
  const n = news.list[0]?.n ?? 0
  if (n <= news.seen || document.hidden) return
  news.seen = n
  fetch('api/news/seen', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ n }) }).catch(() => {})
}

// bell counts what waits now, and what is new beside it.
export function bell() {
  const wait = waiting().length, fresh = news.list.filter((n) => n.n > news.seen && n.event !== 'needs_user').length
  return { n: wait + fresh, text: wait + fresh > 99 ? '99+' : String(wait + fresh), say: `Notifications, ${wait} waiting, ${plural(fresh, 'new event', 'new events')}` }
}
