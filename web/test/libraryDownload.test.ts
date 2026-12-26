import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import * as ui from '@parallelworks/ui'
import { downloadItems, downloadPath, guardApiLinks, IN_PAGE_MAX, saveChecked, zipNotice } from '../src/libraryDownload'

let success: ReturnType<typeof vi.spyOn>
let error: ReturnType<typeof vi.spyOn>
let clicked: { href: string; download: string }[]
beforeEach(() => {
  Object.assign(URL, { createObjectURL: () => 'blob:studio/1', revokeObjectURL: () => {} })
  success = vi.spyOn(ui.toast, 'success').mockImplementation(() => '' as never)
  error = vi.spyOn(ui.toast, 'error').mockImplementation(() => '' as never)
  clicked = []
  // jsdom does not navigate; record each link the page clicks instead.
  vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
    clicked.push({ href: this.getAttribute('href') ?? '', download: this.download })
  })
})
afterEach(() => vi.restoreAllMocks())

const answer = (status: number, body: unknown) =>
  vi.spyOn(globalThis, 'fetch').mockResolvedValue(new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } }))

describe('Download from the right-click menu', () => {
  it('downloads a file as itself, from what the app fetched, without leaving the page', async () => {
    const f = vi.spyOn(globalThis, 'fetch').mockResolvedValue(new Response('# Plan', { status: 200, headers: { 'Content-Length': '6' } }))
    await downloadPath('reports/plan.md', false)
    expect(f).toHaveBeenCalledTimes(1)
    expect(String(f.mock.calls[0]![0])).toBe('/api/kb/download?path=reports%2Fplan.md')
    expect(clicked).toEqual([{ href: 'blob:studio/1', download: 'plan.md' }])
    expect(error).not.toHaveBeenCalled()
  })

  it('leaves a file too large to hold in the page to the browser, once the Studio has answered for it', async () => {
    const f = vi.spyOn(globalThis, 'fetch').mockResolvedValue(new Response('x', { status: 200, headers: { 'Content-Length': String(IN_PAGE_MAX + 1) } }))
    await downloadPath('runs/big.h5', false)
    expect(f).toHaveBeenCalledTimes(1)
    expect((f.mock.calls[0]![1] as RequestInit).signal?.aborted).toBe(true)
    expect(clicked).toEqual([{ href: '/api/kb/download?path=runs%2Fbig.h5', download: 'big.h5' }])
  })

  it('says why a file cannot be downloaded, in place, and offers Transfers for one over the limit', async () => {
    answer(413, { error: 'This object is over 50 MB; copy it from bucket-a with Transfers.' })
    const copy = vi.fn()
    expect(await downloadPath('data/huge.bin', false, 'data/huge.bin', { copyWithTransfers: copy })).toBeUndefined()
    expect(clicked).toEqual([])
    expect(error).toHaveBeenCalledTimes(1)
    const [text, options] = error.mock.calls[0] as [string, { action: { label: string; onClick: () => void } }]
    expect(text).toBe('Could not download huge.bin: This object is over 50 MB; copy it from bucket-a with Transfers.')
    expect(options.action.label).toBe('Copy with Transfers')
    options.action.onClick()
    expect(copy).toHaveBeenCalledTimes(1)
  })

  it('offers Transfers only for a file over the limit, and only where it is given', async () => {
    answer(404, { error: 'not found' })
    await saveChecked('/api/kb/download?path=gone.md', 'gone.md', { copyWithTransfers: vi.fn() })
    expect(error).toHaveBeenLastCalledWith('Could not download gone.md: not found', undefined)
    answer(413, { error: 'This file is over 50 MB; copy it from cluster-a directly.' })
    await saveChecked('/api/kb/download?path=big.bin', 'big.bin')
    expect(error).toHaveBeenLastCalledWith('Could not download big.bin: This file is over 50 MB; copy it from cluster-a directly.', undefined)
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(new Response('Bad gateway', { status: 502 }))
    await saveChecked('/api/kb/download?path=x.md', 'x.md')
    expect(error).toHaveBeenLastCalledWith('Could not download x.md: the Studio answered 502', undefined)
    expect(clicked).toEqual([])
  })

  it('sizes a folder, then downloads it as a zip', async () => {
    const f = answer(200, { name: 'reports.zip', files: 12, bytes: 3_500_000 })
    await downloadPath('reports', true)
    expect(f).toHaveBeenCalledWith('/api/kb/download?path=reports&folder=1&check=1')
    expect(clicked).toEqual([{ href: '/api/kb/download?path=reports&folder=1', download: 'reports.zip' }])
    expect(success).toHaveBeenCalledWith('Downloading reports.zip: 12 files, 3.3 MB.')
  })

  it('says why a folder cannot be zipped, and saves nothing', async () => {
    answer(413, { error: 'this folder is over 50,000 files or 8 GB, too large to download as a zip; download the folders inside it one at a time' })
    await downloadPath('archive', true)
    expect(clicked).toEqual([])
    expect(error).toHaveBeenCalledWith('Could not download archive: this folder is over 50,000 files or 8 GB, too large to download as a zip; download the folders inside it one at a time')
  })

  it('says when a folder has nothing to download', async () => {
    answer(200, { name: 'empty.zip', files: 0, bytes: 0 })
    await downloadPath('empty', true)
    expect(clicked).toEqual([])
    expect(error).toHaveBeenCalledWith('empty has no files to download.')
  })

  it('counts one file as one file', () => {
    expect(zipNotice({ name: 'a.zip', files: 1, bytes: 900 })).toBe('Downloading a.zip: 1 file, 900 B.')
  })
})

