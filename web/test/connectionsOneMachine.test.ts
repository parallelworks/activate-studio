import { describe, expect, it } from 'vitest'
import type { PublicLibrary, UserLibrary } from '../src/api'
import { connectionLines, libraryLines } from '../src/components/StatusPanel'

// A person's library is in both lists the panel reads: the library list
// (/api/config, /api/libraries), whose site is the user@host ssh reaches,
// and their own list (/api/user-libraries), whose site is what they typed
// and whose machine is the server's name for it, the same user@host.
const pub = (id: string, site: string): PublicLibrary => ({ id, label: id, site, writable: false, primary: false, pinned: false, source: true, caps: { index: true, fullText: true, vectors: false } }) as PublicLibrary
const own = (id: string, site: string, machine: string, state = 'ready'): UserLibrary =>
  ({ id, label: id, site, machine, reached: machine, destination: site, transport: 'ssh', existing: true, state, sourceDir: '', sourceRoot: null, indexRoot: '/search/' + id }) as UserLibrary
// What the Studio knows of them has come, and nothing is wrong there.
const known = { gone: [], unasked: [] }
const rows = (libs: PublicLibrary[], userLibs: UserLibrary[]) =>
  connectionLines({ platform: false, authEnabled: false, ai: null, mcp: null, libs, userLibs, known }).filter(r => r.kind === 'site').map(r => `${r.name}: ${r.meta}`)

describe('Machines with remote libraries', () => {
  it('lists a host added as host, user@host and an ssh config alias once, with each library once', () => {
    const A = 'user@host-a.example.org', B = 'user@host-b'
    // The tester's two machines: two libraries on host-a (one typed bare,
    // one with the user), one on host-b typed bare.
    expect(rows([pub('a1', A), pub('a2', A), pub('b1', B)], [own('a1', 'host-a.example.org', A), own('a2', A, A), own('b1', 'host-b', B)]))
      .toEqual([`${A}: 2 libraries`, `${B}: 1 library`])
    // An alias for the same account at the same host is the same machine.
    expect(rows([pub('a1', A), pub('a3', A)], [own('a1', 'host-a.example.org', A), own('a3', 'ha', A)])).toEqual([`${A}: 2 libraries`])
    // Another account on the host is another machine.
    expect(rows([pub('a1', A), pub('o1', 'other@host-a.example.org')], [own('a1', A, A), own('o1', 'other@host-a.example.org', 'other@host-a.example.org')]))
      .toEqual([`${A}: 1 library`, 'other@host-a.example.org: 1 library'])
  })

  it('takes the state from the person\'s own list, counts one not yet listed, and marks the machine ssh', () => {
    const A = 'user@host-a.example.org'
    const conns = connectionLines({ platform: false, authEnabled: false, ai: null, mcp: null, libs: [pub('a1', A)], userLibs: [own('a1', 'host-a.example.org', A, 'failed'), own('a2', 'ha', A, 'building')] })
    expect(conns.map(r => [r.name, r.meta, r.tone, r.machine])).toEqual([[A, 'a library build failed', 'warning', { name: A, kind: 'ssh' }]])
  })

  it('names an ssh machine by its hosts as they were added, with the address ssh reaches in the title', () => {
    const A = 'user@127.0.0.1'
    const listed = { ...pub('a1', A), access: { where: 'system', via: 'ssh', system: 'user@labhost' } } as PublicLibrary
    const lines = (libs: PublicLibrary[], userLibs: UserLibrary[]) =>
      connectionLines({ platform: false, authEnabled: false, ai: null, mcp: null, libs, userLibs, known }).map(r => [r.name, r.meta, r.machine])
    const one = [['user@labhost', '1 library', { name: 'user@labhost', kind: 'ssh', hostname: A }]]
    expect(lines([listed], [{ ...own('a1', 'user@labhost', A), shown: 'user@labhost' }])).toEqual(one)
    // Before the person's own list has come.
    expect(lines([listed], [])).toEqual(one)
    // Added by two names, still one machine.
    expect(lines([listed], [{ ...own('a1', 'user@labhost', A), shown: 'user@labhost' }, { ...own('a2', 'lab', A), shown: 'lab:2222' }]))
      .toEqual([['user@labhost, lab:2222', '2 libraries', { name: 'user@labhost, lab:2222', kind: 'ssh', hostname: A }]])
  })

  it('names the machine as the server does on the Libraries card', () => {
    const A = 'user@host-a.example.org'
    expect(libraryLines([pub('a1', A)], [own('a1', 'ha', A)], null).map(l => [l.kind, l.machine])).toEqual([[`on ${A}`, { name: A, kind: 'ssh' }]])
    // A server that says how the host was added: named so, the address ssh reaches in the title.
    expect(libraryLines([pub('a1', A)], [{ ...own('a1', 'ha', A), shown: 'ha:2222' }], null).map(l => [l.kind, l.machine])).toEqual([['on ha:2222', { name: 'ha:2222', kind: 'ssh', hostname: A }]])
  })

  it('falls back to reached, then the typed site, from a server that does not name the machine', () => {
    const old = { ...own('a1', 'host-a.example.org', ''), machine: undefined }
    expect(rows([pub('a1', 'user@host-a.example.org')], [{ ...old, reached: 'user@host-a.example.org' }])).toEqual(['user@host-a.example.org: 1 library'])
    expect(rows([], [{ ...old, reached: null }])).toEqual(['host-a.example.org: 1 library'])
  })
})
