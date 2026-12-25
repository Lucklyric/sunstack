// Where the user writes to a session.
import { h } from './ui.js'
import { icon } from './icons.js'
import { act, can } from './do.js'

const drafts = new Map() // what was written and not sent, by session

// composer sends the way sunstack drive types: never over what stands in the
// pane, and never into a question. What is written stays until it was sent.
export function composer(host, id, sent) {
  const key = `${host} ${id}`
  let session, sending = false, working = false // working: the host said so, before the state does
  const why = h('p.why', { role: 'status', hidden: true })
  const text = h('textarea', { rows: 1, 'aria-label': 'Message', placeholder: 'Message' })
  const send = h('button.send', { type: 'submit', 'aria-label': 'Send' }, icon('send'))
  const stop = h('button.send.stop', { type: 'button', 'aria-label': 'Stop its turn', onclick: halt }, icon('stop'))
  const el = h('form.composer', { onsubmit: (e) => { e.preventDefault(); submit() } }, why, h('div.box', {}, text, stop, send))
  text.value = drafts.get(key) ?? ''

  function grow() {
    text.style.height = 'auto'
    text.style.height = `${Math.min(text.scrollHeight, 160)}px`
  }
  text.addEventListener('input', () => { drafts.set(key, text.value); grow(); show() })
  text.addEventListener('keydown', (e) => {
    if (e.key === 'Enter' && !e.shiftKey && !e.isComposing && matchMedia('(min-width: 900px)').matches) { e.preventDefault(); submit() }
  })

  function say(words) { why.hidden = !words; why.textContent = words ?? '' }

  async function submit() {
    const words = text.value.trim()
    if (!words || sending || !session?.pane) return
    sending = true
    say()
    show()
    const v = await act(host, { op: 'prompt', target: session.pane, session: id, text: words })
    sending = false
    working = !!v.working
    if (v.ok) {
      if (text.value.trim() === words) { text.value = ''; drafts.delete(key) }
      sent()
    } else say(v.unsure ? v.message : `Not sent. ${v.message}`)
    grow()
    show()
  }

  let sure
  async function halt() {
    if (!sure) { // it cannot be undone
      say('Tap Stop again to stop the turn.')
      sure = setTimeout(() => { sure = undefined; say() }, 5000)
      return
    }
    clearTimeout(sure)
    sure = undefined
    const v = await act(host, { op: 'stop', target: session.pane, session: id })
    working = false
    say(v.ok ? v.message : `Not stopped. ${v.message}`)
    show()
    sent()
  }

  function show() {
    el.hidden = !can() || !session?.pane || session.host?.state !== 'live' || session.state === 'pending' // the question is there instead
    text.disabled = sending
    send.disabled = sending || !text.value.trim()
    stop.hidden = session?.state !== 'active' && !working
    text.placeholder = sending ? 'Sending' : `Message ${session?.label ?? ''}`.trim()
  }
  return { el, update(s) { session = s; if (s?.state === 'active') working = false; show() }, grow }
}
