// What a person sees in the bed when pw on the Studio's machine is not
// signed in: cy sends a pw code chat turn, then opens the status panel and
// its Details and Connections cards. In WebKit (the Mac window's engine)
// and Chromium, light and dark, 1440 and 390 px wide (run.sh WALK=1).
// Then, signed in again, cy presses Stop midway through a piko turn, in
// each engine (light, 1440): the turn ends, says so, and no answer of it
// comes later. And cy types on at once after a new chat's first message, as
// the chat becomes a piko chat: what is typed reaches the session's box,
// which has the keyboard.
//
// Each check is reported as scenarios.py reports its own: PASS, FAIL, and
// for what main does not show yet, XFAIL (XPASS, which fails the walk, once
// it shows it).
//
// Environment: STUDIO (the bed's URL), BED (its name prefix), RUN (the
// run's keys), STAND (pw-stand), PLAYWRIGHT_DIR (a folder whose
// node_modules holds playwright; the repository does not depend on it),
// WALK_OUT (where the screenshots go; default a temp folder), ENGINES,
// THEMES, WIDTHS (comma lists; default all), WALK_RESULTS (a file for its
// results as JSON).
import { createRequire } from 'node:module'
import { execFileSync } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'

const require = createRequire(path.join(process.env.PLAYWRIGHT_DIR || process.cwd(), 'x.js'))
const { chromium, webkit } = require('playwright')
const base = process.env.STUDIO || 'http://127.0.0.1:7945'
const bed = process.env.BED || 'mubed'
const out = process.env.WALK_OUT || fs.mkdtempSync(path.join(os.tmpdir(), 'mubed-walk-'))
fs.mkdirSync(out, { recursive: true })
const list = (v, d) => (v || d).split(',').map(s => s.trim()).filter(Boolean)
const engines = list(process.env.ENGINES, 'webkit,chromium')
const themes = list(process.env.THEMES, 'light,dark')
const widths = list(process.env.WIDTHS, '1440,390').map(Number)
const who = 'cy'
const team = `${bed}-team`
const token = execFileSync(process.env.STAND || 'pw-stand', ['mint', path.join(process.env.RUN || '.', 'jwt.key'), who], { encoding: 'utf8', timeout: 120_000 }).trim()
const on = cmd => { try { return execFileSync('docker', ['exec', '-u', who, '-e', `HOME=/home/${who}`, team, 'sh', '-c', cmd], { encoding: 'utf8', timeout: 120_000 }) } catch (e) { return String(e.stdout || '') + String(e.stderr || '') } }
const api = async (method, p, body, timeout = 30000) => {
  const r = await fetch(base + p, {
    method, signal: AbortSignal.timeout(timeout),
    headers: { 'x-pw-user-token': token, Origin: base, ...(body ? { 'Content-Type': 'application/json' } : {}) },
    body: body ? JSON.stringify(body) : undefined,
  })
  return { status: r.status, text: await r.text() }
}

let failed = 0
const results = []
function check(where, name, ok, detail = '', pending = '') {
  const state = pending ? (ok ? 'XPASS' : 'XFAIL') : (ok ? 'PASS' : 'FAIL')
  if (state === 'FAIL' || state === 'XPASS') failed++
  results.push({ where, name, state })
  const note = state === 'FAIL' || state === 'XFAIL' ? `  (${String(detail).replace(/\s+/g, ' ').slice(0, 240)})` : state === 'XPASS' ? `  (passes now: remove its mark; ${pending})` : ''
  console.log(`${state.padEnd(5)} [walk ${where}] ${name}${note}`)
}

// cy's pw on the Studio's machine signed out, and the daemon started again
// without a sign-in (the Studio past its first turn after the stop; see
// scenario chat-after-stop).
on('pw auth logout >/dev/null 2>&1; pw code daemon stop')
const conv = JSON.parse((await api('POST', '/api/chat/conversations', { title: 'walk settle' })).text).id
await api('POST', '/api/chat/stream', { conversationId: conv, userMessageId: `settle-${Date.now()}`, engine: 'pwcode', pwcodeModel: 'stand/model-a', messages: [{ role: 'user', content: 'settle' }] }, 5000).catch(() => {})
for (let i = 0; i < 10; i++) { if ((await api('GET', '/api/chat/pwcode/here')).text.includes('"available":true')) break; await new Promise(r => setTimeout(r, 500)) }

