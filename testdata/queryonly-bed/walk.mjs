// The query-only bed's walk (README.md), in Chromium and WebKit: a person
// adds a library on a GUFI server whose login runs only gufi_query. They
// choose the host, type the index tree's path in the main folder box,
// Connect, and search by words and by meaning. Then a folder that is not an
// index, a path with ~, and Check again. Every command that reached the
// forced command must start with "gufi_query ", but for the one refused
// first session.
//
// Environment: STUDIO (the Studio's URL), BED (the bed's folder), TREE (the
// index tree's path), PLAYWRIGHT_DIR (a folder whose node_modules holds
// playwright), OUT (where the screenshots go).
import { createRequire } from 'node:module'
import fs from 'node:fs'
import path from 'node:path'

const require = createRequire(path.join(process.env.PLAYWRIGHT_DIR, 'x.js'))
const pw = require('playwright')
const base = process.env.STUDIO
const E = process.env.BED
const tree = process.env.TREE
const plain = path.join(E, 'host', 'plain')
const out = process.env.OUT || path.join(E, 'shots')
fs.mkdirSync(out, { recursive: true })
const host = 'me@gufi-host'
const api = async (m, p, b) => {
  const r = await fetch(base + p, { method: m, headers: b ? { 'Content-Type': 'application/json' } : {}, body: b ? JSON.stringify(b) : undefined })
  return { status: r.status, body: await r.json().catch(() => null) }
}
// The forced command writes each command it is given to its own file.
const rec = path.join(E, 'forced')
const lines = () => fs.existsSync(rec) ? fs.readdirSync(rec).sort().map(n => fs.readFileSync(path.join(rec, n), 'utf8')) : []

