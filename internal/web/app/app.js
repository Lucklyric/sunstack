// The page: its connection to the server, and which part is shown.
import { h, swap } from './ui.js'
import { icon, logo } from './icons.js'
import { hosts, model } from './model.js'
import { machines, now, projects, side, tabs } from './lists.js'
import { askAll, bell, lookedAt, readNews } from './asks.js'
import { notifications } from './news.js'
import { readMe } from './do.js'
import { openOverview } from './overview.js'
import { openPane } from './pane.js'
import { calm } from './press.js'
import { sweepTails } from './screen.js'

const $ = (id) => document.getElementById(id)

function route() {
  const [page, host, id] = location.hash.slice(1).split('/').map(decodeURIComponent)
  if (page === 't' && host && id) return { page: 'p', host, id, type: true } // the pane, and the keys go to it
  if (['p', 's', 'o'].includes(page) && host && id) return { page, host, id }
  return { page: LISTS[page] ? page : 'now' }
}

const LISTS = { now, projects, machines, news: notifications }
let open, openAt // the pane or session that is shown

function draw() {
  if (!model.state || document.hidden) return // nobody sees it: it is drawn when it is looked at
  const r = route(), list = Boolean(LISTS[r.page])
  if (list) model.list = r.page
  document.body.classList.toggle('inside', !list)
  held = holds()
  swap($('side'), side(r, held))
  swap($('tabs'), tabs(r))
  lookedAt(r.page === 'news')
  const b = bell()
  $('bell').setAttribute('aria-label', b.say)
  swap($('bell'), icon('bell'), b.n > 0 && h('span.count', {}, b.text))
  if (r.type && !model.me) return // until it is known that the login may
  const at = LISTS[r.page] ? '' : location.hash
  if (at !== openAt && !(at && open?.take(r))) {
    open?.close()
    open = at ? (r.page === 'o' ? openOverview : openPane)(r) : undefined
    if (open) $('main').replaceChildren(...open.el)
  }
  openAt = at
  if (open) open.update()
  else swap($('main'), LISTS[r.page]())
  sweepTails()
}

const redraw = () => calm('page', draw)

// Only Tab goes from one thing to the next: a click shows no frame.
addEventListener('keydown', (e) => { if (e.key === 'Tab') document.documentElement.classList.add('tabbing') }, true)
addEventListener('pointerdown', () => document.documentElement.classList.remove('tabbing'), true)

// ---- the list on the left ----

// It is held while the pointer is over it, or the keyboard is in its rows. A
// click leaves the focus on a row for as long as its window is read: that does
// not hold it. A finger holds it until its tap or its scroll is over.
let over = false, held = false, wait
const holds = () => over || Boolean(document.documentElement.classList.contains('tabbing') && document.activeElement?.closest('#side section'))
const letGo = () => { if (held && !holds()) redraw() }
const leave = (ms) => { clearTimeout(wait); wait = setTimeout(() => { wait = undefined; over = false; letGo() }, ms) }
// Not pointerenter: a browser can say that while the page loads, with no
// pointer there, and then never say that it left.
for (const does of ['pointermove', 'pointerdown']) $('side').addEventListener(does, () => { clearTimeout(wait); wait = undefined; over = true })
$('side').addEventListener('pointerleave', (e) => leave(e.pointerType === 'mouse' ? 0 : 500))
$('side').addEventListener('scroll', () => { if (wait) leave(500) })
$('side').addEventListener('focusout', () => setTimeout(letGo))

// ---- find ----

$('logo').append(logo())
const find = $('find').querySelector('input')
find.addEventListener('input', () => {
  model.find = find.value.trim()
  if (LISTS[route().page]) draw()
  else location.hash = model.list
})
find.addEventListener('keydown', (e) => {
  if (e.key === 'Enter') $('main').querySelector('.ask .btn, .row')?.click()
  if (e.key === 'Escape') { find.value = model.find = ''; find.blur(); draw() }
})
addEventListener('keydown', (e) => {
  if (e.key === '/' && !e.target.closest('input') && !e.metaKey && !e.ctrlKey) { e.preventDefault(); find.focus() }
})

addEventListener('hashchange', () => { const was = open; draw(); if (!open || open !== was) scrollTo(0, 0) })
setInterval(redraw, 30000) // the ages
addEventListener('redraw', redraw)

// ---- the hosts' windows ----

const asked = new Map() // host -> the panes it had when it was asked

async function askWindows() {
  await Promise.all(hosts().map(async (x) => {
    const key = JSON.stringify(x.panes ?? x.sessions.map((s) => [s.pane, s.where]))
    if (x.state !== 'live' || asked.get(x.name) === key) return
    asked.set(x.name, key)
    try {
      const res = await fetch(`api/tree?host=${encodeURIComponent(x.name)}`)
      const v = await res.json()
      model.trees.set(x.name, res.ok ? { panes: v.panes } : { error: v.message })
    } catch {
      asked.delete(x.name) // the connection is lost: again with the next state
      return
    }
    redraw()
  }))
}
// With no panes in the state, only the sessions in it tell of a change. Each
// question is a line in the other host's read log, so not more often.
setInterval(() => {
  const blind = document.hidden ? [] : hosts().filter((x) => !x.panes)
  if (!blind.length) return
  blind.forEach((x) => asked.delete(x.name))
  askWindows()
}, 10000)
// A window's new name is no change of its panes.
setInterval(() => { if (!document.hidden) { asked.clear(); askWindows() } }, 30000)

// ---- the connection ----

let stream, heard = 0, lostAt = 0

function lost(yes) {
  if (yes && !lostAt) lostAt = Date.now()
  if (!yes) lostAt = 0
  $('lost').hidden = !yes
  document.documentElement.classList.toggle('lost', yes)
  if (yes) $('lost').textContent = `Connection lost at ${new Date(lostAt).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })}. What you see is from then. Trying again.`
}

function connect() {
  stream?.close()
  heard = Date.now()
  stream = new EventSource('api/events')
  stream.addEventListener('state', (e) => {
    heard = Date.now()
    lost(false)
    model.state = JSON.parse(e.data)
    redraw()
    askWindows()
    askAll()
    readNews()
  })
  stream.addEventListener('here', () => { heard = Date.now(); lost(false) })
  stream.onerror = () => {
    lost(true)
    if (stream.readyState === EventSource.CLOSED) setTimeout(connect, 3000)
  }
}

// A phone that slept, or a network that went away, says nothing by itself.
setInterval(() => { if (Date.now() - heard > 25000) { lost(true); connect() } }, 5000)
document.addEventListener('visibilitychange', redraw)
document.addEventListener('visibilitychange', () => { if (!document.hidden && Date.now() - heard > 12000) connect() })

readMe()
connect()
$('sheet').addEventListener('click', (e) => { if (e.target === $('sheet')) $('sheet').close() })
addEventListener('hashchange', () => $('sheet').close())
