import crypto from 'node:crypto'
import fs from 'node:fs'
import path from 'node:path'
import { authEnabled } from './auth.js'
import { INDEX_BASE } from './config.js'

/**
 * Per-user model credentials, keyed by the platform-verified JWT subject.
 *
 * Trust model, stated plainly: a key pasted into this app is available to
 * the server process and therefore to the deployment operator. Encryption
 * at rest protects the vault file against casual reads and backups, not
 * against whoever runs the server. The platform's delegated-credential
 * flow is the eventual replacement; this is the bridge.
 *
 * Storage discipline:
 *  - vault and its encryption secret live beside the index (never in the
 *    repository; the index directory is gitignored), both written 0600.
 *  - key material never leaves the server: status APIs expose only the
 *    last four characters and timestamps.
 *  - keys are never logged and never included in error messages.
 *  - "session only" keys are held in memory with a TTL and are never
 *    written to disk at all.
 *
 * A Studio with sign-in off has one user (SINGLE_OWNER). Its key is kept
 * in the vault, encrypted: there is no identity to seal a browser cookie
 * to, and the app restarts with the computer, so a key held in memory
 * would be lost each time.
 */

/** Env-only kill switch (deliberately not a runtime setting: a security
 *  posture should not be flippable from the UI). With it set, this module
 *  refuses to store or resolve personal keys at all. */
export function personalKeysDisabled(): boolean {
  return process.env.DISABLE_PERSONAL_KEYS === '1'
}

const VAULT_FILE = path.join(INDEX_BASE, 'user-credentials.json')
const SECRET_FILE = path.join(INDEX_BASE, '.credentials-secret')
const SESSION_TTL_MS = 12 * 3600 * 1000

/**
 * What an endpoint needs beyond its base URL and key, for portals that
 * differ from the OpenAI shape: the protocol, the header the key goes in,
 * headers of their own, model names for an endpoint that lists none, and a
 * query string every request carries. Kept with the key and protected the
 * same way, since a header value can be a secret too: encrypted at rest,
 * sealed in the cookie, and never sent to the browser or logged. The
 * browser sees endpointSummary(), which names headers without values.
 */
export type EndpointAuth = 'bearer' | 'api-key' | 'x-api-key' | 'none'
export interface EndpointOptions {
  /** The header the key is sent in; Authorization: Bearer when absent. */
  auth?: EndpointAuth
  headers?: { name: string; value: string }[]
  models?: string[]
  /** Without the leading '?'. */
  query?: string
  /** Anthropic's Messages API; OpenAI chat completions when absent. */
  protocol?: 'anthropic'
}
export type EndpointProtocol = 'openai' | 'anthropic'
export interface EndpointSummary { auth: EndpointAuth; headers: string[]; models: string[]; query: string; protocol: EndpointProtocol }

