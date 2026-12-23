// The one install from the real platform (real-platform.sh): through the
// chat's menu and the dialog, as a person does it, with the PATH line on.
// Prints one JSON line of what it saw; screenshots go to OUT.
// Environment: STUDIO, OUT, PLAYWRIGHT_DIR.
import { createRequire } from 'node:module'
import path from 'node:path'

const require = createRequire(path.join(process.env.PLAYWRIGHT_DIR, 'x.js'))
const { chromium } = require('playwright')
const base = process.env.STUDIO
const out = process.env.OUT
const seen = (loc, ms) => loc.waitFor({ state: 'visible', timeout: ms }).then(() => true, () => false)
const res = { steps: [] }
const browser = await chromium.launch()
try {
  const page = await (await browser.newContext({ viewport: { width: 1440, height: 900 } })).newPage()
  await page.goto(`${base}/#view=chat`, { waitUntil: 'domcontentloaded' })
  const menu = page.locator('button[title^="What answers this conversation"]').first()
  res.menu = await seen(menu, 30000)
  await menu.click()
  const row = page.locator('[data-testid="piko-offer-row"]').first()
  res.row = await seen(row, 15000) && await row.getAttribute('data-state')
  await page.getByRole('button', { name: 'Install piko' }).first().click()
  const dialog = page.locator('[data-testid="piko-setup-dialog"]').first()
  res.dialog = await seen(dialog, 15000)
  await page.waitForTimeout(3000)
  res.dialogText = await dialog.innerText()
  await page.screenshot({ path: path.join(out, 'real-1-dialog.png') })
  // The PATH line on: a checkbox of the dialog's that names PATH or a shell file.
  const boxes = dialog.getByRole('checkbox')
  res.checkboxes = []
  for (let i = 0; i < await boxes.count(); i++) {
    const b = boxes.nth(i)
    const label = await b.evaluate(el => (el.labels && el.labels[0] ? el.labels[0].innerText : '') || el.getAttribute('aria-label') || el.closest('label')?.innerText || '')
    const on = await b.isChecked()
    res.checkboxes.push({ label, on })
    if (/PATH|\.bashrc|\.zshrc|terminal/i.test(label) && !on) await b.check()
  }
  await dialog.getByRole('button', { name: /^Install/ }).first().click()
  const end = Date.now() + 15 * 60 * 1000
  let last = ''
  while (Date.now() < end) {
    const states = await page.locator('[data-testid="piko-install-steps"] li').evaluateAll(ls => ls.map(l => `${l.dataset.phase}:${l.dataset.stepState}`))
    const s = states.join(' ')
    if (s !== last) { res.steps.push(s); last = s }
    if (states.length && states.every(x => x.endsWith(':done'))) break
    if (states.some(x => x.endsWith(':failed'))) break
    await page.waitForTimeout(500)
  }
  await page.screenshot({ path: path.join(out, 'real-2-done.png') })
  res.doneText = await dialog.innerText().catch(() => '')
} catch (e) {
  res.error = String(e && e.message)
} finally {
  await browser.close()
}
console.log(JSON.stringify(res))
