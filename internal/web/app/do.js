// What the user does from the page: one request for each thing, a notice of
// what came of it, and the menus.
import { h } from './ui.js'
import { icon } from './icons.js'
import { model } from './model.js'

export const can = () => model.me && !model.me.read_only

export async function readMe() {
  try { model.me = await (await fetch('api/me')).json(); dispatchEvent(new Event('redraw')) } catch { setTimeout(readMe, 3000) }
}

// act does one operation. It gives the result, or { reason, message }.
export async function act(host, r) {
  try {
    const res = await fetch('api/do', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ host, ...r }) })
    const v = await res.json()
    return res.ok ? { ok: true, ...v } : v
  } catch {
    return { reason: 'lost', message: 'The connection was lost. Look whether it was done.' }
  }
}

// ---- the notice ----

const UNDO = 10 * 60 * 1000 // as long as the host keeps a closed pane
let until

export function notice(text, undo) {
  const el = document.getElementById('notice')
  clearTimeout(until)
  const close = () => { el.hidden = true; el.replaceChildren() }
  el.replaceChildren(h('span', {}, text),
    undo && h('button.undo', { onclick: async () => { close(); const v = await undo(); notice(v.ok ? 'It is back.' : `Not brought back. ${v.message}`) } }, 'Undo'),
    h('button.quiet', { 'aria-label': 'Close this notice', onclick: close }, icon('close')))
  el.hidden = false
  until = setTimeout(close, undo ? UNDO : 8000)
}

async function run(host, r, done) {
  const v = await act(host, r)
  if (!v.ok) notice(`Not done. ${v.message}`)
  else if (r.op === 'close' && !r.now) notice('Closed. Its programs go on for 10 minutes.', () => act(host, { op: 'undo', target: v.pane }))
  else if (r.op === 'hide') notice('Hidden. It is under Hidden panes in Machines.', () => act(host, { op: 'undo', target: v.pane }))
  else if (done || v.message) notice(v.message || done)
  return v
}

// ---- menus: a sheet on a phone, a box in the middle on a wide window ----

const sheet = () => document.getElementById('sheet')

function open(title, ...content) {
  const el = sheet()
  el.replaceChildren(h('header', {}, h('h2', {}, title), h('button.round', { 'aria-label': 'Close', onclick: () => el.close() }, icon('close'))), ...content.flat(Infinity).filter(Boolean))
  if (!el.open) el.showModal()
  el.scrollTop = 0
}

// item is one line of a menu: it does its request, asks first, or opens
// more.
const item = (text, go, sub) => h('button.item', { onclick: go }, h('span', {}, text), sub && h('span.sub', {}, sub))
const doing = (text, host, r, sub, done) => item(text, () => { sheet().close(); run(host, r, done) }, sub)

const asks = (title, words, yes, go) => open(title, h('p', {}, words), h('div.choices', {},
  h('button.choice.danger', { onclick: () => { sheet().close(); go() } }, yes), h('button.choice.no', { onclick: () => sheet().close() }, 'Leave it')))
const asking = (text, title, words, yes, host, r) => item(text, () => asks(title, words, yes, () => run(host, r)))

// entry asks for one line of text.
function entry(title, label, value, yes, go, hint) {
  const input = h('input', { type: 'text', value, 'aria-label': label, autocomplete: 'off', autocapitalize: 'off', spellcheck: 'false' })
  open(title, h('form', { onsubmit: (e) => { e.preventDefault(); if (input.value.trim()) { sheet().close(); go(input.value.trim()) } } },
    h('label', {}, h('span.sub', {}, label), input), hint && h('p.sub', {}, hint), h('button.choice.yes', {}, yes)))
  input.focus()
  input.select()
}

const part = (title, ...items) => { const list = items.flat().filter(Boolean); return list.length > 0 && [h('h3', {}, title), h('div.card', {}, list)] }

const LAYOUTS = [['tiled', 'All the same size'], ['columns', 'Side by side'], ['rows', 'One below the other'], ['main-left', 'A large one on the left'], ['main-top', 'A large one on top']]

// What the head of a pane has in reach, the same as its menu.
export const stopTurn = (host, p) => asks(`Stop ${p.name}?`, 'The agent stops what it does now. What it has done stays.', 'Stop the turn', () => run(host, { op: 'stop', target: p.id, session: p.session.id }))
export const renameWindow = (host, w, p) => entry('Rename the window', 'Name', w.name, 'Rename', (name) => run(host, { op: 'rename-window', target: p.id, name }))
export const closePane = (host, p) => run(host, { op: 'close', target: p.id })

