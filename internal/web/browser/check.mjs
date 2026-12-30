// The web app in a real browser, on made-up data (scripts/webdemo). A few
// scenarios, each on a phone and on a wide window.
//
//   node check.mjs            Chromium, as CI runs it
//   BROWSER=webkit node check.mjs   the engine of an iPhone
//   SLOW=tree node check.mjs   with each answer of api/tree 1.5 s late, to
//                              find a check that reads before it is there
import { execFileSync, spawn } from 'node:child_process'
import { mkdtempSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import * as playwright from 'playwright'

const root = join(import.meta.dirname, '..', '..', '..')
const dir = mkdtempSync(join(tmpdir(), 'webcheck'))
const demoBin = join(dir, 'webdemo')
execFileSync('go', ['build', '-o', demoBin, './scripts/webdemo'], { cwd: root, stdio: 'inherit' })
const browser = await playwright[process.env.BROWSER ?? 'chromium'].launch()

let failed = 0
function must(ok, what) {
  if (!ok) failed++
  console.log(`${ok ? '  ok' : 'FAIL'}: ${what}`)
}

const SIZES = { phone: { viewport: { width: 390, height: 844 }, hasTouch: true }, wide: { viewport: { width: 1280, height: 800 } } }

// The browsers are where it is noon now: just after midnight nothing of the
// sample would be from today.
const east = 12 - new Date().getUTCHours()
const timezoneId = `Etc/GMT${east > 0 ? '-' : '+'}${Math.abs(east)}` // its sign is the other way round

// openPage goes to a part of the app, and ends once that is drawn: the part
// before has a heading too. Its listener comes after the app's own.
async function openPage(page, url, hash) {
  if (page.url().startsWith(url)) {
    await page.evaluate((to) => location.hash === to || new Promise((done) => { addEventListener('hashchange', done, { once: true }); location.hash = to }), hash)
  } else await page.goto(url + hash)
  await page.locator('h1:visible').first().waitFor()
}

// scenario runs one story in a page of its own, with a server of its own.
async function scenario(name, size, story, ...args) {
  const demo = spawn(demoBin, ['-listen', '127.0.0.1:0', ...args], { stdio: ['ignore', 'pipe', 'inherit'] })
  const line = await new Promise((done) => demo.stdout.once('data', done))
  const url = String(line).trim().split(' ').at(-1)
  const context = await browser.newContext({ ...SIZES[size], timezoneId })
  const page = await context.newPage()
  if (process.env.SLOW) await page.route(`**/api/${process.env.SLOW}{,?*}`, async (r) => { await new Promise((done) => setTimeout(done, 1500)); await r.continue().catch(() => {}) })
  page.setDefaultTimeout(8000)
  const errors = []
  let leaving = false // WebKit calls a request that a reload cuts an error of the page
  page.on('pageerror', (e) => { if (!leaving || !/api\/asks/.test(e)) errors.push(String(e)) })
  const reload = async () => { leaving = true; await page.reload(); leaving = false }
  page.on('console', (m) => { if (m.type() === 'error' && /Content Security|Refused/.test(m.text())) errors.push(m.text()) })
  const say = (ok, what) => must(ok, `${name}, ${size}: ${what}`)
  try {
    await story({ page, url, say, reload, hook: (h) => fetch(`${url}/demo/${h}`, { method: 'POST' }), open: (hash) => openPage(page, `${url}/`, `#${hash}`) })
    say(errors.length === 0, `no error in the page ${errors.join(' ')}`)
  } catch (e) {
    say(false, String(e))
  } finally {
    await context.close()
    demo.kill()
  }
}

// fits says that nothing scrolls sideways, nothing to tap is too small, and
// no text is: only the panes of a wide window can have letters down to 9 px.
async function fits(page) {
  return page.evaluate(() => {
    const bad = []
    if (document.documentElement.scrollWidth > innerWidth) bad.push(`scrolls sideways by ${document.documentElement.scrollWidth - innerWidth}`)
    for (const el of document.querySelectorAll('a, button')) {
      const r = el.getBoundingClientRect()
      if (r.width && r.height < 43.5 && !el.closest('.text')) bad.push(`${el.textContent.trim().slice(0, 30)} is ${Math.round(r.height)} px high`)
    }
    for (const el of document.querySelectorAll('#app *, #tabs *')) {
      if ([...el.childNodes].some((n) => n.nodeType === 3 && n.data.trim()) && !el.closest('[aria-hidden]') && !el.closest('.fit') && el.getBoundingClientRect().width && parseFloat(getComputedStyle(el).fontSize) < (el.closest('.tile .term, .here') ? 9 : 12)) bad.push(`small text: ${el.textContent.slice(0, 30)}`)
    }
    return bad.join('; ')
  })
}

// talk turns a pane to its conversation.
const talk = (page, size, name) => (size === 'phone' ? page.locator('[data-tab=chat]') : page.locator('.tile', { has: page.locator('header', { hasText: name }) }).getByRole('button', { name: 'Conversation' })).click()

const text = (page) => page.locator('#main').innerText()

const all = []
for (const size of ['phone', 'wide']) {
  all.push(scenario('lists', size, async ({ page, open, say, hook }) => {
    await open('now')
    const t = await text(page)
    say(t.startsWith('2 waiting for you') && t.indexOf('data') < t.indexOf('billing') && t.indexOf('billing') < t.indexOf('Working'), 'what waits is first, the longest wait on top')
    say(t.includes('<b>not bold</b>'), 'a title with HTML in it is text')
    say(t.includes('attic is not connected'), 'a host that is away is said so')
    let bad = await fits(page)
    say(bad === '', `Now fits ${bad}`)
    await hook('answered')
    await page.locator('h1', { hasText: '1 waiting for you' }).waitFor()
    say((await page.locator('.group').first().innerText()).includes('billing'), 'an answer moves the session to Working by itself')
    await page.locator('a[href="#machines"]:visible').first().focus()
    await page.keyboard.press('Enter')
    await page.locator('h1', { hasText: 'Machines' }).waitFor()
    for (const name of ['invoice work', 'weekly report']) await page.locator('#main .win', { hasText: name }).first().waitFor() // each host gives its own
    const m = await text(page)
    say(['invoice work', 'weekly report', 'Hidden panes', 'Outside tmux', '1 working then'].every((x) => m.includes(x)), 'Machines, opened with the keyboard, has every window')
    bad = await fits(page)
    say(bad === '', `Machines fits ${bad}`)
  }))
}
for (const size of ['phone', 'wide']) {
  all.push(scenario('panes not known', size, async ({ page, open, say, hook, reload }) => {
    await hook('unknown')
    await open('machines')
    const kite = page.locator('section.machine', { hasText: 'Payment providers' })
    await kite.locator('.win', { hasText: 'weekly report' }).waitFor()
    say(!(await kite.innerText()).includes('not known'), 'a state with no panes: the host itself gives its windows')
    await open('p/kite/%252')
    await page.locator('.term', { hasText: 'Which currency' }).waitFor()
    say((await page.locator('.head').innerText()).includes('on kite') && await page.locator('.head .cli.codex, .head .mark.codex').locator('visible=true').count() === 1, 'and a pane opens with its screen')
    await hook('refused')
    await page.waitForTimeout(1100) // an answer holds for a second
    await open('machines')
    await reload() // the page asks again by itself, but not at once
    await kite.locator('.note', { hasText: 'kite does not let studio peek' }).waitFor() // not known they are also while it asks
    const t = await kite.innerText()
    say(t.includes('Its windows are not known: kite does not let studio peek') && t.indexOf('Monthly export') < t.indexOf('Outside tmux') && t.indexOf('Monthly export') > 0 && t.indexOf('Payment providers') > t.indexOf('Outside tmux'), 'a host that does not give them: only the session with no pane is outside tmux')
    const bad = await fits(page)
    say(bad === '', `it fits ${bad}`)
    await open('p/kite/%252')
    const head = await page.locator('.head').innerText()
    say(head.includes('its window is not known'), `its session is not said to have no pane ${head}`)
    await open('p/kite/%251')
    say((await text(page)).includes('Its window is not known') && !(await text(page)).includes('no longer there'), 'and a pane is not said to be closed')
  }))
}
all.push(scenario('room for the screen', 'phone', async ({ page, open, say }) => {
  await open('p/studio/%251')
  await page.locator('.term', { hasText: 'review the invoice change' }).waitFor()
  const at = () => page.evaluate(() => Object.fromEntries(['.head', '.shows', '.term', '.dock'].map((x) => { const r = document.querySelector(x).getBoundingClientRect(); return [x, [r.top, r.bottom, r.width]] })))
  let r = await at()
  say(r['.term'][1] - r['.term'][0] > 0.7 * 844 && r['.term'][2] > 370, `the screen has most of the phone ${JSON.stringify(r)}`)
  say(r['.head'][1] <= r['.shows'][0] && r['.shows'][1] <= r['.term'][0] && r['.term'][1] <= r['.dock'][0] && r['.dock'][1] <= 844, 'and nothing is over it')
  await page.locator('button', { hasText: 'Fit its whole width' }).click()
  await page.locator('.picker a', { hasText: 'billing' }).click()
  await page.locator('.head h1', { hasText: 'billing' }).waitFor()
  say(await page.locator('.term.fit').count() === 1, 'the next pane has the size that was chosen')
  await page.locator('.quick .choice').first().waitFor()
  await page.locator('.term', { hasText: '14:20' }).waitFor()
  await page.waitForTimeout(200)
  r = await at()
  say(r['.dock'][1] <= 844 && r['.term'][1] - r['.term'][0] > 150 && await page.locator('.term').evaluate((el) => el.scrollHeight - el.scrollTop - el.clientHeight < 5), `with a question it still shows its end ${JSON.stringify(r)}`)
}))
for (const size of ['phone', 'wide']) {
  all.push(scenario('conversation', size, async ({ page, open, say, hook }) => {
    await open('now')
    await page.locator('a', { hasText: 'Open' }).nth(1).click()
    await talk(page, size, 'billing')
    await page.locator('.turn').nth(3).waitFor()
    say((await text(page)).includes('<script>alert(1)</script>') && await page.locator('.turn script').count() === 0, 'a prompt with HTML in it is text')
    const bad = await fits(page)
    say(bad === '', `it fits ${bad}`)
    await hook('answered')
    await page.locator('.turn', { hasText: '963 paid' }).waitFor()
    say(true, 'a new reply comes by itself')
    say(await page.locator('.turn').last().evaluate((el) => el.getBoundingClientRect().bottom < innerHeight), 'and is in view')
    await open('p/kite/%252')
    await talk(page, size, 'data')
    await page.locator('.chat', { hasText: 'sunstack org allow studio peek' }).waitFor()
    say(true, 'a host that does not allow it says how to')
  }))
}
for (const size of ['phone', 'wide']) {
  all.push(scenario('session page', size, async ({ page, open, say, hook }) => {
    await open('s/kite/00000000-0000-4000-8000-000000000900')
    await page.locator('.turn table').waitFor()
    const md = await page.evaluate(() => {
      const el = document.querySelector('.turn.it .text'), n = (q) => el.querySelectorAll(q).length
      return { nested: n('ol > li > ul > li > ul > li'), numbered: n('ol > li:nth-child(3)'), rows: n('tbody tr'), breaks: n('td br') + n('blockquote br'), links: [...el.querySelectorAll('a')].map((a) => `${a.protocol} ${a.rel}`), made: n('img, script'), text: el.textContent }
    })
    say(md.nested === 1 && md.numbered === 1 && md.rows === 3 && md.breaks === 2, `lists, a table and line breaks are shown as such ${JSON.stringify({ ...md, text: '' })}`)
    say(md.made === 0 && md.links.length === 2 && md.links.every((l) => l === 'https: noopener noreferrer') && md.text.includes('<img src=x onerror=alert(1)>') && md.text.includes('[a trap](javascript:alert(1))'), 'HTML and a link that is none stay text')
    const deep = await page.evaluate(async () => {
      const { markdown } = await import(new URL('md.js', document.baseURI))
      return ['> ', '>', '- ', '1. ', '> - '].map((mark) => {
        const el = document.createElement('div')
        try { el.append(...markdown(`${mark.repeat(20000)}the end`)) } catch (e) { return String(e) }
        return el.textContent.endsWith('the end') && el.querySelectorAll('blockquote, li').length <= 21
      })
    })
    say(deep.every((x) => x === true), `a line of thousands of marks is shown, as text from some depth on ${deep}`)
    say(await page.locator('.turn.you').count() === 2 && await page.locator('.turn.way').count() === 6 && await page.locator('.turn.it').count() === 1, 'prompts, notes on the way and the answer are told apart')
    await hook('finished')
    await page.locator('.turn.it', { hasText: 'both tests pass' }).waitFor()
    say(await page.locator('.turn.way').count() === 5 && await page.locator('.turn.it').count() === 2 && await page.locator('.turn').last().evaluate((el) => el.matches('.it')), 'the last text of a turn is its answer once the turn ends')
    let bad = await fits(page)
    say(bad === '', `it fits ${bad}`)
    if (size === 'wide') {
      await page.setViewportSize({ width: 2560, height: 1300 })
      const x = await page.evaluate(() => { const c = document.querySelector('.chat').getBoundingClientRect(), m = document.querySelector('#main').getBoundingClientRect(), o = document.querySelector('.head').getBoundingClientRect(); return { left: c.left - m.left, right: m.right - c.right, width: c.width, head: o.left - c.left } })
      say(Math.abs(x.left - x.right) < 2 && x.width > 600 && x.width < 800 && Math.abs(x.head) < 2, `on a very wide window it is one column in the middle ${JSON.stringify(x)}`)
      await page.locator('.chat').click()
      say(await page.locator('.chat').evaluate((el) => getComputedStyle(el).outlineStyle) === 'none', 'a click leaves no frame around it')
      await page.locator('.chat').focus()
      await page.keyboard.press('Shift+Tab')
      await page.keyboard.press('Tab')
      say(await page.evaluate(() => getComputedStyle(document.activeElement).outlineStyle) === 'solid', 'Tab shows where the keyboard is')
      await page.setViewportSize(SIZES.wide.viewport)
      const cut = await page.evaluate(() => { const side = document.querySelector('#side'); return side.scrollWidth > side.clientWidth || [...side.querySelectorAll('.mark, .map')].some((el) => el.getBoundingClientRect().left < 10) })
      say(!cut, 'no picture in the side bar is cut')
    }
    if (size === 'wide') {
      const frame = () => page.locator('.tile.sel').evaluate((el) => getComputedStyle(el, '::after').content)
      await open('p/studio/%253')
      await page.locator('.tile .term').waitFor()
      const alone = await page.locator('.tile.sel').count()
      await open('p/studio/%250')
      await page.locator('.tile').nth(2).waitFor()
      say(alone === 0 && await frame() !== 'none', 'the chosen pane has a frame only among others')
    }
    await hook('unread')
    await open('p/studio/%250')
    await talk(page, size, 'billing')
    const quick = page.locator('.quick:visible')
    await quick.locator('text=Type there').waitFor()
    await quick.locator('.tail', { hasText: 'Do you want to proceed?' }).waitFor()
    say(await quick.evaluate((el) => el.scrollHeight <= el.clientHeight + 1 && [...el.children].every((c) => c.getBoundingClientRect().bottom <= el.getBoundingClientRect().bottom - 8)), 'a question that only its screen can answer: shown whole, with the way to answer')
    say(!await page.locator('.composer:visible').count(), 'and no message box that would refuse')
    bad = await fits(page)
    say(bad === '', `it fits ${bad}`)
    await quick.locator('text=Type there').click()
    await page.locator('.here.ready').waitFor()
    say(await page.evaluate(() => Boolean(document.activeElement.closest('.here'))), 'which gives the keys to its terminal')
  }))
}
for (const size of ['wide']) {
  all.push(scenario('widths', size, async ({ page, open, say }) => {
    for (const width of [900, 1440, 2560]) {
      await page.setViewportSize({ width, height: 900 })
      const at = []
      for (const list of ['now', 'projects', 'machines', 'news']) {
        await open(list)
        await page.locator('#main .card').first().waitFor()
        at.push(await page.evaluate(() => { const m = document.querySelector('#main').getBoundingClientRect(), d = document.querySelector('#main > div').getBoundingClientRect(); return [Math.round(d.left - m.left), Math.round(m.right - d.right), Math.round(document.querySelector('#find input').getBoundingClientRect().left - d.left)].join() }))
        const bad = await fits(page)
        if (bad) say(false, `${list} fits ${width} ${bad}`)
      }
      const [left, right, find] = at[0].split(',').map(Number)
      say(new Set(at).size === 1 && Math.abs(left - right) < 17 && find === 0, `the lists have one width, in the middle of ${width} ${at.join(' ')}`)
    }
    await open('machines')
    const gap = await page.locator('.machine header').first().evaluate((el) => el.querySelector('button').getBoundingClientRect().left - el.querySelector('div').getBoundingClientRect().right)
    say(gap < 40, 'the button of a machine is beside its name')
  }))
}
for (const size of ['phone', 'wide']) {
  all.push(scenario('window', size, async ({ page, open, say, hook }) => {
    let streams = 0
    page.on('request', (r) => { if (r.url().includes('/api/view')) streams++ })
    await open('now')
    await page.locator('a', { hasText: 'Open' }).nth(1).click()
    const screen = page.locator('.term', { hasText: '1. Yes' })
    await screen.waitFor()
    say(await page.locator('.term').count() === (size === 'phone' ? 1 : 3), size === 'phone' ? 'one screen, the chosen one' : 'every pane of the window is live')
    await page.waitForFunction(() => [...document.querySelectorAll('.term span')].some((el) => el.textContent === 'Do you want to proceed?' && getComputedStyle(el).fontWeight === '700')) // drawn again at each change
    say(true, 'colors and weight are kept')
    if (size === 'wide') say(await page.locator('.term span', { hasText: 'BLUE' }).evaluate((el) => { const c = getComputedStyle(el); return c.color !== getComputedStyle(el.closest('.term')).color && c.backgroundColor !== 'rgba(0, 0, 0, 0)' }), 'plain text on a color can be read')
    const symbols = await page.evaluate(async () => {
      await document.fonts.ready
      const width = (t) => { const s = document.createElement('span'); s.textContent = t; document.querySelector('.term').append(s); const w = s.getBoundingClientRect().width; s.remove(); return w }
      return { loaded: [...document.fonts].some((f) => f.family.includes('Symbols') && f.status === 'loaded'), off: Math.abs(width('\ue0a0'.repeat(20)) / width('M'.repeat(20)) - 1) }
    })
    // 0.026 is SF Mono, whose cell is wider than that of Menlo and DejaVu Sans Mono.
    say(symbols.loaded && symbols.off < 0.04, `the symbols of Nerd Fonts are there, one cell wide ${JSON.stringify(symbols)}`)
    let bad = await fits(page)
    say(bad === '', `it fits ${bad}`)
    if (size === 'wide') await page.locator('.term', { hasText: 'Watching for changes' }).waitFor()
    const before = streams
    if (size === 'phone') await page.locator('.picker a', { hasText: 'npm' }).click()
    else await page.locator('.tile', { hasText: 'Watching for changes' }).locator('header a').click()
    await page.locator('.term', { hasText: 'Watching for changes <i>everywhere</i>' }).waitFor()
    await page.locator('.head h1', { hasText: 'npm' }).waitFor()
    say(await page.locator('.term i').count() === 0, 'another pane of the window, with HTML in it as text')
    if (size === 'wide') say(streams === before, 'choosing a pane opens nothing again')
    await hook('answered')
    await page.locator('.term', { hasText: 'change 1' }).first().waitFor()
    say(true, 'a change on the screen comes by itself')
    await open('p/studio/%254')
    const wide = page.locator('.term', { hasText: '180 cells wide' }).first()
    await wide.waitFor()
    say(await wide.evaluate((el) => el.scrollHeight - el.scrollTop - el.clientHeight < 40), 'a screen starts at its end')
    if (size === 'phone') {
      await page.locator('button', { hasText: 'Fit its whole width' }).click()
      say(await wide.evaluate((el) => el.scrollWidth <= el.clientWidth + 1), 'a wide screen can be shown whole')
    }
    bad = await fits(page)
    say(bad === '', `the wide one fits ${bad}`)
    await open('p/studio/%253')
    await hook('closed')
    await page.locator('h1:visible', { hasText: 'It is no longer there' }).waitFor()
    say(true, 'a pane that closes is said to be gone')
  }))
}
// borders gives how far the lines of a drawn table are out of place: the most
// that a column of them moves from row to row, in pixels.
const borders = (el) => el.evaluate((el) => {
  const rows = [[]], range = document.createRange(), walk = document.createTreeWalker(el, NodeFilter.SHOW_TEXT)
  while (walk.nextNode()) {
    for (const [i, c] of walk.currentNode.data.split('').entries()) {
      if (c === '\n') rows.push([])
      if (!'│┌┬┐├┼┤└┴┘'.includes(c)) continue
      range.setStart(walk.currentNode, i)
      range.setEnd(walk.currentNode, i + 1)
      const b = range.getBoundingClientRect()
      rows.at(-1).push(b.left + b.width / 2)
    }
  }
  const table = rows.filter((r) => r.length)
  const off = Math.max(...table[0].map((_, i) => { const xs = table.map((r) => r[i]); return Math.max(...xs) - Math.min(...xs) }))
  return { rows: table.length, off: Number(off.toFixed(2)), same: table.every((r) => r.length === table[0].length) }
})
const MIXED = '│ install  │ \u5b89\u88c5\u8bf4\u660e\uff1a\u5148\u4e0b\u8f7d\uff0c\u518d\u8fd0\u884c\u4e00\u6b21\u300c\u8bbe\u7f6e\u300d\u3002   │ ✅ done   │\n│ billing  │ Invoice \u53d1\u7968\u7684\u72b6\u6001 “open” / “paid”       │ ⚠\ufe0f check  │'
for (const size of ['phone', 'wide']) {
  all.push(scenario('cells', size, async ({ page, open, say, hook }) => {
    const straight = async (el, rows, what) => { const b = await borders(el); say(b.rows === rows && b.same && b.off < 1, `the borders of a mixed table are straight ${what} ${JSON.stringify(b)}`) }
    await hook('tables')
    await open('p/studio/%253')
    const term = page.locator('.term', { hasText: '\u5b89\u88c5\u8bf4\u660e' })
    await term.waitFor()
    await straight(term, 9, 'on a screen')
    const copied = await term.evaluate((el) => { getSelection().selectAllChildren(el); const t = getSelection().toString(); getSelection().removeAllRanges(); return [t.trimEnd(), el.textContent.trimEnd()] })
    say(copied[0] === copied[1] && copied[0].includes(MIXED), 'what is copied is the text itself')
    say(await term.getByText('\u5df2\u4fdd\u5b58').evaluate((el) => { for (let x = el; x.matches('.term *'); x = x.parentElement) if (getComputedStyle(x).textDecorationLine === 'underline') return true }), 'and it keeps its look')
    if (size === 'phone') {
      await page.locator('button', { hasText: 'Fit its whole width' }).click()
      const room = await term.evaluate((el) => { const r = document.createRange(); r.selectNodeContents(el); return [r.getBoundingClientRect().width / (el.clientWidth - 28), el.scrollWidth <= el.clientWidth] })
      say(room[1] && room[0] > 0.93, `the whole width is what it fits ${room}`)
      await straight(term, 9, 'when it is fitted')
    }
    await open('p/studio/%254')
    await talk(page, size, 'shop-ui')
    const code = page.locator('.code', { hasText: '\u5b89\u88c5\u8bf4\u660e' })
    await code.waitFor()
    await straight(code, 9, 'in a conversation')
    let bad = await fits(page)
    say(bad === '', `it fits ${bad}`)
    await open('o/studio/%253')
    const mini = page.locator('.mini', { hasText: '\u5b89\u88c5\u8bf4\u660e' })
    await mini.waitFor()
    await straight(mini, 9, 'in the overview')
    await open('p/studio/%250')
    await page.locator('.quick:visible').locator('text=Type there').waitFor()
    if (size === 'phone') await talk(page, size, 'billing')
    else await open('now')
    const tail = page.locator('.tail', { hasText: '\u53d1\u7968' })
    await tail.waitFor()
    await straight(tail, 3, 'at the end of a screen that waits')
    bad = await fits(page)
    say(bad === '', `and that fits ${bad}`)
  }))
}
for (const size of ['phone', 'wide']) {
  all.push(scenario('ways', size, async ({ page, open, say }) => {
    await open('projects')
    const t = await text(page)
    say(t.indexOf('invoice work') < t.indexOf('docs') && t.includes('Also open here: npm'), 'Projects has the sessions of each folder, what waits first, and its other panes')
    let bad = await fits(page)
    say(bad === '', `Projects fits ${bad}`)
    await page.keyboard.press('/')
    await page.keyboard.type('codex kite')
    await page.locator('.row', { hasText: 'Monthly export' }).waitFor()
    say(await page.locator('#main .row').count() === 1, 'find leaves what has every word, on any host')
    await page.keyboard.press('Enter')
    await page.locator('h1:visible', { hasText: 'data' }).waitFor()
    say(true, 'and Enter opens it')
    await open('machines')
    await page.keyboard.press('/')
    await page.locator('#find input').fill('docs')
    await page.locator('#main .win').first().waitFor()
    await page.keyboard.press('Enter')
    await page.locator('h1:visible', { hasText: 'Setup page' }).waitFor()
    say(await page.locator('.minis').count() === 0, 'in Machines too: the window, not all screens')
    await open('p/studio/%250')
    await page.getByLabel('Show every screen of this tmux session').click()
    await page.locator('.mini', { hasText: 'Do you want to proceed?' }).waitFor()
    say(await page.locator('.mini').count() === 4, 'every screen of the tmux session, live')
    bad = await fits(page)
    say(bad === '', `they fit ${bad}`)
    await page.locator('.minis a', { hasText: 'review' }).click()
    await page.locator('.term', { hasText: 'status.test.ts' }).waitFor()
    say(true, 'one of them opens its pane')
    if (size === 'wide') return
    const swipe = (from, to) => page.evaluate(([a, b]) => {
      const el = document.querySelector('.head') // WebKit on a desktop makes no Touch
      const send = (type, x) => { const t = [{ clientX: x, clientY: 60 }]; el.dispatchEvent(Object.assign(new Event(type, { bubbles: true }), { touches: type === 'touchstart' ? t : [], changedTouches: t })) }
      send('touchstart', a)
      send('touchend', b)
    }, [from, to])
    await swipe(300, 100)
    await page.locator('.head h1', { hasText: 'npm' }).waitFor()
    await swipe(100, 300)
    await page.locator('.head h1', { hasText: 'review' }).waitFor()
    say(true, 'a swipe goes to the next pane and back')
  }))
}
for (const size of ['phone', 'wide']) {
  all.push(scenario('answer', size, async ({ page, open, say, hook }) => {
    const sent = []
    page.on('request', (r) => { if (r.url().endsWith('/api/answer')) sent.push(r.postDataJSON()) })
    await open('now')
    const card = page.locator('.ask', { hasText: 'billing' })
    await card.locator('.code', { hasText: 'npm run migrate -- --env staging && psql' }).waitFor()
    say((await card.innerText()).includes('<b>now</b>'), 'a waiting card has the whole command, with HTML in it as text')
    say(await page.locator('.choice', { hasText: 'Type something else' }).count() === 0, 'an answer that needs typing is left to the window')
    await page.locator('.choice', { hasText: 'CAD' }).click()
    await page.locator('.why', { hasText: 'sunstack org trust studio --control' }).waitFor()
    say(await page.locator('.ask').count() === 2, 'a host that does not allow it says how to, and the question stays')
    await open('p/studio/%250')
    const quick = page.locator('.quick:visible')
    await quick.locator('.choice.keeps').click()
    await quick.locator('text=Tap it again to give it').waitFor()
    say(sent.length === 1 && await quick.locator('.choice.yes').count() === 0, 'what allows more than once is asked again, and not sent yet')
    const bad = await fits(page)
    say(bad === '', `it fits ${bad}`)
    await quick.locator('.choice', { hasText: 'Go back' }).click()
    await quick.locator('.choice.yes').dblclick()
    await page.locator('.head .state', { hasText: 'Working' }).waitFor()
    say(sent.length === 2 && sent[1].choice === 1 && sent[1].kind === 'yes' && sent[1].question === 'q1', `a double tap on Yes answers once ${JSON.stringify(sent)}`)
    say(await quick.count() === 0, 'the question goes when the session goes on')
  }))
  all.push(scenario('notifications', size, async ({ page, open, say, hook, reload }) => {
    await open('projects')
    const bell = size === 'phone' ? page.locator('#bell') : page.locator('#side a[href="#news"]')
    await bell.filter({ hasText: '4' }).waitFor() // two wait, two are new beside them
    say(true, 'the bell counts what waits and what is new')
    await bell.click()
    await page.locator('h1', { hasText: 'Notifications' }).waitFor()
    const t = await text(page)
    say(t.indexOf('Approvals') < t.indexOf('Today') && t.indexOf('Today') < t.indexOf('Yesterday') && t.includes('old <b>report</b> ended') && t.includes('attic is not connected'), 'what waits is first, then what happened, by day')
    say(await page.locator('.new').count() === 3, 'what came since the last visit is marked')
    let bad = await fits(page)
    say(bad === '', `it fits ${bad}`)
    await page.locator('.choice.yes').click()
    await page.locator('.event', { hasText: 'billing was answered' }).waitFor()
    say(await page.locator('.ask').count() === 1, 'an answer here clears the question, and is told')
    const view = page.waitForResponse((r) => r.url().includes('/api/view'))
    await page.locator('a.event', { hasText: 'shop-ui' }).click()
    await page.locator('h1:visible', { hasText: 'shop-ui' }).waitFor()
    say(true, 'an event opens its session')
    await view // WebKit calls a reload that cuts a connection in its making an error of the page
    await reload()
    await open('news')
    await page.locator('.event').first().waitFor()
    say(await page.locator('.new').count() === 0, 'what was seen is not new again')
  }))
}
for (const size of ['phone', 'wide']) {
  all.push(scenario('do', size, async ({ page, open, say }) => {
    const sent = []
    page.on('request', (r) => { if (r.url().endsWith('/api/do')) sent.push(r.postDataJSON()) })
    await open('p/studio/%251')
    await talk(page, size, 'review')
    const box = page.getByLabel('Message', { exact: true })
    say(await box.getAttribute('placeholder') === 'Message review', 'the message box says who gets it')
    await box.fill('over a draft')
    await page.getByLabel('Send').click()
    const why = page.locator('.composer .why')
    await why.filter({ hasText: 'already holds text' }).waitFor()
    say(await box.inputValue() === 'over a draft', 'a message that is refused says why, and stays')
    for (const [words, says] of [['in its turn', 'Not sent. It is still working'], ['at a menu', 'Not sent. It waits for an answer'], ['held before', 'Not sent. An earlier message'], ['not confirmed', 'It may have been sent']]) {
      await box.fill(words)
      await page.getByLabel('Send').click()
      await why.filter({ hasText: says }).waitFor()
      const t = await why.innerText()
      say(t.startsWith(says) && !/sunstack|--|%\d/.test(t) && await box.inputValue() === words, `"${words}" is told in plain words, and stays: ${t}`)
    }
    await box.fill('Look at <b>void</b> too')
    if (size === 'wide') { await box.press('Shift+Enter'); await box.pressSequentially('please'); await box.press('Enter') } else await page.getByLabel('Send').click()
    await page.locator('.turn.you', { hasText: 'Look at <b>void</b> too' }).waitFor()
    say(await box.inputValue() === '' && sent.at(-1).text === `Look at <b>void</b> too${size === 'wide' ? '\nplease' : ''}`, 'one that is sent shows in the conversation')
    let bad = await fits(page)
    say(bad === '', `the message box fits ${bad}`)
    // A picture of 2600 x 1300, which is made smaller and sent in parts.
    const png = Buffer.from(await page.evaluate(async () => {
      const c = document.createElement('canvas'), x = c.getContext('2d')
      c.width = 2600
      c.height = 1300
      const all = x.createImageData(2600, 1300)
      for (let i = 0; i < all.data.length; i++) all.data[i] = i % 4 === 3 ? 255 : (i * 7919) % 251
      x.putImageData(all, 0, 0)
      return c.toDataURL('image/png').split(',')[1]
    }), 'base64')
    const from = sent.length
    await page.locator('.composer:visible input[type=file]').setInputFiles([{ name: 'a.png', mimeType: 'image/png', buffer: png }, { name: 'b.txt', mimeType: 'text/plain', buffer: Buffer.from('no picture') }])
    await page.locator('.composer .why', { hasText: 'b.txt cannot be read' }).waitFor()
    say(await page.locator('.picture').count() === 1 && await page.getByLabel('Send').isEnabled(), 'a picture shows small before it is sent, and what is none is told')
    bad = await fits(page)
    say(bad === '', `it fits ${bad}`)
    await page.getByLabel('Remove picture 1').click()
    say(await page.locator('.picture').count() === 0 && await page.getByLabel('Send').isDisabled(), 'it can be taken out')
    await page.locator('.composer:visible input[type=file]').setInputFiles([{ name: 'a.png', mimeType: 'image/png', buffer: png }])
    await page.locator('.picture').waitFor()
    await page.getByLabel('Send').click()
    await page.locator('.picture').waitFor({ state: 'detached' })
    const parts = sent.slice(from).filter((r) => r.op === 'image').map((r) => r.part), whole = Buffer.concat(parts.map((p) => Buffer.from(p.data, 'base64')))
    const shape = await page.evaluate(async (b) => { const i = await createImageBitmap(new Blob([Uint8Array.from(atob(b), (x) => x.charCodeAt(0))])); return [i.width, i.height] }, whole.toString('base64'))
    say(parts.length > 1 && whole.length === parts[0].size && shape.join() === '2000,1000' && sent.at(-1).op === 'prompt' && sent.at(-1).images.join() === parts[0].id, `its parts come whole and in order, then the message ${parts.length} ${shape}`)
    const n = sent.length
    await page.getByLabel('Stop its turn').click()
    say(sent.length === n, 'a stop asks once more')
    await page.getByLabel('Stop its turn').click()
    await page.waitForFunction(() => document.querySelector('.composer .why').hidden || !document.querySelector('.composer .why').textContent.includes('again'))
    say(sent.at(-1).op === 'stop' && sent.at(-1).session.endsWith('2'), 'and then stops this session')
    if (size === 'phone') await page.locator('[data-tab=screen]').click()
    const menu = async (...items) => { await page.locator('.head').getByLabel('More for review').click(); for (const x of items) await page.locator('#sheet').getByRole('button', { name: x }).first().click() }
    await menu()
    bad = await fits(page)
    say(bad === '', `the menu fits ${bad}`)
    await page.keyboard.press('Escape')
    await menu('Close it With undo')
    await page.locator('#notice', { hasText: 'Closed' }).getByRole('button', { name: 'Undo' }).click()
    await page.locator('#notice', { hasText: 'It is back' }).waitFor()
    say(sent.at(-2).op === 'close' && !sent.at(-2).now && sent.at(-1).op === 'undo' && sent.at(-1).target === '%1', 'a close can be undone')
    const m = sent.length
    await menu('Close it now')
    say(sent.length === m, 'one with no undo asks first')
    await page.locator('#sheet').getByRole('button', { name: 'Leave it' }).click()
    await menu('Rename it')
    await page.keyboard.type('invoices')
    await page.keyboard.press('Enter')
    for (let i = 0; i < 50 && sent.length === m; i++) await page.waitForTimeout(50)
    say(sent.length === m + 1 && sent.at(-1).op === 'rename-window' && sent.at(-1).name === 'invoices', 'a window gets a new name')
    await open('projects')
    await page.getByLabel('Start a session in docs').click()
    const tools = await page.locator('#sheet .item').allInnerTexts()
    await page.locator('#sheet').getByRole('button', { name: 'Claude Code' }).click()
    await page.locator('h1:visible', { hasText: 'Setup page' }).waitFor()
    const started = sent.at(-1)
    await page.locator('.head').getByLabel('More for Setup page').click()
    await page.locator('#sheet').getByRole('button', { name: 'End the session' }).click()
    say((await page.locator('#sheet').innerText()).includes('still runs in the background') && sent.at(-1).op === 'start', 'an idle session with a command in the background is not ended at once')
    await page.locator('#sheet').getByRole('button', { name: 'Leave it' }).click()
    await talk(page, size, 'Setup page')
    const stop = page.locator('.composer:visible .stop')
    const before = await stop.isVisible()
    await page.getByLabel('Message', { exact: true }).fill('in its turn')
    await page.getByLabel('Send').click()
    await page.locator('.composer .why', { hasText: 'Stop button' }).waitFor()
    say(!before && await stop.isVisible(), 'the Stop button that it names is there, also before the state says so')
    say(tools.map((t) => t.trim()).sort().join() === 'Antigravity CLI,Claude Code,Codex' && started.op === 'start' && started.dir === '/work/docs', 'a session starts in a known folder, with a CLI that can be started')
  }))
}
for (const size of ['phone', 'wide']) {
  all.push(scenario('terminal', size, async ({ page, open, say, hook }) => {
    const wide = size === 'wide'
    let loaded = 0
    page.on('request', (r) => { if (r.url().includes('/xterm/')) loaded++ })
    let ws, reach = true
    await page.routeWebSocket(/api\/terminal/, (x) => { if (!reach) { x.close(); return } ws = x; x.connectToServer() })
    await open('p/studio/%250')
    const screen = page.locator('.tile .term').first(), rows = page.locator('.xterm-rows'), here = page.locator('.here.ready'), says = page.locator('.says:visible')
    const has = () => page.evaluate(() => Boolean(document.activeElement?.closest('.here')))
    await screen.filter({ hasText: '1. Yes' }).waitFor()
    if (wide) {
      say(loaded === 0, 'the terminal is not loaded before it is asked for')
      // The size comes from an observer, which can be later than the text.
      const lines = () => page.locator('.tile .term').evaluateAll((els) => els.map((el) => { const l = parseFloat(getComputedStyle(el).lineHeight); return [el.scrollTop / l, el.clientHeight / l] }))
      const cut = (all) => all.flat().some((n) => Math.abs(n - Math.round(n)) > 0.1)
      let at = await lines()
      for (let i = 0; i < 20 && cut(at); i++) { await page.waitForTimeout(100); at = await lines() }
      say(!cut(at), `each tile begins and ends with a whole line${cut(at) ? ` ${JSON.stringify(at)}` : ''}`)
      const b = await screen.boundingBox()
      await page.mouse.move(b.x + 12, b.y + 8)
      await page.mouse.down()
      await page.mouse.move(b.x + 220, b.y + 30, { steps: 4 })
      await page.mouse.up()
      await page.waitForTimeout(200)
      say(await page.evaluate(() => getSelection().toString().length > 3) && await page.locator('.here').count() === 0, 'to mark text does not type')
      await page.evaluate(() => getSelection().removeAllRanges())
      await screen.click({ position: { x: 150, y: 20 } })
    } else {
      const q = page.locator('.quick:visible .choice')
      const over = await q.evaluateAll((els) => els.map((el) => { el.scrollIntoView({ block: 'end' }); const r = el.getBoundingClientRect(); return [0.1, 0.5, 0.9].every((y) => el.contains(document.elementFromPoint(r.left + r.width / 2, r.top + r.height * y))) }))
      say(over.length === 3 && over.every(Boolean), `nothing covers an answer ${over}`)
      await screen.tap({ position: { x: 100, y: 60 } })
    }
    await here.waitFor()
    await rows.filter({ hasText: 'Terminal of %0' }).waitFor()
    say(await has() && await page.locator('.term', { hasText: '1. Yes' }).count() === 0, `a ${wide ? 'click' : 'tap'} puts the terminal there, with the keys`)
    if (wide) say(await page.locator('.tile.is-type').count() === 1 && (await page.locator('.tile.is-type header').innerText()).includes('Keys go here') && await page.locator('.tile.is-type').evaluate((el) => getComputedStyle(el, '::after').borderTopWidth) === '3px', 'and says where the keys go')
    say(await rows.locator('span', { hasText: 'true color' }).evaluate((el) => getComputedStyle(el).color) === 'rgb(120, 200, 160)', 'it has its colors')
    const size0 = await rows.locator('> div').count()
    say(size0 === 50, `it has the pane's own size ${size0}`)
    const bad = await fits(page)
    say(bad === '', `it fits ${bad}`)
    await page.keyboard.type('hello')
    await rows.filter({ hasText: '$ hello' }).waitFor()
    await page.evaluate(() => { const d = new DataTransfer(); d.setData('text/plain', 'one\ntwo'); document.querySelector('.xterm-helper-textarea').dispatchEvent(new ClipboardEvent('paste', { clipboardData: d, bubbles: true, cancelable: true })) })
    await rows.filter({ hasText: '</paste>' }).waitFor()
    say((await rows.innerText()).includes('<paste>one'), 'what is pasted goes as one paste')
    await page.evaluate(() => { const d = new DataTransfer(); d.setData('text/plain', 'much '.repeat(250000)); document.querySelector('.xterm-helper-textarea').dispatchEvent(new ClipboardEvent('paste', { clipboardData: d, bubbles: true, cancelable: true })) })
    await says.filter({ hasText: 'Nothing was pasted' }).waitFor()
    await page.keyboard.type('after')
    await rows.filter({ hasText: 'after' }).waitFor()
    say(!(await rows.innerText()).includes('much'), 'a paste that is too large is refused whole, and said so')
    if ((process.env.BROWSER ?? 'chromium') === 'chromium') {
      const cdp = await page.context().newCDPSession(page)
      for (const t of ['n', 'ni', 'ni hao']) await cdp.send('Input.imeSetComposition', { text: t, selectionStart: t.length, selectionEnd: t.length })
      await page.waitForTimeout(100)
      const early = (await rows.innerText()).includes('ni hao')
      await cdp.send('Input.insertText', { text: '\u4f60\u597d' })
      await rows.filter({ hasText: '\u4f60\u597d' }).waitFor()
      say(!early && !(await rows.innerText()).includes('ni\u4f60'), 'what an input method composes goes when it is chosen')
    }
    if (wide) {
      await page.keyboard.press('Escape')
      await page.keyboard.press('Tab')
      say(await has(), 'Esc and Tab belong to the pane')
    } else {
      await page.getByLabel('Ctrl', { exact: true }).tap()
      await page.keyboard.type('c')
      await rows.filter({ hasText: '^C' }).waitFor()
      await page.getByLabel('Up', { exact: true }).tap()
      await rows.filter({ hasText: '<up>' }).waitFor()
      say(await has(), 'the key bar sends its keys, and the keyboard stays open')
      await page.getByLabel('Fit the pane to this screen').tap()
      await rows.filter({ hasText: 'fitted' }).waitFor()
      await page.waitForFunction(() => { const x = document.querySelector('.here'); return x.scrollWidth <= x.clientWidth && document.querySelectorAll('.xterm-rows > div').length < 50 })
      await page.getByLabel('Fit the pane to this screen').tap()
      await rows.filter({ hasText: 'its own size' }).waitFor()
      say(await rows.locator('> div').count() === 50, 'fit is a button, and gives the size back')
    }
    await hook('answered')
    await page.waitForTimeout(500)
    await page.keyboard.type('xstate') // Esc takes the first one
    await rows.filter({ hasText: 'state' }).waitFor()
    say(await has(), 'a change of state leaves the keys where they are')
    reach = false
    await ws.close()
    await says.filter({ hasText: 'Keys go nowhere' }).waitFor()
    await page.keyboard.type('gone')
    reach = true
    await says.waitFor({ state: 'hidden' })
    await page.keyboard.type('here')
    await rows.filter({ hasText: '$ here' }).waitFor()
    say(!(await rows.innerText()).includes('gone'), 'it connects again by itself, and does not send what was typed meanwhile')
    if (wide) {
      await page.locator('.tile.is-type').getByRole('button', { name: 'Enlarge' }).click()
      say(await page.locator('.tile').count() === 1 && await has(), 'one pane can have all the room, and keeps the keys')
      await page.getByRole('button', { name: 'Show all' }).click()
      await page.keyboard.press('Control+Shift+Period')
      await screen.waitFor()
      say(!await has() && await screen.evaluate((el) => el === document.activeElement), 'Ctrl Shift . leaves it')
      await page.keyboard.press('Enter')
      await here.waitFor()
      say(await has(), 'and Enter goes back in')
      const review = page.locator('.tile', { has: page.locator('header', { hasText: 'review' }) })
      await review.getByRole('button', { name: 'Conversation' }).click()
      await review.locator('.turn').first().waitFor()
      say(await page.locator('.here').count() === 1 && await review.locator('.term').count() === 0, 'another pane can show its conversation meanwhile')
      await review.getByLabel('Message', { exact: true }).click()
      await page.locator('.here').waitFor({ state: 'detached' })
      say(true, 'who goes to a message box has left the terminal')
      await open('p/studio/%253')
      await open('p/studio/%251')
      say(await review.locator('.composer').isVisible() && await page.locator('.is-chat').count() === 1, 'each pane keeps its choice')
      await review.getByRole('button', { name: 'Terminal' }).click()
      await here.waitFor()
      say(await has(), 'and goes back to its terminal the same way')
    } else {
      await page.getByRole('button', { name: 'Done' }).tap()
      await screen.waitFor()
      say(await page.locator('.keys').count() === 0, 'Done leaves it')
    }
    await open('p/studio/%254')
    await page.locator('.here').waitFor({ state: 'detached' })
    say(await page.evaluate(() => !Object.hasOwn(document, 'createElement') && document.adoptedStyleSheets.length === 0), 'and leaves nothing behind')
    await open('t/studio/%253')
    await rows.filter({ hasText: 'Terminal of %3' }).waitFor()
    say(await has(), 'an old link to a terminal opens the pane with its keys')
    await hook('closed')
    await page.locator('h1:visible', { hasText: 'It is no longer there' }).waitFor()
    say(!await has(), 'a pane that closes gives its keys to nobody')
    await open('t/kite/%252')
    await says.filter({ hasText: 'sunstack org trust studio --control' }).waitFor()
    say(await page.locator('.here').count() === 0, 'a host that does not allow it says how to')
    await hook('old')
    await open('t/studio/%250')
    await says.filter({ hasText: 'older version' }).waitFor()
    await screen.click({ position: { x: 100, y: 20 } })
    await talk(page, size, 'billing')
    say(await page.locator('.here').count() === 0, 'a host with an older version keeps its live screens and conversations')
  }))
}
for (const size of ['phone', 'wide']) {
  all.push(scenario('options', size, async ({ page, open, say, hook, reload }) => {
    const sent = []
    page.on('request', (r) => { if (r.url().endsWith('/api/do')) sent.push(r.postDataJSON()) })
    const box = page.getByLabel('Message', { exact: true }), options = page.locator('.options'), option = (name) => options.getByRole('button', { name })
    await open('p/studio/%254')
    await talk(page, size, 'shop-ui')
    await page.locator('.turn.it').last().waitFor()
    await box.waitFor()
    say(!await options.isVisible(), 'a reply with no options has no buttons')
    await box.fill('and tell Ana')
    await page.waitForTimeout(1100) // an answer holds for a second
    await hook('offers')
    await option('Release now').waitFor()
    say((await options.locator('.option').allInnerTexts()).join('|').replace(/\n+/g, ' ') === '1. Release now Recommended|2. Wait for the review <b>of review</b>|3. \u5148\u770b\u7ed3\u8d26\u9875\u9762', 'the options that a reply ends with are buttons, as text')
    let bad = await fits(page)
    say(bad === '', `they fit ${bad}`)
    const place = await page.evaluate(() => { const r = (q) => document.querySelector(q).getBoundingClientRect(); return [[...document.querySelectorAll('.turn')].at(-1).getBoundingClientRect().bottom - r('.options').top, r('.options').bottom - r('.composer .box').top] })
    say(place.every((x) => x < 1), `below the reply and above the message box ${place}`)
    await option('Release now').click()
    say(await box.inputValue() === '1. Release now\nand tell Ana' && await option('Release now').getAttribute('aria-pressed') === 'true', 'a press writes the option above the draft that is there')
    await option('Wait').click()
    say(await box.inputValue() === '2. Wait for the review <b>of review</b>\nand tell Ana', 'another one takes its place')
    await option('Wait').click()
    say(await box.inputValue() === 'and tell Ana' && sent.length === 0, 'the same one again takes it out, and nothing is sent')
    await hook('works')
    await options.waitFor({ state: 'hidden' })
    await hook('rests')
    await options.waitFor()
    say(await box.inputValue() === 'and tell Ana', 'they are there only while the session is idle')
    await page.getByLabel('Put the options away').click()
    say(!await options.isVisible(), 'they can be put away')
    await open('now')
    await open('p/studio/%254')
    await page.locator('.turn.it').last().waitFor()
    await page.waitForTimeout(300)
    say(!await options.isVisible() && await box.inputValue() === 'and tell Ana', 'and stay away')
    await reload()
    await talk(page, size, 'shop-ui')
    await option('Release now').click()
    await page.waitForTimeout(1100)
    await page.getByLabel('Send').click()
    await page.locator('.turn.you', { hasText: '1. Release now' }).waitFor()
    say(sent.length === 1 && sent[0].text === '1. Release now' && !await options.isVisible(), 'what is sent is the draft, and then they are gone')
  }))
}
all.push(scenario('side list', 'wide', async ({ page, open, say, hook, reload }) => {
  const side = page.locator('#side'), part = (id) => side.locator(`[data-part="${id}"]`), row = (name) => side.locator('.row', { hasText: name })
  const names = async (id) => (await part(id).locator('.row b').allInnerTexts()).join()
  const all = () => side.locator('.row b').allInnerTexts().then((x) => x.join())
  const tops = () => side.locator('.row').evaluateAll((els) => els.map((el) => Math.round(el.getBoundingClientRect().top)).join())
  await open('now')
  for (const name of ['invoice work', 'load test', 'Window 0']) await row(name).waitFor() // each host gives its own
  say((await side.locator('h2').evaluateAll((els) => els.map((el) => (el.querySelector('button') ?? el).firstChild.textContent).join())) === 'Needs you,Working,Idle,Older,Other,attic', 'its parts go by what needs the user')
  say(await names('pending') === 'export,invoice work', 'what waits longest is first')
  say(await names('active') === 'main in shop,load test,weekly report,Payment providers', 'what works stays by place')
  say(await names('idle') === 'cart,main in demo,main in billing,checkout,docs,reminders,newsletter', 'what was idle last is first, and windows with one name say their tmux session')
  say(await names('other') === 'old notes,slides' && (await part('other').innerText()).includes('hidden') && await names('away attic') === 'Window 0' && (await part('away attic').innerText()).includes('not connected'), 'hidden, not known and not connected come last')
  say((await part('active').locator('.row', { hasText: 'main' }).innerText()).includes('1 working on studio') && (await row('Payment providers').innerText()).includes('Working on kite, no pane'), 'each says its machine')
  const cut = await side.locator('.row .sub').evaluateAll((els) => els.filter((el) => el.scrollWidth > el.clientWidth).map((el) => el.textContent).join('; '))
  say(cut === '', `and none of it is cut ${cut}`)

  const group = await page.locator('.now .group', { hasText: 'Working' }).first().locator('.row b').allInnerTexts()
  say(group.join() === 'review,main,load test,report,Payment providers', `Activity has what works in the same order ${group}`)
  await open('projects')
  const projects = await page.locator('.groups h2').evaluateAll((els) => els.slice(0, 6).map((el) => el.firstChild.textContent).join())
  say(projects === 'export,invoice work,main,load test,weekly report,research', `and Projects too ${projects}`)
  await open('now')

  const fold = side.getByRole('button', { name: 'Older' })
  say(await names('older') === '' && (await fold.innerText()).includes('6'), 'what is idle for more than a day is one line with the count')
  await fold.click()
  say(await names('older') === 'meeting notes,search,tax rates,gift cards,sign-up page,photos', 'a click opens it')
  await reload()
  await row('photos').waitFor()
  await fold.click()
  await row('photos').waitFor({ state: 'detached' })
  await reload()
  await row('load test').waitFor()
  say(await names('older') === '', 'and the choice is kept')
  await page.locator('#main h1').hover()
  await page.evaluate(() => { location.hash = '#machines' })
  await page.locator('#main .win', { hasText: 'search' }).click()
  await part('older').locator('.row[aria-current]').waitFor()
  say(await names('older') === 'search', 'the window that is open stands outside the closed fold')
  const bad = await fits(page)
  say(bad === '', `it fits ${bad}`)

  await side.evaluate((el) => { el.scrollTop = 120 })
  await row('cart').hover()
  const [was, at] = [await all(), await tops()]
  await hook('answered')
  await part('pending').locator('.row', { hasText: '2 working' }).waitFor()
  await hook('closed')
  await part('idle').locator('.row', { hasText: 'No longer listed' }).waitFor()
  say(await all() === was && await tops() === at, 'under the pointer the rows say what is new and stay where they are')
  await row('cart').click()
  await row('cart').and(side.locator('[aria-current]')).waitFor()
  say(await tops() === at, 'also after a click')
  await page.mouse.move(900, 500)
  await row('docs').waitFor({ state: 'detached' })
  say(await names('pending') === 'export' && await names('active') === 'invoice work,main in shop,load test,weekly report,Payment providers' && await names('older') === '', 'the new order comes when the pointer leaves')
  say(await side.evaluate((el) => el.scrollTop) === 120, 'and the list keeps its place')
  await hook('finished')
  await part('idle').locator('.row', { hasText: 'Payment providers' }).waitFor()
  say((await names('idle')).startsWith('Payment providers,cart'), 'a click before does not hold it')
}, '-many'))
all.push(scenario('side list by keyboard', 'wide', async ({ page, open, say, hook }) => {
  const part = (id) => page.locator(`#side [data-part="${id}"]`)
  await open('now')
  await part('active').locator('.row', { hasText: 'weekly report' }).waitFor()
  await page.keyboard.press('Tab') // in WebKit it passes over the links
  await part('pending').locator('.row').first().focus()
  const on = () => page.evaluate(() => document.activeElement.closest('#side .row')?.querySelector('b').textContent)
  const name = await on()
  await hook('answered')
  await part('pending').locator('.row', { hasText: '2 working' }).waitFor()
  say(name === 'export' && await on() === name, 'the rows stay while the keyboard is in them')
  await page.locator('#find input').focus()
  await part('active').locator('.row', { hasText: 'invoice work' }).waitFor()
  say(await part('pending').locator('.row').count() === 1, 'and move when it leaves')
}))
all.push(scenario('a question known before', 'wide', async ({ page, open, say, hook }) => {
  await hook('unread')
  await open('p/studio/%250')
  await page.locator('.quick:visible', { hasText: 'Type there' }).waitFor()
  await page.locator('.tile .term').first().filter({ hasText: '1. Yes' }).waitFor()
  await talk(page, 'wide', 'billing')
  await page.locator('.quick:visible .tail', { hasText: 'Do you want to proceed?' }).waitFor()
  say(true, 'the end of its screen is shown when the conversation takes the place of the screen')
}))
all.push(scenario('columns known late', 'wide', async ({ page, open, say }) => {
  let tell
  const told = new Promise((done) => { tell = done })
  await page.route('**/api/tree?*', async (r) => { await told; await r.continue().catch(() => {}) })
  await open('p/studio/%253')
  const letters = () => page.locator('.tile .term').evaluate((el) => el.style.fontSize)
  await page.locator('.tile .term', { hasText: 'Setup page' }).waitFor()
  await page.waitForFunction(() => document.querySelector('.tile .term').style.fontSize)
  const before = await letters()
  tell()
  await page.locator('.head', { hasText: 'window docs' }).waitFor()
  say(before === '14px' && await letters() === '9px', `the letters follow the columns of a pane in the same place: ${before}, then ${await letters()}`)
}))
all.push(scenario('a click while the page changes', 'wide', async ({ page, open, say, hook }) => {
  // The page counts what comes to it, and its clock stands while the mouse is
  // down: so no load of the computer decides what is within the press.
  await page.addInitScript(() => {
    window.came = { state: 0, screen: 0 }
    window.EventSource = class extends EventSource {
      constructor(url) { super(url); for (const x of ['state', 'screen']) this.addEventListener(x, () => { window.came[x]++ }) }
    }
  })
  const press = async (it, position, change, what) => {
    await it.hover({ position })
    const before = await page.evaluate(() => { const t = Date.now(); window.clock = Date.now; Date.now = () => t; return window.came })
    await page.mouse.down()
    await change()
    await page.waitForFunction(([n, x]) => window.came[x] > n, [before[what], what])
    await page.evaluate(() => new Promise((done) => requestAnimationFrame(() => setTimeout(done))))
    await page.mouse.up()
    await page.evaluate(() => { Date.now = window.clock })
  }
  await open('now')
  await page.locator('.ask .question').nth(1).waitFor() // both are known: nothing moves after it
  await press(page.locator('a.btn', { hasText: 'Open' }).nth(1), { x: 20, y: 20 }, () => hook('finished'), 'state')
  await page.locator('.tile').first().waitFor()
  say(page.url().endsWith('#p/studio/%250'), 'goes where it was pressed')
  await open('now')
  await page.locator('.group', { hasText: 'Idle' }).first().locator('.row', { hasText: 'Payment providers' }).waitFor()
  say(true, 'and what changed is shown after it')
  // The end of a screen comes late, and pushes down what is below it.
  await hook('unread')
  let tell
  const told = new Promise((done) => { tell = done })
  await page.route('**/api/view?*', async (r) => { await told; await r.continue().catch(() => {}) })
  await page.reload()
  await page.locator('.ask', { hasText: 'Answer it in its window' }).waitFor()
  await page.locator('.ask .question').waitFor()
  await press(page.locator('.ask', { hasText: 'Answer it in its window' }).locator('a.btn'), { x: 20, y: 20 }, tell, 'screen')
  await page.locator('.tile').first().waitFor()
  say(page.url().endsWith('#p/studio/%250'), 'also when a screen comes that moves it')
  await open('p/studio/%253')
  const screen = page.locator('.tile .term', { hasText: 'Setup page' })
  await screen.waitFor()
  await press(screen, { x: 40, y: 8 }, () => hook('finished'), 'screen')
  await page.locator('.tile.is-type').waitFor()
  say(true, 'and a click on a screen that changes types there')
}))

// uneven says what is not balanced on a wide page: the margins, a column
// that is longer than the others, a row of another height, or an order that
// is not that of the keyboard.
const uneven = (page) => page.evaluate(() => {
  const bad = [], box = (el) => el.getBoundingClientRect()
  const main = document.querySelector('#main'), room = box(main), list = box(main.firstElementChild)
  const left = list.left - room.left, right = room.right - list.right
  if (Math.abs(left - right) > 1 || left > 33) bad.push(`margins of ${left} and ${right}`)
  if (Math.abs(box(document.querySelector('#find input')).left - list.left) > 1) bad.push('the search box has another edge')
  if (document.documentElement.scrollWidth > innerWidth) bad.push('scrolls sideways')
  const all = [...main.querySelectorAll('.now .group')].map(box)
  if (all.some((a, i) => i && a.top < all[i - 1].bottom)) bad.push('sections side by side')
  for (const card of main.querySelectorAll('.card')) {
    const rows = [...card.querySelectorAll('.row')].map(box), columns = new Map(), name = card.parentElement.textContent.slice(0, 12)
    for (const r of rows) columns.set(Math.round(r.left), (columns.get(Math.round(r.left)) ?? 0) + 1)
    const n = [...columns.values()], fit = Math.min(rows.length, Math.floor((box(card).width + 10) / 354))
    if (n.length !== fit || Math.max(...n) - Math.min(...n) > 1) bad.push(`${name}: columns of ${n}, ${fit} fit`)
    if (rows.some((r) => Math.abs(r.height - rows[0].height) > 1)) bad.push(`${name}: rows of more than one height`)
    if (rows.some((r, i) => i && (r.top < rows[i - 1].top - 1 || (Math.abs(r.top - rows[i - 1].top) <= 1 && r.left < rows[i - 1].left)))) bad.push(`${name}: another order`)
  }
  return [...new Set(bad)].join('; ')
})
for (const counts of ['0,2,40', '3,12,5', '0,0,0']) {
  all.push(scenario(`balance of ${counts}`, 'wide', async ({ page, open, say }) => {
    for (const view of ['now', 'projects', 'machines', 'news']) {
      await open(view)
      if (counts !== '0,0,0') await page.locator(view === 'machines' ? '#main .win b' : '#main .row').first().waitFor()
      for (const width of [900, 1280, 1440, 1920, 2560, 3840]) {
        await page.setViewportSize({ width, height: 900 })
        const bad = await uneven(page)
        say(bad === '', `${view} is balanced at ${width} px ${bad}`)
      }
    }
    await open('now')
    const t = await text(page)
    say(!t.includes('lead:') && (counts !== '0,2,40' || t.includes('Checkout under load')), 'a second name is there only when it says more')
  }, '-counts', counts))
}
for (const size of ['phone', 'wide']) {
  all.push(scenario('pin', size, async ({ page, open, say }) => {
    const group = (name) => page.locator('.now .group').filter({ has: page.locator('h2', { hasText: new RegExp(`^${name}`) }) })
    const names = async (name) => (await group(name).locator('.row b').allInnerTexts()).join()
    // On a phone the menu has it, and a session with no pane its own button.
    const press = async (words, menu) => {
      if (size === 'phone' && menu) {
        await page.getByLabel(/^More for/).first().click()
        await page.locator('#sheet .item', { hasText: words }).click()
      } else await page.locator('.head [data-k="pin"]').click()
    }
    await open('now')
    await group('Idle').waitFor()
    say(await group('Pinned').count() === 0, 'with nothing pinned there is no such part')
    await open('p/studio/%254')
    await press('Pin it', true)
    await page.locator('#notice', { hasText: 'Pinned' }).waitFor()
    say((await page.locator('#notice').innerText()).trim() === 'Pinned to the top of the lists.', 'a notice says that, and nothing else')
    await open('s/kite/00000000-0000-4000-8000-000000000900')
    await press('Pin', false)
    await page.locator('.head [data-k="pin"][aria-pressed="true"]').waitFor()
    let bad = await fits(page)
    say(bad === '', `the button fits ${bad}`)
    await open('now')
    await group('Pinned').locator('.row').nth(1).waitFor()
    say(await names('Pinned') === 'shop-ui,Payment providers' && !(await names('Working')).includes('Payment providers') && !(await names('Idle')).includes('shop-ui'), `Activity has them on top, and only there: ${await names('Pinned')}`)
    say((await group('Pinned').innerText()).includes('Idle') && await group('Pinned').evaluate((el) => el.compareDocumentPosition(document.querySelector('.asks')) & Node.DOCUMENT_POSITION_PRECEDING) > 0, 'below what waits, with the state of each')
    bad = await fits(page)
    say(bad === '', `they fit ${bad}`)
    if (size === 'wide') say((await page.locator('#side [data-part="pinned"] .row b').allInnerTexts()).join() === 'cart,Payment providers', 'so does the list on the left')
    await open('projects')
    await page.locator('.row [aria-label="Pinned"]').first().waitFor()
    say(await page.locator('#main .row [aria-label="Pinned"]').count() === 2, 'Projects marks them')
    await open('p/studio/%254')
    await press('Unpin it', true)
    await page.locator('#notice', { hasText: 'No longer pinned' }).waitFor()
    await open('now')
    await group('Idle').locator('.row', { hasText: 'shop-ui' }).waitFor()
    say(await names('Pinned') === 'Payment providers', 'and one can be taken out')
  }))
}
all.push(scenario('connection', 'phone', async ({ page, open, say, hook }) => {
  await open('now')
  await page.route('**/api/events', (r) => r.abort())
  await hook('cut')
  await page.locator('#lost').waitFor()
  say((await page.locator('#lost').innerText()).includes('Connection lost at'), 'a lost connection is said, with its time')
  await hook('answered')
  await page.unroute('**/api/events')
  await page.locator('h1', { hasText: '1 waiting for you' }).waitFor()
  say(await page.locator('#lost').isHidden(), 'it comes back by itself, with what changed meanwhile')
}))
await Promise.all(all)
await browser.close()
rmSync(dir, { recursive: true })
if (failed) { console.log(`${failed} failed`); process.exit(1) }
