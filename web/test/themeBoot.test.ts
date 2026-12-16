import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { rememberedTheme } from '../src/config'

// index.html's first-paint theme script, run as the page runs it, before
// the app: the first frame must already be in the theme the app will show.
const html = readFileSync(resolve(__dirname, '../index.html'), 'utf8')
const script = /<script id="theme-boot">([\s\S]*?)<\/script>/.exec(html)?.[1] ?? ''
const metas = html.match(/<meta name="theme-color"[^>]*>/g) ?? []

function boot({ dark = false, search = '' }: { dark?: boolean; search?: string } = {}) {
  vi.stubGlobal('matchMedia', (q: string) => ({ matches: dark && q.includes('dark'), media: q, addEventListener() {}, removeEventListener() {} }))
  history.replaceState(null, '', '/' + search)
  for (const m of document.head.querySelectorAll('meta[name="theme-color"], style')) m.remove()
  document.head.insertAdjacentHTML('beforeend', metas.join(''))
  const d = document.documentElement
  delete d.dataset.theme
  d.classList.remove('dark')
  d.style.colorScheme = ''
  new Function(script)()
  const tags = [...document.head.querySelectorAll('meta[name="theme-color"]')]
  return { theme: d.dataset.theme, dark: d.classList.contains('dark'), scheme: d.style.colorScheme, tags }
}

describe('the theme of the first frame', () => {
  beforeEach(() => localStorage.clear())
  afterEach(() => { vi.unstubAllGlobals(); vi.restoreAllMocks(); history.replaceState(null, '', '/') })

  it('is found in index.html, with a theme-color tag for each device theme', () => {
    expect(script).toContain('prefers-color-scheme')
    expect(metas).toHaveLength(2)
    expect(html).toContain('<meta name="color-scheme" content="light dark" />')
  })

  it('is dark on a device set to dark with no choice made, even where the deployment defaults to light', () => {
    localStorage.setItem('ade-theme-default', 'light')
    expect(boot({ dark: true })).toMatchObject({ theme: 'dark', dark: true, scheme: 'dark' })
    localStorage.clear()
    expect(boot({ dark: true })).toMatchObject({ theme: 'dark', dark: true })
  })

  it('is the deployment default, as last seen, on a device set to light', () => {
    expect(boot()).toMatchObject({ theme: 'light', dark: false, scheme: 'light' })
    localStorage.setItem('ade-theme-default', 'dark')
    expect(boot()).toMatchObject({ theme: 'dark', dark: true })
  })

  it('is the person\'s own choice over the device, and an embed\'s host over both', () => {
    localStorage.setItem('ade-theme', 'light')
    expect(boot({ dark: true }).theme).toBe('light')
    localStorage.setItem('ade-theme', 'dark')
    expect(boot().theme).toBe('dark')
    expect(boot({ search: '?embed=1&theme=light' }).theme).toBe('light')
  })

  it('follows the device where storage cannot be read', () => {
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => { throw new Error('blocked') })
    expect(boot({ dark: true }).theme).toBe('dark')
    expect(boot().theme).toBe('light')
  })

  it('leaves one theme-color tag in this theme\'s color, the one last drawn for it where there is one', () => {
    let { tags } = boot({ dark: true })
    expect(tags).toHaveLength(1)
    expect(tags[0].hasAttribute('media')).toBe(false)
    expect(tags[0].getAttribute('content')).toBe('#1f1f1e')
    // A color remembered for the other theme is not used.
    localStorage.setItem('ade-theme-color', '#24612e')
    localStorage.setItem('ade-theme-color-for', 'light')
    ;({ tags } = boot({ dark: true }))
    expect(tags[0].getAttribute('content')).toBe('#1f1f1e')
    localStorage.setItem('ade-theme-color-for', 'dark')
    ;({ tags } = boot({ dark: true }))
    expect(tags[0].getAttribute('content')).toBe('#24612e')
    expect(boot().tags[0].getAttribute('content')).toBe('#f8f8f6')
  })
})

describe('the app before its configuration arrives', () => {
  afterEach(() => localStorage.clear())
  it('starts from the deployment default the last visit saw, as the first frame does', () => {
    expect(rememberedTheme()).toBe('light')
    localStorage.setItem('ade-theme-default', 'dark')
    expect(rememberedTheme()).toBe('dark')
  })
})
