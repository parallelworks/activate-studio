import { afterEach, describe, expect, it, vi } from 'vitest'
import { installPastedPictures } from '../src/clipboard'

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
    stop = installPastedPictures({ inShell: () => true, read, paste: (b, files) => pasted.push({ box: b, files }) })
    const t = box()
    pasteIn(t)
    await settle()
    expect(read).toHaveBeenCalledTimes(1)
    expect(pasted).toHaveLength(1)
    expect(pasted[0].box).toBe(t)
    expect(pasted[0].files.map(f => [f.name, f.type, f.size])).toEqual([['pasted.png', 'image/png', 3]])
  })

  it('reads nothing for a paste with text or with files, nor outside the app’s window', async () => {
    const read = vi.fn(async () => [item({ 'image/png': png })])
    const paste = vi.fn()
    let shell = true
    stop = installPastedPictures({ inShell: () => shell, read, paste })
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
    stop = installPastedPictures({ inShell: () => true, read: () => read(), paste })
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
})
