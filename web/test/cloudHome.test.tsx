import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { underCloudHome } from '../src/cloudHome'
import { PwCodeHomeNote } from '../src/components/PwCodeHomeNote'

const reply = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })

describe('home on a cloud cluster', () => {
  afterEach(() => { cleanup(); vi.unstubAllGlobals() })

  it('is a path under home there, written with ~ or in full, unless home is on shared storage', () => {
    const c = { cluster: 'c1', cloud: true, home: '/home/ada', homeShared: false }
    expect(underCloudHome(c, '~/studio')).toBe(true)
    expect(underCloudHome(c, '/home/ada/.activate-studio/indexes/x')).toBe(true)
    expect(underCloudHome(c, '/home/adam/x')).toBe(false)
    expect(underCloudHome(c, '/shared/ada/studio')).toBe(false)
    expect(underCloudHome({ ...c, homeShared: true }, '~/studio')).toBe(false)
    expect(underCloudHome({ ...c, cloud: false }, '~/studio')).toBe(false)
  })

  it('pw code\'s folders on the Studio\'s own cluster are noted, asked of the Studio\'s cluster', async () => {
    const asked: string[] = []
    vi.stubGlobal('fetch', vi.fn(async (input: string) => {
      asked.push(String(input))
      return reply({ cluster: 'c1', cloud: true, home: '/home/ada', homeShared: false, storage: [{ path: '/lustre', fs: 'lustre', kind: 'Lustre', folder: null }] })
    }))
    render(<PwCodeHomeNote />)
    expect(await screen.findByText('pw code folders are under home')).toBeInTheDocument()
    expect(document.body.textContent).toMatch(/c1 is a cloud cluster: home there is kept when the cluster is stopped and started, and deleted when it is destroyed\. Lustre is mounted at \/lustre\./)
    expect(asked).toEqual(['/api/user-libraries/cloud-home'])
  })
})
