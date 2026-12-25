import { afterEach, describe, expect, it, vi } from 'vitest'
import { installPastedPictures, isWebKitGTK } from '../src/clipboard'

// The Linux app's window (WebKitGTK) gives a paste of a picture no file and
// no type; the page reads the picture from the clipboard while the paste
// lasts, and pastes it into the same box as a file.

const png = new Blob(['png'], { type: 'image/png' })
const item = (types: Record<string, Blob>) => ({ types: Object.keys(types), getType: async (t: string) => types[t] }) as unknown as ClipboardItem
/** A paste as the window gives it: what it carries, and no more. */
function pasteIn(box: EventTarget, carries: { files?: File[]; types?: string[] } = {}) {
  const e = new Event('paste', { bubbles: true, cancelable: true })
  Object.defineProperty(e, 'clipboardData', { value: { files: carries.files ?? [], types: carries.types ?? [] } })
  box.dispatchEvent(e)
}
const settle = () => new Promise(r => setTimeout(r, 0))

let stop = () => {}
afterEach(() => { stop(); document.body.innerHTML = '' })

function box() {
  const t = document.createElement('textarea')
  document.body.appendChild(t)
  return t
}

describe('a picture pasted in the Linux app’s window', () => {
  it('is read from the clipboard and pasted into the box it was pasted in, as a file', async () => {
    const pasted: { box: EventTarget; files: File[] }[] = []
    const read = vi.fn(async () => [item({ 'text/html': new Blob(['<img>']), 'image/png': png })])
    stop = installPastedPictures({ inWebKitGTK: () => true, read, paste: (b, files) => pasted.push({ box: b, files }) })
    const t = box()
    pasteIn(t)
    await settle()
    expect(read).toHaveBeenCalledTimes(1)
    expect(pasted).toHaveLength(1)
    expect(pasted[0].box).toBe(t)
    expect(pasted[0].files.map(f => [f.name, f.type, f.size])).toEqual([['pasted.png', 'image/png', 3]])
  })

  it('reads nothing for a paste with text or with files, nor outside WebKitGTK', async () => {
    const read = vi.fn(async () => [item({ 'image/png': png })])
    const paste = vi.fn()
    let shell = true
    stop = installPastedPictures({ inWebKitGTK: () => shell, read, paste })
    const t = box()
    pasteIn(t, { types: ['text/plain'] })
    pasteIn(t, { files: [new File(['png'], 'shot.png', { type: 'image/png' })], types: ['Files'] })
    shell = false
    pasteIn(t)
    await settle()
    expect(read).not.toHaveBeenCalled()
    expect(paste).not.toHaveBeenCalled()
  })

  it('pastes nothing where the clipboard holds no picture, is refused, or the box is gone', async () => {
    const paste = vi.fn()
    let read: () => Promise<readonly ClipboardItem[]> = async () => [item({ 'text/plain': new Blob(['x']) })]
    stop = installPastedPictures({ inWebKitGTK: () => true, read: () => read(), paste })
    const t = box()
    pasteIn(t)
    read = () => Promise.reject(new DOMException('no', 'NotAllowedError'))
    pasteIn(t)
    read = async () => [item({ 'image/png': png })]
    pasteIn(t)
    t.remove()
    await settle()
    expect(paste).not.toHaveBeenCalled()
  })

  it('reads a paste that brings HTML with no file and no text, as a picture copied in a browser does', async () => {
    const pasted: File[][] = []
    const read = vi.fn(async () => [item({ 'text/html': new Blob(['<img>']), 'image/png': png })])
    stop = installPastedPictures({ inWebKitGTK: () => true, read, paste: (_b, files) => pasted.push(files) })
    const t = box()
    pasteIn(t, { types: ['text/html'] })
    pasteIn(t, { types: ['text/html', 'text/plain'] })
    await settle()
    expect(read).toHaveBeenCalledTimes(1)
    expect(pasted.map(fs => fs.map(f => f.name))).toEqual([['pasted.png']])
  })

  it('pastes one picture, of a kind the boxes take, and nothing for another kind', async () => {
    const pasted: File[][] = []
    let read: () => Promise<readonly ClipboardItem[]> = async () => [
      item({ 'image/bmp': new Blob(['bmp'], { type: 'image/bmp' }) }),
      item({ 'image/jpeg': new Blob(['jpg'], { type: 'image/jpeg' }) }),
      item({ 'image/png': png }),
    ]
    stop = installPastedPictures({ inWebKitGTK: () => true, read: () => read(), paste: (_b, files) => pasted.push(files) })
    const t = box()
    pasteIn(t)
    await settle()
    read = async () => [item({ 'image/bmp': new Blob(['bmp'], { type: 'image/bmp' }), 'image/tiff': new Blob(['tif'], { type: 'image/tiff' }) })]
    pasteIn(t)
    await settle()
    expect(pasted.map(fs => fs.map(f => [f.name, f.type]))).toEqual([[['pasted.jpeg', 'image/jpeg']]])
  })

  it('pastes into the box the paste went to, where the focus moved while the clipboard was read', async () => {
    const pasted: EventTarget[] = []
    let answer = (_: readonly ClipboardItem[]) => {}
    stop = installPastedPictures({ inWebKitGTK: () => true, read: () => new Promise(r => { answer = r }), paste: b => pasted.push(b) })
    const t = box()
    const other = box()
    t.focus()
    pasteIn(t)
    other.focus()
    answer([item({ 'image/png': png })])
    await settle()
    expect(pasted).toEqual([t])
  })

  it('does not stop the paste\'s own way', async () => {
    stop = installPastedPictures({ inWebKitGTK: () => true, read: async () => [item({ 'image/png': png })], paste: () => {} })
    const t = box()
    const e = new Event('paste', { bubbles: true, cancelable: true })
    Object.defineProperty(e, 'clipboardData', { value: { files: [], types: ['text/html'] } })
    t.dispatchEvent(e)
    await settle()
    expect(e.defaultPrevented).toBe(false)
  })
})

describe('WebKitGTK on Linux', () => {
  it('is told from the user agents of other browsers', () => {
    expect(isWebKitGTK('Mozilla/5.0 (X11; Ubuntu; Linux x86_64) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Safari/605.1.15')).toBe(true)
    // the Linux app's window, whose shell adds its own name
    expect(isWebKitGTK('Mozilla/5.0 (X11; Ubuntu; Linux x86_64) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/60.5 Safari/605.1.15 wails.io/605.1.15')).toBe(true)
    expect(isWebKitGTK('Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/141.0.0.0 Safari/537.36')).toBe(false)
    expect(isWebKitGTK('Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0')).toBe(false)
    expect(isWebKitGTK('Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Safari/605.1.15')).toBe(false)
    expect(isWebKitGTK('Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/141.0.0.0 Safari/537.36 Edg/141.0.0.0')).toBe(false)
    expect(isWebKitGTK('Mozilla/5.0 (Linux; Android 14) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/141.0.0.0 Mobile Safari/537.36')).toBe(false)
  })
})
