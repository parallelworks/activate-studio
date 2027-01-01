// crypto.randomUUID is given only to a secure context: https, or an address
// on this computer. A Studio opened at a plain http address of another
// computer has none, and the chat package names each message it sends with
// it, so a message sent there was lost with nothing on screen. The Code
// page names its groups with it too. crypto.getRandomValues is given to
// every page: installRandomUUID puts a version 4 UUID made from it where the
// browser gives none, and leaves the browser's own where it does.

export function installRandomUUID(c: Crypto | undefined = globalThis.crypto): void {
  if (!c || typeof c.randomUUID === 'function' || typeof c.getRandomValues !== 'function') return
  const randomUUID = (): `${string}-${string}-${string}-${string}-${string}` => {
    const b = c.getRandomValues(new Uint8Array(16))
    b[6] = (b[6] & 0x0f) | 0x40 // version 4
    b[8] = (b[8] & 0x3f) | 0x80 // RFC 4122 variant
    const h = Array.from(b, x => x.toString(16).padStart(2, '0')).join('')
    return `${h.slice(0, 8)}-${h.slice(8, 12)}-${h.slice(12, 16)}-${h.slice(16, 20)}-${h.slice(20)}`
  }
  try {
    Object.defineProperty(c, 'randomUUID', { value: randomUUID, configurable: true, writable: true })
  } catch {
    // A crypto that takes no new property: the page goes on as it was.
  }
}
