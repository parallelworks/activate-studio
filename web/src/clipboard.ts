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
  /** The window is the Linux or Windows app's (desktop/wails). */
  inShell?: () => boolean
  read?: () => Promise<readonly ClipboardItem[]>
  /** Pastes the files into the box, as a paste of them. */
  paste?: (box: EventTarget, files: File[]) => void
}

function pasteFiles(box: EventTarget, files: File[]): void {
  const data = new DataTransfer()
  for (const f of files) data.items.add(f)
  box.dispatchEvent(new ClipboardEvent('paste', { clipboardData: data, bubbles: true, cancelable: true }))
}

/**
 * A picture pasted in the Linux app's window. Its web view (WebKitGTK)
 * gives the page a paste of a picture with no file and no type, so a box
 * that takes pasted pictures took nothing; it does let the page read the
 * clipboard while the person's paste lasts. The pictures read there are
 * pasted into the same box as files, which it takes as any pasted picture.
 * A paste with text or files, and every paste outside the app's window,
 * goes as it did.
 */
export function installPastedPictures({
  inShell = () => '__studioShell' in window,
  read = () => (typeof navigator.clipboard?.read === 'function' ? navigator.clipboard.read() : Promise.resolve([])),
  paste = pasteFiles,
}: PastedPictures = {}): () => void {
  const onPaste = (e: Event) => {
    const data = (e as ClipboardEvent).clipboardData
    const box = e.target
    if (!data || data.files.length > 0 || data.types.length > 0 || !box || !inShell()) return
    let items: Promise<readonly ClipboardItem[]>
    try { items = read() } catch { return }
    void items.then(async got => {
      const files: File[] = []
      for (const item of got) {
        const type = item.types.find(t => t.startsWith('image/'))
        if (type) files.push(new File([await item.getType(type)], `pasted.${type.slice('image/'.length)}`, { type }))
      }
      if (files.length > 0 && (!(box instanceof Node) || box.isConnected)) paste(box, files)
    }).catch(() => {})
  }
  document.addEventListener('paste', onPaste, true)
  return () => document.removeEventListener('paste', onPaste, true)
}
