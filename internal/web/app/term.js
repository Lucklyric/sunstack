// The terminal: a pane's own tmux in the page. Every key goes to the pane.
import { h, link, swap } from './ui.js'
import { icon } from './icons.js'
import { hostOf, windowOf } from './model.js'

const desk = matchMedia('(min-width: 900px)')

// The page forbids styles that are written into it, and the terminal writes
// some. While one is open, the elements that it makes do it in the ways that
// are allowed: a sheet of its own, and the properties of an element.
function ownStyles() {
  const make = Document.prototype.createElement, set = Element.prototype.setAttribute
  document.createElement = (tag, options) => {
    if (tag !== 'style') {
      const el = make.call(document, tag, options)
      el.setAttribute = (name, value) => (name === 'style' ? (el.style.cssText = value) : set.call(el, name, value))
      return el
    }
    const el = make.call(document, 'template'), sheet = new CSSStyleSheet()
    document.adoptedStyleSheets = [...document.adoptedStyleSheets, sheet]
    Object.defineProperty(el, 'textContent', { set: (css) => sheet.replaceSync(css), get: () => '' })
    el.remove = () => { document.adoptedStyleSheets = document.adoptedStyleSheets.filter((x) => x !== sheet); Element.prototype.remove.call(el) }
    return el
  }
  return () => { delete document.createElement }
}

let loaded
const load = () => (loaded ??= Promise.all([import('./xterm/xterm.mjs'), import('./xterm/addon-fit.mjs'), new Promise((done) => {
  document.head.append(h('link', { rel: 'stylesheet', href: 'xterm/xterm.css', onload: done, onerror: done }))
})]).catch((e) => { loaded = undefined; throw e }))

const css = (name) => getComputedStyle(document.documentElement).getPropertyValue(name).trim()
const SLEEP = 30000 // a page that nobody sees gives the size back after this

