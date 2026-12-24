// The web app in a real browser, on made-up data (scripts/webdemo). A few
// scenarios, each on a phone and on a wide window.
//
//   node check.mjs            Chromium, as CI runs it
//   BROWSER=webkit node check.mjs   the engine of an iPhone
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

// scenario runs one story in a page of its own, with a server of its own.
async function scenario(name, size, story) {
  const demo = spawn(demoBin, ['-listen', '127.0.0.1:0'], { stdio: ['ignore', 'pipe', 'inherit'] })
  const line = await new Promise((done) => demo.stdout.once('data', done))
  const url = String(line).trim().split(' ').at(-1)
  const context = await browser.newContext(SIZES[size])
  const page = await context.newPage()
  page.setDefaultTimeout(8000)
  const errors = []
  page.on('pageerror', (e) => errors.push(String(e)))
  page.on('console', (m) => { if (m.type() === 'error' && /Content Security|Refused/.test(m.text())) errors.push(m.text()) })
  const say = (ok, what) => must(ok, `${name}, ${size}: ${what}`)
  try {
    await story({ page, url, say, hook: (h) => fetch(`${url}/demo/${h}`, { method: 'POST' }), open: async (hash) => { await page.goto(`${url}/#${hash}`); await page.locator('h1:visible').first().waitFor() } })
    say(errors.length === 0, `no error in the page ${errors.join(' ')}`)
  } catch (e) {
    say(false, String(e))
  } finally {
    await context.close()
    demo.kill()
  }
}

