/**
 * Copy buttons work where the async clipboard is refused. Every copy
 * button (the package's useCopy, the chat's code blocks, the Studio's own)
 * calls navigator.clipboard.writeText, which a browser refuses in a frame
 * not granted clipboard-write (the Studio opened inside the ACTIVATE page
 * is one) and which does not exist on plain http. When it is refused, the
 * text is copied the older way, from a hidden textarea with
 * document.execCommand('copy'), which a click in a frame may still do.
 */
export function copyWithTextarea(text: string): boolean {
  const ta = document.createElement('textarea')
  ta.value = text
  ta.setAttribute('readonly', '')
  ta.style.cssText = 'position:fixed;top:0;left:0;width:1px;height:1px;opacity:0;pointer-events:none'
  const active = document.activeElement as HTMLElement | null
  document.body.appendChild(ta)
  ta.select()
  ta.setSelectionRange(0, text.length)
  let ok = false
  try { ok = document.execCommand('copy') } catch { ok = false }
  ta.remove()
  active?.focus?.({ preventScroll: true })
  return ok
}

export function installClipboardFallback(): void {
  const nav = navigator as Navigator & { clipboard?: Clipboard }
  const original = nav.clipboard?.writeText?.bind(nav.clipboard)
  const writeText = async (text: string): Promise<void> => {
    if (original) {
      try { await original(text); return } catch (e) {
        if (copyWithTextarea(text)) return
        throw e
      }
    }
    if (!copyWithTextarea(text)) throw new DOMException('Copy was refused', 'NotAllowedError')
  }
  try {
    if (nav.clipboard) Object.defineProperty(nav.clipboard, 'writeText', { value: writeText, configurable: true })
    else Object.defineProperty(nav, 'clipboard', { value: { writeText }, configurable: true })
  } catch { /* a locked-down navigator keeps its own behavior */ }
}

interface PastedPictures {
  /** The page runs in WebKitGTK on Linux (the Linux app's window). */
  inWebKitGTK?: () => boolean
  read?: () => Promise<readonly ClipboardItem[]>
  /** Pastes the files into the box, as a paste of them. */
  paste?: (box: EventTarget, files: File[]) => void
}

/** The pictures a pasted one may be: those the message boxes take. */
export const PASTED_PICTURE_TYPES = ['image/png', 'image/jpeg', 'image/gif', 'image/webp']

/** Whether ua is WebKitGTK's on Linux: not Chromium's, Firefox's or Safari's. */
export function isWebKitGTK(ua: string): boolean {
  return /\bLinux\b/.test(ua) && /AppleWebKit\//.test(ua) && !/(Chrome|Chromium|CriOS|Edg|OPR)\//.test(ua) && !/Android/.test(ua)
}

function pasteFiles(box: EventTarget, files: File[]): void {
  const data = new DataTransfer()
  for (const f of files) data.items.add(f)
  box.dispatchEvent(new ClipboardEvent('paste', { clipboardData: data, bubbles: true, cancelable: true }))
}

/**
 * A picture pasted in the Linux app's window. Its web view (WebKitGTK)
 * gives the page a paste of a picture with no file: a screenshot comes
 * with no type at all, a picture copied in a browser with its HTML alone.
 * So a box that takes pasted pictures took nothing; the web view does let
 * the page read the clipboard while the person's paste lasts. One picture
 * read there, of a kind the boxes take, is pasted into the box the paste
 * went to as a file, which it takes as any pasted picture, with its own
 * limits. A paste with text or files goes as it did, and so does every
 * paste outside WebKitGTK; nothing of the paste's own way is stopped, and
 * a clipboard with no such picture, or a read refused, changes nothing.
 */
export function installPastedPictures({
  inWebKitGTK = () => isWebKitGTK(navigator.userAgent),
  read = () => (typeof navigator.clipboard?.read === 'function' ? navigator.clipboard.read() : Promise.resolve([])),
  paste = pasteFiles,
}: PastedPictures = {}): () => void {
  const onPaste = (e: Event) => {
    const data = (e as ClipboardEvent).clipboardData
    const box = e.target
    if (!data || !box || data.files.length > 0) return
    const types = Array.from(data.types ?? [])
    if (types.includes('Files') || types.includes('text/plain') || !inWebKitGTK()) return
    let items: Promise<readonly ClipboardItem[]>
    try { items = read() } catch { return }
    void items.then(async got => {
      for (const item of got) {
        const type = item.types.find(t => PASTED_PICTURE_TYPES.includes(t))
        if (!type) continue
        const file = new File([await item.getType(type)], `pasted.${type.slice('image/'.length)}`, { type })
        if (!(box instanceof Node) || box.isConnected) paste(box, [file])
        return
      }
    }).catch(() => {})
  }
  document.addEventListener('paste', onPaste, true)
  return () => document.removeEventListener('paste', onPaste, true)
}
