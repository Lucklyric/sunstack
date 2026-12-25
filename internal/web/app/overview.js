// Every screen of a tmux session at once, small and live, to go from one
// pane to another by what is on it.
import { h, link, STATES, swap } from './ui.js'
import { icon, sign, tool } from './icons.js'
import { hostOf, missing, toolName, windowOf, windows } from './model.js'
import { plain } from './ansi.js'
import { cells } from './cells.js'
import { follow } from './views.js'

const LIVE = 8 // the most that one page follows

export function openOverview(route) {
  const head = h('div.head'), body = h('div.over')
  const shown = new Map() // pane -> its screen

  function screen(host, id) {
    if (!shown.has(id)) {
      const el = h('pre.mini', { 'aria-hidden': 'true' })
      const close = follow(host, id, (v) => { el.replaceChildren(...(v.reason ? [v.message] : cells(plain(v.text).trimEnd().split('\n').slice(-22).join('\n')))) })
      shown.set(id, { el, close })
    }
    return shown.get(id).el
  }

  function drop(id) { shown.get(id).close(); shown.delete(id) }

  function update() {
    const host = hostOf(route.host), here = windowOf(host, route.id)
    const wins = here ? windows(host).filter((w) => w.tmux === here.tmux) : []
    const live = wins.flatMap((w) => w.panes).slice(0, LIVE).map((p) => p.id)
    for (const id of [...shown.keys()]) if (!live.includes(id)) drop(id)
    swap(head, h('a.round', { href: here ? link(route.host, route.id) : '#machines', 'aria-label': 'Back', 'data-k': 'back' }, icon('back')),
      h('div', {}, h('h1', {}, here ? here.tmux : missing(host, route)[0]), h('p.sub', {}, `tmux session on ${route.host}`)))
    swap(body, wins.map((w) => h('section.group', {}, h('h2', {}, w.name), h('div.minis', {}, w.panes.map((p) =>
      h('a', { href: link(host.name, p.id), 'data-k': p.id, 'aria-current': p.id === route.id && 'true' },
        live.includes(p.id) ? screen(host.name, p.id) : h('pre.mini', {}, 'Open it to see its screen.'),
        h('b', {}, p.session && h(`span.cli.${p.session.tool}`, { 'aria-hidden': 'true' }, tool(p.session.tool, toolName(p.session.tool))), p.name), h(`span.state.${p.state}`, {}, STATES[p.state] ? [sign(p.state), ` ${STATES[p.state].word}`] : p.program !== p.name && p.program)))))))
  }

  return { el: [head, body], update, take: () => false, close() { [...shown.keys()].forEach(drop) } }
}
