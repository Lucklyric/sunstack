// Where the user writes to a session.
import { h } from './ui.js'
import { icon } from './icons.js'
import { act, can } from './do.js'
import { model } from './model.js'
import { MOST, picture, upload } from './pictures.js'

const drafts = new Map() // what was written and not sent, by session
const added = new Map() // the pictures that go with it, by session
const passed = new Map() // the reply whose options were answered or put away, by session

// composer sends the way sunstack drive types: never over what stands in the
// pane, and never into a question. What is written stays until it was sent.
export function composer(host, id, sent) {
  const key = `${host} ${id}`
  let session, sending = false, working = false // working: the host said so, before the state does
  const why = h('p.why', { role: 'status', hidden: true })
  const text = h('textarea', { rows: 1, 'aria-label': 'Message', placeholder: 'Message' })
  const send = h('button.send', { type: 'submit', 'aria-label': 'Send' }, icon('send'))
  const stop = h('button.send.stop', { type: 'button', 'aria-label': 'Stop its turn', onclick: halt }, icon('stop'))
  const pictures = added.get(key) ?? []
  added.set(key, pictures)
  const files = h('input', { type: 'file', accept: 'image/*', multiple: true, hidden: true, onchange: () => { add([...files.files]); files.value = '' } })
  const camera = h('button.add', { type: 'button', 'aria-label': 'Add pictures', onclick: () => files.click() }, icon('picture'))
  const strip = h('div.pictures', { role: 'group', 'aria-label': 'Pictures', hidden: true })
  const el = h('form.composer', { onsubmit: (e) => { e.preventDefault(); submit() } }, why, strip, h('div.box', {}, files, camera, text, stop, send))
  text.value = drafts.get(key) ?? ''
  queueMicrotask(draw)
  // The options that the last reply ends with, and that reply.
  let options = [], reply = ''
  const choices = h('div.options', { role: 'group', 'aria-label': 'Options from the reply', hidden: true })

  function grow() {
    text.style.height = 'auto'
    text.style.height = `${Math.min(text.scrollHeight, 160)}px`
  }
  function edited() { drafts.set(key, text.value); grow(); show() }
  text.addEventListener('input', edited)
  text.addEventListener('keydown', (e) => {
    if (e.key === 'Enter' && !e.shiftKey && !e.isComposing && matchMedia('(min-width: 900px)').matches) { e.preventDefault(); submit() }
  })

  const takes = () => (model.state.images ?? []).includes(session?.tool)
  const imagesIn = (data) => (takes() ? [...(data?.files ?? [])].filter((f) => f.type.startsWith('image/')) : [])
  text.addEventListener('paste', (e) => { const all = imagesIn(e.clipboardData); if (all.length) { e.preventDefault(); add(all) } })
  el.addEventListener('dragover', (e) => { if (takes() && e.dataTransfer.types.includes('Files')) e.preventDefault() })
  el.addEventListener('drop', (e) => { e.preventDefault(); add(imagesIn(e.dataTransfer)) })

  async function add(all) {
    if (sending || !all.length) return
    say()
    for (const file of all) {
      if (pictures.length >= MOST) { say(`At most ${MOST} pictures go with one message.`); break }
      try { pictures.push(await picture(file)) } catch { say(`${file.name || 'That file'} cannot be read as a picture.`) }
    }
    draw()
  }
  function draw() {
    strip.replaceChildren(...pictures.map((p, i) => h('div.picture', {}, p.small,
      h('button.round', { type: 'button', 'aria-label': `Remove picture ${i + 1}`, disabled: sending, onclick: () => { pictures.splice(pictures.indexOf(p), 1); draw() } }, icon('close')))))
    strip.hidden = !pictures.length
    show()
  }

  // The first line of the draft is the option. Another one takes its place, and
  // the same one again takes it out. What the user wrote stays below it.
  const chosen = () => options.findIndex((o) => o.text === text.value.split('\n', 1)[0])
  function pick(i) {
    const was = chosen(), own = was < 0 ? text.value : text.value.slice(options[was].text.length + 1)
    text.value = [i !== was && options[i].text, own].filter(Boolean).join('\n')
    edited()
    if (matchMedia('(min-width: 900px)').matches) text.focus() // on a phone that opens its keyboard
  }
  function pass() { passed.set(key, reply); show() }

  function say(words) { why.hidden = !words; why.textContent = words ?? '' }

  async function submit() {
    const words = text.value.trim()
    if (!words && !pictures.length || sending || !session?.pane) return
    const to = { target: session.pane, session: id }, going = [...pictures]
    sending = true
    say()
    draw()
    let v = { ok: true }
    for (const [i, p] of going.entries()) {
      if (!v.ok) break
      if (!p.id) v = await upload(p, (r) => act(host, { op: 'image', ...to, ...r }), (part) => say(`Sending picture ${i + 1} of ${going.length}, ${part}%`))
    }
    const brought = v.ok
    if (brought) {
      say()
      v = await act(host, { op: 'prompt', ...to, text: words, ...(going.length && { images: going.map((p) => p.id) }) })
      if (v.reason === 'no_image') for (const p of going) p.id = ''
    } else v.unsure = false // the message itself was not sent
    sending = false
    working = !!v.working
    if (v.ok) {
      if (text.value.trim() === words) { text.value = ''; drafts.delete(key) }
      for (const p of going) pictures.splice(pictures.indexOf(p), 1)
      passed.set(key, reply)
      sent()
    } else say(v.unsure ? v.message : `Not sent. ${v.message}`)
    grow()
    draw()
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
    send.disabled = sending || !text.value.trim() && !pictures.length
    camera.hidden = !takes()
    camera.disabled = sending
    stop.hidden = session?.state !== 'active' && !working
    choices.hidden = el.hidden || !options.length || session.state !== 'idle' || working || sending || passed.get(key) === reply
    choices.querySelectorAll('.option').forEach((b, i) => b.setAttribute('aria-pressed', String(i === chosen())))
    text.placeholder = sending ? 'Sending' : `Message ${session?.label ?? ''}`.trim()
  }
  // offer shows the options of a reply.
  function offer(from, all) {
    if (from === reply) return
    reply = from
    options = all
    choices.replaceChildren(...options.map((o, i) => h('button.option', { type: 'button', onclick: () => pick(i) }, o.text, o.recommended && h('span.sub', {}, 'Recommended'))),
      h('button.round', { type: 'button', 'aria-label': 'Put the options away', onclick: pass }, icon('close')))
    show()
  }
  return { el, choices, offer, update(s) { session = s; if (s?.state === 'active') working = false; show() }, grow }
}