export function openTerminal(route) {
  const head = h('div.head'), says = h('p.goes', { role: 'status' }), box = h('div.xt'), keys = h('div.keys.phone', { role: 'toolbar', 'aria-label': 'Keys' })
  const el = h('div.typing', {}, head, says, box, keys)
  let term, fitter, ws, opened = false, server = '', heard = 0, over = '', closed = false, again, asleep, ctrl = false, plainStyles, told = ''
  let fitted = !desk.matches

  const name = () => { const w = windowOf(hostOf(route.host), route.id); return w?.panes.find((p) => p.id === route.id)?.name }

  function show() {
    swap(head, h('a.round', { href: link(route.host, route.id), 'aria-label': 'Back', 'data-k': 'back' }, icon('back')),
      h('div', {}, h('h1', {}, name() ?? 'Terminal'), h('p.sub', {}, `on ${route.host}`)),
      h('button.round', { 'aria-pressed': String(fitted), 'aria-label': 'Fit the pane to this screen', 'data-k': 'fit', onclick: () => { fitted = !fitted; show(); connect() } }, icon('fit')))
    says.className = `goes${opened ? ' on' : ''}`
    swap(says, over ? h('span', {}, over) : opened ? 'Keys go to this pane' : 'Not connected. Keys go nowhere.',
      over && h('button.quiet', { 'data-k': 'again', onclick: () => { over = ''; server = ''; connect() } }, 'Open again'))
  }

  // ---- the connection ----

  function connect() {
    clearTimeout(again)
    const was = ws
    ws = undefined
    was?.close()
    opened = false
    show()
    if (closed || !term) return
    fitter.fit()
    const q = new URLSearchParams({ host: route.host, pane: route.id, cols: term.cols, rows: term.rows })
    if (fitted) q.set('fit', '1')
    if (server) q.set('server', server)
    told = `${term.cols} ${term.rows}`
    const url = new URL(`api/terminal?${q}`, location.href)
    url.protocol = url.protocol.replace('http', 'ws')
    url.hash = ''
    const mine = new WebSocket(url)
    ws = mine
    heard = Date.now()
    mine.binaryType = 'arraybuffer'
    mine.onmessage = (e) => {
      if (ws !== mine) return
      heard = Date.now()
      if (typeof e.data !== 'string') { term.write(new Uint8Array(e.data)); return }
      const v = JSON.parse(e.data)
      if (v.opened) { term.reset(); opened = true; server = v.server; show(); size(); term.focus() }
      if (v.end && v.end !== 'lost') { over = v.end === 'detached' ? 'The terminal ended.' : `It ended. ${v.message}`; show() }
    }
    mine.onclose = () => {
      if (ws !== mine) return
      ws = undefined
      opened = false
      show()
      if (!over && !closed && !document.hidden) again = setTimeout(connect, 1500)
    }
  }

  function send(text) {
    if (!opened || ws?.readyState !== WebSocket.OPEN) return // dropped, never sent later
    if (ctrl && text.length === 1) {
      text = String.fromCharCode(text.toUpperCase().charCodeAt(0) & 31)
      ctrl = false
      bar()
    }
    ws.send(new TextEncoder().encode(text))
  }

  function size() {
    if (!term) return
    fitter.fit()
    const now = `${term.cols} ${term.rows}`
    if (now === told || !opened || ws?.readyState !== WebSocket.OPEN) return
    told = now
    ws.send(JSON.stringify({ cols: term.cols, rows: term.rows }))
  }

  // ---- the keys that a phone does not have ----

  const arrow = (c) => () => send(`\x1b${term?.modes.applicationCursorKeysMode ? 'O' : '['}${c}`)
  const KEYS = [['Esc', '\x1b'], ['Tab', '\t'], ['Ctrl'], ['↑', arrow('A'), 'Up'], ['↓', arrow('B'), 'Down'], ['←', arrow('D'), 'Left'], ['→', arrow('C'), 'Right'], ['Enter', '\r'], ['Paste'],
    ['⇧Tab', '\x1b[Z', 'Shift Tab'], ['^C', '\x03', 'Control C'], ['^D', '\x04', 'Control D'], ['PgUp', '\x1b[5~', 'Page up'], ['PgDn', '\x1b[6~', 'Page down'], ['Home', '\x1b[H'], ['End', '\x1b[F'], ['/', '/'], ['|', '|'], ['~', '~'], ['-', '-']]

  async function paste() {
    try { term.paste(await navigator.clipboard.readText()) } catch { over = ''; says.textContent = 'This browser does not give the clipboard here. Hold the screen to paste.' }
  }

  function bar() {
    const at = keys.scrollLeft
    swap(keys, KEYS.map(([text, does, say]) => h('button', {
      'aria-label': say ?? text, 'aria-pressed': text === 'Ctrl' ? String(ctrl) : undefined, 'data-k': `key ${text}`,
      onmousedown: (e) => e.preventDefault(), // the keyboard stays open. On pointerdown, WebKit would send no click
      onclick: () => {
        if (text === 'Ctrl') { ctrl = !ctrl; bar() } else if (text === 'Paste') paste()
        else typeof does === 'function' ? does() : send(does)
      },
    }, text)))
    keys.scrollLeft = at
  }

  // ---- the room there is: above the keyboard of a phone ----

  const view = window.visualViewport
  let later
  function room() {
    el.style.height = `${view ? view.height : innerHeight}px`
    el.style.top = `${view ? view.offsetTop : 0}px`
    clearTimeout(later)
    later = setTimeout(size, 120)
  }

  function woke() {
    clearTimeout(asleep)
    if (document.hidden) asleep = setTimeout(() => ws?.close(), SLEEP)
    else if (!over && (!opened || Date.now() - heard > 15000)) connect()
  }
  const watch = setInterval(() => { if (!document.hidden && ws && Date.now() - heard > 25000) connect() }, 5000)

  bar()
  show()
  load().then(async ([x, f]) => {
    await document.fonts.load(`13px ${css('--mono')}`, '\ue0a0').catch(() => {})
    if (closed) return
    plainStyles = ownStyles()
    term = new x.Terminal({
      fontFamily: css('--mono'), fontSize: desk.matches ? 13 : 12, lineHeight: 1.15, scrollback: 0, cursorBlink: true,
      theme: { background: css('--term'), foreground: css('--term-ink'), cursor: css('--ink'), selectionBackground: '#3A5A80' },
    })
    fitter = new f.FitAddon()
    term.loadAddon(fitter)
    term.open(box)
    term.onData(send)
    term.onBinary((s) => opened && ws?.send(Uint8Array.from(s, (c) => c.charCodeAt(0))))
    room()
    connect()
  }).catch((e) => { over = `The terminal could not be loaded. ${e.message}`; show() })

  view?.addEventListener('resize', room)
  view?.addEventListener('scroll', room)
  addEventListener('resize', room)
  document.addEventListener('visibilitychange', woke)

  return {
    el: [el],
    update() { if (!el.contains(document.activeElement) || document.activeElement.closest('.xt')) show() },
    take: () => false,
    close() {
      closed = true
      clearTimeout(again); clearTimeout(asleep); clearTimeout(later); clearInterval(watch)
      const was = ws
      ws = undefined
      was?.close()
      term?.dispose()
      plainStyles?.()
      view?.removeEventListener('resize', room)
      view?.removeEventListener('scroll', room)
      removeEventListener('resize', room)
      document.removeEventListener('visibilitychange', woke)
    },
  }
}
