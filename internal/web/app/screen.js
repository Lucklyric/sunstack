// A pane's screen, live.
import { h } from './ui.js'
import { colored, plain } from './ansi.js'
import { cells, width } from './cells.js'
import { follow } from './views.js'

// liveScreen shows a pane. It stays at the bottom, where a CLI writes, until
// the user scrolls up.
export function liveScreen(host, pane, name) {
  let cols = 80
  const note = h('p.soft', {}, 'Waiting for its screen')
  const el = h('pre.term', { tabindex: 0, 'aria-label': `Screen of ${name}` }, note)
  const stop = follow(host, pane, (v) => {
    if (v.reason) {
      el.replaceChildren(h('p.why', {}, v.reason === 'no_pane' ? 'The pane was closed.' : `Its screen cannot be shown. ${v.message}`))
      return
    }
    const lines = v.text.replace(/\n$/, '')
    const end = el.contains(note) || el.scrollHeight - el.scrollTop - el.clientHeight < 40
    cols = Math.max(20, ...plain(lines).split('\n').map((l) => width(l.trimEnd())))
    el.replaceChildren(...colored(lines))
    size()
    if (end) el.scrollTop = el.scrollHeight
  })
  // fit makes the text as small as the whole width needs.
  function size() {
    const fit = el.classList.contains('fit')
    el.style.fontSize = ''
    if (!fit) return
    const probe = h('span.lines', { style: { width: '100ch' } }), css = getComputedStyle(el)
    el.append(probe)
    const cell = probe.offsetWidth / 100 / parseFloat(css.fontSize) // of the font that the browser took
    probe.remove()
    el.style.fontSize = `${Math.min(14, (el.clientWidth - parseFloat(css.paddingLeft) - parseFloat(css.paddingRight) - 1) / (cols * cell))}px`
  }
  return { el, close: stop, fit(yes) { el.classList.toggle('fit', yes); size(); el.scrollTop = el.scrollHeight } }
}

// ---- the last lines of a pane that waits, on Now ----

const tails = new Map()
const LINES = 7, TAILS = 4

export function tail(host, pane) {
  const key = `${host}:${pane}`
  if (!tails.has(key)) {
    if (tails.size >= TAILS) return undefined
    const el = h('pre.tail', { 'aria-label': 'The end of its screen' })
    el.hidden = true
    const close = follow(host, pane, (v) => {
      const lines = v.reason ? [] : plain(v.text).split('\n').map((l) => l.trimEnd()).filter((l) => /[\p{L}\p{N}]/u.test(l)).slice(-LINES)
      el.hidden = !lines.length
      el.replaceChildren(...cells(lines.join('\n')))
    })
    tails.set(key, { el, close })
  }
  return tails.get(key).el
}

// sweepTails ends those that are no longer on the page.
export function sweepTails() {
  for (const [key, t] of tails) if (!t.el.isConnected) { t.close(); tails.delete(key) }
}