const RAW = ['unsupported protocol scheme', 'stream error:']
for (const engineName of engines) {
  const engine = engineName === 'webkit' ? webkit : chromium
  const browser = await engine.launch()
  for (const theme of themes) {
    for (const width of widths) {
      const where = `${engineName} ${theme} ${width}`
      const tag = `${engineName}-${theme}-${width}`
      const narrow = width < 600
      const ctx = await browser.newContext({
        viewport: { width, height: narrow ? 844 : 950 }, colorScheme: theme,
        extraHTTPHeaders: { 'x-pw-user-token': token },
        ...(narrow && engineName !== 'webkit' ? { isMobile: true, hasTouch: true } : {}),
      })
      await ctx.addInitScript(([u, t]) => {
        try {
          for (const k of [u, `user:${u}`]) localStorage.setItem(`ade-first-visit:${k}`, '1')
          localStorage.setItem('ade-theme', t)
        } catch { /* a fresh profile */ }
      }, [who, theme])
      const page = await ctx.newPage()
      const errors = []
      page.on('pageerror', e => errors.push(e.message))
      try {
        await page.goto(`${base}/#view=chat`, { waitUntil: 'load' })
        await page.waitForTimeout(2500)
        await page.getByText('New chat', { exact: true }).first().click({ timeout: 5000 }).catch(() => {})
        await page.waitForTimeout(1000)
        const composer = page.locator('.chat-composer textarea, textarea').filter({ visible: true }).last()
        await composer.fill('hello from the walk')
        await page.keyboard.press('Enter')
        // The turn ends with something shown: the reply, or why there is none.
        const END = /stream error|not signed in to ACTIVATE|did not finish|does not answer|The model answers/
        let text = '', shown = false
        for (let i = 0; i < 90 && !shown; i++) {
          await page.waitForTimeout(500)
          text = await page.locator('body').innerText().catch(() => '')
          shown = END.test(text)
        }
        await page.waitForTimeout(1000)
        await page.screenshot({ path: path.join(out, `${tag}-1-chat.png`) })
        text = await page.locator('body').innerText().catch(() => text)
        check(where, 'the turn ends with something shown', shown, text.slice(-300))
        check(where, 'told pw code on the machine is not signed in to ACTIVATE', /not signed in to ACTIVATE/.test(text), text.slice(-300))
        check(where, 'no raw retry notices from pw code', !text.includes('Connection interrupted'), text.slice(-300))
        check(where, 'no raw stream error in the chat', shown && !RAW.some(r => text.includes(r)), text.slice(-300))

        // The status panel, its Details and Connections cards open. It is
        // not offered on a phone.
        if (narrow) { check(where, 'no page errors', errors.length === 0, errors.join(' | ')); await ctx.close(); continue }
        const toggle = page.getByRole('button', { name: 'Show the status panel' }).first()
        if (await toggle.count()) await toggle.click()
        const panel = page.locator('aside.status-panel')
        const open = await panel.waitFor({ timeout: 10000 }).then(() => true, () => false)
        check(where, 'the status panel opens', open)
        if (open) {
          for (const id of ['details', 'connections']) {
            const card = panel.locator(`section.status-card[data-card="${id}"]`)
            if (!(await card.count())) continue
            if (!(await card.locator('.status-row').count())) await card.locator('button').first().click().catch(() => {})
          }
          await page.waitForTimeout(1500)
          const conns = panel.locator('section.status-card[data-card="connections"]')
          await (await conns.count() ? conns : panel).scrollIntoViewIfNeeded().catch(() => {})
          await page.screenshot({ path: path.join(out, `${tag}-2-status.png`) })
          const ptext = await panel.innerText().catch(() => '')
          check(where, 'the Connections card is there', await conns.count() > 0, ptext.slice(0, 300))
          check(where, 'the Connections card says pw code on the machine is not signed in to ACTIVATE', /piko sign-in to ACTIVATE\s+teamcluster\s+not signed in/i.test(ptext), ptext.replace(/\s+/g, ' ').slice(0, 300))
        }
        check(where, 'no page errors', errors.length === 0, errors.join(' | '))
      } catch (e) {
        check(where, 'ran to the end', false, e.message)
        await page.screenshot({ path: path.join(out, `${tag}-error.png`) }).catch(() => {})
      }
      await ctx.close()
    }
  }
  await browser.close()
}

