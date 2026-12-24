// One window with its panes, or one session. It stays as it is while the
// state changes around it: what is read or marked in it is not drawn again.
import { clock, h, link, overviewLink, STATES, stateTag, swap, typeLink } from './ui.js'
import { folderName, hostOf, labels, missing, model, noWindow, sessionAt, toolName, windowOf, windows } from './model.js'
import { icon, sign, tool } from './icons.js'
import { conversation } from './chat.js'
import { place } from './lists.js'
import { liveScreen, tail } from './screen.js'
import { question } from './asks.js'
import { can, closePane, paneMenu, renameWindow, stopTurn } from './do.js'

const desk = matchMedia('(min-width: 900px)')
const cli = (s) => h(`span.cli.${s.tool}`, { 'aria-hidden': 'true' }, tool(s.tool, toolName(s.tool)))
const LIVE = 6 // panes of a wide window that are live at once
let tab = 'screen' // the part that a phone shows

export function openPane(route) {
  const head = h('div.head'), picker = h('div.picker.phone')
  const parts = h('div.seg.phone', { role: 'tablist' }, ['screen', 'chat'].map((x) => h('button', { role: 'tab', onclick: () => { tab = x; update(); if (x === 'chat') chat?.toEnd() }, 'data-tab': x }, x === 'screen' ? 'Screen' : 'Conversation')))
  const fit = h('button.quiet.phone', { onclick: () => { small = !small; update() } })
  const type = h('a.quiet.phone', {}, icon('keys'), 'Type here')
  const tiles = h('div.tiles'), talk = h('section.talk', { 'aria-label': 'Conversation' })
  const quick = h('div.quick', { role: 'group', 'aria-label': 'What it asks' })
  const gone = h('div', { hidden: true })
  const away = h('p.soft', {}, 'Its screen can be shown when the machine is connected.')
  const view = h('div.view', {}, head, quick, parts, tiles, h('div.under.phone', {}, type, fit), talk, picker)
  const shown = new Map() // pane -> its tile
  let chat, chatOf = null, small = false, wanted = new Set()

  function drop(id) { shown.get(id)?.screen?.close(); shown.get(id)?.el.remove(); shown.delete(id) }

  function tile(host, p, live) {
    let t = shown.get(p.id)
    if (t && Boolean(t.screen) !== live) { drop(p.id); t = undefined }
    if (!t) {
      const bar = h('header.desk')
      const screen = live ? liveScreen(host.name, p.id, p.name) : undefined
      t = { bar, screen, el: h('section.tile', {}, bar, screen ? screen.el : h('button.quiet', { onclick: () => { wanted.add(p.id); update() } }, 'Show its screen')) }
      t.el.addEventListener('click', (e) => { if (desk.matches && !getSelection().toString() && !e.target.closest('a, button')) location.hash = link(host.name, p.id) })
      shown.set(p.id, t)
      tiles.append(t.el)
    }
    return t
  }

  const more = (host, w, p) => can() && host.state === 'live' && h('button.round', { 'aria-label': `More for ${p.name}`, 'data-k': `more ${p.id}`, onclick: () => paneMenu(host, w, p, windows(host).filter((o) => o.id !== w.id && !o.hidden)) }, icon('more'))

  // act is one thing to do, in reach in the head of a wide window. A phone has
  // it in the menu.
  const does = (name, words, onclick) => h('button.pill.desk', { 'aria-label': words, title: words, 'data-k': name, onclick }, icon(name), h('span', {}, words))

  function header(host, w, p, s, loose) {
    const live = host.state === 'live', yes = live && can() && w && !w.hidden
    const until = p?.hidden && (p.hidden.until ? `closed, ends at ${clock(p.hidden.until)}` : 'hidden')
    const { name, title } = s ? labels(s) : { name: p.name, title: p.program === p.name ? '' : p.program }
    const project = folderName(s ?? p)
    const at = loose || !w ? noWindow(host, s).replace(/^./, (c) => c.toLowerCase()) : w.hidden ? until : `window ${w.name} in ${w.tmux}`
    const state = s ? stateTag(s.state, !live && host.seen_at) : p.ended && h('span.state', {}, `Ended${p.exit === undefined ? '' : ` with exit code ${p.exit}`}`)
    swap(head, h('a.round.phone', { href: `#${model.list}`, 'aria-label': 'Back', 'data-k': 'back' }, icon('back')),
      s && h(`span.mark.desk.${s.tool}`, { 'aria-hidden': 'true' }, tool(s.tool, toolName(s.tool))),
      h('div.names', {}, h('h1', {}, name), state, title && h('span.title.desk', {}, title),
        h('p.sub', {}, [project !== name && project, s ? `${toolName(s.tool)} on ${host.name}` : `on ${host.name}`].filter(Boolean).join(', '), h(w && !loose && !w.hidden ? 'span.desk' : 'span', {}, `, ${at}`))),
      h('div.acts', {},
        (yes || (loose && live && can())) && h('a.pill.desk', { href: typeLink(host.name, p.id), 'aria-label': 'Type in this pane', title: 'Terminal', 'data-k': 'type' }, icon('keys'), h('span', {}, 'Terminal')),
        yes && s?.state === 'active' && does('stop', 'Stop', () => stopTurn(host.name, p)),
        yes && does('rename', 'Rename', () => renameWindow(host.name, w, p)),
        yes && does('close', 'Close', () => closePane(host.name, p)),
        w && !w.hidden && !loose && live && h('a.round', { href: overviewLink(host.name, p.id), 'aria-label': 'Show every screen of this tmux session', 'data-k': 'all' }, icon('screens')),
        w && !loose && more(host, w, p)),
      !live && h('p.note', {}, `${host.name} is not connected. ${host.seen_at ? `The state is from ${clock(host.seen_at)}.` : ''}`))
  }

  // asks is what a waiting session wants, with the way to answer it: its
  // choices, or the end of its screen and the terminal.
  function asks(host, s, seen) {
    const q = s?.state === 'pending' && host.state === 'live' && question({ ...s, host })
    if (!q || !(q.el || q.known)) return undefined
    const type = (words, cls) => can() && s.pane && h(`a.btn${cls}`, { href: typeLink(host.name, s.pane), 'data-k': 'answer' }, words)
    if (q.el) return [q.el, q.left && type('Type an answer', '.second')]
    return [h('p.asks-for', {}, 'It waits for your answer'), q.why && h('p.sub', {}, `Answer it on its screen: ${q.why}.`), !seen && s.pane && tail(host.name, s.pane), type('Open the terminal', '')]
  }

  function update() {
    const host = hostOf(route.host)
    let w = route.page === 'p' ? windowOf(host, route.id) : undefined
    const s = route.page === 'p' ? sessionAt(host, route.id) : host?.sessions.find((x) => x.id === route.id)
    // A pane whose window is not known has a screen all the same.
    const loose = !w && s?.pane && host.state === 'live' && !model.trees.get(host.name)?.error
    if (loose) w = { panes: [{ id: s.pane, name: labels(s).name, session: s, state: s.state, box: [0, 0, 10, 10] }], width: 10, height: 10 }
    const p = w?.panes.find((x) => x.id === (loose ? s.pane : route.id))
    const there = Boolean(p || s)
    gone.hidden = there
    view.hidden = !there
    if (!there) {
      const [title, why] = missing(host, route)
      swap(gone, h('h1', {}, title), h('p.gone', {}, why), h('a.btn', { href: '#machines', 'data-k': 'machines' }, 'Show machines'))
      ;[...shown.keys()].forEach(drop)
      return
    }
    header(host, w, p, s, loose)
    view.classList.toggle('alone', !w)
    view.classList.toggle('one', w?.panes.length === 1)

    // The panes of the window, to go from one to the next. A swipe does too.
    picker.hidden = !w || w.panes.length < 2
    if (!picker.hidden) {
      swap(picker, w.panes.map((x) => h(`a.${x.state}`, { href: link(host.name, x.id), 'data-k': x.id, 'aria-current': x.id === p.id && 'true' },
        STATES[x.state] && h('i', {}, sign(x.state)), h('span', {}, x.name))))
      picker.querySelector('[aria-current]')?.scrollIntoView({ block: 'nearest', inline: 'nearest' })
    }

    const wide = desk.matches, screens = !w || host.state !== 'live' ? [] : wide ? w.panes : [p]
    parts.hidden = !w || !s
    const chatShown = wide || !w || (s && tab === 'chat')
    parts.querySelectorAll('button').forEach((b) => b.setAttribute('aria-selected', b.dataset.tab === (chatShown ? 'chat' : 'screen')))
    tiles.hidden = !w || (!wide && Boolean(chatShown))
    const q = asks(host, s, !tiles.hidden), came = quick.hidden && Boolean(q)
    quick.hidden = !q
    swap(quick, q)
    fit.hidden = tiles.hidden || wide || !screens.length
    type.hidden = fit.hidden || !can() || Boolean(w?.hidden)
    if (p) type.href = typeLink(host.name, p.id)
    fit.textContent = small ? 'Show it at reading size' : 'Fit its whole width'
    talk.hidden = !chatShown

    for (const id of [...shown.keys()]) if (!screens.some((x) => x.id === id)) drop(id)
    const live = new Set([p, ...screens].filter(Boolean).slice(0, LIVE + 1).map((x) => x.id))
    for (const x of screens) {
      const t = tile(host, x, live.has(x.id) || wanted.has(x.id))
      Object.assign(t.el.style, wide ? place(x, w) : { left: '', top: '', width: '', height: '' })
      t.el.className = `tile ${x.state}${wide && x.id === p.id ? ' sel' : ''}`
      swap(t.bar, h('a', { href: link(host.name, x.id), 'data-k': `t${x.id}`, 'aria-current': x.id === p.id && 'true' }, x.session && cli(x.session), x.name), h('span', {}, x.session ? [sign(x.state), ` ${STATES[x.state].word}`] : x.ended ? 'Ended' : x.program !== x.name ? x.program ?? '' : ''), w.panes.length > 1 && more(host, w, x))
      if (t.screen && !wide && t.screen.el.classList.contains('fit') !== small) t.screen.fit(small)
      if (t.screen && wide && t.screen.el.classList.contains('fit')) t.screen.fit(false)
    }
    if (w && host.state !== 'live') tiles.append(away)
    else away.remove()

    if ((s?.id ?? '') !== chatOf) {
      chat?.close()
      chatOf = s?.id ?? ''
      chat = s?.id ? conversation(host.name, s.id) : undefined
      talk.replaceChildren(...(chat ? [chat.el, chat.write] : [h('p.soft', {}, s ? 'This session has no record yet.' : 'No agent runs in this pane, so there is no conversation.')]))
    }
    // It is where the message box would be, or above the screen on a phone.
    if (chatShown && chat ? quick.previousSibling !== chat.el : quick.previousSibling !== head) (chatShown && chat ? chat.el : head).after(quick)
    if (came && chatShown) chat?.toEnd()
    chat?.update(s, host)
    view.classList.toggle('talking', !wide && Boolean(chatShown) && Boolean(chat))
  }

  // A swipe to the side goes to the next pane, and before the first one back
  // to the list. A screen that is wider than the phone scrolls first.
  let from
  view.addEventListener('touchstart', (e) => {
    const t = e.touches[0], box = e.target.closest('.term, .code, .picker')
    from = e.touches.length === 1 ? { x: t.clientX, y: t.clientY, box, left: box?.scrollLeft } : undefined
  }, { passive: true })
  view.addEventListener('touchend', (e) => {
    const t = e.changedTouches[0], was = from
    from = undefined
    if (!was || desk.matches || was.box?.classList.contains('picker')) return
    const x = t.clientX - was.x
    if (Math.abs(x) < 70 || Math.abs(x) < 2 * Math.abs(t.clientY - was.y) || (was.box && was.box.scrollLeft !== was.left)) return
    const panes = windowOf(hostOf(route.host), route.id)?.panes ?? []
    const next = panes.findIndex((p) => p.id === route.id) + (x < 0 ? 1 : -1)
    if (panes[next]) location.hash = link(route.host, panes[next].id)
    else if (x > 0) location.hash = model.list
  }, { passive: true })

  desk.addEventListener('change', update)
  return {
    el: [view, gone],
    update,
    // take goes to another pane of the same window without a new page.
    take(next) {
      const host = hostOf(next.host)
      if (route.page !== 'p' || next.page !== 'p' || next.host !== route.host || !host || windowOf(host, next.id)?.id !== windowOf(host, route.id)?.id) return false
      route = next
      update()
      return true
    },
    close() { chat?.close(); [...shown.keys()].forEach(drop); desk.removeEventListener('change', update) },
  }
}
