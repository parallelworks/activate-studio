/**
 * What a person typed and did not send, and what they named, is theirs alone
 * on a browser several people use. ui's ChatInput keeps a box's unsent words
 * under aiChatDraft:<chat or new> (its chatDraft), and the Code page keeps
 * the session groups under one name for everyone, so whoever signed in next
 * on that browser found them in their own box and list. The messages held
 * on their way to piko are kept the same way, for order's sake: only their
 * own chat's view, which only its owner gets, ever reads them.
 *
 * The packages own those keys and are left as they are: what each key holds
 * is the signed-in person's. The page reads and writes each of them in a copy
 * of the person's own (studio.person:<id>:<key>), so a page as one person
 * never reads or writes another's, and a tab left open as someone who has
 * since signed out goes on writing under them, not under the one signed in
 * now. Before the page knows who is signed in (as it loads, until
 * /api/config answers), on a Studio of one, and for a visitor, each key is
 * read and written as itself, as before.
 *
 * - What a visitor typed goes into the next sign-in (it was typed there);
 *   what a signed-in person typed stays theirs, whether they signed out or
 *   their sign-in just ended.
 * - What was typed before a page knew who it was for is the person the
 *   browser was last found signed in as; where that was no one, or before
 *   this version (nothing recorded), it goes into the next sign-in.
 * - A tab whose person is no longer the one signed in on the browser (the
 *   sign-in changed in another tab, as the Studio answers this page) loads
 *   again, as the one signed in now.
 * - A person not seen on the browser for 30 days loses what was kept for them.
 */
import { whenSaved } from './unsaved'

/** Who the browser is signed in as, as the last page that loaded found:
 *  a person's id, or '' for no one (a Studio of one, or a visitor). */
const PERSON = 'studio.person'
/** When each person was last here, so what is kept for them can go. */
const SEEN = 'studio.person.seen'
/** How long what is kept for a person stays without them. */
const KEEP_MS = 30 * 24 * 60 * 60_000
const DRAFT = 'aiChatDraft:'
/** Keys of the person's own that are not drafts: the first messages a chat
 *  kept (startDraft.ts, which goes with the start screen's draft), the
 *  Code page's session groups (code/parts.tsx), and the messages waiting to
 *  go to piko (pwcode/session/heldSends.ts). */
const OWN = ['studioSentFromStart', 'studio.code.agentsSessionGroups:studio', 'studio.pwcode.held']

const isPersons = (key: string) => key.startsWith(DRAFT) || OWN.includes(key)

const prefix = (person: string) => `studio.person:${encodeURIComponent(person)}:`

/** The person this page is for; undefined until /api/config says. */
let here: string | undefined

const proto = typeof Storage === 'function' ? Storage.prototype : undefined
/** Storage's own methods, kept once: this module loaded again (a page's
 *  parts reloaded in development, or a test's) puts its own in their place. */
interface Own { getItem: Storage['getItem']; setItem: Storage['setItem']; removeItem: Storage['removeItem'] }
const ORIGINAL = Symbol.for('studio.storage.own')
const own: Own | undefined = proto
  ? ((proto as unknown as Record<symbol, Own>)[ORIGINAL] ??= { getItem: proto.getItem, setItem: proto.setItem, removeItem: proto.removeItem })
  : undefined
const get = own?.getItem
const set = own?.setItem
const del = own?.removeItem

function local(): Storage | null {
  try { return typeof window !== 'undefined' ? window.localStorage : null } catch { return null }
}
const raw = {
  get: (k: string): string | null => { const s = local(); try { return s && get ? get.call(s, k) : null } catch { return null } },
  /** Whether it is stored: not where the storage is full or off. */
  set: (k: string, v: string): boolean => { const s = local(); try { if (s && set) { set.call(s, k, v); return true } } catch { /* full or off */ } return false },
  del: (k: string): void => { const s = local(); try { if (s && del) del.call(s, k) } catch { /* off */ } },
}

