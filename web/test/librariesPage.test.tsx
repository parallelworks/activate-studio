import { checked, chooseComputer, chooseFolder, closeMenu, computers, folderRoute, nameComputer, pickOption } from './addLibraryHelpers'
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { addChoices } from '../src/components/addLibraryTarget'
import { addedMessage } from '../src/components/LibraryAddDialogs'
import { tellLastSearch } from '../src/lastSearch'

const caps = (fullText: boolean, vectors = false) => ({ index: true, fullText, vectors })

const PRIMARY = { id: 'kb', label: 'Notes', primary: true, writable: true, pinned: true, source: true, caps: caps(true, true), indexRoot: '/data/studio/gufi/Notes', sourceRoot: '/home/u/Notes' }
const SITE = { id: 'site', label: 'Site index', primary: false, writable: false, pinned: false, source: false, caps: caps(true), indexRoot: '/data/site-index', sourceRoot: null }
const PINNED = { id: 'scratch', label: 'Scratch', primary: false, writable: false, pinned: true, source: true, caps: { index: false, fullText: false, vectors: false }, indexRoot: '/data/scratch-index', sourceRoot: '/data/scratch' }
const SSH = {
  id: 'u-box-index', label: 'index on box', transport: 'ssh', site: 'me@box', destination: 'me@box', port: 2222, gufiVersion: '0.7.0',
  sourceDir: '', sourceRoot: null, indexRoot: '/data/index', state: 'ready', run: null, error: null,
  builtAt: '2026-10-01T00:00:00Z', directories: 12, files: 40, scheduler: null,
}
const CLUSTER = {
  id: 'u-c1-workdir', label: 'c1 $WORKDIR', transport: 'pw', site: 'c1', destination: null, port: null, gufiVersion: null,
  sourceDir: '$WORKDIR', sourceRoot: null, indexRoot: null, state: 'building', run: { slug: 'run-17', mode: 'build', startedAt: '2026-10-01T00:00:00Z' },
  error: null, builtAt: null, directories: null, files: null, scheduler: null,
}

const LISTINGS: Record<string, { path: string; parent: string | null; writable: boolean; dirs: { name: string; path: string }[] }> = {
  '/home/u': { path: '/home/u', parent: '/home', writable: true, dirs: [{ name: 'Notes', path: '/home/u/Notes' }, { name: 'Research', path: '/home/u/Research' }] },
  '/home/u/Notes': { path: '/home/u/Notes', parent: '/home/u', writable: true, dirs: [] },
  '/home/u/Research': { path: '/home/u/Research', parent: '/home/u', writable: true, dirs: [] },
}

const BUILT_HERE = {
  id: 'papers', label: 'Papers', primary: false, writable: false, pinned: false, source: true, caps: caps(true), indexRoot: '/home/u/indexes/papers/papers', sourceRoot: '/home/u/papers',
  build: { indexDir: '/home/u/indexes/papers', managed: false, state: 'building', error: null, builtAt: null, files: null, dirs: null, progress: { phase: 'Indexing folders', done: 120, total: 0, current: '120 folders' } },
}
const BUILT_REMOTE = {
  ...SSH, id: 'u-box-data', label: 'data on box', existing: false, built: true, indexDir: '/home/me/.activate-studio/indexes/data-1a2b3c4d', sourceDir: '/home/me/data',
  indexRoot: null, state: 'building', directories: null, files: null, builtAt: null, progress: { phase: 'Extracting text', done: 0, total: 0, current: null },
}
/** A copy of a folder in a Transfers location: an SFTP drop's upload folder. */
const COPY = {
  id: 'upload', label: 'upload', primary: false, writable: false, pinned: false, source: true, caps: caps(true),
  indexRoot: '/data/studio/libraries/upload/index/files', sourceRoot: '/data/studio/libraries/upload/files',
  build: { indexDir: '/data/studio/libraries/upload/index', managed: true, state: 'ready', error: null, builtAt: '2026-11-16T12:00:00Z', files: 3, dirs: 1, progress: null },
  copyOf: {
    location: 'saved:drop', path: 'upload', label: 'Drop', every: 15, checkedAt: '2026-11-16T12:30:00Z', changedAt: '2026-11-16T12:00:00Z',
    transfer: 'abc', files: 3, deleted: 0, error: null as string | null, looking: false, running: null as string | null,
  },
}
/** A bucket of an rclone remote, indexed from its listing. */
const BUCKET = {
  id: 'research', label: 'research', primary: false, writable: false, pinned: false, source: false, caps: caps(false), fromBucket: true,
  indexRoot: '/data/studio/libraries/research/index/files', sourceRoot: null,
  build: { indexDir: '/data/studio/libraries/research/index', managed: true, state: 'ready', error: null, builtAt: '2026-11-19T12:00:00Z', files: 2_500_000, dirs: 4_000, progress: null },
  bucket: {
    location: 'rclone:store', path: 'research', label: 'store', every: 60, listedAt: '2026-11-19T12:00:00Z',
    objects: 2_500_000, bytes: 3 * 1024 ** 4, folders: 4_000, skipped: 0, requests: 2_500, provider: 'AWS', seconds: 95, error: null as string | null, listing: false,
  },
}
/** A build job as /api/index/status carries it, in its text phase. */
const phases = (state: 'running' | 'done') => [
  { id: 'names', label: 'Names and folders', state: 'done', done: 3, total: 3, unit: 'folders', step: null, ms: 40, note: null },
  { id: 'documents', label: 'Documents (PDF, Word, PowerPoint, Excel)', state: 'done', done: 2, total: 2, unit: 'documents', step: null, ms: 900, note: '2 converted' },
  { id: 'text', label: 'Text, images and full-text search', state, done: state === 'done' ? 9 : 4, total: 9, unit: 'items', step: 'extract', ms: state === 'done' ? 1200 : null, note: null },
  { id: 'meaning', label: 'Search by meaning', state: state === 'done' ? 'done' : 'pending', done: state === 'done' ? 30 : 0, total: state === 'done' ? 30 : 0, unit: 'passages', step: null, ms: state === 'done' ? 400 : null, note: null },
]
const buildJob = (state: 'running' | 'done' | 'cancelled') => ({
  id: 7, kind: 'build', dir: '', label: 'Updating the index', state, startedAt: '2026-10-01T00:00:00Z', runningAt: '2026-10-01T00:00:00Z',
  finishedAt: state === 'running' ? null : '2026-10-01T00:00:03Z', ms: state === 'running' ? null : 2540, error: null, threads: 8,
  phases: phases(state === 'done' ? 'done' : 'running'), searchableAt: null, warnings: [], warningCount: 0,
})

interface Server {
  platform: boolean
  standalone: boolean
  ssh: boolean
  pw?: boolean
  /** pw ssh shown though it cannot be used, and why. */
  pwOffered?: boolean
  pwWhy?: string
  workflow?: boolean
  canBuild?: boolean
  endpoints?: string[]
  /** An rclone remote among the Transfers locations. */
  rclone?: boolean
  libs: Record<string, unknown>[]
  /** The app's configuration's libraries, where they are older than the listing. */
  cfgLibs?: Record<string, unknown>[]
  user: Record<string, unknown>[]
  primary: string
  /** Whether the main folder is there, as the setup status says; there unless false. */
  primaryThere?: boolean
  indexed: boolean
  startedAt: string
  jobDone: boolean
  /** A whole-folder build the index status reports: none, running, stopped or done. */
  build: 'none' | 'running' | 'cancelled' | 'done'
  deleted?: boolean
  /** What /api/user-libraries/cloud-home says of each cluster. */
  cloud?: Record<string, Record<string, unknown>>
  /** Where each library would move to. */
  plans?: Record<string, { index: string | null; folder: string | null; why: string | null }>
  /** What a Check (POST /api/user-libraries/{id}/check) answers, as a 502; it passes where unset. */
  checkSays?: string
  /** What /api/user-libraries/there says is gone. */
  gone?: { id: string; folderGone: boolean; indexGone: boolean; folderUnread?: boolean; indexUnread?: boolean; line: string }[]
  /** What /api/user-libraries/known says; nothing where unset. */
  known?: { gone: unknown[]; unasked: string[]; checking?: string[] }
  /** Held until it settles: what /api/user-libraries/there answers waits for it. */
  thereHold?: Promise<void>
  fail?: Record<string, string>
  /** Answered 409 with this text, as the server refuses a change to a
   *  library whose folder is not there. */
  refused?: Record<string, string>
  /** People sign in to this Studio (config's signIn). */
  signIn?: boolean
  /** When the main library last synced, as the index status says. */
  lastSweepAt?: string | null
  calls: { method: string; url: string; body: unknown }[]
  /** The looks Update now answered with, in order. */
  looks: string[]
  /** The job a Rebuild answers with, and how GET /api/index/job/{id} says it ended. */
  rebuildJob?: { id: number; state: 'done' | 'error'; error?: string }
}

const server = (over: Partial<Server> = {}): Server => ({
  platform: false, standalone: true, ssh: true, libs: [PRIMARY, SITE], user: [], primary: '/home/u/Notes', indexed: true,
  startedAt: 'first start', jobDone: false, build: 'none', calls: [], looks: [], ...over,
})

function stubServer(s: Server) {
  const reply = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
  vi.stubGlobal('fetch', vi.fn(async (input: string, init?: RequestInit) => {
    const url = String(input)
    const method = init?.method ?? 'GET'
    const body = init?.body ? JSON.parse(String(init.body)) : undefined
    s.calls.push({ method, url, body })
    const path = url.split('?')[0]
    if (s.fail?.[`${method} ${path}`]) return reply({ error: s.fail[`${method} ${path}`] }, 400)
    if (s.refused?.[`${method} ${path}`]) return reply({ error: s.refused[`${method} ${path}`] }, 409)
    const skip = path.match(/^\/api\/libraries\/([^/]+)\/skip$/)
    if (skip && method === 'GET') return reply({ dirs: ['.git', '.snapshot'], types: ['.iso'], ownDirs: false, ownTypes: true, all: { dirs: ['.git', '.snapshot'], types: [] } })
    if (path === '/api/config') {
      return reply({ appName: 'Studio', platform: s.platform, signIn: !!s.signIn, user: { id: 'u', username: 'u' }, libraries: (s.cfgLibs ?? s.libs).map(l => ({ ...l, indexRoot: undefined, sourceRoot: undefined })) })
    }
    const depth = /^\/api\/libraries\/([^/]+)\/depth$/.exec(path)
    if (depth && method === 'PUT') {
      s.libs = s.libs.map(l => (l.id === depth[1] ? { ...l, depth: (body as { depth: string }).depth } : l))
      s.user = s.user.map(l => (l.id === depth[1] ? { ...l, depth: (body as { depth: string }).depth } : l))
      return reply({ id: depth[1], depth: (body as { depth: string }).depth })
    }
    if (path === '/api/libraries' && method === 'GET') return reply({ canBuild: !!s.canBuild, bucketEndpoints: s.endpoints, libraries: s.libs.map(l => (l.primary ? { ...l, sourceRoot: s.primary, label: s.primary.split('/').pop() } : l)) })
    const download = /^\/api\/libraries\/([^/]+)\/download$/.exec(path)
    if (download && method === 'PUT') {
      s.libs = s.libs.map(l => (l.id === download[1] && l.build ? { ...l, build: { ...l.build, download: (body as { download: boolean }).download } } : l))
      return reply({ library: s.libs.find(l => l.id === download[1]), job: null })
    }
    const through = /^\/api\/libraries\/([^/]+)\/read-through(\/test)?$/.exec(path)
    if (through) {
      const b = body as { destination: string; root?: string; sshOptions?: string }
      if (through[2]) {
        return b.destination === 'me@down'
          ? reply({ ok: false, steps: [{ name: 'ssh', ok: false, detail: 'Nothing accepted the connection on port 22.' }] })
          : reply({ ok: true, steps: [{ name: 'ssh', ok: true, detail: `Connected to ${b.destination}, a Linux host.` }, { name: 'source', ok: true, detail: `${b.root ?? '/data/site-files'} is readable on ${b.destination}.` }] })
      }
      const rt = b.destination ? { destination: b.destination, port: null, sshOptions: b.sshOptions ?? null, root: b.root ?? null } : null
      const set = (l: Record<string, unknown>) => (l.id === through[1] ? { ...l, readThrough: rt } : l)
      s.libs = s.libs.map(set)
      s.user = s.user.map(set)
      return reply({ readThrough: rt })
    }
    const folder = folderRoute(url)
    if (folder) return folder
    if (path === '/api/user-libraries/ssh/hosts') return reply({ hosts: [] })
    if (path.endsWith('/count')) return reply({ count: null })
    if (path === '/api/libraries/check') return reply({ ok: true, steps: [] })
    if (path === '/api/libraries/build/check') {
      const b = body as { sourceRoot: string; indexRoot?: string }
      return reply({ ok: true, create: [b.sourceRoot, ...(b.indexRoot ? [b.indexRoot] : [])], steps: [
        { name: 'gufi', ok: true, detail: 'GUFI is in /opt/gufi/bin.' },
        { name: 'source', ok: true, detail: `${b.sourceRoot} does not exist yet; it is created, empty, when the build starts.` },
        { name: 'index', ok: true, detail: 'The index is written in the Studio\'s own data folder.' },
        { name: 'extract', ok: true, detail: 'Text is extracted from documents and images.' },
      ] })
    }
    if (path === '/api/libraries/build') {
      s.libs = [...s.libs, BUILT_HERE]
      return reply({ library: BUILT_HERE, job: { id: 9 } })
    }
    if (/^\/api\/libraries\/[^/]+\/rebuild$/.test(path)) return reply({ library: s.libs.find(l => path.includes(String(l.id))), ...(s.rebuildJob ? { job: { id: s.rebuildJob.id, state: 'queued' } } : {}) })
    if (s.rebuildJob && path === `/api/index/job/${s.rebuildJob.id}`) return reply({ id: s.rebuildJob.id, state: s.rebuildJob.state, error: s.rebuildJob.error ?? null })
    if (path === '/api/transfers/locations') {
      return reply({ locations: [
        { id: 'library:kb', kind: 'library', label: 'Notes', available: true, writable: true, browsable: true, indexed: true, detail: 'this computer' },
        { id: 'saved:drop', kind: 'saved', label: 'Drop', available: true, writable: true, browsable: true, indexed: false, detail: 'drop@files.example.com, /srv/drop' },
        ...(s.rclone ? [{ id: 'rclone:store', kind: 'rclone', label: 'store', available: true, writable: true, browsable: true, indexed: false, detail: 'rclone remote (s3)' }] : []),
      ] })
    }
    if (path === '/api/transfers/browse') {
      const q = new URL(url, 'http://x').searchParams
      const at = q.get('path') ?? ''
      return reply(at === ''
        ? { location: q.get('location'), path: '', parent: null, truncated: false, entries: [
          { name: 'upload', type: 'dir', size: 0, mtime: '2026-11-16T00:00:00Z' }, { name: 'readme.txt', type: 'file', size: 9, mtime: '2026-11-16T00:00:00Z' }] }
        : { location: q.get('location'), path: at, parent: '', truncated: false, entries: [{ name: 'poster.pdf', type: 'file', size: 9, mtime: '2026-11-16T00:00:00Z' }] })
    }
    if (path === '/api/libraries/copy') {
      s.libs = [...s.libs, { ...COPY, build: { ...COPY.build, state: 'building', builtAt: null, files: null, dirs: null, progress: { phase: 'Copying from Drop, upload', done: 1, total: 0, current: '1 of 3 files' } } }]
      return reply({ library: s.libs.at(-1), job: { id: 9 } })
    }
    if (/^\/api\/libraries\/[^/]+\/update$/.test(path)) {
      // The look is on from the answer until it ends.
      s.libs = s.libs.map(l => (l.copyOf && path.includes(String(l.id)) ? { ...l, copyOf: { ...(l.copyOf as object), looking: true } } : l))
      // Each press's look is named in the answer.
      s.looks.push(`look-${s.looks.length + 1}`)
      return reply({ library: s.libs.find(l => path.includes(String(l.id))), started: true, look: s.looks.at(-1) })
    }
    if (path === '/api/libraries/bucket') {
      s.libs = [...s.libs, { ...BUCKET, build: { ...BUCKET.build, state: 'building', builtAt: null, files: null, dirs: null, progress: { phase: 'Listing store, research', done: 0, total: 0, current: '12,000 objects' } }, bucket: { ...BUCKET.bucket, listedAt: null, objects: 0, bytes: 0, requests: 0 } }]
      return reply({ library: s.libs.at(-1), job: { id: 9 } })
    }
    const bucketEvery = /^\/api\/libraries\/([^/]+)\/bucket$/.exec(path)
    if (bucketEvery && method === 'PUT') {
      s.libs = s.libs.map(l => (l.id === bucketEvery[1] ? { ...l, bucket: { ...(l.bucket as object), every: (body as { every: number }).every } } : l))
      return reply({ library: s.libs.find(l => l.id === bucketEvery[1]) })
    }
    const every = /^\/api\/libraries\/([^/]+)\/copy$/.exec(path)
    if (every && method === 'PUT') {
      s.libs = s.libs.map(l => (l.id === every[1] ? { ...l, copyOf: { ...(l.copyOf as object), every: (body as { every: number }).every } } : l))
      return reply({ library: s.libs.find(l => l.id === every[1]) })
    }
    if (path === '/api/user-libraries/space' && method === 'GET') {
      // No cluster of its own, and no pw sign-in: a host over ssh needs neither.
      return reply({ available: false, why: 'No sign-in.', cluster: '', suggested: '~/studio', spaces: [], pw: !!s.pw, ssh: s.ssh, signInOffered: false, credential: '' })
    }
    if (path === '/api/user-libraries/space/test') {
      return reply({ ok: true, create: ['/home/me/data'], sourceRoot: '/home/me/data', account: 'me', acl: true, fs: 'ext4', owned: true, readOnly: null, canShare: false, shareWhy: 'x', myLibraryWhy: null, steps: [
        { name: 'account', ok: true, detail: 'Your session reaches me@box as me (uid 1000).' },
        { name: 'folder', ok: true, detail: '/home/me/data does not exist yet. It is made, closed to other accounts, when you confirm.' },
        { name: 'gufi', ok: true, detail: 'gufi_query 0.7.0 in /opt/gufi/bin.' },
        { name: 'index', ok: true, detail: 'The index is written in /home/me/.activate-studio/indexes/data-1a2b3c4d.' },
        { name: 'extract', ok: true, warn: true, detail: 'No Python 3.10 or later with SQLite\'s full-text module on me@box, so the index has names and metadata only.' },
      ] })
    }
    if (path === '/api/user-libraries/space' && method === 'POST') {
      s.user = [...s.user, BUILT_REMOTE]
      return reply(BUILT_REMOTE)
    }
    if (path === '/api/libraries' && method === 'POST') {
      const b = body as { id: string; label?: string; indexRoot: string }
      const lib = { id: b.id || 'lab', label: b.label ?? 'lab', primary: false, writable: false, pinned: false, source: false, caps: caps(false), indexRoot: b.indexRoot, sourceRoot: null }
      s.libs = [...s.libs, lib]
      return reply({ library: lib })
    }
    if (path.startsWith('/api/libraries/') && method === 'DELETE') {
      s.libs = s.libs.filter(l => l.id !== decodeURIComponent(path.slice('/api/libraries/'.length)))
      return reply({ ok: true })
    }
    if (path === '/api/user-libraries' && method === 'GET') return reply({ libraries: s.user, available: true, ssh: s.ssh, pw: !!s.pw, pwOffered: s.pwOffered ?? !!s.pw, pwWhy: s.pwWhy ?? null, workflow: !!s.workflow })
    if (path === '/api/user-libraries/pw/systems') {
      return reply({ usable: !!s.pw, why: s.pwWhy ?? null, systems: s.pw ? [{ name: 'c1', label: 'c1', status: 'active', running: true, type: null }] : [], error: null })
    }
    if (path === '/api/user-libraries' && method === 'POST') {
      const lib = { ...CLUSTER, id: 'u-c2', site: (body as { site: string }).site }
      s.user = [...s.user, lib]
      return reply(lib)
    }
    if (path === '/api/user-libraries/ssh/test') return reply({ ok: true, steps: [{ name: 'ssh', ok: true, detail: 'Connected to me@lab, a Linux host.' }], gufiBin: '/usr/local/bin' })
    if (path === '/api/user-libraries/ssh') {
      const lib = { ...SSH, id: 'u-lab', label: 'index on lab', destination: 'me@lab', site: 'me@lab', port: null }
      s.user = [...s.user, lib]
      return reply({ id: lib.id, label: lib.label })
    }
    if (/^\/api\/user-libraries\/[^/]+\/refresh$/.test(path)) return reply(s.user.find(l => path.includes(String(l.id))) ?? {})
    if (/^\/api\/user-libraries\/[^/]+\/move$/.test(path)) {
      return reply(method === 'POST' ? s.user.find(l => path.includes(String(l.id))) ?? {} : s.plans?.[path.split('/')[3]] ?? { index: null, folder: null, why: null })
    }
    if (/^\/api\/user-libraries\/[^/]+\/old-folder$/.test(path)) return reply({})
    if (path === '/api/user-libraries/known' && s.known) return reply(s.known)
    if (path === '/api/user-libraries/there') { await s.thereHold; return reply({ gone: s.gone ?? [] }) }
    const check = /^\/api\/user-libraries\/([^/]+)\/check$/.exec(path)
    if (check && method === 'POST') return s.checkSays ? reply({ error: s.checkSays }, 502) : reply({ id: decodeURIComponent(check[1]), gone: [] })
    if (path === '/api/user-libraries/cloud-home') {
      const c = new URL(url, 'http://x').searchParams.get('cluster') ?? ''
      return reply(s.cloud?.[c] ?? { cluster: c, cloud: false })
    }
    if (path.startsWith('/api/user-libraries/') && method === 'DELETE') {
      const id = decodeURIComponent(path.slice('/api/user-libraries/'.length))
      s.user = s.user.filter(l => l.id !== id)
      return reply({ ok: true, ...(url.includes('index=1') ? { index: 'deleted' } : {}) })
    }
    if (path === '/api/agent-sites') return reply({ sites: [{ name: 'c1', kind: 'cluster' }, { name: 'here', kind: 'local' }] })
    if (path === '/api/setup/status') {
      if (!s.standalone) return reply({ firstRun: false, standalone: false, canRestart: false })
      return reply({
        firstRun: false, standalone: true, canRestart: true, launcher: true,
        primary: { path: s.primary, exists: s.primaryThere !== false, writable: true, indexed: s.indexed, ...(url.includes('files=1') ? { files: 12 } : {}) },
        gufi: { found: true, bin: '/opt/gufi/bin', semantic: false }, job: null,
      })
    }
    if (path === '/api/setup/browse') {
      const p = new URL(url, 'http://x').searchParams.get('path') ?? ''
      return LISTINGS[p] ? reply(LISTINGS[p]) : reply({ error: `no such folder: ${p}` }, 404)
    }
    if (path === '/api/version') return reply({ version: 'dev', startedAt: s.startedAt })
    if (path === '/api/setup/primary-folder') {
      s.primary = (body as { path: string }).path
      s.startedAt = 'second start'
      s.indexed = false
      return reply({ saved: true, restarting: true })
    }
    if (path === '/api/index/status') {
      const job = s.build === 'running' ? buildJob('running') : null
      const last = s.build === 'done' || s.build === 'cancelled' ? buildJob(s.build) : null
      return reply({
        running: !!job, job, queued: [], last, lastBuild: last, runs: last ? [last] : [], indexed: s.indexed && !s.deleted,
        incomplete: s.build === 'cancelled', threads: 8, lastSweepAt: s.lastSweepAt ?? null, lastSweepMs: null, lastChanges: [], lastError: null, sweepIntervalSec: 300,
        log: { path: '/data/logs/indexing.log', bytes: 10, reveal: false },
      })
    }
    if (path === '/api/index/build') { s.build = 'running'; return reply(buildJob('running')) }
    if (path === '/api/index/sweep' && method === 'POST') { s.lastSweepAt = new Date().toISOString(); return reply({ changed: [] }) }
    if (path === '/api/index/cancel') { s.build = 'cancelled'; return reply({ stopped: 1 }) }
    if (path === '/api/index' && method === 'DELETE') { s.deleted = true; s.indexed = false; return reply({ id: 8, kind: 'delete', state: 'queued' }) }
    if (path === '/api/index/log') return new Response('2026-10-01 00:00:00 [7 build] Updating the index: started on 8 threads\n', { status: 200 })
    if (path === '/api/setup/index') return reply({ id: 7, state: 'running', ms: null, error: null, progress: { phase: 'files', done: 0, total: 3, current: null, failed: [] } })
    if (path === '/api/index/job/7') {
      if (!s.jobDone) return reply({ id: 7, state: 'running', ms: null, error: null, progress: { phase: 'directories', done: 1, total: 3, current: 'papers', failed: [] } })
      s.indexed = true
      return reply({ id: 7, state: 'done', ms: 2500, error: null, progress: { phase: 'done', done: 3, total: 3, current: null, failed: [] } })
    }
    return reply({ error: 'not found' }, 404)
  }))
}

