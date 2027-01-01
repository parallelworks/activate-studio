// The terminal bed's walk (run.sh), in Chromium and WebKit: open the
// Studio's terminal on this computer, have the shell ask the terminal a
// mode as piko does at its start (DECRQM, CSI ? 2026 $ p), and print a
// line after it. The line must be drawn and the page must throw nothing.
// WebGL is hidden from the page, so xterm draws with its DOM renderer and
// the rows can be read.
//
// Environment: STUDIO (the Studio's URL), PLAYWRIGHT_DIR (a folder whose
// node_modules holds playwright), OUT (where the screenshots go), ENGINES.
import { createRequire } from 'node:module'
import fs from 'node:fs'
import path from 'node:path'

const require = createRequire(path.join(process.env.PLAYWRIGHT_DIR, 'x.js'))
const pw = require('playwright')
const base = process.env.STUDIO
const out = process.env.OUT
fs.mkdirSync(out, { recursive: true })

let failed = 0
const check = (name, ok, detail) => {
  console.log(`${ok ? 'ok  ' : 'FAIL'} ${name}${ok ? '' : `: ${detail}`}`)
  if (!ok) failed++
}

for (const name of (process.env.ENGINES || 'chromium,webkit').split(',')) {
  const browser = await pw[name].launch()
  const ctx = await browser.newContext({ viewport: { width: 1360, height: 900 } })
  await ctx.addInitScript(() => {
    try { localStorage.setItem('ade-first-visit:single', '1'); localStorage.setItem('ade-first-visit:user:single', '1') } catch {}
    const get = HTMLCanvasElement.prototype.getContext
    HTMLCanvasElement.prototype.getContext = function (kind, ...rest) {
      return kind === 'webgl2' || kind === 'webgl' ? null : get.call(this, kind, ...rest)
    }
  })
  const page = await ctx.newPage()
  const errors = []
  page.on('pageerror', e => errors.push(e.message))
  const rows = () => page.locator('.xterm-rows').first().innerText().catch(() => '')
  const drawn = async (re, ms) => {
    const end = Date.now() + ms
    while (Date.now() < end) {
      if (re.test(await rows())) return true
      await page.waitForTimeout(100)
    }
    return false
  }
  try {
    await page.goto(base + '/', { waitUntil: 'load' })
    await page.waitForFunction(() => document.querySelector('.sidenav-item'), null, { timeout: 30000 })
    await page.evaluate(() => window.dispatchEvent(new Event('ade:toggle-terminal')))
    await page.locator('.xterm-rows').first().waitFor({ timeout: 30000 })
    check(`${name}: the shell's prompt is drawn`, await drawn(/[$#]\s*$/, 15000), JSON.stringify(await rows()))
    await page.locator('.xterm').first().click()
    // The terminal answers CSI ? 2026 ; Ps $ y, which the shell reads so it
    // does not land on the next command line. The sum is printed, so the
    // typed line itself never matches.
    await page.keyboard.type(`printf '\\033[?2026$p'; read -rs -t 2 -d y; echo drawn-after-$((6*7))`)
    await page.keyboard.press('Enter')
    const ok = await drawn(/drawn-after-42/, 8000)
    await page.screenshot({ path: path.join(out, `${name}-after-decrqm.png`) })
    check(`${name}: the line after the mode request is drawn`, ok, JSON.stringify((await rows()).slice(-400)))
    await page.keyboard.type('echo still-$((5+5))')
    await page.keyboard.press('Enter')
    check(`${name}: the next command's output is drawn`, await drawn(/still-10/, 8000), JSON.stringify((await rows()).slice(-400)))
    check(`${name}: the page threw nothing`, errors.length === 0, errors.join(' | '))
  } catch (e) {
    check(`${name}: the walk ran`, false, e.message)
    await page.screenshot({ path: path.join(out, `${name}-error.png`) }).catch(() => {})
  }
  await browser.close()
}
console.log(failed ? `${failed} failed` : 'all passed')
process.exit(failed ? 1 : 0)
