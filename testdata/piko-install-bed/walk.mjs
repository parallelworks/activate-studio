// The page steps of the piko install bed's cases (scenarios.py calls one
// at a time, STEP), in the engine ENGINE (chromium or webkit). Each check is
// written to RESULTS as scenarios.py writes its own: PASS or FAIL, marked
// new (what installing piko from the Studio adds) or main (what must stay as main is). Every address
// the page asks for goes to RUN/walk-urls.txt, so that scenarios.py can look
// for the token in them, every request that changes something under
// /api/piko to RUN/walk-piko-writes.txt, and every one that changes
// anything to RUN/walk-writes.txt.
//
// Environment: STUDIO, CASE, VARIANT, ENGINE, STEP, WHO (the person signed
// in on a Studio several people use; empty for a Studio of one), RUN,
// RESULTS, STAND (pw-stand, to mint WHO's sign-in), PLAYWRIGHT_DIR,
// WALK_OUT (screenshots), and what a step reads: WHERE, VERSION.
import { createRequire } from 'node:module'
import { execFileSync } from 'node:child_process'
import fs from 'node:fs'
import path from 'node:path'

const require = createRequire(path.join(process.env.PLAYWRIGHT_DIR || process.cwd(), 'x.js'))
const { chromium, webkit } = require('playwright')
const base = process.env.STUDIO
const run = process.env.RUN
const step = process.env.STEP
const engineName = process.env.ENGINE || 'chromium'
const who = process.env.WHO || ''
const where = `${process.env.CASE}${process.env.VARIANT ? '-' + process.env.VARIANT : ''}/${engineName}`
const out = process.env.WALK_OUT || path.join(run, 'shots')
fs.mkdirSync(out, { recursive: true })
const TASK = 'bed: read notes.txt then change OLDWORD to NEWWORD'
const ANSWER = 'Done. notes.txt said: first line OLDWORD here'

function check(name, ok, detail = '', kind = 'new') {
  ok = !!ok
  const note = ok ? '' : `  (${String(detail).replace(/\s+/g, ' ').slice(0, 300)})`
  console.log(`${ok ? 'PASS' : 'FAIL'} [${where} page] [${kind}] ${name}${note}`)
  fs.appendFileSync(process.env.RESULTS, JSON.stringify({ where: `${where} page`, name, kind, ok, detail: String(detail).slice(0, 500) }) + '\n')
  return ok
}

const headers = {}
if (who && process.env.STAND && fs.existsSync(path.join(run, 'jwt.key'))) {
  headers['x-pw-user-token'] = execFileSync(process.env.STAND, ['mint', path.join(run, 'jwt.key'), who], { encoding: 'utf8' }).trim()
}

async function open(opts = {}) {
  const browser = await (engineName === 'webkit' ? webkit : chromium).launch()
  const context = await browser.newContext({
    viewport: { width: opts.width || 1440, height: opts.width && opts.width < 600 ? 844 : 900 },
    colorScheme: opts.theme || 'light', extraHTTPHeaders: headers,
  })
  const page = await context.newPage()
  page.on('request', r => {
    fs.appendFileSync(path.join(run, 'walk-urls.txt'), r.url() + '\n')
    if (r.method() !== 'GET' && new URL(r.url()).pathname.startsWith('/api/piko')) fs.appendFileSync(path.join(run, 'walk-piko-writes.txt'), `${r.method()} ${r.url()}\n`)
    if (r.method() !== 'GET' && r.method() !== 'HEAD') fs.appendFileSync(path.join(run, 'walk-writes.txt'), `${r.method()} ${r.url()}\n`)
  })
  return { browser, context, page }
}

// locator.isVisible() answers at once, whatever its timeout: a wait is
// waitFor(...).then(() => true, () => false).
const shot = (page, name) => page.screenshot({ path: path.join(out, `${where.replace(/\//g, '-')}-${name}.png`) }).catch(() => {})

async function chatPage(page) {
  await page.goto(`${base}/#view=chat`, { waitUntil: 'domcontentloaded' })
  await page.locator('.chat-canvas textarea').first().waitFor({ timeout: 30000 }).catch(() => {})
}

/** Opens the chat's menu of what answers; false where there is none. */
async function openMenu(page) {
  const b = page.locator('button[title^="What answers this conversation"]').first()
  if (!(await b.waitFor({ state: 'visible', timeout: 8000 }).then(() => true, () => false))) return false
  await b.click()
  return true
}

