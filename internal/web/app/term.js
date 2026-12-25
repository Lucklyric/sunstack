// The terminal of one pane, in the place of its screen. It has the pane's own
// size, so nothing in tmux changes for it, and every key goes to that pane.
import { h, swap } from './ui.js'
import { BASE } from './ansi.js'
import { fitting, LINE, ofSign } from './cells.js'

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

let loading, Terminal
// loadTerminal is called before a terminal is wanted: a phone opens its
// keyboard only for what gets the focus within the tap.
export const loadTerminal = () => (loading ??= Promise.all([import('./xterm/xterm.mjs'), new Promise((done) => {
  document.head.append(h('link', { rel: 'stylesheet', href: 'xterm/xterm.css', onload: done, onerror: done }))
})]).then(([x]) => { Terminal = x.Terminal }, (e) => { loading = undefined; throw e }))

const css = (name) => getComputedStyle(document.documentElement).getPropertyValue(name).trim()
const SLEEP = 30000 // a page that nobody sees gives the terminal back after this
const NAMES = ['black', 'red', 'green', 'yellow', 'blue', 'magenta', 'cyan', 'white']
const MOST = 1 << 20 // bytes of one message (socket.go)
const SIZE = 7718 // the control sequence with the pane's columns and rows (paneclient.go)

function make() {
  const term = new Terminal({
    allowProposedApi: true, fontFamily: css('--mono'), fontSize: 12, lineHeight: LINE, scrollback: 2000, cursorBlink: true,
    theme: {
      background: css('--term'), foreground: css('--term-ink'), cursor: css('--ink'), selectionBackground: '#3A5A80',
      ...Object.fromEntries(NAMES.flatMap((n, i) => [[n, BASE[i]], [`bright${n[0].toUpperCase()}${n.slice(1)}`, BASE[i + 8]]])),
    },
  })
  // Each character takes the cells that tmux gives it.
  term.unicode.register({ version: 'tmux', wcwidth: ofSign, charProperties: (n, before) => {
    const w = ofSign(n), join = w === 0 && before !== 0
    return ((join ? (before >> 1) & 3 : w) << 1) | (join ? 1 : 0)
  } })
  term.unicode.activeVersion = 'tmux'
  // tmux answers what a program asks of its terminal. A second answer would
  // be typed into the pane.
  const no = () => true, p = term.parser
  for (const id of [{ final: 'c' }, { prefix: '>', final: 'c' }, { prefix: '=', final: 'c' }, { final: 'n' }, { prefix: '?', final: 'n' }, { final: 't' }, { intermediates: '$', final: 'p' }, { prefix: '?', intermediates: '$', final: 'p' }, { prefix: '>', final: 'q' }]) p.registerCsiHandler(id, no)
  p.registerDcsHandler({ intermediates: '$', final: 'q' }, no)
  for (const n of [4, 10, 11, 12]) p.registerOscHandler(n, (text) => text.includes('?'))
  return term
}

