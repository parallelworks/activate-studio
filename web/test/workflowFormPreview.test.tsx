// @vitest-environment jsdom
import { readFileSync } from 'node:fs'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { UIProvider } from '@parallelworks/ui'
import { setLibrary } from '../src/api'
import { DagViewer } from '../src/components/DagViewer'

// A workflow file in the Library: its Form tab draws the form a run shows,
// and says where a layout is dropped, which the schema cannot see.

const engine = () => import('@parallelworks/workflow-parser').then(m => m.createWorkflowEngine())
const field = (name: string) => ({ type: 'field', field: name })
const dag = (layout: unknown) => ({
  name: 'wing.yaml', nodes: [{ id: 'main', steps: ['true'] }], edges: [], yamlText: 'jobs: {}', schemaErrors: [],
  form: {
    count: { type: 'number', label: 'Cases', default: 4 },
    sched: { type: 'object', label: 'Scheduler', options: { $meta: { layout }, account: { type: 'string', label: 'Account' } } },
  },
})
const open = async (body: unknown) => {
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  vi.stubGlobal('fetch', vi.fn(async (input: unknown) => String(input).endsWith('.wasm')
    ? new Response(readFileSync('node_modules/@parallelworks/workflow-parser/dist/parser/parseWorkflow.wasm'), { headers: { 'Content-Type': 'application/wasm' } })
    : new Response(JSON.stringify(body))))
  render(<UIProvider engine={engine}><DagViewer path="wing.yaml" /></UIProvider>)
  fireEvent.click(await screen.findByRole('tab', { name: 'Form' }))
  await screen.findByText(/Nothing here is submitted/, undefined, { timeout: 10000 })
}
afterEach(() => { cleanup(); setLibrary('kb'); vi.unstubAllGlobals() })

describe('the Form tab of a workflow file', () => {
  it('draws the run form with its defaults', async () => {
    await open(dag({ type: 'stack', children: [field('account')] }))
    expect((await screen.findByLabelText(/Cases/) as HTMLInputElement).value).toBe('4')
    expect(screen.getByLabelText(/Account/)).toBeTruthy()
    expect(screen.queryByText(/without its layout/)).toBeNull()
  })
  it('says which group lost its layout and where', async () => {
    await open(dag({ type: 'stack', children: [field('account'), field('acount'), field('account')] }))
    expect(screen.getByText(/drawn without its layout/)).toBeTruthy()
    expect(screen.getByText('The layout of "Scheduler", at layout.children.1, names a field that is not an input here.')).toBeTruthy()
    expect(screen.getByText('The layout of "Scheduler", at layout.children.2, places a field a second time.')).toBeTruthy()
    expect(screen.getByLabelText(/Account/)).toBeTruthy()
  })
})

describe('which library a workflow file is read from', () => {
  const asked = async (library: string, path: string, inLibrary: boolean) => {
    const fetched = vi.fn(async () => new Response('{"error":"no"}', { status: 422 }))
    vi.stubGlobal('fetch', fetched)
    setLibrary(library)
    render(<DagViewer path={path} inLibrary={inLibrary} />)
    await screen.findByText(/Could not load workflow/)
    return (fetched.mock.calls as unknown[][]).map(c => c[0])
  }
  it('is the one the Library shows, by its name under All libraries', async () => {
    expect(await asked('all', 'kb/flows/wing.yaml', true)).toEqual(['/api/kb/dag?path=flows%2Fwing.yaml'])
    cleanup()
    expect(await asked('field', 'wing.yaml', true)).toEqual(['/api/kb/dag?path=wing.yaml&library=field'])
  })
  it('is the main one for a file drawn in a reply', async () => {
    expect(await asked('field', 'wing.yaml', false)).toEqual(['/api/kb/dag?path=wing.yaml'])
  })
})

describe('a workflow file nothing could be checked against', () => {
  const show = async (more: object) => {
    vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ ...dag(null), form: null, yaml: undefined, ...more }))))
    render(<DagViewer path="wing.yaml" />)
    await screen.findByText(/1 jobs/)
    return screen.queryByText(/^Not checked/)
  }
  it('says so in one quiet line, with why', async () => {
    const line = await show({ schemaUnchecked: 'unreachable' })
    expect(line?.textContent).toBe('Not checked: the platform\'s workflow rules could not be fetched.')
    expect(line?.className).toContain('muted')
    expect(screen.queryByText(/does not pass/)).toBeNull()
    cleanup()
    expect((await show({ schemaUnchecked: 'noPlatform' }))?.textContent).toMatch(/this Studio has no platform/)
  })
  it('says nothing of the kind where it was checked, or came from the platform', async () => {
    expect(await show({})).toBeNull()
  })
})