const AUTHS: EndpointAuth[] = ['bearer', 'api-key', 'x-api-key', 'none']
/** The header each choice sends the key in. */
const AUTH_HEADER: Record<EndpointAuth, string | null> = { bearer: 'authorization', 'api-key': 'api-key', 'x-api-key': 'x-api-key', none: null }
/** Set by the Studio itself, or by the transport, on every request. */
const RESERVED_HEADERS = new Set(['host', 'content-type', 'content-length', 'connection', 'transfer-encoding', 'accept-encoding', 'x-allocation'])
const TOKEN = /^[!#$%&'*+.^_`|~0-9A-Za-z-]+$/

/** A base URL as it is stored and compared: trimmed, no trailing slash. */
export const normalizeBaseUrl = (url: string | null | undefined): string | null =>
  String(url ?? '').trim().replace(/\/+$/, '') || null

/**
 * The options as sent from the form, checked. A header sent with no value
 * keeps the value stored under the same name, so a secret need not be typed
 * again to change something else; with nothing stored it is an error. All
 * defaults is null. Messages name the field, for a 400.
 */
export function normalizeEndpointOptions(raw: unknown, stored?: EndpointOptions | null): EndpointOptions | null {
  if (raw === null || raw === undefined) return null
  if (typeof raw !== 'object' || Array.isArray(raw)) throw new Error('endpoint options must be an object')
  const r = raw as { auth?: unknown; headers?: unknown; models?: unknown; query?: unknown; protocol?: unknown }
  const auth = (r.auth === undefined || r.auth === null || r.auth === '' ? 'bearer' : String(r.auth)) as EndpointAuth
  if (!AUTHS.includes(auth)) throw new Error(`unknown key header "${String(r.auth)}"`)

  const headers: { name: string; value: string }[] = []
  const rows = r.headers === undefined || r.headers === null ? [] : r.headers
  if (!Array.isArray(rows)) throw new Error('headers must be a list')
  if (rows.length > 20) throw new Error('at most 20 extra headers')
  for (const row of rows) {
    const name = String((row as { name?: unknown })?.name ?? '').trim()
    const given = (row as { value?: unknown })?.value
    let value = given === undefined || given === null ? '' : String(given).trim()
    if (!name && !value) continue
    if (!name || name.length > 100 || !TOKEN.test(name)) throw new Error(`"${name.slice(0, 100)}" is not a valid header name`)
    const lower = name.toLowerCase()
    if (RESERVED_HEADERS.has(lower)) throw new Error(`the Studio sets ${name} itself`)
    if (AUTH_HEADER[auth] === lower) throw new Error(`the key is already sent as ${name}; choose None as the key header to set ${name} yourself`)
    if (headers.some(h => h.name.toLowerCase() === lower)) throw new Error(`${name} is listed twice`)
    if (!value) value = stored?.headers?.find(h => h.name.toLowerCase() === lower)?.value ?? ''
    if (!value) throw new Error(`header ${name} needs a value`)
    if (value.length > 4096 || /[\r\n\0]/.test(value)) throw new Error(`the value of ${name} is not a valid header value`)
    headers.push({ name, value })
  }

  const list = r.models === undefined || r.models === null ? [] : Array.isArray(r.models) ? r.models : String(r.models).split(/[\n,]/)
  const models = [...new Set(list.map(m => String(m ?? '').trim()).filter(Boolean))]
  if (models.length > 100) throw new Error('at most 100 model names')
  if (models.some(m => m.length > 200 || /\s/.test(m))) throw new Error('a model name is one word, at most 200 characters')

  const query = String(r.query ?? '').trim().replace(/^\?+/, '')
  if (query.length > 2000 || /[\s#]/.test(query)) throw new Error('the query string has spaces or a #, or is too long')

  const protocol = r.protocol === undefined || r.protocol === null || r.protocol === '' ? 'openai' : String(r.protocol)
  if (protocol !== 'openai' && protocol !== 'anthropic') throw new Error(`unknown protocol "${String(r.protocol)}"`)

  if (auth === 'bearer' && !headers.length && !models.length && !query && protocol === 'openai') return null
  return { ...(auth !== 'bearer' ? { auth } : {}), ...(headers.length ? { headers } : {}), ...(models.length ? { models } : {}), ...(query ? { query } : {}), ...(protocol === 'anthropic' ? { protocol } : {}) }
}

/** What the browser may see of the options: header names, never values. */
export function endpointSummary(o: EndpointOptions | null | undefined): EndpointSummary | null {
  if (!o) return null
  return { auth: o.auth ?? 'bearer', headers: (o.headers ?? []).map(h => h.name), models: o.models ?? [], query: o.query ?? '', protocol: o.protocol ?? 'openai' }
}

interface VaultEntry { blob: string; last4: string; addedAt: string; kind?: 'api-key' | 'token'; expiresAt?: string | null; baseUrl?: string | null; sharedBy?: string; sharedBySub?: string; /** EndpointOptions, encrypted like the key. */ opts?: string }

/** Reserved vault subject holding a key a user has promoted for everyone.
 *  A platform subject is a uuid, so it cannot collide, and setUserKey
 *  refuses it outright. */
const SHARED_SUB = '__shared__'

/** The one user of a Studio with sign-in off, as userLibraries names them. */
export const SINGLE_OWNER = 'single'
const onDisk = (sub: string) => sub === SINGLE_OWNER && !authEnabled()

/** A JWT-shaped credential is a short-term token; surface its expiry so
 *  the UI can say when it dies instead of failing mysteriously. */
function inspect(key: string): { kind: 'api-key' | 'token'; expiresAt: string | null } {
  const parts = key.split('.')
  if (parts.length === 3) {
    try {
      const payload = JSON.parse(Buffer.from(parts[1].replace(/-/g, '+').replace(/_/g, '/'), 'base64').toString('utf8'))
      const exp = typeof payload.exp === 'number' ? new Date(payload.exp * 1000).toISOString() : null
      return { kind: 'token', expiresAt: exp }
    } catch { /* not a JWT after all */ }
  }
  return { kind: 'api-key', expiresAt: null }
}

let secretCache: Buffer | null = null

function secret(): Buffer {
  if (secretCache) return secretCache
  try {
    const raw = fs.readFileSync(SECRET_FILE)
    if (raw.length === 32) { secretCache = raw; return raw }
  } catch { /* generate below */ }
  const fresh = crypto.randomBytes(32)
  fs.writeFileSync(SECRET_FILE, fresh, { mode: 0o600 })
  secretCache = fresh
  return fresh
}

function encrypt(plain: string): string {
  const iv = crypto.randomBytes(12)
  const cipher = crypto.createCipheriv('aes-256-gcm', secret(), iv)
  const data = Buffer.concat([cipher.update(plain, 'utf8'), cipher.final()])
  return `v1:${iv.toString('base64')}:${cipher.getAuthTag().toString('base64')}:${data.toString('base64')}`
}

function decrypt(blob: string): string | null {
  try {
    const [v, iv, tag, data] = blob.split(':')
    if (v !== 'v1') return null
    const decipher = crypto.createDecipheriv('aes-256-gcm', secret(), Buffer.from(iv, 'base64'))
    decipher.setAuthTag(Buffer.from(tag, 'base64'))
    return Buffer.concat([decipher.update(Buffer.from(data, 'base64')), decipher.final()]).toString('utf8')
  } catch {
    return null
  }
}

function loadVault(): Record<string, VaultEntry> {
  try { return JSON.parse(fs.readFileSync(VAULT_FILE, 'utf8')) } catch { return {} }
}

function saveVault(v: Record<string, VaultEntry>): void {
  fs.writeFileSync(VAULT_FILE, JSON.stringify(v, null, 1), { mode: 0o600 })
}

const sessionKeys = new Map<string, { key: string; expiresAt: number; addedAt: string; last4: string; kind: 'api-key' | 'token'; credExpiresAt: string | null; baseUrl: string | null; endpoint: EndpointOptions | null }>()

function liveSession(sub: string) {
  const s = sessionKeys.get(sub)
  if (!s) return null
  if (Date.now() > s.expiresAt) { sessionKeys.delete(sub); return null }
  return s
}

function openOptions(blob: string | undefined): EndpointOptions | null {
  if (!blob) return null
  const plain = decrypt(blob)
  if (!plain) return null
  try { return JSON.parse(plain) as EndpointOptions } catch { return null }
}

/** `endpoint` applies only with a base URL: a platform key has none. */
export function setUserKey(sub: string, key: string, persist: boolean, baseUrl?: string | null, endpoint?: EndpointOptions | null): void {
  if (personalKeysDisabled()) throw new Error('personal keys are disabled on this deployment')
  if (sub === SHARED_SUB) throw new Error('reserved subject')
  const trimmed = key.trim()
  if (!trimmed || trimmed.length > 8192) throw new Error('invalid key')
  const url = normalizeBaseUrl(baseUrl)
  if (url) {
    try { new URL(url) } catch { throw new Error('invalid provider base URL') }
    if (!/^https?:\/\//.test(url)) throw new Error('provider base URL must be http(s)')
  }
  const opts = url ? normalizeEndpointOptions(endpoint ?? null) : null
  // Base64-padded tokens end in '=' and a suffix of 'NA==' identifies
  // nothing; the last characters before the padding do.
  const last4 = trimmed.replace(/=+$/, '').slice(-4)
  const addedAt = new Date().toISOString()
  const { kind, expiresAt } = inspect(trimmed)
  if (onDisk(sub)) {
    const vault = loadVault()
    vault[sub] = { blob: encrypt(trimmed), last4, addedAt, kind, expiresAt, baseUrl: url, ...(opts ? { opts: encrypt(JSON.stringify(opts)) } : {}) }
    saveVault(vault)
    return
  }
  // Personal keys live in memory only; the browser's sealed cookie is the
  // durable copy (persist governs whether the route sets it). The vault
  // file now holds nothing but the deployment shared key, and any personal
  // entry from before this change is scrubbed.
  void persist
  sessionKeys.set(sub, { key: trimmed, expiresAt: Date.now() + SESSION_TTL_MS, addedAt, last4, kind, credExpiresAt: expiresAt, baseUrl: url, endpoint: opts })
  const vault = loadVault()
  if (vault[sub]) { delete vault[sub]; saveVault(vault) }
}

/** One-time scrub: personal entries predating browser-held keys leave the
 *  vault so nothing personal stays at rest. The shared key remains. */
export function scrubPersonalVaultEntries(): number {
  const vault = loadVault()
  const doomed = Object.keys(vault).filter(k => k !== SHARED_SUB && !onDisk(k))
  if (!doomed.length) return 0
  for (const k of doomed) delete vault[k]
  saveVault(vault)
  return doomed.length
}

export function clearUserKey(sub: string): void {
  sessionKeys.delete(sub)
  const vault = loadVault()
  if (vault[sub]) { delete vault[sub]; saveVault(vault) }
}

/**
 * A key one user promotes for everyone else on the deployment.
 *
 * The case this answers: a deployment with no credential of its own, where
 * one person has a key and wants the app usable by the group without each
 * of them pasting one. It stands in for the deployment credential, so every
 * request that would otherwise have none runs as the sharer, and their
 * usage and quota carry the whole deployment. The UI says so plainly.
 *
 * A key bound to a custom provider is refused: the deployment-credential
 * paths call the configured gateway, so such a key would work in some
 * places and not others.
 */
export function shareUserKey(sub: string, sharedBy: string): void {
  const cred = resolveUserCred(sub)
  if (!cred) throw new Error('add your own key first, then share it')
  if (cred.baseUrl) throw new Error('a key bound to a custom provider cannot be shared; the deployment credential always calls this deployment\'s gateway')
  const status = getUserKeyStatus(sub)
  const vault = loadVault()
  vault[SHARED_SUB] = {
    blob: encrypt(cred.key),
    last4: status.last4 ?? cred.key.replace(/=+$/, '').slice(-4),
    addedAt: new Date().toISOString(),
    kind: status.kind ?? 'api-key',
    expiresAt: status.credExpiresAt ?? null,
    baseUrl: null,
    sharedBy,
    sharedBySub: sub,
  }
  saveVault(vault)
}

export function clearSharedKey(): void {
  const vault = loadVault()
  if (vault[SHARED_SUB]) { delete vault[SHARED_SUB]; saveVault(vault) }
}

export interface SharedKeyStatus {
  active: boolean
  last4?: string
  sharedBy?: string
  sharedAt?: string
  kind?: 'api-key' | 'token'
  credExpiresAt?: string | null
  credExpired?: boolean
  /** True when the promoted key is the caller's own. */
  mine?: boolean
}

export function getSharedKeyStatus(sub?: string | null): SharedKeyStatus {
  const entry = loadVault()[SHARED_SUB]
  if (!entry) return { active: false }
  return {
    active: true,
    last4: entry.last4,
    sharedBy: entry.sharedBy,
    sharedAt: entry.addedAt,
    kind: entry.kind ?? 'api-key',
    credExpiresAt: entry.expiresAt ?? null,
    credExpired: expired(entry.expiresAt),
    mine: !!sub && entry.sharedBySub === sub,
  }
}

/** The promoted key, if one is active and still valid. */
export function resolveSharedKey(): string | null {
  const entry = loadVault()[SHARED_SUB]
  if (!entry || expired(entry.expiresAt)) return null
  return decrypt(entry.blob)
}

export interface UserKeyStatus {
  mode: 'stored' | 'session' | 'none'
  last4?: string
  addedAt?: string
  sessionExpiresAt?: string
  kind?: 'api-key' | 'token'
  credExpiresAt?: string | null
  credExpired?: boolean
  baseUrl?: string | null
  /** An endpoint's options, header values left out. */
  endpoint?: EndpointSummary | null
}

function expired(iso: string | null | undefined): boolean {
  return !!iso && Date.parse(iso) < Date.now()
}

export function getUserKeyStatus(sub: string): UserKeyStatus {
  if (onDisk(sub)) {
    const e = loadVault()[sub]
    if (!e) return { mode: 'none' }
    return {
      mode: 'stored', last4: e.last4, addedAt: e.addedAt, kind: e.kind ?? 'api-key',
      credExpiresAt: e.expiresAt ?? null, credExpired: expired(e.expiresAt), baseUrl: e.baseUrl ?? null,
      endpoint: endpointSummary(openOptions(e.opts)),
    }
  }
  const s = liveSession(sub)
  if (s) {
    return {
      mode: 'session', last4: s.last4, addedAt: s.addedAt,
      sessionExpiresAt: new Date(s.expiresAt).toISOString(),
      kind: s.kind, credExpiresAt: s.credExpiresAt, credExpired: expired(s.credExpiresAt),
      baseUrl: s.baseUrl, endpoint: endpointSummary(s.endpoint),
    }
  }
  return { mode: 'none' }
}

/** The caller's own key when they have one; null means use the
 *  deployment credential (current shared-session default). With sign-in
 *  off, a request without a user is the one user's. `endpoint` is present
 *  only for an endpoint saved with options. */
export interface UserCred { key: string; baseUrl: string | null; endpoint?: EndpointOptions }

export function resolveUserCred(sub: string | null | undefined): UserCred | null {
  if (!sub && !authEnabled()) sub = SINGLE_OWNER
  if (!sub || sub === SHARED_SUB || personalKeysDisabled()) return null
  if (onDisk(sub)) {
    const e = loadVault()[sub]
    const key = e && !expired(e.expiresAt) ? decrypt(e.blob) : null
    const endpoint = key && e.baseUrl ? openOptions(e.opts) : null
    return key ? { key, baseUrl: e.baseUrl ?? null, ...(endpoint ? { endpoint } : {}) } : null
  }
  const s = liveSession(sub)
  if (s) return expired(s.credExpiresAt) ? null : { key: s.key, baseUrl: s.baseUrl, ...(s.endpoint ? { endpoint: s.endpoint } : {}) }
  return null
}

export function resolveUserKey(sub: string | null | undefined): string | null {
  return resolveUserCred(sub)?.key ?? null
}

/**
 * Browser-held personal keys. The sealed value is the key and provider URL
 * encrypted with the server secret, split across numbered cookies to stay
 * under the per-cookie size limit. The browser is the only place the key
 * rests; the server holds it in memory with a TTL and rehydrates from the
 * cookie on request, so nothing personal is written to disk and the raw
 * key never appears in a header.
 */
export const KEY_COOKIE = 'ade_mk'
/** The CHIPS-partitioned twin of KEY_COOKIE. The two are written together
 *  and either one is enough; see keyCookieJar for why both exist. */
export const KEY_COOKIE_P = 'ade_mkp'
const COOKIE_CHUNK = 3800

export function sealKeyCookie(sub: string): string[] | null {
  const s = liveSession(sub)
  if (!s) return null
  // The subject is sealed in with the key. A browser holds one cookie jar
  // for the host no matter who is signed in, so without this the cookie is
  // a bearer token for whoever presents it: signing in as a second user in
  // the same browser handed them the first user's key.
  const blob = encrypt(JSON.stringify({ s: sub, k: s.key, u: s.baseUrl ?? null, ...(s.endpoint ? { o: s.endpoint } : {}) }))
  const chunks: string[] = []
  for (let i = 0; i < blob.length; i += COOKIE_CHUNK) chunks.push(blob.slice(i, i + COOKIE_CHUNK))
  return chunks
}

export function hydrateFromCookie(sub: string, cookieHeader: string | undefined): void {
  if (!sub || !cookieHeader || personalKeysDisabled()) return
  if (liveSession(sub)) return
  const jar = new Map<string, string>()
  for (const part of cookieHeader.split(';')) {
    const eq = part.indexOf('=')
    if (eq > 0) jar.set(part.slice(0, eq).trim(), part.slice(eq + 1).trim())
  }
  const assemble = (name: string): string => {
    let blob = ''
    for (let i = 0; ; i++) {
      const c = jar.get(`${name}${i}`)
      if (!c) break
      blob += c
    }
    return blob
  }
  // Whichever form the browser offered. Only one arrives in most contexts,
  // and when both do they carry the same sealed value.
  for (const blob of [assemble(KEY_COOKIE), assemble(KEY_COOKIE_P)]) {
    if (!blob) continue
    try {
      const opened = decrypt(blob)
      if (!opened) continue
      const { s: owner, k, u, o } = JSON.parse(opened) as { s?: string; k?: string; u?: string | null; o?: EndpointOptions }
      // Only the subject the key was sealed for may open it. A cookie from
      // an older build carries no subject, so it cannot be attributed to
      // anyone and is refused rather than guessed at; that costs one
      // re-entry and closes the leak.
      if (owner !== sub) continue
      if (typeof k === 'string' && k.trim()) { setUserKey(sub, k, false, u ?? null, o ?? null); return }
    } catch { /* stale cookie sealed under a rotated secret: try the other */ }
  }
}

/**
 * TRANSITIONAL: the key the Go server in front holds for sub, as it sends
 * it on each request it passes here (x-studio-model-key, sealed as the key
 * cookie is). "-" is no key: the memory copy is dropped, so a key cleared
 * in Go stops working here too. Anything else that does not open for sub
 * is ignored. Goes away when the last route that reads keys is in Go.
 */
export function mirrorFromGo(sub: string, header: string | string[] | undefined): void {
  if (!sub || typeof header !== 'string' || !header || personalKeysDisabled()) return
  if (header === '-') { sessionKeys.delete(sub); return }
  try {
    const opened = decrypt(header)
    if (!opened) return
    const { s: owner, k, u, o } = JSON.parse(opened) as { s?: string; k?: string; u?: string | null; o?: EndpointOptions }
    if (owner !== sub || typeof k !== 'string' || !k.trim()) return
    const s = liveSession(sub)
    if (s && s.key === k && (s.baseUrl ?? null) === (u ?? null) && JSON.stringify(s.endpoint ?? null) === JSON.stringify(o ?? null)) return
    setUserKey(sub, k, false, u ?? null, o ?? null)
  } catch { /* sealed under another secret: nothing to mirror */ }
}
