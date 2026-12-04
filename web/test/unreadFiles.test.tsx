import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'
import type { IndexJob } from '../src/api'
import { IndexBuildProgress } from '../src/components/PrimaryFolder'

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

  it('from an older server, are counted from its warnings', () => {
    render(<IndexBuildProgress error="" job={done({ warningCount: 3 })} />)
    expect(screen.getByText('3 files could not be read; the index log names them.')).toBeInTheDocument()
  })
})
