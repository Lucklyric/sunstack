// A pane's screen, live.
import { h } from './ui.js'
import { colored, plain } from './ansi.js'
import { cells, fitting, LINE, width } from './cells.js'
import { follow } from './views.js'

// liveScreen shows a pane. It stays at the bottom, where a CLI writes, until
// the user scrolls up.
export function liveScreen(host, id, name) {
  let cols = 80, across = 0 // of its text, and of the pane in a wide window
  let low = true // it is at the bottom
  const note = h('p.soft', {}, 'Waiting for its screen')
  const el = h('pre.term', { tabindex: 0, 'aria-label': `Screen of ${name}` }, note)
  const near = () => el.scrollHeight - el.scrollTop - el.clientHeight < 40
  el.addEventListener('scroll', () => { low = near() }, { passive: true })
  const stop = follow(host, id, (v) => {
    if (v.reason) {
      el.replaceChildren(h('p.why', {}, v.reason === 'no_pane' ? 'The pane was closed.' : `Its screen cannot be shown. ${v.message}`))
      return
    }
    const lines = v.text.replace(/\n$/, '')
    const atEnd = el.contains(note) || near()
    cols = Math.max(20, ...plain(lines).split('\n').map((l) => width(l.trimEnd())))
    el.replaceChildren(...colored(lines))
    if (!across) size()
    if (atEnd) end()
  })
  // fit makes the text as small as the whole width needs, on a phone. In a
  // wide window it has the size and the lines of the terminal that a click
  // puts there, and the place a height of whole lines.
  function size() {
    const fit = el.classList.contains('fit')
    Object.assign(el.style, { fontSize: '', lineHeight: '', height: '' })
    if (across && el.clientWidth) {
      const letters = fitting(el, across), line = letters * LINE
      Object.assign(el.style, { fontSize: `${letters}px`, lineHeight: `${line}px` })
      el.style.height = `${Math.max(1, Math.floor(el.parentElement.clientHeight / line)) * line}px`
    } else if (fit) el.style.fontSize = `${Math.min(14, fitting(el, cols, 1))}px`
  }
  function end() { el.scrollTop = el.scrollHeight }
  function resize() { const at = low; size(); if (at) end() } // its place is already another
  const sized = new ResizeObserver(resize)
  return {
    el,
    close() { stop(); sized.disconnect() },
    // watch is for a phone: it turns, and a question takes some of the place.
    watch() { sized.observe(el.parentElement) },
    fit(yes) { el.classList.toggle('fit', yes); size(); end() },
    // wide is for a window with room: the pane's columns set the letters.
    wide(n) {
      if (across === n) return
      const was = across
      across = n
      if (was && n) resize() // the same place, for other columns
      else if (n) sized.observe(el.parentElement) // which calls resize
      else { size(); end() }
    },
  }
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