const row = page => page.locator('[data-testid="piko-offer-row"]').first()
const dialog = page => page.locator('[data-testid="piko-setup-dialog"]').first()

async function rowIs(page, state, ms = 10000) {
  const r = row(page)
  if (!(await r.waitFor({ state: 'visible', timeout: ms }).then(() => true, () => false))) return { ok: false, why: 'no piko row' }
  const s = await r.getAttribute('data-state')
  return { ok: s === state, why: `data-state=${s}`, text: await r.innerText().catch(() => '') }
}

/** Follows the dialog's steps until one is done or failed; the phases seen. */
async function followSteps(page, limit = 300000) {
  const seen = []
  const end = Date.now() + limit
  const steps = page.locator('[data-testid="piko-install-steps"] li')
  while (Date.now() < end) {
    const n = await steps.count().catch(() => 0)
    let failed = false; let allDone = n > 0
    for (let i = 0; i < n; i++) {
      const li = steps.nth(i)
      const ph = await li.getAttribute('data-phase').catch(() => null)
      const st = await li.getAttribute('data-step-state').catch(() => null)
      if (st === 'now' && ph && seen[seen.length - 1] !== ph) seen.push(ph)
      if (st === 'done' && ph && !seen.includes(ph)) seen.push(ph)
      if (st === 'failed') failed = true
      if (st !== 'done') allDone = false
    }
    if (failed) return { seen, end: 'failed' }
    if (allDone) return { seen, end: 'done' }
    await page.waitForTimeout(250)
  }
  return { seen, end: 'timeout' }
}

async function installFromMenu(page, primary) {
  if (!check('the chat has a menu of what answers, with no ACTIVATE', await openMenu(page))) return false
  const r = await rowIs(page, 'missing')
  check('the piko row is there, greyed, as missing', r.ok, r.why)
  check('the row says what piko does', /An agent that reads and edits your files and runs/.test(r.text || ''), r.text)
  const name = row(page).locator('[aria-disabled="true"]').first()
  check("the row's name is aria-disabled, with its sentence as description", await name.count().catch(() => 0) > 0 &&
    /reads and edits/.test(await name.evaluate(el => { const id = el.getAttribute('aria-describedby'); return (id && document.getElementById(id)?.textContent) || el.getAttribute('aria-description') || '' }).catch(() => '')))
  check('the row links "What is piko?"', await row(page).getByText('What is piko?').count().catch(() => 0) > 0)
  const btn = page.getByRole('button', { name: 'Install piko' }).first()
  // The keyboard first: Tab from the row's name reaches Install piko (past
  // the row's link), and Enter opens the dialog. A click otherwise, so that
  // the install's own checks still run.
  await name.focus().catch(() => {})
  let reached = false
  for (let i = 0; i < 10 && !reached; i++) {
    await page.keyboard.press('Tab')
    reached = await btn.evaluate(el => el === document.activeElement).catch(() => false)
  }
  check('Tab from the row reaches Install piko', reached)
  if (reached) await page.keyboard.press('Enter')
  const opened = reached && await dialog(page).waitFor({ state: 'visible', timeout: 10000 }).then(() => true, () => false)
  check('Enter on Install piko opens the dialog', opened)
  if (!opened) {
    // Tab may have taken the focus out of the menu, which closes it.
    if (!(await btn.isVisible())) await openMenu(page)
    await page.getByRole('button', { name: 'Install piko' }).first().click().catch(() => {})
  }
  if (!check('the dialog opens', await dialog(page).waitFor({ state: 'visible', timeout: 10000 }).then(() => true, () => false))) return false
  const t = await dialog(page).innerText()
  // The release the offer names: the platform's, or a case's stand-in.
  const offered = await page.evaluate(async () => (await (await fetch('/api/piko/offer?install=1')).json())?.install?.version || '').catch(() => '')
  const version = offered.replace(/^v/, '')
  check('the dialog says the version, the size and where from', (version ? t.includes(version) : /\d+\.\d+\.\d+/.test(t)) && /\d\s*(bytes|B|KB|MB)\b/.test(t) && /platform\.bed/.test(t), t.slice(0, 300))
  await shot(page, 'dialog')
  // Where it goes, and the command to install it yourself, are under
  // Details, folded.
  const folded = /Details/.test(t) && !/What it installs/.test(t)
  await dialog(page).getByRole('button', { name: 'Details' }).first().click().catch(() => {})
  await dialog(page).getByText('What it installs').first().waitFor({ state: 'visible', timeout: 5000 }).catch(() => {})
  const d = await dialog(page).innerText()
  check('Details, folded, says where it goes and has "Install it yourself"', folded && /\.local\/bin/.test(d) && /Install it yourself/.test(d), d.slice(-500))
  let go = dialog(page).getByRole('button', { name: primary }).first()
  if (!check(`its primary button is "${primary}"`, await go.isVisible().catch(() => false), t.slice(-200))) {
    // So that the install's own checks still run: plain Install.
    go = dialog(page).getByRole('button', { name: /^Install$/ }).first()
    if (!(await go.isVisible().catch(() => false))) return false
  }
  await go.click()
  const f = await followSteps(page)
  await shot(page, 'dialog-' + f.end)
  return f
}

