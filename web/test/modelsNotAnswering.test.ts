import { afterEach, describe, expect, it, vi } from 'vitest'
import { createStudioAdapter } from '../src/adapter'

afterEach(() => vi.restoreAllMocks())

const listing = (body: unknown) => vi.spyOn(globalThis, 'fetch').mockResolvedValue(new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } }))

describe('models kept as not answering', () => {
  it('names a session whose models are kept once, by them, and marks each', async () => {
    listing({
      models: [
        { id: 'local-big', name: 'local-big' },
        { id: 'session:ada:lab/coder', name: 'coder', callable: false, notAnswering: true },
        { id: 'session:ada:lab/writer', name: 'writer', callable: false, notAnswering: true },
      ],
      unreachableSessions: [{ owner: 'ada', name: 'lab' }, { owner: 'bo', name: 'gpu' }],
    })
    const out = await createStudioAdapter().models!.list()
    expect(out.models.map(m => m.name)).toEqual(['local-big', 'coder · not answering now', 'writer · not answering now'])
    // The picker's Not responding heading is kept for a session with
    // nothing kept (bo's), and left out for ada's, shown by its models.
    expect(out.unreachableSessions).toEqual([{ owner: 'bo', name: 'gpu' }])
  })
})
