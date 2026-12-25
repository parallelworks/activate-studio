// A person who is not the cluster's owner adds a library through the
// Add a library dialog, in WebKit (the Mac window's engine) and Chromium,
// against the bed (run.sh WALK=1). bob's login shell is tcsh.
//
// Environment: STUDIO (the bed's URL), BED (its container), PLAYWRIGHT_DIR
// (a folder whose node_modules holds playwright; the repository does not
// depend on it), WALK_OUT (where the screenshots go; default a temp folder).
import { createRequire } from 'node:module'
import { execFileSync } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'

const require = createRequire(path.join(process.env.PLAYWRIGHT_DIR || process.cwd(), 'x.js'))
const { chromium, webkit } = require('playwright')
const base = process.env.STUDIO || 'http://127.0.0.1:7790'
const bed = process.env.BED || 'studio-libbed'
const out = process.env.WALK_OUT || fs.mkdtempSync(path.join(os.tmpdir(), 'libbed-walk-'))
const who = 'bob'
const token = execFileSync('docker', ['exec', bed, '/opt/stand/pw-stand', 'mint', '/srv/stand/jwt.key', who], { encoding: 'utf8', timeout: 120_000 }).trim()
const api = async (method, p, body) => {
  const r = await fetch(base + p, { method, headers: { 'x-pw-user-token': token, ...(body ? { 'Content-Type': 'application/json' } : {}) }, body: body ? JSON.stringify(body) : undefined })
  return { status: r.status, body: await r.json().catch(() => null) }
}

// The texts the walk finds the form by, each beside the component that
// writes it: change one there and change it here.
const TEXTS = {
  // FolderCheckCard.tsx: the card for a folder that is not there yet.
  newFolder: 'New, made when you confirm',
  // AddLibrary.tsx: the form's depth field. IndexingSection.tsx names the
  // main library's own "Index depth of ...", hence exact.
  depth: 'Index depth',
  // AddLibrary.tsx, through makeLabel in LibraryFormParts.tsx: the button
  // when the folder exists, and when it is to be made.
  index: /^(Index|Make the folder and index)$/,
  // LibraryFormParts.tsx, CreateConfirm: its confirm button.
  confirm: 'Make it and build',
}

let failed = 0
for (const [name, engine] of [['webkit', webkit], ['chromium', chromium]]) {
  // A clean start: bob has no library, and no ~/studio yet.
  for (const l of (await api('GET', '/api/user-libraries')).body?.libraries || []) {
    const r = await api('DELETE', `/api/user-libraries/${l.id}`)
    if (r.status !== 200) throw new Error(`removing ${l.id}: ${r.status} ${JSON.stringify(r.body)}`)
  }
  execFileSync('docker', ['exec', bed, 'rm', '-rf', `/home/${who}/studio`], { timeout: 120_000 })
  const browser = await engine.launch()
  const ctx = await browser.newContext({ viewport: { width: 1440, height: 1100 }, extraHTTPHeaders: { 'x-pw-user-token': token } })
  await ctx.addInitScript(u => { try { for (const k of [u, `user:${u}`]) localStorage.setItem(`ade-first-visit:${k}`, '1') } catch {} }, who)
  const page = await ctx.newPage()
  const errors = []
  page.on('pageerror', e => errors.push(`${e.message}\n${e.stack || ''}`))
  try {
    await page.goto(`${base}/#view=settings:libraries?add=1`, { waitUntil: 'load' })
    // The cluster this Studio runs on, as the list offers it to bob; the
    // form then offers ~/studio for My library and checks it (HELP.md, step
    // 3 of getting started).
    await page.getByText('Choose a place').first().click()
    await page.getByRole('menuitemcheckbox').filter({ hasText: 'Where this Studio runs' }).first().click()
    const card = page.getByText(TEXTS.newFolder)
    await card.waitFor({ timeout: 90000 })
    await page.screenshot({ path: path.join(out, `${name}-1-checked.png`) })
    const form = await page.locator('main.content').innerText()
    const said = form.slice(form.indexOf('ADD A LIBRARY'))
    if (/did not open|Cluster not found|not shared|Illegal variable|Unmatched|could not be copied/i.test(said)) throw new Error(`the check: ${said.slice(0, 400)}`)
    // Names only: the bed has no model to index meaning with.
    await page.getByLabel(TEXTS.depth, { exact: true }).click()
    await page.getByRole('option', { name: 'Names', exact: true }).click()
    await page.getByRole('button', { name: TEXTS.index }).click()
    const create = page.getByRole('button', { name: TEXTS.confirm, exact: true })
    if (await create.isVisible({ timeout: 3000 }).catch(() => false)) await create.click()
    // The library is listed and built, from bob's own folder.
    let lib = null
    for (let i = 0; i < 120 && !(lib && lib.state === 'ready'); i++) {
      await page.waitForTimeout(1000)
      const r = await api('GET', '/api/user-libraries')
      lib = (r.body?.libraries || []).find(l => l.sourceRoot === `/home/${who}/studio`) || null
      if (lib?.state === 'failed') throw new Error(`the build failed: ${lib.error}`)
    }
    if (lib?.state !== 'ready') throw new Error(`not built: ${JSON.stringify(lib)}`)
    await page.waitForTimeout(1500)
    await page.screenshot({ path: path.join(out, `${name}-2-built.png`) })
    const shown = await page.locator('body').innerText()
    for (const other of ['OLIVIA-ONLY', 'EVE-ONLY', 'CY-ONLY']) if (shown.includes(other)) throw new Error(`the page shows ${other}`)
    if (errors.length) throw new Error(`page errors: ${errors.join('; ')}`)
    console.log(`PASS [walk] ${name}: ${who} (tcsh login) made My library at /home/${who}/studio on teamcluster through the dialog`)
  } catch (e) {
    failed++
    await page.screenshot({ path: path.join(out, `${name}-failed.png`) }).catch(() => {})
    console.log(`FAIL [walk] ${name}: ${e.message}`)
  }
  await browser.close()
}
console.log(`screenshots in ${out}`)
process.exit(failed ? 1 : 0)