// The app's configuration is kept per module, so each test renders the page
// from fresh modules and sees its own server's platform flag.
async function renderPage(s: Server, active?: boolean) {
  stubServer(s)
  vi.resetModules()
  ;(await import('../src/indexActivity')).setIndexPollingForTests(10, 10)
  const { LibrariesSection } = await import('../src/components/LibrariesSection')
  const r = render(<LibrariesSection pollMs={5} active={active} />)
  return { ...r, shown: (on: boolean) => r.rerender(<LibrariesSection pollMs={5} active={on} />) }
}

/** A library's card. */
const rowOf = (name: string) => screen.getByText(name, { selector: '.lib-name' }).closest('[data-library]') as HTMLElement
/** What runs under a library's details, and its foot: a build's progress, the last run and the log. */
const detailOf = (name: string) => rowOf(name)
/** Opens a library's More menu and picks one of its actions. */
async function moreAction(name: string, action: string) {
  fireEvent.click(within(rowOf(name)).getByRole('button', { name: `More actions for ${name}` }))
  const item = await screen.findByRole('menuitem', { name: new RegExp(`^${action}`) })
  fireEvent.click(item)
  return item
}
const posted = (s: Server, url: string) => s.calls.filter(c => c.method === 'POST' && c.url.split('?')[0] === url)

describe('what Add a library offers', () => {
  it('where a library can be added from, and where an index can be connected, from what this Studio offers', () => {
    const systems = { usable: true, why: null, error: null, systems: [] }
    const here = { kind: 'here' } as const, cluster = { kind: 'cluster', name: 'c1' } as const, ssh = { kind: 'ssh', destination: 'me@lab' } as const
    // With sign-in on (no building here), the libraries on this computer
    // are the deployment's, so nothing is offered without a cluster.
    const none = addChoices({ buildHere: false, ssh: false, pw: false, workflow: false })
    expect([none.here, none.clusters, none.ssh, none.bucket]).toEqual([false, false, false, false])
    // A computer of its own: this computer, clusters and hosts over ssh.
    const mine = addChoices({ buildHere: true, ssh: true, pw: true, workflow: false }, systems)
    expect([mine.here, mine.clusters, mine.ssh]).toEqual([true, true, true])
    for (const t of [here, cluster, ssh]) expect(mine.connect(t)).toBe(true)
    expect(mine.connect({ kind: 'bucket' })).toBe(false)
    // Clusters are read over pw ssh, and the workflow is not a choice
    // beside it.
    const hosted = addChoices({ buildHere: false, ssh: false, pw: true, workflow: true }, systems)
    expect([hosted.here, hosted.clusters, hosted.ssh, hosted.workflowOnly]).toEqual([false, true, false, false])
    expect(addChoices({ buildHere: false, ssh: false, pw: false, workflow: true }).workflowOnly).toBe(true)
    // Nothing is said of clusters on a Studio of one that reaches none.
    const off = addChoices({ buildHere: true, ssh: true, pw: true, workflow: false }, { ...systems, usable: false, why: 'x' })
    expect([off.clusters, off.blocked]).toEqual([false, false])
    expect(addChoices({ buildHere: false, ssh: false, pw: true, workflow: false }, { ...systems, usable: false, why: 'x' }).blocked).toBe(true)
    expect(addChoices({ buildHere: true, ssh: false, pw: false, workflow: false, bucket: true }).bucket).toBe(true)
    expect(addedMessage({ label: 'research', bucket: {} }, true, true)).toBe('Listing research. Its progress shows in the list. It is searchable by name once the listing is indexed.')
    expect(addedMessage({ label: 'Papers' }, true, true)).toMatch(/^Building Papers\./)
  })
})

