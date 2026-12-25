// A pane's screen as tmux gives it: text with color sequences, and nothing
// else. It becomes elements with text in them.
import { h } from './ui.js'
import { cells } from './cells.js'

export const BASE = ['#3B4A5E', '#FF7B72', '#6FDD8B', '#E3B341', '#79B8FF', '#D2A8FF', '#56D4DD', '#C9D5E3',
  '#8495AB', '#FFA198', '#8CEBA4', '#F2CC60', '#A5D0FF', '#E2C5FF', '#7FE5EC', '#FFFFFF']

function indexed(n) {
  if (n < 16) return BASE[n]
  if (n > 231) { const v = 8 + (n - 232) * 10; return `rgb(${v},${v},${v})` }
  const c = [36, 6, 1].map((d) => Math.floor((n - 16) / d) % 6).map((v) => (v ? 55 + v * 40 : 0))
  return `rgb(${c})`
}

function apply(st, codes) {
  for (let i = 0; i < codes.length; i++) {
    const c = codes[i]
    if (c === 0) st = {}
    else if (c === 1) st = { ...st, bold: true }
    else if (c === 2) st = { ...st, dim: true }
    else if (c === 3) st = { ...st, italic: true }
    else if (c === 4) st = { ...st, line: true }
    else if (c === 7) st = { ...st, turn: true }
    else if (c === 22) st = { ...st, bold: false, dim: false }
    else if (c === 23) st = { ...st, italic: false }
    else if (c === 24) st = { ...st, line: false }
    else if (c === 27) st = { ...st, turn: false }
    else if (c === 39) st = { ...st, fg: undefined }
    else if (c === 49) st = { ...st, bg: undefined, bright: false }
    else if (c >= 30 && c < 38) st = { ...st, fg: BASE[c - 30] }
    else if (c >= 40 && c < 48) st = { ...st, bg: BASE[c - 40], bright: c > 40 }
    else if (c >= 90 && c < 98) st = { ...st, fg: BASE[c - 82] }
    else if (c >= 100 && c < 108) st = { ...st, bg: BASE[c - 92], bright: c > 100 }
    else if (c === 38 || c === 48 || c === 58) {
      let color
      if (codes[i + 1] === 5) { color = indexed(codes[i + 2] & 255); i += 2 }
      else if (codes[i + 1] === 2) { color = `rgb(${codes.slice(i + 2, i + 5).map((v) => v & 255)})`; i += 4 }
      if (c === 38) st = { ...st, fg: color }
      if (c === 48) st = { ...st, bg: color, bright: false }
    }
  }
  return st
}

function look(st) {
  const [fg, bg] = st.turn ? [st.bg ?? 'var(--term)', st.fg ?? 'var(--term-ink)'] : [st.fg ?? (st.bright ? 'var(--term)' : undefined), st.bg] // plain text on a named color would be light on light
  return { color: fg ?? '', backgroundColor: bg ?? '', fontWeight: st.bold ? '700' : '', fontStyle: st.italic ? 'italic' : '', textDecoration: st.line ? 'underline' : '', opacity: st.dim ? '.75' : '' }
}

export function colored(text) {
  const out = []
  let st = {}
  for (const [i, part] of text.split('\u001b[').entries()) {
    let rest = part
    if (i > 0) {
      const end = part.indexOf('m')
      st = apply(st, part.slice(0, end).split(/[;:]/).map(Number))
      rest = part.slice(end + 1)
    }
    if (rest) out.push(...(Object.keys(st).length ? [h('span', { style: look(st) }, cells(rest))] : cells(rest)))
  }
  return out
}

export const plain = (text) => text.replace(/\u001b\[[0-9;:]*m/g, '')