on(`pw code daemon stop; echo key-${who}-2004 | pw auth --with-api-key`)

// Stop midway. The texts looked for, by where each comes from:
const STOP = {
  // @parallelworks/ui, ai/strings.js: the composer's button while a turn runs.
  button: /^Stop generating/,
  // @parallelworks/ui, ai/agent/transcript.js: a piko turn that was stopped.
  stopped: 'Request interrupted by the user',
  // The stand-in's model (pwstand), for a message "take 20s ...".
  late: 'The model answers cy: take 20s',
}
// The daemon started again with the sign-in, as at the start.
const settled = JSON.parse((await api('POST', '/api/chat/conversations', { title: 'walk settle, signed in' })).text).id
await api('POST', '/api/chat/stream', { conversationId: settled, userMessageId: `settle-${Date.now()}`, engine: 'pwcode', pwcodeModel: 'stand/model-a', messages: [{ role: 'user', content: 'settle' }] }, 30000).catch(() => {})
for (const engineName of engines) {
  const engine = engineName === 'webkit' ? webkit : chromium
  const where = `${engineName} stop midway`
  const browser = await engine.launch()
  const ctx = await browser.newContext({ viewport: { width: 1440, height: 950 }, extraHTTPHeaders: { 'x-pw-user-token': token } })
  await ctx.addInitScript(u => {
    try { for (const k of [u, `user:${u}`]) localStorage.setItem(`ade-first-visit:${k}`, '1') } catch { /* a fresh profile */ }
  }, who)
  const page = await ctx.newPage()
  const errors = []
  page.on('pageerror', e => errors.push(e.message))
  try {
    await page.goto(`${base}/#view=chat`, { waitUntil: 'load' })
    await page.waitForTimeout(2500)
    await page.getByText('New chat', { exact: true }).first().click({ timeout: 5000 }).catch(() => {})
    await page.waitForTimeout(1000)
    const composer = () => page.locator('.chat-composer textarea, textarea').filter({ visible: true }).last()
    // The model piko answers with is chosen before the message goes.
    await page.getByText('stand/model-a').first().waitFor({ timeout: 15000 }).catch(() => {})
    await composer().fill(`take 20s, then answer (${engineName})`)
    await page.keyboard.press('Enter')
    const stop = page.getByRole('button', { name: STOP.button }).last()
    const running = await stop.waitFor({ timeout: 30000 }).then(() => true, () => false)
    check(where, 'Stop is offered while the turn runs', running)
    await page.waitForTimeout(2000)
    const pressed = Date.now()
    if (running) await stop.click()
    const ended = await stop.waitFor({ state: 'hidden', timeout: 10000 }).then(() => true, () => false)
    check(where, 'the turn ends within 10 s of Stop', ended, `${Date.now() - pressed} ms`)
    await page.waitForTimeout(25000)
    await page.screenshot({ path: path.join(out, `${engineName}-stop.png`) })
    // The chat's own column (the page has an outer main around it).
    const text = await page.locator('main main').first().innerText().catch(() => page.locator('body').innerText()).catch(() => '')
    check(where, 'the chat says the turn was stopped', text.includes(STOP.stopped), text.slice(-300))
    check(where, 'no answer of the stopped turn comes later', !text.includes(STOP.late), text.slice(-300))
    check(where, 'no raw stream error in the chat', !RAW.some(r => text.includes(r)), text.slice(-300))
    await composer().fill('after the stop')
    await page.keyboard.press('Enter')
    const next = await page.getByText('The model answers cy: after the stop').first().waitFor({ timeout: 60000 }).then(() => true, () => false)
    check(where, 'the next message is answered', next, (await page.locator('main main').first().innerText().catch(() => '')).slice(-300))
    check(where, 'no page errors', errors.length === 0, errors.join(' | '))
  } catch (e) {
    check(where, 'ran to the end', false, e.message)
    await page.screenshot({ path: path.join(out, `${engineName}-stop-error.png`) }).catch(() => {})
  }
  await browser.close()
}
// Typing on after a new chat's first message: the Studio's box goes as the
// session's view takes its place, and the letters typed meanwhile used to go
// nowhere, the keyboard left on the page.
for (const engineName of engines) {
  const engine = engineName === 'webkit' ? webkit : chromium
  const where = `${engineName} typing on after the first message`
  const browser = await engine.launch()
  const ctx = await browser.newContext({ viewport: { width: 1440, height: 950 }, extraHTTPHeaders: { 'x-pw-user-token': token } })
  await ctx.addInitScript(u => {
    try { for (const k of [u, `user:${u}`]) localStorage.setItem(`ade-first-visit:${k}`, '1') } catch { /* a fresh profile */ }
  }, who)
  const page = await ctx.newPage()
  const errors = []
  page.on('pageerror', e => errors.push(e.message))
  const word = 'halie three'
  const runs = []
  try {
    await page.goto(`${base}/#view=chat`, { waitUntil: 'load' })
    await page.waitForTimeout(2500)
    for (let i = 0; i < 3; i++) {
      await page.getByText('New chat', { exact: true }).first().click({ timeout: 5000 }).catch(() => {})
      await page.waitForTimeout(1000)
      await page.getByText('stand/model-a').first().waitFor({ timeout: 15000 }).catch(() => {})
      await page.locator('.chat-canvas textarea').filter({ visible: true }).last().fill(`first ${i} (${engineName})`)
      await page.keyboard.press('Enter')
      await page.keyboard.type(word, { delay: 120 })
      await page.waitForTimeout(4000)
      const run = await page.evaluate(() => {
        const box = document.querySelector('textarea[aria-label="Message to this session"]')
        return { text: box ? box.value : null, focused: !!box && document.activeElement === box }
      })
      // The second message, sent from there: both reach the session, once
      // each and in order.
      await page.keyboard.press('Enter')
      await page.getByText(`The model answers ${who}: ${word}`).first().waitFor({ timeout: 30000 }).catch(() => {})
      await page.waitForTimeout(1000)
      run.sent = await page.evaluate(() => [...document.querySelectorAll('.pwcode-session .flex-row-reverse')]
        .filter(e => e.checkVisibility()).map(e => e.innerText.trim().split('\n')[0]))
      run.want = [`first ${i} (${engineName})`, word]
      // The Studio's own boxes keep no draft of what went to the session.
      run.left = await page.evaluate(() => Object.keys(localStorage).filter(k => k.startsWith('aiChatDraft:') && !k.startsWith('aiChatDraft:agents:')))
      runs.push(run)
    }
    check(where, 'what is typed reaches the session\'s box', runs.every(r => r.text === word), JSON.stringify(runs))
    check(where, 'the session\'s box has the keyboard', runs.every(r => r.focused), JSON.stringify(runs))
    check(where, 'both messages reach the session, once each, in order', runs.every(r => JSON.stringify(r.sent) === JSON.stringify(r.want)), JSON.stringify(runs))
    check(where, "no draft left in the Studio's boxes", runs.every(r => r.left.length === 0), JSON.stringify(runs))
    check(where, 'no page errors', errors.length === 0, errors.join(' | '))
  } catch (e) {
    check(where, 'ran to the end', false, e.message)
    await page.screenshot({ path: path.join(out, `${engineName}-typing-error.png`) }).catch(() => {})
  }
  await browser.close()
}
const n = s => results.filter(r => r.state === s).length
console.log(`== walk: ${n('PASS')} passed, ${n('FAIL')} failed, ${n('XFAIL')} expected to fail (pending), ${n('XPASS')} pass now and need their mark removed; screenshots in ${out}`)
if (process.env.WALK_RESULTS) {
  const counts = Object.fromEntries(['PASS', 'FAIL', 'XFAIL', 'XPASS'].map(k => [k, n(k)]))
  fs.writeFileSync(process.env.WALK_RESULTS, JSON.stringify({ engines, counts, results }, null, 1))
}
process.exit(failed ? 1 : 0)
