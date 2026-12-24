// One pane or session. It stays as it is while the state changes around it:
// what is read or marked in it is not drawn again.
import { h, stateTag, swap } from './ui.js'
import { hostOf, sessionAt, toolName, windowOf } from './model.js'
import { conversation } from './chat.js'

export function openPane(route) {
  const head = h('div.head'), about = h('p.about'), talk = h('section.talk', { 'aria-label': 'Conversation' })
  const gone = h('div', { hidden: true }, h('h1', {}, 'It is no longer there'), h('p.gone', {}, 'The pane or session was closed.'), h('a.btn', { href: '#machines' }, 'Show machines'))
  const view = h('div.view', {}, head, about, talk)
  let chat, chatOf

  function update() {
    const host = hostOf(route.host)
    const w = route.page === 'p' ? windowOf(host, route.id) : undefined
    const p = w?.panes.find((x) => x.id === route.id)
    const s = route.page === 'p' ? sessionAt(host, route.id) : host?.sessions.find((x) => x.id === route.id)
    const there = Boolean(p || s)
    gone.hidden = there
    view.hidden = !there
    if (!there) return
    swap(head, h('h1', {}, p?.name ?? s.name), s?.title && h('p', {}, s.title), h('p.soft.small', {}, w ? `${w.name}, ${w.hidden ? 'hidden' : w.tmux} on ${host.name}` : `No tmux pane, on ${host.name}`))
    swap(about, s ? [stateTag(s.state), h('span.soft', {}, ` ${toolName(s.tool)}`)] : h('span.soft', {}, p.program ?? 'No agent'))
    if (s?.id !== chatOf) {
      chat?.close()
      chatOf = s?.id
      chat = s?.id && conversation(host.name, s.id)
      talk.replaceChildren(chat ? chat.el : h('p.soft', {}, s ? 'This session has no record yet.' : 'No agent runs in this pane, so there is no conversation.'))
    }
    chat?.update(s)
  }
  return { el: [gone, view], update, close() { chat?.close() } }
}
