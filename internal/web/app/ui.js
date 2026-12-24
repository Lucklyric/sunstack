// Building blocks of the pages.
import { sign } from './icons.js'

// h makes an element. Text goes in as text, never as HTML.
export function h(tag, props = {}, ...children) {
  const [name, ...classes] = tag.split('.')
  const el = document.createElement(name || 'div')
  if (classes.length) el.className = classes.join(' ')
  for (const [k, v] of Object.entries(props)) {
    if (v === undefined || v === null || v === false) continue
    if (k === 'style') Object.assign(el.style, v)
    else if (k.startsWith('on')) el.addEventListener(k.slice(2), v)
    else el.setAttribute(k, v === true ? '' : v)
  }
  el.append(...children.flat(Infinity).filter((c) => c !== undefined && c !== null && c !== false && c !== ''))
  return el
}

// Each state has a word, and a sign in icons.js, so that no color stands
// alone.
export const STATES = {
  pending: { word: 'Needs you' },
  active: { word: 'Working' },
  idle: { word: 'Idle' },
  unknown: { word: 'State not known' },
}

// stateTag shows a state. One that a host had when it was last heard from is
// said as such, and has no color.
export function stateTag(state, then) {
  const s = STATES[state] ?? STATES.unknown
  if (then) return h('span.state', {}, sign(state), ` ${s.word} at ${clock(then)}`)
  return h(`span.state.${state}`, {}, sign(state), ` ${s.word}`)
}

export function ago(iso) {
  const s = Math.max(0, (Date.now() - Date.parse(iso)) / 1000)
  if (!iso || Number.isNaN(s)) return ''
  if (s < 60) return 'now'
  if (s < 3600) return `${Math.floor(s / 60)} min`
  if (s < 86400) return `${Math.floor(s / 3600)} h`
  return `${Math.floor(s / 86400)} d`
}

export const clock = (iso) => new Date(iso).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })

// when says a time quietly: the day too, when it is not today's.
export function when(iso) {
  const d = new Date(iso)
  if (!iso || Number.isNaN(d.getTime())) return ''
  return d.toDateString() === new Date().toDateString() ? clock(iso) : `${d.toLocaleDateString([], { month: 'short', day: 'numeric' })}, ${clock(iso)}`
}

export const plural = (n, one, many) => `${n} ${n === 1 ? one : many}`

// swap puts new content into a part of the page and keeps the keyboard's
// place: an element with the same data-k gets the focus again.
export function swap(el, ...children) {
  const k = el.contains(document.activeElement) ? document.activeElement.dataset.k : undefined
  el.replaceChildren(...children.flat(Infinity).filter(Boolean))
  if (k) [...el.querySelectorAll('[data-k]')].find((x) => x.dataset.k === k)?.focus({ preventScroll: true })
}

export const link = (host, pane) => `#p/${encodeURIComponent(host)}/${encodeURIComponent(pane)}`
export const typeLink = (host, pane) => `#t/${encodeURIComponent(host)}/${encodeURIComponent(pane)}`
export const sessionLink = (host, id) => `#s/${encodeURIComponent(host)}/${encodeURIComponent(id)}`
export const overviewLink = (host, pane) => `#o/${encodeURIComponent(host)}/${encodeURIComponent(pane)}`
