import { describe, expect, it } from 'vitest'
import type { UserLibrary } from '../src/api'
import { libraryPicks, PIKO_LIST_PICK, pikoPick, targetKey, terminalTargets, TUNNEL_MESSAGE, tunnelFailure } from '../src/terminal/targets'
import { targetQuery } from '../src/terminal/socket'

function library(over: Partial<UserLibrary>): UserLibrary {
  return {
    id: over.id ?? 'lib',
    label: over.label ?? 'Library',
    site: over.site ?? '',
    sourceDir: '/data',
    sourceRoot: null,
    indexRoot: null,
    state: 'ready',
    run: null,
    error: null,
    builtAt: null,
    directories: null,
    files: null,
    scheduler: null,
    ...over,
  } as UserLibrary
}

const cluster = { name: 'cluster-a', label: 'Cluster A', status: 'active', running: true, type: 'slurm' }

describe('the shells the terminal offers', () => {
  it('offers this computer, the hosts its libraries are on, and the clusters pw lists', () => {
    const libraries = [
      library({ id: 'remote', label: 'Remote data', transport: 'ssh', destination: 'ada@host', port: 2222 }),
      library({ id: 'pw', label: 'Cluster data', transport: 'pw', site: 'cluster-a' }),
    ]
    const picks = terminalTargets(libraries, [cluster], false)
    // The library on cluster-a and the cluster itself are one site: offered
    // once, by its own name; the libraries are offered on their own.
    expect(picks.map(p => p.label)).toEqual(['This computer', 'ada@host', 'cluster-a'])
    expect(picks.map(p => targetKey(p.target))).toEqual(['local', 'ssh:ada@host', 'pw:cluster-a'])
  })

  it('offers only the clusters that answer now', () => {
    const systems = [
      { ...cluster, name: 'up-a', status: 'active' },
      { ...cluster, name: 'up-on', status: 'on' },
      { ...cluster, name: 'off', status: 'off' },
      { ...cluster, name: 'starting', status: 'configuring' },
    ]
    const picks = terminalTargets([], systems, true)
    expect(picks.map(p => p.label)).toEqual(['up-a', 'up-on'])
  })

  it('does not offer a host the Studio has not configured', () => {
    const picks = terminalTargets([], [], false)
    expect(picks.map(p => p.label)).toEqual(['This computer'])
  })

  it('leaves this computer out with sign-in on', () => {
    const picks = terminalTargets([], [cluster], true)
    expect(picks.map(p => p.label)).toEqual(['cluster-a'])
  })

  it('offers the viewer\'s workspace first, instead of this computer, when signed in with pw access', () => {
    const picks = terminalTargets([], [cluster], true, true)
    expect(picks.map(p => p.label)).toEqual(['Your workspace', 'cluster-a'])
    expect(picks[0].target).toEqual({ kind: 'pw', site: 'workspace' })
    // Without sign-in, this computer stays the first shell and the
    // workspace is offered after it.
    expect(terminalTargets([], [cluster], false, true).map(p => p.label)).toEqual(['This computer', 'Your workspace', 'cluster-a'])
    // Without pw, there is no workspace to offer.
    expect(terminalTargets([], [], false, false).map(p => p.label)).toEqual(['This computer'])
  })

  it('offers no ssh host where people sign in: that login is the Studio\'s own account', () => {
    const libraries = [library({ id: 'remote', transport: 'ssh', destination: 'ada@host' })]
    expect(terminalTargets(libraries, [], true, true).map(p => p.label)).toEqual(['Your workspace'])
  })

  it('keeps one pick per site when two libraries share it', () => {
    const libraries = [
      library({ id: 'a', label: 'One', transport: 'ssh', destination: 'ada@host' }),
      library({ id: 'b', label: 'Two', transport: 'ssh', destination: 'ada@host' }),
    ]
    const picks = terminalTargets(libraries, [], false)
    expect(picks.map(p => p.label)).toEqual(['This computer', 'ada@host'])
  })

  it('skips a library that is not on a site a shell can open', () => {
    const picks = terminalTargets([library({ transport: undefined, destination: null, reached: null })], [], true)
    expect(picks).toEqual([])
  })
})

describe('a shell in a library', () => {
  it('opens each library in its folder, saying where that is', () => {
    const picks = libraryPicks([
      { id: 'kb', label: 'My library', where: 'This computer', folder: '/Users/ada/kb' },
      { id: 'runs', label: 'Runs', where: 'cluster-a', folder: '/home/ada/runs' },
    ])
    expect(picks.map(p => [p.label, p.detail, targetKey(p.target)])).toEqual([
      ['My library', 'This computer, /Users/ada/kb', 'lib:kb'],
      ['Runs', 'cluster-a, /home/ada/runs', 'lib:runs'],
    ])
    expect(targetQuery(picks[1]!.target).toString()).toBe('kind=library&library=runs')
  })
})

describe('a cluster shell whose tunnel is down', () => {
  // What `pw ssh` prints when the cluster is listed but its tunnel is not up.
  const down = '\r\n[ERROR] Cluster tunnel not connected. The cluster may still be starting up.\r\n'

  it('is named for what happened instead of only exited (1)', () => {
    expect(tunnelFailure(down)).toBe(TUNNEL_MESSAGE)
  })

  it('is still found when the answer arrives in pieces', () => {
    let seen = ''
    // Fixed expectations: the phrase only becomes whole with the second chunk.
    const steps: [string, string | null][] = [
      ['[ERROR] Cluster', null],
      [' tunnel not connected.', TUNNEL_MESSAGE],
      [' The cluster may still be starting up.', TUNNEL_MESSAGE],
    ]
    for (const [chunk, want] of steps) {
      seen += chunk
      expect(tunnelFailure(seen)).toBe(want)
    }
  })

  it('leaves ordinary output alone', () => {
    expect(tunnelFailure('$ hostname\r\nnode-0042\r\n')).toBeNull()
    expect(tunnelFailure('')).toBeNull()
  })
})

// piko is asked for by a chat's id alone; the server builds pw's command.
describe('piko in the terminal', () => {
  it("sends the chat's id only, or nothing for piko's list", () => {
    const pick = pikoPick('e1', 'Fix the build')
    expect([pick.label, targetKey(pick.target)]).toEqual(['Fix the build', 'piko:e1'])
    expect(targetQuery(pick.target).toString()).toBe('kind=piko&session=e1')
    expect(targetKey(PIKO_LIST_PICK.target)).toBe('piko:')
    expect(targetQuery(PIKO_LIST_PICK.target).toString()).toBe('kind=piko')
  })
})
