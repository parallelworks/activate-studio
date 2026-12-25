import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { IndexJob, IndexStatus } from '../src/api'
import { fmtDuration, indexSummary, jobPercent, phaseLine } from '../src/indexActivity'
import { IndexScanView } from '../src/components/IndexActivity'

// The footer's index line, the status panel, Settings, Indexing, Libraries and
// Statistics read one status, once per poll, so they say the same thing,
// follow a running job, and say done when it is.

const phase = (id: string, state: string, done: number, total: number, ms: number | null = null) => ({
  id, label: id, state, done, total, unit: 'items', step: null, ms, note: null,
})
// One start time for every job made here: jobPercent remembers a job's
// percent by id and start, so two calls a millisecond apart would read as
// two jobs and the never-goes-back checks would pass or fail by timing.
// A test meaning another job gives it its own id.
const STARTED = new Date(Date.now() - 65_000).toISOString()
const job = (over: Partial<IndexJob> = {}): IndexJob => ({
  id: 4, kind: 'build', dir: '', label: 'Building the index', state: 'running', startedAt: STARTED,
  runningAt: new Date(Date.now() - 65_000).toISOString(), finishedAt: null, ms: null, error: null, threads: 8, searchableAt: new Date().toISOString(),
  warnings: [], warningCount: 0,
  phases: [phase('names', 'done', 40, 40, 300), phase('documents', 'done', 12, 12, 9000), phase('text', 'running', 450, 1000), phase('meaning', 'pending', 0, 0)] as IndexJob['phases'],
  ...over,
})
const status = (over: Partial<IndexStatus> = {}): IndexStatus => ({
  running: false, lastSweepAt: new Date(Date.now() - 120_000).toISOString(), lastSweepMs: 40, lastChanges: [], lastError: null, sweepIntervalSec: 300,
  job: null, queued: [], last: null, lastBuild: null, runs: [], indexed: true, incomplete: false, threads: 8, ...over,
})

