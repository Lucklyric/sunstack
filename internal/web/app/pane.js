// One window with its panes, or one session. It stays as it is while the
// state changes around it: what is read or marked in it is not drawn again.
import { clock, h, link, STATES, stateTag, swap } from './ui.js'
import { hostOf, sessionAt, toolName, windowOf } from './model.js'
import { conversation } from './chat.js'
import { place } from './lists.js'
import { liveScreen } from './screen.js'

const desk = matchMedia('(min-width: 900px)')
const LIVE = 6 // panes of a wide window that are live at once
let tab = 'screen' // the part that a phone shows

export function openPane(route) {
  const head = h('div.head'), about = h('p.about.phone'), picker = h('div.picker.phone')
  const parts = h('div.seg.phone', { role: 'tablist' }, ['screen', 'chat'].map((x) => h('button', { role: 'tab', onclick: () => { tab = x; update(); if (x === 'chat') chat?.toEnd() }, 'data-tab': x }, x === 'screen' ? 'Screen' : 'Conversation')))
  const fit = h('button.quiet.phone', { onclick: () => { small = !small; update() } })
  const tiles = h('div.tiles'), talk = h('section.talk', { 'aria-label': 'Conversation' }), who = h('p.who')
  const gone = h('div', { hidden: true }, h('h1', {}, 'It is no longer there'), h('p.gone', {}, 'The pane or session was closed.'), h('a.btn', { href: '#machines' }, 'Show machines'))
  const away = h('p.soft', {}, 'Its screen can be shown when the machine is connected.')
  const view = h('div.view', {}, head, about, picker, parts, tiles, fit, talk)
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

  function update() {
    const host = hostOf(route.host)
    const w = route.page === 'p' ? windowOf(host, route.id) : undefined
    const p = w?.panes.find((x) => x.id === route.id)
    const s = route.page === 'p' ? sessionAt(host, route.id) : host?.sessions.find((x) => x.id === route.id)
    const there = Boolean(p || s)
    gone.hidden = there
    view.hidden = !there
    if (!there) { [...shown.keys()].forEach(drop); return }
    const until = p?.hidden && (p.hidden.until ? `closed, ends at ${clock(p.hidden.until)}` : 'hidden')
    const at = w ? `${w.hidden ? `${until},` : w.tmux} on ${host.name}` : `No tmux pane, on ${host.name}`
    const old = host.state !== 'live' && h('p.note', {}, `${host.name} is not connected. ${host.seen_at ? `The state is from ${clock(host.seen_at)}.` : ''}`)
    swap(head, h('h1', {}, w ? w.name : s.name), h('p.soft', {}, at), old)
    const state = () => (s ? [stateTag(s.state, host.state !== 'live' && host.seen_at), h('span.soft', {}, ` ${toolName(s.tool)}`)] : h('span.soft', {}, p.ended ? `Ended${p.exit === undefined ? '' : ` with exit code ${p.exit}`}` : p.program !== p.name && p.program))
    const name = () => w && [h('b', {}, p.name), ' ']
    swap(about, name(), state())
    swap(who, name(), state(), s?.title && h('span.title', {}, s.title))

    // The picture of the window chooses the pane on a phone. Its smallest
    // part must be large enough to touch.
    picker.hidden = !w || w.panes.length < 2
    if (!picker.hidden) {
      const least = Math.min(...w.panes.map((x) => x.box[3] / w.height))
      picker.style.height = `${Math.min(280, Math.max(100, 50 / least))}px`
      swap(picker, w.panes.map((x) => h(`a.${x.state}`, { href: link(host.name, x.id), 'data-k': x.id, 'aria-current': x.id === p.id && 'true', style: place(x, w) },
        h('span', {}, STATES[x.state] && `${STATES[x.state].sign} `, x.name))))
    }

    const wide = desk.matches, screens = !w || host.state !== 'live' ? [] : wide ? w.panes : [p]
    parts.hidden = !w || !s
    const chatShown = wide || !w || (s && tab === 'chat')
    parts.querySelectorAll('button').forEach((b) => b.setAttribute('aria-selected', b.dataset.tab === (chatShown ? 'chat' : 'screen')))
    tiles.hidden = !w || (!wide && Boolean(chatShown))
    fit.hidden = tiles.hidden || wide || !screens.length
    fit.textContent = small ? 'Show it at reading size' : 'Fit its whole width'
    talk.hidden = !chatShown

    for (const id of [...shown.keys()]) if (!screens.some((x) => x.id === id)) drop(id)
    const live = new Set([p, ...screens].filter(Boolean).slice(0, LIVE + 1).map((x) => x.id))
    for (const x of screens) {
      const t = tile(host, x, live.has(x.id) || wanted.has(x.id))
      Object.assign(t.el.style, wide ? place(x, w) : { left: '', top: '', width: '', height: '' })
      t.el.className = `tile ${x.state}${wide && x.id === p.id ? ' sel' : ''}`
      swap(t.bar, h('a', { href: link(host.name, x.id), 'data-k': `t${x.id}`, 'aria-current': x.id === p.id && 'true' }, x.name), h('span', {}, x.session ? `${STATES[x.state].sign} ${STATES[x.state].word}` : x.ended ? 'Ended' : x.program !== x.name ? x.program ?? '' : ''))
      if (t.screen && !wide && t.screen.el.classList.contains('fit') !== small) t.screen.fit(small)
      if (t.screen && wide && t.screen.el.classList.contains('fit')) t.screen.fit(false)
    }
    if (w && host.state !== 'live') tiles.append(away)
    else away.remove()

    if ((s?.id ?? '') !== chatOf) {
      chat?.close()
      chatOf = s?.id ?? ''
      chat = s?.id ? conversation(host.name, s.id) : undefined
      talk.replaceChildren(who, chat ? chat.el : h('p.soft', {}, s ? 'This session has no record yet.' : 'No agent runs in this pane, so there is no conversation.'))
    }
    chat?.update(s)
  }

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