describe('Settings, Indexing, Libraries', () => {
  afterEach(() => { vi.unstubAllGlobals() })

  it('brings a library named in a search\'s left-out line into view and marks its row', async () => {
    sessionStorage.setItem('studio.focusLibrary', 'site')
    const scrolled = vi.fn()
    Element.prototype.scrollIntoView = scrolled
    await renderPage(server())
    const site = await waitFor(() => rowOf('Site index'))
    await waitFor(() => expect(site).toHaveClass('lib-focus'))
    expect(site).toHaveAttribute('data-library', 'site')
    await waitFor(() => expect(scrolled).toHaveBeenCalled())
    expect(sessionStorage.getItem('studio.focusLibrary')).toBeNull()
    expect(rowOf('Notes')).not.toHaveClass('lib-focus')
  })

  it('brings the Add a library form into view when its button opens it, below the list', async () => {
    const scrolled = vi.fn()
    Element.prototype.scrollIntoView = scrolled
    await renderPage(server())
    await waitFor(() => rowOf('Notes'))
    expect(scrolled).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole('button', { name: 'Add a library' }))
    const form = await screen.findByRole('region', { name: 'Add a library' })
    await waitFor(() => expect(scrolled).toHaveBeenCalled())
    expect(scrolled.mock.contexts.at(-1)).toBe(form)
  })

  it('and when the page is open already, as after visiting Settings before the search', async () => {
    Element.prototype.scrollIntoView = vi.fn()
    await renderPage(server())
    const notes = await waitFor(() => rowOf('Notes'))
    expect(notes).not.toHaveClass('lib-focus')
    const { openLibraryRow } = await import('../src/components/OmittedLine')
    openLibraryRow('kb')
    await waitFor(() => expect(rowOf('Notes')).toHaveClass('lib-focus'))
  })

  it('says which libraries are written: the main folder, and My library as your account, not the main folder alone', async () => {
    const s = server({ libs: [PRIMARY, SITE], user: [SSH] })
    await renderPage(s)
    await waitFor(() => rowOf('Notes'))
    // Without sign-in the main library is the person's own folder here.
    expect(screen.getByText(/your folder on this computer, is written here, and so is another folder on this computer whose card says Read and write\. The libraries you index on your remote computers are written as your account there/)).toBeInTheDocument()
    expect(screen.getByText(/The Studio does not change the others itself: indexes connected as they\s+are, buckets, and kept copies\. piko can change files in a folder on this computer when you start it there and allow it\. Transfers can copy files to an index on a remote computer, where your account can write\./)).toBeInTheDocument()
    expect(screen.queryByText(/only one written to/)).toBeNull()
  })

  it('names another host for reading a library\'s originals, saves it only after its test, and can remove it', async () => {
    const s = server({ libs: [PRIMARY, SITE], user: [SSH] })
    await renderPage(s)
    const row = await waitFor(() => rowOf('Site index'))
    expect(within(row).getByText('Originals via')).toBeInTheDocument()
    // The main folder's files are here: nothing to read through.
    expect(within(rowOf('Notes')).queryByText('Originals via')).toBeNull()
    fireEvent.click(within(row).getByRole('button', { name: /Set the host originals are read through for Site index/ }))
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByRole('button', { name: 'Save' })).toBeDisabled()
    fireEvent.change(within(dialog).getByLabelText(/^Host/), { target: { value: 'me@down' } })
    fireEvent.click(within(dialog).getByRole('button', { name: 'Test connection' }))
    await within(dialog).findByText(/Nothing accepted the connection/)
    expect(within(dialog).getByRole('button', { name: 'Save' })).toBeDisabled()
    // A host that passes, with a folder, then a change after the test asks for another.
    fireEvent.change(within(dialog).getByLabelText(/^Host/), { target: { value: 'me@xfer' } })
    fireEvent.change(within(dialog).getByLabelText(/Folder on that host/), { target: { value: '/mnt/site' } })
    fireEvent.click(within(dialog).getByRole('button', { name: 'Test connection' }))
    await within(dialog).findByText(/\/mnt\/site is readable on me@xfer/)
    fireEvent.change(within(dialog).getByLabelText(/Folder on that host/), { target: { value: '/mnt/other' } })
    expect(within(dialog).getByRole('button', { name: 'Save' })).toBeDisabled()
    expect(within(dialog).getByText('Fields changed: test again to save.')).toBeInTheDocument()
    fireEvent.change(within(dialog).getByLabelText(/Folder on that host/), { target: { value: '/mnt/site' } })
    fireEvent.click(within(dialog).getByRole('button', { name: 'Test connection' }))
    await within(dialog).findByText(/is readable on me@xfer/)
    fireEvent.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(within(rowOf('Site index')).getByText('me@xfer:/mnt/site')).toBeInTheDocument())
    expect(s.calls.find(c => c.method === 'PUT' && c.url === '/api/libraries/site/read-through')?.body).toEqual({ destination: 'me@xfer', root: '/mnt/site' })
    // A library over ssh keeps it with its own settings, and it can be removed.
    const ssh = rowOf('index on box')
    fireEvent.click(within(ssh).getByRole('button', { name: /Set the host originals are read through for index on box/ }))
    const second = await screen.findByRole('dialog')
    fireEvent.change(within(second).getByLabelText(/^Host/), { target: { value: 'me@xfer' } })
    fireEvent.click(within(second).getByRole('button', { name: 'Test connection' }))
    await within(second).findByText(/is readable on me@xfer/)
    fireEvent.click(within(second).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(within(rowOf('index on box')).getByText('me@xfer')).toBeInTheDocument())
    fireEvent.click(within(rowOf('index on box')).getByRole('button', { name: /Change the host originals are read through for index on box/ }))
    fireEvent.click(await within(await screen.findByRole('dialog')).findByRole('button', { name: 'Remove' }))
    await waitFor(() => expect(within(rowOf('index on box')).queryByText('me@xfer')).toBeNull())
    expect(s.calls.filter(c => c.method === 'PUT' && c.url === '/api/libraries/u-box-index/read-through').map(c => c.body)).toEqual([{ destination: 'me@xfer' }, { destination: '' }])
  })

  it('where the Studio signs people in, the host is shown when set and cannot be changed, and a deployment\'s pinned library takes none', async () => {
    const set = { ...SITE, readThrough: { destination: 'me@xfer', port: null, sshOptions: null, root: '/mnt/site' } }
    await renderPage(server({ ssh: false, libs: [PRIMARY, set, PINNED] }))
    const row = await waitFor(() => rowOf('Site index'))
    expect(within(row).getByText('me@xfer:/mnt/site')).toBeInTheDocument()
    expect(within(row).queryByRole('button', { name: /originals are read through/ })).toBeNull()
    expect(within(rowOf('Scratch')).queryByText('Originals via')).toBeNull()
  })

  it('a library built here whose index is gone says so, not Ready', async () => {
    const gone = { ...BUILT_HERE, id: 'gone', label: 'Gone', caps: { index: false, fullText: false, vectors: false }, build: { ...BUILT_HERE.build, state: 'ready', progress: null, builtAt: '2026-10-01T00:00:00Z' } }
    await renderPage(server({ libs: [PRIMARY, gone] }))
    const row = await waitFor(() => rowOf('Gone'))
    expect(within(row).getByText('Index not found')).toBeInTheDocument()
    expect(within(row).getByText('Rebuild makes it again.')).toBeInTheDocument()
  })

  it('a remote build that could not read some files says how many and why on its row, and one that read everything says Ready', async () => {
    const line = '312 PDFs have no text: this system has no PDF reader'
    const done = { ...BUILT_REMOTE, indexRoot: '/home/me/.activate-studio/indexes/data-1a2b3c4d/data', state: 'ready', directories: 4, files: 400, builtAt: '2026-10-01T00:00:00Z', progress: null, error: null }
    await renderPage(server({ libs: [PRIMARY], user: [{ ...done, gaps: [line] }, { ...done, id: 'u-box-whole', label: 'whole on box', gaps: [] }] }))
    const row = await waitFor(() => rowOf('data on box'))
    expect(within(row).getByText('Ready; some files were not read')).toBeInTheDocument()
    expect(within(row).getByText(line)).toBeInTheDocument()
    const whole = await waitFor(() => rowOf('whole on box'))
    expect(within(whole).getByText('Ready')).toBeInTheDocument()
    expect(screen.getAllByText(line)).toHaveLength(1)
  })

  it('an index GUFI 0.8.0 reads wrongly says why on its row, whatever kind of library it is, and no other row has a note', async () => {
    const note = 'Written by a GUFI before 0.8.0 and rolled up, so the files of the folders it rolled up are listed more than once and counts and sizes over them are too high; rebuild it with GUFI 0.8.0 or later.'
    const rolled = { ...SITE, id: 'rolled', label: 'Rolled up', formatNote: note }
    const remote = { ...SSH, id: 'u-box-rolled', label: 'rolled on box', formatNote: note }
    await renderPage(server({ libs: [PRIMARY, rolled, SITE], user: [remote, { ...SSH, id: 'u-box-fine', label: 'fine on box', formatNote: null }] }))
    const row = await waitFor(() => rowOf('Rolled up'))
    expect(within(row).getByText(note)).toBeInTheDocument()
    expect(within(await waitFor(() => rowOf('rolled on box'))).getByText(note)).toBeInTheDocument()
    expect(screen.getAllByText(note)).toHaveLength(2)
  })

  it('a library the workflow built before is still refreshed and removed', async () => {
    const built = { ...CLUSTER, state: 'ready', run: null, indexRoot: '/home/u/idx', sourceRoot: '/home/u/work', directories: 4, files: 9, builtAt: '2026-10-01T00:00:00Z' }
    const s = server({ platform: true, standalone: false, ssh: false, pw: true, workflow: true, user: [built] })
    await renderPage(s)
    const row = await waitFor(() => rowOf('c1 $WORKDIR'))
    expect(within(row).getByText('Index built on a cluster by a workflow job, yours alone')).toBeInTheDocument()
    fireEvent.click(within(row).getByRole('button', { name: 'Refresh' }))
    await waitFor(() => expect(posted(s, `/api/user-libraries/${CLUSTER.id}/refresh`)).toHaveLength(1))
    await moreAction('c1 $WORKDIR', 'Remove')
    fireEvent.click(within(await screen.findByRole('dialog', { name: 'Remove c1 $WORKDIR?' })).getByRole('button', { name: 'Remove' }))
    await waitFor(() => expect(s.calls.some(c => c.method === 'DELETE' && c.url === `/api/user-libraries/${CLUSTER.id}`)).toBe(true))
    // A new one is not offered beside pw ssh.
    fireEvent.click(screen.getByRole('button', { name: 'Add a library' }))
    await screen.findByTestId('add-library-computer')
    expect(document.body.textContent).not.toMatch(/Workflow job|Build with/)
  })

  it('lists every library in one table: kind, where it is, state, what it searches, and its actions', async () => {
    const s = server({ platform: true, libs: [PRIMARY, SITE, PINNED], user: [SSH, CLUSTER] })
    await renderPage(s)

    const main = await waitFor(() => rowOf('Notes'))
    expect(within(main).getByText('Main folder')).toBeInTheDocument()
    expect(within(main).getByText(/· Read and write$/)).toBeInTheDocument()
    expect(within(main).getByTitle('/home/u/Notes')).toBeInTheDocument()
    expect(await within(main).findByText('12 files')).toBeInTheDocument()
    // Ready, as every other library that can be searched says.
    expect(within(main).getByText('Ready')).toBeInTheDocument()
    expect(within(main).getByRole('button', { name: 'Change folder' })).toBeInTheDocument()
    expect(await within(main).findByRole('button', { name: 'Update index' })).toBeEnabled()
    // Delete index is behind More, not beside the everyday actions.
    expect(within(main).queryByRole('button', { name: 'Delete index' })).toBeNull()
    expect(within(main).getByRole('button', { name: 'More actions for Notes' })).toBeInTheDocument()
    expect(within(detailOf('Notes')).getByRole('button', { name: 'View log' })).toBeInTheDocument()
    expect(within(main).getByRole('combobox', { name: 'Index depth of Notes' })).toHaveTextContent('Meaning on documents')

    const site = rowOf('Site index')
    expect(within(site).getByText('GUFI index on this machine, connected as it is')).toBeInTheDocument()
    expect(within(site).getByText(/· Read only$/)).toBeInTheDocument()
    // No files here: the row says what the index can be searched by, from what it holds.
    expect(within(site).getByText('Holds')).toBeInTheDocument()
    expect(within(site).getByText('Names, metadata and text')).toBeInTheDocument()
    expect(within(site).getByText('Ready')).toBeInTheDocument()
    expect(within(site).getByText('Text')).toBeInTheDocument()
    expect(within(site).getByText('as built')).toBeInTheDocument()

    const pinned = rowOf('Scratch')
    expect(within(pinned).getByText('GUFI index on this machine, connected as it is, set by the deployment')).toBeInTheDocument()
    expect(within(pinned).getByText('Index not found')).toBeInTheDocument()
    expect(within(pinned).queryByRole('button', { name: /Remove|More actions/ })).toBeNull()
    expect(within(pinned).getByText(/Named in the server's STUDIO_LIBRARIES setting; remove it there/)).toBeInTheDocument()

    const ssh = rowOf('index on box')
    expect(within(ssh).getByText('GUFI index over ssh, connected as it is')).toBeInTheDocument()
    expect(ssh.querySelector('.lib-name')).toHaveTextContent(/· Read only \(on me@box\)$/)
    expect(within(ssh).getByTitle('me@box:/data/index')).toHaveTextContent('me@box:/data/index')
    expect(within(ssh).getByText('2222')).toBeInTheDocument()
    expect(within(ssh).getByText('Names and metadata')).toBeInTheDocument()
    expect(within(ssh).getByText('12 folders, 40 files')).toBeInTheDocument()
    expect(within(ssh).getByRole('button', { name: 'Check' })).toBeInTheDocument()

    const cluster = rowOf('c1 $WORKDIR')
    expect(within(cluster).getByText('Index built on a cluster by a workflow job, yours alone')).toBeInTheDocument()
    expect(within(cluster).getByText('Building')).toBeInTheDocument()
    expect(within(cluster).getByText('run run-17')).toBeInTheDocument()
    expect(within(cluster).getByText('being built')).toBeInTheDocument()
    expect(within(cluster).getByRole('button', { name: 'Refresh' })).toBeDisabled()

    // Check reruns the ssh connection test.
    fireEvent.click(within(ssh).getByRole('button', { name: 'Check' }))
    await waitFor(() => expect(posted(s, `/api/user-libraries/${SSH.id}/refresh`)).toHaveLength(1))
    // Remove asks first and says the index stays; then it takes the library out. A pinned one has no Remove.
    await moreAction('Site index', 'Remove')
    const ask = await screen.findByRole('dialog', { name: 'Remove Site index?' })
    expect(ask.textContent).toMatch(/The index stays where it is, in \/data\/site-index/)
    expect(s.calls.some(c => c.method === 'DELETE')).toBe(false)
    fireEvent.click(within(ask).getByRole('button', { name: 'Remove' }))
    await waitFor(() => expect(screen.queryByText('Site index', { selector: '.lib-name' })).toBeNull())
    expect(s.calls.some(c => c.method === 'DELETE' && c.url === '/api/libraries/site')).toBe(true)
  })

  it('a library elsewhere says what its last search was told, until one goes through', async () => {
    const lastSearch = { at: '2026-12-30T10:00:00Z', reason: 'me@box refused the sign-in over ssh: press Check, or run ssh me@box in a terminal to see why', partial: false }
    const s = server({ user: [{ ...SSH, lastSearch }] })
    await renderPage(s)
    await screen.findByText('index on box', { selector: '.lib-name' })
    const card = () => within(rowOf('index on box'))
    expect(card().getByText('Last search failed')).toBeInTheDocument()
    expect(card().queryByText('Ready')).toBeNull()
    expect(card().getByText(`Last search: ${lastSearch.reason} (${new Date(lastSearch.at).toLocaleString()})`)).toBeInTheDocument()

    // Searches on other pages say it; the only request of this one's is
    // whether its folders are there, looked at again after each.
    const asked = s.calls.length
    const { tellLastSearch } = await import('../src/lastSearch')
    act(() => tellLastSearch({ [SSH.id]: null, other: lastSearch }))
    expect(card().getByText('Ready')).toBeInTheDocument()
    expect(card().queryByText(/Last search/)).toBeNull()

    // A folder left out: the rest is searched, and it is Ready.
    act(() => tellLastSearch({ [SSH.id]: { ...lastSearch, reason: 'the account on me@box may not open a folder of its index, such as shut; the rest was searched', partial: true } }))
    expect(card().getByText('Ready')).toBeInTheDocument()
    expect(card().getByText(/^Last search: the account on me@box may not open a folder of its index, such as shut; the rest was searched \(/)).toBeInTheDocument()
    // Each went through, so each may try its system again.
    expect(s.calls.slice(asked).map(c => c.url)).toEqual([`/api/user-libraries/there?fresh=1&try=${SSH.id}`, `/api/user-libraries/there?fresh=1&try=${SSH.id}`])
  })

  // Status kept "24 files" after a rebuild to 5: a quick build was over
  // before anything saw it run, so nothing read the counts again.
  it('a build that ended has the counts read again, here and on another computer, though it was never seen running', async () => {
    const here = { ...BUILT_HERE, build: { ...BUILT_HERE.build, state: 'ready', builtAt: '2026-12-01T00:00:00Z', files: 24, dirs: 1, progress: null } }
    const s = server({ libs: [PRIMARY, here], user: [{ ...SSH }], canBuild: true })
    const changed = vi.fn()
    window.addEventListener('ade-kb-changed', changed)
    try {
      await renderPage(s)
      const card = await waitFor(() => rowOf('Papers'))
      await waitFor(() => rowOf('index on box'))
      expect(changed).not.toHaveBeenCalled()
      s.libs = [PRIMARY, { ...here, build: { ...here.build, builtAt: '2026-12-02T00:00:00Z', files: 5 } }]
      fireEvent.click(within(card).getByRole('button', { name: 'Rebuild' }))
      await waitFor(() => expect(changed).toHaveBeenCalledTimes(1))
      s.user = [{ ...SSH, builtAt: '2026-12-02T00:00:00Z', files: 5 }]
      fireEvent.click(within(rowOf('index on box')).getByRole('button', { name: 'Check' }))
      await waitFor(() => expect(changed).toHaveBeenCalledTimes(2))
    } finally { window.removeEventListener('ade-kb-changed', changed) }
  })

  it('an ssh library shows the account ssh reaches, on one line cut in the middle, whole on hover and in Copy', async () => {
    const lib = { ...SSH, id: 'u-alias', label: 'alias index', site: 'box', destination: 'box', port: null, reached: 'me@a-long-host-name.example.org', indexRoot: '/data/groups/me/projects/archive' }
    await renderPage(server({ user: [lib] }))
    const row = await waitFor(() => rowOf('alias index'))
    const value = within(row).getByTitle('me@a-long-host-name.example.org:/data/groups/me/projects/archive')
    expect(value).toHaveTextContent('me@a-long-host-name.example.org:/data/groups/me/projects/archive')
    // Read whole by a screen reader; the start shortens first and the last folders stay.
    expect(value).toHaveAttribute('aria-label', 'me@a-long-host-name.example.org:/data/groups/me/projects/archive')
    expect(value.querySelector('.lib-path-tail')).toHaveTextContent(/^\/projects\/archive$/)
    expect(within(row).getByRole('button', { name: 'Copy the index path of alias index' })).toBeInTheDocument()
  })

  it('an ssh library is shown by its host as it was added, the address ssh reaches in its icon\'s title', async () => {
    const lib = { ...SSH, id: 'u-alias', label: 'alias index', site: 'lab', destination: 'lab', port: 2222, reached: 'me@10.0.0.5', machine: 'me@10.0.0.5', shown: 'lab:2222', indexRoot: '/data/index' }
    await renderPage(server({ user: [lib] }))
    const row = await waitFor(() => rowOf('alias index'))
    expect(within(row).getByTitle('lab:2222:/data/index')).toHaveTextContent('lab:2222:/data/index')
    expect(row.querySelector('.lib-access')).toHaveTextContent('(on lab:2222)')
    expect(row.querySelector('.lib-access [data-testid="machine-label"]')).toHaveAttribute('title', 'lab:2222 (me@10.0.0.5)')
    expect(row.textContent).not.toContain('10.0.0.5')
  })

  it('opens with the add form showing when the + Add menu sent us', async () => {
    location.hash = '#view=settings:libraries?add=1'
    try {
      const s = server({ platform: true, ssh: true, canBuild: true })
      await renderPage(s)
      await waitFor(() => expect(screen.getByTestId('add-library-computer')).toHaveTextContent('This computer'))
      expect(screen.queryByRole('button', { name: 'Add a library' })).toBeNull()
    } finally { location.hash = '' }
  })

  it('opens the add form when the + Add menu sends us to the page already open', async () => {
    const s = server({ platform: true, ssh: true, canBuild: true })
    await renderPage(s)
    await waitFor(() => rowOf('Notes'))
    expect(screen.queryByTestId('add-library-computer')).toBeNull()
    try {
      location.hash = '#view=settings:libraries?add=1'
      window.dispatchEvent(new HashChangeEvent('hashchange'))
      expect(await screen.findByTestId('add-library-computer')).toBeInTheDocument()
    } finally { location.hash = '' }
  })

  it('a standalone install chooses a computer and a folder, and connects an index over ssh', async () => {
    const s = server({ platform: true, ssh: true, canBuild: true })
    await renderPage(s)
    await waitFor(() => rowOf('Notes'))
    fireEvent.click(screen.getByRole('button', { name: 'Add a library' }))
    expect(await screen.findByTestId('add-library-computer')).toHaveTextContent('This computer')
    expect(screen.getByRole('button', { name: 'Connect an existing index' })).toBeInTheDocument()
    // The optional fields wait for a folder, under More options.
    expect(screen.queryByLabelText('Identifier')).toBeNull()
    // No workflow or scheduler on a computer of its own, even with a platform.
    expect(document.body.textContent).not.toMatch(/Workflow job|Slurm|\$WORKDIR/)

    // Connect an existing index over ssh: the same form, and the new library joins the list.
    await nameComputer('host', 'me@lab')
    fireEvent.click(await screen.findByRole('button', { name: 'Connect an existing index' }))
    await chooseFolder('/data/index')
    await checked()
    fireEvent.click(screen.getByRole('button', { name: 'Details' }))
    expect(screen.getByText('Connected to me@lab, a Linux host.')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Connect' }))
    expect(await screen.findByText('index on lab', { selector: '.lib-name' })).toBeInTheDocument()
    expect(posted(s, '/api/user-libraries/ssh')[0].body).toEqual({ destination: 'me@lab', indexRoot: '/data/index' })
    // The form closes once the library is added.
    expect(screen.queryByTestId('add-library-computer')).toBeNull()
  })

  it('says nothing of clusters on a computer of its own that reaches none, and offers hosts over ssh', async () => {
    const why = 'The Studio does not find the pw CLI on this computer. Install it, or choose where it is under Settings, Accounts, pw CLI.'
    const s = server({ platform: true, ssh: true, canBuild: true, pw: false, pwOffered: true, pwWhy: why })
    await renderPage(s)
    await waitFor(() => rowOf('Notes'))
    fireEvent.click(screen.getByRole('button', { name: 'Add a library' }))
    const rows = (await computers()).map(r => r.textContent)
    expect(rows.join('|')).toMatch(/This computer\|Another host…/)
    expect(rows.join('|')).not.toMatch(/cluster/i)
    expect(screen.queryByText(why)).toBeNull()
  })

  it('builds a folder on this computer: check, confirm the folders it makes, then progress in the list', async () => {
    const s = server({ ssh: false, canBuild: true })
    await renderPage(s)
    const success = vi.spyOn((await import('@parallelworks/ui')).toast, 'success')
    await waitFor(() => rowOf('Notes'))
    fireEvent.click(screen.getByRole('button', { name: 'Add a library' }))
    // Without ssh or pw ssh there is only this computer.
    expect((await computers()).map(r => r.textContent).join('|')).toMatch(/^This computer\|A bucket[^|]*$/)
    closeMenu()
    await chooseFolder('~/papers')
    await checked()
    // The depth starts at Meaning on documents; this folder is taken to Text.
    expect(screen.getByRole('combobox', { name: 'Index depth' })).toHaveTextContent('Meaning on documents')
    await pickOption('Index depth', 'Text$')
    expect(screen.getByText('Search finds names and the words in files.')).toBeInTheDocument()
    expect(screen.getByTestId('folder-check-line')).toHaveTextContent('New, made when you confirm')
    await checked()
    fireEvent.click(screen.getByRole('button', { name: 'Make the folder and index' }))
    const dialog = await screen.findByRole('dialog', { name: 'Make this folder?' })
    expect(within(dialog).getByText('~/papers')).toBeInTheDocument()
    expect(posted(s, '/api/libraries/build')).toHaveLength(0)
    fireEvent.click(within(dialog).getByRole('button', { name: 'Make it and build' }))
    await waitFor(() => expect(posted(s, '/api/libraries/build')).toHaveLength(1))
    expect(posted(s, '/api/libraries/build')[0].body).toEqual({ sourceRoot: '~/papers', depth: 'text', create: true })
    await waitFor(() => expect(success).toHaveBeenCalledWith(expect.stringMatching(/searchable by name once its folders are indexed; text and meaning, where its depth has them, follow in that order\.$/)))
    const row = await waitFor(() => rowOf('Papers'))
    expect(within(row).getByText('Index of a folder on this machine, kept in step with it')).toBeInTheDocument()
    expect(within(row).getByText('Building')).toBeInTheDocument()
    expect(within(row).getByRole('button', { name: 'Rebuild' })).toBeDisabled()
    expect(screen.getByRole('progressbar', { name: /Indexing folders/ })).toBeInTheDocument()
    expect(screen.getByText('120 folders')).toBeInTheDocument()
  })

  it('builds on a remote system over ssh, with the plain note when text extraction cannot run there', async () => {
    const s = server({ ssh: true, canBuild: true })
    await renderPage(s)
    await waitFor(() => rowOf('Notes'))
    fireEvent.click(screen.getByRole('button', { name: 'Add a library' }))
    await nameComputer('host', 'me@box:2222')
    await chooseFolder('~/data')
    await checked()
    // Built there, the depth starts at Meaning on documents.
    expect(screen.getByRole('combobox', { name: 'Index depth' })).toHaveTextContent('Meaning on documents')
    expect(screen.getByText('No Python 3.10 or later with SQLite\'s full-text module on me@box, so the index has names and metadata only', { selector: 'summary' })).toBeInTheDocument()
    expect(posted(s, '/api/user-libraries/space/test')[0].body).toEqual({ destination: 'me@box:2222', sourceRoot: '~/data' })
    fireEvent.click(screen.getByRole('button', { name: 'Make the folder and index' }))
    const dialog = await screen.findByRole('dialog', { name: 'Make this folder?' })
    expect(dialog).toHaveTextContent('/home/me/data')
    expect(dialog).toHaveTextContent('on me@box:2222, as me')
    fireEvent.click(within(dialog).getByRole('button', { name: 'Make it and build' }))
    const row = await waitFor(() => rowOf('data on box'))
    expect(posted(s, '/api/user-libraries/space')[0].body).toEqual({ destination: 'me@box:2222', sourceRoot: '~/data', depth: 'meaning-documents', create: true })
    expect(within(row).getByText('Index built there over ssh')).toBeInTheDocument()
    expect(row.querySelector('.lib-name')).toHaveTextContent(/· Read only \(on me@box\)$/)
    expect(within(row).getByTitle('me@box:/home/me/data')).toBeInTheDocument()
    expect(screen.getByRole('progressbar', { name: /Extracting text/ })).toBeInTheDocument()
  })

  it('copies a folder from a Transfers location here and indexes it, for a host that takes SFTP only', async () => {
    const s = server({ ssh: true, canBuild: true })
    await renderPage(s)
    await waitFor(() => rowOf('Notes'))
    fireEvent.click(screen.getByRole('button', { name: 'Add a library' }))
    fireEvent.click(await screen.findByRole('button', { name: 'About adding a library' }))
    await screen.findByText(/takes SFTP only/)
    // Add a library points to Transfers, where the copy is made.
    expect(screen.getByRole('link', { name: 'Transfers' })).toHaveAttribute('href', '#view=transfers')
    expect(screen.queryByRole('button', { name: 'Copy here and index it' })).toBeNull()
    const { KeepCopyDialog } = await import('../src/components/KeepCopyDialog')
    const onClose = vi.fn()
    render(<KeepCopyDialog open onClose={onClose} />)
    expect(screen.getByRole('dialog', { name: 'Keep a local copy and index it' })).toBeInTheDocument()
    // Hosts, clusters and remotes are offered; a library is not.
    await waitFor(() => expect(s.calls.some(c => c.url === '/api/transfers/locations')).toBe(true))
    await pickOption('Location', 'Drop', ['Notes'])
    // Browsing starts where the location does, often a whole home folder,
    // which is not copied until it is chosen.
    await screen.findByRole('button', { name: 'upload/' })
    expect(screen.getByRole('button', { name: 'Copy and index' })).toBeDisabled()
    expect(screen.getByText('Open the folder to copy below, or choose this whole folder.')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Copy this whole folder' }))
    expect(screen.getByRole('button', { name: 'Copy and index' })).toBeEnabled()
    // A folder opened is chosen.
    fireEvent.click(screen.getByRole('button', { name: 'upload/' }))
    expect(await screen.findByText('Drop/upload')).toBeInTheDocument()
    expect(screen.getByText('No folders in it; 1 file.')).toBeInTheDocument()
    expect(screen.getByText(/takes as much space as the folder holds/)).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Text' }))
    fireEvent.click(screen.getByRole('button', { name: 'Copy and index' }))
    await waitFor(() => expect(posted(s, '/api/libraries/copy')).toHaveLength(1))
    expect(posted(s, '/api/libraries/copy')[0].body).toEqual({ location: 'saved:drop', path: 'upload', every: 15, depth: 'text' })
    // The dialog closes once the copy starts; the copy is listed with the
    // other libraries.
    await waitFor(() => expect(onClose).toHaveBeenCalled())
  })

  it('a copy library says where it comes from and what the last look found, looks now on Update now, and takes another interval', { timeout: 15_000 }, async () => {
    const s = server({ libs: [PRIMARY, COPY] })
    await renderPage(s)
    const row = await waitFor(() => rowOf('upload'))
    expect(within(row).getByText('Ready')).toBeInTheDocument()
    expect(row.textContent).toMatch(/looked for changes .*last brought 3 files/)
    expect(row.querySelector('a[href="#view=transfers?transfer=abc"]')).not.toBeNull()
    expect(row.textContent).toContain('/data/studio/libraries/upload/files')
    fireEvent.click(within(row).getByRole('button', { name: 'Update now' }))
    await waitFor(() => expect(posted(s, '/api/libraries/upload/update')).toHaveLength(1))
    // The row follows the look until it ends, then shows what it found.
    expect(await within(rowOf('upload')).findByText('Looking for changes')).toBeInTheDocument()
    expect(screen.getByText('Looking for changes at Drop, upload.')).toBeInTheDocument()
    expect(within(rowOf('upload')).getByRole('button', { name: 'Update now' })).toBeDisabled()
    s.libs = s.libs.map(l => (l.id === 'upload' ? { ...l, copyOf: { ...COPY.copyOf, checkedAt: '2026-11-16T12:45:00Z', changedAt: '2026-11-16T12:45:00Z', files: 0, deleted: 2, transfer: 'def' } } : l))
    await waitFor(() => expect(within(rowOf('upload')).getByText('Ready')).toBeInTheDocument(), { timeout: 5000 })
    expect(rowOf('upload').textContent).toMatch(/last brought 0 files and removed 2/)
    await pickOption('How often upload looks for changes', 'Every hour')
    await waitFor(() => expect(s.calls.find(c => c.method === 'PUT' && c.url === '/api/libraries/upload/copy')?.body).toEqual({ every: 60 }))
    // Removing it says the copy goes and the location's files stay.
    await moreAction('upload', 'Remove')
    const ask = await screen.findByRole('alertdialog', { name: 'Remove upload?' })
    expect(ask.textContent).toMatch(/Its copy and its index, which .* keeps in a folder of its own, are deleted\. The files at Drop, upload are not touched\./)
  })

  it('a copy library\'s Copied from is a path like Folder and Index: one line, a leading slash, whole on hover and in Copy (O)', async () => {
    await renderPage(server({ libs: [PRIMARY, COPY] }))
    const row = await waitFor(() => rowOf('upload'))
    const from = within(row).getByLabelText('Drop:/upload')
    expect(from).toHaveAttribute('title', 'Drop:/upload')
    expect(from.querySelector('.lib-path-tail')?.textContent).toBe('/upload')
    expect(within(row).getByRole('button', { name: 'Copy the folder upload is copied from' })).toBeInTheDocument()
    expect(from.closest('dd')?.textContent).not.toContain(',')
  })

  it('a copy whose location has its name says all of where it is from, on as many lines as it takes', async () => {
    await renderPage(server({ libs: [PRIMARY, { ...COPY, label: 'Drop', copyOf: { ...COPY.copyOf, which: 'saved location on ada@storage-lab1' } }] }))
    const from = within(await waitFor(() => rowOf('Drop'))).getByText('Drop (saved location on ada@storage-lab1):/upload')
    expect(from).toHaveClass('lib-path-whole')
    expect(from.querySelector('.lib-path-head')).toBeNull()
  })

  it('a depth set by the deployment shows its note on a line of its own, under the depth (P)', async () => {
    const why = 'On a Studio with sign-in, the deployment\'s libraries are indexed as its administrators set them.'
    await renderPage(server({ libs: [{ ...PRIMARY, readOnlyWhy: why }] }))
    const row = await waitFor(() => rowOf(PRIMARY.label))
    const depth = within(row).getByText('Depth', { selector: 'dt' }).nextElementSibling as HTMLElement
    const value = within(depth).getByText(/^(Names|Text|Text \+ OCR|Meaning on documents|Meaning on all files)$/)
    const note = within(depth).getByText(why)
    expect(value).not.toContain(note)
    expect(note.tagName).toBe('DIV')
  })

  it('says who else can change a folder the Library writes in, and why one is read only', async () => {
    const others = 'Members of the group rc can write in /home/me/data (mode 2775).'
    await renderPage(server({ user: [{ ...BUILT_REMOTE, mine: true, othersWrite: others }] }))
    let row = await waitFor(() => rowOf(BUILT_REMOTE.label))
    expect(within(row).getByText(`${others} The Library writes in it as you, and a write cannot be sent outside it.`)).toBeInTheDocument()
    expect(row.textContent).toContain('read and written as you')
    cleanup()
    const why = `${others.slice(0, -1)}, so it is read only here: another account could send what the Studio writes there elsewhere.`
    await renderPage(server({ user: [{ ...BUILT_REMOTE, readOnlyWhy: why }] }))
    row = await waitFor(() => rowOf(BUILT_REMOTE.label))
    expect(within(row).getByText(why)).toBeInTheDocument()
    expect(row.textContent).not.toContain('written as you')
  })

  it('a copy library whose last look failed says why and stays Ready', async () => {
    const s = server({ libs: [PRIMARY, { ...COPY, build: { ...COPY.build, dirs: 1, files: 1 }, copyOf: { ...COPY.copyOf, error: 'its location, Drop, upload, is no longer in Transfers' } }] })
    await renderPage(s)
    const row = await waitFor(() => rowOf('upload'))
    expect(within(row).getByText('1 folder, 1 file')).toBeInTheDocument()
    expect(within(row).getByText('Ready; the last pass failed')).toBeInTheDocument()
    expect(row.textContent).toMatch(/the last look failed: its location, Drop, upload, is no longer in Transfers/)
  })

  // A look of a copy library ends: the listing has what it found.
  const lookEnds = (s: ReturnType<typeof server>, found: Record<string, unknown>) => {
    s.libs = s.libs.map(l => (l.id === 'upload' ? { ...l, copyOf: { ...COPY.copyOf, checkedAt: '2026-11-16T12:45:00Z', ...found } } : l))
  }
  const updates = (s: ReturnType<typeof server>) => s.calls.filter(c => c.url === '/api/libraries/upload/update').map(c => c.body)

  it('a copy library whose location folder has no files says so, and its Update now looks first: with the files back it asks nothing and the line goes', { timeout: 15_000 }, async () => {
    const s = server({ libs: [PRIMARY, { ...COPY, copyOf: { ...COPY.copyOf, sourceEmpty: true, kept: 3 } }] })
    await renderPage(s)
    const row = await waitFor(() => rowOf('upload'))
    expect(within(row).getByText('Location folder empty')).toBeInTheDocument()
    expect(row.textContent).toContain('The folder at Drop, upload has no files now, so the copy is kept as it was. If it is on a drive that is not connected, connect it, or press Update now to empty the copy.')
    // The drive is connected again: Update now looks, without emptying.
    fireEvent.click(within(row).getByRole('button', { name: 'Update now' }))
    await waitFor(() => expect(updates(s)).toEqual([{}]))
    expect(screen.queryByRole('alertdialog')).toBeNull()
    lookEnds(s, { look: s.looks.at(-1) })
    await waitFor(() => expect(within(rowOf('upload')).getByText('Ready')).toBeInTheDocument(), { timeout: 5000 })
    expect(rowOf('upload').textContent).not.toContain('has no files now')
    expect(screen.queryByRole('alertdialog')).toBeNull()
    expect(updates(s)).toEqual([{}])
  })

  it('Update now asks, with the count, only when its own look finds the location folder empty, and a yes posts empty', { timeout: 15_000 }, async () => {
    const s = server({ libs: [PRIMARY, COPY] })
    await renderPage(s)
    const row = await waitFor(() => rowOf('upload'))
    fireEvent.click(within(row).getByRole('button', { name: 'Update now' }))
    await waitFor(() => expect(updates(s)).toEqual([{}]))
    expect(screen.queryByRole('alertdialog')).toBeNull()
    lookEnds(s, { look: s.looks.at(-1), sourceEmpty: true, kept: 3 })
    const ask = await screen.findByRole('alertdialog', { name: 'Update upload?' }, { timeout: 5000 })
    expect(ask.textContent).toContain('The folder at Drop, upload has no files now, so Update now deletes the copy\'s 3 files and empties the index of upload; if it is on a drive that is not connected, connect the drive instead.')
    fireEvent.click(within(ask).getByRole('button', { name: 'Cancel' }))
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
    expect(updates(s)).toEqual([{}])
    expect(within(rowOf('upload')).getByText('Location folder empty')).toBeInTheDocument()
    // Pressed again, its look finds the folder still empty: asked again,
    // and the yes posts empty.
    fireEvent.click(within(rowOf('upload')).getByRole('button', { name: 'Update now' }))
    await waitFor(() => expect(updates(s)).toEqual([{}, {}]))
    lookEnds(s, { look: s.looks.at(-1), sourceEmpty: true, kept: 3 })
    fireEvent.click(within(await screen.findByRole('alertdialog', { name: 'Update upload?' }, { timeout: 5000 })).getByRole('button', { name: 'Update now' }))
    await waitFor(() => expect(updates(s)).toEqual([{}, {}, { empty: true }]))
  })

  it('a look that is not this page\'s press asks nothing: a timed look, or another page\'s Update now', { timeout: 15_000 }, async () => {
    // Another page pressed, and its look found the folder empty.
    const s = server({ libs: [PRIMARY, { ...COPY, copyOf: { ...COPY.copyOf, sourceEmpty: true, kept: 3, look: 'look-elsewhere' } }] })
    await renderPage(s)
    await waitFor(() => rowOf('upload'))
    expect(within(rowOf('upload')).getByText('Location folder empty')).toBeInTheDocument()
    // This page presses, and a timed look's result is what the listing
    // has when the look ends: its own look did not run.
    fireEvent.click(within(rowOf('upload')).getByRole('button', { name: 'Update now' }))
    await waitFor(() => expect(updates(s)).toEqual([{}]))
    lookEnds(s, { sourceEmpty: true, kept: 3 })
    await waitFor(() => expect(within(rowOf('upload')).getByText('Location folder empty')).toBeInTheDocument(), { timeout: 5000 })
    await new Promise(r => setTimeout(r, 300))
    expect(screen.queryByRole('alertdialog')).toBeNull()
    expect(updates(s)).toEqual([{}])
  })

  it('Update now on a copy library whose location has files asks nothing and posts no empty', async () => {
    const s = server({ libs: [PRIMARY, COPY] })
    await renderPage(s)
    const row = await waitFor(() => rowOf('upload'))
    fireEvent.click(within(row).getByRole('button', { name: 'Update now' }))
    await waitFor(() => expect(posted(s, '/api/libraries/upload/update')).toHaveLength(1))
    expect(screen.queryByRole('alertdialog')).toBeNull()
    expect(s.calls.find(c => c.url === '/api/libraries/upload/update')?.body).toEqual({})
  })

  it('indexes a bucket of an rclone remote from its listing', async () => {
    const s = server({ ssh: true, canBuild: true, rclone: true })
    await renderPage(s)
    await waitFor(() => rowOf('Notes'))
    fireEvent.click(screen.getByRole('button', { name: 'Add a library' }))
    await chooseComputer('A bucket')
    fireEvent.click(await screen.findByRole('button', { name: 'About adding a library' }))
    expect(await screen.findByText(/any S3 compatible store, AWS or on premises/)).toBeInTheDocument()
    closeMenu()
    // Only rclone remotes are offered: not an SFTP host, not a library.
    await waitFor(() => expect(s.calls.some(c => c.url === '/api/transfers/locations')).toBe(true))
    await pickOption('Remote', 'store', ['Drop', 'Notes'])
    fireEvent.click(await screen.findByRole('button', { name: 'upload/' }))
    expect(await screen.findByText('store/upload')).toBeInTheDocument()
    expect(screen.getByText('No folders in it; 1 object.')).toBeInTheDocument()
    // What the listing reads and costs is said before anything is listed.
    expect(screen.getByText(/one fast list, about one request per 1,000 objects/)).toBeInTheDocument()
    expect(screen.getByText(/No object is read to index it/)).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'List and index' }))
    await waitFor(() => expect(posted(s, '/api/libraries/bucket')).toHaveLength(1))
    expect(posted(s, '/api/libraries/bucket')[0].body).toEqual({ location: 'rclone:store', path: 'upload', every: 1440 })
    const row = await waitFor(() => rowOf('research'))
    expect(within(row).getByText('Index of store, research, from its listing')).toBeInTheDocument()
    // Its name is marked as a bucket's, beside the name the pencil renames.
    expect(row.querySelector('h2.lib-name')).toHaveTextContent(/^research \(bucket\)/)
    expect(within(row).getByText('Listing and indexing')).toBeInTheDocument()
  })

  it('an ACTIVATE bucket\'s endpoint is chosen from the administrator\'s list where people sign in', async () => {
    const pw = { ...BUCKET, bucket: { ...BUCKET.bucket!, location: 'pw://ada/papers', csp: 'aws', region: 'us-east-1' } }
    const s = server({ libs: [PRIMARY, pw], canBuild: false, endpoints: ['https://s3.gateway.example.com'] })
    await renderPage(s)
    const row = await waitFor(() => rowOf('research'))
    expect(within(row).queryByRole('textbox', { name: 'Endpoint of research' })).toBeNull()
    await pickOption('Endpoint of research', 's3.gateway.example.com')
    await waitFor(() => expect(s.calls.find(c => c.method === 'PUT' && c.url === '/api/libraries/research/bucket')?.body).toEqual({ endpoint: 'https://s3.gateway.example.com' }))
  })

  it('an ACTIVATE bucket has no endpoint to choose where the administrator lists none', async () => {
    const pw = { ...BUCKET, bucket: { ...BUCKET.bucket!, location: 'pw://ada/papers', csp: 'aws', region: 'us-east-1' } }
    await renderPage(server({ libs: [PRIMARY, pw], canBuild: false }))
    const row = await waitFor(() => rowOf('research'))
    expect(within(row).queryByLabelText('Endpoint of research')).toBeNull()
  })

  it('a bucket library says what it holds and what a listing costs, lists again when asked, and takes another interval', async () => {
    const s = server({ libs: [PRIMARY, BUCKET] })
    await renderPage(s)
    const row = await waitFor(() => rowOf('research'))
    expect(within(row).getByText('Ready')).toBeInTheDocument()
    expect(row.textContent).toMatch(/2,500,000 objects, 3(\.0)? TB, listed /)
    expect(row.textContent).toContain('2,500 list requests a listing, about $0.01 at S3 Standard prices, about $9.00 a month at this interval')
    // A bucket stays at names for now: no depth to choose.
    expect(within(row).queryByRole('combobox', { name: /depth/i })).toBeNull()
    fireEvent.click(within(row).getByRole('button', { name: 'List again' }))
    await waitFor(() => expect(posted(s, '/api/libraries/research/rebuild')).toHaveLength(1))
    await pickOption('How often research is listed again', 'Once a day')
    await waitFor(() => expect(s.calls.find(c => c.method === 'PUT' && c.url === '/api/libraries/research/bucket')?.body).toEqual({ every: 1440 }))
    await moreAction('research', 'Remove')
    const ask = await screen.findByRole('alertdialog', { name: 'Remove research?' })
    expect(ask.textContent).toMatch(/Its index, which .* keeps in a folder of its own, is deleted\. The objects in store, research are not touched\./)
  })

  it('a bucket library whose last listing failed says why and stays Ready', async () => {
    const s = server({ libs: [PRIMARY, { ...BUCKET, bucket: { ...BUCKET.bucket, provider: 'Minio', error: 'rclone: directory not found' } }] })
    await renderPage(s)
    const row = await waitFor(() => rowOf('research'))
    expect(within(row).getByText('Ready; the last listing failed')).toBeInTheDocument()
    expect(row.textContent).toContain('the last listing failed: rclone: directory not found')
    expect(row.textContent).toContain("2,500 list requests a listing; Minio's own request prices apply, and a store on premises has none")
  })

  it('removing a built library whose index the Studio keeps is red and asks as an alert', async () => {
    const s = server({ libs: [PRIMARY, { ...BUILT_HERE, build: { ...BUILT_HERE.build, managed: true, state: 'ready', files: 40, dirs: 6, builtAt: '2026-10-20T00:00:00Z', progress: null } }] })
    await renderPage(s)
    const row = await waitFor(() => rowOf('Papers'))
    expect(row).toBeInTheDocument()
    const remove = await moreAction('Papers', 'Remove')
    expect(remove.className).toMatch(/error/)
    const ask = await screen.findByRole('alertdialog', { name: 'Remove Papers?' })
    expect(ask.textContent).toMatch(/Its index, which .* keeps in a folder of its own, is deleted\. The files in \/home\/u\/papers are not touched/)
    fireEvent.click(within(ask).getByRole('button', { name: 'Cancel' }))
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
    expect(s.calls.some(c => c.method === 'DELETE')).toBe(false)
  })

  it('a library added elsewhere, such as the Library page\'s dialog, joins the list at once with its progress', async () => {
    const s = server({ libs: [PRIMARY] })
    await renderPage(s)
    await waitFor(() => rowOf('Notes'))
    expect(screen.queryByText('Papers', { selector: '.lib-name' })).toBeNull()
    s.libs = [...s.libs, BUILT_HERE]
    const { libraryAdded } = await import('../src/libraryWatch')
    libraryAdded()
    const row = await waitFor(() => rowOf('Papers'))
    expect(within(row).getByText('Building')).toBeInTheDocument()
    expect(row.textContent).toContain('120 folders')
  })

  it('says what the last pass left unread, and downloads a cloud folder\'s online only files when asked', async () => {
    const ready = { ...BUILT_HERE.build, state: 'ready', files: 40, dirs: 6, builtAt: '2026-10-20T00:00:00Z', progress: null }
    const s = server({ libs: [PRIMARY, { ...BUILT_HERE, build: { ...ready, unread: 3, onlineOnly: 1250 } }] })
    await renderPage(s)
    const row = await waitFor(() => rowOf('Papers'))
    expect(row.textContent).toContain('3 documents could not be read; the index log names them.')
    expect(row.textContent).toContain('1,250 files are online only: indexed by name, not downloaded.')
    fireEvent.click(within(row).getByRole('button', { name: 'Download and read them' }))
    await waitFor(() => expect(s.calls.find(c => c.method === 'PUT' && c.url === '/api/libraries/papers/download')?.body).toEqual({ download: true }))
  })

  it('a cloud storage folder keeps its download switch with nothing online only, both ways', async () => {
    const ready = { ...BUILT_HERE.build, state: 'ready', files: 40, dirs: 6, builtAt: '2026-10-20T00:00:00Z', progress: null }
    const s = server({ libs: [PRIMARY, { ...BUILT_HERE, build: { ...ready, cloud: true, download: true } }, { ...BUILT_HERE, id: 'local', label: 'Local', build: ready }] })
    await renderPage(s)
    const row = await waitFor(() => rowOf('Papers'))
    expect(row.textContent).toContain('Files kept online only are downloaded and read.')
    fireEvent.click(within(row).getByRole('button', { name: 'Stop downloading' }))
    await waitFor(() => expect(rowOf('Papers').textContent).toContain('Files kept online only are indexed by name, not downloaded.'))
    expect(s.calls.find(c => c.method === 'PUT' && c.url === '/api/libraries/papers/download')?.body).toEqual({ download: false })
    fireEvent.click(within(rowOf('Papers')).getByRole('button', { name: 'Download and read them' }))
    await waitFor(() => expect(rowOf('Papers').textContent).toContain('Files kept online only are downloaded and read.'))
    expect(s.calls.filter(c => c.method === 'PUT' && c.url === '/api/libraries/papers/download').map(c => c.body)).toEqual([{ download: false }, { download: true }])
    // A folder that is not a cloud provider's, with nothing online only, has no switch.
    expect(within(rowOf('Local')).queryByRole('button', { name: /Download and read them|Stop downloading/ })).toBeNull()
  })

  it('names the documents a pass could not read, with why, one click from the note', async () => {
    const files = Array.from({ length: 50 }, (_, i) => ({ path: `Reports/r${String(i).padStart(2, '0')}.docx`, reason: 'password protected' }))
    files[1] = { path: 'Q3 plan.pdf', reason: 'could not be downloaded from the provider' }
    const ready = { ...BUILT_HERE.build, state: 'ready', files: 40, dirs: 6, builtAt: '2026-10-20T00:00:00Z', progress: null }
    await renderPage(server({ libs: [PRIMARY, { ...BUILT_HERE, build: { ...ready, unread: 53, unreadFiles: files } }] }))
    const row = await waitFor(() => rowOf('Papers'))
    const summary = within(row).getByText('53 documents could not be read')
    expect(within(row).getByRole('list', { name: '53 documents not read', hidden: true })).not.toBeVisible()
    fireEvent.click(summary)
    const list = within(row).getByRole('list', { name: '53 documents not read' })
    expect(list.children).toHaveLength(50)
    expect(list.children[0].textContent).toBe('Reports/r00.docx: password protected')
    expect(list.children[1].textContent).toBe('Q3 plan.pdf: could not be downloaded from the provider')
    expect(row.textContent).toContain('And 3 more; the index log names them.')
  })

  it('says in one line when documents were read but their text is not in the index', async () => {
    // A share read file by file, whose folders the index then left out:
    // Ready, yet nothing it read would be found by its words.
    const ready = { ...BUILT_HERE.build, state: 'ready', files: 7, dirs: 6, builtAt: '2026-10-20T00:00:00Z', progress: null, share: 'smbfs' }
    await renderPage(server({ libs: [PRIMARY, { ...BUILT_HERE, build: { ...ready, unread: 1, unreadFiles: [{ path: 'Budgets/q4.xlsx', reason: 'no permission to open it' }], notIndexed: 3 } }] }))
    const row = await waitFor(() => rowOf('Papers'))
    expect(row.textContent).toContain('3 documents were read, but their text is not in the index; the index log says why.')
    expect(within(row).getByText('1 document could not be read')).toBeInTheDocument()
  })

  it('a library built here says what it leaves out, and opens its own log', async () => {
    const ready = { ...BUILT_HERE.build, state: 'ready', files: 7, dirs: 6, builtAt: '2026-10-20T00:00:00Z', progress: null }
    await renderPage(server({ libs: [PRIMARY, { ...BUILT_HERE, build: ready }] }))
    const row = await waitFor(() => rowOf('Papers'))
    await waitFor(() => expect(row.textContent).toContain('2 folder names, 1 file type, its own file types'))
    expect(within(row).getByRole('button', { name: 'Change what Papers leaves out' })).toBeInTheDocument()
    expect(within(row).getByRole('button', { name: 'View the log of Papers' })).toBeInTheDocument()
  })

  it('a built library rebuilds from its row', async () => {
    const s = server({ libs: [PRIMARY, { ...BUILT_HERE, build: { ...BUILT_HERE.build, state: 'ready', files: 40, dirs: 6, builtAt: '2026-10-20T00:00:00Z', progress: null } }] })
    await renderPage(s)
    const row = await waitFor(() => rowOf('Papers'))
    expect(within(row).getByText('Ready')).toBeInTheDocument()
    expect(within(row).getByText('6 folders, 40 files')).toBeInTheDocument()
    fireEvent.click(within(row).getByRole('button', { name: 'Rebuild' }))
    await waitFor(() => expect(posted(s, '/api/libraries/papers/rebuild')).toHaveLength(1))
  })

  it('Rebuild of a copy says it started, and then that it failed where it failed at once, with what was said', async () => {
    const s = server({ libs: [PRIMARY, COPY] })
    s.rebuildJob = { id: 41, state: 'error', error: 'copying from Drop, upload: Drop cannot be reached: me@drop: Permission denied (publickey).' }
    await renderPage(s)
    const ui = await import('@parallelworks/ui')
    const success = vi.spyOn(ui.toast, 'success')
    const info = vi.spyOn(ui.toast, 'info')
    const error = vi.spyOn(ui.toast, 'error')
    const row = await waitFor(() => rowOf('upload'))
    fireEvent.click(within(row).getByRole('button', { name: 'Rebuild' }))
    await waitFor(() => expect(info).toHaveBeenCalledWith('Rebuilding upload.'))
    await waitFor(() => expect(error).toHaveBeenCalledWith(expect.stringMatching(/^The rebuild of upload failed: copying from Drop, upload: .*Permission denied/)), { timeout: 5000 })
    expect(success).not.toHaveBeenCalled()
  })

  it('Rebuild that goes through says so once it is done', async () => {
    const s = server({ libs: [PRIMARY, { ...BUILT_HERE, build: { ...BUILT_HERE.build, state: 'ready', files: 40, dirs: 6, builtAt: '2026-10-20T00:00:00Z', progress: null } }] })
    s.rebuildJob = { id: 42, state: 'done' }
    await renderPage(s)
    const success = vi.spyOn((await import('@parallelworks/ui')).toast, 'success')
    fireEvent.click(within(await waitFor(() => rowOf('Papers'))).getByRole('button', { name: 'Rebuild' }))
    await waitFor(() => expect(success).toHaveBeenCalledWith('Rebuilt Papers.'), { timeout: 5000 })
    expect(success).not.toHaveBeenCalledWith('Rebuilding Papers.')
  })

  it('sets the depth per library the Studio builds; an index it only reads shows what it has', async () => {
    const s = server({ libs: [PRIMARY, { ...BUILT_HERE, depth: 'ocr', build: { ...BUILT_HERE.build, state: 'ready', files: 40, dirs: 6, builtAt: '2026-10-20T00:00:00Z', progress: null } }, SITE] })
    await renderPage(s)
    const success = vi.spyOn((await import('@parallelworks/ui')).toast, 'success')
    const row = await waitFor(() => rowOf('Papers'))
    const select = within(row).getByRole('combobox', { name: 'Index depth of Papers' })
    expect(select).toHaveTextContent('Text + OCR')
    fireEvent.click(select)
    const options = await screen.findAllByRole('option')
    expect(options.map(o => o.textContent)).toEqual(['Names', 'Text', 'Text + OCR', 'Meaning on documents', 'Meaning on all files', 'Meaning on whole files'])
    const all = options.find(o => o.textContent === 'Meaning on all files')!
    fireEvent.pointerDown(all)
    fireEvent.click(all)
    await waitFor(() => expect(s.calls.find(c => c.method === 'PUT' && c.url === '/api/libraries/papers/depth')?.body).toEqual({ depth: 'meaning-full' }))
    await waitFor(() => expect(within(rowOf('Papers')).getByRole('combobox', { name: 'Index depth of Papers' })).toHaveTextContent('Meaning on all files'))
    // Built here, the sync applies it: no rebuild is asked for.
    await waitFor(() => expect(success).toHaveBeenCalledWith('Papers: Meaning on all files. It is applied in the background now.'))
    expect(posted(s, '/api/libraries/papers/rebuild')).toHaveLength(0)
    expect(screen.queryByRole('button', { name: 'Rebuild now' })).toBeNull()
    expect(within(rowOf('Papers')).queryByText(/^Depth changed/)).toBeNull()
    expect(within(rowOf('Site index')).queryByRole('combobox')).toBeNull()
    expect(within(rowOf('Site index')).getByText('as built')).toBeInTheDocument()
    expect(screen.getByText(/Depth is how far an index goes/)).toBeInTheDocument()
  })

  it('an index it only reads with vectors in GUFI\'s external databases alone says it is searched by meaning', async () => {
    const GUFI_FORMAT = { ...SITE, id: 'gufi-format', label: 'GUFI format', indexRoot: '/data/gufi-format', caps: { index: true, fullText: true, vectors: false, extVectors: true } }
    const s = server({ libs: [PRIMARY, SITE, GUFI_FORMAT] })
    await renderPage(s)
    const row = await waitFor(() => rowOf('GUFI format'))
    expect(within(row).getByText('Names, metadata, text and meaning')).toBeInTheDocument()
    expect(within(row).getByText('Text and meaning')).toBeInTheDocument()
    // One with no vectors anywhere still says text alone.
    expect(within(rowOf('Site index')).getByText('Names, metadata and text')).toBeInTheDocument()
  })

  it('an index connected over ssh or pw ssh that is still being counted says so, and not that it has no text', async () => {
    const COUNTING_SSH = { ...SSH, directories: null, files: null, counting: true }
    const COUNTING_PW = { ...CLUSTER, id: 'u-c1-big', label: 'big on c1', existing: true, state: 'ready', run: null, indexRoot: '/scratch/big-index', counting: true }
    const s = server({ platform: true, libs: [PRIMARY, SITE], user: [COUNTING_SSH, COUNTING_PW] })
    await renderPage(s)
    for (const name of ['index on box', 'big on c1']) {
      const row = await waitFor(() => rowOf(name))
      expect(within(row).getByText(/counting the whole index/)).toBeInTheDocument()
      expect(within(row).getByText('Being counted; searched by words and meaning meanwhile')).toBeInTheDocument()
      expect(within(row).getByText('Being counted')).toBeInTheDocument()
      expect(within(row).queryByText('Names and metadata')).toBeNull()
      expect(within(row).queryByText('as built')).toBeNull()
    }
    // Once counted, it says what it holds again.
    s.user = [{ ...SSH }]
    cleanup()
    await renderPage(s)
    const row = await waitFor(() => rowOf('index on box'))
    expect(within(row).queryByText(/counting the whole index/)).toBeNull()
    expect(within(row).getByText('Names and metadata')).toBeInTheDocument()
  })

  describe('a new depth on a library built on a remote system', () => {
    const OVER_SSH = {
      ...BUILT_REMOTE, indexRoot: '/home/me/.activate-studio/indexes/data-1a2b3c4d/data', state: 'ready', directories: 6, files: 40, builtAt: '2026-10-20T00:00:00Z', progress: null,
      depth: 'ocr', builtDepth: 'ocr', buildingDepth: null,
    }
    const OVER_PW = { ...OVER_SSH, id: 'u-c1-data', label: 'data on c1', transport: 'pw', site: 'c1', destination: null, port: null }
    const pick = async (name: string, stop: string) => {
      fireEvent.click(within(rowOf(name)).getByRole('combobox', { name: `Index depth of ${name}` }))
      const option = (await screen.findAllByRole('option')).find(o => o.textContent === stop)!
      fireEvent.pointerDown(option)
      fireEvent.click(option)
    }
    const open = async (lib: Record<string, unknown>) => {
      const s = server({ libs: [PRIMARY], user: [lib] })
      await renderPage(s)
      await waitFor(() => rowOf(String(lib.label)))
      return s
    }

    it.each([['ssh', OVER_SSH], ['pw ssh', OVER_PW]])('over %s it offers to rebuild, says what that does, and Rebuild now starts it', async (_over, lib) => {
      const s = await open(lib)
      await pick(lib.label, 'Meaning on all files')
      await screen.findByText('Rebuild at Meaning on all files?')
      const choice = detailOf(lib.label)
      expect(choice).toHaveTextContent('The current index keeps answering searches until the new one replaces it.')
      expect(choice).toHaveTextContent('about three times as long as on documents')
      expect(posted(s, `/api/user-libraries/${lib.id}/refresh`)).toHaveLength(0)
      s.user = [{ ...s.user[0], state: 'updating', buildingDepth: 'meaning-full', progress: { phase: 'Indexing folders', done: 0, total: 0, current: null } }]
      fireEvent.click(within(choice).getByRole('button', { name: 'Rebuild now' }))
      await waitFor(() => expect(posted(s, `/api/user-libraries/${lib.id}/refresh`)).toHaveLength(1))
      await waitFor(() => expect(screen.queryByText('Rebuild at Meaning on all files?')).toBeNull())
      // The row says so until that build finishes, and then stops.
      expect(within(rowOf(lib.label)).getByText('Depth changed, applies when this build finishes')).toBeInTheDocument()
      s.user = [{ ...s.user[0], state: 'ready', builtDepth: 'meaning-full', buildingDepth: null, progress: null }]
      await waitFor(() => expect(within(rowOf(lib.label)).queryByText(/^Depth changed/)).toBeNull(), { timeout: 4000 })
    })

    it('Later leaves a note on the row, which is there when the page is opened again, until a build at that depth finishes', async () => {
      const s = await open(OVER_SSH)
      await pick('data on box', 'Meaning on documents')
      fireEvent.click(await screen.findByRole('button', { name: 'Later' }))
      await waitFor(() => expect(screen.queryByRole('button', { name: 'Rebuild now' })).toBeNull())
      expect(posted(s, `/api/user-libraries/${OVER_SSH.id}/refresh`)).toHaveLength(0)
      expect(within(rowOf('data on box')).getByText('Depth changed, Rebuild to apply')).toBeInTheDocument()

      cleanup()
      await renderPage(s)
      await waitFor(() => expect(within(rowOf('data on box')).getByText('Depth changed, Rebuild to apply')).toBeInTheDocument())
      expect(screen.queryByRole('button', { name: 'Rebuild now' })).toBeNull()

      cleanup()
      s.user = [{ ...s.user[0], builtDepth: 'meaning-documents' }]
      await renderPage(s)
      await waitFor(() => rowOf('data on box'))
      expect(within(rowOf('data on box')).queryByText(/^Depth changed/)).toBeNull()
    })

    it('the row\'s own Rebuild answers the choice too', async () => {
      const s = await open(OVER_SSH)
      await pick('data on box', 'Meaning on documents')
      await screen.findByRole('button', { name: 'Rebuild now' })
      fireEvent.click(within(rowOf('data on box')).getByRole('button', { name: 'Rebuild' }))
      await waitFor(() => expect(posted(s, `/api/user-libraries/${OVER_SSH.id}/refresh`)).toHaveLength(1))
      await waitFor(() => expect(screen.queryByRole('button', { name: 'Rebuild now' })).toBeNull())
    })

    it('after a failed rebuild the note stays', async () => {
      await open({ ...OVER_SSH, depth: 'meaning-full', error: 'gufi_dir2index failed' })
      const row = rowOf('data on box')
      expect(within(row).getByText('Ready; the last build failed')).toBeInTheDocument()
      expect(within(row).getByText('Depth changed, Rebuild to apply')).toBeInTheDocument()
    })

    it('with a build running, it says the change waits for the next one and offers no rebuild', async () => {
      const s = await open({ ...OVER_SSH, state: 'updating', buildingDepth: 'ocr', progress: { phase: 'Extracting text', done: 0, total: 0, current: null } })
      await pick('data on box', 'Meaning on documents')
      await waitFor(() => expect(screen.getByText('Meaning on documents applies to the next build')).toBeInTheDocument())
      expect(detailOf('data on box')).toHaveTextContent('A build is running on')
      expect(screen.queryByRole('button', { name: 'Rebuild now' })).toBeNull()
      expect(within(rowOf('data on box')).getByText('Depth changed, applies at the next Rebuild')).toBeInTheDocument()
      expect(posted(s, `/api/user-libraries/${OVER_SSH.id}/refresh`)).toHaveLength(0)
    })

    it('a lower depth is offered too, without saying search needs it', async () => {
      await open({ ...OVER_SSH, depth: 'meaning-full', builtDepth: 'meaning-full' })
      await pick('data on box', 'Text')
      await screen.findByRole('button', { name: 'Rebuild now' })
      const choice = detailOf('data on box')
      expect(within(choice).getByRole('button', { name: 'Later' })).toBeInTheDocument()
      expect(choice).toHaveTextContent('Search keeps working without a rebuild.')
      expect(choice).not.toHaveTextContent('keeps answering searches until')
    })

    it('a library with no recorded depth is offered a rebuild, and shows no note', async () => {
      await open({ ...OVER_SSH, builtDepth: null })
      expect(within(rowOf('data on box')).queryByText(/^Depth changed/)).toBeNull()
      await pick('data on box', 'Meaning on documents')
      fireEvent.click(await screen.findByRole('button', { name: 'Later' }))
      await waitFor(() => expect(screen.queryByRole('button', { name: 'Rebuild now' })).toBeNull())
      expect(within(rowOf('data on box')).queryByText(/^Depth changed/)).toBeNull()
    })

    it('back at the depth its index has, there is nothing to rebuild', async () => {
      await open({ ...OVER_SSH, depth: 'meaning-documents' })
      expect(within(rowOf('data on box')).getByText('Depth changed, Rebuild to apply')).toBeInTheDocument()
      await pick('data on box', 'Text + OCR')
      await waitFor(() => expect(within(rowOf('data on box')).queryByText(/^Depth changed/)).toBeNull())
      expect(screen.queryByRole('button', { name: 'Rebuild now' })).toBeNull()
    })
  })

  it('a hosted Studio with a platform builds on a cluster through the workflow', async () => {
    const s = server({ platform: true, ssh: false, workflow: true, standalone: false })
    await renderPage(s)
    await waitFor(() => rowOf('Notes'))
    fireEvent.click(screen.getByRole('button', { name: 'Add a library' }))
    // A system is the one place offered with sign-in on, so there is no
    // Where to choose; only the workflow reaches it here, and it only builds.
    await screen.findByLabelText('Directory')
    expect(screen.queryByRole('button', { name: 'This computer' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Connect an index' })).toBeNull()
    await waitFor(() => expect(screen.getByRole('button', { name: 'Build the index' })).toBeEnabled())
    expect(screen.getByLabelText('Directory')).toHaveValue('$WORKDIR')
    fireEvent.click(screen.getByRole('button', { name: 'Build the index' }))
    expect(await screen.findByText('c1 $WORKDIR', { selector: '.lib-name' })).toBeInTheDocument()
    expect(posted(s, '/api/user-libraries')[0].body).toEqual({ site: 'c1', sourceDir: '$WORKDIR', scheduler: null })
  })

  it('adds a GUFI index on this machine, and shows what the server refused', async () => {
    const s = server({ ssh: false, canBuild: true, fail: { 'POST /api/libraries': '/nope does not look like a GUFI index (no db.db at its root)' } })
    await renderPage(s)
    await waitFor(() => rowOf('Notes'))
    fireEvent.click(screen.getByRole('button', { name: 'Add a library' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Connect an existing index' }))
    expect(screen.getByRole('button', { name: 'Connect' })).toBeDisabled()
    await chooseFolder('/nope')
    await checked()
    fireEvent.click(screen.getByRole('button', { name: 'Connect' }))
    expect(await screen.findByText('/nope does not look like a GUFI index (no db.db at its root)')).toBeInTheDocument()

    s.fail = {}
    await chooseFolder('/data/lab')
    await checked()
    fireEvent.change(screen.getByLabelText('Name'), { target: { value: 'Lab' } })
    fireEvent.click(screen.getByRole('button', { name: 'Connect' }))
    expect(await screen.findByText('Lab', { selector: '.lib-name' })).toBeInTheDocument()
    expect(posted(s, '/api/libraries').at(-1)?.body).toEqual({ id: '', label: 'Lab', indexRoot: '/data/lab' })
  })

  it('changes the main folder through a restart and lists the new one', async () => {
    const s = server()
    await renderPage(s)
    fireEvent.click(await screen.findByRole('button', { name: 'Change folder' }))
    const dialog = await screen.findByRole('dialog', { name: 'Change the main folder' })
    expect(await within(dialog).findByText('No folders inside')).toBeInTheDocument()
    expect(within(dialog).getByRole('button', { name: 'Use this folder' })).toBeDisabled()
    fireEvent.click(within(dialog).getByRole('button', { name: 'Up' }))
    fireEvent.click(await within(dialog).findByRole('button', { name: 'Research' }))
    await waitFor(() => expect(within(dialog).getByRole('textbox', { name: 'Folder' })).toHaveValue('/home/u/Research'))
    fireEvent.click(within(dialog).getByRole('button', { name: 'Use this folder' }))
    expect(await within(dialog).findByText('The Studio restarted and now uses /home/u/Research.')).toBeInTheDocument()
    expect(posted(s, '/api/setup/primary-folder')[0].body).toEqual({ path: '/home/u/Research' })
    fireEvent.click(within(dialog).getByRole('button', { name: 'Close' }))
    const main = await waitFor(() => rowOf('Research'))
    expect(within(main).getByText('Not indexed yet')).toBeInTheDocument()
    expect(within(main).getByRole('button', { name: 'Build index' })).toBeInTheDocument()
  })

  it('updates the main folder\'s index, showing each phase with its count, then how long it took', async () => {
    const s = server()
    await renderPage(s)
    fireEvent.click(await screen.findByRole('button', { name: 'Update index' }))
    expect(await screen.findByText('4 of 9 items')).toBeInTheDocument()
    expect(screen.getByText('3 of 3 folders')).toBeInTheDocument()
    expect(screen.getByText('2 of 2 documents · 2 converted')).toBeInTheDocument()
    expect(screen.getAllByRole('progressbar').length).toBeGreaterThan(0)
    expect(within(rowOf('Notes')).getByText('Indexing')).toBeInTheDocument()
    expect(posted(s, '/api/index/build')).toHaveLength(1)
    s.build = 'done'
    expect(await screen.findByText(/Updated the index in 2\.5 s \(names 40 ms, documents 900 ms, text 1\.2 s, meaning 400 ms\), on 8 threads\./)).toBeInTheDocument()
    await waitFor(() => expect(within(rowOf('Notes')).getByText('Ready')).toBeInTheDocument())
  })

  it('stops a running build, and says the index is incomplete', async () => {
    const s = server({ build: 'running' })
    await renderPage(s)
    expect(await within(await waitFor(() => rowOf('Notes'))).findByText('Indexing')).toBeInTheDocument()
    // The row's own Stop, and the one beside the progress, both stop it.
    fireEvent.click(within(rowOf('Notes')).getByRole('button', { name: 'Stop indexing' }))
    await waitFor(() => expect(posted(s, '/api/index/cancel')).toHaveLength(1))
    expect(await within(rowOf('Notes')).findByText('Incomplete')).toBeInTheDocument()
    expect(screen.getByText(/stopped after 2\.5 s/)).toBeInTheDocument()
    expect(within(rowOf('Notes')).getByRole('button', { name: 'Update index' })).toBeInTheDocument()
  })

  it('deletes the index only after a confirmation dialog, from a red button, and never the files', async () => {
    const s = server()
    await renderPage(s)
    await waitFor(() => rowOf('Notes'))
    await within(rowOf('Notes')).findByText('12 files')
    const del = await moreAction('Notes', 'Delete index')
    expect(del.className).toMatch(/error/)
    let dialog = await screen.findByRole('alertdialog', { name: 'Delete the index?' })
    expect(dialog.textContent).toMatch(/The files in the folder are not touched/)
    // Keeping it sends nothing.
    fireEvent.click(within(dialog).getByRole('button', { name: 'Keep it' }))
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
    expect(s.calls.some(c => c.method === 'DELETE')).toBe(false)
    await moreAction('Notes', 'Delete index')
    dialog = await screen.findByRole('alertdialog', { name: 'Delete the index?' })
    fireEvent.click(within(dialog).getByRole('button', { name: 'Delete index' }))
    await waitFor(() => expect(s.calls.filter(c => c.method === 'DELETE').map(c => c.url)).toEqual(['/api/index?confirm=1']))
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
    expect(await within(rowOf('Notes')).findByText('Not indexed yet')).toBeInTheDocument()
    expect(within(rowOf('Notes')).getByRole('button', { name: 'Build index' })).toBeInTheDocument()
  })

  it('shows the index log from the main folder\'s row', async () => {
    const s = server()
    await renderPage(s)
    await waitFor(() => rowOf('Notes'))
    fireEvent.click(await within(detailOf('Notes')).findByRole('button', { name: 'View log' }))
    const dialog = await screen.findByRole('dialog', { name: 'Index log' })
    expect(await within(dialog).findByText(/Updating the index: started on 8 threads/)).toBeInTheDocument()
    expect(within(dialog).getByText('/data/logs/indexing.log')).toBeInTheDocument()
    expect(within(dialog).getByRole('link', { name: 'Open the full log' })).toHaveAttribute('href', '/api/index/log?full=1')
  })

  it('where users sign in, the main folder is listed without folder actions', async () => {
    const s = server({ standalone: false, ssh: false })
    await renderPage(s)
    const main = await waitFor(() => rowOf('Notes'))
    expect(within(main).getByText('Ready')).toBeInTheDocument()
    expect(within(main).queryByRole('button', { name: 'Change folder' })).toBeNull()
    expect(within(main).queryByRole('button', { name: /^(Build|Update|Delete) index/ })).toBeNull()
    // The log is there to read on any Studio, under the row.
    expect(await within(detailOf('Notes')).findByRole('button', { name: 'View log' })).toBeInTheDocument()
    expect(within(main).queryByRole('button', { name: /Delete index|More actions/ })).toBeNull()
    expect(s.calls.some(c => c.url.startsWith('/api/setup/browse'))).toBe(false)
  })
})

describe('a library whose folder or index is gone', () => {
  afterEach(() => { cleanup(); vi.unstubAllGlobals() })
  it('says so on its card, in the line the server has for it', async () => {
    const lib = { ...BUILT_REMOTE, state: 'ready', indexRoot: '/home/me/.activate-studio/indexes/data-1a2b3c4d/data', builtAt: '2026-10-01T00:00:00Z', progress: null, sourceRoot: '/home/me/data' }
    const line = 'Its index /home/me/.activate-studio/indexes/data-1a2b3c4d/data on box is gone. Rebuild makes it again from the folder.'
    const s = server({ user: [lib], gone: [{ id: lib.id, folderGone: false, indexGone: true, line }] })
    await renderPage(s)
    await waitFor(() => expect(rowOf('data on box').textContent).toContain(line))
    expect(rowOf('data on box').textContent).toContain('Index gone')
  })

  // An index connected over ssh, and what the server says of it.
  const CONNECTED = { ...SSH, id: 'u-lab', label: 'lab index', existing: true, indexRoot: '/home/me/labidx/lab' }
  const GONE = { id: 'u-lab', folderGone: false, indexGone: true, line: 'Its index /home/me/labidx/lab on me@box is gone. Remove it from the list, or connect the index again where it is now.' }
  const thereAsks = (s: Server) => s.calls.filter(c => c.url.startsWith('/api/user-libraries/there')).length
  const lastThere = (s: Server) => s.calls.filter(c => c.url.startsWith('/api/user-libraries/there')).at(-1)?.url

  it('an index that cannot be read says so, with no Index gone', async () => {
    const line = 'Its index /home/me/labidx/lab on me@box cannot be read as me: /home/me/labidx does not let that account in. It is not gone; give the account access again, then press Check.'
    await renderPage(server({ user: [CONNECTED], gone: [{ id: 'u-lab', folderGone: false, indexGone: false, indexUnread: true, line }] }))
    await waitFor(() => expect(rowOf('lab index').textContent).toContain(line))
    expect(rowOf('lab index').textContent).toContain('Cannot be read')
    expect(rowOf('lab index').textContent).not.toContain('Index gone')
  })

  it('is looked at again, not kept: after a Check, as Settings is shown and as the window is looked at again', async () => {
    const s = server({ user: [CONNECTED], gone: [GONE] })
    const page = await renderPage(s, false)
    // Hidden Settings, its list read, asks nothing.
    await waitFor(() => rowOf('lab index'))
    expect(thereAsks(s)).toBe(0)
    // Shown: asked, looked at afresh.
    page.shown(true)
    await waitFor(() => expect(rowOf('lab index').textContent).toContain('Index gone'))
    // Settings opened is not something done to the computer: it tries no
    // system that refused the sign-in.
    expect(s.calls.find(c => c.url.startsWith('/api/user-libraries/there'))?.url).toBe('/api/user-libraries/there?fresh=1')
    // Hidden and shown again, as Settings opened again: asked again.
    s.gone = []
    page.shown(false)
    page.shown(true)
    await waitFor(() => expect(rowOf('lab index').textContent).not.toContain('Index gone'))
    expect(thereAsks(s)).toBe(2)
    // Gone again behind its back: Check asks.
    s.gone = [GONE]
    fireEvent.click(within(rowOf('lab index')).getByRole('button', { name: 'Check' }))
    await waitFor(() => expect(rowOf('lab index').textContent).toContain('Index gone'))
    // A Check that passed tries its system again, even one that refused before.
    expect(lastThere(s)).toBe('/api/user-libraries/there?fresh=1&try=u-lab')
    // Back, and the window looked at again: asked, a few seconds after the last ask.
    s.gone = []
    vi.useFakeTimers({ toFake: ['Date'] })
    try {
      vi.setSystemTime(Date.now() + 6_000)
      act(() => { window.dispatchEvent(new Event('focus')) })
      await waitFor(() => expect(rowOf('lab index').textContent).not.toContain('Index gone'))
      // Only looked at: a system that could not be asked is left alone.
      expect(lastThere(s)).toBe('/api/user-libraries/there?fresh=1')
      // At once again: not asked.
      const n = thereAsks(s)
      act(() => { window.dispatchEvent(new Event('focus')) })
      expect(thereAsks(s)).toBe(n)
    } finally { vi.useRealTimers() }
  })

  const REFUSED = 'me@box refused the sign-in over ssh (me@box: Permission denied (publickey)). The Studio does not sign in there again by itself: press Check once the sign-in works, or run ssh -p 2222 me@box in a terminal to see why.'
  const BUILT_THERE = { ...BUILT_REMOTE, state: 'ready', indexRoot: '/home/me/.activate-studio/indexes/data-1a2b3c4d/data', builtAt: '2026-10-01T00:00:00Z', directories: 6, files: 40, progress: null }

  it.each([['built there', BUILT_THERE], ['connected as it is', SSH]])('a page opened while a Check runs says so on the card (%s), and starts none', async (_, lib) => {
    const s = server({ user: [{ ...lib, error: null }], known: { gone: [], unasked: [], checking: [lib.id] } })
    await renderPage(s)
    const { readNow } = await import('../src/live')
    await waitFor(() => expect(within(rowOf(lib.label)).getByText('Checking')).toBeInTheDocument())
    const card = () => within(rowOf(lib.label))
    expect(card().queryByText('Ready')).toBeNull()
    // Neither Check nor Rebuild can start another try meanwhile.
    for (const b of card().getAllByRole('button', { name: /Check|Rebuild/ })) {
      expect(b.hasAttribute('disabled') || b.getAttribute('aria-disabled') === 'true').toBe(true)
      fireEvent.click(b)
    }
    // It ends: what it found is asked for once, with no try of the page's own.
    const asked = s.calls.length
    s.gone = [{ id: lib.id, folderGone: false, indexGone: true, line: 'Its index on me@box is gone.' }]
    s.known = { gone: [], unasked: [], checking: [] }
    await act(async () => { await readNow('/api/user-libraries/known') })
    expect(await card().findByText('Index gone')).toBeInTheDocument()
    expect(card().getByRole('button', { name: 'Check' })).toBeEnabled()
    const after = s.calls.slice(asked)
    expect(after.filter(c => c.url.includes('/there')).map(c => c.url)).toEqual(['/api/user-libraries/there?fresh=1'])
    expect(after.some(c => c.url === '/api/user-libraries')).toBe(true)
    expect(s.calls.filter(c => c.method === 'POST' && /\/(check|refresh)$/.test(c.url))).toEqual([])
  })

  it('a library built on another computer has a Check, which asks its computer again and changes nothing', async () => {
    const s = server({ user: [BUILT_THERE], gone: [{ id: 'u-box-data', folderGone: false, indexGone: false, unreached: 'sign-in', line: REFUSED }] })
    await renderPage(s)
    await waitFor(() => expect(rowOf('data on box').textContent).toContain('Sign-in refused'))
    const row = rowOf('data on box')
    expect(row.textContent).toContain(REFUSED)
    expect(row.textContent).not.toContain('Ready')
    expect(row.textContent).not.toContain('Index gone')
    expect(within(row).getByRole('button', { name: 'Rebuild' })).toBeInTheDocument()
    // Still refused: the card says so, and nothing else is asked of it.
    s.checkSays = REFUSED
    const error = vi.spyOn((await import('@parallelworks/ui')).toast, 'error')
    fireEvent.click(within(row).getByRole('button', { name: 'Check' }))
    await waitFor(() => expect(error).toHaveBeenCalled())
    expect(s.calls.filter(c => c.method === 'POST' && c.url === '/api/user-libraries/u-box-data/check')).toHaveLength(1)
    await waitFor(() => expect(lastThere(s)).toBe('/api/user-libraries/there?fresh=1'))
    expect(rowOf('data on box').textContent).toContain('Sign-in refused')
    // The sign-in works again: the Check passes and the card is Ready.
    s.checkSays = undefined
    s.gone = []
    fireEvent.click(within(rowOf('data on box')).getByRole('button', { name: 'Check' }))
    await waitFor(() => expect(rowOf('data on box').textContent).toContain('Ready'))
    expect(rowOf('data on box').textContent).not.toContain('Sign-in refused')
    // A Check changes nothing: no rebuild, no other write.
    expect(s.calls.filter(c => c.method !== 'GET' && !c.url.endsWith('/check') && c.url.startsWith('/api/user-libraries'))).toEqual([])
  })

  it('a computer that does not answer: Not reachable, and what to do', async () => {
    const line = 'me@box could not be reached (ssh: connect to host box port 2222: Connection refused). Press Check once it is up.'
    await renderPage(server({ user: [BUILT_THERE], gone: [{ id: 'u-box-data', folderGone: false, indexGone: false, unreached: 'answer', line }] }))
    await waitFor(() => expect(rowOf('data on box').textContent).toContain('Not reachable'))
    expect(rowOf('data on box').textContent).toContain(line)
    expect(within(rowOf('data on box')).getByRole('button', { name: 'Check' })).toBeInTheDocument()
  })

  it('a search of it that went through takes Index gone off at once, and one that failed asks again', async () => {
    const s = server({ user: [CONNECTED], gone: [GONE] })
    await renderPage(s)
    await waitFor(() => expect(rowOf('lab index').textContent).toContain('Index gone'))
    // The answer to the ask the search starts is held: the card does not wait for it.
    let release = () => {}
    s.thereHold = new Promise<void>(r => { release = r })
    s.gone = []
    const before = thereAsks(s)
    act(() => tellLastSearch({ 'u-lab': null }))
    expect(rowOf('lab index').textContent).not.toContain('Index gone')
    await waitFor(() => expect(thereAsks(s)).toBe(before + 1))
    expect(lastThere(s)).toBe('/api/user-libraries/there?fresh=1&try=u-lab')
    release()
    s.thereHold = undefined
    // A failed search asks again, and shows what the answer says.
    s.gone = [GONE]
    act(() => tellLastSearch({ 'u-lab': { at: new Date().toISOString(), reason: 'me@box did not answer', partial: false } }))
    await waitFor(() => expect(rowOf('lab index').textContent).toContain('Index gone'))
    // It may have just tried to sign in there: the server does not again.
    expect(lastThere(s)).toBe('/api/user-libraries/there?fresh=1')
    // A search of another library asks nothing.
    const n = thereAsks(s)
    act(() => tellLastSearch({ other: null }))
    expect(thereAsks(s)).toBe(n)
  })

  const READY_HERE = { ...BUILT_HERE, writable: true, writeChoice: { on: true }, build: { ...BUILT_HERE.build, state: 'ready', builtAt: '2026-10-01T00:00:00Z', files: 100, dirs: 3, progress: null } }

  it('a folder on this computer that is not there: the folder and what to do, once, and no Rebuild', async () => {
    const lib = { ...READY_HERE, writable: false, writeChoice: { on: true, why: 'Its folder is not there now: it was moved, renamed or deleted, or its drive is not connected.' }, missing: '/home/u/papers',
      build: { ...READY_HERE.build, error: '/home/u/papers is not a folder any more' } }
    await renderPage(server({ libs: [PRIMARY, lib] }))
    const row = await waitFor(() => rowOf('Papers'))
    expect(within(row).getByText('Folder not found')).toBeInTheDocument()
    expect(within(row).getByTestId('library-missing')).toHaveTextContent('Its folder, /home/u/papers, is not there now: it was moved, renamed or deleted, or its drive is not connected. Put it back or connect the drive, or remove the library. Until then it is not synced, and search finds its files as they were.')
    expect(row.textContent).not.toContain('is not a folder any more')
    expect(within(row).getByRole('button', { name: 'Rebuild' })).toBeDisabled()
    expect(within(row).getByTestId('library-write-why')).toHaveTextContent('Read onlyUntil its folder is back.')
    expect(row.textContent.split('is not there now').length - 1).toBe(1)
  })

  it('a folder found empty: the folder and what to do, once, not as an error, and Rebuild', async () => {
    await renderPage(server({ libs: [PRIMARY, { ...READY_HERE, empty: '/home/u/papers' }] }))
    const row = await waitFor(() => rowOf('Papers'))
    const badge = within(row).getByText('Folder empty')
    expect(badge.closest('[class*="warning"]')).not.toBeNull()
    expect(badge.closest('[class*="error"]')).toBeNull()
    expect(within(row).getByTestId('library-empty')).toHaveTextContent('Its folder, /home/u/papers, is empty now. If it is on a drive that is not connected, connect it. The index is kept as it was; Rebuild empties it.')
    expect(within(row).getByRole('button', { name: 'Rebuild' })).toBeEnabled()
    expect(row.textContent.split('is empty now').length - 1).toBe(1)
  })

  it('a folder found empty that is not the one indexed: read only until its drive is back, said once', async () => {
    const why = '/home/u/papers is empty and is not the folder that was indexed, so its drive is probably not connected. Connect it, or press Rebuild to use the folder as it is.'
    await renderPage(server({ libs: [PRIMARY, { ...READY_HERE, writable: false, empty: '/home/u/papers', emptyOther: true, writeChoice: { on: true, why }, heldWhy: why }] }))
    const row = await waitFor(() => rowOf('Papers'))
    expect(within(row).getByTestId('library-write-why')).toHaveTextContent('Read onlyUntil its drive is connected, or Rebuild uses the folder as it is.')
    expect(row.textContent).not.toContain(why)
    expect(within(row).getByRole('button', { name: 'Rebuild' })).toBeEnabled()
    expect(row.querySelector('.lib-access')).toHaveTextContent('Folder empty')
    expect(row.querySelector('.lib-access')).not.toHaveTextContent('Read only')
  })

  it('the main folder not there: Folder not found, with the folder and what to do', async () => {
    await renderPage(server({ libs: [{ ...PRIMARY, writable: false, missing: '/home/u/Notes' }, READY_HERE] }))
    const main = await waitFor(() => rowOf('Notes'))
    expect(within(main).getByText('Folder not found')).toBeInTheDocument()
    expect(within(main).getByTestId('library-missing')).toHaveTextContent('Its folder, /home/u/Notes, is not there now: it was moved, renamed or deleted, or its drive is not connected. Put it back or connect the drive, or choose another with Change folder. Until then it is not synced, nothing is written in it, and search finds its files as they were.')
  })

  // Put back while the page is open: the listing says so (the page reads
  // it again when the libraries change), and the card follows it, with
  // Update index again, not only once the page is left.
  it('the main folder put back while the page is open: the card follows the listing', async () => {
    const s = server({ libs: [{ ...PRIMARY, writable: false, missing: '/home/u/Notes' }, READY_HERE], primaryThere: false })
    await renderPage(s)
    await waitFor(() => expect(within(rowOf('Notes')).getByText('Folder not found')).toBeInTheDocument())
    expect(within(rowOf('Notes')).queryByRole('button', { name: 'Update index' })).toBeNull()
    s.libs = [PRIMARY, READY_HERE]
    s.primaryThere = true
    window.dispatchEvent(new Event('studio:libraries-changed'))
    await waitFor(() => expect(within(rowOf('Notes')).getByText('Ready')).toBeInTheDocument())
    expect(within(rowOf('Notes')).queryByText('Folder not found')).toBeNull()
    expect(await within(rowOf('Notes')).findByRole('button', { name: 'Update index' })).toBeEnabled()
    // And gone again.
    s.libs = [{ ...PRIMARY, writable: false, missing: '/home/u/Notes' }, READY_HERE]
    s.primaryThere = false
    window.dispatchEvent(new Event('studio:libraries-changed'))
    await waitFor(() => expect(within(rowOf('Notes')).getByText('Folder not found')).toBeInTheDocument())
    await waitFor(() => expect(within(rowOf('Notes')).queryByRole('button', { name: 'Update index' })).toBeNull())
  })

  // Never indexed and not there: nothing was lost, so the listing says it
  // is not made yet rather than missing. Once it is there (made by hand, or
  // by a first write) the card follows, with Build index.
  it('a main folder never indexed that appears while the page is open: the card follows the listing', async () => {
    const notIndexed = { ...PRIMARY, caps: caps(false) }
    const s = server({ libs: [{ ...notIndexed, notMade: '/home/u/Notes' }, READY_HERE], primaryThere: false, indexed: false })
    await renderPage(s)
    await waitFor(() => expect(within(rowOf('Notes')).getByText('Folder not found')).toBeInTheDocument())
    expect(within(rowOf('Notes')).queryByRole('button', { name: 'Build index' })).toBeNull()
    s.libs = [notIndexed, READY_HERE]
    s.primaryThere = true
    window.dispatchEvent(new Event('studio:libraries-changed'))
    await waitFor(() => expect(within(rowOf('Notes')).getByText('Not indexed yet')).toBeInTheDocument())
    expect(await within(rowOf('Notes')).findByRole('button', { name: 'Build index' })).toBeEnabled()
  })

  it('the main folder found empty: said on its card, not as an error', async () => {
    await renderPage(server({ libs: [{ ...PRIMARY, empty: '/home/u/Notes' }, READY_HERE] }))
    const main = await waitFor(() => rowOf('Notes'))
    const badge = within(main).getByText('Folder empty')
    expect(badge.closest('[class*="error"]')).toBeNull()
    expect(within(main).getByTestId('library-empty')).toHaveTextContent(/^Its folder, \/home\/u\/Notes, is empty now\. If it is on a drive that is not connected, connect it\. The index is kept as it was; .+ empties it\.$/)
    expect(within(rowOf('Papers')).queryByTestId('library-empty')).toBeNull()
  })

  it('a drive inside a library found empty: Ready, with one line naming the folder', async () => {
    await renderPage(server({ libs: [PRIMARY, { ...READY_HERE, heldFolders: ['/home/u/papers/nas'] }] }))
    const row = await waitFor(() => rowOf('Papers'))
    expect(within(row).getByText('Ready')).toBeInTheDocument()
    expect(within(row).getByTestId('library-held')).toHaveTextContent('A folder in it, /home/u/papers/nas, is empty now. If it is on a drive that is not connected, connect it, or press Rebuild to use the folder as it is. Its part of the index is kept as it was.')
    expect(row.querySelector('.lib-access')).toHaveTextContent('Read and write')
  })

  it('more drives inside a library found empty: the first, and how many more', async () => {
    await renderPage(server({ libs: [{ ...PRIMARY, heldFolders: ['/home/u/Notes/nas', '/home/u/Notes/usb', '/home/u/Notes/cam'] }, READY_HERE] }))
    const main = await waitFor(() => rowOf('Notes'))
    expect(within(main).getByText('Ready')).toBeInTheDocument()
    expect(within(main).getByTestId('library-held')).toHaveTextContent('Folders in it, /home/u/Notes/nas and 2 more, are empty now. If they are on drives that are not connected, connect them, or press Update index to use the folder as it is. Their part of the index is kept as it was.')
  })

  it('the main folder held keeps its count, as a folder library\'s card does, and says Folder empty or Folder not found', async () => {
    await renderPage(server({ libs: [{ ...PRIMARY, writable: false, empty: '/home/u/Notes', emptyOther: true, heldWhy: 'held' }, READY_HERE] }))
    const main = await waitFor(() => rowOf('Notes'))
    await waitFor(() => expect(within(main).getByText('12 files')).toBeInTheDocument())
    expect(main.querySelector('.lib-access')).toHaveTextContent('Folder empty')
    cleanup()
    await renderPage(server({ libs: [{ ...PRIMARY, writable: false, missing: '/home/u/Notes' }, READY_HERE] }))
    const gone = await waitFor(() => rowOf('Notes'))
    await waitFor(() => expect(within(gone).getByText('12 files')).toBeInTheDocument())
    expect(gone.querySelector('.lib-access')).toHaveTextContent('Folder not found')
  })

  it('Rebuild on a card whose folder is held asks first, with how many files the index holds', async () => {
    const s = server({ libs: [PRIMARY, { ...READY_HERE, writable: false, empty: '/home/u/papers', emptyOther: true, heldWhy: 'held' }] })
    await renderPage(s)
    const row = await waitFor(() => rowOf('Papers'))
    fireEvent.click(within(row).getByRole('button', { name: 'Rebuild' }))
    const dialog = await screen.findByRole('alertdialog')
    expect(dialog).toHaveTextContent('Its folder is empty now, so Rebuild empties the index of Papers, which holds 100 files; if the folder is on a drive that is not connected, connect the drive instead.')
    expect(posted(s, '/api/libraries/papers/rebuild')).toHaveLength(0)
    fireEvent.click(within(dialog).getByRole('button', { name: 'Rebuild' }))
    await waitFor(() => expect(posted(s, '/api/libraries/papers/rebuild')).toHaveLength(1))
  })

  it('and on a card with a folder in it held, naming that folder', async () => {
    const s = server({ libs: [PRIMARY, { ...READY_HERE, heldFolders: ['/home/u/papers/nas'] }] })
    await renderPage(s)
    const row = await waitFor(() => rowOf('Papers'))
    fireEvent.click(within(row).getByRole('button', { name: 'Rebuild' }))
    const dialog = await screen.findByRole('alertdialog')
    expect(dialog).toHaveTextContent('A folder in it, /home/u/papers/nas, is empty now, so Rebuild empties its part of the index of Papers; if it is on a drive that is not connected, connect the drive instead.')
    fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }))
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
    expect(posted(s, '/api/libraries/papers/rebuild')).toHaveLength(0)
  })

  it('Update index on the main folder held asks first too, with its count; not held, it does not ask', async () => {
    const s = server({ libs: [{ ...PRIMARY, writable: false, empty: '/home/u/Notes', emptyOther: true, heldWhy: 'held' }, READY_HERE] })
    await renderPage(s)
    const main = await waitFor(() => rowOf('Notes'))
    await waitFor(() => expect(within(main).getByText('12 files')).toBeInTheDocument())
    fireEvent.click(within(main).getByRole('button', { name: 'Update index' }))
    const dialog = await screen.findByRole('alertdialog')
    expect(dialog).toHaveTextContent('Its folder is empty now, so Update index empties the index of Notes, which holds 12 files; if the folder is on a drive that is not connected, connect the drive instead.')
    expect(posted(s, '/api/index/build')).toHaveLength(0)
    fireEvent.click(within(dialog).getByRole('button', { name: 'Update index' }))
    await waitFor(() => expect(posted(s, '/api/index/build')).toHaveLength(1))
    cleanup()
    const t = server()
    await renderPage(t)
    const ready = await waitFor(() => rowOf('Notes'))
    fireEvent.click(within(ready).getByRole('button', { name: 'Update index' }))
    await waitFor(() => expect(posted(t, '/api/index/build')).toHaveLength(1))
    expect(screen.queryByRole('alertdialog')).toBeNull()
  })

  it('where people sign in, the main folder found empty says to ask an administrator', async () => {
    await renderPage(server({ standalone: false, signIn: true, libs: [{ ...PRIMARY, empty: '/home/u/Notes' }, READY_HERE] }))
    const main = await waitFor(() => rowOf('Notes'))
    expect(within(main).getByTestId('library-empty')).toHaveTextContent('Its folder, /home/u/Notes, is empty now. If it is on a drive that is not connected, connect it, or ask an administrator to rebuild its index to use the folder as it is. The index is kept as it was.')
  })

  it('a folder it could not read, as Search says it, and the libraries its folder is in', async () => {
    const lib = { ...READY_HERE, unreadable: 'a folder could not be read (permission denied reading /home/u/papers/locked)',
      overlap: [{ library: 'kb', label: 'Notes', path: 'papers', in: true, text: 'This folder is in Notes already, where you can change its files.' }] }
    await renderPage(server({ libs: [{ ...PRIMARY, unreadable: 'a folder could not be read (permission denied reading /home/u/Notes/private)' }, lib] }))
    const row = await waitFor(() => rowOf('Papers'))
    expect(within(row).getByTestId('library-unreadable')).toHaveTextContent('Searched in part: a folder could not be read (permission denied reading /home/u/papers/locked).')
    expect(within(row).getByTestId('library-overlap')).toHaveTextContent('This folder is in Notes already, where you can change its files.')
    expect(within(row).getByText('Ready')).toBeInTheDocument()
    expect(within(row).getByRole('button', { name: 'Rebuild' })).toBeEnabled()
    expect(rowOf('Notes').textContent).toContain('Searched in part: a folder could not be read (permission denied reading /home/u/Notes/private).')
  })

  it('a folder put back since the page loaded: the header reads the listing, and the config is read again', async () => {
    const gone = { ...READY_HERE, writable: false, missing: '/home/u/papers', writeChoice: { on: true, why: 'Its folder is not there now: it was moved, renamed or deleted, or its drive is not connected.' } }
    const s = server({ libs: [PRIMARY, READY_HERE], cfgLibs: [PRIMARY, gone] })
    await renderPage(s)
    const row = await waitFor(() => rowOf('Papers'))
    await waitFor(() => expect(row.querySelector('.lib-access')).toHaveTextContent('Read and write'))
    await waitFor(() => expect(s.calls.filter(c => c.url === '/api/config').length).toBeGreaterThan(1))
  })

  // The folder went away after the card was read: the server refuses a
  // Rebuild or a change of Access with 409, and the card reads the list
  // again, so it says Folder not found and offers neither.
  const GONE_WHY = 'Its folder is not there now: it was moved, renamed or deleted, or its drive is not connected.'
  it.each([
    ['Rebuild', 'POST /api/libraries/papers/rebuild', (row: HTMLElement) => fireEvent.click(within(row).getByRole('button', { name: 'Rebuild' }))],
    ['Access', 'PUT /api/libraries/papers/write', (row: HTMLElement) => fireEvent.click(within(row).getByRole('button', { name: 'Read only' }))],
  ])('a %s refused because its folder went away reads the list again', async (_what, route, act) => {
    const s = server({ libs: [PRIMARY, READY_HERE] })
    await renderPage(s)
    const row = await waitFor(() => rowOf('Papers'))
    await waitFor(() => expect(within(row).getByRole('button', { name: 'Rebuild' })).toBeEnabled())
    const reads = s.calls.filter(c => c.url === '/api/libraries').length
    s.libs = [PRIMARY, { ...READY_HERE, writable: false, missing: '/home/u/papers', writeChoice: { on: true, why: GONE_WHY } }]
    s.refused = { [route]: GONE_WHY }
    act(row)
    await waitFor(() => expect(within(rowOf('Papers')).getByText('Folder not found')).toBeInTheDocument())
    expect(s.calls.filter(c => c.url === '/api/libraries').length).toBeGreaterThan(reads)
    expect(within(rowOf('Papers')).getByRole('button', { name: 'Rebuild' })).toBeDisabled()
  })

  it('a folder there, read and write, says neither', async () => {
    await renderPage(server({ libs: [PRIMARY, READY_HERE] }))
    const row = await waitFor(() => rowOf('Papers'))
    expect(within(row).queryByTestId('library-missing')).toBeNull()
    expect(within(row).queryByTestId('library-unreadable')).toBeNull()
    expect(within(row).queryByTestId('library-overlap')).toBeNull()
    expect(row.textContent).toContain('Read and write')
    expect(row.textContent).not.toContain('Read/write')
  })
})

describe('removing a library from the list', () => {
  afterEach(() => { cleanup(); vi.unstubAllGlobals() })
  /** The names of the items a library's More menu offers, and whether each is enabled. */
  async function menuOf(name: string) {
    fireEvent.click(within(rowOf(name)).getByRole('button', { name: `More actions for ${name}` }))
    const items = await screen.findAllByRole('menuitem')
    return items.map(i => ({ el: i, text: i.textContent ?? '', disabled: i.getAttribute('aria-disabled') === 'true' || i.hasAttribute('data-disabled') }))
  }
  const READY_REMOTE = { ...BUILT_REMOTE, state: 'ready', indexRoot: '/home/me/.activate-studio/indexes/data-1a2b3c4d/data', builtAt: '2026-10-01T00:00:00Z', progress: null,
    indexFolder: '/home/me/.activate-studio/indexes/data-1a2b3c4d', sourceRoot: '/home/me/data' }
  const CONNECTED = { ...CLUSTER, id: 'u-c1-old', label: 'old index', existing: true, state: 'ready', run: null, indexRoot: '/data/old', sourceRoot: null, builtAt: '2026-10-01T00:00:00Z' }

  it('one the Studio built on a remote system is removed with its index, as asked, and never its folder', async () => {
    const s = server({ user: [READY_REMOTE] })
    await renderPage(s)
    await waitFor(() => rowOf('data on box'))
    const items = await menuOf('data on box')
    expect(items.map(i => i.text)).toEqual([expect.stringMatching(/^Remove\s*Stops searching it; its index stays/), expect.stringMatching(/^Remove and delete index/)])
    fireEvent.click(items[1].el)
    const ask = await screen.findByRole('alertdialog', { name: 'Remove data on box and delete its index?' })
    expect(ask.textContent).toMatch(/deletes the index it built in \/home\/me\/\.activate-studio\/indexes\/data-1a2b3c4d on me@box\. The files in \/home\/me\/data are not touched/)
    fireEvent.click(within(ask).getByRole('button', { name: 'Remove and delete' }))
    await waitFor(() => expect(s.calls.some(c => c.method === 'DELETE' && c.url === '/api/user-libraries/u-box-data?index=1')).toBe(true))
    await waitFor(() => expect(screen.queryByText('data on box', { selector: '.lib-name' })).toBeNull())
  })

  it('Remove alone keeps the index there, and says where', async () => {
    const s = server({ user: [READY_REMOTE] })
    await renderPage(s)
    await waitFor(() => rowOf('data on box'))
    const items = await menuOf('data on box')
    fireEvent.click(items[0].el)
    const ask = await screen.findByRole('dialog', { name: 'Remove data on box?' })
    expect(ask.textContent).toMatch(/The index stays where it is, in \/home\/me\/\.activate-studio\/indexes\/data-1a2b3c4d on me@box, and so do the files/)
    fireEvent.click(within(ask).getByRole('button', { name: 'Remove' }))
    await waitFor(() => expect(s.calls.some(c => c.method === 'DELETE' && c.url === '/api/user-libraries/u-box-data')).toBe(true))
  })

  it('an index connected as it is is only taken off the list', async () => {
    const s = server({ platform: true, standalone: false, ssh: false, pw: true, user: [CONNECTED] })
    await renderPage(s)
    await waitFor(() => rowOf('old index'))
    const items = await menuOf('old index')
    expect(items.map(i => i.text)).toEqual([expect.stringMatching(/^Remove\s*Stops searching it/)])
  })

  it('where people sign in, one of the deployment\'s libraries cannot be removed by someone who does not administer it, and says why', async () => {
    const why = 'On a Studio with sign-in, the deployment\'s libraries are removed by its administrators. You can remove your own libraries.'
    const s = server({ standalone: false, libs: [PRIMARY, { ...SITE, removeWhy: why }] })
    await renderPage(s)
    await waitFor(() => rowOf('Site index'))
    const items = await menuOf('Site index')
    expect(items).toHaveLength(1)
    expect(items[0].disabled).toBe(true)
  })

  it('a card says when its index or My library\'s folder is under home on a cloud cluster, and where storage attached to it is', async () => {
    const home = { cluster: 'c1', cloud: true, type: 'aws-slurm', home: '/home/u', homeShared: false, storage: [{ path: '/shared', fs: 'nfs4', kind: 'NFS', folder: '/shared/u' }], suggested: '/shared/u/studio' }
    const mine = { ...CLUSTER, id: 'u-c1-my', label: 'My library', built: true, existing: false, state: 'ready', run: null, space: { account: 'u', acl: true, fs: 'ext4' },
      sourceDir: '/home/u/studio', sourceRoot: '/home/u/studio', indexRoot: '/home/u/.activate-studio/indexes/studio-1/studio', indexFolder: '/home/u/.activate-studio/indexes/studio-1', builtAt: '2026-10-01T00:00:00Z' }
    const kept = { ...mine, id: 'u-c1-kept', label: 'Kept', space: undefined, sourceDir: '/shared/u/data', sourceRoot: '/shared/u/data', indexRoot: '/shared/u/idx/data', indexFolder: '/shared/u/idx' }
    const s = server({ platform: true, standalone: false, ssh: false, pw: true, user: [mine, kept], cloud: { c1: home } })
    await renderPage(s)
    await waitFor(() => expect(rowOf('My library').textContent).toMatch(/Its folder and its index are under home on c1\. c1 is a cloud cluster: home there is on its own disks and can be lost when its nodes are replaced, as for maintenance, and when the cluster is destroyed\. NFS is mounted at \/shared, where \/shared\/u is yours\./))
    expect(rowOf('Kept').textContent).not.toMatch(/under home/)
    // Nowhere better for it: the warning alone.
    expect(within(rowOf('My library')).queryByRole('button', { name: 'Move to /shared' })).toBeNull()
  })

  it('a library being moved says where it goes and how far it is, and no longer that home can be lost', async () => {
    const home = { cluster: 'c1', cloud: true, type: 'aws-slurm', home: '/home/u', homeShared: false, storage: [{ path: '/shared', fs: 'nfs4', kind: 'NFS', folder: '/shared/u' }], suggested: '/shared/u/studio' }
    const index = '/shared/u/.activate-studio/indexes/u-1'
    const lib = { ...CLUSTER, id: 'u-c1-papers', label: 'Papers', built: true, existing: false, state: 'updating', moving: true, run: null, sourceDir: '/home/u/papers', sourceRoot: '/home/u/papers', movingTo: '/shared/u/papers',
      indexRoot: '/home/u/.activate-studio/indexes/u-1/u', indexFolder: index, builtAt: '2026-10-01T00:00:00Z', progress: { phase: 'Copying the index', done: 40, total: 100, current: null } }
    const alone = { ...lib, id: 'u-c1-alone', label: 'Alone', sourceDir: '/shared/u/x', sourceRoot: '/shared/u/x', movingTo: undefined, progress: { phase: 'Checking the copy', done: 0, total: 0, current: null } }
    const built = { ...lib, id: 'u-c1-built', label: 'Built', moving: undefined, movingTo: undefined, progress: { phase: 'Indexing folders', done: 5, total: 0, current: '5 folders' } }
    await renderPage(server({ platform: true, standalone: false, ssh: false, pw: true, user: [lib, alone, built], cloud: { c1: home } }))
    await waitFor(() => expect(rowOf('Built').textContent).toMatch(/under home on c1/))
    expect(rowOf('Papers').textContent).toMatch(/Moving its files to \/shared\/u\/papers and its index to \/shared\/u\/\.activate-studio\/indexes\/u-1\. It is searched where it is/)
    expect(rowOf('Papers').textContent).not.toMatch(/under home/)
    const bar = within(rowOf('Papers')).getByRole('progressbar')
    expect(bar).toHaveAttribute('aria-valuenow', '40')
    expect(rowOf('Papers').textContent).toMatch(/Copying the index.*40%/)
    expect(rowOf('Alone').textContent).toMatch(/Moving its index to \/shared\/u\/\.activate-studio\/indexes\/u-1\. It is searched where it is until the copy is checked\./)
    // A check, and a build, do not say how far they are.
    for (const name of ['Alone', 'Built']) expect(within(rowOf(name)).getByRole('progressbar')).not.toHaveAttribute('aria-valuenow')
  })

  it('a card whose index or folder can be lost with home moves it to /shared at a click, saying where', async () => {
    const home = { cluster: 'c1', cloud: true, type: 'aws-slurm', home: '/home/u', homeShared: false, storage: [{ path: '/shared', fs: 'nfs4', kind: 'NFS', folder: '/shared/u' }], suggested: '/shared/u/studio' }
    const lib = { ...CLUSTER, id: 'u-c1-papers', label: 'Papers', built: true, existing: false, state: 'ready', run: null, sourceDir: '/shared/u', sourceRoot: '/shared/u',
      indexRoot: '/home/u/.activate-studio/indexes/u-1/u', indexFolder: '/home/u/.activate-studio/indexes/u-1', builtAt: '2026-10-01T00:00:00Z' }
    const mine = { ...lib, id: 'u-c1-my', label: 'My library', space: { account: 'u', acl: true, fs: 'ext4' }, sourceDir: '/home/u/studio', sourceRoot: '/home/u/studio' }
    const placed = { ...lib, id: 'u-c1-placed', label: 'Placed', indexRoot: '/home/u/idx/x', indexFolder: '/home/u/idx' }
    const failed = { ...lib, id: 'u-c1-failed', label: 'Failed', error: 'Not moved: There is not enough room on the storage of /shared/u.' }
    const done = { ...lib, id: 'u-c1-done', label: 'Done', sourceDir: '/shared/u/runs', sourceRoot: '/shared/u/runs', indexRoot: '/shared/u/.activate-studio/indexes/runs-1/runs', indexFolder: '/shared/u/.activate-studio/indexes/runs-1', oldFolder: '/home/u/runs' }
    const shared = { ...mine, id: 'u-c1-out', label: 'Shared out' }
    const why = 'It is shared with others. Stop sharing it, move it, then share it again.'
    const index = '/shared/u/.activate-studio/indexes/u-1'
    const s = server({ platform: true, standalone: false, ssh: false, pw: true, user: [lib, mine, placed, failed, done, shared], cloud: { c1: home }, plans: {
      'u-c1-papers': { index, folder: null, why: null }, 'u-c1-my': { index: '/shared/u/.activate-studio/indexes/studio-2', folder: '/shared/u/studio', why: null }, 'u-c1-failed': { index, folder: null, why: null },
      'u-c1-out': { index: '/shared/u/.activate-studio/indexes/studio-2', folder: '/shared/u/studio', why } } })
    await renderPage(s)
    await waitFor(() => expect(rowOf('Papers').textContent).toMatch(/Its index is under home on c1\. c1 is a cloud cluster: home there is on its own disks and can be lost/))
    await waitFor(() => expect(rowOf('Papers').textContent).toMatch(/Its index can be kept in \/shared\/u\/\.activate-studio\/indexes\/u-1\./))
    expect(rowOf('My library').textContent).toMatch(/its files in \/shared\/u\/studio and its index in \/shared\/u\/\.activate-studio\/indexes\/studio-2\./)
    // One the person placed is warned of, and left where it is.
    expect(rowOf('Placed').textContent).toMatch(/Its index is under home on c1/)
    for (const name of ['Placed', 'Done', 'Shared out']) expect(within(rowOf(name)).queryByRole('button', { name: 'Move to /shared' })).toBeNull()
    expect(rowOf('Shared out').textContent).toContain(why)
    expect(rowOf('Failed').textContent).toMatch(/Ready; not moved/)
    expect(rowOf('Failed').textContent).toMatch(/There is not enough room/)
    expect(rowOf('Done').textContent).toMatch(/The folder they were in, \/home\/u\/runs, still holds them, and can be deleted\./)
    fireEvent.click(within(rowOf('Done')).getByRole('button', { name: 'Dismiss' }))
    await waitFor(() => expect(s.calls.some(c => c.method === 'POST' && c.url === '/api/user-libraries/u-c1-done/old-folder')).toBe(true))
    await waitFor(() => expect(within(rowOf('Papers')).getByRole('button', { name: 'Move to /shared' })).toBeEnabled())
    fireEvent.click(within(rowOf('Papers')).getByRole('button', { name: 'Move to /shared' }))
    await waitFor(() => expect(s.calls.some(c => c.method === 'POST' && c.url === '/api/user-libraries/u-c1-papers/move')).toBe(true))
  })
})

// A sync that holds a folder of the main library (a drive inside it that is
// not connected), or finds it back, changes nothing in the index: no job
// runs and nothing is counted. The card's line follows it all the same,
// after Sync now's answer and after a timed sync the index status shows,
// with no reading of its own between syncs.
describe('a held folder\'s line after a sync', () => {
  afterEach(() => { cleanup(); vi.unstubAllGlobals() })
  const HELD = { ...PRIMARY, heldFolders: ['/home/u/Notes/nas'] }
  const reads = (s: Server, path: string) => s.calls.filter(c => c.method === 'GET' && c.url.split('?')[0] === path).length

  it('comes and goes with Sync now\'s answer', async () => {
    const s = server({ lastSweepAt: '2026-12-28T08:00:00Z' })
    await renderPage(s)
    await waitFor(() => expect(within(rowOf('Notes')).getByText('Ready')).toBeInTheDocument())
    expect(within(rowOf('Notes')).queryByTestId('library-held')).toBeNull()
    const { syncIndex } = await import('../src/statusShare')
    s.libs = [HELD, SITE]
    const configs = reads(s, '/api/config')
    await syncIndex()
    await waitFor(() => expect(within(rowOf('Notes')).getByTestId('library-held')).toHaveTextContent('A folder in it, /home/u/Notes/nas, is empty now.'))
    // The switcher, Details and Status read the app's config: read again.
    await waitFor(() => expect(reads(s, '/api/config')).toBeGreaterThan(configs))
    s.libs = [PRIMARY, SITE]
    await syncIndex()
    await waitFor(() => expect(within(rowOf('Notes')).queryByTestId('library-held')).toBeNull())
  })

  it('follows a timed sync the index status shows, and reads nothing more between syncs', async () => {
    const s = server({ lastSweepAt: '2026-12-28T08:00:00Z' })
    await renderPage(s)
    await waitFor(() => expect(within(rowOf('Notes')).getByText('Ready')).toBeInTheDocument())
    // The index status is read every 10 ms here; with no sync, the list is not.
    const statuses = reads(s, '/api/index/status')
    await waitFor(() => expect(reads(s, '/api/index/status')).toBeGreaterThan(statuses + 5))
    const lists = reads(s, '/api/libraries')
    const configs = reads(s, '/api/config')
    await waitFor(() => expect(reads(s, '/api/index/status')).toBeGreaterThan(statuses + 15))
    expect(reads(s, '/api/libraries')).toBe(lists)
    expect(reads(s, '/api/config')).toBe(configs)
    s.libs = [HELD, SITE]
    s.lastSweepAt = '2026-12-28T08:05:00Z'
    await waitFor(() => expect(within(rowOf('Notes')).getByTestId('library-held')).toBeInTheDocument())
    expect(reads(s, '/api/config')).toBeGreaterThan(configs)
    s.libs = [PRIMARY, SITE]
    s.lastSweepAt = '2026-12-28T08:10:00Z'
    await waitFor(() => expect(within(rowOf('Notes')).queryByTestId('library-held')).toBeNull())
  })
})