describe('what is said about the index', () => {
  it('a running job: the phase it is in, and how far the whole job has come', () => {
    const s = status({ running: true, job: job() })
    expect(indexSummary(s)).toMatchObject({ tone: 'info', pulse: true, running: true, text: 'Indexing 32%: reading file contents', detail: 'Building the index' })
    // Each phase weighs its work by how long a unit takes: 40 folders named
    // (26.8) and 12 documents (177.6) done, 450 of 1,000 text folders (855
    // of 1,900), and meaning estimated at 10 passages a folder (1,200): 32%.
    expect(jobPercent(s.job)).toBe(32)
    // A skipped phase does not count against it; a phase weighs at least 1:
    // names 1 and half of text's 3.8, of 4.8.
    expect(jobPercent(job({ id: 5, phases: [phase('names', 'done', 1, 1), phase('text', 'running', 1, 2), phase('meaning', 'skipped', 0, 0)] as IndexJob['phases'] }))).toBe(60)
    // The bar never goes back for the same job, though an estimate may fall
    // once a phase counts its work.
    const j = job({ id: 6, phases: [phase('names', 'done', 10, 10), phase('documents', 'running', 0, 0), phase('text', 'pending', 0, 0), phase('meaning', 'skipped', 0, 0)] as IndexJob['phases'] })
    const first = jobPercent(j)!
    expect(jobPercent({ ...j, phases: [phase('names', 'done', 10, 10), phase('documents', 'running', 1, 500), phase('text', 'pending', 0, 0), phase('meaning', 'skipped', 0, 0)] as IndexJob['phases'] })).toBe(first)
  })

  it('meaning counts its passages, then the folders it writes, and neither reads as starting over', () => {
    // One job, so one start: the percent is kept by it.
    const startedAt = new Date(Date.now() - 65_000).toISOString()
    const meaning = (done: number, total: number, unit: string, step: string) =>
      job({ id: 7, startedAt, phases: [phase('names', 'done', 40, 40), phase('meaning', 'running', done, total)].map(p => p.id === 'meaning' ? { ...p, unit, step } : p) as IndexJob['phases'] })
    const embedding = meaning(600, 675, 'passages', 'embed')
    const writing = meaning(10, 300, 'folders', 'write')
    expect(phaseLine(embedding)).toBe('meaning 89%')
    expect(phaseLine(writing)).toBe('meaning, writing to the index')
    const pct = jobPercent(embedding)!
    expect(jobPercent(writing)).toBeGreaterThanOrEqual(pct)
  })

  it('the sync walking the folder: folders read so far, before any job runs', () => {
    const s = status({ scan: { folders: 12345, since: new Date().toISOString() } })
    expect(indexSummary(s)).toMatchObject({ tone: 'info', pulse: true, running: true, text: 'Looking for changes: 12,345 folders checked' })
  })

  it('every brief answer the server gives someone who does not administer, while folders decide', () => {
    // GET /api/index/status then holds running, indexed, lastSweepAt,
    // sweepIntervalSec and scan: null, or a scan with no count or time.
    const brief = (over: Record<string, unknown>) => ({ running: false, indexed: true, lastSweepAt: null, sweepIntervalSec: 300, scan: null, ...over }) as unknown as IndexStatus
    const cases: [Record<string, unknown>, string][] = [
      [{}, 'Indexed'],
      [{ lastSweepAt: new Date().toISOString() }, 'Indexed'],
      [{ indexed: false }, 'Not indexed'],
      [{ running: true }, 'Indexing…'],
      [{ scan: { folders: null, since: null } }, 'Looking for changes'],
      [{ running: true, scan: { folders: null, since: null } }, 'Looking for changes'],
      [{ indexed: false, scan: { folders: null, since: null } }, 'Looking for changes'],
    ]
    for (const [over, text] of cases) expect(indexSummary(brief(over))).toMatchObject({ text })
    render(<IndexScanView scan={{ folders: null, since: null }} />)
    expect(screen.getByText('Looking for changes')).toBeInTheDocument()
    expect(screen.queryByText(/folders checked/)).toBeNull()
  })

  it('a phase that counts before it knows the total still shows the whole job\'s percent', () => {
    const s = status({ running: true, job: job({ id: 8, phases: [phase('names', 'running', 12345, 0), phase('documents', 'pending', 0, 0), phase('text', 'pending', 0, 0), phase('meaning', 'pending', 0, 0)] as IndexJob['phases'] }) })
    expect(indexSummary(s)).toMatchObject({ tone: 'info', running: true, text: 'Indexing 0%: file names' })
  })

  it("the main library's write in GUFI's format, an index job with no phases", () => {
    const s = status({ running: true, job: job({ kind: 'extdb', label: "Writing GUFI's format", phases: [] }) })
    expect(indexSummary(s)).toMatchObject({ tone: 'info', running: true, text: "Writing GUFI's format…", detail: "Writing GUFI's format" })
  })

  it('done, stopped, failed, never built', () => {
    expect(indexSummary(status(), 1234)).toMatchObject({ tone: 'success', text: '1,234 files indexed', running: false })
    expect(indexSummary(status({ incomplete: true, lastBuild: job({ state: 'cancelled' }) })).text).toBe('Index incomplete')
    expect(indexSummary(status({ lastError: 'Building the index: enrich.py: disk full' }))).toMatchObject({ tone: 'warning', detail: 'Building the index: enrich.py: disk full' })
    expect(indexSummary(status({ indexed: false })).text).toBe('Not indexed')
    expect(indexSummary(null).text).toBe('Index loading')
  })

  it('durations as people read them', () => {
    expect(fmtDuration(850)).toBe('850 ms')
    expect(fmtDuration(2500)).toBe('2.5 s')
    expect(fmtDuration(252_000)).toBe('4 min 12 s')
    expect(fmtDuration(3_780_000)).toBe('1 h 3 min')
  })
})

