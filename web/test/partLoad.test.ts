import { afterEach, describe, expect, it, vi } from 'vitest'
import { fileState, isLoadFailure, partAgain, PartFailed, resetPartLoads, type FileState } from '../src/partLoad'
import { partRetry } from '../shell/partRetry'

afterEach(() => resetPartLoads())

const BASE = 'http://studio.test/assets/index-Ab12Cd34.js'
const answers = (...states: FileState[]) => vi.fn(async () => states.length > 1 ? states.shift()! : states[0])
const noWait = async () => {}

describe('a part of the page that failed to load', () => {
  it('waits while the Studio cannot be reached, then loads at another address once it answers', async () => {
    const state = answers('away', 'away', 'there')
    const load = vi.fn(async (url: string) => ({ url }))
    const wait = vi.fn(noWait)
    const got = await partAgain(new TypeError('Failed to fetch dynamically imported module'), './MarkdownImpl-Xy.js', BASE, { state, load, wait })
    expect(state).toHaveBeenCalledTimes(3)
    expect(wait).toHaveBeenCalledTimes(2)
    // The browser keeps the failed address for the life of the page.
    expect(load).toHaveBeenCalledWith('http://studio.test/assets/MarkdownImpl-Xy.js?again=1')
    expect(got).toEqual({ url: 'http://studio.test/assets/MarkdownImpl-Xy.js?again=1' })
  })

  it('cannot come where the Studio answers without the file: it was updated', async () => {
    const load = vi.fn()
    const e = await partAgain(new TypeError('Importing a module script failed.'), './Gone-Q.js', BASE, { state: answers('gone'), load, wait: noWait }).catch(x => x)
    expect(e).toBeInstanceOf(PartFailed)
    expect(e.trouble).toBe('updated')
    expect(e.file).toBe('/assets/Gone-Q.js')
    expect(load).not.toHaveBeenCalled()
  })

  it('cannot come where the file is there and still does not load', async () => {
    const e = await partAgain(new TypeError('x'), './Kept-Q.js', BASE, { state: answers('there'), load: async () => { throw new TypeError('Failed to fetch dynamically imported module') }, wait: noWait }).catch(x => x)
    expect(e).toBeInstanceOf(PartFailed)
    expect(e.trouble).toBe('failed')
  })

  it('shares one wait among the loads of one file', async () => {
    const state = answers('away', 'there')
    const load = vi.fn(async () => ({}))
    const deps = { state, load, wait: noWait }
    const [a, b] = await Promise.all([partAgain(new Error('x'), './One-Q.js', BASE, deps), partAgain(new Error('x'), './One-Q.js', BASE, deps)])
    expect(a).toBe(b)
    expect(load).toHaveBeenCalledTimes(1)
  })
})

describe('what the Studio has of a file', () => {
  const res = (body: string, status: number, type: string) => async () => new Response(body, { status, headers: { 'Content-Type': type } })
  it.each<[string, () => Promise<Response>, FileState]>([
    ['the script', res('export {}', 200, 'text/javascript'), 'there'],
    ['the page in its place', res('<!doctype html>', 200, 'text/html; charset=utf-8'), 'gone'],
    ['not found', res('', 404, 'text/plain'), 'gone'],
    ['a proxy with the Studio down', res('', 502, 'text/plain'), 'away'],
    ['no answer', async () => { throw new TypeError('Failed to fetch') }, 'away'],
  ])('%s', async (_, f, want) => {
    const fetcher = vi.fn(f)
    expect(await fileState('/assets/X-Q.js', fetcher as unknown as typeof fetch)).toBe(want)
    // Past the service worker, which leaves an address with a query to the network.
    expect(String(fetcher.mock.calls[0]![0])).toMatch(/^\/assets\/X-Q\.js\?check=\d+$/)
  })
})

describe('a load failure, as against a part that failed to draw', () => {
  it.each([
    [new TypeError('Failed to fetch dynamically imported module: http://h/assets/a.js'), true],
    [new TypeError('Importing a module script failed.'), true],
    [new TypeError('error loading dynamically imported module: http://h/assets/a.js'), true],
    [new Error('Unable to preload CSS for /assets/a.css'), true],
    [new PartFailed('updated', '/assets/a.js'), true],
    [new Error('wrapped', { cause: new TypeError('Importing a module script failed.') }), true],
    [new TypeError('x is not a function'), false],
    ['Failed to fetch dynamically imported module', false],
  ])('%s', (e, want) => expect(isLoadFailure(e)).toBe(want))
})

describe('the build sends a failed load to the page', () => {
  const hook = partRetry().renderDynamicImport as (o: { chunk: { fileName: string }; targetChunk: { fileName: string } | null }) => { left: string; right: string } | null
  const run = (code: string, imp: () => Promise<unknown>) => new Function('imp', 'meta', `return ${code.replace('import(', 'imp(').replace('import.meta.url', 'meta')}`)(imp, BASE)

  it('keeps the import as written and adds the way back', async () => {
    const out = hook({ chunk: { fileName: 'assets/index-Ab12Cd34.js' }, targetChunk: { fileName: 'assets/MarkdownImpl-Xy.js' } })!
    expect(out.left).toBe('import(')
    const code = `${out.left}"./MarkdownImpl-Xy.js"${out.right}`
    const failed = new TypeError('Failed to fetch dynamically imported module')
    const again = vi.fn(async () => 'module')
    globalThis.__studioPartAgain = again as never
    try {
      expect(await run(code, async () => 'first')).toBe('first')
      expect(await run(code, async () => { throw failed })).toBe('module')
      expect(again).toHaveBeenCalledWith(failed, './MarkdownImpl-Xy.js', BASE)
    } finally {
      globalThis.__studioPartAgain = undefined
    }
    // Where the page does not take it (a worker), the load fails as before.
    await expect(run(code, async () => { throw failed })).rejects.toBe(failed)
  })

  it('leaves an import it cannot name alone', () => {
    expect(hook({ chunk: { fileName: 'assets/a.js' }, targetChunk: null })).toBeNull()
  })
})
