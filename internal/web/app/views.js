// The live screens. All that a page shows come over one connection, which is
// made again when the panes on the page change.
import { calm } from './press.js'

const wanted = new Map() // "host:%1" -> { fns, last }
let stream, open = '', timer, again

// follow calls fn with { text } at each change, or { reason, message }.
export function follow(host, pane, fn) {
  const key = `${host}:${pane}`
  const w = wanted.get(key) ?? { fns: new Set() }
  wanted.set(key, w)
  w.fns.add(fn)
  if (w.last) fn(w.last)
  plan()
  return () => {
    w.fns.delete(fn)
    plan() // which forgets it, unless it is wanted again at once
  }
}

function plan(wait = 30) {
  clearTimeout(timer)
  timer = setTimeout(connect, wait)
}

const PASSING = ['lost', 'no_answer', 'no_connector', 'hub_unreachable', 'too_many', 'error']

function connect() {
  // Until here a pane keeps its last screen: the server sends none again to a
  // connection that stays, and a pane that waits does not change by itself.
  for (const [key, w] of wanted) if (!w.fns.size) wanted.delete(key)
  const keys = document.hidden ? [] : [...wanted.keys()].sort().slice(0, 8)
  const now = keys.join(' ')
  if (now === open && stream && stream.readyState !== EventSource.CLOSED) return
  stream?.close()
  stream = undefined
  open = now
  clearTimeout(again)
  if (!keys.length) return
  stream = new EventSource(`api/view?${keys.map((k) => `at=${encodeURIComponent(k)}`).join('&')}`)
  stream.addEventListener('screen', (e) => {
    const v = JSON.parse(e.data)
    const key = `${v.host}:${v.pane}`, w = wanted.get(key)
    if (!w) return
    w.last = v
    calm(key, () => w.fns.forEach((fn) => fn(v)))
    if (PASSING.includes(v.reason)) retry()
  })
  stream.onerror = () => { if (stream?.readyState === EventSource.CLOSED) retry() }
}

function retry() {
  clearTimeout(again)
  again = setTimeout(() => { open = ''; stream?.close(); stream = undefined; connect() }, 5000)
}

// A tab that nobody sees costs the hosts nothing.
document.addEventListener('visibilitychange', () => plan(document.hidden ? 2000 : 0))