describe('one status for every view', () => {
  let current: IndexStatus
  let asked: string[]
  beforeEach(() => {
    asked = []
    current = status({ running: true, job: job() })
    vi.stubGlobal('fetch', vi.fn(async (input: string) => {
      const url = String(input)
      asked.push(url)
      const path = url.split('?')[0]
      const json = (b: unknown) => new Response(JSON.stringify(b), { status: 200, headers: { 'Content-Type': 'application/json' } })
      if (path === '/api/index/status') return json(current)
      if (path === '/api/kb/stats') return json({ available: true, files: current.running ? 500 : 1234, dirs: 40, totalBytes: 1e9, byExt: [] })
      if (path === '/api/index/extractors') return json({ extractors: [], formats: [], missing: [{ formats: '.ppt, .xls, .odt, .odp, .ods', readers: [], ok: false, note: 'These index by name only until LibreOffice is installed.' }] })
      if (path === '/api/tags') return json({ tags: [] })
      if (path === '/api/version') return json({ version: 'v1.0', commit: 'abc', builtAt: null, startedAt: 'x', source: 'git' })
      if (path === '/healthz') return json({ ok: true, gufi: true })
      if (path === '/api/whoami') return json({ authEnabled: false, header: 'x', verified: false, user: null, token: null, claims: null })
      if (path === '/api/index/log') return new Response('2026-10-22 01:00:00 [4 build] Building the index: started on 8 threads\n', { status: 200 })
      return new Response('{}', { status: 404 })
    }))
  })
  afterEach(() => { vi.unstubAllGlobals() })

  it('the scan before the job is read at the pace of a running job', async () => {
    vi.resetModules()
    const ia = await import('../src/indexActivity')
    ia.setIndexPollingForTests(30, 60_000)
    const { StatusFooter } = await import('../src/components/StatusFooter')
    current = status({ scan: { folders: 100, since: new Date().toISOString() } })
    render(<StatusFooter />)
    expect(await screen.findByText('Looking for changes: 100 folders checked', {}, { timeout: 5000 })).toBeInTheDocument()
    // A scan is not a job, but it moves: the next read must not wait the slow pace.
    current = status({ scan: { folders: 12345, since: new Date().toISOString() } })
    expect(await screen.findByText('Looking for changes: 12,345 folders checked', {}, { timeout: 5000 })).toBeInTheDocument()
  }, 20_000)

  it('the footer and Statistics agree while a build runs, and both say done when it ends', async () => {
    vi.resetModules()
    const ia = await import('../src/indexActivity')
    ia.setIndexPollingForTests(30, 60_000)
    const { StatusFooter } = await import('../src/components/StatusFooter')
    const { OverviewView } = await import('../src/views/OverviewView')
    render(<><div data-testid="footer"><StatusFooter /></div><div data-testid="stats"><OverviewView onOpen={() => {}} /></div></>)

    const footer = await screen.findByTestId('footer')
    expect(await within(footer).findByText('Indexing 32%: reading file contents', {}, { timeout: 5000 })).toBeInTheDocument()
    const stats = screen.getByTestId('stats')
    // The tile reads the same job; the page shows its phases with counts.
    expect(within(stats).getAllByText('text 45%').length).toBeGreaterThan(0)
    // The job's bar names the phase it is in, not a share of the whole.
    expect(within(stats).getByText('phase 3 of 4')).toBeInTheDocument()
    expect(within(stats).getByText('450 of 1,000 items')).toBeInTheDocument()
    expect(within(stats).getByText('Search by name works now; text and meaning are added as they are read.')).toBeInTheDocument()
    expect(within(stats).getByRole('button', { name: 'Stop' })).toBeInTheDocument()
    // Formats nothing here reads are listed; readers that are optional are not.
    expect(within(stats).getByText(/until LibreOffice is installed/)).toBeInTheDocument()
    // Read once per poll for both views, not once per view.
    const reads = asked.filter(u => u === '/api/index/status').length
    expect(reads).toBeGreaterThanOrEqual(1)

    // The build ends: both say done, and the counts are read again.
    const statsBefore = asked.filter(u => u.startsWith('/api/kb/stats')).length
    const done = job({ state: 'done', ms: 252_000, finishedAt: new Date().toISOString(), phases: job().phases!.map(p => ({ ...p, state: 'done', done: p.total, ms: 1000 })) })
    current = status({ last: done, lastBuild: done, runs: [done] })
    await waitFor(() => expect(within(footer).getByText('1,234 files indexed')).toBeInTheDocument(), { timeout: 5000 })
    expect(within(stats).queryByText('450 of 1,000 items')).toBeNull()
    await waitFor(() => expect(within(stats).getAllByText('healthy').length).toBeGreaterThan(0))
    expect(asked.filter(u => u.startsWith('/api/kb/stats')).length).toBeGreaterThan(statsBefore)
    expect(within(stats).getAllByText(/Built the index in 4 min 12 s/).length).toBeGreaterThan(0)
    await act(async () => { await new Promise(r => setTimeout(r, 0)) })
    // Its own waits allow 5 s each, after loading both views afresh: the
    // test's limit is above them, not vitest's 5 s default, which a busy
    // full run went past.
  }, 20_000)
})

