// One pane or session.
import { h, stateTag } from './ui.js'
import { hostOf, sessionAt, toolName, windowOf } from './model.js'

export function detail(route) {
  const host = hostOf(route.host)
  const w = route.page === 'p' && windowOf(host, route.id)
  const p = w?.panes?.find((x) => x.id === route.id)
  const s = route.page === 'p' ? sessionAt(host, route.id) : host?.sessions.find((x) => x.id === route.id)
  if (!host || (!p && !s)) {
    return h('div', {}, h('h1', {}, 'It is no longer there'), h('p.gone', {}, 'The pane or session was closed.'), h('a.btn', { href: '#machines' }, 'Show machines'))
  }
  return h('div.view', {},
    h('div.head', {}, h('h1', {}, p?.name ?? s.name), h('p.soft.small', {}, w ? `${w.name}, ${w.hidden ? 'hidden' : w.tmux} on ${host.name}` : `No tmux pane, on ${host.name}`)),
    h('p', {}, s ? [stateTag(s.state), h('span.soft', {}, ` ${toolName(s.tool)}`)] : h('span.soft', {}, p.program)))
}
