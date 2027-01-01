import { globSync, readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'

// The sizes by role, as the stylesheet says them. A size of its own in a
// rule or in a component would keep its height when Text size or the device
// changes, so none may come back.
const src = resolve(__dirname, '../src')
const read = (f: string) => readFileSync(resolve(src, f), 'utf8')
const bare = (s: string) => s.replace(/\/\*[\s\S]*?\*\//g, m => m.replace(/[^\n]/g, ' '))
const css = bare(read('styles.css'))

type Size = 'small' | 'standard' | 'large' | 'larger'
/** The role's pixels at the browser's usual 16px, by the cascade: the later
 *  block of those that match wins, and all of them are read in order. */
function px(role: string, touch: boolean, size: Size): number {
  let hit = ''
  for (const [, sel, body] of css.matchAll(/(:root[^{};]*)\{([^{}]*)\}/g)) {
    const on = sel.split(',').some(one => {
      const attrs = [...one.matchAll(/\[data-([a-z-]+)(?:='([a-z]+)')?\]/g)]
      return attrs.every(([, a, v]) => a === 'touch' ? touch : a === 'text-size' ? v === size : false)
    })
    const v = on ? new RegExp(`--t-${role}:\\s*([\\d.]+)rem`).exec(body)?.[1] : undefined
    if (v) hit = v
  }
  return Number(hit) * 16
}
const SIZES: Size[] = ['small', 'standard', 'large', 'larger']
const ROLES = ['read', 'ui', 'meta', 'dense', 'dense-sm', 'min']

describe('the text sizes by role', () => {
  it('are these at Standard, with a mouse and on a touch device', () => {
    const at = (touch: boolean) => Object.fromEntries(ROLES.map(r => [r, px(r, touch, 'standard')]))
    expect(at(false)).toEqual({ read: 16, ui: 14, meta: 13, dense: 13, 'dense-sm': 12, min: 12 })
    expect(at(true)).toEqual({ read: 17, ui: 16, meta: 14, dense: 14, 'dense-sm': 14, min: 13 })
  })

  it('never shrink from one Text size to the next, nor under 12 pixels', () => {
    for (const touch of [false, true]) for (const r of ROLES) {
      const row = SIZES.map(s => px(r, touch, s))
      expect([...row].sort((a, b) => a - b), `${r} ${touch}`).toEqual(row)
      expect(row[0], `${r} ${touch}`).toBeGreaterThanOrEqual(12)
    }
  })

  it('grow the reading and interface text at every step', () => {
    for (const touch of [false, true]) for (const r of ['read', 'ui']) {
      expect(new Set(SIZES.map(s => px(r, touch, s))).size, `${r} ${touch}`).toBe(4)
    }
  })

  it('are what every rule and component uses: no size of its own', () => {
    const own: string[] = []
    for (const f of globSync('**/*.css', { cwd: src })) {
      for (const [, prop, v] of bare(read(f)).matchAll(/[{;\s](font(?:-size)?):\s*([^;}]+)/g)) {
        // A field's floor on a touch device is the one number allowed.
        if (/\d(px|rem|pt)\b/.test(v.replace(/max\(16px, var\(--t-[a-z]+\)\)/, '').replace(/\/max\([^)]*\)/, ''))) own.push(`${f}: ${prop}: ${v.trim()}`)
      }
    }
    for (const f of globSync('**/*.{ts,tsx}', { cwd: src })) {
      for (const [hit] of read(f).matchAll(/fontSize:\s*['"]?\d[^,}\n]*|text-\[\d[^\]]*\]/g)) own.push(`${f}: ${hit}`)
    }
    expect(own.filter(o => !ALLOWED.includes(o.replace(/^.*\//, '')))).toEqual([])
  })

  it('leave no field under 16 pixels on a touch device, where Safari zooms the page into it', () => {
    const rule = /html\[data-touch\] :is\(input([^{]*)\{\s*font-size: ([^;]+);/.exec(css)
    expect(rule?.[2]).toBe('max(16px, var(--t-ui)) !important')
    expect(rule?.[1]).toContain('select')
    expect(rule?.[1]).toContain('textarea')
    expect(rule?.[1]).toContain('.cm-content')
  })
})

/** The code typed at a sign-in, large on purpose, and the letter that stands
 *  in for a workflow's icon, sized to the icon's box. */
const ALLOWED = ['ModelAccessSection.css: font-size: 22px', 'styles.css: font-size: 1.25rem']