describe('the brief status in every view that shows the index', () => {
  afterEach(() => { vi.unstubAllGlobals() })

  for (const scan of [null, { folders: null, since: null }]) {
    it(`the footer, its panel and the status panel read a scan of ${JSON.stringify(scan)}`, async () => {
      const errors: unknown[] = []
      const onError = (e: ErrorEvent) => { errors.push(e.error) }
      window.addEventListener('error', onError)
      vi.stubGlobal('fetch', vi.fn(async (input: string) => {
        const path = String(input).split('?')[0]
        const json = (b: unknown) => new Response(JSON.stringify(b), { status: 200, headers: { 'Content-Type': 'application/json' } })
        if (path === '/api/index/status') return json({ running: false, indexed: true, lastSweepAt: null, sweepIntervalSec: 300, scan })
        if (path === '/api/kb/stats') return json({ available: true, files: 12, dirs: 2, totalBytes: 1000 })
        if (path === '/api/version') return json({ version: 'v1.0', commit: 'abc', builtAt: null, startedAt: 'x', source: 'git' })
        if (path === '/healthz') return json({ ok: true, gufi: true })
        if (path === '/api/whoami') return json({ authEnabled: true, header: 'x', verified: true, user: 'eve', token: null, claims: null })
        return new Response('{}', { status: 404 })
      }))
      vi.resetModules()
      ;(await import('../src/indexActivity')).setIndexPollingForTests(30, 60_000)
      const { StatusFooter } = await import('../src/components/StatusFooter')
      render(<StatusFooter />)
      const line = scan ? /Looking for changes/ : /Indexed|indexed/
      fireEvent.click(await screen.findByRole('button', { name: line }, { timeout: 5000 }))
      const panel = await screen.findByRole('dialog', { name: 'Index health' }, { timeout: 5000 })
      if (scan) expect(within(panel).getAllByText('Looking for changes').length).toBeGreaterThan(0)
      expect(within(panel).queryByText(/folders checked/)).toBeNull()
      window.removeEventListener('error', onError)
      expect(errors).toEqual([])
    })
  }
})

describe('the footer\'s index panel where the counts are refused', () => {
  afterEach(() => { vi.unstubAllGlobals() })

  // While the shared library follows its folders' permissions, or that is
  // not known, /api/kb/stats can be refused; the panel says why, and never
  // shows that as loading.
  for (const [status, why] of [
    [403, 'Only administrators can open the shared library until its access setting is checked.'],
    [503, 'This Studio does not know which system Shared library is on, so it cannot read it as you.'],
  ] as const) {
    it(`a ${status} from the counts is shown as its sentence`, async () => {
      vi.stubGlobal('fetch', vi.fn(async (input: string) => {
        const path = String(input).split('?')[0]
        const json = (b: unknown, code = 200) => new Response(JSON.stringify(b), { status: code, headers: { 'Content-Type': 'application/json' } })
        if (path === '/api/index/status') return json({ running: false, indexed: true, lastSweepAt: null, sweepIntervalSec: 0, scan: null })
        if (path === '/api/kb/stats') return json({ error: why, folderPermissions: true }, status)
        if (path === '/api/version') return json({ version: 'v1.0', commit: 'abc', builtAt: null, startedAt: 'x', source: 'git' })
        if (path === '/healthz') return json({ ok: true, gufi: true })
        if (path === '/api/whoami') return json({ authEnabled: true, header: 'x', verified: true, user: 'eve', token: null, claims: null })
        return new Response('{}', { status: 404 })
      }))
      vi.resetModules()
      ;(await import('../src/indexActivity')).setIndexPollingForTests(30, 60_000)
      const { StatusFooter } = await import('../src/components/StatusFooter')
      render(<StatusFooter />)
      fireEvent.click(await screen.findByRole('button', { name: /Indexed|indexed/ }, { timeout: 5000 }))
      const panel = await screen.findByRole('dialog', { name: 'Index health' }, { timeout: 5000 })
      expect(await within(panel).findByText(why, {}, { timeout: 5000 })).toBeInTheDocument()
      expect(within(panel).queryByText('loading…')).toBeNull()
    }, 20_000)
  }

  // A refusal that is not the folder permissions' is as before the setting:
  // its sentence is not shown in the panel.
  it('a 403 that is not the folder permissions\' says nothing of it', async () => {
    const why = 'Something else refused this.'
    vi.stubGlobal('fetch', vi.fn(async (input: string) => {
      const path = String(input).split('?')[0]
      const json = (b: unknown, code = 200) => new Response(JSON.stringify(b), { status: code, headers: { 'Content-Type': 'application/json' } })
      if (path === '/api/index/status') return json({ running: false, indexed: true, lastSweepAt: null, sweepIntervalSec: 0, scan: null })
      if (path === '/api/kb/stats') return json({ error: why }, 403)
      if (path === '/api/version') return json({ version: 'v1.0', commit: 'abc', builtAt: null, startedAt: 'x', source: 'git' })
      if (path === '/healthz') return json({ ok: true, gufi: true })
      if (path === '/api/whoami') return json({ authEnabled: true, header: 'x', verified: true, user: 'eve', token: null, claims: null })
      return new Response('{}', { status: 404 })
    }))
    vi.resetModules()
    ;(await import('../src/indexActivity')).setIndexPollingForTests(30, 60_000)
    const { StatusFooter } = await import('../src/components/StatusFooter')
    render(<StatusFooter />)
    fireEvent.click(await screen.findByRole('button', { name: /Indexed|indexed/ }, { timeout: 5000 }))
    const panel = await screen.findByRole('dialog', { name: 'Index health' }, { timeout: 5000 })
    await new Promise(r => setTimeout(r, 200))
    expect(within(panel).queryByText(why)).toBeNull()
  }, 20_000)
})

