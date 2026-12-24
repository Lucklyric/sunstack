// The conversation of a session: the prompts and replies of its record.
import { h } from './ui.js'
import { composer } from './composer.js'

const FEW = 20

// words shows `code` and **strong** words as such, and all else as it is.
const words = (t) => t.split(/(`[^`\n]+`|\*\*[^*\n]+\*\*)/).map((x, n) => (n % 2 ? (x[0] === '`' ? h('code', {}, x.slice(1, -1)) : h('b', {}, x.slice(2, -2))) : x))

// paragraphs shows a text as it is, with its code blocks as such.
function paragraphs(text) {
  return text.split(/^```.*$/m).map((part, i) => {
    const t = part.replace(/^\n+|\n+$/g, '')
    return t && (i % 2 ? h('pre.code', { tabindex: 0 }, t) : h('p', {}, words(t)))
  })
}

// conversation keeps itself up to date while it is open. The session is
// asked again when its state or last activity changes, and every few
// seconds while it works.
export function conversation(host, id) {
  let turns = FEW, shown = '', asking = false, again = false, closed = false, session
  const list = h('div.turns')
  const more = h('button.quiet', { hidden: true, onclick: () => { turns = 200; load() } }, 'Show earlier')
  const note = h('p.soft', {}, 'Reading')
  const write = composer(host, id, () => load())
  const el = h('div.chat', { tabindex: 0, role: 'log', 'aria-label': 'Conversation' }, more, note, list)

  // The part that scrolls is the page on a phone, and this element when wide.
  const wide = () => getComputedStyle(el).overflowY === 'auto'
  const box = () => (wide() ? el : document.scrollingElement)
  const atEnd = () => { const b = box(); return b.scrollHeight - b.scrollTop - b.clientHeight < 80 }

  async function load() {
    if (asking) { again = true; return }
    asking = true
    const asked = turns
    try {
      const res = await fetch(`api/chat?host=${encodeURIComponent(host)}&session=${encodeURIComponent(id)}&turns=${asked}`)
      const v = await res.json()
      if (!closed) res.ok ? show(v.turns ?? [], asked) : fail(v)
    } catch { /* the connection is lost: the page says so, and asks again after */ }
    asking = false
    if (again) { again = false; load() }
  }

  function fail(v) {
    note.hidden = false
    note.textContent = v.reason === 'no_record' ? 'Nothing was said yet.' : `The conversation cannot be read. ${v.message}`
  }

  function show(all, asked) {
    const key = JSON.stringify(all)
    if (key === shown) return
    const first = shown === '', end = first || atEnd()
    const b = box(), below = b.scrollHeight - b.scrollTop
    shown = key
    note.hidden = all.length > 0
    note.textContent = 'Nothing was said yet.'
    more.hidden = asked > FEW || all.filter((t) => t.role === 'user').length < FEW
    list.replaceChildren(...all.map((t) => h(`div.turn.${t.role === 'user' ? 'you' : 'it'}`, {}, h('span.said', {}, t.role === 'user' ? 'You' : 'Agent'), paragraphs(t.text))))
    if (end) toEnd()
    else if (asked > FEW) b.scrollTop = b.scrollHeight - below // what was read stays where it is
  }

  function toEnd() {
    const b = box()
    if (el.isConnected && el.offsetParent) b.scrollTop = b.scrollHeight
  }

  const timer = setInterval(() => { if (session?.state === 'active' && !document.hidden) load() }, 4000)
  load()
  return {
    el,
    write: write.el,
    toEnd() { toEnd(); write.grow() },
    update(s, at) {
      write.update(s && { ...s, host: at })
      const changed = s?.state !== session?.state || s?.last_active !== session?.last_active
      const first = !session
      session = s
      if (changed && !first) load()
    },
    close() { closed = true; clearInterval(timer) },
  }
}
