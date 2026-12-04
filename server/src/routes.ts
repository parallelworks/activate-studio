import crypto from 'node:crypto'
import { getLibrary, requireWritable, listLibraries, publicLibrary, settingsLibrary, addLibrary, removeLibrary, probeAll, PRIMARY_ID } from './libraries.js'
import { ALL, scopeLibraries, scopeWithOmitted, searchScope } from './libraryScope.js'
import { meaningPhrase, refineOf, validateText } from './refine.js'
import type { FastifyInstance } from 'fastify'
import { execFile } from 'node:child_process'
import path from 'node:path'
import fs, { createReadStream } from 'node:fs'
import fsp from 'node:fs/promises'
import { EXCLUDE_DIRS, GATEWAY_BASE, GUFI_INDEX, INDEX_BASE, KB_ROOT, PROJECT_ROOT, PW_CLI, gufiAvailable, gufiInstalled, indexerEnv } from './config.js'
import { KbError, extractPath, hiddenName, listDir, moveCacheEntry, readFileContent, resolveKb } from './kb.js'
import { indexSettings, isIndexDepth, isMeaningLevel, saveIndexSettings } from './indexSettings.js'
import { CONVERTIBLE, mimeFor, officeToPdf, OfficePreviewUnavailable, pdfPageCount, pdfPagePng, pdfPreviewPaths, previewPdfFor, removePdfPreview } from './preview.js'
import { blendHits, corpusStats, invalidateDbList, searchFts, searchNames, searchVector, wantsSemantic } from './gufi.js'
import { invalidateContext } from './chat/context.js'
import { incrementalIndexDir, indexRootDb, reindexForFile, requestSweep } from './indexing.js'
import { indexRoutes } from './indexRoutes.js'
import { copyPaths, movePaths, reindexRoots, renamePath } from './move.js'
import { suggestLabels } from './labeling.js'
import { resolveUserCred } from './credentials.js'
import { ensureFreshAccess } from './access.js'
import { listModels } from './chat/gateway.js'
import { getJob, startJob } from './jobs.js'
import { buildInfo } from './version.js'
import { annotateHits, readTagsBatch } from './tags.js'
import { annotateLibraryHits, libraryLabelMaps } from './libraryLabels.js'
import { officeMedia, officeOutline } from './officePreview.js'
import { gatewayKey } from './chat/gateway.js'
import { convertToDynamicForm, dumpYaml, getAllDeps, getStepLabel, workflowHasUserInputs } from '@parallelworks/workflow-parser'
import { parse as parseYaml } from 'yaml'
import { validateWorkflowDoc } from './workflowSchema.js'
import { modelCachePath, removeModelCache } from './model.js'
import { effectiveSettings } from './settings.js'
import { curatedNames, platformAvailable } from './workflowsTab.js'
import { authEnabled, authHeaderName } from './auth.js'
import { remoteDownload, remoteFile, remoteTree } from './userLibraries.js'
import { downloadOriginal, openOriginal } from './originals.js'
import { localBuildOffered, requestLibrarySync } from './libraryBuild.js'
import { traced } from './gufiTrace.js'

/** A brand image may be given as a URL instead of a path on the resource,
 *  which is easier for a deployment whose branding lives on a web server
 *  and needs no file staged next to the corpus. */
function isUrl(v: string | undefined): v is string {
  return !!v && /^https?:\/\//i.test(v)
}

function faviconFile(): string | null {
  for (const p of [process.env.APP_FAVICON, effectiveSettings().iconUrl || undefined, process.env.APP_ICON]) {
    if (p && !isUrl(p) && fs.existsSync(p)) return p
  }
  return null
}

/**
 * Brand images are always served from our own endpoint, never linked
 * directly. A platform URL (a blob, say) needs a credential the browser
 * cannot send from this origin, so the server fetches it instead and hands
 * the bytes back; a staged file is streamed the same way. Cached briefly so
 * the page does not refetch it on every load.
 */
const remoteIcon = new Map<string, { body: Buffer; type: string; at: number }>()
const REMOTE_ICON_TTL = 10 * 60_000

async function fetchRemoteIcon(url: string): Promise<{ body: Buffer; type: string } | null> {
  const hit = remoteIcon.get(url)
  if (hit && Date.now() - hit.at < REMOTE_ICON_TTL) return hit
  const attempt = async (auth: boolean) => {
    const key = auth ? gatewayKey() : ''
    if (auth && !key) return null
    const res = await fetch(url, {
      headers: auth ? { Authorization: `Bearer ${key}` } : undefined,
      signal: AbortSignal.timeout(15_000),
    })
    if (!res.ok) return null
    return {
      body: Buffer.from(await res.arrayBuffer()),
      type: res.headers.get('content-type') ?? 'image/png',
    }
  }
  // Public images need no credential; a platform blob answers 401 without
  // one, so fall back to the deployment's.
  const got = await attempt(false).catch(() => null) ?? await attempt(true).catch(() => null)
  if (got) remoteIcon.set(url, { ...got, at: Date.now() })
  return got
}

/** The URL the browser should load for a brand image: our own endpoint
 *  whenever one is configured, or nothing. */
/** The image configured for a theme: the dark variant when one is set and
 *  dark is asked for, otherwise the ordinary one. A deployment whose mark is
 *  dark ink needs a second file to stay visible on a dark background. */
function configuredIcon(dark: boolean): string | undefined {
  const s = effectiveSettings()
  if (dark) return (s.iconUrlDark || process.env.APP_ICON_DARK) || s.iconUrl || process.env.APP_ICON
  return s.iconUrl || process.env.APP_ICON
}

export function brandUrl(kind: 'icon' | 'favicon', dark = false): string | null {
  const configured = kind === 'favicon' && process.env.APP_FAVICON && !dark
    ? process.env.APP_FAVICON
    : configuredIcon(dark)
  if (!configured || (!isUrl(configured) && !fs.existsSync(configured))) return null
  // Browsers keep these for an hour, so the address carries a version: a
  // different image, or the same file replaced, is a different URL and is
  // fetched at once instead of after the cached copy expires.
  let stamp = configured
  if (!isUrl(configured)) { try { stamp += `:${fs.statSync(configured).mtimeMs}` } catch { /* existence checked above */ } }
  const v = crypto.createHash('sha1').update(stamp).digest('hex').slice(0, 10)
  return `${kind === 'icon' ? '/api/brand-icon' : '/api/favicon'}?${dark ? 'variant=dark&' : ''}v=${v}`
}

/** A brand image is an image and nothing else: an SVG opened on its own
 *  runs no script and loads nothing. */
function imageOnly(reply: { header: (k: string, v: string) => unknown }): void {
  reply.header('Content-Security-Policy', "default-src 'none'; style-src 'unsafe-inline'; img-src data:; sandbox")
  reply.header('X-Content-Type-Options', 'nosniff')
}