/** Where a key of the person's is read and written on this page. */
function storedAs(key: string): string {
  return here ? prefix(here) + key : key
}

function install(): void {
  if (!proto || !get || !set || !del) return
  const mine = (s: Storage, key: unknown): key is string => typeof key === 'string' && s === local() && isPersons(key)
  proto.getItem = function (this: Storage, key: string) { return get.call(this, mine(this, key) ? storedAs(key) : key) }
  proto.setItem = function (this: Storage, key: string, value: string) { return set.call(this, mine(this, key) ? storedAs(key) : key, value) }
  proto.removeItem = function (this: Storage, key: string) { return del.call(this, mine(this, key) ? storedAs(key) : key) }
}

/** The keys held for a person, or, for no one, as themselves. */
function keysOf(person: string): string[] {
  const s = local()
  if (!s) return []
  const p = person ? prefix(person) : ''
  const out: string[] = []
  try {
    for (let i = 0; i < s.length; i++) {
      const k = s.key(i)
      if (k === null || !k.startsWith(p)) continue
      const key = k.slice(p.length)
      if (isPersons(key)) out.push(key)
    }
  } catch { /* off */ }
  return out
}

/** Moves what is stored as the keys themselves into the person's, where
 *  they have none. A draft (typed with no one signed in: a Studio of one at
 *  the same address, or a visitor) joins theirs instead, theirs first, a
 *  blank line between, or once where it is the same; where the two are
 *  over what a box keeps, or the storage takes no more, theirs stays alone
 *  and the other where it was. */
function carry(person: string): void {
  for (const key of keysOf('')) {
    const v = raw.get(key)
    if (v === null) continue
    const mine = raw.get(prefix(person) + key)
    if (mine === null) {
      if (!raw.set(prefix(person) + key, v)) continue
    } else if (key.startsWith(DRAFT)) {
      const theirs = draftText(mine), other = draftText(v)
      if (other.trim() && other !== theirs) {
        const both = theirs.trim() ? `${theirs}\n\n${other}` : other
        if (both.length > DRAFT_MOST) continue
        if (!raw.set(prefix(person) + key, JSON.stringify({ text: both, savedAt: Date.now() }))) continue
      }
    }
    raw.del(key)
  }
}

/** How long a draft ui's ChatInput keeps may be (its chatDraft). */
const DRAFT_MOST = 10_000

/** A stored draft's text: JSON with its text, or the bare text of older
 *  versions. */
function draftText(v: string): string {
  try {
    const d = JSON.parse(v) as { text?: unknown } | null
    if (d && typeof d === 'object' && typeof d.text === 'string') return d.text
  } catch { /* the bare text */ }
  return v
}

function readSeen(): Record<string, number> {
  try {
    const v = JSON.parse(raw.get(SEEN) ?? '{}') as unknown
    return v && typeof v === 'object' && !Array.isArray(v) ? v as Record<string, number> : {}
  } catch { return {} }
}

/** What is kept for one not seen for 30 days goes, and drafts older than
 *  that, which ui's own sweep does not find under the person's name. */
function sweep(now: number): void {
  const seen = readSeen()
  for (const [person, at] of Object.entries(seen)) {
    if (person === here || (typeof at === 'number' && now - at <= KEEP_MS)) {
      for (const key of keysOf(person)) {
        if (!key.startsWith(DRAFT)) continue
        try {
          const d = JSON.parse(raw.get(prefix(person) + key) ?? '') as { savedAt?: unknown }
          if (typeof d?.savedAt === 'number' && now - d.savedAt > KEEP_MS) raw.del(prefix(person) + key)
        } catch { /* the bare text of older versions: ui's sweep gave it an age before */ }
      }
      continue
    }
    for (const key of keysOf(person)) raw.del(prefix(person) + key)
    delete seen[person]
  }
  raw.set(SEEN, JSON.stringify(seen))
}

