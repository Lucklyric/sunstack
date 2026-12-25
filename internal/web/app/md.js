// The Markdown that agents write, as elements of the page. All text goes in
// as text: an HTML tag stays the characters it is, only <br> is a new line,
// and a link goes to http and https alone.
import { h } from './ui.js'
import { cells as inCells } from './cells.js'

const INLINE = /(`+)(.+?)\1(?!`)|\*\*(?=\S)(.+?)\*\*|(?<![\w*])\*(?=[^\s*])([^*\n]+?)\*(?![\w*])|(?<![\w_])_(?=[^\s_])([^_\n]+?)_(?![\w_])|\[([^\]\n]{1,500})\]\((https?:\/\/[^\s()]+(?:\([^\s()]*\)[^\s()]*)*)\)|(https?:\/\/[^\s<>`|]*[^\s<>`|.,;:!?'"*_)\]])|<br\s*\/?>/

const away = (href, ...text) => h('a', { href, target: '_blank', rel: 'noopener noreferrer' }, ...text)

export function inline(text) {
  const out = []
  for (let m; (m = INLINE.exec(text)); text = text.slice(m.index + m[0].length)) {
    out.push(text.slice(0, m.index))
    if (m[1]) out.push(h('code', {}, m[2].replace(/^ (.+) $/, '$1')))
    else if (m[3]) out.push(h('b', {}, inline(m[3])))
    else if (m[4] ?? m[5]) out.push(h('em', {}, inline(m[4] ?? m[5])))
    else if (m[6]) out.push(away(m[7], m[6]))
    else if (m[8]) out.push(away(m[8], m[8]))
    else out.push(h('br'))
  }
  return [...out, text]
}

const code = (text) => h('pre.code', { tabindex: 0 }, inCells(text))
const FENCE = /^\s*(`{3,}(?=[^`]*$)|~{3,})/
const ITEM = /^(\s*)([-*+]|\d{1,9}[.)])\s+(.*)$/
const RULE = /^\s{0,3}([-*_])(\s*\1){2,}\s*$/
const HEAD = /^\s{0,3}(#{1,6})\s+(.*?)\s*#*$/
const COLUMNS = /^\s*\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)*\|?\s*$/
const indent = (l) => l.match(/^\s*/)[0].replace(/\t/g, '    ').length

// less takes n columns of space off the front, a tab as four.
const less = (l, n) => { while (n > 0 && /^\s/.test(l)) { n -= l[0] === '\t' ? 4 : 1; l = l.slice(1) } return l }

// cells splits a row of a table. A | in code, or after \, is no border.
const cells = (l) => (l.trim().replace(/^\|/, '').replace(/(?<!\\)\|$/, '').match(/(`[^`]*`|\\\||[^|])+|(?<=\|)(?=\|)/g) ?? []).map((c) => c.trim().replace(/\\\|/g, '|'))

const table = (l, next) => l.includes('|') && next?.includes('-') && COLUMNS.test(next) && cells(l).length === cells(next).length
const starts = (l, next) => FENCE.test(l) || ITEM.test(l) || RULE.test(l) || HEAD.test(l) || /^\s{0,3}>/.test(l) || table(l, next)

// markdown gives the parts of a text.
export function markdown(text) {
  return blocks(text.replace(/\r\n?/g, '\n').split('\n'))
}

// DEEP is how far quotes and lists go into each other. What is deeper is shown
// as the text it is: a line can have thousands of marks.
const DEEP = 20

function blocks(ls, depth = 0) {
  if (depth > DEEP) return [h('p', {}, ls.join('\n'))]
  const out = []
  for (let i = 0; i < ls.length;) {
    const l = ls[i]
    let m
    if (!l.trim()) i++
    else if ((m = FENCE.exec(l))) {
      const from = ++i, by = indent(l)
      while (i < ls.length && !(ls[i].trim().startsWith(m[1]) && !ls[i].trim().replaceAll(m[1][0], ''))) i++
      out.push(code(ls.slice(from, i++).map((x) => less(x, by)).join('\n')))
    } else if (RULE.test(l)) {
      out.push(h('hr'))
      i++
    } else if ((m = HEAD.exec(l))) {
      out.push(h(`p.h${Math.min(3, m[1].length)}`, { role: 'heading', 'aria-level': m[1].length + 1 }, inline(m[2])))
      i++
    } else if (/^\s{0,3}>/.test(l)) {
      const from = i
      while (i < ls.length && /^\s{0,3}>/.test(ls[i])) i++
      out.push(h('blockquote', {}, blocks(ls.slice(from, i).map((x) => x.replace(/^\s*> ?/, '')), depth + 1)))
    } else if (table(l, ls[i + 1])) {
      const sides = cells(ls[i + 1]).map((c) => (/^:-+:$/.test(c) ? 'mid' : /-:$/.test(c) ? 'right' : ''))
      const row = (tag, r) => { // one with more cells than the head keeps them
        const cs = cells(r)
        return h('tr', {}, Array.from({ length: Math.max(sides.length, cs.length) }, (_, n) => h(sides[n] ? `${tag}.${sides[n]}` : tag, {}, inline(cs[n] ?? ''))))
      }
      const from = i + 2
      for (i = from; i < ls.length && ls[i].trim() && ls[i].includes('|');) i++
      out.push(h('div.table', { tabindex: 0 }, h('table', {}, h('thead', {}, row('th', l)), h('tbody', {}, ls.slice(from, i).map((r) => row('td', r))))))
    } else if (ITEM.test(l)) {
      const [list, next] = items(ls, i, depth)
      out.push(list)
      i = next
    } else {
      const from = i++
      while (i < ls.length && ls[i].trim() && !starts(ls[i], ls[i + 1])) i++
      out.push(h('p', {}, inline(ls.slice(from, i).join('\n'))))
    }
  }
  return out
}

// items makes a list of the items at one depth. What stands deeper below an
// item belongs to it, also after an empty line.
function items(ls, i, depth) {
  const at = indent(ls[i]), numbered = /^\s*\d/.test(ls[i]), list = []
  const first = numbered ? parseInt(ls[i], 10) : 1
  while (i < ls.length) {
    const m = ITEM.exec(ls[i])
    if (!m || indent(ls[i]) < at || indent(ls[i]) > at + 1 || /\d/.test(m[2]) !== numbered || RULE.test(ls[i])) break
    const own = [m[3]]
    let j = i + 1
    for (; j < ls.length; j++) {
      const empty = !ls[j].trim()
      if (empty) {
        const more = ls.slice(j).find((x) => x.trim())
        if (!more || indent(more) <= at + 1) break
      } else if (indent(ls[j]) <= at + 1 && (own.at(-1) === '' || starts(ls[j], ls[j + 1]))) break
      own.push(ls[j])
    }
    const deep = Math.min(...own.slice(1).filter((x) => x.trim()).map(indent), 99)
    list.push(h('li', {}, blocks([own[0], ...own.slice(1).map((x) => less(x, deep))], depth + 1)))
    i = j
    while (i < ls.length && !ls[i].trim()) i++
  }
  return [h(numbered ? 'ol' : 'ul', { start: numbered && first !== 1 ? first : undefined }, list), i]
}