// paneMenu has what can be done with a pane, its session and its window.
export function paneMenu(host, w, p, others) {
  const x = host.name, s = p.session, many = w.panes.length > 1, at = w.panes.findIndex((y) => y.id === p.id)
  const size = (dir, by) => (dir === 'width' ? { op: 'resize', target: p.id, width: String(Math.max(10, p.box[2] + by)) } : { op: 'resize', target: p.id, height: String(Math.max(3, p.box[3] + by)) })
  if (w.hidden) {
    return open(p.name, part('Hidden pane', doing('Bring it back', x, { op: 'undo', target: p.id }, 'To where it was'),
      asking('End it now', `End ${p.name}?`, 'Its program stops. This cannot be undone.', 'End it', x, { op: 'close', target: p.id, now: true })))
  }
  open(p.name,
    s && part('Session', s.state === 'active' && item('Stop its turn', () => stopTurn(x, p)),
      s.id && (s.state === 'active' || s.state === 'pending'
        ? asking('End the session', `End ${p.name}?`, 'It is at work. Its pane closes, and what is not saved is lost. The conversation can be resumed.', 'End the session', x, { op: 'end', session: s.id })
        : doing('End the session', x, { op: 'end', session: s.id }, 'The conversation can be resumed', 'The session ended.'))),
    part('Pane', many && doing(p.zoomed ? 'Show the others again' : 'Fill the window', x, { op: 'zoom', target: p.id }),
      item('Split it', () => open('Split it', h('div.card', {}, [['right', 'To the right'], ['below', 'Below'], ['left', 'To the left'], ['above', 'Above']].map(([side, text]) => doing(text, x, { op: 'split', target: p.id, side }))))),
      item('Run a command beside it', () => entry('Run a command', `In ${p.folder ?? 'its folder'}`, '', 'Run', (command) => run(x, { op: 'run', target: p.id, command }), 'It opens in a pane of its own.')),
      many && item('Change its size', () => open('Change its size', h('div.card', {}, doing('Wider', x, size('width', 12)), doing('Narrower', x, size('width', -12)), doing('Taller', x, size('height', 6)), doing('Lower', x, size('height', -6))))),
      many && doing('Swap with the next pane', x, { op: 'swap', target: p.id, to: w.panes[(at + 1) % w.panes.length].id }),
      many && doing('Give it a window of its own', x, { op: 'move', target: p.id, new_window: true }),
      others.length > 0 && item('Move it to another window', () => open('Move it to', h('div.card', {}, others.map((o) => doing(o.name, x, { op: 'move', target: p.id, to: o.panes[0].id }, o.tmux))))),
      doing('Hide it', x, { op: 'hide', target: p.id }, 'Its program goes on'),
      doing('Close it', x, { op: 'close', target: p.id }, 'With undo for 10 minutes'),
      asking('Close it now', `Close ${p.name} now?`, 'Its program stops. This cannot be undone.', 'Close it now', x, { op: 'close', target: p.id, now: true })),
    part('Window', item('Rename it', () => renameWindow(x, w, p)),
      many && item('Arrange its panes', () => open('Arrange its panes', h('div.card', {}, LAYOUTS.map(([layout, text]) => doing(text, x, { op: 'layout', target: p.id, layout }))))),
      many && doing('Close the whole window', x, { op: 'close', target: `${w.tmux}:${w.index}` }, 'With undo for 10 minutes')))
}

// tmuxMenu is for a tmux session of a host.
export function tmuxMenu(host, tmux) {
  open(tmux, h('div.card', {},
    item('New window', () => entry('New window', 'Name', '', 'Open it', (name) => run(host.name, { op: 'new-window', target: tmux, name }, 'The window is open.'))),
    item('Rename it', () => entry('Rename the tmux session', 'Name', tmux, 'Rename', (name) => run(host.name, { op: 'rename-session', target: tmux, name })))))
}

export const newTmux = (host) => entry('New tmux session', `Name, on ${host.name}`, '', 'Open it', (name) => run(host.name, { op: 'new-session', target: name }, 'The tmux session is open.'), 'Letters, digits, - and _')

// startMenu starts a session of a CLI in a folder that is known already.
export function startMenu(title, places) {
  const tools = Object.entries(model.state.tools).filter(([name]) => (model.state.starts ?? []).includes(name))
  const choose = (at) => open(`New session in ${title}`, h('p.sub', {}, `${at.folder} on ${at.host}`), h('div.card', {}, tools.map(([tool, label]) => item(label, async () => {
    sheet().close()
    notice(`Starting ${label} on ${at.host}`)
    const v = await run(at.host, { op: 'start', tool, dir: at.folder }, `${label} started.`)
    if (v.ok && v.pane) location.hash = `#p/${encodeURIComponent(at.host)}/${encodeURIComponent(v.pane)}`
  }))))
  if (places.length === 1) choose(places[0])
  else open(`New session in ${title}`, h('div.card', {}, places.map((at) => item(at.host, () => choose(at), at.folder))))
}

// endedMenu is for a session that runs no more.
export const endedMenu = (n) => open(n.name, h('div.card', {}, item('Resume it', async () => {
  sheet().close()
  notice(`Resuming ${n.name}`)
  const v = await run(n.host, { op: 'resume', session: n.session }, 'It is resumed.')
  if (v.ok && v.pane) location.hash = `#p/${encodeURIComponent(n.host)}/${encodeURIComponent(v.pane)}`
}, 'With its whole conversation')))