// fits says that nothing scrolls sideways, nothing to tap is too small, and
// no text is.
async function fits(page) {
  return page.evaluate(() => {
    const bad = []
    if (document.documentElement.scrollWidth > innerWidth) bad.push(`scrolls sideways by ${document.documentElement.scrollWidth - innerWidth}`)
    for (const el of document.querySelectorAll('a, button')) {
      const r = el.getBoundingClientRect()
      if (r.width && r.height < 43.5) bad.push(`${el.textContent.trim().slice(0, 30)} is ${Math.round(r.height)} px high`)
    }
    for (const el of document.querySelectorAll('#app *, #tabs *')) {
      if ([...el.childNodes].some((n) => n.nodeType === 3 && n.data.trim()) && !el.closest('[aria-hidden]') && !el.closest('.fit') && el.getBoundingClientRect().width && parseFloat(getComputedStyle(el).fontSize) < 12) bad.push(`small text: ${el.textContent.slice(0, 30)}`)
    }
    return bad.join('; ')
  })
}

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
    const m = await text(page)
    say(['invoice work', 'weekly report', 'Hidden panes', 'Outside tmux', '1 working then'].every((x) => m.includes(x)), 'Machines, opened with the keyboard, has every window')
    bad = await fits(page)
    say(bad === '', `Machines fits ${bad}`)
  }))
}
for (const size of ['phone', 'wide']) {
  all.push(scenario('panes not known', size, async ({ page, open, say, hook }) => {
    await hook('unknown')
    await open('machines')
    const kite = page.locator('section.machine', { hasText: 'Payment providers' })
    await kite.locator('.win', { hasText: 'weekly report' }).waitFor()
    say(!(await kite.innerText()).includes('not known'), 'a state with no panes: the host itself gives its windows')
    await open('p/kite/%252')
    await page.locator('.term', { hasText: 'Which currency' }).waitFor()
    say((await page.locator('.head').innerText()).includes('office on kite'), 'and a pane opens with its screen')
    await hook('refused')
    await page.waitForTimeout(1100) // an answer holds for a second
    await open('machines')
    await page.reload() // the page asks again by itself, but not at once
    await kite.locator('h3', { hasText: 'Window not known' }).waitFor()
    const t = await kite.innerText()
    say(t.includes('Its windows are not known: kite does not let studio peek') && t.indexOf('Monthly export') < t.indexOf('Outside tmux') && t.indexOf('Monthly export') > 0 && t.indexOf('Payment providers') > t.indexOf('Outside tmux'), 'a host that does not give them: only the session with no pane is outside tmux')
    const bad = await fits(page)
    say(bad === '', `it fits ${bad}`)
    await open('p/kite/%252')
    const head = await page.locator('.head').innerText()
    say(head.includes('Its window is not known, on kite'), `its session is not said to have no pane ${head}`)
    await open('p/kite/%251')
    say((await text(page)).includes('Its window is not known') && !(await text(page)).includes('no longer there'), 'and a pane is not said to be closed')
  }))
}
for (const size of ['phone', 'wide']) {
  all.push(scenario('conversation', size, async ({ page, open, say, hook }) => {
    await open('now')
    await page.locator('a', { hasText: 'Open' }).nth(1).click()
    if (size === 'phone') await page.locator('[data-tab=chat]').click()
    await page.locator('.turn').nth(3).waitFor()
    say((await text(page)).includes('<script>alert(1)</script>') && await page.locator('.turn script').count() === 0, 'a prompt with HTML in it is text')
    const bad = await fits(page)
    say(bad === '', `it fits ${bad}`)
    await hook('answered')
    await page.locator('.turn', { hasText: '963 paid' }).waitFor()
    say(true, 'a new reply comes by itself')
    say(await page.locator('.turn').last().evaluate((el) => el.getBoundingClientRect().bottom < innerHeight), 'and is in view')
    await open('p/kite/%252')
    await page.locator('.chat', { hasText: 'sunstack org allow studio peek' }).waitFor()
    say(true, 'a host that does not allow it says how to')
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
    else await page.locator('.tile', { hasText: 'Watching for changes' }).locator('.term').click()
    await page.locator('.term', { hasText: 'Watching for changes <i>everywhere</i>' }).waitFor()
    await page.locator(size === 'phone' ? '.about b' : '.talk .who b', { hasText: 'npm' }).waitFor()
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
    await page.locator('h1:visible', { hasText: 'export' }).waitFor()
    say(true, 'and Enter opens it')
    await open('machines')
    await page.keyboard.press('/')
    await page.locator('#find input').fill('docs')
    await page.locator('#main .win').first().waitFor()
    await page.keyboard.press('Enter')
    await page.locator('h1:visible', { hasText: 'docs' }).waitFor()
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
    await page.locator('.about b', { hasText: 'npm' }).waitFor()
    await swipe(100, 300)
    await page.locator('.about b', { hasText: 'review' }).waitFor()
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
    const quick = page.locator('.quick')
    await quick.locator('.choice.keeps').click()
    await quick.locator('text=Tap it again to give it').waitFor()
    say(sent.length === 1 && await quick.locator('.choice.yes').count() === 0, 'what allows more than once is asked again, and not sent yet')
    const bad = await fits(page)
    say(bad === '', `it fits ${bad}`)
    await quick.locator('.choice', { hasText: 'Go back' }).click()
    await quick.locator('.choice.yes').dblclick()
    await page.locator('.about, .who').filter({ hasText: 'Working' }).locator('visible=true').first().waitFor()
    say(sent.length === 2 && sent[1].choice === 1 && sent[1].kind === 'yes' && sent[1].question === 'q1', `a double tap on Yes answers once ${JSON.stringify(sent)}`)
    say(!await quick.isVisible(), 'the question goes when the session goes on')
  }))
  all.push(scenario('notifications', size, async ({ page, open, say, hook }) => {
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
    await page.locator('a.event', { hasText: 'shop-ui' }).click()
    await page.locator('h1:visible', { hasText: 'cart' }).waitFor()
    say(true, 'an event opens its session')
    await page.reload()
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
    if (size === 'phone') await page.locator('[data-tab=chat]').click()
    const box = page.getByLabel('Message', { exact: true })
    await box.fill('over a draft')
    await page.getByLabel('Send').click()
    await page.locator('.composer .why', { hasText: 'holds a draft' }).waitFor()
    say(await box.inputValue() === 'over a draft', 'a message that is refused says why, and stays')
    await box.fill('Look at <b>void</b> too')
    if (size === 'wide') { await box.press('Shift+Enter'); await box.pressSequentially('please'); await box.press('Enter') } else await page.getByLabel('Send').click()
    await page.locator('.turn.you', { hasText: 'Look at <b>void</b> too' }).waitFor()
    say(await box.inputValue() === '' && sent.at(-1).text === `Look at <b>void</b> too${size === 'wide' ? '\nplease' : ''}`, 'one that is sent shows in the conversation')
    let bad = await fits(page)
    say(bad === '', `the message box fits ${bad}`)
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
    await page.waitForTimeout(100)
    say(sent.length === m + 1 && sent.at(-1).op === 'rename-window' && sent.at(-1).name === 'invoices', 'a window gets a new name')
    await open('projects')
    await page.getByLabel('Start a session in docs').click()
    const tools = await page.locator('#sheet .item').allInnerTexts()
    await page.locator('#sheet').getByRole('button', { name: 'Claude Code' }).click()
    await page.locator('h1:visible', { hasText: 'docs' }).waitFor()
    say(tools.map((t) => t.trim()).sort().join() === 'Antigravity CLI,Claude Code,Codex' && sent.at(-1).op === 'start' && sent.at(-1).dir === '/work/docs', 'a session starts in a known folder, with a CLI that can be started')
  }))
}
for (const size of ['phone', 'wide']) {
  all.push(scenario('terminal', size, async ({ page, open, say, hook }) => {
    let loaded = 0
    page.on('request', (r) => { if (r.url().includes('/xterm/')) loaded++ })
    await open('p/studio/%250')
    say(loaded === 0, 'the terminal is not loaded before it is asked for')
    await page.locator(size === 'phone' ? 'text=Type here' : '[aria-label="Type in this pane"]').click()
    const rows = page.locator('.xterm-rows')
    await rows.filter({ hasText: size === 'phone' ? 'Terminal of %0, fitted' : 'Terminal of %0' }).waitFor()
    await page.locator('.goes.on', { hasText: 'Keys go to this pane' }).waitFor()
    say(await rows.locator('span', { hasText: 'true color' }).evaluate((el) => getComputedStyle(el).color) === 'rgb(120, 200, 160)', 'it opens with its colors, and says where keys go')
    const bad = await fits(page)
    say(bad === '', `it fits ${bad}`)
    await page.keyboard.type('hello')
    await rows.filter({ hasText: '$ hello' }).waitFor()
    if (size === 'phone') {
      await page.getByLabel('Ctrl', { exact: true }).click()
      await page.keyboard.type('c')
      await rows.filter({ hasText: '^C' }).waitFor()
      await page.getByLabel('Up', { exact: true }).click()
      await rows.filter({ hasText: '<up>' }).waitFor()
      say(await page.evaluate(() => Boolean(document.activeElement.closest('.xt'))), 'the key bar sends its keys, and the keyboard stays open')
    }
    await page.getByLabel('Fit the pane to this screen').click()
    await rows.filter({ hasText: size === 'phone' ? /Terminal of %0(?!, fitted)/ : 'Terminal of %0, fitted' }).waitFor()
    say(true, 'fit is a button')
    await page.locator('.goes.on').waitFor()
    await hook('drop')
    await page.locator('.goes', { hasText: 'Keys go nowhere' }).waitFor()
    await page.locator('.xterm-helper-textarea').focus()
    await page.keyboard.type('gone')
    await page.locator('.goes.on').waitFor()
    await page.locator('.xterm-helper-textarea').focus()
    await page.keyboard.type('here')
    await rows.filter({ hasText: '$ here' }).waitFor()
    say(!(await rows.innerText()).includes('gone'), 'it connects again by itself, and does not send what was typed meanwhile')
    await page.getByLabel('Back').click()
    await page.locator('h1:visible', { hasText: 'invoice work' }).waitFor()
    say(await page.evaluate(() => !Object.hasOwn(document, 'createElement') && document.adoptedStyleSheets.length === 0), 'and leaves nothing behind')
    await open('t/kite/%252')
    await page.locator('.goes', { hasText: 'sunstack org trust studio --control' }).waitFor()
    say(true, 'a host that does not allow it says how to')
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
