// Text as a terminal places it: each character takes the cells that tmux
// gives it, whatever font has it. The text stays as it is, to select and copy.
import { h } from './ui.js'

const JOINS = '\\p{M}\\u200d\\ufe0f' // belongs to the character before
// What the text font has in one cell is left alone.
const PLAIN = `(?:[\\t\\n -~\\u00a1-\\u00ac\\u00ae-\\u024f](?![${JOINS}]))+`
// Lines and blocks stay in one piece, so that nothing shows between them.
const LINES = '[\\u2500-\\u259f]+'
// Chinese is as wide as it is high in every font, so a run of it needs one
// element: that is cheap, and the browser finds its words. Kana are not.
const SQUARE = `(?:[\\u2e80-\\u303e\\u3105-\\u312f\\u3190-\\u31ef\\u3200-\\u3247\\u3250-\\u4dbf\\u4e00-\\u9fff\\uf900-\\ufaff\\ufe30-\\ufe6b\\uff01-\\uff60\\uffe0-\\uffe6\\u{20000}-\\u{3fffd}](?![${JOINS}]))+`
const PARTS = new RegExp(`(${PLAIN})|(${LINES})|(${SQUARE})`, 'u')
const WIDE = /^[\u1100-\u115f\u2e80-\u303e\u3041-\u3247\u3250-\u4dff\u4e00-\ua4c6\ua960-\ua97c\uac00-\ud7a3\uf900-\ufaff\ufe10-\ufe19\ufe30-\ufe6b\uff01-\uff60\uffe0-\uffe6\u{20000}-\u{3fffd}\p{Emoji_Presentation}]|\ufe0f/u
const signs = new Intl.Segmenter()

// each calls one of see with every part of a text and its cells.
function each(text, see) {
  for (const [i, part] of text.split(PARTS).entries()) {
    if (!part) continue
    const kind = i % 4
    if (kind === 1) see('', part, part.length)
    else if (kind === 2) see('lines', part, part.length)
    else if (kind === 3) see('square', part, 2 * [...part].length)
    else for (const { segment: s } of signs.segment(part)) see('sign', s, WIDE.test(s) ? 2 : /^[\p{M}\p{Cf}]+$/u.test(s) ? 0 : 1)
  }
}

// cells gives the parts of a text, to put into an element with a font of
// fixed width.
export function cells(text) {
  const out = []
  each(text, (kind, part, n) => out.push(!kind ? part : h(`span.${kind}`, { style: { width: `${n}ch` } }, part)))
  return out
}

// width is how many cells a line takes.
export function width(line) {
  let sum = 0
  each(line, (_, part, n) => { sum += n })
  return sum
}

// ofSign is the cells of one code point, for the terminal.
export function ofSign(n) {
  const s = String.fromCodePoint(n)
  return n === 0xfe0f || /[\p{M}\p{Cf}]/u.test(s) ? 0 : WIDE.test(s) ? 2 : 1
}

// ---- the size of the letters of a wide window ----

export const LINE = 1.25 // the height of a line, in letters

// fitting is the size that shows cols whole in an element, if it can be read.
export function fitting(el, cols, least = 9) {
  const css = getComputedStyle(el), probe = h('span.sign', { style: { width: '100ch', fontSize: '10px', position: 'absolute' } })
  el.append(probe)
  const cell = probe.offsetWidth / 1000 // of the font that the browser took
  probe.remove()
  const wide = el.clientWidth - parseFloat(css.paddingLeft) - parseFloat(css.paddingRight) - 1
  return Math.max(least, Math.min(14, Math.floor((10 * wide) / (cols * cell)) / 10))
}
