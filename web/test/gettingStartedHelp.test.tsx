import { readFileSync } from 'node:fs'
import path from 'node:path'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { HelpView } from '../src/views/HelpView'
import { SHOWN_EVENT, setShownFor, shownFor } from '../src/gettingStarted'

// Help, Getting started is the guide's page about the checklist, and brings
// a closed checklist back.

const HELP = readFileSync(path.resolve(process.cwd(), '../docs/HELP.md'), 'utf8')
let finished: boolean

beforeEach(() => {
  localStorage.clear()
  finished = false
  vi.stubGlobal('fetch', vi.fn(async (input: string) => {
    const url = String(input)
    if (url === '/api/help') return new Response(HELP, { status: 200 })
    if (url.startsWith('/api/me/getting-started')) return new Response(JSON.stringify({ single: true, finished, steps: [{ id: 'data', state: finished ? 'done' : 'todo' }] }), { status: 200 })
    return new Response('{}', { status: 200, headers: { 'Content-Type': 'application/json' } })
  }))
  history.replaceState(null, '', `${location.pathname}#view=help:getting-started`)
})
afterEach(() => { vi.unstubAllGlobals(); history.replaceState(null, '', location.pathname) })

describe('Help, Getting started', () => {
  it('is a page of the guide, with the four steps, and shows a closed checklist again', async () => {
    setShownFor('single', 'closed')
    const heard: unknown[] = []
    window.addEventListener(SHOWN_EVENT, e => heard.push((e as CustomEvent).detail))
    render(<HelpView />)
    expect(await screen.findByRole('heading', { name: 'Getting started' })).toBeInTheDocument()
    const page = document.querySelector('.help-content')!
    await waitFor(() => {
      for (const step of ['Sign in with ACTIVATE.', 'Move your data.', 'Add an index.', 'Use pw code.']) expect(page).toHaveTextContent(step)
    })
    fireEvent.click(await screen.findByRole('button', { name: 'Show the checklist' }))
    expect(shownFor('single')).toBe('open')
    expect(heard).toContainEqual({ user: 'single', shown: 'open' })
  })

  it('says every step is done, in place of the button, once they are', async () => {
    finished = true
    render(<HelpView />)
    expect(await screen.findByText('Every step that applies here is done.')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Show the checklist' })).toBeNull()
  })
})