describe('a link to the Studio\'s API, followed in the app', () => {
  let stop: () => void
  beforeEach(() => { stop = guardApiLinks() })
  afterEach(() => { stop(); document.body.innerHTML = '' })
  const link = (href: string, attrs: Record<string, string> = {}) => {
    const a = document.createElement('a')
    a.href = href
    for (const [k, v] of Object.entries(attrs)) a.setAttribute(k, v)
    a.textContent = 'link'
    document.body.appendChild(a)
    return a
  }
  /** Presses the link as a person does; true where the page would have
   *  followed it. */
  const press = (a: HTMLAnchorElement) => a.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true, button: 0 }))

  it('never takes the window to it: a refusal is a notice, and nothing is saved', async () => {
    const f = answer(413, { error: 'This object is over 50 MB; copy it from bucket-a with Transfers.' })
    expect(press(link('/api/kb/download?path=data%2Fhuge.bin'))).toBe(false)
    await vi.waitFor(() => expect(error).toHaveBeenCalledWith('Could not download huge.bin: This object is over 50 MB; copy it from bucket-a with Transfers.', undefined))
    expect(String(f.mock.calls[0]![0])).toMatch(/\/api\/kb\/download\?path=data%2Fhuge\.bin$/)
    expect(clicked).toEqual([])
  })

  it('saves what it answers, under the name the link gives', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(new Response('ok', { status: 200, headers: { 'Content-Length': '2' } }))
    expect(press(link('/api/chat/attachments/a1/download', { download: 'notes.txt' }))).toBe(false)
    await vi.waitFor(() => expect(clicked).toEqual([{ href: 'blob:studio/1', download: 'notes.txt' }]))
  })

  it('leaves alone a link to another tab, to a place in the app, to elsewhere, or one already taken', () => {
    const f = answer(200, {})
    // Whether the guard let each through; then held here, as jsdom does
    // not navigate.
    const through: boolean[] = []
    const after = (e: Event) => { through.push(!e.defaultPrevented); e.preventDefault() }
    window.addEventListener('click', after)
    press(link('/api/index/log?full=1', { target: '_blank' }))
    press(link('#view=transfers'))
    press(link('https://example.org/api/file'))
    press(link('/api/kb/download?path=a.md', { 'data-studio-save': '' }))
    window.removeEventListener('click', after)
    expect(through).toEqual([true, true, true, true])
    const taken = link('/api/kb/download?path=b.md')
    taken.addEventListener('click', e => e.preventDefault())
    press(taken)
    expect(f).not.toHaveBeenCalled()
  })
})

describe('Download of what is picked in the Library', () => {
  const shown = (p: string) => p

  it('lists several items once, then downloads their zip by the id the Studio gave', async () => {
    const f = answer(200, { id: 'abc123', name: 'reports.zip', files: 3, bytes: 2048 })
    await downloadItems(['reports/plan.md', 'reports/q1'], shown)
    expect(f).toHaveBeenCalledTimes(1)
    const [url, init] = f.mock.calls[0] as [string, RequestInit]
    expect(url).toBe('/api/kb/download-items')
    expect(init.method).toBe('POST')
    expect(JSON.parse(String(init.body))).toEqual({ paths: ['reports/plan.md', 'reports/q1'] })
    expect(clicked).toEqual([{ href: '/api/kb/download-items/abc123', download: 'reports.zip' }])
    expect(success).toHaveBeenCalledWith('Downloading reports.zip: 3 files, 2 KB.')
  })

  it('downloads one file picked alone as itself', async () => {
    const f = vi.spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(new Response(JSON.stringify({ file: true, name: 'plan.md', files: 1, bytes: 6 }), { status: 200 }))
      .mockResolvedValueOnce(new Response('# Plan', { status: 200, headers: { 'Content-Length': '6' } }))
    await downloadItems(['reports/plan.md'], shown)
    expect(String(f.mock.calls[1]![0])).toBe('/api/kb/download?path=reports%2Fplan.md')
    expect(clicked).toEqual([{ href: 'blob:studio/1', download: 'plan.md' }])
  })

  it('says plainly when the items are too large together, and offers Transfers', async () => {
    answer(413, { error: 'these items are over 50,000 files or 8 GB together, too large to download as one zip; copy them with Transfers, or download fewer at a time' })
    const copy = vi.fn()
    await downloadItems(['a', 'b'], shown, { copyWithTransfers: copy })
    expect(clicked).toEqual([])
    const [text, options] = error.mock.calls[0] as [string, { action: { label: string; onClick: () => void } }]
    expect(text).toBe('Could not download 2 items: these items are over 50,000 files or 8 GB together, too large to download as one zip; copy them with Transfers, or download fewer at a time')
    options.action.onClick()
    expect(copy).toHaveBeenCalledTimes(1)
  })

  it('offers Transfers for a folder too large to zip', async () => {
    answer(413, { error: 'this folder is over 50,000 files or 8 GB, too large to download as a zip' })
    const copy = vi.fn()
    await downloadPath('archive', true, 'archive', { copyWithTransfers: copy })
    const [, options] = error.mock.calls[0] as [string, { action: { label: string; onClick: () => void } }]
    expect(options.action.label).toBe('Copy with Transfers')
  })

  it('saves nothing for picked folders with no files', async () => {
    answer(200, { id: 'x', name: 'empty.zip', files: 0, bytes: 0 })
    await downloadItems(['empty', 'empty2'], shown)
    expect(clicked).toEqual([])
    expect(error).toHaveBeenCalledWith('The items picked have no files to download.')
  })
})
