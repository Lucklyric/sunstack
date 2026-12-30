// One window with its panes, or one session. Each pane shows its screen, its
// conversation, or its terminal: a click on the screen puts that there. What
// is read or marked stays as it is while the state changes around it.
import { clock, h, link, overviewLink, STATES, stateTag, swap } from './ui.js'
import { folderName, hostOf, labels, missing, model, noWindow, sessionAt, toolName, windowOf, windows } from './model.js'
import { icon, sign, tool } from './icons.js'
import { conversation } from './chat.js'
import { place as placeOf } from './lists.js'
import { liveScreen, tail } from './screen.js'
import { loadTerminal, typing } from './term.js'
import { question } from './asks.js'
import { can, closePane, paneMenu, renameWindow, setPin, stopTurn } from './do.js'

const desk = matchMedia('(min-width: 900px)')
const cli = (s) => h(`span.cli.${s.tool}`, { 'aria-hidden': 'true' }, tool(s.tool, toolName(s.tool)))
let pressed = false
addEventListener('pointerdown', () => { pressed = true }, true)
for (const up of ['pointerup', 'pointercancel']) addEventListener(up, () => { pressed = false }, true)

const LIVE = 7 // panes of a wide window that are live at once, beside the chosen one
const talks = new Set() // the panes that show their conversation, by host
let small = false // on a phone, screens at their whole width: kept for the next ones too
try { small = localStorage.getItem('whole') === 'yes' } catch { /* not kept */ }
const old = new Map() // why a host's panes cannot be typed into