let failed = 0
const engines = (process.env.ENGINES || 'chromium,webkit').split(',')
for (const name of engines) {
  for (const l of (await api('GET', '/api/user-libraries')).body?.libraries || []) await api('DELETE', `/api/user-libraries/${l.id}`)
  const browser = await pw[name].launch()
  const ctx = await browser.newContext({ viewport: { width: 1360, height: 1250 } })
  await ctx.addInitScript(() => { try { localStorage.setItem('ade-first-visit:single', '1'); localStorage.setItem('ade-first-visit:user:single', '1') } catch {} })
  const page = await ctx.newPage()
  const errors = []
  page.on('pageerror', e => errors.push(e.message))
  const shot = n => page.screenshot({ path: path.join(out, `${name}-${n}.png`) })
  try {
    await page.goto(`${base}/#view=settings:libraries?add=1`, { waitUntil: 'load' })
    await page.getByTestId('add-library-computer').click()
    await page.locator('[role^="menuitem"]').filter({ hasText: 'Another host' }).first().click()
    const hostField = page.getByRole('textbox', { name: 'Host' })
    await hostField.fill(host)
    await hostField.press('Enter')
    // The folder box: its list says what the host allows; the path is typed.
    await page.getByTestId('add-library-folder').click()
    const field = page.locator('.code-path-field input')
    await field.waitFor()
    await page.getByTestId('agents-directory-note').waitFor({ timeout: 30000 })
    await shot('1-folder-box')
    const note = await page.getByTestId('agents-directory-note').innerText()
    if (!/runs only gufi_query/.test(note)) throw new Error(`the folder box says: ${note}`)
    await field.fill(tree)
    await page.waitForTimeout(800)
    await shot('2-typed')
    await field.press('Enter')
    const check = page.getByTestId('folder-check')
    await check.waitFor()
    await page.waitForFunction(() => document.querySelector('[data-testid="folder-check"]')?.getAttribute('aria-busy') === 'false', null, { timeout: 90000 })
    // The getting started panel is put away, and the card shown whole.
    const close = page.getByRole('button', { name: /Close getting started|Hide getting started/i })
    if (await close.count()) await close.first().click().catch(() => {})
    await check.scrollIntoViewIfNeeded()
    await page.evaluate(() => document.querySelector('[data-testid="folder-check"]')?.scrollIntoView({ block: 'start' }))
    await page.waitForTimeout(500)
    await shot('3-checked')
    const form = await page.locator('main').innerText()
    if (/ssh connection failed/i.test(form)) throw new Error('says the ssh connection failed')
    if (await page.locator('.lib-check.blocked').count()) throw new Error(`red card: ${await check.innerText()}`)
    const line = await page.getByTestId('folder-check-line').innerText()
    if (!/5 folders · 5 files · searched by words and meaning/.test(line)) throw new Error(`the card says: ${line}`)
    await page.getByRole('button', { name: 'Connect', exact: true }).click()
    let lib = null
    for (let i = 0; i < 60 && !lib; i++) {
      await page.waitForTimeout(500)
      lib = ((await api('GET', '/api/user-libraries')).body?.libraries || []).find(l => l.indexRoot === tree) || null
    }
    if (!lib) throw new Error('not connected')
    await page.waitForTimeout(1500)
    await shot('4-connected')

    const search = async (q, want, seen, n) => {
      const answer = page.waitForResponse(r => r.url().includes('/api/search?') && r.url().includes(encodeURIComponent(q).replace(/%20/g, '+')) || r.url().includes('/api/search?') && decodeURIComponent(r.url()).includes(q), { timeout: 60000 })
      await page.goto(`${base}/#view=search?q=${encodeURIComponent(q)}&in=${lib.id}`)
      await page.reload()
      const body = await (await answer).json()
      const hits = (body.hits || []).map(h => `${h.name} ${(h.kinds || []).join(',')}`)
      if (!(n.includes('meaning') ? want.test(hits[0] || '') : hits.some(h => want.test(h)))) throw new Error(`search ${q}: ${JSON.stringify(hits)}`)
      await page.getByText(seen).first().waitFor({ timeout: 20000 })
      if (!/meaning/.test(await page.locator('main').innerText()) || /Search by meaning is off/.test(await page.locator('main').innerText())) throw new Error('the page does not say it searches by meaning')
      await page.waitForTimeout(800)
      await shot(n)
      return hits
    }
    const words = await search('upland moor', /^kestrel\.txt .*fts/, 'reports/kestrel.txt', '5-words')
    const meaning = await search('money for a telescope building', /^observatory\.txt .*vector/, 'reports/budget/observatory.txt', '6-meaning')
    console.log(`  words: ${words.join(' | ')}`)
    console.log(`  meaning: ${meaning.join(' | ')}`)
    if (errors.length) throw new Error(`page errors: ${errors.join('; ')}`)
    console.log(`PASS ${name}`)
  } catch (e) {
    failed++
    await shot('failed').catch(() => {})
    console.log(`FAIL ${name}: ${e.message}`)
  }
  await browser.close()
}
{
  // The plain lines, in Chromium: no red card, and Connect stays off.
  const b = await pw.chromium.launch()
  const page = await (await b.newContext({ viewport: { width: 1360, height: 1250 } })).newPage()
  const count = () => lines().length
  const pick = async (typed, n, want) => {
    await page.goto(`${base}/#view=settings:libraries?add=1`); await page.reload()
    await page.getByTestId('add-library-computer').click()
    await page.locator('[role^="menuitem"]').filter({ hasText: 'Another host' }).first().click()
    const h = page.getByRole('textbox', { name: 'Host' }); await h.fill('me@gufi-host'); await h.press('Enter')
    await page.getByTestId('add-library-folder').click()
    const f = page.locator('.code-path-field input'); await f.waitFor(); await f.fill(typed); await f.press('Enter')
    const note = page.getByTestId('folder-check-notice')
    await note.waitFor({ timeout: 60000 })
    const said = await note.innerText()
    const red = await page.locator('.lib-check.blocked').count()
    const main = await page.locator('main').innerText()
    await page.evaluate(() => document.querySelector('[data-testid="folder-check"]')?.scrollIntoView({ block: 'center' }))
    await page.screenshot({ path: path.join(out, `notes-${n}.png`) })
    const ok = want.test(said) && !red && !/ssh connection failed/i.test(main) && await page.getByRole('button', { name: 'Connect', exact: true }).isDisabled().catch(() => true)
    console.log(`${ok ? 'PASS' : 'FAIL'} ${n}: ${said}`)
    if (!ok) failed++
    return note
  }
  await pick(plain, 'not-an-index', /is not the top of a GUFI index/)
  await pick('~/gufi-index/papers', 'tilde', /~ cannot be read there\. Type the absolute path of the index\./)
  const before = count()
  await page.getByRole('button', { name: 'Check again' }).click()
  await page.waitForTimeout(3000)
  const after = lines().slice(before)
  console.log(`Check again sent ${after.length} commands: ${after.map(l => l.split(' ')[0]).join(', ') || 'none'}`)
  if (after.some(l => !l.startsWith('gufi_query '))) failed++
  await b.close()
}
const all = lines()
const other = all.filter(l => !l.startsWith('gufi_query '))
console.log(`${all.length} commands reached the host; not gufi_query: ${other.length}`)
for (const l of other) console.log(`  ${l.slice(0, 100)}`)
if (other.length > 1 || (other.length === 1 && !other[0].startsWith("bash -c 'eval "))) failed++
process.exit(failed ? 1 : 0)
