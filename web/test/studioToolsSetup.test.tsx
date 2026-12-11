import { afterEach, describe, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { StudioToolsSetup, type BridgeReach } from '../src/components/StudioToolsSetup'

const command = "pw code mcp add --scope user --transport http --header 'Authorization: Bearer <your ACTIVATE API key>' studio https://platform.example/me/session/ada/studio/api/mcp"

function serve(reach: () => BridgeReach, setup?: (body: Record<string, unknown>) => [number, unknown]) {
  const posted: Record<string, unknown>[] = []
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
    const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status, headers: { 'Content-Type': 'application/json' } })
    if (url === '/api/mcp/bridge/setup' && setup) {
      const body = JSON.parse(String(init?.body ?? '{}')) as Record<string, unknown>
      posted.push(body)
      const [status, out] = setup(body)
      return json(out, status)
    }
    if (url !== '/api/mcp/bridge' && !url.startsWith('/api/mcp/bridge?')) return new Response('{}', { status: 404 })
    return json(reach())
  }))
  return posted
}

const offer = { state: 'offer' as const, machine: 'build-box', machineId: 'm2', available: true }

describe('the setup card for the Studio\'s tools on another machine', () => {
  afterEach(() => { cleanup(); vi.unstubAllGlobals(); sessionStorage.clear() })

  it('sets it up for the person on the chat\'s machine, and says what the session in front has', async () => {
    const reach: BridgeReach = { available: true, command, keyHole: '<your ACTIVATE API key>', tools: 44, ownKey: true, platformTools: true, seen: null, setup: offer }
    const posted = serve(() => reach, () => [200, { done: true, worked: true, changed: true, tools: 44, live: 'next' }])
    render(<StudioToolsSetup conversationId="c1" />)
    // The manual steps wait behind Do it myself.
    expect(await screen.findByRole('button', { name: 'Do it myself' })).toBeInTheDocument()
    expect(screen.queryByText(command)).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Set up for me' }))
    const done = await screen.findByTestId('studio-tools-done')
    expect(done).toHaveTextContent("pw code on build-box now has this Studio's tools (44 of them), as you, through its own ACTIVATE sign-in; no key was made.")
    expect(done).toHaveTextContent('one already open, this one included, keeps the tools it started with')
    expect(posted).toEqual([{ conversationId: 'c1', check: false }])
  })

  it('runs as the chat opens when asked for as the session was continued, and the session takes them at once where it can', async () => {
    const posted = serve(() => ({ available: true, command, tools: 44, seen: null, setup: offer }), () => [200, { done: true, worked: true, changed: true, tools: 44, live: 'now' }])
    sessionStorage.setItem('ade-studio-tools-auto:c1', '1')
    render(<StudioToolsSetup conversationId="c1" />)
    expect(await screen.findByTestId('studio-tools-done')).toHaveTextContent('This session has them now.')
    expect(posted).toHaveLength(1)
    expect(sessionStorage.getItem('ade-studio-tools-auto:c1')).toBeNull()
  })

  it('asks before replacing another Studio\'s entry, and shows the steps when the machine is out of reach', async () => {
    const posted = serve(() => ({ available: true, command, keyHole: '<your ACTIVATE API key>', tools: 44, seen: null, setup: offer }), b =>
      (b.replace ? [200, { done: true, worked: true, changed: true, replaced: true, tools: 44, live: 'next' }]
        : [200, { done: false, ask: true, current: 'https://platform.example/me/session/cy/old/api/mcp', why: 'pw code on build-box already has a studio entry, for https://platform.example/me/session/cy/old/api/mcp. Replace it with this Studio\'s?' }]))
    render(<StudioToolsSetup conversationId="c1" />)
    fireEvent.click(await screen.findByRole('button', { name: 'Set up for me' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Replace it' }))
    await screen.findByTestId('studio-tools-done')
    expect(posted.map(b => b.replace)).toEqual([undefined, true])
    cleanup()
    serve(() => ({ available: true, command, keyHole: '<your ACTIVATE API key>', tools: 44, seen: null, setup: offer }), () => [502, { error: 'The Studio could not reach build-box with pw ssh as you (timed out). Do it yourself in a terminal there.' }])
    render(<StudioToolsSetup conversationId="c1" />)
    fireEvent.click(await screen.findByRole('button', { name: 'Set up for me' }))
    expect(await screen.findByTestId('studio-tools-failed')).toHaveTextContent('could not reach build-box with pw ssh')
    expect(screen.getByText(command, { selector: '.studio-tools-command' })).toBeInTheDocument()
  })

  it('when pw ssh does not reach the machine, says the site it tried and gives the command to paste there, no key needed', async () => {
    const paste = "pw code mcp add --scope user --force studio -- sh -c 'u=$1; p=$2' studio-mcp 'https://platform.example/me/session/ada/studio/api/mcp' \"$(command -v pw)\""
    serve(() => ({ available: true, command, paste, keyHole: '<your ACTIVATE API key>', tools: 44, seen: null, setup: { ...offer, machine: 'labcluster' } }),
      () => [502, { error: 'The Studio could not reach labcluster with pw ssh as you, at pw://bob/labcluster ([ERROR] Cluster not found). Do it yourself in a terminal there.' }])
    const writeText = vi.fn(async () => {})
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } })
    render(<StudioToolsSetup conversationId="c1" />)
    fireEvent.click(await screen.findByRole('button', { name: 'Set up for me' }))
    expect(await screen.findByTestId('studio-tools-failed')).toHaveTextContent('at pw://bob/labcluster')
    expect(screen.getByTestId('studio-tools-paste')).toHaveTextContent(paste)
    expect(screen.getByText(/In a terminal on labcluster, paste this once/)).toBeInTheDocument()
    // The key steps wait behind their own button.
    expect(screen.queryByText(command)).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Copy the command' }))
    await waitFor(() => expect(writeText).toHaveBeenCalledWith(paste))
    fireEvent.click(screen.getByRole('button', { name: 'No curl there? Use an ACTIVATE API key' }))
    expect(screen.getByText(command, { selector: '.studio-tools-command' })).toBeInTheDocument()
  })

  it('offers only the steps where the Studio cannot reach the machine, saying why', async () => {
    serve(() => ({ available: true, command, tools: 44, seen: null, setup: { state: 'unavailable', machine: 'laptop', machineId: 'm9', why: 'laptop is a computer that connected itself to ACTIVATE, and the Studio cannot open a terminal on it: do it yourself in a terminal there.' } }))
    render(<StudioToolsSetup conversationId="c1" />)
    expect(await screen.findByText(/cannot open a terminal on it/)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Set up for me' })).toBeNull()
    expect(screen.getByRole('button', { name: 'Set them up once' })).toBeInTheDocument()
  })

  it('over the Studio\'s own connection, sets it up with nothing to paste, and says how it stands', async () => {
    const relayed = { ...offer, relay: true }
    let setup: BridgeReach['setup'] = relayed
    serve(() => ({ available: true, relay: true, tools: 44, seen: null, setup }), () => { setup = { ...relayed, state: 'set' }; return [200, { done: true, worked: true, changed: true, tools: 44, live: 'next', relay: true }] })
    render(<StudioToolsSetup conversationId="c1" />)
    expect(await screen.findByTestId('tools-reach')).toHaveTextContent('The tools reach build-box over a connection the Studio opens to it, while the Studio is open.')
    expect(screen.queryByRole('button', { name: 'Do it myself' })).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Set up for me' }))
    const done = await screen.findByTestId('studio-tools-done')
    expect(done).toHaveTextContent("now has this Studio's tools (44 of them), as you, over a connection the Studio opens to it")
    expect(done).not.toHaveTextContent('no key was made')
    cleanup()
    // Open again, with the connection up and then down.
    render(<StudioToolsSetup conversationId="c1" />)
    expect(await screen.findByText(/They come over a connection the Studio opens to it/)).toBeInTheDocument()
    cleanup()
    setup = { ...relayed, state: 'set', relayDown: 'ssh: connect to host build-box: no route' }
    render(<StudioToolsSetup conversationId="c1" />)
    expect(await screen.findByText(/connection to build-box is down now: ssh: connect to host build-box: no route\. It opens again by itself/)).toBeInTheDocument()
    cleanup()
    // One it has no way to: why, and no steps that would not work.
    setup = { state: 'unavailable', machine: 'lap', machineId: 'm9', relay: true, why: 'lap is a computer that connected itself to ACTIVATE. Start it on one of those.' }
    render(<StudioToolsSetup conversationId="c1" />)
    expect(await screen.findByText(/lap is a computer that connected itself/)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Set them up once' })).toBeNull()
  })

  it('shows the command for this Studio, copies it, and checks that it worked', async () => {
    let reach: BridgeReach = { available: true, command, keyHole: '<your ACTIVATE API key>', keyPage: 'https://platform.example/settings/keys', tools: 44, ownKey: true, platformTools: true, seen: null }
    serve(() => reach)
    const writeText = vi.fn(async () => {})
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } })
    render(<StudioToolsSetup machineName="build-box" />)
    fireEvent.click(await screen.findByRole('button', { name: 'Set them up once' }))
    expect(screen.getByText(command, { selector: '.studio-tools-command' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'API keys in ACTIVATE' })).toHaveAttribute('href', 'https://platform.example/settings/keys')
    expect(screen.getByText(/In a terminal on build-box/)).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Copy the command' }))
    await waitFor(() => expect(writeText).toHaveBeenCalledWith(command))
    fireEvent.click(screen.getByRole('button', { name: 'Check that it worked' }))
    expect(await screen.findByText(/Not yet: no pw code session of yours/)).toBeInTheDocument()
    reach = { ...reach, seen: { at: '2026-11-23T10:42:00Z', method: 'tools/list' } }
    fireEvent.click(screen.getByRole('button', { name: 'Check that it worked' }))
    expect(await screen.findByText(/pw code reaches this Studio's tools as you/)).toBeInTheDocument()
  })

  it('says why when the tools cannot reach another machine, and what a missing sign-in leaves out', async () => {
    serve(() => ({ available: false, why: 'MCP access is off for this Studio. An administrator turns it on under Settings, External access.' }))
    render(<StudioToolsSetup defaultOpen />)
    expect(await screen.findByText(/MCP access is off for this Studio/)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Copy the command' })).toBeNull()
    cleanup()
    serve(() => ({ available: true, command, keyHole: '<your ACTIVATE API key>', tools: 30, ownKey: false, platformTools: false, seen: null }))
    render(<StudioToolsSetup defaultOpen />)
    expect(await screen.findByText(/The platform's tools come once you sign in with ACTIVATE/)).toBeInTheDocument()
    expect(screen.getByText(/Account, Authentication, API Keys/)).toBeInTheDocument()
  })

  it('says what it allows before it is chosen, how many run without asking after, and takes both back', async () => {
    const allows = ['query_corpus', 'search_kb']
    let set = false
    const reach = () => ({ available: true, command, tools: 44, seen: null, setup: { ...offer, allows, state: set ? 'set' as const : 'offer' as const } })
    serve(reach, () => { set = true; return [200, { done: true, worked: true, changed: true, tools: 44, live: 'next', allows, allowed: 2, allowWhy: '' }] })
    const inner = fetch
    const removed: unknown[] = []
    vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
      if (url !== '/api/mcp/bridge/remove') return inner(url, init)
      removed.push(JSON.parse(String(init?.body)))
      return new Response(JSON.stringify({ removed: true, rules: 2 }), { headers: { 'Content-Type': 'application/json' } })
    }))
    render(<StudioToolsSetup conversationId="c1" />)
    expect(await screen.findByTestId('studio-tools-allows')).toHaveTextContent('run these tools without asking, as they only read: query_corpus, search_kb. The rest still ask')
    fireEvent.click(screen.getByRole('button', { name: 'Set up for me' }))
    expect(await screen.findByTestId('studio-tools-done')).toHaveTextContent('The 2 that only read run without asking when you type in a session there.')
    // Asked once more before it goes.
    fireEvent.click(screen.getByRole('button', { name: 'Remove' }))
    expect(removed).toEqual([])
    fireEvent.click(screen.getByRole('button', { name: 'Remove' }))
    expect(await screen.findByTestId('studio-tools-removed')).toHaveTextContent('out of pw code on build-box, and so is what it allowed there')
    expect(removed).toEqual([{ conversationId: 'c1' }])
  })

  it('checks a machine set up before, which a session has reached, and says why its settings took no rules', async () => {
    const posted = serve(() => ({ available: true, command, tools: 44, seen: { at: new Date().toISOString(), method: 'tools/list' }, setup: { ...offer, state: 'set', allows: ['search_kb'] } }),
      () => [200, { done: true, worked: true, changed: false, tools: 44, live: 'next', allows: ['search_kb'], allowed: 0, allowWhy: 'its settings file is not valid JSON' }])
    render(<StudioToolsSetup conversationId="c1" />)
    expect(await screen.findByTestId('studio-tools-allows')).toHaveTextContent('Check it again also sets pw code there')
    fireEvent.click(screen.getByRole('button', { name: 'Check it again' }))
    expect(await screen.findByTestId('studio-tools-done')).toHaveTextContent('still ask there, as the Studio could not allow them: its settings file is not valid JSON.')
    expect(posted).toEqual([{ conversationId: 'c1', check: true }])
  })
})