export function openPane(route) {
  const head = h('div.head'), picker = h('div.picker')
  const parts = h('div.seg', { role: 'tablist' }, ['screen', 'chat'].map((x) => h('button', { role: 'tab', onclick: () => talk(route.id, x === 'chat'), 'data-tab': x }, x === 'screen' ? 'Screen' : 'Conversation')))
  const fit = h('button.round', { onclick: () => { small = !small; try { localStorage.setItem('whole', small ? 'yes' : 'no') } catch { /* not kept */ } update() } })
  const type = h('button.type', { onclick: () => typeIn(route.id) }, icon('keys'), h('span', {}, 'Type here'))
  const dock = h('div.dock.phone', {}, picker, type) // of a phone, in reach of the thumb
  const tiles = h('div.tiles'), gone = h('div', { hidden: true })
  const quick = h('div.quick', { role: 'group', 'aria-label': 'What it asks' }) // of a phone's screen
  const away = h('p.soft', {}, 'Its screen can be shown when the machine is connected.')
  const view = h('div.view', {}, head, quick, h('div.shows.phone', {}, parts, fit), tiles, dock)
  const shown = new Map() // pane, or a session with none -> its tile
  let typed = route.type ? route.id : '' // the pane that has the keys. Only the user gives them to one
  let big = false

  const key = (id) => `${route.host} ${id}`
  function typeIn(id) {
    typed = id
    talks.delete(key(id))
    if (id === route.id) update()
    else location.hash = link(route.host, id)
  }
  function talk(id, yes) {
    if (yes) { talks.add(key(id)); if (typed === id) typed = '' } else talks.delete(key(id))
    update()
    if (yes) shown.get(id)?.chat?.toEnd()
  }
  function leave(id, keyboard) {
    if (typed !== id) return
    typed = ''
    update()
    if (keyboard) shown.get(id)?.screen?.el.focus()
  }

  function drop(id) { const t = shown.get(id); t?.close?.(); t?.el.remove(); shown.delete(id) }

  function tile(id) {
    if (shown.has(id)) return shown.get(id)
    const place = h('div.place'), bar = h('header.desk'), ask = h('div.quick', { role: 'group', 'aria-label': 'What it asks' }), note = h('p.says', { role: 'status', hidden: true }), body = h('div.body')
    const t = { place, bar, ask, note, body, el: h('section.tile', {}, bar, body) }
    // A click types there, unless it ends a selection.
    t.el.addEventListener('click', (e) => {
      if (getSelection().toString() || e.target.closest('a, button, textarea, .here')) return
      if (t.kind === 'screen' && t.may && e.target.closest('.term')) typeIn(id)
      else if (desk.matches && id !== route.id) location.hash = link(route.host, id)
    })
    body.addEventListener('keydown', (e) => { if (e.key === 'Enter' && t.kind === 'screen' && t.may && e.target.matches('.term')) { e.preventDefault(); typeIn(id) } })
    // The buttons of the panes do not take the keys away from a terminal.
    for (const x of [bar, ask]) x.addEventListener('mousedown', (e) => { if (typed) e.preventDefault() })
    // Who goes to something else has left it. Another window of the browser
    // or of the computer is not that, nor a phone that puts its keyboard away.
    // A click that takes the focus comes first: its button is drawn again.
    body.addEventListener('focusout', () => {
      const look = () => setTimeout(() => { if (t.kind === 'type' && desk.matches && document.hasFocus() && !t.term.has(document.activeElement)) leave(id) })
      if (pressed) addEventListener('pointerup', look, { once: true })
      else look()
    })
    shown.set(id, t)
    tiles.append(t.el)
    return t
  }

  // fill puts into a tile what it is to show, when that is another thing.
  function fill(t, host, p, kind) {
    const is = kind === 'chat' ? `chat ${p.session.id}` : kind
    if (t.is === is) return
    const close = t.close, before = t.place.isConnected ? [...t.place.children] : []
    Object.assign(t, { is, kind, chat: undefined, screen: undefined, term: undefined, close: undefined })
    if (kind === 'type') { // the screen stays until the terminal has its own
      t.note.hidden = true
      t.term = typing({ host: host.name, pane: p.id, phone: !desk.matches, leave: (keyboard) => leave(p.id, keyboard === true),
        ready() { before.forEach((x) => x.remove()) }, // its last screen is there until then
        refused(reason, message) {
          if (reason === 'old_version') old.set(host.name, `${host.name} runs an older version of Sunstack. Update it there to type here. Its conversation takes messages.`)
          t.note.textContent = old.get(host.name) ?? message
          t.note.hidden = false
          leave(p.id)
        } })
      const term = t.term
      t.close = () => { term.close(); close?.() }
      if (!t.place.isConnected) t.body.replaceChildren(t.place, t.note, t.ask)
      t.place.append(term.el)
      t.ask.before(...term.beside)
      term.open()
      return
    }
    if (kind === 'chat') {
      t.chat = conversation(host.name, p.session.id)
      t.close = t.chat.close
      t.body.replaceChildren(t.chat.el, t.ask, t.chat.choices, t.chat.write)
    } else if (kind === 'screen') {
      t.screen = liveScreen(host.name, p.id, p.name)
      t.close = t.screen.close
      t.place.replaceChildren(t.screen.el)
      t.body.replaceChildren(t.place, t.note, t.ask)
      if (!desk.matches) t.screen.watch()
    } else t.body.replaceChildren(kind === 'none' ? h('p.soft', {}, 'This session has no record yet.') : h('button.quiet', { onclick: () => { location.hash = link(host.name, p.id) } }, 'Show its screen'))
    close?.()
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
      h(`div.names${w && !loose && !w.hidden ? '.short' : ''}`, {}, h('h1', {}, s && h('span.phone', { role: 'img', 'aria-label': toolName(s.tool) }, cli(s)), name), state, title && h('span.title.desk', {}, title),
        h('p.sub', {}, h('span.what', {}, project !== name && project && `${project}, `, s && `${toolName(s.tool)} `), `on ${host.name}`, h(w && !loose && !w.hidden ? 'span.desk' : 'span', {}, `, ${at}`))),
      h('div.acts', {},
        // With no window there is no menu that has it on a phone.
        live && can() && s?.id && h(`button.pill${w && !loose ? '.desk' : ''}`, { 'aria-label': s.pinned ? 'Unpin' : 'Pin', title: s.pinned ? 'Unpin' : 'Pin it to the top of the lists', 'aria-pressed': String(Boolean(s.pinned)), 'data-k': 'pin', onclick: () => setPin(host.name, s, !s.pinned) }, icon('pin'), h('span', {}, s.pinned ? 'Unpin' : 'Pin')),
        yes && s?.state === 'active' && does('stop', 'Stop', () => stopTurn(host.name, p)),
        yes && does('rename', 'Rename', () => renameWindow(host.name, w, p)),
        yes && does('close', 'Close', () => closePane(host.name, p)),
        w && !w.hidden && !loose && live && h('a.round', { href: overviewLink(host.name, p.id), 'aria-label': 'Show every screen of this tmux session', 'data-k': 'all' }, icon('screens')),
        w && !loose && more(host, w, p)),
      !live && h('p.note', {}, `${host.name} is not connected. ${host.seen_at ? `The state is from ${clock(host.seen_at)}.` : ''}`))
  }

  // asks is what a waiting session wants, with the way to answer it: its
  // choices, or why only its terminal can answer it. brief is beside its
  // screen, which has the question.
  function asks(host, p, brief) {
    const s = p?.session, q = s?.state === 'pending' && host.state === 'live' && question({ ...s, host })
    if (!q || !(q.el || q.known)) return undefined
    const open = (words, cls) => can() && s.pane && h(`button.btn${cls}`, { onclick: () => typeIn(p.id), 'data-k': 'answer' }, words)
    if (q.el) return [q.el, !brief && q.left && open('Type an answer', '.second')]
    return [h('p.asks-for', {}, 'It waits for your answer'), q.why && h('p.sub', {}, `Answer it on its screen: ${q.why}.`), !brief && s.pane && tail(host.name, s.pane), open('Type there', '')]
  }

  function update() {
    const host = hostOf(route.host)
    let w = route.page === 'p' ? windowOf(host, route.id) : undefined
    const s = route.page === 'p' ? sessionAt(host, route.id) : host?.sessions.find((x) => x.id === route.id)
    // A pane whose window is not known has a screen all the same.
    const loose = !w && s?.pane && host.state === 'live' && !model.trees.get(host.name)?.error
    if (loose) w = { panes: [{ id: s.pane, name: labels(s).name, session: s, state: s.state, box: [0, 0, 80, 24] }], width: 80, height: 24 }
    const p = w?.panes.find((x) => x.id === (loose ? s.pane : route.id))
    const there = Boolean(p || s)
    gone.hidden = there
    view.hidden = !there
    if (!w?.panes.some((x) => x.id === typed)) typed = '' // it closed: the keys go nowhere
    if (!there) {
      const [title, why] = missing(host, route)
      swap(gone, h('h1', {}, title), h('p.gone', {}, why), h('a.btn', { href: '#machines', 'data-k': 'machines' }, 'Show machines'))
      ;[...shown.keys()].forEach(drop)
      document.body.classList.remove('keys-on')
      return
    }
    header(host, w, p, s, loose)
    const wide = desk.matches, live = host.state === 'live'
    // A session with no pane is one tile, with its conversation.
    const all = !w ? [{ id: s.id, session: s, name: labels(s).name, state: s.state }] : wide && !big ? w.panes : [p]
    const chosen = p?.id ?? s.id, talked = !w || (Boolean(s) && talks.has(key(chosen)))
    view.classList.toggle('alone', !w)
    view.classList.toggle('one', all.length === 1)

    // The panes of the window, to go from one to the next. A swipe does too.
    picker.hidden = !w || w.panes.length < 2
    if (!picker.hidden) {
      swap(picker, w.panes.map((x) => h(`a.${x.state}`, { href: link(host.name, x.id), 'data-k': x.id, 'aria-current': x.id === p.id && 'true' },
        STATES[x.state] && h('i', {}, sign(x.state)), h('span', {}, x.name))))
      picker.querySelector('[aria-current]')?.scrollIntoView({ block: 'nearest', inline: 'nearest' })
    }
    parts.hidden = !w || !s
    parts.querySelectorAll('button').forEach((b) => b.setAttribute('aria-selected', String((b.dataset.tab === 'chat') === talked)))

    for (const id of [...shown.keys()]) if (!all.some((x) => x.id === id)) drop(id)
    const near = new Set([p, ...all].filter(Boolean).slice(0, LIVE + 1).map((x) => x.id))
    for (const x of all) {
      const t = tile(x.id), chat = !w || (x.session && talks.has(key(x.id)))
      t.may = live && can() && Boolean(w) && !w.hidden && !old.has(host.name)
      if (t.may && !wide) loadTerminal().catch(() => {}) // before the tap
      const kind = chat ? (x.session.id ? 'chat' : 'none') : !live ? 'off' : t.may && typed === x.id ? 'type' : near.has(x.id) ? 'screen' : 'off'
      Object.assign(t.el.style, !wide ? { left: '', top: '', width: '', height: '' } : all.length > 1 ? placeOf(x, w) : { left: 0, top: 0, width: '100%', height: '100%' })
      t.el.className = `tile ${x.state} is-${kind}${wide && x.id === chosen && all.length > 1 ? ' sel' : ''}`
      fill(t, host, x, kind)
      t.screen?.wide(wide ? x.box[2] : 0)
      if (t.screen && !wide && t.screen.el.classList.contains('fit') !== small) t.screen.fit(small)
      const q = (wide || chat) && asks(host, x, !chat), came = t.ask.hidden && Boolean(q)
      t.ask.hidden = !q
      t.ask.classList.toggle('brief', !chat)
      swap(t.ask, q)
      if (came) t.chat?.toEnd()
      t.chat?.update(x.session, host)
      if (w) {
        swap(t.bar, h('a', { href: link(host.name, x.id), 'data-k': `t${x.id}`, 'aria-current': x.id === chosen && 'true' }, x.session && cli(x.session), x.name),
          kind === 'type' ? h('span.goes', {}, 'Keys go here. ', h('kbd', {}, 'Ctrl Shift .'), ' leaves') : h('span', {}, x.session ? [sign(x.state), ` ${STATES[x.state].word}`] : x.ended ? 'Ended' : x.program !== x.name ? x.program ?? '' : ''),
          x.session && live && h('button.turn-to', { 'data-k': `c${x.id}`, onclick: () => (chat && t.may ? typeIn(x.id) : talk(x.id, !chat)) }, chat ? 'Terminal' : 'Conversation'),
          w.panes.length > 1 && h('button.turn-to', { 'data-k': `b${x.id}`, onclick: () => { big = !big; if (x.id === route.id) update(); else location.hash = link(host.name, x.id) } }, big ? 'Show all' : 'Enlarge'),
          w.panes.length > 1 && more(host, w, x))
      }
      t.bar.hidden = !w
    }
    if (w && !live) tiles.append(away)
    else away.remove()

    const keys = !wide && Boolean(typed), onScreen = !wide && !talked && live
    const q = onScreen && !keys && asks(host, p)
    quick.hidden = !q
    swap(quick, q)
    fit.hidden = !onScreen || keys
    type.hidden = fit.hidden || !can() || Boolean(w?.hidden) || old.has(host.name)
    swap(fit, icon(small ? 'letters' : 'fit'), h('span.said', {}, small ? 'Show it at reading size' : 'Fit its whole width'))
    dock.classList.toggle('only', picker.hidden)
    view.classList.toggle('on-screen', onScreen && !keys)
    document.body.classList.toggle('keys-on', keys)
    view.classList.toggle('talking', !wide && talked && Boolean(s?.id))
    room()
  }

  // The room there is on a phone: above its keyboard.
  const seen = window.visualViewport
  function room() {
    view.style.setProperty('--room', `${seen?.height ?? innerHeight}px`)
    view.style.setProperty('--from', `${seen?.offsetTop ?? 0}px`)
  }
  seen?.addEventListener('resize', room)
  seen?.addEventListener('scroll', room)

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
    if (!was || typed || desk.matches || was.box?.classList.contains('picker')) return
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
      if (next.type) typed = next.id
      else if (typed !== next.id) typed = ''
      update()
      return true
    },
    close() {
      ;[...shown.keys()].forEach(drop)
      document.body.classList.remove('keys-on')
      desk.removeEventListener('change', update)
      seen?.removeEventListener('resize', room)
      seen?.removeEventListener('scroll', room)
    },
  }
}