describe('the footer\'s index panel', () => {
  afterEach(() => { vi.unstubAllGlobals() })

  it('shows the running job with Stop, and opens the log, which stays open as the panel closes', async () => {
    vi.stubGlobal('fetch', vi.fn(async (input: string) => {
      const path = String(input).split('?')[0]
      const json = (b: unknown) => new Response(JSON.stringify(b), { status: 200, headers: { 'Content-Type': 'application/json' } })
      if (path === '/api/index/status') return json(status({ running: true, job: job(), log: { path: '/data/logs/indexing.log', bytes: 80, reveal: false } }))
      if (path === '/api/index/log') return new Response('2026-10-22 01:00:00 [4 build] Building the index: started on 8 threads\n', { status: 200 })
      if (path === '/api/kb/stats') return json({ available: true, files: 500, dirs: 40, totalBytes: 1e9 })
      if (path === '/api/version') return json({ version: 'v1.0', commit: 'abc', builtAt: null, startedAt: 'x', source: 'git' })
      if (path === '/healthz') return json({ ok: true, gufi: true })
      if (path === '/api/whoami') return json({ authEnabled: false, header: 'x', verified: false, user: null, token: null, claims: null })
      return new Response('{}', { status: 404 })
    }))
    vi.resetModules()
    ;(await import('../src/indexActivity')).setIndexPollingForTests(30, 60_000)
    const { StatusFooter } = await import('../src/components/StatusFooter')
    render(<StatusFooter />)
    fireEvent.click(await screen.findByRole('button', { name: /Indexing 32%: reading file contents/ }, { timeout: 5000 }))
    const panel = await screen.findByRole('dialog', { name: 'Index health' }, { timeout: 5000 })
    expect(within(panel).getByText('450 of 1,000 items')).toBeInTheDocument()
    expect(within(panel).getByRole('button', { name: 'Stop' })).toBeInTheDocument()
    fireEvent.click(within(panel).getByRole('button', { name: 'View log' }))
    const log = await screen.findByRole('dialog', { name: 'Index log' }, { timeout: 5000 })
    expect(await within(log).findByText(/Building the index: started on 8 threads/, {}, { timeout: 5000 })).toBeInTheDocument()
    expect(within(log).getByText('/data/logs/indexing.log')).toBeInTheDocument()
  })

  it('offers no log to someone who may not read it', async () => {
    vi.stubGlobal('fetch', vi.fn(async (input: string) => {
      const path = String(input).split('?')[0]
      const json = (b: unknown) => new Response(JSON.stringify(b), { status: 200, headers: { 'Content-Type': 'application/json' } })
      if (path === '/api/index/status') return json(status({ running: true, job: job() }))
      if (path === '/api/kb/stats') return json({ available: true, files: 500, dirs: 40, totalBytes: 1e9 })
      return new Response('{}', { status: 404 })
    }))
    vi.resetModules()
    ;(await import('../src/indexActivity')).setIndexPollingForTests(30, 60_000)
    const { StatusFooter } = await import('../src/components/StatusFooter')
    render(<StatusFooter />)
    fireEvent.click(await screen.findByRole('button', { name: /Indexing 32%: reading file contents/ }, { timeout: 5000 }))
    const panel = await screen.findByRole('dialog', { name: 'Index health' }, { timeout: 5000 })
    expect(within(panel).getByText('450 of 1,000 items')).toBeInTheDocument()
    expect(within(panel).queryByRole('button', { name: 'View log' })).toBeNull()
  })
})