// typing opens the terminal of a pane. leave is called when the user leaves
// it by the keyboard or by Done, ready when its screen is there, and refused
// when it cannot be opened.
export function typing({ host, pane, phone, leave, ready, refused }) {
  const box = h('div.in'), el = h('div.here', {}, box), says = h('p.says', { role: 'status', hidden: true })
  const keys = phone ? h('div.keys', { role: 'toolbar', 'aria-label': 'Keys' }) : undefined
  let term, ws, opened = false, server = '', heard = 0, over = '', closed = false, again, asleep, ctrl = false, fits = false, plainStyles, noted

  function show() {
    says.hidden = opened || !el.classList.contains('ready')
    swap(says, h('span', {}, over || 'Not connected. Keys go nowhere.'), over && h('button', { 'data-k': 'again', onclick: () => { over = ''; server = ''; connect(); term.focus() } }, 'Open again'))
  }

  // ---- the connection ----

  const tell = (v) => { if (opened && ws?.readyState === WebSocket.OPEN) ws.send(JSON.stringify(v)) }

  function connect() {
    clearTimeout(again)
    const was = ws
    ws = undefined
    was?.close()
    opened = false
    show()
    const url = new URL(`api/terminal?${new URLSearchParams({ host, pane, ...(server && { server }) })}`, location.href)
    url.protocol = url.protocol.replace('http', 'ws')
    url.hash = ''
    const mine = new WebSocket(url)
    let came = 0, drawn = 0, told = 0
    ws = mine
    heard = Date.now()
    mine.binaryType = 'arraybuffer'
    mine.onmessage = (e) => {
      if (ws !== mine) return
      heard = Date.now()
      if (typeof e.data !== 'string') {
        const n = e.data.byteLength, first = came === 0
        came += n
        term.write(new Uint8Array(e.data), () => {
          drawn += n
          if (ws === mine && (drawn - told > 65536 || drawn === came)) { told = drawn; tell({ shown: drawn }) }
          if (first && !closed && !el.classList.contains('ready')) { el.classList.add('ready'); ready(); fit() }
        })
        return
      }
      const v = JSON.parse(e.data)
      if (v.opened) { opened = true; server = v.server; show(); if (fits) fitPane() }
      if (v.end && v.end !== 'lost') {
        if (!el.classList.contains('ready')) { refused(v.end, v.message); return }
        over = v.end === 'detached' ? 'The terminal ended.' : `It ended. ${v.message}`
        opened = false
        show()
      }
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
    if (!opened || ws?.readyState !== WebSocket.OPEN || text === '\x1b[I' || text === '\x1b[O') return // dropped, never sent later
    if (ctrl && text.length === 1) {
      text = String.fromCharCode(text.toUpperCase().charCodeAt(0) & 31)
      ctrl = false
      bar()
    }
    ws.send(new TextEncoder().encode(text))
  }

  // ---- its place ----

  // fit gives the letters the size that shows the pane's whole width, if that
  // can be read, and the place a height of whole lines.
  function fit() {
    if (!term || closed) return
    term.options.fontSize = phone ? 12 : fitting(el, term.cols)
    const line = screen().height / term.rows
    if (line) el.style.height = `${Math.min(term.rows, Math.max(1, Math.floor(el.parentElement.clientHeight / line))) * line}px`
    follow()
  }

  const screen = () => box.querySelector('.xterm-screen').getBoundingClientRect()

  // follow keeps the cursor in sight when the pane is larger than its place.
  function follow() {
    const s = screen(), at = term.buffer.active, line = s.height / term.rows, x = (at.cursorX * s.width) / term.cols, y = (at.cursorY + 1) * line
    if (x < el.scrollLeft + 20) el.scrollLeft = x - 60
    else if (x > el.scrollLeft + el.clientWidth - 40) el.scrollLeft = x - el.clientWidth + 100
    // The end of the pane is in sight when the cursor then is too.
    const end = s.height - el.clientHeight
    el.scrollTop = y - line >= end ? end : y - line
  }

  // fitPane gives the pane the size of the phone in tmux too, for all who look
  // at it, until that is taken back or the terminal ends.
  function fitPane() {
    const s = screen(), cell = s.width / term.cols, line = s.height / term.rows
    tell(fits ? { cols: Math.floor((el.clientWidth - 18) / cell), rows: Math.max(5, Math.floor(el.parentElement.clientHeight / line)) } : { cols: 0, rows: 0 })
  }

  // ---- the keys that a phone does not have ----

  const arrow = (c) => () => send(`\x1b${term.modes.applicationCursorKeysMode ? 'O' : '['}${c}`)
  const KEYS = [['Done', leave], ['Esc', '\x1b'], ['Tab', '\t'], ['Ctrl', () => { ctrl = !ctrl; bar() }], ['↑', arrow('A'), 'Up'], ['↓', arrow('B'), 'Down'], ['←', arrow('D'), 'Left'], ['→', arrow('C'), 'Right'], ['Enter', '\r'], ['Paste', paste],
    ['Fit', () => { fits = !fits; bar(); fitPane() }, 'Fit the pane to this screen'], ['⇧Tab', '\x1b[Z', 'Shift Tab'], ['^C', '\x03', 'Control C'], ['^D', '\x04', 'Control D'], ['PgUp', '\x1b[5~', 'Page up'], ['PgDn', '\x1b[6~', 'Page down'], ['Home', '\x1b[H'], ['End', '\x1b[F'], ['/', '/'], ['|', '|'], ['~', '~'], ['-', '-']]

  async function paste() {
    let text
    try { text = await navigator.clipboard.readText() } catch { note('This browser does not give the clipboard here. Hold the screen to paste.'); return }
    put(text)
  }

  // put pastes a text through tmux: it knows what the program in the pane
  // wants to be told.
  function put(text) {
    if (new TextEncoder().encode(JSON.stringify({ paste: text })).length > MOST) note('That is too much for one paste: 1 MB is the most. Nothing was pasted.')
    else tell({ paste: text })
  }

  function note(text) {
    says.hidden = false
    says.textContent = text
    clearTimeout(noted)
    noted = setTimeout(show, 8000)
  }

  function bar() {
    if (!keys) return
    const at = keys.scrollLeft
    swap(keys, KEYS.map(([text, does, say]) => h('button', {
      'aria-label': say ?? text, 'aria-pressed': { Ctrl: String(ctrl), Fit: String(fits) }[text], 'data-k': `key ${text}`,
      onmousedown: (e) => e.preventDefault(), // the keyboard stays open. On pointerdown, WebKit would send no click
      onclick: () => (typeof does === 'function' ? does() : send(does)),
    }, text)))
    keys.scrollLeft = at
  }

  // ---- open ----

  function open() {
    plainStyles = ownStyles()
    term = make()
    term.parser.registerOscHandler(SIZE, (text) => {
      const [cols, rows] = text.split(';').map(Number)
      if (cols > 0 && rows > 0 && (cols !== term.cols || rows !== term.rows)) { term.resize(cols, rows); setTimeout(fit) }
      return true
    })
    term.open(box)
    term.attachCustomKeyEventHandler((e) => {
      if (!e.ctrlKey || !e.shiftKey || e.code !== 'Period') return true
      e.preventDefault()
      if (e.type === 'keydown') leave(true)
      return false
    })
    term.onData(send)
    term.onBinary((s) => opened && ws?.send(Uint8Array.from(s, (c) => c.charCodeAt(0))))
    term.onCursorMove(() => { if (el.scrollHeight > el.clientHeight || el.scrollWidth > el.clientWidth) follow() })
    box.addEventListener('paste', (e) => { e.preventDefault(); e.stopPropagation(); put(e.clipboardData.getData('text/plain')) }, true)
    term.focus() // by the click that opened it: nothing later moves the keys here
    document.fonts.load(`13px ${css('--mono')}`, '\ue0a0').then(fit, () => {})
    connect()
  }

  let later
  const sized = new ResizeObserver(() => { clearTimeout(later); later = setTimeout(() => { fit(); if (fits) fitPane() }, 60) })

  function woke() {
    clearTimeout(asleep)
    if (document.hidden) asleep = setTimeout(() => ws?.close(), SLEEP)
    else if (term && !over && (!opened || Date.now() - heard > 15000)) connect()
  }
  const watch = setInterval(() => { if (!document.hidden && ws && Date.now() - heard > 25000) connect() }, 5000)
  document.addEventListener('visibilitychange', woke)

  bar()
  return {
    el,
    beside: [says, keys].filter(Boolean),
    // open is called when they are on the page.
    open() {
      sized.observe(el.parentElement)
      if (Terminal) open()
      else loadTerminal().then(() => closed || open(), (e) => refused('load', `The terminal could not be loaded. ${e.message}`))
    },
    // has says whether the keyboard is still in it, or not yet.
    has: (x) => !term || el.contains(x) || Boolean(keys?.contains(x)) || says.contains(x),
    close() {
      closed = true
      clearTimeout(again); clearTimeout(asleep); clearTimeout(later); clearTimeout(noted); clearInterval(watch); sized.disconnect()
      document.removeEventListener('visibilitychange', woke)
      const was = ws
      ws = undefined
      was?.close()
      term?.dispose()
      plainStyles?.()
    },
  }
}
