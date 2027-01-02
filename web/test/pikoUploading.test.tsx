import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ChatProvider, type ChatAdapter } from '@parallelworks/ui/ai'
import { PWCodeSession } from '../src/pwcode/PWCodeSession'
import { forgetChat } from '../src/chatRecord'
import { forgetLostCopies } from '../src/pwcode/session/NotSent'

// A message sent with a picture is drawn in the transcript while its
// picture uploads (@parallelworks/piko 0.18): it says it is uploading for
// the whole upload, it is never drawn twice, and it never looks sent before
// piko has it. One whose picture failed comes back to the box.

vi.hoisted(() => {
  const real = globalThis.fetch
  const current = ((...a: Parameters<typeof fetch>) => (globalThis.fetch === current ? real(...a) : globalThis.fetch(...a))) as typeof fetch
  globalThis.fetch = current
})

const now = new Date().toISOString()
const machine = { id: 'studio', name: 'box', kind: 'existing', status: 'connected', remoteStart: true, hostname: 'box.example', daemonId: 'd1' }
const idle = {
  id: 's1', machineId: 'studio', workspace: '/w', model: 'm', status: 'idle', permissionMode: 'default', createdAt: now, updatedAt: now, messages: 1, lastSeq: 1,
  history: [
    { kind: 'user', text: 'Look at the mesh.' },
    { kind: 'assistant', text: 'It is coarse near the inlet.' },
    { kind: 'turn_end', turnEnd: { durationMs: 3000, endedAt: now } },
  ],
}
const listed = { machineId: 'studio', id: 's1', name: 'mesh study', status: 'idle', workspace: '/w', createdAt: now, updatedAt: now, messageCount: 1 }
const msg = (id: string, role: string, content: string, parentId: string | null, more = {}) => ({ id, role, content, parentId, timestamp: now, ...more })
const asked = msg('u1', 'user', 'Look at the mesh.', null)
const lost = (id: string, text: string) => msg(id, 'user', text, 'u1', { unsent: true, unsentIn: id })

/** How the picture's upload goes: held until let go, or refused. */
let upload: 'held' | 'fails' | 'heldThenFails' | 'ok'
let letUploadGo = () => {}
let record: unknown[]
let sent: string[]
let uploads: number
// piko's window keeps what it sent by session for as long as the page is,
// so each test has a session of its own.
let sid = 's0'
let runs = 0

function studio() {
  sid = `s${++runs}`
  upload = 'ok'; record = [asked]; sent = []; uploads = 0
  let held = new Promise<void>(r => { letUploadGo = r })
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const req = input instanceof Request ? input : new Request(new URL(String(input), 'http://studio.example'), init)
    const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status, headers: { 'Content-Type': 'application/json' } })
    const path = new URL(req.url, 'http://studio.example').pathname.replace(`/sessions/${sid}`, '/sessions/s1')
    const body = req.method === 'POST' ? await req.clone().json().catch(() => ({})) as Record<string, unknown> : {}
    switch (path) {
      case '/api/code/sessions': return json({ machines: [machine], sessions: [{ ...listed, id: sid }] })
      case '/api/chat/pwcode/here': return json({ available: true, daemonId: 'd1', hostname: 'box.example', chats: [] })
      case '/api/code/machines/studio/sessions/s1': return json({ ...idle, id: sid })
      case '/api/code/machines/studio/sessions/s1/transcript': return json({ tail: { ...idle, id: sid }, from: 0, total: idle.history.length })
      case '/api/code/machines/studio/sessions/s1/images':
        uploads++
        if (upload === 'fails') return json({ title: 'The disk is full.' }, 500)
        if (upload === 'held' || upload === 'heldThenFails') {
          await held
          held = new Promise<void>(r => { letUploadGo = r })
        }
        if (upload === 'heldThenFails') return json({ title: 'The disk is full.' }, 500)
        return json({ path: `/cache/${sid}/image-${uploads}.png` })
      case '/api/code/machines/studio/sessions/s1/messages':
        sent.push(String(body.text ?? body.message ?? ''))
        return json({ turnId: 't9' })
      case `/api/chat/conversations/c-${sid}`: return json({ id: `c-${sid}`, title: 't', pwcode: { session: sid }, messages: record })
      default: return json({})
    }
  }))
}

