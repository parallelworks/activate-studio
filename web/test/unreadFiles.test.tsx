import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'
import type { IndexJob } from '../src/api'
import { IndexBuildProgress } from '../src/components/PrimaryFolder'
import { IndexJobView } from '../src/components/IndexActivity'

afterEach(cleanup)

const done = (over: Partial<IndexJob>): IndexJob => ({
  id: 3, kind: 'build', dir: '', label: 'Building the index', state: 'done', startedAt: '2026-12-04T00:00:00Z', runningAt: null,
  finishedAt: '2026-12-04T00:00:09Z', ms: 9000, error: null, threads: 4, phases: [], searchableAt: null, warnings: [], warningCount: 0, ...over,
} as IndexJob)

describe('the files a build of the main folder could not read', () => {
  it('are named, with why, one click from the line', () => {
    render(<IndexBuildProgress error="" job={done({ unreadCount: 2, unread: [{ path: 'a/locked.xlsx', reason: 'password protected' }, { path: 'scan.pdf', reason: 'no text found' }], warningCount: 7 })} />)
    expect(screen.getByText('Some files could not be read')).toBeInTheDocument()
    fireEvent.click(screen.getByText('2 files could not be read'))
    expect(screen.getByRole('list', { name: '2 files not read' }).textContent).toBe('a/locked.xlsx: password protected' + 'scan.pdf: no text found')
  })

  it('are not said for warnings about files that were read', () => {
    render(<IndexBuildProgress error="" job={done({ unreadCount: 0, warningCount: 4 })} />)
    expect(screen.queryByText('Some files could not be read')).toBeNull()
  })

  it('a build that read documents but put none of their text in the index says so', () => {
    render(<IndexBuildProgress error="" job={done({ unreadCount: 0, notIndexed: 1 })} />)
    expect(screen.getByText('Some text is not in the index')).toBeInTheDocument()
    expect(screen.getByText('1 document was read, but its text is not in the index; the index log says why.')).toBeInTheDocument()
  })

  it('are not counted from its warning lines, several of which may be about one file', () => {
    render(<IndexBuildProgress error="" job={done({ warningCount: 3 })} />)
    expect(screen.queryByText(/could not be read/)).toBeNull()
  })
})

describe('a job that runs', () => {
  const running = (over: Partial<IndexJob>) => done({ state: 'running', finishedAt: null, ms: null, phases: [{ id: 'documents', state: 'running', done: 1, total: 4, unit: 'documents' }], ...over } as Partial<IndexJob>)

  it('counts the files it could not read, not its warning lines', () => {
    render(<IndexJobView job={running({ unreadCount: 1, warningCount: 6 })} log={false} />)
    expect(screen.getByText('1 file could not be read so far; the log names them.')).toBeInTheDocument()
  })

  it('says nothing of unread files for warning lines alone', () => {
    render(<IndexJobView job={running({ warningCount: 6 })} log={false} />)
    expect(screen.queryByText(/could not be read/)).toBeNull()
  })
})
