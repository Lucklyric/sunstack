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
  all.push(scenario('conversation', size, async ({ page, open, say, hook }) => {
    await open('now')
    await page.locator('a', { hasText: 'Open' }).nth(1).click()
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