beforeEach(() => {
  localStorage.clear(); forgetLostCopies(); studio()
  vi.stubGlobal('createImageBitmap', async () => ({ width: 10, height: 10, close: () => {} }))
  URL.createObjectURL = () => 'blob:preview'
  URL.revokeObjectURL = () => {}
})
afterEach(() => { cleanup(); vi.unstubAllGlobals() })

const adapter = { listConversations: async () => [], getConversation: async () => null } as unknown as ChatAdapter
const navigation = { push: () => {}, replace: () => {} } as never
const session = () => (
  <ChatProvider adapter={adapter} currentUser={{ username: 'alex' }} navigation={navigation}>
    <PWCodeSession conversationId={`c-${sid}`} machine="studio" sessionId={sid} username="alex" />
  </ChatProvider>
)
const box = () => screen.getByRole<HTMLTextAreaElement>('textbox', { name: 'Message to this session' })
const settle = (ms = 300) => act(async () => { await new Promise(r => setTimeout(r, ms)) })
const png = () => new File(['png'], 'shot.png', { type: 'image/png' })
/** Where the words show outside the box: in Not sent cards, and in all
 *  (the transcript and the cards), by how often the page's text has them. */
function shown(text: string) {
  const cards = screen.queryAllByRole('group', { name: 'Not sent' }).filter(c => (c.textContent ?? '').includes(text))
  const count = (t: string | null) => (t ?? '').split(text).length - 1
  const inBoxes = [...document.querySelectorAll('textarea')].reduce((n, t) => n + count(t.textContent), 0)
  return { inCards: cards.length, all: count(document.body.textContent) - inBoxes }
}
const uploadingSaid = () => screen.queryAllByText(/Uploading the image/).length > 0

async function open() {
  const view = render(session())
  expect(await screen.findByText('It is coarse near the inlet.', {}, { timeout: 5000 })).toBeInTheDocument()
  await waitFor(() => expect(box()).toBeEnabled(), { timeout: 5000 })
  return view
}
async function sendWithPicture(text: string) {
  fireEvent.paste(box(), { clipboardData: { files: [png()], getData: () => '' } })
  await waitFor(() => expect(uploads).toBe(1), { timeout: 5000 })
  fireEvent.change(box(), { target: { value: text } })
  fireEvent.keyDown(box(), { key: 'Enter' })
  await settle()
}