const steps = {
  async 'install-endpoint'() {
    const { browser, page } = await open()
    try {
      await chatPage(page)
      await page.locator('.chat-canvas textarea').first().fill(TASK).catch(() => {})
      const f = await installFromMenu(page, /Install and use my endpoint/)
      if (!f) return
      check('its steps go download, verify, install, then done', f.end === 'done' && ['download', 'verify', 'install'].every(p => f.seen.includes(p)), JSON.stringify(f))
      await dialog(page).getByRole('button', { name: 'Done' }).click().catch(() => {})
      const box = page.locator('.chat-canvas textarea').first()
      check('the draft is still in the box', (await box.inputValue().catch(() => '')) === TASK, await box.inputValue().catch(() => ''))
      check('the chat now answers from piko', /piko/.test(await page.locator('button[title^="What answers this conversation"]').first().innerText().catch(() => '')))
      await box.press('Enter').catch(() => {})
      check('piko answers the draft, having read and edited notes.txt', await page.getByText(ANSWER).first().waitFor({ state: 'visible', timeout: 180000 }).then(() => true, () => false))
      await shot(page, 'answered')
    } finally { await browser.close() }
    // Another browser, new to this Studio of one, starts its new chats with
    // piko too: the choice is the Studio's, not that browser's.
    const other = await open()
    try {
      await chatPage(other.page)
      const what = other.page.locator('button[title^="What answers this conversation"]').first()
      await what.waitFor({ state: 'visible', timeout: 15000 }).catch(() => {})
      check('another browser\'s new chat starts with piko', /piko/.test(await what.innerText().catch(() => '')), await what.innerText().catch(() => ''))
      await shot(other.page, 'other-browser')
    } finally { await other.browser.close() }
  },
  // A chat from before (CHAT, its words SAID and the answer HEARD) opens
  // with its history.
  async 'chat-history'() {
    const { browser, page } = await open()
    try {
      await page.goto(`${base}/#chat=${process.env.CHAT}`, { waitUntil: 'domcontentloaded' })
      const said = await page.getByText(process.env.SAID).first().waitFor({ state: 'visible', timeout: 60000 }).then(() => true, () => false)
      const heard = await page.getByText(process.env.HEARD).first().waitFor({ state: 'visible', timeout: 30000 }).then(() => true, () => false)
      check('the chat from before piko was removed opens with its history', said && heard, `said ${said}, answer ${heard}`)
      await shot(page, 'chat-history')
    } finally { await browser.close() }
  },
  // Install and use my endpoint pressed in Settings, piko, with no chat
  // open: a new chat in that window, and in another browser new to this
  // Studio of one, starts with piko.
  async 'install-settings'() {
    const { browser, page } = await open()
    try {
      await page.goto(`${base}/#view=settings:piko`, { waitUntil: 'domcontentloaded' })
      const btn = page.getByRole('button', { name: 'Install piko' }).first()
      if (!check('Settings, piko has Install piko', await btn.waitFor({ state: 'visible', timeout: 15000 }).then(() => true, () => false))) return
      await btn.click()
      if (!check('it opens the dialog', await dialog(page).waitFor({ state: 'visible', timeout: 10000 }).then(() => true, () => false))) return
      const go = dialog(page).getByRole('button', { name: /Install and use my endpoint/ }).first()
      if (!check('its primary button is "Install and use my endpoint"', await go.isVisible().catch(() => false))) return
      await go.click()
      const f = await followSteps(page)
      check('the install ends done', f.end === 'done', JSON.stringify(f))
      await shot(page, 'settings-done')
      await dialog(page).getByRole('button', { name: 'Done' }).click().catch(() => {})
      await page.goto(`${base}/#view=chat`, { waitUntil: 'domcontentloaded' })
      await page.getByRole('button', { name: 'New chat' }).first().click().catch(() => {})
      const what = page.locator('button[title^="What answers this conversation"]').first()
      await what.waitFor({ state: 'visible', timeout: 15000 }).catch(() => {})
      await page.waitForTimeout(1500)
      check('a new chat in the same window starts with piko', /piko/.test(await what.innerText().catch(() => '')), await what.innerText().catch(() => ''))
      await shot(page, 'settings-same-window')
    } finally { await browser.close() }
    const other = await open()
    try {
      await chatPage(other.page)
      const what = other.page.locator('button[title^="What answers this conversation"]').first()
      await what.waitFor({ state: 'visible', timeout: 15000 }).catch(() => {})
      await other.page.waitForTimeout(1500)
      check('a new chat in another browser starts with piko', /piko/.test(await what.innerText().catch(() => '')), await what.innerText().catch(() => ''))
      const box = other.page.locator('.chat-canvas textarea').first()
      await box.fill(TASK).catch(() => {})
      await box.press('Enter').catch(() => {})
      check('and piko answers it, having read and edited notes.txt', await other.page.getByText(ANSWER).first().waitFor({ state: 'visible', timeout: 180000 }).then(() => true, () => false))
      await shot(other.page, 'settings-other-browser')
    } finally { await other.browser.close() }
  },
  async 'install-plain'() {
    const { browser, page } = await open()
    try {
      await chatPage(page)
      const f = await installFromMenu(page, /^Install$/)
      if (!f) return
      check('the install ends done', f.end === 'done', JSON.stringify(f))
      await dialog(page).getByRole('button', { name: 'Done' }).click().catch(() => {})
      await page.reload()
      await chatPage(page)
      await openMenu(page)
      const r = await rowIs(page, 'no-model')
      check('afterwards the row says "Needs a model."', r.ok && /Needs a model\./.test(r.text), `${r.why} ${r.text}`)
      check('with Add an endpoint and Sign in with ACTIVATE', await page.getByRole('button', { name: 'Add an endpoint' }).count() > 0 && await page.getByRole('button', { name: 'Sign in with ACTIVATE' }).count() > 0)
      await shot(page, 'no-model')
    } finally { await browser.close() }
  },
  async signin() {
    const { browser, page } = await open()
    try {
      await chatPage(page)
      await openMenu(page)
      const b = page.getByRole('button', { name: 'Sign in with ACTIVATE' }).first()
      if (!check('Sign in with ACTIVATE is offered', await b.waitFor({ state: 'visible', timeout: 10000 }).then(() => true, () => false))) return
      await b.click()
      // It opens Settings, Accounts, ACTIVATE, where the pw CLI on this
      // computer is signed in to the platform the person names.
      const host = page.getByLabel('Platform host to sign in to')
      if (!check('it opens Settings, Accounts, with the platform host to sign in to', await host.waitFor({ state: 'visible', timeout: 15000 }).then(() => true, () => false))) return
      // It starts at the public platform; the bed's is named.
      await host.fill('platform.bed:8443')
      await page.getByRole('button', { name: 'Sign in', exact: true }).first().click()
      check('Sign in there shows the code to enter (BEDC-0DE1)', await page.getByText('BEDC-0DE1').first().waitFor({ state: 'visible', timeout: 60000 }).then(() => true, () => false))
      await shot(page, 'signin-code')
    } finally { await browser.close() }
  },
  async 'chat-piko'() {
    const { browser, page } = await open()
    try {
      await chatPage(page)
      if (await openMenu(page)) await page.locator('.persona-row', { hasText: 'piko' }).first().click().catch(() => {})
      // The Studio assistant has no model here; piko's own list has one, the
      // endpoint added in a terminal, which is chosen for the person.
      check('the endpoint\'s one model is chosen in the composer', await page.locator('[data-testid=pwcode-new-model] [data-testid=agents-model-chip]', { hasText: /bed-coder/ }).first().waitFor({ state: 'visible', timeout: 20000 }).then(() => true, () => false), await page.locator('[data-testid=agents-model-chip]').allInnerTexts().then(a => a.join(' | '), () => ''))
      const canvas = await page.locator('.chat-canvas').innerText().catch(() => '')
      check('the chat does not wait for a model, nor say piko lists none', !/Choose a model to start|piko lists no model/.test(canvas), canvas.slice(0, 300))
      check('the Studio assistant\'s "No model credential" notice is not over the piko chat', !/No model credential/.test(canvas), canvas.slice(0, 300))
      await shot(page, 'chat-piko-ready')
      const box = page.locator('.chat-canvas textarea').first()
      await box.fill(TASK).catch(() => {})
      await box.press('Enter').catch(() => {})
      check('a piko chat with the endpoint reads and edits notes.txt', await page.getByText(ANSWER).first().waitFor({ state: 'visible', timeout: 180000 }).then(() => true, () => false))
      await shot(page, 'chat-piko')
    } finally { await browser.close() }
  },
  async 'give-endpoint'() {
    const { browser, page } = await open()
    try {
      await page.goto(`${base}/#view=settings:piko`, { waitUntil: 'domcontentloaded' })
      const part = page.locator('[data-testid="piko-give-endpoint"]').first()
      if (!check('Settings, piko lists the Studio\'s endpoint added after piko', await part.waitFor({ state: 'visible', timeout: 20000 }).then(() => true, () => false))) return
      check('it names the endpoint\'s host (models.bed:8101)', /models\.bed:8101/.test(await part.innerText().catch(() => '')), await part.innerText().catch(() => ''))
      await shot(page, 'give-endpoint')
      const give = part.getByRole('button', { name: 'Give it to piko' })
      if (!check('with one button, Give it to piko', await give.count() === 1)) return
      await give.click()
      check('afterwards it says piko has the endpoint', await page.locator('[data-testid="piko-given"]').first().waitFor({ state: 'visible', timeout: 120000 }).then(() => true, () => false),
        await part.innerText().catch(() => ''))
      await shot(page, 'given')
      // The same page, not read again: a new piko chat's picker offers the
      // endpoint's model at once, and the chat's own model stays as it was.
      await page.evaluate(() => { location.hash = '#view=chat' })
      await page.locator('.chat-canvas textarea').first().waitFor({ timeout: 30000 }).catch(() => {})
      if (await openMenu(page)) await page.locator('.persona-row', { hasText: 'piko' }).first().click().catch(() => {})
      const chip = page.locator('[data-testid=pwcode-new-model] [data-testid=agents-model-chip]').first()
      if (!check('a new piko chat has its model picker', await chip.waitFor({ state: 'visible', timeout: 20000 }).then(() => true, () => false))) return
      check('which still shows the ACTIVATE model last used (bed-activate)', /bed-activate/.test(await chip.innerText().catch(() => '')), await chip.innerText().catch(() => ''), 'main')
      await chip.click()
      check('and offers the endpoint\'s model (bed-coder) without the page read again', await page.getByRole('option', { name: /bed-coder/ }).first().waitFor({ state: 'visible', timeout: 20000 }).then(() => true, () => false),
        await page.getByRole('option').allInnerTexts().then(a => a.join(' | '), () => ''))
      check('and still offers ACTIVATE\'s (bed-activate)', await page.getByRole('option', { name: /bed-activate/ }).count() > 0,
        await page.getByRole('option').allInnerTexts().then(a => a.join(' | '), () => ''), 'main')
      await shot(page, 'given-picker')
    } finally { await browser.close() }
  },
  async 'chat-endpoint'() {
    const { browser, page } = await open()
    try {
      await chatPage(page)
      if (await openMenu(page)) await page.locator('.persona-row', { hasText: 'piko' }).first().click().catch(() => {})
      const chip = page.locator('[data-testid=pwcode-new-model] [data-testid=agents-model-chip]').first()
      if (!check('a new piko chat has its model picker', await chip.waitFor({ state: 'visible', timeout: 20000 }).then(() => true, () => false))) return
      await chip.click()
      await page.getByRole('option', { name: /bed-coder/ }).first().click().catch(() => {})
      check('the endpoint\'s model is picked', await chip.filter({ hasText: /bed-coder/ }).waitFor({ state: 'visible', timeout: 10000 }).then(() => true, () => false), await chip.innerText().catch(() => ''))
      const box = page.locator('.chat-canvas textarea').first()
      await box.fill(TASK).catch(() => {})
      await box.press('Enter').catch(() => {})
      check('a piko chat on the endpoint\'s model reads and edits notes.txt', await page.getByText(ANSWER).first().waitFor({ state: 'visible', timeout: 180000 }).then(() => true, () => false))
      await shot(page, 'chat-endpoint')
    } finally { await browser.close() }
  },
  async 'settings-found'() {
    const { browser, page } = await open()
    try {
      await page.goto(`${base}/#view=settings:piko`, { waitUntil: 'domcontentloaded' })
      await page.waitForTimeout(3000)
      const t = await page.locator('main, body').first().innerText()
      check(`Settings, piko names the pw found (${process.env.WHERE}) and ${process.env.PW_BASE}`, t.includes(process.env.WHERE) && t.includes(process.env.PW_BASE.replace(/^v/, '')), t.slice(0, 300))
      await shot(page, 'settings-found')
    } finally { await browser.close() }
  },
  async 'settings-update'() {
    const { browser, page } = await open()
    try {
      await page.goto(`${base}/#view=settings:piko`, { waitUntil: 'domcontentloaded' })
      await page.waitForTimeout(3000)
      const t = await page.locator('main, body').first().innerText()
      check(`Settings, piko says ${process.env.VERSION} is available`, t.includes(process.env.VERSION) && /available/i.test(t), t.slice(0, 300))
      check('with Update', t.includes(process.env.VERSION) && await page.getByRole('button', { name: 'Update', exact: true }).count() > 0)
      await shot(page, 'settings-update')
    } finally { await browser.close() }
  },
  async 'settings-models'() {
    const { browser, page } = await open()
    try {
      await page.goto(`${base}/#view=settings:piko`, { waitUntil: 'domcontentloaded' })
      await page.waitForTimeout(3000)
      const t = await page.locator('main, body').first().innerText()
      check('Settings, piko lists the endpoint made in a terminal', /\bterm\b/.test(t), t.slice(0, 300))
      check('and the one made in the Studio', /studio-added/.test(t), t.slice(0, 300))
      check('and never shows a token', !t.includes(fs.readFileSync(path.join(run, 'model-token'), 'utf8').trim()), '', 'main')
      await shot(page, 'settings-models')
    } finally { await browser.close() }
  },
  async 'no-offer'() {
    const { browser, page } = await open()
    try {
      await chatPage(page)
      await page.waitForTimeout(3000)
      check('the chat has no piko row', await row(page).count() === 0, '', 'main')
      if (await openMenu(page)) check('the menu of what answers has no piko row', await row(page).count() === 0, '', 'main')
      check('nothing on the page offers Install piko', await page.getByText('Install piko').count() === 0, '', 'main')
      await page.goto(`${base}/#view=settings`, { waitUntil: 'domcontentloaded' })
      await page.waitForTimeout(2000)
      const rail = await page.locator('nav, aside').allInnerTexts().catch(() => [])
      check('Settings has no piko part', !rail.join('\n').split('\n').some(l => l.trim() === 'piko'), rail.join(' | ').slice(0, 300), 'main')
      await page.goto(`${base}/`, { waitUntil: 'domcontentloaded' })
      await page.waitForTimeout(2000)
      check('the checklist offers no Install piko', await page.getByRole('button', { name: 'Install piko' }).count() === 0, '', 'main')
      if (process.env.CASE === 'offer-off' && process.env.VARIANT !== '7a') check('the checklist\'s "Use piko" step says what main says', /piko runs under ACTIVATE/.test(await page.locator('body').innerText()), '', 'main')
      const w = path.join(run, 'walk-piko-writes.txt')
      check('the page changed nothing under /api/piko', !fs.existsSync(w) || fs.readFileSync(w, 'utf8').trim() === '', fs.existsSync(w) ? fs.readFileSync(w, 'utf8') : '', 'main')
      await shot(page, 'no-offer')
    } finally { await browser.close() }
  },
  async 'offer-visible'() {
    const { browser, page } = await open()
    try {
      await chatPage(page)
      await openMenu(page)
      const r = await rowIs(page, 'missing')
      check('an administrator sees the piko row with Install piko', r.ok && await page.getByRole('button', { name: 'Install piko' }).count() > 0, r.why)
    } finally { await browser.close() }
  },
  async 'install-fails'() {
    const { browser, page } = await open()
    try {
      await chatPage(page)
      const f = await installFromMenu(page, /^Install$/)
      if (!f) return
      check('a wrong digest stops the install at a step marked failed', f.end === 'failed', JSON.stringify(f))
      const t = await dialog(page).innerText().catch(() => '')
      check('the dialog says what went wrong in a sentence', /digest|match/i.test(t), t.slice(-300))
    } finally { await browser.close() }
  },
  // 3. A shell the Studio writes no line for: the dialog names the folder
  // and gives the line, and the PATH step is not ticked.
  async 'install-path-note'() {
    const { browser, page } = await open()
    try {
      await chatPage(page)
      const f = await installFromMenu(page, /^Install$/)
      if (!f) return
      const t = await dialog(page).innerText().catch(() => '')
      check(`3. the done page gives the line to add (${process.env.LINE})`, t.includes(process.env.LINE), t.slice(-400))
      check('3. and names the folder', t.includes(process.env.FOLDER) || t.includes('~/.local/bin'), t.slice(-400))
      check('3. in a sentence that says what it is for', /To use piko in a new terminal, add this line to/.test(t), t.slice(-400))
      const st = await page.locator('[data-testid="piko-install-steps"] li[data-phase="path"]').getAttribute('data-step-state').catch(() => null)
      check('3. the PATH step is not ticked as done', st !== 'done', `data-step-state=${st}`)
      await shot(page, 'path-note')
    } finally { await browser.close() }
  },
  // 4. What did not happen, or what is in the way, is said on the done page.
  async 'install-note'() {
    const { browser, page } = await open()
    try {
      await chatPage(page)
      const f = await installFromMenu(page, /^Install$/)
      if (!f) return
      const t = await dialog(page).innerText().catch(() => '')
      check(`4. the done page says it (${process.env.NOTE})`, new RegExp(process.env.NOTE).test(t), t.slice(-400))
      if (process.env.PATHDONE === 'no') {
        const st = await page.locator('[data-testid="piko-install-steps"] li[data-phase="path"]').getAttribute('data-step-state').catch(() => null)
        check('4. the PATH step that was not written is not ticked', st !== 'done', `data-step-state=${st}`)
      }
      await shot(page, 'note')
    } finally { await browser.close() }
  },
  // 5. The dialog showed one release; the platform has a newer one when
  // Install is pressed.
  async 'install-newer'() {
    const { browser, page } = await open()
    try {
      await chatPage(page)
      if (!check('5. the chat has a menu of what answers', await openMenu(page))) return
      await page.getByRole('button', { name: 'Install piko' }).first().click().catch(() => {})
      if (!check('5. the dialog opens', await dialog(page).waitFor({ state: 'visible', timeout: 10000 }).then(() => true, () => false))) return
      const t0 = await dialog(page).innerText()
      check(`5. the dialog shows v${process.env.FROM}`, t0.includes(process.env.FROM), t0.slice(0, 300))
      fs.writeFileSync(path.join(run, 'platform-mode'), `v${process.env.TO}\n`)
      await dialog(page).getByRole('button', { name: /^Install$/ }).first().click().catch(() => {})
      const f = await followSteps(page)
      check('5. Install with a newer release on the platform ends done', f.end === 'done', JSON.stringify(f))
      const t = await dialog(page).innerText().catch(() => '')
      check(`5. and the dialog names v${process.env.TO}, the one installed`, t.includes(process.env.TO), t.slice(-400))
      await shot(page, 'newer')
    } finally { await browser.close() }
  },
  // 7. Cancel works while a slow download runs.
  async 'cancel-slow'() {
    const { browser, page } = await open()
    try {
      await chatPage(page)
      if (!check('7. the chat has a menu of what answers', await openMenu(page))) return
      await page.getByRole('button', { name: 'Install piko' }).first().click().catch(() => {})
      await dialog(page).getByRole('button', { name: /^Install$/ }).first().click().catch(() => {})
      const now = page.locator('[data-testid="piko-install-steps"] li[data-phase="download"][data-step-state="now"]')
      check('7. the download runs', await now.waitFor({ state: 'visible', timeout: 30000 }).then(() => true, () => false))
      await page.waitForTimeout(3000)
      const cancel = dialog(page).getByRole('button', { name: 'Cancel' }).first()
      const usable = await cancel.isEnabled().catch(() => false) && (await cancel.getAttribute('aria-disabled').catch(() => null)) !== 'true'
      check('7. Cancel can be pressed while it downloads', usable)
      await shot(page, 'cancel-before')
      if (usable) await cancel.click()
      let ended = false
      for (let i = 0; i < 40 && !ended; i++) {
        const r = await page.request.get(`${base}/api/piko/install`, { headers }).catch(() => null)
        const js = r ? await r.json().catch(() => ({})) : {}
        ended = js.phase === 'failed' || js.phase === 'idle'
        if (!ended) await page.waitForTimeout(250)
      }
      check('7. and the install ends within 10 s of it', ended)
      await shot(page, 'cancel-after')
    } finally { await browser.close() }
  },
  async looks() {
    for (const theme of ['light', 'dark']) {
      for (const width of [1440, 390]) {
        const { browser, page } = await open({ theme, width })
        const tag = `${theme}-${width}`
        try {
          await chatPage(page)
          const menu = await openMenu(page)
          const shown = check(`${tag}: the piko row shows`, menu && await row(page).waitFor({ state: 'visible', timeout: 10000 }).then(() => true, () => false))
          await shot(page, `${tag}-row`)
          const over = await page.evaluate(() => document.scrollingElement.scrollWidth - document.scrollingElement.clientWidth)
          check(`${tag}: nothing runs off the screen with the menu open`, shown && over <= 0, `${over}px`)
          if (menu && await page.getByRole('button', { name: 'Install piko' }).first().isVisible().catch(() => false)) {
            await page.getByRole('button', { name: 'Install piko' }).first().click()
            await dialog(page).waitFor({ timeout: 10000 }).catch(() => {})
            await shot(page, `${tag}-dialog`)
            const o2 = await page.evaluate(() => document.scrollingElement.scrollWidth - document.scrollingElement.clientWidth)
            check(`${tag}: the dialog fits the screen`, o2 <= 0 && await dialog(page).isVisible().catch(() => false), `${o2}px`)
          }
          await page.goto(`${base}/#view=settings:piko`, { waitUntil: 'domcontentloaded' })
          await page.waitForTimeout(2500)
          await shot(page, `${tag}-settings`)
          const o3 = await page.evaluate(() => document.scrollingElement.scrollWidth - document.scrollingElement.clientWidth)
          const part = await page.getByRole('heading', { name: /^piko$/i }).count() > 0
          check(`${tag}: Settings, piko fits the screen`, part && o3 <= 0, `${part ? '' : 'no piko heading, '}${o3}px`)
          await page.goto(`${base}/`, { waitUntil: 'domcontentloaded' })
          await page.waitForTimeout(2500)
          await shot(page, `${tag}-checklist`)
          check(`${tag}: the checklist's "Use piko" step has Install piko`, await page.getByRole('button', { name: 'Install piko' }).count() > 0)
        } finally { await browser.close() }
      }
    }
    // Keyboard only.
    const { browser, page } = await open()
    try {
      await chatPage(page)
      if (!check('keyboard: the menu opens', await openMenu(page))) return
      const btn = page.getByRole('button', { name: 'Install piko' }).first()
      let reached = false
      for (let i = 0; i < 40 && !reached; i++) {
        await page.keyboard.press('Tab')
        reached = await btn.evaluate(el => el === document.activeElement).catch(() => false)
      }
      check('keyboard: Tab reaches Install piko', reached)
      await page.keyboard.press('Enter')
      check('keyboard: Enter opens the dialog', await dialog(page).waitFor({ state: 'visible', timeout: 10000 }).then(() => true, () => false))
      check('keyboard: the focus is in the dialog', await dialog(page).evaluate(el => el.contains(document.activeElement)).catch(() => false))
      await page.keyboard.press('Escape')
      check('keyboard: Escape closes it before anything is downloaded', !(await dialog(page).isVisible().catch(() => false)))
      check('keyboard: the focus comes back to Install piko', await btn.evaluate(el => el === document.activeElement).catch(() => false))
      // The dialog at work, on a slow platform.
      await btn.click().catch(() => {})
      await dialog(page).getByRole('button', { name: /^Install/ }).first().click().catch(() => {})
      await page.waitForTimeout(2500)
      await shot(page, 'dialog-at-work')
      check('the dialog at work shows its steps', await page.locator('[data-testid="piko-install-steps"] li[data-step-state="now"]').count() > 0)
    } finally { await browser.close() }
  },
}

if (!steps[step]) { console.error(`no step ${step}`); process.exit(2) }
try { await steps[step]() } catch (e) { check(`step ${step} ran to its end`, false, e && e.message, 'main') }