export interface WebManifestIcon { src: string; type: string; sizes: string; purpose?: string }

/** Pixel size of a PNG, or "any" for SVG and anything unreadable. Browsers
 *  pick an icon by its declared size, so a PNG brand icon is declared at
 *  the size it is. */
export function imageSizes(body: Buffer, type: string): string {
  if (/svg/.test(type)) return 'any'
  if (body.length > 24 && body.readUInt32BE(0) === 0x89504e47) return `${body.readUInt32BE(16)}x${body.readUInt32BE(20)}`
  return 'any'
}

/**
 * A deployment's own image as the manifest lists it, or null when an
 * installed app cannot have it and has the Studio's mark: not square, under
 * Chrome's smallest (144 pixels), or of a size not read here (only PNG is;
 * the Go server reads JPEG, GIF and WebP too). src is relative to the
 * manifest, so it holds under a path.
 */
export function installIcon(src: string, body: Buffer, type: string): WebManifestIcon | null {
  const sizes = imageSizes(body, type)
  const [w, h] = sizes.split('x').map(Number)
  return w === h && w >= 144 ? { src: src.replace(/^\//, ''), type, sizes } : null
}

/** One of the Studio's own icon files as the manifest names it: relative to
 *  the manifest, and with the file's hash, since a browser that installed
 *  the Studio looks at an icon again only when its address changes. */
function markSrc(file: string): string {
  try {
    const body = fs.readFileSync(path.join(PROJECT_ROOT, 'web', 'dist', file))
    return `${file}?v=${crypto.createHash('sha1').update(body).digest('hex').slice(0, 10)}`
  } catch { return file }
}

/**
 * The web app manifest. No `id`: an id resolves against the origin rather
 * than the manifest's folder, so on a Studio mounted under a path it would
 * take the host's identity; without one the start URL is the identity.
 * With an icon of the deployment's own (installIcon) the Studio's mark is
 * not listed: browsers take the largest icon, and on a Mac and on Android the
 * maskable one, whatever comes first.
 */
/** The cookie holding the page ground the person last saw, as six hex
 *  digits; the page sets it (web/src/theme.ts) and the manifest reads it. */
export const GROUND_COOKIE = 'ade_ground'

/** The request's ground cookie as "#rrggbb", or null. */
export function groundOf(cookieHeader: string | undefined): string | null {
  for (const part of String(cookieHeader ?? '').split(';')) {
    const eq = part.indexOf('=')
    if (eq < 0 || part.slice(0, eq).trim() !== GROUND_COOKIE) continue
    const v = part.slice(eq + 1).trim()
    return /^[0-9a-f]{6}$/i.test(v) ? '#' + v.toLowerCase() : null
  }
  return null
}

export function webManifest(o: { name: string; dark: boolean; brand: WebManifestIcon | null; banner?: string | null; ground?: string | null; src?: (file: string) => string }): Record<string, unknown> {
  // The splash an installed app shows before the page paints takes the
  // ground the person last saw, so a person on the light theme of a dark
  // deployment does not open on a dark screen; without it, the
  // deployment's default theme's.
  const bg = o.ground && /^#[0-9a-f]{6}$/i.test(o.ground) ? o.ground.toLowerCase() : o.dark ? '#1f1f1e' : '#f8f8f6'
  // With a classification banner, the title bar takes the banner's color so
  // the two read as one strip from the first frame of an installed launch.
  const bar = o.banner && /^#[0-9a-f]{6}$/i.test(o.banner) ? o.banner : bg
  const name = o.name || 'Studio'
  const src = o.src ?? markSrc
  return {
    name,
    short_name: name.length > 12 ? name.split(/\s+/).pop()!.slice(0, 12) : name,
    start_url: './',
    scope: './',
    display: 'standalone',
    // With a banner, the installed app can give its title bar to the
    // banner: the window controls overlay (turned on from the chevron in
    // the title bar, and remembered) lets the page draw there, and the
    // banner fills it, so the marking and the window controls share one
    // strip. Without a banner there is nothing to put there.
    ...(bar !== bg ? { display_override: ['window-controls-overlay'] } : {}),
    background_color: bg,
    theme_color: bar,
    icons: o.brand ? [o.brand] : [
      { src: src('icon-192.png'), sizes: '192x192', type: 'image/png', purpose: 'any' },
      { src: src('icon-512.png'), sizes: '512x512', type: 'image/png', purpose: 'any' },
      { src: src('icon-maskable-512.png'), sizes: '512x512', type: 'image/png', purpose: 'maskable' },
    ],
  }
}

/** Sanitizing error handler for the WHOLE app: KbError text is deliberate
 *  and passes through; schema-validation messages are safe; anything else
 *  can carry exec detail (spawned binary paths, child stderr, command
 *  lines) and is returned as a generic message with a reference id that
 *  the server log holds the detail under. Register at the app level in
 *  main.ts: a Fastify error handler set inside one plugin does not cover
 *  routes registered by the others.
 */
export function sanitizedErrorHandler(app: FastifyInstance) {
  return (err: unknown, _req: unknown, reply: { status: (n: number) => { send: (b: unknown) => unknown } }) => {
    if (err instanceof KbError) return reply.status(err.status).send({ error: err.message })
    if ((err as { validation?: unknown })?.validation) {
      return reply.status(400).send({ error: err instanceof Error ? err.message : 'invalid request' })
    }
    const errorId = Math.random().toString(36).slice(2, 10)
    app.log.error({ err, errorId }, 'unhandled route error')
    return reply.status(500).send({ error: `internal error (ref ${errorId})` })
  }
}

export async function kbRoutes(app: FastifyInstance): Promise<void> {
  // Which library a request means. The primary when unnamed, so every
  // existing client keeps its behavior; a name resolves to a mounted
  // library or a 404.
  const libOf = (req: { query?: unknown; body?: unknown }) => {
    const q = (req.query ?? {}) as { library?: string }
    const b = (req.body ?? {}) as { library?: string }
    return getLibrary(q.library ?? b.library, effectiveSettings().kbLabel, (req as { user?: { id?: string } }).user?.id ?? null)
  }
  // Files are only reachable when the library has a source root on this host.
  const sourceOf = (req: { query?: unknown; body?: unknown }) => {
    const lib = libOf(req)
    if (!lib.sourceRoot) throw new KbError(409, `${lib.label} has no files on this host; it can be searched and described but not opened`)
    return lib.sourceRoot
  }

  app.get('/healthz', async () => ({ ok: true, gufi: gufiAvailable() }))

  // Identity introspection: whether THIS request carried a valid platform
  // token, and what it said. The footer shows it so a viewer can confirm
  // the platform is forwarding X-PW-User-Token and verification passes.
  app.get('/api/whoami', async req => {
    const u = req.user
    return {
      authEnabled: authEnabled(),
      header: authHeaderName(),
      verified: !!u,
      user: u ? { id: u.id, username: u.username, name: u.name } : null,
      token: u
        ? {
            issuer: (u.claims.iss as string) ?? null,
            audience: u.claims.aud ?? null,
            issuedAt: typeof u.claims.iat === 'number' ? new Date(u.claims.iat * 1000).toISOString() : null,
            expiresAt: typeof u.claims.exp === 'number' ? new Date(u.claims.exp * 1000).toISOString() : null,
          }
        : null,
      // The viewer's own token payload, so showing all of it is fine.
      claims: u ? u.claims : null,
    }
  })

  // Deployment-specific presentation values live in the environment (or the
  // gitignored .env the deploy script sources), never in the repo.
  app.get('/api/config', async req => {
    const eff = effectiveSettings()
    // A platform-verified identity (JWT) wins over the static env identity.
    const user = req.user
      ? { id: req.user.id, username: req.user.username, name: req.user.name }
      : {
          id: process.env.APP_USER_ID ?? 'user',
          username: process.env.APP_USERNAME ?? 'user',
          name: process.env.APP_USER_NAME || undefined,
        }
    return {
      appName: eff.appName,
      iconUrl: brandUrl('icon'),
      iconUrlDark: brandUrl('icon', true),
      faviconUrl: brandUrl('favicon'),
      faviconUrlDark: brandUrl('favicon', true),
      kbLabel: eff.kbLabel,
      theme: eff.theme,
      accent: eff.accent,
      surface: eff.surface,
      navWidth: eff.navWidth,
      suggestedPrompts: eff.suggestedPrompts,
      bannerText: eff.bannerText,
      bannerColor: eff.bannerColor,
      bannerWhenEmbedded: eff.bannerWhenEmbedded,
      // Feature previews a deployment has switched on; the client shows
      // their controls only when the flag and its configuration are both present.
      features: { voice: { enabled: !!eff.voiceEnabled && !!eff.voiceUrl, url: eff.voiceUrl || '' } },
      libraries: listLibraries(eff.kbLabel, req.user?.id ?? null).map(publicLibrary),
      sections: eff.sections.length ? eff.sections : undefined,
      // Off hides Chat, Agents and the footer's model line.
      aiEnabled: eff.aiEnabled,
      // A platform credential is what the Workflows tab needs; without one
      // (a Studio off ACTIVATE) the tab is not offered.
      platform: platformAvailable(req.user?.id),
      workflowCount: curatedNames().length,
      user,
    }
  })

  // Which build is serving. Deliberately its own route and free of auth
  // concerns: checking that a deploy landed should be one curl, and it
  // discloses nothing a user of the app cannot already see.
  app.get('/api/version', async () => buildInfo())

  // Help content: markdown from docs/HELP.md, overridable per deployment
  // via HELP_FILE, with {appName} and {kbLabel} substituted.
  app.get('/api/help', async (_req, reply) => {
    const file = process.env.HELP_FILE ?? path.join(PROJECT_ROOT, 'docs', 'HELP.md')
    let md = ''
    try { md = await fsp.readFile(file, 'utf8') } catch { md = 'No help content configured.' }
    const eff = effectiveSettings()
    md = md
      .replaceAll('{appName}', eff.appName)
      .replaceAll('{kbLabel}', eff.kbLabel)
    return reply.type('text/markdown; charset=utf-8').send(md)
  })

  // Deployment brand icon (APP_ICON env points at an image file).
  app.get('/api/brand-icon', async (req, reply) => {
    const icon = configuredIcon(String((req.query as { variant?: string }).variant ?? '') === 'dark')
    if (isUrl(icon)) {
      const got = await fetchRemoteIcon(icon)
      if (!got) throw new KbError(502, 'could not load the configured brand image')
      imageOnly(reply)
      reply.header('Content-Type', got.type)
      reply.header('Cache-Control', 'public, max-age=600')
      return reply.send(got.body)
    }
    if (!icon || !fs.existsSync(icon)) throw new KbError(404, 'no brand icon configured')
    imageOnly(reply)
    reply.header('Content-Type', mimeFor(icon))
    reply.header('Cache-Control', 'public, max-age=3600')
    return reply.send(createReadStream(icon))
  })

  // Deployment favicon: APP_FAVICON, falling back to the brand icon.
  app.get('/api/favicon', async (req, reply) => {
    const wantDark = String((req.query as { variant?: string }).variant ?? '') === 'dark'
    const configured = (!wantDark && process.env.APP_FAVICON) || configuredIcon(wantDark)
    if (isUrl(configured)) {
      const got = await fetchRemoteIcon(configured)
      if (!got) throw new KbError(502, 'could not load the configured favicon')
      imageOnly(reply)
      reply.header('Content-Type', got.type)
      reply.header('Cache-Control', 'public, max-age=600')
      return reply.send(got.body)
    }
    const icon = configured && fs.existsSync(configured) ? configured : faviconFile()
    if (!icon) throw new KbError(404, 'no favicon configured')
    imageOnly(reply)
    reply.header('Content-Type', mimeFor(icon))
    reply.header('Cache-Control', 'public, max-age=3600')
    return reply.send(createReadStream(icon))
  })

  // The installable-app manifest, built per deployment so each installs
  // under its own name and icon. Never cached: a rename or a new icon has
  // to reach the next install.
  app.get('/manifest.webmanifest', async (req, reply) => {
    const eff = effectiveSettings()
    let brand: WebManifestIcon | null = null
    const configured = configuredIcon(false)
    if (configured) {
      const got = isUrl(configured)
        ? await fetchRemoteIcon(configured).catch(() => null)
        : fs.existsSync(configured) ? { body: fs.readFileSync(configured), type: mimeFor(configured) } : null
      const url = brandUrl('icon')
      if (got && url) brand = installIcon(url, got.body, got.type)
    }
    reply.header('Cache-Control', 'no-store, must-revalidate')
    const banner = eff.bannerText?.trim() ? (eff.bannerColor || '#24612e') : null
    return reply.type('application/manifest+json').send(webManifest({ name: eff.appName, dark: eff.theme === 'dark', brand, banner, ground: groundOf(req.headers.cookie) }))
  })

  // The combined tree, library=all: one top-level folder per library the
  // viewer can read, named by its id, with that library's own tree below.
  // A path in it is "<library id>/<path in that library>".
  const allLibs = (req: { user?: { id?: string } }) => scopeLibraries(ALL, req.user?.id ?? null, effectiveSettings().kbLabel)
  const inAll = (req: { query?: unknown }) => String(((req.query ?? {}) as { library?: string }).library ?? '').toLowerCase() === ALL
  const splitAll = (req: { user?: { id?: string } }, rel: string) => {
    const [id, ...rest] = String(rel).replace(/^\/+/, '').split('/')
    const lib = allLibs(req).find(l => l.id === id)
    if (!lib) throw new KbError(404, `no library named ${id}`)
    return { lib, sub: rest.join('/') }
  }

  // The labels the Studio keeps for a library other than the main one, on
  // a listing of it (libraryLabels.ts).
  const withKeptLabels = <E extends { path: string }>(id: string, entries: E[]): (E & { tags?: string[] })[] => {
    const { fileTags } = libraryLabelMaps(id)
    if (!fileTags.size) return entries
    return entries.map(e => (fileTags.get(e.path)?.length ? { ...e, tags: fileTags.get(e.path) } : e))
  }

  // A listing of folders on this computer, with each entry's own labels
  // straight from the filesystem xattrs (one getfattr per listing), so a
  // just-applied label shows without waiting on the index, and for a library
  // other than the main one the labels the Studio keeps for it. With one
  // library selected and with All libraries alike.
  const withLocalLabels = async <E extends { path: string }>(lib: { id: string; primary?: boolean }, root: string, entries: E[]): Promise<(E & { tags?: string[] })[]> => {
    const out = entries as (E & { tags?: string[] })[]
    const tagged = await readTagsBatch(entries.map(e => resolveKb(e.path, root))).catch(() => new Map<string, string[]>())
    for (const e of out) {
      const t = tagged.get(resolveKb(e.path, root))
      if (t?.length) e.tags = t
    }
    if (!lib.primary) {
      const { fileTags } = libraryLabelMaps(lib.id)
      for (const e of out) {
        const kept = fileTags.get(e.path)
        if (kept?.length) e.tags = [...new Set([...(e.tags ?? []), ...kept])]
      }
    }
    return out
  }

  app.get('/api/kb/tree', async req => {
    const { path: rel = '', hidden } = req.query as { path?: string; hidden?: string }
    const showHidden = hidden === '1'
    // A cluster's listing comes from its index, which holds dot entries too.
    const remote = async (root: string, sub: string) =>
      (await remoteTree(root, sub)).filter(e => showHidden || !hiddenName(e.name))
    if (inAll(req)) {
      if (!rel.replace(/^\/+|\/+$/g, '')) {
        return { path: '', entries: allLibs(req).map(l => ({ name: l.site ? `${l.label} (on ${l.site})` : l.label, path: l.id, type: 'dir', size: 0, mtime: 0, kind: 'dir' })) }
      }
      const { lib, sub } = splitAll(req, rel)
      const labeled = lib.site
        ? withKeptLabels(lib.id, await remote(lib.indexRoot, sub))
        : lib.sourceRoot ? await withLocalLabels(lib, lib.sourceRoot, await listDir(sub, lib.sourceRoot, showHidden)) : []
      return { path: rel, entries: labeled.map(e => ({ ...e, path: `${lib.id}/${e.path}` })) }
    }
    // A user's library on a cluster lists from its index there.
    const lib = libOf(req)
    if (lib.site) return { path: rel, entries: withKeptLabels(lib.id, await remote(lib.indexRoot, rel)) }
    const root = sourceOf(req)
    return { path: rel, entries: await withLocalLabels(lib, root, await listDir(rel, root, showHidden)) }
  })

  // A library's file for the viewer, from its own location and, when the
  // library names another host for reading originals, from there when that
  // cannot give it (originals.ts).
  const throughHost = (lib: { readThrough?: unknown }) => !!lib.readThrough
  app.get('/api/kb/file', async req => {
    const { path: rel = '' } = req.query as { path?: string }
    const viewerId = (req as { user?: { id?: string } }).user?.id ?? null
    if (inAll(req)) {
      const { lib, sub } = splitAll(req, rel)
      if (throughHost(lib)) return { ...(await openOriginal(lib, sub, { viewerId })).file, path: rel }
      if (lib.site) return { ...(await remoteFile(lib.indexRoot, sub)), path: rel }
      if (!lib.sourceRoot) throw new KbError(409, `${lib.label} has no files on this host; it can be searched and described but not opened`)
      return { ...(await readFileContent(sub, lib.sourceRoot, lib.cacheRoot ?? undefined)), path: rel }
    }
    const lib = libOf(req)
    if (throughHost(lib)) return openOriginal(lib, rel, { viewerId }).then(o => o.file)
    if (lib.site) return remoteFile(lib.indexRoot, rel)
    return readFileContent(rel, sourceOf(req), lib.cacheRoot ?? undefined)
  })

  app.get('/api/kb/download', async (req, reply) => {
    const { path: rel = '' } = req.query as { path?: string }
    const viewerId = (req as { user?: { id?: string } }).user?.id ?? null
    const remote = inAll(req) ? splitAll(req, rel) : (() => { const l = libOf(req); return l.site || throughHost(l) ? { lib: l, sub: rel } : null })()
    if (remote && (remote.lib.site || throughHost(remote.lib))) {
      const f = throughHost(remote.lib) ? await downloadOriginal(remote.lib, remote.sub, { viewerId }) : await remoteDownload(remote.lib.indexRoot, remote.sub)
      reply.header('Content-Type', mimeFor(f.name))
      reply.header('Content-Disposition', `attachment; filename="${f.name.replace(/"/g, '')}"`)
      return reply.send(f.body)
    }
    if (inAll(req)) {
      const { lib, sub } = splitAll(req, rel)
      if (!lib.sourceRoot) throw new KbError(409, `${lib.label} has no files on this host`)
      const abs = resolveKb(sub, lib.sourceRoot)
      reply.header('Content-Type', mimeFor(abs))
      reply.header('Content-Disposition', `attachment; filename="${path.basename(abs)}"`)
      return reply.send(createReadStream(abs))
    }
    const abs = resolveKb(rel, sourceOf(req))
    reply.header('Content-Type', mimeFor(abs))
    reply.header('Content-Disposition', `attachment; filename="${path.basename(abs)}"`)
    return reply.send(createReadStream(abs))
  })

  // Inline serving of the actual file (images in <img>, PDFs in <iframe>).
  app.get('/api/kb/raw', async (req, reply) => {
    const { path: rel = '' } = req.query as { path?: string }
    const abs = resolveKb(rel, sourceOf(req))
    reply.header('Content-Type', mimeFor(abs))
    reply.header('Content-Disposition', 'inline')
    return reply.send(createReadStream(abs))
  })

  // Office documents rendered as PDF for the Original preview tab.
  // Corpus HTML rendered under a hard sandbox: inline scripts and styles
  // run, nothing loads over the network and the page has no origin
  // privileges, which is what makes model-authored interactive pages
  // (parametric viewers and the like) safe to display.
  app.get('/api/kb/html', async (req, reply) => {
    const { path: rel = '' } = req.query as { path?: string }
    const abs = resolveKb(rel, sourceOf(req))
    if (!/\.html?$/i.test(abs)) throw new KbError(415, 'not an html file')
    reply.header('Content-Type', 'text/html; charset=utf-8')
    reply.header('Content-Security-Policy', "sandbox allow-scripts; default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data:")
    return reply.send(createReadStream(abs))
  })

  app.get('/api/kb/pdf', async (req, reply) => {
    const { path: rel = '' } = req.query as { path?: string }
    const abs = resolveKb(rel, sourceOf(req))
    if (!CONVERTIBLE.has(path.extname(abs).toLowerCase())) {
      throw new KbError(415, 'no PDF preview for this file type')
    }
    let pdf: string
    try {
      pdf = await officeToPdf(abs, rel)
    } catch (e) {
      // 415 rather than 500: the file is fine, this host cannot render it.
      // The viewer offers the extracted text instead.
      if (e instanceof OfficePreviewUnavailable) throw new KbError(415, e.message)
      throw e
    }
    reply.header('Content-Type', 'application/pdf')
    reply.header('Content-Disposition', 'inline')
    return reply.send(createReadStream(pdf))
  })

  // Bulk removal: unlink every file first, then re-index each touched
  // subtree once, so deleting fifty files costs a handful of reindexes.
  app.post('/api/kb/delete', async req => {
    requireWritable(libOf(req))
    const body = req.body as { paths?: string[]; async?: boolean }
    const paths = (body.paths ?? []).slice(0, 500)
    if (!paths.length) throw new KbError(400, 'paths required')
    if (body.async) {
      return startJob('delete', paths.length, async h => {
        const r = await deletePaths(paths, (done, current) => h.progress({ phase: 'deleting', done, current }))
        h.progress({ phase: 'indexing', done: paths.length, current: '' })
        return { deleted: r.deleted, skipped: r.skipped, indexMs: await reindexDeleted(r) }
      })
    }
    const r = await deletePaths(paths)
    return { deleted: r.deleted, skipped: r.skipped, indexMs: await reindexDeleted(r) }
  })

  async function deletePaths(paths: string[], onProgress?: (done: number, current: string) => void) {
    const deleted: string[] = []
    const skipped: { path: string; reason: string }[] = []
    const roots = new Set<string>()
    let rootDb = false
    for (const [i, rel] of paths.entries()) {
      const cleaned = rel.replace(/^\/+|\/+$/g, '')
      onProgress?.(i, cleaned)
      try {
        for (const part of cleaned.split('/')) {
          if (EXCLUDE_DIRS.has(part) || part.startsWith('.')) throw new KbError(400, 'protected path')
        }
        const abs = resolveKb(cleaned)
        const st = await fsp.stat(abs)
        if (!st.isFile()) throw new KbError(400, 'directories are not deletable here')
        await fsp.rm(abs)
        await fsp.rm(extractPath(cleaned), { force: true }).catch(() => {})
        await removePdfPreview(cleaned)
        await removeModelCache(cleaned)
        deleted.push(cleaned)
        if (cleaned.includes('/')) roots.add(cleaned.split('/')[0])
        else rootDb = true
      } catch (err) {
        skipped.push({ path: cleaned, reason: err instanceof KbError ? err.message : 'not found' })
      }
    }
    return { deleted, skipped, roots, rootDb }
  }

  async function reindexDeleted({ roots, rootDb }: { roots: Set<string>; rootDb: boolean }): Promise<number> {
    let indexMs = 0
    for (const root of roots) indexMs += (await incrementalIndexDir(root)).ms
    if (rootDb) indexMs += (await indexRootDb()).ms
    return indexMs
  }

  // Propose labels for material that has none. Nothing is applied here;
  // the reviewer decides, and applying runs through the ordinary tag path.
  app.post('/api/kb/label-suggestions', async req => {
    const body = req.body as { dir?: string; limit?: number; includeLabelled?: boolean; model?: string }
    const eff = effectiveSettings()
    if (!eff.aiEnabled) throw new KbError(409, 'AI features are off in this Studio, so labels are not suggested.')
    const cred = resolveUserCred(req.user?.id)
    let model = String(body.model ?? '') || eff.ragDefaultModel
    if (!model) {
      // No default set: use the first model the caller's credential can
      // reach, so labelling works without configuring anything.
      const wire = await listModels(cred?.key, cred?.baseUrl, cred?.endpoint).catch(() => null) as { data?: { id: string }[]; models?: { id: string }[] } | null
      const first = (wire?.data ?? wire?.models ?? []).map(m => m?.id).filter(Boolean)[0]
      if (!first) throw new KbError(400, 'No model is available to this deployment for labelling. Add your model credential in Settings, Model access.')
      model = first
    }
    try {
      return await suggestLabels({
        dir: body.dir ?? '',
        limit: body.limit,
        includeLabelled: body.includeLabelled,
        model,
        key: cred?.key ?? null,
        baseUrl: cred?.baseUrl ?? null,
        endpoint: cred?.endpoint ?? null,
      })
    } catch (e) {
      const detail = String((e as Error).message ?? e)
      throw new KbError(502, cred
        ? `The model refused the request (${detail.slice(0, 160)}). Try a different model on the RAG endpoint settings page.`
        : `No personal model credential is loaded, and the deployment credential was refused (${detail.slice(0, 160)}). Add your key in Settings, Model access.`)
    }
  })

  // Every directory in the corpus, for choosing a move destination.
  app.get('/api/kb/dirs', async () => {
    const out: string[] = []
    const walk = async (rel: string, depth: number): Promise<void> => {
      if (depth > 8) return
      let entries
      try { entries = await fsp.readdir(resolveKb(rel), { withFileTypes: true }) } catch { return }
      for (const e of entries.sort((a, b) => a.name.localeCompare(b.name))) {
        if (!e.isDirectory() || e.name.startsWith('.') || EXCLUDE_DIRS.has(e.name)) continue
        const child = rel ? `${rel}/${e.name}` : e.name
        out.push(child)
        if (out.length > 2000) return
        await walk(child, depth + 1)
      }
    }
    await walk('', 0)
    return { dirs: out }
  })

  // Move files and directories inside the corpus, so the tree can be
  // reorganised without going back to a shell. Both ends are re-indexed:
  // material that moved is not new, but the index records where it lives.
  app.post('/api/kb/move', async req => {
    requireWritable(libOf(req))
    const body = req.body as { paths?: string[]; dest?: string; async?: boolean }
    if (body.async) {
      const paths = (body.paths ?? []).slice(0, 500)
      return startJob('move', paths.length, async h => {
        const r = await movePaths(paths, String(body.dest ?? ''), (done, current) => {
          h.progress({ phase: 'moving', done, current })
        })
        h.progress({ phase: 'indexing', done: paths.length, current: '' })
        r.indexMs = await reindexRoots(r.roots, r.rootDb)
        return r
      })
    }
    const paths = (body.paths ?? []).slice(0, 500)
    const r = await movePaths(paths, String(body.dest ?? ''))
    const indexMs = await reindexRoots(r.roots, r.rootDb)
    return { moved: r.moved, skipped: r.skipped, indexMs }
  })

  // Copy files and directories into another directory.
  app.post('/api/kb/copy', async req => {
    requireWritable(libOf(req))
    const body = req.body as { paths?: string[]; dest?: string; async?: boolean }
    const paths = (body.paths ?? []).slice(0, 500)
    if (body.async) {
      return startJob('move', paths.length, async h => {
        const r = await copyPaths(paths, String(body.dest ?? ''), (done, current) => h.progress({ phase: 'copying', done, current }))
        h.progress({ phase: 'indexing', done: paths.length, current: '' })
        r.indexMs = await reindexRoots(r.roots, r.rootDb)
        return r
      })
    }
    const r = await copyPaths(paths, String(body.dest ?? ''))
    const indexMs = await reindexRoots(r.roots, r.rootDb)
    return { copied: r.moved, skipped: r.skipped, indexMs }
  })

  // Rename a file or directory in place.
  app.post('/api/kb/rename', async req => {
    requireWritable(libOf(req))
    const body = req.body as { path?: string; name?: string }
    const r = await renamePath(String(body.path ?? ''), String(body.name ?? ''))
    const indexMs = await reindexRoots(r.roots, r.rootDb)
    return { renamed: r.moved[0] ?? null, indexMs }
  })

  // Remove a file from the knowledge base and from the index.
  // Recursive directory delete: the tree's context menu offers it with an
  // explicit confirm. Removes the subtree, its caches, and its index slice;
  // the next sweep reconciles whatever this misses.
  app.delete('/api/kb/dir', async req => {
    requireWritable(libOf(req))
    const { path: rel = '', async: inBackground } = req.query as { path?: string; async?: string }
    const cleaned = rel.replace(/^\/+|\/+$/g, '')
    if (!cleaned) throw new KbError(400, 'refusing to delete the knowledge base root')
    for (const part of cleaned.split('/')) {
      if (EXCLUDE_DIRS.has(part) || part.startsWith('.')) throw new KbError(400, 'path not deletable')
    }
    const abs = resolveKb(cleaned)
    const st = await fsp.stat(abs).catch(() => null)
    if (!st) throw new KbError(404, 'not found')
    if (!st.isDirectory()) throw new KbError(400, 'not a directory; use the file delete')
    const remove = async () => {
      await fsp.rm(abs, { recursive: true })
      for (const cache of ['extract', 'pdf-preview', 'pdf-pages', 'model-cache']) {
        await fsp.rm(path.join(INDEX_BASE, cache, cleaned), { recursive: true, force: true }).catch(() => {})
      }
      await fsp.rm(path.join(GUFI_INDEX, cleaned), { recursive: true, force: true }).catch(() => {})
      invalidateDbList()
      invalidateContext()
    }
    if (inBackground === '1') {
      return startJob('delete', 1, async h => {
        h.progress({ phase: 'deleting', current: cleaned })
        await remove()
        return { deleted: [cleaned], skipped: [] }
      })
    }
    await remove()
    return { deleted: cleaned }
  })

  app.delete('/api/kb/file', async req => {
    let { path: rel = '' } = req.query as { path?: string }
    // With All libraries selected an earlier client sent the combined
    // tree's path (<library id>/<path>) with library=all; take it apart.
    if (inAll(req)) {
      const { lib, sub } = splitAll(req, rel)
      requireWritable(lib)
      rel = sub
    } else {
      requireWritable(libOf(req))
    }
    if (!rel) throw new KbError(400, 'path required')
    for (const part of rel.split('/')) {
      if (EXCLUDE_DIRS.has(part) || part.startsWith('.')) throw new KbError(400, 'path not deletable')
    }
    const abs = resolveKb(rel)
    const st = await fsp.stat(abs).catch(() => null)
    if (!st) throw new KbError(404, 'not found')
    if (!st.isFile()) throw new KbError(400, 'only files can be deleted')
    await fsp.rm(abs)
    await fsp.rm(extractPath(rel), { force: true }).catch(() => {})
    await removePdfPreview(rel)
    await removeModelCache(rel)
    const { ms } = await reindexForFile(rel)
    return { deleted: rel, indexMs: ms }
  })

  // One library's statistics, or with library=all the total over every
  // library the viewer can read, with each library's own line.
  app.get('/api/kb/stats', async req => {
    const want = (req.query as { library?: string }).library
    const viewer = (req as { user?: { id?: string } }).user?.id ?? null
    if (String(want ?? '').toLowerCase() !== ALL) return corpusStats(libOf(req).indexRoot)
    const libs = scopeLibraries(ALL, viewer, effectiveSettings().kbLabel)
    const each = await Promise.all(libs.map(l => corpusStats(l.indexRoot).then(st => ({ l, st }), (e: Error) => ({ l, err: String(e.message ?? e).slice(0, 200) }))))
    const byExt = new Map<string, { count: number; bytes: number }>()
    let files = 0, dirs = 0, totalBytes = 0
    for (const e of each) {
      if (!('st' in e) || !e.st.available) continue
      files += e.st.files ?? 0; dirs += e.st.dirs ?? 0; totalBytes += e.st.totalBytes ?? 0
      for (const x of e.st.byExt ?? []) { const c = byExt.get(x.ext) ?? { count: 0, bytes: 0 }; c.count += x.count; c.bytes += x.bytes; byExt.set(x.ext, c) }
    }
    return {
      available: each.some(e => 'st' in e && e.st.available), files, dirs, totalBytes,
      byExt: [...byExt].map(([ext, v]) => ({ ext, ...v })).sort((a, b) => b.count - a.count).slice(0, 25),
      libraries: each.map(e => ({ id: e.l.id, label: e.l.label, site: e.l.site ?? null, writable: e.l.writable,
        ...('st' in e ? { files: e.st.files ?? 0, dirs: e.st.dirs ?? 0, totalBytes: e.st.totalBytes ?? 0, available: e.st.available } : { available: false, error: e.err }) })),
    }
  })

  // Search one library, several (library=a,b or library repeated), or with
  // library=all every library the viewer can read; each hit says which
  // library it is in. q is the single search box; name, text and match a
  // refined search (refine.ts), which takes their place when given.
  app.get('/api/search', async req => {
    const { q = '', limit = '50', library, name, text, match } = req.query as { q?: string; limit?: string; library?: string | string[]; name?: string; text?: string; match?: string }
    const refine = refineOf({ name, text, match })
    if (!q.trim() && !refine) return { hits: [] }
    if (refine) await validateText(refine.text)
    const n = Math.min(Number(limit) || 50, 1000)
    const viewer = (req as { user?: { id?: string } }).user?.id ?? null
    const scope = scopeWithOmitted(library, viewer, effectiveSettings().kbLabel)
    const libs = scope.libs
    // Each library's own state (the main folder not indexed yet, say) is
    // named in omitted; only GUFI missing here stops a search of this computer.
    if (!gufiInstalled() && libs.every(l => !l.site)) return { hits: [], error: 'GUFI is not installed here' }
    const slow: string[] = []
    // omitted: every library in scope left out, or searched in part, and why.
    const omitted = scope.omitted
    const semantic = refine ? !!refine.text && wantsSemantic(meaningPhrase(refine.text)) : wantsSemantic(q)
    const { result: hits, commands } = await traced('search', () => searchScope(libs, refine ? '' : q, n, { semantic, slow, omitted, refine }))
    // The main library's labels are on its files and in its index; the
    // other libraries' are kept by the Studio (libraryLabels.ts). A label
    // filter applies to both.
    const { tags } = req.query as { tags?: string }
    const filter = tags ? tags.split(',').filter(Boolean) : undefined
    const annotated = await annotateHits(hits.filter(h => h.library.id === PRIMARY_ID), filter)
    const keep = new Map(annotated.map(h => [h.path, h]))
    const others = annotateLibraryHits(hits.filter(h => h.library.id !== PRIMARY_ID), filter)
    const keepOther = new Map(others.map(h => [`${h.library.id}\0${h.path}`, h]))
    // slow: libraries that had not answered within the deadline, left out.
    return {
      hits: hits.flatMap(h => {
        if (h.library.id === PRIMARY_ID) return keep.has(h.path) ? [{ ...keep.get(h.path)!, library: h.library }] : []
        const o = keepOther.get(`${h.library.id}\0${h.path}`)
        return o ? [o] : []
      }),
      gufi: commands,
      ...(slow.length ? { slow } : {}),
      ...(omitted.length ? { omitted } : {}),
    }
  })

  // Status, jobs, the log, readers and settings of the index (indexRoutes.ts).
  await indexRoutes(app)

  app.get('/api/jobs/:id', async (req, reply) => {
    const job = getJob(Number((req.params as { id: string }).id))
    if (!job) return reply.status(404).send({ error: 'no such job' })
    return job
  })

  /**
   * Workflow listing and DAGs come from the platform REST API using the
   * deployment's own token, with the pw CLI as the fallback.
   *
   * The CLI was the only path, and it fails wherever the host has no
   * authenticated context, which is the normal state of a login node
   * nobody has run `pw auth` on. That surfaced as a 500 from the DAG
   * viewer naming neither the CLI nor the credential. The Studio already
   * holds a platform token for the model gateway and the platform serves
   * both the list and each workflow's yaml, so the token is the better
   * primary and the CLI now only covers a deployment whose credential is
   * the CLI's own login.
   */
  const platformApi = async (path: string, userId?: string): Promise<unknown | null> => {
    await ensureFreshAccess(8_000)
    // The caller's own platform token first: a bring-your-own-key
    // deployment has no credential of its own, and its users do. A custom
    // provider key is never a platform token, so one carrying a baseUrl is
    // skipped rather than sent to the platform.
    const cred = resolveUserCred(userId)
    const key = (cred && !cred.baseUrl ? cred.key : null) || gatewayKey()
    if (!key) return null
    let host: string
    try { host = new URL(GATEWAY_BASE).origin } catch { return null }
    const res = await fetch(`${host}${path}`, {
      headers: { Authorization: `Bearer ${key}` },
      signal: AbortSignal.timeout(20_000),
    })
    if (!res.ok) return null
    return res.json()
  }

  // The failure message has to name the caller's actual situation. "You
  // have not added a credential" was written for the empty case and kept
  // being shown to users who had added one that does not work there: a
  // provider key works for chat and is never sent to the platform API, and
  // an expired or revoked platform key is refused by it, so every workflow
  // surface failed while Settings said connected.
  const credentialRemedy = (userId: string | undefined, cliError: string): string => {
    const cred = resolveUserCred(userId)
    const yours = cred
      ? (cred.baseUrl
        ? 'your stored credential is a provider key, which covers chat only and is never sent to the platform'
        : 'your stored credential was rejected by the platform API, so it may have expired or been revoked')
      : 'you have not added your own under Settings, Model access'
    return `no platform credential available (this deployment has none, and ${yours}), and the pw CLI on this host is not usable (${cliError.slice(0, 120)}). Add a platform token or API key in Settings, authenticate the CLI here, or set PW_API_KEY.`
  }

  app.get('/api/workflows', async req => {
    const viaApi = await platformApi('/api/workflows', req.user?.id).catch(() => null)
    if (viaApi) {
      const rows = (Array.isArray(viaApi) ? viaApi : (viaApi as { workflows?: unknown[] }).workflows ?? [])
        .map((w: any) => ({ name: String(w?.name ?? ''), type: String(w?.type ?? '') }))
        .filter((w: { name: string }) => w.name)
      return { workflows: rows }
    }
    const out = await new Promise<string>((resolve, reject) => {
      execFile(PW_CLI, ['workflows', 'ls'], { timeout: 20_000 }, (e, so, se) => e ? reject(new Error(se || e.message)) : resolve(so))
    }).catch(e => {
      throw new KbError(502, `Cannot list workflows: ${credentialRemedy(req.user?.id, String(e.message))}`)
    })
    const rows = out.trim().split('\n').slice(1).map(l => {
      const m = l.trim().match(/^(\S+)\s+(\S+)$/)
      return m ? { name: m[1], type: m[2] } : null
    }).filter(Boolean)
    return { workflows: rows }
  })

  // One workflow document, shaped for the DAG viewer. Shared between the
  // platform route below and the corpus route, so a generated workflow.yaml
  // in the library renders exactly like a registered one.
  const dagPayload = (name: string, displayName: string | undefined, yamlDoc: any) => {
    const jobs = (yamlDoc?.jobs ?? {}) as Record<string, { steps?: unknown[]; needs?: string[] }>
    const nodes = Object.entries(jobs).map(([id, def]) => ({
      id,
      steps: (def?.steps ?? []).map((s, i) => getStepLabel(s as Parameters<typeof getStepLabel>[0], i)),
      dependsOn: [...getAllDeps(id, jobs)],
    }))
    const edges: { from: string; to: string }[] = []
    for (const [job, def] of Object.entries(jobs)) {
      for (const dep of def?.needs ?? []) edges.push({ from: dep, to: job })
    }
    let form: unknown = null
    const rawInputs = yamlDoc?.on?.execute?.inputs
    try {
      form = rawInputs && workflowHasUserInputs(yamlDoc) ? convertToDynamicForm(rawInputs) : null
    } catch { /* an older or hand-written schema the converter does not accept */ }
    return { name, displayName, nodes, edges, yaml: yamlDoc, form, yamlText: dumpYaml(yamlDoc ?? {}) }
  }

  // A workflow YAML in the corpus, rendered as a DAG without being
  // registered on the platform. This is what lets the assistant design a
  // workflow on the fly: write the yaml into the library, then embed
  // /?embed=dag&path=<rel>. No platform credential involved.
  app.get('/api/kb/dag', async req => {
    const { path: rel = '' } = req.query as { path?: string }
    const abs = resolveKb(rel)
    let doc: any
    try {
      doc = parseYaml(await fsp.readFile(abs, 'utf8'))
    } catch (e) {
      throw new KbError(422, `Not parseable as workflow YAML: ${String((e as Error).message ?? e).slice(0, 160)}`)
    }
    if (!doc || typeof doc !== 'object' || !doc.jobs || typeof doc.jobs !== 'object') {
      throw new KbError(422, 'This YAML has no jobs section, so there is no DAG to draw.')
    }
    // The verdict rides along so the viewer can say why a drafted workflow
    // will not run, instead of drawing a plausible graph over a broken file.
    const verdict = await validateWorkflowDoc(doc)
    return { ...dagPayload(rel.split('/').pop() ?? rel, undefined, doc), schemaErrors: verdict.ok === false ? verdict.errors : [] }
  })

  app.get('/api/workflows/:name', async req => {
    const name = (req.params as { name: string }).name.replace(/[^A-Za-z0-9_.-]/g, '')
    const viaApi = await platformApi(`/api/workflows/${encodeURIComponent(name)}`, req.user?.id).catch(() => null)
    const wf: any = viaApi ?? JSON.parse(await new Promise<string>((resolve, reject) => {
      execFile(PW_CLI, ['workflows', 'get', name, '-o', 'json'], { timeout: 20_000 }, (e, so, se) => e ? reject(new Error(se || e.message)) : resolve(so))
    }).catch(e => {
      throw new KbError(502, `Cannot read workflow ${name}: ${credentialRemedy(req.user?.id, String(e.message))}`)
    }))
    return dagPayload(wf.name, wf.displayName, wf.yaml)
  })

  // PDF preview as page images: the browser PDF plugin is unavailable in
  // the platform's sandboxed session iframe, so the client shows PNGs.
  // The rendered pages of another library's file are cached under its id,
  // so two libraries' files at the same path do not share them.
  const previewKey = (req: { query?: unknown; body?: unknown }, rel: string) => {
    const lib = libOf(req)
    return lib.primary ? rel : path.join('.libraries', lib.id, rel)
  }

  app.get('/api/kb/pdf-info', async req => {
    const { path: rel = '' } = req.query as { path?: string }
    const abs = resolveKb(rel, sourceOf(req))
    const pdf = await previewPdfFor(abs, previewKey(req, rel))
    return { pages: await pdfPageCount(pdf) }
  })

  app.get('/api/kb/pdf-page', async (req, reply) => {
    const { path: rel = '', page = '1' } = req.query as { path?: string; page?: string }
    const n = Math.max(1, Math.floor(Number(page) || 1))
    const abs = resolveKb(rel, sourceOf(req))
    const png = await pdfPagePng(abs, previewKey(req, rel), n)
    reply.header('Content-Type', 'image/png')
    reply.header('Cache-Control', 'public, max-age=300')
    return reply.send(createReadStream(png))
  })

  // Word, PowerPoint and Excel files and their OpenDocument counterparts,
  // read without LibreOffice: each slide's, paragraph's, table's and
  // sheet's text, and the pictures in them (officePreview.ts). The viewer
  // shows this where the pages cannot be rendered as images.
  app.get('/api/kb/office-preview', async req => {
    const { path: rel = '' } = req.query as { path?: string }
    return officeOutline(resolveKb(rel, sourceOf(req)))
  })

  app.get('/api/kb/office-media', async (req, reply) => {
    const { path: rel = '', name = '' } = req.query as { path?: string; name?: string }
    const media = officeMedia(resolveKb(rel, sourceOf(req)), name)
    imageOnly(reply)
    reply.header('Content-Type', media.type)
    reply.header('Cache-Control', 'private, max-age=300')
    return reply.send(media.body)
  })

  // ---- libraries: what is mounted, and adding or removing one ----
  // `canBuild`: libraries can be built from folders on this computer (libraryBuild.ts).
  app.get('/api/libraries', async () => ({ libraries: (await probeAll(effectiveSettings().kbLabel)).map(settingsLibrary), canBuild: localBuildOffered() }))
  app.post('/api/libraries', async req => {
    const b = req.body as { id?: string; label?: string; indexRoot?: string; sourceRoot?: string | null }
    const lib = await addLibrary({ id: String(b.id ?? '').trim().toLowerCase(), label: b.label, indexRoot: String(b.indexRoot ?? ''), sourceRoot: b.sourceRoot || null })
    return { library: settingsLibrary(lib) }
  })
  // How deep a library is indexed (names, text, ocr, meaning-documents,
  // meaning-full, meaning-whole), for one the Studio builds. The main folder and a library
  // built of a folder here apply it at their next sync, which a change asks
  // for soon; a library built on a remote system, at its next Rebuild. An
  // index the Studio only reads stays as it was built. The meaning route is
  // what an earlier client sends: a level of search by meaning, which moves
  // the depth to the nearest stop.
  const builtLibrary = (req: { params: unknown; user?: { id?: string } | null }) => {
    const id = String((req.params as { id: string }).id)
    const lib = listLibraries(effectiveSettings().kbLabel, req.user?.id ?? null).find(l => l.id === id)
    if (!lib) throw new KbError(404, 'There is no such library.')
    if (lib.depth === null || lib.depth === undefined) {
      throw new KbError(409, `${lib.label} is an index the Studio reads but does not build, so it stays as it was built.`)
    }
    return id
  }
  const depthChanged = (id: string) => { if (id === 'kb') requestSweep(); else requestLibrarySync(id) }
  app.put('/api/libraries/:id/depth', async req => {
    const depth = ((req.body ?? {}) as { depth?: unknown }).depth
    if (!isIndexDepth(depth)) throw new KbError(400, 'depth: names, text, ocr, meaning-documents, meaning-full or meaning-whole')
    const id = builtLibrary(req)
    await saveIndexSettings(id, { depth })
    depthChanged(id)
    const s = indexSettings(id)
    return { id, depth: s.depth, meaning: s.meaning }
  })
  app.put('/api/libraries/:id/meaning', async req => {
    const level = ((req.body ?? {}) as { level?: unknown }).level
    if (!isMeaningLevel(level)) throw new KbError(400, 'level: off, documents, full or whole')
    const id = builtLibrary(req)
    await saveIndexSettings(id, { meaning: level })
    depthChanged(id)
    const s = indexSettings(id)
    return { id, meaning: s.meaning, depth: s.depth }
  })
  app.delete('/api/libraries/:id', async req => {
    removeLibrary(String((req.params as { id: string }).id))
    return { ok: true }
  })

}