describe('a message whose picture is uploading', () => {
  it('says so for the whole upload, is drawn once, and goes once the picture is there', async () => {
    upload = 'held'
    await open()
    await sendWithPicture('alpha picture')
    for (let i = 0; i < 5; i++) {
      expect(uploadingSaid()).toBe(true)
      expect(shown('alpha picture').all).toBe(1)
      expect(sent).toEqual([])
      await settle(600)
    }
    await act(async () => { letUploadGo(); await new Promise(r => setTimeout(r, 300)) })
    await waitFor(() => expect(sent).toHaveLength(1), { timeout: 5000 })
    expect(sent[0]).toContain('alpha picture')
    await waitFor(() => expect(uploadingSaid()).toBe(false), { timeout: 5000 })
    await settle()
    expect(shown('alpha picture').all).toBe(1)
    expect(box().value).toBe('')
  }, 30000)

  // It is drawn in the conversation, with no row above the box to edit.
  it('is not offered as a queued message to edit, and ↑ in the empty box takes it back all the same', async () => {
    // Only a page with a fine pointer names the key.
    vi.stubGlobal('matchMedia', (q: string) => ({ matches: q.includes('pointer: fine'), media: q, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {} }))
    upload = 'held'
    await open()
    await sendWithPicture('delta picture')
    expect(uploadingSaid()).toBe(true)
    expect(screen.queryByPlaceholderText(/edit queued/)).toBeNull()
    expect(screen.queryAllByText(/edit queued/)).toHaveLength(0)
    fireEvent.keyDown(box(), { key: 'ArrowUp' })
    await waitFor(() => expect(box().value).toContain('delta picture'), { timeout: 5000 })
    await act(async () => { letUploadGo(); await new Promise(r => setTimeout(r, 300)) })
    expect(sent).toEqual([])
  }, 30000)

  it('comes back to the box, with why, when its picture fails to upload after it was sent', async () => {
    upload = 'heldThenFails'
    await open()
    await sendWithPicture('bravo picture')
    expect(uploadingSaid()).toBe(true)
    expect(shown('bravo picture').all).toBe(1)
    await act(async () => { letUploadGo(); await new Promise(r => setTimeout(r, 300)) })
    await waitFor(() => expect(box().value).toContain('bravo picture'), { timeout: 5000 })
    // piko's warning gives why; the words in the box say it was not sent.
    expect(await screen.findByText('The disk is full.', {}, { timeout: 5000 })).toBeInTheDocument()
    // Its picture is back in the box with the words.
    expect(await screen.findAllByRole('img', { name: /\[Image #\d\]/ }, { timeout: 5000 })).toHaveLength(1)
    await settle()
    expect(sent).toEqual([])
    expect(shown('bravo picture').all).toBe(0)
    expect(uploadingSaid()).toBe(false)
  }, 30000)

  it('goes once, or comes back to the box, when the view closes in the middle of its upload', async () => {
    upload = 'held'
    const first = await open()
    await sendWithPicture('charlie picture')
    expect(uploadingSaid()).toBe(true)
    first.unmount()
    await settle()
    await act(async () => { letUploadGo(); await new Promise(r => setTimeout(r, 300)) })
    await open()
    await settle(600)
    // Either it went (once) and is drawn once, or it is back in the box
    // and not drawn: never both, never twice.
    const inBox = box().value.includes('charlie picture')
    expect(sent.length).toBeLessThanOrEqual(1)
    if (sent.length === 1) {
      expect(inBox).toBe(false)
      expect(shown('charlie picture').all).toBe(1)
    } else {
      expect(inBox).toBe(true)
      expect(shown('charlie picture').all).toBe(0)
    }
    expect(uploadingSaid()).toBe(false)
  }, 30000)

  it('is drawn once, and goes once, when the view closes in the middle of its upload and opens again', async () => {
    upload = 'held'
    const first = await open()
    await sendWithPicture('echo picture')
    first.unmount()
    await settle()
    await open()
    await settle(600)
    // piko's window keeps it going while the view is away.
    expect(uploadingSaid()).toBe(true)
    expect(shown('echo picture').all).toBe(1)
    expect(sent).toEqual([])
    await act(async () => { letUploadGo(); await new Promise(r => setTimeout(r, 300)) })
    await waitFor(() => expect(sent).toHaveLength(1), { timeout: 5000 })
    await settle()
    expect(shown('echo picture').all).toBe(1)
    expect(box().value).toBe('')
  }, 30000)

  it('is not taken for a Not sent card of the same words the chat first shows while it uploads', async () => {
    upload = 'held'
    const first = await open()
    await sendWithPicture('foxtrot picture')
    // The words as sent, with the picture's place.
    const words = /foxtrot picture \[Image #\d+\]/.exec(document.body.textContent ?? '')?.[0]
    expect(words).toBeTruthy()
    first.unmount()
    // While the view is away, an earlier message of the same words, picture
    // and all, is kept as not sent: the chat opened again shows its card
    // for the first time, while this one is still going up.
    record = [asked, lost('f1', words!)]
    forgetChat(`c-${sid}`)
    await settle()
    await open()
    await waitFor(() => expect(shown('foxtrot picture').inCards).toBe(1), { timeout: 5000 })
    await settle()
    expect(uploadingSaid()).toBe(true)
    // The card, and the message going up.
    expect(shown('foxtrot picture').all).toBe(2)
    await act(async () => { letUploadGo(); await new Promise(r => setTimeout(r, 300)) })
    await waitFor(() => expect(sent).toHaveLength(1), { timeout: 5000 })
    await settle()
    expect(shown('foxtrot picture').all).toBe(2)
  }, 30000)
})
