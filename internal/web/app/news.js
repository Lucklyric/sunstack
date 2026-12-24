// Notifications: every question that waits, to answer here, and what
// happened on all hosts.
import { clock, h, link } from './ui.js'
import { found, hostOf, hosts, labels, panesOf, sessionFound, sessions, toolName, waiting } from './model.js'
import { event } from './icons.js'
import { askCard, goTo } from './lists.js'
import { news, olderNews } from './asks.js'
import { can, endedMenu } from './do.js'

const WORDS = {
  needs_user: 'began to wait for you', answered: 'was answered', at_prompt: 'is back at its prompt', turn_ended: 'finished its turn',
  appeared: 'started', gone: 'ended', pane_closed: 'closed', host_lost: 'is not connected', host_back: 'is connected again',
}

function day(iso) {
  const d = new Date(iso), days = Math.round((new Date().setHours(0, 0, 0, 0) - new Date(iso).setHours(0, 0, 0, 0)) / 86400000)
  if (days === 0) return 'Today'
  if (days === 1) return 'Yesterday'
  return d.toLocaleDateString([], { weekday: 'long', month: 'long', day: 'numeric' })
}

// row is one thing that happened. It opens its session or pane, while there
// is one.
function row(n, all) {
  const s = n.session && all.find((x) => x.id === n.session && x.host.name === n.host)
  const on = hostOf(n.host)
  const pane = !s && n.pane && on && panesOf(on)?.some((p) => p.pane === n.pane) && n.event !== 'pane_closed'
  const to = s ? goTo(s) : pane ? link(n.host, n.pane) : undefined
  const isNew = n.n > (news.open ?? news.seen)
  if (n.event === 'not_watched') return h('div.row.event', {}, event(n.event), h('span', {}, h('b', {}, 'Nothing was followed'), h('span.sub', {}, `Sunstack did not run here from ${clock(n.since)}${day(n.since) === day(n.at) ? '' : `, ${day(n.since)}`}`)), h('span.end', {}, clock(n.at)))
  const name = n.session ? (s ? labels(s).name : n.name) : n.event.startsWith('host') ? n.host : `Pane ${n.name}`
  const sub = n.event.startsWith('host') ? 'Machine' : [n.tool && toolName(n.tool), hosts().length > 1 && `on ${n.host}`].filter(Boolean).join(' ')
  const back = !s && n.event === 'gone' && can() && hostOf(n.host)?.state === 'live' // it can be resumed
  return h(to ? 'a.row.event' : back ? 'button.row.event' : 'div.row.event', { href: to, 'data-k': `news ${n.n}`, onclick: back && (() => endedMenu(n)) }, event(n.event),
    h('span', {}, h('b', {}, `${name} ${WORDS[n.event] ?? n.event}`), h('span.sub', {}, sub)),
    h('span.end', {}, clock(n.at), isNew && h('span.new', {}, 'New')))
}

export function notifications() {
  const wait = waiting().filter(sessionFound), all = sessions()
  const list = news.list.filter((n) => found(n.name, n.host, WORDS[n.event], n.tool && toolName(n.tool)))
  const days = []
  for (const n of list) {
    const d = day(n.at)
    if (days.at(-1)?.d !== d) days.push({ d, list: [] })
    days.at(-1).list.push(n)
  }
  return h('div.now', {}, h('div.top', {}, h('h1', {}, 'Notifications')),
    h('section.half', {}, h('h2.part', {}, 'Approvals', wait.length > 0 && h('span.num', {}, wait.length)),
      wait.length ? h('div.asks', {}, wait.map(askCard)) : h('p.soft', {}, 'Nothing waits for you.')),
    h('div.half', {}, days.map((x) => h('section.group', {}, h('h2', {}, x.d), h('div.card', {}, x.list.map((n) => row(n, all))))),
      !list.length && h('p.soft.group', {}, 'Nothing has happened yet since the app is on.'),
      news.more && h('button.wide.older', { 'data-k': 'older', onclick: olderNews }, 'Show earlier')))
}