/** Tells what reads a key as it changes (ui's usePersistedState) that it now
 *  holds another value. */
function told(key: string): void {
  try { window.dispatchEvent(new StorageEvent('storage', { key, storageArea: local() })) } catch { /* old browser */ }
}

/** The person /api/config is for: the signed-in one's id, or '' for no one. */
export function personOf(cfg: { signIn?: boolean; signedOut?: boolean; user?: { id?: string } }): string {
  return cfg.signIn && !cfg.signedOut && cfg.user?.id ? cfg.user.id : ''
}

/** How the page loads again (a test puts its own). */
export const page = { reload: () => location.reload() }
let leaving = false
/** Loads the page again, as the one signed in now, once: where text in the
 *  Library is not saved, once it is saved or discarded, so a sign-in in
 *  another tab never takes it. */
function again(): void {
  if (leaving) return
  leaving = true
  whenSaved(() => page.reload())
}

/** Says who is signed in, as /api/config answers. The first answer settles
 *  whose this page is; a later one for someone else signed in loads the
 *  page again. One that says no one keeps the page as it is: what is typed
 *  there stays the person's, never no one's. */
export function signedInAs(person: string): void {
  if (here !== undefined) {
    if (person && person !== here) again()
    return
  }
  const recorded = raw.get(PERSON)
  // What is stored as the keys themselves was typed before a page knew who
  // it was for (/api/config slow, or not answered), or with no one signed
  // in, or before this version. Where the browser was last found signed in
  // as someone, it is theirs, whoever comes now, a visitor too. Only where
  // no one was, or nothing is recorded yet, does it go into this sign-in.
  const owner = recorded ? recorded : person
  if (owner) carry(owner)
  here = person
  if (recorded !== person) raw.set(PERSON, person)
  const seen = readSeen()
  if (owner && owner !== person) seen[owner] ??= Date.now()
  if (person) seen[person] = Date.now()
  raw.set(SEEN, JSON.stringify(seen))
  if (person) for (const key of OWN) told(key)
  sweep(Date.now())
}

/** The change another tab recorded that this page last asked about. */
let askedFor: string | null = null

/** Another tab recorded someone else: the Studio is asked who this page is
 *  for now, once for each change, and the page loads again only where it
 *  answers another person than this page's. A page of another Studio at the
 *  same address (or one of one person beside one with sign-in) records its
 *  own, and is no reason to load again. */
async function askWho(recorded: string): Promise<void> {
  if (recorded === askedFor) return
  askedFor = recorded
  try {
    const r = await fetch('/api/config', { cache: 'no-store' })
    if (!r.ok) return
    const person = personOf(await r.json() as Parameters<typeof personOf>[0])
    if (here !== undefined && person !== here) again()
  } catch { /* not answered: the page stays as it is */ }
}

/** The listener of this module loaded last, the only one heard. */
const LISTENER = Symbol.for('studio.person.listener')

if (typeof window !== 'undefined') {
  install()
  const w = window as unknown as Record<symbol, ((e: StorageEvent) => void) | undefined>
  if (w[LISTENER]) window.removeEventListener('storage', w[LISTENER])
  window.addEventListener('storage', w[LISTENER] = e => {
    if (here === undefined || e.storageArea !== local() || e.key === null) return
    // Signed in as someone else (or signed out) in another tab: this page is
    // no longer for the one it shows. What it holds is already theirs.
    if (e.key === PERSON) {
      if (e.newValue !== null && e.newValue !== here) void askWho(e.newValue)
      return
    }
    // The same person's other tab: told as the key itself, as before.
    if (here && e.key.startsWith(prefix(here)) && e.newValue !== e.oldValue) told(e.key.slice(prefix(here).length))
  })
}

/** The person this page is for, once /api/config has said. */
export function pagePerson(): string | undefined { return here }

/** Who the browser was last found signed in as, by any page; null before
 *  this version. */
export function recordedPerson(): string | null { return raw.get(PERSON) }
