import { Component, lazy, Suspense, type ReactNode } from 'react'
import { act, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { PartBoundary, PartTroubleStrip, PART_WORDS, STRIP_WORDS } from '../src/components/PartBoundary'
import { partAgain, PartFailed, resetPartLoads } from '../src/partLoad'

afterEach(() => resetPartLoads())

class Outer extends Component<{ children: ReactNode }, { error?: Error }> {
  state: { error?: Error } = {}
  static getDerivedStateFromError(error: Error) { return { error } }
  render() { return this.state.error ? <p>outer caught {this.state.error.message}</p> : this.props.children }
}

const quiet = () => vi.spyOn(console, 'error').mockImplementation(() => {})

describe('a part that cannot load', () => {
  it('says so in its place, with Reload, and the rest of the page stays with its words', async () => {
    const off = quiet()
    const Part = lazy(() => Promise.reject(new PartFailed('updated', '/assets/Viewer-Q.js')))
    render(
      <div>
        <textarea aria-label="Message" defaultValue="words typed meanwhile" />
        <PartBoundary><Suspense fallback={<p>loading</p>}><Part /></Suspense></PartBoundary>
      </div>,
    )
    expect(await screen.findByText(PART_WORDS.updated.body)).toBeTruthy()
    expect(screen.getByRole('button', { name: 'Reload' })).toBeTruthy()
    expect((screen.getByLabelText('Message') as HTMLTextAreaElement).value).toBe('words typed meanwhile')
    off.mockRestore()
  })

  it('takes a browser load error that never reached the page for one that did not load', async () => {
    const off = quiet()
    const Part = lazy(() => Promise.reject(new TypeError('Importing a module script failed.')))
    render(<PartBoundary><Suspense fallback={null}><Part /></Suspense></PartBoundary>)
    expect(await screen.findByText(PART_WORDS.failed.body)).toBeTruthy()
    off.mockRestore()
  })

  it('passes an error drawing a part that did load on, as without it', () => {
    const off = quiet()
    const Broken = () => { throw new Error('a bug') }
    render(<Outer><PartBoundary><Broken /></PartBoundary></Outer>)
    expect(screen.getByText('outer caught a bug')).toBeTruthy()
    off.mockRestore()
  })

  it('is said above the views once a part cannot come', async () => {
    render(<PartTroubleStrip />)
    expect(screen.queryByTestId('part-strip')).toBeNull()
    await act(async () => {
      await partAgain(new Error('x'), './Gone-Q.js', 'http://h/assets/i.js', { state: async () => 'gone', wait: async () => {} }).catch(() => {})
    })
    expect(screen.getByTestId('part-strip').textContent).toContain(STRIP_WORDS.updated)
  })
})
